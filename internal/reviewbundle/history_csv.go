package reviewbundle

import (
	"encoding/csv"
	"io"
	"strconv"
	"strings"
	"unicode"
)

func (h History) WriteCSV(out io.Writer) error {
	w := csv.NewWriter(out)
	header := []string{"id", "project", "evaluated_at", "repository", "pull_request", "run_id", "run_attempt",
		"before_ref", "after_ref", "baseline", "candidate", "status", "directory", "report"}
	includeHeadStatus := h.CurrentHead != ""
	if includeHeadStatus {
		header = append(header, "current_head", "head_status")
	}
	includeRevisionStatus := h.CurrentBase != ""
	if includeRevisionStatus {
		header = append(header, "current_base", "revision_status")
	}
	if err := w.Write(header); err != nil {
		return err
	}
	for _, entry := range h.Entries {
		var repo, pr, run, attempt string
		if g := entry.GitHub; g != nil {
			repo, pr = g.Repository, strconv.FormatUint(g.PullRequest, 10)
			run, attempt = strconv.FormatUint(g.RunID, 10), strconv.FormatUint(g.RunAttempt, 10)
		}
		row := []string{entry.ID, entry.Project, entry.Time, repo, pr, run, attempt,
			entry.BeforeRef, entry.AfterRef, entry.Baseline, entry.Candidate, entry.Status, csvCell(entry.Directory), entry.Report}
		if includeHeadStatus {
			row = append(row, h.CurrentHead, entry.HeadStatus)
		}
		if includeRevisionStatus {
			row = append(row, h.CurrentBase, entry.RevisionStatus)
		}
		if err := w.Write(row); err != nil {
			return err
		}
	}
	w.Flush()
	return w.Error()
}

func csvCell(value string) string {
	trimmed := strings.TrimLeftFunc(value, unicode.IsSpace)
	if trimmed != "" && strings.ContainsRune("=+-@", rune(trimmed[0])) {
		return "'" + value
	}
	return value
}
