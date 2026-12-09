// Package project resolves the project and its files under ~/.crew/<project>/.
package project

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"crew-agent/internal/agentenv"
	"crew-agent/internal/runspec"
)

// Project is one ~/.crew/<name>/ directory.
type Project struct {
	Name     string
	Home     string // ~/.crew/<name>
	Spec     string // sbxenv.yaml, the agent's spec
	Runspec  string // crew-agent ≤ 0.3's form, agent.runspec with agent.env, read when Spec is absent
	AgentEnv string
}

// LegacyEnv is what crew watch set to 1 on top of agent.env before the spec carried it.
var LegacyEnv = []string{"CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC", "DISABLE_TELEMETRY", "DISABLE_ERROR_REPORTING"}

// ErrNoProject is returned when no project is named and ~/.crew/ does not hold exactly one.
var ErrNoProject = errors.New("project not given and ~/.crew/ does not hold exactly one project dir")

// Resolve is name, else $PROJECT, else the only directory under ~/.crew/.
func Resolve(name string) (string, error) {
	if name != "" {
		return name, nil
	}
	if p := os.Getenv("PROJECT"); p != "" {
		return p, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	entries, _ := os.ReadDir(filepath.Join(home, ".crew"))
	var dirs []string
	for _, e := range entries {
		if e.Name()[0] == '.' {
			continue
		}
		if fi, err := os.Stat(filepath.Join(home, ".crew", e.Name())); err == nil && fi.IsDir() {
			dirs = append(dirs, e.Name())
		}
	}
	if len(dirs) != 1 {
		return "", ErrNoProject
	}
	return dirs[0], nil
}

// New returns the project's paths.
func New(name string) Project {
	home, _ := os.UserHomeDir()
	h := filepath.Join(home, ".crew", name)
	return Project{Name: name, Home: h, Spec: filepath.Join(h, "sbxenv.yaml"), Runspec: filepath.Join(h, "agent.runspec"), AgentEnv: filepath.Join(h, "agent.env")}
}

// Legacy reports whether the project is in crew-agent ≤ 0.3's form: agent.runspec and no sbxenv.yaml.
// A spec that exists but cannot be read, a link to a missing file included, is not absent: loading reports it.
func (p Project) Legacy() bool {
	if _, err := os.Lstat(p.Spec); !errors.Is(err, fs.ErrNotExist) {
		return false
	}
	_, err := os.Stat(p.Runspec)
	return err == nil
}

// File is the spec crew reads; EnvFile holds the agent's environment.
func (p Project) File() string {
	if p.Legacy() {
		return p.Runspec
	}
	return p.Spec
}

func (p Project) EnvFile() string {
	if p.Legacy() {
		return p.AgentEnv
	}
	return p.Spec
}

// Load reads the project's spec with crew's defaults; in the old form the environment is agent.env's and what crew watch set.
func (p Project) Load() (*runspec.Spec, error) {
	f := p.File()
	if _, err := os.Stat(f); errors.Is(err, fs.ErrNotExist) {
		if _, err := os.Lstat(f); err == nil {
			return nil, fmt.Errorf("%s is a link to a missing file — fix or remove it", f)
		}
		return nil, fmt.Errorf("%s not found — run: crew setup --project %s", f, p.Name)
	} else if err != nil {
		return nil, err
	}
	s, err := runspec.Load(f, p.Home)
	if err != nil || f != p.Runspec {
		return s, err
	}
	b, _ := os.ReadFile(p.AgentEnv)
	_, env := agentenv.Parse(b)
	for k, v := range env {
		s.Env[k] = v
	}
	for _, k := range LegacyEnv {
		s.Env[k] = "1"
	}
	return s, runspec.NoToken(p.AgentEnv, s.Env)
}
