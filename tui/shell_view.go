package tui

import (
	"clankerv2/agent"
	"clankerv2/data"
	"clankerv2/shell"
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
)

type shellRunDoneMsg struct {
	gen    uint64
	output *shell.Output
	err    error
}

// runShellCommand toggles the shell view. While in shell view, ESC or /shell
// exits it. Otherwise, /shell enters it and (if not already) creates the
// persistent shell session from config.
func (m *Model) runShellCommand() (tea.Model, tea.Cmd) {
	m.components.input.Reset()
	m.listMode = listModeNone

	if m.shellView {
		m.exitShellMode()
		return m, nil
	}

	// Pause any subagent grid; the shell panel owns the screen.
	m.shellSavedSubagent = m.subagentView
	if m.subagentView {
		m.subagentView = false
	}
	m.shellView = true
	m.shellMode = true
	m.components.input.SetValue("")
	m.components.activeViewport = &m.components.shellViewport
	m.refreshShellViewport()
	m.syncFeedMode()

	// Lazily create the session from the configured command/args.
	if m.shellSession == nil {
		m.ensureShellSession()
	}

	return m, nil
}

func (m *Model) ensureShellSession() {
	cfg := agent.GetAppConfig()
	cmd := "bash"
	args := []string{"--noprofile", "--norc"}
	if cfg != nil {
		cmd = cfg.GetShellCommand()
		args = cfg.GetShellArgs()
	}
	sess, err := shell.New(cmd, args, 0)
	if err != nil {
		m.ResponseChan <- data.Response{Type: "console", Message: "shell: failed to start: " + err.Error()}
		m.shellSession = nil
		return
	}
	m.shellSession = sess
}

// refreshShellViewport pushes the latest transcript into the shell viewport:
// a tail-anchored window at the bottom (follow mode); full content with a
// preserved offset when the user has scrolled back (mirrors the log view).
func (m *Model) refreshShellViewport() {
	vp := &m.components.shellViewport
	lines := append([]string{}, m.shellTranscript...)
	if len(lines) > 0 && strings.TrimSpace(lines[0]) == "" {
		lines = lines[1:]
	}
	content := strings.Join(lines, "\n")
	if content == "" {
		content = "(no commands run yet)"
	}
	if !vp.AtBottom() {
		// Scrolled back: push full content and keep the user's offset.
		vp.SetContent(content)
		return
	}
	vp.SetContent(content)
	vp.GotoBottom()
}

// exitShellMode drops shell mode (ESC or backspace-on-empty in normal view).
// The dedicated view is torn down too; the session itself persists so exported
// vars survive until the user really quits the app.
func (m *Model) exitShellMode() {
	m.shellMode = false
	// Transcript persists for the session; only /exit clears it.
	if m.shellView {
		m.shellView = false
		m.subagentView = m.shellSavedSubagent
		m.shellSavedSubagent = false
		if m.components.activeViewport == &m.components.shellViewport {
			m.components.activeViewport = &m.components.mainViewport
		}
	}
	m.components.input.Reset()
	m.syncFeedMode()
}

// submitShellScript submits the current input as one script to the persistent
// shell session. The leading '!' is stripped; remaining text is the script.
func (m *Model) submitShellScript() (tea.Model, tea.Cmd) {
	raw := m.components.input.Value()
	script := strings.TrimPrefix(raw, "!")
	if strings.TrimSpace(script) == "" {
		// Bare '!' entered the mode — no-op.
		return m, nil
	}
	if m.shellSession == nil {
		m.ResponseChan <- data.Response{Type: "console", Message: "shell: session unavailable — cannot run command"}
		return m, nil
	}
	if m.shellRunning {
		m.ResponseChan <- data.Response{Type: "console", Message: "shell: command already running — ESC to interrupt"}
		return m, nil
	}

	m.shellRunning = true
	m.shellRunGen++
	gen := m.shellRunGen
	m.shellTranscript = append(m.shellTranscript, "$ "+firstLine(script))
	m.capShellTranscript()
	m.refreshShellViewport()

	m.ResponseChan <- data.Response{Type: "console", Message: "$ " + firstLine(script)}

	m.components.input.Reset()

	sess := m.shellSession
	return m, func() tea.Msg {
		out, err := sess.Run(script)
		return shellRunDoneMsg{gen: gen, output: out, err: err}
	}
}

// capShellTranscript trims the transcript to the configured limit (oldest
// lines dropped) to keep the shell view bounded.
func (m *Model) capShellTranscript() {
	cfg := agent.GetAppConfig()
	limit := 500
	if cfg != nil {
		limit = cfg.GetShellTranscriptLimit()
	}
	if len(m.shellTranscript) > limit {
		m.shellTranscript = m.shellTranscript[len(m.shellTranscript)-limit:]
	}
}

func firstLine(s string) string {
	for i, c := range s {
		if c == '\n' {
			return s[:i]
		}
	}
	return s
}

func (m *Model) handleShellRunDone(msg shellRunDoneMsg) (tea.Model, tea.Cmd) {
	if msg.gen != m.shellRunGen {
		return m, nil
	}
	m.shellRunning = false

	if msg.err != nil {
		m.ResponseChan <- data.Response{Type: "console", Message: "shell error: " + msg.err.Error()}
		return m, nil
	}
	if msg.output == nil {
		return m, nil
	}
	out := msg.output

	for _, line := range strings.Split(strings.TrimRight(out.Stdout, "\n"), "\n") {
		if line != "" {
			m.ResponseChan <- data.Response{Type: "console", Message: line}
			m.shellTranscript = append(m.shellTranscript, line)
		}
	}
	if out.ExitCode != 0 {
		msg := fmt.Sprintf("[exit %d]", out.ExitCode)
		m.ResponseChan <- data.Response{Type: "console", Message: msg}
		m.shellTranscript = append(m.shellTranscript, msg)
	}
	m.capShellTranscript()
	m.refreshShellViewport()

	// Update the session record (cwd/branch) — tools and the system prompt
	// read this.
	if out.Cwd != "" {
		data.SetActiveSession(out.Cwd, out.Branch)
		m.envDir = out.Cwd
		m.envBranch = out.Branch
	}

	return m, nil
}

// cancelRunningShell interrupts the in-flight shell command by killing the
// subprocess and respawning a fresh one. Exported vars are lost; that's an
// accepted trade-off of the kill-and-respawn strategy.
func (m *Model) cancelRunningShell() (tea.Model, tea.Cmd) {
	if m.shellSession == nil {
		return m, nil
	}
	m.shellRunning = false
	m.shellRunGen++

	err := m.shellSession.Interrupt()
	if err != nil {
		m.ResponseChan <- data.Response{Type: "console", Message: "shell respawn failed: " + err.Error()}
		m.shellSession = nil
		return m, nil
	}
	m.ResponseChan <- data.Response{Type: "console", Message: "shell restarted — exported vars were lost"}
	return m, nil
}
