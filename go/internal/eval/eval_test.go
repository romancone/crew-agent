package eval

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"crew-agent/internal/project"
	"crew-agent/internal/testutil"
)

// The evals run in ~/.crew/<project>/eval/ with the project's settings and secret, on a repository of their own.
func TestDerive(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CREW_HOME", "")
	p := project.New("p")
	os.MkdirAll(p.Home, 0o700)
	os.WriteFile(p.Spec, []byte(testutil.Spec(t, home, "/w/code", filepath.Join(p.Home, "secret"))), 0o600)
	name, err := derive("p")
	if err != nil {
		t.Fatal(err)
	}
	s, err := project.New(name).Load()
	if err != nil {
		t.Fatal(err)
	}
	if s.CodeRepo != filepath.Join(p.Home, "eval", "code") || s.JobDir != filepath.Join(p.Home, "eval", "jobs") || s.Secret.File != filepath.Join(p.Home, "secret") || s.Env["AGENT_MODEL"] != "m" {
		t.Errorf("%+v", s)
	}
	if got, _ := project.Resolve(""); got != "p" {
		t.Errorf("the eval directory made the project ambiguous: %q", got)
	}
}

func TestDeriveWithoutSetup(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("CREW_HOME", "")
	if _, err := derive("nope"); err == nil || !strings.Contains(err.Error(), "crew setup") {
		t.Fatalf("got %v", err)
	}
}

// crew eval runs exactly one example: none, two, or an unknown one runs nothing.
func TestOneExample(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("CREW_HOME", "")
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

// A MISSING doctor check stops the eval and is printed, not only counted.
func TestDoctorMissingPrinted(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CREW_HOME", "")
	testutil.FakeSbx(t, home)
	t.Setenv("FAKE_STALE", "1")
	p := project.New("p")
	os.MkdirAll(p.Home, 0o700)
	os.WriteFile(filepath.Join(p.Home, "secret"), []byte("k\n"), 0o600)
	os.WriteFile(p.Spec, []byte(testutil.Spec(t, home, "/w/code", filepath.Join(p.Home, "secret"))), 0o600)
	name, err := derive("p")
	if err != nil {
		t.Fatal(err)
	}
	root, _ := filepath.Abs("../../..")
	var out bytes.Buffer
	if one(Options{Project: name, Root: root, Out: &out}, "sandbox-report") {
		t.Fatal("passed with a stale sbx daemon")
	}
	if !strings.Contains(out.String(), "FAIL sandbox-report") || !strings.Contains(out.String(), "\n  MISSING  sbx was upgraded") {
		t.Errorf("output:\n%s", out.String())
	}
}
