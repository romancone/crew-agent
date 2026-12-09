package eval

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"crew-agent/internal/project"
	"crew-agent/internal/testutil"
)

// The evals run in ~/.crew/<project>/eval/ with the project's settings and secret, on a repository of their own, in the project's form.
func TestDerive(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	p := project.New("p")
	os.MkdirAll(p.Home, 0o700)
	spec := testutil.Spec(t, home, "/w/code", filepath.Join(p.Home, "secret"))
	rs, env := testutil.Legacy(spec)
	check := func(form string, legacy bool) {
		name, err := derive("p")
		if err != nil {
			t.Fatal(err)
		}
		ep := project.New(name)
		s, err := ep.Load()
		if err != nil {
			t.Fatal(err)
		}
		if s.CodeRepo != filepath.Join(p.Home, "eval", "code") || s.JobDir != filepath.Join(p.Home, "eval", "jobs") || s.Secret.File != filepath.Join(p.Home, "secret") {
			t.Errorf("%s: %+v", form, s)
		}
		if ep.Legacy() != legacy || s.Env["AGENT_MODEL"] != "m" {
			t.Errorf("%s: legacy %v env %v", form, ep.Legacy(), s.Env)
		}
	}
	os.WriteFile(p.Runspec, []byte(rs), 0o600)
	os.WriteFile(p.AgentEnv, []byte(env), 0o600)
	check("old form", true)
	os.WriteFile(p.Spec, []byte(spec), 0o600)
	check("new form", false)
	os.Remove(p.Spec)
	check("back to the old form", true)
	if got, _ := project.Resolve(""); got != "p" {
		t.Errorf("the eval directory made the project ambiguous: %q", got)
	}
}

func TestDeriveWithoutSetup(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	if _, err := derive("nope"); err == nil || !strings.Contains(err.Error(), "crew setup") {
		t.Fatalf("got %v", err)
	}
}

// crew eval runs exactly one example: none, two, or an unknown one runs nothing.
func TestOneExample(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	root, _ := filepath.Abs("../../..")
	if got := Examples(root); !contains(got, "go-build-env") || !contains(got, "sandbox-report") {
		t.Fatalf("examples %v", got)
	}
	for _, names := range [][]string{nil, {"go-build-env", "sandbox-report"}, {"nope"}} {
		if rc := Run(Options{Names: names, Root: root, Out: io.Discard}); rc != 2 {
			t.Errorf("%v: exit %d, want 2", names, rc)
		}
	}
}
