package tui

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
)

// toolChainID identifies a run by its first source-history message. Appending
// another consecutive tool keeps that identity stable.
type toolChainID struct {
	start int
}

type toolChainHeader struct {
	id       toolChainID
	fullLine int
}

func renderToolChainHeader(group []historyStep, expanded bool) string {
	successCount := 0
	seen := make(map[string]bool)
	names := make([]string, 0, 3)
	for _, step := range group {
		if step.ok {
			successCount++
		}
		if !seen[step.name] && len(names) < 3 {
			seen[step.name] = true
			names = append(names, step.name)
		}
	}
	arrow := "▸"
	if expanded {
		arrow = "▾"
	}
	line := fmt.Sprintf("%s %d tools called (%s)", arrow, len(group), strings.Join(names, ", "))
	style := styleToolSuccessTitle
	if successCount == 0 {
		style = styleToolFailureTitle
	} else if successCount < len(group) {
		style = styleToolMixedTitle
	}
	return style.Render(line)
}

// setMainViewportContent is the only writer for main-feed content. The start
// line describes that exact content in full-history coordinates.
func (m *Model) setMainViewportContent(content string, start int) {
	m.components.mainViewport.SetContent(content)
	m.state.loadedRevision = m.state.historyRevision
	m.state.loadedStart = start
}

func mainWindowStart(lineCount, height int, full bool) int {
	if full || height <= 0 || lineCount <= height*2 {
		return 0
	}
	return lineCount - height*2
}

type toolChainScrollAnchor struct {
	id  toolChainID
	row int
}

func (m *Model) preserveToolChainScroll() {
	anchor := m.state.mainFeedAnchor
	if anchor == nil {
		return
	}
	for _, header := range m.state.chainHeaders {
		if header.id == anchor.id {
			m.setMainViewportContent(m.state.renderedContent, 0)
			m.components.mainViewport.SetYOffset(header.fullLine - anchor.row)
			m.state.feedScrolledBack = !m.components.mainViewport.AtBottom()
			m.state.viewUpdatedAt = m.state.contentsUpdatedAt
			return
		}
	}
	m.state.mainFeedAnchor = nil
}

func (m Model) handleToolChainClick(msg tea.MouseClickMsg) (tea.Model, tea.Cmd) {
	if msg.Button != tea.MouseLeft || m.listMode != listModeNone || m.logView || m.shellView {
		return m, nil
	}
	if (m.subagentView && len(m.activeSubagentFeeds()) > 0) || m.components.activeViewport != &m.components.mainViewport {
		return m, nil
	}
	vp := &m.components.mainViewport
	if vp.SoftWrap || msg.X < 0 || msg.X >= vp.Width() || m.state.loadedRevision != m.state.historyRevision {
		return m, nil
	}
	// View starts the main viewport at terminal row zero.
	if msg.Y < 0 || msg.Y >= vp.Height() {
		return m, nil
	}
	fullLine := m.state.loadedStart + vp.YOffset() + msg.Y
	for _, header := range m.state.chainHeaders {
		if header.fullLine == fullLine {
			m.toggleToolChain(header.id, msg.Y)
			break
		}
	}
	return m, nil
}

func (m *Model) toggleToolChain(id toolChainID, terminalRow int) {
	if m.state.expandedToolChains == nil {
		m.state.expandedToolChains = make(map[toolChainID]bool)
	}
	if m.state.expandedToolChains[id] {
		delete(m.state.expandedToolChains, id)
	} else {
		m.state.expandedToolChains[id] = true
	}
	m.renderHistory()

	var header toolChainHeader
	found := false
	for _, candidate := range m.state.chainHeaders {
		if candidate.id == id {
			header = candidate
			found = true
			break
		}
	}
	if !found {
		return
	}

	// A click is infrequent; loading full history gives the header an absolute
	// coordinate and prevents a subsequent tail-window refresh from moving it.
	m.setMainViewportContent(m.state.renderedContent, 0)
	vp := &m.components.mainViewport
	vp.SetYOffset(header.fullLine - terminalRow)
	m.state.feedScrolledBack = !vp.AtBottom()
	m.state.mainFeedAnchor = &toolChainScrollAnchor{id: id, row: terminalRow}
	m.state.viewUpdatedAt = m.state.contentsUpdatedAt
}
