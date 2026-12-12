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

// Combined returns sbx's stdout and stderr together, without the update banner, so an error's last line stays the error.
func Combined(args ...string) (string, error) {
	out, err := shell.Combined("sbx", args...)
	return StripBanner(out), err
}

// Ok runs sbx for its exit status only.
func Ok(args ...string) bool { return shell.Ok("sbx", args...) }

// JSON is the command's --json output without any box: JSON never holds one, and sbx before v0.55 printed its
// update notice on stdout.
func JSON(args ...string) ([]byte, error) {
	out, err := Run(append(args, "--json")...)
	if err != nil {
		return nil, err
	}
	return []byte(dropBoxes(out, func(string) bool { return true })), nil
}

// StripBanner drops the boxed "Update Available" notice sbx prints after its daily update check — on stderr since
// v0.55 — and keeps every other box. crew doctor reports the update from sbx diagnose instead.
func StripBanner(s string) string {
	return dropBoxes(s, func(box string) bool { return strings.Contains(box, "Update Available") })
}

// dropBoxes removes every box, ╭ to ╰, that drop selects by its text.
func dropBoxes(s string, drop func(box string) bool) string {
	var keep, box []string
	for _, l := range strings.Split(s, "\n") {
		t := StripANSI(l)
		switch {
		case box == nil && strings.HasPrefix(t, "╭"):
			box = []string{l}
		case box != nil:
			box = append(box, l)
			if strings.HasPrefix(t, "╰") {
				if !drop(StripANSI(strings.Join(box, "\n"))) {
					keep = append(keep, box...)
				}
				box = nil
			}
		default:
			keep = append(keep, l)
		}
	}
	return strings.Join(append(keep, box...), "\n")
}

// Stale reports an upgraded sbx whose daemon still runs the old version; its output is read whole.
func Stale() bool {
	out, _ := shell.Combined("sbx", "ls")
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
	Tag        string `json:"tag"`
}

// Templates is sbx template ls --all: the tagged images and the untagged ones, such as a recipe pulled by digest.
func Templates() ([]Template, error) {
	b, err := JSON("template", "ls", "--all")
	if err != nil {
		return nil, err
	}
	var ts []Template
	if err := json.Unmarshal(b, &ts); err != nil {
		return nil, err
	}
	return ts, nil
}

// TemplatePresent reports whether the image is pulled: by digest when the reference pins one, else by repository.
// A digest pull is listed under a rewritten repository; its id is the digest — its first 12 hex before sbx 0.54.1, the full sha256:… since.
// It is untagged, so only --all lists it once no kit-assembled tag shares its id.
func TemplatePresent(ref string) bool {
	ts, err := Templates()
	if err != nil {
		return false
	}
	repo, _, dig := refParts(ref)
	for _, t := range ts {
		if dig != "" {
			if byDigest(t, dig) {
				return true
			}
		} else if t.Repository == repo {
			return true
		}
	}
	return false
}

// TemplateID is the id of the local image ref names — by digest when it pins one, else by repository and tag,
// latest without one — "" when it is not in sbx's store. A tag pulled again under the same name changes it.
func TemplateID(ref string) string {
	ts, err := Templates()
	if err != nil {
		return ""
	}
	repo, tag, dig := refParts(ref)
	for _, t := range ts {
		if dig != "" && byDigest(t, dig) ||
			dig == "" && t.Tag == tag && (t.Repository == repo || strings.HasSuffix(t.Repository, "/"+repo)) {
			return t.ID
		}
	}
	return ""
}

// refParts splits an image reference into repository, tag (latest when none) and the hex of its digest.
func refParts(ref string) (repo, tag, dig string) {
	repo, tag = ref, "latest"
	if i := strings.Index(repo, "@"); i >= 0 {
		repo = repo[:i]
	}
	if i := strings.LastIndex(repo, ":"); i >= 0 && !strings.Contains(repo[i+1:], "/") {
		repo, tag = repo[:i], repo[i+1:]
	}
	if i := strings.Index(ref, "@sha256:"); i >= 0 {
		dig = ref[i+len("@sha256:"):]
	}
	return repo, tag, dig
}

func byDigest(t Template, dig string) bool {
	x := strings.TrimPrefix(t.ID, "sha256:")
	return x != "" && strings.HasPrefix(dig, x)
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
