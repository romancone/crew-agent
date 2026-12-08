// Package agentenv reads ~/.crew/<project>/agent.env: bare KEY=value lines passed to the sandbox with --env-file.
package agentenv

import (
	"os"
	"regexp"
	"strings"
)

// Value is the last KEY= line's value, an optional export and opening quote dropped, cut at the first quote.
func Value(file, key string) string {
	b, err := os.ReadFile(file)
	if err != nil {
		return ""
	}
	re := regexp.MustCompile(`^(export )?` + regexp.QuoteMeta(key) + `=["']?([^"']*)`)
	v := ""
	for _, l := range strings.Split(string(b), "\n") {
		if m := re.FindStringSubmatch(l); m != nil {
			v = m[2]
		}
	}
	return v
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
