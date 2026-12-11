package agent

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"crew-agent/internal/runspec"
	"crew-agent/internal/warm"
)

// recordingSbx replaces the world's sbx with one that logs every call and lists $SBX_TEMPLATES; FAKE_WARMFAIL fails exec.
func recordingSbx(t *testing.T, w world, templates string) string {
	t.Helper()
	log := filepath.Join(w.home, "sbx.log")
	list := filepath.Join(w.home, "templates.json")
	os.WriteFile(list, []byte(templates), 0o644)
	t.Setenv("SBX_LOG", log)
	t.Setenv("SBX_TEMPLATES", list)
	os.WriteFile(filepath.Join(w.home, "bin", "sbx"), []byte(`#!/bin/sh
echo "$*" >> "$SBX_LOG"
case "$*" in
  "template ls --all --json") cat "$SBX_TEMPLATES" ;;
  "ls --json") echo "[]" ;;
  exec*) [ -n "$FAKE_WARMFAIL" ] && exit 3 ;;
esac
exit 0
`), 0o755)
	return log
}

func entry(tag string) string {
	return `{"id":"sha256:1","repository":"docker.io/library/crew-p","tag":"` + tag + `"}`
}

// crew warm creates from the pin, runs the warm-up in the repository, stops, saves the current tag, drops the older
// snapshot and removes its sandbox.
func TestWarm(t *testing.T) {
	w := newWorld(t)
	tag := warm.Tag(runspec.DefaultTemplate, w.repo)
	old := warm.Prefix("an older pin") + "0"
	log := recordingSbx(t, w, "["+entry(old)+"]")
	ref, err := Warm(WarmOptions{Project: "p", Out: io.Discard})
	if err != nil || ref != "crew-p:"+tag {
		t.Fatalf("ref %q err %v", ref, err)
	}
	b, _ := os.ReadFile(log)
	calls := string(b)
	for _, want := range []string{
		"create --name crew-warm-", "-t " + runspec.DefaultTemplate + " --memory 2g --clone claude " + w.repo + "\n",
		"-w " + w.repo + " crew-warm-", "bash -lc " + runspec.DefaultWarmUp + "\n",
		"\nstop crew-warm-", "\ntemplate save crew-warm-", " crew-p:" + tag + "\n",
		"\ntemplate rm --force crew-p:" + old + "\n", "\nrm --force crew-warm-",
	} {
		if !strings.Contains(calls, want) {
			t.Errorf("no %q in\n%s", want, calls)
		}
	}
	if strings.Index(calls, "\nstop ") > strings.Index(calls, "\ntemplate save ") {
		t.Errorf("saved before stopping:\n%s", calls)
	}
}

// A failing warm-up saves nothing and still removes the sandbox.
func TestWarmUpFails(t *testing.T) {
	w := newWorld(t)
	log := recordingSbx(t, w, "[]")
	t.Setenv("FAKE_WARMFAIL", "1")
	_, err := Warm(WarmOptions{Project: "p", Out: io.Discard})
	var r *Refused
	if !errors.As(err, &r) || r.Reason != WarmUpFailed {
		t.Fatalf("err %v", err)
	}
	b, _ := os.ReadFile(log)
	if strings.Contains(string(b), "template save") || !strings.Contains(string(b), "\nrm --force crew-warm-") {
		t.Errorf("calls:\n%s", b)
	}
}

// crew spawn starts from a snapshot made from the pin, with --pull never, and from the pin otherwise.
func TestCreateArgs(t *testing.T) {
	w := newWorld(t)
	e, err := load("p")
	if err != nil {
		t.Fatal(err)
	}
	pin := runspec.DefaultTemplate
	cases := map[string]struct{ list, tpl, snap string }{
		"none":      {"[]", pin, ""},
		"current":   {"[" + entry(warm.Tag(pin, w.repo)) + "]", "crew-p:" + warm.Tag(pin, w.repo), "crew-p:" + warm.Tag(pin, w.repo)},
		"stale":     {"[" + entry(warm.Prefix(pin)+"aaaaaaaaaaaa") + "]", "crew-p:" + warm.Prefix(pin) + "aaaaaaaaaaaa", "crew-p:" + warm.Prefix(pin) + "aaaaaaaaaaaa"},
		"other pin": {"[" + entry(warm.Prefix("old")+"0") + "]", pin, ""},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			recordingSbx(t, w, c.list)
			args, snap := createArgs("p", e.spec, "sb")
			got := strings.Join(args, " ")
			want := "create --name sb -t " + c.tpl + " --memory 2g"
			if c.snap != "" {
				want += " --pull never"
			}
			if got != want || snap != c.snap {
				t.Errorf("got %q %q, want %q %q", got, snap, want, c.snap)
			}
		})
	}
}

// A snapshot that fails to start is noted and the job's sandbox comes from the pin.
func TestSpawnSnapshotFallback(t *testing.T) {
	w := newWorld(t)
	log := recordingSbx(t, w, "["+entry(warm.Tag(runspec.DefaultTemplate, w.repo))+"]")
	os.WriteFile(filepath.Join(w.home, "bin", "sbx"), []byte(`#!/bin/sh
echo "$*" >> "$SBX_LOG"
case "$*" in
  "template ls --all --json") cat "$SBX_TEMPLATES" ;;
  "ls --json") echo "[]" ;;
  "create "*"-t crew-p:"*) echo "error: snapshot broken"; exit 1 ;;
  "secret set-custom "*) echo "Generated placeholder: ph" ;;
esac
exit 0
`), 0o755)
	j, err := Spawn(SpawnOptions{Project: "p", Task: w.task, N: "001", Root: w.home, Self: "/usr/bin/true", Stderr: io.Discard})
	if err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(log)
	el, _ := os.ReadFile(filepath.Join(j.Dir, "error.log"))
	if strings.Count(string(b), "\ncreate ") != 2 || !strings.Contains(string(b), "create --name "+j.Sandbox+" -t "+runspec.DefaultTemplate+" ") {
		t.Errorf("calls:\n%s", b)
	}
	if !strings.Contains(string(el), "sandbox from warm snapshot crew-p:") || !strings.Contains(string(el), "warm snapshot failed, sandbox from the pin: error: snapshot broken") {
		t.Errorf("error.log:\n%s", el)
	}
}
