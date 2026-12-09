package agent

import (
	"bytes"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"crew-agent/internal/testutil"
)

const fakeSbx = `#!/bin/sh
case "$*" in
  "ls --json") echo "[]" ;;
  "ls") echo "No sandboxes found" ;;
  "version") echo "sbx version v0.54.1 abc" ;;
esac
exit 0
`

// world is a throwaway HOME with a project p, a code repo, a task and a stand-in sbx first on PATH.
type world struct{ home, repo, proj, task string }

func newWorld(t *testing.T) world {
	t.Helper()
	home := t.TempDir()
	home, _ = filepath.EvalSymlinks(home)
	bin := filepath.Join(home, "bin")
	os.MkdirAll(bin, 0o755)
	os.WriteFile(filepath.Join(bin, "sbx"), []byte(fakeSbx), 0o755)
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	t.Setenv("HOME", home)
	t.Setenv("CREW_HOME", "")
	repo := testutil.GitRepo(t, filepath.Join(home, "code"))
	proj := filepath.Join(home, ".crew", "p")
	os.MkdirAll(filepath.Join(proj, "tasks"), 0o700)
	sec := filepath.Join(proj, "secret")
	os.WriteFile(sec, []byte("tok\n"), 0o600)
	os.WriteFile(filepath.Join(proj, "sbxenv.yaml"), []byte(testutil.Spec(t, home, repo, sec)), 0o600)
	task := filepath.Join(proj, "tasks", "task-1.md")
	os.WriteFile(task, []byte("# t\nType: feature\n"), 0o644)
	return world{home, repo, proj, task}
}

// A .running whose monitor is dead becomes an orphaned job: marker, classification, signal line; the lock of a dead owner is taken over.
func TestReconcileAndLock(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix")
	}
	w := newWorld(t)
	jobs := filepath.Join(w.proj, "jobs")
	dir := filepath.Join(jobs, "20261201", "000000-task-1-run-001")
	os.MkdirAll(dir, 0o755)
	os.WriteFile(filepath.Join(dir, ".running"), []byte("999999\n"), 0o644)
	os.MkdirAll(filepath.Join(jobs, ".lock"), 0o755)
	os.WriteFile(filepath.Join(jobs, ".lock", "pid"), []byte("999998\n"), 0o644)
	var errOut bytes.Buffer
	if _, err := Cancel("p", dir, &errOut); err != nil {
		t.Fatal(err)
	}
	log, _ := os.ReadFile(filepath.Join(dir, "error.log"))
	sig, _ := os.ReadFile(filepath.Join(w.proj, "signal"))
	if _, err := os.Stat(filepath.Join(dir, ".failed")); err != nil || !strings.Contains(string(log), "classification: orphaned") || string(sig) != dir+"\n" {
		t.Fatalf("log %q signal %q", log, sig)
	}
	if _, err := os.Stat(filepath.Join(dir, ".running")); err == nil {
		t.Fatal(".running left")
	}
	if _, err := os.Stat(filepath.Join(jobs, ".lock")); err == nil {
		t.Fatal("lock left behind")
	}
}

// A lock held by a live spawn is respected.
func TestLockHeld(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix")
	}
	w := newWorld(t)
	holder := exec.Command("sh", "-c", "sleep 30; :", "crew spawn")
	holder.Start()
	defer holder.Process.Kill()
	jobs := filepath.Join(w.proj, "jobs")
	os.MkdirAll(filepath.Join(jobs, ".lock"), 0o755)
	os.WriteFile(filepath.Join(jobs, ".lock", "pid"), []byte(strconv.Itoa(holder.Process.Pid)+"\n"), 0o644)
	_, err := Spawn(SpawnOptions{Project: "p", Task: w.task, N: "001", Root: "../../..", Self: "/bin/false"})
	var r *Refused
	if !errors.As(err, &r) || r.Reason != LockHeld {
		t.Fatalf("got %v", err)
	}
	if _, err := os.Stat(filepath.Join(jobs, ".lock")); err != nil {
		t.Fatal("a live owner's lock was removed")
	}
}

// Every refusal before a sandbox exists names its reason and leaves no job directory.
func TestSpawnRefusals(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the stand-in sbx is a shell script")
	}
	cases := map[string]struct {
		mk   func(t *testing.T, w world) SpawnOptions
		want Reason
	}{
		"no task":     {func(t *testing.T, w world) SpawnOptions { return SpawnOptions{N: "001"} }, Usage},
		"task absent": {func(t *testing.T, w world) SpawnOptions { return SpawnOptions{Task: w.task + ".x", N: "001"} }, TaskMissing},
		"no Type line": {func(t *testing.T, w world) SpawnOptions {
			os.WriteFile(w.task, []byte("# t\n"), 0o644)
			return SpawnOptions{Task: w.task, N: "001"}
		}, NoType},
		"bad N": {func(t *testing.T, w world) SpawnOptions { return SpawnOptions{Task: w.task, N: "1"} }, BadN},
		"own prompt absent": {func(t *testing.T, w world) SpawnOptions {
			ownPrompt(t, w, filepath.Join(w.home, "none.md"))
			return SpawnOptions{Task: w.task, N: "001"}
		}, PromptMissing},
		"own prompt, no Type line": {func(t *testing.T, w world) SpawnOptions {
			ownPrompt(t, w, writePrompt(t, filepath.Join(w.home, "prompts")))
			os.WriteFile(w.task, []byte("# t\n"), 0o644)
			return SpawnOptions{Task: w.task, N: "1"}
		}, BadN},
		"secret beside the prompt": {func(t *testing.T, w world) SpawnOptions {
			ownPrompt(t, w, writePrompt(t, w.proj))
			return SpawnOptions{Task: w.task, N: "001"}
		}, SecretMounted},
		"read absent": {func(t *testing.T, w world) SpawnOptions {
			return SpawnOptions{Task: w.task, N: "001", Reads: []string{filepath.Join(w.home, "none")}}
		}, ReadMissing},
		"detached HEAD": {func(t *testing.T, w world) SpawnOptions {
			exec.Command("git", "-C", w.repo, "checkout", "-q", "--detach").Run()
			return SpawnOptions{Task: w.task, N: "001"}
		}, Detached},
		"no git identity": {func(t *testing.T, w world) SpawnOptions {
			exec.Command("git", "-C", w.repo, "config", "--unset", "user.email").Run()
			t.Setenv("GIT_CONFIG_GLOBAL", "/dev/null")
			return SpawnOptions{Task: w.task, N: "001"}
		}, NoIdentity},
		"env incomplete": {func(t *testing.T, w world) SpawnOptions {
			f := filepath.Join(w.proj, "sbxenv.yaml")
			b, _ := os.ReadFile(f)
			os.WriteFile(f, []byte(strings.Replace(string(b), `AGENT_MODEL: "m"`, `AGENT_MODEL: ""`, 1)), 0o600)
			return SpawnOptions{Task: w.task, N: "001"}
		}, EnvIncomplete},
		"secret beside the task": {func(t *testing.T, w world) SpawnOptions {
			t2 := filepath.Join(w.proj, "t2.md")
			os.WriteFile(t2, []byte("Type: bugfix\n"), 0o644)
			return SpawnOptions{Task: t2, N: "001"}
		}, SecretMounted},
		"secret under a read dir": {func(t *testing.T, w world) SpawnOptions {
			return SpawnOptions{Task: w.task, N: "001", Reads: []string{w.proj}}
		}, SecretMounted},
		"secret under /": {func(t *testing.T, w world) SpawnOptions {
			return SpawnOptions{Task: w.task, N: "001", Reads: []string{"/"}}
		}, SecretMounted},
		"job running": {func(t *testing.T, w world) SpawnOptions {
			d := filepath.Join(w.proj, "jobs", "20261201", "000000-x-run-001")
			os.MkdirAll(d, 0o755)
			holder := exec.Command("sh", "-c", "sleep 20; :", "crew watch")
			holder.Start()
			t.Cleanup(func() { holder.Process.Kill() })
			os.WriteFile(filepath.Join(d, ".running"), []byte(strconv.Itoa(holder.Process.Pid)+"\n"), 0o644)
			return SpawnOptions{Task: w.task, N: "001"}
		}, JobRunning},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			o := c.mk(t, w)
			o.Project, o.Root, o.Self, o.Stderr = "p", "../../..", "/bin/false", io.Discard
			_, err := Spawn(o)
			var r *Refused
			if !errors.As(err, &r) || r.Reason != c.want {
				t.Fatalf("want %s, got %v", c.want, err)
			}
			if days, _ := filepath.Glob(filepath.Join(w.proj, "jobs", "2*", "*-task-1-run-*")); len(days) > 0 {
				t.Errorf("job directory left: %v", days)
			}
		})
	}
}

// ownPrompt sets crew_systemPrompt in the world's spec.
func ownPrompt(t *testing.T, w world, path string) {
	t.Helper()
	f := filepath.Join(w.proj, "sbxenv.yaml")
	b, _ := os.ReadFile(f)
	os.WriteFile(f, []byte(string(b)+"  crew_systemPrompt:\n    default: "+path+"\n"), 0o600)
}

func writePrompt(t *testing.T, dir string) string {
	t.Helper()
	os.MkdirAll(dir, 0o755)
	p := filepath.Join(dir, "prompt.md")
	os.WriteFile(p, []byte("You are an agent.\n"), 0o644)
	return p
}
