package agent

import (
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"crew-agent/internal/job"
	"crew-agent/internal/plugin"
	"crew-agent/internal/sbx"
	"crew-agent/internal/shell"
)

// WatchOptions are crew watch's arguments; spawn sets AGENT_TOKEN_PLACEHOLDER, AGENT_SPAWN_TS and AGENT_SNAPSHOT, the
// warm snapshot the sandbox started from or "", in its environment.
type WatchOptions struct {
	Project string
	Task    string
	Reads   []string
	Prompt  string // the prompt spawn checked and mounted; empty is the plugin's own
	Dir     string
	Root    string
}

// Seconds turns <n>s|m|h into seconds.
func Seconds(v string) int64 {
	if v == "" {
		return 0
	}
	n, _ := strconv.ParseInt(v[:len(v)-1], 10, 64)
	switch v[len(v)-1] {
	case 'm':
		return n * 60
	case 'h':
		return n * 3600
	case 's':
		return n
	}
	x, _ := strconv.ParseInt(v, 10, 64)
	return x
}

func mtime(p string) (int64, bool) {
	fi, err := os.Stat(p)
	if err != nil {
		return 0, false
	}
	return fi.ModTime().Unix(), true
}

// Watch monitors one job to its end: runs the supervisor in the VM, enforces MAX_WALL and MAX_IDLE, writes output.md,
// classifies, collects and finishes. TERM cancels the job.
func Watch(o WatchOptions) error {
	ph, spawnTS := os.Getenv("AGENT_TOKEN_PLACEHOLDER"), os.Getenv("AGENT_SPAWN_TS")
	if o.Dir == "" || o.Task == "" || ph == "" || spawnTS == "" {
		return refuse(Usage, "crew watch needs the job dir, --task, AGENT_TOKEN_PLACEHOLDER and AGENT_SPAWN_TS — spawn starts it")
	}
	e, err := load(o.Project)
	if err != nil {
		return err
	}
	s := e.spec
	dir := strings.TrimSuffix(o.Dir, "/")
	sb := job.Sandbox(e.p.Name, dir)
	n := dir[strings.LastIndex(dir, "-run-")+len("-run-"):]
	prompt := o.Prompt
	if prompt == "" {
		prompt = filepath.Join(o.Root, "agent", "system.md")
	}
	model := s.Env["AGENT_MODEL"]
	tier := func(k string) string {
		v := s.Env[k]
		if v == "" {
			v = model
		}
		return k + "=" + v
	}
	gname, _ := shell.Git(s.CodeRepo, "config", "user.name")
	gmail, _ := shell.Git(s.CodeRepo, "config", "user.email")
	start := time.Now().UTC()
	reason := ""
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGTERM, syscall.SIGINT)

	// the spec's environment first: what crew sets after it wins
	args := append(append([]string{"exec"}, s.EnvArgs()...),
		"-e", "ANTHROPIC_AUTH_TOKEN="+ph,
		"-e", tier("ANTHROPIC_DEFAULT_OPUS_MODEL"), "-e", tier("ANTHROPIC_DEFAULT_SONNET_MODEL"), "-e", tier("ANTHROPIC_DEFAULT_HAIKU_MODEL"),
		"-e", "GIT_AUTHOR_NAME="+gname, "-e", "GIT_AUTHOR_EMAIL="+gmail, "-e", "GIT_COMMITTER_NAME="+gname, "-e", "GIT_COMMITTER_EMAIL="+gmail,
		"-e", "AGENT_MAX_TURNS="+s.MaxTurns, "-e", "AGENT_SYSTEM_PROMPT="+prompt,
		"-w", s.CodeRepo, sb, "bash", filepath.Join(o.Root, "scripts", "agent-supervisor.sh"), dir, o.Task, n, filepath.Dir(o.Task))
	args = append(args, o.Reads...)
	log, err := openLog(dir)
	if err != nil {
		return err
	}
	client := exec.Command("sbx", args...)
	client.Stdout, client.Stderr = log, log
	if err := client.Start(); err != nil {
		log.Close()
		return err
	}
	done := make(chan error, 1)
	go func() { done <- client.Wait() }()

	// the exec returns when the supervisor exits; TERM here or MAX_WALL ends it early
	maxWall, idle := Seconds(s.MaxWall), Seconds(s.MaxIdle)
	tick := time.NewTicker(10 * time.Second)
	var werr error
	exited := false
loop:
	for {
		select {
		case werr = <-done:
			exited = true
			break loop
		case <-sig:
			reason = "cancelled"
			break loop
		case <-tick.C:
			now := time.Now().UTC().Unix()
			if now-start.Unix() >= maxWall {
				reason = "timeout"
				break loop
			}
			// a live claude that writes no trace event is hung — the heartbeat cannot tell
			last, ok := mtime(filepath.Join(dir, "trace.jsonl"))
			if !ok {
				last = start.Unix()
			}
			if now-last >= idle {
				reason = "stalled"
				break loop
			}
		}
	}
	tick.Stop()
	if !exited {
		StopAgent(sb)
		select {
		case werr = <-done:
		case <-time.After(10 * time.Second):
			client.Process.Kill()
			werr = <-done
		}
	}
	signal.Ignore(syscall.SIGTERM, syscall.SIGINT) // the job finishes now whatever arrives
	log.Close()
	rc := 0
	if werr != nil {
		if code, ok := signalled(werr); ok {
			rc = code
		} else if ee, ok := werr.(*exec.ExitError); ok {
			rc = ee.ExitCode()
		} else {
			rc = 1
		}
	}
	touchFile(filepath.Join(dir, "trace.jsonl"))
	touchFile(filepath.Join(dir, "error.log"))

	// output.md: the result text plus the footer; empty without a result event
	raw := LastResult(filepath.Join(dir, "trace.jsonl"))
	out := ""
	if raw != "" {
		end := time.Now().UTC()
		sv, _ := sbx.Run("version")
		sv = strings.SplitN(sv, "\n", 2)[0]
		ts, _ := strconv.ParseInt(spawnTS, 10, 64)
		img := s.Template
		if snap := os.Getenv("AGENT_SNAPSHOT"); snap != "" {
			img += ", warm snapshot " + snap
		}
		prov := fmt.Sprintf("crew-agent %s; image %s; %s", plugin.Version(o.Root), img, sv)
		out = Footer(raw, start.Format("2006-01-02 15:04:05 UTC"), end.Format("2006-01-02 15:04:05 UTC"), start.Unix()-ts, end.Unix()-start.Unix(), prov)
	}
	os.WriteFile(filepath.Join(dir, "output.md"), []byte(out), 0o644)

	errlog, _ := os.ReadFile(filepath.Join(dir, "error.log"))
	class := Classify(rc, raw, reason, string(errlog))
	// a failed closing commit keeps the sandbox untouched
	if rc == 70 {
		job.AppendLog(dir, fmt.Sprintf("sandbox kept, closing commit failed: %s — commit inside, then fetch and remove it by hand", sb))
	} else if !Collect(e.p.Name, s.CodeRepo, dir) && class == "done" {
		class = "uncollected"
	}
	return job.Finish(dir, class, s.SignalFile)
}

func touchFile(p string) {
	f, err := os.OpenFile(p, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err == nil {
		f.Close()
	}
	now := time.Now()
	os.Chtimes(p, now, now)
}
