package workflow

import (
	"strings"
	"testing"
)

func TestMermaidHeaderBlock(t *testing.T) {
	wf := &Workflow{ID: "x", Root: &Node{Type: NodeSequence, Children: []*Node{
		{Type: NodeState, ID: "s1", Name: "S1", Kind: KindArgv, Command: []string{"true"}},
	}}}
	got := Mermaid(wf)
	for _, want := range []string{"---", "config:", "layout: grid", "flowchart TB", "start"} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in output:\n%s", want, got)
		}
	}
}

func TestMermaidSimpleSequenceRendersStates(t *testing.T) {
	wf := &Workflow{ID: "x", Root: &Node{Type: NodeSequence, Children: []*Node{
		{Type: NodeState, ID: "s1", Name: "Build", Kind: KindArgv, Command: []string{"true"}},
		{Type: NodeState, ID: "s2", Name: "Test", Kind: KindArgv, Command: []string{"true"}},
	}}}
	got := Mermaid(wf)
	if !strings.Contains(got, "s1") || !strings.Contains(got, "s2") {
		t.Fatalf("missing states in output:\n%s", got)
	}
	if !strings.Contains(got, "s1 --> s2") {
		t.Fatalf("missing s1-->s2 edge:\n%s", got)
	}
}

func TestMermaidParallelRendersForkAndJoin(t *testing.T) {
	wf := &Workflow{ID: "x", Root: &Node{Type: NodeSequence, Children: []*Node{
		{Type: NodeParallel, ID: "p", Name: "P",
			Branches: []*Branch{
				{ID: "b1", Body: &Node{Type: NodeState, ID: "s1", Kind: KindArgv, Command: []string{"true"}}},
				{ID: "b2", Body: &Node{Type: NodeState, ID: "s2", Kind: KindArgv, Command: []string{"true"}}},
			}},
	}}}
	got := Mermaid(wf)
	if !strings.Contains(got, "fork_p") {
		t.Fatalf("missing fork rectangle for parallel:\n%s", got)
	}
	if !strings.Contains(got, "join_p") {
		t.Fatalf("missing join rectangle for parallel:\n%s", got)
	}
	if !strings.Contains(got, "lane_p_b1") || !strings.Contains(got, "lane_p_b2") {
		t.Fatalf("missing branch lanes:\n%s", got)
	}
}

func TestMermaidLoopRendersSubgraph(t *testing.T) {
	wf := &Workflow{ID: "x", Root: &Node{Type: NodeSequence, Children: []*Node{
		{Type: NodeLoop, ID: "l", Name: "L", MaxIterations: 3, Body: &Node{
			Type: NodeSequence, Children: []*Node{
				{Type: NodeState, ID: "s1", Kind: KindArgv, Command: []string{"true"}},
				{Type: NodeState, ID: "s2", Kind: KindArgv, Command: []string{"true"}},
			},
		}},
	}}}
	got := Mermaid(wf)
	if !strings.Contains(got, "loop_l") {
		t.Fatalf("missing loop subgraph:\n%s", got)
	}
	if !strings.Contains(got, "retry") {
		t.Fatalf("missing retry back-edge:\n%s", got)
	}
}

func TestMermaidRoutingEdgesRendered(t *testing.T) {
	wf := &Workflow{ID: "x", Root: &Node{Type: NodeSequence, Children: []*Node{
		{Type: NodeState, ID: "s1", Name: "S1", Kind: KindArgv, Command: []string{"true"}, OnError: "s2"},
		{Type: NodeState, ID: "s2", Name: "S2", Kind: KindArgv, Command: []string{"true"}},
	}}}
	got := Mermaid(wf)
	if !strings.Contains(got, "on error") {
		t.Fatalf("missing on-error routing edge:\n%s", got)
	}
}
