package doctor

import (
	"encoding/base64"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"crew-agent/internal/agentenv"
	"crew-agent/internal/runspec"
	"crew-agent/internal/sbx"
)

var httpOK = regexp.MustCompile(`^[23][0-9][0-9]$`)

// probe runs a throwaway sandbox: the image, the endpoint, the secret proxy on the wire, one model call.
func (r *run) probe(secretOK bool) {
	name := "crew-doctor-" + strconv.Itoa(os.Getpid())
	fmt.Fprintf(r.Out, "Probe (throwaway sandbox %s)\n", name)
	scratch, err := ScratchDir("doctor")
	if err != nil {
		r.miss("probe.scratch", "scratch directory: %v", err)
		return
	}
	defer func() {
		sbx.Ok("rm", "--force", name)
		os.RemoveAll(scratch)
	}()
	os.WriteFile(filepath.Join(scratch, "dummy"), []byte(base64.StdEncoding.EncodeToString([]byte("crew-doctor:doctor-dummy"))), 0o600)
	os.WriteFile(filepath.Join(scratch, "sp.md"), []byte("You are the agent.\n"), 0o644)
	tpl := r.template()
	create := []string{"create", "--name", name, "-t", tpl}
	if r.spec != nil {
		for _, k := range r.spec.Kits {
			create = append(create, "--kit", k)
		}
	}
	out, err := sbx.Combined(append(create, "claude", scratch)...)
	if err != nil {
		r.miss("probe.create", "sandbox create failed: %s — if it repeats: sbx -D create --name %s -t %s claude . and sandboxd's daemon.log under the sbx state dir", lastLine(sbx.StripANSI(out)), name, tpl)
		return
	}
	r.ok("probe.create", "sandbox created")
	inside, _ := sbx.Run("exec", name, "bash", "-lc", "id -un; command -v claude git jq >/dev/null && echo tools-ok")
	if inside = strings.ReplaceAll(inside, "\n", " "); inside == "agent tools-ok " {
		r.ok("probe.image", "image is claude-code-derived: user agent, claude/git/jq present")
	} else {
		r.miss("probe.image", "image does not meet the contract (saw '%s') — TEMPLATE must derive from the claude-code template", inside)
	}
	host := agentenv.Host(r.url)
	if host != "" {
		sbx.Ok("policy", "allow", "network", "--sandbox", name, host+":"+agentenv.Port(r.url))
		code, _ := sbx.Run("exec", name, "bash", "-lc", "curl -sS -o /dev/null -m 20 -w '%{http_code}' '"+r.url+"'")
		code = strings.TrimRight(code, "\n")
		if len(code) > 3 {
			code = code[len(code)-3:]
		}
		if httpOK.MatchString(code) || code == "401" || code == "404" {
			r.ok("probe.endpoint", "endpoint reachable from the sandbox (HTTP %s)", code)
		} else {
			if code == "" {
				code = "none"
			}
			r.miss("probe.endpoint", "endpoint unreachable from the sandbox (HTTP %s) — sbx policy log %s", code, name)
		}
	}
	sbx.Ok("policy", "allow", "network", "--sandbox", name, "httpbin.org:443")
	setOut, _ := sbx.Run("secret", "set-custom", "--sandbox", name, "--host", "httpbin.org", "--env", "DOCTOR_TOKEN", "--command", "cat "+filepath.Join(scratch, "dummy"), "--refresh", "on-demand")
	// httpbin answers 200 only to the real credential, so the proof never relies on an echo, which sbx 0.55 masks.
	wire, _ := sbx.Run("exec", "-e", "DOCTOR_TOKEN="+sbx.Placeholder(setOut), name, "bash", "-lc", `curl -sS -o /dev/null -m 20 -w '%{http_code}' https://httpbin.org/basic-auth/crew-doctor/doctor-dummy -H "Authorization: Basic $DOCTOR_TOKEN"`)
	switch wire = strings.TrimSpace(wire); wire {
	case "200":
		r.ok("probe.proxy", "secret proxy injects on the wire, placeholder inside")
	case "401":
		r.miss("probe.proxy", "secret proxy did not inject — httpbin.org got the placeholder (HTTP 401)")
	default:
		r.miss("probe.proxy", "secret proxy check could not reach httpbin.org (HTTP %s) — sbx policy log %s", wire, name)
	}
	if host != "" && secretOK {
		args := append([]string{"secret", "set-custom", "--sandbox", name, "--host", host, "--env", "ANTHROPIC_AUTH_TOKEN"}, SecretArgs(r.spec.Secret)...)
		set2, _ := sbx.Run(append(args, "--refresh", "on-demand")...)
		fmt.Fprintln(r.Out, "  WAIT     model call through the proxy — up to 300 s; Claude Code retries a 429 on its own first")
		model := ""
		if r.model != "" {
			model = "--model " + r.model + " "
		}
		exec := append(append([]string{"exec"}, r.spec.EnvArgs()...), "-e", "ANTHROPIC_AUTH_TOKEN="+sbx.Placeholder(set2), name, "bash", "-lc",
			"timeout 300 claude --bare "+model+"--system-prompt-file "+filepath.Join(scratch, "sp.md")+" -p 'Reply with exactly: OK' --max-turns 1 </dev/null 2>/dev/null | tail -1")
		reply, _ := sbx.Run(exec...)
		reply = strings.TrimRight(reply, "\n")
		switch {
		case strings.Contains(reply, "OK"):
			r.ok("probe.model", "model call through the proxy answered")
		case reply == "":
			r.miss("probe.model", "model call gave no answer in 300 s — the endpoint was still refusing; a rate limit is the usual cause")
		default:
			r.miss("probe.model", "model call failed: %s", reply)
		}
	} else if host != "" {
		r.warn("probe.model", "model call skipped — no usable secret locator")
	}
	if sbx.Ok("rm", "--force", name) {
		r.ok("probe.remove", "sandbox removed")
	} else {
		r.miss("probe.remove", "sandbox %s not removed, its secret binding with it — sbx rm --force %s", name, name)
	}
}

// SecretArgs are the sbx secret set-custom flags for the runspec's one secret source.
func SecretArgs(s runspec.Secret) []string {
	switch s.Kind {
	case runspec.SecretFile:
		return []string{"--command", "cat " + shellQuote(s.File)}
	case runspec.SecretOnePass:
		return []string{"--ref", s.Ref}
	case runspec.SecretKeychain:
		return []string{"--command", "/usr/bin/security find-generic-password -s " + shellQuote(s.Service) + " -a " + shellQuote(s.Account) + " -w"}
	}
	return nil
}

// ScratchDir is a fresh 0700 directory under $TMPDIR (per-user on macOS), else /tmp.
func ScratchDir(what string) (string, error) {
	t := os.Getenv("TMPDIR")
	if t == "" {
		t = "/tmp"
	}
	return os.MkdirTemp(strings.TrimRight(t, "/"), "crew-"+what+".")
}

func lastLine(s string) string {
	ls := strings.Split(s, "\n")
	for i := len(ls) - 1; i >= 0; i-- {
		if strings.TrimSpace(ls[i]) != "" {
			return ls[i]
		}
	}
	return ""
}
