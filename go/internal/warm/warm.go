// Package warm names a project's warm snapshot: a sandbox image whose dependency, build and lint caches crew warm
// filled on the repository's branch without the agent. crew spawn starts from it while the pin and the image the pin
// names are the ones it was made from; a go.sum changed since only makes it stale, never unused.
package warm

import (
	"crypto/sha256"
	"encoding/hex"
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"

	"crew-agent/internal/sbx"
	"crew-agent/internal/shell"
)

// SandboxPrefix starts the name of crew warm's sandbox; the rest is its pid.
const SandboxPrefix = "crew-warm-"

var notName = regexp.MustCompile(`[^a-z0-9]+`)

func hash12(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])[:12]
}

// Repo is the snapshot's image repository: crew-<project>, lower case, every other run of characters one '-', then
// 8 hex of the exact name, so no two projects share one.
func Repo(project string) string {
	return "crew-" + strings.Trim(notName.ReplaceAllString(strings.ToLower(project), "-"), "-") + "-" + hash12(project)[:8]
}

// Prefix is the tag prefix of every snapshot made from pin while it names image: warm-<12 hex of both>-.
func Prefix(pin, image string) string { return "warm-" + hash12(pin+"\n"+image) + "-" }

// Sums is 12 hex of every go.sum at the repository's HEAD, 0 without one.
func Sums(repo string) string {
	out, err := shell.Git(repo, "ls-tree", "-r", "--full-tree", "HEAD")
	if err != nil {
		return "0"
	}
	var b strings.Builder
	for _, l := range strings.Split(out, "\n") {
		if meta, p, ok := strings.Cut(l, "\t"); ok && path.Base(p) == "go.sum" {
			b.WriteString(meta + " " + p + "\n")
		}
	}
	if b.Len() == 0 {
		return "0"
	}
	return hash12(b.String())
}

// Current is the tag prefix of a snapshot that is current: the pin's prefix and the go.sum files' hash.
func Current(pin, image, repo string) string { return Prefix(pin, image) + Sums(repo) + "-" }

// NewTag is the tag crew warm saves: Current and the time, so a snapshot is never saved over another.
func NewTag(pin, image, repo string) string {
	return Current(pin, image, repo) + strconv.FormatInt(time.Now().Unix(), 10)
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

// Find is the snapshot crew spawn starts from — the newest current one, else the newest made from the pin while it
// named the same image — and whether it is current; "" when the project has none or the pin is not in sbx's store.
func Find(project, pin, repo string) (ref string, current bool) {
	image := sbx.TemplateID(pin)
	if image == "" {
		return "", false
	}
	cur, pre := Current(pin, image, repo), Prefix(pin, image)
	best := ""
	for _, t := range Tags(project) {
		switch {
		case strings.HasPrefix(t, cur) && (!current || stamp(t) > stamp(best)):
			best, current = t, true
		case !current && strings.HasPrefix(t, pre) && (best == "" || stamp(t) > stamp(best)):
			best = t
		}
	}
	if best == "" {
		return "", false
	}
	return Repo(project) + ":" + best, current
}

// stamp is a tag's save time.
func stamp(tag string) int64 {
	n, _ := strconv.ParseInt(tag[strings.LastIndex(tag, "-")+1:], 10, 64)
	return n
}
