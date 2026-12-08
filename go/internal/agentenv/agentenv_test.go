package agentenv

import (
	"os"
	"path/filepath"
	"testing"
)

func TestValue(t *testing.T) {
	f := filepath.Join(t.TempDir(), "agent.env")
	os.WriteFile(f, []byte("AGENT_MODEL=a\nexport AGENT_MODEL=\"b\"\nANTHROPIC_BASE_URL='https://x.test/y'\n"), 0o600)
	if v := Value(f, "AGENT_MODEL"); v != "b" {
		t.Errorf("last line wins, quotes dropped: %q", v)
	}
	if v := Value(f, "ANTHROPIC_BASE_URL"); v != "https://x.test/y" {
		t.Errorf("%q", v)
	}
	if Value(f, "MISSING") != "" || Value(filepath.Join(t.TempDir(), "none"), "X") != "" {
		t.Error("value from nothing")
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
