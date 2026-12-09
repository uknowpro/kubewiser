package cli

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"time"

	"github.com/uknowpro/kubewiser/internal/reviewbundle"
)

const (
	reviewInvalidInputExit   = 3
	reviewBundleCreationExit = 4
	reviewTimeoutExit        = 124
	reviewCanceledExit       = 130
)

const reviewHelp = `Offline PR review
  review validate --profile FILE --before-root DIR --after-root DIR [--timeout DURATION]
  review run --profile FILE --before-root DIR --after-root DIR --before-ref SHA --after-ref SHA --output NEW_DIR [--timeout DURATION] [--ci-exit-codes]
  review preview-gate --profile FILE --before-root DIR --after-root DIR --proposed-gate FILE [--review DIR_OR_ZIP [--expect FILE]] [--timeout DURATION]
  review verify --bundle DIR | --archive ZIP [--expect FILE]
  review pack --bundle DIR --output NEW_ZIP
  review unpack --archive ZIP --output NEW_DIR [--expect FILE]
  review diff --before DIR_OR_ZIP --after DIR_OR_ZIP
  review observe --plan FILE [--results FILE]
  review list --root DIR [--project ID] [--status passed|failed] [--repository OWNER/REPO] [--pr NUMBER] [--commit SHA] [--head SHA] [--current-head SHA [--current-base SHA]] [--since RFC3339] [--limit 20] [--offset 0] [--format json|html|csv]
  review operator --input SAVED_NETWORKREVIEW_JSON [--review DIR_OR_ZIP]
Exit codes: 0 success, 1 blocked review saved, 2 input or execution error.
With --ci-exit-codes, review run also returns 3 for invalid or unreadable inputs, 4 for bundle creation failure, 124 for a deadline and 130 for cancellation.`

func runReviewBundle(ctx context.Context, args []string, out, errOut io.Writer) int {
	if len(args) == 0 || args[0] == "--help" || args[0] == "help" {
		fmt.Fprintln(out, reviewHelp)
		return 0
	}
	var ciExitCodes bool
	failWithCode := func(err error, code int) int {
		switch {
		case errors.Is(err, context.DeadlineExceeded):
			fmt.Fprintln(errOut, "review timed out")
			code = reviewTimeoutExit
		case errors.Is(err, context.Canceled):
			fmt.Fprintln(errOut, "review canceled")
			code = reviewCanceledExit
		default:
			fmt.Fprintln(errOut, err)
		}
		if ciExitCodes {
			return code
		}
		return 2
	}
	fail := func(err error) int { return failWithCode(err, 2) }
	subcommand := args[0]
	flags := flag.NewFlagSet("review "+subcommand, flag.ContinueOnError)
	flags.SetOutput(errOut)
	parse := func(required ...*string) error {
		if err := flags.Parse(args[1:]); err != nil {
			return err
		}
		if flags.NArg() != 0 {
			return fmt.Errorf("review accepts named arguments only")
		}
		for _, arg := range required {
			if *arg == "" {
				return fmt.Errorf("missing required argument; see kubewiser review --help")
			}
		}
		return nil
	}
	parseResult := func(err error) int {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return fail(err)
	}
	var expected string
	if subcommand == "verify" || subcommand == "unpack" || subcommand == "preview-gate" {
		flags.Func("expect", "trusted JSON with the expected ZIP hash and GitHub run", func(path string) error {
			if path == "" {
				return fmt.Errorf("a review expectation file is required")
			}
			expected = path
			return nil
		})
	}
	switch subcommand {
	case "validate", "run", "preview-gate":
		profile := flags.String("profile", "", "trusted review profile JSON")
		before := flags.String("before-root", "", "before checkout directory")
		after := flags.String("after-root", "", "after checkout directory")
		timeout := flags.Duration("timeout", 0, "cooperative review deadline such as 30s or 2m")
		required := []*string{profile, before, after}
		var output, beforeRef, afterRef *string
		var github reviewbundle.GitHubRun
		var proposed, referenceReview *string
		if subcommand == "run" {
			output = flags.String("output", "", "new bundle directory")
			beforeRef = flags.String("before-ref", "", "before commit SHA")
			afterRef = flags.String("after-ref", "", "after commit SHA")
			flags.BoolVar(&ciExitCodes, "ci-exit-codes", false, "distinguish input, bundle creation, deadline and cancellation failures")
			flags.StringVar(&github.Repository, "github-repository", "", "GitHub owner/repository for CI provenance")
			flags.Uint64Var(&github.PullRequest, "github-pr", 0, "GitHub pull request number")
			flags.Uint64Var(&github.RunID, "github-run-id", 0, "GitHub Actions run ID")
			flags.Uint64Var(&github.RunAttempt, "github-run-attempt", 0, "GitHub Actions run attempt")
			flags.Uint64Var(&github.CheckRunID, "github-check-run-id", 0, "GitHub Actions check run ID")
			required = append(required, output, beforeRef, afterRef)
		}
		if subcommand == "preview-gate" {
			proposed = flags.String("proposed-gate", "", "local proposed network gate")
			referenceReview = flags.String("review", "", "verified review directory or ZIP to reproduce")
			required = append(required, proposed)
		}
		if err := parse(required...); err != nil {
			return parseResult(err)
		}
		if *timeout < 0 {
			return fail(fmt.Errorf("review timeout cannot be negative"))
		}
		if *timeout > 0 {
			var cancel context.CancelFunc
			ctx, cancel = context.WithTimeout(ctx, *timeout)
			defer cancel()
		}
		if err := reviewbundle.CheckContext(ctx); err != nil {
			return fail(err)
		}
		prepared, err := reviewbundle.Prepare(ctx, *profile, *before, *after)
		if err != nil {
			return failWithCode(err, reviewInvalidInputExit)
		}
		if err := reviewbundle.CheckContext(ctx); err != nil {
			return fail(err)
		}
		if subcommand == "validate" {
			return emit(out, errOut, map[string]string{"schema_version": prepared.ProfileVersion(), "status": "valid"}, "json", 0)
		}
		if subcommand == "preview-gate" {
			result, err := prepared.PreviewGate(ctx, *proposed, reviewbundle.GatePreviewOptions{
				Now: time.Now(), Review: *referenceReview, Expectation: expected,
			})
			if err != nil {
				return fail(err)
			}
			if err := reviewbundle.CheckContext(ctx); err != nil {
				return fail(err)
			}
			return emit(out, errOut, result, "json", 0)
		}
		result, err := prepared.Compare(*beforeRef, *afterRef, github, time.Now())
		if err != nil {
			return fail(err)
		}
		if err := reviewbundle.CheckContext(ctx); err != nil {
			return fail(err)
		}
		var korean, english bytes.Buffer
		if err := writeBilingualComparisonHTML(&korean, &english, result.CandidateReport); err != nil {
			return fail(err)
		}
		if err := reviewbundle.CheckContext(ctx); err != nil {
			return fail(err)
		}
		metadata, err := result.SaveContext(ctx, *output, korean.Bytes(), english.Bytes())
		if err != nil {
			return failWithCode(err, reviewBundleCreationExit)
		}
		return emit(out, errOut, metadata, "json", metadata.ExitCode)
	case "verify":
		bundle := flags.String("bundle", "", "saved bundle directory")
		archive := flags.String("archive", "", "ZIP containing the files of one saved review bundle")
		if err := parse(); err != nil {
			return parseResult(err)
		}
		if (*bundle == "") == (*archive == "") {
			return fail(fmt.Errorf("review verify requires exactly one of --bundle or --archive"))
		}
		var metadata reviewbundle.Metadata
		var err error
		if expected != "" {
			if *archive == "" {
				return fail(fmt.Errorf("review verify --expect requires --archive"))
			}
			metadata, err = reviewbundle.VerifyExpectedArchive(ctx, *archive, expected)
		} else if *bundle != "" {
			metadata, err = reviewbundle.VerifyContext(ctx, *bundle)
		} else {
			metadata, err = reviewbundle.VerifyArchiveContext(ctx, *archive)
		}
		if err != nil {
			return fail(err)
		}
		return emit(out, errOut, metadata, "json", 0)
	case "pack", "unpack":
		output := flags.String("output", "", "new output path")
		if subcommand == "pack" {
			bundle := flags.String("bundle", "", "verified bundle directory")
			if err := parse(bundle, output); err != nil {
				return parseResult(err)
			}
			result, err := reviewbundle.Pack(ctx, *bundle, *output)
			if err != nil {
				return fail(err)
			}
			return emit(out, errOut, result, "json", 0)
		}
		archive := flags.String("archive", "", "verified bundle ZIP")
		if err := parse(archive, output); err != nil {
			return parseResult(err)
		}
		var metadata reviewbundle.Metadata
		var err error
		if expected != "" {
			metadata, err = reviewbundle.UnpackExpectedArchive(ctx, *archive, *output, expected)
		} else {
			metadata, err = reviewbundle.Unpack(ctx, *archive, *output)
		}
		if err != nil {
			return fail(err)
		}
		return emit(out, errOut, metadata, "json", 0)
	case "diff":
		before := flags.String("before", "", "earlier review bundle directory or ZIP")
		after := flags.String("after", "", "later review bundle directory or ZIP")
		if err := parse(before, after); err != nil {
			return parseResult(err)
		}
		result, err := reviewbundle.DiffBundlesContext(ctx, *before, *after)
		if err != nil {
			return fail(err)
		}
		return emit(out, errOut, result, "json", 0)
	case "observe":
		plan := flags.String("plan", "", "observation plan JSON with expected outcomes")
		results := flags.String("results", "", "observation results JSON with bundle paths and execution failures")
		if err := parse(plan); err != nil {
			return parseResult(err)
		}
		report, err := reviewbundle.Observe(ctx, *plan, *results)
		if err != nil {
			return fail(err)
		}
		return emit(out, errOut, report, "json", 0)
	case "list":
		root := flags.String("root", "", "directory containing saved bundles")
		var filter reviewbundle.HistoryFilter
		flags.StringVar(&filter.Project, "project", "", "project identifier filter")
		flags.StringVar(&filter.Status, "status", "", "overall passed or failed filter")
		flags.StringVar(&filter.Repository, "repository", "", "GitHub owner/repository filter")
		flags.Uint64Var(&filter.PullRequest, "pr", 0, "GitHub pull request number filter")
		flags.StringVar(&filter.Commit, "commit", "", "full base or head commit ID filter")
		flags.StringVar(&filter.Head, "head", "", "full candidate commit ID filter")
		flags.StringVar(&filter.CurrentHead, "current-head", "", "mark rows against this PR head (requires --repository and --pr)")
		flags.StringVar(&filter.CurrentBase, "current-base", "", "mark rows against both PR commits (requires --current-head)")
		flags.IntVar(&filter.Limit, "limit", 20, "maximum rows (1–100)")
		flags.IntVar(&filter.Offset, "offset", 0, "skip this many matched reviews in newest-first order")
		since := flags.String("since", "", "oldest evaluation time as RFC 3339")
		format := flags.String("format", "json", "output json, html or csv")
		if err := parse(root); err != nil {
			return parseResult(err)
		}
		if *format != "html" && *format != "json" && *format != "csv" {
			return fail(fmt.Errorf("review list requires --format json|html|csv"))
		}
		if *since != "" {
			parsed, err := time.Parse(time.RFC3339Nano, *since)
			if err != nil {
				return fail(fmt.Errorf("history requires --since as an RFC 3339 timestamp"))
			}
			filter.Since = parsed
		}
		history, err := reviewbundle.ListContext(ctx, *root, filter)
		if err != nil {
			return fail(err)
		}
		switch *format {
		case "csv":
			if err := history.WriteCSV(out); err != nil {
				return fail(err)
			}
			return 0
		case "html":
			if err := history.WriteHTML(out); err != nil {
				return fail(err)
			}
			return 0
		default:
			return emit(out, errOut, history, "json", 0)
		}
	case "operator":
		input := flags.String("input", "", "saved kubectl get NetworkReview -o json response")
		review := flags.String("review", "", "verified review bundle directory or ZIP to compare")
		if err := parse(input); err != nil {
			return parseResult(err)
		}
		status, err := reviewbundle.ReadOperatorStatus(*input)
		if err != nil {
			return fail(err)
		}
		if *review != "" {
			if err := status.LinkBundle(ctx, *review); err != nil {
				return fail(err)
			}
		}
		return emit(out, errOut, status, "json", 0)
	default:
		return fail(fmt.Errorf("unknown review subcommand; see kubewiser review --help"))
	}
}
