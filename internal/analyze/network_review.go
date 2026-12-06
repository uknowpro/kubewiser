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
		details := []string{row.Status}
		for _, side := range []*network.EvaluatedDependency{row.Before, row.After} {
			if side != nil {
				details = append(details, side.Policy.Issues...)
			}
		}
		rows = append(rows, MatrixRow{
			Topic: "network-dependency", Resource: strings.TrimPrefix(ref.Workload.ID(), "/"),
			Current: networkMatrixSide(row.Before, row.BeforeObservation), Target: networkMatrixSide(row.After, row.AfterObservation),
			Status: row.Status, Evidence: fmt.Sprintf("%s:%d/%s · %s", dest, e.Port, e.Protocol, strings.Join(details, " · ")), Action: row.NextCheck,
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
