package link

import (
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// plugin makes a fake plugin at <dir>/<version>/ whose bin/crew prints its own version.
func fakePlugin(t *testing.T, cache, version string) string {
	t.Helper()
	root := filepath.Join(cache, version)
	os.MkdirAll(filepath.Join(root, ".claude-plugin"), 0o755)
	os.MkdirAll(filepath.Join(root, "bin"), 0o755)
	os.WriteFile(filepath.Join(root, ".claude-plugin", "plugin.json"), []byte("{\n  \"name\": \"crew-agent\",\n  \"version\": \""+version+"\"\n}\n"), 0o644)
	os.WriteFile(filepath.Join(root, "bin", "crew"), []byte("#!/bin/sh\necho "+version+" \"$@\"\n"), 0o755)
	return root
}

// A linked crew runs the newest installed version, also after an update installs a newer one.
func TestFollowsUpdates(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("sh")
	}
	cache, bin := t.TempDir(), t.TempDir()
	root := fakePlugin(t, cache, "0.2.9")
	if err := Run(root, bin, io.Discard); err != nil {
		t.Fatal(err)
	}
	run := func() string {
		out, err := exec.Command(filepath.Join(bin, "crew"), "doctor").Output()
		if err != nil {
			t.Fatal(err)
		}
		return strings.TrimSpace(string(out))
	}
	if got := run(); got != "0.2.9 doctor" {
		t.Fatalf("got %q", got)
	}
	fakePlugin(t, cache, "0.2.10")
	if got := run(); got != "0.2.10 doctor" {
		t.Fatalf("after an update: %q", got)
	}
}

// Outside the versioned cache, a checkout say, the link runs that root.
func TestCheckout(t *testing.T) {
	root := fakePlugin(t, t.TempDir(), "checkout")
	os.WriteFile(filepath.Join(root, ".claude-plugin", "plugin.json"), []byte("{\n  \"version\": \"0.2.9\"\n}\n"), 0o644)
	if s := Script(root); !strings.Contains(s, filepath.Join(root, "bin", "crew")) || strings.Contains(s, "sort -V") {
		t.Fatalf("script %q", s)
	}
}

// It replaces its own script but never someone else's crew.
func TestKeepsForeignCrew(t *testing.T) {
	root, bin := fakePlugin(t, t.TempDir(), "0.2.9"), t.TempDir()
	if err := Run(root, bin, io.Discard); err != nil {
		t.Fatal(err)
	}
	if err := Run(root, bin, io.Discard); err != nil {
		t.Fatalf("rerun: %v", err)
	}
	os.WriteFile(filepath.Join(bin, "crew"), []byte("#!/bin/sh\necho mine\n"), 0o755)
	if err := Run(root, bin, io.Discard); err == nil {
		t.Fatal("replaced a crew it did not write")
	}
}

func TestOnPath(t *testing.T) {
	d := t.TempDir()
	t.Setenv("PATH", "/usr/bin:"+d+"//:/bin")
	if !OnPath(d) || !OnPath(d+"/") {
		t.Error("a PATH entry with an extra slash was missed")
	}
	if OnPath(t.TempDir()) {
		t.Error("a directory not on PATH was found")
	}
}
