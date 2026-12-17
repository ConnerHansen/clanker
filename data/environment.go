package data

import (
	"os"
	"os/exec"
	"strings"
)

// Active session directory/branch. Set by the TUI when a shell run updates
// the session (or when the shell starts) so tools, git probes, and the system
// prompt can address the session's working directory without process-wide
// os.Chdir. Empty means "fall back to the process cwd".
var (
	activeSessionDir   string
	activeSessionBranch string
)

// SetActiveSession overrides the active session's directory/branch. Empty
// strings mean "fall back to the process cwd".
func SetActiveSession(dir, branch string) {
	activeSessionDir = dir
	activeSessionBranch = branch
}

// ActiveSessionDir returns the active session's working directory, or the
// process's cwd when no session is set.
func ActiveSessionDir() string {
	if activeSessionDir != "" {
		return activeSessionDir
	}
	dir, err := os.Getwd()
	if err != nil {
		return ""
	}
	return dir
}

// ActiveSessionBranch returns the active session's git branch, or the
// process's current branch when no session is set.
func ActiveSessionBranch() string {
	if activeSessionBranch != "" {
		return activeSessionBranch
	}
	return GitBranch()
}

// WorkingDirectory returns the process's current working directory, or "" when
// it cannot be determined. The statusbar and system prompt use it so both the
// user and the model know where on the system the agent is running.
func WorkingDirectory() string {
	dir, err := os.Getwd()
	if err != nil {
		return ""
	}
	return dir
}

// GitBranch returns the current git branch name (e.g. "main"), or "" when the
// command fails — not inside a repository, git missing, detached state with no
// shortname, etc. Callers hide the value on empty: the statusbar drops its
// pill and the system prompt omits the line.
func GitBranch() string {
	out, err := exec.Command("git", "rev-parse", "--abbrev-ref", "HEAD").Output()
	if err != nil {
		return ""
	}
	branch := strings.TrimSpace(string(out))
	// "HEAD" means detached: no branch name to show.
	if branch == "HEAD" {
		return ""
	}
	return branch
}

// GetHomeDir returns the OS home directory.
func HomeDir() string {
	dir, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return dir
}

// FormatPath shortens home-prefixed paths to ~/...
func FormatPath(path string) string {
	if path == "" {
		return path
	}
	home := HomeDir()
	if home == "" {
		return path
	}
	if path == home {
		return "~"
	}
	if strings.HasPrefix(path, home+string(os.PathSeparator)) {
		return "~" + path[len(home):]
	}
	return path
}

// FormatBranch truncates branch names longer than 35 chars to 32 chars + "...".
func FormatBranch(branch string) string {
	if len(branch) <= 35 {
		return branch
	}
	return branch[:32] + "..."
}
