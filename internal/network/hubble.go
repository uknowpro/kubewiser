package network

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/uknowpro/kubewiser/internal/manifest"
)

func readFlows(ctx context.Context, flowFile string, excludeReplies bool) ([]Flow, error) {
	b, e := manifest.ReadBounded(flowFile, manifest.MaxFile)
	if e != nil {
		return nil, e
	}
	return parseFlows(ctx, b, excludeReplies)
}

func parseFlows(ctx context.Context, b []byte, excludeReplies bool) ([]Flow, error) {
	if len(b) > manifest.MaxFile {
		return nil, fmt.Errorf("flow input exceeds size limit")
	}
	result := []Flow{}
	scanner := bufio.NewScanner(bytes.NewReader(b))
	scanner.Buffer(make([]byte, 4096), 1<<20)
	flows := map[string]*Flow{}
	line := 0
	for scanner.Scan() {
		if e := ctx.Err(); e != nil {
			return nil, e
		}
		if strings.TrimSpace(scanner.Text()) == "" {
			continue
		}
		line++
		if line > 10000 {
			return nil, fmt.Errorf("flow record limit exceeded")
		}
		var obj map[string]any
		if json.Unmarshal(scanner.Bytes(), &obj) != nil {
			return nil, fmt.Errorf("invalid flow JSON at line %d", line)
		}
		f := manifest.Map(obj["flow"])
		if len(f) == 0 {
			f = obj
		}
		endpoint := func(name, ip string) string {
			m := manifest.Map(f[name])
			ns, pod := manifest.String(m, "namespace"), manifest.String(m, "pod_name")
			if pod != "" {
				return ns + "/" + pod
			}
			return manifest.String(manifest.Map(f["IP"]), ip)
		}
		if excludeReplies && f["is_reply"] == true {
			continue
		}
		src, dst := endpoint("source", "source"), endpoint("destination", "destination")
		verdict := manifest.String(f, "verdict")
		if src == "" || dst == "" || verdict == "" {
			return nil, fmt.Errorf("unsupported Hubble flow at line %d", line)
		}
		protocol := ""
		port := 0
		for _, candidate := range []string{"TCP", "UDP", "SCTP"} {
			layer := manifest.Map(manifest.At(f, "l4", candidate))
			if len(layer) == 0 {
				continue
			}
			protocol = candidate
			if value, ok := layer["destination_port"].(float64); ok && value >= 1 && value <= 65535 && value == float64(int(value)) {
				port = int(value)
			}
		}
		key := src + "\x00" + dst + "\x00" + verdict + fmt.Sprintf("/%s/%d", protocol, port)
		row := flows[key]
		if row == nil {
			row = &Flow{Source: src, Destination: dst, Verdict: verdict, Protocol: protocol, DestinationPort: port}
			flows[key] = row
		}
		row.Count++
		ts := manifest.String(f, "time")
		if ts != "" {
			stamp, err := time.Parse(time.RFC3339Nano, ts)
			if err != nil {
				return nil, fmt.Errorf("invalid flow timestamp at line %d", line)
			}
			first, _ := time.Parse(time.RFC3339Nano, row.First)
			last, _ := time.Parse(time.RFC3339Nano, row.Last)
			if row.First == "" || stamp.Before(first) {
				row.First = stamp.UTC().Format(time.RFC3339Nano)
			}
			if row.Last == "" || stamp.After(last) {
				row.Last = stamp.UTC().Format(time.RFC3339Nano)
			}
		}
	}
	if scanner.Err() != nil {
		return nil, fmt.Errorf("flow line exceeds limit")
	}
	keys := []string{}
	for k := range flows {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		result = append(result, *flows[k])
	}
	return result, nil
}
