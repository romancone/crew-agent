package setup

import (
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"crew-agent/internal/agentenv"
	"crew-agent/internal/runspec"
	"crew-agent/internal/testutil"
)

// world is a throwaway HOME with a git repo at code/ and a stand-in sbx.
func world(t *testing.T) (home, repo string) {
	t.Helper()
	home, _ = filepath.EvalSymlinks(t.TempDir())
	t.Setenv("HOME", home)
	testutil.FakeSbx(t, home)
	repo = filepath.Join(home, "code")
	testutil.GitRepo(t, repo)
	return home, repo
}

func opts(home, repo string) Options {
	return Options{Project: "p", Repo: repo, URL: "https://api.example.test/x", Model: "m1", TokenStdin: true,
		SecretFile: filepath.Join(home, ".crew", "p", "secret"), Root: root(), In: strings.NewReader("tok-123\n"), Out: io.Discard, Err: io.Discard}
}

func root() string { r, _ := filepath.Abs("../../.."); return r }

func mode(t *testing.T, p string) os.FileMode {
	t.Helper()
	fi, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	return fi.Mode().Perm()
}

// Setup writes a runspec that loads back to what was asked, an agent.env with the endpoint and model, and the token only in the 0600 secret file.
func TestWrites(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("modes")
	}
	home, repo := world(t)
	o := opts(home, repo)
	o.Template = "ghcr.io/x/y:t@sha256:abc"
	if err := Run(o); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(home, ".crew", "p")
	s, err := runspec.Load(filepath.Join(dir, "agent.runspec"), dir)
	if err != nil {
		t.Fatal(err)
	}
	if s.CodeRepo != repo || s.Template != o.Template || s.Secret.Kind != runspec.SecretFile || s.Secret.File != o.SecretFile {
		t.Errorf("runspec loads as %+v", s)
	}
	env := filepath.Join(dir, "agent.env")
	if agentenv.Value(env, "ANTHROPIC_BASE_URL") != o.URL || agentenv.Value(env, "AGENT_MODEL") != "m1" {
		t.Errorf("agent.env: url %q model %q", agentenv.Value(env, "ANTHROPIC_BASE_URL"), agentenv.Value(env, "AGENT_MODEL"))
	}
	if b, _ := os.ReadFile(o.SecretFile); string(b) != "tok-123\n" {
		t.Errorf("secret %q", b)
	}
	for _, f := range []string{"agent.runspec", "agent.env", "secret"} {
		if m := mode(t, filepath.Join(dir, f)); m != 0o600 {
			t.Errorf("%s mode %o", f, m)
		}
		if b, _ := os.ReadFile(filepath.Join(dir, f)); f != "secret" && strings.Contains(string(b), "tok-123") {
			t.Errorf("the token is in %s", f)
		}
	}
}

// Without --template the runspec keeps the default image.
func TestDefaultTemplate(t *testing.T) {
	home, repo := world(t)
	if err := Run(opts(home, repo)); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(home, ".crew", "p")
	if s, err := runspec.Load(filepath.Join(dir, "agent.runspec"), dir); err != nil || s.Template != runspec.DefaultTemplate {
		t.Fatalf("%v %+v", err, s)
	}
}

// Answers come from stdin when flags are absent; quotes and trailing blanks are dropped, Enter takes the default.
func TestAnswersOnStdin(t *testing.T) {
	home, repo := world(t)
	o := Options{Project: "p", Root: root(), Out: io.Discard, Err: io.Discard,
		In: strings.NewReader(repo + "\n\"https://api.example.test/y\"\n'm2'  \n\n")}
	if err := Run(o); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(home, ".crew", "p")
	env := filepath.Join(dir, "agent.env")
	if agentenv.Value(env, "ANTHROPIC_BASE_URL") != "https://api.example.test/y" || agentenv.Value(env, "AGENT_MODEL") != "m2" {
		t.Errorf("url %q model %q", agentenv.Value(env, "ANTHROPIC_BASE_URL"), agentenv.Value(env, "AGENT_MODEL"))
	}
	s, _ := runspec.Load(filepath.Join(dir, "agent.runspec"), dir)
	if s.Secret.File != filepath.Join(dir, "secret") {
		t.Errorf("default secret path: %q", s.Secret.File)
	}
	if _, err := os.Stat(s.Secret.File); err == nil {
		t.Error("a secret file was written with no token given")
	}
}

// An existing secret file is kept, never overwritten.
func TestKeepsSecret(t *testing.T) {
	home, repo := world(t)
	o := opts(home, repo)
	os.MkdirAll(filepath.Dir(o.SecretFile), 0o700)
	os.WriteFile(o.SecretFile, []byte("old\n"), 0o644)
	if err := Run(o); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(o.SecretFile); string(b) != "old\n" || mode(t, o.SecretFile) != 0o600 {
		t.Errorf("secret %q mode %o", b, mode(t, o.SecretFile))
	}
}

// Each refusal exits 2 for its reason and writes nothing under ~/.crew/<project>.
func TestRefusals(t *testing.T) {
	cases := map[string]struct {
		edit func(o *Options, home, repo string)
		want Reason
	}{
		"bad name":        {func(o *Options, _, _ string) { o.Project = "-x" }, BadName},
		"flag missing":    {func(o *Options, _, _ string) { o.Model = "" }, FlagMissing},
		"repo relative":   {func(o *Options, _, _ string) { o.Repo = "none" }, RepoNotGit},
		"not git":         {func(o *Options, home, _ string) { o.Repo = home }, RepoNotGit},
		"relative secret": {func(o *Options, _, _ string) { o.SecretFile = "rel/s" }, SecretRelative},
		"secret in repo":  {func(o *Options, _, repo string) { o.SecretFile = filepath.Join(repo, "s") }, SecretInRepo},
		"quote in path":   {func(o *Options, home, _ string) { o.SecretFile = filepath.Join(home, "a'b") }, QuoteInPath},
		"bad template":    {func(o *Options, _, _ string) { o.Template = "x y" }, BadTemplate},
		"project exists":  {func(o *Options, home, _ string) { exists(home) }, Exists},
		"linked worktree": {func(o *Options, home, repo string) {
			wt := filepath.Join(home, "wt")
			exec.Command("git", "-C", repo, "worktree", "add", "-q", wt).Run()
			o.Repo = wt
		}, LinkedWorktree},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			home, repo := world(t)
			o := opts(home, repo)
			c.edit(&o, home, repo)
			err := Run(o)
			var e *ExitError
			if !errors.As(err, &e) || e.Reason != c.want || e.Code != 2 {
				t.Fatalf("want %s, got %v", c.want, err)
			}
			if c.want != Exists {
				if _, err := os.Stat(filepath.Join(home, ".crew", "p", "agent.runspec")); err == nil {
					t.Error("a runspec was written")
				}
			}
		})
	}
}

func exists(home string) {
	d := filepath.Join(home, ".crew", "p")
	os.MkdirAll(d, 0o700)
	os.WriteFile(filepath.Join(d, "agent.runspec"), []byte("schemaVersion: \"1\"\n"), 0o600)
}

// gitIdentity gives the throwaway HOME a git config: an identity, or none with useConfigOnly so git cannot guess one.
func gitIdentity(t *testing.T, home string, with bool) {
	t.Helper()
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	cfg := "[user]\n\tuseConfigOnly = true\n"
	if with {
		cfg += "\tname = T\n\temail = t@example.test\n"
	}
	os.WriteFile(filepath.Join(home, ".gitconfig"), []byte(cfg), 0o644)
}

// A repository path that does not exist yet becomes an empty repository on main with one commit, as crew eval makes its own.
func TestCreatesRepo(t *testing.T) {
	home, _ := world(t)
	gitIdentity(t, home, true)
	o := opts(home, "")
	o.Repo = filepath.Join(home, "new", "code")
	if err := Run(o); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("git", "-C", o.Repo, "log", "--format=%s", "main").Output(); err != nil || string(out) != "crew: base\n" {
		t.Errorf("log %q %v", out, err)
	}
	dir := filepath.Join(home, ".crew", "p")
	if s, err := runspec.Load(filepath.Join(dir, "agent.runspec"), dir); err != nil || s.CodeRepo != o.Repo {
		t.Errorf("%v %+v", err, s)
	}
}

// Without a git identity the new repository cannot take its commit: setup refuses and leaves nothing behind.
func TestCreatesRepoNoIdentity(t *testing.T) {
	home, _ := world(t)
	gitIdentity(t, home, false)
	o := opts(home, "")
	o.Repo = filepath.Join(home, "new")
	var e *ExitError
	if err := Run(o); !errors.As(err, &e) || e.Reason != RepoInit {
		t.Fatalf("want %s, got %v", RepoInit, err)
	}
	if _, err := os.Stat(o.Repo); err == nil {
		t.Error("the half-made repository was left")
	}
	if _, err := os.Stat(filepath.Join(home, ".crew", "p", "agent.runspec")); err == nil {
		t.Error("a runspec was written")
	}
}

// crew secret replaces the token whole at 0600, whatever the old mode; an empty token changes nothing.
func TestSecret(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("modes")
	}
	home, repo := world(t)
	o := opts(home, repo)
	if err := Run(o); err != nil {
		t.Fatal(err)
	}
	os.Chmod(o.SecretFile, 0o664)
	sec := func(in string) error {
		return Secret(Options{Project: "p", TokenStdin: true, In: strings.NewReader(in), Out: io.Discard, Err: io.Discard})
	}
	var e *ExitError
	if err := sec("  \n"); !errors.As(err, &e) || e.Reason != NoToken {
		t.Fatalf("empty token: want %s, got %v", NoToken, err)
	}
	if b, _ := os.ReadFile(o.SecretFile); string(b) != "tok-123\n" {
		t.Errorf("an empty token changed the secret: %q", b)
	}
	if err := sec("tok-456 \n"); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(o.SecretFile); string(b) != "tok-456\n" || mode(t, o.SecretFile) != 0o600 {
		t.Errorf("secret %q mode %o", b, mode(t, o.SecretFile))
	}
	if left, _ := filepath.Glob(filepath.Join(filepath.Dir(o.SecretFile), ".secret-*")); len(left) > 0 {
		t.Errorf("temporary files left: %v", left)
	}
}
