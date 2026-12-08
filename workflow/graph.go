package workflow

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"sync"
	"time"
)

// StateRecord is one state's terminal record in the conclusion.
type StateRecord struct {
	ID           string `json:"id"`
	BranchID     string `json:"branch_id,omitempty"`
	Status       string `json:"status"` // "done" | "failed" | "skipped"
	Kind         string `json:"kind,omitempty"`
	DurationMs   int64  `json:"duration_ms"`
	OutputPreview string `json:"output_preview,omitempty"` // capped at 1 KiB
}

// RunContext carries the state shared by every state in the tree.
type RunContext struct {
	Workflow      *Workflow
	GateResolver  GateResolver
	ModelExecutor ModelExecutor
	Sink          Sink
	Global        map[string]any
	Results       map[string]*BranchResult
	mu            sync.Mutex
	Cancel        chan struct{}

	// Per-state snapshot + records. snapshotKeyed map state_id+iter -> latest
	// status; stateOrder preserves first-seen order for snapshot emission.
	snapshotMu sync.Mutex
	snapshot   map[string]*StatesPayload // instance -> running/done/failed
	snapshotOrder []string
	snapshotRecords map[string]*StateRecord
}

// BranchResult records the outcome of one parallel branch.
type BranchResult struct {
	ID      string
	Status  string // "concluded" | "errored" | "aborted"
	Error   string
	Started time.Time
	Ended   time.Time
}

// Conclusion is the terminal record returned by Run.
type Conclusion struct {
	Status  string // "ok" | "failed" | "cancelled"
	Global  map[string]any
	Results map[string]*BranchResult // branch id -> result (parallel branches)
	States  []*StateRecord           // per-state terminal records (not parallel-branch rollup)
	Error   string
}

func newRunContext(wf *Workflow) *RunContext {
	return &RunContext{
		Workflow:       wf,
		Sink:           NopSink{},
		Global:         map[string]any{"outputs": map[string]any{}},
		Results:        map[string]*BranchResult{},
		Cancel:         make(chan struct{}),
		snapshot:       map[string]*StatesPayload{},
		snapshotOrder:  []string{},
		snapshotRecords: map[string]*StateRecord{},
	}
}

// snapshotKey builds the per-iteration instance key used in the snapshot.
func snapshotKey(stateID string, iter int) string { return fmt.Sprintf("%s.%d", stateID, iter) }

// setSnapshot updates one state's snapshot entry and emits the full
// aggregate [states] list (latest status for every in-flight/done state),
// rather than a single-state slice. Terminal/done states persist in the
// snapshot so the UI can render them until the linger window expires.
func (rc *RunContext) setSnapshot(stateID string, iter int, status string, kind string, durMs int64) {
	key := snapshotKey(stateID, iter)
	rc.snapshotMu.Lock()
	if _, ok := rc.snapshot[key]; !ok {
		rc.snapshotOrder = append(rc.snapshotOrder, key)
	}
	rc.snapshot[key] = &StatesPayload{States: []StateStatus{
		{StateID: stateID, Status: status, Kind: kind, InstanceID: key, DurationMs: durMs},
	}}
	full := make([]StateStatus, 0, len(rc.snapshotOrder))
	for _, k := range rc.snapshotOrder {
		s := rc.snapshot[k]
		if s == nil || len(s.States) == 0 {
			continue
		}
		full = append(full, s.States[0])
	}
	rc.snapshotMu.Unlock()
	rc.emit(fmtEvent(EventStates, rc.Workflow.ID, StatesPayload{States: full}))
}

// snapshotAll returns the latest aggregate snapshot for the final
// finished-event (or the linger sweep).
func (rc *RunContext) snapshotAll() []StateStatus {
	rc.snapshotMu.Lock()
	defer rc.snapshotMu.Unlock()
	full := make([]StateStatus, 0, len(rc.snapshotOrder))
	for _, k := range rc.snapshotOrder {
		s := rc.snapshot[k]
		if s == nil || len(s.States) == 0 {
			continue
		}
		full = append(full, s.States[0])
	}
	return full
}

// recordState appends the terminal record for one state. Output preview
// is capped at 1 KiB; the total across all states is capped at 32 KiB
// (see recordStates below for the aggregate cap).
func (rc *RunContext) recordState(rec *StateRecord) {
	rc.snapshotMu.Lock()
	defer rc.snapshotMu.Unlock()
	// Key by instance id so repeated loop iterations collapse onto the final one.
	rc.snapshotRecords[rec.ID] = rec
}

// trackTree registers every state in the tree as pending and emits the full
// aggregate snapshot. Called once at launch so the UI sees the full shape
// immediately.
func (rc *RunContext) trackTree() {
	rc.snapshotMu.Lock()
	for _, s := range rc.collectStates(rc.Workflow.Root) {
		key := snapshotKey(s.ID, 0)
		if _, ok := rc.snapshot[key]; !ok {
			rc.snapshotOrder = append(rc.snapshotOrder, key)
			rc.snapshot[key] = &StatesPayload{States: []StateStatus{
				{StateID: s.ID, Status: "pending", Kind: s.Kind, InstanceID: key},
			}}
		}
	}
	full := make([]StateStatus, 0, len(rc.snapshotOrder))
	for _, k := range rc.snapshotOrder {
		s := rc.snapshot[k]
		if s == nil || len(s.States) == 0 {
			continue
		}
		full = append(full, s.States[0])
	}
	rc.snapshotMu.Unlock()
	rc.emit(fmtEvent(EventStates, rc.Workflow.ID, StatesPayload{States: full}))
}

// pendingState is a small helper record for tree traversal.
type pendingState struct {
	ID   string
	Kind string
}

func (rc *RunContext) collectStates(n *Node) []pendingState {
	if n == nil {
		return nil
	}
	var out []pendingState
	switch n.Type {
	case NodeSequence:
		for _, c := range n.Children {
			out = append(out, rc.collectStates(c)...)
		}
	case NodeParallel:
		for _, br := range n.Branches {
			if br == nil {
				continue
			}
			out = append(out, rc.collectStates(br.Body)...)
		}
	case NodeLoop:
		// Loop body states: one pending entry per iteration is not practical;
		// register the body's states once.
		out = append(out, rc.collectStates(n.Body)...)
	case NodeState:
		id := nodeID(n)
		if id != "" {
			out = append(out, pendingState{ID: id, Kind: n.Kind})
		}
	}
	return out
}

// finalStates returns the recorded per-state records for the conclusion.
// Records are keyed by stateID; parallel-branch branches are also recorded in
// Results separately. Preview total is capped at 32 KiB across all states.
func (rc *RunContext) finalStates() []*StateRecord {
	rc.snapshotMu.Lock()
	defer rc.snapshotMu.Unlock()
	out := make([]*StateRecord, 0, len(rc.snapshotRecords))
	var total int
	const maxTotal = 32 * 1024
	for _, r := range rc.snapshotRecords {
		cp := *r
		if len(cp.OutputPreview) > 0 {
			budget := maxTotal - total
			if budget <= 0 {
				cp.OutputPreview = ""
			} else if len(cp.OutputPreview) > budget {
				cp.OutputPreview = cp.OutputPreview[:budget]
			}
			total += len(cp.OutputPreview)
		}
		out = append(out, &cp)
	}
	return out
}

// RunWithResolver runs the workflow with an injected gate resolver and
// model executor — the resolver handles launch approval and in-run gate
// prompts; the executor handles model states.
func RunWithResolver(ctx context.Context, wf *Workflow, resolver GateResolver) *Conclusion {
	rc := newRunContext(wf)
	rc.GateResolver = resolver
	// Launch gate: approver decides whether the workflow may run.
	launchOK, err := LaunchGate(ctx, wf, resolver, Mermaid(wf))
	if err != nil {
		rc.emit(fmtEvent(EventFailed, wf.ID, FailedPayload{Error: err.Error()}))
		return &Conclusion{Status: "failed", Global: rc.Global, Results: rc.Results, Error: err.Error()}
	}
	if !launchOK {
		rc.emit(fmtEvent(EventFailed, wf.ID, FailedPayload{Error: "launch denied by user"}))
		return &Conclusion{Status: "cancelled", Global: rc.Global, Results: rc.Results, Error: "launch denied by user"}
	}
	rc.emit(fmtEvent(EventStarted, wf.ID, StartedPayload{ID: wf.ID, Name: wf.Name}))
	rc.trackTree()
	res := execute(ctx, rc, wf.Root, 0)
	rc.emit(fmtEvent(EventFinished, wf.ID, FinishedPayload{Status: res.Status, Error: res.Error}))
	return &Conclusion{
		Status:  res.Status,
		Global:  rc.Global,
		Results: rc.Results,
		States:  rc.finalStates(),
		Error:   res.Error,
	}
}

// RunWithModel runs the workflow with an injected model executor in
// addition to the gate resolver.
func RunWithModel(ctx context.Context, wf *Workflow, resolver GateResolver, model ModelExecutor) *Conclusion {
	rc := newRunContext(wf)
	rc.GateResolver = resolver
	rc.ModelExecutor = model
	launchOK, err := LaunchGate(ctx, wf, resolver, Mermaid(wf))
	if err != nil {
		rc.emit(fmtEvent(EventFailed, wf.ID, FailedPayload{Error: err.Error()}))
		return &Conclusion{Status: "failed", Global: rc.Global, Results: rc.Results, Error: err.Error()}
	}
	if !launchOK {
		rc.emit(fmtEvent(EventFailed, wf.ID, FailedPayload{Error: "launch denied by user"}))
		return &Conclusion{Status: "cancelled", Global: rc.Global, Results: rc.Results, Error: "launch denied by user"}
	}
	rc.emit(fmtEvent(EventStarted, wf.ID, StartedPayload{ID: wf.ID, Name: wf.Name}))
	rc.trackTree()
	res := execute(ctx, rc, wf.Root, 0)
	rc.emit(fmtEvent(EventFinished, wf.ID, FinishedPayload{Status: res.Status, Error: res.Error}))
	return &Conclusion{
		Status:  res.Status,
		Global:  rc.Global,
		Results: rc.Results,
		States:  rc.finalStates(),
		Error:   res.Error,
	}
}

// RunWithEventSink runs the workflow with an injected sink — the UI event
// channel. The resolver is still required for launch approval; the sink is
// used for all subsequent events.
func RunWithEventSink(ctx context.Context, wf *Workflow, resolver GateResolver, sink Sink) *Conclusion {
	rc := newRunContext(wf)
	rc.GateResolver = resolver
	rc.Sink = sink
	launchOK, err := LaunchGate(ctx, wf, resolver, Mermaid(wf))
	if err != nil {
		rc.emit(fmtEvent(EventFailed, wf.ID, FailedPayload{Error: err.Error()}))
		return &Conclusion{Status: "failed", Global: rc.Global, Results: rc.Results, Error: err.Error()}
	}
	if !launchOK {
		rc.emit(fmtEvent(EventFailed, wf.ID, FailedPayload{Error: "launch denied by user"}))
		return &Conclusion{Status: "cancelled", Global: rc.Global, Results: rc.Results, Error: "launch denied by user"}
	}
	rc.emit(fmtEvent(EventStarted, wf.ID, StartedPayload{ID: wf.ID, Name: wf.Name}))
	rc.trackTree()
	res := execute(ctx, rc, wf.Root, 0)
	rc.emit(fmtEvent(EventFinished, wf.ID, FinishedPayload{Status: res.Status, Error: res.Error}))
	return &Conclusion{
		Status:  res.Status,
		Global:  rc.Global,
		Results: rc.Results,
		States:  rc.finalStates(),
		Error:   res.Error,
	}
}

func (rc *RunContext) emit(ev WorkflowEvent) {
	if rc.Sink == nil {
		return
	}
	rc.Sink.Emit(ev)
}

// setOutput records one state's outcome into the global outputs map.
func (rc *RunContext) setOutput(stateID string, outcome *ExecOutcome) {
	rc.mu.Lock()
	defer rc.mu.Unlock()
	outputs, _ := rc.Global["outputs"].(map[string]any)
	if outputs == nil {
		outputs = map[string]any{}
		rc.Global["outputs"] = outputs
	}
	outputs[stateID] = outcome.Result()
}

// outputs returns a copy of the current global outputs (latest-wins).
func (rc *RunContext) outputs() map[string]any {
	rc.mu.Lock()
	defer rc.mu.Unlock()
	outputs, _ := rc.Global["outputs"].(map[string]any)
	cp := make(map[string]any, len(outputs))
	for k, v := range outputs {
		cp[k] = v
	}
	return cp
}

// Run executes the workflow's tree and returns the conclusion. If the
// workflow requires launch approval, the caller must use RunWithResolver
// instead.
func Run(ctx context.Context, wf *Workflow) *Conclusion {
	if !wf.AutoApprove {
		// Without a resolver, the launch gate cannot be presented. Fail
		// closed rather than running an un-reviewed workflow.
		return &Conclusion{Status: "failed", Error: "workflow requires launch approval (use RunWithResolver)"}
	}
	rc := newRunContext(wf)
	res := execute(ctx, rc, wf.Root, 0)
	return &Conclusion{
		Status:  res.Status,
		Global:  rc.Global,
		Results: rc.Results,
		States:  rc.finalStates(),
		Error:   res.Error,
	}
}

// internalResult is the internal outcome of executing any subtree.
type internalResult struct {
	Status string // "ok" | "failed" | "cancelled"
	Error  string
}

// execute runs one node in the tree and returns its internal result.
// iter is the current loop iteration (0 for non-loop execution).
func execute(ctx context.Context, rc *RunContext, n *Node, iter int) *internalResult {
	if ctx.Err() != nil {
		return &internalResult{Status: "cancelled", Error: "context cancelled"}
	}
	switch n.Type {
	case NodeSequence:
		return executeSequence(ctx, rc, n, iter)
	case NodeParallel:
		return executeParallel(ctx, rc, n, iter)
	case NodeLoop:
		return executeLoop(ctx, rc, n)
	case NodeState:
		return executeState(ctx, rc, n, iter)
	}
	return &internalResult{Status: "failed", Error: "unknown node type: " + n.Type}
}

// executeGate runs a gate state and records the outcome. Deny/cancel
// propagates as a failed result (the parent routes via on_reject).
func executeGate(ctx context.Context, rc *RunContext, n *Node) *internalResult {
	if rc.GateResolver == nil {
		return &internalResult{Status: "failed", Error: fmt.Sprintf("gate %q requires a gate resolver", nodeID(n))}
	}
	switch n.Subkind {
	case GatePermission:
		ok, err := runGatePermission(ctx, rc, n, rc.GateResolver)
		if err != nil {
			return &internalResult{Status: "failed", Error: err.Error()}
		}
		if !ok {
			return &internalResult{Status: "failed", Error: fmt.Sprintf("gate %q denied", nodeID(n))}
		}
		return &internalResult{Status: "ok"}
	case GateAsk:
		ans, err := runGateAsk(ctx, rc, n, rc.GateResolver)
		if err != nil {
			return &internalResult{Status: "failed", Error: err.Error()}
		}
		if ans == nil {
			return &internalResult{Status: "failed", Error: fmt.Sprintf("gate %q cancelled", nodeID(n))}
		}
		return &internalResult{Status: "ok"}
	default:
		return &internalResult{Status: "failed", Error: "unknown gate subkind: " + n.Subkind}
	}
}

// executeSequence runs the children in order — the v1 execution model is
// the linear spine. Routing siblings (on_error) jump to the named sibling
// in the same sequence.
func executeSequence(ctx context.Context, rc *RunContext, seq *Node, iter int) *internalResult {
	// The set of siblings we've already run (to skip the on_error handler
	// before it's re-run), plus the index pointer for routing.
	for i := 0; i < len(seq.Children); i++ {
		if ctx.Err() != nil {
			return &internalResult{Status: "cancelled", Error: "context cancelled"}
		}
		child := seq.Children[i]
		res := execute(ctx, rc, child, iter)
		if res.Status == "cancelled" {
			return res
		}
		if res.Status == "failed" {
			// Routing sibling: jump to the named sibling exactly once.
			if child.OnError != "" {
				if target := findSibling(seq, child.OnError); target != nil {
					res2 := execute(ctx, rc, target, iter)
					if res2.Status == "cancelled" {
						return res2
					}
					// Continue with the sibling after the handler.
					for j := i + 1; j < len(seq.Children); j++ {
						if seq.Children[j] == target {
							i = j
							break
						}
					}
					continue
				}
			}
			return res
		}
	}
	return &internalResult{Status: "ok"}
}

func findSibling(seq *Node, id string) *Node {
	for _, c := range seq.Children {
		if nodeID(c) == id {
			return c
		}
	}
	return nil
}

// nodeID returns the stable identifier used for routing references — the
// explicit id, or the state name for states, or the type for structural
// nodes.
func nodeID(n *Node) string {
	if n.ID != "" {
		return n.ID
	}
	if n.Name != "" {
		return n.Name
	}
	return n.Type
}

// executeLoop re-executes the body fresh per iteration. Body scratch is
// not persisted to global state on exhaustion. -1 = infinite.
func executeLoop(ctx context.Context, rc *RunContext, n *Node) *internalResult {
	max := n.MaxIterations
	if max == 0 {
		max = 1 // validator rejects 0, default is 1
	}
	for iter := 1; ; iter++ {
		if max >= 0 && iter > max {
			// Exhausted: routing via on_exhausted if set.
			return loopExhausted(ctx, rc, n)
		}
		if ctx.Err() != nil {
			return &internalResult{Status: "cancelled", Error: "context cancelled"}
		}
		res := execute(ctx, rc, n.Body, iter)
		if res.Status == "cancelled" {
			return res
		}
		if res.Status == "ok" {
			return &internalResult{Status: "ok"}
		}
		// Failure: retry — but only if the body didn't declare a finish
		// condition. v1: always retry until exhaustion (no success
		// condition is expressed today, loops exit on success).
	}
}

// loopExhausted handles loop exhaustion: on_exhausted routing or a failed
// result. Note: exhaustion is NOT an abortable scenario — it's a normal
// branch/state outcome, matching per-branch error semantics.
func loopExhausted(ctx context.Context, rc *RunContext, n *Node) *internalResult {
	if n.OnExhausted != "" {
		// The sibling target is in the same enclosing sequence — handled
		// by the parent. Return a normal failure so the parent's routing
		// kicks in; the sibling handler is the OnError sibling.
		return &internalResult{Status: "failed", Error: fmt.Sprintf("loop %q exhausted after max_iterations", nodeLabel(n))}
	}
	return &internalResult{Status: "failed", Error: fmt.Sprintf("loop %q exhausted after max_iterations", nodeLabel(n))}
}

// executeState runs a single state leaf and emits status events.
func executeState(ctx context.Context, rc *RunContext, n *Node, iter int) *internalResult {
	timeout := time.Duration(n.TimeoutMs) * time.Millisecond
	stateID := nodeID(n)
	branchID := ancestorBranchID(ctx)
	rc.setSnapshot(stateID, iter, "running", n.Kind, 0)
	start := time.Now()
	res := executeStateInner(ctx, rc, n, iter, timeout)
	dur := time.Since(start).Milliseconds()
	status := "done"
	if res.Status == "failed" {
		status = "failed"
	}
	rc.setSnapshot(stateID, iter, status, n.Kind, dur)
	rc.recordState(&StateRecord{
		ID:   stateID,
		BranchID: branchID,
		Status:   status,
		Kind:     n.Kind,
		DurationMs: dur,
		OutputPreview: previewOf(rc, stateID),
	})
	if res.Status != "ok" {
		rc.emit(fmtEvent(EventFailed, rc.Workflow.ID, FailedPayload{StateID: stateID, Error: res.Error}))
	}
	return res
}

// ancestorBranchID reads the branch id stamped on the branch's context.
func ancestorBranchID(ctx context.Context) string {
	v := ctx.Value(branchIDKey{})
	if s, ok := v.(string); ok {
		return s
	}
	return ""
}

// branchIDKey is the context-value type used to stamp the current branch id.
type branchIDKey struct{}

// branchCtx attaches the branch id to a derived context.
func branchCtx(ctx context.Context, branchID string) context.Context {
	return context.WithValue(ctx, branchIDKey{}, branchID)
}

// previewOf pulls a bounded preview of the state's recorded output.
func previewOf(rc *RunContext, stateID string) string {
	out, _ := rc.outputs()[stateID]
	if out == nil {
		return ""
	}
	b, err := json.Marshal(out)
	if err != nil {
		return ""
	}
	if len(b) > MaxOutputBytes {
		b = b[:MaxOutputBytes]
	}
	return string(b)
}

func executeStateInner(ctx context.Context, rc *RunContext, n *Node, iter int, timeout time.Duration) *internalResult {
	switch n.Kind {
	case KindGate:
		return executeGate(ctx, rc, n)
	case KindModel:
		return executeModel(ctx, rc, n)
	case KindArgv:
		spec := StateSpec{
			Command: n.Command,
			Cwd:     ".",
			Env:     n.Env,
			Wrap:    n.Wrap,
			Timeout: timeout,
		}
		if len(n.Input) > 0 {
			inputFile, err := writeInputFile(rc, n.Input)
			if err != nil {
				return &internalResult{Status: "failed", Error: err.Error()}
			}
			defer removeFile(inputFile)
			spec.Command = append(append([]string{}, n.Command...), "--input", inputFile)
		}
		out := RunState(ctx, spec)
		rc.setOutput(stateID(n), out)
		if out.Status != "ok" && n.FailureMode != FailureContinueOnFailure {
			return &internalResult{Status: "failed", Error: out.Error}
		}
		return &internalResult{Status: "ok"}
	case KindCode:
		// Inline or file-backed code.
		code := n.Inline
		if n.File != "" {
			code = n.File
		}
		spec := StateSpec{
			Code:    code,
			Lang:    rc.Workflow.Executor.Language,
			Cwd:     ".",
			Env:     n.Env,
			Timeout: timeout,
		}
		out := RunState(ctx, spec)
		rc.setOutput(stateID(n), out)
		if out.Status != "ok" && n.FailureMode != FailureContinueOnFailure {
			return &internalResult{Status: "failed", Error: out.Error}
		}
		return &internalResult{Status: "ok"}
	default:
		return &internalResult{Status: "failed", Error: "unsupported state kind: " + n.Kind}
	}
}

// writeInputFile builds the JSON input document for states that declared
// declared inputs. argv states receive it via --input <path>.
func writeInputFile(rc *RunContext, inputs []string) (string, error) {
	payload := map[string]any{}
	for _, ref := range inputs {
		if len(ref) < len("outputs.") || ref[:len("outputs.")] != "outputs." {
			return "", fmt.Errorf("input %q must reference an output (outputs.<state_id>)", ref)
		}
		id := ref[len("outputs."):]
		v, ok := rc.outputs()[id]
		if !ok {
			return "", fmt.Errorf("input %q references missing output (outputs.%s)", ref, id)
		}
		payload[ref] = v
	}
	tmp, err := os.CreateTemp("", "workflow-input-*.json")
	if err != nil {
		return "", err
	}
	enc := json.NewEncoder(tmp)
	if err := enc.Encode(payload); err != nil {
		tmp.Close()
		os.Remove(tmp.Name())
		return "", err
	}
	tmp.Close()
	return tmp.Name(), nil
}

func removeFile(path string) {
	if path != "" {
		os.Remove(path)
	}
}
// branchOutcome is the internal record of a branch's resolution.
type branchOutcome struct {
	id     string
	status string // "concluded" | "errored"
	err    string
	start  time.Time
	end    time.Time
}

// executeParallel runs branches concurrently. join: wait waits for all
// branches; race completes at the first resolution (losers are killed).
// outcomes: fail_on_error requires every branch concluded ok; any_success
// requires at least one. abort_strategy: greedy kills everything on the
// first abortable scenario (any branch errored); deferred waits for all
// branches to resolve, then applies the outcome. Hard cancels (user kill)
// always propagate immediately regardless of strategy.
func executeParallel(ctx context.Context, rc *RunContext, n *Node, iter int) *internalResult {
	join := n.Join
	if join == "" {
		join = JoinWait
	}
	outcomes := n.Outcomes
	if outcomes == "" {
		outcomes = OutcomeFailOnError
	}
	strategy := n.AbortStrategy
	if strategy == "" {
		strategy = AbortGreedy
	}
	numBranches := len(n.Branches)

	type rawResult struct {
		idx    int
		id     string
		status string
		err    string
		start  time.Time
		end    time.Time
	}
	results := make(chan rawResult, numBranches)

	pctx, pcancel := context.WithCancel(ctx)
	defer pcancel()

	for i, br := range n.Branches {
		i, br := i, br
		go func() {
			start := time.Now()
			res := execute(branchCtx(pctx, br.ID), rc, br.Body, iter)
			end := time.Now()
			rec := rawResult{idx: i, id: br.ID, status: "concluded", start: start, end: end}
			if res.Status != "ok" {
				rec.status = "errored"
				rec.err = res.Error
			}
			results <- rec
		}()
	}

	collected := make([]*branchOutcome, numBranches)
	collectedCount := 0
	var raceWinner *branchOutcome
	winnerRecorded := false
	for collectedCount < numBranches {
		select {
		case rec := <-results:
			bo := &branchOutcome{
				id: rec.id, status: rec.status, err: rec.err, start: rec.start, end: rec.end,
			}
			collected[rec.idx] = bo
			collectedCount++
			// First arrived branch — the race winner.
			if !winnerRecorded {
				winnerRecorded = true
				raceWinner = bo
			}
			// Race: lock in the first resolution immediately.
			if join == JoinRace {
				pcancel()
			}
			// Greedy: abort on first deciding scenario. For fail_on_error,
			// an errored branch is decisive; for any_success, a concluded
			// branch is decisive. In both cases kill in-flight branches.
			if strategy == AbortGreedy && join != JoinRace {
				if (outcomes == OutcomeFailOnError && rec.status == "errored") ||
					(outcomes == OutcomeAnySuccess && rec.status == "concluded") {
					pcancel()
				}
			}
		case <-ctx.Done():
			pcancel()
			for collectedCount < numBranches {
				<-results
				collectedCount++
			}
			return &internalResult{Status: "cancelled", Error: "context cancelled"}
		}
	}

	// Compute the outcome.
	firstErrored := ""
	anyConcluded := false
	allConcluded := true
	for _, bo := range collected {
		if bo == nil {
			continue
		}
		rc.recordBranch(bo)
		if bo.status == "errored" {
			allConcluded = false
			if firstErrored == "" {
				firstErrored = fmt.Sprintf("branch %q failed: %s", bo.id, bo.err)
			}
		} else {
			anyConcluded = true
		}
	}

	if join == JoinRace {
		if raceWinner == nil {
			return &internalResult{Status: "failed", Error: "race aborted"}
		}
		if raceWinner.status == "concluded" {
			return &internalResult{Status: "ok"}
		}
		return &internalResult{Status: "failed", Error: raceWinner.err}
	}

	// Wait mode.
	if outcomes == OutcomeAnySuccess {
		if anyConcluded {
			return &internalResult{Status: "ok"}
		}
		if firstErrored == "" {
			firstErrored = "parallel failed"
		}
		return &internalResult{Status: "failed", Error: firstErrored}
	}
	if allConcluded {
		return &internalResult{Status: "ok"}
	}
	if firstErrored == "" {
		firstErrored = "parallel failed"
	}
	return &internalResult{Status: "failed", Error: firstErrored}
}

// recordBranch stores a branch outcome for the conclusion.
func (rc *RunContext) recordBranch(bo *branchOutcome) {
	rc.mu.Lock()
	defer rc.mu.Unlock()
	rc.Results[bo.id] = &BranchResult{
		ID:      bo.id,
		Status:  bo.status,
		Error:   bo.err,
		Started: bo.start,
		Ended:   bo.end,
	}
}
