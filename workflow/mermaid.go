package workflow

import (
	"fmt"
	"strings"
)

// Mermaid generates the static doc-diagram for a workflow. Conventions:
//
//   - The three-step parallel construct everywhere: a fork rectangle that
//     fans out to one subgraph lane per branch, and each lane fans back in
//     to a join rectangle.
//   - Retries render as a dashed edge from the last state in the loop body
//     back to the first. This is an approximation: real semantics are
//     "restart the body fresh" (never a jump to a later node).
//   - Abort_on_failure is an annotation on the state, not an edge — an
//     abort is not a routing decision the diagram can honestly represent.
//   - Sibling routing (on_error/on_approve/on_reject/on_exhausted) renders
//     as dashed edges from the routing node to its sibling target. This
//     is a hint only — mermaid does not know the enclosing sequence.
//   - The grid layout and fork/join shapes are best-effort; the diagram
//     was not render-verified in this environment.
func Mermaid(wf *Workflow) string {
	var b strings.Builder
	fmt.Fprintln(&b, "---")
	fmt.Fprintln(&b, "config:")
	fmt.Fprintln(&b, "  layout: grid")
	fmt.Fprintln(&b, "---")
	fmt.Fprintln(&b, "flowchart TB")
	fmt.Fprintln(&b, "    start([start])")
	if wf == nil || wf.Root == nil {
		return b.String()
	}

	// Compute stable merge keys used by every node reference.
	emitSequence(&b, wf.Root, 0, 0)
	return b.String()
}

func emitSequence(b *strings.Builder, seq *Node, indent int, _ int) {
	prev := "start"
	for i, child := range seq.Children {
	ref := mNodeRef(child)
		emitNode(b, child, indent)
		if i == 0 {
			fmt.Fprintf(b, "    start --> %s\n", ref)
		} else {
			fmt.Fprintf(b, "    %s --> %s\n", prev, ref)
		}
		prev = ref
		// Sibling routing edges (dashed), rendered after the normal flow so
		// mermaid lays them out without confusing the main chain.
		emitRoutingEdges(b, child, indent)
	}
}

// nodeRef returns the mermaid id used for edges to a node. Nested children
// get the id of the first state in their subtree (the "anchor"); loops get
// the box id; parallel gets the join rectangle id.
func mNodeRef(n *Node) string {
	switch n.Type {
	case NodeState:
		return sanitize(stateID(n))
	case NodeLoop:
		return "loop_" + sanitize(stateKey(n))
	case NodeParallel:
		return "join_" + sanitize(stateKey(n))
	case NodeSequence:
		first := firstLeaf(n)
		if first != nil {
			return sanitize(stateID(first))
		}
		return "start"
	}
	return "start"
}

// firstLeaf returns the first state in a subtree (the edge anchor).
func firstLeaf(n *Node) *Node {
	if n == nil {
		return nil
	}
	switch n.Type {
	case NodeState:
		return n
	case NodeSequence:
		for _, c := range n.Children {
			if leaf := firstLeaf(c); leaf != nil {
				return leaf
			}
		}
		return nil
	case NodeLoop:
		return firstLeaf(n.Body)
	case NodeParallel:
		if len(n.Branches) == 0 {
			return nil
		}
		return firstLeaf(n.Branches[0].Body)
	}
	return nil
}

// emitRoutingEdges emits dashed edges for routing sibling targets.
func emitRoutingEdges(b *strings.Builder, n *Node, indent int) {
	id := mNodeRef(n)
	if n.OnError != "" {
		fmt.Fprintf(b, "    %s -.->|on error| %s\n", id, sanitize(n.OnError))
	}
	if n.OnExhausted != "" {
		fmt.Fprintf(b, "    %s -.->|exhausted| %s\n", id, sanitize(n.OnExhausted))
	}
	if n.OnApprove != "" {
		fmt.Fprintf(b, "    %s -.->|approve| %s\n", id, sanitize(n.OnApprove))
	}
	if n.OnReject != "" {
		fmt.Fprintf(b, "    %s -.->|reject| %s\n", id, sanitize(n.OnReject))
	}
}

func emitNode(b *strings.Builder, n *Node, indent int) {
	switch n.Type {
	case NodeState:
		id := sanitize(stateID(n))
		fmt.Fprintf(b, "    %s[\"%s\"]\n", id, stateLabel(n))
	case NodeLoop:
		sub := "loop_" + sanitize(stateKey(n))
		fmt.Fprintf(b, "    subgraph %s[\"loop: %s · max %s\"]\n", sub, stateKey(n), maxItersLabel(n.MaxIterations))
		emitBranchBody(b, n.Body, indent+1)
		fmt.Fprintf(b, "    end\n")
		// Retry edge: from last leaf to first leaf inside the body.
		last, first := lastLeaf(n.Body), firstLeaf(n.Body)
		if last != nil && first != nil && last != first {
			fmt.Fprintf(b, "    %s -.->|retry on failure| %s\n", sanitize(stateID(last)), sanitize(stateID(first)))
		}
	case NodeParallel:
		emitParallelCard(b, n, indent)
	case NodeSequence:
		// Nested sequence: no anchor — the children get rendered by the
		// outer loop's emitNode calls.
	}
}

func emitParallelCard(b *strings.Builder, n *Node, indent int) {
	fork := "fork_" + sanitize(stateKey(n))
	join := "join_" + sanitize(stateKey(n))
	joinLabel := parallelLabel(n)
	fmt.Fprintf(b, "    %s@{ shape: fork, label: \"%s\" }\n", fork, joinLabel)
	for _, br := range n.Branches {
		lane := "lane_" + sanitize(stateKey(n)) + "_" + sanitize(br.ID)
		fmt.Fprintf(b, "    subgraph %s[\"%s\"]\n", lane, br.ID)
		emitBranchBody(b, br.Body, indent+1)
		fmt.Fprintf(b, "    end\n")
		fmt.Fprintf(b, "    %s --> %s\n", fork, lane)
		fmt.Fprintf(b, "    %s --> %s\n", lane, join)
	}
	fmt.Fprintf(b, "    %s@{ shape: fork, label: \"Join\" }\n", join)
}

func emitBranchBody(b *strings.Builder, n *Node, indent int) {
	pad := strings.Repeat("    ", indent)
	switch n.Type {
	case NodeState:
		id := sanitize(stateID(n))
		fmt.Fprintf(b, "%s%s[\"%s\"]\n", pad, id, stateLabel(n))
	case NodeSequence:
		for _, c := range n.Children {
			emitBranchBody(b, c, indent)
		}
		// Linear edges between children inside the branch body.
		for i := 1; i < len(n.Children); i++ {
			prev, next := n.Children[i-1], n.Children[i]
			fmt.Fprintf(b, "%s%s --> %s\n", pad, mNodeRef(prev), mNodeRef(next))
		}
	case NodeLoop:
		// Nested loops are rejected by the validator; the subgraph render
		// is still attempted best-effort.
		sub := "loop_" + sanitize(stateKey(n))
		fmt.Fprintf(b, "%ssubgraph %s[\"loop: %s\"]\n", pad, sub, stateKey(n))
		emitBranchBody(b, n.Body, indent+1)
		fmt.Fprintf(b, "%send\n", pad)
		last, first := lastLeaf(n.Body), firstLeaf(n.Body)
		if last != nil && first != nil && last != first {
			fmt.Fprintf(b, "%s%s -.->|retry| %s\n", pad, sanitize(stateID(last)), sanitize(stateID(first)))
		}
	case NodeParallel:
		// Nested parallel keeps the three-step construct recursively.
		fork := "fork_" + sanitize(stateKey(n))
		join := "join_" + sanitize(stateKey(n))
		fmt.Fprintf(b, "%s%s@{ shape: fork, label: \"%s\" }\n", pad, fork, parallelLabel(n))
		for _, br := range n.Branches {
			lane := "lane_" + sanitize(stateKey(n)) + "_" + sanitize(br.ID)
			fmt.Fprintf(b, "%ssubgraph %s[\"%s\"]\n", pad, lane, br.ID)
			emitBranchBody(b, br.Body, indent+1)
			fmt.Fprintf(b, "%send\n", pad)
			fmt.Fprintf(b, "%s%s --> %s\n", pad, fork, lane)
			fmt.Fprintf(b, "%s%s --> %s\n", pad, lane, join)
		}
		fmt.Fprintf(b, "%s%s@{ shape: fork, label: \"Join\" }\n", pad, join)
	}
}

func lastLeaf(n *Node) *Node {
	if n == nil {
		return nil
	}
	switch n.Type {
	case NodeState:
		return n
	case NodeSequence:
		if len(n.Children) == 0 {
			return nil
		}
		for i := len(n.Children) - 1; i >= 0; i-- {
			if leaf := lastLeaf(n.Children[i]); leaf != nil {
				return leaf
			}
		}
		return nil
	case NodeLoop:
		return lastLeaf(n.Body)
	case NodeParallel:
		// The "last" leaf of a nested parallel is the last state in its
		// last branch — approximated, since the branches are concurrent.
		if len(n.Branches) == 0 {
			return nil
		}
		return lastLeaf(n.Branches[len(n.Branches)-1].Body)
	}
	return nil
}

func sanitize(id string) string {
	r := strings.NewReplacer(" ", "_", "-", "_", ".", "_")
	return r.Replace(id)
}

func stateKey(n *Node) string {
	if n.ID != "" {
		return n.ID
	}
	if n.Name != "" {
		return n.Name
	}
	return n.Type
}

func stateLabel(n *Node) string {
	id := stateID(n)
	kind := n.Kind
	if kind == "" {
		kind = "?"
	}
	label := fmt.Sprintf("%s · %s", id, kind)
	switch kind {
	case KindModel:
		label = label + " · model"
	case KindGate:
		label = label + " · gate"
	}
	if n.FailureMode == FailureContinueOnFailure {
		label = label + " (continue on failure)"
	}
	return label
}

func maxItersLabel(n int) string {
	if n < 0 {
		return "∞"
	}
	if n == 0 {
		return "1"
	}
	return fmt.Sprintf("%d", n)
}

func parallelLabel(n *Node) string {
	join := n.Join
	if join == "" {
		join = JoinWait
	}
	outcomes := n.Outcomes
	if outcomes == "" {
		outcomes = OutcomeFailOnError
	}
	return fmt.Sprintf("parallel · %s · %s", join, outcomes)
}
