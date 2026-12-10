// Package project resolves the project and its files under ~/.crew/<project>/, or $CREW_HOME/<project>/.
package project

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"crew-agent/internal/runspec"
)

// Project is one ~/.crew/<name>/ directory.
type Project struct {
	Name string
	Home string // ~/.crew/<name>
	Spec string // sbxenv.yaml, the agent's spec
}

// ErrNoProject is returned when no project is named and the root does not hold exactly one.
var ErrNoProject = errors.New("project not given and ~/.crew/ (or $CREW_HOME) does not hold exactly one project dir")

// Resolve is name, else $PROJECT, else the only directory under the root.
func Resolve(name string) (string, error) {
	if name != "" {
		return name, nil
	}
	if p := os.Getenv("PROJECT"); p != "" {
		return p, nil
	}
	entries, _ := os.ReadDir(Root())
	var dirs []string
	for _, e := range entries {
		if e.Name()[0] == '.' {
			continue
		}
		if fi, err := os.Stat(filepath.Join(Root(), e.Name())); err == nil && fi.IsDir() {
			dirs = append(dirs, e.Name())
		}
	}
	if len(dirs) != 1 {
		return "", ErrNoProject
	}
	return dirs[0], nil
}

// Root holds one directory per project: $CREW_HOME, else ~/.crew.
func Root() string {
	if r := os.Getenv("CREW_HOME"); r != "" {
		a, _ := filepath.Abs(r)
		return a
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".crew")
}

// New returns the project's paths.
func New(name string) Project {
	h := filepath.Join(Root(), name)
	return Project{Name: name, Home: h, Spec: filepath.Join(h, "sbxenv.yaml")}
}

// Load reads the project's spec with crew's defaults.
func (p Project) Load() (*runspec.Spec, error) {
	if _, err := os.Stat(p.Spec); errors.Is(err, fs.ErrNotExist) {
		if _, err := os.Lstat(p.Spec); err == nil {
			return nil, fmt.Errorf("%s is a link to a missing file — fix or remove it", p.Spec)
		}
		return nil, fmt.Errorf("%s not found — run: crew setup --project %s", p.Spec, p.Name)
	} else if err != nil {
		return nil, err
	}
	return runspec.Load(p.Spec, p.Home)
}
