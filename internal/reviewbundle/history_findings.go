package reviewbundle

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
)

func firstHistoryBlock(report bundleReport) *HistoryFinding {
	for _, decision := range report.Gate.Decisions {
		if blocks(decision) && decision.Row > 0 && decision.Row <= len(report.Rows) && report.Rows[decision.Row-1].Required {
			return &HistoryFinding{
				Row: decision.Row, Condition: decision.Condition, NextCheck: report.Rows[decision.Row-1].NextCheck,
			}
		}
	}
	return nil
}

func historyRowAnchor(ctx context.Context, root *os.Root, directory string, row, size int, buffer []byte) bool {
	bundle, err := root.OpenRoot(directory)
	if err != nil {
		return false
	}
	defer bundle.Close()
	file, _, err := openBundleFile(bundle, "review.ko.html", size)
	if err != nil {
		return false
	}
	defer file.Close()
	// Older bundles contain valid reports without row anchors. Read only the
	// selected page's HTML and stop at the first exact row ID.
	return containsReviewRow(bundleContextReader{ctx, io.LimitReader(file, int64(size))}, row, buffer)
}

func containsReviewRow(report io.Reader, row int, buffer []byte) bool {
	marker := []byte(fmt.Sprintf(` id="review-row-%d"`, row))
	kept := 0
	for {
		n, err := report.Read(buffer[kept:])
		data := buffer[:kept+n]
		if bytes.Contains(data, marker) {
			return true
		}
		if err != nil || n == 0 {
			return false
		}
		kept = min(len(data), len(marker)-1)
		copy(buffer[:kept], data[len(data)-kept:])
	}
}
