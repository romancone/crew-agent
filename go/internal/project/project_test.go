package project

import (
	"os"
	"strings"
	"testing"

	"crew-agent/internal/testutil"
)

// Load reads sbxenv.yaml, its environment included; without one it names crew setup.
func TestLoad(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	p := New("p")
	os.MkdirAll(p.Home, 0o700)
	if _, err := p.Load(); err == nil || !strings.Contains(err.Error(), "crew setup") {
		t.Errorf("no spec: %v", err)
	}
	os.WriteFile(p.Spec, []byte(testutil.Spec(t, p.Home, "/w/code", "/s")), 0o600)
	s, err := p.Load()
	if err != nil {
		t.Fatal(err)
	}
	if s.CodeRepo != "/w/code" || s.Env["AGENT_MODEL"] != "m" || s.Env["CLAUDE_CODE_ATTRIBUTION_HEADER"] != "0" {
		t.Errorf("spec %+v", s)
	}
}

// A spec that exists but cannot be read is reported.
func TestUnreadableSpec(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	p := New("p")
	os.MkdirAll(p.Home, 0o700)
	if err := os.Symlink(p.Spec, p.Spec); err != nil {
		t.Skip(err)
	}
	if _, err := p.Load(); err == nil {
		t.Error("an unreadable spec loaded")
	}
}

// A spec that links to a missing file is named as one.
func TestDanglingSpec(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	p := New("p")
	os.MkdirAll(p.Home, 0o700)
	if err := os.Symlink(p.Spec+".gone", p.Spec); err != nil {
		t.Skip(err)
	}
	if _, err := p.Load(); err == nil || !strings.Contains(err.Error(), "link to a missing file") {
		t.Errorf("want a dangling-link error, got %v", err)
	}
}
