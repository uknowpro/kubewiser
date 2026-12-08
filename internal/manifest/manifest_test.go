package manifest

import (
	"context"
	"errors"
	"maps"
	"strings"
	"testing"
)

func TestListLocationsAndPartialFailure(t *testing.T) {
	s, e := Decode(context.Background(), []byte("apiVersion: v1\nkind: List\nitems:\n- apiVersion: v1\n  kind: Service\n  metadata:\n    name: x\n---\nkind: Pod\nkind: Secret\n"), "x")
	if e != nil || len(s.Resources) != 1 || len(s.Issues) != 1 {
		t.Fatal(s, e)
	}
	if s.Resources[0].Locations["/kind"] != 5 {
		t.Fatal(s.Resources[0].Locations)
	}
}

func TestNestedListPreservesEachItemLocation(t *testing.T) {
	const input = `kind: List
items:
- kind: List
  items:
  - kind: Pod
    metadata:
      name: first
      annotations:
        a/b~c: tagged
- kind: Service
  metadata:
    name: second
`
	s, err := Decode(context.Background(), []byte(input), "nested.yaml")
	if err != nil || len(s.Issues) != 0 || len(s.Resources) != 2 {
		t.Fatalf("nested List: %+v, %v", s, err)
	}
	expected := []map[string]int{
		{"": 5, "/kind": 5, "/metadata": 7, "/metadata/name": 7, "/metadata/annotations": 9, "/metadata/annotations/a~1b~0c": 9},
		{"": 10, "/kind": 10, "/metadata": 12, "/metadata/name": 12},
	}
	for i, r := range s.Resources {
		if r.File != "nested.yaml" || r.Document != 1 || r.Line != expected[i][""] || !maps.Equal(r.Locations, expected[i]) {
			t.Fatalf("item %d: %+v, want locations %v", i, r, expected[i])
		}
	}
}

func TestAliasesAndCancellation(t *testing.T) {
	s, e := Decode(context.Background(), []byte("a: &x [1, 2]\nb: *x\n"), "x")
	if e != nil || len(s.Issues) != 1 {
		t.Fatal(s, e)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, e = Decode(ctx, []byte("kind: Pod"), "x"); e == nil {
		t.Fatal("cancel ignored")
	}
	if _, e = Decode(context.Background(), []byte(strings.Repeat("a", MaxFile+1)), "x"); e == nil {
		t.Fatal("size limit ignored")
	}
}

func TestDecodeWithResourceLimitStopsInsideNestedLists(t *testing.T) {
	const body = "apiVersion: v1\nkind: List\nitems:\n" +
		"- kind: List\n  items:\n" +
		"  - {apiVersion: v1, kind: Pod, metadata: {name: first}}\n" +
		"  - {apiVersion: v1, kind: Pod, metadata: {name: second}}\n" +
		"- {apiVersion: v1, kind: Pod, metadata: {name: third}}\n"
	set, err := DecodeWithResourceLimit(t.Context(), []byte(body), "list.yaml", 2)
	if !errors.Is(err, ErrResourceLimit) || len(set.Resources) != 2 ||
		set.Resources[0].Line != 6 || set.Resources[1].Line != 7 {
		t.Fatalf("flattened set exceeded the limit or lost line locations: %+v (%v)", set, err)
	}
}
