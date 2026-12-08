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

const reviewHelp = `Offline PR review
  review validate --profile FILE --before-root DIR --after-root DIR
  review run --profile FILE --before-root DIR --after-root DIR --before-ref SHA --after-ref SHA --output NEW_DIR
  review verify --bundle DIR
  review list --root DIR [--project ID] [--status passed|failed] [--limit 20] [--format json|html]
  review operator --input SAVED_NETWORKREVIEW_JSON
Exit codes: 0 success, 1 blocked review saved, 2 input or execution error.`

func runReviewBundle(ctx context.Context, args []string, out, errOut io.Writer) int {
	if len(args) == 0 || args[0] == "--help" || args[0] == "help" {
		fmt.Fprintln(out, reviewHelp)
		return 0
	}
	fail := func(err error) int {
		fmt.Fprintln(errOut, err)
		return 2
	}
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
	switch subcommand {
	case "validate", "run":
		profile := flags.String("profile", "", "trusted review profile JSON")
		before := flags.String("before-root", "", "before checkout directory")
		after := flags.String("after-root", "", "after checkout directory")
		required := []*string{profile, before, after}
		var output, beforeRef, afterRef *string
		if subcommand == "run" {
			output = flags.String("output", "", "new bundle directory")
			beforeRef = flags.String("before-ref", "", "before commit SHA")
			afterRef = flags.String("after-ref", "", "after commit SHA")
			required = append(required, output, beforeRef, afterRef)
		}
		if err := parse(required...); err != nil {
			return parseResult(err)
		}
		prepared, err := reviewbundle.Prepare(ctx, *profile, *before, *after)
		if err != nil {
			return fail(err)
		}
		if subcommand == "validate" {
			return emit(out, errOut, map[string]string{"schema_version": reviewbundle.SchemaVersion, "status": "valid"}, "json", 0)
		}
		result, err := prepared.Compare(*beforeRef, *afterRef, time.Now())
		if err != nil {
			return fail(err)
		}
		var korean, english bytes.Buffer
		if err := writeHTML(&korean, comparisonReviewView(result.CandidateReport, "ko"), "ko"); err != nil {
			return fail(err)
		}
		if err := writeHTML(&english, comparisonReviewView(result.CandidateReport, "en"), "en"); err != nil {
			return fail(err)
		}
		if err := ctx.Err(); err != nil {
			return fail(err)
		}
		metadata, err := result.Save(*output, korean.Bytes(), english.Bytes())
		if err != nil {
			return fail(err)
		}
		return emit(out, errOut, metadata, "json", metadata.ExitCode)
	case "verify":
		bundle := flags.String("bundle", "", "saved bundle directory")
		if err := parse(bundle); err != nil {
			return parseResult(err)
		}
		metadata, err := reviewbundle.Verify(*bundle)
		if err != nil {
			return fail(err)
		}
		return emit(out, errOut, metadata, "json", 0)
	case "list":
		root := flags.String("root", "", "directory containing saved bundles")
		project := flags.String("project", "", "project identifier filter")
		status := flags.String("status", "", "overall passed or failed filter")
		limit := flags.Int("limit", 20, "maximum rows (1–100)")
		format := flags.String("format", "json", "output json or html")
		if err := parse(root); err != nil {
			return parseResult(err)
		}
		if *format != "html" && *format != "json" {
			return fail(fmt.Errorf("review list requires --format json|html"))
		}
		history, err := reviewbundle.List(*root, *project, *status, *limit)
		if err != nil {
			return fail(err)
		}
		if *format == "html" {
			if err := history.WriteHTML(out); err != nil {
				return fail(err)
			}
			return 0
		}
		return emit(out, errOut, history, "json", 0)
	case "operator":
		input := flags.String("input", "", "saved kubectl get NetworkReview -o json response")
		if err := parse(input); err != nil {
			return parseResult(err)
		}
		status, err := reviewbundle.ReadOperatorStatus(*input)
		if err != nil {
			return fail(err)
		}
		return emit(out, errOut, status, "json", 0)
	default:
		return fail(fmt.Errorf("unknown review subcommand; see kubewiser review --help"))
	}
}
