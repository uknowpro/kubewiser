package network

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/bits"
	"sort"
	"strconv"
	"time"

	"github.com/google/uuid"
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

type FlowRecordCounts struct {
	Records               int `json:"records"`
	FlowRecords           int `json:"flow_records"`
	FlowGroups            int `json:"flow_groups"`
	ReplyRecordsIgnored   int `json:"reply_records_ignored"`
	ExporterEventsIgnored int `json:"exporter_events_ignored,omitempty"`
	CoverageEvents        int `json:"coverage_events"`
	MissingTransport      int `json:"missing_transport"`
	MissingTimestamp      int `json:"missing_timestamp"`
	RecordsWithUUID       int `json:"flow_records_with_uuid,omitempty"`
	RepeatedUUIDRecords   int `json:"repeated_flow_uuid_records,omitempty"`
}

// FlowInputError reports the location and accepted record counts without including input text.
type FlowInputError struct {
	line   int
	reason string
	detail error
	counts FlowRecordCounts
}

func (e *FlowInputError) Error() string {
	message := fmt.Sprintf("%s at line %d", e.reason, e.line)
	if e.detail != nil {
		message += ": " + e.detail.Error()
	}
	counts := fmt.Sprintf("%d flow records processed, %d reply records ignored",
		e.counts.FlowRecords, e.counts.ReplyRecordsIgnored)
	if e.counts.ExporterEventsIgnored > 0 {
		counts += fmt.Sprintf(", %d exporter events ignored", e.counts.ExporterEventsIgnored)
	}
	return fmt.Sprintf("%s (%s)", message, counts)
}

type flowCapture struct {
	flows    []Flow
	coverage *FlowCoverage
	counts   FlowRecordCounts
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
	var flowUUIDs map[uuid.UUID]struct{}
	line := 0
	terminalLine := 0
	if len(b) > 0 && b[len(b)-1] != '\n' {
		terminalLine = bytes.Count(b, []byte{'\n'}) + 1
	}
	fail := func(reason string, detail error) (flowCapture, error) {
		return flowCapture{}, &FlowInputError{line: line, reason: reason, detail: detail, counts: result.counts}
	}
	for scanner.Scan() {
		line++
		if e := ctx.Err(); e != nil {
			return flowCapture{}, e
		}
		if len(bytes.TrimSpace(scanner.Bytes())) == 0 {
			continue
		}
		result.counts.Records++
		if result.counts.Records > 10000 {
			return fail("flow record limit exceeded", nil)
		}
		var obj map[string]any
		decoder := json.NewDecoder(bytes.NewReader(scanner.Bytes()))
		decoder.UseNumber()
		if err := decoder.Decode(&obj); err != nil {
			if errors.Is(err, io.ErrUnexpectedEOF) && line == terminalLine {
				return fail("truncated final Hubble record", nil)
			}
			return fail("invalid flow JSON", nil)
		}
		if decoder.Decode(new(any)) != io.EOF {
			return fail("invalid flow JSON", nil)
		}
		ignored, err := ignoredHubbleExportEvent(obj)
		if err != nil {
			return fail("invalid Hubble exporter event", err)
		}
		if ignored {
			result.counts.ExporterEventsIgnored++
			continue
		}
		if event, err := readHubbleCoverage(obj, &coverage); event {
			if err != nil {
				return fail("invalid Hubble coverage event", err)
			}
			result.counts.CoverageEvents++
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
			result.counts.ReplyRecordsIgnored++
			continue
		}
		src, dst := endpoint("source", "source"), endpoint("destination", "destination")
		verdict := manifest.String(f, "verdict")
		if src == "" || dst == "" || verdict == "" {
			return fail("unsupported Hubble flow", nil)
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
		ts, isString := f["time"].(string)
		if f["time"] != nil && !isString {
			return fail("invalid flow timestamp", nil)
		}
		if ts != "" {
			stamp, err := time.Parse(time.RFC3339Nano, ts)
			if err != nil {
				return fail("invalid flow timestamp", nil)
			}
			row.TimestampedRecords++
			stamp = stamp.UTC()
			first, _ := time.Parse(time.RFC3339Nano, row.First)
			last, _ := time.Parse(time.RFC3339Nano, row.Last)
			if row.First == "" || stamp.Before(first) {
				row.First = stamp.Format(time.RFC3339Nano)
			}
			if row.Last == "" || stamp.After(last) {
				row.Last = stamp.Format(time.RFC3339Nano)
			}
		} else {
			result.counts.MissingTimestamp++
		}
		result.counts.FlowRecords++
		if text := manifest.String(f, "uuid"); text != "" {
			if id, err := uuid.Parse(text); err == nil && id != uuid.Nil {
				if flowUUIDs == nil {
					flowUUIDs = make(map[uuid.UUID]struct{})
				}
				result.counts.RecordsWithUUID++
				if _, seen := flowUUIDs[id]; seen {
					result.counts.RepeatedUUIDRecords++
				}
				flowUUIDs[id] = struct{}{}
			}
		}
		if protocol == "" || port == 0 {
			result.counts.MissingTransport++
		}
	}
	if scanner.Err() != nil {
		line++
		return fail("flow line exceeds limit", nil)
	}
	keys := []string{}
	for k := range flows {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		result.flows = append(result.flows, *flows[k])
	}
	result.counts.FlowGroups = len(result.flows)
	if coverage.LossNotices != 0 || coverage.RelayGapNotices != 0 {
		result.coverage = &coverage
	}
	return result, nil
}

// An exporter stream may interleave agent and debug events with network flows.
func ignoredHubbleExportEvent(obj map[string]any) (bool, error) {
	agent := firstHubbleField(obj, "agent_event", "agentEvent")
	debug := firstHubbleField(obj, "debug_event", "debugEvent")
	if agent == nil && debug == nil {
		return false, nil
	}
	if agent != nil && debug != nil || obj["flow"] != nil || obj["verdict"] != nil ||
		firstHubbleField(obj, "lost_events", "lostEvents") != nil ||
		firstHubbleField(obj, "node_status", "nodeStatus") != nil {
		return false, fmt.Errorf("expected one event type per record")
	}
	event := agent
	if event == nil {
		event = debug
	}
	if _, ok := event.(map[string]any); !ok {
		return false, fmt.Errorf("agent and debug events must be JSON objects")
	}
	return true, nil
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
