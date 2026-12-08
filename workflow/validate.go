package workflow

import (
	"fmt"
	"sort"
	"strings"
)

// ValidationError is a single structural validation failure.
type ValidationError struct{ Msg string }

func (e *ValidationError) Error() string { return e.Msg }

// ValidationResult holds the outcome of structural validation of a workflow.
type ValidationResult struct {
	Errors   []*ValidationError
	Warnings []string
}

func (r *ValidationResult) OK() bool { return len(r.Errors) == 0 }

func (r *ValidationResult) Error() string {
	if len(r.Errors) == 0 {
		return ""
	}
	lines := make([]string, 0, len(r.Errors))
	for _, e := range r.Errors {
		lines = append(lines, "- "+e.Msg)
	}
	return strings.Join(lines, "\n")
}

func (r *ValidationResult) add(format string, args ...any) {
	r.Errors = append(r.Errors, &ValidationError{Msg: fmt.Sprintf(format, args...)})
}

func (r *ValidationResult) warn(format string, args ...any) {
	r.Warnings = append(r.Warnings, fmt.Sprintf(format, args...))
}

// SortedErrors returns the error messages in stable order.
func (r *ValidationResult) SortedErrors() []string {
	if len(r.Errors) == 0 {
		return nil
	}
	msgs := make([]string, 0, len(r.Errors))
	for _, e := range r.Errors {
		msgs = append(msgs, e.Msg)
	}
	sort.Strings(msgs)
	return msgs
}

// Validate parses and structurally validates a workflow document. Code
// state contents are not checked (the sandbox is the safety net).
func Validate(wf *Workflow) *ValidationResult {
	res := &ValidationResult{}
	if wf == nil {
		res.add("workflow is nil")
		return res
	}
	if strings.TrimSpace(wf.ID) == "" {
		res.add("workflow.id is required")
	}
	if wf.Root == nil {
		res.add("workflow.root is required")
		return res
	}
	if wf.Root.Type != NodeSequence {
		res.add("root must be a sequence (got %q)", wf.Root.Type)
	}
	validateNode(wf.Root, nil, res, 0)
	validateInputs(wf, res)
	return res
}

// stateIDs collects the id+name of every state node in the tree.
func stateIDs(n *Node, out map[string]bool) {
	if n == nil {
		return
	}
	if n.Type == NodeState {
		id := stateID(n)
		if id != "" {
			out[id] = true
		}
	}
	switch n.Type {
	case NodeSequence:
		for _, c := range n.Children {
			stateIDs(c, out)
		}
	case NodeParallel:
		for _, b := range n.Branches {
			if b != nil {
				stateIDs(b.Body, out)
			}
		}
	case NodeLoop:
		stateIDs(n.Body, out)
	}
}

// validateInputs checks every declared input/option reference against the
// set of states present in the tree.
func validateInputs(wf *Workflow, res *ValidationResult) {
	ids := map[string]bool{}
	stateIDs(wf.Root, ids)
	walkRefs(wf.Root, func(n *Node) {
		if n.Type != NodeState {
			return
		}
		for _, ref := range n.Input {
			checkOutputRef(ref, "input", stateID(n), ids, res)
		}
		for _, q := range n.Questions {
			for _, ref := range q.OptionsFrom {
				checkOutputRef(ref, "options_from", stateID(n), ids, res)
			}
		}
	})
}

func walkRefs(n *Node, fn func(*Node)) {
	if n == nil {
		return
	}
	fn(n)
	switch n.Type {
	case NodeSequence:
		for _, c := range n.Children {
			walkRefs(c, fn)
		}
	case NodeParallel:
		for _, b := range n.Branches {
			if b != nil {
				walkRefs(b.Body, fn)
			}
		}
	case NodeLoop:
		walkRefs(n.Body, fn)
	}
}

func checkOutputRef(ref, field, nodeID string, ids map[string]bool, res *ValidationResult) {
	if !strings.HasPrefix(ref, "outputs.") {
		res.add("state %q: %s %q must reference an output (outputs.<state_id>)", nodeID, field, ref)
		return
	}
	id := strings.TrimPrefix(ref, "outputs.")
	if !ids[id] {
		res.add("state %q: %s %q does not reference an existing state (outputs.%s)", nodeID, field, ref, id)
	}
}

func stateID(n *Node) string {
	if n.ID != "" {
		return n.ID
	}
	return n.Name
}

// validateNode validates a node and its subtree. enclosing is the nearest
// enclosing sequence (for sibling routing checks); nil when the node is a
// bare child of a loop/parallel body (no siblings allowed).
func validateNode(n *Node, enclosing *Node, res *ValidationResult, depth int) {
	if n == nil {
		res.add("node is nil")
		return
	}
	if depth > 64 {
		res.add("tree too deep (>64)")
		return
	}
	// Routing targets must be siblings of this node in the enclosing
	// sequence. No routing refs on bare children of loop/parallel bodies
	// (no siblings) and not on sequences (failures propagate up).
	if hasRoutingRefs(n) {
		if enclosing == nil {
			res.add("node %q: routing targets (on_error/on_exhausted/on_approve/on_reject) are only valid on nodes in a sequence — not inside loop/parallel bodies", nodeLabel(n))
		} else {
			checkSiblingRefs(n, enclosing, res)
		}
	}

	switch n.Type {
	case NodeSequence:
		if hasRoutingRefs(n) {
			res.add("sequence %q: routing targets are not valid on a sequence", nodeLabel(n))
		}
		if len(n.Children) == 0 {
			res.add("sequence %q has no children", nodeLabel(n))
		}
		seen := map[string]bool{}
		for _, c := range n.Children {
			id := nodeRef(c)
			if id != "" {
				if seen[id] {
					res.add("sibling id %q used twice in sequence %q", id, nodeLabel(n))
				}
				seen[id] = true
			}
			validateNode(c, n, res, depth+1)
		}

	case NodeParallel:
		if len(n.Branches) == 0 {
			res.add("parallel %q has no branches", nodeLabel(n))
		}
		if len(n.Branches) < 2 {
			res.warn("parallel %q has a single branch — consider a sequence", nodeLabel(n))
		}
		join := n.Join
		if join == "" {
			join = JoinWait
		}
		if join != JoinWait && join != JoinRace {
			res.add("parallel %q: unknown join %q (want %q or %q)", nodeLabel(n), n.Join, JoinWait, JoinRace)
		}
		outcomes := n.Outcomes
		if outcomes == "" {
			outcomes = OutcomeFailOnError
		}
		if outcomes != OutcomeFailOnError && outcomes != OutcomeAnySuccess {
			res.add("parallel %q: unknown outcomes %q (want %q or %q)", nodeLabel(n), n.Outcomes, OutcomeFailOnError, OutcomeAnySuccess)
		}
		strategy := n.AbortStrategy
		if strategy == "" {
			strategy = AbortGreedy
		}
		if strategy != AbortGreedy && strategy != AbortDeferred {
			res.add("parallel %q: unknown abort_strategy %q (want %q or %q)", nodeLabel(n), n.AbortStrategy, AbortGreedy, AbortDeferred)
		}
		if join == JoinRace && strategy == AbortDeferred {
			res.add("parallel %q: race + deferred is contradictory (race is always immediate)", nodeLabel(n))
		}
		if join == JoinRace && outcomes == OutcomeAnySuccess {
			res.warn("parallel %q: race + any_success is meaningless (the race winner's outcome decides)", nodeLabel(n))
		}

		brIDs := map[string]bool{}
		for _, b := range n.Branches {
			if b == nil {
				res.add("parallel %q: branch is nil", nodeLabel(n))
				continue
			}
			if strings.TrimSpace(b.ID) == "" {
				res.add("parallel %q: branch is missing an id", nodeLabel(n))
			}
			if brIDs[b.ID] {
				res.add("parallel %q: duplicate branch id %q", nodeLabel(n), b.ID)
			}
			brIDs[b.ID] = true
			if b.Body == nil {
				res.add("parallel %q: branch %q is missing a body", nodeLabel(n), b.ID)
				continue
			}
			if b.Body.Type == NodeSequence {
				// Branch body is a sequence: children validated with the
				// branch body as enclosing sequence (routing refs allowed,
				// checked against siblings in the branch body).
				validateNode(b.Body, b.Body, res, depth+1)
			} else {
				// Bare branch body: no siblings — routing refs rejected.
				validateNode(b.Body, nil, res, depth+1)
			}
		}

	case NodeLoop:
		if n.MaxIterations == 0 {
			res.add("loop %q: max_iterations must be >= -1 (got 0)", nodeLabel(n))
		}
		if n.MaxIterations < -1 {
			res.add("loop %q: max_iterations %d is invalid (min is -1)", nodeLabel(n), n.MaxIterations)
		}
		if n.MaxIterations < 0 {
			res.warn("loop %q is infinite (max_iterations=%d) — runs until completion or run timeout", nodeLabel(n), n.MaxIterations)
		}
		if n.Body == nil {
			res.add("loop %q: body is required", nodeLabel(n))
		} else {
			if n.Body.Type == NodeLoop {
				res.add("loop %q: nested loops are not allowed", nodeLabel(n))
			}
			if n.Body.Type == NodeSequence {
				// Branch body as sequence: children validated with the loop
				// body as enclosing sequence.
				for _, c := range n.Body.Children {
					validateNode(c, n.Body, res, depth+1)
				}
				// The loop body sequence itself must not carry routing refs.
				if hasRoutingRefs(n.Body) {
					res.add("sequence %q: routing targets are not valid on a sequence", nodeLabel(n.Body))
				}
			} else {
				// Bare loop body: no siblings — routing refs rejected.
				validateNode(n.Body, nil, res, depth+1)
			}
		}

	case NodeState:
		validateState(n, res)

	default:
		res.add("node %q: unknown type %q", nodeLabel(n), n.Type)
	}
}

func hasRoutingRefs(n *Node) bool {
	if n == nil {
		return false
	}
	return n.OnError != "" || n.OnExhausted != "" || n.OnApprove != "" || n.OnReject != ""
}

// checkSiblingRefs validates that routing targets exist as siblings in the
// enclosing sequence (the routing node itself is one of those siblings).
func checkSiblingRefs(n *Node, enclosing *Node, res *ValidationResult) {
	ids := map[string]bool{}
	for _, c := range enclosing.Children {
		if c == nil {
			continue
		}
		if id := nodeRef(c); id != "" {
			ids[id] = true
		}
	}
	checkTarget(n.OnError, ids, "on_error", n, res)
	checkTarget(n.OnExhausted, ids, "on_exhausted", n, res)
	checkTarget(n.OnApprove, ids, "on_approve", n, res)
	checkTarget(n.OnReject, ids, "on_reject", n, res)
}

func checkTarget(ref string, ids map[string]bool, field string, n *Node, res *ValidationResult) {
	if ref == "" {
		return
	}
	if !ids[ref] {
		res.add("node %q: %s target %q is not a sibling in the same sequence", nodeLabel(n), field, ref)
	}
}

func nodeRef(n *Node) string {
	if n == nil {
		return ""
	}
	if n.ID != "" {
		return n.ID
	}
	if n.Name != "" {
		return n.Name
	}
	if n.Kind != "" {
		return ""
	}
	return n.Type
}

// nodeLabel is the human-facing identifier for messages.
func nodeLabel(n *Node) string {
	if n == nil {
		return "<nil>"
	}
	if n.ID != "" {
		return n.ID
	}
	if n.Name != "" {
		return n.Name
	}
	return n.Type
}

func validateState(n *Node, res *ValidationResult) {
	switch n.Kind {
	case KindArgv:
		if len(n.Command) == 0 {
			res.add("state %q (argv): command is required", nodeLabel(n))
		}
		if n != nil && (n.Inline != "" || n.File != "") {
			res.add("state %q: argv state cannot have inline/file code", nodeLabel(n))
		}
	case KindCode:
		if n.Inline == "" && n.File == "" {
			res.add("state %q (code): inline or file is required", nodeLabel(n))
		}
		if n.Inline != "" && n.File != "" {
			res.add("state %q: inline and file are mutually exclusive", nodeLabel(n))
		}
		if len(n.Command) > 0 {
			res.add("state %q: code state cannot have a command", nodeLabel(n))
		}
	case KindModel:
		if n.Model != "" && n.Model != "inherit" && n.Profile != "" {
			res.add("state %q: model and profile are mutually exclusive", nodeLabel(n))
		}
		if len(n.Command) > 0 || n.Inline != "" || n.File != "" {
			res.add("state %q: model state cannot have argv/code", nodeLabel(n))
		}
	case KindGate:
		if n.Subkind != GatePermission && n.Subkind != GateAsk {
			res.add("state %q: gate subkind %q is invalid (want %q or %q)", nodeLabel(n), n.Subkind, GatePermission, GateAsk)
		}
		if n.Subkind == GateAsk && len(n.Questions) == 0 {
			res.add("state %q (gate: ask): questions are required", nodeLabel(n))
		}
		for _, q := range n.Questions {
			if q.ID == "" {
				res.add("gate %q: question is missing an id", nodeLabel(n))
			}
			if q.Type != "confirm" && q.Type != "select" && q.Type != "multi-select" && q.Type != "free-response" {
				res.add("gate %q: question %q: invalid type %q", nodeLabel(n), q.ID, q.Type)
			}
			if q.Type == "select" || q.Type == "multi-select" {
				if len(q.Options) == 0 && len(q.OptionsFrom) == 0 {
					res.add("gate %q: question %q: select needs options or options_from", nodeLabel(n), q.ID)
				}
			}
		}
		if len(n.Command) > 0 || n.Inline != "" || n.File != "" {
			res.add("state %q: gate state cannot have argv/code", nodeLabel(n))
		}
	default:
		res.add("state %q: unknown kind %q", nodeLabel(n), n.Kind)
	}
	if n.FailureMode != "" && n.FailureMode != FailureAbortOnFailure && n.FailureMode != FailureContinueOnFailure {
		res.add("state %q: unknown failure_mode %q", nodeLabel(n), n.FailureMode)
	}
	// argv with an empty env passthrough: PATH will not resolve — warn.
	if n.Kind == KindArgv && len(n.Command) > 0 && !hasEnvKey(n.Env, "PATH") {
		res.warn("state %q: argv state has no PATH in env passthrough (executables will not resolve)", nodeLabel(n))
	}
}

func hasEnvKey(env []string, key string) bool {
	prefix := key + "="
	for _, e := range env {
		if strings.HasPrefix(e, prefix) {
			return true
		}
	}
	return false
}
