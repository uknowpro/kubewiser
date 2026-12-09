# Kubewiser PR 파일럿 인수

실제 GitHub PR에서 정해진 게이트를 사용하고, 세 가지 결과와 리뷰어의 보고서 접근을 확인한다. 파일럿 운영자는 [PR 적용 가이드](platform-pilot.md)에 따라 승인된 저장소의 기준 브랜치에 프로필과 게이트를 둔다. 합성 입력으로 검증할 때는 기준 브랜치에서 예제의 `before.yaml`을 `after.yaml`에도 복사해 두고, 같은 기준 커밋에서 후보 세 개를 각각 만든다. 파일 경로는 프로필과 동일하게 유지한다. [합성 입력 폴더](examples/network-migration/)

| 케이스 | 후보의 `after.yaml` | 예상 게이트와 실행 결론 | 보고서에서 확인할 항목 |
| --- | --- | --- | --- |
| 통과 | 기준 파일 끝에 YAML 주석 한 줄을 추가 | 관찰·차단 모드 성공 | 두 게이트 통과, 서로 다른 기준·후보 SHA가 PR과 번들에 일치 |
| 새 정책으로 필수 경로 차단 | 예제 폴더의 원래 `after.yaml`로 교체 | 관찰 모드 성공, 차단 모드 실패 | 후보안에서 차단 1건과 새 차단 경로, 두 검사에서 각 ZIP 다운로드 |
| 후보 매니페스트 누락 또는 오류 | 후보에서 파일을 삭제하거나 잘못된 YAML로 변경 | 관찰·차단 모드 실행 실패 | 입력 오류 메시지, 완성 아티팩트 미등록 |

## 같은 후보로 두 모드 검증

[인수용 호출 예제](examples/network-migration/github-pr-acceptance-workflow.yml)를 승인된 저장소의 `.github/workflows/network-review-acceptance.yml`로 복사한다. `KUBEWISER_COMMIT_SHA`를 그 저장소에서 접근할 수 있는 엔진의 전체 커밋 SHA로 바꾸고, 기준 브랜치에 예제 YAML과 프로필을 준비한다. 한 실행에서 `observe`와 `block` 검사가 같은 엔진·프로필을 사용한다. 한 검사가 실패해도 다른 검사는 계속 실행된다. 관찰 모드만 상시 실행하려면 [파일럿 호출 예제](examples/network-migration/github-pr-workflow.yml)를 사용한다. [GitHub 재사용 워크플로 매트릭스](https://docs.github.com/en/actions/how-tos/reuse-automations/reuse-workflows#using-a-matrix-strategy-with-a-reusable-workflow)

각 후보 PR에서 두 검사의 기준·후보 SHA, 모드, 결론, Summary의 아티팩트 이름을 대조한다. 동일한 실행·시도에서 생성한 ZIP도 검사 ID별로 따로 내려받을 수 있다. 각 검사의 검증용 JSON을 사용해 ZIP을 검증하고, 같은 실행의 다른 검사 ZIP으로 바꾸면 해시 불일치가 나오는지 확인한다.

새 커밋으로 진행 중인 검사를 교체할 때는 이전 실행 번호와 후보 SHA를 먼저 기록한다. 새 커밋의 실행에서 이전 실행의 취소, 최신 두 검사와 각각의 ZIP을 대조한다. 이전 실행을 수동 재실행하는 시험에서는 현재 실행이 계속 진행되고 이전 SHA는 최신성 확인에서 거부되는지 확인한다. 재실행 전에 취소된 검사의 ZIP과 검증용 JSON을 저장하고 원래 SHA와 검사 ID로 검증한다. 이전 시도의 아티팩트 링크가 끊겨도 보관본을 같은 근거로 대조한다.

## 실행별 증거

- PR 링크와 기준·후보 커밋 SHA를 기록한다.
- 고정된 재사용 워크플로 커밋과 기준 브랜치의 프로필 경로를 확인한다.
- 승인된 공개 fork PR에서 후보 체크아웃 로그의 SHA를 PR 후보 및 `review.json`의 `after_ref`와 대조한다. 동일한 기준 정책과 후보 SHA로 관찰·차단 검사를 기록한다. GitHub의 fork 실행 승인 여부와 승인 후 검사 시작 시각도 기록한다. [GitHub fork PR 이벤트](https://docs.github.com/en/actions/reference/workflows-and-actions/events-that-trigger-workflows#pull_request)
- Actions 실행·시도와 검사 ID, 최종 검사 결과, 아티팩트 이름, 번들의 검토 ID와 해시를 기록한다.
- 후보가 프로필이나 게이트를 수정한 경우에도 실행이 기준 정책을 사용했는지 대조한다. 실행 Summary의 **Review provenance**와 검증 명령이 출력한 `review.json`의 `inputs`에서 `profile`과 `gate` 해시를 찾는다. 같은 기준 SHA로 체크아웃한 두 파일의 실제 바이트를 `sha256sum`, `shasum -a 256` 또는 `Get-FileHash`로 계산해 대조한다. 다음 PR에서 기준 파일이 바뀌면 새 기준 SHA와 새 해시를 기록한다.
- Summary의 도구 버전, 빌드 커밋과 UTC 평가 시각을 `review.json`과 대조한다. **Network review ruleset**은 `baseline.json`과 `candidate.json`의 `analysis_ruleset`과 대조한다. 적용한 프로젝트 정책은 게이트 해시와 후보 보고서의 조건 ID로 찾는다. [게이트 조건 식별자](platform-pilot.md#게이트-조건-식별자)
- 실행 Summary에서 차단 행의 선언 리소스, 근거 위치, 차단으로 평가된 경로에 적용된 정책과 다음 확인 항목을 찾는다. 후보안의 국문·영문 HTML에서 해당 행을 열고 `candidate.json`의 근거와 대조한다. 기준안 차단은 `baseline.json`의 같은 번호 행에서 확인한다.
- 새 후보 커밋, 기준 브랜치 변경, 과거 실행의 재시도를 각각 확인한다. 업로드 뒤 PR 리비전이 바뀌면 이전 실행의 Summary에 리비전 확인 실패가 표시되고 검사도 실패한다. 앞서 업로드된 ZIP의 링크와 검증용 JSON은 같은 Summary에서 확인할 수 있다. 이 ZIP은 기록된 두 SHA의 근거로 사용한다. 최신 실행의 Summary에서 검증용 JSON의 기준·후보 SHA와 실제 PR을 대조한다. 내려받은 번들을 같은 폴더에 풀고 `review list --root DIR --repository OWNER/REPO --pr NUMBER --current-head HEAD_SHA --current-base BASE_SHA`로 조회한다. 현재 리비전으로 표시된 행의 실행·시도·검사 ID를 GitHub 기록과 대조한다. 이전 후보를 더 늦게 재실행했거나 후보 SHA가 그대로인 동안 기준 브랜치가 전진한 경우에도 해당 행이 현재 리비전에서 제외되는지 확인한다.
- 예외가 적용된 실행은 Summary의 **Accepted gate exceptions** 표에서 기준·후보별 행 번호, 적용 조건과 UTC 시작·만료일을 확인한다. 후보의 두 언어 HTML에서 **적용된 게이트 예외** 또는 **Accepted gate exceptions**의 링크를 열고 `candidate.json`의 `accepted_exception` 판정과 대조한다. 예외 승인 기록은 정책 담당자가 관리하는 원본에서 확인한다.
- 승인된 리뷰어가 원래 Actions 실행에서 ZIP을 내려받는다. 별도 PC에서 실행 요약의 검증용 JSON을 지정해 `review unpack --expect`를 실행한 뒤 국문·영문 HTML을 연다. [다운로드와 실행 정보 대조](#다운로드와-실행-정보-대조)
- 체크아웃에 실패한 실행에서 실패한 쪽과 SHA를 확인한다. 취소 후 업로드 완료 여부와 보관 사본에서 복구하는 경로를 확인한다. [번들 복구](platform-pilot.md#번들-복구)
- 권한이 없는 계정에서의 작업 및 다운로드 결과를 저장소 공개 범위와 대조한다. 공개 저장소에서는 공개 범위에 맞는 결과만 공유한다.

Windows에서 줄바꿈이 변환된 체크아웃은 같은 커밋에서도 파일 해시가 달라질 수 있다. 호스팅 기록을 재현할 때는 기준·후보 SHA에서 입력을 아카이브로 내보내고, 압축을 푼 파일의 바이트를 번들과 대조한다. 아래는 합성 입력 폴더의 예시다.

```sh
git -c core.autocrlf=false -c core.eol=lf archive --format=zip \
  --output=review-base.zip "$BASE_SHA" -- docs/examples/network-migration
git -c core.autocrlf=false -c core.eol=lf archive --format=zip \
  --output=review-head.zip "$HEAD_SHA" -- docs/examples/network-migration
```

## 정책 변경 PR 인수

검토할 정책 변경이 기존 워크로드 판정에 미치는 영향을 보려면 기준·후보 커밋에서 내보낸 입력과 원래 검토 ZIP을 준비한다. 기준 브랜치의 프로필과 게이트를 사용하고, 검토 중인 게이트 파일은 그 변경 PR의 후보 커밋에서 따로 꺼낸다.

```sh
kubewiser review preview-gate \
  --profile review-base/docs/examples/network-migration/review-profile.json \
  --before-root review-base --after-root review-head \
  --proposed-gate proposed-gate.json \
  --review pr-review.zip --expect pr-review-expected.json > policy-preview.json
```

입력 SHA-256과 원래 ZIP의 검증이 끝나면 두 정책을 ZIP에 기록된 UTC 평가 시각에 적용한다. `reference.current_gate_comparison`의 `matches`는 전체 판정과 필수 경로별 조건·결정·예외 시각이 일치했음을 뜻한다. `outcome_only`는 필수 경로 인덱스가 부족해 전체 판정만 대조한 경우다. `outcome_changed`와 `decisions_changed`는 다시 평가한 결과에 차이가 있는 경우다. 당시와 현재의 분석 규칙 및 빌드 출처는 각각 `reference.review`와 최상위 필드에서 확인한다.

변경 PR의 검토 기록에 원래 PR·검사 링크, 두 정책 해시, `changes`와 `exception_changes`를 확인한 결과를 남긴다. 승인 기록에는 제안 정책을 확인한 커밋의 SHA와 검토 책임자를 연결한다. 원본 ZIP과 미리보기 JSON은 팀 보관 절차에 따라 함께 보관한다. [다운로드와 실행 정보 대조](#다운로드와-실행-정보-대조) · [미리보기 사용법](platform-pilot.md#입력-프로필)

## 관찰 표본 등록과 집계

관찰 기간과 승인 담당자를 정하고, 검토 전에 통과·차단·실행 오류를 기대하는 대표 표본을 계획 파일에 등록한다. PR 번호를 알고 있으면 표본에 함께 기록한다. 아래 예제의 프로젝트, 저장소, 날짜와 PR 번호는 실제 파일럿 값으로 바꾼다.

`observation-plan.json` 예제

```json
{
  "schema_version": "v1",
  "project": "demo-app",
  "repository": "owner/repo",
  "starts_at": "2026-12-01T00:00:00Z",
  "ends_at": "2026-12-15T00:00:00Z",
  "cases": [
    {"id": "unchanged", "expected": "passed", "pull_request": 17, "mode": "observe"},
    {"id": "unchanged-block", "expected": "passed", "pull_request": 17, "mode": "block"},
    {"id": "policy-deny", "expected": "blocked", "pull_request": 18, "mode": "observe"},
    {"id": "policy-deny-block", "expected": "blocked", "pull_request": 18, "mode": "block"},
    {"id": "invalid-yaml", "expected": "execution_error", "pull_request": 19, "mode": "observe"},
    {"id": "invalid-yaml-block", "expected": "execution_error", "pull_request": 19, "mode": "block"},
    {"id": "planned-cancel", "expected": "execution_error", "pull_request": 20, "mode": "observe", "check_conclusion": "cancelled"}
  ]
}
```

먼저 계획만 확인하고, 실행별 증거를 수집한 뒤 같은 계획으로 집계한다.

```sh
kubewiser review observe --plan observation-plan.json
kubewiser review observe --plan observation-plan.json --results evidence/observation-results.json
```

`evidence/observation-results.json` 예제

```json
{
  "schema_version": "v1",
  "cases": [
    {
      "id": "unchanged",
      "bundle": "pr-17.zip",
      "check": {"mode": "observe", "conclusion": "success"},
      "pr_opened_at": "2026-12-08T09:00:00Z",
      "result_available_at": "2026-12-08T09:02:00Z",
      "artifact_search_started_at": "2026-12-08T09:05:00Z",
      "artifact_opened_at": "2026-12-08T09:05:08Z"
    },
    {"id": "unchanged-block", "bundle": "pr-17-block", "check": {"mode": "block", "conclusion": "success"}},
    {"id": "policy-deny", "bundle": "pr-18", "check": {"mode": "observe", "conclusion": "success"}},
    {"id": "policy-deny-block", "bundle": "pr-18-block", "check": {"mode": "block", "conclusion": "failure"}},
    {
      "id": "invalid-yaml",
      "check": {"mode": "observe", "conclusion": "failure"},
      "assessment": {"category": "configuration", "reference": "PILOT-19"},
      "failure": {
        "kind": "input",
        "at": "2026-12-08T09:10:00Z",
        "github": {"repository": "owner/repo", "pull_request": 19, "run_id": 103, "run_attempt": 1}
      }
    },
    {
      "id": "invalid-yaml-block",
      "check": {"mode": "block", "conclusion": "failure"},
      "failure": {
        "kind": "input",
        "at": "2026-12-08T09:10:00Z",
        "github": {"repository": "owner/repo", "pull_request": 19, "run_id": 106, "run_attempt": 1}
      }
    },
    {
      "id": "planned-cancel",
      "check": {"mode": "observe", "conclusion": "cancelled"},
      "failure": {
        "kind": "canceled",
        "at": "2026-12-08T09:11:00Z",
        "github": {"repository": "owner/repo", "pull_request": 20, "run_id": 107, "run_attempt": 1}
      }
    }
  ]
}
```

계획 표본의 `mode`는 선택 항목이다. 지정하면 통과는 두 모드에서 검사 성공을 기대하고, 정책 차단은 관찰 모드에서 성공, 차단 모드에서 실패를 기대한다. 실행 오류 사례는 기본적으로 검사 실패를 기대한다. 취소나 시간 초과를 시험하기로 한 표본은 `mode`와 함께 `check_conclusion`에 `cancelled` 또는 `timed_out`처럼 예상하는 최종 검사 결론을 지정한다. GitHub에서 다른 결론이 오면 `check_mismatches`가 증가한다. 예상한 실행 오류와 검사 결론이 일치해도 `execution_errors`에는 해당 오류가 집계된다. 결과에는 해당 실행 시도의 Kubewiser 작업에서 확인한 실제 `check.mode`와 최종 `check.conclusion`을 기록한다. 이 값은 작업 설정과 GitHub의 결론을 대조해 옮긴다. 집계에 `planned_check`, `observed_check`, `check_expectation`이 표시되며 계획과 다른 검사 수는 `check_mismatches`로 확인한다. 실행이 완료됐고 검증된 번들과 기록한 모드가 있으면 실제 게이트에서 기대되는 결론을 `expected_check_conclusion`에 표시한다. 그 값이 GitHub 검사 결론과 다르면 해당 표본의 `check_gate_mismatch`에 표시하고 `check_gate_mismatches`에 집계한다. [GitHub 검사 결론](https://docs.github.com/en/rest/checks/runs#get-a-check-run)

`bundle`은 결과 파일이 있는 폴더 아래의 ZIP 또는 번들 디렉터리다. 명령이 번들을 검증하고 프로젝트, 계획에 기록한 저장소와 PR 번호, 관찰 기간을 대조한다. 시작 시각은 포함하고 종료 시각은 제외한다. 수집 전인 표본은 `pending`으로 남는다. 같은 GitHub 실행·시도의 여러 검사는 서로 다른 `check_run_id`로 등록한다. 같은 번들이나 검사 ID가 반복되면 오류가 된다. 계획과 결과 파일의 SHA-256을 집계에 남긴다. 각 파일은 64 KiB까지 읽으며 한 JSON 객체의 필드를 반복하면 해당 위치를 오류로 표시한다.

GitHub에서 내려받은 ZIP을 집계하는 표본에는 별도로 확보한 실행 요약 JSON을 `archive_expectation`에 지정할 수 있다. 예를 들어 `{"id":"unchanged","bundle":"pr-17.zip","archive_expectation":"pr-17-expected.json","check":{"mode":"observe","conclusion":"success"}}` 형태로 등록한다. 두 경로는 결과 파일의 폴더를 기준으로 작성한다. 명령은 파일럿 계획과 함께 ZIP 해시와 GitHub 실행 정보를 대조한다. 일치하면 표본에 `archive_sha256`과 검사 ID를 기록한다. 새 번들의 `github.check_run_id`, 검증 JSON의 `check_run_id`, 표본에 명시한 ID는 함께 제공된 경우 모두 일치해야 한다. 번들에 검사 ID가 있으면 검증 JSON을 사용하지 않는 표본에도 해당 ID가 기록된다. 실행 실패나 검사 ID가 없는 기존 번들을 등록할 때는 GitHub 작업에서 확인한 ID를 표본에 직접 넣을 수 있다. [다운로드와 실행 정보 대조](#다운로드와-실행-정보-대조)

출력은 검토 통과·차단, 실행 오류, 예상과 다른 결과, 근거 부족, 예상 밖 네트워크 차단, 적용된 예외를 표본별로 구분한다. 예상 밖 네트워크 차단은 팀이 오탐 여부를 검토할 대상이다. 한 표본에 근거 부족과 네트워크 차단이 함께 있을 수 있다. 기록한 시각이 있으면 결과가 보이기까지 걸린 시간과 번들을 찾는 데 걸린 시간을 초로 표시한다. `pr_to_result_timing`과 `artifact_search_timing`에는 각각 측정한 표본 수, 중앙값, 최댓값이 표시된다. 시간이 기록된 실행 오류는 결과 시간 집계에 포함된다. PR을 연 시각은 표본 결과의 시각과 같거나 그 이전이어야 한다. 결과를 확인한 시각은 표본 결과의 시각과 같거나 그 이후여야 한다. 실패 분류와 시각은 팀이 실제 실행 기록에서 옮긴 값이다. 종료 코드 0은 집계가 완료됐다는 뜻이다.

ZIP을 저장한 뒤 후보 커밋 변경으로 실행이 실패하거나 검사 작업이 취소될 수 있다. 같은 표본에 `bundle`과 `failure`를 함께 기록할 수 있다. 저장소·PR·실행·시도는 서로 일치해야 한다. 실패 기록의 `github.check_run_id` 또는 표본의 `check_run_id`를 번들의 검사 ID 또는 검증된 ZIP 기대값의 검사 ID와 대조한다. 평가를 끝낸 뒤 발생한 실패의 시각을 `failure.at`에 기록한다. GitHub 작업의 초 단위 시각이 평가 시각과 같은 초인 경우 허용한다. 실패 유형은 `checkout`, `input`, `revision`(후보 커밋 변경), `timeout`, `canceled`, `upload`, `other`다. 체크아웃·입력 실패는 완료된 번들과 함께 등록할 수 없다. 제공된 검사 결론이 성공이면 두 증거가 상충한다.

번들이 포함된 실패는 `execution_errors`와 `execution_errors_with_bundle`에 집계된다. ZIP의 정책 판정과 근거는 표본에 남는다. 통과·차단·근거 부족·예외의 전체 집계와 게이트 대비 검사 결론의 불일치 집계는 완료된 검토 결과를 센다. 정상 표본에서 번들 검색은 결과 확인 이후에 시작한다. 실패 표본의 번들 검색은 저장된 평가 이후라면 검사 실패가 확정되기 전에 시작할 수 있다.

팀이 원인을 확인한 뒤 선택 항목인 `assessment`에 원인 분류(`category`)와 추적 번호 또는 검토 기록(`reference`)을 넣는다. 분류는 `tool`(도구 결함), `configuration`(설정), `evidence`(근거 데이터), `operations`(운영 절차)다. 통과를 예상했으나 실제 차단된 표본을 팀이 오탐으로 판정했으면 같은 항목에 `confirmed_false_positive: true`를 기록한다. `confirmed_false_positives`는 팀이 확인한 오탐만 세며 자동 판정과 집계도 함께 유지한다. `assessment_counts`에서 원인별 표본 수를 확인한다.

`review_inputs`에는 검증된 번들의 프로필·게이트와 제공된 Hubble 수집 범위 파일의 역할·SHA-256이 표시된다. v2 번들은 `input_set_sha256`으로 전체 입력 집합도 비교할 수 있다. 프로필·게이트·수집 범위가 바뀌면 이전 집계를 보관하고 같은 계획에서 해당 표본을 재평가한 뒤 바뀐 역할과 새 시도 번호를 기록한다.

관찰 JSON 예제를 갱신할 때는 합성 표본의 계획과 결과를 각각 파일로 저장한다. `kubewiser review observe --plan observation-plan.json`으로 계획을 읽고, 두 번째 명령의 출력을 새 보고서 예제의 원본으로 사용한다. 실제 보고서에서 계획과 결과의 해시, 각 표본의 `actual`·`check_expectation`, 집계 건수를 확인한다. 문서에는 실제 팀의 입력이나 저장소 식별자가 포함되지 않은 합성 출력만 인용한다.

```sh
kubewiser review observe --plan observation-plan.json --results evidence/observation-results.json > observation-report.json
```

계획과 결과 JSON을 변경한 뒤 아래 회귀를 실행한다. 회귀는 두 종류의 판정으로 번들 네 개를 생성하고 ZIP과 디렉터리를 함께 읽는다.

```sh
go test -count=1 ./internal/cli -run '^TestReviewPilotObservationDocumentation$'
```

### GitHub API 시각으로 집계

관찰 결과의 각 표본에 `github_timing`을 지정하면 저장한 PR과 완료된 검사 작업의 JSON으로 자동 시간을 계산한다. 두 경로는 관찰 결과 파일이 있는 디렉터리를 기준으로 지정한다.

```json
"github_timing": {
  "pull_request": "pr.json",
  "job": "job.json"
}
```

`REPOSITORY`, `PR`, `RUN_ID`, `ATTEMPT`, `CHECK_ID`에 인수 대상의 값을 넣는다. 저장한 PR의 현재 후보 SHA는 실행 당시와 다를 수 있으므로 검사 작업의 후보 SHA를 번들과 대조한다. ZIP에 검사 ID가 없으면 검증된 ZIP 기대 기록의 `check_run_id`가 필요하다.

```sh
gh api "repos/$REPOSITORY/pulls/$PR" \
  --jq '{number, created_at, base: {repo: {full_name: .base.repo.full_name}}}' > pr.json
gh api "repos/$REPOSITORY/actions/runs/$RUN_ID/attempts/$ATTEMPT/jobs" --paginate \
  --jq ".jobs[] | select(.id == $CHECK_ID) | {id, run_id, run_attempt, run_url, check_run_url, head_sha, status, conclusion, created_at, started_at, completed_at}" > job.json
```

`github_pr_to_completed_check_timing`은 PR 생성부터 해당 검사 완료까지, `github_job_queue_timing`은 작업 생성부터 시작까지, `github_job_run_timing`은 작업 시작부터 완료까지의 시간이다. 각 항목에 표본 수, 중앙값, 최댓값을 초로 표시한다. 표본의 `github_timing`에는 두 JSON의 SHA-256과 검사 결론 및 원래 시각이 남는다. 재실행의 PR 기준 시각은 최초 PR 생성 시각이다. 리뷰어가 실제 결과를 확인하거나 번들을 찾는 데 걸린 시간은 기존 수동 필드로 기록한다. [GitHub PR 조회](https://docs.github.com/en/rest/pulls/pulls#get-a-pull-request) · [실행 시도별 작업 조회](https://docs.github.com/en/rest/actions/workflow-jobs#list-jobs-for-a-workflow-run-attempt)

## 다운로드와 실행 정보 대조

GitHub에서 검토할 PR과 Actions 실행 시도를 연다. 해당 검사의 **Download the verified bundle** 섹션에서 JSON을 복사해 `expected-review.json`에 저장한다. 파일의 기준·후보 SHA, 저장소, PR 번호, 실행·시도 번호와 `check_run_id`를 열린 PR 및 검사와 대조한다. 아래 `v2` 검증 파일은 검사 ID와 해당 ZIP의 해시를 함께 기록한다. 기존 `v1` 검증 파일에는 ZIP 해시와 실행 정보가 들어간다. 재사용 워크플로의 고정 커밋도 확인하려면 `tool_commit`을 기록한다. [GitHub 아티팩트 해시](https://docs.github.com/en/actions/tutorials/store-and-share-data#validating-artifacts)

```json
{
  "schema_version": "v2",
  "archive_sha256": "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
  "check_run_id": 51001,
  "before_ref": "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
  "after_ref": "cccccccccccccccccccccccccccccccccccccccc",
  "tool_commit": "dddddddddddddddddddddddddddddddddddddddd",
  "github": {"repository": "owner/repo", "pull_request": 17, "run_id": 103, "run_attempt": 2}
}
```

```sh
kubewiser review unpack --archive downloaded-review.zip --expect expected-review.json --output verified-review
```

출력 폴더가 완성되면 그 안의 `review.ko.html`과 `review.en.html`을 연다. 검증 결과만 읽으려면 같은 파일에 `review verify --archive downloaded-review.zip --expect expected-review.json`을 사용한다.

두 명령은 ZIP 임시 사본의 SHA-256과 내부 번들을 검증하고 기대 실행 정보와 `review.json`을 대조한다. `review unpack`은 검증에 사용한 사본에서 보고서를 풀고, 검증이 끝나면 `review.json`을 완료 표시로 저장한다. 새 번들에서는 ZIP 해시가 일치해도 검증 JSON의 검사 ID가 `github.check_run_id`와 다르면 실패한다. 기존 번들에 검사 ID가 없으면 ZIP 해시와 당시 기록된 실행 정보로 검증한다. 성공하면 기존 검증 명령과 같은 메타데이터를 출력한다. 임시 사본을 만들 수 있는 여유 공간이 필요하다. 기대 파일은 원래 실행에서 확보한 값으로 작성하고 ZIP은 다시 압축하기 전에 대조한다. 실행 출처를 외부 수신자가 원본 GitHub 실행 없이 확인해야 한다면 아티팩트 증명을 검토한다. [GitHub 아티팩트 증명](https://docs.github.com/en/actions/how-tos/secure-your-work/use-artifact-attestations/use-artifact-attestations)

## 관찰 모드에서 차단 모드로 전환

리뷰어가 위의 세 가지 결과를 구별하고 미해결 기준안 차단의 담당자와 조치를 확인하면 필수 검사 이름과 관리 담당자를 정한다. 기준이나 후보 SHA가 바뀌면 현재 PR 상태로 새 실행을 만든다. SHA가 같고 일시 오류로 중단됐다면 기존 실행을 재시도한다. 전환 전에는 집계에서 예상과 다른 판정·검사 결론, 실행 오류, 근거가 부족한 사례를 확인한다. 사전에 계획한 취소와 시간 초과는 해당 시험 기록과 대조한다. 실제 게이트와 검사 결론이 어긋났으면 해당 작업의 모드·결론·실패 단계를 확인한다. 두 시간 집계의 표본 수를 확인하고 기존 기준안 차단의 담당자와 조치 시점을 기록한다.

운영 중 예상 밖 실패가 생기면 지정한 담당자가 호출 워크플로의 `observe` 검사를 준비한다. 새 리비전에서 관찰 검사를 실행한 뒤 GitHub에 게시된 전체 이름과 앱을 확인해 대상 브랜치의 필수 검사에 반영한다. 관찰 검사 필수 여부와 변경 전후 병합 상태도 확인한다. 이전 차단 실행의 재시도는 이전 리비전에 연결되므로 새 실행과 구별한다. 새 실행에서 검사 성공과 차단 내역 보존을 확인하고 이전·이후 실행 링크를 기록한다. [GitHub 워크플로 재실행 리비전](https://docs.github.com/en/actions/how-tos/manage-workflow-runs/re-run-workflows-and-jobs)

전환 기록에는 사용한 관찰 집계의 계획·결과 해시, 남은 기준안 차단의 담당자와 조치일, 전환 승인자와 복귀 담당자를 남긴다. 파일럿 종료 시 `assessment_counts`와 각 표본의 근거 번호를 확인해 소유자와 후속 순서를 정한다.

## 보고서 키보드 확인

빈 네트워크 비교, 근거 부족으로 차단된 비교, 정책 차단이 여러 개 있는 비교를 국문·영문으로 연다. 빈 비교에서는 Tab으로 원본 근거에 도달한 뒤 Enter로 펼친다. 차단이 있으면 Tab으로 각 차단 링크를 선택하고 Enter로 해당 행에 이동한다. 행에서 Tab을 눌러 근거에 초점을 옮기고 Enter로 펼친다. 띄운 행 번호와 차단 조건을 후보 JSON과 대조한다.

## CI 실패 분류와 재현

| 실행 화면 | 확인할 로그와 데이터 |
| --- | --- |
| 기준 또는 후보 체크아웃 실패 | **Report an unavailable review checkout**의 실패한 쪽과 SHA를 확인하고 해당 checkout 단계의 가져오기 오류를 읽는다. |
| PR이 변경되거나 닫힘 | **Check that the pull request still matches the event** 또는 **Confirm the PR revisions and conclude the check**의 리비전 확인 결과와 Summary를 읽는다. 이미 업로드된 ZIP의 검증 기록은 **Record the uploaded bundle for the recorded revisions**에서 찾는다. 현재 PR의 실행과 대조한다. |
| 입력, 타임아웃, 취소 | **Evaluate and verify the review**의 Summary에서 입력 검증, 검토 제한 시간, 취소 중 해당 원인을 확인한다. 역할이나 입력 파일의 오류는 같은 단계의 로그에서 찾는다. GitHub가 먼저 작업을 종료했으면 실행 결론과 마지막 로그를 확인한다. |
| 정책 차단 | **Confirm the PR revisions and conclude the check**의 결론과 Summary의 두 게이트를 확인한다. ZIP에서 후보 행과 근거 위치를 대조한다. |
| CI 번들 생성·검증 실패 | **Evaluate and verify the review**의 Summary에서 생성 실패와 무결성 검증 실패를 대조한다. 같은 단계의 로그에서 저장 경로 또는 검증에 실패한 파일을 확인한다. |
| 로컬 번들 저장·ZIP 작성·가져오기 실패 | CLI의 종료 코드 2와 쓰기 오류가 발생한 파일을 확인한다. `no space left on device`면 출력 볼륨의 여유 공간을 확보하고, `permission denied`면 해당 출력 경로의 쓰기 권한을 복구한다. 같은 입력으로 재실행한 뒤 `review verify`로 무결성을 확인한다. |
| 산출물 업로드 실패 | **Report a bundle upload failure**에서 분석 판정과 전송 실패를 구별한다. **Upload the verified bundle**의 로그와 해당 시도의 Artifacts를 확인한다. 보관 사본을 검증하거나 두 SHA가 같을 때 기존 실행을 재시도한다. 관찰 집계에는 해당 실행·시도의 실패 유형을 `upload`로 기록한다. |

CI 매트릭스의 한 환경에서만 실패하면 그 작업의 OS·아키텍처, `.go-version`의 Go 버전, Git 버전, 테스트명과 실행 시도를 기록한다. 같은 환경에서 아래 회귀를 실행하면 원본 저장소 안에 남기지 않고 임시 Git 저장소를 생성한다. 한글과 공백이 있는 긴 경로, UTF-8 프로필, 실제 CRLF 체크아웃, 통과·차단·입력 오류의 종료 코드와 입력 해시를 대조한다.

```sh
go version
go env GOOS GOARCH
git --version
go test -v -run '^TestReviewPilotGitCheckoutPortability$' -count=1 ./internal/cli
```

공개 합성 PR에서 업로더의 파일 없음 오류와 업로드 전 취소를 각각 재현했다. 두 작업을 같은 기준·후보 SHA에서 재시도해 검증 가능한 ZIP을 받았다. [호스팅 검증과 검사 링크](platform-follow-up.md#pr-4-업로드-실패취소-및-재시도)

### 후보 Go 도구체인 검사

`.go-version`의 배포 기준과 후보 Go를 각각 준비한다. 공개 후보 바이너리가 나오기 전에는 공식 Go 소스에서 커밋을 고정해 별도 폴더에서 빌드할 수 있다. 각 터미널에서 시험할 Go 실행 파일을 선택하고 같은 Kubewiser 커밋과 입력으로 실행한다. [Go 소스 빌드 안내](https://go.dev/doc/install/source)

```sh
export GOTOOLCHAIN=local
go version
go test -mod=readonly -count=1 ./...
go vet -mod=readonly ./...
go build -mod=readonly -trimpath -o ./kubewiser ./cmd/kubewiser
bash scripts/verify-pr-review.sh ./kubewiser
```

Windows에서는 `kubewiser.exe`로 빌드하고 워크플로 회귀는 Git Bash에서 실행한다. 통과·차단·입력 오류의 종료 코드와 진단을 비교한다. 각 버전으로 만든 v1·v2 ZIP을 다른 버전의 `review verify --archive`로 검증하고, 기준·후보 판정, 입력 해시, 두 JSON 보고서와 국문·영문 HTML을 대조한다. 검토 ID와 UTC 평가 시각은 실행별 메타데이터에서 확인한다.

### 저장 실패 재현

격리 Linux VM에서 합성 입력과 전용 tmpfs를 사용한다. `review run`과 `review unpack`은 각각 8 KiB와 4 KiB 볼륨으로 출력한다. `review pack`은 4 KiB 볼륨에 작은 보존 확인 파일을 먼저 써서 여유 공간을 없앤 뒤 실행한다. 세 명령이 종료 코드 2와 공간 부족 오류를 반환하는지, 번들·ZIP·임시 파일이 남지 않는지, 먼저 둔 파일의 내용이 유지되는지 확인한다. 볼륨을 2 MiB로 늘려 같은 경로로 재실행하고 `review verify` 결과를 대조한다.

권한 오류는 일반 사용자로 `review run`을 실행해 읽기·검색은 가능하고 쓰기 권한은 없는 출력 상위 디렉터리에서 재현한다. 종료 코드 2와 권한 오류를 확인한 뒤 사용자가 쓸 수 있게 권한을 복구한다. 같은 입력으로 재실행하고 생성된 번들을 검증한다.

## 로컬 회귀

새 바이너리를 사용해 실제 워크플로 셸의 평가와 결론 처리를 임시 Git 저장소에서 실행한다. PR 조회 결과를 합성해 기준·후보 변경 및 닫힌 PR 처리도 재현한다. 업로드 실패의 Summary에서는 완료된 분석과 실패한 전송을 구별한다. 같은 PR 입력을 두 번째 시도로 재실행해 입력 집합 해시, 새 시도 링크, 최초 번들 보존을 확인한다. 실제 전송 실패·취소 및 아티팩트 접근은 호스팅된 실행에서 확인한다.

```sh
go build -o kubewiser ./cmd/kubewiser
bash scripts/verify-pr-review.sh ./kubewiser
```
