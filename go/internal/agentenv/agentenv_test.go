package agentenv

import (
	"strings"
	"testing"
)

func TestParse(t *testing.T) {
	keys, env := Parse([]byte("# c\nAGENT_MODEL=a\nexport AGENT_MODEL=\"b\"\nANTHROPIC_BASE_URL='https://x.test/y'\nEXTRA=don't\nEMPTY=\n"))
	if strings.Join(keys, " ") != "AGENT_MODEL ANTHROPIC_BASE_URL EXTRA EMPTY" || env["AGENT_MODEL"] != "b" || env["ANTHROPIC_BASE_URL"] != "https://x.test/y" {
		t.Errorf("first-seen order, last line wins, surrounding quotes dropped: %v %v", keys, env)
	}
	if v, ok := env["EMPTY"]; env["EXTRA"] != "don't" || !ok || v != "" {
		t.Errorf("embedded quote or empty value lost: %q", env)
	}
	if keys, env := Parse(nil); len(keys) != 0 || len(env) != 0 {
		t.Error("values from nothing")
	}
}

func TestHostPort(t *testing.T) {
	for _, c := range []struct{ url, host, port string }{
		{"https://api.z.ai/api/anthropic/", "api.z.ai", "443"},
		{"http://localhost:8080/v1", "localhost", "8080"},
		{"http://h/x", "h", "80"},
	} {
		if Host(c.url) != c.host || Port(c.url) != c.port {
			t.Errorf("%s: %s:%s", c.url, Host(c.url), Port(c.url))
		}
	}
}
