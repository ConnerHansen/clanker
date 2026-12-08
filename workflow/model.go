package workflow

import (
	"context"
	"fmt"
	"time"
)

// ModelExecutor is the harness-side hook for executing a blocking
// sub-agent-style model call. Implemented by the harness (the agent
// package) and injected into RunWithResolver or shared via the RunContext.
//
// It MUST be goroutine-safe; the workflow may run multiple model states
// in parallel across branches.
type ModelExecutor interface {
	// Run blocks until the model finishes or is cancelled. Returns a
	// model-shaped record suitable for recording as outputs.<state_id>.
	Run(ctx context.Context, req ModelRequest) (*ModelRecord, error)
}

// ModelRequest describes one blocking model state.
type ModelRequest struct {
	StateID       string
	Name          string
	Model         string  // "inherit" (default) or explicit id or profile name
	Task          string  // the prompt to run
	DisallowedTools []string
	Timeout       time.Duration
}

// ModelRecord is the model state's structured output.
type ModelRecord struct {
	Text     string
	Usage    map[string]any
	ToolCalls []map[string]any
}

// executeModel runs a model state via the injected ModelExecutor. If none
// is configured, fails closed.
func executeModel(ctx context.Context, rc *RunContext, n *Node) *internalResult {
	timeout := time.Duration(n.TimeoutMs) * time.Millisecond
	if timeout <= 0 {
		timeout = 10 * time.Minute
	}
	if rc.ModelExecutor == nil {
		return &internalResult{Status: "failed", Error: fmt.Sprintf("model state %q: no ModelExecutor configured", nodeID(n))}
	}
	// Task comes from the state's Prompt or the workflow description. The
	// model state is a blocking sub-agent; the doc declares the task statically.
	task := n.Prompt
	if task == "" {
		// Fall back to a generic instruction.
		task = fmt.Sprintf("Perform the task described by state %q", nodeID(n))
	}
	req := ModelRequest{
		StateID:         nodeID(n),
		Name:            n.Name,
		Model:           n.Model,
		Task:            task,
		DisallowedTools: n.DisallowedTools,
		Timeout:         timeout,
	}
	if n.Profile != "" {
		// Profile mode: pass through as a named profile reference. The
		// harness resolves it.
		req.Model = n.Profile
	}
	rec, err := rc.ModelExecutor.Run(ctx, req)
	if err != nil {
		return &internalResult{Status: "failed", Error: err.Error()}
	}
	// Record as output for the state.
	rc.mu.Lock()
	outputs, _ := rc.Global["outputs"].(map[string]any)
	if outputs == nil {
		outputs = map[string]any{}
		rc.Global["outputs"] = outputs
	}
	outputs[nodeID(n)] = map[string]any{
		"status":    "ok",
		"text":      rec.Text,
		"usage":     rec.Usage,
		"tool_calls": rec.ToolCalls,
	}
	rc.mu.Unlock()
	return &internalResult{Status: "ok"}
}
