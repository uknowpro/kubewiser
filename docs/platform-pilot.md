# Kubewiser PR 검토 파일럿

저장소 한 곳의 PR에서 기준안과 후보안의 네트워크 의존성, NetworkPolicy와 저장된 Hubble 근거를 비교한다. 같은 정책으로 기준안을 자체 검토해 기존 차단을 확인하고, 후보안의 결과는 PR 요약과 오프라인 보고서에 남긴다.

## 로컬에서 재현

이 소스가 포함된 체크아웃에서 Go 버전을 `.go-version`에 맞추고 빌드한다. 아래는 Bash 예제다. PowerShell에서는 출력 바이너리 이름을 `kubewiser.exe`로 정하고 `./kubewiser.exe`를 호출한다.

```sh
go build -o kubewiser ./cmd/kubewiser
demo=docs/examples/network-migration
profile="$demo/review-profile.json"
ref=$(git rev-parse HEAD)
mkdir -p reports

./kubewiser review validate --profile "$profile" --before-root . --after-root .
./kubewiser review run --profile "$profile" --before-root . --after-root . \
  --before-ref "$ref" --after-ref "$ref" --output reports/demo-blocked
```

예제의 예상 결과는 기준안 `passed`, 후보안 `failed`, 전체 종료 코드 `1`이다. 합성 예제는 한 체크아웃의 두 파일을 비교하므로 양쪽에 같은 SHA를 기록한다. 실제 PR에서는 별도 체크아웃과 각각의 커밋 SHA를 쓴다. 통과도 확인하려면 임시 후보 루트 안의 동일한 상대 경로에 `before.yaml`을 `after.yaml`로 복사한 뒤 그 루트를 `--after-root`에 지정하고 새 출력 디렉터리를 사용한다.

| 종료 코드 | 의미 |
| --- | --- |
| 0 | 기준안과 후보안 모두 게이트 통과 |
| 1 | 둘 중 하나 이상 차단. 전체 보고서 번들 저장 완료 |
| 2 | 입력, 비교, 렌더링 또는 저장 오류 |

`validate`, `run`, `preview-gate`에 `--timeout 30s`처럼 제한 시간을 지정할 수 있다. 종료 코드 2에서 `review timed out`, `review canceled`, 입력 오류 메시지를 구별한다. 분석 단계 사이에서 남은 시간을 확인하고, Helm 렌더링처럼 진행 중인 외부 라이브러리 호출은 제어가 돌아온 뒤 확인한다.

### 입력 프로필

`project`와 `namespace`는 각각 소문자 DNS 레이블을 쓴다. `v1` 프로필의 `before.manifest`와 `after.manifest`는 각 체크아웃에서 찾는다. 한 파일에 여러 YAML 문서를 넣을 수 있다. `v2`의 `manifests`에는 최대 64개의 YAML·JSON 파일을 지정할 수 있고, 정렬된 경로 순서로 읽는다. 같은 리소스를 여러 번 지정하면 입력 오류로 표시한다. 선택 필드 `flows`는 저장한 Hubble JSONL, `flow_capture`는 수집 범위를 기록한 JSON이다. `gate`는 프로필이 들어 있는 디렉터리를 기준으로 찾는다. 경로는 슬래시로 구분한 상대경로를 사용한다. 대상의 정책 목록을 빠짐없이 제공했을 때 해당 입력의 `policy_inventory_complete`를 켠다.

한 환경의 매니페스트에는 파일당 16 MiB, 파일 합계 64 MiB, 리소스 합계 10,000개 상한을 적용한다. Kubernetes `List`는 안쪽 항목을 리소스로 센다. YAML 문서는 파일당 최대 10,000개다. 파일 목록 초과, 파일 크기 초과, 전체 크기 초과, 문서·리소스 수 초과는 각기 다른 메시지로 표시된다. 파일 목록의 중복 리소스는 네임스페이스가 비어 있으면 프로필의 기본 네임스페이스를 적용해 대조한다. 오류에 중복된 선언과 처음 선언된 파일 역할·문서·줄 번호가 나온다.

`v2` 프로필은 환경별로 `manifest`, `manifests`, `manifest_directory`, `helm` 중 하나를 지정한다. 예를 들어 `"manifest_directory": "rendered/production"`은 해당 환경 체크아웃 안의 디렉터리를 기준으로 하위 디렉터리까지 읽는다. 이름이 점으로 시작하는 하위 디렉터리는 건너뛴다. 디렉터리 심볼릭 링크는 탐색하지 않으며, 선택된 매니페스트는 일반 파일이어야 한다. `.yaml`, `.yml`, `.json` 확장자는 대소문자에 관계없이 포함한다. 탐색 한도는 항목 4,096개이며, 선택 파일의 수와 크기에는 파일 목록과 같은 상한을 적용한다.

디렉터리 안의 상대경로를 사전순으로 정렬해 `before.manifest.1`, `after.manifest.1`처럼 환경별로 1부터 역할 번호를 매긴다. 번들에는 역할 번호와 내용의 해시가 남는다. 대소문자만 다른 경로와 같은 파일을 가리키는 하드 링크는 오류다. 중복 리소스는 파일 목록과 동일하게 두 선언 위치를 표시한다.

아래는 후보안을 Helm으로 읽는 설정이다.

```json
{
  "after": {
    "helm": {
      "chart": "deploy/chart",
      "values": "deploy/review-values.yaml",
      "release": "app-review",
      "target_version": "1.32.0"
    },
    "policy_inventory_complete": true
  }
}
```

차트와 선택 사항인 values 파일은 해당 체크아웃 안에 둔다. 각 의존성은 `Chart.yaml`의 버전 제약에 맞는 로컬 차트를 `charts/` 아래에 풀어 둔다. `Chart.lock`이 있으면 잠금에 기록한 버전도 확인한다. 누락, 버전 불일치, 같은 선언에 맞는 사본이 여러 개인 경우 오류에 차트 이름과 필요한 버전이 표시된다. 수정한 체크아웃으로 `kubewiser review validate`를 다시 실행한다. [Helm 차트 의존성](https://helm.sh/docs/topics/charts/#chart-dependencies)

렌더러는 `.helmignore`를 적용해 파일을 메모리에 고정하고 오프라인 Helm 엔진에 전달한다. 번들에 차트 스냅샷과 values의 SHA-256, 릴리스 이름, 목표 버전, 렌더링 결과 해시를 남긴다. `helm:app/charts/저장된 하위차트/templates/api.yaml`의 첫 부분 `app`은 루트 차트 이름이다. 그 뒤 경로로 차트 디렉터리 안의 실제 템플릿을 찾는다. 하위 차트에 별칭을 부여한 경우에도 실제 디렉터리 경로를 표시한다. 템플릿의 줄 번호는 렌더링한 YAML을 기준으로 하며, `crds/` 파일은 입력 YAML 위치를 유지한다. 시간이나 난수를 쓰는 템플릿을 다시 렌더링할 때는 입력 해시와 결과 해시를 함께 대조한다.

팀이 외부 도구로 생성한 매니페스트는 `v2` 프로필의 환경에 `rendered_with`를 붙인다.

```json
{
  "after": {
    "manifest": "rendered/deployment.yaml",
    "rendered_with": {
      "tool": "kustomize",
      "version": "v5.4.2",
      "arguments_file": "evidence/render-args.txt"
    }
  }
}
```

`arguments_file`은 해당 체크아웃을 기준으로 읽는다. 번들에는 입력 작성자가 선언한 도구와 버전, 인자 파일과 실제 YAML 출력 집합의 SHA-256이 남는다. 인자 파일의 원문은 체크아웃에서 관리한다.

공유 파일에는 주소 별칭과 판정, 근거 위치가 남는다. 리소스 이름·네임스페이스·환경 변수 키와 같은 분석에 필요한 식별자도 남으므로 민감한 이름과 접근 권한을 배포 전에 확인한다. 분석에 사용한 로컬 입력 바이트의 SHA-256을 기록한다. 직접 실행할 때는 사용자가 전달한 커밋 SHA를 기록하고, CI에서는 두 체크아웃의 SHA를 확인한다. [검토와 수집 범위](network-review.md)

정책 변경을 검토할 때는 `kubewiser review preview-gate --profile FILE --before-root DIR --after-root DIR --proposed-gate FILE`로 같은 입력에 두 정책을 적용한다. 응답은 각 정책의 SHA-256, 적용된 차단 조건(`current_fail_on`·`proposed_fail_on`), 차단 건수와 필수 경로별 변화를 표시한다. 명령의 종료 코드 0은 비교가 완료됐다는 뜻이다. 게이트의 통과·차단은 `current.status`와 `proposed.status`에서 확인한다. 모든 미리보기는 사용한 입력 해시, 분석 규칙과 빌드 출처도 기록한다.

`--review DIR_OR_ZIP`을 추가하면 지정한 번들을 검증하고 현재 프로필·게이트·기준·후보 입력 해시를 모두 대조한다. 두 정책을 그 번들의 UTC 평가 시각에서 평가해, 현재 게이트의 판정이 보관된 후보 판정과 일치하는지 표시한다. 실제 Actions ZIP의 다운로드 해시와 검사 ID까지 확인할 때는 `--review ZIP --expect FILE`을 함께 사용한다. [정책 변경 PR 인수](platform-pilot-acceptance.md#정책-변경-pr-인수)

`changes`에는 필수 지정 범위, 적용된 판정 또는 적용 예외의 메모가 달라진 경로가 나온다. `current_required_index`와 `proposed_required_index`는 각 정책의 `required` 목록에서 1부터 세는 번호다. 한쪽 번호가 빠지면 필수 경로가 추가되거나 제거된 경우다. 순서만 바뀐 경로는 생략한다. `blocking_transition`은 신규 차단(`new`), 유지 차단(`remaining`), 해소(`resolved`), 양쪽 모두 차단 없음(`none`)을 구분한다. 해소된 차단은 제안 정책에서 사라진 차단이다. 경로가 필수 목록에 남아 있는지, 예외나 차단 조건이 판정을 바꿨는지 확인한다. 변경된 판정에 적용된 예외의 시작일, 만료일 및 예정 여부도 확인할 수 있다.

정책 파일의 예외 추가·제거·수정은 `exception_changes`에서 확인한다. 각 항목은 경로와 조건을 기준으로 대응하며, 평가에서 조건이 발동하지 않은 예외도 포함한다. `current`·`proposed`의 `exception_index`와 `required_index`는 해당 정책의 `exceptions`와 `required` 목록에서 1부터 세는 번호다. 날짜 범위 상태인 `pending`·`active`·`expired`는 미리보기의 UTC 평가일에 따른다. 담당자나 사유를 수정하면 `exception_notes_changed`가 표시된다. 원문과 경로 이름은 해당 정책에서 확인한다. 필수 경로를 제거할 때에는 그 경로에 연결된 예외도 함께 제거해야 정책 검증을 통과한다.

정책 리뷰에는 두 SHA-256, 입력에 사용한 기준·후보 커밋, 평가 시점, 결정 근거를 남긴다. 변경된 차단 조건이나 예외가 검토를 통과하면 다음 검토 실행에서 보호된 기준 커밋의 게이트 SHA-256이 승인한 정책과 일치하는지 대조한다.

게이트의 `fail_on`을 비우면 `target_policy_block`, `partial_backend_block`, `target_evidence_missing`, `cannot_compare`를 차단한다. 후보 정책이 통신을 거부하거나 일부 백엔드를 막는 경우, 후보 근거가 없거나 경로를 비교할 수 없는 경우에 해당한다. 비어 있지 않은 `fail_on`은 기본 목록을 대체한다. 기본 조건과 함께 저장 관측의 드롭을 차단하려면 네 기본 조건과 `target_observed_drop`을 모두 넣는다. 각 정책은 프로필의 `gate`가 가리키는 파일에서 읽는다. 예외는 필수 경로, 조건, 담당자, 사유, UTC 만료일을 지정하며 필요하면 `starts_on`을 함께 지정한다. 시작일과 만료일을 모두 포함한 기간에 예외를 적용한다. 예외 시작 전에는 차단 판정과 예외 예정 상태가 함께 표시된다. 잘못된 규칙·경로·예외 값은 `fail_on[0]`이나 `exceptions[0].reason`처럼 JSON 위치를 통해 찾을 수 있다.

저장 흐름과 수집 정보를 함께 검토하려면 `review-profile-hubble.json`을 사용한다. 샘플은 `demo`에서 출발한 합성 흐름 두 건과 UTC 수집 요청 범위를 담고 있다. 요약은 전체 레코드, 흐름 레코드와 그룹, 제외한 응답, 수집 알림, 지원 포트가 없는 흐름을 구분한다. Hubble exporter가 포함한 `agent_event`·`debug_event`는 전체 레코드와 `exporter_events_ignored`에 집계한다. 경로 관측과 게이트는 분석에 포함된 흐름을 사용한다. 한 그룹의 레코드 수는 반복 관측을 포함한다. 경로별 `before_observed_verdicts`와 `after_observed_verdicts`는 전달·드롭의 총 레코드 수, 시각을 가진 수, 최초·최종 UTC 시각을 보여 준다. 국문·영문 HTML의 경로 근거에도 같은 값이 표시된다. 시각이 없는 레코드는 관측 건수에 포함되며 Summary에서 별도로 집계한다. 정책 판정은 공급한 정책 인벤토리를 기준으로 하고, Hubble 시각은 저장 레코드가 관측된 시점이다. 유효한 마지막 줄에는 줄바꿈이 없어도 되며, 중간에서 잘린 JSON 레코드는 줄 위치와 처리 건수를 남기고 입력 오류가 된다. [샘플 프로필](examples/network-migration/review-profile-hubble.json) · [샘플 수집 범위](examples/network-migration/before.capture.json) · [Hubble FlowFilter 정의](https://github.com/cilium/cilium/blob/main/api/v1/flow/flow.proto)

양쪽에 저장 흐름이 있으면 `flow_capture_window_relation`에서 명시한 수집 기간을 대조한다. `same`은 시작·종료 시각이 같은 범위, `overlap`은 두 범위가 겹치는 경우, `disjoint`는 분리된 범위를 뜻한다. 끝 시각과 다른 쪽의 시작 시각이 같으면 겹치는 것으로 처리한다. 분리 여부를 판단할 시간 경계가 부족하면 `undetermined`를 표시한다. 분리되거나 판단할 수 없는 경우 Summary와 국문·영문 HTML에 안내가 나온다. 수집 기간은 요청 범위이며 저장 흐름의 관측 시각, 필터, 손실 상태는 각각 따로 확인한다.

`flow_capture_scope_differences`와 Summary는 양쪽에 기록된 클러스터·소스 네임스페이스·허용 및 제외 필터·레코드 선택 방식의 차이를 표시한다. 수집 파일에 선언한 소스 네임스페이스가 검토 네임스페이스와 충돌하면 해당 기록의 건수·시각은 남기고 경로 관측에서는 제외한다. 이 동작은 새 번들의 분석 규칙 `network-review/v2`에 반영된다. 기존 번들도 ZIP과 보고서의 형식에 따라 계속 검증할 수 있다. [Hubble 수집 범위와 관측 근거](network-review.md)

### 게이트 조건 식별자

검토 기록에서는 사람이 읽는 설명과 함께 아래 조건 ID를 사용한다. ID와 게이트 SHA-256으로 적용 규칙을 찾고, 도구 빌드 커밋으로 해당 조건의 평가 코드를 확인한다.

| 조건 ID | 차단 근거 |
| --- | --- |
| `target_policy_block` | 후보 정책이 경로를 차단함 |
| `partial_backend_block` | 후보 정책이 일부 서비스 백엔드를 차단함 |
| `target_evidence_missing` | 후보 경로 또는 정책을 판단할 근거가 부족함 |
| `cannot_compare` | 경로 매핑이나 입력 범위 때문에 경로를 비교할 수 없음 |
| `target_observed_drop` | 후보의 저장 흐름에 드롭 관측이 있음 |

하나의 경로에 여러 조건이 해당할 수 있다. 예외는 경로와 조건 ID에 연결한다. 같은 조건 ID의 평가 방식은 도구 빌드에 따라 달라질 수 있으므로 비교 이력에 두 빌드의 출처를 함께 남긴다.

### Hubble 근거 재수집

같은 경로를 다시 검토할 때는 양쪽에서 출발 워크로드의 네임스페이스와 식별자, 목적지 서비스 또는 Pod, 전송 프로토콜과 목적지 포트를 확인한다. 수집 요청에는 UTC 시작·종료 또는 요청 레코드 수, 출발 네임스페이스와 실제 사용한 필터를 기록한다. 손실이나 릴레이 누락 알림은 원본 JSONL에 함께 보관한다. 각 실행의 수집 요청, 기준·후보 SHA와 검토 ID를 연결하면 기간이 다른 관측을 구별할 수 있다.

Hubble 흐름의 UUID가 유효하면 캡처별로 UUID가 있는 흐름 레코드 수(`flow_records_with_uuid`)와 같은 UUID가 두 번째부터 나타난 레코드 수(`repeated_flow_uuid_records`)를 보여 준다. 분석에 포함된 흐름을 대상으로 하며 응답 흐름 제외 설정을 적용한다. 재수집한 JSONL을 합치면 같은 UUID가 다시 들어와 관측 레코드 수가 늘어날 수 있다. UUID 원문은 보고서에 전달하지 않는다. [Hubble Flow 스키마](https://github.com/cilium/cilium/blob/main/api/v1/flow/flow.proto)

원본 JSONL과 수집 요청은 팀이 접근 범위와 보존 기간을 정한 위치에 둔다. 리뷰에 공유하는 번들은 `review verify`로 검사하고 실행·시도 번호와 함께 보관한다. 운영 인수에서는 승인된 환경에서 같은 범위로 재수집하고 최초·최종 관측 시각과 수집 누락을 대조한다.

## PR에 적용

기준 브랜치에 리뷰 프로필과 게이트 정책을 먼저 넣는다. [GitHub.com 호출 예제](examples/network-migration/github-pr-workflow.yml)를 호출 저장소의 `.github/workflows/network-review.yml`로 복사한다. `KUBEWISER_COMMIT_SHA`에는 호출 저장소에서 접근 가능한 엔진 저장소의 전체 커밋 SHA를 넣는다. 재사용 워크플로가 그 커밋의 소스로 분석기를 빌드한다. 합성 파일럿에는 예제 폴더의 `before.yaml`, `before.jsonl`, `after.yaml`, `review-profile.json`, `ci-gate.json`을 같은 상대 경로에 둔다. 첫 통과 기준안을 만들려면 기준 브랜치의 `after.yaml`을 `before.yaml`과 같은 내용으로 두고, 차단 후보에는 예제 `after.yaml`을 적용한다. [GitHub 재사용 워크플로](https://docs.github.com/en/actions/how-tos/reuse-automations/reuse-workflows)

`observe`에서는 정책 차단을 보고서에 남기고 검사를 성공 처리한다. 입력과 실행 오류는 검사 실패로 처리한다. 기준안과 차단 사례의 팀 검토가 끝나면 `block`과 대상 브랜치의 필수 검사를 구성한다. 기준 브랜치에 반영된 정책 변경은 다음 검토부터 적용된다.

| 대상 브랜치의 병합 방식 | 파일럿 적용 |
| --- | --- |
| PR 검사로 병합 | 관찰 실행에서 GitHub Checks에 표시된 실제 작업 이름과 앱을 기록한다. 같은 이름을 쓰는 다른 워크플로가 없는지 확인한 뒤 승인된 이름을 필수 검사로 설정한다. |
| GitHub 병합 큐 | 현재 PR 파일럿은 관찰 검사로 사용한다. 큐의 합성 커밋에는 `merge_group`의 검사 생성과 결과 보고를 별도로 검증한 뒤 필수 검사를 적용한다. |

브랜치 보호 변경은 승인된 대상 브랜치에서 전환과 복귀를 각각 확인한다. 재사용 워크플로의 검사 이름에는 호출 작업 이름과 내부 작업 이름이 함께 표시될 수 있다. 같은 후보에서 차단 검사의 필수 여부를 변경했을 때의 병합 상태를 대조한다. [임시 브랜치 인수 결과](platform-follow-up.md#pr-5-필수-검사와-관찰-모드-복귀) · [GitHub 브랜치 보호와 검사 이름](https://docs.github.com/en/repositories/configuring-branches-and-merges-in-your-repository/managing-protected-branches/about-protected-branches) · [GitHub 병합 큐의 필수 검사](https://docs.github.com/en/repositories/configuring-branches-and-merges-in-your-repository/configuring-pull-request-merges/managing-a-merge-queue#configuring-continuous-integration-ci-workflows-for-merge-queues)

기준 브랜치의 `.github/CODEOWNERS`에 실제 팀 계정과 프로젝트 경로를 지정한다. 브랜치 규칙에서 코드 소유자 승인을 요구하면 아래 파일을 수정하는 PR에 같은 검토 기준을 적용할 수 있다. [GitHub CODEOWNERS](https://docs.github.com/en/repositories/managing-your-repositorys-settings-and-features/customizing-your-repository/about-code-owners)

```text
/.github/workflows/network-review.yml @YOUR-ORG/network-reviewers
/docs/examples/network-migration/review-profile.json @YOUR-ORG/network-reviewers
/docs/examples/network-migration/ci-gate.json @YOUR-ORG/network-reviewers
```

워크플로는 기존 `contents: read` 권한으로 PR 상태와 기준 브랜치, 두 커밋을 분석 전과 검사 결론 직전에 확인한다. 조회에서 PR이 닫혔거나 기준·후보가 바뀐 경우 실행은 성공 처리되지 않는다. 후보가 바뀐 경우 최신 PR 실행을 확인하고, 기준 브랜치만 전진한 경우 PR 브랜치를 갱신해 새 실행을 만든다. 재사용 워크플로 내부에서는 같은 PR에서 기준 브랜치·두 SHA·프로필·모드가 같은 작업의 중복 실행을 취소한다. GH API 상태를 확인할 수 없는 경우 워크플로는 실행 오류로 처리한다. [GitHub PR 조회 API](https://docs.github.com/en/rest/pulls/pulls#get-a-pull-request) · [GitHub Actions 동시 실행](https://docs.github.com/en/actions/how-tos/write-workflows/choose-when-workflows-run/control-workflow-concurrency)

호출 예제는 같은 워크플로의 PR 이벤트를 PR 번호로 묶는다. 새 이벤트가 이 그룹에 들어오면 진행 중이던 이벤트 실행을 취소한다. 수동 재실행은 원래 실행 번호를 사용한 별도 그룹에서 실행되며 현재 PR 이벤트 실행을 취소하지 않는다. GitHub는 이벤트가 그룹에 들어오는 순서를 보장하지 않으므로 실제 기준·후보의 판정에는 각 검사의 최신성 확인과 현재 PR SHA를 사용한다. 다른 워크플로와 그룹을 분리하려면 호출 이름을 고유하게 지정한다. [GitHub Actions 동시 실행](https://docs.github.com/en/actions/how-tos/write-workflows/choose-when-workflows-run/control-workflow-concurrency)

후보 체크아웃은 PR 이벤트의 `pull_request.head.sha`로 고정한다. 공개 fork PR에서 가져온 후보도 분석 전에 두 체크아웃 SHA를 이벤트와 대조하고 기준 커밋의 정책을 적용한다. [actions/checkout v6의 PR 후보 체크아웃](https://github.com/actions/checkout/tree/v6#checkout-pull-request-head-commit-instead-of-merge-commit)

기준 또는 후보 체크아웃이 실패하면 Summary에 실패한 쪽과 SHA를 표시한다. 해당 체크아웃 로그에서 저장소 접근 권한과 가져오기 오류를 확인한다. 체크아웃 가능한 상태로 복구했고 PR의 두 SHA가 같으면 재실행한다. SHA가 바뀌었으면 현재 PR의 새 검토를 확인한다.

ZIP이 업로드되면 **Record the uploaded bundle for the recorded revisions**에서 다운로드 링크와 검증용 JSON을 Summary에 기록한다. 마지막 PR 리비전 확인은 별도로 처리한다. 확인에 실패하면 같은 Summary에 원인이 표시되고, 앞서 기록된 ZIP은 저장된 두 SHA의 검토 근거로 사용할 수 있다. Summary의 **Artifact name**과 Artifacts의 `kubewiser-network-review-attempt-<시도 번호>-check-<검사 ID>`를 대조한다. 같은 실행에서 여러 검사가 번들을 만들더라도 각 검사 ID로 ZIP을 구별할 수 있다. 관찰·차단 모드 모두 완성된 번들을 업로드하며 요청하는 보존 기간은 14일이다. 같은 실행을 다시 돌리면 실행 번호를 유지하고 시도 번호와 아티팩트 이름이 바뀐다. [GitHub 실행 및 시도 번호](https://docs.github.com/en/actions/reference/workflows-and-actions/contexts#github-context) · [GitHub 검사 ID](https://docs.github.com/en/actions/reference/workflows-and-actions/contexts#job-context)

Summary는 필수 경로의 신규·유지·해결 차단 수와 **Required path changes**를 표시한다. 표는 게이트의 `required` 목록 순서로 처음 여덟 건의 변화를 보여 주고, 기준안 행 번호는 `baseline.json`, 후보안 행 번호는 `candidate.json`에서 찾는다. 차단 해소는 후보 게이트에서 해당 경로의 차단이 사라졌다는 뜻이다. 다운로드한 국문·영문 HTML의 첫머리에서 후보 게이트 판정과 필수 경로 수를 확인한다. 기준안과 전체 판정은 Summary에서 확인한다. **차단 판정**에서 차단된 후보 행으로 이동하고 **근거**를 펼쳐 다음 조치를 확인한다. 행 번호는 1부터 시작한다. 같은 후보 비교의 As-Is와 To-Be에서 `[address 2]`처럼 같은 별칭을 따라가면 같은 종류의 주소를 대조할 수 있다. 별칭은 비교마다 다시 매겨진다. 서로 다른 번들의 경로는 별칭 대신 게이트 경로와 근거 위치로 대조한다. 저장된 Hubble 입력과 관측 기간도 확인할 수 있다. 데이터 없음, 요청 관측 0건, 손실 또는 릴레이 누락이 확인된 부분 수집을 구별한다. 호스팅된 PR의 인수에 필요한 실행 기록과 차단 모드 전환 조건은 인수 절차에서 확인한다. [PR 파일럿 인수 절차](platform-pilot-acceptance.md) · [관찰 표본과 결과 집계](platform-pilot-acceptance.md#관찰-표본-등록과-집계)

## 번들 복구

| 상황 | 확인과 복구 |
| --- | --- |
| 업로드가 완료됨 | 실행의 Summary 또는 Artifacts에서 ZIP을 받고 검증용 JSON을 함께 저장한다. `kubewiser review verify --archive FILE --expect FILE`로 대조한 ZIP과 JSON을 승인된 보관 위치에 저장한다. |
| 아티팩트가 만료되거나 삭제됨 | 팀 보관 위치에서 실행 번호·시도 번호·두 Git SHA가 일치하는 ZIP을 찾는다. 파일을 받은 뒤 같은 검증 명령으로 무결성을 확인한다. |
| 작업이 취소됨 | 실행의 Summary와 Artifacts에서 업로드 완료 여부를 확인한다. 업로드 기록과 검증용 JSON을 찾았으면 해당 리비전의 ZIP을 검증한다. 완료된 ZIP이 없으면 팀 보관 위치와 현재 PR의 실행을 확인한다. |
| 워크플로의 모든 작업을 재실행함 | 재실행 전에 필요한 이전 시도의 ZIP과 검증용 JSON을 복사하고 검사 ID·SHA-256을 대조한다. GitHub에서 이전 아티팩트를 다시 받을 수 없으면 복사본을 원래 시도의 증거로 사용한다. |
| 검증할 사본이 없음 | PR의 두 SHA가 같고 GitHub에서 원래 실행을 다시 돌릴 수 있으면 재실행한다. 이미 SHA가 바뀌었거나 재실행 기간이 끝났으면 현재 PR에서 새 검토를 시작한다. 새 번들의 실행·시도 번호를 기록한다. |

보관 기간 만료나 강제 종료 후 정리가 필요하면 진행 중인 검토·전송 작업을 먼저 확인한다. `review list`의 미완성·손상·미지원 항목과 팀 보관 목록을 대조하고, 정리할 ZIP 또는 디렉터리 경로와 검토 ID를 목록에 적는다. 강제 종료로 남은 `.kubewiser-pack-*.tmp` 파일은 해당 내보내기가 종료됐는지 확인한다. 팀의 보존 기준에 따라 승인된 대상만 정리하고 대상과 결과를 기록한다.

팀이 쉘에서 보관 이력을 찾을 때는 각 번들을 검토 ID별 폴더에 풀고 `kubewiser review list --root reports --repository owner/repository --pr 17`을 사용한다. 결과의 실행·시도 번호를 원래 실행과 대조한다. GitHub의 아티팩트 다운로드에는 저장소 읽기 권한이, 재실행에는 쓰기 권한이 필요하다. [아티팩트 다운로드](https://docs.github.com/en/actions/how-tos/manage-workflow-runs/download-workflow-artifacts) · [워크플로 재실행](https://docs.github.com/en/actions/how-tos/manage-workflow-runs/re-run-workflows-and-jobs)

## 번들 및 이력

| 파일 | 용도 |
| --- | --- |
| `review.json` | 검토 ID, UTC 시각, 도구 정보, 두 Git SHA, 입력과 산출물 해시, 판정 |
| `baseline.json` | 기준안 자체 비교와 기존 게이트 판정 |
| `candidate.json` | 기준안과 후보안의 비교 및 게이트 판정 |
| `review.ko.html`, `review.en.html` | 후보안의 정책 의도, 관측, 범위와 다음 확인을 보여 주는 정적 보고서 |
| `summary.md` | PR의 두 판정에 대한 요약 |

검증된 디렉터리를 ZIP으로 보관하고, 수신한 ZIP을 다시 검증해 이력에 가져올 수 있다. 출력 위치는 기존 파일이나 폴더와 겹치지 않게 지정한다. `pack`은 기존 디렉터리에서 임시 파일을 완성한 뒤 하드 링크로 최종 ZIP을 게시한다.

```sh
kubewiser review pack --bundle reports/demo-blocked --output demo-blocked.zip
kubewiser review verify --archive demo-blocked.zip
mkdir -p imported
kubewiser review unpack --archive demo-blocked.zip --output imported/demo-blocked
kubewiser review list --root imported --format html > imported/index.html
```

`review verify`, `review pack`, `review unpack`은 파일을 읽거나 쓰는 동안 `Ctrl+C` 취소 신호를 확인한다. 취소하면 종료 코드 2와 `review canceled` 오류를 반환한다. 검증 중인 파일에서 현재 읽기나 JSON 파싱이 진행 중이면 해당 작업이 반환된 뒤 취소를 확인한다. 압축·가져오기 중 취소한 출력은 정리되며 같은 경로로 다시 실행할 수 있다. ZIP 검증에서 HTML과 요약은 나눠 읽으며 해시를 대조한다.

ZIP과 각 번들 디렉터리의 최상위에는 `review.json`과 위 다섯 파일이 있어야 한다. `unpack`은 내용을 확인한 뒤 각 파일을 쓰고, 전체 검증이 끝나면 `review.json`을 게시한다. 이력 인덱스와 번들 폴더를 함께 옮기면 상대 링크가 유지된다.

`review verify`는 번들 내부의 해시와 판정 일관성을 확인한다. `pack`이 반환하는 `archive_sha256`은 새 ZIP 전체의 해시다. GitHub에서 받을 때는 실행 Summary에 표시된 아티팩트 해시를 해당 다운로드와 대조할 수 있다. Windows에서는 `Get-FileHash`, macOS와 Linux에서는 `shasum -a 256` 또는 `sha256sum`으로 ZIP 해시를 구한다. 제작자 신원과 실행 출처는 팀이 신뢰하는 원래 Actions 실행에서 확인한다. 그 실행에서 별도로 확보한 해시와 두 커밋을 검증하려면 `review verify --archive ZIP --expect FILE`을 사용한다. [기대 실행 파일 작성](platform-pilot-acceptance.md#다운로드와-실행-정보-대조) · [GitHub 업로드 아티팩트 출력](https://github.com/actions/upload-artifact#outputs)

외부 수신자가 원본 실행에 접근하지 않고도 출처를 확인해야 한다면 ZIP에 대한 서명이나 GitHub 아티팩트 증명을 검토한다. 승인된 워크플로에서 배포할 ZIP의 해시를 증명하고, 수신자는 허용된 저장소·워크플로를 기준으로 검증한다. GitHub 증명을 사용하는 경우 저장소 지원과 `id-token: write`, `attestations: write` 부여 범위를 먼저 확인한다. [GitHub 아티팩트 증명](https://docs.github.com/en/actions/how-tos/secure-your-work/use-artifact-attestations/use-artifact-attestations)

로컬 `v1` 프로필 실행은 번들 `v1`을 생성한다. GitHub Actions 또는 `v2` 프로필은 입력 집합 SHA-256이 포함된 번들 `v2`를 생성하고, GitHub 실행인 경우 저장소, PR 번호, 실행 및 시도 번호를 기록한다. 현재 워크플로는 `review.json`의 `github.check_run_id`와 CI 요약에 검사 ID도 기록한다. 두 시도의 입력 집합 해시가 같으면 분석기에 제공한 프로필·게이트·근거 파일 바이트가 같다. 평가 시점 및 도구 버전은 각 실행의 별도 필드에서 확인한다. 새 검증 명령은 두 번들 버전을 읽는다.

### 검토 파일 형식

| 파일 | 공통 필수 항목 | 호환 범위 |
| --- | --- | --- |
| 입력 프로필 | `schema_version`, `project`, `namespace`, `before`, `after`, `gate` | v1은 각 입력의 단일 `manifest` 경로를 사용한다. v2는 각 입력에 `manifests` 목록, `manifest_directory` 디렉터리 또는 `helm`도 사용할 수 있고, 정적 매니페스트에 `rendered_with`를 기록할 수 있다. |
| 게이트 정책 | 비어 있지 않은 `required`의 워크로드와 목적지 | `fail_on`과 `exceptions`는 선택 사항이다. 게이트는 프로필과 별도 JSON이며 스키마 버전은 프로필에서 관리한다. |
| 번들의 `review.json` | 형식 버전, 프로젝트와 네임스페이스, 검토 ID, UTC 평가 시각, 두 커밋, 도구 버전·빌드 커밋, 두 판정과 종료 코드, 입력·산출물 해시 | v2는 `input_set_sha256`이 필수다. GitHub 출처를 기록하면 저장소, PR, 실행 번호, 시도 번호가 필수이며 `check_run_id`를 추가할 수 있다. 렌더링을 사용한 v2 번들에는 해당 출처가 들어간다. |

프로필과 게이트는 하나의 JSON 문서만 허용한다. 같은 객체에서 필드가 반복되면 `/required/0/destination/port`와 같이 JSON 경로를 표시한다. 이스케이프나 대소문자 차이로 같은 스키마 필드를 두 번 지정한 경우에도 오류가 된다. 프로필과 번들 메타데이터는 각각 최대 64 KiB이며 JSON 구문·값 형식 오류에는 가능한 경우 바이트 위치가 표시된다.

Summary는 기준안과 후보안의 차단을 별도 표로 표시한다. 각 표에서 차단 조건과 다음 확인 항목을 읽고, 표시된 경우 첫 선언 리소스와 파일 역할·줄 번호, 차단으로 평가된 경로에 적용된 정책을 대조한다. 디렉터리와 파일 목록은 `after.manifest.2`처럼 정렬된 역할을 사용한다. Helm 위치의 줄 번호는 렌더링한 YAML 기준이다. 전체 근거는 `baseline.json` 또는 `candidate.json`의 해당 번호 행에서 확인한다.

Summary의 **Review provenance**에서 평가 시각, 도구 버전과 빌드 커밋, 내장 네트워크 분석 규칙 버전, 프로필과 게이트 해시를 확인한다. 규칙 버전은 `baseline.json`과 `candidate.json`의 `analysis_ruleset`에도 들어간다. 검증기는 두 보고서의 규칙 버전이 일치하는지 확인하며, 이 필드가 생기기 전에 저장한 번들도 읽을 수 있다. `review diff`는 확인된 규칙 버전을 각 검토에 표시하고 두 버전이 다르면 `analysis_ruleset_changed`를 기록한다. 이전 형식의 번들은 기록된 도구 버전과 빌드 커밋으로 대조한다. GitHub Actions 실행은 링크된 시도의 체크아웃 로그에서 기준·후보 SHA를 대조한다. 로컬 실행의 SHA는 명령을 호출한 사람이 제공한 값이다. 입력 집합 해시는 같은 역할에 공급한 입력 바이트를 비교하는 값이다. 새 검토를 실행할 때마다 발급되는 검토 ID는 보고서와 해당 실행을 찾는 값이다.

| 계약 | 필수 또는 선택 항목 |
| --- | --- |
| 프로필 `v1`·`v2` | `schema_version`, 프로젝트, 네임스페이스, 두 환경, 게이트 경로가 필수다. `v2`에는 입력 목록·디렉터리·차트·외부 렌더러 기록을 지정할 수 있다. |
| 게이트 | `required`가 필수다. `fail_on`과 만료 시점이 있는 `exceptions`는 선택 항목이다. |
| 번들 `v1`·`v2` | 도구·시각·커밋·두 게이트 판정·입력과 파일 해시를 기록한다. `v2`는 입력 집합 해시와 해당되는 경우 GitHub 및 렌더링 출처를 기록한다. |
| 후보 보고서 | `review_required_path_rows`가 있는 보고서는 게이트의 필수 경로 순서를 후보 보고서 행에 연결한다. 기존 보고서는 집계 비교에 사용할 수 있다. |

프로필 예제를 수정할 때는 `review validate`로 양쪽 입력을 확인하고, 새 폴더에 실행한 뒤 `review verify`로 만든 번들을 읽는다. [합성 예제 프로필](examples/network-migration/review-profile.json)

```sh
./kubewiser review verify --bundle reports/demo-blocked
./kubewiser review list --root reports --project demo-app --status failed
./kubewiser review list --root reports --repository owner/repository --pr 17
./kubewiser review list --root reports --format html > reports/index.html
./kubewiser review list --root reports --repository owner/repository --pr 17 --limit 20 --offset 20 --format csv
# pr_base_sha와 pr_head_sha에는 PR에서 확인한 현재 기준·후보 전체 SHA를 지정한다.
./kubewiser review list --root reports --repository owner/repository --pr 17 \
  --current-head "$pr_head_sha" --current-base "$pr_base_sha"
./kubewiser review diff --before reports/previous.zip --after reports/current
```

HTML 인덱스의 링크는 인덱스와 번들을 함께 둘 때 동작한다. 이력은 최근 검토부터 표시하며 기본 20개, 최대 100개까지 반환한다. 한 조회에서 최대 2,000개의 항목을 읽고, 최대 두 개의 번들을 동시에 검증한 뒤 정렬한다. 같은 보관 목록을 여러 페이지로 볼 때 `--offset`을 사용한다. `--commit`은 기준 또는 후보 커밋, `--head`는 후보 커밋만, `--since`는 RFC 3339 평가 시점의 하한을 필터링한다. GitHub 실행 번호와 시도 번호로 같은 PR의 재실행을 구별한다. JSON과 CSV는 필터링된 결과를 같은 순서로 출력한다. JSON과 HTML에는 손상, 미완성, 미지원 버전 번들의 목록도 표시한다.

PR에서 확인한 최신 후보의 전체 SHA를 `--current-head`에 지정하면 같은 저장소·PR에서 보관한 각 후보를 `current` 또는 `other`로 표시한다. 이 옵션은 `--repository`와 `--pr`을 함께 받으며 실행·시도 번호, 평가 시각 순서와 기존 필터를 유지한다. `--head`로는 특정 후보만 조회할 수 있다. JSON의 `current_head`는 대조에 사용한 SHA이고, `head_status`는 각 행의 결과다. CSV에는 두 값이 각 행에 추가되며 HTML에서도 확인할 수 있다. 현재 후보만 찾으려면 `--head "$pr_head_sha"`를 함께 사용한다. 기준·후보 SHA는 매 조회 전에 PR에서 확인한다. `gh api repos/OWNER/REPO/pulls/NUMBER --jq '[.base.sha, .head.sha] | @tsv'`는 기준 SHA와 후보 SHA를 이 순서로 출력한다. [GitHub PR 조회 API](https://docs.github.com/en/rest/pulls/pulls#get-a-pull-request)

`--current-base`를 `--current-head`와 함께 사용하면 `revision_status`가 두 커밋을 모두 대조한다. `current`는 두 커밋 일치, `other_base`는 기준만 다름, `other_head`는 후보만 다름, `other_base_and_head`는 둘 다 다름을 뜻한다. CSV에는 `current_base`와 `revision_status`가 끝에 추가된다. HTML은 두 SHA와, 번들에 기록된 경우 같은 실행·시도 안의 검사 ID도 표시한다.

후보안이 차단되면 JSON의 `candidate_finding`과 HTML 인덱스에 첫 차단 행, 조건 ID와 다음 확인 항목이 표시된다. 링크는 국문 보고서의 해당 행을 열며, 행 링크가 없는 예전 보고서는 전체 HTML로 연결한다. 다른 후보 차단은 상세 보고서의 **차단 판정**에서 확인한다. 기준안에 차단이 있으면 `baseline_report`와 **기준안 차단 근거**가 `baseline.json`으로 연결된다. 링크는 이력 폴더와 번들을 함께 옮긴 뒤에도 사용할 수 있다.

`review diff`는 입력으로 받은 ZIP과 디렉터리를 각각 검증한 뒤 후보 판정을 비교한다. 같은 프로젝트·네임스페이스에서 동일한 게이트 바이트와 경로 인덱스가 확인되면 신규·유지·해결 차단을 필수 경로 순서로 표시한다. `policy_path`는 게이트의 `required` 목록에서 1부터 세는 번호다. `before_row`와 `after_row`는 두 `candidate.json`에서 확인할 행이다. 오래된 번들이나 게이트가 다른 번들은 집계와 제한 사유를 표시한다. 프로필, 기준 커밋, 분석 도구 변경은 비교 결과에 표시한다.

`baseline_reuse`는 두 검증된 번들의 기준안 재사용 조건을 대조한다. 저장소와 프로젝트·네임스페이스, 기준 SHA, 도구 버전·빌드 커밋, UTC 게이트 평가일, 기준 보고서 SHA-256이 같아야 `compatible`이 된다. 프로필·게이트 및 `before.*` 역할의 입력 해시와 기준 Helm·외부 렌더링 출처도 비교한다. `recheck`이면 `reasons`와 `changed_inputs`에서 바뀌거나 확인이 필요한 항목을 찾는다. 후보 커밋과 후보 입력만 바뀌면 기준안 조건에 영향이 없다.

이 판정은 번들에 기록된 출처를 대조한 결과다. 실제 실행의 출처는 신뢰하는 Actions 실행에서 확인한다. `review run`은 매 검토의 기준 판정을 계산한다.

## 반복 검토가 필요한 팀

| PR 프로필 | 기존 NetworkReview |
| --- | --- |
| `before`, `after` | `currentConfigMap`, `targetConfigMap`의 `manifest.yaml` |
| `flows`, `flow_capture` | 각각 `flows.jsonl`, `flow-capture.json` |
| `policy_inventory_complete` | `currentPolicyInventory`, `targetPolicyInventory` |
| `gate` | `gateConfigMap`의 `gate.json` |

팀이 동일한 입력을 반복 분석할 때 선택형 Operator를 사용한다. 샘플 상태로 로컬 조회를 확인할 수 있다. 실제 배포를 운영하는 팀은 `kubectl -n demo get networkreview demo-app -o json > status.json`으로 저장한 JSON을 같은 명령으로 요약한다. `ready`는 분석 완료를 뜻한다. 게이트를 적용한 경우 `gate_blocking`에서 차단 건수를 확인한다. `pending`, `stale`, `missing_evidence`, `failed` 상태는 현재 세대의 분석을 기다리거나 입력과 오류를 확인해야 함을 뜻한다. [Operator 설치와 OpenShift User Workload Monitoring](operator.md)

```sh
./kubewiser review operator --input docs/examples/network-migration/operator-status.json
```

저장 상태 요약에서 `last_attempt`, `last_success`와 사용 가능한 입력의 `*_resource_version`을 읽을 수 있다. 같은 세대에서 ConfigMap을 교체한 사례는 새 시도 시각과 리소스 버전으로 구별한다. PR과 클러스터에서 같은 변경을 검토한 경우 PR의 검토 ID·커밋·입력 해시를 이 요약과 함께 기록한다. [Operator 운영과 저장 상태](operator.md)

[12단계 120개 작업과 인수 기준](platform-pilot-plan.md)
