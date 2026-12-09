// Package agentenv reads crew-agent ≤ 0.3's ~/.crew/<project>/agent.env, bare KEY=value lines, and the endpoint's host and port.
package agentenv

import (
	"regexp"
	"strings"
)

var line = regexp.MustCompile(`^(export )?([A-Za-z_][A-Za-z0-9_]*)=(.*)$`)

// Parse reads every KEY=value line: keys in first-seen order, each with its last value, an optional export
// and one pair of surrounding quotes dropped; any other quote is part of the value.
func Parse(b []byte) ([]string, map[string]string) {
	env := map[string]string{}
	var keys []string
	for _, l := range strings.Split(string(b), "\n") {
		m := line.FindStringSubmatch(l)
		if m == nil {
			continue
		}
		v := m[3]
		if len(v) >= 2 && (v[0] == '"' || v[0] == '\'') && v[len(v)-1] == v[0] {
			v = v[1 : len(v)-1]
		}
		if _, ok := env[m[2]]; !ok {
			keys = append(keys, m[2])
		}
		env[m[2]] = v
	}
	return keys, env
}

// Host is the host part of an http(s) URL; the input unchanged when it is not one.
func Host(url string) string {
	if m := regexp.MustCompile(`^https?://([^/:]+)`).FindStringSubmatch(url); m != nil {
		return m[1]
	}
	return url
}

// Port is the URL's explicit port, else 80 for http and 443 otherwise.
func Port(url string) string {
	if m := regexp.MustCompile(`^https?://[^/:]+:([0-9]+)`).FindStringSubmatch(url); m != nil {
		return m[1]
	}
	if strings.HasPrefix(url, "http://") {
		return "80"
	}
	return "443"
}
