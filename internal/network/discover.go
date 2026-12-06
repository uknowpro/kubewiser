package network

import (
	"context"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/uknowpro/kubewiser/internal/manifest"
	"github.com/uknowpro/kubewiser/internal/scan"
	"k8s.io/apimachinery/pkg/util/validation"
)

const maxDependencies = 10000
const maxEnvironmentEntries = 100000

type indexedResource struct {
	resource  manifest.Resource
	ambiguous bool
}
type discoveryIndex struct {
	configs  map[string]indexedResource
	services map[string]indexedResource
}

func resourceIdentity(r manifest.Resource, defaultNS string) Workload {
	meta := manifest.Map(r.Object["metadata"])
	namespace := manifest.String(meta, "namespace")
	if namespace == "" {
		namespace = defaultNS
	}
	if namespace == "" {
		namespace = "default"
	}
	group, _, ok := strings.Cut(manifest.String(r.Object, "apiVersion"), "/")
	if !ok {
		group = ""
	}
	return Workload{Group: group, Kind: manifest.String(r.Object, "kind"), Namespace: namespace, Name: manifest.String(meta, "name")}
}

func namespaceName(namespace, name string) string { return namespace + "/" + name }

func indexDiscovery(set manifest.Set, defaultNS string) discoveryIndex {
	index := discoveryIndex{configs: map[string]indexedResource{}, services: map[string]indexedResource{}}
	for _, r := range set.Resources {
		ref := resourceIdentity(r, defaultNS)
		if ref.Group != "" || ref.Name == "" {
			continue
		}
		var resources map[string]indexedResource
		switch ref.Kind {
		case "Service":
			resources = index.services
		case "ConfigMap":
			resources = index.configs
		default:
			continue
		}
		key := namespaceName(ref.Namespace, ref.Name)
		_, duplicate := resources[key]
		resources[key] = indexedResource{resource: r, ambiguous: duplicate}
	}
	return index
}

// Discover reads declared configuration without resolving DNS or executing templates.
func Discover(ctx context.Context, set manifest.Set, scope InputScope) (Discovery, error) {
	report := newDiscovery(scope)
	if len(set.Issues) > 0 {
		report.Scope.PoliciesKnown = false
		report.Scope.CoverageIssues = append(report.Scope.CoverageIssues, "manifest_parse_issues")
	}
	index := indexDiscovery(set, scope.Namespace)
	deps := map[dependencyKey]*Dependency{}
	gaps := map[string]int{}
	entries := 0
	for _, resource := range set.Resources {
		if err := ctx.Err(); err != nil {
			return report, err
		}
		workload := resourceIdentity(resource, scope.Namespace)
		spec, path := scan.PodSpec(resource)
		if path == "" || workload.Name == "" || (scope.Namespace != "" && workload.Namespace != scope.Namespace) {
			continue
		}
		for _, field := range []string{"containers", "initContainers"} {
			for i, raw := range manifest.Slice(spec[field]) {
				container := manifest.Map(raw)
				base := path + "/" + field + "/" + strconv.Itoa(i)
				env, err := discoverEnvironment(container, resource, base, workload, index, gaps, &entries)
				if err != nil {
					return report, err
				}
				for _, configured := range env {
					endpoint, scheme, portSource, ok := parseEndpoint(configured.value, workload.Namespace, index.services)
					if !ok {
						gaps["unresolved_endpoint_value"]++
						continue
					}
					ev := configured.evidence
					ev.Container, ev.Scheme, ev.PortSource = manifest.String(container, "name"), scheme, portSource
					dep := Dependency{Workload: workload, Destination: endpoint}
					id := dep.key()
					if deps[id] == nil {
						if len(deps) == maxDependencies {
							return report, fmt.Errorf("dependency inventory exceeds %d unique paths", maxDependencies)
						}
						deps[id] = &dep
					}
					deps[id].Evidence = append(deps[id].Evidence, ev)
				}
			}
		}
	}
	report.Dependencies = sortedDependencies(deps)
	for code, count := range gaps {
		report.Unchecked = append(report.Unchecked, fmt.Sprintf("%s: %d", code, count))
	}
	slices.Sort(report.Unchecked)
	return report, nil
}

type configuredValue struct {
	value    string
	evidence Evidence
}

func discoverEnvironment(c map[string]any, resource manifest.Resource, base string, workload Workload, index discoveryIndex, gaps map[string]int, entries *int) (map[string]configuredValue, error) {
	return discoverEnvironmentMatching(c, resource, base, workload, index, gaps, entries, nil)
}

func discoverEnvironmentMatching(c map[string]any, resource manifest.Resource, base string, workload Workload, index discoveryIndex, gaps map[string]int, entries *int, keys map[string]bool) (map[string]configuredValue, error) {
	values := map[string]configuredValue{}
	matchKey := func(name string) bool {
		if keys != nil {
			return keys[name] && !secretKey(name)
		}
		return endpointKey(name)
	}
	invalidateImport := func(prefix string) {
		if keys != nil {
			for name := range values {
				if strings.HasPrefix(name, prefix) {
					delete(values, name)
				}
			}
		}
	}
	remaining := func() bool {
		*entries = *entries + 1
		return *entries <= maxEnvironmentEntries
	}
	for _, raw := range manifest.Slice(c["envFrom"]) {
		item := manifest.Map(raw)
		prefix := manifest.String(item, "prefix")
		name := manifest.String(manifest.Map(item["configMapRef"]), "name")
		if name == "" {
			if item["secretRef"] != nil {
				gaps["secret_reference"]++
			}
			invalidateImport(prefix)
			continue
		}
		config, ok := index.configs[namespaceName(workload.Namespace, name)]
		if !ok || config.ambiguous {
			gaps["missing_or_ambiguous_config_map"]++
			invalidateImport(prefix)
			continue
		}
		for key, value := range manifest.Map(config.resource.Object["data"]) {
			if !remaining() {
				return nil, fmt.Errorf("environment entry limit exceeded")
			}
			name := prefix + key
			if matchKey(name) {
				if s, ok := value.(string); ok && !secretKey(key) {
					values[name] = configuredValue{s, configEvidence(config.resource, key, "env_from")}
				} else if keys != nil {
					delete(values, name)
				}
			}
		}
	}
	for i, raw := range manifest.Slice(c["env"]) {
		if !remaining() {
			return nil, fmt.Errorf("environment entry limit exceeded")
		}
		item := manifest.Map(raw)
		key := manifest.String(item, "name")
		if !matchKey(key) {
			continue
		}
		delete(values, key)
		if value, ok := item["value"].(string); ok {
			ev := Evidence{Kind: "env", Resource: workload.ID(), Key: key, File: evidenceFile(resource.File), Line: resource.Locations[base+"/env/"+strconv.Itoa(i)+"/value"]}
			values[key] = configuredValue{value, ev}
			continue
		}
		valueFrom := manifest.Map(item["valueFrom"])
		pointer := manifest.Map(valueFrom["configMapKeyRef"])
		if pointer["name"] == nil {
			if valueFrom["secretKeyRef"] != nil {
				gaps["secret_reference"]++
			} else {
				gaps["unresolved_environment_reference"]++
			}
			continue
		}
		config, ok := index.configs[namespaceName(workload.Namespace, manifest.String(pointer, "name"))]
		dataKey := manifest.String(pointer, "key")
		if !ok || config.ambiguous {
			gaps["missing_or_ambiguous_config_map"]++
			continue
		}
		if value, ok := manifest.At(config.resource.Object, "data", dataKey).(string); ok && !secretKey(dataKey) {
			values[key] = configuredValue{value, configEvidence(config.resource, dataKey, "config_map_key")}
		} else {
			gaps["missing_or_unavailable_config_key"]++
		}
	}
	return values, nil
}

func configEvidence(resource manifest.Resource, key, kind string) Evidence {
	return Evidence{Kind: kind, Resource: resource.ID(), Key: key, File: evidenceFile(resource.File), Line: resource.Locations["/data/"+key]}
}

func evidenceFile(s string) string {
	if s == "" {
		return ""
	}
	return filepath.Base(filepath.FromSlash(strings.ReplaceAll(s, "\\", "/")))
}

func secretKey(name string) bool {
	upper := strings.ToUpper(name)
	for _, term := range []string{"SECRET", "PASSWORD", "PASSWD", "TOKEN", "CREDENTIAL", "API_KEY", "PRIVATE_KEY"} {
		if strings.Contains(upper, term) {
			return true
		}
	}
	return false
}

func endpointKey(name string) bool {
	if secretKey(name) {
		return false
	}
	upper := strings.ToUpper(name)
	for _, suffix := range []string{"URL", "URI", "ENDPOINT", "ADDR", "ADDRESS", "HOST", "DSN"} {
		if upper == suffix || strings.HasSuffix(upper, "_"+suffix) {
			return true
		}
	}
	return false
}

var schemePorts = map[string]int{"http": 80, "https": 443, "grpc": 0, "grpcs": 443, "tcp": 0, "udp": 0, "redis": 6379, "postgres": 5432, "postgresql": 5432, "mysql": 3306, "amqp": 5672, "amqps": 5671}

func parseEndpoint(value, namespace string, services map[string]indexedResource) (Endpoint, string, string, bool) {
	var result Endpoint
	value = strings.TrimSpace(value)
	if len(value) == 0 || len(value) > 4096 || strings.ContainsAny(value, "$ \t\r\n{}") {
		return result, "", "", false
	}
	scheme, source, host, portText := "", "explicit", "", ""
	var port int
	if strings.Contains(value, "://") {
		u, err := url.Parse(value)
		if err != nil {
			return result, "", "", false
		}
		scheme = strings.ToLower(u.Scheme)
		defaultPort, supported := schemePorts[scheme]
		if !supported {
			return result, "", "", false
		}
		host, portText = u.Hostname(), u.Port()
		if portText == "" {
			port, source = defaultPort, "scheme_default"
		}
	} else {
		var err error
		host, portText, err = net.SplitHostPort(value)
		if err != nil {
			return result, "", "", false
		}
	}
	if portText != "" {
		n, err := strconv.ParseUint(portText, 10, 16)
		if err != nil {
			return result, "", "", false
		}
		port = int(n)
	}
	if port == 0 || host == "" {
		return result, "", "", false
	}
	protocol := "TCP"
	if scheme == "udp" {
		protocol = "UDP"
	}
	host = strings.TrimSuffix(strings.ToLower(host), ".")
	if ip, err := netip.ParseAddr(host); err == nil && ip.Zone() == "" {
		return Endpoint{Kind: IPEndpoint, Name: ip.Unmap().String(), Port: port, Protocol: protocol}, scheme, source, true
	}
	if len(validation.IsDNS1123Subdomain(host)) != 0 {
		return result, "", "", false
	}
	parts := strings.Split(host, ".")
	serviceNS, serviceName := namespace, parts[0]
	serviceShape := len(parts) == 1 || len(parts) == 2
	if len(parts) > 1 {
		serviceNS = parts[1]
	}
	service, known := services[namespaceName(serviceNS, serviceName)]
	explicitService := len(parts) == 3 && parts[2] == "svc" || len(parts) == 5 && strings.Join(parts[2:], ".") == "svc.cluster.local"
	if explicitService || serviceShape && known && !service.ambiguous {
		return Endpoint{Kind: ServiceEndpoint, Namespace: serviceNS, Name: serviceName, Port: port, Protocol: protocol}, scheme, source, true
	}
	if len(parts) == 1 {
		return result, "", "", false
	}
	return Endpoint{Kind: HostEndpoint, Name: host, Port: port, Protocol: protocol}, scheme, source, true
}
