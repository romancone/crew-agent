package warm

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"crew-agent/internal/testutil"
)

func TestRepo(t *testing.T) {
	for in, want := range map[string]string{"p": "crew-p", "My_App": "crew-my-app", "smoke-test/eval": "crew-smoke-test-eval", "a..b-": "crew-a-b"} {
		if got := Repo(in); got != want {
			t.Errorf("Repo(%q) = %q, want %q", in, got, want)
		}
	}
}

// The tag follows the pin and the committed go.sum; a repository without one ends in 0.
func TestTag(t *testing.T) {
	repo := testutil.GitRepo(t, filepath.Join(t.TempDir(), "code"))
	a := Tag("img@sha256:1", repo)
	if !strings.HasPrefix(a, Prefix("img@sha256:1")) || !strings.HasSuffix(a, "-0") || Prefix("img@sha256:1") == Prefix("img@sha256:2") {
		t.Fatalf("tag %q", a)
	}
	os.WriteFile(filepath.Join(repo, "go.sum"), []byte("x v1 h1:a=\n"), 0o644)
	exec.Command("git", "-C", repo, "add", "go.sum").Run()
	exec.Command("git", "-C", repo, "commit", "-q", "-m", "sum").Run()
	b := Tag("img@sha256:1", repo)
	if b == a || len(b) != len(Prefix("img@sha256:1"))+12 {
		t.Fatalf("tag with go.sum %q", b)
	}
}

// Find prefers the current snapshot, falls back to one from the same pin, and never takes another pin's.
func TestFind(t *testing.T) {
	home := t.TempDir()
	repo := testutil.GitRepo(t, filepath.Join(home, "code"))
	cur := Tag("pin", repo)
	entry := func(tag string) string {
		return `{"id":"sha256:1","repository":"docker.io/library/crew-p","tag":"` + tag + `"}`
	}
	cases := map[string]struct {
		list    string
		ref     string
		current bool
	}{
		"none":          {"[]", "", false},
		"current":       {"[" + entry(Prefix("pin")+"aaaaaaaaaaaa") + "," + entry(cur) + "]", "crew-p:" + cur, true},
		"stale":         {"[" + entry(Prefix("pin")+"aaaaaaaaaaaa") + "]", "crew-p:" + Prefix("pin") + "aaaaaaaaaaaa", false},
		"other pin":     {"[" + entry(Prefix("old")+"0") + "]", "", false},
		"other project": {`[{"id":"sha256:1","repository":"docker.io/library/crew-q","tag":"` + cur + `"}]`, "", false},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			testutil.FakeSbx(t, home)
			t.Setenv("FAKE_TEMPLATES", c.list)
			if ref, current := Find("p", "pin", repo); ref != c.ref || current != c.current {
				t.Errorf("got %q %v, want %q %v", ref, current, c.ref, c.current)
			}
		})
	}
}
