package reviewbundle

import (
	"strings"
	"testing"
)

func TestContainsReviewRow(t *testing.T) {
	const anchor = ` id="review-row-2"`
	for _, test := range []struct {
		name string
		text string
		want bool
	}{
		{"exact anchor", "<tr" + anchor + ">", true},
		{"buffer boundary", strings.Repeat(" ", (16<<10)-10) + anchor, true},
		{"other row", `<tr id="review-row-20">`, false},
		{"anchor reference only", `<a href="#review-row-2">`, false},
		{"partial anchor", `<tr id="review-row-2`, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := containsReviewRow(strings.NewReader(test.text), 2, make([]byte, 16<<10)); got != test.want {
				t.Fatalf("found row = %t, want %t", got, test.want)
			}
		})
	}
}
