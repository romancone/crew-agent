package doctor

import (
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"crew-agent/internal/runspec"
	"crew-agent/internal/testutil"
	"crew-agent/internal/warm"
)

// Each case runs on the stand-in sbx in a throwaway HOME and checks the status of the checks it is about.
// Host checks (kvm, PATH) depend on the machine and are not asserted.
func TestDoctor(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the stand-in sbx is a shell script")
	}
	root, _ := filepath.Abs("../../..")
	tpl, _ := os.ReadFile(filepath.Join(root, "templates", "sbxenv.yaml"))
	valid := func(t *testing.T, home string) {
		d := mk(t, filepath.Join(home, ".crew", "p"))
		repo := testutil.GitRepo(t, filepath.Join(home, "code"))
		sec := filepath.Join(d, "secret")
		write(t, sec, "tok\n", 0o600)
		write(t, filepath.Join(d, "sbxenv.yaml"), testutil.Spec(t, home, repo, sec), 0o600)
	}
	then := func(f func(t *testing.T, home string)) func(t *testing.T, home string) {
		return func(t *testing.T, home string) { valid(t, home); f(t, home) }
	}
	cases := map[string]struct {
		setup func(t *testing.T, home string)
		env   []string
		want  map[string]Status
		none  []string // checks not reported
	}{
		"valid": {setup: valid, want: map[string]Status{
			"config.runspec": OK, "config.sbxenv": OK, "config.branch": OK, "config.identity": OK, "config.jobdir": OK, "config.signal": OK,
			"config.maxturns": OK, "config.maxwall": OK, "config.size": OK, "env.url": OK, "env.model": OK,
			"secret.file": OK, "secret.mode": OK, "plugin.bin": OK, "plugin.files": OK,
			"sbx.version": OK, "sbx.daemon": OK, "sbx.virt": OK, "sbx.auth": OK, "sbx.policy": OK, "sbx.template": Warn,
		}},
		"no spec": {setup: func(t *testing.T, home string) { mk(t, filepath.Join(home, ".crew", "p")) },
			want: map[string]Status{"config.runspec": Missing, "secret.locator": Missing}},
		"placeholders": {setup: func(t *testing.T, home string) {
			write(t, filepath.Join(mk(t, filepath.Join(home, ".crew", "p")), "sbxenv.yaml"), string(tpl), 0o600)
		}, want: map[string]Status{"config.placeholders": Warn, "config.repo": Missing, "env.url": Missing, "env.model": Missing}},
		"token in env": {setup: then(func(t *testing.T, home string) {
			f := filepath.Join(home, ".crew", "p", "sbxenv.yaml")
			b, _ := os.ReadFile(f)
			write(t, f, strings.Replace(string(b), "env:\n", "env:\n  ANTHROPIC_AUTH_TOKEN: \"x\"\n", 1), 0o600)
		}), want: map[string]Status{"config.runspec": Missing}},
		"own prompt": {setup: then(func(t *testing.T, home string) {
			write(t, filepath.Join(home, "prompt.md"), "You are an agent.\n", 0o644)
			ownPrompt(t, home, filepath.Join(home, "prompt.md"))
		}), want: map[string]Status{"config.prompt": OK}},
		"own prompt absent": {setup: then(func(t *testing.T, home string) {
			ownPrompt(t, home, filepath.Join(home, "none.md"))
		}), want: map[string]Status{"config.prompt": Missing}},
		"secret world-readable": {setup: then(func(t *testing.T, home string) {
			os.Chmod(filepath.Join(home, ".crew", "p", "secret"), 0o644)
		}), want: map[string]Status{"secret.mode": Missing}},
		"secret group-writable": {setup: then(func(t *testing.T, home string) {
			os.Chmod(filepath.Join(home, ".crew", "p", "secret"), 0o620)
		}), want: map[string]Status{"secret.mode": Missing}},
		"secret empty": {setup: then(func(t *testing.T, home string) {
			write(t, filepath.Join(home, ".crew", "p", "secret"), "", 0o600)
		}), want: map[string]Status{"secret.file": Missing}},
		"repo not git": {setup: func(t *testing.T, home string) {
			d := mk(t, filepath.Join(home, ".crew", "p"))
			write(t, filepath.Join(d, "sbxenv.yaml"), testutil.Spec(t, home, filepath.Join(home, "nope"), filepath.Join(d, "secret")), 0o600)
		}, want: map[string]Status{"config.repo": Missing, "secret.file": Missing}},
		"detached HEAD": {setup: then(func(t *testing.T, home string) {
			exec.Command("git", "-C", filepath.Join(home, "code"), "checkout", "-q", "--detach").Run()
		}), want: map[string]Status{"config.branch": Missing}},
		"no git identity": {setup: then(func(t *testing.T, home string) {
			exec.Command("git", "-C", filepath.Join(home, "code"), "config", "--unset", "user.email").Run()
		}), env: []string{"GIT_CONFIG_GLOBAL=/dev/null"}, want: map[string]Status{"config.identity": Missing}},
		"orphaned job": {setup: then(func(t *testing.T, home string) {
			d := mk(t, filepath.Join(home, ".crew", "p", "jobs", "20261201", "000000-x-run-001"))
			write(t, filepath.Join(d, ".running"), "999999\n", 0o644)
		}), want: map[string]Status{"config.job": Warn}},
		"sbx stale":   {setup: valid, env: []string{"FAKE_STALE=1"}, want: map[string]Status{"sbx.stale": Missing}},
		"sbx newer":   {setup: valid, env: []string{"FAKE_VERSION=0.60.0"}, want: map[string]Status{"sbx.version": OK, "sbx.tested": Warn}},
		"sbx update":  {setup: valid, env: []string{"FAKE_UPDATE=0.57.0"}, want: map[string]Status{"sbx.update": Warn, "sbx.daemon": OK}},
		"sbx too old": {setup: valid, env: []string{"FAKE_VERSION=0.30.0"}, want: map[string]Status{"sbx.version": Missing}},
		"crew linked": {setup: then(func(t *testing.T, home string) {
			write(t, filepath.Join(mk(t, filepath.Join(home, "fakebin")), "crew"), "#!/bin/sh\n# written by crew link\n", 0o755)
		}), want: map[string]Status{"plugin.path": OK}},
		"foreign crew": {setup: then(func(t *testing.T, home string) {
			write(t, filepath.Join(mk(t, filepath.Join(home, "fakebin")), "crew"), "#!/bin/sh\necho mine\n", 0o755)
		}), want: map[string]Status{"plugin.path": Warn}},
		"kit valid": {setup: then(func(t *testing.T, home string) { addKits(t, home) }), want: map[string]Status{"config.kit": OK}},
		"kit invalid": {setup: then(func(t *testing.T, home string) { addKits(t, home) }), env: []string{"FAKE_BADKIT=1"},
			want: map[string]Status{"config.kit": Missing}},
		"kit without sbx kit": {setup: then(func(t *testing.T, home string) { addKits(t, home) }), env: []string{"FAKE_BADKIT=1", "FAKE_NOKIT=1"},
			want: map[string]Status{"config.runspec": OK}, none: []string{"config.kit"}},
		"template pulled": {setup: valid, env: []string{`FAKE_TEMPLATES=[{"id":"x","repository":"docker.io/docker/sandbox-templates","tag":"claude-code"}]`},
			want: map[string]Status{"sbx.template": OK}},
		"warm current": {setup: valid, env: []string{"FAKE_TEMPLATES=" + snap(warm.Prefix(runspec.DefaultTemplate, "sha256:img1")+"0-1")},
			want: map[string]Status{"sbx.warm": OK}},
		"warm stale": {setup: valid, env: []string{"FAKE_TEMPLATES=" + snap(warm.Prefix(runspec.DefaultTemplate, "sha256:img1")+"aaaaaaaaaaaa-1")},
			want: map[string]Status{"sbx.warm": Warn}},
		"warm other pin": {setup: valid, env: []string{"FAKE_TEMPLATES=" + snap(warm.Prefix("old", "sha256:img1")+"0-1")},
			want: map[string]Status{"sbx.warm": Warn}},
		"warm sandbox left": {setup: valid, env: []string{`FAKE_SANDBOXES=[{"name":"crew-warm-99999999"}]`},
			want: map[string]Status{"config.leftover": Warn}},
		"warm other image": {setup: valid, env: []string{"FAKE_TEMPLATES=" + snap(warm.Prefix(runspec.DefaultTemplate, "sha256:img0")+"0-1")},
			want: map[string]Status{"sbx.warm": Warn}},
		"template by digest": {setup: then(func(t *testing.T, home string) {
			f := filepath.Join(home, ".crew", "p", "sbxenv.yaml")
			b, _ := os.ReadFile(f)
			write(t, f, strings.Replace(string(b), "  # template: docker.io/docker/sandbox-templates:claude-code", "  template: ghcr.io/x/sbx:v1@sha256:a031ae0b5e84a1e0", 1), 0o600)
		}), env: []string{`FAKE_TEMPLATES=[{"id":"sha256:a031ae0b5e84a1e0","repository":"ghcr.io/x/sbx","tag":""}]`},
			want: map[string]Status{"sbx.template": OK}},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			home, _ := filepath.EvalSymlinks(t.TempDir())
			t.Setenv("HOME", home)
			t.Setenv("CREW_HOME", "")
			for _, e := range c.env {
				k, v, _ := strings.Cut(e, "=")
				t.Setenv(k, v)
			}
			c.setup(t, home)
			testutil.FakeSbx(t, home)
			rp := Run(Options{Project: "p", Root: root, Out: io.Discard})
			for id, want := range c.want {
				if got, ok := rp.Status(id); !ok || got != want {
					t.Errorf("%s: got %v (reported %v), want %v", id, got, ok, want)
				}
			}
			for _, id := range c.none {
				if got, ok := rp.Status(id); ok {
					t.Errorf("%s reported %v", id, got)
				}
			}
			if _, ok := rp.Status("sbx.stale"); ok && c.want["sbx.stale"] != Missing {
				t.Error("sbx reported stale")
			}
		})
	}
}

// The exit code is 1 exactly when a check is MISSING.
func TestCode(t *testing.T) {
	if (Report{[]Finding{{"a", OK}, {"b", Warn}}}).Code() != 0 || (Report{[]Finding{{"a", OK}, {"b", Missing}}}).Code() != 1 {
		t.Fatal("Code")
	}
}

func mk(t *testing.T, d string) string {
	t.Helper()
	if err := os.MkdirAll(d, 0o700); err != nil {
		t.Fatal(err)
	}
	return d
}

func write(t *testing.T, f, s string, mode os.FileMode) {
	t.Helper()
	if err := os.WriteFile(f, []byte(s), mode); err != nil {
		t.Fatal(err)
	}
	os.Chmod(f, mode)
}

// ownPrompt sets crew_systemPrompt in project p's spec.
func ownPrompt(t *testing.T, home, path string) {
	f := filepath.Join(home, ".crew", "p", "sbxenv.yaml")
	b, _ := os.ReadFile(f)
	write(t, f, string(b)+"  crew_systemPrompt:\n    default: "+path+"\n", 0o600)
}

// addKits makes the project's network directory its kit.
func addKits(t *testing.T, home string) {
	f := filepath.Join(home, ".crew", "p", "sbxenv.yaml")
	b, _ := os.ReadFile(f)
	write(t, f, string(b)+"kits:\n  - ./network\n", 0o600)
}

// snap is a template list holding the default pin, image sha256:img1, and one warm snapshot of project p.
func snap(tag string) string {
	return `[{"id":"sha256:img1","repository":"docker.io/docker/sandbox-templates","tag":"claude-code"},` +
		`{"id":"sha256:1","repository":"docker.io/library/` + warm.Repo("p") + `","tag":"` + tag + `"}]`
}
