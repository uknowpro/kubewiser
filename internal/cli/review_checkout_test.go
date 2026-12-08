package cli

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/uknowpro/kubewiser/internal/reviewbundle"
)

func TestReviewPilotGitCheckoutPortability(t *testing.T) {
	git, err := exec.LookPath("git")
	if err != nil {
		t.Skip("Git is required to exercise real fixture checkouts")
	}
	scratch := t.TempDir()
	hooks := filepath.Join(scratch, "empty-hooks")
	if err := os.Mkdir(hooks, 0700); err != nil {
		t.Fatal(err)
	}
	gitRun := func(dir string, args ...string) string {
		t.Helper()
		config := []string{
			"-c", "core.longpaths=true", "-c", "core.autocrlf=false", "-c", "core.safecrlf=false",
			"-c", "core.hooksPath=" + filepath.ToSlash(hooks), "-c", "commit.gpgsign=false",
			"-c", "user.name=Kubewiser fixture", "-c", "user.email=fixture@example.invalid",
		}
		command := exec.CommandContext(t.Context(), git, append(config, args...)...)
		command.Dir = dir
		output, err := command.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, output)
		}
		return strings.TrimSpace(string(output))
	}

	author := filepath.Join(scratch, "작성 저장소")
	gitRun(scratch, "init", "-q", author)
	pilotWrite(t, filepath.Join(author, ".gitattributes"), []byte("*.yaml text eol=crlf\n*.json text eol=crlf\n*.jsonl text eol=crlf\n"))
	segments := []string{"한글 검토 입력"}
	for i := range 7 {
		segments = append(segments, fmt.Sprintf("checkout segment %02d 0123456789", i))
	}
	scope := filepath.ToSlash(filepath.Join(segments...))
	beforeFile, afterFile := scope+"/현재.yaml", scope+"/후보.yaml"
	flowFile, gateFile, profileFile := scope+"/관측 흐름.jsonl", "정책.json", "검토 프로필.json"
	if len([]rune(filepath.Join(author, filepath.FromSlash(beforeFile)))) <= 260 {
		t.Fatal("fixture does not exercise a long checkout path")
	}
	beforeYAML := pilotRead(t, filepath.Join(pilotExample, "before.yaml"))
	afterYAML := pilotRead(t, filepath.Join(pilotExample, "after.yaml"))
	flows := pilotRead(t, filepath.Join(pilotExample, "before.jsonl"))
	gate := pilotRead(t, filepath.Join(pilotExample, "ci-gate.json"))

	input := func(manifest string) map[string]any {
		return map[string]any{"manifest": manifest, "policy_inventory_complete": true}
	}
	before := input(beforeFile)
	before["flows"] = flowFile
	profile, err := json.MarshalIndent(map[string]any{
		"schema_version": "v1", "project": "demo-app", "namespace": "demo", "gate": gateFile,
		"before": before, "after": input(afterFile),
	}, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	profile = append(profile, '\n')
	for name, data := range map[string][]byte{beforeFile: beforeYAML, afterFile: beforeYAML, flowFile: flows, gateFile: gate, profileFile: profile} {
		pilotWrite(t, filepath.Join(author, filepath.FromSlash(name)), data)
	}
	save := func(message string) string {
		t.Helper()
		gitRun(author, "add", "--", ".")
		gitRun(author, "commit", "-qm", message)
		return gitRun(author, "rev-parse", "HEAD")
	}
	baseSHA := save("Passing baseline")
	pilotWrite(t, filepath.Join(author, filepath.FromSlash(afterFile)), afterYAML)
	pilotWrite(t, filepath.Join(author, gateFile), []byte("Candidate policy must not be read.\n"))
	headSHA := save("Blocked candidate")
	pilotWrite(t, filepath.Join(author, filepath.FromSlash(afterFile)), []byte("malformed: [\n"))
	errorSHA := save("Malformed candidate")

	base, candidate := filepath.Join(scratch, "기준 체크아웃"), filepath.Join(scratch, "후보 체크아웃")
	for _, checkout := range []struct{ dir, sha string }{{base, baseSHA}, {candidate, headSHA}} {
		gitRun(scratch, "clone", "-q", "--no-checkout", "--no-hardlinks", "--", author, checkout.dir)
		gitRun(checkout.dir, "checkout", "--detach", "-q", checkout.sha)
		if got := gitRun(checkout.dir, "rev-parse", "HEAD"); got != checkout.sha {
			t.Fatalf("got checkout revision %s, want %s", got, checkout.sha)
		}
	}

	checkedDigest := func(dir, name string, original []byte) string {
		t.Helper()
		raw := pilotRead(t, filepath.Join(dir, filepath.FromSlash(name)))
		want := bytes.ReplaceAll(bytes.ReplaceAll(original, []byte("\r\n"), []byte("\n")), []byte("\n"), []byte("\r\n"))
		if !bytes.Equal(raw, want) {
			t.Fatalf("unexpected Git-checked-out bytes at %s", name)
		}
		return fmt.Sprintf("%x", sha256.Sum256(want))
	}
	for _, scenario := range []struct {
		name, checkout, head, status string
		exit                         int
		manifest                     []byte
	}{{"passing", base, baseSHA, "passed", 0, beforeYAML}, {"blocked", candidate, headSHA, "failed", 1, afterYAML}} {
		store := filepath.Join(scratch, scenario.name)
		raw := pilotCommand(t, scenario.exit, "run", "--profile", filepath.Join(base, profileFile),
			"--before-root", base, "--after-root", scenario.checkout, "--before-ref", baseSHA, "--after-ref", scenario.head, "--output", store)
		var review reviewbundle.Metadata
		if err := json.Unmarshal(raw, &review); err != nil || review.BeforeRef != baseSHA || review.AfterRef != scenario.head ||
			review.ExitCode != scenario.exit || review.Baseline.Status != "passed" || review.Candidate.Status != scenario.status ||
			review.Candidate.Blocking != scenario.exit {
			t.Fatalf("incorrect review on Git checkout %s: %+v (%v)", scenario.name, review, err)
		}
		for _, want := range []reviewbundle.InputDigest{
			{Role: "profile", SHA256: checkedDigest(base, profileFile, profile)},
			{Role: "gate", SHA256: checkedDigest(base, gateFile, gate)},
			{Role: "before.manifest", SHA256: checkedDigest(base, beforeFile, beforeYAML)},
			{Role: "before.flows", SHA256: checkedDigest(base, flowFile, flows)},
			{Role: "after.manifest", SHA256: checkedDigest(scenario.checkout, afterFile, scenario.manifest)},
		} {
			if !slices.Contains(review.Inputs, want) {
				t.Fatalf("missing checkout-byte digest %s", want.Role)
			}
		}
		digests, err := json.Marshal(review.Inputs)
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("CHECKOUT %s code=%d inputs=%x", scenario.name, review.ExitCode, sha256.Sum256(digests))
		if verified := pilotCommand(t, 0, "verify", "--bundle", store); !bytes.Equal(raw, verified) {
			t.Fatalf("review metadata changed after verifying %s", scenario.name)
		}
	}
	gitRun(candidate, "checkout", "--detach", "-q", errorSHA)
	failed := filepath.Join(scratch, "다시 실행할 결과")
	pilotFailure(t, "after.manifest is empty, malformed or exceeds analysis limits", "run", "--profile", filepath.Join(base, profileFile),
		"--before-root", base, "--after-root", candidate, "--before-ref", baseSHA, "--after-ref", errorSHA, "--output", failed)
	if _, err := os.Stat(failed); !os.IsNotExist(err) {
		t.Fatalf("invalid checkout exposed output: %v", err)
	}
}
