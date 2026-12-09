package cli

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/uknowpro/kubewiser/internal/network"
	"github.com/uknowpro/kubewiser/internal/reviewbundle"
)

const pilotExample = "../../docs/examples/network-migration"

func TestReviewPilotBilingualHTML(t *testing.T) {
	after, profile, _ := pilotInputs(t)
	before := filepath.Join(filepath.Dir(after), "기준 입력")
	prepared, err := reviewbundle.Prepare(t.Context(), profile, before, after)
	if err != nil {
		t.Fatal(err)
	}
	result, err := prepared.Compare(strings.Repeat("a", 40), strings.Repeat("b", 40), reviewbundle.GitHubRun{},
		time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	report := result.CandidateReport
	report.CaptureWindows = network.CaptureWindowsDisjoint
	report.BeforeUnchecked = append(report.BeforeUnchecked, "Literal note <from input>")
	var ko, en bytes.Buffer
	if err := writeBilingualComparisonHTML(&ko, &en, report); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		lang, heading string
		html          *bytes.Buffer
	}{
		{"ko", "후보 게이트 차단 · 차단 판정 1건 · 필수 경로 1개", &ko},
		{"en", "Target gate blocked · Blocking decisions 1 · Required paths 1", &en},
	} {
		var standalone bytes.Buffer
		if err := writeHTML(&standalone, comparisonReviewView(report, tc.lang), tc.lang); err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(tc.html.Bytes(), standalone.Bytes()) ||
			!bytes.Contains(tc.html.Bytes(), []byte("Literal note &lt;from input&gt;")) {
			t.Fatalf("%s paired report differs from standalone output or lost escaping", tc.lang)
		}
		if header, _, ok := bytes.Cut(tc.html.Bytes(), []byte("</header>")); !ok || !bytes.Contains(header, []byte(tc.heading)) {
			t.Fatalf("%s report header does not show the blocking gate verdict", tc.lang)
		}
		for _, want := range []string{`href="#review-row-2"`, `id="review-row-2"`} {
			if !bytes.Contains(tc.html.Bytes(), []byte(want)) {
				t.Fatalf("%s report lost its blocking evidence link %s", tc.lang, want)
			}
		}
		if bytes.Contains(tc.html.Bytes(), []byte(`<div class="metrics">`)) || bytes.Contains(tc.html.Bytes(), []byte(`id="findings-table"`)) {
			t.Fatalf("%s network report includes unrelated action counts or an empty findings table", tc.lang)
		}
	}
	if err := writeBilingualComparisonHTML(&ko, brokenWriter{}, report); err == nil {
		t.Fatal("paired rendering ignored the second writer error")
	}
}

func TestReviewPilotBundles(t *testing.T) {
	output := t.TempDir()
	after, profile, inputArgs := pilotInputs(t)
	manifestFile := filepath.Join(after, "docs", "examples", "network-migration", "after.yaml")
	beforeRef, afterRef := strings.Repeat("a", 40), strings.Repeat("b", 40)
	runArgs := append(inputArgs, "--before-ref", beforeRef, "--after-ref", afterRef)
	pilotCommand(t, 0, append([]string{"validate"}, inputArgs...)...)
	run := func(code int, name string) (reviewbundle.Metadata, string) {
		t.Helper()
		bundle := filepath.Join(output, name)
		raw := pilotCommand(t, code, append([]string{"run"}, append(runArgs, "--output", bundle)...)...)
		var metadata reviewbundle.Metadata
		if err := json.Unmarshal(raw, &metadata); err != nil {
			t.Fatal(err)
		}
		verified := pilotCommand(t, 0, "verify", "--bundle", bundle)
		if !bytes.Equal(raw, verified) || metadata.BeforeRef != beforeRef || metadata.AfterRef != afterRef ||
			metadata.Baseline.Status != "passed" || metadata.ID == "" || metadata.ExitCode != code {
			t.Fatalf("incorrect review metadata: %s", raw)
		}
		for _, artifact := range metadata.Artifacts {
			data := pilotRead(t, filepath.Join(bundle, artifact.Name))
			for _, hidden := range []string{"external.example", "internal-api", "internal-cache", "raw-input-secret", "private-filter.example", after, profile} {
				if bytes.Contains(data, []byte(hidden)) {
					t.Fatalf("%s disclosed %q", artifact.Name, hidden)
				}
			}
			if len(data) != artifact.Bytes || fmt.Sprintf("%x", sha256.Sum256(data)) != artifact.SHA256 {
				t.Fatalf("incorrect hash or size for %s", artifact.Name)
			}
		}
		for role, source := range map[string]string{
			"profile": profile, "after.manifest": manifestFile, "before.flow_capture": filepath.Join(filepath.Dir(after), "기준 입력", "capture.json"),
		} {
			want := fmt.Sprintf("%x", sha256.Sum256(pilotRead(t, source)))
			if !slices.Contains(metadata.Inputs, reviewbundle.InputDigest{Role: role, SHA256: want}) {
				t.Fatalf("missing digest for %s", role)
			}
		}
		return metadata, bundle
	}

	blocked, blockedDir := run(1, "차단 결과")
	if blocked.Candidate.Status != "failed" || blocked.Candidate.Blocking != 1 || len(blocked.Artifacts) != 5 {
		t.Fatalf("unexpected blocked comparison: %+v", blocked)
	}
	for _, want := range []string{"1 new, 0 still blocking, 0 resolved", "target_policy_block", "candidate.json",
		"Request observations supplied | No flow input", "2026-11-24T00:00:00Z", "DNS, routing and end-to-end connectivity",
		"| 2 | `target_policy_block` | `review_target_network_policy` | `/Pod/demo/demo-app` · `after.manifest:9` | `demo/isolate-api` |"} {
		if summary := pilotRead(t, filepath.Join(blockedDir, "summary.md")); !bytes.Contains(summary, []byte(want)) {
			t.Fatalf("review summary does not contain %q: %s", want, summary)
		}
	}
	asIs := pilotRead(t, filepath.Join(pilotExample, "before.yaml"))
	pilotWrite(t, manifestFile, asIs)
	passed, passedDir := run(0, "통과 결과")
	if passed.Candidate.Status != "passed" || passed.ID == blocked.ID || len(passed.Artifacts) != len(blocked.Artifacts) {
		t.Fatalf("unexpected passed comparison: %+v", passed)
	}
	for lang, heading := range map[string]string{
		"ko": "후보 게이트 통과 · 필수 경로 1개",
		"en": "Target gate passed · Required paths 1",
	} {
		page := pilotRead(t, filepath.Join(passedDir, "review."+lang+".html"))
		if header, _, ok := bytes.Cut(page, []byte("</header>")); !ok || !bytes.Contains(header, []byte(heading)) {
			t.Fatalf("%s report header does not show the passing gate verdict", lang)
		}
	}
	pilotCommand(t, 2, append([]string{"run"}, append(runArgs, "--output", passedDir)...)...)
	pilotCommand(t, 0, "verify", "--bundle", passedDir)
	verifyPilotZIP(t, blockedDir)
	for _, tc := range []struct {
		from, to, state            string
		added, remaining, resolved int
	}{
		{blockedDir, passedDir, "resolved", 0, 0, 1},
		{passedDir, blockedDir, "new", 1, 0, 0},
		{blockedDir, blockedDir, "remaining", 0, 1, 0},
	} {
		raw := pilotCommand(t, 0, "diff", "--before", tc.from, "--after", tc.to)
		var diff reviewbundle.BundleComparison
		if err := json.Unmarshal(raw, &diff); err != nil || diff.PathComparison != "same_gate" ||
			diff.New != tc.added || diff.Remaining != tc.remaining || diff.Resolved != tc.resolved ||
			len(diff.Changes) != 1 || diff.Changes[0].State != tc.state || diff.Changes[0].PolicyPath != 1 ||
			diff.Changes[0].BeforeRow < 1 || diff.Changes[0].AfterRow < 1 || bytes.Contains(raw, []byte("internal-api")) {
			t.Fatalf("invalid bundle comparison: %s (%v)", raw, err)
		}
	}

	partial := filepath.Join(output, "incomplete")
	pilotWrite(t, filepath.Join(partial, "baseline.json"), []byte("{}"))
	pilotWrite(t, filepath.Join(output, "unrelated", "notes.txt"), []byte("keep"))
	historyRaw := pilotCommand(t, 0, "list", "--root", output, "--project", "demo-app", "--status", "failed", "--limit", "1")
	var history reviewbundle.History
	if err := json.Unmarshal(historyRaw, &history); err != nil || len(history.Entries) != 1 ||
		history.Entries[0].ID != blocked.ID || len(history.Invalid) != 0 ||
		!slices.Equal(history.Incomplete, []string{"incomplete"}) {
		t.Fatalf("unexpected review history: %s", historyRaw)
	}
	link, err := url.Parse(history.Entries[0].Report)
	if err != nil || link.IsAbs() || filepath.Join(output, filepath.FromSlash(link.Path)) != filepath.Join(blockedDir, "review.ko.html") {
		t.Fatalf("history link %q does not reach the saved report", history.Entries[0].Report)
	}
	page := pilotCommand(t, 0, "list", "--root", output, "--format", "html")
	if !bytes.Contains(page, []byte(`href="`+history.Entries[0].Report+`"`)) || bytes.Contains(page, []byte("<script")) {
		t.Fatalf("unexpected static history link")
	}

	summaryFile := filepath.Join(blockedDir, "summary.md")
	summary := pilotRead(t, summaryFile)
	changed := bytes.Clone(summary)
	changed[0] ^= 1
	pilotWrite(t, summaryFile, changed)
	pilotFailure(t, "checksum mismatch in review file summary.md", "verify", "--bundle", blockedDir)
	pilotWrite(t, summaryFile, summary[:len(summary)-1])
	pilotFailure(t, "size mismatch or limit exceeded in review file summary.md", "verify", "--bundle", blockedDir)
	historyRaw = pilotCommand(t, 0, "list", "--root", output)
	if err := json.Unmarshal(historyRaw, &history); err != nil || len(history.Entries) != 1 ||
		history.Entries[0].ID != passed.ID || !slices.Equal(history.Invalid, []string{"차단 결과"}) {
		t.Fatalf("corrupt bundle in review history: %s", historyRaw)
	}
	if err := os.Remove(summaryFile); err != nil {
		t.Fatal(err)
	}
	pilotFailure(t, "missing review file summary.md", "verify", "--bundle", blockedDir)
	pilotWrite(t, summaryFile, summary)
	pilotWrite(t, filepath.Join(blockedDir, "unexpected.txt"), []byte("unexpected"))
	pilotCommand(t, 2, "verify", "--bundle", blockedDir)

	candidateFile := filepath.Join(passedDir, "candidate.json")
	unchanged := pilotRead(t, candidateFile)
	altered := bytes.Replace(unchanged, []byte(`"status": "passed"`), []byte(`"status": "other!"`), 1)
	pilotWrite(t, candidateFile, altered)
	metadataFile := filepath.Join(passedDir, "review.json")
	metadata := pilotRead(t, metadataFile)
	metadata = bytes.Replace(metadata, []byte(fmt.Sprintf("%x", sha256.Sum256(unchanged))), []byte(fmt.Sprintf("%x", sha256.Sum256(altered))), 1)
	pilotWrite(t, metadataFile, metadata)
	pilotFailure(t, "report metadata mismatch in candidate.json", "verify", "--bundle", passedDir)
}

func verifyPilotZIP(t *testing.T, bundle string) {
	t.Helper()
	entries, err := os.ReadDir(bundle)
	if err != nil {
		t.Fatal(err)
	}
	parent := t.TempDir()
	for _, tc := range []struct {
		name   string
		change string
		code   int
	}{
		{name: "direct verification", code: 0},
		{name: "missing top-level file", change: "nested/summary.md", code: 2},
		{name: "duplicate metadata", change: "review.json", code: 2},
		{name: "modified summary", code: 2},
		{name: "oversize summary", code: 2},
		{name: "too many entries", code: 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var archive bytes.Buffer
			z := zip.NewWriter(&archive)
			for _, entry := range entries {
				name := entry.Name()
				data := pilotRead(t, filepath.Join(bundle, name))
				if name == "summary.md" {
					if tc.change != "" {
						name = tc.change
					}
					switch tc.name {
					case "modified summary":
						data[0] ^= 1
					case "oversize summary":
						data = append(data, '\n')
					}
				}
				w, err := z.Create(name)
				if err != nil {
					t.Fatal(err)
				}
				if _, err := w.Write(data); err != nil {
					t.Fatal(err)
				}
			}
			if tc.name == "too many entries" {
				if _, err := z.Create("extra.txt"); err != nil {
					t.Fatal(err)
				}
			}
			if err := z.Close(); err != nil {
				t.Fatal(err)
			}
			file := filepath.Join(parent, tc.name+".zip")
			pilotWrite(t, file, archive.Bytes())
			out := pilotCommand(t, tc.code, "verify", "--archive", file)
			extracted := filepath.Join(parent, tc.name+" unpacked")
			unpacked := pilotCommand(t, tc.code, "unpack", "--archive", file, "--output", extracted)
			if tc.code != 0 {
				if _, err := os.Stat(extracted); !os.IsNotExist(err) {
					t.Fatalf("invalid ZIP left unpacked data: %v", err)
				}
			} else if !bytes.Equal(out, unpacked) {
				t.Fatalf("unpacked review metadata differs: %s", unpacked)
			}
			if tc.code == 0 {
				want := pilotCommand(t, 0, "verify", "--bundle", bundle)
				if !bytes.Equal(out, want) {
					t.Fatalf("ZIP and folder verification differ: %s", out)
				}
				if compared := pilotCommand(t, 0, "diff", "--before", file, "--after", bundle); !bytes.Contains(compared, []byte(`"remaining": 1`)) {
					t.Fatalf("ZIP and folder gate changes were not recognized: %s", compared)
				}
			}
		})
	}
}

func TestReviewPilotInvalidInputs(t *testing.T) {
	after, profile, inputArgs := pilotInputs(t)
	valid := string(pilotRead(t, profile))
	for _, tc := range []struct{ name, body string }{
		{"unsupported version", strings.Replace(valid, `"v1"`, `"v3"`, 1)},
		{"invalid namespace", strings.Replace(valid, `"demo"`, `"DEMO"`, 1)},
		{"unknown field", `{"unexpected": 1,` + valid[1:]},
		{"trailing JSON", valid + `{}`},
		{"upward gate", strings.Replace(valid, "ci-gate.json", "../ci-gate.json", 1)},
		{"drive path", strings.Replace(valid, "ci-gate.json", "C:/ci-gate.json", 1)},
		{"backslash path", strings.Replace(valid, "ci-gate.json", `path\\ci-gate.json`, 1)},
		{"oversize profile", valid + strings.Repeat(" ", 64<<10)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pilotWrite(t, profile, []byte(tc.body))
			pilotCommand(t, 2, append([]string{"validate"}, inputArgs...)...)
		})
	}
	validate := append([]string{"validate"}, inputArgs...)
	for _, test := range []struct{ key, path string }{
		{"project", "/project"},
		{"PROJECT", "/project"},
		{`proj\u0065ct`, "/project"},
	} {
		pilotWrite(t, profile, []byte("{\""+test.key+"\":\"demo-app\","+valid[1:]))
		pilotFailure(t, "duplicate field \""+test.path+"\"", validate...)
	}
	singleCaseVariant := strings.Replace(valid, `"project"`, `"PROJECT"`, 1)
	pilotWrite(t, profile, []byte(singleCaseVariant))
	pilotCommand(t, 0, validate...)

	const settingsLimit = 64 << 10
	boundary := valid + strings.Repeat(" ", settingsLimit-len(valid))
	pilotWrite(t, profile, []byte(boundary))
	pilotCommand(t, 0, validate...)
	pilotWrite(t, profile, []byte(boundary+" "))
	pilotFailure(t, "profile exceeds the 65536-byte read limit", validate...)
	pilotWrite(t, profile, []byte(valid))

	gate := filepath.Join(filepath.Dir(profile), "ci-gate.json")
	rawGate := pilotRead(t, gate)
	nestedDuplicate := bytes.Replace(rawGate, []byte(`"port": 80`), []byte(`"port": 80, "PORT": 80`), 1)
	if bytes.Equal(nestedDuplicate, rawGate) {
		t.Fatal("fixture does not contain the required destination port")
	}
	proposed := filepath.Join(t.TempDir(), "duplicate-gate.json")
	pilotWrite(t, proposed, nestedDuplicate)
	pilotFailure(t, "duplicate field \"/required/0/destination/PORT\"",
		append(append([]string{"preview-gate"}, inputArgs...), "--proposed-gate", proposed)...)
	pilotWrite(t, gate, nestedDuplicate)
	pilotFailure(t, "duplicate field \"/required/0/destination/PORT\"", validate...)
	largeGate := append(slices.Clone(rawGate), bytes.Repeat([]byte(" "), settingsLimit)...)
	pilotWrite(t, gate, largeGate)
	pilotCommand(t, 0, validate...)
	pilotWrite(t, gate, rawGate)

	bad := filepath.Join(after, "docs", "examples", "network-migration", "after.yaml")
	t.Run("malformed candidate leaves no bundle", func(t *testing.T) {
		pilotWrite(t, bad, []byte("private-input: ["))
		output := filepath.Join(t.TempDir(), "output")
		args := append(inputArgs, "--before-ref", strings.Repeat("a", 40), "--after-ref", strings.Repeat("b", 40), "--output", output)
		pilotCommand(t, 2, append([]string{"run"}, args...)...)
		pilotCommand(t, 3, append([]string{"run", "--ci-exit-codes"}, args...)...)
		if _, err := os.Stat(output); !os.IsNotExist(err) {
			t.Fatalf("failed run created a bundle: %v", err)
		}
	})
	t.Run("escaping symlink", func(t *testing.T) {
		if err := os.Remove(bad); err != nil {
			t.Fatal(err)
		}
		external := filepath.Join(t.TempDir(), "outside.yaml")
		pilotWrite(t, external, pilotRead(t, filepath.Join(pilotExample, "before.yaml")))
		if err := os.Symlink(external, bad); err != nil {
			const windowsPrivilegeNotHeld = syscall.Errno(1314)
			if os.IsPermission(err) || runtime.GOOS == "windows" && errors.Is(err, windowsPrivilegeNotHeld) {
				t.Skipf("symbolic link privileges unavailable: %v", err)
			}
			t.Fatal(err)
		}
		pilotCommand(t, 2, append([]string{"validate"}, inputArgs...)...)
	})
}

func TestReviewPilotReviewMetadataJSON(t *testing.T) {
	_, _, inputArgs := pilotInputs(t)
	root := t.TempDir()
	bundle := filepath.Join(root, "review")
	pilotCommand(t, 1, append(append([]string{"run"}, inputArgs...), "--before-ref", strings.Repeat("a", 40),
		"--after-ref", strings.Repeat("b", 40), "--output", bundle)...)
	file := filepath.Join(bundle, "review.json")
	raw := string(pilotRead(t, file))
	path := []string{"verify", "--bundle", bundle}
	for _, test := range []struct{ name, body, want string }{
		{"duplicate version", `{"schema_version":"v1",` + raw[1:], `duplicate field "/schema_version"`},
		{"future version cannot hide duplicate", `{"schema_version":"v1",` + strings.Replace(raw[1:], `"v1"`, `"v99"`, 1), `duplicate field "/schema_version"`},
		{"nested field", strings.Replace(raw, `"name": "baseline.json"`, `"name": "baseline.json", "name": "baseline.json"`, 1), `duplicate field "/artifacts/0/name"`},
		{"wrong type", strings.Replace(raw, `"exit_code": 1`, `"exit_code": "bad"`, 1), `field "exit_code"`},
		{"extra document", raw + "{}", "expected one JSON document"},
	} {
		t.Run(test.name, func(t *testing.T) {
			pilotWrite(t, file, []byte(test.body))
			pilotFailure(t, test.want, path...)
		})
	}

	const settingsLimit = 64 << 10
	boundary := raw + strings.Repeat(" ", settingsLimit-len(raw))
	pilotWrite(t, file, []byte(boundary))
	pilotCommand(t, 0, path...)
	pilotWrite(t, file, []byte(boundary+" "))
	pilotFailure(t, "size mismatch or limit exceeded in review file review.json", path...)
}

func TestReviewPilotGitHubProvenanceAndHistory(t *testing.T) {
	_, _, inputs := pilotInputs(t)
	root := t.TempDir()
	head := strings.Repeat("b", 40)
	runArgs := append(append([]string{"run"}, inputs...), "--before-ref", strings.Repeat("a", 40), "--after-ref", head)
	metadata := func(name string, githubArgs ...string) reviewbundle.Metadata {
		t.Helper()
		bundle := filepath.Join(root, name)
		args := append(slices.Clone(runArgs), "--output", bundle)
		data := pilotCommand(t, 1, append(args, githubArgs...)...)
		var m reviewbundle.Metadata
		if err := json.Unmarshal(data, &m); err != nil {
			t.Fatal(err)
		}
		if verified := pilotCommand(t, 0, "verify", "--bundle", bundle); !bytes.Equal(data, verified) {
			t.Fatalf("verifier changed review metadata: %s", verified)
		}
		summary := string(pilotRead(t, filepath.Join(bundle, "summary.md")))
		want := []string{
			"Base: `" + m.BeforeRef + "` · Head: `" + m.AfterRef + "`",
			"Kubewiser version: `" + m.ToolVersion + "` · Build commit: `" + m.ToolCommit + "`",
			"Network review ruleset: `" + network.ReviewRuleset + "`",
			"Gate evaluation time (UTC): `" + m.EvaluatedAt.UTC().Format(time.RFC3339Nano) + "`",
		}
		for _, input := range m.Inputs {
			if input.Role == "profile" || input.Role == "gate" {
				want = append(want, "| `"+input.Role+"` | `"+input.SHA256+"` |")
			}
		}
		if m.GitHub == nil {
			want = append(want, "Checkout refs: provided by the local caller.")
			if strings.Contains(summary, "Input set SHA-256:") {
				t.Fatal("local v1 summary advertised an input set digest")
			}
		} else {
			want = append(want, "Checkout refs: recorded for the linked GitHub Actions attempt.",
				"Input set SHA-256: `"+m.InputSetSHA256+"`",
				fmt.Sprintf("/actions/runs/%d/attempts/%d", m.GitHub.RunID, m.GitHub.RunAttempt))
		}
		for _, line := range want {
			if !strings.Contains(summary, line) {
				t.Fatalf("summary omitted provenance %q: %s", line, summary)
			}
		}
		return m
	}
	local := metadata("local")
	if local.SchemaVersion != "v1" || local.GitHub != nil || local.InputSetSHA256 != "" {
		t.Fatalf("local bundle has unexpected provenance: %+v", local)
	}
	ci := []string{"--github-repository", "example/kubewiser-fixture", "--github-pr", "17", "--github-run-id", "442"}
	first := metadata("attempt-1", append(slices.Clone(ci), "--github-run-attempt", "1")...)
	second := metadata("attempt-2", append(slices.Clone(ci), "--github-run-attempt", "2")...)
	if first.SchemaVersion != "v2" || second.GitHub == nil || first.GitHub == nil ||
		first.GitHub.RunAttempt != 1 || second.GitHub.RunAttempt != 2 || first.ID == second.ID ||
		len(first.InputSetSHA256) != 64 || first.InputSetSHA256 != second.InputSetSHA256 {
		t.Fatalf("CI rerun has inconsistent provenance: %+v / %+v", first, second)
	}
	// Pin distinct times for the ordering assertions. The separate tied-time
	// test covers the review ID tie-breaker.
	for secondOfMinute, recorded := range []struct {
		dir  string
		meta reviewbundle.Metadata
	}{{"local", local}, {"attempt-1", first}, {"attempt-2", second}} {
		recorded.meta.EvaluatedAt = time.Date(2026, 12, 8, 12, 0, secondOfMinute, 0, time.UTC)
		if recorded.meta.GitHub != nil {
			recorded.meta.ToolCommit = strings.Repeat("c", 40)
		}
		raw, err := json.Marshal(recorded.meta)
		if err != nil {
			t.Fatal(err)
		}
		pilotWrite(t, filepath.Join(root, recorded.dir, "review.json"), raw)
	}
	for _, tc := range []struct {
		flags []string
		ids   []string
	}{
		{[]string{"--repository", "Example/Kubewiser-Fixture", "--pr", "17", "--commit", head}, []string{second.ID, first.ID}},
		{[]string{"--repository", "example/kubewiser-fixture", "--pr", "1"}, nil},
		{[]string{"--commit", head}, []string{second.ID, first.ID, local.ID}},
		{[]string{"--head", head, "--limit", "1", "--offset", "1"}, []string{first.ID}},
		{[]string{"--since", "2999-01-01T00:00:00Z"}, nil},
	} {
		data := pilotCommand(t, 0, append([]string{"list", "--root", root}, tc.flags...)...)
		var history reviewbundle.History
		if err := json.Unmarshal(data, &history); err != nil {
			t.Fatal(err)
		}
		got := make([]string, 0, len(history.Entries))
		for _, entry := range history.Entries {
			got = append(got, entry.ID)
		}
		if !slices.Equal(got, tc.ids) {
			t.Fatalf("unexpected history for %v: %s", tc.flags, data)
		}
	}
	filter := []string{"list", "--root", root, "--repository", "example/kubewiser-fixture", "--pr", "17"}
	csvOutput := pilotCommand(t, 0, append(slices.Clone(filter), "--format", "csv")...)
	csvRows, err := csv.NewReader(bytes.NewReader(csvOutput)).ReadAll()
	if err != nil || len(csvRows) != 3 || csvRows[1][0] != second.ID || csvRows[2][0] != first.ID ||
		csvRows[1][6] != "2" || csvRows[2][6] != "1" || csvRows[1][8] != head {
		t.Fatalf("unexpected history CSV: %s (%v)", csvOutput, err)
	}
	pilotCommand(t, 2, "list", "--root", root, "--repository", "example/..")
	pilotCommand(t, 2, "list", "--root", root, "--since", "yesterday")
	pilotCommand(t, 2, append(slices.Clone(runArgs), "--output", filepath.Join(root, "invalid"), "--github-pr", "17")...)

	rawDiff := pilotCommand(t, 0, "diff", "--before", filepath.Join(root, "attempt-1"), "--after", filepath.Join(root, "attempt-2"))
	var diff reviewbundle.BundleComparison
	if err := json.Unmarshal(rawDiff, &diff); err != nil || diff.BaselineReuse.Status != "compatible" || len(diff.BaselineReuse.Reasons) != 0 {
		t.Fatalf("matching CI baseline could not be compared: %s (%v)", rawDiff, err)
	}

	bundle := filepath.Join(root, "attempt-2")
	file := filepath.Join(bundle, "review.json")
	raw := pilotRead(t, file)
	pilotWrite(t, file, bytes.Replace(raw, []byte(second.InputSetSHA256), []byte(strings.Repeat("0", 64)), 1))
	pilotCommand(t, 2, "verify", "--bundle", bundle)
}

func TestReviewPilotCurrentHeadHistory(t *testing.T) {
	after, profile, _ := pilotInputs(t)
	before := filepath.Join(filepath.Dir(after), "기준 입력")
	prepared, err := reviewbundle.Prepare(t.Context(), profile, before, after)
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	base, current, earlier := strings.Repeat("a", 40), strings.Repeat("b", 40), strings.Repeat("c", 40)
	const repo = "example/kubewiser-fixture"
	var ids []string
	for i, tc := range []struct {
		dir, head, repo  string
		pr, run, attempt uint64
	}{
		{"current", current, repo, 17, 442, 1},
		{"current-rerun", current, repo, 17, 442, 2},
		{"earlier-head-rerun", earlier, repo, 17, 441, 3},
		{"other-pr", current, repo, 18, 443, 1},
		{"other-repo", current, "example/another", 17, 444, 1},
		{"local", current, "", 0, 0, 0},
	} {
		github := reviewbundle.GitHubRun{Repository: tc.repo, PullRequest: tc.pr, RunID: tc.run, RunAttempt: tc.attempt}
		result, err := prepared.Compare(base, tc.head, github, time.Date(2026, 12, 8, 0, i, 0, 0, time.UTC))
		if err != nil {
			t.Fatal(err)
		}
		meta, err := result.Save(filepath.Join(root, tc.dir), []byte("<p>demo</p>"), []byte("<p>demo</p>"))
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, meta.ID)
	}

	query := []string{"list", "--root", root, "--repository", "Example/Kubewiser-Fixture", "--pr", "17"}
	annotated := append(slices.Clone(query), "--current-head", current)
	raw := pilotCommand(t, 0, annotated...)
	var history reviewbundle.History
	if err := json.Unmarshal(raw, &history); err != nil || history.CurrentHead != current || len(history.Entries) != 3 {
		t.Fatalf("unexpected scoped PR history: %s (%v)", raw, err)
	}
	want := []struct {
		id, revision string
		run, attempt uint64
	}{
		{ids[2], "other", 441, 3},
		{ids[1], "current", 442, 2},
		{ids[0], "current", 442, 1},
	}
	for i, entry := range history.Entries {
		w := want[i]
		if entry.ID != w.id || entry.HeadStatus != w.revision || entry.GitHub == nil ||
			entry.GitHub.RunID != w.run || entry.GitHub.RunAttempt != w.attempt {
			t.Fatalf("incorrect history row %d: %+v", i, entry)
		}
	}

	csvOutput := pilotCommand(t, 0, append(slices.Clone(annotated), "--format", "csv")...)
	rows, err := csv.NewReader(bytes.NewReader(csvOutput)).ReadAll()
	if err != nil || len(rows) != 4 || len(rows[0]) != 16 ||
		!slices.Equal(rows[0][14:], []string{"current_head", "head_status"}) {
		t.Fatalf("unexpected annotated CSV: %s (%v)", csvOutput, err)
	}
	for i, w := range want {
		row := rows[i+1]
		if row[0] != w.id || row[14] != current || row[15] != w.revision {
			t.Fatalf("CSV differs from JSON: %s", csvOutput)
		}
	}
	unannotated := pilotCommand(t, 0, query...)
	if bytes.Contains(unannotated, []byte("current_head")) || bytes.Contains(unannotated, []byte("head_status")) {
		t.Fatalf("default JSON gained PR head classification: %s", unannotated)
	}
	defaultCSV := pilotCommand(t, 0, append(slices.Clone(query), "--format", "csv")...)
	rows, err = csv.NewReader(bytes.NewReader(defaultCSV)).ReadAll()
	if err != nil || len(rows) != 4 || len(rows[0]) != 14 {
		t.Fatalf("default CSV columns changed: %s (%v)", defaultCSV, err)
	}
	html := pilotCommand(t, 0, append(slices.Clone(annotated), "--format", "html")...)
	if !bytes.Contains(html, []byte("<code>"+current+"</code>")) ||
		bytes.Count(html, []byte("<br>현재 후보")) != 2 || bytes.Count(html, []byte("<br>다른 후보")) != 1 ||
		!bytes.Contains(html, []byte("실행 442 · 시도 2")) {
		t.Fatalf("HTML history omitted candidate status or attempt: %s", html)
	}

	filtered := pilotCommand(t, 0, append(slices.Clone(annotated), "--head", current, "--limit", "1", "--offset", "1")...)
	if err := json.Unmarshal(filtered, &history); err != nil || len(history.Entries) != 1 ||
		history.Entries[0].ID != ids[0] || history.Entries[0].HeadStatus != "current" {
		t.Fatalf("candidate filtering and pagination changed: %s (%v)", filtered, err)
	}
	missing := strings.Repeat("d", 40)
	raw = pilotCommand(t, 0, append(slices.Clone(query), "--current-head", missing, "--head", missing)...)
	if err := json.Unmarshal(raw, &history); err != nil || history.CurrentHead != missing || len(history.Entries) != 0 {
		t.Fatalf("missing candidate did not return an empty scoped history: %s (%v)", raw, err)
	}
	const validation = "requires --current-head as a full lower-case Git commit ID with --repository and --pr"
	pilotFailure(t, validation, "list", "--root", root, "--current-head", current)
	pilotFailure(t, validation, "list", "--root", root, "--pr", "17", "--current-head", current)
	pilotFailure(t, validation, "list", "--root", root, "--repository", repo, "--current-head", current)
	pilotFailure(t, validation, append(slices.Clone(query), "--current-head", "HEAD")...)
}

func TestReviewPilotCurrentRevisionHistory(t *testing.T) {
	after, profile, _ := pilotInputs(t)
	before := filepath.Join(filepath.Dir(after), "기준 입력")
	prepared, err := reviewbundle.Prepare(t.Context(), profile, before, after)
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	base, head := strings.Repeat("a", 40), strings.Repeat("b", 40)
	otherBase, otherHead := strings.Repeat("c", 40), strings.Repeat("d", 40)
	const repository = "example/kubewiser-fixture"
	for i, candidate := range []struct {
		name, base, head string
		check            uint64
	}{
		{"observe", base, head, 51001},
		{"block", base, head, 51002},
		{"earlier-head", base, otherHead, 51003},
		{"earlier-both", otherBase, otherHead, 51004},
		{"earlier-base", otherBase, head, 51005},
	} {
		run := reviewbundle.GitHubRun{Repository: repository, PullRequest: 17, RunID: 442, RunAttempt: 1, CheckRunID: candidate.check}
		result, err := prepared.Compare(candidate.base, candidate.head, run, time.Date(2026, 12, 8, 0, i, 0, 0, time.UTC))
		if err != nil {
			t.Fatal(err)
		}
		if _, err = result.Save(filepath.Join(root, candidate.name), []byte("<p>demo</p>"), []byte("<p>demo</p>")); err != nil {
			t.Fatal(err)
		}
	}

	query := []string{"list", "--root", root, "--repository", repository, "--pr", "17", "--current-head", head, "--current-base", base}
	raw := pilotCommand(t, 0, query...)
	var history reviewbundle.History
	want := []string{"other_base", "other_base_and_head", "other_head", "current", "current"}
	if err := json.Unmarshal(raw, &history); err != nil || history.CurrentBase != base || history.CurrentHead != head || len(history.Entries) != len(want) {
		t.Fatalf("unexpected revision history: %s (%v)", raw, err)
	}
	for i, entry := range history.Entries {
		if entry.RevisionStatus != want[i] || entry.GitHub == nil || entry.GitHub.CheckRunID != uint64(51005-i) {
			t.Fatalf("incorrect revision classification or check ID: %+v", entry)
		}
	}
	if history.Entries[0].HeadStatus != "current" || history.Entries[0].RevisionStatus != "other_base" {
		t.Fatalf("a record with the current head and another base lost its revision status: %+v", history.Entries[0])
	}

	csvOutput := pilotCommand(t, 0, append(slices.Clone(query), "--format", "csv")...)
	rows, err := csv.NewReader(bytes.NewReader(csvOutput)).ReadAll()
	if err != nil || len(rows) != len(want)+1 || len(rows[0]) != 18 ||
		!slices.Equal(rows[0][14:], []string{"current_head", "head_status", "current_base", "revision_status"}) {
		t.Fatalf("revision annotations changed the earlier CSV columns: %s (%v)", csvOutput, err)
	}
	for i, row := range rows[1:] {
		if row[14] != head || row[16] != base || row[17] != want[i] {
			t.Fatalf("CSV differs from the revision history: %s", csvOutput)
		}
	}

	html := pilotCommand(t, 0, append(slices.Clone(query), "--format", "html")...)
	html = bytes.ReplaceAll(html, []byte("\n"), nil)
	if bytes.Count(html, []byte("<br>현재 기준·후보")) != 2 || bytes.Contains(html, []byte("<br>현재 후보")) {
		t.Fatalf("the history presented an old base as a current review: %s", html)
	}
	for _, text := range []string{base, otherBase, "<br>다른 기준</td>", "<br>다른 후보</td>", "<br>다른 기준·후보</td>", "검사 51001", "검사 51002"} {
		if !bytes.Contains(html, []byte(text)) {
			t.Fatalf("the history is missing %q: %s", text, html)
		}
	}
	const validation = "requires --current-base as a full lower-case Git commit ID with --current-head"
	pilotFailure(t, validation, "list", "--root", root, "--repository", repository, "--pr", "17", "--current-base", base)
	pilotFailure(t, validation, append(slices.Clone(query[:len(query)-1]), "HEAD")...)
}

func TestReviewPilotRulesetProvenance(t *testing.T) {
	_, _, inputs := pilotInputs(t)
	root := t.TempDir()
	run := append([]string{"run"}, inputs...)
	run = append(run, "--before-ref", strings.Repeat("a", 40), "--after-ref", strings.Repeat("b", 40))
	original := filepath.Join(root, "original")
	pilotCommand(t, 1, append(slices.Clone(run), "--output", original)...)

	const later = "network-review/v999"
	for _, tc := range []struct {
		name, baseline, candidate, wantError string
	}{
		{name: "legacy reports", baseline: "", candidate: ""},
		{name: "previous ruleset", baseline: "network-review/v1", candidate: "network-review/v1"},
		{name: "different recorded ruleset", baseline: later, candidate: later},
		{name: "missing candidate ruleset", baseline: network.ReviewRuleset, candidate: "", wantError: "analysis ruleset differs"},
		{name: "conflicting rulesets", baseline: network.ReviewRuleset, candidate: later, wantError: "analysis ruleset differs"},
		{name: "malformed ruleset", baseline: "network-review/v0", candidate: "network-review/v0", wantError: "invalid analysis ruleset"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bundle := filepath.Join(t.TempDir(), "review")
			pilotCommand(t, 1, append(slices.Clone(run), "--output", bundle)...)
			for name, ruleset := range map[string]string{"baseline.json": tc.baseline, "candidate.json": tc.candidate} {
				var fields map[string]json.RawMessage
				if err := json.Unmarshal(pilotRead(t, filepath.Join(bundle, name)), &fields); err != nil {
					t.Fatal(err)
				}
				if ruleset == "" {
					delete(fields, "analysis_ruleset")
				} else {
					fields["analysis_ruleset"] = json.RawMessage(strconv.Quote(ruleset))
				}
				rewritePilotReport(t, bundle, name, fields)
			}
			if tc.wantError != "" {
				pilotFailure(t, tc.wantError, "verify", "--bundle", bundle)
				return
			}
			archive := filepath.Join(t.TempDir(), "review.zip")
			pilotCommand(t, 0, "pack", "--bundle", bundle, "--output", archive)
			pilotCommand(t, 0, "verify", "--archive", archive)
			raw := pilotCommand(t, 0, "diff", "--before", original, "--after", archive)
			var diff reviewbundle.BundleComparison
			if err := json.Unmarshal(raw, &diff); err != nil || diff.Before.AnalysisRuleset != network.ReviewRuleset ||
				diff.After.AnalysisRuleset != tc.candidate ||
				slices.Contains(diff.Limitations, "analysis_ruleset_changed") != (tc.candidate != "") {
				t.Fatalf("incorrect ruleset comparison: %s (%v)", raw, err)
			}
		})
	}
}

func TestReviewPilotIncompatibleHistory(t *testing.T) {
	_, profile, inputs := pilotInputs(t)
	root := t.TempDir()
	run := func(name string) string {
		t.Helper()
		out := filepath.Join(root, name)
		args := append([]string{"run"}, inputs...)
		pilotCommand(t, 1, append(args, "--before-ref", strings.Repeat("a", 40), "--after-ref", strings.Repeat("b", 40), "--output", out)...)
		return out
	}
	base := run("original")
	legacy := run("legacy")
	candidate := filepath.Join(legacy, "candidate.json")
	var rawFields map[string]json.RawMessage
	if err := json.Unmarshal(pilotRead(t, candidate), &rawFields); err != nil {
		t.Fatal(err)
	}
	delete(rawFields, "review_required_path_rows")
	rewritePilotReport(t, legacy, "candidate.json", rawFields)
	pilotCommand(t, 0, "verify", "--bundle", legacy)
	gate := filepath.Join(filepath.Dir(profile), "ci-gate.json")
	pilotWrite(t, gate, append(pilotRead(t, gate), '\n'))
	newer := run("candidate")
	for _, tc := range []struct{ path, reason string }{
		{legacy, "required_path_rows_unavailable"},
		{newer, "gate_changed"},
	} {
		raw := pilotCommand(t, 0, "diff", "--before", base, "--after", tc.path)
		var diff reviewbundle.BundleComparison
		if err := json.Unmarshal(raw, &diff); err != nil || diff.PathComparison != "aggregate_only" ||
			len(diff.Changes) != 0 || !slices.Contains(diff.Limitations, tc.reason) || diff.After.Candidate.Blocking != 1 ||
			diff.BaselineReuse.Status != "recheck" || !slices.Contains(diff.BaselineReuse.Reasons, "checkout_source_unverified") {
			t.Fatalf("unexpected incompatible review comparison: %s (%v)", raw, err)
		}
		if tc.reason == "gate_changed" && !slices.Equal(diff.BaselineReuse.ChangedInputs, []string{"gate"}) {
			t.Fatalf("gate digest change was not recorded: %s", raw)
		}
	}
	rawFields["review_required_path_rows"] = json.RawMessage(`[999999]`)
	rewritePilotReport(t, legacy, "candidate.json", rawFields)
	pilotFailure(t, "invalid required path row", "verify", "--bundle", legacy)
	metadata := filepath.Join(newer, "review.json")
	old := pilotRead(t, metadata)
	pilotWrite(t, metadata, bytes.Replace(old, []byte(`"schema_version": "v1"`), []byte(`"schema_version": "v99", "new_format_field": 1`), 1))
	pilotWrite(t, filepath.Join(newer, "future-format.json"), []byte("{}"))
	var h reviewbundle.History
	out := pilotCommand(t, 0, "list", "--root", root)
	if err := json.Unmarshal(out, &h); err != nil || !slices.Equal(h.Unsupported, []string{"candidate"}) ||
		!slices.Equal(h.Invalid, []string{"legacy"}) || len(h.Entries) != 1 {
		t.Fatalf("unexpected history classifications: %s (%v)", out, err)
	}
}

func TestReviewPilotHistoryPagesWithTiedTimes(t *testing.T) {
	after, profile, _ := pilotInputs(t)
	before := filepath.Join(filepath.Dir(after), "기준 입력")
	prepared, err := reviewbundle.Prepare(context.Background(), profile, before, after)
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	var ids []string
	for _, name := range []string{"normal", "=sheet"} {
		result, err := prepared.Compare(strings.Repeat("a", 40), strings.Repeat("b", 40),
			reviewbundle.GitHubRun{}, time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC))
		if err != nil {
			t.Fatal(err)
		}
		meta, err := result.Save(filepath.Join(root, name), []byte("<p>demo</p>"), []byte("<p>demo</p>"))
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, meta.ID)
	}
	slices.Sort(ids)
	for index, id := range ids {
		var h reviewbundle.History
		raw := pilotCommand(t, 0, "list", "--root", root, "--limit", "1", "--offset", fmt.Sprint(index))
		if err := json.Unmarshal(raw, &h); err != nil || len(h.Entries) != 1 || h.Entries[0].ID != id {
			t.Fatalf("incorrect history page %d: %s (%v)", index, raw, err)
		}
		entry := h.Entries[0]
		if entry.CandidateFinding == nil || entry.CandidateFinding.Report != entry.Report {
			t.Fatalf("report without an anchor should link to its full view: %+v", entry)
		}
	}
	csvOutput := pilotCommand(t, 0, "list", "--root", root, "--format", "csv")
	rows, err := csv.NewReader(bytes.NewReader(csvOutput)).ReadAll()
	if err != nil || len(rows) != 3 || rows[1][0] != ids[0] || rows[2][0] != ids[1] {
		t.Fatalf("CSV order differs from JSON: %s (%v)", csvOutput, err)
	}
	if rows[1][12] != "'=sheet" && rows[2][12] != "'=sheet" {
		t.Fatalf("CSV folder name was not escaped: %s", csvOutput)
	}
}

func TestReviewPilotMixedRequiredPathTransitions(t *testing.T) {
	after, profile, inputs := pilotInputs(t)
	before := filepath.Join(filepath.Dir(after), "기준 입력")
	const demo = "docs/examples/network-migration"
	const cacheEnv = "        - {name: CACHE_ADDR, value: 'internal-cache:6379'}"
	base := string(pilotRead(t, filepath.Join(pilotExample, "before.yaml")))
	if !strings.Contains(base, cacheEnv) {
		t.Fatal("the demo workload is missing the cache dependency")
	}
	base = strings.Replace(base, cacheEnv, cacheEnv+
		"\n        - {name: ROLLOUT_URL, value: 'https://internal-rollout:8443'}", 1)
	base += `
---
apiVersion: v1
kind: Pod
metadata: {name: rollout-0, namespace: demo, labels: {app: rollout}}
spec:
  containers:
    - name: rollout
      image: example.invalid/rollout:1
      ports: [{containerPort: 8443}]
---
apiVersion: v1
kind: Service
metadata: {name: internal-rollout, namespace: demo}
spec: {selector: {app: rollout}, ports: [{port: 8443}]}
`
	blockIngress := func(label string) string {
		return fmt.Sprintf(`
---
apiVersion: networking.k8s.io/v1
kind: NetworkPolicy
metadata: {name: isolate-%s, namespace: demo}
spec:
  podSelector: {matchLabels: {app: %s}}
  policyTypes: [Ingress]
`, label, label)
	}
	pilotWrite(t, filepath.Join(before, demo, "before.yaml"), []byte(base+blockIngress("api")+blockIngress("cache")))
	pilotWrite(t, filepath.Join(after, demo, "after.yaml"), []byte(base+blockIngress("api")+blockIngress("rollout")))

	gateFile := filepath.Join(filepath.Dir(profile), "ci-gate.json")
	var policy network.GatePolicy
	if err := json.Unmarshal(pilotRead(t, gateFile), &policy); err != nil || len(policy.Required) != 1 {
		t.Fatalf("invalid pilot gate fixture: %v", err)
	}
	api := policy.Required[0]
	cache, rollout := api, api
	cache.Destination.Name, cache.Destination.Port = "internal-cache", 6379
	rollout.Destination.Name, rollout.Destination.Port = "internal-rollout", 8443
	policy.Required = []network.DependencyRef{cache, api, rollout}
	gate, err := json.Marshal(policy)
	if err != nil {
		t.Fatal(err)
	}
	pilotWrite(t, gateFile, gate)

	output := filepath.Join(t.TempDir(), "mixed")
	command := append(append([]string{"run"}, inputs...), "--before-ref", strings.Repeat("a", 40),
		"--after-ref", strings.Repeat("b", 40), "--output", output)
	raw := pilotCommand(t, 1, command...)
	var meta reviewbundle.Metadata
	if err := json.Unmarshal(raw, &meta); err != nil || meta.Baseline.Blocking != 2 || meta.Candidate.Blocking != 2 ||
		meta.Baseline.Required != 3 || meta.Candidate.Required != 3 {
		t.Fatalf("gate counts do not match the mixed fixture: %s (%v)", raw, err)
	}
	pilotCommand(t, 0, "verify", "--bundle", output)

	read := func(filename string) network.Comparison {
		t.Helper()
		var comparison network.Comparison
		if err := json.Unmarshal(pilotRead(t, filepath.Join(output, filename)), &comparison); err != nil {
			t.Fatal(err)
		}
		return comparison
	}
	baseline, candidate := read("baseline.json"), read("candidate.json")
	rowFor := func(report network.Comparison, port int, blocked bool) int {
		t.Helper()
		for i, row := range report.Rows {
			if !row.Required || row.After == nil || row.After.Destination.Port != port {
				continue
			}
			isBlocked := slices.ContainsFunc(report.Gate.Decisions, func(decision network.GateDecision) bool {
				return decision.Row == i+1 && decision.Condition == "target_policy_block" && decision.Decision == "blocking"
			})
			if isBlocked != blocked {
				t.Fatalf("required row for port %d has blocking state %t, want %t", port, isBlocked, blocked)
			}
			return i + 1
		}
		t.Fatalf("missing required row for port %d", port)
		return 0
	}

	summary := string(pilotRead(t, filepath.Join(output, "summary.md")))
	if !strings.Contains(summary, "1 new, 1 still blocking, 1 resolved") {
		t.Fatalf("unexpected required path counts in summary: %s", summary)
	}
	var last int
	for i, entry := range []struct {
		port                    int
		state                   string
		beforeBlock, afterBlock bool
	}{{6379, "resolved", true, false}, {80, "remaining", true, true}, {8443, "new", false, true}} {
		line := fmt.Sprintf("| %d | `%s` | %d | %d |", i+1, entry.state,
			rowFor(baseline, entry.port, entry.beforeBlock), rowFor(candidate, entry.port, entry.afterBlock))
		pos := strings.Index(summary, line)
		if pos <= last {
			t.Fatalf("summary did not preserve row numbers in gate order for %q: %s", line, summary)
		}
		last = pos
	}
	for _, privateName := range []string{"internal-api", "internal-cache", "internal-rollout"} {
		if strings.Contains(summary, privateName) {
			t.Fatalf("summary exposed the private path name %q", privateName)
		}
	}
}

func TestReviewPilotHistoryBaselineOnlyBlock(t *testing.T) {
	after, _, args := pilotInputs(t)
	before := filepath.Join(filepath.Dir(after), "기준 입력")
	const demo = "docs/examples/network-migration"
	pilotWrite(t, filepath.Join(before, demo, "before.yaml"), pilotRead(t, filepath.Join(pilotExample, "after.yaml")))
	pilotWrite(t, filepath.Join(after, demo, "after.yaml"), pilotRead(t, filepath.Join(pilotExample, "before.yaml")))
	historyRoot := t.TempDir()
	output := filepath.Join(historyRoot, "baseline")
	run := append([]string{"run"}, args...)
	pilotCommand(t, 1, append(run, "--before-ref", strings.Repeat("a", 40),
		"--after-ref", strings.Repeat("b", 40), "--output", output)...)
	summary := pilotRead(t, filepath.Join(output, "summary.md"))
	if !bytes.Contains(summary, []byte("| Baseline row | Gate condition |")) ||
		!bytes.Contains(summary, []byte("/Pod/demo/demo-app` · `before.manifest:9` | `demo/isolate-api`")) ||
		bytes.Contains(summary, []byte("| Candidate row | Gate condition |")) {
		t.Fatalf("summary did not link the baseline-only block to its input: %s", summary)
	}
	listed := pilotCommand(t, 0, "list", "--root", historyRoot)
	var history reviewbundle.History
	if err := json.Unmarshal(listed, &history); err != nil || len(history.Entries) != 1 {
		t.Fatalf("unexpected history: %s (%v)", listed, err)
	}
	entry := history.Entries[0]
	if entry.Baseline != "failed" || entry.Candidate != "passed" || entry.CandidateFinding != nil ||
		entry.BaselineReport != "./baseline/baseline.json" || entry.Status != "failed" {
		t.Fatalf("history lost the baseline-only block: %+v", entry)
	}
	html := pilotCommand(t, 0, "list", "--root", historyRoot, "--format", "html")
	if !bytes.Contains(html, []byte(`href="./baseline/baseline.json"`)) || bytes.Contains(html, []byte("review-row-")) {
		t.Fatalf("incorrect history link for baseline-only block: %s", html)
	}
}

func TestReviewPilotHistoryWorkerOrdering(t *testing.T) {
	after, profile, _ := pilotInputs(t)
	before := filepath.Join(filepath.Dir(after), "기준 입력")
	prepared, err := reviewbundle.Prepare(t.Context(), profile, before, after)
	if err != nil {
		t.Fatal(err)
	}
	result, err := prepared.Compare(strings.Repeat("a", 40), strings.Repeat("b", 40),
		reviewbundle.GitHubRun{}, time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	var verified, invalid, incomplete, unsupported []string
	for i := 15; i >= 0; i-- {
		name := fmt.Sprintf("review-%02d", i)
		dir := filepath.Join(root, name)
		switch i % 4 {
		case 0, 1:
			body := []byte("<p>fixture</p>")
			if _, err := result.Save(dir, body, body); err != nil {
				t.Fatal(err)
			}
			if i%4 == 0 {
				verified = append(verified, name)
			} else {
				file := filepath.Join(dir, "review.ko.html")
				raw := pilotRead(t, file)
				raw[0] ^= 1
				pilotWrite(t, file, raw)
				invalid = append(invalid, name)
			}
		case 2:
			pilotWrite(t, filepath.Join(dir, "candidate.json"), []byte("{}"))
			incomplete = append(incomplete, name)
		case 3:
			pilotWrite(t, filepath.Join(dir, "review.json"), []byte("{\"schema_version\":\"v99\"}"))
			unsupported = append(unsupported, name)
		}
	}
	slices.Sort(verified)
	slices.Sort(invalid)
	slices.Sort(incomplete)
	slices.Sort(unsupported)
	if err := os.Mkdir(filepath.Join(root, "empty"), 0700); err != nil {
		t.Fatal(err)
	}
	pilotWrite(t, filepath.Join(root, "index.html"), []byte("<p>index</p>"))

	filter := reviewbundle.HistoryFilter{Limit: 2, Offset: 1}
	history, err := reviewbundle.ListContext(t.Context(), root, filter)
	if err != nil || len(history.Entries) != 2 || history.Entries[0].Directory != verified[1] ||
		history.Entries[1].Directory != verified[2] || !slices.Equal(history.Invalid, invalid) ||
		!slices.Equal(history.Incomplete, incomplete) || !slices.Equal(history.Unsupported, unsupported) {
		t.Fatalf("incorrect page or classifications: %+v (%v)", history, err)
	}
	filter.Project = "another-project"
	filtered, err := reviewbundle.ListContext(t.Context(), root, filter)
	if err != nil || len(filtered.Entries) != 0 || !slices.Equal(filtered.Invalid, invalid) ||
		!slices.Equal(filtered.Incomplete, incomplete) || !slices.Equal(filtered.Unsupported, unsupported) {
		t.Fatalf("project filtering changed archive diagnostics: %+v (%v)", filtered, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := reviewbundle.ListContext(ctx, root, filter); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled history returned %v", err)
	}
}

func rewritePilotReport(t *testing.T, bundle, report string, fields map[string]json.RawMessage) {
	t.Helper()
	encoded, err := json.Marshal(fields)
	if err != nil {
		t.Fatal(err)
	}
	var meta reviewbundle.Metadata
	metadata := filepath.Join(bundle, "review.json")
	if err := json.Unmarshal(pilotRead(t, metadata), &meta); err != nil {
		t.Fatal(err)
	}
	for i, art := range meta.Artifacts {
		if art.Name == report {
			meta.Artifacts[i].Bytes = len(encoded)
			meta.Artifacts[i].SHA256 = fmt.Sprintf("%x", sha256.Sum256(encoded))
		}
	}
	raw, err := json.Marshal(meta)
	if err != nil {
		t.Fatal(err)
	}
	pilotWrite(t, filepath.Join(bundle, report), encoded)
	pilotWrite(t, metadata, raw)
}

func TestReviewPilotManifestList(t *testing.T) {
	after, profile, inputs := pilotInputs(t)
	const base = "docs/examples/network-migration/"
	original := pilotRead(t, filepath.Join(after, base, "after.yaml"))
	original = bytes.ReplaceAll(original, []byte("\r\n"), []byte("\n"))
	first, rest, found := bytes.Cut(original, []byte("\n---\n"))
	if !found {
		t.Fatal("expected a multi-document candidate")
	}
	pilotWrite(t, filepath.Join(after, base, "a.yaml"), first)
	pilotWrite(t, filepath.Join(after, base, "z.yaml"), rest)
	config := string(pilotRead(t, profile))
	config = strings.Replace(config, `"manifest": "docs/examples/network-migration/after.yaml"`,
		`"manifests": ["docs/examples/network-migration/z.yaml", "docs/examples/network-migration/a.yaml"]`, 1)
	pilotWrite(t, profile, []byte(config))
	pilotCommand(t, 2, append([]string{"validate"}, inputs...)...)
	config = strings.Replace(config, `"schema_version": "v1"`, `"schema_version": "v2"`, 1)
	pilotWrite(t, profile, []byte(config))
	if valid := pilotCommand(t, 0, append([]string{"validate"}, inputs...)...); !bytes.Contains(valid, []byte(`"schema_version": "v2"`)) {
		t.Fatalf("unexpected profile validation: %s", valid)
	}
	out := filepath.Join(t.TempDir(), "list")
	args := append([]string{"run"}, inputs...)
	raw := pilotCommand(t, 1, append(args, "--before-ref", strings.Repeat("a", 40), "--after-ref", strings.Repeat("b", 40), "--output", out)...)
	var m reviewbundle.Metadata
	if err := json.Unmarshal(raw, &m); err != nil || m.SchemaVersion != "v2" || m.GitHub != nil {
		t.Fatalf("bad manifest-list output: %s (error %v)", raw, err)
	}
	if !slices.Contains(m.Inputs, reviewbundle.InputDigest{Role: "after.manifest.1", SHA256: fmt.Sprintf("%x", sha256.Sum256(first))}) ||
		!slices.Contains(m.Inputs, reviewbundle.InputDigest{Role: "after.manifest.2", SHA256: fmt.Sprintf("%x", sha256.Sum256(rest))}) {
		t.Fatalf("manifest roles did not follow sorted input order: %+v", m.Inputs)
	}
	pilotCommand(t, 0, "verify", "--bundle", out)

	pilotWrite(t, profile, []byte(strings.Replace(config, "/z.yaml", "/A.yaml", 1)))
	pilotCommand(t, 2, append([]string{"validate"}, inputs...)...)
	pilotWrite(t, profile, []byte(config))
	withoutNamespace := bytes.Replace(first, []byte("namespace: demo, "), nil, 1)
	if bytes.Equal(withoutNamespace, first) {
		t.Fatal("fixture must declare a namespace to exercise defaulting")
	}
	pilotWrite(t, filepath.Join(after, base, "z.yaml"), withoutNamespace)
	pilotFailure(t, "first declared in after.manifest.1 document 1", append([]string{"validate"}, inputs...)...)
}

func TestReviewPilotManifestDirectory(t *testing.T) {
	after, profile, inputs := pilotInputs(t)
	const dir = "private-input 렌더 결과"
	const configMap = "a/extra.JSON"
	const workloads = "z/workload.YAML"
	extra := []byte(`{"apiVersion":"v1","kind":"ConfigMap","metadata":{"name":"review-settings"}}`)
	candidate := pilotRead(t, filepath.Join(after, "docs/examples/network-migration/after.yaml"))
	pilotWrite(t, filepath.Join(after, dir, workloads), candidate)
	pilotWrite(t, filepath.Join(after, dir, configMap), extra)
	pilotWrite(t, filepath.Join(after, dir, "notes.txt"), []byte("invalid manifest"))
	pilotWrite(t, filepath.Join(after, dir, ".private/invalid.yaml"), []byte("invalid manifest"))

	config := strings.Replace(string(pilotRead(t, profile)), `"manifest": "docs/examples/network-migration/after.yaml"`,
		fmt.Sprintf(`"manifest_directory": %q`, dir), 1)
	validate := append([]string{"validate"}, inputs...)
	pilotWrite(t, profile, []byte(config))
	pilotFailure(t, "require review profile schema_version v2", validate...)
	config = strings.Replace(config, `"schema_version": "v1"`, `"schema_version": "v2"`, 1)
	pilotWrite(t, profile, []byte(config))
	pilotCommand(t, 0, validate...)

	run := func(bundle string) reviewbundle.Metadata {
		t.Helper()
		args := append([]string{"run"}, inputs...)
		raw := pilotCommand(t, 1, append(args, "--before-ref", strings.Repeat("a", 40),
			"--after-ref", strings.Repeat("b", 40), "--output", bundle)...)
		var meta reviewbundle.Metadata
		if err := json.Unmarshal(raw, &meta); err != nil || meta.SchemaVersion != "v2" ||
			meta.Baseline.Status != "passed" || meta.Candidate.Blocking != 1 {
			t.Fatalf("unexpected manifest-directory review: %s (%v)", raw, err)
		}
		summary := pilotRead(t, filepath.Join(bundle, "summary.md"))
		if bytes.Contains(raw, []byte(dir)) || bytes.Contains(pilotRead(t, filepath.Join(bundle, "candidate.json")), []byte(workloads)) ||
			bytes.Contains(summary, []byte(dir)) || bytes.Contains(summary, []byte(workloads)) {
			t.Fatal("manifest-directory input paths leaked into reports")
		}
		if !bytes.Contains(summary, []byte("`after.manifest.2:9`")) {
			t.Fatalf("summary lost the declaration role and line: %s", summary)
		}
		return meta
	}
	copyRoot := t.TempDir()
	bundle := filepath.Join(copyRoot, "directory")
	meta := run(bundle)
	first := reviewbundle.InputDigest{Role: "after.manifest.1", SHA256: fmt.Sprintf("%x", sha256.Sum256(extra))}
	second := reviewbundle.InputDigest{Role: "after.manifest.2", SHA256: fmt.Sprintf("%x", sha256.Sum256(candidate))}
	if i := slices.Index(meta.Inputs, first); i < 0 || i+1 == len(meta.Inputs) || meta.Inputs[i+1] != second {
		t.Fatalf("manifest-directory roles did not follow sorted input paths: %+v", meta.Inputs)
	}
	archive := filepath.Join(copyRoot, "review.zip")
	pilotCommand(t, 0, "verify", "--bundle", bundle)
	pilotCommand(t, 0, "pack", "--bundle", bundle, "--output", archive)
	pilotCommand(t, 0, "verify", "--archive", archive)

	selector := fmt.Sprintf(`"manifest_directory": %q`, dir)
	list := fmt.Sprintf(`"manifests": [%q, %q]`, dir+"/"+workloads, dir+"/"+configMap)
	pilotWrite(t, profile, []byte(strings.Replace(config, selector, list, 1)))
	explicit := run(filepath.Join(copyRoot, "list"))
	if !slices.Equal(meta.Inputs[1:], explicit.Inputs[1:]) {
		t.Fatalf("directory and list inputs differ beyond the profile: %+v, %+v", meta.Inputs, explicit.Inputs)
	}
	pilotWrite(t, profile, []byte(strings.Replace(config, selector, selector+", "+list, 1)))
	pilotFailure(t, "manifest_directory cannot be combined with manifest or manifests", validate...)
	pilotWrite(t, profile, []byte(config))
	pilotWrite(t, filepath.Join(after, dir, "z/duplicate.yml"), extra)
	pilotFailure(t, "first declared in after.manifest.1 document 1", validate...)
}

func TestReviewPilotGatePreviewReference(t *testing.T) {
	after, profile, inputs := pilotInputs(t)
	before := filepath.Join(filepath.Dir(after), "기준 입력")
	prepared, err := reviewbundle.Prepare(t.Context(), profile, before, after)
	if err != nil {
		t.Fatal(err)
	}
	recordedAt := time.Date(2020, 12, 8, 23, 59, 59, 0, time.UTC)
	beforeRef, afterRef := strings.Repeat("a", 40), strings.Repeat("b", 40)
	github := reviewbundle.GitHubRun{Repository: "owner/repo", PullRequest: 12, RunID: 23, RunAttempt: 2, CheckRunID: 34}
	result, err := prepared.Compare(beforeRef, afterRef, github, recordedAt)
	if err != nil {
		t.Fatal(err)
	}
	var ko, en bytes.Buffer
	if err := writeBilingualComparisonHTML(&ko, &en, result.CandidateReport); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	bundle := filepath.Join(dir, "saved")
	archive := filepath.Join(dir, "saved.zip")
	meta, err := result.SaveContext(t.Context(), bundle, ko.Bytes(), en.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	pilotCommand(t, 0, "pack", "--bundle", bundle, "--output", archive)
	proposed := filepath.Join(dir, "proposed.json")
	var policy network.GatePolicy
	if err := json.Unmarshal(pilotRead(t, filepath.Join(filepath.Dir(profile), "ci-gate.json")), &policy); err != nil {
		t.Fatal(err)
	}
	policy.Exceptions = []network.GateException{{Path: policy.Required[0], Condition: "target_policy_block",
		Owner: "private-owner", Reason: "private-reason", ExpiresOn: recordedAt.Format(time.DateOnly)}}
	policyJSON, err := json.Marshal(policy)
	if err != nil {
		t.Fatal(err)
	}
	pilotWrite(t, proposed, policyJSON)

	expectation := filepath.Join(dir, "expect.json")
	writeExpectation := func(checkID uint64) {
		t.Helper()
		run := github
		run.CheckRunID = 0
		body, err := json.Marshal(map[string]any{
			"schema_version": "v2", "archive_sha256": fmt.Sprintf("%x", sha256.Sum256(pilotRead(t, archive))),
			"before_ref": beforeRef, "after_ref": afterRef, "github": run, "check_run_id": checkID,
		})
		if err != nil {
			t.Fatal(err)
		}
		pilotWrite(t, expectation, body)
	}
	writeExpectation(github.CheckRunID)
	base := append([]string{"preview-gate"}, inputs...)
	base = append(base, "--proposed-gate", proposed)
	preview := func(args ...string) reviewbundle.GatePreview {
		t.Helper()
		raw := pilotCommand(t, 0, append(slices.Clone(base), args...)...)
		var out reviewbundle.GatePreview
		if err := json.Unmarshal(raw, &out); err != nil ||
			bytes.Contains(raw, []byte("private-owner")) || bytes.Contains(raw, []byte("private-reason")) {
			t.Fatalf("invalid preview result: %s (%v)", raw, err)
		}
		return out
	}
	verifyReference := func(got reviewbundle.GatePreview, expected bool) {
		t.Helper()
		if got.Reference == nil || got.Reference.ExpectationVerified != expected ||
			got.Reference.CurrentGateComparison != "matches" || got.Reference.Review.GitHub == nil ||
			got.Reference.Review.GitHub.CheckRunID != github.CheckRunID || got.Reference.Review.ID != meta.ID ||
			got.Reference.Review.BeforeRef != beforeRef || got.Reference.Review.AfterRef != afterRef ||
			!got.EvaluatedAt.Equal(recordedAt) || got.Namespace != "demo" ||
			got.Current.Blocking != 1 || got.Proposed.Blocking != 0 || got.ResolvedBlockingPaths != 1 ||
			got.InputSetSHA256 != meta.InputSetSHA256 || !slices.Equal(got.Inputs, meta.Inputs) ||
			got.AnalysisRuleset != network.ReviewRuleset || got.Reference.Review.AnalysisRuleset != network.ReviewRuleset {
			t.Fatalf("incomplete replay: %+v", got)
		}
	}
	verifyReference(preview("--review", bundle), false)
	verifyReference(preview("--review", archive, "--expect", expectation), true)
	if live := preview(); live.Reference != nil || live.Proposed.Blocking != 1 || live.EvaluatedAt.Equal(recordedAt) {
		t.Fatalf("ordinary preview did not use the current time: %+v", live)
	}
	pilotFailure(t, "--expect requires --review", append(slices.Clone(base), "--expect", expectation)...)
	writeExpectation(github.CheckRunID + 1)
	pilotFailure(t, "check_run_id differs", append(slices.Clone(base), "--review", archive, "--expect", expectation)...)

	manifest := filepath.Join(after, "docs", "examples", "network-migration", "after.yaml")
	pilotWrite(t, manifest, append(pilotRead(t, manifest), []byte("\n# Different checkout bytes.\n")...))
	pilotFailure(t, "policy preview inputs differ", append(slices.Clone(base), "--review", bundle)...)
}

func TestReviewPilotGatePreview(t *testing.T) {
	_, profile, inputs := pilotInputs(t)
	gate := filepath.Join(filepath.Dir(profile), "ci-gate.json")
	raw := pilotRead(t, gate)
	proposedFile := filepath.Join(t.TempDir(), "proposed.json")
	var policy map[string]json.RawMessage
	if err := json.Unmarshal(raw, &policy); err != nil {
		t.Fatal(err)
	}
	policy["fail_on"] = json.RawMessage(`["target_observed_drop"]`)
	proposed, err := json.Marshal(policy)
	if err != nil {
		t.Fatal(err)
	}
	pilotWrite(t, proposedFile, proposed)
	args := append([]string{"preview-gate"}, inputs...)
	args = append(args, "--proposed-gate", proposedFile)
	out := pilotCommand(t, 0, args...)
	var preview reviewbundle.GatePreview
	if err := json.Unmarshal(out, &preview); err != nil ||
		preview.Current.Status != "failed" || preview.Current.Blocking != 1 ||
		preview.Proposed.Status != "passed" || preview.NewBlockingPaths != 0 || preview.ResolvedBlockingPaths != 1 ||
		preview.CurrentGateSHA256 != fmt.Sprintf("%x", sha256.Sum256(raw)) ||
		preview.ProposedGateSHA256 != fmt.Sprintf("%x", sha256.Sum256(proposed)) {
		t.Fatalf("unexpected preview: %s (%v)", out, err)
	}
	wantDefaults := []string{"target_policy_block", "partial_backend_block", "target_evidence_missing", "cannot_compare"}
	if !slices.Equal(preview.CurrentFailOn, wantDefaults) || !slices.Equal(preview.ProposedFailOn, []string{"target_observed_drop"}) ||
		len(preview.Changes) != 1 {
		t.Fatalf("unexpected gate scope or conditions: %s", out)
	}
	change := preview.Changes[0]
	if change.CurrentRequiredIndex != 1 || change.ProposedRequiredIndex != 1 || change.BlockingTransition != "resolved" ||
		!slices.Equal(change.Current, []reviewbundle.GatePreviewDecision{{Condition: "target_policy_block", Decision: "blocking"}}) ||
		change.Proposed == nil || len(change.Proposed) != 0 {
		t.Fatalf("unexpected resolved path: %+v", change)
	}

	for _, fallback := range []struct {
		name   string
		failOn json.RawMessage
	}{
		{name: "omitted"},
		{name: "empty", failOn: json.RawMessage(`[]`)},
	} {
		t.Run(fallback.name, func(t *testing.T) {
			delete(policy, "fail_on")
			if fallback.failOn != nil {
				policy["fail_on"] = fallback.failOn
			}
			proposed, err := json.Marshal(policy)
			if err != nil {
				t.Fatal(err)
			}
			pilotWrite(t, proposedFile, proposed)
			out := pilotCommand(t, 0, args...)
			var preview reviewbundle.GatePreview
			if err := json.Unmarshal(out, &preview); err != nil || !slices.Equal(preview.ProposedFailOn, wantDefaults) ||
				preview.Proposed.Status != "failed" || preview.RemainingBlockingPaths != 1 ||
				preview.Changes == nil || len(preview.Changes) != 0 {
				t.Fatalf("default policy behavior changed: %s (%v)", out, err)
			}
		})
	}

	var required []network.DependencyRef
	if err := json.Unmarshal(policy["required"], &required); err != nil || len(required) != 1 {
		t.Fatalf("bad fixture required paths: %v", err)
	}
	t.Run("required evidence missing", func(t *testing.T) {
		missing := required[0]
		missing.Destination.Name = "missing-service"
		proposed, err := json.Marshal(network.GatePolicy{Required: []network.DependencyRef{required[0], missing}})
		if err != nil {
			t.Fatal(err)
		}
		pilotWrite(t, proposedFile, proposed)
		out := pilotCommand(t, 0, args...)
		var preview reviewbundle.GatePreview
		if err := json.Unmarshal(out, &preview); err != nil || preview.NewBlockingPaths != 1 ||
			preview.RemainingBlockingPaths != 1 || len(preview.Changes) != 1 {
			t.Fatalf("unexpected preview for missing evidence: %s (%v)", out, err)
		}
		change := preview.Changes[0]
		if change.CurrentRequiredIndex != 0 || change.ProposedRequiredIndex != 2 || change.BlockingTransition != "new" ||
			!slices.Equal(change.Proposed, []reviewbundle.GatePreviewDecision{{Condition: "target_evidence_missing", Decision: "blocking"}}) ||
			bytes.Contains(out, []byte(missing.Destination.Name)) {
			t.Fatalf("unexpected missing-evidence change: %s", out)
		}
	})

	exception := network.GateException{Path: required[0], Condition: "target_policy_block",
		Owner: "private-owner", Reason: "private-note", StartsOn: "2000-01-01", ExpiresOn: "2200-01-01"}
	policy["exceptions"], err = json.Marshal([]network.GateException{exception})
	if err != nil {
		t.Fatal(err)
	}
	proposed, err = json.Marshal(policy)
	if err != nil {
		t.Fatal(err)
	}
	pilotWrite(t, proposedFile, proposed)
	out = pilotCommand(t, 0, args...)
	if err := json.Unmarshal(out, &preview); err != nil || preview.Proposed.Status != "passed" || len(preview.Changes) != 1 ||
		preview.ResolvedBlockingPaths != 1 || preview.Changes[0].BlockingTransition != "resolved" ||
		!slices.Equal(preview.Changes[0].Proposed, []reviewbundle.GatePreviewDecision{{
			Condition: exception.Condition, Decision: "accepted_exception",
			ExceptionStartsOn: exception.StartsOn, ExceptionExpiresOn: exception.ExpiresOn,
		}}) {
		t.Fatalf("unexpected preview for active exception: %s (%v)", out, err)
	}
	for _, hidden := range []string{"private-owner", "private-note", required[0].Destination.Name} {
		if bytes.Contains(out, []byte(hidden)) {
			t.Fatalf("gate preview exposed %q", hidden)
		}
	}

	if !bytes.Equal(raw, pilotRead(t, gate)) {
		t.Fatal("gate preview modified the trusted policy")
	}
	pilotWrite(t, proposedFile, []byte(`{"invalid": true}`))
	pilotCommand(t, 2, args...)
}

func TestReviewPilotGateExceptionChanges(t *testing.T) {
	_, profile, inputs := pilotInputs(t)
	gateFile := filepath.Join(filepath.Dir(profile), "ci-gate.json")
	var original network.GatePolicy
	if err := json.Unmarshal(pilotRead(t, gateFile), &original); err != nil {
		t.Fatal(err)
	}
	path := original.Required[0]
	retired := path
	retired.Destination.Name = "private-retired-service"
	expired := network.GateException{
		Path: retired, Condition: "target_observed_drop", Owner: "private-retired-owner",
		Reason: "private-retired-note", ExpiresOn: "2000-01-01",
	}
	before := network.GateException{
		Path: path, Condition: "target_observed_drop", Owner: "private-current-owner",
		Reason: "private-current-note", ExpiresOn: "2200-01-01",
	}
	revised := before
	revised.Owner = "private-proposed-owner"
	revised.StartsOn, revised.ExpiresOn = "2200-01-01", "2201-01-01"
	added := network.GateException{
		Path: path, Condition: "partial_backend_block", Owner: "private-added-owner",
		Reason: "private-added-note", ExpiresOn: "2200-01-01",
	}
	trusted := network.GatePolicy{
		Required: []network.DependencyRef{path, retired}, FailOn: []string{"target_policy_block"},
		Exceptions: []network.GateException{before, expired},
	}
	proposed := network.GatePolicy{
		Required: []network.DependencyRef{path}, FailOn: trusted.FailOn,
		Exceptions: []network.GateException{added, revised},
	}
	writePolicy := func(file string, policy network.GatePolicy) {
		t.Helper()
		raw, err := json.Marshal(policy)
		if err != nil {
			t.Fatal(err)
		}
		pilotWrite(t, file, raw)
	}
	writePolicy(gateFile, trusted)
	proposedFile := filepath.Join(t.TempDir(), "proposed.json")
	writePolicy(proposedFile, proposed)
	args := append(append([]string{"preview-gate"}, inputs...), "--proposed-gate", proposedFile)
	raw := pilotCommand(t, 0, args...)
	var preview reviewbundle.GatePreview
	if err := json.Unmarshal(raw, &preview); err != nil {
		t.Fatal(err)
	}
	want := []reviewbundle.GateExceptionChange{
		{
			Condition: "target_observed_drop", NotesChanged: true,
			Current:  &reviewbundle.GatePreviewException{ExceptionIndex: 1, RequiredIndex: 1, ExpiresOn: before.ExpiresOn, Status: "active"},
			Proposed: &reviewbundle.GatePreviewException{ExceptionIndex: 2, RequiredIndex: 1, StartsOn: revised.StartsOn, ExpiresOn: revised.ExpiresOn, Status: "pending"},
		},
		{
			Condition: "target_observed_drop",
			Current:   &reviewbundle.GatePreviewException{ExceptionIndex: 2, RequiredIndex: 2, ExpiresOn: expired.ExpiresOn, Status: "expired"},
		},
		{
			Condition: "partial_backend_block",
			Proposed:  &reviewbundle.GatePreviewException{ExceptionIndex: 1, RequiredIndex: 1, ExpiresOn: added.ExpiresOn, Status: "active"},
		},
	}
	if !reflect.DeepEqual(preview.ExceptionChanges, want) || preview.NewBlockingPaths != 0 ||
		preview.ResolvedBlockingPaths != 0 || preview.RemainingBlockingPaths != 1 ||
		len(preview.Changes) != 1 || preview.Changes[0].CurrentRequiredIndex != 2 ||
		preview.Changes[0].ProposedRequiredIndex != 0 || bytes.Contains(raw, []byte("private-")) {
		t.Fatalf("unexpected gate exception preview: %s", raw)
	}

	reordered := trusted
	reordered.Exceptions = []network.GateException{expired, before}
	writePolicy(proposedFile, reordered)
	if raw := pilotCommand(t, 0, args...); bytes.Contains(raw, []byte("exception_changes")) {
		t.Fatalf("exception reordering produced a change: %s", raw)
	}

	proposed.Exceptions = append(proposed.Exceptions, expired)
	writePolicy(proposedFile, proposed)
	pilotFailure(t, "exceptions[2].path must be a required dependency", args...)
}

func TestReviewPilotCancellationAndDeadline(t *testing.T) {
	_, _, args := pilotInputs(t)
	out := filepath.Join(t.TempDir(), "review")
	run := append([]string{"review", "run"}, args...)
	run = append(run, "--before-ref", strings.Repeat("a", 40), "--after-ref", strings.Repeat("b", 40), "--output", out)
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	for _, tc := range []struct {
		ctx     context.Context
		options []string
		want    string
		code    int
	}{
		{canceled, nil, "review canceled", 2},
		{canceled, []string{"--ci-exit-codes"}, "review canceled", 130},
		{context.Background(), []string{"--timeout", "1ns"}, "review timed out", 2},
		{context.Background(), []string{"--ci-exit-codes", "--timeout", "1ns"}, "review timed out", 124},
		{context.Background(), []string{"--timeout", "-1s"}, "review timeout cannot be negative", 2},
	} {
		var stdout, stderr bytes.Buffer
		code := RunContext(tc.ctx, append(slices.Clone(run), tc.options...), &stdout, &stderr)
		if code != tc.code || strings.TrimSpace(stderr.String()) != tc.want || stdout.Len() != 0 {
			t.Fatalf("unexpected %s result (%d): %s %s", tc.want, code, stderr.String(), stdout.String())
		}
		if _, err := os.Stat(out); !os.IsNotExist(err) {
			t.Fatalf("review emitted an output after %s: %v", tc.want, err)
		}
	}
}

func TestReviewPilotSavedHubbleRecordEvidence(t *testing.T) {
	after, profile, inputs := pilotInputs(t)
	const afterFields = `"after": {"flows": "requested.jsonl", "flow_capture": "requested.capture.json",`
	pilotWrite(t, profile, bytes.Replace(pilotRead(t, profile), []byte(`"after": {`), []byte(afterFields), 1))
	pilotWrite(t, filepath.Join(after, "requested.capture.json"), []byte(`{"source_namespace":"demo","since":"2026-11-25T00:00:00Z"}`))
	file := filepath.Join(after, "requested.jsonl")
	pilotWrite(t, file, nil)
	root := t.TempDir()
	run := append([]string{"run"}, inputs...)
	run = append(run, "--before-ref", strings.Repeat("a", 40), "--after-ref", strings.Repeat("b", 40))
	emptyOutput := filepath.Join(root, "empty")
	pilotCommand(t, 1, append(slices.Clone(run), "--output", emptyOutput)...)
	summary := pilotRead(t, filepath.Join(emptyOutput, "summary.md"))
	for _, want := range []string{"Request observations supplied | Empty capture", "demo · 2026-11-25T00:00:00Z", "2 / 2 / 2 | 0 / 0 / 0"} {
		if !bytes.Contains(summary, []byte(want)) {
			t.Fatalf("saved flow summary omitted %q", want)
		}
	}
	raw := pilotRead(t, filepath.Join(emptyOutput, "candidate.json"))
	if !bytes.Contains(raw, []byte(`"association": "service_selector_and_target_port"`)) ||
		bytes.Contains(raw, []byte("internal-api")) || bytes.Contains(raw, []byte("private-filter.example")) {
		t.Fatal("bundle lost service association or exposed redacted flow context")
	}
	pilotWrite(t, file, []byte(`{"node_status":{"state_change":"NODE_CONNECTED"}}`+"\n"+`{"flow":`))
	badOutput := filepath.Join(root, "truncated")
	pilotFailure(t, "after truncated final Hubble record at line 2", append(slices.Clone(run), "--output", badOutput)...)
	if _, err := os.Stat(badOutput); !os.IsNotExist(err) {
		t.Fatalf("truncated capture generated a bundle: %v", err)
	}
}

func TestReviewPilotHubbleVerdictIntervals(t *testing.T) {
	after, profile, args := pilotInputs(t)
	const afterFields = `"after": {"flows": "observed.jsonl", "flow_capture": "observed.capture.json",`
	pilotWrite(t, profile, bytes.Replace(pilotRead(t, profile), []byte(`"after": {`), []byte(afterFields), 1))
	before := filepath.Join(filepath.Dir(after), "기준 입력")
	beforeCapture := filepath.Join(before, "capture.json")
	afterCapture := filepath.Join(after, "observed.capture.json")
	pilotWrite(t, beforeCapture, []byte(`{"cluster_id":"inventory/a","source_namespace":"demo","since":"2026-11-24T00:00:00Z","until":"2026-11-24T00:05:00Z","allowlist":[{"source_pod":["demo/"]}]}`))
	afterRequest := `{"cluster_id":"inventory/b","source_namespace":"demo","since":"2026-11-25T09:00:00+09:00","until":"2026-11-25T00:00:20Z","allowlist":[{"dns_query":["private-interval-filter.example"]}]}`
	pilotWrite(t, afterCapture, []byte(afterRequest))
	pilotWrite(t, filepath.Join(after, "docs", "examples", "network-migration", "after.yaml"),
		pilotRead(t, filepath.Join(pilotExample, "before.yaml")))
	gate := filepath.Join(filepath.Dir(profile), "ci-gate.json")
	content := string(pilotRead(t, gate))
	pilotWrite(t, gate, []byte(strings.Replace(content, "\"target_policy_block\", \"partial_backend_block\", \"target_evidence_missing\", \"cannot_compare\"",
		"\"target_observed_drop\"", 1)))

	const flow = "\"source\":{\"namespace\":\"demo\",\"pod_name\":\"demo-app\"},\"destination\":{\"namespace\":\"demo\",\"pod_name\":\"api-0\"},\"l4\":{\"TCP\":{\"destination_port\":8080}},"
	lines := []string{
		"{\"flow\":{" + flow + "\"time\":\"2026-11-25T09:00:00.005+09:00\",\"verdict\":\"FORWARDED\"}}",
		"{\"flow\":{" + flow + "\"time\":\"2026-11-25T00:00:00Z\",\"verdict\":\"FORWARDED\"}}",
		"{\"flow\":{" + flow + "\"verdict\":\"FORWARDED\"}}",
		"{\"flow\":{" + flow + "\"time\":\"2026-11-25T00:00:07Z\",\"verdict\":\"DROPPED\"}}",
		"{\"flow\":{" + flow + "\"is_reply\":true,\"time\":\"2026-11-25T00:00:10Z\",\"verdict\":\"DROPPED\"}}",
	}
	pilotWrite(t, filepath.Join(after, "observed.jsonl"), []byte(strings.Join(lines, "\n")))
	out := filepath.Join(t.TempDir(), "review")
	pilotCommand(t, 1, append(append([]string{"run"}, args...), "--before-ref", strings.Repeat("a", 40),
		"--after-ref", strings.Repeat("b", 40), "--output", out)...)
	pilotCommand(t, 0, "verify", "--bundle", out)
	raw := pilotRead(t, filepath.Join(out, "candidate.json"))
	var report network.Comparison
	if err := json.Unmarshal(raw, &report); err != nil {
		t.Fatal(err)
	}
	wantDifferences := []network.CaptureScopeDifference{network.CaptureClusterChanged, network.CaptureAllowlistChanged}
	if report.CaptureWindows != network.CaptureWindowsDisjoint || report.After.FlowCapture == nil ||
		report.After.FlowCapture.Since != "2026-11-25T00:00:00Z" ||
		!slices.Equal(report.CaptureScopeDifferences, wantDifferences) || report.After.FlowScopeMismatch() {
		t.Fatalf("candidate report did not retain the requested capture windows: %+v", report)
	}
	var baseline network.Comparison
	if err := json.Unmarshal(pilotRead(t, filepath.Join(out, "baseline.json")), &baseline); err != nil ||
		baseline.CaptureWindows != network.CaptureWindowsSame || len(baseline.CaptureScopeDifferences) != 0 {
		t.Fatalf("baseline did not compare its own capture range: %q (%v)", baseline.CaptureWindows, err)
	}
	if report.Gate == nil || len(report.Gate.Decisions) != 1 || report.Gate.Decisions[0].Condition != "target_observed_drop" {
		t.Fatalf("expected one stored drop gate decision: %+v", report.Gate)
	}
	index := report.Gate.Decisions[0].Row - 1
	if index < 0 || index >= len(report.Rows) {
		t.Fatalf("gate references invalid row %d", index+1)
	}
	row := report.Rows[index]
	if row.After == nil || row.After.Policy.Result != network.PolicyAllowed || row.AfterObservation != "observed_mixed" ||
		row.AfterObservedVerdicts == nil || row.AfterObservedVerdicts.Forwarded == nil || row.AfterObservedVerdicts.Dropped == nil {
		t.Fatalf("policy and observations were not stored separately: %+v", row)
	}
	if want := (network.ObservedInterval{Records: 3, TimestampedRecords: 2,
		FirstObserved: "2026-11-25T00:00:00Z", LastObserved: "2026-11-25T00:00:00.005Z"}); *row.AfterObservedVerdicts.Forwarded != want {
		t.Fatalf("unexpected forwarding interval: %+v", row.AfterObservedVerdicts.Forwarded)
	}
	if want := (network.ObservedInterval{Records: 1, TimestampedRecords: 1, FirstObserved: "2026-11-25T00:00:07Z",
		LastObserved: "2026-11-25T00:00:07Z"}); *row.AfterObservedVerdicts.Dropped != want {
		t.Fatalf("unexpected drop interval: %+v", row.AfterObservedVerdicts.Dropped)
	}
	if report.After.FlowRecords == nil || report.After.FlowRecords.MissingTimestamp != 1 ||
		report.After.FlowRecords.ReplyRecordsIgnored != 1 ||
		bytes.Contains(raw, []byte("demo/api-0")) || bytes.Contains(raw, []byte("internal-api")) ||
		bytes.Contains(raw, []byte("private-interval-filter.example")) {
		t.Fatalf("capture counts or redaction failed: %+v", report.After.FlowRecords)
	}
	for _, lang := range []string{"ko", "en"} {
		html := pilotRead(t, filepath.Join(out, "review."+lang+".html"))
		for _, want := range []string{"TO-BE stored Hubble FORWARDED", "TO-BE stored Hubble DROPPED",
			"2026-11-25T00:00:00.005Z", "2026-11-25T00:00:07Z", "2/3 timestamped", "service_selector_and_target_port",
			tr(lang, "The requested Hubble capture windows do not overlap.", "요청한 Hubble 수집 기간이 서로 겹치지 않습니다."),
			tr(lang, "The Hubble captures declare different clusters.", "기준과 후보 Hubble 수집에 기록된 클러스터가 다릅니다."),
			tr(lang, "The Hubble capture allowlist changed.", "기준과 후보 Hubble 수집의 허용 필터가 다릅니다.")} {
			if !bytes.Contains(html, []byte(want)) {
				t.Fatalf("%s report omitted %q", lang, want)
			}
		}
	}
	summary := pilotRead(t, filepath.Join(out, "summary.md"))
	if !bytes.Contains(summary, []byte("| Flow records without timestamps | 0 | 1 |")) ||
		!bytes.Contains(summary, []byte("The requested Hubble capture windows do not overlap.")) ||
		!bytes.Contains(summary, []byte(network.CaptureAllowlistChanged.Description())) {
		t.Fatal("summary did not distinguish missing timestamps and non-overlapping windows")
	}

	demo := filepath.Join("docs", "examples", "network-migration")
	directArgs := []string{"compare", "network",
		"--before-source", filepath.Join(before, demo, "before.yaml"),
		"--after-source", filepath.Join(after, demo, "after.yaml"),
		"--before-flows", filepath.Join(before, demo, "before.jsonl"), "--after-flows", filepath.Join(after, "observed.jsonl"),
		"--before-flow-capture", beforeCapture, "--after-flow-capture", afterCapture,
		"--before-namespace", "demo", "--after-namespace", "demo",
		"--before-policy-inventory", "--after-policy-inventory", "--gate", gate, "--redact-addresses"}
	var direct, errors bytes.Buffer
	if code := Run(directArgs, &direct, &errors); code != 1 {
		t.Fatalf("direct comparison gate exit %d: %s", code, errors.String())
	}
	var directReport network.Comparison
	if err := json.Unmarshal(direct.Bytes(), &directReport); err != nil || directReport.CaptureWindows != report.CaptureWindows ||
		!slices.Equal(directReport.CaptureScopeDifferences, report.CaptureScopeDifferences) ||
		!reflect.DeepEqual(directReport.Gate, report.Gate) {
		t.Fatalf("direct comparison differs from the saved review: %v (%v)", directReport.Gate, err)
	}

	pilotWrite(t, afterCapture, []byte(strings.Replace(afterRequest, `"source_namespace":"demo"`, `"source_namespace":"other"`, 1)))
	excluded := filepath.Join(t.TempDir(), "excluded")
	pilotCommand(t, 0, append(append([]string{"run"}, args...), "--before-ref", strings.Repeat("a", 40),
		"--after-ref", strings.Repeat("b", 40), "--output", excluded)...)
	var scoped network.Comparison
	if err := json.Unmarshal(pilotRead(t, filepath.Join(excluded, "candidate.json")), &scoped); err != nil ||
		scoped.Gate == nil || scoped.Gate.Blocking != 0 || !scoped.After.FlowScopeMismatch() ||
		scoped.After.FlowRecords == nil || scoped.After.FlowRecords.FlowGroups != scoped.AfterUnassignedFlows ||
		scoped.AfterUnassignedFlows != 2 || scoped.After.FirstObserved == "" ||
		!slices.Contains(scoped.After.CoverageIssues, network.FlowCaptureReviewNamespaceMismatch) ||
		!slices.Contains(scoped.CaptureScopeDifferences, network.CaptureSourceNamespaceChanged) {
		t.Fatalf("mismatched namespace was used or lost from the report: %+v (%v)", scoped, err)
	}
	if row := scoped.Rows[index]; !row.Required || row.After == nil || row.After.Policy.Result != network.PolicyAllowed ||
		row.AfterObservation != "flow_source_scope_mismatch" || row.AfterObservedVerdicts != nil {
		t.Fatalf("the required path kept observation evidence from another scope: %+v", row)
	}
	if summary := pilotRead(t, filepath.Join(excluded, "summary.md")); !bytes.Contains(summary, []byte("Capture excluded from path evidence due to scope mismatch")) {
		t.Fatalf("summary omitted capture exclusion: %s", summary)
	}
	direct.Reset()
	errors.Reset()
	if code := Run(directArgs, &direct, &errors); code != 0 {
		t.Fatalf("direct comparison used observations from the other scope: %d %s", code, errors.String())
	}
	var scopedDirect network.Comparison
	if err := json.Unmarshal(direct.Bytes(), &scopedDirect); err != nil || scopedDirect.AfterUnassignedFlows != scoped.AfterUnassignedFlows ||
		!slices.Equal(scopedDirect.CaptureScopeDifferences, scoped.CaptureScopeDifferences) || !reflect.DeepEqual(scopedDirect.Gate, scoped.Gate) {
		t.Fatalf("direct and bundled scope exclusion differ: %s (%v)", direct.Bytes(), err)
	}
}

func TestReviewPilotHubbleRepeatedUUIDs(t *testing.T) {
	after, profile, args := pilotInputs(t)
	const afterFields = `"after": {"flows": "events.jsonl",`
	pilotWrite(t, profile, bytes.Replace(pilotRead(t, profile), []byte(`"after": {`), []byte(afterFields), 1))
	pilotWrite(t, filepath.Join(after, "docs", "examples", "network-migration", "after.yaml"),
		pilotRead(t, filepath.Join(pilotExample, "before.yaml")))
	gate := filepath.Join(filepath.Dir(profile), "ci-gate.json")
	var policy network.GatePolicy
	if err := json.Unmarshal(pilotRead(t, gate), &policy); err != nil {
		t.Fatal(err)
	}
	policy.FailOn = []string{"target_observed_drop"}
	data, err := json.Marshal(policy)
	if err != nil {
		t.Fatal(err)
	}
	pilotWrite(t, gate, data)

	const forwardID = "e1dca3ab-76d1-4c74-87c2-05502d3e64cc"
	const dropID = "be4d972e-6671-4ce1-a248-56d5b1e022ae"
	const endpoints = `"source":{"namespace":"demo","pod_name":"demo-app"},"destination":{"namespace":"demo","pod_name":"api-0"},"l4":{"TCP":{"destination_port":8080}}`
	makeFlow := func(id, stamp, verdict string, reply bool) string {
		return fmt.Sprintf(`{"flow":{%s,"uuid":"%s","time":"%s","verdict":"%s","is_reply":%t}}`,
			endpoints, id, stamp, verdict, reply)
	}
	forward := makeFlow(forwardID, "2026-11-25T00:00:00Z", "FORWARDED", false)
	drop := makeFlow(dropID, "2026-11-25T00:00:05Z", "DROPPED", false)
	reply := makeFlow(dropID, "2026-11-25T00:00:06Z", "DROPPED", true)
	root := t.TempDir()
	var originalGate *network.GateReport
	var firstRecapture network.Comparison
	var firstRecaptureHash string
	for _, test := range []struct {
		name            string
		records         []string
		retained, extra int
	}{
		{"initial", []string{forward, drop, reply}, 2, 0},
		{"recaptured", []string{drop, forward, strings.ReplaceAll(forward, forwardID, strings.ToUpper(forwardID)), reply, drop}, 4, 2},
		{"reordered", []string{strings.ReplaceAll(forward, forwardID, strings.ToUpper(forwardID)), drop, reply, forward, drop}, 4, 2},
	} {
		pilotWrite(t, filepath.Join(after, "events.jsonl"), []byte(strings.Join(test.records, "\n")))
		output := filepath.Join(root, test.name)
		command := append(append([]string{"run"}, args...), "--before-ref", strings.Repeat("a", 40),
			"--after-ref", strings.Repeat("b", 40), "--output", output)
		pilotCommand(t, 1, command...)
		pilotCommand(t, 0, "verify", "--bundle", output)
		raw := pilotRead(t, filepath.Join(output, "candidate.json"))
		var report network.Comparison
		if err := json.Unmarshal(raw, &report); err != nil || report.Gate == nil || len(report.Gate.Decisions) != 1 ||
			report.Gate.Decisions[0].Condition != "target_observed_drop" {
			t.Fatalf("incorrect %s gate: %+v (%v)", test.name, report.Gate, err)
		}
		counts := report.After.FlowRecords
		if counts == nil || counts.RecordsWithUUID != test.retained || counts.RepeatedUUIDRecords != test.extra ||
			counts.FlowRecords != test.retained || counts.FlowGroups != 2 || counts.ReplyRecordsIgnored != 1 {
			t.Fatalf("incorrect %s capture counts: %+v", test.name, counts)
		}
		row := report.Rows[report.Gate.Decisions[0].Row-1]
		if row.After == nil || row.After.Policy.Result != network.PolicyAllowed || row.AfterObservedVerdicts == nil ||
			row.AfterObservedVerdicts.Forwarded == nil || row.AfterObservedVerdicts.Dropped == nil {
			t.Fatalf("incorrect %s path state: %+v", test.name, row)
		}
		perVerdict := test.retained / 2
		if row.AfterObservedVerdicts.Forwarded.Records != perVerdict || row.AfterObservedVerdicts.Dropped.Records != perVerdict ||
			row.AfterObservedVerdicts.Dropped.LastObserved != "2026-11-25T00:00:05Z" {
			t.Fatalf("incorrect %s per-path record counts: %+v", test.name, row.AfterObservedVerdicts)
		}
		summary := pilotRead(t, filepath.Join(output, "summary.md"))
		if !bytes.Contains(summary, fmt.Appendf(nil, "| Flow records with a repeated UUID | 0 | %d |", test.extra)) {
			t.Fatalf("summary did not distinguish repeated records: %s", summary)
		}
		for _, lang := range []string{"ko", "en"} {
			html := pilotRead(t, filepath.Join(output, "review."+lang+".html"))
			if !bytes.Contains(html, fmt.Appendf(nil, "%d flow records with a UUID · %d with a repeated UUID", test.retained, test.extra)) {
				t.Fatalf("%s HTML omitted repeated UUID counts", lang)
			}
			for _, id := range []string{forwardID, dropID} {
				if bytes.Contains(bytes.ToLower(raw), []byte(id)) || bytes.Contains(bytes.ToLower(html), []byte(id)) ||
					bytes.Contains(bytes.ToLower(summary), []byte(id)) {
					t.Fatalf("an event UUID appeared in a shared %s report", lang)
				}
			}
		}

		var metadata reviewbundle.Metadata
		if err := json.Unmarshal(pilotRead(t, filepath.Join(output, "review.json")), &metadata); err != nil {
			t.Fatal(err)
		}
		index := slices.IndexFunc(metadata.Inputs, func(input reviewbundle.InputDigest) bool { return input.Role == "after.flows" })
		if index < 0 {
			t.Fatal("missing saved flow input digest")
		}
		switch test.name {
		case "initial":
			originalGate = report.Gate
		case "recaptured":
			if !reflect.DeepEqual(report.Gate, originalGate) {
				t.Fatalf("repeated records changed the gate result: %+v", report.Gate)
			}
			firstRecapture, firstRecaptureHash = report, metadata.Inputs[index].SHA256
		case "reordered":
			if !reflect.DeepEqual(report, firstRecapture) || metadata.Inputs[index].SHA256 == firstRecaptureHash {
				t.Fatal("reordering changed observation evidence or lost the distinction between input files")
			}
		}
	}
}

func TestReviewPilotHubbleExporterEvents(t *testing.T) {
	after, profile, inputs := pilotInputs(t)
	const afterFields = `"after": {"flows": "events.jsonl",`
	pilotWrite(t, profile, bytes.Replace(pilotRead(t, profile), []byte(`"after": {`), []byte(afterFields), 1))
	const path = `"source":{"namespace":"demo","pod_name":"demo-app"},"destination":{"namespace":"demo","pod_name":"api-0"},"l4":{"TCP":{"destination_port":8080}}`
	data := strings.Join([]string{
		`{"agentEvent":{"type":"POLICY_UPDATED","policyUpdate":{"labels":["private-agent-label"]}}}`,
		`{"flow":{` + path + `,"verdict":"DROPPED","time":"2026-11-25T00:00:00Z"}}`,
		`{"debug_event":{"type":"DBG_GENERIC","message":"private-debug-message"}}`,
		`{"flow":{` + path + `,"verdict":"FORWARDED","is_reply":true}}`,
		`{"lost_events":{"num_events_lost":"3"}}`,
	}, "\n")
	flows := filepath.Join(after, "events.jsonl")
	pilotWrite(t, flows, []byte(data))
	root := t.TempDir()
	bundle := filepath.Join(root, "saved")
	args := append([]string{"run"}, inputs...)
	args = append(args, "--before-ref", strings.Repeat("a", 40), "--after-ref", strings.Repeat("b", 40))
	pilotCommand(t, 1, append(slices.Clone(args), "--output", bundle)...)
	pilotCommand(t, 0, "verify", "--bundle", bundle)
	var saved network.Comparison
	if err := json.Unmarshal(pilotRead(t, filepath.Join(bundle, "candidate.json")), &saved); err != nil {
		t.Fatal(err)
	}
	counts := saved.After.FlowRecords
	if counts == nil || counts.Records != 5 || counts.FlowRecords != 1 || counts.FlowGroups != 1 ||
		counts.ReplyRecordsIgnored != 1 || counts.ExporterEventsIgnored != 2 || counts.CoverageEvents != 1 ||
		saved.Gate.Blocking != 1 || saved.Gate.Decisions[0].Condition != "target_policy_block" ||
		saved.After.FlowCoverage == nil || saved.After.FlowCoverage.ReportedLostEvents != 3 {
		t.Fatalf("exporter metadata contaminated the review: %+v / %+v", saved.After, saved.Gate)
	}
	if summary := pilotRead(t, filepath.Join(bundle, "summary.md")); !bytes.Contains(summary, []byte("| Exporter events ignored | 0 | 2 |")) {
		t.Fatalf("run summary did not count the exporter events: %s", summary)
	}
	for _, lang := range []string{"en", "ko"} {
		if html := pilotRead(t, filepath.Join(bundle, "review."+lang+".html")); !bytes.Contains(html, []byte("2 exporter events ignored")) {
			t.Fatalf("%s HTML omitted the exporter event count", lang)
		}
	}
	for _, name := range []string{"baseline.json", "candidate.json", "review.json", "summary.md", "review.en.html", "review.ko.html"} {
		if content := pilotRead(t, filepath.Join(bundle, name)); bytes.Contains(content, []byte("private-agent-label")) ||
			bytes.Contains(content, []byte("private-debug-message")) {
			t.Fatalf("%s disclosed original exporter metadata", name)
		}
	}

	directArgs := []string{"compare", "network", "--before-source", filepath.Join(pilotExample, "before.yaml"),
		"--after-source", filepath.Join(after, "docs", "examples", "network-migration", "after.yaml"),
		"--before-flows", filepath.Join(pilotExample, "before.jsonl"), "--after-flows", flows,
		"--before-namespace", "demo", "--after-namespace", "demo", "--before-policy-inventory", "--after-policy-inventory",
		"--gate", filepath.Join(filepath.Dir(profile), "ci-gate.json")}
	var directJSON, stderr bytes.Buffer
	if code := Run(directArgs, &directJSON, &stderr); code != 1 {
		t.Fatalf("direct comparison returned %d: %s", code, &stderr)
	}
	var direct network.Comparison
	if err := json.Unmarshal(directJSON.Bytes(), &direct); err != nil || !reflect.DeepEqual(direct.Gate, saved.Gate) ||
		!reflect.DeepEqual(direct.After.FlowRecords, counts) {
		t.Fatalf("direct mixed export review differs from the saved review: %s (%v)", &directJSON, err)
	}

	var scanJSON bytes.Buffer
	scanArgs := []string{"scan", "network", "--namespace", "demo", "--flows", flows, "--format", "json",
		filepath.Join(after, "docs", "examples", "network-migration", "after.yaml")}
	if code := Run(scanArgs, &scanJSON, &stderr); code != 0 {
		t.Fatalf("network scan returned %d: %s", code, &stderr)
	}
	var scan network.Network
	if err := json.Unmarshal(scanJSON.Bytes(), &scan); err != nil || scan.ExporterEventsIgnored != 2 || len(scan.Flows) != 2 {
		t.Fatalf("network scan exporter or flow counts differ: %s (%v)", &scanJSON, err)
	}

	pilotWrite(t, flows, []byte(data+"\n"+`{"flow":`))
	invalid := filepath.Join(root, "truncated")
	pilotFailure(t, "truncated final Hubble record at line 6 (1 flow records processed, 1 reply records ignored, 2 exporter events ignored)",
		append(slices.Clone(args), "--output", invalid)...)
	if _, err := os.Stat(invalid); !os.IsNotExist(err) {
		t.Fatalf("truncated capture published a bundle: %v", err)
	}
}

func TestReviewPilotHubbleExampleMatchesDirectComparison(t *testing.T) {
	fixture := pilotExample
	root := filepath.Join("..", "..")
	out := filepath.Join(t.TempDir(), "review")
	pilotCommand(t, 1, "run", "--profile", filepath.Join(fixture, "review-profile-hubble.json"),
		"--before-root", root, "--after-root", root,
		"--before-ref", strings.Repeat("a", 40), "--after-ref", strings.Repeat("b", 40), "--output", out)
	pilotCommand(t, 0, "verify", "--bundle", out)
	args := []string{"compare", "network", "--before-source", filepath.Join(fixture, "before.yaml"),
		"--after-source", filepath.Join(fixture, "after.yaml"), "--before-flows", filepath.Join(fixture, "before.jsonl"),
		"--before-flow-capture", filepath.Join(fixture, "before.capture.json"), "--before-namespace", "demo",
		"--after-namespace", "demo", "--before-policy-inventory", "--after-policy-inventory",
		"--gate", filepath.Join(fixture, "ci-gate.json"), "--redact-addresses"}
	var stdout, stderr bytes.Buffer
	if code := Run(args, &stdout, &stderr); code != 1 {
		t.Fatalf("direct comparison returned %d: %s", code, stderr.String())
	}
	var direct, saved network.Comparison
	if err := json.Unmarshal(stdout.Bytes(), &direct); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(pilotRead(t, filepath.Join(out, "candidate.json")), &saved); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(direct.Gate, saved.Gate) || !reflect.DeepEqual(direct.Before.FlowRecords, saved.Before.FlowRecords) ||
		saved.Before.FlowCapture == nil || saved.Before.FlowCapture.SourceNamespace != "demo" {
		t.Fatalf("saved comparison differs from direct comparison: %v vs %v", saved.Gate, direct.Gate)
	}
}

func TestReviewPilotExternalRender(t *testing.T) {
	after, profile, inputs := pilotInputs(t)
	const toolConfig = `"rendered_with": {"tool":"kustomize","version":"v5.4.2","arguments_file":"render-args.txt"},`
	config := string(pilotRead(t, profile))
	config = strings.Replace(config, `"after": {`, `"after": {`+toolConfig, 1)
	pilotWrite(t, profile, []byte(config))
	pilotCommand(t, 2, append([]string{"validate"}, inputs...)...)
	config = strings.Replace(config, `"schema_version": "v1"`, `"schema_version": "v2"`, 1)
	pilotWrite(t, profile, []byte(config))
	invocation := []byte("build overlays/demo --set example=local-only-value\n")
	pilotWrite(t, filepath.Join(after, "render-args.txt"), invocation)
	run := func(code int) (reviewbundle.Metadata, string) {
		t.Helper()
		bundle := filepath.Join(t.TempDir(), "external")
		args := append([]string{"run"}, inputs...)
		args = append(args, "--before-ref", strings.Repeat("a", 40), "--after-ref", strings.Repeat("b", 40), "--output", bundle)
		raw := pilotCommand(t, code, args...)
		var meta reviewbundle.Metadata
		if err := json.Unmarshal(raw, &meta); err != nil || len(meta.ExternalRenders) != 1 || meta.SchemaVersion != "v2" {
			t.Fatalf("unexpected external renderer evidence: %s (%v)", raw, err)
		}
		pilotCommand(t, 0, "verify", "--bundle", bundle)
		for _, file := range []string{"review.json", "candidate.json", "summary.md", "review.en.html", "review.ko.html"} {
			output := pilotRead(t, filepath.Join(bundle, file))
			if bytes.Contains(output, []byte("local-only-value")) || bytes.Contains(output, []byte("render-args.txt")) {
				t.Fatalf("disclosed original renderer input in %s", file)
			}
		}
		return meta, bundle
	}

	blocked, _ := run(1)
	first := blocked.ExternalRenders[0]
	if first.Environment != "after" || first.Tool != "kustomize" || first.Version != "v5.4.2" ||
		first.ArgumentsSHA256 != fmt.Sprintf("%x", sha256.Sum256(invocation)) || len(first.OutputSetSHA256) != 64 {
		t.Fatalf("unexpected rendered source: %+v", first)
	}
	pilotWrite(t, filepath.Join(after, "docs/examples/network-migration/after.yaml"), pilotRead(t, filepath.Join(pilotExample, "before.yaml")))
	passed, bundle := run(0)
	second := passed.ExternalRenders[0]
	if second.ArgumentsSHA256 != first.ArgumentsSHA256 || second.OutputSetSHA256 == first.OutputSetSHA256 {
		t.Fatalf("renderer inputs did not identify output change: %+v to %+v", first, second)
	}
	passed.ExternalRenders[0].OutputSetSHA256 = first.OutputSetSHA256
	raw, err := json.Marshal(passed)
	if err != nil {
		t.Fatal(err)
	}
	pilotWrite(t, filepath.Join(bundle, "review.json"), raw)
	pilotFailure(t, "external renderer evidence does not match review inputs", "verify", "--bundle", bundle)
}

func TestReviewPilotHelmInput(t *testing.T) {
	after, profile, inputs := pilotInputs(t)
	chart := filepath.Join(after, "파일럿 차트")
	const metadata = "apiVersion: v2\nname: network-pilot\nversion: 0.1.0\n"
	pilotWrite(t, filepath.Join(chart, "Chart.yaml"), []byte(metadata))
	pilotWrite(t, filepath.Join(chart, ".helmignore"), []byte("templates/ignore.yaml\n"))
	pilotWrite(t, filepath.Join(chart, "templates", "ignore.yaml"), []byte("deliberately invalid: ["))
	original := pilotRead(t, filepath.Join(after, "docs", "examples", "network-migration", "after.yaml"))
	docs := bytes.Split(bytes.ReplaceAll(original, []byte("\r\n"), []byte("\n")), []byte("\n---\n"))
	for i, doc := range docs {
		if bytes.Contains(doc, []byte("kind: NetworkPolicy")) {
			doc = []byte("{{ if .Values.isolateAPI }}\n" + string(doc) + "\n{{ end }}\n")
		}
		pilotWrite(t, filepath.Join(chart, "templates", fmt.Sprintf("object-%d.yaml", i)), doc)
	}
	config := string(pilotRead(t, profile))
	config = strings.Replace(config, `"schema_version": "v1"`, `"schema_version": "v2"`, 1)
	config = strings.Replace(config, `"manifest": "docs/examples/network-migration/after.yaml"`,
		`"helm": {"chart":"파일럿 차트","values":"review-values.yaml","release":"review","target_version":"1.32.0"}`, 1)
	pilotWrite(t, profile, []byte(config))

	run := func(values []byte, code int) (reviewbundle.Metadata, string) {
		t.Helper()
		pilotWrite(t, filepath.Join(after, "review-values.yaml"), values)
		out := filepath.Join(t.TempDir(), "rendered")
		raw := pilotCommand(t, code, append(append([]string{"run"}, inputs...),
			"--before-ref", strings.Repeat("a", 40), "--after-ref", strings.Repeat("b", 40), "--output", out)...)
		var m reviewbundle.Metadata
		if err := json.Unmarshal(raw, &m); err != nil || m.SchemaVersion != "v2" || len(m.Helm) != 1 {
			t.Fatalf("unexpected Helm review: %s (%v)", raw, err)
		}
		want := fmt.Sprintf("%x", sha256.Sum256(values))
		if !slices.Contains(m.Inputs, reviewbundle.InputDigest{Role: "after.helm.values", SHA256: want}) {
			t.Fatalf("missing values hash: %+v", m.Inputs)
		}
		pilotCommand(t, 0, "verify", "--bundle", out)
		return m, out
	}
	blocked, out := run([]byte("isolateAPI: true\nmarker: private-values\n"), 1)
	helm := blocked.Helm[0]
	if helm.Environment != "after" || helm.Chart != "network-pilot" || helm.ChartVersion != "0.1.0" ||
		helm.Release != "review" || helm.Target != "1.32.0" || len(helm.RenderedSHA256) != 64 {
		t.Fatalf("unexpected Helm evidence: %+v", helm)
	}
	report := pilotRead(t, filepath.Join(out, "candidate.json"))
	if !bytes.Contains(report, []byte(`"input_kind": "helm"`)) ||
		!bytes.Contains(report, []byte("helm:network-pilot/templates/")) ||
		bytes.Contains(report, []byte("private-values")) || bytes.Contains(report, []byte(after)) {
		t.Fatalf("missing template attribution or disclosed source data: %s", report)
	}
	var comparison network.Comparison
	if err := json.Unmarshal(report, &comparison); err != nil {
		t.Fatal(err)
	}
	block := comparison.Gate.Decisions[0]
	declaration := comparison.Rows[block.Row-1].After.Evidence[0]
	locator := fmt.Sprintf("`%s:%d`", declaration.File, declaration.Line)
	summary := pilotRead(t, filepath.Join(out, "summary.md"))
	if !bytes.Contains(summary, []byte(locator)) || bytes.Contains(summary, []byte(after)) {
		t.Fatalf("summary did not use rendered declaration location %s: %s", locator, summary)
	}
	pilotWrite(t, filepath.Join(chart, "templates", "ignore.yaml"), []byte("still ignored: ["))
	passed, _ := run([]byte("isolateAPI: false\n"), 0)
	chartSHA := ""
	for _, input := range blocked.Inputs {
		if input.Role == "after.helm.chart" {
			chartSHA = input.SHA256
		}
	}
	if len(chartSHA) != 64 || !slices.Contains(passed.Inputs, reviewbundle.InputDigest{Role: "after.helm.chart", SHA256: chartSHA}) ||
		helm.RenderedSHA256 == passed.Helm[0].RenderedSHA256 {
		t.Fatalf("incorrect chart or rendered digests: %+v and %+v", blocked, passed)
	}

	pilotWrite(t, filepath.Join(chart, "Chart.yaml"), []byte(metadata+"dependencies:\n- name: fixture-child\n  alias: child-alias\n  version: ~0.1.0\n  repository: https://example.invalid/charts\n"))
	validate := append([]string{"validate"}, inputs...)
	pilotFailure(t, `missing vendored dependency "fixture-child"`, validate...)
	child := filepath.Join(chart, "charts", "한글 의존성")
	pilotWrite(t, filepath.Join(child, "Chart.yaml"), []byte("apiVersion: v2\nname: fixture-child\nversion: 0.2.0\n"))
	pilotFailure(t, `no vendored copy of dependency "fixture-child" matching "~0.1.0"`, validate...)
	pilotWrite(t, filepath.Join(child, "Chart.yaml"), []byte("apiVersion: v2\nname: fixture-child\nversion: 0.1.0\n"))
	pilotWrite(t, filepath.Join(child, "templates", "probe.yaml"), []byte("apiVersion: v1\nkind: Pod\nmetadata: {name: child-probe, namespace: demo}\nspec:\n  containers:\n    - name: app\n      image: example.invalid/probe:1\n      env:\n        - {name: CACHE_ADDR, value: 'internal-cache:6379'}\n"))
	pilotCommand(t, 0, validate...)
	_, withChild := run([]byte("isolateAPI: false\n"), 0)
	source := []byte("helm:network-pilot/charts/한글 의존성/templates/probe.yaml")
	for _, file := range []string{"candidate.json", "review.ko.html", "review.en.html"} {
		if !bytes.Contains(pilotRead(t, filepath.Join(withChild, file)), source) {
			t.Fatalf("%s did not retain the vendored template location", file)
		}
	}
	pilotWrite(t, profile, []byte(strings.Replace(config, "파일럿 차트", "../outside", 1)))
	pilotCommand(t, 2, append([]string{"validate"}, inputs...)...)
}

func TestReviewPilotOperatorStatus(t *testing.T) {
	input := filepath.Join(t.TempDir(), "status.json")
	initial := string(pilotRead(t, filepath.Join(pilotExample, "operator-status.json")))
	commit := strings.Repeat("a", 40)
	withBuild := strings.Replace(initial, `"gateBlocking": 1,`,
		`"toolVersion":"v0.0.0-pilot","toolCommit":"`+commit+`","gateBlocking": 1,`, 1)
	pilotWrite(t, input, []byte(withBuild))
	out := pilotCommand(t, 0, "operator", "--input", input)
	var builtStatus reviewbundle.OperatorStatus
	if err := json.Unmarshal(out, &builtStatus); err != nil || builtStatus.ToolVersion != "v0.0.0-pilot" ||
		builtStatus.ToolCommit != commit || builtStatus.State != "ready" || builtStatus.GateBlocking == nil || *builtStatus.GateBlocking != 1 {
		t.Fatalf("saved Operator status lost build provenance: %s (%v)", out, err)
	}
	for _, tc := range []struct {
		name, body, state string
		blocking          int
	}{
		{"completed and blocked", initial, "ready", 1},
		{"completed and passed", strings.Replace(initial, `"gateBlocking": 1,`, "", 1), "ready", 0},
		{"completed without gate", strings.Replace(strings.Replace(initial, `"gateResourceVersion": "34",`, "", 1), `"gateBlocking": 1,`, "", 1), "ready", -1},
		{"stale generation", strings.Replace(initial, `"generation": 1`, `"generation": 2`, 1), "stale", -1},
		{"missing evidence", strings.ReplaceAll(strings.ReplaceAll(initial, "ReviewComplete", "EvidenceMissing"), `"True"`, `"False"`), "missing_evidence", -1},
		{"failed review", strings.ReplaceAll(strings.ReplaceAll(initial, "ReviewComplete", "ReviewFailed"), `"True"`, `"False"`), "failed", -1},
		{"other resource", strings.Replace(initial, "NetworkReview", "Secret", 1), "", -1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pilotWrite(t, input, []byte(tc.body))
			if tc.state == "" {
				pilotCommand(t, 2, "operator", "--input", input)
				return
			}
			var status reviewbundle.OperatorStatus
			out := pilotCommand(t, 0, "operator", "--input", input)
			if err := json.Unmarshal(out, &status); err != nil || status.State != tc.state ||
				status.Namespace != "demo" || status.Name != "demo-app" || status.ToolVersion != "" || status.ToolCommit != "" ||
				(status.GateBlocking != nil) != (tc.blocking >= 0) ||
				status.GateBlocking != nil && *status.GateBlocking != tc.blocking || bytes.Contains(out, []byte("Analysis completed")) {
				t.Fatalf("unexpected Operator summary: %s", out)
			}
		})
	}
}

func TestReviewPilotOperatorEvidence(t *testing.T) {
	initial := pilotRead(t, filepath.Join(pilotExample, "operator-status.json"))
	var saved map[string]any
	if err := json.Unmarshal(initial, &saved); err != nil {
		t.Fatal(err)
	}
	saved["spec"] = map[string]any{"currentConfigMap": "operator-private-source"}
	status := saved["status"].(map[string]any)
	metadata := saved["metadata"].(map[string]any)
	ready := status["conditions"].([]any)[0].(map[string]any)
	input := filepath.Join(t.TempDir(), "status.json")
	read := func() reviewbundle.OperatorStatus {
		t.Helper()
		raw, err := json.Marshal(saved)
		if err != nil {
			t.Fatal(err)
		}
		pilotWrite(t, input, raw)
		out := pilotCommand(t, 0, "operator", "--input", input)
		var summary reviewbundle.OperatorStatus
		if err := json.Unmarshal(out, &summary); err != nil || bytes.Contains(out, []byte("operator-private-source")) {
			t.Fatalf("invalid or overbroad Operator summary: %s (%v)", out, err)
		}
		return summary
	}

	first := read()
	success := time.Date(2026, 11, 24, 0, 0, 0, 0, time.UTC)
	if first.State != "ready" || first.LastAttempt == nil || !first.LastAttempt.Equal(success) ||
		first.LastSuccess == nil || !first.LastSuccess.Equal(success) ||
		first.CurrentResourceVersion != "12" || first.TargetResourceVersion != "23" || first.GateResourceVersion != "34" {
		t.Fatalf("lost saved review evidence: %+v", first)
	}

	attempt := success.Add(time.Minute)
	status["lastAttempt"] = attempt
	delete(status, "currentResourceVersion")
	delete(status, "targetResourceVersion")
	delete(status, "gateResourceVersion")
	delete(status, "gateBlocking")
	ready["status"], ready["reason"] = "False", "EvidenceMissing"
	missing := read()
	if missing.State != "missing_evidence" || missing.LastAttempt == nil || !missing.LastAttempt.Equal(attempt) ||
		missing.LastSuccess == nil || !missing.LastSuccess.Equal(success) ||
		missing.CurrentResourceVersion != "" || missing.TargetResourceVersion != "" || missing.GateResourceVersion != "" ||
		missing.GateBlocking != nil || missing.ObservedGeneration != first.ObservedGeneration {
		t.Fatalf("missing inputs lost the previous success or exposed a gate result: %+v", missing)
	}

	recoveredAt := attempt.Add(time.Minute)
	status["lastAttempt"], status["lastSuccess"] = recoveredAt, recoveredAt
	status["currentResourceVersion"], status["targetResourceVersion"], status["gateResourceVersion"] = "12", "51", "34"
	ready["status"], ready["reason"] = "True", "ReviewComplete"
	recovered := read()
	if recovered.State != "ready" || recovered.LastAttempt == nil || !recovered.LastAttempt.Equal(recoveredAt) ||
		recovered.LastSuccess == nil || !recovered.LastSuccess.Equal(recoveredAt) || recovered.TargetResourceVersion != "51" ||
		recovered.ObservedGeneration != first.ObservedGeneration || recovered.GateBlocking == nil || *recovered.GateBlocking != 0 {
		t.Fatalf("same-generation recovery lost the new attempt or input version: %+v", recovered)
	}

	metadata["generation"] = 2
	stale := read()
	if stale.State != "stale" || stale.ObservedGeneration != 1 || stale.Generation != 2 || stale.TargetResourceVersion != "51" ||
		stale.LastAttempt == nil || !stale.LastAttempt.Equal(recoveredAt) || stale.GateBlocking != nil {
		t.Fatalf("stale summary lost its observed generation or exposed a current gate: %+v", stale)
	}

	metadata["generation"] = 1
	for _, name := range []string{"lastAttempt", "lastSuccess", "currentResourceVersion", "targetResourceVersion"} {
		delete(status, name)
	}
	legacy := read()
	if legacy.State != "ready" || legacy.LastAttempt != nil || legacy.LastSuccess != nil ||
		legacy.CurrentResourceVersion != "" || legacy.TargetResourceVersion != "" || legacy.GateBlocking == nil {
		t.Fatalf("legacy NetworkReview changed behavior: %+v", legacy)
	}

	saved["status"] = map[string]any{}
	pending := read()
	if pending.State != "pending" || pending.ObservedGeneration != 0 || pending.LastAttempt != nil || pending.LastSuccess != nil ||
		pending.TargetResourceVersion != "" || pending.GateBlocking != nil {
		t.Fatalf("pending review acquired evidence prematurely: %+v", pending)
	}
}

func TestReviewPilotOperatorBundle(t *testing.T) {
	dir := t.TempDir()
	bundle := filepath.Join(dir, "bundle")
	archive := filepath.Join(dir, "bundle.zip")
	input := filepath.Join(dir, "operator.json")
	repo := filepath.Join("..", "..")
	beforeRef, afterRef := strings.Repeat("1", 40), strings.Repeat("2", 40)
	run := func(profile, root, output string) reviewbundle.Metadata {
		t.Helper()
		out := pilotCommand(t, 1, "run", "--profile", profile, "--before-root", root, "--after-root", root,
			"--before-ref", beforeRef, "--after-ref", afterRef, "--output", output)
		var meta reviewbundle.Metadata
		if err := json.Unmarshal(out, &meta); err != nil {
			t.Fatal(err)
		}
		return meta
	}
	profile := filepath.Join(pilotExample, "review-profile.json")
	meta := run(profile, repo, bundle)
	pilotCommand(t, 0, "pack", "--bundle", bundle, "--output", archive)
	digests := make(map[string]string, len(meta.Inputs))
	for _, item := range meta.Inputs {
		digests[item.Role] = item.SHA256
	}
	evidence := network.ReviewInputEvidence{
		Before: network.EnvironmentEvidence{ManifestSHA256: digests["before.manifest"],
			FlowsSHA256: digests["before.flows"], PolicyInventoryComplete: true},
		After:      network.EnvironmentEvidence{ManifestSHA256: digests["after.manifest"], PolicyInventoryComplete: true},
		GateSHA256: digests["gate"],
	}
	saved := pilotRead(t, filepath.Join(pilotExample, "operator-status.json"))
	var object map[string]any
	if err := json.Unmarshal(saved, &object); err != nil {
		t.Fatal(err)
	}
	spec := map[string]any{"targetConfigMap": "private-cm-name"}
	object["spec"] = spec
	status := object["status"].(map[string]any)
	record := func(e *network.ReviewInputEvidence) {
		t.Helper()
		if e == nil {
			delete(status, "inputEvidence")
		} else {
			status["inputEvidence"] = e
		}
		raw, err := json.Marshal(object)
		if err != nil {
			t.Fatal(err)
		}
		pilotWrite(t, input, raw)
	}
	link := func(path string, want reviewbundle.Metadata) reviewbundle.OperatorBundleLink {
		t.Helper()
		out := pilotCommand(t, 0, "operator", "--input", input, "--review", path)
		var got reviewbundle.OperatorStatus
		if err := json.Unmarshal(out, &got); err != nil || got.Bundle == nil || bytes.Contains(out, []byte("private-cm-name")) {
			t.Fatalf("invalid Operator bundle link: %s (%v)", out, err)
		}
		r := got.Bundle.Review
		if r.ID != want.ID || r.BeforeRef != beforeRef || r.AfterRef != afterRef || !r.EvaluatedAt.Equal(want.EvaluatedAt) ||
			r.Candidate.Blocking != want.Candidate.Blocking {
			t.Fatalf("incorrect verified review reference: %+v", r)
		}
		return *got.Bundle
	}
	record(&evidence)
	for _, path := range []string{bundle, archive} {
		got := link(path, meta)
		if got.InputStatus != "matched" || got.BlockingCountMatches == nil || !*got.BlockingCountMatches || len(got.DifferingInputs) != 0 {
			t.Fatalf("expected matching inputs and counts: %+v", got)
		}
	}
	delete(status, "gateBlocking")
	record(&evidence)
	if got := link(archive, meta); got.InputStatus != "matched" || got.BlockingCountMatches == nil || *got.BlockingCountMatches {
		t.Fatalf("equal input should retain differences in the gate outcome: %+v", got)
	}
	replaced := evidence
	replaced.After.ManifestSHA256 = strings.Repeat("f", 64)
	replaced.Before.PolicyInventoryComplete = false
	replaced.Before.FlowsSHA256 = fmt.Sprintf("%x", sha256.Sum256(nil))
	record(&replaced)
	got := link(archive, meta)
	if got.InputStatus != "different" || got.BlockingCountMatches != nil ||
		!slices.Equal(got.DifferingInputs, []string{"before.flows", "after.manifest", "before.policy_inventory_complete"}) {
		t.Fatalf("expected changed or missing inputs to be identified: %+v", got)
	}
	replaced.Before.ManifestSHA256 = "invalid-private-value"
	record(&replaced)
	pilotCommand(t, 2, "operator", "--input", input, "--review", archive)

	record(nil)
	if got := link(archive, meta); got.InputStatus != "operator_evidence_unavailable" || got.BlockingCountMatches != nil {
		t.Fatalf("legacy status should carry only the verified bundle reference: %+v", got)
	}
	object["metadata"].(map[string]any)["generation"] = 2
	record(&evidence)
	if got := link(archive, meta); got.InputStatus != "operator_evidence_unavailable" || got.BlockingCountMatches != nil {
		t.Fatalf("prior generation was used as current evidence: %+v", got)
	}
	badArchive := filepath.Join(dir, "damaged.zip")
	pilotWrite(t, badArchive, []byte("not a review"))
	pilotCommand(t, 2, "operator", "--input", input, "--review", badArchive)

	object["metadata"].(map[string]any)["generation"] = 1
	record(&evidence)
	layout := filepath.Join(dir, "files")
	for _, file := range []string{"ci-gate.json", "before.yaml", "before.jsonl", "after.yaml"} {
		pilotWrite(t, filepath.Join(layout, file), pilotRead(t, filepath.Join(pilotExample, file)))
	}
	pilotWrite(t, filepath.Join(layout, "other.yaml"), []byte("apiVersion: v1\nkind: ConfigMap\nmetadata: {name: extra}\n"))
	v2 := filepath.Join(layout, "profile.json")
	writeProfile := func(after string) {
		t.Helper()
		pilotWrite(t, v2, []byte(`{"schema_version":"v2","namespace":"demo","project":"demo-app","gate":"ci-gate.json",
"before":{"manifests":["before.yaml"],"flows":"before.jsonl","policy_inventory_complete":true},
"after":{"manifests":`+after+`,"policy_inventory_complete":true}}`))
	}
	writeProfile(`["after.yaml"]`)
	indexed := filepath.Join(dir, "indexed")
	if got := link(indexed, run(v2, layout, indexed)); got.InputStatus != "matched" {
		t.Fatalf("a single indexed file should be comparable: %+v", got)
	}
	writeProfile(`["after.yaml","other.yaml"]`)
	multiple := filepath.Join(dir, "multiple")
	if got := link(multiple, run(v2, layout, multiple)); got.InputStatus != "unsupported_bundle_inputs" {
		t.Fatalf("multiple input files cannot be equated with one ConfigMap: %+v", got)
	}
}

func pilotInputs(t *testing.T) (after, profile string, args []string) {
	t.Helper()
	root := t.TempDir()
	before := filepath.Join(root, "기준 입력")
	after = filepath.Join(root, "후보 입력")
	profile = filepath.Join(root, "리뷰 프로필", "profile.json")
	const fixtures = "docs/examples/network-migration"
	for _, file := range []string{"before.yaml", "before.jsonl"} {
		pilotWrite(t, filepath.Join(before, fixtures, file), pilotRead(t, filepath.Join(pilotExample, file)))
	}
	body := pilotRead(t, filepath.Join(pilotExample, "after.yaml"))
	pilotWrite(t, filepath.Join(after, fixtures, "after.yaml"), append(body, []byte("\n# raw-input-secret\n")...))
	pilotWrite(t, filepath.Join(before, "capture.json"), []byte(`{"number":10,"allowlist":[{"dns_query":["private-filter.example"]}]}`))
	config := string(pilotRead(t, filepath.Join(pilotExample, "review-profile.json")))
	config = strings.Replace(config, `"flows":`, `"flow_capture": "capture.json", "flows":`, 1)
	pilotWrite(t, profile, []byte(config))
	pilotWrite(t, filepath.Join(filepath.Dir(profile), "ci-gate.json"), pilotRead(t, filepath.Join(pilotExample, "ci-gate.json")))
	return after, profile, []string{"--profile", profile, "--before-root", before, "--after-root", after}
}

func pilotCommand(t *testing.T, want int, args ...string) []byte {
	t.Helper()
	var out, stderr bytes.Buffer
	code := Run(append([]string{"review"}, args...), &out, &stderr)
	if code != want || strings.Contains(stderr.String(), "private-input") {
		t.Fatalf("review %s returned %d, want %d: %s\n%s", args[0], code, want, stderr.String(), out.String())
	}
	return out.Bytes()
}

func pilotFailure(t *testing.T, want string, args ...string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	if got := Run(append([]string{"review"}, args...), &stdout, &stderr); got != 2 || !strings.Contains(stderr.String(), want) {
		t.Fatalf("wanted review %s error %q, got %d: %s", args[0], want, got, stderr.String())
	}
}

func pilotRead(t testing.TB, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func pilotWrite(t testing.TB, name string, data []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(name), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(name, data, 0600); err != nil {
		t.Fatal(err)
	}
}
