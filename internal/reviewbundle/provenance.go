package reviewbundle

import (
	"cmp"
	"encoding/json"
	"regexp"
	"slices"
	"strings"

	"github.com/uknowpro/kubewiser/internal/manifest"
)

const extendedBundleVersion = "v2"

var githubRepository = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9-]{0,37}[A-Za-z0-9])?/[A-Za-z0-9_.-]{1,100}$`)

// GitHubRun identifies the CI execution that supplied the two checkout refs.
type GitHubRun struct {
	Repository  string `json:"repository"`
	PullRequest uint64 `json:"pull_request"`
	RunID       uint64 `json:"run_id"`
	RunAttempt  uint64 `json:"run_attempt"`
}

func (g GitHubRun) valid() bool {
	return validGitHubRepository(g.Repository) && g.PullRequest > 0 && g.RunID > 0 && g.RunAttempt > 0
}

func validGitHubRepository(repository string) bool {
	_, name, _ := strings.Cut(repository, "/")
	return githubRepository.MatchString(repository) && name != "." && name != ".."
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
