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
	return strings.NewReplacer("<project>", "p", "<project dir>", home, "<absolute path to the code repo>", repo, "<secret file>", secret,
		"https://<endpoint-host>/<anthropic-compatible-base>", "https://api.example.test/x", "<model-name>", "m").Replace(string(b))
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

// FakeSbx puts a stand-in sbx first on PATH: healthy, signed in, no sandboxes, no templates, version FAKE_VERSION or 0.56.0.
// FAKE_STALE set makes it report a daemon that needs a restart; FAKE_TEMPLATES replaces the --all template list, which plain ls hides; FAKE_BADKIT fails kit validate; FAKE_NOKIT is an sbx without it; FAKE_SANDBOXES replaces ls --json;
// FAKE_UPDATE=<version> makes diagnose report that version available.
func FakeSbx(t *testing.T, dir string) {
	t.Helper()
	bin := filepath.Join(dir, "fakebin")
	os.MkdirAll(bin, 0o755)
	os.WriteFile(filepath.Join(bin, "sbx"), []byte(`#!/bin/sh
case "$*" in
  "ls") [ -n "$FAKE_STALE" ] && echo "sbx daemon needs to restart"; echo "No sandboxes found" ;;
  "ls --json") echo "${FAKE_SANDBOXES:-[]}" ;;
  "version") echo "sbx version v${FAKE_VERSION:-0.56.0} abc" ;;
  "diagnose") printf 'Daemon — healthy\nVirtualization — supported\nAuthentication — authenticated\n'
    [ -n "$FAKE_UPDATE" ] && printf '! Binary version — update available: v%s (running v0.56.0)\n' "$FAKE_UPDATE" ;;
  "template ls --json") echo "[]" ;;
  "template ls --all --json") echo "${FAKE_TEMPLATES:-[]}" ;;
  "kit validate --help") [ -n "$FAKE_NOKIT" ] && exit 1 ;;
  "kit validate "*) [ -n "$FAKE_BADKIT" ] && { echo "error: not a valid kit"; exit 1; } ;;
esac
exit 0
`), 0o755)
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
}
