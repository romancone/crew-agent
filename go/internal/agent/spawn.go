// Package agent runs one agent job in a Docker Sandbox: spawn, the job's monitor (watch), collect, cancel and reconcile — CONTRACT.md.
package agent

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"crew-agent/internal/agentenv"
	"crew-agent/internal/doctor"
	"crew-agent/internal/job"
	"crew-agent/internal/osx"
	"crew-agent/internal/project"
	"crew-agent/internal/runspec"
	"crew-agent/internal/sbx"
	"crew-agent/internal/shell"
	"crew-agent/internal/warm"
)

// Reason names why a spawn, cancel or watch was refused; tests check it, never the message.
type Reason string

const (
	Usage          Reason = "usage"
	Project        Reason = "project"
	Runspec        Reason = "runspec"
	LockHeld       Reason = "lock-held"
	TaskMissing    Reason = "task-missing"
	NoType         Reason = "no-type"
	PromptMissing  Reason = "prompt-missing"
	BadN           Reason = "bad-n"
	ReadMissing    Reason = "read-missing"
	RepoNotGit     Reason = "repo-not-git"
	LinkedWorktree Reason = "linked-worktree"
	Detached       Reason = "detached"
	NoIdentity     Reason = "no-identity"
	BadLimits      Reason = "bad-limits"
	BadSize        Reason = "bad-size"
	EnvIncomplete  Reason = "env-incomplete"
	NoSecret       Reason = "no-secret"
	SecretMounted  Reason = "secret-mounted"
	JobRunning     Reason = "job-running"
	SandboxSetup   Reason = "sandbox-setup"
	JobDirMissing  Reason = "job-dir-missing"
	NoMonitor      Reason = "no-monitor"
	CancelTimeout  Reason = "cancel-timeout"
)

// Refused is a spawn or cancel that did not happen; the caller exits 2 with its message.
type Refused struct {
	Reason Reason
	Msg    string
}

func (e *Refused) Error() string { return e.Msg }

func refuse(r Reason, f string, a ...any) error { return &Refused{r, "ERROR: " + fmt.Sprintf(f, a...)} }

// SpawnOptions are crew spawn's arguments.
type SpawnOptions struct {
	Project string
	Task    string
	Reads   []string
	N       string
	Root    string    // the plugin root
	Self    string    // this binary, started again as crew watch
	Stderr  io.Writer // reconcile notices
}

// Job is a spawned job: its directory and its sandbox.
type Job struct{ Dir, Sandbox string }

var (
	typeRe  = regexp.MustCompile(`(?m)^Type: *(feature|refactor|bugfix|investigation) *$`)
	nRe     = regexp.MustCompile(`^[0-9]{3}$`)
	wallRe  = regexp.MustCompile(`^[0-9]+[smh]$`)
	turnsRe = regexp.MustCompile(`^[0-9]+$`)
)

// env is a loaded project.
type env struct {
	p    project.Project
	spec *runspec.Spec
}

func load(name string) (*env, error) {
	n, err := project.Resolve(name)
	if err != nil {
		return nil, refuse(Project, "%v", err)
	}
	p := project.New(n)
	s, err := p.Load()
	if err != nil {
		return nil, refuse(Runspec, "%v", err)
	}
	return &env{p, s}, nil
}

// lock takes the project lock: mkdir is atomic everywhere; a dead owner's lock is taken over.
func (e *env) lock() (func(), error) {
	l := filepath.Join(e.spec.JobDir, ".lock")
	if os.Mkdir(l, 0o755) != nil {
		owner, err := os.ReadFile(filepath.Join(l, "pid"))
		if err != nil { // a lock is created a moment before its pid is written
			time.Sleep(time.Second)
			owner, _ = os.ReadFile(filepath.Join(l, "pid"))
		}
		if osx.PIDAlive(string(owner)) {
			return nil, refuse(LockHeld, "another crew spawn, cancel or warm (pid %s) holds %s", strings.TrimSpace(string(owner)), l)
		}
		os.RemoveAll(l)
		if err := os.Mkdir(l, 0o755); err != nil {
			return nil, err
		}
	}
	os.WriteFile(filepath.Join(l, "pid"), []byte(strconv.Itoa(os.Getpid())+"\n"), 0o644)
	return func() { os.RemoveAll(l) }, nil
}

// reconcile closes every .running whose monitor is dead as an orphaned job.
func (e *env) reconcile(w io.Writer) {
	for _, f := range job.RunningFiles(e.spec.JobDir) {
		pid, _ := os.ReadFile(f)
		if osx.PIDAlive(string(pid)) {
			continue
		}
		d := filepath.Dir(f)
		if job.Finished(d) {
			os.Remove(f)
			continue
		}
		Collect(e.p.Name, e.spec.CodeRepo, d) // error.log names a kept sandbox; the orphan is closed either way
		job.Finish(d, "orphaned", e.spec.SignalFile)
		fmt.Fprintf(w, "reconciled orphaned job: %s\n", d)
	}
}

// prepare loads the project, takes the lock and reconciles; the returned func releases the lock.
func prepare(name string, w io.Writer) (*env, func(), error) {
	e, err := load(name)
	if err != nil {
		return nil, nil, err
	}
	os.MkdirAll(e.spec.JobDir, 0o755)
	os.MkdirAll(filepath.Dir(e.spec.SignalFile), 0o755)
	unlock, err := e.lock()
	if err != nil {
		return nil, nil, err
	}
	e.reconcile(w)
	return e, unlock, nil
}

// promptFile is the agent's system prompt: crew_systemPrompt, else the plugin's own.
func promptFile(s *runspec.Spec, root string) string {
	if s.SystemPrompt != "" {
		return realpath(s.SystemPrompt)
	}
	return filepath.Join(root, "agent", "system.md")
}

func realpath(p string) string {
	if r, err := filepath.EvalSymlinks(p); err == nil {
		p = r
	}
	a, _ := filepath.Abs(p)
	return a
}

// Spawn validates, creates the sandbox, starts the job's monitor and returns the job.
func Spawn(o SpawnOptions) (*Job, error) {
	if o.Stderr == nil {
		o.Stderr = os.Stderr
	}
	e, unlock, err := prepare(o.Project, o.Stderr)
	if err != nil {
		return nil, err
	}
	defer unlock()
	s := e.spec
	if o.Task == "" || o.N == "" {
		return nil, refuse(Usage, "Usage: crew spawn [--project <name>] --task <file> [--read <dir>]... <N>")
	}
	task, err := os.ReadFile(o.Task)
	if err != nil {
		return nil, refuse(TaskMissing, "task file not found: %s", o.Task)
	}
	prompt := promptFile(s, o.Root)
	if s.SystemPrompt != "" {
		if fi, err := os.Stat(prompt); err != nil || !fi.Mode().IsRegular() {
			return nil, refuse(PromptMissing, "crew_systemPrompt is not a file: %s", s.SystemPrompt)
		}
	} else if !typeRe.Match(task) {
		return nil, refuse(NoType, "task file has no valid 'Type:' line (feature|refactor|bugfix|investigation): %s", o.Task)
	}
	if !nRe.MatchString(o.N) {
		return nil, refuse(BadN, "attempt number must be three digits, got '%s'", o.N)
	}
	for _, d := range o.Reads {
		if fi, err := os.Stat(d); err != nil || !fi.IsDir() {
			return nil, refuse(ReadMissing, "--read directory not found: %s", d)
		}
	}
	repo := s.CodeRepo
	if err := checkRepo(repo); err != nil {
		return nil, err
	}
	gname, _ := shell.Git(repo, "config", "user.name")
	gmail, _ := shell.Git(repo, "config", "user.email")
	if gname == "" || gmail == "" {
		return nil, refuse(NoIdentity, "no git identity for %s — set user.name and user.email; the agent's commits carry them", repo)
	}
	if !wallRe.MatchString(s.MaxWall) || !wallRe.MatchString(s.MaxIdle) || !turnsRe.MatchString(s.MaxTurns) {
		return nil, refuse(BadLimits, "MAX_WALL and MAX_IDLE must be <n>s|m|h and MAX_TURNS an integer (got %s, %s, %s)", s.MaxWall, s.MaxIdle, s.MaxTurns)
	}
	if !s.SizeOK() {
		return nil, refuse(BadSize, "sandboxOptions.memory must be <n>m|g and cpus a positive integer (got %s, %s)", s.Memory, orUnset(s.CPUs))
	}
	url := s.Env["ANTHROPIC_BASE_URL"]
	if url == "" || strings.Contains(url, "<") || s.Env["AGENT_MODEL"] == "" {
		return nil, refuse(EnvIncomplete, "%s must set ANTHROPIC_BASE_URL and AGENT_MODEL", e.p.Spec)
	}
	secretArgs := doctor.SecretArgs(s.Secret)
	if secretArgs == nil {
		return nil, refuse(NoSecret, "%s must declare exactly one secret — secrets.<name>.command or .ref", e.p.Spec)
	}
	taskFile := realpath(o.Task)
	secret := "/nonexistent"
	if s.Secret.File != "" {
		secret = realpath(s.Secret.File)
	}
	ro := append([]string{filepath.Dir(o.Task)}, o.Reads...)
	if s.SystemPrompt != "" {
		ro = append(ro, filepath.Dir(prompt))
	}
	for _, d := range ro {
		if prefix := strings.TrimSuffix(realpath(d), "/") + "/"; strings.HasPrefix(secret, prefix) {
			return nil, refuse(SecretMounted, "%s contains SECRET_FILE — it would be mounted into the sandbox", d)
		}
	}
	if live := job.RunningFiles(s.JobDir); len(live) > 0 {
		return nil, refuse(JobRunning, "a job is running: %s — one job at a time", filepath.Dir(live[0]))
	}

	// the job id is the spawn time in UTC; the sandbox name derives from it
	now := time.Now().UTC()
	name := strings.TrimSuffix(filepath.Base(taskFile), ".md")
	dir := filepath.Join(s.JobDir, now.Format("20060102"), now.Format("150405")+"-"+name+"-run-"+o.N)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	running := filepath.Join(dir, ".running")
	// from here an interrupted spawn is an orphaned job, reconciled by the next one
	os.WriteFile(running, []byte(strconv.Itoa(os.Getpid())+"\n"), 0o644)
	sb := job.Sandbox(e.p.Name, dir)
	mounts := []string{repo, filepath.Dir(taskFile) + ":ro"}
	watchArgs := []string{"watch", "--project", e.p.Name, "--task", taskFile, "--prompt", prompt}
	for _, d := range o.Reads {
		d = realpath(d)
		watchArgs = append(watchArgs, "--read", d)
		if !contains(mounts, d+":ro") {
			mounts = append(mounts, d+":ro")
		}
	}
	if d := filepath.Dir(prompt) + ":ro"; s.SystemPrompt != "" && !contains(mounts, d) {
		mounts = append(mounts, d)
	}
	mounts = append(mounts, dir, o.Root+":ro")

	setup := ""
	fail := func(msg string) (*Job, error) {
		ls := strings.Split(strings.TrimRight(setup, "\n"), "\n")
		if len(ls) > 5 {
			ls = ls[len(ls)-5:]
		}
		m := "ERROR: " + msg + "\n" + strings.Join(ls, "\n")
		if sbx.Exists(sb) && !sbx.Ok("rm", "--force", sb) {
			m += "\nsandbox " + sb + " not removed — the next crew spawn reconciles it"
		} else {
			os.RemoveAll(dir)
		}
		return nil, &Refused{SandboxSetup, m}
	}
	host, port := agentenv.Host(url), agentenv.Port(url)
	create := func(args []string) (string, error) {
		return sbx.Combined(append(append(args, "--clone", "claude"), mounts...)...)
	}
	args, snap := createArgs(e.p.Name, s, sb)
	if setup, err = create(args); err != nil && snap != "" {
		// a snapshot that fails where the pin starts is broken: removed, so no later job pays for it
		first := lastLine(setup)
		sbx.Ok("rm", "--force", sb)
		DropSandboxRefs(repo, sb)
		if setup, err = create(s.CreateArgs(sb)); err != nil {
			return fail("sandbox create failed, from warm snapshot " + snap + " (" + first + ") and from the pin")
		}
		sbx.Ok("template", "rm", "--force", snap)
		fmt.Fprintf(o.Stderr, "warm snapshot %s did not start (%s) and is removed — this job runs from the pin; crew warm --project %s makes a new one\n", snap, first, e.p.Name)
		snap = ""
	}
	if err != nil {
		return fail("sandbox create failed")
	}
	if setup, err = sbx.Combined("policy", "allow", "network", "--sandbox", sb, host+":"+port); err != nil {
		return fail("network allow rule failed for " + host + ":" + port)
	}
	sec := append([]string{"secret", "set-custom", "--sandbox", sb, "--host", host, "--env", "ANTHROPIC_AUTH_TOKEN"}, secretArgs...)
	if setup, err = sbx.Combined(append(sec, "--refresh", "on-demand")...); err != nil {
		return fail("secret registration failed")
	}
	ph := sbx.Placeholder(setup)
	if ph == "" {
		return fail("no placeholder issued for the secret — the locator did not resolve")
	}

	log, err := openLog(dir)
	if err != nil {
		return fail(err.Error())
	}
	cmd := exec.Command(o.Self, append(watchArgs, dir)...)
	cmd.Env = append(os.Environ(), "AGENT_TOKEN_PLACEHOLDER="+ph, "AGENT_SPAWN_TS="+strconv.FormatInt(now.Unix(), 10), "AGENT_SNAPSHOT="+snap)
	cmd.Stdout, cmd.Stderr = log, log
	detach(cmd)
	if err := cmd.Start(); err != nil {
		log.Close()
		return fail("monitor did not start: " + err.Error())
	}
	log.Close()
	// a monitor that already finished removed it — never recreate
	if _, err := os.Stat(running); err == nil {
		os.WriteFile(running, []byte(strconv.Itoa(cmd.Process.Pid)+"\n"), 0o644)
	}
	cmd.Process.Release()
	return &Job{dir, sb}, nil
}

// checkRepo refuses a CODE_REPO that sbx --clone cannot take: not a git checkout, a linked worktree, a detached HEAD.
func checkRepo(repo string) error {
	if repo == "" || !shell.Ok("git", "-C", repo, "rev-parse", "--is-inside-work-tree") {
		return refuse(RepoNotGit, "CODE_REPO is not a git checkout: %s", orUnset(repo))
	}
	if fi, err := os.Stat(filepath.Join(repo, ".git")); err == nil && !fi.IsDir() {
		return refuse(LinkedWorktree, "CODE_REPO is a linked worktree — sbx --clone needs the main working tree")
	}
	if b, _ := shell.Git(repo, "branch", "--show-current"); b == "" {
		return refuse(Detached, "CODE_REPO is on a detached HEAD — check out the target branch")
	}
	return nil
}

// createArgs are sbx create's flags for the job's sandbox: from the project's warm snapshot when one was made from
// the pin, which it also returns, else from the pin.
func createArgs(project string, s *runspec.Spec, sb string) ([]string, string) {
	ref, _ := warm.Find(project, s.Template, s.CodeRepo)
	if ref == "" {
		return s.CreateArgs(sb), ""
	}
	w := *s
	w.Template = ref
	return append(w.CreateArgs(sb), "--pull", "never"), ref
}

// Cancel stops a running job through its monitor and waits ≤ 180 s for its marker.
func Cancel(projectName, dir string, w io.Writer) (string, error) {
	e, unlock, err := prepare(projectName, w)
	if err != nil {
		return "", err
	}
	defer unlock()
	_ = e
	if fi, err := os.Stat(dir); err != nil || !fi.IsDir() {
		return "", refuse(JobDirMissing, "job dir not found: %s", dir)
	}
	if job.Finished(dir) {
		return "already finished: " + dir, nil
	}
	monitor, _ := os.ReadFile(filepath.Join(dir, ".running"))
	pid := strings.TrimSpace(string(monitor))
	if !osx.PIDAlive(pid) {
		return "", refuse(NoMonitor, "no live monitor and no marker for %s", dir)
	}
	n, _ := strconv.Atoi(pid)
	terminate(n)
	for i := 0; i < 36; i++ {
		if job.Finished(dir) {
			return "cancelled: " + dir, nil
		}
		time.Sleep(5 * time.Second)
	}
	return "", refuse(CancelTimeout, "monitor %s has not finished 180 s after TERM — see %s/error.log", pid, dir)
}

func openLog(dir string) (*os.File, error) {
	return os.OpenFile(filepath.Join(dir, "error.log"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
}

func contains(a []string, s string) bool {
	for _, x := range a {
		if x == s {
			return true
		}
	}
	return false
}

func orUnset(s string) string {
	if s == "" {
		return "unset"
	}
	return s
}

// ErrUsage is returned for a malformed command line.
var ErrUsage = errors.New("usage")
