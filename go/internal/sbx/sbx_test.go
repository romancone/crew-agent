package sbx

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestVersionLE(t *testing.T) {
	for _, c := range []struct {
		a, b string
		le   bool
	}{
		{"0.39", "0.54.1", true}, {"0.54.1", "0.54.1", true}, {"0.60.0", "0.54.1", false}, {"0.9", "0.10", true}, {"1", "0.99", false},
	} {
		if VersionLE(c.a, c.b) != c.le {
			t.Errorf("%s <= %s: want %v", c.a, c.b, c.le)
		}
	}
}

func TestPlaceholder(t *testing.T) {
	if got := Placeholder("Secret registered\n  Generated placeholder: sbx-ph-abc123\n"); got != "sbx-ph-abc123" {
		t.Errorf("got %q", got)
	}
	if Placeholder("no placeholder here") != "" {
		t.Error("placeholder from nothing")
	}
}

func TestStripANSI(t *testing.T) {
	if got := StripANSI("\x1b[32mDaemon — healthy\x1b[0m"); got != "Daemon — healthy" {
		t.Errorf("got %q", got)
	}
}

// JSON drops the boxed banner sbx prints around its output; Version reads the version line.
func TestOutputParsing(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the stand-in sbx is a shell script")
	}
	bin := t.TempDir()
	os.WriteFile(filepath.Join(bin, "sbx"), []byte(`#!/bin/sh
case "$*" in
  "ls --json") printf '╭──╮\n│ an update is available │\n╰──╯\n[{"name":"a"}]\n' ;;
  "version") echo "sbx version v0.54.1 abc" ;;
esac
`), 0o755)
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	if l, err := List(); err != nil || len(l) != 1 || l[0].Name != "a" {
		t.Errorf("List %v %v", l, err)
	}
	if v := Version(); v != "0.54.1" {
		t.Errorf("Version %q", v)
	}
}
