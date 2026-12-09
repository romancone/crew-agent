// Package eval runs tests/evals/<name>/task.md as a real job, then the eval's check.sh in a fresh sandbox on a clone of the result.
// The job runs in ~/.crew/<project>/eval/: the project's spec, pointed at a throwaway repository there.
package eval

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"crew-agent/internal/agent"
	"crew-agent/internal/doctor"
	"crew-agent/internal/osx"
	"crew-agent/internal/project"
	"crew-agent/internal/runspec"
	"crew-agent/internal/sbx"
	"crew-agent/internal/shell"
)

// Options are crew eval's arguments.
type Options struct {
	Project string
	Names   []string
	Root    string
	Self    string
	Out     io.Writer
}

// Run runs the one named example; 0 on PASS, 1 on FAIL, 2 when nothing ran.
func Run(o Options) int {
	if o.Out == nil {
		o.Out = os.Stdout
	}
	have := Examples(o.Root)
	if len(o.Names) != 1 || !contains(have, o.Names[0]) {
		fmt.Fprintf(os.Stderr, "Usage: crew eval [--project <name>] <example> — one of: %s\n", strings.Join(have, " "))
		return 2
	}
	name, err := project.Resolve(o.Project)
	if err != nil {
		fmt.Fprintf(os.Stderr, "ERROR: %v\n", err)
		return 2
	}
	if o.Project, err = derive(name); err != nil {
		fmt.Fprintf(os.Stderr, "ERROR: %v\n", err)
		return 2
	}
	if one(o, o.Names[0]) {
		return 0
	}
	return 1
}

// Examples are the directories under tests/evals/ with a task.md.
func Examples(root string) []string {
	var have []string
	ds, _ := os.ReadDir(filepath.Join(root, "tests", "evals"))
	for _, d := range ds {
		if _, err := os.Stat(filepath.Join(root, "tests", "evals", d.Name(), "task.md")); err == nil {
			have = append(have, d.Name())
		}
	}
	return have
}

func contains(a []string, s string) bool {
	for _, x := range a {
		if x == s {
			return true
		}
	}
	return false
}

var footerRe = func(k string) *regexp.Regexp { return regexp.MustCompile(`(?m)^- ` + k + `: ([0-9]+)s`) }

func one(o Options, name string) (pass bool) {
	say := func(f string, a ...any) {
		fmt.Fprintf(o.Out, "%s %s\n", time.Now().UTC().Format("15:04:05"), fmt.Sprintf(f, a...))
	}
	fail := func(f string, a ...any) bool { say("FAIL %s — %s", name, fmt.Sprintf(f, a...)); return false }
	ev := filepath.Join(o.Root, "tests", "evals", name)
	p := project.New(o.Project)
	s, err := p.Load()
	if err != nil {
		fmt.Fprintf(os.Stderr, "ERROR: %v\n", err)
		return false
	}
	if !readable(filepath.Join(ev, "task.md")) || !readable(filepath.Join(ev, "check.sh")) {
		return fail("no task.md and check.sh in %s", ev)
	}
	repo := s.CodeRepo
	if _, err := os.Stat(repo); err != nil {
		os.MkdirAll(repo, 0o755)
		shell.Ok("git", "-C", repo, "init", "-q", "-b", "main")
		os.WriteFile(filepath.Join(repo, "README.md"), []byte("# smoke\n\nThrowaway repository for the crew-agent evals.\n"), 0o644)
		os.WriteFile(filepath.Join(repo, ".smoke"), nil, 0o644)
		shell.Ok("git", "-C", repo, "add", "README.md", ".smoke")
		shell.Ok("git", "-C", repo, "commit", "-q", "-m", "smoke: base")
	}
	if _, err := os.Stat(filepath.Join(repo, ".smoke")); err != nil {
		return fail("%s is not the evals' repository (no .smoke marker) — remove it; the next eval recreates it", repo)
	}
	base, _ := shell.Git(repo, "rev-list", "--max-parents=0", "HEAD")
	shell.Ok("git", "-C", repo, "checkout", "-q", "main")
	shell.Ok("git", "-C", repo, "reset", "-q", "--hard", base)
	shell.Ok("git", "-C", repo, "clean", "-qfd")

	if doctor.Run(doctor.Options{Project: o.Project, Root: o.Root, Out: io.Discard}).Code() != 0 {
		return fail("crew doctor --project %s reports MISSING items — run it and fix them first", o.Project)
	}
	os.MkdirAll(filepath.Join(p.Home, "tasks"), 0o755)
	os.MkdirAll(filepath.Join(p.Home, "evals"), 0o755)
	task := filepath.Join(p.Home, "tasks", name+".md")
	b, _ := os.ReadFile(filepath.Join(ev, "task.md"))
	os.WriteFile(task, b, 0o644)
	prev, _ := filepath.Glob(filepath.Join(s.JobDir, "*", "*-"+name+"-run-*"))
	n := fmt.Sprintf("%03d", len(prev)+1)
	say("eval %s: spawning attempt %s for project %s", name, n, o.Project)
	t0 := time.Now()
	j, err := agent.Spawn(agent.SpawnOptions{Project: o.Project, Task: task, N: n, Root: o.Root, Self: o.Self})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return fail("crew spawn refused")
	}
	say("job %s", j.Dir)
	say("sandbox %s", j.Sandbox)

	limit := agent.Seconds(s.MaxWall) + 300
	for !finished(j.Dir) {
		if int64(time.Since(t0).Seconds()) >= limit {
			return fail("no marker after %ds — crew cancel %s", limit, j.Dir)
		}
		time.Sleep(15 * time.Second)
		if fi, err := os.Stat(filepath.Join(j.Dir, ".running")); err == nil {
			say("running, heartbeat %ds ago", int(time.Since(fi.ModTime()).Seconds()))
		}
	}
	total := int(time.Since(t0).Seconds())

	fmt.Fprintln(o.Out)
	say("job directory %s:", j.Dir)
	ls, _ := shell.Combined("ls", "-la", j.Dir)
	fmt.Fprint(o.Out, ls)
	fmt.Fprintln(o.Out)
	out, _ := os.ReadFile(filepath.Join(j.Dir, "output.md"))
	footer := func(k string) string {
		if m := footerRe(k).FindSubmatch(out); m != nil {
			return string(m[1])
		}
		return ""
	}
	setup, run, agentT := footer("sandbox setup"), footer("sandbox run"), footer("exec")
	q := func(s string) string {
		if s == "" {
			return "?"
		}
		return s
	}
	say("execution time:")
	fmt.Fprintf(o.Out, "  - setup:   %ss   (create, policy, secret)\n  - run:     %ss   (exec start to exit)\n      agent: %ss   (its own clock)\n      VM start and closing commit: %ds\n  - collect: %ds   (fetch, fast-forward, sbx rm)\n  - total:   %ds\n",
		q(setup), q(run), q(agentT), atoi(run)-atoi(agentT), total-atoi(setup)-atoi(run), total)
	say("task stats:")
	for _, l := range strings.Split(string(out), "\n") {
		if regexp.MustCompile(`^- (turns|input|output|cost|provenance)`).MatchString(l) {
			fmt.Fprintln(o.Out, "  "+l)
		}
	}
	fmt.Fprintln(o.Out)
	if _, err := os.Stat(filepath.Join(j.Dir, ".done")); err != nil {
		errlog, _ := os.ReadFile(filepath.Join(j.Dir, "error.log"))
		cls := regexp.MustCompile(`(?m)^.*classification.*$`).FindAllString(string(errlog), -1)
		return fail(".failed — %s; see %s/error.log", strings.Join(cls, "\n"), j.Dir)
	}
	if !regexp.MustCompile(`(?m)^Status: *PASS`).Match(out) {
		st := regexp.MustCompile(`(?m)^Status:.*$`).FindAllString(string(out), -1)
		return fail("output.md has no Status: PASS — %s", strings.Join(st, "\n"))
	}
	if sbx.Exists(j.Sandbox) {
		return fail("sandbox %s still exists", j.Sandbox)
	}
	sig, _ := os.ReadFile(s.SignalFile)
	lines := strings.Split(strings.TrimRight(string(sig), "\n"), "\n")
	if lines[len(lines)-1] != j.Dir {
		return fail("the last signal line is not this job")
	}
	commits, _ := shell.Git(repo, "rev-list", "--count", base+"..HEAD")
	if atoi(commits) <= 0 {
		return fail("no commit on main in %s — see %s/error.log", repo, j.Dir)
	}
	say("%s commit(s) on main in %s; the agent's own account: %s/output.md", commits, repo, j.Dir)
	lg, _ := shell.Git(repo, "log", "--stat", "--format=  %h %s", base+"..HEAD")
	fmt.Fprintln(o.Out, lg)

	// the agent's claim is not the score: check.sh runs in a sandbox the agent never touched, on a clone of what reached the host
	csb := "crew-eval-" + strconv.Itoa(os.Getpid())
	logf := filepath.Join(p.Home, "evals", filepath.Base(j.Dir)+".log")
	defer func() {
		sbx.Ok("rm", "--force", csb)
		agent.DropSandboxRefs(repo, csb)
	}()
	say("check in a fresh sandbox %s", csb)
	create := append([]string{"create", "--name", csb, "-t", s.Template}, s.SizeArgs()...)
	cout, err := sbx.Combined(append(create, "--clone", "claude", repo)...)
	os.WriteFile(logf, []byte(cout), 0o644)
	if err != nil {
		return fail("check sandbox create failed — %s", logf)
	}
	check, _ := os.ReadFile(filepath.Join(ev, "check.sh"))
	cmd := exec.Command("sbx", "exec", "-w", repo, csb, "bash", "-c", strings.TrimRight(string(check), "\n"))
	res, cerr := cmd.CombinedOutput()
	os.WriteFile(logf, res, 0o644)
	for _, l := range strings.Split(strings.TrimRight(string(res), "\n"), "\n") {
		fmt.Fprintln(o.Out, "  "+l)
	}
	sbx.Ok("rm", "--force", csb)
	if cerr != nil {
		code := 1
		if ee, ok := cerr.(*exec.ExitError); ok {
			code = ee.ExitCode()
		}
		return fail("check.sh exited %d — %s", code, logf)
	}
	say("PASS %s", name)
	return true
}

// derive writes ~/.crew/<name>/eval/: the project's spec pointed at a throwaway repository there, in the project's form.
// The secret locator is the project's own; jobs and the signal stay inside eval/.
func derive(name string) (string, error) {
	src := project.New(name)
	f := src.File()
	legacy := f == src.Runspec // the form of the file read, not of a later look
	data, err := os.ReadFile(f)
	if err != nil {
		return "", fmt.Errorf("%s not found — run: crew setup --project %s", f, name)
	}
	ename := name + "/eval"
	ep := project.New(ename)
	rs, err := runspec.Retarget(data, filepath.Join(ep.Home, "code"))
	if err != nil {
		return "", fmt.Errorf("%s: %v", f, err)
	}
	if err := os.MkdirAll(ep.Home, 0o700); err != nil {
		return "", err
	}
	// every source is read before eval/ changes; each file is replaced whole, then the other form's go
	type file struct {
		path string
		data []byte
	}
	files := []file{{ep.Spec, rs}}
	if legacy {
		env, err := os.ReadFile(src.AgentEnv)
		if err != nil {
			return "", fmt.Errorf("%s not found — run: crew setup --project %s", src.AgentEnv, name)
		}
		files = []file{{ep.AgentEnv, env}, {ep.Runspec, rs}} // agent.runspec last: it selects the old form
	}
	for _, f := range files {
		if err := osx.WriteFile(f.path, f.data); err != nil {
			return "", err
		}
	}
	for _, old := range []string{ep.Spec, ep.Runspec, ep.AgentEnv} {
		if old == files[0].path || old == files[len(files)-1].path {
			continue
		}
		// a spec left behind would be read in place of the old form just written
		if err := os.Remove(old); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return "", err
		}
	}
	return ename, nil
}

func finished(dir string) bool {
	for _, m := range []string{".done", ".failed"} {
		if _, err := os.Stat(filepath.Join(dir, m)); err == nil {
			return true
		}
	}
	return false
}

func readable(p string) bool {
	f, err := os.Open(p)
	if err != nil {
		return false
	}
	f.Close()
	return true
}

func atoi(s string) int { n, _ := strconv.Atoi(strings.TrimSpace(s)); return n }
