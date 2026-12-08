// Package shell runs host commands with stdin closed and quotes words for sh.
package shell

import (
	"bytes"
	"context"
	"os/exec"
	"regexp"
	"strings"
	"time"
)

// Have reports whether a command is on PATH.
func Have(name string) bool {
	_, err := exec.LookPath(name)
	return err == nil
}

// Output runs a command and returns its stdout; stderr is discarded.
func Output(name string, args ...string) (string, error) {
	return run(0, false, name, args...)
}

// Combined runs a command and returns stdout and stderr together.
func Combined(name string, args ...string) (string, error) {
	return run(0, true, name, args...)
}

// OutputTimeout is Output with a deadline; zero means none.
func OutputTimeout(d time.Duration, name string, args ...string) (string, error) {
	return run(d, false, name, args...)
}

func run(d time.Duration, combined bool, name string, args ...string) (string, error) {
	ctx := context.Background()
	if d > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, d)
		defer cancel()
	}
	cmd := exec.CommandContext(ctx, name, args...)
	var out bytes.Buffer
	cmd.Stdout = &out
	if combined {
		cmd.Stderr = &out
	}
	err := cmd.Run()
	return out.String(), err
}

// Ok runs a command for its exit status only.
func Ok(name string, args ...string) bool {
	_, err := run(0, false, name, args...)
	return err == nil
}

// Git runs git -C dir and returns its stdout without the trailing newline.
func Git(dir string, args ...string) (string, error) {
	out, err := Output("git", append([]string{"-C", dir}, args...)...)
	return strings.TrimRight(out, "\n"), err
}

var safe = regexp.MustCompile(`^[A-Za-z0-9_@%+=:,./-]+$`)

// Quote returns s as one sh word.
func Quote(s string) string {
	if s != "" && safe.MatchString(s) {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
