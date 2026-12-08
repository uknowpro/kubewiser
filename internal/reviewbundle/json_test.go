package reviewbundle

import (
	"strings"
	"testing"
)

func TestStrictReviewJSON(t *testing.T) {
	for _, test := range []struct {
		name string
		text string
		want string
	}{
		{"case variant", `{"Name":"configured"}`, ""},
		{"distinct array objects", `{"items":[{"name":"first"},{"name":"second"}]}`, ""},
		{"duplicate name", `{"name":"first","name":"second"}`, `duplicate field "/name"`},
		{"case variant collision", `{"name":"first","Name":"second"}`, `duplicate field "/Name"`},
		{"Unicode case variant collision", `{"rank":1,"ran\u212A":2}`, `duplicate field "/ranK"`},
		{"escaped equivalent key", `{"name":"first","n\u0061me":"second"}`, `duplicate field "/name"`},
		{"qualified location", `{"items":[{},{"name":"first","name":"second"}]}`, `duplicate field "/items/1/name"`},
		{"invalid type with position", `{"name":9}`, `field "name"`},
		{"unknown name", `{"other":"value"}`, "unknown field"},
		{"truncated", `{"name":`, "invalid JSON value"},
		{"invalid syntax", `{"name":,}`, "syntax error at byte"},
		{"extra document", `{"name":"first"} {"name":"second"}`, "expected one JSON document"},
		{"non JSON whitespace", "{\"name\":\"first\"}\u00a0", "expected one JSON document"},
	} {
		t.Run(test.name, func(t *testing.T) {
			type item struct {
				Name string `json:"name"`
			}
			var data struct {
				item
				Rank  int    `json:"rank"`
				Items []item `json:"items"`
			}
			err := strictJSON([]byte(test.text), &data)
			if test.want == "" {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("strict JSON error = %v, want %q", err, test.want)
			}
		})
	}
}
