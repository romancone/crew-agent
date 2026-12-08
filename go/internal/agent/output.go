package agent

import (
	"bufio"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"strconv"
	"strings"
)

// LastResult is the trace's last result event as compact JSON, "" without one.
func LastResult(trace string) string {
	f, err := os.Open(trace)
	if err != nil {
		return ""
	}
	defer f.Close()
	last := ""
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<30)
	for sc.Scan() {
		var m map[string]any
		if json.Unmarshal(sc.Bytes(), &m) != nil || m["type"] != "result" {
			continue
		}
		b, _ := json.Marshal(m)
		last = string(b)
	}
	return last
}

// Footer is output.md: the result text plus the run metrics.
func Footer(raw, start, end string, setup, run int64, prov string) string {
	var r Result
	json.Unmarshal([]byte(raw), &r)
	get := func(k string) any { return r[k] }
	f := func(v any) float64 { x, _ := v.(float64); return x }
	usage, _ := r["usage"].(map[string]any)
	u := func(k string) string {
		if usage == nil || usage[k] == nil {
			return "0"
		}
		return jsonScalar(usage[k])
	}
	or := func(v any, d string) string {
		if s := jsonScalar(v); s != "" && s != "false" {
			return s
		}
		return d
	}
	api, exec := f(get("duration_api_ms")), f(get("duration_ms"))
	cost := "$" + num(math.Round(f(get("total_cost_usd"))*100)/100)
	if mu, ok := r["modelUsage"].(map[string]any); ok {
		for _, m := range mu {
			if mm, ok := m.(map[string]any); ok && mm["costBasis"] == "unknown" {
				cost = "unknown (model not priced)"
			}
		}
	}
	var b strings.Builder
	b.WriteString(r.str("result"))
	b.WriteString("\n\nRun metrics:\n")
	fmt.Fprintf(&b, "- start: %s\n- end: %s\n", start, end)
	fmt.Fprintf(&b, "- sandbox setup: %ds (create, policy, secret — before the agent started)\n", setup)
	fmt.Fprintf(&b, "- sandbox run: %ds (exec start to exit; minus exec below = VM start, supervisor, closing commit)\n", run)
	fmt.Fprintf(&b, "- status: is_error=%s subtype=%s stop_reason=%s api_error_status=%s\n",
		or(get("is_error"), "false"), or(get("subtype"), "none"), or(get("stop_reason"), "none"), or(get("api_error_status"), "none"))
	fmt.Fprintf(&b, "- api time: %ss\n", num(math.Round(api/1000)))
	fmt.Fprintf(&b, "- exec: %ss\n", num(math.Round(exec/1000)))
	fmt.Fprintf(&b, "- non-API time: %ss\n", num(math.Round((exec-api)/1000)))
	fmt.Fprintf(&b, "- turns: %s\n", or(get("num_turns"), "0"))
	fmt.Fprintf(&b, "- input uncached: %s\n", u("input_tokens"))
	fmt.Fprintf(&b, "- input cache write: %s\n", u("cache_creation_input_tokens"))
	fmt.Fprintf(&b, "- input cache read: %s\n", u("cache_read_input_tokens"))
	fmt.Fprintf(&b, "- output: %s\n", u("output_tokens"))
	fmt.Fprintf(&b, "- cost: %s\n", cost)
	fmt.Fprintf(&b, "- provenance: %s\n", prov)
	return b.String()
}

// num prints a number as jq does: integers without a decimal point.
func num(x float64) string {
	if x == math.Trunc(x) && math.Abs(x) < 1e17 {
		return strconv.FormatInt(int64(x), 10)
	}
	return strconv.FormatFloat(x, 'f', -1, 64)
}
