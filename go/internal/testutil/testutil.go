// Package testutil holds what the tests share: a git repository and a stand-in sbx.
package testutil

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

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
