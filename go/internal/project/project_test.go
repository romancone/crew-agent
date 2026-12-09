package project

import (
	"errors"
	"os"
	"strings"
	"testing"

	"crew-agent/internal/runspec"
	"crew-agent/internal/testutil"
)

// sbxenv.yaml is read when present; otherwise agent.runspec, with agent.env's environment and what crew watch used to set.
func TestForms(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	p := New("p")
	os.MkdirAll(p.Home, 0o700)
	spec := testutil.Spec(t, p.Home, "/w/code", "/s")
	rs, _ := testutil.Legacy(spec)
	os.WriteFile(p.Runspec, []byte(rs), 0o600)
	os.WriteFile(p.AgentEnv, []byte("ANTHROPIC_BASE_URL=https://old.test\nAGENT_MODEL=old\nDISABLE_TELEMETRY=0\n"), 0o600)
	s, err := p.Load()
	if err != nil {
		t.Fatal(err)
	}
	if !p.Legacy() || p.File() != p.Runspec || p.EnvFile() != p.AgentEnv {
		t.Errorf("old form: legacy %v file %s env %s", p.Legacy(), p.File(), p.EnvFile())
	}
	if s.Env["AGENT_MODEL"] != "old" || s.Env["DISABLE_TELEMETRY"] != "1" || s.Env["DISABLE_ERROR_REPORTING"] != "1" || len(s.Env) != 5 {
		t.Errorf("old form env %v", s.Env)
	}

	os.WriteFile(p.Spec, []byte(spec), 0o600)
	if s, err = p.Load(); err != nil {
		t.Fatal(err)
	}
	if p.Legacy() || p.File() != p.Spec || p.EnvFile() != p.Spec {
		t.Errorf("new form: legacy %v file %s env %s", p.Legacy(), p.File(), p.EnvFile())
	}
	if s.Env["AGENT_MODEL"] != "m" || s.Env["CLAUDE_CODE_ATTRIBUTION_HEADER"] != "0" {
		t.Errorf("new form env %v", s.Env)
	}
}

// A spec that exists but cannot be read is reported, never replaced by the old files.
func TestUnreadableSpec(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	p := New("p")
	os.MkdirAll(p.Home, 0o700)
	rs, env := testutil.Legacy(testutil.Spec(t, p.Home, "/w/code", "/s"))
	os.WriteFile(p.Runspec, []byte(rs), 0o600)
	os.WriteFile(p.AgentEnv, []byte(env), 0o600)
	if err := os.Symlink(p.Spec, p.Spec); err != nil {
		t.Skip(err)
	}
	if p.Legacy() {
		t.Error("an unreadable spec fell back to the old form")
	}
	if _, err := p.Load(); err == nil {
		t.Error("an unreadable spec loaded")
	}
}

// A spec that links to a missing file is reported, never replaced by the old files.
func TestDanglingSpec(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	p := New("p")
	os.MkdirAll(p.Home, 0o700)
	rs, env := testutil.Legacy(testutil.Spec(t, p.Home, "/w/code", "/s"))
	os.WriteFile(p.Runspec, []byte(rs), 0o600)
	os.WriteFile(p.AgentEnv, []byte(env), 0o600)
	if err := os.Symlink(p.Spec+".gone", p.Spec); err != nil {
		t.Skip(err)
	}
	if p.Legacy() {
		t.Error("a dangling spec fell back to the old form")
	}
	if _, err := p.Load(); err == nil || !strings.Contains(err.Error(), "link to a missing file") {
		t.Errorf("want a dangling-link error, got %v", err)
	}
}

// A token in the old form's agent.env is refused at load: it would reach sbx's command line.
func TestLegacyToken(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	p := New("p")
	os.MkdirAll(p.Home, 0o700)
	rs, env := testutil.Legacy(testutil.Spec(t, p.Home, "/w/code", "/s"))
	os.WriteFile(p.Runspec, []byte(rs), 0o600)
	os.WriteFile(p.AgentEnv, []byte(env+"ANTHROPIC_AUTH_TOKEN=sk-x\n"), 0o600)
	var e *runspec.Error
	if _, err := p.Load(); !errors.As(err, &e) || e.Reason != runspec.LiteralToken {
		t.Fatalf("want %s, got %v", runspec.LiteralToken, err)
	}
}
