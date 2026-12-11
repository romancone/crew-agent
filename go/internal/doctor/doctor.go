// Package doctor checks a project, the host, the plugin and the sandbox runtime; one OK / WARN / MISSING line per check.
// It never touches a secret's content.
package doctor

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"

	"crew-agent/internal/job"
	"crew-agent/internal/osx"
	"crew-agent/internal/plugin"
	"crew-agent/internal/project"
	"crew-agent/internal/runspec"
	"crew-agent/internal/sbx"
	"crew-agent/internal/shell"
	"crew-agent/internal/warm"
)

const (
	sbxMin    = "0.39"
	sbxTested = "0.56.0"
)

// Bins are the plugin's bin/ entries the doctor checks: the shim. This host's binary is the one running — built, or fetched by the shim.
var Bins = []string{"crew"}

// Options selects the project and whether to run the sandbox probe.
type Options struct {
	Project string
	Probe   bool
	Out     io.Writer
	Root    string // the plugin root
}

// Status is a check's outcome.
type Status int

const (
	OK Status = iota
	Warn
	Missing
)

func (s Status) String() string { return [...]string{"OK", "WARN", "MISSING"}[s] }

// Finding is one check's outcome under its stable ID, e.g. secret.mode.
type Finding struct {
	ID     string
	Status Status
}

// Report is every finding of a run.
type Report struct{ Findings []Finding }

// Code is the exit status: 0 when nothing is MISSING, 1 otherwise.
func (rp Report) Code() int {
	for _, f := range rp.Findings {
		if f.Status == Missing {
			return 1
		}
	}
	return 0
}

// Status is the worst outcome reported under id; ok is false when no check reported it.
func (rp Report) Status(id string) (s Status, ok bool) {
	for _, f := range rp.Findings {
		if f.ID == id {
			ok = true
			if f.Status > s {
				s = f.Status
			}
		}
	}
	return s, ok
}

type run struct {
	Options
	missing int
	report  Report
	p       project.Project
	spec    *runspec.Spec
	url     string
	model   string
}

func (r *run) add(id string, st Status, label, f string, a []any) {
	r.report.Findings = append(r.report.Findings, Finding{id, st})
	fmt.Fprintf(r.Out, label+f+"\n", a...)
}
func (r *run) ok(id, f string, a ...any)   { r.add(id, OK, "  OK       ", f, a) }
func (r *run) warn(id, f string, a ...any) { r.add(id, Warn, "  WARN     ", f, a) }
func (r *run) miss(id, f string, a ...any) {
	r.add(id, Missing, "  MISSING  ", f, a)
	r.missing++
}

var (
	intRe  = regexp.MustCompile(`^[0-9]+$`)
	wallRe = regexp.MustCompile(`^[0-9]+[smh]$`)
	// sbx diagnose: "Binary version — update available: v0.56.0 (running v0.55.0)"
	updateRe = regexp.MustCompile(`update available: (v[0-9][0-9.]*) \(running (v[0-9][0-9.]*)\)`)
)

// Run prints the checks and returns their findings.
func Run(o Options) Report {
	if o.Out == nil {
		o.Out = os.Stdout
	}
	r := &run{Options: o, p: project.New(o.Project)}
	host, _ := os.Hostname()
	fmt.Fprintf(r.Out, "crew doctor — crew-agent %s — %s@%s — project %s\n", orQ(plugin.Version(r.Root)), osx.Username(), host, r.Project)
	stale := sbx.Have() && sbx.Stale()

	fmt.Fprintln(r.Out, "Config")
	r.config(stale)
	r.agentEnv()
	fmt.Fprintln(r.Out, "Secret locator")
	secretOK := r.secret()
	fmt.Fprintln(r.Out, "Host")
	r.host()
	fmt.Fprintln(r.Out, "Plugin")
	r.plugin()
	fmt.Fprintln(r.Out, "Sandbox runtime")
	r.runtime(stale)

	if r.Probe && r.missing == 0 && sbx.Have() {
		r.probe(secretOK)
	} else if r.Probe {
		r.warn("probe.skipped", "probe skipped — fix the MISSING items first")
	}

	fmt.Fprintln(r.Out)
	if r.missing == 0 {
		fmt.Fprintln(r.Out, "All checks passed.")
	} else {
		fmt.Fprintf(r.Out, "%d check(s) MISSING.\n", r.missing)
	}
	return r.report
}

func (r *run) config(stale bool) {
	f := r.p.Spec
	s, err := r.p.Load()
	if err != nil {
		r.miss("config.runspec", "%v", err)
		return
	}
	r.spec = s
	r.ok("config.runspec", "%s", f)
	for _, v := range s.Flat {
		if strings.Contains(v, "<") {
			r.warn("config.placeholders", "%s still carries <placeholders>", filepath.Base(f))
			break
		}
	}
	if s.SystemPrompt != "" {
		if fi, err := os.Stat(s.SystemPrompt); err == nil && fi.Mode().IsRegular() {
			r.ok("config.prompt", "crew_systemPrompt %s", s.SystemPrompt)
		} else {
			r.miss("config.prompt", "crew_systemPrompt %s is not a file", s.SystemPrompt)
		}
	}
	if !stale && sbx.Ok("env", "--help") {
		out, _ := sbx.Combined("env", "plan", "--no-input", f)
		if m := regexp.MustCompile(`(?m)^ *error:(.*)$`).FindStringSubmatch(out); m != nil {
			r.warn("config.sbxenv", "sbx env refuses %s: %s", filepath.Base(f), strings.TrimPrefix(m[1], " "))
		} else {
			r.ok("config.sbxenv", "sbx env accepts %s", filepath.Base(f))
		}
	}
	for _, k := range s.Kits {
		if stale || !sbx.Ok("kit", "validate", "--help") {
			break
		}
		if out, err := sbx.Combined("kit", "validate", k); err == nil {
			r.ok("config.kit", "kit %s valid", k)
		} else {
			r.miss("config.kit", "kit %s: %s", k, lastLine(sbx.StripANSI(out)))
		}
	}
	repo := s.CodeRepo
	if repo == "" {
		repo = "/nonexistent"
	}
	if shell.Ok("git", "-C", repo, "rev-parse", "--is-inside-work-tree") {
		if b, _ := shell.Git(repo, "branch", "--show-current"); b != "" {
			r.ok("config.branch", "CODE_REPO %s (branch %s)", s.CodeRepo, b)
		} else {
			r.miss("config.branch", "CODE_REPO is on a detached HEAD — sandbox commits need a local branch to fast-forward")
		}
		if fi, err := os.Stat(filepath.Join(s.CodeRepo, ".git")); err == nil && !fi.IsDir() {
			r.miss("config.worktree", "CODE_REPO is a linked worktree — sbx --clone needs the main working tree")
		}
		name, _ := shell.Git(s.CodeRepo, "config", "user.name")
		email, _ := shell.Git(s.CodeRepo, "config", "user.email")
		if name != "" && email != "" {
			r.ok("config.identity", "git identity %s <%s>", name, email)
		} else {
			r.miss("config.identity", "no git identity for CODE_REPO — set user.name and user.email; the agent's commits carry them")
		}
	} else {
		r.miss("config.repo", "CODE_REPO not a git checkout: %s", orUnset(s.CodeRepo))
	}
	if os.MkdirAll(s.JobDir, 0o755) == nil && osx.Writable(s.JobDir) {
		r.ok("config.jobdir", "JOB_DIR %s writable", s.JobDir)
	} else {
		r.miss("config.jobdir", "JOB_DIR %s not writable", s.JobDir)
	}
	live := map[string]bool{}
	for _, f := range job.RunningFiles(s.JobDir) {
		pid, _ := os.ReadFile(f)
		d := filepath.Dir(f)
		if osx.PIDAlive(string(pid)) {
			r.ok("config.job", "job running: %s (monitor pid %s)", d, strings.TrimSpace(string(pid)))
		} else {
			r.warn("config.job", "orphaned job: %s — the next crew spawn reconciles it", d)
		}
		live[job.Sandbox(r.Project, d)] = true
	}
	if l, err := sbx.List(); err == nil {
		for _, sb := range l {
			if strings.HasPrefix(sb.Name, job.SandboxPrefix(r.Project)) && !live[sb.Name] {
				r.warn("config.leftover", "sandbox left behind by a finished job: %s — its error.log says why; fetch and remove it by hand", sb.Name)
			}
			if pid, ok := strings.CutPrefix(sb.Name, warm.SandboxPrefix); ok && !osx.PIDAlive(pid) {
				r.warn("config.leftover", "sandbox left behind by crew warm: %s — sbx rm --force %s", sb.Name, sb.Name)
			}
		}
	}
	if osx.Writable(filepath.Dir(s.SignalFile)) {
		r.ok("config.signal", "SIGNAL_FILE %s", s.SignalFile)
	} else {
		r.miss("config.signal", "SIGNAL_FILE directory not writable: %s", filepath.Dir(s.SignalFile))
	}
	if intRe.MatchString(s.MaxTurns) {
		r.ok("config.maxturns", "MAX_TURNS %s", s.MaxTurns)
	} else {
		r.miss("config.maxturns", "MAX_TURNS must be an integer: %s", s.MaxTurns)
	}
	if wallRe.MatchString(s.MaxWall) {
		r.ok("config.maxwall", "MAX_WALL %s", s.MaxWall)
	} else {
		r.miss("config.maxwall", "MAX_WALL must be <n>s|m|h: %s", s.MaxWall)
	}
	cpus := s.CPUs
	if cpus == "" {
		cpus = "every host CPU"
	}
	if s.SizeOK() {
		r.ok("config.size", "VM memory %s, cpus %s", s.Memory, cpus)
	} else {
		r.miss("config.size", "sandboxOptions.memory must be <n>m|g and cpus a positive integer: %s, %s", s.Memory, orUnset(s.CPUs))
	}
}

func (r *run) agentEnv() {
	if r.spec != nil {
		r.envValues(r.spec.Env, "env.")
	}
}

// envValues checks the endpoint and the model; where prefixes the key in a finding.
func (r *run) envValues(env map[string]string, where string) {
	r.url, r.model = env["ANTHROPIC_BASE_URL"], env["AGENT_MODEL"]
	if r.url != "" && !strings.Contains(r.url, "<") {
		r.ok("env.url", "ANTHROPIC_BASE_URL set")
	} else {
		r.miss("env.url", "%sANTHROPIC_BASE_URL unset or a placeholder", where)
	}
	if r.model != "" && !strings.Contains(r.model, "<") {
		r.ok("env.model", "AGENT_MODEL=%s", r.model)
	} else {
		r.miss("env.model", "%sAGENT_MODEL unset or a placeholder", where)
	}
}

// secret reports whether the secret locator is usable for the probe's model call.
func (r *run) secret() bool {
	if r.spec == nil || r.spec.Secret.Kind == runspec.SecretNone {
		r.miss("secret.locator", "exactly one secret in the runspec: secrets.<name>.command (cat '<file>' or the macOS security command) or secrets.<name>.ref (op://…)")
		return false
	}
	sec := r.spec.Secret
	switch sec.Kind {
	case runspec.SecretFile:
		fi, err := os.Stat(sec.File)
		if err != nil || fi.Size() == 0 {
			r.miss("secret.file", "SECRET_FILE %s missing or empty — crew secret --project %s writes it", sec.File, r.Project)
			return false
		}
		r.ok("secret.file", "SECRET_FILE present and non-empty")
		perm, mode, _ := osx.ModeString(sec.File)
		group := perm[len(perm)-2 : len(perm)-1]
		switch {
		case perm[len(perm)-1] != '0' || strings.ContainsAny(group, "2367"):
			r.miss("secret.mode", "SECRET_FILE mode %s — other users can read or change the token: chmod 600 %s", mode, sec.File)
		case perm == "640" || perm == "600" || perm == "400":
			r.ok("secret.mode", "SECRET_FILE mode %s", mode)
		default:
			r.warn("secret.mode", "SECRET_FILE mode %s — expected 0640 root:%s or 0600 %s", mode, osx.Groupname(), osx.Username())
		}
	case runspec.SecretOnePass:
		if !shell.Have("op") || !shell.Ok("op", "whoami") {
			r.miss("secret.op", "op CLI missing or not signed in")
			return false
		}
		r.ok("secret.op", "op CLI signed in")
		if !strings.HasPrefix(sec.Ref, "op://") || strings.Contains(sec.Ref, "<") {
			r.miss("secret.opref", "OP_REF is not an op:// reference or still a placeholder")
			return false
		}
		r.ok("secret.opref", "OP_REF %s", sec.Ref)
	case runspec.SecretKeychain:
		if !osx.IsDarwin() {
			r.miss("secret.keychain", "KEYCHAIN_* needs macOS")
			return false
		}
		if !shell.Ok("security", "find-generic-password", "-s", sec.Service, "-a", sec.Account) {
			r.miss("secret.keychain", "keychain item %s/%s not found", sec.Service, sec.Account)
			return false
		}
		r.ok("secret.keychain", "keychain item %s/%s exists", sec.Service, sec.Account)
	}
	return true
}

func (r *run) host() {
	user := osx.Username()
	r.ok("host.user", "running as %s — sbx state is per user; this is the user that must spawn", user)
	if _, err := os.Stat("/dev/kvm"); err == nil {
		if osx.ReadWritable("/dev/kvm") {
			r.ok("host.kvm", "/dev/kvm accessible")
		} else {
			r.miss("host.kvm", "/dev/kvm not accessible — sudo usermod -aG kvm %s, log in again, then: sbx daemon restart", user)
		}
	} else if osx.IsDarwin() {
		r.ok("host.kvm", "macOS virtualization (no /dev/kvm needed)")
	} else if runtime.GOOS != "windows" {
		r.miss("host.kvm", "/dev/kvm absent — host has no virtualization; sandboxes cannot run here")
	}
	for _, t := range []string{"git"} {
		if shell.Have(t) {
			r.ok("host.tools", "%s", t)
		} else {
			r.miss("host.tools", "%s not on PATH", t)
		}
	}
}

func (r *run) plugin() {
	r.ok("plugin.root", "root %s", r.Root)
	for _, b := range Bins {
		p := filepath.Join(r.Root, "bin", b)
		fi, err := os.Stat(p)
		switch {
		case err != nil:
			r.miss("plugin.bin", "bin/%s missing", b)
		case fi.Mode()&0o111 != 0:
			r.ok("plugin.bin", "bin/%s executable", b)
		default:
			r.miss("plugin.bin", "bin/%s not executable — chmod +x, or the install dropped mode bits", b)
		}
	}
	for _, f := range []string{"agent/system.md", "scripts/agent-supervisor.sh"} {
		if _, err := os.Stat(filepath.Join(r.Root, f)); err == nil {
			r.ok("plugin.files", "%s", f)
		} else {
			r.miss("plugin.files", "%s missing", f)
		}
	}
	p, err := exec.LookPath("crew")
	b, _ := os.ReadFile(p)
	switch {
	case err != nil:
		r.warn("plugin.path", "crew is not on PATH — run: crew link")
	case filepath.Dir(p) == filepath.Join(r.Root, "bin"):
		r.ok("plugin.path", "crew on PATH from the plugin (Claude Code session)")
	case strings.Contains(string(b), "written by crew link"):
		r.ok("plugin.path", "crew on PATH: %s", p)
	default:
		r.warn("plugin.path", "crew on PATH is %s, not this plugin's — run: crew link", p)
	}
}

func (r *run) runtime(stale bool) {
	user := osx.Username()
	switch {
	case stale:
		r.miss("sbx.stale", "sbx was upgraded and its daemon still runs the old version — run: sbx daemon restart (stops every running sandbox of %s); the other sbx checks are skipped until then", user)
		return
	case !sbx.Have():
		r.miss("sbx.installed", "sbx not installed — Linux: curl -fsSL https://get.docker.com | sudo REPO_ONLY=1 sh && sudo apt-get install -y docker-sbx ; macOS: brew install docker/tap/sbx")
		return
	}
	v := sbx.Version()
	if v != "" && sbx.VersionLE(sbxMin, v) {
		r.ok("sbx.version", "sbx v%s", v)
	} else {
		r.miss("sbx.version", "sbx version %s < %s", orUnknown(v), sbxMin)
	}
	if v != "" && !sbx.VersionLE(v, sbxTested) {
		r.warn("sbx.tested", "sbx v%s is newer than the tested v%s — run crew eval before the first spawn", v, sbxTested)
	}
	diag, _ := sbx.Run("diagnose")
	diag = sbx.StripANSI(diag)
	check := func(id, needle, okMsg, missMsg string) {
		if strings.Contains(diag, needle) {
			r.ok(id, "%s", okMsg)
		} else {
			r.miss(id, "%s", missMsg)
		}
	}
	check("sbx.daemon", "Daemon — healthy", "sandboxd healthy", "sandboxd not healthy — sbx daemon restart")
	check("sbx.virt", "Virtualization — supported", "virtualization usable", "virtualization not usable for this user — see /dev/kvm above")
	check("sbx.auth", "Authentication — authenticated", "Docker login present", "not logged in to Docker as "+user+" — run: sbx login (device code, once)")
	if m := updateRe.FindStringSubmatch(diag); m != nil {
		r.warn("sbx.update", "sbx %s available, running %s — upgrade, sbx daemon restart, then crew eval before the first spawn", m[1], m[2])
	}
	if sbx.Ok("policy", "ls") {
		r.ok("sbx.policy", "global network policy initialised")
	} else {
		r.miss("sbx.policy", "global network policy not initialised — run: sbx policy init balanced")
	}
	tpl := r.template()
	if sbx.TemplatePresent(tpl) {
		r.ok("sbx.template", "template %s present", tpl)
	} else {
		r.warn("sbx.template", "template %s not pulled yet — pulled on first create (~1 GB)", tpl)
	}
	r.warm()
}

// warm reports the project's warm snapshot, if it has one: what crew spawn starts from and whether crew warm should refresh it.
func (r *run) warm() {
	if r.spec == nil {
		return
	}
	ref, current := warm.Find(r.p.Name, r.spec.Template, r.spec.CodeRepo)
	switch {
	case current:
		r.ok("sbx.warm", "warm snapshot %s — crew spawn starts from it", ref)
	case ref != "":
		r.warn("sbx.warm", "warm snapshot %s predates a go.sum change — crew spawn still starts from it; crew warm --project %s refreshes it", ref, r.p.Name)
	case len(warm.Tags(r.p.Name)) > 0:
		r.warn("sbx.warm", "warm snapshot made from another template or another image under its name, unused — crew warm --project %s", r.p.Name)
	}
}

func (r *run) template() string {
	if r.spec == nil {
		return runspec.DefaultTemplate
	}
	return r.spec.Template
}

func orQ(s string) string {
	if s == "" {
		return "?"
	}
	return s
}

func orUnset(s string) string {
	if s == "" {
		return "unset"
	}
	return s
}

func orUnknown(s string) string {
	if s == "" {
		return "unknown"
	}
	return s
}

func shellQuote(s string) string { return shell.Quote(s) }
