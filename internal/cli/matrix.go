package cli

import (
	"bufio"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

var matrixLabels = map[string][2]string{
	"change-impact":                            {"Change impact", "변경 영향"},
	"node-pool-impact":                         {"Node pool impact", "노드풀 변경 영향"},
	"shutdown":                                 {"Graceful shutdown review", "정상 종료 검토"},
	"storage-portability":                      {"Storage portability", "스토리지 이식성"},
	"statefulset-storage":                      {"StatefulSet storage", "StatefulSet 스토리지"},
	"storage-class-mapping":                    {"StorageClass mapping", "StorageClass 매핑"},
	"namespace-mapping":                        {"Namespace mapping", "네임스페이스 매핑"},
	"openshift-route":                          {"OpenShift Route", "OpenShift Route"},
	"platform-features":                        {"Platform features", "플랫폼 기능"},
	"openshift-scc":                            {"OpenShift SCC", "OpenShift SCC"},
	"pod-security-admission":                   {"Pod Security Admission", "Pod Security Admission"},
	"image-platform":                           {"Image platform evidence", "이미지 플랫폼 근거"},
	"dockerfile-placement":                     {"Dockerfile workload placement", "Dockerfile과 워크로드 배치"},
	"network-dependency":                       {"Network dependency", "네트워크 의존성"},
	"flow-capture-scope":                       {"Hubble capture scope", "Hubble 수집 범위"},
	"unresolved-destination":                   {"Unresolved destination", "해석할 수 없는 목적지"},
	"unresolved_destination":                   {"Destination evidence missing", "목적지 근거 부족"},
	"supply_resolved_destination":              {"Provide a resolved destination or review the configuration source", "확정된 목적지나 설정 출처 확인"},
	"review_target_network_policy":             {"Review the target NetworkPolicy for the required source, destination, and port", "필요한 출발지·목적지·포트의 대상 NetworkPolicy 검토"},
	"review_backend_policy":                    {"Compare the policies applied to allowed and blocked backends", "허용·차단 백엔드에 적용된 정책 비교"},
	"verify_target_connectivity":               {"Check target connectivity using observations or a staging rehearsal", "대상 관측 기록 또는 스테이징 리허설로 연결 확인"},
	"supply_current_policy_evidence":           {"Supply the current policy inventory for comparison", "비교에 필요한 현재 정책 목록 제공"},
	"supply_target_policy_or_runtime_evidence": {"Supply target policy or traffic observations", "대상 정책 또는 트래픽 관측 기록 제공"},
	"verify_new_dependency":                    {"Verify the new dependency in the target environment", "대상 환경에서 새 의존성 확인"},
	"confirm_target_identity_and_dependency":   {"Confirm the target identity and whether this dependency is still required", "대상 식별자와 의존성 유지 필요 여부 확인"},
	"resolve_mapping_collision":                {"Resolve conflicting paths mapped to one target", "같은 대상에 매핑된 경로 충돌 해소"},
	"resolve_missing_mapping_source":           {"Supply the mapped source path evidence", "매핑 원본 경로의 근거 제공"},
	"resolve_missing_mapping_target":           {"Supply the mapped target path evidence", "매핑 대상 경로의 근거 제공"},
	"supply_required_dependency":               {"Supply the required path declaration or observations", "필수 경로의 선언 또는 관측 근거 제공"},
	"new_policy_block":                         {"New policy block", "정책상 새 차단"},
	"policy_block_remains":                     {"Policy block remains", "정책상 차단 유지"},
	"policy_block_resolved":                    {"Policy block resolved", "정책상 차단 해소"},
	"policy_allow_unchanged":                   {"Policy allowance unchanged", "정책상 허용 유지"},
	"needs_target_evidence":                    {"Target evidence required", "대상 근거 확인 필요"},
	"partial_backend_block":                    {"Partial backend block", "일부 백엔드 차단"},
	"target_policy_block":                      {"Target policy block", "대상 정책 차단"},
	"target_evidence_missing":                  {"Target evidence missing", "대상 근거 누락"},
	"target_observed_drop":                     {"Observed target drop", "대상 트래픽 드롭 관측"},
	"target_only":                              {"Target only", "대상 환경에서만 확인"},
	"current_only":                             {"Current only", "현재 환경에서만 확인"},
	"required_missing":                         {"Required dependency missing", "필수 의존성 근거 없음"},
	"allowed_by_policy":                        {"Allowed by supplied policy", "제공된 정책상 허용"},
	"denied_by_policy":                         {"Denied by supplied policy", "제공된 정책상 차단"},
	"mixed":                                    {"Mixed policy results", "혼합 정책 판정"},
	"dockerfile":                               {"Dockerfile / application runtime", "Dockerfile · 앱 런타임"},
	"manifest":                                 {"Manifest comparison", "Manifest 전후 비교"}, "api": {"API versions", "API 버전"}, "schema": {"Target schema", "목표 스키마"}, "defaults": {"Defaults / behavior", "기본값 / 동작 변경"}, "lifecycle": {"Support lifecycle", "유지보수 종료"}, "ingress": {"Ingress", "Ingress"}, "storage": {"Storage / CSI", "스토리지 / CSI"}, "cpu": {"CPU / image platform", "CPU / 이미지 플랫폼"}, "os": {"OS", "OS"}, "application": {"Application behavior", "애플리케이션 동작"}, "cgroup": {"Cgroup mode", "cgroup 모드"}, "kernel": {"Kernel", "커널"}, "runtime": {"Container runtime", "컨테이너 런타임"}, "drivers": {"Kubelet / runtime drivers", "kubelet / 런타임 드라이버"}, "manifest-field": {"Manifest field change", "Manifest 필드 변경"}, "target-validation": {"Proposed manifest validation", "변경 후 manifest 검증"},
	"workload-pool": {"Workload / pool impact", "워크로드 · 노드풀 영향"}, "drain": {"Drain / PDB risk", "Drain · PDB 위험"}, "finding-transition": {"Finding progress", "문제 해결 상태"}, "resolved": {"Resolved in supported check", "해결됨 (검사 범위 내)"}, "remaining": {"Remaining", "남아 있음"}, "introduced": {"New finding", "새로 발생"}, "cannot_compare": {"Cannot compare", "비교 불가"},
	"input_missing": {"Input missing", "입력 부족"}, "analyzer_unsupported": {"Analyzer not implemented", "판정기 미지원"}, "execution_required": {"Execution validation required", "실행 검증 필요"}, "action_required": {"Action required", "조치 필요"}, "review_required": {"Review required", "검토 필요"}, "not_detected": {"No finding in supported checks", "지원 범위 내 미발견"}, "baseline_met": {"Target baseline met (supplied evidence)", "목표 최소조건 충족 (제공 근거)"},
}

func matrixLabel(key, lang string) string {
	if pair, ok := matrixLabels[key]; ok {
		return tr(lang, pair[0], pair[1])
	}
	return key
}

func matrixTopic(row map[string]any, lang string) string {
	topic := matrixLabel(str(row, "topic"), lang)
	if required, _ := row["required"].(bool); required {
		topic += " · " + tr(lang, "Required", "필수")
	}
	return topic
}

func matrixAction(action, lang string) string {
	base, extra, hasExtra := strings.Cut(action, " · ")
	label := matrixLabel(base, lang)
	if hasExtra {
		label += " · " + extra
	}
	return label
}

type matrixDisplayRow struct {
	value           map[string]any
	group           int
	resource, field string
}

var matrixGroups = [][2]string{{"Manifest / API", "Manifest · API"}, {"Platform / nodes", "플랫폼 · 노드"}, {"Components / operations", "구성요소 · 운영"}, {"Proposed changes", "변경 후 검증"}}

func groupedMatrix(root map[string]any) []matrixDisplayRow {
	rows := []matrixDisplayRow{}
	for _, raw := range list(root["matrix"]) {
		r := obj(raw)
		group := 2
		switch str(r, "topic") {
		case "manifest", "api", "schema", "defaults":
			group = 0
		case "cpu", "os", "cgroup", "kernel", "runtime", "drivers", "workload-pool":
			group = 1
		case "manifest-field", "target-validation", "finding-transition":
			group = 3
		}
		resource, field, _ := strings.Cut(str(r, "resource"), "#")
		rows = append(rows, matrixDisplayRow{r, group, resource, field})
	}
	sort.SliceStable(rows, func(i, j int) bool {
		if rows[i].group != rows[j].group {
			return rows[i].group < rows[j].group
		}
		return rows[i].resource < rows[j].resource
	})
	return rows
}
func matrixValue(value, lang string) string {
	switch value {
	case "unknown":
		return tr(lang, "Unknown", "미확인")
	case "Not established from supplied inputs":
		return tr(lang, "Not established", "입력 근거 없음")
	case "Target requirements require evidence":
		return tr(lang, "Evidence needed", "목표 근거 필요")
	case "present":
		return tr(lang, "Present", "있음")
	case "changed":
		return tr(lang, "Changed", "변경됨")
	case "Current findings remain in inspection table":
		return tr(lang, "See current findings", "현재 검사 결과 참조")
	}
	return value
}
func networkRowNumber(value any) int64 {
	number, _ := value.(json.Number)
	row, _ := number.Int64()
	return row
}

func networkGateHTML(b *bufio.Writer, root map[string]any, lang string) {
	rows := list(root["gate_blocking_rows"])
	if len(rows) == 0 {
		return
	}
	fmt.Fprintf(b, `<section aria-labelledby="network-gate-heading"><h2 id="network-gate-heading">%s</h2><ul>`, tr(lang, "Blocking decisions", "차단 판정"))
	for _, item := range rows {
		decision := obj(item)
		row := networkRowNumber(decision["row"])
		if row > 0 {
			fmt.Fprintf(b, `<li><a href="#review-row-%d">%s %d · %s</a></li>`, row,
				tr(lang, "Candidate row", "후보 행"), row, htmlCell(matrixLabel(str(decision, "condition"), lang)))
		}
	}
	b.WriteString("</ul></section>")
}

func networkExceptionsHTML(b *bufio.Writer, root map[string]any, lang string) {
	rows := list(root["gate_exception_rows"])
	if len(rows) == 0 {
		return
	}
	fmt.Fprintf(b, `<section aria-labelledby="network-exception-heading"><h2 id="network-exception-heading">%s</h2><ul>`,
		tr(lang, "Accepted gate exceptions", "적용된 게이트 예외"))
	for _, item := range rows {
		decision := obj(item)
		row := networkRowNumber(decision["row"])
		if row <= 0 {
			continue
		}
		fmt.Fprintf(b, `<li><a href="#review-row-%d">%s %d · %s</a> · %s %s`,
			row, tr(lang, "Candidate row", "후보 행"), row, htmlCell(matrixLabel(str(decision, "condition"), lang)),
			tr(lang, "Expires on (UTC)", "만료일(UTC)"), htmlCell(str(decision, "expires_on")))
		if starts := str(decision, "starts_on"); starts != "" {
			fmt.Fprintf(b, " · %s %s", tr(lang, "Starts on (UTC)", "시작일(UTC)"), htmlCell(starts))
		}
		b.WriteString("</li>")
	}
	b.WriteString("</ul></section>")
}

func matrixHTML(b *bufio.Writer, root map[string]any, lang string) {
	rows := groupedMatrix(root)
	if len(rows) == 0 {
		return
	}
	fmt.Fprintf(b, `<section><h2>%s</h2><p class="table-note">%s</p>`, tr(lang, "Manifest and environment review matrix", "Manifest · 환경 전체 검토 매트릭스"), tr(lang, "Grouped coverage review; merged cells share a topic group or resource, never a verdict. Missing evidence stays visible. Proposed manifests are not applied state; raw field values are omitted.", "그룹·리소스만 셀 병합하며 판정은 항목별로 유지합니다. 입력 부족도 표시합니다. 변경 후 manifest는 제안 상태이며 필드 원문 값은 생략합니다."))
	b.WriteString(`<style>#review-matrix{table-layout:fixed;font-size:12px}#review-matrix th,#review-matrix td{padding:7px 8px;overflow-wrap:anywhere}#review-matrix thead th:nth-child(1){width:9%}#review-matrix thead th:nth-child(2){width:14%}#review-matrix thead th:nth-child(3){width:16%}#review-matrix thead th:nth-child(4){width:14%}#review-matrix thead th:nth-child(5){width:19%}#review-matrix thead th:nth-child(6){width:15%}#review-matrix thead th:nth-child(7){width:13%}#review-matrix .matrix-group{vertical-align:middle;background:#e6edf5;color:#23415c}#review-matrix .matrix-resource{vertical-align:middle;background:#f3f6fa;font-weight:400}#review-matrix .group-start>*{border-top:2px solid #a9b9ca}#review-matrix .resource{font-size:11px}#review-matrix .matrix-topic{font-weight:600}#review-matrix tr:target>td{background:#fff0d1}#review-matrix tr:focus-visible{outline:2px solid #245eb0;outline-offset:-2px}</style>`)
	showNetworkRows := len(list(root["gate_blocking_rows"])) > 0 || len(list(root["gate_exception_rows"])) > 0
	tableHead(b, "review-matrix", []string{tr(lang, "Group", "그룹"), tr(lang, "Resource / pool", "리소스 / 노드풀"), tr(lang, "Topic / field", "항목 / 필드"), "As-Is", "To-Be", tr(lang, "Verdict", "판정"), tr(lang, "Details", "상세")})
	for i, row := range rows {
		r := row.value
		newGroup := i == 0 || rows[i-1].group != row.group
		networkRow := networkRowNumber(r["network_row"])
		b.WriteString("<tr")
		if newGroup {
			b.WriteString(` class="group-start"`)
		}
		if networkRow > 0 {
			fmt.Fprintf(b, ` id="review-row-%d" tabindex="-1"`, networkRow)
		}
		b.WriteString(">")
		if newGroup {
			n := 1
			for i+n < len(rows) && rows[i+n].group == row.group {
				n++
			}
			label := matrixGroups[row.group]
			fmt.Fprintf(b, `<td class="matrix-group" rowspan="%d"><strong>%s</strong></td>`, n, htmlCell(tr(lang, label[0], label[1])))
		}
		if newGroup || rows[i-1].resource != row.resource {
			n := 1
			for i+n < len(rows) && rows[i+n].group == row.group && rows[i+n].resource == row.resource {
				n++
			}
			label := row.resource
			if label == "" {
				label = tr(lang, "Overall", "전체")
			}
			fmt.Fprintf(b, `<td class="matrix-resource" rowspan="%d"><span class="resource">%s</span></td>`, n, htmlCell(label))
		}
		fmt.Fprintf(b, `<td><span class="matrix-topic">%s</span>`, htmlCell(matrixTopic(r, lang)))
		if networkRow > 0 && showNetworkRows {
			fmt.Fprintf(b, `<div class="resource">%s %d</div>`, tr(lang, "Candidate row", "후보 행"), networkRow)
		}
		if row.field != "" {
			fmt.Fprintf(b, `<div class="resource">%s</div>`, htmlCell(row.field))
		}
		fmt.Fprintf(b, `</td><td>%s</td><td>%s</td><td>%s</td><td><details><summary>%s</summary><p>%s</p><p>%s</p></details></td></tr>`, htmlCell(matrixValue(str(r, "current"), lang)), htmlCell(matrixValue(str(r, "target"), lang)), htmlCell(matrixLabel(str(r, "status"), lang)), tr(lang, "Evidence", "근거"), htmlCell(r["evidence"]), htmlCell(matrixAction(str(r, "action"), lang)))
	}
	b.WriteString(`</tbody></table></div></section>`)
}
func matrixMarkdown(b *strings.Builder, root map[string]any, lang string) {
	rows := groupedMatrix(root)
	if len(rows) == 0 {
		return
	}
	fmt.Fprintf(b, "## %s\n\n", tr(lang, "Manifest and environment review matrix", "Manifest · 환경 전체 검토 매트릭스"))
	for i, row := range rows {
		r := row.value
		if i == 0 || rows[i-1].group != row.group {
			label := matrixGroups[row.group]
			fmt.Fprintf(b, "\n### %s\n\n| %s | As-Is | To-Be | %s | %s |\n| --- | --- | --- | --- | --- |\n", tr(lang, label[0], label[1]), tr(lang, "Topic / resource / field", "항목 / 리소스 / 필드"), tr(lang, "Verdict", "판정"), tr(lang, "Evidence / action", "근거 / 조치"))
		}
		fmt.Fprintf(b, "| %s | %s | %s | %s | %s |\n", markdownCell(matrixTopic(r, lang)+" "+str(r, "resource")), markdownCell(matrixValue(str(r, "current"), lang)), markdownCell(matrixValue(str(r, "target"), lang)), markdownCell(matrixLabel(str(r, "status"), lang)), markdownCell(str(r, "evidence")+" · "+matrixAction(str(r, "action"), lang)))
	}
	b.WriteString("\n")
}
