// Package sbx is every call crew makes to the Docker Sandboxes CLI. stdin is always closed: an upgraded sbx asks
// "Restart now? (y/N)" on every call until its daemon restarts, and an open stdin would wait for the answer.
package sbx

import (
	"encoding/json"
	"regexp"
	"strconv"
	"strings"

	"crew-agent/internal/shell"
)

// Have reports whether sbx is on PATH.
func Have() bool { return shell.Have("sbx") }

// Run returns sbx's stdout; stderr is discarded.
func Run(args ...string) (string, error) { return shell.Output("sbx", args...) }

// Combined returns sbx's stdout and stderr together.
func Combined(args ...string) (string, error) { return shell.Combined("sbx", args...) }

// Ok runs sbx for its exit status only.
func Ok(args ...string) bool { return shell.Ok("sbx", args...) }

// JSON is the command's --json output without the update banner sbx prints on stdout.
func JSON(args ...string) ([]byte, error) {
	out, err := Run(append(args, "--json")...)
	if err != nil {
		return nil, err
	}
	var keep []string
	in := false
	for _, l := range strings.Split(out, "\n") {
		if strings.HasPrefix(l, "╭") {
			in = true
		}
		if !in {
			keep = append(keep, l)
		}
		if strings.HasPrefix(l, "╰") {
			in = false
		}
	}
	return []byte(strings.Join(keep, "\n")), nil
}

// Stale reports an upgraded sbx whose daemon still runs the old version.
func Stale() bool {
	out, _ := Combined("ls")
	return strings.Contains(out, "needs to restart")
}

// Sandbox is one entry of sbx ls.
type Sandbox struct {
	Name  string `json:"name"`
	Ports []struct {
		SandboxPort int `json:"sandbox_port"`
		HostPort    int `json:"host_port"`
	} `json:"ports"`
}

// List is sbx ls; sbx ≥ 0.50 prints a bare array, older an object with "sandboxes".
func List() ([]Sandbox, error) {
	b, err := JSON("ls")
	if err != nil {
		return nil, err
	}
	var arr []Sandbox
	if json.Unmarshal(b, &arr) == nil {
		return arr, nil
	}
	var obj struct {
		Sandboxes []Sandbox `json:"sandboxes"`
	}
	if err := json.Unmarshal(b, &obj); err != nil {
		return nil, err
	}
	return obj.Sandboxes, nil
}

// Exists reports whether a sandbox exists; when sbx ls itself fails it is assumed to exist, never gone.
func Exists(name string) bool {
	l, err := List()
	if err != nil {
		return true
	}
	for _, s := range l {
		if s.Name == name {
			return true
		}
	}
	return false
}

var versionRe = regexp.MustCompile(`(?m)^sbx version:? v([0-9.]+)`)

// Version is sbx's version number, "" when unknown.
func Version() string {
	out, _ := Run("version")
	if m := versionRe.FindStringSubmatch(out); m != nil {
		return m[1]
	}
	return ""
}

// VersionLE reports a ≤ b for dotted numeric versions.
func VersionLE(a, b string) bool {
	pa, pb := strings.Split(a, "."), strings.Split(b, ".")
	for i := 0; i < len(pa) || i < len(pb); i++ {
		var x, y int
		if i < len(pa) {
			x, _ = strconv.Atoi(pa[i])
		}
		if i < len(pb) {
			y, _ = strconv.Atoi(pb[i])
		}
		if x != y {
			return x < y
		}
	}
	return true
}

// Template is one entry of sbx template ls.
type Template struct {
	ID         string `json:"id"`
	Repository string `json:"repository"`
}

// TemplatePresent reports whether the image is pulled: by digest when the reference pins one, else by repository.
// A digest pull is listed under a rewritten repository; its id is the digest — its first 12 hex before sbx 0.54.1, the full sha256:… since.
func TemplatePresent(ref string) bool {
	b, err := JSON("template", "ls")
	if err != nil {
		return false
	}
	var ts []Template
	if json.Unmarshal(b, &ts) != nil {
		return false
	}
	repo := ref
	if i := strings.Index(repo, "@"); i >= 0 {
		repo = repo[:i]
	}
	if i := strings.LastIndex(repo, ":"); i >= 0 && !strings.Contains(repo[i+1:], "/") {
		repo = repo[:i]
	}
	dig := ""
	if i := strings.Index(ref, "@sha256:"); i >= 0 {
		dig = ref[i+len("@sha256:"):]
	}
	for _, t := range ts {
		if dig != "" {
			x := strings.TrimPrefix(t.ID, "sha256:")
			if x != "" && strings.HasPrefix(dig, x) {
				return true
			}
		} else if t.Repository == repo {
			return true
		}
	}
	return false
}

var ansi = regexp.MustCompile("\x1b\\[[0-9;]*m")

// StripANSI removes colour codes.
func StripANSI(s string) string { return ansi.ReplaceAllString(s, "") }

var placeholderRe = regexp.MustCompile(`(?m)^[[:space:]]*Generated placeholder:[[:space:]]*([^[:space:]]+)`)

// Placeholder is the value sbx secret set-custom prints for the sandbox's environment.
func Placeholder(out string) string {
	if m := placeholderRe.FindStringSubmatch(out); m != nil {
		return m[1]
	}
	return ""
}
