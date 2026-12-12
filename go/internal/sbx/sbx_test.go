package sbx

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestVersionLE(t *testing.T) {
	for _, c := range []struct {
		a, b string
		le   bool
	}{
		{"0.39", "0.54.1", true}, {"0.54.1", "0.54.1", true}, {"0.60.0", "0.54.1", false}, {"0.9", "0.10", true}, {"1", "0.99", false},
	} {
		if VersionLE(c.a, c.b) != c.le {
			t.Errorf("%s <= %s: want %v", c.a, c.b, c.le)
		}
	}
}

func TestPlaceholder(t *testing.T) {
	if got := Placeholder("Secret registered\n  Generated placeholder: sbx-ph-abc123\n"); got != "sbx-ph-abc123" {
		t.Errorf("got %q", got)
	}
	if Placeholder("no placeholder here") != "" {
		t.Error("placeholder from nothing")
	}
}

func TestStripANSI(t *testing.T) {
	if got := StripANSI("\x1b[32mDaemon — healthy\x1b[0m"); got != "Daemon — healthy" {
		t.Errorf("got %q", got)
	}
}

// banner is sbx v0.55.0's update notice, as printed after its daily check.
const banner = `
╭──────────────────────────────────────────────────────────────────────────────────╮
│ Docker Sandboxes Update Available                                                │
├──────────────────────────────────────────────────────────────────────────────────┤
│ v0.55.0  →  v0.56.0                                                              │
├──────────────────────────────────────────────────────────────────────────────────┤
│ Release notes  https://github.com/docker/sbx-releases/releases/tag/v0.56.0       │
├──────────────────────────────────────────────────────────────────────────────────┤
│ To upgrade     /opt/homebrew/bin/brew upgrade docker/tap/sbx                     │
╰──────────────────────────────────────────────────────────────────────────────────╯
`

// StripBanner drops the update notice wherever it lands and keeps any other box, so an error stays the last line.
func TestStripBanner(t *testing.T) {
	other := "╭──╮\n│ some other notice │\n╰──╯"
	in := "error: sandbox create failed: no space left" + banner + other + "\n"
	want := "error: sandbox create failed: no space left\n" + other + "\n"
	if got := StripBanner(in); got != want {
		t.Errorf("got %q\nwant %q", got, want)
	}
	if got := StripBanner("[]\n"); got != "[]\n" {
		t.Errorf("plain output changed: %q", got)
	}
}

// JSON drops any box sbx prints on stdout, the update notice in any wording; Version reads the version line.
func TestOutputParsing(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the stand-in sbx is a shell script")
	}
	bin := t.TempDir()
	os.WriteFile(filepath.Join(bin, "sbx"), []byte(`#!/bin/sh
case "$*" in
  "ls --json") printf '╭──╮\n│ A new version of sbx is out │\n╰──╯\n[{"name":"a"}]\n' ;;
  "version") echo "sbx version v0.54.1 abc" ;;
esac
`), 0o755)
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	if l, err := List(); err != nil || len(l) != 1 || l[0].Name != "a" {
		t.Errorf("List %v %v", l, err)
	}
	if v := Version(); v != "0.54.1" {
		t.Errorf("Version %q", v)
	}
}

// TemplateID finds a pin by its digest, else by repository and tag, Docker Hub's short names included.
func TestTemplateID(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the stand-in sbx is a shell script")
	}
	bin := t.TempDir()
	os.WriteFile(filepath.Join(bin, "sbx"), []byte(`#!/bin/sh
echo '[{"id":"sha256:a031ae0b5e84","repository":"ghcr.io/o/sbx","tag":""},
{"id":"sha256:old","repository":"docker.io/docker/sandbox-templates","tag":"v0"},
{"id":"sha256:new","repository":"docker.io/docker/sandbox-templates","tag":"claude-code"},
{"id":"sha256:lib","repository":"docker.io/library/tpl","tag":"latest"}]'
`), 0o755)
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	for ref, want := range map[string]string{
		"ghcr.io/o/sbx:v1@sha256:a031ae0b5e84a1e0":       "sha256:a031ae0b5e84",
		"docker.io/docker/sandbox-templates:claude-code": "sha256:new",
		"docker/sandbox-templates:claude-code":           "sha256:new",
		"docker/sandbox-templates:v1":                    "",
		"tpl":                                            "sha256:lib",
		"ghcr.io/o/sbx:v1@sha256:ffff":                   "",
	} {
		if got := TemplateID(ref); got != want {
			t.Errorf("TemplateID(%q) = %q, want %q", ref, got, want)
		}
	}
}
