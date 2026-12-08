package workflow

import (
	"context"
	"fmt"
	"strings"
)

// PermissionRequest is the permission payload for a gate state (yes/no).
// Viewport carries the optional content payload (mermaid doc for launch,
// gate prompt body for gates) so the UI can open an alt viewport.
type PermissionRequest struct {
	ID       string
	Prompt   string
	Kind     string // "launch" | "gate"
	Viewport *PermissionViewport
}

// PermissionViewport carries the optional content payload a gate (or launch)
// request can carry for display in the UI's alt viewport. Kind names what the
// content is ("mermaid" | "script" | "diff"). An absent/nil Viewport means the
// request has no display content.
type PermissionViewport struct {
	Kind    string
	Title   string
	Content string
}

// AskRequest is the ask payload for a gate state.
type AskRequest struct {
	ID       string
	Prompt   string
	Questions []GateQuestion
}

// AskAnswer is the resolved answer set from a gate-ask.
type AskAnswer struct {
	Answers map[string]any // question id -> value
}

// GateResolver is the interface the workflow runtime uses to present gate
// prompts to the user. Implementations are owned by the harness (the TUI /
// Wails UI / subagent relay) and injected into Run.
type GateResolver interface {
	// Permission blocks until the user approves or denies.
	Permission(ctx context.Context, req PermissionRequest) (bool, error)
	// Ask blocks until the user answers or cancels.
	Ask(ctx context.Context, req AskRequest) (*AskAnswer, error)
}

// LaunchGate presents the workflow document to the user for approval. If
// wf.AutoApprove is set, returns (true, nil) immediately.
func LaunchGate(ctx context.Context, wf *Workflow, resolver GateResolver, mermaid string) (bool, error) {
	if wf.AutoApprove {
		return true, nil
	}
	if resolver == nil {
		return false, fmt.Errorf("workflow requires launch approval but no gate resolver is configured (set auto_approve: true in the doc to skip)")
	}
	req := PermissionRequest{
		ID:     "launch-" + wf.ID,
		Prompt: fmt.Sprintf("Launch workflow %q — approve to run?", wf.Name),
		Kind:   "launch",
	}
	if mermaid != "" {
		req.Viewport = &PermissionViewport{Kind: "mermaid", Title: "Workflow diagram", Content: mermaid}
	}
	return resolver.Permission(ctx, req)
}

// runGatePermission handles a permission gate state. Returns (ok, error):
// ok=true means approved (branch continues), ok=false means denied/cancelled.
func runGatePermission(ctx context.Context, rc *RunContext, n *Node, resolver GateResolver) (bool, error) {
	if resolver == nil {
		return false, fmt.Errorf("gate %q (permission) requires a gate resolver", nodeID(n))
	}
	req := PermissionRequest{
		ID:     "gate-" + nodeID(n),
		Prompt: n.Prompt,
		Kind:   "gate",
	}
	if req.Prompt == "" {
		req.Prompt = fmt.Sprintf("Approve %q?", nodeID(n))
	}
	return resolver.Permission(ctx, req)
}

// runGateAsk handles an ask gate state. Dynamic options come from earlier
// state outputs (questions carry OptionsFrom refs). The resolved answers
// are recorded in the global outputs as outputs.<state_id>.
func runGateAsk(ctx context.Context, rc *RunContext, n *Node, resolver GateResolver) (*AskAnswer, error) {
	if resolver == nil {
		return nil, fmt.Errorf("gate %q (ask) requires a gate resolver", nodeID(n))
	}
	questions := make([]GateQuestion, 0, len(n.Questions))
	for _, q := range n.Questions {
		qc := q
		// Resolve OptionsFrom: pull dynamic options from earlier outputs.
		if len(q.OptionsFrom) > 0 {
			var values []string
			for _, ref := range q.OptionsFrom {
				v, ok := rc.outputs()[strings.TrimPrefix(ref, "outputs.")]
				if !ok {
					return nil, fmt.Errorf("question %q: options_from %q references missing output", q.ID, ref)
				}
				values = append(values, stringifyOptions(v)...)
			}
			qc.Options = append(qc.Options, values...)
		}
		questions = append(questions, qc)
	}
	req := AskRequest{
		ID:       "gate-" + nodeID(n),
		Prompt:   n.Prompt,
		Questions: questions,
	}
	ans, err := resolver.Ask(ctx, req)
	if err != nil {
		return nil, err
	}
	if ans == nil {
		return &AskAnswer{Answers: map[string]any{}}, nil
	}
	// Record the answer as the state output.
	rc.mu.Lock()
	outputs, _ := rc.Global["outputs"].(map[string]any)
	if outputs == nil {
		outputs = map[string]any{}
		rc.Global["outputs"] = outputs
	}
	outputs[nodeID(n)] = map[string]any{
		"status":  "ok",
		"answers": ans.Answers,
	}
	rc.mu.Unlock()
	return ans, nil
}

// stringifyOptions flattens an output's value into a slice of option labels.
func stringifyOptions(v any) []string {
	switch x := v.(type) {
	case []any:
		out := make([]string, 0, len(x))
		for _, y := range x {
			out = append(out, fmt.Sprintf("%v", y))
		}
		return out
	case []string:
		return x
	case map[string]any:
		// An object result: emit the keys as options.
		out := make([]string, 0, len(x))
		for k := range x {
			out = append(out, fmt.Sprintf("%v", k))
		}
		return out
	case string:
		// A string output is one option.
		return []string{x}
	default:
		return []string{fmt.Sprintf("%v", v)}
	}
}
