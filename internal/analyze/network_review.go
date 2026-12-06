package analyze

import (
	"fmt"
	"strings"

	"github.com/uknowpro/kubewiser/internal/network"
)

func NetworkMatrix(report network.Comparison) []MatrixRow {
	rows := make([]MatrixRow, 0, len(report.Rows))
	for _, row := range report.Rows {
		ref := row.Before
		if ref == nil {
			ref = row.After
		}
		e := ref.Destination
		dest := e.Name
		if e.Namespace != "" {
			dest = e.Namespace + "/" + dest
		}
		details := []string{dest + fmt.Sprintf(":%d/%s", e.Port, e.Protocol)}
		for i, side := range []*network.EvaluatedDependency{row.Before, row.After} {
			if side != nil {
				details = append(details, side.Policy.Issues...)
				for _, backend := range side.Policy.Backends[:min(3, len(side.Policy.Backends))] {
					if backend.Result != network.PolicyAllowed {
						stage := [2]string{"AS-IS", "TO-BE"}[i]
						details = append(details, fmt.Sprintf("%s %s:%d %s %s", stage, backend.Backend, backend.Port,
							backend.Result, strings.Join(backend.Policies, ", ")))
					}
				}
				for _, ev := range side.Evidence[:min(2, len(side.Evidence))] {
					if ev.File != "" {
						details = append(details, fmt.Sprintf("%s:%d %s", ev.File, ev.Line, ev.Key))
					}
				}
			}
		}
		rows = append(rows, MatrixRow{
			Topic: "network-dependency", Resource: strings.TrimPrefix(ref.Workload.ID(), "/"),
			Current: networkMatrixSide(row.Before, row.BeforeObservation), Target: networkMatrixSide(row.After, row.AfterObservation),
			Status: row.Status, Evidence: strings.Join(details, " · "), Action: row.NextCheck,
		})
	}
	return rows
}

func networkMatrixSide(side *network.EvaluatedDependency, observation string) string {
	if side == nil || side.Policy.Result == "" {
		return "input_missing"
	}
	return fmt.Sprintf("%s · %s · %d endpoint pairs", side.Policy.Result, observation, len(side.Policy.Backends))
}
