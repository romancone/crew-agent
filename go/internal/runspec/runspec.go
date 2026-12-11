// Package runspec reads the agent's spec, ~/.crew/<project>/sbxenv.yaml:
// Docker Sandboxes environment-file keys plus crew's own crew_* args.
package runspec

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

// DefaultTemplate is the sandbox image when the runspec pins none.
const DefaultTemplate = "docker.io/docker/sandbox-templates:claude-code"

// DefaultWarmUp is crew warm's command when crew_warmUp sets none: Go's module and build caches, the tests compiled
// and never run — -exec true, so no TestMain or init starts anything — then vet's and the linters' caches, whose
// findings do not fail it.
const DefaultWarmUp = `go mod download && go build ./... && go test -vet=off -exec true ./... && { go vet ./... >/dev/null 2>&1; golangci-lint run ./... >/dev/null 2>&1; staticcheck ./... >/dev/null 2>&1; true; }`

// SecretKind names the one source of the model token.
type SecretKind int

const (
	SecretNone     SecretKind = iota
	SecretFile                // command: cat '<file>'
	SecretKeychain            // command: /usr/bin/security find-generic-password -s S -a A -w
	SecretOnePass             // ref: op://…
)

// Secret is the runspec's one secret source.
type Secret struct {
	Kind    SecretKind
	File    string
	Service string
	Account string
	Ref     string
}

// Spec is a runspec with crew's defaults applied.
type Spec struct {
	CodeRepo   string
	Template   string
	Memory     string
	CPUs       string
	MaxTurns   string
	MaxWall    string
	MaxIdle    string
	JobDir     string
	SignalFile string
	// SystemPrompt is the agent's system prompt, a host file; empty is the plugin's own.
	SystemPrompt string
	Secret       Secret
	// Env is the agent's environment, env.<KEY>: literal strings.
	Env map[string]string
	// Kits are the kits: entries, sbx's own key; an explicit relative path is resolved against the spec's directory.
	Kits []string
	// WarmUp is the command crew warm runs in the repository, in bash.
	WarmUp string
	// Flat holds every scalar as <dotted.key> → value, for doctor's placeholder checks.
	Flat map[string]string
}

var (
	bashRunspec = regexp.MustCompile(`(?m)^(export )?[A-Z_]+=`)
	catQuoted   = regexp.MustCompile(`^cat '([^']+)'$`)
	catBare     = regexp.MustCompile(`^cat ([^ '"]+)$`)
	keychainCmd = regexp.MustCompile(`^(/usr/bin/)?security find-generic-password -s ([^ ]+) -a ([^ ]+) -w$`)
	memoryOK    = regexp.MustCompile(`^[0-9]+[mMgG]$`)
	cpusOK      = regexp.MustCompile(`^[1-9][0-9]*$`)
)

// Reason names why a runspec was refused; tests check it, never the message.
type Reason string

const (
	BashRunspec  Reason = "bash-runspec"
	BadYAML      Reason = "bad-yaml"
	LiteralToken Reason = "literal-token"
	BadCommand   Reason = "bad-command"
	TwoSecrets   Reason = "two-secrets"
	BadKit       Reason = "bad-kit"
)

// Error is a refused runspec.
type Error struct {
	Reason Reason
	Msg    string
}

func (e *Error) Error() string { return e.Msg }

func refuse(r Reason, f string, a ...any) error { return &Error{r, fmt.Sprintf(f, a...)} }

// Load reads the runspec at path; home is the project's ~/.crew/<project> for the defaults.
func Load(path, home string) (*Spec, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return Parse(path, data, home)
}

// Parse reads runspec bytes; name is used in errors.
func Parse(name string, data []byte, home string) (*Spec, error) {
	if bashRunspec.Match(data) {
		return nil, refuse(BashRunspec, "%s is a bash runspec from crew-agent ≤ 0.1.7 — move it aside and run crew setup (an existing secret file is kept)", name)
	}
	flat, err := Flatten(data)
	if err != nil {
		return nil, refuse(BadYAML, "%s: %v", name, err)
	}
	s := &Spec{Flat: flat, Env: envOf(data)}
	kits, ok := kitsOf(data)
	if !ok {
		return nil, refuse(BadKit, "%s: kits is a list, one reference per entry", name)
	}
	for _, k := range kits {
		if k == "" {
			return nil, refuse(BadKit, "%s: kits takes one reference per entry, a string — a kit with args is not supported", name)
		}
		s.Kits = append(s.Kits, KitRef(home, k))
	}
	sources := 0
	for k, v := range flat {
		switch {
		case k == "workspace.path":
			s.CodeRepo = v
		case k == "sandboxOptions.template":
			s.Template = v
		case k == "sandboxOptions.cpus":
			s.CPUs = v
		case k == "sandboxOptions.memory":
			s.Memory = v
		case k == "args.crew_maxTurns.default":
			s.MaxTurns = v
		case k == "args.crew_maxWall.default":
			s.MaxWall = v
		case k == "args.crew_maxIdle.default":
			s.MaxIdle = v
		case k == "args.crew_jobDir.default":
			s.JobDir = v
		case k == "args.crew_signalFile.default":
			s.SignalFile = v
		case k == "args.crew_systemPrompt.default":
			s.SystemPrompt = v
		case k == "args.crew_warmUp.default":
			s.WarmUp = v
		case isSecretKey(k, "value"):
			return nil, refuse(LiteralToken, "%s: %s — no literal token in the runspec; use command: cat '<secret file>'", name, k)
		case isSecretKey(k, "ref"):
			sources++
			s.Secret = Secret{Kind: SecretOnePass, Ref: v}
		case isSecretKey(k, "command"):
			sources++
			if m := catQuoted.FindStringSubmatch(v); m != nil {
				s.Secret = Secret{Kind: SecretFile, File: m[1]}
			} else if m := catBare.FindStringSubmatch(v); m != nil {
				s.Secret = Secret{Kind: SecretFile, File: m[1]}
			} else if m := keychainCmd.FindStringSubmatch(v); m != nil {
				s.Secret = Secret{Kind: SecretKeychain, Service: m[2], Account: m[3]}
			} else {
				return nil, refuse(BadCommand, "%s: %s — the command is one of: cat '<file>', /usr/bin/security find-generic-password -s <service> -a <account> -w", name, k)
			}
		}
	}
	if err := NoToken(name, s.Env); err != nil {
		return nil, err
	}
	if sources > 1 {
		return nil, refuse(TwoSecrets, "%s: %d secret sources — exactly one", name, sources)
	}
	for _, k := range s.Kits {
		if filepath.IsAbs(k) && (within(home, k) || s.Secret.File != "" && within(s.Secret.File, k)) {
			return nil, refuse(BadKit, "%s: kit %s holds the project's directory or the secret file — sbx takes a kit's directory whole; network.yaml goes in a directory of its own, ./network", name, k)
		}
	}
	def(&s.JobDir, filepath.Join(home, "jobs"))
	def(&s.SignalFile, filepath.Join(home, "signal"))
	def(&s.MaxTurns, "300")
	def(&s.MaxWall, "6h")
	def(&s.MaxIdle, "30m")
	def(&s.Template, DefaultTemplate)
	def(&s.Memory, "2g")
	def(&s.WarmUp, DefaultWarmUp)
	return s, nil
}

// CreateArgs are sbx create's flags for sandbox name: template, VM size and kits.
func (s *Spec) CreateArgs(name string) []string {
	a := append([]string{"create", "--name", name, "-t", s.Template}, s.SizeArgs()...)
	for _, k := range s.Kits {
		a = append(a, "--kit", k)
	}
	return a
}

// KitRef resolves an explicit relative kit path — ., .., ./…, ../… or a relative ….zip without a ':' — against dir,
// as sbx env does; anything else, an absolute path or a registry or git reference such as org/kit:release.zip, is kept.
func KitRef(dir, k string) string {
	if k == "." || k == ".." || strings.HasPrefix(k, "./") || strings.HasPrefix(k, "../") || (strings.HasSuffix(k, ".zip") && !filepath.IsAbs(k) && !strings.Contains(k, ":")) {
		return filepath.Join(dir, k)
	}
	return k
}

// within reports whether path is dir or under it, as written or with symlinks resolved.
func within(path, dir string) bool {
	in := func(p, d string) bool {
		p, d = filepath.Clean(p), filepath.Clean(d)
		return p == d || strings.HasPrefix(p, strings.TrimSuffix(d, "/")+"/")
	}
	if in(path, dir) {
		return true
	}
	rp, err1 := filepath.EvalSymlinks(path)
	rd, err2 := filepath.EvalSymlinks(dir)
	return err1 == nil && err2 == nil && in(rp, rd)
}

// kitsOf is the kits sequence, an entry that is not a scalar ""; false when kits is there and neither a list nor empty.
func kitsOf(data []byte) ([]string, bool) {
	var doc yaml.Node
	if yaml.Unmarshal(data, &doc) != nil || len(doc.Content) == 0 || doc.Content[0].Kind != yaml.MappingNode {
		return nil, true
	}
	ks := child(doc.Content[0], "kits")
	if ks == nil || ks.Kind == yaml.ScalarNode && ks.Tag == "!!null" {
		return nil, true
	}
	if ks.Kind != yaml.SequenceNode {
		return nil, false
	}
	var out []string
	for _, k := range ks.Content {
		if k.Kind == yaml.ScalarNode {
			out = append(out, k.Value)
		} else {
			out = append(out, "")
		}
	}
	return out, true
}

// SizeOK reports whether the VM size is one sbx create takes.
func (s *Spec) SizeOK() bool {
	return memoryOK.MatchString(s.Memory) && (s.CPUs == "" || cpusOK.MatchString(s.CPUs))
}

// SizeArgs are the sbx create flags for the VM size; no cpus is sbx's own default, every host CPU.
func (s *Spec) SizeArgs() []string {
	a := []string{"--memory", s.Memory}
	if s.CPUs != "" {
		a = append(a, "--cpus", s.CPUs)
	}
	return a
}

// EnvArgs are the sbx exec flags for the agent's environment, in key order.
func (s *Spec) EnvArgs() []string {
	keys := make([]string, 0, len(s.Env))
	for k := range s.Env {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var a []string
	for _, k := range keys {
		a = append(a, "-e", k+"="+s.Env[k])
	}
	return a
}

// Flatten returns every non-empty scalar of a YAML mapping as <dotted.key> → value.
// Sequences are skipped: kits, the one list crew reads, is read on its own.
func Flatten(data []byte) (map[string]string, error) {
	var doc yaml.Node
	dec := yaml.NewDecoder(bytes.NewReader(data))
	if err := dec.Decode(&doc); err != nil {
		if errors.Is(err, io.EOF) {
			return map[string]string{}, nil
		}
		return nil, err
	}
	out := map[string]string{}
	if len(doc.Content) == 0 {
		return out, nil
	}
	root := doc.Content[0]
	if root.Kind != yaml.MappingNode {
		return nil, errors.New("not a mapping at the top level")
	}
	walk(root, "", out)
	return out, nil
}

func walk(n *yaml.Node, prefix string, out map[string]string) {
	for i := 0; i+1 < len(n.Content); i += 2 {
		k, v := n.Content[i].Value, n.Content[i+1]
		if prefix != "" {
			k = prefix + "." + k
		}
		for v.Kind == yaml.AliasNode {
			v = v.Alias
		}
		switch v.Kind {
		case yaml.MappingNode:
			walk(v, k, out)
		case yaml.ScalarNode:
			if v.Tag != "!!null" && v.Value != "" {
				out[k] = v.Value
			}
		}
	}
}

func isSecretKey(k, leaf string) bool {
	p := strings.Split(k, ".")
	return len(p) == 3 && p[0] == "secrets" && p[2] == leaf
}

func def(p *string, v string) {
	if *p == "" {
		*p = v
	}
}

// NoToken refuses an environment that carries the model token: it would be visible inside the sandbox
// and in the host's process list.
func NoToken(name string, env map[string]string) error {
	for _, k := range []string{"ANTHROPIC_AUTH_TOKEN", "ANTHROPIC_API_KEY"} {
		if env[k] != "" {
			return refuse(LiteralToken, "%s: %s — no token in the agent's environment; the secret is secrets.<name>", name, k)
		}
	}
	return nil
}

// envOf is the env mapping's scalars, an empty string kept: EXTRA: "" overrides the image's value.
func envOf(data []byte) map[string]string {
	out := map[string]string{}
	var doc yaml.Node
	if yaml.Unmarshal(data, &doc) != nil || len(doc.Content) == 0 || doc.Content[0].Kind != yaml.MappingNode {
		return out
	}
	if e := child(doc.Content[0], "env"); e != nil && e.Kind == yaml.MappingNode {
		for i := 0; i+1 < len(e.Content); i += 2 {
			if v := e.Content[i+1]; v.Kind == yaml.ScalarNode && v.Tag != "!!null" {
				out[e.Content[i].Value] = v.Value
			}
		}
	}
	return out
}

// Retarget returns the spec with workspace.path set to repo, crew_jobDir, crew_signalFile and crew_systemPrompt removed,
// and relative kits resolved against dir, the spec's own directory, so jobs and the signal default to the directory
// the result is written to, the job runs the plugin's prompt, and the kits stay the project's.
func Retarget(data []byte, repo, dir string) ([]byte, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, err
	}
	if len(doc.Content) == 0 || doc.Content[0].Kind != yaml.MappingNode {
		return nil, errors.New("not a mapping at the top level")
	}
	root := doc.Content[0]
	ws := child(root, "workspace")
	if ws == nil {
		ws = &yaml.Node{Kind: yaml.MappingNode}
		root.Content = append(root.Content, &yaml.Node{Kind: yaml.ScalarNode, Value: "workspace"}, ws)
	}
	if p := child(ws, "path"); p != nil {
		p.Value, p.Style = repo, 0
	} else {
		ws.Content = append(ws.Content, &yaml.Node{Kind: yaml.ScalarNode, Value: "path"}, &yaml.Node{Kind: yaml.ScalarNode, Value: repo})
	}
	if ks := child(root, "kits"); ks != nil && ks.Kind == yaml.SequenceNode {
		for _, k := range ks.Content {
			if k.Kind == yaml.ScalarNode {
				k.Value, k.Style = KitRef(dir, k.Value), 0
			}
		}
	}
	if args := child(root, "args"); args != nil {
		for i := 0; i+1 < len(args.Content); {
			if k := args.Content[i].Value; k == "crew_jobDir" || k == "crew_signalFile" || k == "crew_systemPrompt" {
				args.Content = append(args.Content[:i], args.Content[i+2:]...)
				continue
			}
			i += 2
		}
	}
	return yaml.Marshal(&doc)
}

func child(m *yaml.Node, key string) *yaml.Node {
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			return m.Content[i+1]
		}
	}
	return nil
}
