package tui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

func liveToolMessage(name string, success bool) ChatMessage {
	return ChatMessage{Role: "tool", Content: name, ToolOK: &success, ToolArgs: map[string]any{"path": "x.go"}, ToolPreview: "updated x.go"}
}

func newToolChainTestModel(height int, history []ChatMessage) Model {
	model := NewTestModel(height, nil)
	model.state.history = history
	model.components.width = 80
	model.renderHistory()
	model.setMainViewportContent(model.state.renderedContent, 0)
	model.components.mainViewport.GotoTop()
	return model
}

func clickToolChainHeader(t *testing.T, model *Model) tea.MouseClickMsg {
	t.Helper()
	if len(model.state.chainHeaders) != 1 {
		t.Fatalf("expected one chain header, got %d", len(model.state.chainHeaders))
	}
	header := model.state.chainHeaders[0]
	vp := &model.components.mainViewport
	row := header.fullLine - model.state.loadedStart - vp.YOffset()
	if row < 0 || row >= vp.Height() {
		t.Fatalf("header is not visible: full line %d, window start %d, offset %d, height %d", header.fullLine, model.state.loadedStart, vp.YOffset(), vp.Height())
	}
	return tea.MouseClickMsg{X: 1, Y: row, Button: tea.MouseLeft}
}

func updateToolChainModel(t *testing.T, model *Model, msg tea.Msg) {
	t.Helper()
	updated, _ := model.Update(msg)
	adopt(model, updated)
}

func TestToolChainClickExpandsAndCollapses(t *testing.T) {
	history := []ChatMessage{
		{Role: "response", Content: strings.Repeat("before\n", 12)},
		liveToolMessage("system-read", true),
		liveToolMessage("system-modify", true),
	}
	model := newToolChainTestModel(8, history)
	model.components.mainViewport.SetYOffset(model.state.chainHeaders[0].fullLine - 2)
	click := clickToolChainHeader(t, &model)
	headerLine := model.state.chainHeaders[0].fullLine

	updateToolChainModel(t, &model, click)
	if !model.state.expandedToolChains[toolChainID{start: 1}] {
		t.Fatal("left-click on header did not expand the chain")
	}
	if !strings.Contains(model.state.renderedContent, "▾ 2 tools called") || !strings.Contains(model.state.renderedContent, "Parameters:") {
		t.Fatal("expanded chain does not contain its arrow and full tool details")
	}
	if got, want := model.components.mainViewport.YOffset(), headerLine-click.Y; got != want {
		t.Fatalf("header moved after expansion: offset %d, want %d", got, want)
	}

	updateToolChainModel(t, &model, click)
	if len(model.state.expandedToolChains) != 0 || !strings.Contains(model.state.renderedContent, "▸ 2 tools called") {
		t.Fatal("second header click did not collapse the chain")
	}
	if strings.Contains(model.state.renderedContent, "Parameters:") {
		t.Fatal("collapsed chain still contains expanded tool details")
	}
}

func TestToolChainClickInTailWindow(t *testing.T) {
	history := make([]ChatMessage, 0, 22)
	for i := 0; i < 20; i++ {
		history = append(history, ChatMessage{Role: "response", Content: "history line"})
	}
	history = append(history, liveToolMessage("system-read", true), liveToolMessage("bash-cmd", false))
	model := newToolChainTestModel(6, history)
	start := mainWindowStart(len(model.state.renderedLines), model.components.mainViewport.Height(), false)
	model.setMainViewportContent(tailWindow(model.state.renderedLines, model.components.mainViewport.Height()), start)
	model.components.mainViewport.GotoBottom()
	if start == 0 {
		t.Fatal("test did not produce a tail window")
	}
	model.components.mainViewport.SetYOffset(model.state.chainHeaders[0].fullLine - start)

	click := clickToolChainHeader(t, &model)
	updateToolChainModel(t, &model, click)
	if !model.state.expandedToolChains[toolChainID{start: 20}] {
		t.Fatal("tail-window header click toggled the wrong chain or did not toggle")
	}
}

func TestToolChainClickRejectsInvalidEvents(t *testing.T) {
	history := []ChatMessage{liveToolMessage("system-read", true), liveToolMessage("system-modify", true)}
	for _, test := range []struct {
		name   string
		mutate func(*Model, *tea.MouseClickMsg)
	}{
		{name: "right button", mutate: func(_ *Model, msg *tea.MouseClickMsg) { msg.Button = tea.MouseRight }},
		{name: "outside header", mutate: func(model *Model, msg *tea.MouseClickMsg) { msg.Y++ }},
		{name: "overlay", mutate: func(model *Model, _ *tea.MouseClickMsg) { model.listMode = listModePermission }},
		{name: "other viewport", mutate: func(model *Model, _ *tea.MouseClickMsg) {
			model.components.activeViewport = &model.components.permissionViewport
		}},
		{name: "stale content", mutate: func(model *Model, _ *tea.MouseClickMsg) {
			model.state.history = append(model.state.history, ChatMessage{Role: "response", Content: "new"})
			model.renderHistory()
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			model := newToolChainTestModel(8, history)
			click := clickToolChainHeader(t, &model)
			test.mutate(&model, &click)
			updateToolChainModel(t, &model, click)
			if len(model.state.expandedToolChains) != 0 {
				t.Fatal("invalid click expanded a chain")
			}
		})
	}
}

func TestToolChainTogglePreservesHeaderAfterTick(t *testing.T) {
	history := []ChatMessage{liveToolMessage("system-read", true), liveToolMessage("system-modify", true)}
	model := newToolChainTestModel(8, history)
	click := clickToolChainHeader(t, &model)
	updateToolChainModel(t, &model, click)
	before := model.components.mainViewport.YOffset()
	updateToolChainModel(t, &model, tickMsg{})
	if got := model.components.mainViewport.YOffset(); got != before {
		t.Fatalf("tick moved expanded header: offset %d, want %d", got, before)
	}
}

func TestToolChainRejectsSoftWrappedViewport(t *testing.T) {
	history := []ChatMessage{liveToolMessage("system-read", true), liveToolMessage("system-modify", true)}
	model := newToolChainTestModel(8, history)
	model.components.mainViewport.SoftWrap = true
	updateToolChainModel(t, &model, clickToolChainHeader(t, &model))
	if len(model.state.expandedToolChains) != 0 {
		t.Fatal("soft-wrapped viewport toggle produced unreliable coordinates")
	}
}

func TestMainWindowStart(t *testing.T) {
	for _, test := range []struct {
		lines, height int
		full          bool
		want          int
	}{
		{lines: 100, height: 10, want: 80},
		{lines: 20, height: 10, want: 0},
		{lines: 100, height: 0, want: 0},
		{lines: 100, height: 10, full: true, want: 0},
	} {
		if got := mainWindowStart(test.lines, test.height, test.full); got != test.want {
			t.Errorf("mainWindowStart(%d, %d, %v) = %d, want %d", test.lines, test.height, test.full, got, test.want)
		}
	}
}
func TestToolChainExpansionSurvivesLaterHistoryUpdate(t *testing.T) {
	history := []ChatMessage{liveToolMessage("system-read", true), liveToolMessage("system-modify", true)}
	model := newToolChainTestModel(8, history)
	updateToolChainModel(t, &model, clickToolChainHeader(t, &model))
	headerLine := model.state.chainHeaders[0].fullLine
	row := headerLine - model.components.mainViewport.YOffset()

	model.state.history = append(model.state.history,
		ChatMessage{Role: "response", Content: strings.Repeat("later response\n", 40)},
		liveToolMessage("system-execute", true),
	)
	model.renderHistory()
	updated, _ := model.handleTick()
	adopt(&model, updated)

	if !model.state.expandedToolChains[toolChainID{start: 0}] {
		t.Fatal("later history update collapsed the chain")
	}
	if got := model.state.chainHeaders[0].fullLine - model.components.mainViewport.YOffset(); got != row {
		t.Fatalf("later history update moved clicked header to row %d, want %d", got, row)
	}
}
func TestToolChainExpansionSessionLifecycle(t *testing.T) {
	history := []ChatMessage{liveToolMessage("system-read", true), liveToolMessage("system-modify", true)}
	model := newToolChainTestModel(8, history)
	updateToolChainModel(t, &model, clickToolChainHeader(t, &model))
	if len(model.state.expandedToolChains) != 1 {
		t.Fatal("expected expanded chain before session lifecycle check")
	}

	model.state.history = append(model.state.history, liveToolMessage("system-execute", true))
	model.renderHistory()
	if !model.state.expandedToolChains[toolChainID{start: 0}] {
		t.Fatal("same-session append cleared expansion")
	}

	model.SetSession(nil, nil)
	if len(model.state.expandedToolChains) != 0 {
		t.Fatal("session load retained expanded chains")
	}
}
