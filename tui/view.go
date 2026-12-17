package tui

import (
	"clankerv2/agent"
	"clankerv2/data"
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
)

var separator = " • "

// pendingToolMaxRows caps how many in-flight tools are listed before the rest
// collapse into a "…+N more" footer line.
const pendingToolMaxRows = 5

func (m Model) View() tea.View {
	// Dynamic input styling based on mode
	inputVal := m.components.input.Value()
	isCommand := strings.HasPrefix(inputVal, "/")
	isShell := m.shellMode
	styles := m.components.input.Styles()
	if isShell {
		styles.Focused.Base = styles.Focused.Base.Foreground(lipgloss.Color("#4dd0e1"))
		styles.Focused.CursorLine = styles.Focused.CursorLine.Foreground(lipgloss.Color("#4dd0e1"))
		styles.Focused.Placeholder = styles.Focused.Placeholder.Foreground(lipgloss.Color("#4dd0e1"))
	} else if isCommand {
		styles.Focused.Base = styles.Focused.Base.Foreground(lipgloss.Color("#FFD700"))
		styles.Focused.CursorLine = styles.Focused.CursorLine.Foreground(lipgloss.Color("#FFD700"))
		styles.Focused.Placeholder = styles.Focused.Placeholder.Foreground(lipgloss.Color("#FFD700"))
	} else {
		styles.Focused.Base = styles.Focused.Base.Foreground(lipgloss.Color("#fff"))
		styles.Focused.CursorLine = styles.Focused.CursorLine.Foreground(lipgloss.Color("#fff"))
		styles.Focused.Placeholder = styles.Focused.Placeholder.Foreground(lipgloss.Color("#777"))
	}
	m.components.input.SetStyles(styles)

	// The input block's border takes the shell-mode blue when in shell mode;
	// otherwise the neutral gray border.
	inputBorder := borderNormal
	if m.shellMode {
		inputBorder = borderNormal.BorderForeground(lipgloss.Color("#4dd0e1"))
	}

	var bottomPanel string
	panelHeight := 0
	switch m.listMode {
	case listModePermission:
		if e := m.promptQueue.head(); e != nil && e.kind == entryPermission {
			bottomPanel = m.renderPermissionPrompt(e.perm, e.selected)
			// Measured, not fixed: long header lines wrap at terminal width
			// and push the block past its old 10-row assumption, clipping the
			// Allow/Deny rows off the bottom of the screen. Shrinking the
			// viewport by the true height keeps them on screen.
			panelHeight = lipgloss.Height(bottomPanel)
		} else {
			bottomPanel = inputBorder.Render(m.components.input.View())
			panelHeight = m.components.input.Height() + 2
		}

	case listModeSelect:
		bottomPanel = m.components.inputList.View()
		panelHeight = m.components.inputList.Height()
	case listModeAutocomplete:
		bottomPanel = lipgloss.JoinVertical(lipgloss.Left,
			m.components.inputList.View(),
			inputBorder.Render(m.components.input.View()),
		)
		panelHeight = m.components.inputList.Height() + m.components.input.Height() + 2
	case listModeAsk:
		// The ask form fully replaces the normal input block (the textarea is
		// blurred and unrendered for the lifetime of the form). Height is
		// measured from the rendered panel so multi-question forms shrink the
		// viewport automatically.
		bottomPanel = m.renderAskForm()
		panelHeight = lipgloss.Height(bottomPanel)
	default:
		bottomPanel = inputBorder.Render(m.components.input.View())
		panelHeight = m.components.input.Height() + 2
	}

	// Pending tool calls render in their own section between the viewport and
	// the input block. Empty string keeps the layout identical to before when
	// no tools are running.
	toolPanel := m.renderPendingTools()
	toolPanelHeight := 0
	if toolPanel != "" {
		toolPanelHeight = lipgloss.Height(toolPanel)
	}

	// Subagent status line (main view only): top border + one row of
	// colorized entries, hidden when no subagents are active or queued.
	subagentBar := ""
	if !m.subagentView {
		subagentBar = m.renderSubagentBar()
	}
	subagentBarHeight := 0
	if subagentBar != "" {
		subagentBarHeight = lipgloss.Height(subagentBar)
	}

	// Workflow status line: same render pattern; stacked below the subagent bar.
	workflowBar := ""
	if !m.subagentView {
		workflowBar = m.renderWorkflowBar()
	}
	workflowBarHeight := 0
	if workflowBar != "" {
		workflowBarHeight = lipgloss.Height(workflowBar)
	}

	verticalMargin := 1
	rows := make([]string, 0)
	calculatedHeight := max(m.components.height-verticalMargin-panelHeight-toolPanelHeight-subagentBarHeight-workflowBarHeight, 0)
	// The grid, the log view, and the main/alt viewports each own the viewport
	// region exclusively; any overlay (select, permission, ask) suppresses the
	// grid and log in favor of the activeViewport.
	gridActive := m.subagentView && m.listMode == listModeNone && len(m.activeSubagentFeeds()) > 0 && !m.shellView
	logActive := !gridActive && m.logView && m.listMode == listModeNone && !m.shellView
	shellActive := !gridActive && !logActive && m.shellView && m.listMode == listModeNone
	if gridActive {
		cells, more := subagentGridLayout(m.components.width, calculatedHeight, len(m.activeSubagentFeeds()))
		m.layoutSubagentGrid(cells, more)
		rows = append(rows, m.renderSubagentGrid(calculatedHeight))
	} else if logActive {
		m.applyLayoutViewport(calculatedHeight)
		rows = append(rows, m.components.logViewport.View())
	} else if shellActive {
		m.applyLayoutViewport(calculatedHeight)
		rows = append(rows, m.components.shellViewport.View())
	} else if m.components.activeViewport != nil {
		m.applyLayoutViewport(calculatedHeight)
		rows = append(rows, m.components.activeViewport.View())
	}

	if toolPanel != "" {
		rows = append(rows, toolPanel)
	}

	if subagentBar != "" {
		rows = append(rows, subagentBar)
	}

	if workflowBar != "" {
		rows = append(rows, workflowBar)
	}

	rows = append(rows, bottomPanel, m.renderStatus())

	f := lipgloss.JoinVertical(lipgloss.Top, rows...)

	// Cursor placement. Each surface's element computes its own caret from
	// real content; we only add the offset to where it renders. Select and
	// permission overlays hide the cursor entirely.
	var cursor *tea.Cursor
	switch m.listMode {
			case listModeAsk:
				if a := m.activeAskState(); a != nil && len(a.fields) > 0 && a.fields[a.active].editing && m.components.askTextInputReady {
					if c := m.components.askTextInput.Cursor(); c != nil {
						// Content starts 2 rows below the panel top (top border row +
						// top padding); the input sits at content line inputContentLine.
						// The X offset is data-driven (inputColOffset): box left padding
						// (2) plus whatever prefix precedes the field — a 2-col indent for
						// bare free-response, or the arrow prefix for the inline row.
						c.Y += calculatedHeight + toolPanelHeight + subagentBarHeight + workflowBarHeight + 2 + a.inputContentLine
						c.X += a.inputColOffset
						cursor = c
					}
				}
			case listModeSelect, listModePermission:
				// Overlays: no cursor (matches the old hide-by-nil behavior).
			default:
				if c := m.components.input.Cursor(); c != nil {
					c.Y += calculatedHeight + 1 + toolPanelHeight + subagentBarHeight + workflowBarHeight
					if m.listMode == listModeAutocomplete {
						c.Y += m.components.inputList.Height()
					}
					c.X += borderNormal.GetPaddingLeft()
					cursor = c
				}
			}

	showCursor := cursor != nil

	view := tea.View{
		AltScreen:            true,
		KeyboardEnhancements: tea.KeyboardEnhancements{ReportEventTypes: true},
		Content:              f,
		MouseMode:            tea.MouseModeCellMotion,
	}
	if showCursor {
		view.Cursor = cursor
	}

	return view
}

func (m Model) renderStatus() string {
	stateString := string(m.state.state)
	var style lipgloss.Style
	switch m.state.state {
	case stateIdle:
		style = styleStatusIdle
	case stateWaiting:
		style = styleStatusWaiting
	case stateThinking:
		style = styleStatusThinking
	case stateActive:
		style = styleStatusActive
	case statePosting, stateIngest:
		style = styleStatusPosting
	case stateParsing:
		style = styleStatusParsing
	case stateExecuting:
		style = styleStatusExecuting
	case stateError:
		style = styleStatusError
	default:
		style = styleStatusActive
	}

	modelString := "no model"
	if m.state.selectedModel != "" {
		modelString = m.state.selectedModel
		if cfg := agent.GetAppConfig(); cfg != nil {
			if mc := cfg.GetModelByID(m.state.selectedModel); mc != nil && mc.Name != "" {
				modelString = mc.Name
			}
		}
	}
	if m.shellMode {
		style = style.Foreground(lipgloss.Color("#4dd0e1"))
	}
	timeString := time.Since(m.state.startTime).Truncate(time.Second).String() + " "

	usageString := ""
	if m.state.lastUsage != nil {
		tokens := m.state.lastUsage.TotalTokens
		usageString = fmt.Sprintf("%d tokens", tokens)
		if m.state.lastUsage.TokensPerSecond > 0 {
			usageString += fmt.Sprintf(" [%.0f tps]", m.state.lastUsage.TokensPerSecond)
		}
	}

	// Context window active for the current session (resolves to the default
	// when unset) plus the effective reasoning level, so /context and
	// /reasoning changes are visible at a glance: [256k | xhigh].
	contextString := " [" + data.FormatContextSize(agent.GetContextSize())
	if lvl := agent.GetReasoningLevelForModel(m.state.selectedModel); lvl != "" {
		contextString += " | " + lvl
	}
	contextString += "]"

	statusParts := []string{stateString, modelString + contextString}
	if usageString != "" {
		statusParts = append(statusParts, usageString)
	}
	// Background summary sweep in flight (visible in both UIs via the
	// agent package; the TUI's tick loop re-renders this each frame).
	if agent.IsSummarizing() {
		statusParts = append(statusParts, "summarizing...")
	}
	// User messages queued for injection while a run is in flight (drained
	// at the next cycle boundary). Absent from the bar when nothing waits.
	if n := agent.MainRuntimePendingUserMessages(); n > 0 {
		statusParts = append(statusParts, fmt.Sprintf("%d pending input%s", n, plural(n)))
	}
	// Shell entry: leading, light cyan, only when shell mode is active.
	if m.shellMode {
		statusParts = append([]string{styleShellStatus.Render("shell")}, statusParts...)
	}
	// Environment (working directory + git branch), refreshed after each shell
	// run. The branch item is hidden when the git lookup failed (not a repo).
	if m.envDir != "" {
		statusParts = append(statusParts, "🖿 "+data.FormatPath(m.envDir))
	}
	if m.envBranch != "" {
		statusParts = append(statusParts, "⎇  "+data.FormatBranch(m.envBranch))
	}
	statusParts = append(statusParts, timeString)

	return style.Width(m.components.width).Render(strings.Join(statusParts, separator))
}

// plural returns the empty string for 1 and "s" otherwise (for statusbar
// counters like "1 pending input" / "3 pending inputs").
func plural(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}

// renderPendingTools renders the in-flight tool calls as a compact list:
// header + one line per call (name, params, elapsed seconds). Returns "" when
// there is nothing pending.
func (m Model) renderPendingTools() string {
	n := len(m.pendingToolCalls)
	if n == 0 {
		return ""
	}

	shown := m.pendingToolCalls
	more := 0
	if n > pendingToolMaxRows {
		shown = shown[:pendingToolMaxRows]
		more = n - pendingToolMaxRows
	}

	lines := []string{styleToolSuccessTitle.Render(fmt.Sprintf(" Tool (%d running)", n))}
	now := time.Now()
	for _, tc := range shown {
		line := "   " + stylePendingTool.Render("└ "+tc.Name)
		line += styleToolMeta.Render(fmt.Sprintf("%s%ds", separator, int(now.Sub(tc.StartedAt).Seconds())))
		if args := formatJSONPreview(tc.Arguments); args != "" {
			line += styleToolArgs.Render(" (" + args + ")")
		}

		lines = append(lines, line)
	}
	if more > 0 {
		lines = append(lines, styleToolMeta.Render(fmt.Sprintf("  …+%d more", more)))
	}

	return styleToolsBorder.Width(m.components.width).Render(strings.Join(lines, "\n"))
}

func (m *Model) renderPermissionPrompt(perm *data.PermissionRequest, selected int) string {
	if perm == nil {
		return ""
	}

	allowStyle := styleAskYes
	disallowStyle := styleAskNo

	if selected != 0 {
		allowStyle = allowStyle.Foreground(lipgloss.Color("#555"))
	}
	if selected != 1 {
		disallowStyle = disallowStyle.Foreground(lipgloss.Color("#555"))
	}

	allowPrefix := "  "
	if selected == 0 {
		allowPrefix = selectedPrefix
		allowStyle = allowStyle.Background(styleAskSelected.GetBackground())
	}
	disallowPrefix := "  "
	if selected == 1 {
		disallowPrefix = selectedPrefix
		disallowStyle = disallowStyle.Background(styleAskSelected.GetBackground())
	}

	// Level drives the prompt's coloration and icon: info (blue) for new
	// files, warning (gold) for overwrites/updates, danger (red) for deletes.
	color := colorInfo
	icon := "(i)"
	switch perm.Level {
	case "warning":
		color = colorWarning
		icon = "[!]"
	case "danger":
		color = colorDanger
		icon = fmt.Sprintf("[%s]", xPrefix)
	}

	// The header is the descriptor the CALLER passed (e.g. "Delete file: x.go")
	// — the tool layer decides what the operation means; we only color it.
	hdr := perm.Prompt
	if hdr == "" {
		hdr = fmt.Sprintf("Tool %s permission request", perm.Tool)
	}

	question := "Allow this tool to modify the file?"
	switch perm.Action {
	case "create":
		question = "Allow this tool to create the file?"
	case "delete":
		question = "Allow this tool to delete the file?"
	case "execute":
		question = "Allow this tool to execute the command?"
	}

	// Stamped requests carry the asking subagent's identity; show it so the
	// user knows which background run raised the prompt.
	agentLine := ""
	if perm.AgentID != "" {
		agentName := perm.AgentName
		if agentName == "" {
			agentName = perm.AgentID
		}
		agentLine = lipgloss.NewStyle().
			Foreground(lipgloss.Color("#ccc")).
			Render(fmt.Sprintf("Agent: %s (%s)", agentName, perm.AgentID))
	}

	rows := []string{
		lipgloss.NewStyle().
			Foreground(color).
			Bold(true).
			Render(fmt.Sprintf("%s %s", icon, hdr)),
		lipgloss.NewStyle().
			Foreground(lipgloss.Color("#fff")).
			Render(fmt.Sprintf("Tool: %s", perm.Tool)),
	}
	if agentLine != "" {
		rows = append(rows, agentLine)
	}
	rows = append(rows,
		lipgloss.NewStyle().
			Foreground(lipgloss.Color("#ccc")).
			Render(fmt.Sprintf("Path: %s", perm.Path)),
		lipgloss.NewStyle().
			Foreground(lipgloss.Color("#ccc")).
			Render(question),
		allowStyle.Width(m.components.width-4).Render(fmt.Sprintf(" %s Allow [Y]", allowPrefix)),
		disallowStyle.Width(m.components.width-4).Render(fmt.Sprintf(" %s Deny [N]", disallowPrefix)),
	)

	content := lipgloss.JoinVertical(lipgloss.Left, rows...)

	return lipgloss.NewStyle().
		Border(lipgloss.NormalBorder(), true, false).
		BorderForeground(color).
		Width(m.components.width).
		Padding(1, 2).
		Render(content)
}
