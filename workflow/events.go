package workflow

import (
	"encoding/json"
	"time"
)

// EventKind names the events emitted during a workflow run. They are
// delivered to a sink (the UI channel) — the UI subscribes once and renders.
type EventKind string

const (
	EventStarted  EventKind = "workflow_started"
	EventStates   EventKind = "workflow_states"
	EventGate     EventKind = "workflow_gate_requested"
	EventLog      EventKind = "workflow_log"
	EventData     EventKind = "workflow_data"
	EventFailed   EventKind = "workflow_failed"
	EventFinished EventKind = "workflow_finished"
)

// WorkflowEvent is the envelope for every event on the channel.
type WorkflowEvent struct {
	Kind      EventKind `json:"kind"`
	Workflow  string    `json:"workflow_id"`
	Timestamp time.Time `json:"timestamp"`
	Payload   any       `json:"payload,omitempty"`
}

// StatesPayload is the per-state status snapshot — the UI's primary view.
// Emitted on every status change and once more with an empty list on
// completion.
type StatesPayload struct {
	States []StateStatus `json:"states"`
}

// StateStatus is one state's live entry.
type StateStatus struct {
	StateID    string `json:"state_id"`
	BranchID   string `json:"branch_id,omitempty"`
	InstanceID string `json:"instance_id,omitempty"`
	Status     string `json:"status"` // "pending" | "running" | "done" | "failed" | "skipped"
	Kind       string `json:"kind,omitempty"`
	DurationMs int64  `json:"duration_ms,omitempty"`
}

// GatePayload is emitted when a gate requests the user.
type GatePayload struct {
	GateID   string `json:"gate_id"`
	Subkind  string `json:"subkind"` // "permission" | "ask"
	Prompt   string `json:"prompt"`
	BranchID string `json:"branch_id,omitempty"`
}

// LogPayload is a log line inside a state.
type LogPayload struct {
	StateID  string `json:"state_id,omitempty"`
	BranchID string `json:"branch_id,omitempty"`
	Message  string `json:"message"`
}

// DataPayload is a data line inside a state (JSON-encoded).
type DataPayload struct {
	StateID  string `json:"state_id,omitempty"`
	BranchID string `json:"branch_id,omitempty"`
	Data     any    `json:"data"`
}

// FailedPayload describes an unrecoverable failure.
type FailedPayload struct {
	StateID string `json:"state_id,omitempty"`
	Error   string `json:"error"`
}

// StartedPayload describes a launch.
type StartedPayload struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// FinishedPayload summarises the terminal state.
type FinishedPayload struct {
	Status  string `json:"status"`
	Error   string `json:"error,omitempty"`
	DurationMs int64 `json:"duration_ms"`
}

// Sink is the UI-side event channel. Implementations are goroutine-safe.
type Sink interface {
	Emit(ev WorkflowEvent)
}

// NopSink drops every event. Used by tests and by the non-interactive path.
type NopSink struct{}

func (NopSink) Emit(ev WorkflowEvent) {}

// SliceSink accumulates events — useful for tests that assert on a
// workflow's full event stream.
type SliceSink struct {
	Events []WorkflowEvent
}

func (s *SliceSink) Emit(ev WorkflowEvent) { s.Events = append(s.Events, ev) }

// MarshalJSON renders the event as compact JSON (kept as a string to avoid
// recursion through interface types).
func (e WorkflowEvent) MarshalJSON() ([]byte, error) {
	type plain WorkflowEvent
	return json.Marshal(plain(e))
}

func fmtEvent(kind EventKind, workflowID string, payload any) WorkflowEvent {
	return WorkflowEvent{Kind: kind, Workflow: workflowID, Timestamp: time.Now(), Payload: payload}
}
