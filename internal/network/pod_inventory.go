package network

import (
	"encoding/json"
	"strings"

	"github.com/uknowpro/kubewiser/internal/manifest"
	core "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
)

type podInventory struct {
	pods      map[string]core.Pod
	workloads map[string]Workload
	services  map[string]core.Service
}

func typedObject[T any](resource manifest.Resource) (T, bool) {
	var v T
	b, err := json.Marshal(resource.Object)
	if err != nil {
		return v, false
	}
	err = json.Unmarshal(b, &v)
	return v, err == nil
}

func buildPodInventory(set manifest.Set, defaultNS string) podInventory {
	index := podInventory{pods: map[string]core.Pod{}, workloads: map[string]Workload{}, services: map[string]core.Service{}}
	resources := map[Workload]indexedResource{}
	for _, r := range set.Resources {
		ref := resourceIdentity(r, defaultNS)
		if ref.Name != "" {
			_, duplicate := resources[ref]
			resources[ref] = indexedResource{resource: r, ambiguous: duplicate}
		}
	}
	for ref, item := range resources {
		if item.ambiguous || ref.Group != "" {
			continue
		}
		key := namespaceName(ref.Namespace, ref.Name)
		switch ref.Kind {
		case "Pod":
			if pod, ok := typedObject[core.Pod](item.resource); ok {
				pod.Namespace = ref.Namespace
				index.pods[key] = pod
				if owner, found := topOwner(ref, resources); found {
					index.workloads[key] = owner
				}
			}
		case "Service":
			if service, ok := typedObject[core.Service](item.resource); ok {
				service.Namespace = ref.Namespace
				index.services[key] = service
			}
		}
	}
	return index
}

func topOwner(ref Workload, resources map[Workload]indexedResource) (Workload, bool) {
	for range 8 {
		item, found := resources[ref]
		if !found || item.ambiguous {
			return ref, false
		}
		var controllers []map[string]any
		for _, raw := range manifest.Slice(manifest.At(item.resource.Object, "metadata", "ownerReferences")) {
			if owner := manifest.Map(raw); owner["controller"] == true {
				controllers = append(controllers, owner)
			}
		}
		if len(controllers) == 0 {
			return ref, true
		}
		if len(controllers) != 1 {
			return ref, false
		}
		owner := controllers[0]
		group, _, grouped := strings.Cut(manifest.String(owner, "apiVersion"), "/")
		if !grouped {
			group = ""
		}
		ref = Workload{Group: group, Kind: manifest.String(owner, "kind"), Namespace: ref.Namespace, Name: manifest.String(owner, "name")}
		uid := manifest.String(owner, "uid")
		if uid != "" && uid != manifest.String(manifest.Map(resources[ref].resource.Object["metadata"]), "uid") {
			return ref, false
		}
	}
	return ref, false
}

func serviceSelects(service core.Service, pod core.Pod) bool {
	if service.Spec.Type == core.ServiceTypeExternalName || service.Namespace != pod.Namespace || len(service.Spec.Selector) == 0 {
		return false
	}
	for key, value := range service.Spec.Selector {
		if label, ok := pod.Labels[key]; !ok || label != value {
			return false
		}
	}
	return true
}

func effectiveProtocol(protocol core.Protocol) string {
	if protocol == "" {
		return "TCP"
	}
	return string(protocol)
}

func serviceTargetPort(service core.Service, pod core.Pod, port int, protocol string) (int, bool) {
	selected := 0
	matches := 0
	for _, p := range service.Spec.Ports {
		if int(p.Port) != port || effectiveProtocol(p.Protocol) != protocol {
			continue
		}
		matches++
		if p.TargetPort.Type == intstr.Int {
			selected = int(p.TargetPort.IntVal)
			if selected == 0 {
				selected = port
			}
			continue
		}
		seen := 0
		for _, c := range pod.Spec.Containers {
			for _, containerPort := range c.Ports {
				if containerPort.Name == p.TargetPort.StrVal && effectiveProtocol(containerPort.Protocol) == protocol {
					selected = int(containerPort.ContainerPort)
					seen++
				}
			}
		}
		if seen != 1 {
			return 0, false
		}
	}
	return selected, matches == 1 && selected > 0
}
