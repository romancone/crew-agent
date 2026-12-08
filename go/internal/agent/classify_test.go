package agent

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const long = "Status: PASS — the task is complete and every check in it passed on the first run."

// Every way a job can end gets its classification (CONTRACT.md).
func TestClassify(t *testing.T) {
	cases := []struct {
		name   string
		rc     int
		result string
		reason string
		errlog string
		want   string
	}{
		{"done", 0, `{"type":"result","is_error":false,"result":"` + long + `"}`, "", "", "done"},
		{"done but rc", 1, `{"type":"result","is_error":false,"result":"` + long + `"}`, "", "", "api-error"},
		{"closing commit failed", 70, `{"type":"result","result":"` + long + `"}`, "", "", "uncollected"},
		{"timeout", 143, "", "timeout", "", "timeout"},
		{"stalled with a result", 0, `{"type":"result","is_error":false,"result":"short"}`, "stalled", "", "stalled"},
		{"cancelled beats an earlier rate limit", 137, "", "cancelled", "rate limit hit earlier", "cancelled"},
		{"max turns", 1, `{"type":"result","subtype":"error_max_turns","is_error":true,"result":""}`, "", "", "max-turns"},
		{"api 429", 1, `{"type":"result","is_error":true,"api_error_status":429,"result":"API Error"}`, "", "", "rate-limit"},
		{"429 in the text", 1, `{"type":"result","is_error":true,"result":"API Error: status: 429 Too Many Requests"}`, "", "", "rate-limit"},
		{"overloaded", 1, `{"type":"result","is_error":true,"result":"API Error: 529 Overloaded"}`, "", "", "rate-limit"},
		{"rate limit in error.log", 1, "", "", "upstream said: Rate-Limit exceeded\n", "rate-limit"},
		{"code 429 in error.log", 1, "", "", `{"code":429}` + "\n", "rate-limit"},
		{"4290 is not 429", 1, "", "", "status 4290 is not a thing\n", "no-result-event"},
		{"connection reset", 1, "", "", "error: ECONNRESET while streaming\n", "infra-error"},
		{"request timed out", 1, `{"type":"result","is_error":true,"result":"Request timed out"}`, "", "", "infra-error"},
		{"no result event", 1, "", "", "something else\n", "no-result-event"},
		{"api error", 1, `{"type":"result","is_error":true,"result":"Not logged in"}`, "", "", "api-error"},
		{"short result", 0, `{"type":"result","is_error":false,"result":"ok"}`, "", "", "empty-content"},
		{"length counts characters", 0, `{"type":"result","is_error":false,"result":"` + strings.Repeat("é", 49) + `"}`, "", "", "empty-content"},
	}
	for _, c := range cases {
		if got := Classify(c.rc, c.result, c.reason, c.errlog); got != c.want {
			t.Errorf("%s: got %s, want %s", c.name, got, c.want)
		}
	}
}

// metrics reads output.md's "- key: value" lines, the ones scripts/sum-metrics.sh sums.
func metrics(out string) map[string]string {
	m := map[string]string{}
	for _, l := range strings.Split(out, "\n") {
		if k, v, ok := strings.Cut(strings.TrimPrefix(l, "- "), ": "); ok && strings.HasPrefix(l, "- ") {
			m[k] = v
		}
	}
	return m
}

// output.md is the agent's result followed by the run metrics; absent values read as zero or none, an unpriced model as unknown cost.
func TestFooter(t *testing.T) {
	cases := map[string]struct {
		res  string
		text string
		want map[string]string
	}{
		"full": {`{"type":"result","subtype":"success","is_error":false,"stop_reason":"end_turn","result":"Task: x\nStatus: PASS","duration_ms":97123,"duration_api_ms":85499,"num_turns":20,"total_cost_usd":0.12345,"usage":{"input_tokens":26085,"cache_creation_input_tokens":0,"cache_read_input_tokens":146816,"output_tokens":9567}}`,
			"Task: x\nStatus: PASS",
			map[string]string{"turns": "20", "api time": "85s", "exec": "97s", "non-API time": "12s", "input uncached": "26085",
				"input cache read": "146816", "output": "9567", "cost": "$0.12"}},
		"unpriced": {`{"type":"result","is_error":true,"api_error_status":429,"result":"API Error","duration_ms":1500,"modelUsage":{"m":{"costBasis":"unknown"}}}`,
			"API Error",
			map[string]string{"cost": "unknown (model not priced)", "turns": "0", "output": "0"}},
		"sparse": {`{"type":"result"}`, "", map[string]string{"turns": "0", "cost": "$0", "exec": "0s"}},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			os.WriteFile(filepath.Join(dir, "trace.jsonl"), []byte(`{"type":"system"}`+"\n"+c.res+"\n"), 0o644)
			raw := LastResult(filepath.Join(dir, "trace.jsonl"))
			out := Footer(raw, "2026-12-01 00:00:00 UTC", "2026-12-01 00:03:20 UTC", 7, 200, "crew-agent 0.2.2")
			if !strings.HasPrefix(out, c.text+"\n") {
				t.Errorf("output.md does not start with the result: %q", out)
			}
			m := metrics(out)
			for k, v := range c.want {
				if m[k] != v {
					t.Errorf("%s: got %q, want %q", k, m[k], v)
				}
			}
			if m["provenance"] != "crew-agent 0.2.2" || !strings.HasPrefix(m["sandbox setup"], "7s") || !strings.HasPrefix(m["sandbox run"], "200s") {
				t.Errorf("metrics %v", m)
			}
		})
	}
}
