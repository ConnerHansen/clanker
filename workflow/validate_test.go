package workflow

import (
	"encoding/json"
	"strings"
	"testing"
)

func mustParse(t *testing.T, jsonStr string) *Workflow {
	t.Helper()
	var wf Workflow
	if err := json.Unmarshal([]byte(jsonStr), &wf); err != nil {
		t.Fatalf("parse: %v", err)
	}
	return &wf
}

func TestValidateRejectsNilWorkflow(t *testing.T) {
	res := Validate(nil)
	if res.OK() {
		t.Fatal("expected failure for nil workflow")
	}
}

func TestValidateRejectsMissingRoot(t *testing.T) {
	res := Validate(&Workflow{ID: "x"})
	if res.OK() {
		t.Fatal("expected failure for missing root")
	}
}

func TestValidateRejectsNonSequenceRoot(t *testing.T) {
	res := Validate(&Workflow{ID: "x", Root: &Node{Type: NodeParallel}})
	if res.OK() {
		t.Fatal("expected failure for non-sequence root")
	}
}

func TestValidateRejectsUnknownStateKind(t *testing.T) {
	res := Validate(&Workflow{ID: "x", Root: &Node{
		Type: NodeSequence,
		Children: []*Node{{
			Type: NodeState, ID: "s1", Name: "s1", Kind: "magic",
		}},
	}})
	if res.OK() {
		t.Fatal("expected failure for unknown kind")
	}
}

func TestValidateAcceptsSimpleArgvSequence(t *testing.T) {
	res := Validate(&Workflow{
		ID:   "x",
		Root: &Node{Type: NodeSequence, Children: []*Node{
			{Type: NodeState, ID: "s1", Name: "s1", Kind: KindArgv, Command: []string{"echo", "hi"}, Env: []string{"PATH=/bin"}},
		}},
	})
	if !res.OK() {
		t.Fatalf("expected OK, got: %s", res.Error())
	}
}

func TestValidateRejectsArgvStateWithInline(t *testing.T) {
	res := Validate(&Workflow{ID: "x", Root: &Node{Type: NodeSequence, Children: []*Node{
		{Type: NodeState, ID: "s1", Name: "s1", Kind: KindArgv, Command: []string{"echo"}, Inline: "echo hi"},
	}}})
	if res.OK() {
		t.Fatal("expected failure for argv state with inline")
	}
}

func TestValidateRejectsCodeStateWithCommand(t *testing.T) {
	res := Validate(&Workflow{ID: "x", Root: &Node{Type: NodeSequence, Children: []*Node{
		{Type: NodeState, ID: "s1", Name: "s1", Kind: KindCode, Inline: "console.log(1)", Command: []string{"echo"}},
	}}})
	if res.OK() {
		t.Fatal("expected failure for code state with command")
	}
}

func TestValidateRejectsInlineAndFileCode(t *testing.T) {
	res := Validate(&Workflow{ID: "x", Root: &Node{Type: NodeSequence, Children: []*Node{
		{Type: NodeState, ID: "s1", Name: "s1", Kind: KindCode, Inline: "console.log(1)", File: "x.js"},
	}}})
	if res.OK() {
		t.Fatal("expected failure for inline + file")
	}
}

func TestValidateRejectsEmptyParallel(t *testing.T) {
	res := Validate(&Workflow{ID: "x", Root: &Node{Type: NodeSequence, Children: []*Node{
		{Type: NodeParallel, ID: "p", Name: "P", Branches: []*Branch{}},
	}}})
	if res.OK() {
		t.Fatal("expected failure for empty parallel")
	}
}

func TestValidateRejectsRaceWithDeferred(t *testing.T) {
	res := Validate(&Workflow{ID: "x", Root: &Node{Type: NodeSequence, Children: []*Node{
		{Type: NodeParallel, ID: "p", Name: "P", Join: JoinRace, AbortStrategy: AbortDeferred,
			Branches: []*Branch{
				{ID: "b1", Body: &Node{Type: NodeState, ID: "a", Kind: KindArgv, Command: []string{"true"}}},
				{ID: "b2", Body: &Node{Type: NodeState, ID: "b", Kind: KindArgv, Command: []string{"true"}}},
			}},
	}}})
	if res.OK() {
		t.Fatal("expected failure for race+deferred")
	}
}

func TestValidateRejectsNestedLoops(t *testing.T) {
	res := Validate(&Workflow{ID: "x", Root: &Node{Type: NodeSequence, Children: []*Node{
		{Type: NodeLoop, ID: "outer", Body: &Node{
			Type: NodeLoop, ID: "inner", Body: &Node{Type: NodeState, ID: "s", Kind: KindArgv, Command: []string{"true"}},
		}},
	}}})
	if res.OK() {
		t.Fatal("expected failure for nested loop")
	}
}

func TestValidateRejectsUnknownSiblingRoute(t *testing.T) {
	res := Validate(&Workflow{ID: "x", Root: &Node{Type: NodeSequence, Children: []*Node{
		{Type: NodeState, ID: "s1", Name: "S1", Kind: KindArgv, Command: []string{"true"}, OnError: "does-not-exist"},
		{Type: NodeState, ID: "s2", Name: "S2", Kind: KindArgv, Command: []string{"true"}},
	}}})
	if res.OK() {
		t.Fatal("expected failure for unknown on_error target")
	}
}

func TestValidateAcceptsSiblingRoute(t *testing.T) {
	res := Validate(&Workflow{ID: "x", Root: &Node{Type: NodeSequence, Children: []*Node{
		{Type: NodeState, ID: "s1", Name: "S1", Kind: KindArgv, Command: []string{"true"}, OnError: "s2"},
		{Type: NodeState, ID: "s2", Name: "S2", Kind: KindArgv, Command: []string{"true"}},
	}}})
	if !res.OK() {
		t.Fatalf("expected OK, got: %s", res.Error())
	}
}

func TestValidateRejectsRoutingInBareLoopBody(t *testing.T) {
	res := Validate(&Workflow{ID: "x", Root: &Node{Type: NodeSequence, Children: []*Node{
		{Type: NodeLoop, ID: "l", MaxIterations: 2, Body: &Node{
			Type: NodeState, ID: "s", Kind: KindArgv, Command: []string{"true"}, OnError: "s2",
		}},
	}}})
	if res.OK() {
		t.Fatal("expected failure for routing on a bare loop body")
	}
}

func TestValidateRejectsMissingInput(t *testing.T) {
	res := Validate(&Workflow{ID: "x", Root: &Node{Type: NodeSequence, Children: []*Node{
		{Type: NodeState, ID: "s1", Name: "S1", Kind: KindArgv, Command: []string{"true"}},
		{Type: NodeState, ID: "s2", Name: "S2", Kind: KindArgv, Command: []string{"true"}, Input: []string{"outputs.missing"}},
	}}})
	if res.OK() {
		t.Fatal("expected failure for missing input reference")
	}
}

func TestValidateAcceptsInput(t *testing.T) {
	res := Validate(&Workflow{ID: "x", Root: &Node{Type: NodeSequence, Children: []*Node{
		{Type: NodeState, ID: "s1", Name: "S1", Kind: KindArgv, Command: []string{"true"}},
		{Type: NodeState, ID: "s2", Name: "S2", Kind: KindArgv, Command: []string{"true"}, Input: []string{"outputs.s1"}},
	}}})
	if !res.OK() {
		t.Fatalf("expected OK, got: %s", res.Error())
	}
}

func TestValidateWarnsOnInfiniteLoop(t *testing.T) {
	res := Validate(&Workflow{ID: "x", Root: &Node{Type: NodeSequence, Children: []*Node{
		{Type: NodeLoop, ID: "l", MaxIterations: -1, Body: &Node{Type: NodeState, ID: "s", Kind: KindArgv, Command: []string{"true"}}},
	}}})
	if !res.OK() {
		t.Fatalf("expected OK, got: %s", res.Error())
	}
	found := false
	for _, w := range res.Warnings {
		if strings.Contains(w, "infinite") {
			found = true
		}
	}
	if !found {
		t.Fatal("expected infinite-loop warning")
	}
}

func TestValidateRejectsDuplicateSiblingIDs(t *testing.T) {
	res := Validate(&Workflow{ID: "x", Root: &Node{Type: NodeSequence, Children: []*Node{
		{Type: NodeState, ID: "s", Name: "S", Kind: KindArgv, Command: []string{"true"}},
		{Type: NodeState, ID: "s", Name: "S2", Kind: KindArgv, Command: []string{"true"}},
	}}})
	if res.OK() {
		t.Fatal("expected failure for duplicate sibling IDs")
	}
}

func TestValidateRejectsDuplicateBranchIDs(t *testing.T) {
	res := Validate(&Workflow{ID: "x", Root: &Node{Type: NodeSequence, Children: []*Node{
		{Type: NodeParallel, ID: "p", Branches: []*Branch{
			{ID: "b", Body: &Node{Type: NodeState, ID: "a", Kind: KindArgv, Command: []string{"true"}}},
			{ID: "b", Body: &Node{Type: NodeState, ID: "c", Kind: KindArgv, Command: []string{"true"}}},
		}},
	}}})
	if res.OK() {
		t.Fatal("expected failure for duplicate branch IDs")
	}
}

func TestValidateWarnsOnArgvWithoutPATH(t *testing.T) {
	res := Validate(&Workflow{ID: "x", Root: &Node{Type: NodeSequence, Children: []*Node{
		{Type: NodeState, ID: "s1", Name: "S1", Kind: KindArgv, Command: []string{"echo", "hi"}},
	}}})
	if !res.OK() {
		t.Fatalf("expected OK, got: %s", res.Error())
	}
	found := false
	for _, w := range res.Warnings {
		if strings.Contains(w, "PATH") {
			found = true
		}
	}
	if !found {
		t.Fatal("expected PATH warning")
	}
}

func TestValidateRejectsGateWithoutQuestions(t *testing.T) {
	res := Validate(&Workflow{ID: "x", Root: &Node{Type: NodeSequence, Children: []*Node{
		{Type: NodeState, ID: "g", Kind: KindGate, Subkind: GateAsk, Prompt: "Pick"},
	}}})
	if res.OK() {
		t.Fatal("expected failure for ask gate with no questions")
	}
}

func TestValidateRejectsRaceWithAnySuccess(t *testing.T) {
	res := Validate(&Workflow{ID: "x", Root: &Node{Type: NodeSequence, Children: []*Node{
		{Type: NodeParallel, ID: "p", Join: JoinRace, Outcomes: OutcomeAnySuccess,
			Branches: []*Branch{
				{ID: "a", Body: &Node{Type: NodeState, ID: "x", Kind: KindArgv, Command: []string{"true"}}},
				{ID: "b", Body: &Node{Type: NodeState, ID: "y", Kind: KindArgv, Command: []string{"true"}}},
			}},
	}}})
	// warning, not error
	if !res.OK() {
		t.Fatalf("expected OK with warning, got: %s", res.Error())
	}
	found := false
	for _, w := range res.Warnings {
		if strings.Contains(w, "any_success") {
			found = true
		}
	}
	if !found {
		t.Fatal("expected any_success warning")
	}
}

func TestValidateRejectsMissingSiblingRouteInLoopBody(t *testing.T) {
	res := Validate(&Workflow{ID: "x", Root: &Node{Type: NodeSequence, Children: []*Node{
		{Type: NodeLoop, ID: "l", MaxIterations: 2, Body: &Node{
			Type: NodeSequence, Children: []*Node{
				{Type: NodeState, ID: "s", Kind: KindArgv, Command: []string{"true"}, OnError: "nope"},
			},
		}},
	}}})
	if res.OK() {
		t.Fatal("expected failure for unknown sibling route in loop body")
	}
}
