package network

import (
	"context"
	"errors"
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
}

func TestHubbleParsingErrorsAndCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	const line = `{"source":{"namespace":"demo","pod_name":"client"},"IP":{"destination":"192.0.2.2"},"verdict":"FORWARDED"}` + "\n"
	if _, err := parseFlows(ctx, []byte(line), false); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected cancellation, got %v", err)
	}
	if _, err := parseFlows(context.Background(), []byte(line+`{"flow":`), false); err == nil || !strings.Contains(err.Error(), "invalid flow JSON at line 2") {
		t.Fatalf("expected line-specific invalid JSON, got %v", err)
	}
	if _, err := parseFlows(context.Background(), []byte(line+`{"lost_events":{"num_events_lost":-1}}`), false); err == nil || !strings.Contains(err.Error(), "coverage event at line 2") {
		t.Fatalf("expected line-specific loss error, got %v", err)
	}
	const overflow = `{"lost_events":{"num_events_lost":"18446744073709551615"}}` + "\n" + `{"lost_events":{"num_events_lost":"1"}}`
	if _, err := parseFlows(context.Background(), []byte(overflow), false); err == nil || !strings.Contains(err.Error(), "reported loss total exceeds uint64") {
		t.Fatalf("expected overflow error, got %v", err)
	}
	if _, err := parseFlows(context.Background(), []byte(strings.Repeat(line, 10001)), false); err == nil || !strings.Contains(err.Error(), "flow record limit exceeded") {
		t.Fatalf("expected record limit error, got %v", err)
	}
}
