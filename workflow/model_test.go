package workflow

import (
	"context"
	"strings"
	"testing"
)

func TestModelStateMissingExecutor(t *testing.T) {
	wf := &Workflow{
		ID:          "model",
		AutoApprove: true,
		Root: &Node{Type: NodeSequence, Children: []*Node{
			{Type: NodeState, ID: "m", Kind: KindModel, Prompt: "do the thing"},
		}},
	}
	res := Run(context.Background(), wf)
	if res.Status != "failed" {
		t.Fatalf("expected failed, got %q", res.Status)
	}
	if !strings.Contains(res.Error, "no ModelExecutor") {
		t.Fatalf("expected no-executor error, got %q", res.Error)
	}
}

type testModelExecutor struct {
	text string
	err  error
}

func (t *testModelExecutor) Run(ctx context.Context, req ModelRequest) (*ModelRecord, error) {
	if t.err != nil {
		return nil, t.err
	}
	return &ModelRecord{Text: t.text, Usage: map[string]any{"tokens": 42}}, nil
}

func TestModelStateWithExecutor(t *testing.T) {
	wf := &Workflow{
		ID:          "model-ok",
		AutoApprove: true,
		Root: &Node{Type: NodeSequence, Children: []*Node{
			{Type: NodeState, ID: "m", Kind: KindModel, Prompt: "say hi"},
		}},
	}
	res := RunWithModel(context.Background(), wf, nil, &testModelExecutor{text: "hi"})
	if res.Status != "ok" {
		t.Fatalf("expected ok, got %q (err=%q)", res.Status, res.Error)
	}
	out, _ := res.Global["outputs"].(map[string]any)
	m, _ := out["m"].(map[string]any)
	if m["text"] != "hi" {
		t.Fatalf("expected text 'hi', got %v", m)
	}
}

func TestModelStateFailureRoutes(t *testing.T) {
	wf := &Workflow{
		ID:          "model-fail",
		AutoApprove: true,
		Root: &Node{Type: NodeSequence, Children: []*Node{
			{Type: NodeState, ID: "m", Kind: KindModel, Prompt: "boom"},
		}},
	}
	res := RunWithModel(context.Background(), wf, nil, &testModelExecutor{err: context.DeadlineExceeded})
	if res.Status != "failed" {
		t.Fatalf("expected failed, got %q", res.Status)
	}
}

func TestModelStateProfilePassthrough(t *testing.T) {
	wf := &Workflow{
		ID:          "model-profile",
		AutoApprove: true,
		Root: &Node{Type: NodeSequence, Children: []*Node{
			{Type: NodeState, ID: "m", Kind: KindModel, Profile: "fast-agent", Prompt: "do"},
		}},
	}
	res := RunWithModel(context.Background(), wf, nil, &testModelExecutor{text: "done"})
	if res.Status != "ok" {
		t.Fatalf("expected ok, got %q (err=%q)", res.Status, res.Error)
	}
}
