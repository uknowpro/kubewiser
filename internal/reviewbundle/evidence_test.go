package reviewbundle

import (
	"strings"
	"testing"

	"github.com/uknowpro/kubewiser/internal/network"
)

func TestEvidenceSummaryDistinguishesCoverage(t *testing.T) {
	report := network.Comparison{
		Before: network.InputScope{
			FlowSupplied: true,
			FlowCapture:  &network.FlowCaptureScope{Until: "2026-11-24T23:59:59Z"},
			FlowCoverage: &network.FlowCoverage{LossNotices: 1, ReportedLostEvents: 3, RelayGapNotices: 2},
		},
		After: network.InputScope{
			FlowSupplied: true,
			FlowCapture:  &network.FlowCaptureScope{Since: "2026-11-25T00:00:00Z"},
		},
	}
	var summary strings.Builder
	writeEvidenceSummary(&summary, report)
	for _, want := range []string{"Partial capture (1 loss notices, 3 reported losses, 2 relay gaps) | No request observations",
		"requested Hubble capture windows do not overlap"} {
		if !strings.Contains(summary.String(), want) {
			t.Fatalf("summary omitted %q: %s", want, summary.String())
		}
	}
}
