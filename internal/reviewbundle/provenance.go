package reviewbundle

import (
	"cmp"
	"encoding/json"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/uknowpro/kubewiser/internal/manifest"
	"github.com/uknowpro/kubewiser/internal/network"
)

const extendedBundleVersion = "v2"

var analysisRulesetPattern = regexp.MustCompile(`^network-review/v[1-9][0-9]*$`)

var githubRepository = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9-]{0,37}[A-Za-z0-9])?/[A-Za-z0-9_.-]{1,100}$`)

// GitHubRun identifies the CI execution that supplied the two checkout refs.
type GitHubRun struct {
	Repository  string `json:"repository"`
	PullRequest uint64 `json:"pull_request"`
	RunID       uint64 `json:"run_id"`
	RunAttempt  uint64 `json:"run_attempt"`
	CheckRunID  uint64 `json:"check_run_id,omitempty"`
}

func (g GitHubRun) valid() bool {
	return validGitHubRepository(g.Repository) && g.PullRequest > 0 && g.RunID > 0 && g.RunAttempt > 0
}

func validGitHubRepository(repository string) bool {
	_, name, _ := strings.Cut(repository, "/")
	return githubRepository.MatchString(repository) && name != "." && name != ".."
}

func (r Result) writeProvenanceSummary(out io.Writer) {
	fmt.Fprint(out, "\n### Review provenance\n\n")
	if r.GitHub == nil {
		fmt.Fprint(out, "Checkout refs: provided by the local caller.\n\n")
	} else {
		fmt.Fprint(out, "Checkout refs: recorded for the linked GitHub Actions attempt. Compare them with the checkout log for that attempt.\n\n")
		if r.GitHub.CheckRunID != 0 {
			fmt.Fprintf(out, "GitHub check run ID: `%d`\n\n", r.GitHub.CheckRunID)
		}
	}
	fmt.Fprintf(out, "Kubewiser version: `%s` · Build commit: `%s`\n\n", r.ToolVersion, r.ToolCommit)
	fmt.Fprintf(out, "Network review ruleset: `%s`\n\n", network.ReviewRuleset)
	fmt.Fprintf(out, "Gate evaluation time (UTC): `%s`\n\n", r.EvaluatedAt.UTC().Format(time.RFC3339Nano))
	fmt.Fprint(out, "| Input role | SHA-256 |\n| --- | --- |\n")
	for _, input := range r.Inputs {
		if input.Role == "profile" || input.Role == "gate" {
			fmt.Fprintf(out, "| `%s` | `%s` |\n", input.Role, input.SHA256)
		}
	}
	if r.InputSetSHA256 != "" {
		fmt.Fprintf(out, "\nInput set SHA-256: `%s`\n", r.InputSetSHA256)
	}
}

func inputSetDigest(inputs []InputDigest) string {
	sorted := slices.Clone(inputs)
	slices.SortFunc(sorted, func(a, b InputDigest) int {
		if a.Role == b.Role {
			return cmp.Compare(a.SHA256, b.SHA256)
		}
		return cmp.Compare(a.Role, b.Role)
	})
	raw, _ := json.Marshal(sorted)
	return digest(raw)
}

func manifestSetDigest(inputs []manifest.Input) string {
	entries := make([]InputDigest, 0, len(inputs))
	for _, input := range inputs {
		entries = append(entries, InputDigest{Role: input.File, SHA256: input.SHA256})
	}
	return inputSetDigest(entries)
}
