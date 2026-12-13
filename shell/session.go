package shell

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/creack/pty"
)

// Output is the parsed result of one Run.
type Output struct {
	Script   string
	Stdout   string
	Cwd      string
	Branch   string
	ExitCode int
}

// Session is one persistent shell subprocess. All methods serialize on the
// internal mutex so only one Run is in flight at a time.
type Session struct {
	mu        sync.Mutex
	closed    bool
	cmd       *exec.Cmd
	master    *os.File
	stdinW    *os.File
	cancelFn  context.CancelFunc
	cmdName   string
	cmdArgs   []string
	runID     int
}

// New creates a new persistent shell subprocess wired to a pty so tools
// (ls, git, grep) emit color output via isatty. Stdout is read via
// bufio.Scanner from the master fd.
//
// On Windows, this returns an error: the shell feature is disabled on
// platforms where a pty is unavailable.
func New(cmdName string, args []string, deadline time.Duration) (*Session, error) {
	if runtime.GOOS == "windows" {
		return nil, fmt.Errorf("shell feature unavailable on Windows")
	}
	if cmdName == "" {
		cmdName = "bash"
	}

	ctx, cancel := context.WithCancel(context.Background())
	cmd := exec.CommandContext(ctx, cmdName, args...)
	cmd.Env = append(os.Environ(), "TERM=xterm-256color")

	master, slave, err := pty.Open()
	if err != nil {
		cancel()
		return nil, fmt.Errorf("open pty: %w", err)
	}
	// Fixed 80x24 size; the TUI does not propagate real terminal dimensions.
	if err := pty.Setsize(slave, &pty.Winsize{Rows: 24, Cols: 80}); err != nil {
		slave.Close()
		master.Close()
		cancel()
		return nil, fmt.Errorf("set pty size: %w", err)
	}
	// Stdin is a pipe so the child is non-interactive (no PS1 prompts);
	// stdout/stderr are the pty so tools see a tty and emit color.
	stdinR, stdinW, err := os.Pipe()
	if err != nil {
		slave.Close()
		master.Close()
		cancel()
		return nil, fmt.Errorf("open stdin pipe: %w", err)
	}
	cmd.Stdin = stdinR
	cmd.Stdout = slave
	cmd.Stderr = slave
	// Give the child a controlling terminal (the pty slave, at child
	// descriptor index 1) so tools see a real isatty(1). Mirrors what
	// pty.Start/StartWithSize do; the pipe-based stdin is kept.
	cmd.SysProcAttr = &syscall.SysProcAttr{
		Setsid:  true,
		Setctty: true,
		Ctty:    1,
	}

	if err := cmd.Start(); err != nil {
		stdinW.Close()
		stdinR.Close()
		slave.Close()
		master.Close()
		cancel()
		return nil, err
	}
	// The child holds its end of the pty; our process uses the master.
	stdinR.Close()
	slave.Close()

	return &Session{
		cmd:      cmd,
		master:   master,
		stdinW:  stdinW,
		cancelFn: cancel,
		cmdName:  cmdName,
		cmdArgs:  args,
	}, nil
}

// markerKey returns a unique, unguessable prefix for this run so a script
// that happens to emit the literal marker text cannot be mistaken for the
// real end-of-command marker.
func (s *Session) markerKey() string {
	s.runID++
	return fmt.Sprintf("__CLANKER_END_%d__", s.runID)
}

// Run executes script in the shell and returns the parsed transcript plus
// cwd/branch/exit code. The script may contain newlines (multi-line script).
func (s *Session) Run(script string) (*Output, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil, fmt.Errorf("shell session is closed")
	}

	marker := s.markerKey()
	probe := fmt.Sprintf("printf '\\n%s%%s|%%s|%%s\\n' \"$(pwd)\" \"$(git rev-parse --abbrev-ref HEAD 2>/dev/null || echo '')\" \"$?\"\n", marker)
	full := script + "\n" + probe

	stdinW := s.stdinW
	writeErr := make(chan error, 1)
	go func() {
		_, err := stdinW.Write([]byte(full))
		writeErr <- err
	}()

	scanner := bufio.NewScanner(s.master)
	scanner.Buffer(make([]byte, 64*1024), 10*1024*1024)
	var transcript strings.Builder
	for scanner.Scan() {
		line := scanner.Text()
		if strings.HasPrefix(line, marker) {
			return parseMarker(transcript.String(), strings.TrimPrefix(line, marker), script)
		}
		if line != "" {
			transcript.WriteString(line)
			transcript.WriteString("\n")
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("read shell stdout: %w", err)
	}
	// EOF without a marker: the process died (Interrupt or crash).
	return nil, fmt.Errorf("shell exited before completing the command")
}

func parseMarker(transcript, rest, script string) (*Output, error) {
	parts := strings.Split(rest, "|")
	if len(parts) != 3 {
		return nil, fmt.Errorf("malformed marker line: %q", rest)
	}
	exitCode := 0
	if _, err := fmt.Sscan(strings.TrimSpace(parts[2]), &exitCode); err != nil {
		exitCode = 0
	}
	return &Output{
		Script:   script,
		Stdout:   transcript,
		Cwd:      parts[0],
		Branch:   parts[1],
		ExitCode: exitCode,
	}, nil
}

// Interrupt kills the current subprocess and recreates a new one. Returns an
// error if the respawn failed.
func (s *Session) Interrupt() error {
	s.mu.Lock()
	defer s.mu.Unlock()

	old := s.cmd
	if old != nil && old.Process != nil {
		old.Process.Kill()
	}
	if s.cancelFn != nil {
		s.cancelFn()
	}
	if s.master != nil {
		s.master.Close()
		s.master = nil
	}
	if s.stdinW != nil {
		s.stdinW.Close()
		s.stdinW = nil
	}
	s.cmd = nil
	s.cancelFn = nil

	if old != nil {
		done := make(chan struct{})
		go func() {
			old.Wait()
			close(done)
		}()
		<-done
	}

	ns, err := New(s.cmdName, s.cmdArgs, 0)
	if err != nil {
		return fmt.Errorf("respawn shell: %w", err)
	}
	*s = *ns
	return nil
}

// Close terminates the shell.
func (s *Session) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	s.closed = true
	if s.cmd != nil && s.cmd.Process != nil {
		s.cmd.Process.Kill()
	}
	if s.cancelFn != nil {
		s.cancelFn()
	}
	if s.master != nil {
		s.master.Close()
		s.master = nil
	}
	if s.stdinW != nil {
		s.stdinW.Close()
		s.stdinW = nil
	}
	if s.cmd != nil {
		done := make(chan struct{})
		go func() {
			s.cmd.Wait()
			close(done)
		}()
		<-done
	}
}
