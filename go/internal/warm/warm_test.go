package warm

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"crew-agent/internal/testutil"
)

// Every project has its own repository, even two whose names read alike.
func TestRepo(t *testing.T) {
	for in, want := range map[string]string{"p": "crew-p-", "My_App": "crew-my-app-", "smoke-test/eval": "crew-smoke-test-eval-", "a..b-": "crew-a-b-"} {
		if got := Repo(in); !strings.HasPrefix(got, want) || len(got) != len(want)+8 {
			t.Errorf("Repo(%q) = %q, want %q and 8 hex", in, got, want)
		}
	}
	if Repo("My_App") == Repo("my-app") {
		t.Error("My_App and my-app share a repository")
	}
}

// The prefix follows the pin and the image it names; the sums follow every committed go.sum, 0 without one.
func TestTag(t *testing.T) {
	if Prefix("img:v1", "sha256:a") == Prefix("img:v1", "sha256:b") || Prefix("img:v1", "sha256:a") == Prefix("img:v2", "sha256:a") {
		t.Fatal("the prefix ignores the pin or its image")
	}
	repo := testutil.GitRepo(t, filepath.Join(t.TempDir(), "code"))
	if s := Sums(repo); s != "0" {
		t.Fatalf("sums without go.sum %q", s)
	}
	commit := func(f, body string) string {
		os.MkdirAll(filepath.Dir(filepath.Join(repo, f)), 0o755)
		os.WriteFile(filepath.Join(repo, f), []byte(body), 0o644)
		exec.Command("git", "-C", repo, "add", f).Run()
		exec.Command("git", "-C", repo, "commit", "-q", "-m", f).Run()
		return Sums(repo)
	}
	a := commit("go/go.sum", "x v1 h1:a=\n")
	b := commit("go/go.sum", "x v2 h1:b=\n")
	c := commit("tools/go.sum", "y v1 h1:c=\n")
	if a == "0" || len(a) != 12 || a == b || b == c {
		t.Fatalf("sums %q %q %q", a, b, c)
	}
	if n := NewTag("img:v1", "sha256:a", repo); !strings.HasPrefix(n, Current("img:v1", "sha256:a", repo)) || stamp(n) == 0 {
		t.Fatalf("new tag %q", n)
	}
}

// Find prefers the newest current snapshot, falls back to the newest from the same pin and image, and never takes
// another pin's, another image's under the pin's name, or another project's.
func TestFind(t *testing.T) {
	home := t.TempDir()
	repo := testutil.GitRepo(t, filepath.Join(home, "code"))
	pin := `{"id":"sha256:img1","repository":"docker.io/x/tpl","tag":"v1"},`
	cur, pre := Current("x/tpl:v1", "sha256:img1", repo), Prefix("x/tpl:v1", "sha256:img1")
	entry := func(tag string) string {
		return `{"id":"sha256:1","repository":"docker.io/library/` + Repo("p") + `","tag":"` + tag + `"}`
	}
	cases := map[string]struct {
		list    string
		ref     string
		current bool
	}{
		"none":          {"[" + pin + entry("x") + "]", "", false},
		"current":       {"[" + pin + entry(pre+"aaaaaaaaaaaa-9") + "," + entry(cur+"1") + "," + entry(cur+"2") + "]", Repo("p") + ":" + cur + "2", true},
		"stale":         {"[" + pin + entry(pre+"aaaaaaaaaaaa-1") + "," + entry(pre+"bbbbbbbbbbbb-2") + "]", Repo("p") + ":" + pre + "bbbbbbbbbbbb-2", false},
		"other pin":     {"[" + pin + entry(Prefix("old", "sha256:img1")+"0-1") + "]", "", false},
		"other image":   {"[" + pin + entry(Prefix("x/tpl:v1", "sha256:img0")+"0-1") + "]", "", false},
		"pin not local": {"[" + entry(cur+"1") + "]", "", false},
		"other project": {"[" + pin + `{"id":"sha256:1","repository":"docker.io/library/` + Repo("q") + `","tag":"` + cur + `1"}]`, "", false},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			testutil.FakeSbx(t, home)
			t.Setenv("FAKE_TEMPLATES", c.list)
			if ref, current := Find("p", "x/tpl:v1", repo); ref != c.ref || current != c.current {
				t.Errorf("got %q %v, want %q %v", ref, current, c.ref, c.current)
			}
		})
	}
}
