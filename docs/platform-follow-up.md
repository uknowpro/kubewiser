# Kubewiser 플랫폼 후속 고도화 진행 기록

24단계의 첫 목표는 한 저장소에서 실제 GitHub PR의 통과·차단·입력 오류를 재현하고 팀 리뷰어가 보고서를 검증할 수 있게 하는 것이다. 기준 커밋은 `ef598d3`이다. 저장소 도입, 팀 운영, 공유 서비스, 선택형 플랫폼 확장은 각 단계의 인수 조건에 따라 진행한다. [기준 파일럿](platform-pilot-plan.md) · [240개 작업별 검증 근거와 인수 조건](platform-backlog.md)

| 단계 | 이번 구현 근거 | 다음 확인 |
| --- | --- | --- |
| 01 실제 GitHub PR 인수 | [공개 합성 PR 세 건과 ZIP 검증](#github-합성-pr-실행-기록) | 별도 팀 리뷰어의 보고서 인수와 대상 팀의 권한 검증 |
| 02 PR 이벤트와 필수 검사 | [기준·후보 SHA 최신성 검사](../.github/workflows/workload-review.yml) · [기준 정책 변경 회귀](../scripts/verify-pr-review.sh) · [실제 PR의 후보·기준 변경](#pr-2-리비전-및-기준-정책-재검증) | 실제 fork PR과 팀이 사용하는 보호 규칙 |
| 03 리뷰어의 판정과 다음 조치 | [신규·유지·해결 차단 요약](../internal/reviewbundle/bundle.go) · [후보 판정과 HTML 차단 행 검증](#보고서에서-후보-판정-확인) · [번들 복구](platform-pilot.md#번들-복구) | 리뷰어가 GitHub Summary에서 ZIP을 찾아 같은 차단을 확인 |
| 04 관찰 운영과 차단 전환 | [관찰 집계 명령과 예제](platform-pilot-acceptance.md#관찰-표본-등록과-집계) · [합성 회귀](../internal/cli/review_observation_test.go) · [최초 합성 PR 관찰 집계](#최초-합성-pr-관찰-집계) · [GitHub 검사 완료 시간 측정](#github-검사-완료-시간-측정) · [실패 실행에 남은 검토 ZIP](#실패-실행에-남은-검토-zip) | 실제 팀의 관찰 결과와 전환 담당자 |
| 05 실행 출처와 보고서 계약 | [GitHub 실행 출처 및 입력 집합 해시](../internal/reviewbundle/provenance.go) · [입력과 번들 계약](platform-pilot.md#번들-및-이력) · [실제 Actions 실행 정보와 산출물 대조](#github-합성-pr-실행-기록) | 팀의 보관·인수 기록 |
| 06 매니페스트와 오프라인 Helm 입력 | [v2 파일 목록·디렉터리와 입력 한도](../internal/reviewbundle/manifests.go) · [Helm 스냅샷](../internal/reviewbundle/helm.go) · [의존성·출처 검증](../internal/render/helm_test.go) · [외부 렌더링 출처](../internal/reviewbundle/external_render.go) | 실제 팀 차트와 외부 렌더링 결과의 인수 |
| 07 Hubble 증거와 관측 범위 | [수집 범위 예제](examples/network-migration/review-profile-hubble.json) · [레코드 집계 및 잘린 입력 검증](../internal/network/hubble_test.go) · [기준·후보의 수집 범위 대조](#hubble-수집-범위의-기준후보-대조) | 실제 팀의 수집 범위와 장기 보관 절차 |
| 08 게이트 정책과 판정 규칙 | [게이트 변경 미리보기](../internal/reviewbundle/preview.go) · [실제 PR 정책 변경 재현](#보관된-pr의-차단-경로와-정책-변경-대조) · [예외 시작·만료와 설정 오류](../internal/network/gate_test.go) | 팀 필수 경로와 정책 변경 승인 |
| 09 번들 저장과 이동 | [ZIP 내보내기·가져오기](../internal/reviewbundle/transfer.go) · [부분 쓰기 복구와 동시 저장 회귀](../internal/reviewbundle/persist_test.go) · [리뷰 인수 사본 검증](#브랜치-정리-뒤-인수-사본) | 팀의 장기 보관 정책 |
| 10 검토 이력과 비교 | [필수 경로 비교](../internal/reviewbundle/compare_bundles.go) · [이력 필터·페이지·CSV](../internal/reviewbundle/history.go) · [실제 PR의 차단 경로 비교](#보관된-pr의-차단-경로와-정책-변경-대조) | 실제 팀 이력에서 재실행 추적과 장기 보존 |
| 11 성능과 실패 복구 | [합성 벤치마크](../internal/cli/review_benchmark_test.go) · [검토 제한 시간과 취소](../internal/cli/review_bundle.go) · [보관 이력 검증 측정](#보관-이력-조회-측정) | 실제 팀 입력의 시간·메모리·재시도 실측 |
| 12 CLI와 CI 회귀 | [CI 매트릭스](../.github/workflows/ci.yml) · [실제 Git 체크아웃 회귀](../internal/cli/review_checkout_test.go) · [라이선스 정리 이후 CI](https://github.com/uknowpro/kubewiser/actions/runs/48183082925) | 팀 저장소의 호출 워크플로 인수 |
| 13 여러 저장소 도입 | [로컬 프로필·호출 예제](platform-pilot.md#pr에-적용) | 첫 파일럿의 전환 승인과 두 번째 팀의 실제 첫 검토 |
| 14 공유 저장소와 보존 | [ZIP 검증·이동 계약](platform-pilot.md#번들-및-이력) | 실제 보관 수요와 시범 저장소에서 재시도·복구·보존 검증 |
| 15 팀 권한과 실행 신원 | [파일럿 다운로드 권한 확인 절차](platform-pilot-acceptance.md#실행별-증거) | 두 팀의 역할·실행 계정과 교차 접근 차단 확인 |
| 16 읽기 전용 검토 API | [로컬 이력·번들 조회 계약](platform-pilot.md#번들-및-이력) | 14·15의 저장 및 권한 인수, 권한별 API 대조 |
| 17 읽기 전용 대시보드 | [정적 이력과 상세 보고서](platform-pilot.md#번들-및-이력) | 권한이 있는 두 팀의 반복 조회와 사용자 인수 |
| 18 예외 승인과 감사 이력 | [로컬 게이트 미리보기와 예외 기간](platform-pilot.md#게이트-조건-식별자) | 승인 주체와 권한 모델 확인, 실제 정책 변경 기록 연결 |
| 19 분석기 확장 | [기존 분석 범위](../README.ko.md) | 도입 팀이 제출한 입력으로 우선 분석기와 판정 기준 선정 |
| 20 승인된 클러스터 수집 | [격리 Kubernetes 읽기 범위와 오프라인 인수](#읽기-전용-스냅샷과-오프라인-재검증) · [Hubble 수집 범위 대조](#스냅샷과-hubble-수집-범위-대조) | 테스트 컨텍스트·네임스페이스·수집 권한 승인 |
| 21 Operator 반복 검토 | [NetworkReview와 로컬 상태 요약](operator.md) · [격리 K3s에서 배포 패키지 재현](#배포-패키지로-반복-검토와-입력-복구-재현) · [저장 PR 번들과 입력 대조](#operator-결과와-저장-pr-번들의-입력-대조) | 팀의 반복 검토 수요와 실제 입력·번들 인수 |
| 22 지표와 알림 | [Operator 메트릭 구성](operator.md) · [자동 수집과 경보 전달](#kubernetes에서-alertmanager까지-경보-전달) | 팀 배포의 수집 설정과 승인된 수신처 인수 |
| 23 배포와 복구 | [Operator 백업·복원 절차](operator.md#backup-and-restore) · [격리 Kubernetes 검증](#operator-배포-복구-검증) | 팀 배포 환경과 백업 책임자·보존 기간·복구 목표 확인 |
| 24 릴리스 인수 | [라이선스 정리 후 패키지와 Operator 이미지](#라이선스-정리-후-패키지와-operator-이미지) · [현재 후보 패키지 검증](#현재-후보-패키지-검증) | 최종 버전과 공개 범위, 배포용 태그 실행, 게시 파일 다운로드 |

## GitHub 합성 PR 실행 기록

2026-12-09에 `uknowpro/kubewiser`의 `pilot/20261209-4a0b6ae/base`를 기준으로 세 초안 PR을 실행했다. 기준은 `0782173285e2f7d645a1594cb612b00913feb84b`, 호출한 엔진은 `4a0b6ae7676d5acea4465dcfaaeacf4220602f2e`다. 엔진 커밋의 `main` CI는 Linux amd64·arm64, macOS Intel·Apple Silicon, Windows amd64·386의 여섯 작업을 모두 통과했다. 첫 CI의 Windows 386 실패는 Operator 테스트가 실제 경과 시간이 양수라고 가정한 데서 발생했다. 중복 호출 횟수와 지표가 그대로인지 직접 비교하도록 수정했다. 로컬 Windows 386에서 해당 테스트를 250회 반복했고 전체 테스트와 vet도 통과했다. [첫 CI](https://github.com/uknowpro/kubewiser/actions/runs/48168948946) · [수정 후 CI](https://github.com/uknowpro/kubewiser/actions/runs/48169910434)

| PR | 후보 SHA | 확인한 결과 |
| --- | --- | --- |
| [#1 통과](https://github.com/uknowpro/kubewiser/pull/1) | `63e5d9e0046e60a4cfda78e8fba975b250d1a45b` | 두 검사 성공, 기준·후보 통과, ZIP 두 개. [Actions](https://github.com/uknowpro/kubewiser/actions/runs/48170746423) |
| [#2 정책 차단](https://github.com/uknowpro/kubewiser/pull/2) | `713daf57f17db6c9ad33878dd0e53796f9a0241d` | 관찰 성공, 차단 실패, 후보의 필수 경로 차단 한 건, ZIP 두 개. [Actions](https://github.com/uknowpro/kubewiser/actions/runs/48170752984) |
| [#3 입력 오류](https://github.com/uknowpro/kubewiser/pull/3) | `4a8a14516dbf1f6a1837a6a6404fe414b3906771` | 두 검사 모두 `after.manifest`의 `yaml_syntax` 오류로 종료 코드 2, ZIP 0개. [Actions](https://github.com/uknowpro/kubewiser/actions/runs/48170758817) |

| PR | 모드 | 검사 결론 | 검사 ID | 아티팩트 ID | ZIP SHA-256 |
| --- | --- | --- | --- | --- | --- |
| #1 | 관찰 | 성공 | [147847722697](https://github.com/uknowpro/kubewiser/actions/runs/48170746423/job/147847722697) | 16220823395 | `f74a2793a1c3f9ccb63275dc951a05367ef8380c9a88fe6e50dcc1d027f70260` |
| #1 | 차단 | 성공 | [147847723273](https://github.com/uknowpro/kubewiser/actions/runs/48170746423/job/147847723273) | 16222866128 | `47d12d81ac3b5801e948d69589e7404f03d7d59f4821e32d8551dd3ad06a6dbe` |
| #2 | 관찰 | 성공 | [147847747038](https://github.com/uknowpro/kubewiser/actions/runs/48170752984/job/147847747038) | 16221452805 | `a978202328b6626bad9d17a9fcf9972a2657279955945b177fd20c0bdf3010a9` |
| #2 | 차단 | 실패 | [147847747337](https://github.com/uknowpro/kubewiser/actions/runs/48170752984/job/147847747337) | 16220538863 | `2c303c843bcf497d9995d735ed2b8050dd7ea4833d355c4a3bf81c74998c0788` |
| #3 | 관찰 | 실패 | [147847769853](https://github.com/uknowpro/kubewiser/actions/runs/48170758817/job/147847769853) | 없음 | — |
| #3 | 차단 | 실패 | [147847769329](https://github.com/uknowpro/kubewiser/actions/runs/48170758817/job/147847769329) | 없음 | — |

로그인된 실행 계정으로 ZIP 네 개를 받아, 실제 PR·실행·검사와 GitHub API의 아티팩트 해시를 별도로 확보해 `review unpack --expect`로 대조했다. Windows와 네트워크를 분리한 Linux amd64 VM에서 국문·영문 HTML 및 메타데이터가 풀렸고, 같은 실행 안에서 다른 검사의 ZIP으로 바꾸면 SHA-256 불일치로 거부됐다. 기준 프로필과 게이트의 해시가 번들과 일치했다. 로그인 없는 공개 PR 조회는 HTTP 200, 같은 아티팩트 다운로드는 HTTP 401이었다. GitHub API에서 파일럿 저장소의 `main` 보호 규칙과 fork가 없음을 확인했다. 별도 팀 리뷰어의 인수, 대상 팀의 권한 구성과 실제 fork·팀 보호 규칙의 검증은 남아 있다. [PR 인수 절차](platform-pilot-acceptance.md#실행별-증거)

### PR #2 리비전 및 기준 정책 재검증

같은 공개 초안 PR에 후보를 순차적으로 푸시한 뒤 후보를 고정하고 임시 기준 브랜치로 전환했다. 세 실행 모두 같은 엔진 `4a0b6ae7676d5acea4465dcfaaeacf4220602f2e`를 사용했다. [PR #2](https://github.com/uknowpro/kubewiser/pull/2)

| 실행 | 기준·후보 | 확인한 결과 |
| --- | --- | --- |
| [48171747673](https://github.com/uknowpro/kubewiser/actions/runs/48171747673) | 기존 기준 `0782173`, 후보 `f13a5b5` | 후보에서만 게이트 규칙을 바꿨다. 두 검사가 초기 최신성 판정을 통과하고 엔진을 빌드하는 동안 다음 후보를 푸시했다. 두 검사 모두 ZIP을 업로드한 뒤 최종 단계에서 후보 SHA 변경을 감지해 종료 코드 2로 실패했다. |
| [48171832357](https://github.com/uknowpro/kubewiser/actions/runs/48171832357) | 기존 기준 `0782173`, 새 후보 `0ecbe538145cda2867c3e5b5e603e7e932f141ef` | 새 후보의 매니페스트에는 주석만 추가했다. 후보의 게이트 변경이 유지돼도 두 ZIP은 기존 기준의 게이트로 차단 한 건을 기록했다. 관찰 검사는 성공했고 차단 검사는 종료 코드 1로 실패했다. |
| [48172280410](https://github.com/uknowpro/kubewiser/actions/runs/48172280410) | 새 기준 `f7cca90b8e9965faf6c64233e889b9689a9929a2`, 같은 후보 `0ecbe53` | `ci-gate.json`만 바꾼 임시 기준 브랜치로 PR을 전환했다. GitHub가 새 실행을 시작했고 두 검사 모두 성공했다. 두 ZIP은 새 기준의 게이트로 차단 0건을 기록했다. |

세 실행의 ZIP 여섯 개를 Windows에서 다운로드해 GitHub API의 실행·검사 ID와 SHA-256, 두 리비전, 국문·영문 HTML을 확인했다. 각 실행의 두 ZIP을 바꿔 검증하면 해시 불일치로 거부됐다. 기준 게이트의 해시는 첫 두 실행에서 `42412be561534d1f4a33f6764258a379b51b4659ced8aa39659284bb42cc2bee`, 세 번째 실행에서 `d0f23511788441cb1a7f0a2d42afd2e8c5f8ee81c275320ae26d4ff7f34e3e41`였다. 첫 두 실행까지의 이력은 최신 두 개, 다른 후보 네 개로 분류됐다. 기준 전환 뒤에는 현재 두 개, 같은 후보·이전 기준 두 개, 기준과 후보가 모두 다른 네 개로 분류됐다.

| 모드 | 검사 ID | 아티팩트 ID | ZIP SHA-256 |
| --- | --- | --- | --- |
| 관찰 | [147851219702](https://github.com/uknowpro/kubewiser/actions/runs/48171747673/job/147851219702) | 16221973349 | `6b55c973c4052264e387818043b8e2728a3bc3b5405573b1882a7260a5aabb7a` |
| 차단 | [147851219074](https://github.com/uknowpro/kubewiser/actions/runs/48171747673/job/147851219074) | 16223720140 | `2c595f294bb9c7f2930f7653fc566aebb328f233f3a9809cf23c007095c12073` |
| 관찰 | [147851517333](https://github.com/uknowpro/kubewiser/actions/runs/48171832357/job/147851517333) | 16220744287 | `143dbfae650b229a80d7e099feda6c2d8b2e1a746c6220ae11a876639825cd46` |
| 차단 | [147851518146](https://github.com/uknowpro/kubewiser/actions/runs/48171832357/job/147851518146) | 16223256735 | `9d6b640c5a41f288140845395e03834fe6f7adb0256de17ba610431ed57cb4b2` |
| 관찰 | [147853089919](https://github.com/uknowpro/kubewiser/actions/runs/48172280410/job/147853089919) | 16223615881 | `985d378d8fef2d0556144b8948912b1bb1e87d7a99ed66f1bfd70431d5e7885d` |
| 차단 | [147853089458](https://github.com/uknowpro/kubewiser/actions/runs/48172280410/job/147853089458) | 16223262170 | `29ccb032fbe022ae47b18a7ddc41eb8bf2cee2eee008d7214e2fd1efc5a49bd6` |

### 최초 합성 PR 관찰 집계

PR 세 건의 최초 실행에서 GitHub 검사 여섯 개와 검증된 ZIP 네 개를 `review observe`로 집계했다. 통과 2건, 차단 2건, 실행 오류 2건이었고 기대 판정·GitHub 검사 결론·게이트 적용과의 불일치는 0건이었다. GitHub에 기록된 PR 생성부터 검사 종료까지 여섯 표본의 중앙값은 68.5초, 최댓값은 87초였다. 팀 리뷰어의 결과 확인·ZIP 탐색 시간과 오탐 확인은 팀 인수에서 측정한다. [관찰 집계 절차](platform-pilot-acceptance.md#관찰-표본-등록과-집계)

| 집계 입력 | SHA-256 |
| --- | --- |
| 표본 계획 | `ca33700f6dfbafee0064b5603b0b1c9718bb15c31db825d7a3751e229bfba6da` |
| 실행 및 측정 기록 | `efe185d1c7ebae6aa3eea9cc060e5eb4eef6ace3a6bfe5011e972bee8d2b577a` |

### 브랜치 정리 뒤 인수 사본

합성 PR 세 건을 닫고 시험 브랜치를 삭제한 뒤 새 공개 Git 체크아웃에서 `refs/pull/1/head`, `refs/pull/2/head`, `refs/pull/3/head`와 과거 기준·후보 SHA를 가져왔다. 과거 기준 두 커밋의 게이트 해시는 위 실행 기록과 일치했다. 닫힌 PR의 Actions 실행에서 ZIP 열 개를 다시 내려받아 GitHub API의 SHA-256과 대조했다. 이 실행들의 아티팩트 만료일은 GitHub API 기준 2026-12-23 한국 시간이다. [최초 통과 실행](https://github.com/uknowpro/kubewiser/actions/runs/48170746423) · [기준 전환 실행](https://github.com/uknowpro/kubewiser/actions/runs/48172280410)

별도 인수 사본 `kubewiser-pilot-evidence-20261209.zip`에는 원본 ZIP, 검사별 검증 JSON, 관찰 계획·결과·집계와 GitHub 실행 정보를 담았다. 외부 ZIP의 SHA-256은 `f03b970672ada32d26cca7e56a36e4a1d7b262f89f64a2c8a7759e4e6ad06f64`이다. [검증된 패키지](#github-actions-패키지-예행연습)의 CLI로 원본 ZIP 열 개를 풀어 국문·영문 HTML과 검사·실행 정보를 확인했다. 같은 사본에서 PR #2의 마지막 시험 리비전 결과 두 개와 이전 결과 여섯 개를 구분했고, 최초 표본의 관찰 집계를 그대로 재현했다. 팀 리뷰어의 다운로드 권한과 인수 기록은 대상 팀에서 확인한다.

배포 예행연습 `fc0f241`의 Windows amd64 CLI로 인수 사본을 다시 검증했다. 내부 25개 파일의 체크섬을 확인하고, 여섯 Actions 실행의 확인 결과를 바탕으로 원본 ZIP 열 개의 아티팩트 이름·SHA-256과 실행·시도·검사 ID, 후보 SHA를 대조했다. 열 개에서 국문·영문 HTML을 풀었고, 오류 사례의 검사 두 개에는 아티팩트가 없었다. 최초 표본 집계는 통과 2건, 차단 2건, 실행 오류 2건, 기대 불일치 0건이었다. [검증 CLI](https://github.com/uknowpro/kubewiser/actions/runs/48190352836) · [오류 사례](https://github.com/uknowpro/kubewiser/actions/runs/48170758817)

PR #2와 최초 실행은 로그인 없이 조회됐으며, 차단 검사의 ZIP 다운로드는 HTTP 401이었다. 권한이 연결된 GitHub 앱에서 같은 아티팩트를 다운로드했다. 파일럿 저장소는 fork를 허용하지만 실제 fork와 `main` 보호 규칙은 조회되지 않았다. 별도 팀 계정의 다운로드 권한, 첫 외부 기여자의 fork 실행 승인과 대상 팀의 필수 검사 설정을 실제 팀 환경에서 확인한다. [PR #2](https://github.com/uknowpro/kubewiser/pull/2) · [차단 검사](https://github.com/uknowpro/kubewiser/actions/runs/48170752984/job/147847747337)

### 보관된 PR의 차단 경로와 정책 변경 대조

검증된 ZIP을 `review diff`로 비교했다. 최초 통과 PR에서 최초 차단 PR로 비교하면 동일 게이트에서 신규 차단 1건이었다. PR #2에서 매니페스트 주석만 추가한 두 후보 실행을 비교하면 유지 차단 1건이었다. 두 비교 모두 `baseline_reuse.status=compatible`였다. 같은 후보의 기준 정책을 바꾼 두 실행의 비교는 `aggregate_only`를 반환했다. 후보 판정은 차단에서 통과로 바뀌었고, 기준 재사용 검사는 기준 커밋과 게이트가 달라졌음을 기록했다. [최초 통과](https://github.com/uknowpro/kubewiser/actions/runs/48170746423) · [최초 차단](https://github.com/uknowpro/kubewiser/actions/runs/48170752984) · [기준 전환](https://github.com/uknowpro/kubewiser/actions/runs/48172280410)

같은 후보의 고정 SHA와 두 기준 커밋에서 파일을 줄바꿈 변환 없이 내보냈다. 각 실행에서 프로필·게이트·기준 매니페스트·저장 흐름·후보 매니페스트의 SHA-256을 검증된 ZIP과 대조했다. 그 입력으로 `review preview-gate`를 실행하자 실제 두 ZIP과 같은 게이트 해시와 후보 판정이 나왔고, 해소된 차단 한 건을 표시했다. [입력 해시 대조 절차](platform-pilot-acceptance.md#실행별-증거)

#### 보관된 실행을 참조한 정책 재평가

작업 073·078·080의 추가 검증에서 Windows amd64·386으로 PR #2의 검사 `147851518146`과 `147853089458`의 두 ZIP을 다시 검증했다. 두 ZIP의 SHA-256을 GitHub API의 값과 대조했다. 기준을 바꿔도 후보 커밋 `0ecbe538145cda2867c3e5b5e603e7e932f141ef`는 같았다. 검증된 ZIP과 원래 입력을 `preview-gate --review --expect`에 주자 기록된 UTC 시각으로 재평가하고, 입력 집합 해시와 필수 경로별 기존 판정이 일치했다. 변경 정책으로 차단이 1건에서 0건이 됐고, 두 번째 ZIP을 참조해 반대로 적용하면 0건에서 1건으로 돌아갔다. 다른 기준 입력이나 다른 ZIP 검증 기록을 사용한 요청은 거부했다. CLI 회귀에서는 예외 만료일의 과거 평가가 현재 시각의 미리보기와 달라지는 경우도 확인했다. 팀 검토 책임자의 승인 기록은 실제 정책 변경 PR에서 인수한다. [기존 정책 검사](https://github.com/uknowpro/kubewiser/actions/runs/48171832357/job/147851518146) · [변경 정책 검사](https://github.com/uknowpro/kubewiser/actions/runs/48172280410/job/147853089458) · [정책 변경 인수 안내](platform-pilot-acceptance.md#정책-변경-pr-인수)

### 보고서에서 후보 판정 확인

[PR #2의 차단 검사](https://github.com/uknowpro/kubewiser/actions/runs/48171832357/job/147851518146)의 원본 ZIP에서 두 HTML의 첫 문구는 발견 사항이 없다고 표시했으나 후보 게이트에는 차단 한 건이 있었다. 보고서 첫머리에 후보 게이트의 통과·차단과 필수 경로 수를 표시하고, 차단 시 건수를 함께 표시하도록 수정했다. 해당 실행의 고정 입력으로 새 국문·영문 보고서를 생성해 차단 1건과 후보 2번 행 링크를 대조했다. 통과 사례, 텍스트·Markdown 출력, 기존 ZIP 읽기와 새 ZIP 재검증도 확인했다. [보고서 회귀](../internal/cli/review_bundle_test.go)

### PR #4 업로드 실패·취소 및 재시도

작업 116에서 기준 `f7da689cf8e4f73596184d78f27bd6250cba9101`과 후보 `89f22b4c5fcd8274b5ec25f3e92d9001bdf4b76e`로 공개 합성 초안 PR을 실행했다. 임시 재사용 워크플로는 원래 평가·번들 검증·완료 확인을 실행했다. 첫 시도에서 전송 테스트는 업로더의 경로를 빈 위치로 바꿨고, 취소 테스트는 번들 검증 직후 업로드 전 단계에서 대기하도록 했다. 두 번째 시도에는 정상 업로드 경로를 적용했다. [합성 PR #4](https://github.com/uknowpro/kubewiser/pull/4) · [임시 워크플로](https://github.com/uknowpro/kubewiser/blob/f7da689cf8e4f73596184d78f27bd6250cba9101/.github/workflows/hosted-fault-reusable.yml)

| 사례 | 첫 시도 | 같은 실행의 두 번째 시도 |
| --- | --- | --- |
| 업로드 실패 | 검토 성공, `upload-artifact`의 파일 없음 오류, 업로드 실패 보고 성공. 보고에 게이트 차단이 표시됐고 검사 결론은 `failure`였다. 아티팩트 0개. [검사 147971535422](https://github.com/uknowpro/kubewiser/actions/runs/48206476354/job/147971535422) | 관찰 검사 `success`, 필수 경로 차단 1건, 아티팩트 `16238137216`. [검사 147972821515](https://github.com/uknowpro/kubewiser/actions/runs/48206476354/job/147972821515) |
| 업로드 전 취소 | 검토 성공 뒤 대기 단계에서 GitHub API가 취소를 수락했다. 업로드와 업로드 실패 보고가 건너뛰어졌고 검사 결론은 `cancelled`였다. 아티팩트 0개. [검사 147971536019](https://github.com/uknowpro/kubewiser/actions/runs/48206476477/job/147971536019) | 관찰 검사 `success`, 필수 경로 차단 1건, 아티팩트 `16237613610`. [검사 147972827431](https://github.com/uknowpro/kubewiser/actions/runs/48206476477/job/147972827431) |

재시도 ZIP 두 개의 SHA-256을 GitHub API와 대조했다. 전송 재시도는 `cb0246b70fd34f763e286e9f296995c9ec99fde2d8097e4eca8eecc0f7263a54`, 취소 재시도는 `a5076dc83e402e339cf5b5c7416dc18c27180fb1e6bd0170b6114d33869e83b1`이었다. `review unpack --expect`에서 고정 기준·후보 SHA, 검사 ID, 시도 2와 재사용 워크플로 커밋 `79aaec5a0fe8f50346b2bc5dac11c4bec16f16de`를 확인했다. 두 번들에서 입력 해시 다섯 개와 후보 차단 한 건이 일치했고 국문·영문 HTML이 모두 포함됐다. ZIP 또는 기대 검사 ID만 바꾼 검증은 각각 거부됐다. [다운로드와 출처 대조](platform-pilot-acceptance.md#다운로드와-실행-정보-대조)

실제 네 시도를 `review observe`로 집계하자 차단 2건, 실행 오류 2건, 기대 판정 불일치 0건이었다. 첫 시도의 오류 유형은 각각 `upload`, `canceled`였다. 집계는 의도적으로 취소한 시도의 GitHub `cancelled`가 계획의 기본 검사 결론 `failure`와 다른 것도 기록했다. 초안 PR을 닫고 임시 브랜치 두 개를 삭제한 뒤 원격 브랜치가 `main` 하나인지 확인했다. 닫힌 PR의 후보 참조와 재시도 아티팩트 두 개의 SHA-256을 다시 대조했다.

### PR #5 필수 검사와 관찰 모드 복귀

작업 016·020에서 임시 기준 `84f662685321e272617d3116f303433b3c5f75f4`과 합성 PR #5를 사용했다. 초안에서 검사 출처를 확보한 뒤 검토 준비 상태로 전환해 GitHub의 병합 상태를 읽었다. 시험용 호출 워크플로는 `47b54ae`의 재사용 워크플로를 두 모드에서 실행했고 시험 기준 브랜치에는 일반 CI가 실행되지 않도록 범위를 제한했다. GitHub Check Run의 전체 이름 `Kubewiser protection acceptance (block) / network-review`와 `Kubewiser protection acceptance (observe) / network-review`를 확인했다. 게시 앱은 양쪽 모두 `github-actions` (`15368`)였고 각 후보에서 같은 이름의 검사는 한 개씩이었다. [합성 PR #5](https://github.com/uknowpro/kubewiser/pull/5) · [검사 이름과 앱](https://docs.github.com/en/repositories/configuring-branches-and-merges-in-your-repository/managing-protected-branches/about-protected-branches#require-status-checks-before-merging)

| 후보와 단계 | GitHub가 필수로 지정한 검사 | 병합 상태 |
| --- | --- | --- |
| 차단 후보 `988475e`, 보호 적용 전 | 없음 | `UNSTABLE` |
| 같은 후보에서 보호 적용 | 차단 | `BLOCKED` |
| 같은 후보에서 관찰 모드로 복귀 | 관찰 | `UNSTABLE` |
| 같은 후보에서 차단 규칙 복원 | 차단 | `BLOCKED` |
| 새 통과 후보 `cc236af`, 필수 검사 완료 전 | 차단 | `BLOCKED` |
| 새 후보에서 두 검사 완료 | 차단 | `CLEAN` |

임시 기준에는 최신 기준을 요구하는 검사 보호를 적용했고 관리자에게도 적용했다. 첫 후보에서는 관찰 검사가 성공하고 차단 검사가 실패했다. 요구 검사 변경 전후로 같은 후보 SHA와 검사 ID를 대조했다. 관찰 검사로 전환한 뒤 실패한 선택 검사가 남아 있는 상태에서 `UNSTABLE`을 확인했다. 새 후보에선 두 검사가 모두 성공했고 같은 차단 필수 검사로 `CLEAN`을 확인했다. [차단 후보 실행](https://github.com/uknowpro/kubewiser/actions/runs/48209896464) · [통과 후보 실행](https://github.com/uknowpro/kubewiser/actions/runs/48210418156) · [GitHub 병합 상태](https://docs.github.com/en/graphql/reference/pulls#mergestatestatus)

네 ZIP 모두 GitHub의 SHA-256과 `review unpack --expect`로 대조했다. 관찰·차단 모드는 각 후보에서 동일한 입력 해시를 사용했다. 기준 SHA를 유지하며 차단 후보와 통과 후보의 검토를 비교하자 해결된 필수 경로 한 건이 확인됐다. 검증 후 임시 보호를 제거하고 PR을 닫은 뒤 임시 브랜치 두 개를 삭제했다. `main`의 보호 설정을 전후로 대조했고 닫힌 PR의 후보 참조와 산출물 네 개를 다시 확인했다. 팀 브랜치의 권한과 `merge_group`을 쓰는 병합 큐의 인수는 남아 있다.

### PR #6 업로드 검증 기록과 리비전 검사

작업 027·116에서 운영 워크플로의 ZIP 기록 단계 뒤에 시험용 대기와 Summary 로그 출력을 넣어 GitHub 합성 PR #6을 검증했다. 첫 실행은 ZIP 링크와 검증 JSON을 기록한 뒤 후보가 `b6f6339`에서 `9c29359`로 바뀌었다. 마지막 최신성 검사가 후보 변경을 감지해 실패했다. 두 번째 실행은 같은 ZIP 기록 단계가 성공한 뒤 취소했다. 이 실행의 마지막 리비전 검사는 건너뛰었다.

| 상태 | 실행과 검사 | ZIP과 SHA-256 |
| --- | --- | --- |
| 첫 후보가 바뀐 실행 | [실행 48221994891](https://github.com/uknowpro/kubewiser/actions/runs/48221994891) · 검사 `148024232155` | [아티팩트 16244539970](https://github.com/uknowpro/kubewiser/actions/runs/48221994891/artifacts/16244539970) · `6878462ac581291202ec3508e97f64375f329c2ff8eedb70afa3485f5d08b5ba` |
| 업로드 뒤 취소된 실행 | [실행 48222220490](https://github.com/uknowpro/kubewiser/actions/runs/48222220490) · 검사 `148024995368` | [아티팩트 16246346876](https://github.com/uknowpro/kubewiser/actions/runs/48222220490/artifacts/16246346876) · `babbf9e0e73fec1ad5447091b47ac267e3f57f582984085bba2fca0020ee5920` |

각 실행에서 Summary에 쓴 검증 JSON과 실제로 받은 ZIP을 `review verify --expect`로 대조했다. 두 ZIP 모두 해당 후보 SHA, 검사 ID와 후보 차단 한 건을 보존했고 서로 바꿔 넣으면 해시 불일치로 거부됐다. 검증 후 [합성 PR #6](https://github.com/uknowpro/kubewiser/pull/6)을 닫고 시험 브랜치 두 개를 삭제했다. 원격에는 `main`만 남았고 GitHub API는 두 아티팩트를 원래 해시와 함께 계속 반환했다. [번들 복구 절차](platform-pilot.md#번들-복구)

### GitHub 검사 완료 시간 측정

작업 035·036에서 [합성 PR #6](https://github.com/uknowpro/kubewiser/pull/6)의 PR 조회 JSON, 원래 실행 시도에서 조회한 두 검사 작업 JSON과 검증된 ZIP을 사용했다. 명시한 `github_timing` 파일의 해시와 저장소·PR·실행·시도·검사 ID 및 후보 SHA를 대조했다. 현재 PR 조회 JSON의 후보가 이미 바뀐 경우에도 각 과거 검사 작업의 후보 SHA로 연결됐다.

| 검증된 검사 | PR 생성부터 완료 | 작업 생성부터 시작 | 작업 시작부터 완료 |
| --- | ---: | ---: | ---: |
| [후보가 바뀐 실행](https://github.com/uknowpro/kubewiser/actions/runs/48221994891/job/148024232155) | 234초 | 3초 | 228초 |
| [업로드 뒤 취소된 실행](https://github.com/uknowpro/kubewiser/actions/runs/48222220490/job/148024995368) | 232초 | 3초 | 120초 |

Windows amd64·386의 실제 CLI에서 같은 결과가 나왔다. 각 시간의 중앙값은 233초, 3초, 174초였다. 다른 검사의 JSON으로 바꾸면 입력을 거부했다. 두 검사에 시험용 대기가 포함됐고, 리뷰어가 읽고 번들을 찾은 시간의 수동 표본 수는 0이었다. 실제 팀의 지연 기준과 관찰 모드 전환은 팀 인수에서 확인한다. [API 시각 집계 안내](platform-pilot-acceptance.md#github-api-시각으로-집계) · [관찰 회귀](../internal/cli/review_observation_test.go)

### 실패 실행에 남은 검토 ZIP

작업 034·116의 추가 검증에서 [합성 PR #6](https://github.com/uknowpro/kubewiser/pull/6)의 원본 ZIP 두 개와 같은 실행·시도·검사 ID의 GitHub 작업 JSON을 한 표본씩 연결했다. 후보 커밋 변경과 업로드 후 취소가 각각 `revision`, `canceled`로 남았다. Windows amd64·386과 루프백만 있는 Linux amd64 VM에서 실행 오류 2건, 그중 번들 보존 2건으로 집계됐다. 각 표본의 후보 정책 차단 1건과 검사 완료까지의 234초·232초가 유지됐다. 두 검사 ID를 혼합한 입력은 거부됐다. 이 기록은 합성 PR의 검증 결과이며 실제 팀이 확인한 오탐 건수와 전환 판단은 팀 인수에 남아 있다. [관찰 입력 형식](platform-pilot-acceptance.md#관찰-표본-등록과-집계) · [관찰 회귀](../internal/cli/review_observation_test.go)

### 예상 검사 결론과 실제 실행의 대조

작업 033·034·116에서 [합성 PR #4](https://github.com/uknowpro/kubewiser/pull/4)와 [합성 PR #6](https://github.com/uknowpro/kubewiser/pull/6)의 저장된 GitHub 검사 작업 6건과 원본 ZIP 4개를 재생했다. 업로드 전과 업로드 후의 취소 표본에는 `check_conclusion: cancelled`를 지정했다. Windows amd64·386과 루프백만 있는 Linux amd64에서 계획과 다른 검사 0건, 실행 오류 4건, 정책 차단 2건을 확인했다. 취소 두 건의 계획값을 생략하면 검사 불일치 2건, 취소 한 건을 `timed_out`으로 바꾸면 불일치 1건이었다. 입력에 기록한 결론과 저장한 작업 JSON이 다르면 집계가 거부됐다. 이 검증은 저장된 증거를 사용한 재생이며, 실제 팀의 사전 표본 등록과 전환 승인은 파일럿 인수에서 확인한다. [관찰 계획](platform-pilot-acceptance.md#관찰-표본-등록과-집계) · [예제 회귀](../internal/cli/review_observation_test.go)

### PR #7 새 후보의 자동 검사와 이전 후보 재실행

작업 013·027에서 [합성 PR #7](https://github.com/uknowpro/kubewiser/pull/7)의 두 후보 `bac1cab`, `fbe7892`를 같은 정책으로 검토했다. 두 검사에서 ZIP 검증 자료를 게시한 뒤 시험용 대기를 넣었다. 최신 후보를 푸시하자 이전 자동 실행의 관찰·차단 검사가 모두 취소됐다. 현재 검사가 진행 중일 때 이전 실행의 모든 작업을 수동 재실행했고 두 검사 모두 후보 SHA 확인에서 실패했다.

| 실행 | 관찰 검사 | 차단 검사 |
| --- | --- | --- |
| 이전 자동 검사 | [취소](https://github.com/uknowpro/kubewiser/actions/runs/48229833825/job/148050577568) | [취소](https://github.com/uknowpro/kubewiser/actions/runs/48229833825/job/148050577878) |
| 이전 후보 수동 재실행 | [후보 변경으로 실패](https://github.com/uknowpro/kubewiser/actions/runs/48229833825/job/148051973025) | [후보 변경으로 실패](https://github.com/uknowpro/kubewiser/actions/runs/48229833825/job/148051973443) |
| 최신 후보 검사 | [검사 성공·정책 차단 1건](https://github.com/uknowpro/kubewiser/actions/runs/48230023299/job/148051339207) | [검사 실패·정책 차단 1건](https://github.com/uknowpro/kubewiser/actions/runs/48230023299/job/148051338661) |

전체 재실행 직전 이전 ZIP `16249573632`, `16249721856`을 내려받아 검사 ID와 SHA-256을 대조했다. 재실행 뒤 두 아티팩트의 메타데이터와 ZIP 요청 모두 HTTP 404였다. 보관본 두 개는 기존 검증 자료로 계속 검증됐고, 최신 ZIP 두 개도 현재 후보 SHA와 검사 ID에 일치했다. 여섯 검사를 관찰 CLI로 집계하면 실행 오류 4건, 그중 번들 보존 2건, 정책 차단 2건, 검사 불일치 0건이다. 별도 인수 사본 `kubewiser-pr7-evidence.zip`을 풀어 파일 해시와 같은 집계를 확인했다. 인수 사본의 SHA-256은 `ff1b18f05d5234be3bfe73ffa480d29027cf669c24d6f82fceac53f56d007e6c`이다. [번들 보관과 재실행](platform-pilot.md#번들-복구)

### PR #8 일반 통과와 예외가 적용된 통과

작업 039·077에서 [합성 PR #8](https://github.com/uknowpro/kubewiser/pull/8)을 같은 기준 정책과 분석기 커밋 `ebbb348`로 실행했다. 기준 정책에는 UTC 2026-12-08부터 2026-12-10까지 유효한 합성 예외 한 건을 넣었다. 일반 통과 후보 `6e4acfe`는 예외를 사용하지 않았다. 예외 시험 후보 `c1f6576`는 필수 경로를 차단하는 매니페스트를 제안하고 후보 게이트에서도 예외를 제거했다. 두 검사에서 기준 커밋의 게이트 해시가 일치했고, 후보에는 기준 정책의 예외가 적용돼 검사가 통과했다.

| 후보 | 관찰 검사 | 차단 검사 | 적용된 예외 |
| --- | --- | --- | ---: |
| 일반 통과 | [성공](https://github.com/uknowpro/kubewiser/actions/runs/48232599555/job/148059896915) | [성공](https://github.com/uknowpro/kubewiser/actions/runs/48232599555/job/148059896662) | 검사당 0건 |
| 예외가 적용된 통과 | [성공](https://github.com/uknowpro/kubewiser/actions/runs/48232797294/job/148060514518) | [성공](https://github.com/uknowpro/kubewiser/actions/runs/48232797294/job/148060514855) | 검사당 1건 |

GitHub의 원본 ZIP 네 개에서 해시·검사 ID·두 커밋을 검증했다. 일반 통과에는 예외 표가 없었다. 예외가 적용된 두 ZIP은 Summary와 국문·영문 HTML에서 적용 조건과 UTC 기간을 표시했고 두 HTML의 링크가 실제 후보 행으로 이어졌다. 소유자와 사유는 보고서에서 가려졌다. Windows와 루프백만 있는 Linux amd64 VM에서 ZIP을 풀고 통과 4건과 예외 적용 2건을 대조했다. 만료된 예외는 로컬 회귀에서 차단으로 확인했다. 현재 별도 팀 리뷰어가 없어 운영 중 예외 승인과 보고서 인수는 대기 중이다. [인수 절차](platform-pilot-acceptance.md#실행별-증거)

## 릴리스 준비 검증

기준 `189f2f1`의 깨끗한 사본에서 로컬 검증용 버전 `v0.0.0-local-rehearsal`을 빌드했다. 실제 태그와 공개 릴리스는 이 검증 범위에 포함되지 않는다.

| 작업 | 로컬 검증 결과 |
| --- | --- |
| 232·237 | 공개 `v0.3.0-alpha.3` 실행 파일은 독립 네트워크 비교를 지원하며 PR 번들 명령 도입 전 버전이다. 파일럿 기준 `ef598d3`과 현재 패키지로 각각 새 v1 번들을 생성하고 서로의 번들을 검증했다. [호환 안내](releases.md#pr-review-pilot-compatibility) |
| 234 | Linux, macOS, Windows용 아카이브 6개와 차트·데모 아카이브의 SHA-256을 대조했다. 데모의 국문·영문 HTML과 내부 입력 체크섬을 확인했다. Windows amd64·386에서 보고서와 게이트 결과를 재현했다. |
| 234·238 | 공개 `v0.3.0-alpha.3`의 Helm 차트를 실제로 내려받아 체크섬을 검증했고 `kubewiser/LICENSE`가 빠져 있음을 확인했다. Windows의 임시 체크아웃에서 다시 만든 플랫폼 6개·차트 1개·데모 1개의 체크섬과 라이선스 바이트가 일치했다. Helm 로더로 차트와 원문을 읽었다. 검사 함수가 누락되거나 내용이 바뀐 라이선스를 거부했고, 릴리스 워크플로는 초안 생성 전에 이 검사를 실행한다. [릴리스 계약](releases.md#github-release) |
| 235·236 | Windows amd64·386과 격리 Linux amd64·arm64에서 패키지 실행 파일로 검토와 ZIP 공유를 재현했다. 실행 파일의 버전·빌드 커밋이 `review.json` 및 `build-info.txt`와 일치했고, ZIP으로 옮긴 번들의 전체 파일 바이트가 같았다. macOS는 아키텍처와 패키지 출처를 확인했다. |
| 208·210·235 | Linux amd64·arm64 릴리스 아카이브의 Operator와 CLI에서 버전·커밋을 확인했다. `build-info.txt` 및 검토 ZIP의 `review.json`과 일치했으며, 두 CLI 이름의 실행 파일 바이트도 같았다. 격리 K3s에서는 Dockerfile과 같은 빌드 인자로 만든 시험 OCI 이미지의 레이블·컨테이너 버전·실제 `NetworkReview`·오프라인 요약을 대조했다. 이미지의 라이선스·제3자 고지도 원문과 일치했다. 현재 Dockerfile의 BuildKit 출력과 같은 커밋의 Windows 릴리스 ZIP을 별도로 대조했다. [Operator 이미지 재현](#operator-이미지-재현) · [Operator 빌드 출처](operator.md) |
| 233·238·239 | 호스팅 CI, 최종 후보의 네이티브 macOS 확인, 승인된 태그로 공개한 뒤 실제 다운로드 검증이 남아 있다. |

### GitHub Actions 패키지 예행연습

2026-12-09에 `main`의 `d214f7b62863a07023752b67e9c1f4a7adf4c39f`에서 `v0.0.0-release-rehearsal` 패키지 검증을 수동 실행했다. 정규 CI 여섯 작업과 예행연습의 소스 검사가 모두 통과했다. Linux amd64에서 한 번 빌드한 아카이브를 각 러너에서 검사했다. 초안 생성 작업은 건너뛰었고, 검증 전후 GitHub의 릴리스 목록이 같았으며 예행연습 태그가 생성되지 않았음을 확인했다. [정규 CI](https://github.com/uknowpro/kubewiser/actions/runs/48173267388) · [패키지 예행연습](https://github.com/uknowpro/kubewiser/actions/runs/48173376856)

| 패키지 실행 환경 | GitHub 작업 |
| --- | --- |
| Linux amd64 | [147859791287](https://github.com/uknowpro/kubewiser/actions/runs/48173376856/job/147859791287) |
| Linux arm64 | [147864201456](https://github.com/uknowpro/kubewiser/actions/runs/48173376856/job/147864201456) |
| macOS Intel | [147864201548](https://github.com/uknowpro/kubewiser/actions/runs/48173376856/job/147864201548) |
| macOS Apple Silicon | [147864201447](https://github.com/uknowpro/kubewiser/actions/runs/48173376856/job/147864201447) |
| Windows amd64·386 | [147864201547](https://github.com/uknowpro/kubewiser/actions/runs/48173376856/job/147864201547) |

아티팩트 `16223434545`를 내려받아 GitHub API의 ZIP SHA-256 `c199d6a61e633035245f1408b75fc7cf24f3084a4a547b1113d87ffb1a73a3cc`과 대조했다. 플랫폼 아카이브 6개, Helm 차트, 데모 ZIP의 체크섬과 두 라이선스를 검증했다. 실행 로그에서 여섯 아키텍처의 패키지 CLI와 PR 검토 ZIP 검증을 확인했고, 다운로드한 Windows amd64·386 패키지로도 재현했다. 두 macOS 아키텍처에서 GitHub 러너의 네이티브 실행을 확인했다. 배포용 태그와 게시한 배포 파일의 실제 다운로드 검증은 최종 릴리스 인수에 남아 있다. [패키지 검증 명령](../scripts/verify-release.sh)

### 라이선스 정리 후 패키지와 Operator 이미지

커밋 `97876b4e05a1c03c48454fda530a9df518604e9c`의 GitHub 예행연습에서 플랫폼 패키지 6개, Helm 차트, 데모 ZIP을 만들었다. 여섯 아키텍처에서 같은 패키지로 CLI와 PR 검토 ZIP을 검증했다. 아티팩트 `16227182779`의 ZIP SHA-256은 `df40b801aecbeaa35d31c15dcbb10eaf85de34f02d6a8ec9d713e7c690bcf0f0`이다. 다운로드한 아카이브 여덟 개에서 PolyForm 원문과 과거 프로젝트 MIT 사본의 제외를 확인했다. 바이너리 아카이브 여섯 개의 제3자 고지는 Git 원본 바이트와 일치했다. 예행연습 전후 GitHub 릴리스 목록을 대조했고 초안 생성 작업은 건너뛰었다. [패키지 예행연습](https://github.com/uknowpro/kubewiser/actions/runs/48182200086)

같은 커밋의 `Dockerfile.operator`를 격리 Linux amd64 VM의 BuildKit에서 빌드했다. OCI 이미지 매니페스트는 `sha256:0590b48151e279c56287285b5fb35583236aab6fefa228867ec24c4179a04438`, VM에서 옮긴 OCI 아카이브의 SHA-256은 `51981efe67b759ba20ea9275b24940d3bdab6bdd5c4f6eb04cc87235c67a0743`이다. 레이어의 `LICENSE`와 `THIRD_PARTY_NOTICES.txt`를 체크아웃의 원문과 대조했고 과거 MIT 사본이 없음을 확인했다. `runc`에서 실행한 Operator는 OCI 레이블과 같은 버전과 정확한 빌드 커밋을 출력했다. [Operator 이미지 설정](../Dockerfile.operator)

Windows amd64 CI에서 두 검토가 같은 시각으로 기록돼 이력 테스트의 순서 가정이 드러났다. 최신순을 검증하는 입력에는 고정 시각을 사용하고, 같은 시각의 이력은 별도 테스트에서 검토 ID 순서로 확인한다. 두 테스트를 Windows amd64·386에서 각각 100회 반복했고 전체 Go 테스트도 통과했다. 수정 커밋 `026f62a`의 GitHub CI 여섯 작업도 통과했다. [실패한 Windows 실행](https://github.com/uknowpro/kubewiser/actions/runs/48182090128/job/147887463662) · [수정 후 CI](https://github.com/uknowpro/kubewiser/actions/runs/48183082925)

릴리스 검사에 바이너리 아카이브의 제3자 고지 원문 대조와 모든 아카이브의 `LICENSE-MIT` 검색을 추가했다. 위 GitHub Actions 아카이브를 받아 Windows amd64·386에서 새 검사로 실행했다. 별도 사본에서 고지를 누락하거나 변경하고, Windows ZIP 및 Helm 아카이브에 `LICENSE-MIT`를 추가했다. 각 사본의 SHA-256을 다시 만들어 체크섬 검사를 통과시킨 뒤, 고지 누락·변조와 과거 라이선스 재포함 때문에 거부되는 것을 확인했다. [릴리스 검사](../scripts/verify-release.sh)

태그 작업은 GitHub 초안에 첨부된 파일의 이름, 업로드 상태와 SHA-256을 검사 완료한 아티팩트와 대조한다. 같은 태그에 기존 초안이 있으면 첨부 파일 검사를 다시 실행한다. 이미 게시됐거나 같은 태그가 여러 번 나타나는 경우에는 생성 단계가 실패한다. 기존 공개 `v0.3.0-alpha.3`의 첨부 파일 10개를 GitHub에서 조회해 보관본과 대조했다. 빌드 정보 변조와 Helm 차트 누락 사본은 거부됐다. 초안 없음, 기존 초안, 게시 완료, 중복, 조회 실패 분기는 격리된 명령 시험으로 확인했다. 다음 배포 태그에서 실제 초안에 대한 자동 검사를 실행한다. [초안 워크플로](../.github/workflows/release.yml) · [공개 버전](https://github.com/uknowpro/kubewiser/releases/tag/v0.3.0-alpha.3)

### 현재 후보 패키지 검증

#### 후보 `051b800`

작업 233–237의 예행연습으로 `051b80035336b2fa7792f1e4c2df8dd8c67aee25`에서 `v0.0.0-release-rehearsal`을 만들었다. 소스 검사 여섯 작업을 통과했고 같은 아티팩트에서 Linux amd64·arm64, macOS Intel·Apple Silicon, Windows amd64·386의 CLI와 PR 검토 ZIP을 실행했다. Linux 두 배포 아카이브에서 Operator 버전도 확인했다. GitHub의 릴리스 초안 작업은 건너뛰었고 실행 전후 릴리스와 태그 목록을 대조했다. [예행연습](https://github.com/uknowpro/kubewiser/actions/runs/48213729993)

아티팩트를 다시 내려받아 플랫폼 아카이브 6개와 Helm 차트, 데모 ZIP의 체크섬을 대조했다. 플랫폼 아카이브 여섯 개의 국문·영문 README, 프로젝트 라이선스, 제3자 고지가 Git 원본과 일치했다. 다운로드한 Windows 두 CLI가 기준 `ef598d3`에서 만든 v1 번들을 읽었고, 후보 CLI에서 새로 만든 v1 ZIP을 푼 뒤 기준 CLI로 같은 검토 기록을 확인했다. 두 Windows CLI로 스냅샷과 같은 범위의 합성 Hubble 드롭은 게이트가 차단하고, 다른 클러스터로 표시된 흐름은 경로에 연결되지 않는 것도 확인했다. [패키지 아티팩트](https://github.com/uknowpro/kubewiser/actions/runs/48213729993/artifacts/16241329488)

같은 Git 커밋과 버전으로 `Dockerfile.operator`의 Linux amd64 OCI 이미지를 별도 BuildKit에서 빌드했다. OCI 레이블과 `runc`에서 실행한 바이너리의 버전·커밋을 배포 `build-info.txt` 및 새 검토 번들의 `review.json`과 대조했다. 이미지의 라이선스와 제3자 고지도 Git 원본과 일치했다. [Operator 빌드](../Dockerfile.operator)

| 검증 대상 | SHA-256 |
| --- | --- |
| GitHub Actions 아티팩트 `16241329488` | `469af114ffd6beda8c4acf67621ac3a5b9e6bfb544cf3d276f7180625da023c5` |
| Linux amd64 OCI 매니페스트 | `b1b5bf50d5a596b7dd60373286864e5a65499ad905dad8e9abddb39c8706c731` |
| Linux amd64 OCI 아카이브 | `25a5d44b2f9cc4ada32233e6bd87f8ced48528d42c205dd798cae756df1f8b0c` |

#### 후보 `fc0f241`

커밋 `fc0f24125e846883c7242aac8ceaaa507916cdef`에서 일반 CI 여섯 작업과 릴리스 예행연습이 모두 통과했다. 빌드한 아카이브를 Linux amd64·arm64, macOS Intel·Apple Silicon, Windows amd64·386에서 실행해 CLI 버전과 PR 검토 ZIP을 검증했다. [일반 CI](https://github.com/uknowpro/kubewiser/actions/runs/48190293845) · [릴리스 예행연습](https://github.com/uknowpro/kubewiser/actions/runs/48190352836)

아티팩트 `16231912255`를 다시 내려받아 SHA-256 `442d3ca04f8b0b204f2bd994b74022bfa26aefd8714c2518161386d1067c70e8`을 대조했다. 플랫폼 아카이브 6개, Helm 차트, 데모 ZIP의 체크섬과 라이선스를 검사했고 Windows 두 아키텍처의 CLI와 검토 ZIP을 다시 검증했다. Helm `v3.19.0`에서 패키지 차트와 소스 차트의 렌더링이 일치했고, 다이제스트 이미지 참조와 세 경보 규칙, 모니터링이 꺼진 기본값을 확인했다. 실제 배포용 태그 실행과 공개 배포 파일의 다운로드 검증은 최종 릴리스 인수에 남아 있다. [패키지 아티팩트](https://github.com/uknowpro/kubewiser/actions/runs/48190352836/artifacts/16231912255)

#### 후보 `c4edb43`

작업 233–237의 검증용 버전 `v0.0.0-stage24.c4edb43`을 깨끗한 체크아웃에서 빌드했다. 배포 파일 8개와 두 라이선스, 앱 데모의 내부 체크섬을 대조했다. Windows amd64·386과 격리 Linux amd64·arm64에서 아카이브를 풀어 CLI 버전과 PR 워크플로를 검증했다. 이력의 기준·후보 SHA 구분과 검사 ID가 틀린 ZIP의 가져오기 거부를 재현했다. Windows 두 아키텍처는 전체 Go 테스트와 vet도 통과했다. Linux 두 아키텍처에서는 AKS·CEL·지원 수명·cgroup 검사 중 네트워크 시스템 호출이 없음을 확인했고 10,000개 리소스의 스키마 검사도 통과했다. macOS Intel·Apple Silicon은 Mach-O 아키텍처, 빌드 정보, 별칭의 바이트를 대조했다. macOS 실행은 호스팅 인수에 남아 있다. [배포 검증](../scripts/verify-release.sh)

배포 Helm 차트를 로더로 읽어 해당 버전의 Deployment, 서비스 계정, CRD를 확인했다. 같은 소스로 BuildKit에서 Linux amd64 OCI를 내보내 두 라이선스와 제3자 고지의 원문을 검증했다. `runc`로 실행한 Operator와 OCI 레이블의 버전·커밋이 Windows 배포 파일의 `build-info.txt` 및 실제 검토 번들의 `review.json`에 일치했다. 기준 CLI `ef598d3`의 v1 보고서를 후보 CLI로 검증했다. 후보가 만든 v1 ZIP을 푼 뒤 기준 CLI로 확인한 메타데이터와 여섯 파일이 원본과 일치했다. [번들 호환 절차](releases.md#pr-review-pilot-compatibility)

| 검증 대상 | SHA-256 |
| --- | --- |
| Linux amd64 OCI 매니페스트 | `0b75e7aaaa65b2985426270e630bdc50da96043084f5f5993251701c460c6b5b` |
| Linux amd64 OCI 아카이브 | `e96ebe7a3c27ad044d0318a724ce7f5c7e56de9387a4f88caeb78606c0eaa22e` |
| Windows amd64 배포 ZIP | `190c71edda93f4060f5a138257d45a2c82d840e28c0b7150776c036631271dd6` |

#### 이전 후보 검증

앞선 후보 커밋 `0d2587c`를 Windows의 새 체크아웃에서 검증용 버전 `v0.0.0-stage24.0d2587c`로 빌드했다. `core.autocrlf=true`에서도 라이선스와 릴리스·데모 스크립트는 LF로 체크아웃됐다. 같은 [검증 명령](../scripts/verify-release.sh)을 Windows와 격리 Linux amd64·arm64에서 실행했다. 플랫폼별 6개 아카이브, Helm 차트, 데모 ZIP의 목록·체크섬·라이선스와 두 언어의 데모를 확인했다. Linux 두 아키텍처에서 패키지 CLI와 Operator를 실행해 버전·커밋을 대조했다. 데모 게이트는 기준안 통과, 후보 차단을 재현했다. 체크섬 누락·중복, 추가 아카이브, 잘못된 빌드 커밋과 원문을 바꾼 라이선스를 각각 거부했다. [GitHub 릴리스 워크플로](../.github/workflows/release.yml)

Windows amd64·386과 격리 Linux amd64·arm64에서 패키지 CLI로 PR 검토를 만들고 ZIP으로 옮겼다. 원본과 검증 후의 요약이 일치했고, 번들의 빌드 버전·커밋과 두 언어의 HTML을 확인했다. Windows 패키지로 실제 워크플로의 셸을 검증하는 스크립트를 다시 실행했다. 통과·차단·입력 오류, PR 리비전 변경과 다운로드 정보가 없는 경우를 재현했다. macOS Intel·Apple Silicon 패키지는 아키텍처와 내장 빌드 커밋을 대조했다. [PR 워크플로 재현](../scripts/verify-pr-review.sh)

공개 `v0.3.0-alpha.3` Windows 패키지와 데모 ZIP으로 현행 오프라인 설치·이전 검토·보고서 압축 절차를 실행했다. 공개 체크섬이 일치했고 후보 네트워크 차단 한 건과 국문 HTML을 확인했다. [폐쇄망 사용 절차](releases.md#offline-transfer-and-report-retention--폐쇄망-전달과-보고서-보관)

작업 237에서는 후보 CLI로 기준 커밋 `ef598d3`에서 만든 v1 검토 디렉터리를 ZIP으로 검증했다. 복귀 시험에서는 후보가 만든 v1 ZIP을 디렉터리로 풀고 기준 CLI의 `review verify --bundle`로 원래 판정과 후보 빌드 커밋을 읽었다. [버전별 검토 번들 사용법](releases.md#pr-review-pilot-compatibility)

작업 235에서는 같은 커밋의 `Dockerfile.operator`를 BuildKit으로 빌드했다. OCI 레이블과 `runc`에서 실행한 Operator의 버전·커밋이 Windows 패키지의 `build-info.txt`와 검토 번들의 `review.json`에 일치했다. 이미지에 포함된 프로젝트 라이선스와 제3자 고지를 원문과 대조했다.

| 검증 대상 | SHA-256 |
| --- | --- |
| Linux amd64 OCI 이미지 매니페스트 | `647fcbcf63a49fd0726e2f2309478389159a06cd25039baa3309ac323bacaf2f` |
| Linux amd64 OCI 아카이브 | `47d59c7ff1329a3c38bb4be2ea508403e1c634e870a251666024eadfc6bc7992` |
| Windows amd64 릴리스 ZIP | `474636b57d28793c43b3547a46e27c8ed3bcd765e7a25c554432b4a94c388fb0` |

후속 후보 `8e84898`은 깨끗한 체크아웃에서 `v0.0.0-stage24.8e84898`로 다시 패키징했다. 플랫폼별 아카이브 6개, Helm 차트, 데모 ZIP의 체크섬·라이선스와 두 언어의 데모를 검증했다. Windows amd64·386과 격리 Linux amd64·arm64에서 패키지로 검토 ZIP을 생성하고, 실행 파일·빌드 메타데이터·검토 기록의 버전과 커밋 및 두 보고서와 요약의 `network-review/v1`이 일치함을 확인했다. macOS 두 패키지는 아키텍처와 빌드 커밋을 대조했다. [패키지 검증 명령](../scripts/verify-release.sh)

`88d3142`에서 내부 업무용 PolyForm 원문과 기존 MIT 고지를 함께 패키지에 넣었다. 검증용 버전 `v0.0.0-license.88d3142`의 플랫폼별 아카이브 6개와 차트·데모 아카이브에서 두 파일의 원문과 체크섬을 대조했다. [라이선스 적용 범위](../README.ko.md#라이선스)

`uknowpro/xdocs`의 원격 `LICENSE`와 Kubewiser의 현행 `LICENSE`가 동일한 Git 블롭 `2cbd67a66dff2d0037e00787e5856c64dc1675a1`임을 확인했다. 당시 예행연습에 포함한 MIT 원문은 공개 `v0.3.0-alpha.3` 태그의 `LICENSE`에 있다. 현재 소스와 새 패키지는 프로젝트의 PolyForm `LICENSE`를 사용한다. 바이너리 배포물과 Operator 이미지에는 제3자 고지를 계속 포함한다. [xdocs 라이선스](https://github.com/uknowpro/xdocs/blob/main/LICENSE) · [이전 태그의 MIT 원문](https://github.com/uknowpro/kubewiser/blob/v0.3.0-alpha.3/LICENSE)

작업 234~236에서 후보 `88da640`을 `v0.0.0-stage24.88da640`으로 패키징하고 Windows amd64·386 및 네트워크가 분리된 Linux amd64·arm64에서 검증했다. 플랫폼별 아카이브 6개, 차트, 데모 ZIP의 체크섬과 두 라이선스 원문이 일치했다. 데모 ZIP만 풀어 기준안 통과(`0`)와 후보 차단(`1`)을 재현하고, 같은 입력으로 별도 PR 검토 번들을 생성·압축·검증했다. 검토 JSON의 버전·빌드 커밋과 두 언어의 HTML을 확인했다. macOS Intel·Apple Silicon 패키지의 Mach-O 아키텍처, 내장 빌드 정보와 CLI 별칭을 대조했다. macOS 호스트에서의 실행 검증은 남아 있다. [패키지 검증 명령](../scripts/verify-release.sh)

작업 113·233의 태그 워크플로는 동일한 릴리스 파일을 Actions 아티팩트 ID로 전달한다. 패키징 작업에서 Linux amd64 아카이브를 실행한다. 별도 작업에서 Linux arm64, macOS Intel·Apple Silicon과 Windows amd64·386 아카이브를 실행한 뒤 초안 생성 작업이 이어진다. 새 `--require-native` 검사를 후보 `88da640`의 기존 아카이브로 Windows 두 빌드와 격리 Linux 두 아키텍처에서 통과했다. 임시 사본으로 아카이브 이동을 재현했고 미지원 호스트가 필수 실행 검사에서 종료 코드 `2`를 반환하는 것도 확인했다. 워크플로는 actionlint를 통과했다. GitHub에서의 아티팩트 전달과 macOS 실행은 실제 태그 인수에서 확인한다. [릴리스 워크플로](../.github/workflows/release.yml)

#### Linux 소스 동시성 검증

작업 111·113·117에서 `7051867` 소스를 Go 1.27.4로 격리 Linux amd64·arm64에서 실행했다. arm64는 전체 `go test -race`와 `go vet`를 통과했다. amd64는 CLI와 MCP의 네트워크 비교 결과를 대조하는 테스트 한 건이 15초의 고정 제한에 걸렸다. 두 CLI·MCP 결과 대조 테스트가 Go 테스트 실행기의 컨텍스트를 따르도록 수정했다. 수정 후 Windows의 전체 Go 테스트와 vet가 통과했다. 같은 수정 커밋 `f271f29`를 네트워크가 분리된 Linux amd64에서 Go 1.27.4로 다시 실행해 `go test -race -mod=readonly -count=1 -timeout=20m ./...`와 `go vet -mod=readonly ./...`가 모두 성공했다. [CLI·MCP 비교 회귀](../internal/cli/network_review_test.go)

### 다음 인수 순서

작업 240의 다음 순서는 아래 인수 결과로 판단한다. 첫 팀의 판정·접근 기록과 다음 팀의 수요를 받으면 확인한 사례를 기준으로 우선순위를 다시 정한다.

| 순서 | 남은 인수 | 필요한 증거 |
| --- | --- | --- |
| 1 | 합성 PR의 팀 리뷰어 인수 (008–010) | 기록된 PR·검사·ZIP을 대상으로 별도 리뷰어가 근거를 열고 실제 접근 범위를 대조한다. [파일럿 인수 절차](platform-pilot-acceptance.md) |
| 2 | 팀의 차단 모드 전환 판단 (011–040) | 실제 fork 체크, 리뷰어의 근거 탐색, 팀 관찰 표본·오탐·오류와 전환 및 복귀 책임자. [전환 인수](platform-pilot-acceptance.md#관찰-모드에서-차단-모드로-전환) |
| 3 | 다팀 도입과 운영 확장 인수 (121–230) | 두 번째 팀의 저장·조회·격리 수요와 승인된 분석·클러스터·알림 입력. 각 단계의 팀 담당자와 실제 인수 환경을 기록한다. |
| 4 | 배포 범위 확정과 최종 후보 인수 (231–239) | 승인된 버전과 공개 범위, 최종 태그 작업의 네이티브 패키지 검사, 게시한 파일의 실제 다운로드와 해시. [릴리스 절차](releases.md#github-release) |

### Operator 이미지 재현

커밋 `11b6c40780226521ab8d43a6b921684418058332`의 `Dockerfile.operator`를 Linux amd64 VM에서 BuildKit `v0.35.0`으로 빌드했다. 빌드 버전은 `v0.0.0-dockerfile-rehearsal`이다. `golang:1.27.4`는 `sha256:6c84d962396dfb090cedb41e7ec9e9f979888641bb159a317a2bcb11c4f99bd5`로 해석됐다. OCI 레이블의 버전·커밋, 이미지의 실행 사용자 `65532:65532`, 내장 `LICENSE`와 `THIRD_PARTY_NOTICES.txt`를 확인했다. BuildKit이 내보낸 이미지의 파일로 격리 `runc` 컨테이너를 실행했으며, `kubewiser-operator --version`의 버전과 커밋이 레이블과 일치했다. [BuildKit v0.35.0](https://github.com/moby/buildkit/releases/tag/v0.35.0)

| 검증 대상 | SHA-256 |
| --- | --- |
| Linux amd64 OCI 이미지 매니페스트 | `5f01fcf1c1c27542f3d84a8176b8812b30420ecd019a03374390688d81aea7aa` |
| VM에서 옮긴 OCI 아카이브 | `b75f369ef500051850c3fc7829f366697ee00eb0a186f39d27d8bcdec69ba52f` |
| 동일 커밋·버전의 Windows amd64 릴리스 ZIP | `951ddfae3f37cd9c9d5d4600547ef56395d7036da8bf4a4fb74e1e2aa13ddf75` |

Windows ZIP에서 꺼낸 CLI와 `build-info.txt`의 버전·커밋이 위 OCI 레이블과 일치했다. 그 CLI가 생성한 검토에서 후보 차단 한 건을 확인했고, ZIP을 만든 뒤 다시 검증해 `review.json`이 같은지 대조했다. GitHub와 레지스트리 게시 후의 다운로드 검증은 최종 인수에 남아 있다.

작업 203–205·209의 로컬 증거로, 같은 OCI 아카이브를 격리 K3s `v1.35.0+k3s1`에 배포했다. Pod의 이미지 매니페스트와 `NetworkReview`의 버전·커밋을 대조했다. Operator를 멈추고 후보 ConfigMap을 삭제하자 기존 상태가 그대로 남았다. 재시작 뒤 `EvidenceMissing`과 새 시도 시각이 기록됐으며 이전 성공 시각은 유지됐다. 후보 입력을 통과하는 매니페스트로 복구하자 같은 세대 1에서 후보 리소스 버전이 `356`에서 `408`로 바뀌고 차단이 한 건에서 0건으로 줄었다. 같은 소스의 릴리스 CLI에서 저장 상태를 읽어 누락과 복구를 확인했다. Helm 갱신과 제거도 확인했다. 제거 후 CRD의 최종 검토가 유지됐다. [Operator 운영과 저장 상태](operator.md)

작업 202·204·208·210에서 `review operator`가 저장 객체의 마지막 시도·성공 시각과 현재·후보·게이트 리소스 버전을 노출하도록 확장했다. 위 OCI 이미지를 다시 배포해 실제 K3s 객체와 요약을 대조했다. 입력 누락 시 시도 시각은 바뀌고 이전 성공 시각은 유지됐다. 복구 후에는 같은 세대에서 새 후보 버전과 두 시각을 확인했다. Windows amd64 전체 테스트와 vet, Windows 386 및 격리 Linux arm64의 관련 회귀에서 기존 객체와 대기·누락·복구·이전 세대 상태를 확인했다. [요약과 검토 연결 방법](operator.md)

### 배포 패키지로 반복 검토와 입력 복구 재현

네트워크 인터페이스 없이 시작한 격리 K3s `v1.35.0+k3s1`에서 `97876b4e05a1c03c48454fda530a9df518604e9c`의 OCI 이미지, GitHub Actions가 빌드한 Helm 차트·Linux amd64 CLI·데모 입력을 함께 사용했다. Pod의 이미지 ID `sha256:0590b48151e279c56287285b5fb35583236aab6fefa228867ec24c4179a04438`와 컨테이너의 실행 버전을 확인했다. 저장된 `NetworkReview`와 `review operator` 요약에는 이미지와 같은 빌드 커밋이 기록됐다. [검증에 사용한 패키지](https://github.com/uknowpro/kubewiser/actions/runs/48182200086)

Operator를 중지하고 후보 ConfigMap을 지운 동안 저장 상태가 유지됐다. 재시작 후 `EvidenceMissing`과 새 시도가 기록됐고 마지막 성공 시각은 보존됐다. 기준과 같은 매니페스트로 후보를 복구하자 세대 1에서 후보 리소스 버전이 `356`에서 `409`로 바뀌고 차단이 1건에서 0건으로 줄었다. 각 성공 시점에 K3s에서 세 ConfigMap을 내보내 입력 해시와 리소스 버전을 대조하고, 배포 CLI로 별도 검토 ZIP을 생성해 같은 판정을 확인했다. Helm 갱신과 제거 후 최종 검토 객체의 보존도 확인했다. [Operator 상태와 검토 번들](operator.md)

| 검토 시점 | 후보 리소스 버전 | 차단 | VM 실행에서 검증한 ZIP SHA-256 |
| --- | --- | ---: | --- |
| 복구 전 | `356` | 1 | `9b686627fba414085e61b7556cbe567699a57d83ba7716274bda24c2522d8e08` |
| 복구 후 | `409` | 0 | `2d03c362d2c8690319635692411df2f96fb7620ef3484f4425fa1cdd635fdf0d` |

같은 OCI 이미지로 `image.digest`를 지정해 재설치했다. 값에 함께 넣은 태그는 시험 레지스트리에 등록되지 않았으며, Pod의 이미지 참조와 실제 실행 이미지 ID는 모두 `sha256:0590b48151e279c56287285b5fb35583236aab6fefa228867ec24c4179a04438`를 가리켰다. Helm 갱신에서 폴링 간격을 5초에서 10초로 바꾸고 1번 리비전으로 롤백하자 5초 설정과 같은 이미지 다이제스트가 복원됐다. 두 Windows 아키텍처의 전체 Go 테스트에서 태그 설치, 다이제스트 우선 적용, 잘못된 다이제스트 및 이미지 버전 누락 거부를 확인했다. [다이제스트 배포](operator.md) · [차트 회귀](../internal/controller/chart_test.go)

### Operator 결과와 저장 PR 번들의 입력 대조

작업 202·210에서 네트워크가 분리된 K3s `v1.35.0+k3s1`에 로컬 시험 빌드의 Operator를 배포했다. 같은 매니페스트와 Hubble 흐름, 게이트로 합성 PR 번들을 생성했다. Kubernetes API에서 받은 ConfigMap 데이터와 저장된 `NetworkReview`의 입력 SHA-256을 대조했다. 객체를 저장한 뒤 API 서버를 중지하고 주소를 제거했다. 번들 디렉터리와 ZIP에서 같은 검토 ID, 두 커밋과 차단 결과를 오프라인으로 읽었다.

| 저장한 상태 | 후보 리소스 버전 | 번들과의 입력 대조 |
| --- | --- | --- |
| 최초 검토 | `356` | 일치, 차단 한 건 |
| 주석만 추가한 후보 | `362` | 후보 매니페스트 해시가 다름, 차단 한 건 |
| 후보 ConfigMap 삭제 | 해당 없음 | 현재 입력 근거 없음, 이전 성공 시각 유지 |
| 원래 후보로 복구 | `384` | 다시 일치, 차단 한 건 |
| 기존 형식의 상태 예제 | `23` | 검증된 번들 참조 표시, 입력 해시 없음 |

첫 네 사례의 객체 UID와 세대 1은 같았다. CLI 회귀에서는 정책 인벤토리 설정 변경, 저장 ZIP 손상, 매니페스트 하나를 담은 v2 목록, 여러 파일을 담은 v2 목록을 별도로 확인했다. 팀의 실제 PR 번들과 클러스터 상태 인수는 파일럿 환경에서 확인한다. [오프라인 입력 대조 명령](operator.md#compare-a-saved-result-with-a-pr-review) · [CLI 회귀](../internal/cli/review_bundle_test.go) · [상태 갱신 회귀](../internal/controller/controller_test.go)

같은 CLI와 Operator를 커밋 `c2dd9fd`에서 빌드해 GitHub 합성 PR #5의 실제 차단·통과 ZIP도 대조했다. 보관 사본의 SHA-256이 GitHub API와 일치했고, 두 SHA의 Git 입력 바이트가 각 번들의 입력 해시와 일치했다. 해당 바이트를 격리 K3s의 ConfigMap에 넣었다. 같은 세대에서 차단 후보의 리소스 버전 `356`을 통과 후보 `362`로 바꾸고 검토 상태를 저장했다. API를 끈 뒤 `review verify --expect`로 두 ZIP의 체크섬과 검사 출처를 검증하고 네 조합을 비교했다. 같은 후보끼리는 입력과 차단 건수(1·0)가 일치했다. 서로 바꿔 넣으면 `after.manifest` 차이가 표시됐다. 네 결과에서 실제 PR 번호·검사 ID·기준 및 후보 SHA를 대조했다. [차단 ZIP과 검사](https://github.com/uknowpro/kubewiser/actions/runs/48209896464/artifacts/16239563600) · [통과 ZIP과 검사](https://github.com/uknowpro/kubewiser/actions/runs/48210418156/artifacts/16240133182)

### API 응답 지연과 상태 갱신 충돌 복구

작업 205에서 같은 Operator 이미지를 네트워크가 분리된 K3s `v1.35.0+k3s1`에 배포했다. Operator Pod만 사용하는 API 전달 경로를 일시 중지하고, 별도의 관리자 연결에서 검토 스펙을 세대 2로 바꿨다. Operator의 10초 제한에 걸려 검토 목록 조회가 실패했고 `kubewiser_review_sync_success`가 0이 됐다. 저장 상태의 관측 세대는 1이었으며 마지막 시도·성공 시각과 차단 한 건도 그대로였다. 연결을 복원하자 같은 객체에 세대 2, 후보 ConfigMap 리소스 버전 `375`, 차단 0건이 저장됐고 동기화 지표가 1이 됐다. [클라이언트 시간 제한](../cmd/kubewiser-operator/main.go)

별도 검증용 승인 웹훅으로 세대 3의 상태 갱신을 잠시 멈춘 사이, 관리자 연결에서 같은 객체에 주석을 저장했다. 첫 요청이 제출한 리소스 버전은 `392`, 주석 저장 뒤 버전은 `394`였다. API 서버 감사 로그에서 Operator의 상태 갱신이 HTTP 409로 끝난 뒤, 새 리소스 버전으로 재시도해 HTTP 200을 받은 것을 확인했다. 재시도 전 저장 상태는 세대 2였다. 복구한 객체의 버전 `397`에는 세대 3의 차단 한 건과 별도로 저장한 주석이 함께 남았다. 동기화 지표는 0에서 1로 복구됐고 분석 실패 카운터는 0을 유지했다. 검증 후 웹훅을 제거했다. [Kubernetes 리소스 버전과 충돌](https://kubernetes.io/docs/reference/using-api/api-concepts/#updates-to-existing-resources) · [동기화와 재시도](../internal/controller/controller.go)

### 네임스페이스 권한과 검토 처리량

작업 206·207에서 같은 OCI 이미지와 Helm 배포를 네트워크가 분리된 K3s `v1.35.0+k3s1`에 설치했다. `demo`의 실제 Operator 서비스 계정 자격으로 ConfigMap 한 건과 검토 목록을 읽었다. 같은 네임스페이스의 ConfigMap 목록·갱신, Secret 조회, 검토 스펙 갱신과 다른 네임스페이스의 ConfigMap 조회·검토 목록·상태 갱신, 클러스터 전체 검토 목록은 모두 HTTP 403이었다. Operator의 정상 상태 갱신은 `demo`에서 성공했다. 인접 네임스페이스에 같은 이름으로 입력을 준비하고 검토를 하나 등록했으며, 두 시험 뒤에도 해당 검토에 상태가 없고 리소스 버전이 `405`로 동일함을 확인했다. [Helm Role·RoleBinding](../charts/kubewiser/templates/controller.yaml)

각 시험에서 Operator를 중지하고 검토를 미리 등록했다. 다시 시작한 뒤 첫 목록 요청부터 마지막 상태 갱신 응답까지의 시간을 API 서버 감사 로그로 측정했다. 복제본 하나, 폴링 간격 5초, 검토 간격 300초로 합성 입력을 평가했다. API 클라이언트 제한은 초당 3건과 버스트 6건이며 목록의 페이지 크기는 50건이다. [클라이언트 설정](../cmd/kubewiser-operator/main.go) · [동기화 루프](../internal/controller/controller.go) · [Kubernetes 감사 로그](https://kubernetes.io/docs/tasks/debug/debug-cluster/audit/)

| 대기 검토 | 동기화 경과 | 목록 페이지 | ConfigMap 조회 | 상태 갱신 | 동시에 진행된 API 요청의 최댓값 | 평가 시간 합계 |
| --- | --- | --- | --- | --- | --- | --- |
| 12건 | 14.260초 | 1 | 36 | 12 | 1 | 10.400초 |
| 52건 | 67.905초 | 2 | 156 | 52 | 1 | 49.972초 |

52건 시험은 첫 목록의 연속 토큰으로 두 번째 페이지를 조회했다. 두 시험의 모든 검토가 `ReviewComplete`였고, 시도·완료 카운터가 각각 12건과 52건, 실패는 0건이었다. 평가 시간 합계는 Operator 메트릭에서 읽었으며 상태 갱신 시간은 동기화 경과에 포함된다. 이 시간은 단일 노드 격리 시험의 측정값이다. [평가 시간 지표](operator.md#operator-metrics-in-prometheus)

## 읽기 전용 스냅샷과 오프라인 재검증

작업 193–196·198–199의 격리 검증에서 외부 NIC가 없는 K3s `v1.35.0+k3s1`를 실행했다. `audit-collect`에 예제 Role을 바인딩한 시험용 ServiceAccount의 토큰으로 접속했다. API 서버의 TLS 인증서를 검증했다. kubeconfig의 기본 컨텍스트를 다른 이름으로 두고 `--context resolved-context --namespace audit-collect`를 명시했다. API 감사 로그의 계정·응답 코드와 저장된 스냅샷의 선택 컨텍스트, 네임스페이스, 서버 버전과 UTC 시작·종료 시각을 대조했다. [수집과 인수 절차](operations.md#collection) · [RBAC 예제](examples/collector-rbac.yaml) · [Kubernetes API 감사 로그](https://kubernetes.io/docs/tasks/debug/debug-cluster/audit/)

| 사례 | 실제 API 및 저장 결과 |
| --- | --- |
| 기본 수집 | `/version`과 지정 네임스페이스의 목록으로 17회 요청했다. 합성 ConfigMap 201개가 실제 continuation 토큰으로 두 페이지에 걸쳐 수집됐고 전체 리소스는 207개였다. |
| 권한과 지원 범위 | 노드와 StorageClass 조회를 요청했을 때 `HTTP 403`을 기록했다. 시험에서 `autoscaling/v2`를 비활성화해 HPA의 `HTTP 404`를 재현했다. 감사 로그에는 Secret, 다른 네임스페이스 또는 쓰기 요청이 없었다. |
| 수집 상한 | `--max-items 2`에서 리소스 2개와 `resource limit reached`를 저장했다. 보고서는 권한 거부, API 미지원, 수집 상한을 구별했다. |
| 입력 검증 | 유효하지 않은 네임스페이스와 `--qps NaN`은 종료 코드 2로 실패했다. 아주 낮은 유한 수집 속도는 요청을 만들지 않고 지정한 시간 한도를 기록했다. |
| 민감 필드 | ConfigMap의 `data`·`binaryData`, Pod의 주석·명령·인자와 환경 변수의 리터럴 값이 제거됐고 각 필드의 제거 경로를 확인했다. |

API 서버를 중단하고 VM의 API 주소를 제거한 뒤, 넘겨받은 스냅샷의 SHA-256 `064c4d4cc627de1191b0453189cf2bef3e9792e005bc4a8f4b40433252fc665a`가 원본과 일치함을 확인했다. 원본 매니페스트와 복사본에서 NodePort 노출 1건과 정책 격리 1건이 일치했다. 오프라인 스키마 검사에서 207개 문서와 HPA 수집 누락을 확인했고, 오프라인 네트워크 검사에는 옵션 수집의 권한 거부와 제한 수집의 상한도 표시됐다. 실제 팀의 대상 클러스터, 범위, 장기 보관 담당자와 인수 기록은 남아 있다.

### 저장 파일의 출처와 신·구 CLI 호환

작업 196·199에서 같은 격리 K3s에 수집을 다시 실행하며 승인된 인벤토리 표본 `inventory/k3s-rehearsal`을 명시했다. 수집 요약과 파일의 컨텍스트, 네임스페이스, 서버 버전, UTC 시각을 대조했다. 기본 수집은 `include_cluster_resources=false`를 기록했다. 노드와 StorageClass 조회를 요청한 수집은 `true`와 두 권한 거부를 함께 남겼다. [출처와 인수 형식](operations.md#collection)

API 서버를 끈 상태에서 `scan snapshot`, `scan network`, `diff`가 기본 수집의 SHA-256 `ca7297ce74966b638d256b5854d15466b93919b57e38b91dc4bb88d0d618ca6b`를 반환했다. `compare network`는 기준과 후보에 출처를 각각 유지했고 클러스터 자원을 요청한 스냅샷의 SHA-256은 `d7473be785b8701d7a3ec56b647fbdef0e48b8d0bc48b36e4a3bf5c752bd720a`였다. 같은 JSON의 끝에 줄바꿈을 추가한 복사본은 다른 SHA-256을 반환했다.

이전 수집기로도 새 v1 스냅샷을 검사해 노출·격리·누락이 일치함을 확인했다. 새 CLI는 추가 필드가 없는 기존 형식에서 식별자와 클러스터 자원 요청 여부를 추정하지 않았다. Windows와 로컬 MCP에서 저장 스냅샷의 동일 해시와 `HTTP 403` 근거를 확인했다. MCP 스키마 검사는 빈 매니페스트 입력 목록을 배열로 반환한다. [CLI 회귀](../internal/cli/snapshot_source_test.go) · [MCP 회귀](../internal/mcpserver/trust_test.go)

### 스냅샷과 Hubble 수집 범위 대조

작업 197에서 격리 K3s `v1.35.0+k3s1`로 수집한 스냅샷을 네 가지 합성 Hubble 입력과 대조했다. 수집 뒤 API 서버를 중지하고 주소를 제거했다. 네 경우 모두 동일한 스냅샷 SHA-256 `d12b31795f7f079f9d413365ed3c51247b875a02f50f3235e5d4fe27b20ab583`과 흐름 레코드 한 건이 보고서에 남았다.

| 수집 범위 | 수집 시간 관계 | 경로 관측 상태 | 미연결 흐름 | 관측 드롭 게이트 |
| --- | --- | --- | --- | --- |
| 같은 클러스터·소스 네임스페이스 | 동일 | 드롭 관측 | 0 | 차단 |
| 다른 클러스터 | 동일 | 수집 범위 불일치 | 1 | 통과 |
| 다른 소스 네임스페이스 | 동일 | 수집 범위 불일치 | 1 | 통과 |
| 같은 범위의 과거 관측 | 겹치지 않음 | 드롭 관측 | 0 | 차단 |

선언 경로가 없을 때도 범위가 다른 흐름의 제외 사유가 필수 경로 행에 표시됐다. CLI 회귀에서는 범위 메타데이터가 없는 기존 입력, 업그레이드 계획의 네임스페이스 기본값, 국문 HTML과 영문 Markdown을 확인했다. [수집 범위 설정](network-review.md) · [CLI 회귀](../internal/cli/snapshot_flow_scope_test.go) · [관측 상태 회귀](../internal/network/flow_capture_test.go)

## Operator 지표 검증

작업 211·213·214·217의 로컬 증거로, 격리 K3s `v1.35.0+k3s1`에서 실제 Operator의 `/metrics`를 수집했다. 차단 판정까지 끝난 검토 한 건, 대상 ConfigMap이 없는 검토 한 건, 잘못된 매니페스트로 실패한 검토 한 건을 만들었다. 시도 3건, 평가 완료 1건, 실행 실패 1건, 입력 누락 1건, 차단 판정 1건이 구별됐다. Prometheus 텍스트 파서로 평가 시간 표본 3개의 합계 `0.245543513`초를 읽었고 새 지표에 워크로드나 목적지 레이블이 없음을 확인했다.

Helm `v3.19.0`에서 렌더링한 세 경보 규칙을 `promtool v3.5.1`로 읽었다. 합성 시계열에서 차단 경보와 실행 실패 경보의 발생 및 해결 시점을 각각 대조했고, 수집 실패 상태와 다른 네임스페이스의 시계열은 차단 경보를 발생시키지 않았다. [운영 문서의 평가 시간 질의](operator.md#operator-metrics-in-prometheus)는 표본 평균 `0.25`초를 반환했다. [Prometheus 규칙 테스트](https://prometheus.io/docs/prometheus/latest/configuration/unit_testing_rules/)

작업 218·219의 로컬 검증에서는 같은 Helm 경보 식을 Prometheus `v3.5.1`과 Alertmanager `v0.35.1`에 적용했다. 루프백 시험에서는 `for`를 2초로 줄이고 합성 지표를 수집했다. 동일 경보의 발송 요청 5건이 수락되는 동안 웹훅 한 건만 도착했다. 차단이 해소되자 해결 알림을 받았다. 같은 네임스페이스·Service·경보에 silence를 적용한 동안 발송이 억제됐고, silence를 종료하자 아직 활성인 경보가 다시 전달됐다. 차단을 해제한 뒤 해결 알림을 한 번 받았다. 팀 수신처의 권한, 전달 경로와 담당자 인수는 승인된 환경에서 확인한다. [Alertmanager v0.35.1](https://github.com/prometheus/alertmanager/releases/tag/v0.35.1)

### 실제 Operator 지표에서 경보 전달까지

네트워크를 분리한 K3s `v1.35.0+k3s1`에서 다이제스트 `sha256:0590b48151e279c56287285b5fb35583236aab6fefa228867ec24c4179a04438`로 Operator를 설치했다. Helm이 만든 Service·ServiceMonitor의 셀렉터를 Pod 레이블과 대조하고 PrometheusRule의 규칙 세 개를 읽었다. Prometheus `v3.5.1`에는 해당 Pod의 `/metrics` 주소와 `namespace=demo`, `service=kubewiser-metrics` 레이블을 명시했다. 경보 수식은 유지하고 시험의 `for`는 2초로 설정했다. Alertmanager `v0.35.1`는 루프백 웹훅으로만 전송했다. [Operator 구성](operator.md#openshift-monitoring) · [Prometheus](https://github.com/prometheus/prometheus/releases/tag/v3.5.1) · [Alertmanager](https://github.com/prometheus/alertmanager/releases/tag/v0.35.1)

실제 차단 지표가 1일 때 `KubewiserRequiredPathReviewBlocked` 발생 알림을 한 번 수신했다. 후보 ConfigMap을 통과하는 입력으로 바꾸자 같은 검토 세대에서 후보 리소스 버전이 `372`에서 `385`로 바뀌고 `ReviewComplete`와 차단 0건을 확인했다. Prometheus에서 차단 지표가 0으로 내려갔고 같은 경보의 해제 알림을 한 번 받았다. 팀 인수에서는 실제 수집 설정과 승인된 수신처를 대조한다. [다이제스트 차트 CI](https://github.com/uknowpro/kubewiser/actions/runs/48186722878)

같은 이미지와 수집 경로에서 누락, 만료, 반복 실패를 검증했다. 시험에서는 1초마다 수집·평가하고 모든 규칙의 `for`를 2초로 설정했다. 반복 실패 집계는 15분에서 24초로 줄였고, Helm의 `monitoring.staleAfterSeconds`는 45초로 설정했다.

| 조건 | Operator 지표와 웹훅 결과 |
| --- | --- |
| 대상 ConfigMap 누락 | `EvidenceMissing` 상태에서 입력 누락 1건, 가장 오래된 성공 시각 0, 실패 0건을 확인했다. `KubewiserReviewEvidenceStale`이 발생했다. ConfigMap을 등록하자 같은 검토 UID와 세대에서 `ReviewComplete`로 바뀌고 입력 누락이 0건이 됐으며 해제 알림이 도착했다. |
| 검토 실행 반복 실패 | 잘못된 YAML로 검토 한 건이 `ReviewFailed`가 됐을 때 최소 6초 동안 경보가 없었다. 두 번째 검토가 같은 오류로 실패하자 `KubewiserReviewRepeatedFailures`가 발생했다. 두 검토를 정상 입력으로 복구하고 실패가 24초 집계 창에서 빠지자 해제 알림이 도착했다. 누적 실패 카운터는 2를 유지했다. |
| 마지막 성공 시각 만료 | 정상 검토 하나의 실행 간격을 30초에서 300초로 늘렸다. 입력 누락은 0건이었고 가장 오래된 성공 결과의 경과 시간이 47초일 때 `KubewiserReviewEvidenceStale`이 발생했다. 간격을 30초로 되돌리자 성공 시각이 갱신되고 경과 시간 7초에 해제 알림을 확인했다. |

루프백 수신 기록에서 차단·누락·반복 실패·만료의 발생과 해제가 각 한 건씩 순서대로 도착했다. 8건의 알림에서 `demo` 네임스페이스와 `kubewiser-metrics` Service 레이블을 대조했다. 팀의 수집 설정과 승인된 수신처 인수 기준은 단계 22에 기록했다. [Helm 경보 규칙](../charts/kubewiser/templates/monitoring.yaml)

### Prometheus Operator의 자동 수집 검증

작업 216·217에서 격리 K3s `v1.35.0+k3s1`에 공식 Prometheus Operator `v0.87.1`과 Prometheus `v3.5.1`을 설치했다. 공식 CRD가 Helm의 `ServiceMonitor`와 `PrometheusRule`을 수락했다. Prometheus와 설정 갱신기는 Prometheus Operator가 만든 StatefulSet에서 실행됐다. 공식 이미지의 Linux amd64 매니페스트와 레이어를 대조한 뒤 격리 시험의 레지스트리에서 사용했다. VM의 이미지 저장공간은 별도 tmpfs와 overlayfs로 구성하고 설정 갱신기의 CPU 제한은 200m로 시험했다. [Prometheus Operator v0.87.1](https://github.com/prometheus-operator/prometheus-operator/releases/tag/v0.87.1) · [Prometheus v3.5.1](https://github.com/prometheus/prometheus/releases/tag/v3.5.1)

Helm의 기본 수집 주기 30초와 경보 대기 시간 10분·5분·10분을 먼저 대조했다. 시험에서는 수집 주기를 3초, 수집 시간 제한을 2초로 설정했다. Prometheus가 자동으로 생성된 `serviceMonitor/demo/kubewiser/0`에서 `EndpointSlice`로 실제 Pod를 발견했다. 로드된 설정에는 정적 대상과 Pod IP가 없었다. `namespace=demo`, `service=kubewiser-metrics`, Pod 레이블이 붙은 차단 지표 1과 경보 규칙 세 개를 Prometheus API에서 확인했다. 기본 `for: 10m`에서 차단 경보는 `pending`이었다. [Helm 모니터링 리소스](../charts/kubewiser/templates/monitoring.yaml)

시험의 차단 경보 `for`만 2초로 바꾸자 기존 Prometheus Pod에서 새 규칙이 로드돼 경보가 `firing`이 됐다. Kubewiser Operator를 중지하자 수집 대상이 사라졌다. 통과하는 입력을 지정하고 재시작하자 Prometheus는 같은 수집 설정으로 새 Kubewiser Pod 주소 `10.42.0.5`를 발견했다. 이전 주소는 `10.42.0.3`이었다. 같은 검토의 관측 세대 2에서 차단 지표는 0, 경보는 `inactive`가 됐고 Prometheus Pod UID는 유지됐다. [일반 Kubernetes 설정 예제](operator.md#prometheus-operator-monitoring)

### Kubernetes에서 Alertmanager까지 경보 전달

작업 218·219에서 격리 K3s `v1.35.0+k3s1`에 Prometheus Operator `v0.87.1`, Prometheus `v3.5.1`, Alertmanager `v0.35.1`을 함께 실행했다. Alertmanager Pod는 Prometheus Operator가 만든 StatefulSet에 속했고 실행 이미지 ID를 공식 Linux amd64 매니페스트 `sha256:9c6c44a21180ab1aad3e3dd94a868ff0ac1870304414593d14bca5066eecf77d`와 대조했다. Prometheus는 `kubewiser-alerts`의 `web` Service 포트로 Alertmanager의 Pod를 자동 발견했다. [Alertmanager v0.35.1](https://github.com/prometheus/alertmanager/releases/tag/v0.35.1) · [수집 및 전달 설정](operator.md#forwarding-kubernetes-alerts)

Helm의 차단 규칙이 기본 `for: 10m`에서 `pending`에 들어가는 것을 확인한 뒤 시험용으로 `for`와 Prometheus의 재전송 간격을 2초로 설정했다. 실제 검토의 ConfigMap 참조를 바꾸어 차단·통과를 교대로 만들었다. Prometheus의 Alertmanager 전송 카운터가 1에서 5로 증가하는 동안 로컬 웹훅에는 경보 한 건만 도착했다. 경보의 이름·네임스페이스·Service와 `warning` 등급, `NetworkReview`에 대한 조치 안내가 수신 데이터에 들어 있었다. 검토가 통과하자 같은 경보의 해제 알림을 받았다.

같은 경보를 다시 발생시키기 전에 이름·네임스페이스·Service를 지정한 silence를 등록했다. Alertmanager의 상태는 `suppressed`였고 Prometheus 전송 카운터가 9에서 13으로 증가하는 동안 웹훅 수신 건수는 늘지 않았다. Silence를 종료하자 발생 알림을 한 번 받았다. 입력 복구와 Pod 교체를 확인한 시점에는 해제 알림도 수신했다. 네 알림은 모두 같은 경보 지문과 그룹 키를 가졌고, 복구 뒤 Prometheus의 `ALERTS`는 비어 있었다. 외부 팀 수신처와 담당자의 접근 권한은 팀 인수 항목이다.

## Operator 배포 복구 검증

작업 221의 배포 방식은 팀이 실행하는 검토 흐름에 따라 정한다.

- CLI와 GitHub Actions를 사용하는 팀은 대상 OS용 CLI 또는 고정된 워크플로 버전, 검토 입력과 게이트, ZIP을 보관할 위치를 정한다.
- 반복 검토를 운영하는 팀은 격리된 Kubernetes 네임스페이스, Helm 차트, 배포할 Operator 이미지와 입력 ConfigMap을 준비한다. 차트 값, 검토 스펙과 저장 상태, 입력 데이터와 관련 PR ZIP을 함께 보관한다. [Operator 백업과 복원](operator.md#backup-and-restore)
- 공유 배포를 사용하는 팀은 14–18단계의 보관·권한 요구를 확정하고 저장소 백업과 복원 책임, 검토 기록 접근, 보존 기간을 검증한다. 현재 검토 ZIP의 형식과 로컬 검증 명령을 인수에 사용한다. [검토 번들과 로컬 이력](platform-pilot.md#번들-및-이력)

격리 K3s `v1.35.0+k3s1`에서 공개 `v0.3.0-alpha.3`의 Linux 패키지와 Helm 차트를 게시된 SHA-256과 대조한 뒤 사용했다. 공개 패키지의 Operator 실행 파일을 시험 OCI 이미지로 묶어 설치했다. 후보는 커밋 `11b6c40`을 [BuildKit으로 빌드한 이미지](#operator-이미지-재현)다. 헬름 값, 입력 ConfigMap 데이터, `NetworkReview`의 스펙과 완료 상태, 입력으로 만든 검토 ZIP을 백업했다. [공개 패키지와 차트](https://github.com/uknowpro/kubewiser/releases/tag/v0.3.0-alpha.3)

작업 228의 로컬 검증에서 후보로 업그레이드하자 저장 상태에 빌드 커밋이 기록됐다. 입력 리소스 버전 세 개, 검토 세대 1과 차단 1건을 대조했다. Helm 롤백 후 이전 이미지와 5초 폴링 설정이 다시 적용됐다. 이전 Operator가 새 시도를 기록한 뒤에도 같은 검토 UID와 입력 리소스 버전, 차단 1건이 유지됐고, 현재 CLI로 두 형식의 저장 상태를 읽었다.

작업 225·227의 로컬 검증에서 원본 Operator를 0개 복제본으로 축소한 뒤 보관 ZIP을 오프라인으로 검증했다. 복사본의 SHA-256 `4fa9f4133ff9d646cc3941861740f0f72b2130d0b237799214e8529f4dc2f716` 및 검토 메타데이터가 원본과 일치했다.

작업 226·229·230의 로컬 검증에서는 백업을 새 K3s 클러스터로 옮겨 ZIP을 다시 검증하고 원래 이름인 `demo` 네임스페이스에 입력과 검토 스펙을 복원했다. Helm 값의 5초 폴링 설정과 후보 이미지 다이제스트를 확인했다. 네임스페이스와 검토의 UID는 새로 만들어졌고, 세 입력의 리소스 버전은 복원된 ConfigMap과 일치했다. 원본 입력 바이트, 집계와 차단 1건이 재현됐다. 설치 시작부터 검토 완료까지 19초였고, Helm 제거 뒤에도 저장된 검토 상태를 읽을 수 있었다. 다른 네임스페이스 이름으로 복원한 첫 시험은 분석 범위가 달라져 집계 일치 검사를 통과하지 못했다.

팀 환경의 백업 담당자, 보존 기간, 복구 목표 시간과 허용 데이터 손실은 실제 배포 시 확정한다. [백업 및 복원 절차](operator.md#backup-and-restore)

### ClusterIP 서비스 접근 검증

작업 223에서 네트워크가 분리된 K3s `v1.35.0+k3s1`에 Helm으로 Operator를 설치했다. K3s의 실제 kube-proxy를 nftables 모드로 실행했고 시험의 API Service와 메트릭 Service 주소를 호스트 인터페이스에 바인딩하지 않았다. Operator 서비스 계정은 설치 네임스페이스의 ConfigMap 조회, 검토 목록 조회, 검토 상태 갱신을 할 수 있었다. Secret 조회, 검토 스펙 갱신, 다른 네임스페이스의 ConfigMap 조회와 상태 갱신은 거부됐다. [Helm Role·RoleBinding](../charts/kubewiser/templates/controller.yaml) · [Kubernetes Service 라우팅](https://kubernetes.io/docs/reference/networking/virtual-ips/#nftables-proxy-mode)

서비스 계정 토큰을 마운트하지 않은 `observability`의 별도 Pod에서 `demo/kubewiser-metrics`의 ClusterIP `10.97.0.214:8080`에 직접 요청했다. HTTP 200, `kubewiser_review_sync_success=1`, 완료 한 건, 차단 한 건을 확인했다. EndpointSlice의 준비된 주소와 대상 Pod UID가 실제 Operator와 일치했고, kube-proxy의 nftables 규칙에도 같은 주소가 있었다.

Operator를 0개로 줄이자 준비된 엔드포인트가 없어졌고 같은 Service 주소에서 연결이 거부됐다. 읽기 Pod는 준비 상태를 유지했다. 후보 입력을 바꾸고 Operator를 다시 시작하자 새 Pod UID와 주소 `10.42.0.4`로 연결됐고, 같은 ClusterIP에서 HTTP 200과 정상 동기화가 돌아왔다. `NetworkReview`의 UID는 유지됐고 관측 세대 2에서 차단은 0건이었다. 정상 동작 확인에는 HTTP 응답, 동기화 지표와 실제 검토 완료를 사용했다. [메트릭 Service](../charts/kubewiser/templates/monitoring.yaml) · [Operator 지표](operator.md#operator-metrics-in-prometheus)

## Hubble 수집 범위의 기준·후보 대조

작업 062·063·069의 추가 검증으로 시작·종료가 같은 두 합성 Hubble 수집 요청에 다른 클러스터와 허용 필터를 기록했다. Windows amd64·386의 실제 CLI에서 기간은 `same`, 범위 차이는 `cluster_id`와 `allowlist`로 표시됐다. 주소 가림을 적용한 출력에 필터 값이 없었고 후보의 드롭 게이트는 한 건을 차단했다. 후보의 소스 네임스페이스만 검토 범위 밖으로 바꾸자 같은 두 흐름 그룹과 관측 시각이 남고 경로 판정에 연결되지 않았다. 이때 드롭 게이트 차단은 0건이었다. CLI 회귀에서 직접 비교와 PR 번들의 JSON·국문 및 영문 HTML·Summary를 대조했다. 필터 객체의 순서와 반복, 양쪽 중 한쪽에만 기록된 필터, 레코드 제한 방식도 별도로 검증했다.

같은 Windows CLI로 [실제 GitHub 합성 PR #5의 ZIP 두 개](#pr-5-필수-검사와-관찰-모드-복귀)를 `review verify --expect`로 다시 확인했다. 예전 `network-review/v1` 번들을 새 `network-review/v2` 번들과 비교하자 규칙 버전 차이가 표시됐다. 업그레이드 계획은 한국어 HTML에 수집 차이를 표시했고, 언어별 JSON은 동일했다. 팀의 실제 수집 범위와 보관 인수는 운영 환경에서 확인한다. [수집 범위 문서](network-review.md) · [PR 번들 회귀](../internal/cli/review_bundle_test.go) · [수집 범위 회귀](../internal/network/flow_capture_test.go)

## 검증 방법

`go test -count=1 ./...`과 `go vet ./...`로 기존 CLI와 비교 엔진을 함께 확인한다. `scripts/verify-pr-review.sh`는 Git 체크아웃을 고정해 정상·차단·오류와 기준 정책 선택을 재현한다. `TestReviewPilot` 계열은 ZIP과 디렉터리의 검증 일치, 누락과 변조, 경로 경계, v1 및 v2 형식, 재실행 출처, 파일 목록과 게이트 미리보기를 대조한다.

이번 변경은 Windows amd64 전체 Go 테스트와 vet, Windows 386의 CLI·번들 테스트, 네트워크를 분리한 Linux amd64의 파일럿 테스트를 통과했다. 임시 Git 저장소에서 실제 실행 셸을 재현했고 GitHub Actions YAML의 정적 검사도 통과했다. 호스팅된 첫 PR과 실제 사용자의 보고서 접근은 [파일럿 인수 절차](platform-pilot-acceptance.md)에서 확인한다. 워크플로 검사에 사용한 actionlint 1.7.12는 `job.workflow_repository`와 `job.workflow_sha`를 인식하지 않아 이 두 속성 진단만 제외했다. [GitHub 워크플로 출처 예제](https://docs.github.com/en/actions/reference/workflows-and-actions/contexts#example-usage-of-job-context-workflow-identity)

| 작업 | 회귀에서 확인한 증거 |
| --- | --- |
| 003–007·013 | 인수용 YAML에서 전체 엔진 SHA 한 곳과 같은 프로필을 관찰·차단 검사에 사용한다. 한 검사의 실패가 다른 검사를 취소하지 않도록 설정했다. 공개 기준 SHA를 채운 예제가 actionlint를 통과했다. Windows amd64와 격리 Linux amd64·arm64의 셸 회귀에서 YAML 주석만 추가한 별도 후보 커밋이 두 모드에서 통과했고, 검증된 번들의 기준·후보 SHA가 각 체크아웃과 일치했다. 차단·입력 오류 사례도 같은 회귀에서 통과했다. 실제 GitHub 검사 결론과 ZIP 다운로드를 승인된 저장소에서 확인했다. [호스팅 증거](#github-합성-pr-실행-기록) [인수용 호출 예제](examples/network-migration/github-pr-acceptance-workflow.yml) |
| 011–013·018 | 합성 PR 조회로 기준 브랜치·기준 SHA·후보 SHA 변경, 닫힌 PR, 조회 오류를 구분한다. 실제 임시 Git 체크아웃에서 기준 정책 변경 후 후보안을 다시 평가했다. 실제 PR에서 후보 업데이트가 이전 검사를 최신성 확인 단계에서 실패시키고, 고정된 후보를 새 기준 정책으로 검토한 두 검사가 성공했다. [호스팅 증거](#pr-2-리비전-및-기준-정책-재검증) |
| 014 | 임시 기준 저장소의 일반 브랜치에는 fork 후보를 두지 않고 `refs/pull/17/head`와 합성 `refs/pull/17/merge`를 만들었다. 프로토콜 v2의 깊이 1 fetch로 받은 후보 SHA를 기준 커밋의 정책으로 검토했다. 같은 매니페스트를 가진 합성 병합 SHA는 평가 전에 거부됐고 번들 및 업로드용 출력이 생성되지 않았다. Windows Git Bash와 격리 Linux amd64·arm64에서 재현했다. 실제 공개 fork에 대한 GitHub 실행 승인·권한 확인은 호스팅 인수 대상이다. [워크플로 재현](../scripts/verify-pr-review.sh) · [PR 인수 절차](platform-pilot-acceptance.md#실행별-증거) |
| 015 | 기준과 후보 체크아웃의 실패 요약을 각각 실행해 체크아웃 SHA와 재실행 안내를 대조했다. 실제 runner에서의 실패 단계 연결은 PR 인수에서 확인한다. |
| 002·003·016·017·020 | 복사 가능한 GitHub 호출 YAML과 CODEOWNERS 예제를 제공한다. 브랜치 보호와 병합 큐의 적용 범위, 실제 검사 이름 확인, 관찰 모드 복귀 절차를 기록했다. GitHub에 게시된 기준 커밋을 지정한 관찰·차단 YAML이 actionlint를 통과했다. Windows Git Bash와 격리 Linux amd64·arm64에서는 같은 합성 후보의 차단 검사가 실패한 뒤 새 관찰 실행에서 차단 내역을 유지하며 검사에 성공함을 확인했다. 두 모드에서 잘못된 후보 매니페스트는 실행 오류로 분류됐다. 임시 보호 규칙에서 실제 필수 검사와 관찰 복귀를 대조했다. 팀 보호 규칙과 병합 큐는 팀 인수에서 확인한다. [호스팅 증거](#pr-5-필수-검사와-관찰-모드-복귀) · [PR 적용 예제](platform-pilot.md#pr에-적용) |
| 007·116·119 | 관찰·차단 모드에서 후보 매니페스트 누락과 YAML 구문 오류를 각각 재현했다. 출력 디렉터리 충돌과 무결성 검증 실패를 입력 오류와 구별해 Summary에 표시했고, 아티팩트 업로드에 필요한 성공 출력은 생성되지 않았다. Windows와 격리 Linux amd64·arm64에서 확인했다. Windows amd64 전체 테스트·vet과 Windows 386 검토 회귀에서 기본 CLI의 오류 코드 2 및 CI용 시간 초과·취소 코드도 확인했다. [실패 분류와 재현](platform-pilot-acceptance.md#ci-실패-분류와-재현) |
| 013·027·116 | 같은 실행·시도에서 관찰·차단 검사가 GitHub 검사 ID별로 다른 아티팩트 이름을 사용하고 각 Summary의 URL·SHA-256이 해당 ZIP에 연결되는지 확인했다. 두 ZIP을 바꿔 검증하면 양쪽 모두 해시 불일치로 거부했다. 잘못된 검사 ID나 시도 번호는 결과 게시 전에 실행 오류로 처리했다. Windows Git Bash 및 격리 Linux amd64·arm64에서 재현했고, actionlint 1.7.12로 두 모드를 함께 호출하는 YAML을 검사했다. 기존 `job.workflow_repository`·`job.workflow_sha` 진단만 제외했다. 실제 검사 ID로 각 ZIP을 찾아 해시를 대조했다. [호스팅 증거](#github-합성-pr-실행-기록) [동시 호출 인수](platform-pilot-acceptance.md#같은-후보로-두-모드-검증) · [워크플로 회귀](../scripts/verify-pr-review.sh) |
| 004·008·041·042·088 | 새 CI 번들의 `review.json`과 Summary에 검사 ID를 저장한다. 같은 실행·시도의 두 검사를 각각 검증하고 ZIP·해시는 그대로 둔 채 검증 자료의 검사 ID만 바꾸면 오류가 나는 것을 Windows amd64 및 격리 Linux amd64·arm64에서 확인했다. 관찰 집계는 번들의 ID를 사용하며 별도로 입력한 ID와의 충돌을 거부한다. 이전 배포 후보 `88da640`에서 만든 ID 없는 v2 ZIP과 당시 형식의 검증 자료를 새 CLI로 읽어 원본 메타데이터가 그대로 출력됨을 확인했다. [다운로드 검증](platform-pilot-acceptance.md#다운로드와-실행-정보-대조) |
| 012·027 | 업로드 후 후보 SHA가 달라지는 경우 리비전 확인 실패를 Summary에 표시한다. Windows Git Bash와 격리 Linux amd64·arm64에서 최종 처리의 종료 코드 2, 다운로드 링크 생략, 기존 ZIP의 원래 실행 정보 검증을 확인했다. 일치하는 리비전은 관찰·차단 모드 모두 ZIP 검증 정보를 표시했다. [최종 처리 회귀](../scripts/verify-pr-review.sh) |
| 023 | 근거 부족과 대상 정책 차단이 국문·영문 HTML에서 각각 다른 판정 문구로 표시되는지 확인했다. |
| 024·025·028 | Summary의 기준·후보 차단 표에서 선언 리소스와 파일 역할·줄 번호, 차단으로 평가된 경로의 정책 이름과 다음 확인 항목을 표시한다. DNS·라우팅·종단 간 연결에 필요한 근거는 별도로 표시한다. Windows amd64·386과 격리 Linux amd64·arm64에서 일반 매니페스트, 디렉터리, Helm, 기준안 단독 차단을 검증했다. Windows Git Bash와 Linux 두 아키텍처에서 Actions 요약의 후보 2번 행을 국문·영문 HTML과 대조했다. 현재 CLI는 이전 v1 ZIP을 읽고 이전 CLI는 새 v2 ZIP을 검증했다. [PR 인수 절차](platform-pilot-acceptance.md#실행별-증거) · [워크플로 재현](../scripts/verify-pr-review.sh) |
| 026 | 같은 후보 비교의 양쪽에서 서비스·백엔드·관측 별칭을 대조하는 방법을 문서화했다. [주소 가림 회귀](../internal/network/gate_test.go) |
| 027 | [실제 GitHub PR의 업로드 기록](#pr-6-업로드-검증-기록과-리비전-검사)에서 후보 변경과 취소가 발생한 실행의 ZIP을 검증했다. 팀 보관 사본의 장기 보존과 실제 리뷰어 인수는 파일럿에서 확인한다. |
| 029 | Edge 158에서 빈 비교, 근거 부족 1건, 정책 차단 3건의 국문·영문 HTML을 각각 열었다. Tab과 Enter로 링크에서 해당 행으로 이동하고 근거를 펼쳤다. 빈 보고서는 원본 근거를 열었다. |
| 033–035·039 | 계획 파일을 별도로 읽고 ZIP·디렉터리 번들과 실행 오류를 대조한다. 합성 표본에서 근거 부족, 예상 밖 차단, 예외 적용, 대기 상태를 구별했다. 입력한 60초와 5초를 집계했으며 실제 팀의 지연 측정과 승인 기록은 파일럿 인수에 남아 있다. |
| 008·010·033 | 관찰 결과에서 `archive_expectation`으로 받은 ZIP을 원래 실행 정보와 대조하며 검증된 해시를 표본의 `archive_sha256`에 기록한다. Windows amd64·386과 격리 Linux amd64·arm64의 합성 회귀에서 같은 PR의 다른 시도, 해시 불일치, 범위를 벗어난 JSON 경로를 거부했다. 실제 PR·검사 결론·리뷰어 기록은 호스팅된 인수에서 확인한다. [관찰 결과 등록](platform-pilot-acceptance.md#관찰-표본-등록과-집계) |
| 004–007·010·034 | 관찰 결과에서 게이트 판정과 GitHub 검사 결론을 별도로 대조한다. 통과·차단·입력 오류를 관찰·차단 두 모드로 조합한 문서의 여섯 사례를 실제 CLI에 입력했다. Windows amd64·386과 격리 Linux amd64·arm64에서 다른 검사 결론, 다른 모드, 검사 기록 누락을 확인했다. GitHub API에서 확인한 실제 검사 정보로도 여섯 사례를 집계했다. [관찰 집계 결과](#최초-합성-pr-관찰-집계) [관찰 표본과 검사 결론](platform-pilot-acceptance.md#관찰-표본-등록과-집계) |
| 033·035·041 | Actions가 만든 `v2` 다운로드 검증 JSON에서 검사 ID와 ZIP 해시를 대조한다. 같은 실행·시도의 관찰 검사, 차단 검사와 실행 실패를 별도 표본으로 집계하고 각 측정 시간을 확인했다. 같은 ZIP 또는 검사 ID, 다른 ZIP의 검증 자료, 평가 시각과 맞지 않는 측정은 거부했다. Windows amd64·386 및 격리 Linux amd64·arm64에서 검증했고, 같은 ZIP을 새 CLI의 `v1`·`v2` 검증 자료와 이전 CLI의 `v1` 자료로 대조했다. 팀의 실제 수치는 호스팅 PR 인수에서 확인한다. [관찰 집계 회귀](../internal/cli/review_observation_test.go) · [다운로드 검증 절차](platform-pilot-acceptance.md#다운로드와-실행-정보-대조) |
| 035·036 | 실제 게이트와 기록한 검사 결론의 불일치를 계획과의 불일치와 별도로 집계한다. 합성 표본에서 계획과 맞는 검사 결론이 실제 차단과 어긋나는 경우와 그 반대의 경우를 대조했다. PR 결과 확인·번들 조회 시간의 표본 수, 중앙값, 최댓값을 확인했고 0초 기록을 포함했다. Windows amd64·386과 격리 Linux amd64·arm64에서 관찰 집계와 워크플로 회귀를 검증했다. 실제 팀의 기준과 전환 결정은 호스팅 인수에서 확인한다. [관찰과 전환 절차](platform-pilot-acceptance.md#관찰-표본-등록과-집계) |
| 034·038·040 | 팀이 참조 번호와 함께 확인한 오탐을 자동 집계의 예상 밖 차단과 구별한다. 도구·설정·근거·운영 원인별 표본을 집계하고 재평가에서 바뀐 게이트와 Hubble 수집 범위 해시를 대조했다. 실제 오탐 판정과 전환 승인은 팀 인수 대상이다. [관찰 집계 및 전환](platform-pilot-acceptance.md#관찰-표본-등록과-집계) |
| 042–046·072 | Summary에서 수동 SHA와 GitHub 실행 출처를 구분하고 도구 빌드, UTC 평가 시각, 프로필·게이트·입력 집합 해시를 대조한다. 실제 임시 Git 체크아웃에서 후보의 프로필과 게이트를 모두 깨뜨려도 기준 파일의 해시만 표시함을 확인했다. 기준 정책을 커밋한 뒤 새 SHA와 새 게이트 해시가 표시된다. Windows Git Bash와 격리 Linux amd64·arm64에서 재현했다. Alpine VM에만 BusyBox realpath 옵션을 맞추는 보조 명령을 사용했다. 호스팅된 Actions 및 팀 승인 기록은 실제 파일럿 인수에서 확인한다. [실행별 증거](platform-pilot-acceptance.md#실행별-증거) |
| 044 | 기준·후보 보고서의 `analysis_ruleset`을 도구 버전·빌드 커밋과 함께 Summary에 연결했다. Windows 및 격리 Linux amd64·arm64에서 규칙 버전 일치, 불일치 거부 및 서로 다른 규칙 버전의 이력 비교를 확인했다. Windows에서 변경 전 v1·v2 검증기로 새 번들을 읽었고 새 검증기로 기존 번들을 읽었다. [출처 회귀](../internal/cli/review_bundle_test.go) · [번들 검증](platform-pilot.md#검토-파일-형식) |
| 047 | 프로필·게이트·번들 형식의 필수 필드와 v1·v2 범위를 정리했다. [검토 파일 형식](platform-pilot.md#검토-파일-형식) |
| 048 | 기존 로컬 검증기가 새 v1 번들을 검증했다. 현재 검증기는 경로 인덱스가 없는 기존 번들과 새 번들을 모두 읽는다. |
| 050 | 인수 문서의 관찰 계획·결과 JSON을 실제 CLI에 읽히고 ZIP·디렉터리 번들과 실행 오류를 대조한다. Windows amd64·386과 격리 Linux amd64·arm64에서 검증했다. [문서 예제 회귀](../internal/cli/review_observation_test.go) |
| 053·060 | `v2` 디렉터리 입력에서 정렬한 상대경로를 파일 역할에 연결한다. 숨김 하위 디렉터리 제외, 확장자, 중복 리소스와 하드 링크, 파일·디렉터리 탐색 한도를 Windows amd64·386과 격리 Linux amd64·arm64에서 검증했다. `88d3142`의 기존 v2 CLI로 새 ZIP을 읽어 동일한 검토 요약을 확인했다. [입력 프로필](platform-pilot.md#입력-프로필) · [CLI 회귀](../internal/cli/review_bundle_test.go) |
| 054·055 | 파일 수 64개와 리소스 수 10,000개의 경계 및 초과를 확인했다. 단일 파일 크기와 목록의 남은 바이트 한도, YAML 문서 수, 중첩 List 제한을 별도로 검증했다. 기본 네임스페이스를 적용한 중복은 두 선언 위치를 표시한다. Windows amd64·386과 격리 Linux amd64·arm64를 통과했다. [한도 회귀](../internal/reviewbundle/manifests_test.go) · [중첩 List 회귀](../internal/manifest/manifest_test.go) |
| 057·058 | 빠진 로컬 의존성, 호환 버전 부재, 여러 사본, 잠금 버전 차이를 구분한다. 별칭을 사용하는 하위 차트의 CRD·사용자 리소스는 실제 경로를 보존하고, 네트워크 증거는 후보 JSON과 두 HTML에 같은 템플릿 위치를 표시한다. Windows amd64·386과 격리 Linux amd64·arm64에서 검증했다. [렌더러 회귀](../internal/render/helm_test.go) · [파일럿 회귀](../internal/cli/review_bundle_test.go) |
| 059 | 외부 렌더러와 버전, 인자·출력 해시가 번들에 남고 인자 원문은 번들 파일에 포함되지 않는다. |
| 061·063–065·068·069 | 저장 샘플의 출발 네임스페이스·시간·필터를 기록한다. 빈 캡처·누락·손실·잘린 레코드를 구분하고, 레코드 순서와 주소 가림이 관측 그룹·게이트 판정을 바꾸지 않는지 확인했다. |
| 062 | 분리된 Hubble 요청 기간을 JSON, Summary 및 국문·영문 HTML에서 확인했다. 같은 시각의 다른 UTC 오프셋, 1나노초 경계, 한쪽 시간 경계 누락, 레코드 수 기반 수집을 대조했다. 직접 CLI와 번들의 수집 기간 판정 및 드롭 게이트가 일치했다. Windows amd64·386과 격리 Linux amd64·arm64에서 회귀를 통과했다. 기준 `ef598d3`과 공통 수집 입력 항목으로 v1 번들을 양방향 검증했다. [비교 예제와 형식](platform-pilot.md#입력-프로필) · [CLI 회귀](../internal/cli/review_bundle_test.go) |
| 066 | 같은 Hubble UUID를 포함한 합성 캡처를 재수집해 분석에 포함된 흐름이 2건에서 4건으로 늘고 반복 레코드 2건이 별도로 표시됨을 확인했다. 두 흐름 그룹과 드롭 게이트 판정은 일치했다. 같은 레코드를 재정렬한 뒤에도 비교 결과는 유지되고 입력 해시는 달라졌다. 응답 제외 후 집계하며 UUID 원문은 보고서에 남기지 않는다. Windows amd64·386과 격리 Linux amd64·arm64에서 회귀를 통과했다. [재수집 지표](platform-pilot.md#hubble-근거-재수집) · [CLI 회귀](../internal/cli/review_bundle_test.go) |
| 067 | 정책상 허용된 경로의 전달·드롭을 저장 근거로 대조했다. 후보 JSON과 양쪽 HTML이 각 종류의 UTC 시각과 건수를 표시한다. 누락 시각, 나노초 단위 순서, 응답 제외, 주소 가림도 확인했다. Windows amd64·386과 격리 Linux amd64·arm64를 통과했다. [Hubble 회귀](../internal/network/hubble_test.go) · [번들 회귀](../internal/cli/review_bundle_test.go) |
| 064·068 | 혼합 exporter 입력에서 실제 흐름, 응답 흐름, 손실 알림, 무시한 agent·debug 사건을 구별했다. `scan network`, 직접 비교와 PR 번들의 JSON 및 국문·영문 보고서에서 무시 건수를 확인했다. 잘린 입력은 줄 번호와 이전 처리 건수를 보고하며 번들 게시를 중단했다. Windows amd64·386과 격리 Linux amd64·arm64에서 재현했다. [Hubble 입력과 보고서](network-review.md) · [혼합 캡처 회귀](../internal/cli/review_bundle_test.go) |
| 070 | 같은 경로를 재확인할 때 필요한 수집 범위와 원본·번들 보관 정보를 가이드에 정리했다. 실제 팀 수집과 보관은 파일럿 인수에서 확인한다. [Hubble 근거 재수집](platform-pilot.md#hubble-근거-재수집) |
| 073·075·076·080 | 같은 후보를 기존·제안 정책으로 평가해 유효 차단 조건, 필수 경로 범위, 판정과 예외 변화를 표시한다. 조건 목록을 생략하거나 비우면 기본 차단 정책이 유지된다. 예외의 담당자·사유와 경로 주소는 미리보기에서 제외한다. 미리보기 회귀는 Windows amd64·386과 격리 Linux amd64·arm64에서 통과했다. 팀 승인과 보호된 기준 커밋에서의 재검증은 실제 도입 때 확인한다. [미리보기 사용법](platform-pilot.md#입력-프로필) · [CLI 회귀](../internal/cli/review_bundle_test.go) |
| 074 | 한 후보 비교에서 기준안에 있었던 차단 한 건의 유지, 한 건의 해소, 후보안에서 한 건의 신규 차단을 함께 재현했다. 세 경로의 조건, 게이트 목록 순서, 기준·후보 JSON 행 번호를 Summary와 대조했다. Windows amd64·386과 격리 Linux amd64·arm64에서 통과했다. [혼합 판정 회귀](../internal/cli/review_bundle_test.go) |
| 077–079 | UTC 자정의 시작·만료, 발동하지 않은 조건의 예외 추가·수정, 폐기 경로의 예외 제거를 재현했다. 정책에 선언된 예외 변경은 판정 변화와 함께 각 정책의 예외·필수 경로 번호로 확인한다. 예외가 남은 채 필수 경로를 폐기하면 해당 JSON 위치를 보고한다. Windows amd64·386과 격리 Linux amd64·arm64에서 통과했고, Windows 실행 파일로 예정 예외 한 건의 미리보기를 확인했다. [예외 미리보기](platform-pilot.md#입력-프로필) · [CLI 회귀](../internal/cli/review_bundle_test.go) |
| 084 | 파일 누락, 크기·체크섬 변경, 보고서 판정 불일치에서 서로 다른 오류를 반환한다. |
| 085·087 | ZIP의 추가 파일·중복 경로·크기 초과·손상 데이터를 거부하고 실패한 가져오기 폴더를 정리한다. 기존 v1 ZIP과 새 v2 번들을 검증한다. [ZIP 형식 회귀](../internal/cli/review_bundle_test.go) |
| 008·081·086·088 | `review unpack --expect`는 원본 실행 기록과 ZIP의 SHA-256을 검증한 임시 사본에서 보고서를 푼다. Windows amd64·386에서 v1 검증 자료, 기존·신규 가져오기, 여섯 파일 바이트, 취소 및 불일치 정리를 확인했다. Windows amd64와 격리 Linux amd64·arm64의 워크플로 재현에서는 같은 ZIP에 다른 검사 ID를 지정하면 출력을 남기지 않고 실패했다. 그 경로에 올바른 검증 자료로 재시도해 국문·영문 HTML과 메타데이터가 원본과 일치했다. 실제 리뷰어의 다운로드는 GitHub 인수에서 확인한다. [다운로드 인수](platform-pilot-acceptance.md#다운로드와-실행-정보-대조) |
| 086·098 | Windows amd64에서 만든 v2 번들을 격리 Linux amd64에서 풀고 다시 ZIP으로 만들었다. Windows에 되돌려 여섯 파일과 ZIP SHA-256이 일치함을 확인했다. 이력 폴더를 옮긴 뒤 상대 링크로 같은 HTML을 읽었다. [ZIP과 이동 회귀](../internal/cli/review_transfer_test.go) |
| 004·008·088–090 | 별도로 확보한 SHA-256과 GitHub 저장소·PR·실행 시도·두 커밋을 `review verify --archive ZIP --expect FILE`로 대조한다. 로컬 회귀에서 동일 PR의 다른 실행 시도, 다른 커밋, 해시 불일치, 손상된 ZIP을 각각 확인했다. 실행 요약에는 ZIP 검증용 JSON이 표시된다. Windows Git Bash와 격리 Linux amd64·arm64에서 실제 CLI로 ZIP을 대조하고 같은 해시의 다른 시도를 거부했다. Linux VM은 BusyBox `realpath` 옵션만 보완했다. 호스팅 ZIP은 승인된 리뷰어가 실제 실행에서 받아 검증하며, 팀 보관 정책도 그 인수에서 확인한다. [다운로드 검증 절차](platform-pilot-acceptance.md#다운로드와-실행-정보-대조) |
| 092·099 | 같은 시각의 번들은 검토 ID 순서로 페이지가 나뉜다. JSON과 CSV에서 실행·시도 번호와 후보 SHA를 같은 순서로 읽는다. |
| 012·018·093·099 | `review list --current-base`와 `--current-head`로 두 SHA가 모두 일치하는 번들을 표시한다. 실제 Git 기준 커밋을 갱신하면서 후보를 유지한 회귀에서 보관 번들의 `other_base`와 새 번들의 `current`를 대조했다. Windows amd64 및 격리 Linux amd64·arm64에서 통과했다. Windows amd64·386에서는 두 SHA의 네 가지 조합, 같은 실행·시도의 검사 ID, JSON·CSV·HTML 표시와 기존 CSV 열을 대조했다. 실제 PR의 세 재검토 실행에서도 현재 기준·후보와 이전 기준·후보의 이력을 구분했다. [호스팅 증거](#pr-2-리비전-및-기준-정책-재검증) [이력 조회](platform-pilot.md#번들-및-이력) |
| 093 | `review list --current-head`는 한 저장소·PR 안에서 확인한 후보 SHA를 기준으로 보관 번들을 표시한다. 이전 후보의 가장 최근 재실행, 현재 후보의 두 시도, 다른 저장소·PR과 로컬 번들을 함께 넣어 JSON·CSV·HTML의 판정을 대조했다. Windows amd64·386과 격리 Linux amd64·arm64에서 검증했다. 실제 팀 이력 대조는 PR 인수에서 확인한다. [이력 사용법](platform-pilot.md#번들-및-이력) · [CLI 회귀](../internal/cli/review_bundle_test.go) |
| 094·095 | 동일 정책의 번들에서 신규·유지·해결 경로를 대조한다. 게이트가 다르거나 과거 번들에 인덱스가 없으면 집계와 제한 사유가 나온다. |
| 096 | 후보의 첫 차단 행, 조건 ID, 다음 확인 항목을 JSON과 HTML 이력에 표시한다. 실제 행이 있는 보고서는 해당 행으로, 예전 보고서는 전체 HTML로, 기준안 차단은 기준 JSON으로 연결한다. ZIP을 풀고 이력 디렉터리를 옮긴 뒤에도 링크와 대상 행이 일치함을 확인했다. Windows amd64·386과 격리 Linux amd64·arm64에서 회귀를 통과했다. [이력·공유 회귀](../internal/cli/review_transfer_test.go) |
| 097 | 오류가 있는 번들, 완성 표시가 빠진 번들, 미지원 버전 번들을 서로 구별한다. |
| 101–103 | 합성 입력의 처리 단계별 시간을 측정하고 HTML 전체 문자열 버퍼가 주요 할당 지점임을 확인했다. 두 언어가 매트릭스와 게이트 행을 공유하게 바꾼 뒤 큰 입력의 HTML 생성은 2.292 ms에서 1.392 ms, 누적 할당량은 4.211 MB에서 1.656 MB로 줄었다. Windows amd64·386 및 격리 Linux amd64·arm64 회귀에서 두 언어의 출력과 번들을 검증했다. [측정 조건과 결과](#국문영문-html-생성) |
| 104·105 | 기준안 재계산과 입력 바이트 해시 비용을 비교했다. 두 검증된 번들에서 기준 SHA, 프로필·게이트·흐름·렌더링, 도구 빌드, UTC 예외 평가일을 대조한다. [기준안 재사용 회귀와 측정 코드](../internal/reviewbundle/baseline_reuse_test.go) |
| 106·107 | 타임아웃과 수동 취소를 별도 메시지로 확인했다. Windows에서 타이머 알림이 늦어져도 완료 표시 전에 마감 시각을 확인한다. 저장 직전의 취소와 1 MiB를 넘는 번들의 압축·가져오기 도중 취소를 재현했다. 부분 출력 정리, 기존 파일 보존과 같은 경로에서의 재시도를 Windows amd64·386 및 격리 Linux amd64·arm64에서 검증했다. 일반 검증과 두 번들 비교, 이력 조회에도 취소를 전달한다. [CLI 회귀](../internal/cli/review_transfer_test.go) |
| 108 | 격리 Linux amd64 tmpfs에서 `review run`·`pack`·`unpack`의 실제 `ENOSPC`를 재현했다. 종료 코드 2를 반환했고 불완전한 출력과 임시 ZIP이 남지 않았다. 기존 확인 파일을 대조하고 볼륨 확장 후 동일 경로에 재시도해 번들·아카이브를 검증했다. 비특권 사용자의 `EACCES`도 권한 복구 후 같은 입력으로 검증했다. [저장 실패 재현](platform-pilot-acceptance.md#저장-실패-재현) |
| 109 | 최대 두 개의 번들을 검증하고 HTML·요약 해시는 고정 버퍼로 계산한다. 같은 판정·시각·ID의 페이지 순서, 손상·미완성·미지원 분류, 취소를 확인했다. [이력 회귀](../internal/cli/review_bundle_test.go) |
| 111 | 같은 Hubble 샘플을 직접 비교와 번들 명령으로 실행해 게이트와 흐름 집계가 일치하는지 확인했다. |
| 113·114 | Windows amd64·386과 격리 Linux amd64·arm64에서 같은 Git 체크아웃 회귀를 실행했다. 네 환경 모두 260자를 넘는 한글·공백 경로에서 실제 CRLF 바이트, 종료 코드 0·1·2, 검증된 입력 해시가 일치했다. macOS amd64·arm64는 테스트 바이너리를 교차 컴파일했다. [체크아웃 회귀](../internal/cli/review_checkout_test.go) |
| 115 | ZIP 왕복과 이력 HTML 링크 회귀가 CI와 릴리스 워크플로의 기존 Go 전체 테스트에 포함된다. 호스팅된 릴리스 실행은 릴리스 인수에서 확인한다. [릴리스 검증](../.github/workflows/release.yml) |
| 116 | 검토를 완료한 뒤 아티팩트 전송이 실패하면 분석 판정과 전송 실패를 Summary에서 구별한다. 같은 PR의 두 번째 시도에서 입력 해시·시도 링크·기존 번들 보존을 대조했다. 관찰 집계가 입력 오류, 제한 시간, 취소, 업로드 실패를 각 시도에서 구별함을 확인했다. 다른 실행이나 저장소의 다운로드 URL은 연결하지 않는다. Windows Git Bash와 격리 Linux amd64·arm64에서 재현했다. 실제 GitHub의 업로드 오류·취소와 같은 SHA의 재시도도 확인했다. [호스팅 검증](#pr-4-업로드-실패취소-및-재시도) · [CI 실패 분류](platform-pilot-acceptance.md#ci-실패-분류와-재현) |
| 117 | Kubewiser `eafc6b6`을 Go `1.27.4`와 개발 빌드 `1.28-devel_9013abea`로 대조했다. Windows amd64 전체 테스트·vet·Git 워크플로 재현, Windows 386 및 격리 Linux amd64의 선택 회귀를 두 버전 모두 통과했다. Windows amd64에서 동일한 합성 PR의 종료 코드 0·1·2, 게이트·입력 해시, 국문·영문 HTML과 양쪽 JSON 보고서가 일치했다. v1·v2 ZIP은 서로의 실행 파일로 검증했다. [도구체인 비교 방법](platform-pilot-acceptance.md#후보-go-도구체인-검사) · [검증에 사용한 Go 소스](https://go.googlesource.com/go/+/9013abea94e8f1591415123c1580d87e7568864f) |
| 118 | 프로필·게이트·검토 메타데이터·관찰 결과에서 중복 키를 거부한다. 중첩 위치, 대소문자와 유니코드 이스케이프의 동일 필드, 잘못된 값 형식, 64 KiB 경계 및 1바이트 초과를 재현했다. 기존 v1·v2 번들과 미지원 버전 분류도 검증했다. Windows amd64·386과 격리 Linux amd64·arm64에서 회귀를 통과했다. [입력 및 메타데이터 회귀](../internal/cli/review_bundle_test.go) |
| 119·120 | 체크아웃·PR 변경·입력·정책·업로드 실패별 로그 위치와 매트릭스 한 환경의 실패를 재현하는 Git·Go 명령을 정리했다. [CI 인수 절차](platform-pilot-acceptance.md#ci-실패-분류와-재현) |

## 합성 입력 성능 기준

기본 네트워크 사례와 그 사례에 Pod 100개, 요청 흐름 100건을 추가한 입력을 비교했다. 2026-12-08 Windows amd64에서 Go 1.27.4로 각 항목을 5회 측정했다. 메모리는 연산당 누적 할당량이다.

| 처리 단계 | 기본 입력 시간 | Pod 100개 추가 시간 | Pod 100개 추가 할당량 |
| --- | ---: | ---: | ---: |
| 입력 준비와 정책 인벤토리 | 2.38 ms | 12.94 ms | 9.41 MB |
| 기준과 후보 비교 | 0.02 ms | 0.30 ms | 0.53 MB |
| 국문·영문 HTML 생성 | 0.28 ms | 3.68 ms | 6.94 MB |
| 번들 저장 | 2.78 ms | 5.10 ms | 1.32 MB |
| 번들 검증 | 1.60 ms | 3.20 ms | 2.05 MB |

```sh
go test -run '^$' -bench BenchmarkReviewPipeline -benchtime 5x -benchmem ./internal/cli
```

Pod 100개 입력을 50회씩 프로파일링해 준비 단계의 Service 셀렉터 생성과 HTML의 행별 번역표 생성이 주요 할당 지점임을 확인했다. 두 할당을 줄인 뒤 같은 입력에서 준비 단계는 9.35 MB에서 6.60 MB로, 두 언어의 HTML 생성은 6.96 MB에서 2.64 MB로 줄었다. 같은 실행에서 준비 시간은 14.35 ms에서 12.65 ms로, HTML 생성 시간은 3.71 ms에서 1.73 ms로 줄었다. 위 5회 측정표는 최적화 전 기준이다.


### 국문·영문 HTML 생성

기준 `5e7b1b0`과 변경 후 테스트 바이너리를 Windows amd64, Go 1.27.4, `GOMAXPROCS=4`에서 번갈아 실행했다. 각 실행은 같은 입력을 60회 렌더링했고 수치는 다섯 번 실행한 중앙값이다. 할당량은 두 언어를 한 번 생성할 때의 누적 바이트다.

| 합성 입력 | 변경 전 시간 | 변경 후 시간 | 변경 전 할당량 | 변경 후 할당량 |
| --- | ---: | ---: | ---: | ---: |
| 기본 예제 | 0.150 ms | 0.093 ms | 0.222 MB | 0.089 MB |
| Pod와 Hubble 흐름을 각각 100개 추가 | 2.292 ms | 1.392 ms | 4.211 MB | 1.656 MB |

기준 프로파일에서 완성 HTML을 만드는 문자열 버퍼의 할당이 전체의 약 30%였다. HTML을 출력 버퍼를 거쳐 쓰고 두 언어가 같은 검토 매트릭스와 게이트 행을 사용하도록 변경했다. 기본 v1 번들과 큰 v2 번들의 국문·영문 HTML 및 기준·후보 JSON은 변경 전후 SHA-256이 각각 일치했다. 두 CLI로 서로의 번들을 검증했다. 팀 CI의 총 처리 시간과 메모리 예산은 실제 파일럿 입력으로 측정한다.

```sh
GOMAXPROCS=4 go test -run '^$' -bench '^BenchmarkReviewPipeline$/^extra-pods-(0|100)$/^render-html$' -benchtime 60x -count 5 -benchmem ./internal/cli
```

### 보관 이력 조회 측정

Windows amd64와 Go 1.27.4에서 디렉터리로 저장한 합성 번들을 조회했다. 한 페이지에는 20개를 표시하고, 보관 위치의 모든 번들을 검증했다. 각 행의 수치는 세 번 실행한 중앙값이다. 한 실행은 조회를 세 번 반복한다. MB는 조회 한 번의 누적 할당량이다.

| 번들 수와 크기 | 변경 전 시간 | 변경 후 시간 | 변경 전 할당량 | 변경 후 할당량 |
| --- | ---: | ---: | ---: | ---: |
| 기본 번들 50개 · 각 53.6 KB | 89.85 ms | 39.53 ms | 8.19 MB | 3.25 MB |
| Pod와 저장 흐름 각각 100개를 추가한 번들 50개 · 각 962.3 KB | 171.86 ms | 87.25 ms | 107.27 MB | 35.58 MB |
| 기본 번들 500개 · 각 53.6 KB | 806.18 ms | 376.39 ms | 81.96 MB | 32.42 MB |

```sh
go test -run '^$' -bench '^BenchmarkReviewHistory$' -benchtime 3x -count 3 ./internal/cli
```

차단 근거 링크를 추가한 뒤 Windows amd64에서 `b5c34ee`와 다시 비교했다. 각 값은 세 번 실행한 중앙값이며, 실행당 세 차례 조회로 20개 결과를 반환했다. 링크 대상 확인은 해당 페이지의 차단 보고서에만 수행하고 버퍼 하나를 재사용한다.

| 이력 입력 | 링크 추가 전 시간 | 링크 추가 후 시간 | 추가 전 할당량 | 추가 후 할당량 |
| --- | ---: | ---: | ---: | ---: |
| 기본 번들 50개 | 49.37 ms | 53.68 ms | 3.37 MB | 3.42 MB |
| Pod와 저장 흐름을 각각 100개 추가한 번들 50개 | 78.48 ms | 83.88 ms | 37.72 MB | 38.39 MB |
| 기본 번들 500개 | 436.10 ms | 431.50 ms | 33.06 MB | 32.98 MB |

JSON 중복 검증을 추가한 뒤 Windows amd64에서 기준 `41bb4e7`과 다시 비교했다. 20개 결과를 반환하는 세 차례 조회를 세 번 실행한 중앙값이다. 500개 기본 번들은 323.19 ms에서 345.25 ms로, 할당량은 33.12 MB에서 31.33 MB로 바뀌었다. 50개 기본 번들은 39.07 ms에서 40.96 ms로, 같은 수의 큰 번들은 84.23 ms에서 76.78 ms로 측정됐다. 실제 팀 입력의 지연 예산은 파일럿에서 확인한다.

[측정 코드](../internal/cli/review_benchmark_test.go) · [검증 및 정렬](../internal/reviewbundle/history.go)


### 큰 ZIP 검증의 메모리

Windows amd64에서 50,347,628바이트 HTML을 포함한 동일 ZIP을 기준 `3a1c94d`와 새 CLI로 각각 세 번 검증했다. Windows가 보고한 프로세스 최대 작업 집합의 중앙값은 141.53 MiB에서 30.14 MiB로 줄었다. 새 검증 경로는 HTML과 Summary에 16 KiB 버퍼를 재사용한다. 두 CLI로 같은 번들을 다시 압축했을 때 ZIP의 SHA-256이 일치했고 두 CLI의 검증 결과도 같았다. [ZIP 검증 코드](../internal/reviewbundle/archive.go)

### 기준안 반복 분석 측정

Windows amd64와 Go 1.27.4에서 저장 Hubble 근거가 있는 예제를 측정했다. 재계산에는 기준 입력 읽기와 해시, 워크로드·정책 검사, 게이트 평가, 주소 가림이 포함된다. 파일 해시 측정은 같은 매니페스트·흐름·수집 범위 파일을 다시 읽는다. 공통 프로필과 게이트의 준비, 후보 분석, 저장 및 검증 비용을 뺀 기준안 측정이다. 다섯 번 실행한 중앙값이며 한 실행에 25회씩 수행했다.

| 기준 입력 | 재계산 | 파일 읽기와 해시 | 차이 |
| --- | ---: | ---: | ---: |
| 기본 Hubble 예제 | 2.37 ms | 1.93 ms | 0.44 ms |
| Pod와 흐름을 각각 100개 추가 | 7.65 ms | 1.76 ms | 5.89 ms |

차이는 재사용으로 줄일 수 있는 기준안 처리 시간의 추정치다. 캐시 조회·저장 및 호스팅 CI 지연은 측정에 포함되지 않는다.

```sh
go test -run '^$' -bench '^BenchmarkReviewBaselineAnalysis$' -benchtime 25x -count 5 ./internal/reviewbundle
```
