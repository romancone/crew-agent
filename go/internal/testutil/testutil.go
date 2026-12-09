// Package testutil holds what the tests share: a git repository, a stand-in sbx and the agent's spec.
package testutil

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Spec is the plugin's templates/sbxenv.yaml for project p as crew setup fills it, endpoint https://api.example.test/x, model m.
// Tests call it from go/internal/<package>/.
func Spec(t *testing.T, home, repo, secret string) string {
	t.Helper()
	b, err := os.ReadFile("../../../templates/sbxenv.yaml")
	if err != nil {
		t.Fatal(err)
	}
	return strings.NewReplacer("<project>", "p", "<home>", home, "<absolute path to the code repo>", repo, "<secret file>", secret,
		"https://<endpoint-host>/<anthropic-compatible-base>", "https://api.example.test/x", "<model-name>", "m").Replace(string(b))
}

// Legacy splits a spec into crew-agent ≤ 0.3's agent.runspec and agent.env.
func Legacy(spec string) (runspec, env string) {
	var rs, ev []string
	in := false
	for _, l := range strings.Split(spec, "\n") {
		switch {
		case l == "env:":
			in = true
		case in && strings.HasPrefix(l, "  "):
			if k, v, ok := strings.Cut(strings.TrimSpace(l), ": "); ok && !strings.HasPrefix(k, "#") {
				ev = append(ev, k+"="+strings.Trim(v, `"`))
			}
		default:
			in = false
			rs = append(rs, l)
		}
	}
	return strings.Join(rs, "\n"), strings.Join(ev, "\n") + "\n"
}

// GitRepo makes dir a git repository on branch main with one empty commit and its own identity.
func GitRepo(t *testing.T, dir string) string {
	t.Helper()
	os.MkdirAll(dir, 0o755)
	for _, a := range [][]string{{"init", "-q", "-b", "main"}, {"config", "user.name", "T"}, {"config", "user.email", "t@example.test"}, {"commit", "-q", "--allow-empty", "-m", "base"}} {
		if out, err := exec.Command("git", append([]string{"-C", dir}, a...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", a, err, out)
		}
	}
	return dir
}

// FakeSbx puts a stand-in sbx first on PATH: healthy, signed in, no sandboxes, no templates, version FAKE_VERSION or 0.55.0.
// FAKE_STALE set makes it report a daemon that needs a restart; FAKE_TEMPLATES replaces the template list.
func FakeSbx(t *testing.T, dir string) {
	t.Helper()
	bin := filepath.Join(dir, "fakebin")
	os.MkdirAll(bin, 0o755)
	os.WriteFile(filepath.Join(bin, "sbx"), []byte(`#!/bin/sh
case "$*" in
  "ls") [ -n "$FAKE_STALE" ] && echo "sbx daemon needs to restart"; echo "No sandboxes found" ;;
  "ls --json") echo "[]" ;;
  "version") echo "sbx version v${FAKE_VERSION:-0.55.0} abc" ;;
  "diagnose") printf 'Daemon — healthy\nVirtualization — supported\nAuthentication — authenticated\n' ;;
  "template ls --json") echo "${FAKE_TEMPLATES:-[]}" ;;
esac
exit 0
`), 0o755)
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
}
