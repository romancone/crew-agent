package agent

import (
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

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

// pinEntry lists the default pin as pulled, image sha256:img1.
const pinEntry = `{"id":"sha256:img1","repository":"docker.io/docker/sandbox-templates","tag":"claude-code"},`

func entry(tag string) string {
	return `{"id":"sha256:1","repository":"docker.io/library/` + warm.Repo("p") + `","tag":"` + tag + `"}`
}

// crew warm creates from the pin, runs the warm-up in the repository, stops, saves a new current tag, drops every
// other snapshot and removes its sandbox.
func TestWarm(t *testing.T) {
	w := newWorld(t)
	cur := warm.Current(runspec.DefaultTemplate, "sha256:img1", w.repo)
	old := warm.Prefix("an older pin", "sha256:img0") + "0-1"
	log := recordingSbx(t, w, "["+pinEntry+entry(old)+","+entry(cur+"1")+"]")
	ref, err := Warm(WarmOptions{Project: "p", Out: io.Discard})
	if err != nil || !strings.HasPrefix(ref, warm.Repo("p")+":"+cur) || ref == warm.Repo("p")+":"+cur+"1" {
		t.Fatalf("ref %q err %v", ref, err)
	}
	b, _ := os.ReadFile(log)
	calls := string(b)
	for _, want := range []string{
		"create --name crew-warm-", "-t " + runspec.DefaultTemplate + " --memory 2g --clone claude " + w.repo + "\n",
		"-w " + w.repo + " crew-warm-", "bash -lc " + runspec.DefaultWarmUp + "\n",
		"\nstop crew-warm-", "\ntemplate save crew-warm-", " " + ref + "\n",
		"\ntemplate rm --force " + warm.Repo("p") + ":" + old + "\n", "\ntemplate rm --force " + warm.Repo("p") + ":" + cur + "1\n",
		"\nrm --force crew-warm-",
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
	log := recordingSbx(t, w, "["+pinEntry[:len(pinEntry)-1]+"]")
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
	cur := warm.Repo("p") + ":" + warm.Current(pin, "sha256:img1", w.repo) + "1"
	stale := warm.Prefix(pin, "sha256:img1") + "aaaaaaaaaaaa-1"
	cases := map[string]struct{ list, tpl, snap string }{
		"none":        {"[" + pinEntry[:len(pinEntry)-1] + "]", pin, ""},
		"current":     {"[" + pinEntry + entry(cur[len(warm.Repo("p"))+1:]) + "]", cur, cur},
		"stale":       {"[" + pinEntry + entry(stale) + "]", warm.Repo("p") + ":" + stale, warm.Repo("p") + ":" + stale},
		"other pin":   {"[" + pinEntry + entry(warm.Prefix("old", "sha256:img1")+"0-1") + "]", pin, ""},
		"other image": {"[" + pinEntry + entry(warm.Prefix(pin, "sha256:img0")+"0-1") + "]", pin, ""},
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

// A snapshot that fails where the pin starts is removed, its clone refs dropped, and the job runs from the pin; the
// job's error.log, read to classify the job, never carries crew's own notes. When the pin fails too, the refusal names
// both and the snapshot stays.
func TestSpawnSnapshotFallback(t *testing.T) {
	for _, pinFails := range []bool{false, true} {
		w := newWorld(t)
		snap := warm.Repo("p") + ":" + warm.Current(runspec.DefaultTemplate, "sha256:img1", w.repo) + "1"
		log := recordingSbx(t, w, "["+pinEntry+entry(snap[len(warm.Repo("p"))+1:])+"]")
		t.Setenv("REPO", w.repo)
		if pinFails {
			t.Setenv("FAKE_PINFAIL", "1")
		}
		os.WriteFile(filepath.Join(w.home, "bin", "sbx"), []byte(`#!/bin/sh
echo "$*" >> "$SBX_LOG"
case "$*" in
  "template ls --all --json") cat "$SBX_TEMPLATES" ;;
  "ls --json") echo "[]" ;;
  "create "*"-t crew-p-"*) git -C "$REPO" update-ref "refs/sandboxes/$3/main" HEAD; echo "error: snapshot broken"; exit 1 ;;
  "create "*) [ -n "$FAKE_PINFAIL" ] && { echo "error: pin broken"; exit 1; } ;;
  "secret set-custom "*) echo "Generated placeholder: ph" ;;
esac
exit 0
`), 0o755)
		var stderr strings.Builder
		j, err := Spawn(SpawnOptions{Project: "p", Task: w.task, N: "001", Root: w.home, Self: "/usr/bin/true", Stderr: &stderr})
		b, _ := os.ReadFile(log)
		calls := string(b)
		refs, _ := exec.Command("git", "-C", w.repo, "for-each-ref", "refs/sandboxes/").Output()
		if strings.Count(calls, "\ncreate ") != 2 || len(refs) != 0 {
			t.Errorf("pin fails %v: refs %q, calls:\n%s", pinFails, refs, calls)
		}
		if pinFails {
			var r *Refused
			if !errors.As(err, &r) || !strings.Contains(r.Msg, "from warm snapshot "+snap+" (error: snapshot broken) and from the pin") || strings.Contains(calls, "template rm") {
				t.Errorf("both fail: %v\n%s", err, calls)
			}
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		el, _ := os.ReadFile(filepath.Join(j.Dir, "error.log"))
		if !strings.Contains(calls, "create --name "+j.Sandbox+" -t "+runspec.DefaultTemplate+" ") || !strings.Contains(calls, "\ntemplate rm --force "+snap+"\n") ||
			strings.Contains(string(el), "snapshot") || !strings.Contains(stderr.String(), "warm snapshot "+snap+" did not start (error: snapshot broken) and is removed") {
			t.Errorf("calls:\n%s\nerror.log: %q\nstderr: %q", calls, el, stderr.String())
		}
	}
}

// A job that starts from a snapshot tells its monitor, which names it in the footer.
func TestSpawnFromSnapshot(t *testing.T) {
	w := newWorld(t)
	snap := warm.Repo("p") + ":" + warm.Current(runspec.DefaultTemplate, "sha256:img1", w.repo) + "1"
	recordingSbx(t, w, "["+pinEntry+entry(snap[len(warm.Repo("p"))+1:])+"]")
	b, _ := os.ReadFile(filepath.Join(w.home, "bin", "sbx"))
	os.WriteFile(filepath.Join(w.home, "bin", "sbx"), []byte(strings.Replace(string(b), "esac", `  "secret set-custom "*) echo "Generated placeholder: ph" ;;
esac`, 1)), 0o755)
	got := filepath.Join(w.home, "snapshot")
	self := filepath.Join(w.home, "monitor")
	os.WriteFile(self, []byte("#!/bin/sh\necho \"$AGENT_SNAPSHOT\" > "+got+".tmp && mv "+got+".tmp "+got+"\n"), 0o755)
	if _, err := Spawn(SpawnOptions{Project: "p", Task: w.task, N: "001", Root: w.home, Self: self, Stderr: io.Discard}); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 50; i++ {
		if b, err := os.ReadFile(got); err == nil {
			if strings.TrimSpace(string(b)) != snap {
				t.Errorf("AGENT_SNAPSHOT %q, want %q", b, snap)
			}
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatal("the monitor never started")
}

// crew warm holds the project lock, never runs beside a job, and names a sandbox it could not remove.
func TestWarmGuards(t *testing.T) {
	w := newWorld(t)
	recordingSbx(t, w, "["+pinEntry[:len(pinEntry)-1]+"]")
	e, err := load("p")
	if err != nil {
		t.Fatal(err)
	}
	var r *Refused
	hold := func(args string) int {
		p := exec.Command("sh", "-c", "sleep 30; :", args)
		p.Start()
		t.Cleanup(func() { p.Process.Kill() })
		return p.Process.Pid
	}
	lock := filepath.Join(e.spec.JobDir, ".lock")
	os.MkdirAll(lock, 0o755)
	os.WriteFile(filepath.Join(lock, "pid"), []byte(strconv.Itoa(hold("crew warm"))+"\n"), 0o644)
	if _, err := Warm(WarmOptions{Project: "p", Out: io.Discard}); !errors.As(err, &r) || r.Reason != LockHeld {
		t.Errorf("beside another warm: %v", err)
	}
	os.RemoveAll(lock)
	d := filepath.Join(e.spec.JobDir, "20260101", "000000-t-run-001")
	os.MkdirAll(d, 0o755)
	os.WriteFile(filepath.Join(d, ".running"), []byte(strconv.Itoa(hold("crew watch"))+"\n"), 0o644)
	if _, err := Warm(WarmOptions{Project: "p", Out: io.Discard}); !errors.As(err, &r) || r.Reason != JobRunning {
		t.Errorf("beside a job: %v", err)
	}
	os.Remove(filepath.Join(d, ".running"))
	sb := "crew-warm-" + strconv.Itoa(os.Getpid())
	os.WriteFile(filepath.Join(w.home, "bin", "sbx"), []byte(`#!/bin/sh
case "$*" in
  "template ls --all --json") cat "$SBX_TEMPLATES" ;;
  "ls --json") echo '[{"name":"`+sb+`"}]' ;;
  "rm --force "*) exit 1 ;;
esac
exit 0
`), 0o755)
	var out strings.Builder
	if _, err := Warm(WarmOptions{Project: "p", Out: &out}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "sandbox "+sb+" not removed — sbx rm --force "+sb) {
		t.Errorf("output:\n%s", out.String())
	}
}
