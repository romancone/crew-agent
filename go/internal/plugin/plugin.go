// Package plugin locates the crew-agent plugin root: agent/, scripts/, templates/, tests/evals/.
package plugin

import (
	"errors"
	"os"
	"path/filepath"
	"regexp"
)

// Root is $CREW_PLUGIN_ROOT, else the nearest directory above the running binary holding .claude-plugin/plugin.json.
func Root() (string, error) {
	if r := os.Getenv("CREW_PLUGIN_ROOT"); r != "" {
		return filepath.Abs(r)
	}
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	if r, err := filepath.EvalSymlinks(exe); err == nil {
		exe = r
	}
	for d := filepath.Dir(exe); ; d = filepath.Dir(d) {
		if _, err := os.Stat(filepath.Join(d, ".claude-plugin", "plugin.json")); err == nil {
			return d, nil
		}
		if filepath.Dir(d) == d {
			return "", errors.New("no .claude-plugin/plugin.json above " + exe + " — set CREW_PLUGIN_ROOT")
		}
	}
}

var versionRe = regexp.MustCompile(`(?m)^ *"version": *"([^"]+)"`)

// Version is plugin.json's version, or "" when unreadable.
func Version(root string) string {
	b, err := os.ReadFile(filepath.Join(root, ".claude-plugin", "plugin.json"))
	if err != nil {
		return ""
	}
	if m := versionRe.FindSubmatch(b); m != nil {
		return string(m[1])
	}
	return ""
}
