package cli

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/uknowpro/kubewiser/internal/reviewbundle"
)

const pilotExample = "../../docs/examples/network-migration"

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
		"Request observations supplied | No flow input", "2026-11-24T00:00:00Z", "DNS, routing and end-to-end connectivity"} {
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
	pilotCommand(t, 2, append([]string{"run"}, append(runArgs, "--output", passedDir)...)...)
	pilotCommand(t, 0, "verify", "--bundle", passedDir)
	verifyPilotZIP(t, blockedDir)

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
	pilotCommand(t, 2, "verify", "--bundle", blockedDir)
	historyRaw = pilotCommand(t, 0, "list", "--root", output)
	if err := json.Unmarshal(historyRaw, &history); err != nil || len(history.Entries) != 1 ||
		history.Entries[0].ID != passed.ID || !slices.Equal(history.Invalid, []string{"차단 결과"}) {
		t.Fatalf("corrupt bundle in review history: %s", historyRaw)
	}
	if err := os.Remove(summaryFile); err != nil {
		t.Fatal(err)
	}
	pilotCommand(t, 2, "verify", "--bundle", blockedDir)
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
	pilotCommand(t, 2, "verify", "--bundle", passedDir)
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
					if tc.name == "modified summary" {
						data[0] ^= 1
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
			if err := z.Close(); err != nil {
				t.Fatal(err)
			}
			file := filepath.Join(parent, tc.name+".zip")
			pilotWrite(t, file, archive.Bytes())
			out := pilotCommand(t, tc.code, "verify", "--archive", file)
			if tc.code == 0 {
				want := pilotCommand(t, 0, "verify", "--bundle", bundle)
				if !bytes.Equal(out, want) {
					t.Fatalf("ZIP and folder verification differ: %s", out)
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
	pilotWrite(t, profile, []byte(valid))
	bad := filepath.Join(after, "docs", "examples", "network-migration", "after.yaml")
	t.Run("malformed candidate leaves no bundle", func(t *testing.T) {
		pilotWrite(t, bad, []byte("private-input: ["))
		output := filepath.Join(t.TempDir(), "output")
		args := append(inputArgs, "--before-ref", strings.Repeat("a", 40), "--after-ref", strings.Repeat("b", 40), "--output", output)
		pilotCommand(t, 2, append([]string{"run"}, args...)...)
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
	for _, tc := range []struct {
		flags []string
		ids   []string
	}{
		{[]string{"--repository", "Example/Kubewiser-Fixture", "--pr", "17", "--commit", head}, []string{second.ID, first.ID}},
		{[]string{"--repository", "example/kubewiser-fixture", "--pr", "1"}, nil},
		{[]string{"--commit", head}, []string{second.ID, first.ID, local.ID}},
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
	pilotCommand(t, 2, "list", "--root", root, "--repository", "example/..")
	pilotCommand(t, 2, "list", "--root", root, "--since", "yesterday")
	pilotCommand(t, 2, append(slices.Clone(runArgs), "--output", filepath.Join(root, "invalid"), "--github-pr", "17")...)

	bundle := filepath.Join(root, "attempt-2")
	file := filepath.Join(bundle, "review.json")
	raw := pilotRead(t, file)
	pilotWrite(t, file, bytes.Replace(raw, []byte(second.InputSetSHA256), []byte(strings.Repeat("0", 64)), 1))
	pilotCommand(t, 2, "verify", "--bundle", bundle)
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
	pilotWrite(t, filepath.Join(after, base, "z.yaml"), first)
	pilotCommand(t, 2, append([]string{"validate"}, inputs...)...)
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
	if !bytes.Equal(raw, pilotRead(t, gate)) {
		t.Fatal("gate preview modified the trusted policy")
	}
	pilotWrite(t, proposedFile, []byte(`{"invalid": true}`))
	pilotCommand(t, 2, args...)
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

	pilotWrite(t, filepath.Join(chart, "Chart.yaml"), []byte(metadata+"dependencies:\n- name: fixture-child\n  version: 0.1.0\n  repository: https://example.invalid/charts\n"))
	pilotCommand(t, 2, append([]string{"validate"}, inputs...)...)
	pilotWrite(t, filepath.Join(chart, "charts", "fixture-child", "Chart.yaml"), []byte("apiVersion: v2\nname: fixture-child\nversion: 0.1.0\n"))
	pilotCommand(t, 0, append([]string{"validate"}, inputs...)...)
	pilotWrite(t, profile, []byte(strings.Replace(config, "파일럿 차트", "../outside", 1)))
	pilotCommand(t, 2, append([]string{"validate"}, inputs...)...)
}

func TestReviewPilotOperatorStatus(t *testing.T) {
	input := filepath.Join(t.TempDir(), "status.json")
	initial := string(pilotRead(t, filepath.Join(pilotExample, "operator-status.json")))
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
				status.Namespace != "demo" || status.Name != "demo-app" ||
				(status.GateBlocking != nil) != (tc.blocking >= 0) ||
				status.GateBlocking != nil && *status.GateBlocking != tc.blocking || bytes.Contains(out, []byte("Analysis completed")) {
				t.Fatalf("unexpected Operator summary: %s", out)
			}
		})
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
