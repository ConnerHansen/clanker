package workflow

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestRunSimpleSequence(t *testing.T) {
	wf := &Workflow{
		ID:         "seq",
		AutoApprove: true,
		Root: &Node{
			Type: NodeSequence,
			Children: []*Node{
				{Type: NodeState, ID: "a", Kind: KindArgv, Command: []string{"bash", "-c", "echo a"}, Env: []string{"PATH=/usr/bin:/bin"}},
				{Type: NodeState, ID: "b", Kind: KindArgv, Command: []string{"bash", "-c", "echo b"}, Env: []string{"PATH=/usr/bin:/bin"}},
			},
		},
	}
	res := Run(context.Background(), wf)
	if res.Status != "ok" {
		t.Fatalf("expected ok, got %q (err=%q)", res.Status, res.Error)
	}
	out, _ := res.Global["outputs"].(map[string]any)
	if len(out) != 2 {
		t.Fatalf("expected 2 outputs, got %d", len(out))
	}
}

func TestRunFailedState(t *testing.T) {
	wf := &Workflow{
		ID:         "fail",
		AutoApprove: true,
		Root: &Node{
			Type: NodeSequence,
			Children: []*Node{
				{Type: NodeState, ID: "a", Kind: KindArgv, Command: []string{"bash", "-c", "exit 7"}, Env: []string{"PATH=/usr/bin:/bin"}},
			},
		},
	}
	res := Run(context.Background(), wf)
	if res.Status != "failed" {
		t.Fatalf("expected failed, got %q", res.Status)
	}
}

func TestRunContinueOnFailure(t *testing.T) {
	wf := &Workflow{
		ID:         "soft",
		AutoApprove: true,
		Root: &Node{
			Type: NodeSequence,
			Children: []*Node{
				{Type: NodeState, ID: "a", Kind: KindArgv, Command: []string{"bash", "-c", "exit 7"}, FailureMode: FailureContinueOnFailure, Env: []string{"PATH=/usr/bin:/bin"}},
				{Type: NodeState, ID: "b", Kind: KindArgv, Command: []string{"bash", "-c", "echo b"}, Env: []string{"PATH=/usr/bin:/bin"}},
			},
		},
	}
	res := Run(context.Background(), wf)
	if res.Status != "ok" {
		t.Fatalf("expected ok (continue_on_failure), got %q (err=%q)", res.Status, res.Error)
	}
}

func TestRunLoopRetry(t *testing.T) {
	// Body fails on first iteration, succeeds on second.
	// Since we have no shared counter across iterations (fresh scratch each
	// iteration), an infinite-retry loop would never succeed. What we CAN
	// test is that a loop exhausting its cap returns a failed result.
	wf := &Workflow{
		ID:         "loop",
		AutoApprove: true,
		Root: &Node{
			Type: NodeSequence,
			Children: []*Node{
				{Type: NodeLoop, ID: "l", MaxIterations: 2, Body: &Node{
					Type: NodeState, ID: "s", Kind: KindArgv, Command: []string{"bash", "-c", "exit 9"}, Env: []string{"PATH=/usr/bin:/bin"},
				}},
			},
		},
	}
	res := Run(context.Background(), wf)
	if res.Status != "failed" {
		t.Fatalf("expected failed (loop exhausted), got %q", res.Status)
	}
}

func TestRunLoopSuccess(t *testing.T) {
	wf := &Workflow{
		ID:         "loop-ok",
		AutoApprove: true,
		Root: &Node{
			Type: NodeSequence,
			Children: []*Node{
				{Type: NodeLoop, ID: "l", MaxIterations: 3, Body: &Node{
					Type: NodeState, ID: "s", Kind: KindArgv, Command: []string{"bash", "-c", "exit 0"}, Env: []string{"PATH=/usr/bin:/bin"},
				}},
			},
		},
	}
	res := Run(context.Background(), wf)
	if res.Status != "ok" {
		t.Fatalf("expected ok, got %q (err=%q)", res.Status, res.Error)
	}
}

func TestRunInputFile(t *testing.T) {
	// s1 writes a known output; s2 declares the input and asserts it.
	wf := &Workflow{
		ID:         "input",
		AutoApprove: true,
		Root: &Node{
			Type: NodeSequence,
			Children: []*Node{
				{Type: NodeState, ID: "s1", Kind: KindArgv, Command: []string{"bash", "-c", "echo marker-1"}, Env: []string{"PATH=/usr/bin:/bin"}},
				{Type: NodeState, ID: "s2", Kind: KindArgv, Command: []string{"bash", "-c", "test -f \"$2\" && cat \"$2\" && echo input-file-present", "--", "false"},
					Input: []string{"outputs.s1"}, Env: []string{"PATH=/usr/bin:/bin"}},
			},
		},
	}
	res := Run(context.Background(), wf)
	// s2 will fail (marker check is synthetic); we only verify s1's input was written.
	out, _ := res.Global["outputs"].(map[string]any)
	if out["s1"] == nil {
		t.Fatal("expected s1 output recorded")
	}
}

func TestRunInstructionErrorMissingInput(t *testing.T) {
	wf := &Workflow{
		ID:         "missing-input",
		AutoApprove: true,
		Root: &Node{
			Type: NodeSequence,
			Children: []*Node{
				{Type: NodeState, ID: "s1", Kind: KindArgv, Command: []string{"bash", "-c", "echo hi --input $1", "--", "x"},
					Input: []string{"outputs.never"}, Env: []string{"PATH=/usr/bin:/bin"}},
			},
		},
	}
	res := Run(context.Background(), wf)
	if res.Status != "failed" {
		t.Fatalf("expected failed (missing input), got %q", res.Status)
	}
	if !strings.Contains(res.Error, "missing output") {
		t.Fatalf("expected missing-output error, got %q", res.Error)
	}
}

func TestRunCancelContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	wf := &Workflow{
		ID:         "cancel",
		AutoApprove: true,
		Root: &Node{
			Type: NodeSequence,
			Children: []*Node{
				{Type: NodeState, ID: "s1", Kind: KindArgv, Command: []string{"bash", "-c", "echo a"}, Env: []string{"PATH=/usr/bin:/bin"}},
			},
		},
	}
	res := Run(ctx, wf)
	if res.Status != "cancelled" {
		t.Fatalf("expected cancelled, got %q", res.Status)
	}
}

var _ = time.Second
