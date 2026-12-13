package tui

import (
	tea "charm.land/bubbletea/v2"
)

type CommandHandler func(m *Model, args string) (tea.Model, tea.Cmd)

type CommandDefinition struct {
	Key      string
	Pattern  string
	IsRegex  bool
	Handler  CommandHandler
	HelpText string
}

var commandRegistry = []CommandDefinition{
	{Key: "/context", Pattern: "/context", Handler: func(m *Model, _ string) (tea.Model, tea.Cmd) { return m.runContextCommand() }, HelpText: "Select session context size"},
	{Key: "/reasoning", Pattern: "/reasoning", Handler: func(m *Model, _ string) (tea.Model, tea.Cmd) { return m.runReasoningCommand() }, HelpText: "Select reasoning effort for the current model"},
	{Key: "/model", Pattern: "/model", Handler: func(m *Model, _ string) (tea.Model, tea.Cmd) { return m.runModelCommand() }, HelpText: "List and select models"},
	{Key: "/session", Pattern: "/session", Handler: func(m *Model, _ string) (tea.Model, tea.Cmd) { return m.runSessionCommand() }, HelpText: "List and select sessions"},
	{Key: "/rerun", Pattern: "/rerun", Handler: func(m *Model, _ string) (tea.Model, tea.Cmd) { return m.runRerunCommand() }, HelpText: "Rerun the last prompt"},
	{Key: "/config", Pattern: `^/config(\s+.*)?$`, IsRegex: true, Handler: func(m *Model, _ string) (tea.Model, tea.Cmd) { return m.runConfigCommand() }, HelpText: "Configure settings"},
	{Key: "/stealth", Pattern: "/stealth", Handler: func(m *Model, _ string) (tea.Model, tea.Cmd) { return m.runStealthCommand() }, HelpText: "Toggle stealth mode (no DB writes)"},
	{Key: "/subagents", Pattern: "/subagents", Handler: func(m *Model, _ string) (tea.Model, tea.Cmd) { return m.runSubagentsCommand() }, HelpText: "List subagents (status, activity, output)"},
	{Key: "/shell", Pattern: "/shell", Handler: func(m *Model, _ string) (tea.Model, tea.Cmd) { return m.runShellCommand() }, HelpText: "Toggle the shell view (esc closes)"},
	{Key: "/log", Pattern: "/log", Handler: func(m *Model, _ string) (tea.Model, tea.Cmd) { return m.runLogCommand() }, HelpText: "Toggle the live log view (esc closes)"},
	{Key: "/discover", Pattern: "/discover", Handler: func(m *Model, _ string) (tea.Model, tea.Cmd) { return m.runDiscoverCommand() }, HelpText: "Map the project structure into .clanker/project.md via subagents"},
	{Key: "/compact", Pattern: "/compact", Handler: func(m *Model, _ string) (tea.Model, tea.Cmd) { return m.runCompactCommand() }, HelpText: "Compact session context into a summary (manual compaction)"},
	{Key: "/reload-skills", Pattern: "/reload-skills", Handler: func(m *Model, _ string) (tea.Model, tea.Cmd) { return m.runReloadSkillsCommand() }, HelpText: "Reload skills from disk (adds/removes/updates)"},
	{Key: "/workflow", Pattern: "/workflow", Handler: (*Model).runWorkflowCommand, HelpText: "Run a workflow document: /workflow <path-to-workflow.json>"},
	{Key: "/exit", Pattern: "/exit", Handler: func(m *Model, _ string) (tea.Model, tea.Cmd) { return m.runExitCommand() }, HelpText: "Gracefully exit the application"},
}
