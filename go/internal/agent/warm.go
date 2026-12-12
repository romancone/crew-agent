package agent

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"crew-agent/internal/job"
	"crew-agent/internal/sbx"
	"crew-agent/internal/warm"
)

// WarmUpFailed is crew_warmUp exiting non-zero: no snapshot is saved.
const WarmUpFailed Reason = "warm-up-failed"

// WarmOptions are crew warm's arguments.
type WarmOptions struct {
	Project string
	Out     io.Writer
}

// Warm makes the project's warm snapshot and returns its reference: a sandbox from the pin, on a clone of CODE_REPO's
// branch, runs crew_warmUp without the agent and is stopped, saved under a new tag and removed; the project's other
// snapshots go. It holds the project lock throughout and never runs beside a job.
func Warm(o WarmOptions) (string, error) {
	if o.Out == nil {
		o.Out = os.Stdout
	}
	e, unlock, err := prepare(o.Project, o.Out)
	if err != nil {
		return "", err
	}
	defer unlock()
	s := e.spec
	if err := checkRepo(s.CodeRepo); err != nil {
		return "", err
	}
	if live := job.RunningFiles(s.JobDir); len(live) > 0 {
		return "", refuse(JobRunning, "a job is running: %s — crew warm after it ends", filepath.Dir(live[0]))
	}
	if !s.SizeOK() {
		return "", refuse(BadSize, "sandboxOptions.memory must be <n>m|g and cpus a positive integer (got %s, %s)", s.Memory, orUnset(s.CPUs))
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	t0 := time.Now()
	sb := warm.SandboxPrefix + strconv.Itoa(os.Getpid())
	defer func() {
		if !sbx.Ok("rm", "--force", sb) && sbx.Exists(sb) {
			fmt.Fprintf(o.Out, "warm: sandbox %s not removed — sbx rm --force %s\n", sb, sb)
		}
		DropSandboxRefs(s.CodeRepo, sb)
	}()
	repo := warm.Repo(e.p.Name)
	fmt.Fprintf(o.Out, "warm: sandbox %s from %s\n", sb, s.Template)
	if out, err := sbx.Combined(append(s.CreateArgs(sb), "--clone", "claude", s.CodeRepo)...); err != nil {
		return "", refuse(SandboxSetup, "sandbox create failed\n%s", tail(out))
	}
	image := sbx.TemplateID(s.Template)
	if image == "" {
		return "", refuse(SandboxSetup, "%s is not in sbx's image store after create — no snapshot saved", s.Template)
	}
	tag := warm.NewTag(s.Template, image, s.CodeRepo)
	fmt.Fprintf(o.Out, "warm: %s\n", s.WarmUp)
	up := exec.CommandContext(ctx, "sbx", append(append([]string{"exec"}, s.EnvArgs()...), "-w", s.CodeRepo, sb, "bash", "-lc", s.WarmUp)...)
	up.Stdout, up.Stderr = o.Out, o.Out
	if err := up.Run(); err != nil {
		return "", refuse(WarmUpFailed, "crew_warmUp failed (%v) — no snapshot saved; an earlier one stays in use", err)
	}
	if out, err := sbx.Combined("stop", sb); err != nil {
		return "", refuse(SandboxSetup, "sandbox stop failed\n%s", tail(out))
	}
	if out, err := sbx.Combined("template", "save", sb, repo+":"+tag); err != nil {
		return "", refuse(SandboxSetup, "template save failed\n%s", tail(out))
	}
	for _, t := range warm.Tags(e.p.Name) {
		if t != tag {
			sbx.Ok("template", "rm", "--force", repo+":"+t)
		}
	}
	fmt.Fprintf(o.Out, "warm: saved %s:%s in %ds\n", repo, tag, int(time.Since(t0).Seconds()))
	return repo + ":" + tag, nil
}

// tail is the last five lines of a command's output.
func tail(out string) string {
	ls := strings.Split(strings.TrimRight(out, "\n"), "\n")
	if len(ls) > 5 {
		ls = ls[len(ls)-5:]
	}
	return strings.Join(ls, "\n")
}

// lastLine is the last line of a command's output, without colour.
func lastLine(out string) string {
	ls := strings.Split(strings.TrimRight(out, "\n"), "\n")
	return strings.TrimSpace(sbx.StripANSI(ls[len(ls)-1]))
}
