package tui

import (
	"testing"
	"time"

	"clankerv2/workflow"
)

// makeWorkflowModel builds a Model with just enough for feed dispatch.
func makeWorkflowModel() *Model {
	return &Model{
		ResponseChan: make(chan any, 16),
	}
}

func TestWorkflowFeedLifecycle(t *testing.T) {
	m := makeWorkflowModel()

	start := workflow.WorkflowEvent{
		Kind:      workflow.EventStarted,
		Workflow:  "wf1",
		Timestamp: time.Now(),
		Payload:   workflow.StartedPayload{ID: "wf1", Name: "Release"},
	}
	m.handleWorkflowEvent(start)
	if len(m.workflowFeeds) != 1 {
		t.Fatalf("expected 1 feed, got %d", len(m.workflowFeeds))
	}
	f := m.workflowFeeds[0]
	if f.name != "Release" || f.status != "running" {
		t.Fatalf("feed = %+v, want name=Release status=running", f)
	}

	states := workflow.WorkflowEvent{
		Kind:      workflow.EventStates,
		Workflow:  "wf1",
		Timestamp: time.Now(),
		Payload: workflow.StatesPayload{States: []workflow.StateStatus{
			{StateID: "a", Status: "running", Kind: "argv", InstanceID: "a.1"},
			{StateID: "b", Status: "pending", Kind: "gate", InstanceID: "b.1"},
		}},
	}
	m.handleWorkflowEvent(states)
	if len(f.states) != 2 {
		t.Fatalf("expected 2 state chips, got %d", len(f.states))
	}
	if f.states[0].Status != "running" || f.states[0].Kind != "argv" {
		t.Fatalf("state chip = %+v", f.states[0])
	}

	// A second snapshot with an extra done state replaces the list (snapshot
	// semantics, not merge).
	states2 := workflow.WorkflowEvent{
		Kind:      workflow.EventStates,
		Workflow:  "wf1",
		Timestamp: time.Now(),
		Payload: workflow.StatesPayload{States: []workflow.StateStatus{
			{StateID: "a", Status: "done", Kind: "argv", InstanceID: "a.1", DurationMs: 5},
			{StateID: "b", Status: "running", Kind: "gate", InstanceID: "b.1"},
		}},
	}
	m.handleWorkflowEvent(states2)
	if len(f.states) != 2 || f.states[0].Status != "done" {
		t.Fatalf("snapshot replace failed: %+v", f.states)
	}

	// Terminal: finished with status ok -> done, states cleared.
	finish := workflow.WorkflowEvent{
		Kind:      workflow.EventFinished,
		Workflow:  "wf1",
		Timestamp: time.Now(),
		Payload:   workflow.FinishedPayload{Status: "ok", DurationMs: 12},
	}
	m.handleWorkflowEvent(finish)
	if f.status != "done" {
		t.Fatalf("feed status = %q, want done", f.status)
	}
	if len(f.states) != 0 {
		t.Fatalf("expected states cleared on finish, got %d", len(f.states))
	}
	if !f.isTerminal() {
		t.Fatalf("expected terminal status for %q", f.status)
	}
}

func TestWorkflowFeedFinishedFailure(t *testing.T) {
	m := makeWorkflowModel()
	start := workflow.WorkflowEvent{
		Kind:      workflow.EventStarted,
		Workflow:  "wf2",
		Timestamp: time.Now(),
		Payload:   workflow.StartedPayload{ID: "wf2", Name: "Test"},
	}
	m.handleWorkflowEvent(start)
	finish := workflow.WorkflowEvent{
		Kind:      workflow.EventFinished,
		Workflow:  "wf2",
		Timestamp: time.Now(),
		Payload:   workflow.FinishedPayload{Status: "failed", Error: "boom"},
	}
	m.handleWorkflowEvent(finish)
	if m.workflowFeeds[0].status != "failed" {
		t.Fatalf("feed status = %q, want failed", m.workflowFeeds[0].status)
	}
}

func TestWorkflowFeedPruneKeepsActive(t *testing.T) {
	m := makeWorkflowModel()
	m.workflowFeeds = []*workflowFeed{
		{id: "a", status: "running", startedAt: time.Now(), createdAt: time.Now()},
		{id: "b", status: "done", endedAt: time.Now(), startedAt: time.Now().Add(-time.Hour), createdAt: time.Now()},
		{id: "c", status: "done", endedAt: time.Now().Add(-time.Hour), startedAt: time.Now().Add(-2 * time.Hour), createdAt: time.Now()},
	}
	// Prune drops the terminal feed past the linger window; keeps active and the
	// recently-finished one.
	m.pruneWorkflowFeeds()
	kept := make(map[string]bool, len(m.workflowFeeds))
	for _, f := range m.workflowFeeds {
		kept[f.id] = true
	}
	if !kept["a"] || !kept["b"] {
		t.Errorf("expected a and b to survive prune, got %v", kept)
	}
	if kept["c"] {
		t.Errorf("expected terminal feed c to be dropped")
	}
}
