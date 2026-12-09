package agentenv

import "testing"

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
