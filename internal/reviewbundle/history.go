package reviewbundle

import (
	"context"
	"errors"
	"fmt"
	"html/template"
	"io"
	"net/url"
	"os"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"
)

type HistoryEntry struct {
	Directory string     `json:"directory"`
	Report    string     `json:"report"`
	ID        string     `json:"id"`
	Project   string     `json:"project"`
	Time      string     `json:"evaluated_at"`
	Baseline  string     `json:"baseline"`
	Candidate string     `json:"candidate"`
	Status    string     `json:"status"`
	GitHub    *GitHubRun `json:"github,omitempty"`
	BeforeRef string     `json:"before_ref"`
	AfterRef  string     `json:"after_ref"`
}

type HistoryFilter struct {
	Project, Status, Repository, Commit, Head string
	PullRequest                               uint64
	Since                                     time.Time
	Limit, Offset                             int
}

type History struct {
	SchemaVersion string         `json:"schema_version"`
	Entries       []HistoryEntry `json:"entries"`
	Invalid       []string       `json:"invalid"`
	Incomplete    []string       `json:"incomplete,omitempty"`
	Unsupported   []string       `json:"unsupported,omitempty"`
}

func List(dirname string, filter HistoryFilter) (History, error) {
	return ListContext(context.Background(), dirname, filter)
}

func ListContext(ctx context.Context, dirname string, filter HistoryFilter) (History, error) {
	history := History{SchemaVersion: SchemaVersion, Entries: []HistoryEntry{}, Invalid: []string{}}
	const maxEntries = 2000
	if filter.Limit < 1 || filter.Limit > 100 || filter.Project != "" && !labelPattern.MatchString(filter.Project) ||
		filter.Status != "" && filter.Status != "passed" && filter.Status != "failed" {
		return history, fmt.Errorf("history accepts a valid project, status passed|failed and limit 1–100")
	}
	if filter.Offset < 0 || filter.Offset > maxEntries {
		return history, fmt.Errorf("history offset must be between 0 and %d", maxEntries)
	}
	if filter.Repository != "" && !validGitHubRepository(filter.Repository) ||
		filter.Commit != "" && !refPattern.MatchString(filter.Commit) || filter.Head != "" && !refPattern.MatchString(filter.Head) {
		return history, fmt.Errorf("history accepts a GitHub owner/repository and a full lower-case Git commit ID")
	}
	if err := CheckContext(ctx); err != nil {
		return history, err
	}
	root, err := os.OpenRoot(dirname)
	if err != nil {
		return history, err
	}
	defer root.Close()
	dir, err := root.Open(".")
	if err != nil {
		return history, err
	}
	entries, err := dir.ReadDir(maxEntries + 1)
	_ = dir.Close()
	if err != nil && !errors.Is(err, io.EOF) || len(entries) > maxEntries {
		return history, fmt.Errorf("history root must be readable and contain at most %d entries", maxEntries)
	}
	inspected := make([]historyItem, len(entries))
	// Two readers overlap filesystem latency without multiplying the memory cost of large reports.
	workers := min(2, runtime.GOMAXPROCS(0))
	scan := func(worker int) {
		for i := worker; i < len(entries); i += workers {
			if CheckContext(ctx) != nil {
				return
			}
			if entries[i].IsDir() {
				inspected[i] = inspectHistoryBundle(root, entries[i].Name(), filter)
			}
		}
	}
	var scans sync.WaitGroup
	for worker := 1; worker < workers && worker < len(entries); worker++ {
		scans.Go(func() { scan(worker) })
	}
	scan(0)
	scans.Wait()
	if err := CheckContext(ctx); err != nil {
		return history, err
	}
	var reviews []historyItem
	for i, result := range inspected {
		switch result.state {
		case historyVerified:
			reviews = append(reviews, result)
		case historyInvalid:
			history.Invalid = append(history.Invalid, entries[i].Name())
		case historyIncomplete:
			history.Incomplete = append(history.Incomplete, entries[i].Name())
		case historyUnsupported:
			history.Unsupported = append(history.Unsupported, entries[i].Name())
		}
	}
	slices.SortFunc(reviews, func(a, b historyItem) int {
		if byTime := b.evaluated.Compare(a.evaluated); byTime != 0 {
			return byTime
		}
		if byID := strings.Compare(a.ID, b.ID); byID != 0 {
			return byID
		}
		return strings.Compare(a.Directory, b.Directory)
	})
	start := min(filter.Offset, len(reviews))
	for _, review := range reviews[start:min(start+filter.Limit, len(reviews))] {
		history.Entries = append(history.Entries, review.HistoryEntry)
	}
	slices.Sort(history.Invalid)
	slices.Sort(history.Incomplete)
	slices.Sort(history.Unsupported)
	return history, nil
}

type historyState uint8

const (
	historyVerified historyState = iota + 1
	historyInvalid
	historyIncomplete
	historyUnsupported
)

type historyItem struct {
	HistoryEntry
	evaluated time.Time
	state     historyState
}

func inspectHistoryBundle(root *os.Root, name string, filter HistoryFilter) historyItem {
	bundle, err := root.OpenRoot(name)
	if err != nil {
		return historyItem{state: historyInvalid}
	}
	defer bundle.Close()
	m, err := verify(bundle)
	switch {
	case errors.Is(err, errMissingReviewMetadata):
		if hasReviewFiles(bundle) {
			return historyItem{state: historyIncomplete}
		}
		return historyItem{}
	case errors.Is(err, errUnsupportedBundle):
		return historyItem{state: historyUnsupported}
	case err != nil || !relativePath(name):
		return historyItem{state: historyInvalid}
	}
	result := "passed"
	if m.ExitCode == 1 {
		result = "failed"
	}
	if !filter.matches(m.Metadata, result) {
		return historyItem{}
	}
	link := url.URL{Path: "./" + name + "/review.ko.html"}
	return historyItem{
		HistoryEntry: HistoryEntry{
			Directory: name, Report: link.String(), ID: m.ID, Project: m.Project,
			Time: m.EvaluatedAt.Format(time.RFC3339Nano), Baseline: m.Baseline.Status,
			Candidate: m.Candidate.Status, Status: result, GitHub: m.GitHub, BeforeRef: m.BeforeRef, AfterRef: m.AfterRef,
		},
		evaluated: m.EvaluatedAt,
		state:     historyVerified,
	}
}

func hasReviewFiles(root *os.Root) bool {
	if _, err := root.Lstat(pendingMetadataFile); err == nil {
		return true
	}
	for _, name := range reportNames {
		if _, err := root.Lstat(name); err == nil {
			return true
		}
	}
	return false
}

func (f HistoryFilter) matches(m Metadata, status string) bool {
	if f.Project != "" && m.Project != f.Project || f.Status != "" && status != f.Status ||
		f.Commit != "" && m.BeforeRef != f.Commit && m.AfterRef != f.Commit ||
		f.Head != "" && m.AfterRef != f.Head || m.EvaluatedAt.Before(f.Since) {
		return false
	}
	if f.Repository == "" && f.PullRequest == 0 {
		return true
	}
	return m.GitHub != nil && (f.Repository == "" || strings.EqualFold(m.GitHub.Repository, f.Repository)) &&
		(f.PullRequest == 0 || m.GitHub.PullRequest == f.PullRequest)
}

var historyHTML = template.Must(template.New("history").Parse(`<!doctype html>
<html lang="ko"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<meta http-equiv="Content-Security-Policy" content="default-src 'none'; style-src 'unsafe-inline'; base-uri 'none'; form-action 'none'">
<title>Kubewiser 검토 이력</title>
<style>:root{color-scheme:light dark;font-family:system-ui,sans-serif}body{max-width:64rem;padding:1.5rem;margin:auto}section{overflow:auto}table{border-collapse:collapse;width:100%}th,td{padding:.7rem;text-align:left;border-bottom:1px solid #8888;white-space:nowrap}</style>
</head><body><main><h1>Kubewiser 검토 이력</h1>
{{if .Entries}}<section><table><thead><tr><th scope="col">UTC 시각</th><th scope="col">프로젝트</th><th scope="col">후보 커밋</th><th scope="col">기준</th><th scope="col">후보</th><th scope="col">보고서</th></tr></thead>
<tbody>{{range .Entries}}<tr><td><time datetime="{{.Time}}">{{.Time}}</time></td><td>{{.Project}}{{with .GitHub}}<br>{{.Repository}} #{{.PullRequest}}<br>실행 {{.RunID}} · 시도 {{.RunAttempt}}{{end}}</td><td><code title="{{.AfterRef}}">{{slice .AfterRef 0 12}}</code></td><td>{{.Baseline}}</td><td>{{.Candidate}}</td><td><a href="{{.Report}}">{{.ID}}</a></td></tr>{{end}}</tbody></table></section>
{{else}}<p>조건에 맞는 검토 결과가 없습니다.</p>{{end}}
{{if .Invalid}}<h2>검증에 실패한 번들</h2><ul>{{range .Invalid}}<li>{{.}}</li>{{end}}</ul>{{end}}
{{if .Incomplete}}<h2>완성 표시가 없는 번들</h2><ul>{{range .Incomplete}}<li>{{.}}</li>{{end}}</ul>{{end}}
{{if .Unsupported}}<h2>지원하지 않는 번들 버전</h2><ul>{{range .Unsupported}}<li>{{.}}</li>{{end}}</ul>{{end}}
</main></body></html>
`))

func (h History) WriteHTML(w io.Writer) error {
	return historyHTML.Execute(w, h)
}
