package agent

import (
	"encoding/json"
	"regexp"
	"unicode/utf8"
)

var (
	rateRe  = regexp.MustCompile(`(?im)(status|code)["' :=]*429([^0-9]|$)|429 too many|rate.?limit|too many requests|overloaded`)
	infraRe = regexp.MustCompile(`(?i)peer closed connection|request timed out|incomplete chunked|connection reset|ECONNRESET|ETIMEDOUT`)
)

// Result is the stream's last result event, kept raw for the footer.
type Result map[string]any

func (r Result) str(k string) string {
	if v, ok := r[k].(string); ok {
		return v
	}
	return ""
}

// IsError is .is_error // false.
func (r Result) IsError() bool { v, _ := r["is_error"].(bool); return v }

// Classify names how a job ended: kept work first, then a finished result, then the monitor's own reason, then the trace, then stderr.
// raw is the result event's JSON, "" without one; errlog is error.log's content.
func Classify(rc int, raw string, reason, errlog string) string {
	if rc == 70 {
		return "uncollected"
	}
	var r Result
	if raw != "" {
		json.Unmarshal([]byte(raw), &r)
	}
	isErr := r.IsError()
	n := utf8.RuneCountInString(r.str("result"))
	text := ""
	if isErr {
		text = r.str("result")
	}
	switch {
	case rc == 0 && raw != "" && !isErr && n >= 50:
		return "done"
	case reason != "":
		return reason
	case r.str("subtype") == "error_max_turns":
		return "max-turns"
	case jsonScalar(r["api_error_status"]) == "429":
		return "rate-limit"
	}
	all := errlog + text + "\n"
	switch {
	case rateRe.MatchString(all):
		return "rate-limit"
	case infraRe.MatchString(all):
		return "infra-error"
	case raw == "":
		return "no-result-event"
	case isErr:
		return "api-error"
	case n < 50:
		return "empty-content"
	}
	return "api-error"
}

// jsonScalar prints a JSON value as jq -r does; "" for null or absent.
func jsonScalar(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case bool:
		if x {
			return "true"
		}
		return "false"
	case float64:
		return num(x)
	}
	b, _ := json.Marshal(v)
	return string(b)
}
