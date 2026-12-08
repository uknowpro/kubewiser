package network

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
)

func TestHubbleGroupsRequestsRepliesAndUnknownDirection(t *testing.T) {
	const fields = `"source":{"namespace":"demo","pod_name":"client"},"IP":{"destination":"192.0.2.2"},"verdict":"FORWARDED","l4":{"TCP":{"destination_port":80}}`
	input := strings.Join([]string{
		`{"flow":{` + fields + `,"is_reply":false,"reply":true}}`,
		`{` + fields + `,"isReply":false}`,
		`{` + fields + `,"is_reply":true}`,
		`{` + fields + `,"reply":true}`,
		`{` + fields + `,"reply":false}`,
		`{` + fields + `,"is_reply":null}`,
	}, "\n")
	for _, tc := range []struct {
		excludeReplies bool
		want           map[string]int
	}{
		{false, map[string]int{requestFlow: 2, replyFlow: 2, "": 2}},
		{true, map[string]int{requestFlow: 2, "": 2}},
	} {
		capture, err := parseFlows(context.Background(), []byte(input), tc.excludeReplies)
		flows := capture.flows
		if err != nil || len(flows) != len(tc.want) {
			t.Fatalf("exclude replies=%v: %+v, %v", tc.excludeReplies, flows, err)
		}
		for _, f := range flows {
			if tc.want[f.Direction] != f.Count || f.DestinationPort != 80 || f.Protocol != "TCP" || f.Verdict != "FORWARDED" {
				t.Errorf("unexpected flow group: %+v", f)
			}
		}
		ignored := 0
		if tc.excludeReplies {
			ignored = 2
		}
		if counts := capture.counts; counts.Records != 6 || counts.FlowRecords != 6-ignored ||
			counts.FlowGroups != len(tc.want) || counts.ReplyRecordsIgnored != ignored {
			t.Fatalf("unexpected record counts: %+v", counts)
		}
	}
}

func TestHubbleRecognizesLossAndRelayGaps(t *testing.T) {
	const input = `{"flow":{"source":{"namespace":"demo","pod_name":"client"},"IP":{"destination":"192.0.2.2"},"verdict":"FORWARDED"}}
{"lost_events":{"source":"HUBBLE_RING_BUFFER","num_events_lost":"9007199254740993"}}
{"lostEvents":{"numEventsLost":2}}
{"lost_events":{}}
{"node_status":{"state_change":"NODE_UNAVAILABLE","node_names":["node-a"]}}
{"nodeStatus":{"stateChange":"NODE_CONNECTED"}}
{"nodeStatus":{"stateChange":1}}`
	capture, err := parseFlows(context.Background(), []byte(input), true)
	if err != nil || len(capture.flows) != 1 || capture.flows[0].Verdict != "FORWARDED" || capture.coverage == nil {
		t.Fatalf("unexpected partial capture: %+v, %v", capture, err)
	}
	if c := capture.coverage; c.LossNotices != 3 || c.ReportedLostEvents != 9007199254740995 || c.RelayGapNotices != 1 {
		t.Fatalf("unexpected coverage: %+v", c)
	}
	if c := capture.counts; c.Records != 7 || c.FlowRecords != 1 || c.CoverageEvents != 6 || c.MissingTransport != 1 {
		t.Fatalf("unexpected notice and transport counts: %+v", c)
	}
}

func TestHubbleExporterEvents(t *testing.T) {
	const flow = `{"flow":{"source":{"namespace":"demo","pod_name":"client"},"IP":{"destination":"192.0.2.2"},"verdict":"FORWARDED","l4":{"TCP":{"destination_port":80}}}}`
	const agent = `{"agent_event":{"type":"POLICY_UPDATED","policy_update":{"labels":["private-agent-event"]}}}`
	const debug = `{"debugEvent":{"type":"DBG_GENERIC","message":"private-debug-event"}}`
	raw := strings.Join([]string{agent, flow, debug}, "\n")
	capture, err := parseFlows(t.Context(), []byte(raw), true)
	if err != nil || capture.counts != (FlowRecordCounts{Records: 3, FlowRecords: 1, FlowGroups: 1, MissingTimestamp: 1, ExporterEventsIgnored: 2}) ||
		capture.coverage != nil || len(capture.flows) != 1 || capture.flows[0].DestinationPort != 80 {
		t.Fatalf("unexpected exported capture: %+v (%v)", capture, err)
	}
	for _, bad := range []string{
		`{"agentEvent":"private-invalid-event"}`,
		`{"agent_event":{},"debug_event":{}}`,
		`{"debugEvent":{},"flow":{}}`,
		`{"debugEvent":{},"lost_events":{}}`,
	} {
		if _, err := parseFlows(t.Context(), []byte(raw+"\n"+bad), true); err == nil ||
			!strings.Contains(err.Error(), "invalid Hubble exporter event at line 4") ||
			!strings.Contains(err.Error(), "1 flow records processed, 0 reply records ignored, 2 exporter events ignored") ||
			strings.Contains(err.Error(), "private-") {
			t.Fatalf("incorrect malformed event diagnostic: %v", err)
		}
	}
}

func TestHubbleParsingErrorsAndCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	const line = `{"source":{"namespace":"demo","pod_name":"client"},"IP":{"destination":"192.0.2.2"},"verdict":"FORWARDED"}` + "\n"
	if _, err := parseFlows(ctx, []byte(line), false); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected cancellation, got %v", err)
	}
	if _, err := parseFlows(context.Background(), []byte(line+"\n"+`{"flow":`), false); err == nil ||
		!strings.Contains(err.Error(), "truncated final Hubble record at line 3 (1 flow records processed, 0 reply records ignored)") {
		t.Fatalf("expected line-specific truncated capture diagnostic, got %v", err)
	}
	if _, err := parseFlows(context.Background(), []byte(line+`{"flow":`+"\n"+line), false); err == nil ||
		!strings.Contains(err.Error(), "invalid flow JSON at line 2") {
		t.Fatalf("invalid middle record was not distinguished from truncation: %v", err)
	}
	if _, err := parseFlows(context.Background(), []byte(line+`{"unrecognized":"private-record-content"}`), false); err == nil ||
		!strings.Contains(err.Error(), "unsupported Hubble flow at line 2 (1 flow records processed") ||
		strings.Contains(err.Error(), "private-record-content") {
		t.Fatalf("unsupported flow diagnostics incomplete or leaked input: %v", err)
	}
	if _, err := parseFlows(context.Background(), []byte(line+`{"lost_events":{"num_events_lost":-1}}`), false); err == nil || !strings.Contains(err.Error(), "coverage event at line 2") {
		t.Fatalf("expected line-specific loss error, got %v", err)
	}
	if _, err := parseFlows(context.Background(), []byte(strings.TrimSuffix(line, "}\n")+`,"time":123}`), false); err == nil ||
		!strings.Contains(err.Error(), "invalid flow timestamp at line 1") {
		t.Fatalf("invalid timestamp type was treated as missing: %v", err)
	}
	const overflow = `{"lost_events":{"num_events_lost":"18446744073709551615"}}` + "\n" + `{"lost_events":{"num_events_lost":"1"}}`
	if _, err := parseFlows(context.Background(), []byte(overflow), false); err == nil || !strings.Contains(err.Error(), "reported loss total exceeds uint64") {
		t.Fatalf("expected overflow error, got %v", err)
	}
	if _, err := parseFlows(context.Background(), []byte(strings.Repeat(line, 10001)), false); err == nil || !strings.Contains(err.Error(), "flow record limit exceeded") {
		t.Fatalf("expected record limit error, got %v", err)
	}
}

func TestHubbleRecordOrderDoesNotChangeGroups(t *testing.T) {
	const first = `{"IP":{"source":"192.0.2.1","destination":"192.0.2.2"},"verdict":"FORWARDED","time":"2026-11-24T00:00:00Z"}`
	const later = `{"IP":{"source":"192.0.2.1","destination":"192.0.2.2"},"verdict":"FORWARDED","time":"2026-11-24T09:00:00.000000001+09:00"}`
	const missing = `{"IP":{"source":"192.0.2.1","destination":"192.0.2.2"},"verdict":"FORWARDED"}`
	forward, err := parseFlows(context.Background(), []byte(first+"\n"+later+"\n"+first+"\n"+missing), true)
	if err != nil {
		t.Fatal(err)
	}
	reverse, err := parseFlows(context.Background(), []byte(missing+"\n"+later+"\n"+first+"\n"+first), true)
	if err != nil || !slices.Equal(forward.flows, reverse.flows) || forward.counts != reverse.counts ||
		forward.counts.FlowRecords != 4 || forward.counts.FlowGroups != 1 || forward.counts.MissingTimestamp != 1 ||
		forward.flows[0].Count != 4 || forward.flows[0].TimestampedRecords != 3 ||
		forward.flows[0].First != "2026-11-24T00:00:00Z" || forward.flows[0].Last != "2026-11-24T00:00:00.000000001Z" {
		t.Fatalf("reordered source data changed grouped observations: %+v and %+v (%v)", forward, reverse, err)
	}
}

func TestSummarizeObservedVerdictsOrdersDifferentGroups(t *testing.T) {
	got := SummarizeObservedVerdicts([]Flow{
		{Verdict: "FORWARDED", Count: 2, TimestampedRecords: 1, First: "2026-11-25T00:00:00.008Z", Last: "2026-11-25T00:00:00.008Z"},
		{Verdict: "FORWARDED", Count: 1, TimestampedRecords: 1, First: "2026-11-25T00:00:00Z", Last: "2026-11-25T00:00:00Z"},
		{Verdict: "DROPPED", Count: 1},
		{Verdict: "ERROR", Count: 4},
	})
	if got == nil || got.Forwarded == nil || got.Dropped == nil {
		t.Fatalf("missing observation summaries: %+v", got)
	}
	if want := (ObservedInterval{Records: 3, TimestampedRecords: 2,
		FirstObserved: "2026-11-25T00:00:00Z", LastObserved: "2026-11-25T00:00:00.008Z"}); *got.Forwarded != want {
		t.Fatalf("unexpected forwarding interval: %+v", got.Forwarded)
	}
	if *got.Dropped != (ObservedInterval{Records: 1}) {
		t.Fatalf("untimed drop was not retained: %+v", got.Dropped)
	}
}

func TestHubbleCountsOnlyValidUUIDsOnRetainedFlows(t *testing.T) {
	const flow = `"IP":{"source":"192.0.2.1","destination":"192.0.2.2"},"verdict":"FORWARDED","l4":{"UDP":{"destination_port":53}}`
	const id = "e1dca3ab-76d1-4c74-87c2-05502d3e64cc"
	lines := []string{
		`{"flow":{` + flow + `,"uuid":"` + id + `"}}`,
		`{` + flow + `,"uuid":"` + strings.ToUpper(id) + `"}`,
		`{` + flow + `,"uuid":"00000000-0000-0000-0000-000000000000"}`,
		`{` + flow + `,"uuid":"unusable-id"}`,
		`{` + flow + `}`,
		`{` + flow + `,"uuid":"` + id + `","is_reply":true}`,
	}
	got, err := parseFlows(t.Context(), []byte(strings.Join(lines, "\n")), true)
	if err != nil || got.counts.RecordsWithUUID != 2 || got.counts.RepeatedUUIDRecords != 1 ||
		got.counts.FlowRecords != 5 || got.counts.FlowGroups != 1 || got.counts.ReplyRecordsIgnored != 1 || got.flows[0].Count != 5 {
		t.Fatalf("UUID accounting changed retained capture data: %+v (%v)", got, err)
	}
}
