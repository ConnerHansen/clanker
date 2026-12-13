package workflow

import (
	"context"
	"testing"
)

func TestParallelWaitBothOk(t *testing.T) {
	wf := &Workflow{
		ID:         "par-ok",
		AutoApprove: true,
		Root: &Node{
			Type: NodeSequence,
			Children: []*Node{
				{Type: NodeParallel, ID: "p", Name: "P",
					Branches: []*Branch{
						{ID: "b1", Body: &Node{Type: NodeState, ID: "a", Kind: KindArgv, Command: []string{"bash", "-c", "echo a"}, Env: []string{"PATH=/usr/bin:/bin"}}},
						{ID: "b2", Body: &Node{Type: NodeState, ID: "b", Kind: KindArgv, Command: []string{"bash", "-c", "echo b"}, Env: []string{"PATH=/usr/bin:/bin"}}},
					}},
			},
		},
	}
	res := Run(context.Background(), wf)
	if res.Status != "ok" {
		t.Fatalf("expected ok, got %q (err=%q)", res.Status, res.Error)
	}
	if len(res.Results) != 2 {
		t.Fatalf("expected 2 branch results, got %d", len(res.Results))
	}
}

func TestParallelWaitAnyError(t *testing.T) {
	wf := &Workflow{
		ID:         "par-fail",
		AutoApprove: true,
		Root: &Node{
			Type: NodeSequence,
			Children: []*Node{
				{Type: NodeParallel, ID: "p", Name: "P",
					Branches: []*Branch{
						{ID: "b1", Body: &Node{Type: NodeState, ID: "a", Kind: KindArgv, Command: []string{"bash", "-c", "exit 1"}, Env: []string{"PATH=/usr/bin:/bin"}}},
						{ID: "b2", Body: &Node{Type: NodeState, ID: "b", Kind: KindArgv, Command: []string{"bash", "-c", "echo b"}, Env: []string{"PATH=/usr/bin:/bin"}}},
					}},
			},
		},
	}
	res := Run(context.Background(), wf)
	if res.Status != "failed" {
		t.Fatalf("expected failed, got %q", res.Status)
	}
}

func TestParallelWaitAnySuccess(t *testing.T) {
	wf := &Workflow{
		ID:         "par-any",
		AutoApprove: true,
		Root: &Node{
			Type: NodeSequence,
			Children: []*Node{
				{Type: NodeParallel, ID: "p", Outcomes: OutcomeAnySuccess, Name: "P",
					Branches: []*Branch{
						{ID: "b1", Body: &Node{Type: NodeState, ID: "a", Kind: KindArgv, Command: []string{"bash", "-c", "exit 1"}, Env: []string{"PATH=/usr/bin:/bin"}}},
						{ID: "b2", Body: &Node{Type: NodeState, ID: "b", Kind: KindArgv, Command: []string{"bash", "-c", "echo b"}, Env: []string{"PATH=/usr/bin:/bin"}}},
					}},
			},
		},
	}
	res := Run(context.Background(), wf)
	if res.Status != "ok" {
		t.Fatalf("expected ok (any_success), got %q (err=%q)", res.Status, res.Error)
	}
}

func TestParallelRace(t *testing.T) {
	wf := &Workflow{
		ID:         "race",
		AutoApprove: true,
		Root: &Node{
			Type: NodeSequence,
			Children: []*Node{
				{Type: NodeParallel, ID: "p", Join: JoinRace, Name: "P",
					Branches: []*Branch{
						{ID: "b1", Body: &Node{Type: NodeState, ID: "a", Kind: KindArgv, Command: []string{"bash", "-c", "sleep 5; echo a"}, Env: []string{"PATH=/usr/bin:/bin"}}},
						{ID: "b2", Body: &Node{Type: NodeState, ID: "b", Kind: KindArgv, Command: []string{"bash", "-c", "echo b"}, Env: []string{"PATH=/usr/bin:/bin"}}},
					}},
			},
		},
	}
	res := Run(context.Background(), wf)
	if res.Status != "ok" {
		t.Fatalf("expected ok (race winner), got %q (err=%q)", res.Status, res.Error)
	}
}

func TestParallelContinueOnFailure(t *testing.T) {
	// A branch whose only failing state is continue_on_failure concludes.
	wf := &Workflow{
		ID:         "soft",
		AutoApprove: true,
		Root: &Node{
			Type: NodeSequence,
			Children: []*Node{
				{Type: NodeParallel, ID: "p", Name: "P",
					Branches: []*Branch{
						{ID: "b1", Body: &Node{Type: NodeState, ID: "a", Kind: KindArgv, FailureMode: FailureContinueOnFailure,
							Command: []string{"bash", "-c", "exit 7"}, Env: []string{"PATH=/usr/bin:/bin"}}},
						{ID: "b2", Body: &Node{Type: NodeState, ID: "b", Kind: KindArgv, Command: []string{"bash", "-c", "echo b"}, Env: []string{"PATH=/usr/bin:/bin"}}},
					}},
			},
		},
	}
	res := Run(context.Background(), wf)
	if res.Status != "ok" {
		t.Fatalf("expected ok (continue_on_failure branch concludes), got %q (err=%q)", res.Status, res.Error)
	}
}

func TestParallelSequentialAfter(t *testing.T) {
	// A sequence after the parallel runs when the parallel succeeds.
	wf := &Workflow{
		ID:         "after",
		AutoApprove: true,
		Root: &Node{
			Type: NodeSequence,
			Children: []*Node{
				{Type: NodeParallel, ID: "p", Name: "P",
					Branches: []*Branch{
						{ID: "b1", Body: &Node{Type: NodeState, ID: "a", Kind: KindArgv, Command: []string{"bash", "-c", "echo a"}, Env: []string{"PATH=/usr/bin:/bin"}}},
						{ID: "b2", Body: &Node{Type: NodeState, ID: "b", Kind: KindArgv, Command: []string{"bash", "-c", "echo b"}, Env: []string{"PATH=/usr/bin:/bin"}}},
					}},
				{Type: NodeState, ID: "after", Kind: KindArgv, Command: []string{"bash", "-c", "echo after"}, Env: []string{"PATH=/usr/bin:/bin"}},
			},
		},
	}
	res := Run(context.Background(), wf)
	if res.Status != "ok" {
		t.Fatalf("expected ok, got %q (err=%q)", res.Status, res.Error)
	}
	out, _ := res.Global["outputs"].(map[string]any)
	if out["after"] == nil {
		t.Fatal("expected 'after' output recorded")
	}
}
