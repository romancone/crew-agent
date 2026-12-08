// Package project resolves the project and its files under ~/.crew/<project>/.
package project

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"crew-agent/internal/runspec"
)

// Project is one ~/.crew/<name>/ directory.
type Project struct {
	Name     string
	Home     string // ~/.crew/<name>
	Runspec  string
	AgentEnv string
}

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
	return Project{Name: name, Home: h, Runspec: filepath.Join(h, "agent.runspec"), AgentEnv: filepath.Join(h, "agent.env")}
}

// Load reads the project's runspec with crew's defaults.
func (p Project) Load() (*runspec.Spec, error) {
	if _, err := os.Stat(p.Runspec); err != nil {
		return nil, fmt.Errorf("%s not found — run: crew setup --project %s", p.Runspec, p.Name)
	}
	return runspec.Load(p.Runspec, p.Home)
}
