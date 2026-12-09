// Package agentenv reads the endpoint's host and port from the agent's ANTHROPIC_BASE_URL.
package agentenv

import (
	"regexp"
	"strings"
)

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
