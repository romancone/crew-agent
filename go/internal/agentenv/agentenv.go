// Package agentenv reads crew-agent ≤ 0.3's ~/.crew/<project>/agent.env, bare KEY=value lines, and the endpoint's host and port.
package agentenv

import (
	"os"
	"regexp"
	"strings"
)

var line = regexp.MustCompile(`^(export )?([A-Za-z_][A-Za-z0-9_]*)=["']?([^"']*)`)

// Parse reads every KEY= line: keys in first-seen order, each with its last value, an optional export and opening quote dropped, cut at the first quote.
func Parse(file string) ([]string, map[string]string) {
	env := map[string]string{}
	var keys []string
	b, _ := os.ReadFile(file)
	for _, l := range strings.Split(string(b), "\n") {
		m := line.FindStringSubmatch(l)
		if m == nil {
			continue
		}
		if _, ok := env[m[2]]; !ok {
			keys = append(keys, m[2])
		}
		env[m[2]] = m[3]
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
