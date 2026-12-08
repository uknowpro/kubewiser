package network

import (
	"testing"

	core "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestServiceSelectorRequiresEmptyValueLabelToExist(t *testing.T) {
	service := core.Service{ObjectMeta: metav1.ObjectMeta{Namespace: "demo"},
		Spec: core.ServiceSpec{Selector: map[string]string{"app": ""}}}
	pod := core.Pod{ObjectMeta: metav1.ObjectMeta{Namespace: "demo"}}
	if serviceSelects(service, pod) {
		t.Fatal("selector matched an absent label")
	}
	pod.Labels = map[string]string{"app": ""}
	if !serviceSelects(service, pod) {
		t.Fatal("selector did not match its empty label value")
	}
}
