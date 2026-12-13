package workflow

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestRunStateArgvSuccess(t *testing.T) {
	ctx := context.Background()
	out := RunState(ctx, StateSpec{
		Command: []string{"bash", "-c", "echo hi"},
		Env:     []string{"PATH=/usr/bin:/bin"},
		Timeout: time.Second,
	})
	if out.Status != "ok" {
		t.Fatalf("expected ok, got %q (err=%q)", out.Status, out.Error)
	}
	if strings.TrimSpace(out.Stdout) != "hi" {
		t.Fatalf("expected 'hi', got %q", out.Stdout)
	}
}

func TestRunStateArgvNonZeroExit(t *testing.T) {
	ctx := context.Background()
	out := RunState(ctx, StateSpec{
		Command: []string{"bash", "-c", "exit 3"},
		Env:     []string{"PATH=/usr/bin:/bin"},
		Timeout: time.Second,
	})
	if out.Status != "failed" {
		t.Fatalf("expected failed, got %q", out.Status)
	}
	if out.ExitCode != 3 {
		t.Fatalf("expected exit 3, got %d", out.ExitCode)
	}
}

func TestRunStateArgvTimeout(t *testing.T) {
	ctx := context.Background()
	out := RunState(ctx, StateSpec{
		Command: []string{"bash", "-c", "sleep 5"},
		Env:     []string{"PATH=/usr/bin:/bin"},
		Timeout: 50 * time.Millisecond,
	})
	if out.Status != "failed" {
		t.Fatalf("expected failed, got %q", out.Status)
	}
	if !strings.Contains(out.Error, "timed out") {
		t.Fatalf("expected timeout error, got %q", out.Error)
	}
}

func TestRunStateCodeBash(t *testing.T) {
	ctx := context.Background()
	out := RunState(ctx, StateSpec{
		Code:    "echo from-code",
		Lang:    LangBash,
		Env:     []string{"PATH=/usr/bin:/bin"},
		Timeout: time.Second,
	})
	if out.Status != "ok" {
		t.Fatalf("expected ok, got %q (err=%q)", out.Status, out.Error)
	}
	if strings.TrimSpace(out.Stdout) != "from-code" {
		t.Fatalf("expected 'from-code', got %q", out.Stdout)
	}
}

func TestRunStateOutputTruncation(t *testing.T) {
	ctx := context.Background()
	out := RunState(ctx, StateSpec{
		Command: []string{"bash", "-c", "for i in $(seq 1 200); do echo AAAAAAAAAAAAAA; done"},
		Env:     []string{"PATH=/usr/bin:/bin"},
		Timeout: 5 * time.Second,
	})
	if out.Status != "ok" {
		t.Fatalf("expected ok, got %q", out.Status)
	}
	if !out.Truncated {
		t.Fatal("expected truncated output")
	}
	if len(out.Stdout) > MaxOutputBytes {
		t.Fatalf("output exceeds cap: %d > %d", len(out.Stdout), MaxOutputBytes)
	}
}

func TestRunStateInvalidCwd(t *testing.T) {
	ctx := context.Background()
	out := RunState(ctx, StateSpec{
		Command: []string{"echo", "hi"},
		Env:     []string{"PATH=/usr/bin:/bin"},
		Cwd:     "/no/such/dir/really",
		Timeout: time.Second,
	})
	if out.Status != "failed" {
		t.Fatalf("expected failed, got %q", out.Status)
	}
	if !strings.Contains(out.Error, "invalid working directory") {
		t.Fatalf("expected cwd error, got %q", out.Error)
	}
}

func TestRunStateWrapHook(t *testing.T) {
	// Wrap hook: a sandbox-like shim that records a marker then execs its args.
	ctx := context.Background()
	out := RunState(ctx, StateSpec{
		Command: []string{"bash", "-c", "echo wrapped"},
		Env:     []string{"PATH=/usr/bin:/bin"},
		Wrap:    []string{"sh", "-c", "echo MARKER; exec \"$@\"", "--"},
		Timeout: time.Second,
	})
	if out.Status != "ok" {
		t.Fatalf("expected ok, got %q (err=%q, stderr=%q)", out.Status, out.Error, out.Stderr)
	}
	if !strings.Contains(out.Stdout, "MARKER") {
		t.Fatalf("expected marker in stdout, got %q", out.Stdout)
	}
	if !strings.Contains(out.Stdout, "wrapped") {
		t.Fatalf("expected inner command output in stdout, got %q", out.Stdout)
	}
}
