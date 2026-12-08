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

### 입력 프로필

`schema_version`은 `v1`이다. `project`와 `namespace`는 각각 소문자 DNS 레이블을 쓴다. `before.manifest`와 `after.manifest`는 각 체크아웃에서 찾는다. 한 파일에 여러 YAML 문서를 넣을 수 있다. 선택 필드 `flows`는 저장한 Hubble JSONL, `flow_capture`는 그 수집 범위를 기록한 JSON이다. `gate`는 프로필이 들어 있는 디렉터리를 기준으로 찾는다. 경로는 슬래시로 구분한 상대경로를 사용한다. 실제로 대상의 정책 목록을 빠짐없이 제공했을 때 해당 입력의 `policy_inventory_complete`를 켠다.

공유 파일에는 주소 별칭과 판정, 근거 위치가 남는다. 리소스 이름·네임스페이스·환경 변수 키와 같은 분석에 필요한 식별자도 남으므로 민감한 이름과 접근 권한을 배포 전에 확인한다. 분석에 사용한 로컬 입력 바이트의 SHA-256을 기록한다. 직접 실행할 때는 사용자가 전달한 커밋 SHA를 기록하고, CI에서는 두 체크아웃의 SHA를 확인한다. [검토와 수집 범위](network-review.md)

## PR에 적용

기준 브랜치에 리뷰 프로필과 게이트 정책을 먼저 넣는다. 아래 파일을 호출 저장소의 `.github/workflows`에 두고 예시의 `KUBEWISER_COMMIT_SHA`를 이 기능이 포함된 신뢰된 Kubewiser의 전체 커밋 SHA로 바꾼다. 재사용 워크플로가 그 커밋의 소스로 분석기를 빌드한다. 이 예제는 GitHub.com의 `pull_request` 이벤트를 사용한다.

```yaml
name: Network change review
on:
  pull_request:
permissions:
  contents: read
jobs:
  network-review:
    uses: uknowpro/kubewiser/.github/workflows/workload-review.yml@KUBEWISER_COMMIT_SHA
    with:
      profile: docs/examples/network-migration/review-profile.json
      mode: observe
```

`observe`에서는 정책 차단도 검토 결과로 기록하고, 실행 오류는 검사 실패로 처리한다. 기준안과 예상 차단안이 각각 의도대로 평가되고 팀이 파일럿 산출물을 확인한 뒤 `block`과 브랜치의 필수 검사를 구성한다. 정책·프로필·호출 워크플로 변경은 코드 소유자 검토를 받도록 지정한다. 기준 브랜치에 반영된 정책 변경은 다음 검토부터 사용한다. 이 예제는 PR의 기준·후보 커밋을 비교하며 병합 큐를 사용하는 저장소는 별도 `merge_group` 검사가 필요하다. [GitHub 재사용 워크플로](https://docs.github.com/en/actions/how-tos/reuse-automations/reuse-workflows) · [GitHub 필수 워크플로 규칙](https://docs.github.com/en/enterprise-cloud@latest/repositories/configuring-branches-and-merges-in-your-repository/managing-rulesets/available-rules-for-rulesets)

검토가 끝나면 실행의 Summary에서 두 게이트를, Artifacts에서 `kubewiser-network-review`를 확인한다. 관찰·차단 모드 모두 완성된 번들을 업로드하고 보존일은 14일이다. 팀의 장기 보관이 필요하면 접근 권한을 설정한 저장소에 ZIP을 내려받아 보관한다.

## 번들 및 이력

| 파일 | 용도 |
| --- | --- |
| `review.json` | 검토 ID, UTC 시각, 도구 정보, 두 Git SHA, 입력과 산출물 해시, 판정 |
| `baseline.json` | 기준안 자체 비교와 기존 게이트 판정 |
| `candidate.json` | 기준안과 후보안의 비교 및 게이트 판정 |
| `review.ko.html`, `review.en.html` | 후보안의 정책 의도, 관측, 범위와 다음 확인을 보여 주는 정적 보고서 |
| `summary.md` | PR의 두 판정에 대한 요약 |

받은 ZIP은 검토마다 별도 하위 디렉터리에 푼다. 각 하위 디렉터리에 `review.json`과 위 다섯 파일이 있어야 한다. 번들 검증은 파일 무결성과 판정 일관성을 확인한다. 제작자 신원은 GitHub 실행 등 원래 배포 경로에서 확인한다. 팀이 신뢰하는 실행의 번들을 열고 공유한다.

```sh
./kubewiser review verify --bundle reports/demo-blocked
./kubewiser review list --root reports --project demo-app --status failed
./kubewiser review list --root reports --format html > reports/index.html
```

HTML 인덱스의 링크는 인덱스와 번들을 함께 둘 때 동작한다. 이력은 최근 검토부터 표시하며 기본 20개, 최대 100개까지 반환한다. 완성 표시 없는 디렉터리는 제외하고, 손상된 번들은 따로 표시한다.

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

[12단계 120개 작업과 인수 기준](platform-pilot-plan.md)
