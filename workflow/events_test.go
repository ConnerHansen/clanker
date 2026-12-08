package workflow

import (
	"context"
	"testing"
)

func TestEventsEmittedForSequence(t *testing.T) {
	// Workflow: echo a -> echo b
	wf := &Workflow{
		ID:          "ev",
		AutoApprove: true,
		Root: &Node{Type: NodeSequence, Children: []*Node{
			{Type: NodeState, ID: "a", Kind: KindArgv, Command: []string{"bash", "-c", "echo a"}, Env: []string{"PATH=/usr/bin:/bin"}},
			{Type: NodeState, ID: "b", Kind: KindArgv, Command: []string{"bash", "-c", "echo b"}, Env: []string{"PATH=/usr/bin:/bin"}},
		}},
	}
	sink := &SliceSink{}
	// Auto-approve bypasses launch gate; resolver is nil so RunWithEventSink's
	// launch gate path is skipped — call the loop directly.
	rc := newRunContext(wf)
	rc.Sink = sink
	res := execute(context.Background(), rc, wf.Root, 0)
	if res.Status != "ok" {
		t.Fatalf("expected ok, got %q", res.Status)
	}
	// Collect the events of interest.
	var states int
	for _, ev := range sink.Events {
		switch ev.Kind {
		case EventStates:
			states++
		}
	}
	if states == 0 {
		t.Fatal("expected workflow_states events")
	}
	// Each state should have emitted a running and a done/failed event = 4.
	if states < 4 {
		t.Fatalf("expected >= 4 state events, got %d", states)
	}
}

func TestEventsEmittedOnFailure(t *testing.T) {
	wf := &Workflow{
		ID:          "ev-fail",
		AutoApprove: true,
		Root: &Node{Type: NodeSequence, Children: []*Node{
			{Type: NodeState, ID: "a", Kind: KindArgv, Command: []string{"bash", "-c", "exit 1"}, Env: []string{"PATH=/usr/bin:/bin"}},
		}},
	}
	sink := &SliceSink{}
	rc := newRunContext(wf)
	rc.Sink = sink
	res := execute(context.Background(), rc, wf.Root, 0)
	if res.Status != "failed" {
		t.Fatalf("expected failed, got %q", res.Status)
	}
	var failed int
	for _, ev := range sink.Events {
		if ev.Kind == EventFailed {
			failed++
		}
	}
	if failed == 0 {
		t.Fatal("expected workflow_failed event")
	}
}
