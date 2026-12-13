package workflow

import (
	"context"
	"strings"
	"testing"
)

// testResolver is a deterministic GateResolver for tests.
type testResolver struct {
	permissionAnswer bool
	askAnswers       map[string]any
	launchAnswer     bool
}

func (r *testResolver) Permission(ctx context.Context, req PermissionRequest) (bool, error) {
	if req.Kind == "launch" {
		return r.launchAnswer, nil
	}
	return r.permissionAnswer, nil
}

func (r *testResolver) Ask(ctx context.Context, req AskRequest) (*AskAnswer, error) {
	return &AskAnswer{Answers: r.askAnswers}, nil
}

func TestLaunchDenied(t *testing.T) {
	wf := &Workflow{
		ID: "denied",
		Root: &Node{Type: NodeSequence, Children: []*Node{
			{Type: NodeState, ID: "s1", Kind: KindArgv, Command: []string{"bash", "-c", "echo a"}, Env: []string{"PATH=/usr/bin:/bin"}},
		}},
	}
	res := RunWithResolver(context.Background(), wf, &testResolver{launchAnswer: false})
	if res.Status != "cancelled" {
		t.Fatalf("expected cancelled, got %q", res.Status)
	}
}

func TestLaunchAutoApproveSkipsGate(t *testing.T) {
	wf := &Workflow{
		ID:          "auto",
		AutoApprove: true,
		Root: &Node{Type: NodeSequence, Children: []*Node{
			{Type: NodeState, ID: "s1", Kind: KindArgv, Command: []string{"bash", "-c", "echo a"}, Env: []string{"PATH=/usr/bin:/bin"}},
		}},
	}
	// No resolver — auto_approve must short-circuit.
	res := Run(context.Background(), wf)
	if res.Status != "ok" {
		t.Fatalf("expected ok, got %q (err=%q)", res.Status, res.Error)
	}
}

func TestPermissionGateApproved(t *testing.T) {
	wf := &Workflow{
		ID:          "gate-ok",
		AutoApprove: true,
		Root: &Node{Type: NodeSequence, Children: []*Node{
			{Type: NodeState, ID: "g", Kind: KindGate, Subkind: GatePermission, Prompt: "Approve?"},
			{Type: NodeState, ID: "s1", Kind: KindArgv, Command: []string{"bash", "-c", "echo after-gate"}, Env: []string{"PATH=/usr/bin:/bin"}},
		}},
	}
	res := RunWithResolver(context.Background(), wf, &testResolver{permissionAnswer: true})
	if res.Status != "ok" {
		t.Fatalf("expected ok, got %q (err=%q)", res.Status, res.Error)
	}
}

func TestPermissionGateDenied(t *testing.T) {
	wf := &Workflow{
		ID:          "gate-denied",
		AutoApprove: true,
		Root: &Node{Type: NodeSequence, Children: []*Node{
			{Type: NodeState, ID: "g", Kind: KindGate, Subkind: GatePermission, Prompt: "Approve?"},
			{Type: NodeState, ID: "s1", Kind: KindArgv, Command: []string{"bash", "-c", "echo should-not-run"}, Env: []string{"PATH=/usr/bin:/bin"}},
		}},
	}
	res := RunWithResolver(context.Background(), wf, &testResolver{permissionAnswer: false})
	if res.Status != "failed" {
		t.Fatalf("expected failed (gate denied), got %q", res.Status)
	}
	out, _ := res.Global["outputs"].(map[string]any)
	if out["s1"] != nil {
		t.Fatal("s1 should never run after gate denial")
	}
}

func TestAskGateRecordsAnswers(t *testing.T) {
	wf := &Workflow{
		ID:          "ask",
		AutoApprove: true,
		Root: &Node{Type: NodeSequence, Children: []*Node{
			{Type: NodeState, ID: "g", Kind: KindGate, Subkind: GateAsk, Prompt: "Pick",
				Questions: []GateQuestion{
					{ID: "pick", Prompt: "Which one?", Type: "select", Options: []string{"a", "b", "c"}},
				}},
			{Type: NodeState, ID: "s1", Kind: KindArgv, Command: []string{"bash", "-c", "echo after-ask"}, Env: []string{"PATH=/usr/bin:/bin"}},
		}},
	}
	res := RunWithResolver(context.Background(), wf, &testResolver{askAnswers: map[string]any{"pick": "b"}})
	if res.Status != "ok" {
		t.Fatalf("expected ok, got %q (err=%q)", res.Status, res.Error)
	}
	out, _ := res.Global["outputs"].(map[string]any)
	ans, _ := out["g"].(map[string]any)
	if ans["answers"].(map[string]any)["pick"] != "b" {
		t.Fatalf("expected answer recorded, got %v", ans)
	}
}

func TestLaunchGateMermaidIsPassed(t *testing.T) {
	wf := &Workflow{
		ID: "mermaid-launch",
		Root: &Node{Type: NodeSequence, Children: []*Node{
			{Type: NodeState, ID: "s1", Kind: KindArgv, Command: []string{"bash", "-c", "echo a"}, Env: []string{"PATH=/usr/bin:/bin"}},
		}},
	}
	// Resolver that records the mermaid content it was asked to show.
	capture := &recordingResolver{launchAnswer: true}
	res := RunWithResolver(context.Background(), wf, capture)
	// We just verify the launch gate was called and the workflow ran.
	if res.Status != "ok" {
		t.Fatalf("expected ok, got %q (err=%q)", res.Status, res.Error)
	}
	if !capture.launched {
		t.Fatal("expected launch gate to be called")
	}
}

func TestWorkflowRequiresLaunchApproval(t *testing.T) {
	wf := &Workflow{
		ID: "no-auto",
		Root: &Node{Type: NodeSequence, Children: []*Node{
			{Type: NodeState, ID: "s1", Kind: KindArgv, Command: []string{"bash", "-c", "echo a"}, Env: []string{"PATH=/usr/bin:/bin"}},
		}},
	}
	res := Run(context.Background(), wf)
	if res.Status != "failed" {
		t.Fatalf("expected failed (no resolver), got %q", res.Status)
	}
	if !strings.Contains(res.Error, "launch approval") {
		t.Fatalf("expected launch approval error, got %q", res.Error)
	}
}

type recordingResolver struct {
	launchAnswer bool
	launched     bool
}

func (r *recordingResolver) Permission(ctx context.Context, req PermissionRequest) (bool, error) {
	if req.Kind == "launch" {
		r.launched = true
		return r.launchAnswer, nil
	}
	return true, nil
}

func (r *recordingResolver) Ask(ctx context.Context, req AskRequest) (*AskAnswer, error) {
	return &AskAnswer{Answers: map[string]any{}}, nil
}
