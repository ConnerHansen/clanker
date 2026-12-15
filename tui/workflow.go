package tui

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"strings"
	"time"

	"clankerv2/agent"
	"clankerv2/agent/tools"
	"clankerv2/data"
	"clankerv2/workflow"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
)

// workflowEventMsg wraps a WorkflowEvent on the response channel so the TUI
// can dispatch it in the Update switch (and re-arm the FIFO listener).
type workflowEventMsg struct{ ev workflow.WorkflowEvent }

// workflowLinger is how long a terminal entry stays in the status bar after a
// workflow ends, mirroring the subagent linger window.
const workflowLinger = 5 * time.Second

// workflowFeed is one workflow's live statusbar entry. fed by the workflow
// events; id is the workflow id (not a node id).
type workflowFeed struct {
	id        string
	name      string
	status    string // "pending" | "running" | "done" | "failed" | "cancelled"
	startedAt time.Time
	endedAt   time.Time
	states    []workflowStateFeed
	createdAt time.Time
}

// workflowStateChips renders all chips for one feed.
func (f *workflowFeed) chips() []string {
	var parts []string
	for _, s := range f.states {
		parts = append(parts, workflowStateStyle(s).Render(workflowStateLabel(s)))
	}
	return parts
}

func (f *workflowFeed) label() string {
	switch f.status {
	case "pending":
		return "pending"
	case "running":
		return "running"
	case "done":
		return "done"
	case "failed":
		return "failed"
	case "cancelled":
		return "cancelled"
	}
	return f.status
}

func (f *workflowFeed) elapsed() string {
	if f.startedAt.IsZero() {
		return ""
	}
	end := time.Now()
	if !f.endedAt.IsZero() {
		end = f.endedAt
	}
	return end.Sub(f.startedAt).Truncate(time.Second).String()
}

func (f *workflowFeed) isTerminal() bool {
	switch f.status {
	case "done", "failed", "cancelled":
		return true
	}
	return false
}

// workflowStateFeed is one node-level state within a workflow run.
type workflowStateFeed struct {
	StateID    string
	BranchID   string
	InstanceID string
	Status     string // "pending" | "running" | "done" | "failed"
	Kind       string // "argv" | "code" | "model" | "gate"
	DurationMs int64
}

// workflowStateStyle maps a state status/kind to a style.
// green=executing, blue=waiting on gate, purple=model, gray=pending,
// red=failed, dark green=done.
func workflowStateStyle(s workflowStateFeed) lipgloss.Style {
	switch s.Status {
	case "failed":
		return styleWfStateFailed
	case "done":
		return styleWfStateDone
	case "pending":
		return styleWfStatePending
	case "running":
		switch s.Kind {
		case workflow.KindModel:
			return styleWfStateModel
		case workflow.KindGate:
			return styleWfStateGate
		default:
			return styleWfStateRunning
		}
	}
	return styleWfStatePending
}

// workflowStateLabel renders one state's short label.
func workflowStateLabel(s workflowStateFeed) string {
	label := s.StateID
	if s.InstanceID != "" && s.InstanceID != s.StateID+".0" {
		// Loop iterations: show instance id ("s1.2") instead of bare state id.
		label = s.InstanceID
	}
	switch s.Status {
	case "done":
		return label + " ✓"
	case "failed":
		return label + " ✗"
	case "pending":
		return label + " ·"
	case "running":
		return label + " ▸"
	}
	return label
}

// workflowFeedStyle renders the workflow's statusbar chip.
func workflowFeedStyle(f *workflowFeed) lipgloss.Style {
	switch f.status {
	case "done":
		return styleWfDone
	case "failed", "cancelled":
		return styleWfFailed
	case "running":
		return styleWfRunning
	default:
		return styleWfPending
	}
}

// workflowSeparator joins state chips (no spaces, like subagent entries).
const workflowSeparator = "|"

// mergeWorkflowStates folds an EventStates snapshot into the feeds. Unknown
// workflow ids are ignored (a snapshot for an unknown run would leave a
// ghost entry). The snapshot's full [states] list replaces the feed's state
// list (snapshot semantics; states not in the list are dropped — e.g. after a
// terminal event the UI clears them).
func (m *Model) mergeWorkflowStates(ev workflow.WorkflowEvent) {
	if ev.Kind != workflow.EventStates {
		return
	}
	// Unit tests may pass pointers; tolerate either.
	payload, ok := ev.Payload.(workflow.StatesPayload)
	if !ok {
		if sp, ok2 := ev.Payload.(*workflow.StatesPayload); ok2 {
			payload = *sp
		} else {
			return
		}
	}
	f := m.workflowFeedByID(ev.Workflow)
	if f == nil {
		return
	}
	f.states = make([]workflowStateFeed, 0, len(payload.States))
	for _, st := range payload.States {
		f.states = append(f.states, workflowStateFeed{
			StateID:    st.StateID,
			BranchID:   st.BranchID,
			InstanceID: st.InstanceID,
			Status:     st.Status,
			Kind:       st.Kind,
			DurationMs: st.DurationMs,
		})
	}
}

// workflowFeedByID finds one workflow feed by id.
func (m *Model) workflowFeedByID(id string) *workflowFeed {
	for _, f := range m.workflowFeeds {
		if f.id == id {
			return f
		}
	}
	return nil
}

// upsertWorkflowFeed creates or updates a feed from an EventStarted.
func (m *Model) upsertWorkflowFeed(ev workflow.WorkflowEvent) *workflowFeed {
	id := ev.Workflow
	var f *workflowFeed
	for _, existing := range m.workflowFeeds {
		if existing.id == id {
			f = existing
			break
		}
	}
	if f == nil {
		f = &workflowFeed{id: id, status: "pending", startedAt: time.Now(), createdAt: time.Now()}
		m.workflowFeeds = append(m.workflowFeeds, f)
	}
	if ev.Kind == workflow.EventStarted {
		if sp, ok := ev.Payload.(workflow.StartedPayload); ok {
			f.name = sp.Name
			if f.startedAt.IsZero() {
				f.startedAt = ev.Timestamp
			}
		}
		if f.startedAt.IsZero() {
			f.startedAt = ev.Timestamp
		}
		f.status = "running"
	}
	return f
}

// handleWorkflowEvent routes a single WorkflowEvent into the feed model.
func (m *Model) handleWorkflowEvent(ev workflow.WorkflowEvent) {
	switch ev.Kind {
	case workflow.EventStarted:
		m.upsertWorkflowFeed(ev)
	case workflow.EventStates:
		// Merge into the feed; if the feed is missing, create a stub so the
		// snapshot is visible (defensive — EventStarted should always precede).
		if m.workflowFeedByID(ev.Workflow) == nil {
			m.upsertWorkflowFeed(ev)
		}
		m.mergeWorkflowStates(ev)
	case workflow.EventFinished, workflow.EventFailed:
		f := m.workflowFeedByID(ev.Workflow)
		if f == nil {
			f = &workflowFeed{id: ev.Workflow, startedAt: time.Now(), createdAt: time.Now()}
			m.workflowFeeds = append(m.workflowFeeds, f)
		}
		if ev.Kind == workflow.EventFinished {
			if fp, ok := ev.Payload.(workflow.FinishedPayload); ok {
				switch fp.Status {
				case "ok":
					f.status = "done"
				case "cancelled":
					f.status = "cancelled"
				default:
					f.status = "failed"
				}
			} else {
				f.status = "done"
			}
			// Final empty snapshot: the bar shows only the head row during linger.
			f.states = nil
		} else {
			// EventFailed: finalize as failed. A finished-style event already ran
			// through EventFinished above (or did not); treat this as terminal.
			f.status = "failed"
		}
		if f.endedAt.IsZero() {
			f.endedAt = time.Now()
		}
	}
}

// activeWorkflowFeeds returns non-terminal feeds in creation order.
func (m *Model) activeWorkflowFeeds() []*workflowFeed {
	var out []*workflowFeed
	for _, f := range m.workflowFeeds {
		if !f.isTerminal() {
			out = append(out, f)
		}
	}
	return out
}

// statusbarWorkflowFeeds returns active feeds plus terminal feeds inside
// their linger window.
func (m *Model) statusbarWorkflowFeeds() []*workflowFeed {
	now := time.Now()
	var out []*workflowFeed
	for _, f := range m.workflowFeeds {
		if !f.isTerminal() || now.Sub(f.endedAt) < workflowLinger {
			out = append(out, f)
		}
	}
	return out
}

// pruneWorkflowFeeds drops terminal feeds past their linger window.
func (m *Model) pruneWorkflowFeeds() {
	now := time.Now()
	kept := make([]*workflowFeed, 0, len(m.workflowFeeds))
	for _, f := range m.workflowFeeds {
		if !f.isTerminal() || now.Sub(f.endedAt) < workflowLinger {
			kept = append(kept, f)
		}
	}
	m.workflowFeeds = kept
}

// renderWorkflowBar builds the workflow status line (top border + one row of
// entries) for the main view, mirroring renderSubagentBar. Returns "" when
// there is nothing to show, which hides the bar entirely.
func (m *Model) renderWorkflowBar() string {
	feeds := m.statusbarWorkflowFeeds()
	if len(feeds) == 0 || m.components.width < 16 {
		return ""
	}
	usable := m.components.width - 2

	var parts []string
	for _, f := range feeds {
		id := f.id
		if f.name != "" && f.name != f.id {
			id = fmt.Sprintf("%s · %s", f.id, f.name)
		}
		label := fmt.Sprintf("%s %s", id, f.label())
		if e := f.elapsed(); e != "" {
			label += " " + e
		}
		head := workflowFeedStyle(f).Render(label)
		// State chips inline (truncated to fit with the head).
		chips := f.chips()
		if len(chips) > 0 {
			candidate := head + " " + strings.Join(chips, workflowSeparator)
			if lipgloss.Width(candidate) <= usable {
				head = candidate
			} else {
				// Show only as many chips as fit under the remaining budget.
				budget := usable - lipgloss.Width(head) - 1
				shown := 0
				for i, c := range chips {
					sepWidth := 0
					if i > 0 {
						sepWidth = lipgloss.Width(workflowSeparator)
					}
					needed := lipgloss.Width(c) + sepWidth
					if budget >= needed {
						shown = i + 1
						budget -= needed
					} else {
						break
					}
				}
				if shown > 0 {
					head = head + " " + strings.Join(chips[:shown], workflowSeparator)
				}
			}
		}
		parts = append(parts, head)
	}

	line := lipgloss.NewStyle().Width(m.components.width).Render(strings.Join(parts, " "))
	return lipgloss.NewStyle().
		Border(lipgloss.NormalBorder(), true, false, false, false).
		BorderForeground(userBorder).
		Width(m.components.width).
		Render(line)
}

// tuiWorkflowResolver adapts the TUI's prompt registries to workflow.GateResolver:
// permission requests render through the existing permission overlay (with an
// optional alt-viewport payload for the mermaid doc / gate content); ask
// requests render through the existing system-ask form (gate questions are
// mapped to ask-form questions).
type tuiWorkflowResolver struct {
	model *Model
}

func (r *tuiWorkflowResolver) Permission(_ context.Context, req workflow.PermissionRequest) (bool, error) {
	result := agent.RequestPermission(
		r.model.ResponseChan,
		tools.PermissionRequestSpec{
			AgentID:  "main",
			Tool:     "workflow",
			Action:   "execute",
			Prompt:   req.Prompt,
			Viewport: mapViewport(req.Viewport),
		},
	)
	return strings.HasPrefix(result, "Operation approved"), nil
}

func (r *tuiWorkflowResolver) Ask(_ context.Context, req workflow.AskRequest) (*workflow.AskAnswer, error) {
	rawQuestions := make([]any, 0, len(req.Questions))
	for _, q := range req.Questions {
		raw := map[string]any{
			"id":     q.ID,
			"type":   q.Type,
			"prompt": q.Prompt,
		}
		if q.Type == "confirm" && len(q.Options) == 0 {
			// Confirm questions need options to render in the form; inject defaults.
			raw["options"] = []any{
				map[string]any{"label": "Yes", "value": "yes"},
				map[string]any{"label": "No", "value": "no"},
			}
		} else if len(q.Options) > 0 {
			opts := make([]any, 0, len(q.Options))
			for _, label := range q.Options {
				opts = append(opts, map[string]any{"label": label, "value": label})
			}
			raw["options"] = opts
		}
		raw["allow_free_form"] = q.AllowFreeForm
		rawQuestions = append(rawQuestions, raw)
	}
	result := agent.AskUser(r.model.ResponseChan, tools.AskUserSpec{AgentID: "main", Questions: rawQuestions})

	// Parse the JSON envelope: success / cancelled / error.
	var env struct {
		Status  string               `json:"status"`
		Answers map[string]string    `json:"answers"`
		Error   string               `json:"error"`
	}
	if err := json.Unmarshal([]byte(result), &env); err != nil {
		return nil, fmt.Errorf("workflow gate ask: failed to parse answer envelope: %v", err)
	}
	switch env.Status {
	case "success":
		ans := &workflow.AskAnswer{Answers: map[string]any{}}
		for k, v := range env.Answers {
			ans.Answers[k] = v
		}
		return ans, nil
	case "cancelled":
		return nil, nil
	default:
		if env.Error == "" {
			env.Error = "unknown error"
		}
		return nil, fmt.Errorf("workflow gate ask: %s", env.Error)
	}
}

// mapViewport converts the workflow's viewport payload to the data type the
// TUI renders.
func mapViewport(v *workflow.PermissionViewport) *data.PermissionViewport {
	if v == nil {
		return nil
	}
	return &data.PermissionViewport{
		Kind:    v.Kind,
		Title:   v.Title,
		Content: v.Content,
	}
}

// workflowEventSink forwards workflow events onto the TUI's response channel
// wrapped as workflowEventMsg (so Update can dispatch them). Non-blocking:
// drops events when the channel is full so a stalled UI never wedges the run.
type workflowEventSink struct {
	channel chan any
}

func (s *workflowEventSink) Emit(ev workflow.WorkflowEvent) {
	wrapped := workflowEventMsg{ev: ev}
	select {
	case s.channel <- wrapped:
	default:
		log.Printf("[workflow] TUI response channel full; dropped %s event", ev.Kind)
	}
}

// runWorkflowCommand is the /workflow launcher: the argument is either a
// workflow name (looked up in the discovered roster) or a path to a .json
// document. On validation errors it prints them and returns; otherwise it
// launches the workflow on a goroutine that streams events through the sink.
func (m *Model) runWorkflowCommand(args string) (tea.Model, tea.Cmd) {
	m.components.input.Reset()
	m.listMode = listModeNone

	args = strings.TrimSpace(args)
	if args == "" {
		m.ResponseChan <- data.Response{Type: "console", Message: "/workflow: usage: /workflow <name-or-path>  (try Tab to see discovered workflows)"}
		return m, nil
	}

	// Resolve the target: a discovered name wins over a path, then a bare path.
	var doc *workflow.Workflow
	var name string
	cfg := agent.GetAppConfig()
	if cfg != nil {
		if wf := workflow.FindWorkflow(cfg.Workflows, args); wf != nil {
			doc = wf.Doc
			name = wf.Name
		}
	}
	if doc == nil {
		// Fall back to a path (relative to cwd or absolute).
		if _, err := os.Stat(args); err == nil {
			d := workflow.LoadWorkflowFile(args)
			if d.Doc == nil {
				for _, diag := range d.Diagnostics {
					m.ResponseChan <- data.Response{Type: "console", Message: fmt.Sprintf("/workflow: %s", diag)}
				}
				return m, nil
			}
			doc = d.Doc
			name = d.Name
		} else {
			m.ResponseChan <- data.Response{Type: "console", Message: fmt.Sprintf("/workflow: %q not found in the discovered workflows (or not a file)", args)}
			return m, nil
		}
	}

	m.ResponseChan <- data.Response{Type: "console", Message: fmt.Sprintf("/workflow: launching %q", name)}

	ctx := context.Background()
	resolver := &tuiWorkflowResolver{model: m}
	sink := &workflowEventSink{channel: m.ResponseChan}

	go func() {
		res := workflow.RunWithEventSink(ctx, doc, resolver, sink)
		// The workflow is done (or failed). Emit the final status line.
		msg := fmt.Sprintf("/workflow: %s %s — %s", name, res.Status, workflowOutcomeSuffix(res))
		m.ResponseChan <- data.Response{Type: "console", Message: msg}
	}()
	return m, nil
}

// workflowOutcomeSuffix returns the reason string for a conclusion.
func workflowOutcomeSuffix(res *workflow.Conclusion) string {
	if res == nil {
		return "unknown outcome"
	}
	if res.Error != "" {
		return sanitizeForLog(res.Error)
	}
	return "finished"
}

// sanitizeForLog keeps the console line single-line and short.
func sanitizeForLog(s string) string {
	if len(s) > 200 {
		s = s[:200] + "…"
	}
	return strings.ReplaceAll(s, "\n", " ")
}

