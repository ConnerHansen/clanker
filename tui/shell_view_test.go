package tui

import (
	"regexp"
	"strings"
	"testing"

	"charm.land/bubbles/v2/viewport"
)

var shellTestAnsi = regexp.MustCompile(`\x1b\[[0-9;]*m`)

// shellTestModel builds a Model with an empty shell transcript and a shell
// viewport sized to the given dimensions, active like the dedicated view.
func shellTestModel(width, height int) Model {
	model := NewTestModel(height, []string{"a"})
	model.components.width = width
	model.components.height = height
	model.components.shellViewport = viewport.New(
		viewport.WithWidth(width),
		viewport.WithHeight(height),
	)
	model.shellViewportActive()
	return model
}

// shellViewportActive sets the active viewport to the shell viewport so the
// dedicated view is on screen.
func (m *Model) shellViewportActive() {
	m.shellView = true
	m.shellMode = true
	m.components.activeViewport = &m.components.shellViewport
}

// TestShellViewportPreservesAnsi verifies that a transcript line carrying ANSI
// color codes survives refresh + View rendering without losing its color
// escape codes.
func TestShellViewportPreservesAnsi(t *testing.T) {
	model := shellTestModel(40, 10)

	const line = "\x1b[32mgreen text\x1b[0m"
	model.shellTranscript = []string{"$ ls", line, "trailing"}
	model.refreshShellViewport()

	out := model.components.shellViewport.View()
	// The raw escape must be present in the rendered payload.
	if !strings.Contains(out, "\x1b[32m") {
		t.Fatalf("ANSI escape missing from rendered shell viewport:\n%q\nstripped: %q", out, shellTestAnsi.ReplaceAllString(out, ""))
	}
	if !strings.Contains(out, "green text") {
		t.Fatalf("expected the ANSI-colored text to remain visible, got %q", out)
	}
}

// TestShellViewportPreservesAnsiLongLine verifies that wrapping/truncation of
// a colored line keeps the ANSI codes (and doesn't corrupt the width math).
func TestShellViewportPreservesAnsiLongLine(t *testing.T) {
	model := shellTestModel(40, 10)
	// 40-char visible line + color codes: triggers wrapping.
	colored := "\x1b[31m" + strings.Repeat("x", 60) + "\x1b[0m"
	model.shellTranscript = []string{"cmd", colored}
	model.refreshShellViewport()

	out := model.components.shellViewport.View()
	if !strings.Contains(out, "\x1b[31m") {
		t.Fatalf("ANSI escape missing from rendered long shell line:\n%q", out)
	}
}

// TestShellViewportEmptyFallback verifies the empty-transcript path still
// renders a placeholder line.
func TestShellViewportEmptyFallback(t *testing.T) {
	model := shellTestModel(40, 10)
	model.shellTranscript = nil
	model.refreshShellViewport()

	out := model.components.shellViewport.View()
	if !strings.Contains(out, "(no commands run yet)") {
		t.Fatalf("expected empty-transcript placeholder, got %q", out)
	}
}
