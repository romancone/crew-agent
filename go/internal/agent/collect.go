package agent

import (
	"fmt"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"crew-agent/internal/job"
	"crew-agent/internal/sbx"
	"crew-agent/internal/shell"
)

// StopAgent sends TERM to the one supervisor in the VM and waits ≤ 60 s for it to leave (it commits leftovers on the way out).
// The [.] keeps the pattern from matching a wrapper shell's own argv.
func StopAgent(sandbox string) bool {
	if !sbx.Ok("exec", sandbox, "pkill", "-TERM", "-f", "agent-supervisor[.]sh") {
		return true
	}
	for i := 0; i < 12; i++ {
		if !sbx.Ok("exec", sandbox, "pgrep", "-f", "agent-supervisor[.]sh") {
			return true
		}
		time.Sleep(5 * time.Second)
	}
	return false
}

// sandboxPort is the host port of the sandbox's git daemon (sbx < 0.54); it changes on every start, so the sandbox is started first.
func sandboxPort(sandbox string) (string, bool) {
	if !sbx.Ok("exec", sandbox, "true") {
		return "", false
	}
	l, err := sbx.List()
	if err != nil {
		return "", false
	}
	for _, s := range l {
		if s.Name != sandbox {
			continue
		}
		for _, p := range s.Ports {
			if p.SandboxPort == 9418 {
				return strconv.Itoa(p.HostPort), true
			}
		}
	}
	return "", false
}

// DropSandboxRefs deletes refs/sandboxes/<sandbox>/*, which sbx writes at create --clone and leaves after rm.
func DropSandboxRefs(repo, sandbox string) {
	out, _ := shell.Git(repo, "for-each-ref", "--format=%(refname)", "refs/sandboxes/"+sandbox+"/")
	for _, ref := range strings.Fields(out) {
		shell.Ok("git", "-C", repo, "update-ref", "-d", ref)
	}
}

// Collect stops the agent, fetches every branch to refs/sandboxes/<sandbox>/, fast-forwards the job's branch and removes the sandbox.
// false when the commits are not on the branch; the sandbox is kept when they were not fetched.
func Collect(project, repo, jobDir string) bool {
	sb := job.Sandbox(project, jobDir)
	if !sbx.Exists(sb) {
		return true
	}
	if !StopAgent(sb) {
		job.AppendLog(jobDir, fmt.Sprintf("sandbox kept, agent still running 60 s after TERM: %s — stop, fetch and remove it by hand", sb))
		return false
	}
	spec := "+refs/heads/*:refs/sandboxes/" + sb + "/*"
	fetched := sbx.Ok("exec", sb, "true") && shell.Ok("git", "-C", repo, "remote", "get-url", "sandbox-"+sb) &&
		shell.Ok("git", "-C", repo, "fetch", "--quiet", "sandbox-"+sb, spec)
	if !fetched {
		if port, ok := sandboxPort(sb); ok {
			fetched = gitToLog(jobDir, "-C", repo, "fetch", "--quiet", "git://127.0.0.1:"+port+"/"+filepath.Base(repo), spec)
		}
	}
	if !fetched {
		job.AppendLog(jobDir, fmt.Sprintf("sandbox kept, fetch failed: %s — fetch and remove it by hand", sb))
		return false
	}
	ok := false
	branch, _ := sbx.Run("exec", sb, "git", "-C", repo, "branch", "--show-current")
	branch = strings.TrimSpace(branch)
	ref := "refs/sandboxes/" + sb + "/" + branch
	if branch != "" && shell.Ok("git", "-C", repo, "rev-parse", "--verify", "--quiet", ref) {
		if cur, _ := shell.Git(repo, "branch", "--show-current"); cur == branch {
			ok = gitToLog(jobDir, "-C", repo, "merge", "--ff-only", "--quiet", ref)
		} else {
			ok = shell.Ok("git", "-C", repo, "merge-base", "--is-ancestor", "refs/heads/"+branch, ref) &&
				shell.Ok("git", "-C", repo, "update-ref", "refs/heads/"+branch, ref)
		}
	}
	if !ok {
		job.AppendLog(jobDir, fmt.Sprintf("commits fetched to refs/sandboxes/%s/, local branch not fast-forwarded", sb))
	}
	if !sbx.Ok("rm", "--force", sb) {
		job.AppendLog(jobDir, "sandbox not removed: "+sb)
	}
	// kept when unmerged — they are the commits' only copy on the host
	if ok {
		DropSandboxRefs(repo, sb)
	}
	return ok
}

// gitToLog runs git with its stderr appended to the job's error.log.
func gitToLog(jobDir string, args ...string) bool {
	f, err := openLog(jobDir)
	if err != nil {
		return false
	}
	defer f.Close()
	cmd := exec.Command("git", args...)
	cmd.Stderr = f
	return cmd.Run() == nil
}
