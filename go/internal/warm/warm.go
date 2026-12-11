// Package warm names a project's warm snapshot: a sandbox image whose dependency, build and lint caches crew warm
// filled on the repository's branch without the agent. crew spawn starts from it while the template pin is the one
// it was made from; a go.sum changed since only makes it stale, never unused.
package warm

import (
	"crypto/sha256"
	"encoding/hex"
	"regexp"
	"strings"

	"crew-agent/internal/sbx"
	"crew-agent/internal/shell"
)

var notName = regexp.MustCompile(`[^a-z0-9]+`)

// Repo is the snapshot's image repository: crew-<project>, lower case, every other run of characters one '-'.
func Repo(project string) string {
	return "crew-" + strings.Trim(notName.ReplaceAllString(strings.ToLower(project), "-"), "-")
}

// Prefix is the tag prefix of every snapshot made from pin: warm-<12 hex of the pin>-.
func Prefix(pin string) string {
	h := sha256.Sum256([]byte(pin))
	return "warm-" + hex.EncodeToString(h[:])[:12] + "-"
}

// Tag is the current snapshot's tag: the pin's prefix and the first 12 hex of go.sum's blob at the repository's HEAD, 0 without one.
func Tag(pin, repo string) string {
	sum, err := shell.Git(repo, "rev-parse", "--verify", "-q", "HEAD:go.sum")
	if err != nil || len(sum) < 12 {
		return Prefix(pin) + "0"
	}
	return Prefix(pin) + sum[:12]
}

// Tags are the tags of the project's snapshots, any pin.
func Tags(project string) []string {
	ts, _ := sbx.Templates()
	repo := Repo(project)
	var out []string
	for _, t := range ts {
		if t.Tag != "" && (t.Repository == repo || strings.HasSuffix(t.Repository, "/"+repo)) {
			out = append(out, t.Tag)
		}
	}
	return out
}

// Find is the snapshot crew spawn starts from — the current tag, else one made from the same pin — and whether it is current;
// "" when the project has none from this pin.
func Find(project, pin, repo string) (ref string, current bool) {
	want := Tag(pin, repo)
	for _, t := range Tags(project) {
		if t == want {
			return Repo(project) + ":" + t, true
		}
		if strings.HasPrefix(t, Prefix(pin)) {
			ref = Repo(project) + ":" + t
		}
	}
	return ref, false
}
