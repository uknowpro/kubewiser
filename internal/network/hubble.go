package network

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math/bits"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/uknowpro/kubewiser/internal/manifest"
)

const (
	requestFlow = "request"
	replyFlow   = "reply"
)

type FlowCoverage struct {
	LossNotices        int    `json:"loss_notices,omitempty"`
	ReportedLostEvents uint64 `json:"reported_lost_events,omitempty,string"`
	RelayGapNotices    int    `json:"relay_gap_notices,omitempty"`
}

type flowCapture struct {
	flows    []Flow
	coverage *FlowCoverage
}

func (c *FlowCoverage) notice() string {
	return fmt.Sprintf("flow_capture_incomplete: %d loss notices, %d reported lost events, %d relay gap notices",
		c.LossNotices, c.ReportedLostEvents, c.RelayGapNotices)
}

func readFlows(ctx context.Context, flowFile string, excludeReplies bool) (flowCapture, error) {
	b, e := manifest.ReadBounded(flowFile, manifest.MaxFile)
	if e != nil {
		return flowCapture{}, e
	}
	return parseFlows(ctx, b, excludeReplies)
}

func parseFlows(ctx context.Context, b []byte, excludeReplies bool) (flowCapture, error) {
	if len(b) > manifest.MaxFile {
		return flowCapture{}, fmt.Errorf("flow input exceeds size limit")
	}
	result := flowCapture{flows: []Flow{}}
	var coverage FlowCoverage
	scanner := bufio.NewScanner(bytes.NewReader(b))
	scanner.Buffer(make([]byte, 4096), 1<<20)
	flows := map[string]*Flow{}
	line := 0
	for scanner.Scan() {
		if e := ctx.Err(); e != nil {
			return flowCapture{}, e
		}
		if strings.TrimSpace(scanner.Text()) == "" {
			continue
		}
		line++
		if line > 10000 {
			return flowCapture{}, fmt.Errorf("flow record limit exceeded")
		}
		var obj map[string]any
		decoder := json.NewDecoder(bytes.NewReader(scanner.Bytes()))
		decoder.UseNumber()
		if decoder.Decode(&obj) != nil || decoder.Decode(new(any)) != io.EOF {
			return flowCapture{}, fmt.Errorf("invalid flow JSON at line %d", line)
		}
		if event, err := readHubbleCoverage(obj, &coverage); event {
			if err != nil {
				return flowCapture{}, fmt.Errorf("invalid Hubble coverage event at line %d: %w", line, err)
			}
			continue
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
		direction := hubbleDirection(f)
		if excludeReplies && direction == replyFlow {
			continue
		}
		src, dst := endpoint("source", "source"), endpoint("destination", "destination")
		verdict := manifest.String(f, "verdict")
		if src == "" || dst == "" || verdict == "" {
			return flowCapture{}, fmt.Errorf("unsupported Hubble flow at line %d", line)
		}
		protocol := ""
		port := 0
		for _, candidate := range []string{"TCP", "UDP", "SCTP"} {
			layer := manifest.Map(manifest.At(f, "l4", candidate))
			if len(layer) == 0 {
				continue
			}
			protocol = candidate
			if number, ok := layer["destination_port"].(json.Number); ok {
				if value, err := number.Float64(); err == nil && value >= 1 && value <= 65535 && value == float64(int(value)) {
					port = int(value)
				}
			}
		}
		key := src + "\x00" + dst + "\x00" + verdict + fmt.Sprintf("/%s/%d/%s", protocol, port, direction)
		row := flows[key]
		if row == nil {
			row = &Flow{Source: src, Destination: dst, Verdict: verdict, Protocol: protocol, DestinationPort: port, Direction: direction}
			flows[key] = row
		}
		row.Count++
		ts := manifest.String(f, "time")
		if ts != "" {
			stamp, err := time.Parse(time.RFC3339Nano, ts)
			if err != nil {
				return flowCapture{}, fmt.Errorf("invalid flow timestamp at line %d", line)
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
		return flowCapture{}, fmt.Errorf("flow line exceeds limit")
	}
	keys := []string{}
	for k := range flows {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		result.flows = append(result.flows, *flows[k])
	}
	if coverage.LossNotices != 0 || coverage.RelayGapNotices != 0 {
		result.coverage = &coverage
	}
	return result, nil
}

func readHubbleCoverage(obj map[string]any, coverage *FlowCoverage) (bool, error) {
	if event := firstHubbleField(obj, "lost_events", "lostEvents"); event != nil {
		loss, ok := event.(map[string]any)
		if !ok {
			return true, fmt.Errorf("lost_events must be an object")
		}
		coverage.LossNotices++
		count := firstHubbleField(loss, "num_events_lost", "numEventsLost")
		if count == nil {
			return true, nil
		}
		value, err := strconv.ParseUint(fmt.Sprint(count), 10, 64)
		if err != nil {
			return true, fmt.Errorf("num_events_lost must be a nonnegative integer")
		}
		total, overflow := bits.Add64(coverage.ReportedLostEvents, value, 0)
		if overflow != 0 {
			return true, fmt.Errorf("reported loss total exceeds uint64")
		}
		coverage.ReportedLostEvents = total
		return true, nil
	}
	if event := firstHubbleField(obj, "node_status", "nodeStatus"); event != nil {
		node, ok := event.(map[string]any)
		if !ok {
			return true, fmt.Errorf("node_status must be an object")
		}
		switch state := firstHubbleField(node, "state_change", "stateChange"); state {
		case "NODE_CONNECTED", json.Number("1"):
		default:
			coverage.RelayGapNotices++
		}
		return true, nil
	}
	return false, nil
}

func firstHubbleField(obj map[string]any, protobufName, jsonName string) any {
	if value := obj[protobufName]; value != nil {
		return value
	}
	return obj[jsonName]
}

func hubbleDirection(flow map[string]any) string {
	for _, name := range []string{"is_reply", "isReply"} {
		if reply, ok := flow[name].(bool); ok {
			if reply {
				return replyFlow
			}
			return requestFlow
		}
	}
	// Legacy false is also the protobuf default when direction was absent.
	if flow["reply"] == true {
		return replyFlow
	}
	return ""
}
