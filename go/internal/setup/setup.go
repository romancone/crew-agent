// Package setup writes ~/.crew/<project>/sbxenv.yaml from the plugin's template, and the token into the secret file; crew secret replaces the token alone.
// On a project in crew-agent ≤ 0.3's form it writes sbxenv.yaml from agent.runspec and agent.env, which stay as the rollback.
// A flag answers its question; a missing one is asked (stdin, Enter takes the default) — with --token-stdin stdin is the token's, so every flag is required.
package setup

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"golang.org/x/term"

	"crew-agent/internal/agentenv"
	"crew-agent/internal/doctor"
	"crew-agent/internal/osx"
	"crew-agent/internal/project"
	"crew-agent/internal/runspec"
	"crew-agent/internal/shell"
)

// Options are the setup flags.
type Options struct {
	Project, Repo, URL, Model, SecretFile, Template string
	TokenStdin                                      bool
	Root                                            string // the plugin root
	In                                              io.Reader
	Out, Err                                        io.Writer
}

// Reason names why setup refused; tests check it, never the message.
type Reason string

const (
	FlagMissing    Reason = "flag-missing"
	BadName        Reason = "bad-name"
	Exists         Reason = "exists"
	RepoNotGit     Reason = "repo-not-git"
	LinkedWorktree Reason = "linked-worktree"
	SecretRelative Reason = "secret-relative"
	QuoteInPath    Reason = "quote-in-path"
	SecretInRepo   Reason = "secret-in-repo"
	BadTemplate    Reason = "bad-template"
	RepoInit       Reason = "repo-init"
	NoToken        Reason = "no-token"
	NotSecretFile  Reason = "not-secret-file"
)

// ExitError carries the exit status of a refused setup.
type ExitError struct {
	Code   int
	Reason Reason
	Msg    string
}

func (e *ExitError) Error() string { return e.Msg }

func refuse(r Reason, f string, a ...any) error { return &ExitError{2, r, fmt.Sprintf(f, a...)} }

var (
	nameRe     = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)
	templateRe = regexp.MustCompile(`^[A-Za-z0-9._/:@-]+$`)
)

const tokenPrompt = "The agent's token, ANTHROPIC_AUTH_TOKEN (hidden"

func (o *Options) defaults() (*bufio.Reader, bool) {
	if o.In == nil {
		o.In = os.Stdin
	}
	if o.Out == nil {
		o.Out = os.Stdout
	}
	if o.Err == nil {
		o.Err = os.Stderr
	}
	tty := false
	if f, ok := o.In.(*os.File); ok {
		tty = term.IsTerminal(int(f.Fd()))
	}
	return bufio.NewReader(o.In), tty
}

// token reads the token from stdin with --token-stdin, else at a hidden prompt on a terminal; "" when neither gives one.
func token(o Options, in *bufio.Reader, tty bool, prompt string) string {
	if o.TokenStdin {
		l, _ := in.ReadString('\n')
		return strings.TrimSpace(l)
	}
	if !tty {
		return ""
	}
	fmt.Fprint(o.Err, prompt)
	b, _ := term.ReadPassword(int(o.In.(*os.File).Fd()))
	fmt.Fprintln(o.Out)
	return strings.TrimSpace(string(b))
}

// writeToken replaces path whole at mode 0600; the old file stays until the new one is complete.
func writeToken(path, tok string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return osx.WriteFile(path, []byte(tok+"\n"))
}

// Secret replaces the token in the project's secret file; an empty token leaves the file as it is.
func Secret(o Options) error {
	in, tty := o.defaults()
	name, err := project.Resolve(o.Project)
	if err != nil {
		return err
	}
	s, err := project.New(name).Load()
	if err != nil {
		return err
	}
	if s.Secret.Kind != runspec.SecretFile {
		return refuse(NotSecretFile, "ERROR: project %s does not read its token from a file — crew secret writes only a secret file", name)
	}
	tok := token(o, in, tty, tokenPrompt+"): ")
	if tok == "" {
		return refuse(NoToken, "ERROR: no token given — %s is unchanged; run crew secret in a terminal, or pipe the token with --token-stdin", s.Secret.File)
	}
	if err := writeToken(s.Secret.File, tok); err != nil {
		return err
	}
	fmt.Fprintf(o.Out, "  wrote    %s (0600)\n", s.Secret.File)
	return nil
}

// newRepo makes an empty repository with one empty commit, as crew eval does for its own: sbx --clone needs a commit.
func newRepo(dir string) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	out, err := shell.Combined("git", "-C", dir, "init", "-q", "-b", "main")
	if err == nil {
		out, err = shell.Combined("git", "-C", dir, "commit", "-q", "--allow-empty", "-m", "crew: base")
	}
	if err != nil {
		os.RemoveAll(dir)
		return refuse(RepoInit, "ERROR: cannot make a repository at %s — set git user.name and user.email for it, then run crew setup again\n%s", dir, strings.TrimSpace(out))
	}
	return nil
}

// Run writes the project's files, then runs the doctor.
func Run(o Options) error {
	in, tty := o.defaults()
	ask := func(label, def, flag string) (string, error) {
		a := flag
		if a == "" {
			if o.TokenStdin {
				return "", refuse(FlagMissing, "ERROR: --token-stdin needs every other answer as a flag — missing: %s", label)
			}
			if tty {
				if def != "" {
					fmt.Fprintf(o.Err, "%s [%s]: ", label, def)
				} else {
					fmt.Fprintf(o.Err, "%s: ", label)
				}
			}
			l, _ := in.ReadString('\n')
			a = strings.Trim(strings.TrimSuffix(l, "\n"), " \t") // read -r trims IFS whitespace
		}
		a = strings.TrimSuffix(a, `"`)
		a = strings.TrimPrefix(a, `"`)
		a = strings.TrimSuffix(a, `'`)
		a = strings.TrimPrefix(a, `'`)
		a = strings.TrimRight(a, " \t\r\n\v\f")
		if a == "" {
			return def, nil
		}
		return a, nil
	}

	name := o.Project
	var err error
	if name == "" {
		if name, err = ask("Project name", "", ""); err != nil {
			return err
		}
	}
	if !nameRe.MatchString(name) {
		return refuse(BadName, "ERROR: project name must be letters, digits, . _ -")
	}
	userHome, _ := os.UserHomeDir()
	p := project.New(name)
	home := p.Home
	if _, err := os.Lstat(p.Spec); err == nil {
		return refuse(Exists, "ERROR: %s exists — edit it, or remove the directory to start over", p.Spec)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if p.Legacy() {
		return convert(o, p)
	}
	top, _ := shell.Git(".", "rev-parse", "--show-toplevel")
	repo, err := ask("The agent's code repository (absolute path, main working tree; a new path becomes an empty repository)", top, o.Repo)
	if err != nil {
		return err
	}
	if repo == "" {
		return refuse(RepoNotGit, "ERROR: not a git checkout: empty")
	}
	create := false
	if _, err := os.Lstat(repo); errors.Is(err, fs.ErrNotExist) && filepath.IsAbs(repo) {
		create, repo = true, filepath.Clean(repo)
	} else {
		phys, perr := filepath.EvalSymlinks(repo)
		if perr == nil {
			phys, perr = filepath.Abs(phys)
		}
		if perr != nil {
			return refuse(RepoNotGit, "ERROR: not a git checkout: %s", repo)
		}
		if !shell.Ok("git", "-C", phys, "rev-parse", "--is-inside-work-tree") {
			return refuse(RepoNotGit, "ERROR: not a git checkout: %s", phys)
		}
		repo = phys
		if fi, err := os.Stat(filepath.Join(repo, ".git")); err == nil && !fi.IsDir() {
			return refuse(LinkedWorktree, "ERROR: %s is a linked worktree — sbx --clone needs the main working tree", repo)
		}
	}
	url, err := ask("The agent's endpoint, ANTHROPIC_BASE_URL", "https://api.anthropic.com", o.URL)
	if err != nil {
		return err
	}
	model, err := ask("The agent's model", "claude-sonnet-5", o.Model)
	if err != nil {
		return err
	}
	secret, err := ask("The agent's secret file (a path — the token comes next, hidden)", filepath.Join(home, "secret"), o.SecretFile)
	if err != nil {
		return err
	}
	if !filepath.IsAbs(secret) {
		return refuse(SecretRelative, "ERROR: the secret file must be an absolute path — the token goes in the next, hidden prompt; if you typed it here, rotate it")
	}
	if strings.ContainsAny(secret+repo, `'"#`) {
		return refuse(QuoteInPath, "ERROR: quotes and # cannot appear in the repository or secret file path")
	}
	if strings.HasPrefix(secret, repo+"/") {
		return refuse(SecretInRepo, "ERROR: the secret file cannot live under the code repository — it is mounted into the sandbox")
	}
	if o.Template != "" && !templateRe.MatchString(o.Template) {
		return refuse(BadTemplate, "ERROR: --template takes an image reference — letters, digits and . _ / : @ - only")
	}
	if create {
		if err := newRepo(repo); err != nil {
			return err
		}
		fmt.Fprintf(o.Out, "  created  %s (empty repository)\n", repo)
	}

	if fi, err := os.Stat(secret); err == nil && fi.Size() > 0 {
		if osx.Owned(secret) {
			if err := os.Chmod(secret, 0o600); err == nil {
				fmt.Fprintf(o.Out, "  keep     %s (mode 0600)\n", secret)
			}
		} else {
			fmt.Fprintf(o.Out, "  keep     %s (not yours — doctor checks its mode)\n", secret)
		}
	} else {
		if tok := token(o, in, tty, tokenPrompt+"; Enter to skip and run crew secret later): "); tok != "" {
			if err := writeToken(secret, tok); err != nil {
				return err
			}
			fmt.Fprintf(o.Out, "  wrote    %s (0600)\n", secret)
		}
	}

	if err := os.MkdirAll(home, 0o755); err != nil {
		return err
	}
	tpl, err := os.ReadFile(filepath.Join(o.Root, "templates", "sbxenv.yaml"))
	if err != nil {
		return err
	}
	spec := perLine(string(tpl), func(l string) string {
		l = strings.ReplaceAll(l, "<project>", name)
		l = strings.ReplaceAll(l, "<home>", userHome)
		l = strings.Replace(l, "<absolute path to the code repo>", repo, 1)
		l = strings.Replace(l, "<secret file>", secret, 1)
		l = strings.Replace(l, `"https://<endpoint-host>/<anthropic-compatible-base>"`, quote(url), 1)
		l = strings.Replace(l, `"<model-name>"`, quote(model), 1)
		if o.Template != "" && strings.HasPrefix(l, "  # template: ") {
			l = `  template: "` + o.Template + `"`
		}
		return l
	})
	if err := osx.WriteFile(p.Spec, []byte(spec)); err != nil {
		return err
	}
	fmt.Fprintf(o.Out, "  wrote    %s\n", p.Spec)
	fmt.Fprintln(o.Out)
	doctor.Run(doctor.Options{Project: name, Root: o.Root, Out: o.Out})
	fmt.Fprintf(o.Out, "Next: crew doctor --project %s --probe, then crew eval --project %s sandbox-report\n", name, name)
	if fi, err := os.Stat(secret); err != nil || fi.Size() == 0 {
		fmt.Fprintf(o.Out, "The agent's token is not there yet — run: crew secret --project %s\n", name)
	}
	return nil
}

// convert writes sbxenv.yaml from agent.runspec and agent.env; the template's env fills what agent.env does not set.
// Nothing is written unless both files are read.
func convert(o Options, p project.Project) error {
	rs, err := os.ReadFile(p.Runspec)
	if err != nil {
		return err
	}
	b, err := os.ReadFile(p.AgentEnv)
	if err != nil {
		return fmt.Errorf("%v — %s not written; fix it, then run crew setup again", err, p.Spec)
	}
	tpl, err := os.ReadFile(filepath.Join(o.Root, "templates", "sbxenv.yaml"))
	if err != nil {
		return err
	}
	flat, err := runspec.Flatten(tpl)
	if err != nil {
		return err
	}
	keys, env := agentenv.Parse(b)
	// crew watch set these on top of agent.env: converting keeps that
	for _, k := range project.LegacyEnv {
		if _, set := env[k]; set {
			env[k] = "1"
		}
	}
	var defs []string
	for k, v := range flat {
		if k, ok := strings.CutPrefix(k, "env."); ok && !strings.Contains(v, "<") {
			if _, set := env[k]; !set {
				defs, env[k] = append(defs, k), v
			}
		}
	}
	sort.Strings(defs)
	spec, err := runspec.WithEnv(rs, append(keys, defs...), env, "the agent's environment: literal strings, no ${VAR}; every value is visible inside the sandbox, so no secret here")
	if err != nil {
		return fmt.Errorf("%s: %v", p.Runspec, err)
	}
	if _, err := runspec.Parse(p.Spec, spec, p.Home); err != nil {
		return err
	}
	// written whole or not at all: a partial spec would hide the old files
	if err := osx.WriteFile(p.Spec, spec); err != nil {
		return err
	}
	fmt.Fprintf(o.Out, "  wrote    %s from agent.runspec and agent.env — remove it, with no job running or orphaned, to go back to them\n\n", p.Spec)
	doctor.Run(doctor.Options{Project: p.Name, Root: o.Root, Out: o.Out})
	return nil
}

// quote is s as a YAML double-quoted scalar.
func quote(s string) string {
	var b bytes.Buffer
	e := json.NewEncoder(&b)
	e.SetEscapeHTML(false)
	e.Encode(s)
	return strings.TrimSuffix(b.String(), "\n")
}

func perLine(s string, f func(string) string) string {
	ls := strings.Split(s, "\n")
	for i, l := range ls {
		ls[i] = f(l)
	}
	return strings.Join(ls, "\n")
}
