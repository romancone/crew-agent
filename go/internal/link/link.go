// Package link puts a crew command on the user's PATH that keeps working across plugin updates.
package link

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"crew-agent/internal/plugin"
	"crew-agent/internal/shell"
)

const marker = "# written by crew link"

// Script is the crew command for the plugin at root: in Claude Code's versioned cache
// (<cache>/<plugin>/<version>/) it runs the newest installed version, anywhere else this root.
func Script(root string) string {
	target := shell.Quote(filepath.Join(root, "bin", "crew"))
	if v := plugin.Version(root); v != "" && filepath.Base(root) == v {
		target = `"$(ls -d ` + shell.Quote(filepath.Dir(root)) + `/*/ | sort -V | tail -1)bin/crew"`
	}
	return "#!/bin/sh\n" + marker + " — runs the crew-agent plugin's crew\nexec " + target + ` "$@"` + "\n"
}

// Run writes <dir>/crew, ~/.local/bin when dir is empty; it never replaces a crew it did not write.
func Run(root, dir string, out io.Writer) error {
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return err
		}
		dir = filepath.Join(home, ".local", "bin")
	}
	dst := filepath.Join(dir, "crew")
	if b, err := os.ReadFile(dst); err == nil && !strings.Contains(string(b), marker) {
		return errors.New(dst + " exists and is not crew link's — remove it or pass another directory")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(dst, []byte(Script(root)), 0o755); err != nil {
		return err
	}
	os.Chmod(dst, 0o755)
	fmt.Fprintf(out, "linked %s\n", dst)
	if OnPath(dir) {
		return nil
	}
	fmt.Fprintf(out, "%s is not on PATH — add to your shell profile: export PATH=\"%s:$PATH\"\n", dir, dir)
	return nil
}

// OnPath reports whether dir is a PATH entry, however either is spelled.
func OnPath(dir string) bool {
	want := real(dir)
	for _, p := range filepath.SplitList(os.Getenv("PATH")) {
		if p != "" && real(p) == want {
			return true
		}
	}
	return false
}

func real(p string) string {
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}
	return filepath.Clean(p)
}
