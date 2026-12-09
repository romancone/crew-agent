package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// The command line: help exits 0, a bad command or flag exits 2, and the token is refused as an argument.
func TestCommandLine(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix")
	}
	bin := filepath.Join(t.TempDir(), "crew")
	if out, err := exec.Command("go", "build", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("build: %v %s", err, out)
	}
	root, _ := filepath.Abs("../../..")
	for _, c := range []struct {
		args []string
		code int
	}{
		{[]string{"--help"}, 0},
		{nil, 2},
		{[]string{"nope"}, 2},
		{[]string{"doctor", "--bogus"}, 2},
		{[]string{"setup", "--token", "sk-x"}, 2},
		{[]string{"setup", "--token=sk-x"}, 2},
		{[]string{"cancel"}, 2},
	} {
		cmd := exec.Command(bin, c.args...)
		cmd.Env = append(os.Environ(), "CREW_PLUGIN_ROOT="+root, "HOME="+t.TempDir(), "CREW_HOME=")
		out, _ := cmd.CombinedOutput()
		if cmd.ProcessState.ExitCode() != c.code {
			t.Errorf("crew %s: exit %d, want %d", strings.Join(c.args, " "), cmd.ProcessState.ExitCode(), c.code)
		}
		if strings.Contains(string(out), "sk-x") {
			t.Errorf("crew %s echoed the token", strings.Join(c.args, " "))
		}
	}
}
