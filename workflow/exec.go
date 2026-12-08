package workflow

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"time"
)

// MaxOutputBytes caps captured stdout/stderr for a state invocation.
const MaxOutputBytes = 1024

// ExecOutcome is the structured result of running one state.
type ExecOutcome struct {
	Status    string // "ok" | "failed"
	ExitCode  int
	Stdout    string
	Stderr    string
	Truncated bool
	Duration  time.Duration
	Error     string // launch failure: missing binary, bad dir, timeout
}

// Result is the JSON-shaped record stored in global state.
func (o *ExecOutcome) Result() map[string]any {
	return map[string]any{
		"status":      o.Status,
		"exit_code":   o.ExitCode,
		"stdout":      o.Stdout,
		"stderr":      o.Stderr,
		"truncated":   o.Truncated,
		"duration_ms": o.Duration.Milliseconds(),
		"error":       o.Error,
	}
}

// StateSpec describes one state invocation. Only one of Command (argv) or
// Code (inline/file-backed code) may be set.
type StateSpec struct {
	Command []string // argv (no wrap-hook support in v1)
	Code    string   // inline code or file path
	Lang    string   // node | python | bash | iex
	Cwd     string
	Env     []string
	Wrap    []string // argv wrap hook (bwrap-like); argv only
	Timeout time.Duration
}

// RunState executes one state and captures its output. Code states write
// the code to a temp file and execute it in the chosen language. Argv
// states run Command directly (no shell). The wrap hook is supported for
// argv states only — do not set Wrap with a Code state.
func RunState(ctx context.Context, spec StateSpec) *ExecOutcome {
	timeout := spec.Timeout
	if timeout <= 0 {
		timeout = 5 * time.Minute
	}

	if spec.Code != "" && len(spec.Wrap) > 0 {
		return &ExecOutcome{Status: "failed", Error: "wrap hook is not supported for code states in v1"}
	}

	var argv []string
	if spec.Code != "" {
		path, cleanup, err := resolveCode(spec.Code, spec.Lang)
		if err != nil {
			return &ExecOutcome{Status: "failed", Error: err.Error()}
		}
		defer cleanup()
		argv = codeArgv(spec.Lang, path)
	} else if len(spec.Command) > 0 {
		argv = spec.Command
		if len(spec.Wrap) > 0 {
			// Wrap hook: wrap + -- + argv (the hook owns the sandbox).
			// Wrap argv: shim argv + -- + inner argv.
			if len(spec.Wrap) > 0 && spec.Wrap[len(spec.Wrap)-1] != "--" {
				argv = append(append([]string{}, spec.Wrap...), "--")
				argv = append(argv, spec.Command...)
			} else {
				argv = append(append([]string{}, spec.Wrap...), spec.Command...)
			}
		}
	} else {
		return &ExecOutcome{Status: "failed", Error: "no command or code to execute"}
	}

	if len(argv) == 0 {
		return &ExecOutcome{Status: "failed", Error: "no command to execute"}
	}

	dir := spec.Cwd
	if dir == "" {
		dir = "."
	}
	if !filepath.IsAbs(dir) {
		if wd, err := os.Getwd(); err == nil {
			dir = filepath.Join(wd, dir)
		}
	}
	st, err := os.Stat(dir)
	if err != nil || !st.IsDir() {
		return &ExecOutcome{Status: "failed", Error: fmt.Sprintf("invalid working directory %q: %v", dir, err)}
	}

	start := time.Now()
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	cmd.Dir = dir
	cmd.Env = append([]string{}, spec.Env...)

	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	err = cmd.Run()
	duration := time.Since(start)

	outStr := stdout.String()
	errStr := stderr.String()
	truncated := false
	if len(outStr) > MaxOutputBytes {
		outStr = outStr[:MaxOutputBytes]
		truncated = true
	}
	if len(errStr) > MaxOutputBytes {
		errStr = errStr[:MaxOutputBytes]
		truncated = true
	}

	res := &ExecOutcome{
		Stdout:    outStr,
		Stderr:    errStr,
		Truncated: truncated,
		Duration:  duration,
	}

	if err != nil {
		if ctx.Err() == context.DeadlineExceeded {
			res.Status = "failed"
			res.ExitCode = -1
			res.Error = fmt.Sprintf("timed out after %s", timeout)
			return res
		}
		if exitErr, ok := err.(*exec.ExitError); ok {
			res.Status = "failed"
			res.ExitCode = exitErr.ExitCode()
			return res
		}
		res.Status = "failed"
		res.ExitCode = -1
		res.Error = fmt.Sprintf("failed to execute: %v", err)
		return res
	}
	res.Status = "ok"
	res.ExitCode = 0
	return res
}

// resolveCode returns the file path for an inline or file-backed code state.
// The returned cleanup is called by the caller.
func resolveCode(code, lang string) (path string, cleanup func(), err error) {
	cleanup = func() {}

	// File-backed code: the path exists or we fail.
	if _, statErr := os.Stat(code); statErr == nil {
		if st, _ := os.Stat(code); st != nil && !st.IsDir() {
			return code, cleanup, nil
		}
	}

	// Inline code: write to a temp file with a language-appropriate suffix.
	suffix := ".sh"
	switch lang {
	case LangBash:
		suffix = ".sh"
	case LangNode:
		suffix = ".js"
	case LangPython:
		suffix = ".py"
	case LangIEx:
		suffix = ".exs"
	}
	tmp, err := os.CreateTemp("", "workflow-code-*"+suffix)
	if err != nil {
		return "", cleanup, fmt.Errorf("create temp code: %w", err)
	}
	if _, err := tmp.WriteString(code); err != nil {
		tmp.Close()
		os.Remove(tmp.Name())
		return "", cleanup, fmt.Errorf("write temp code: %w", err)
	}
	tmp.Close()
	cleanup = func() { os.Remove(tmp.Name()) }
	return tmp.Name(), cleanup, nil
}

// codeArgv maps a code state language to the argv needed to execute the
// written file.
func codeArgv(lang, path string) []string {
	switch lang {
	case LangBash:
		return []string{"bash", path}
	case LangNode:
		return []string{"node", path}
	case LangPython:
		return []string{"python3", path}
	case LangIEx:
		// iex: run the file as a one-shot module. Best-effort; sandboxing
		// of Elixir is not in scope for v1.
		return []string{"iex", "-e", "Code.eval_file(\"" + path + "\")"}
	default:
		// Unknown language falls back to bash — the sandbox is the safety net.
		return []string{"bash", path}
	}
}
