package data

import (
	"os"
	"strings"
	"testing"
)

func TestFormatPath_TildeReplacement(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skip("no home dir")
	}
	if got := FormatPath(home); got != "~" {
		t.Errorf("home -> %q, want ~", got)
	}
	nested := strings.Join([]string{home, "a", "b"}, string(os.PathSeparator))
	if got := FormatPath(nested); got != "~/a/b" {
		t.Errorf("nested -> %q, want ~/a/b", got)
	}
	if got := FormatPath("/tmp/x"); got != "/tmp/x" {
		t.Errorf("non-home -> %q", got)
	}
	if got := FormatPath(""); got != "" {
		t.Errorf("empty -> %q", got)
	}
}

func TestFormatBranch(t *testing.T) {
	short := "main"
	if got := FormatBranch(short); got != short {
		t.Errorf("short -> %q", got)
	}
	long := strings.Repeat("a", 36)
	if got := FormatBranch(long); got != strings.Repeat("a", 32)+"..." {
		t.Errorf("long -> %q", got)
	}
	boundary := strings.Repeat("a", 35)
	if got := FormatBranch(boundary); got != boundary {
		t.Errorf("boundary (35) -> %q", got)
	}
}
