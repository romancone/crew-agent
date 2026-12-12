package runspec

import (
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"
)

// shipped is the plugin's templates/sbxenv.yaml as crew setup fills it, with each old → new applied once.
func shipped(t *testing.T, edits ...string) []byte {
	t.Helper()
	b, err := os.ReadFile("../../../templates/sbxenv.yaml")
	if err != nil {
		t.Fatal(err)
	}
	s := strings.NewReplacer("<project>", "p", "<project dir>", "/h/.crew/p", "<absolute path to the code repo>", "/w/code", "<secret file>", "/h/.crew/p/secret",
		"https://<endpoint-host>/<anthropic-compatible-base>", "https://api.example.test/x", "<model-name>", "m").Replace(string(b))
	for i := 0; i+1 < len(edits); i += 2 {
		if !strings.Contains(s, edits[i]) {
			t.Fatalf("the template has no %q", edits[i])
		}
		s = strings.Replace(s, edits[i], edits[i+1], 1)
	}
	return []byte(s)
}

const secretLine = "command: cat '/h/.crew/p/secret'"

// shippedEnv is the template's env as crew setup fills it.
var shippedEnv = map[string]string{"ANTHROPIC_BASE_URL": "https://api.example.test/x", "AGENT_MODEL": "m", "API_TIMEOUT_MS": "1200000",
	"CLAUDE_CODE_ATTRIBUTION_HEADER": "0", "CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC": "1", "CLAUDE_CODE_MAX_OUTPUT_TOKENS": "65535",
	"DISABLE_ERROR_REPORTING": "1", "DISABLE_FEEDBACK_COMMAND": "1", "DISABLE_TELEMETRY": "1"}

// An accepted runspec loads into the fields spawn and doctor use, crew's defaults filled in.
func TestLoad(t *testing.T) {
	defaults := Spec{CodeRepo: "/w/code", Template: DefaultTemplate, Memory: "2g", MaxTurns: "300", MaxWall: "6h", MaxIdle: "30m",
		JobDir: "/h/.crew/p/jobs", SignalFile: "/h/.crew/p/signal", Secret: Secret{Kind: SecretFile, File: "/h/.crew/p/secret"}, Env: shippedEnv,
		WarmUp: DefaultWarmUp}
	cases := map[string]struct {
		data func(t *testing.T) []byte
		edit func(s *Spec)
	}{
		"as shipped": {func(t *testing.T) []byte { return shipped(t) }, func(s *Spec) {}},
		"cat unquoted": {func(t *testing.T) []byte { return shipped(t, secretLine, "command: cat /h/s") },
			func(s *Spec) { s.Secret.File = "/h/s" }},
		"keychain": {func(t *testing.T) []byte {
			return shipped(t, secretLine, "# command: cat x", "# command: /usr/bin/security", "command: /usr/bin/security")
		}, func(s *Spec) { s.Secret = Secret{Kind: SecretKeychain, Service: "crew-p", Account: "crew"} }},
		"keychain without path": {func(t *testing.T) []byte {
			return shipped(t, secretLine, "command: security find-generic-password -s svc -a acct -w")
		}, func(s *Spec) { s.Secret = Secret{Kind: SecretKeychain, Service: "svc", Account: "acct"} }},
		"1Password": {func(t *testing.T) []byte { return shipped(t, secretLine, "ref: op://vault/item/field") },
			func(s *Spec) { s.Secret = Secret{Kind: SecretOnePass, Ref: "op://vault/item/field"} }},
		"pinned template and cpus": {func(t *testing.T) []byte {
			return shipped(t, "# cpus: 4", "cpus: 4", "# template: docker.io/docker/sandbox-templates:claude-code", `template: "ghcr.io/example/img:tag@sha256:abc123"`)
		}, func(s *Spec) { s.Template, s.CPUs = "ghcr.io/example/img:tag@sha256:abc123", "4" }},
		"own dirs": {func(t *testing.T) []byte {
			return shipped(t, "memory: 2g", "memory: 4g   # bigger", "# crew_jobDir:\n  #   default: /h/.crew/p/jobs", "crew_jobDir:\n    default: '/x/jobs'",
				"# crew_signalFile:\n  #   default: /h/.crew/p/signal", "crew_signalFile:\n    default: /x/signal")
		}, func(s *Spec) { s.Memory, s.JobDir, s.SignalFile = "4g", "/x/jobs", "/x/signal" }},
		"own prompt": {func(t *testing.T) []byte {
			return shipped(t, "# crew_systemPrompt:", "crew_systemPrompt:", "#   description: the agent's", "  description: the agent's", "#   default: <absolute path to the prompt>", "  default: /x/prompt.md")
		}, func(s *Spec) { s.SystemPrompt = "/x/prompt.md" }},
		"own warm-up": {func(t *testing.T) []byte {
			return shipped(t, "# crew_warmUp:", "crew_warmUp:", "#   description: crew warm's", "  description: crew warm's", "#   default: go mod download && go build ./...", "  default: make deps")
		}, func(s *Spec) { s.WarmUp = "make deps" }},
		"flow style": {func(t *testing.T) []byte {
			return []byte("workspace: {path: /w/code, clone: true}\nsandboxOptions: {memory: 3g}\nsecrets:\n  anthropic: {command: \"cat /h/s\"}\n")
		}, func(s *Spec) { s.Memory, s.Secret.File, s.Env = "3g", "/h/s", map[string]string{} }},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			got, err := Parse(name, c.data(t), "/h/.crew/p")
			if err != nil {
				t.Fatal(err)
			}
			want := defaults
			c.edit(&want)
			got.Flat = nil
			if !reflect.DeepEqual(*got, want) {
				t.Errorf("got  %+v\nwant %+v", *got, want)
			}
		})
	}
}

// A refused runspec is refused for the right reason.
func TestRefusals(t *testing.T) {
	cases := map[string]struct {
		data func(t *testing.T) []byte
		want Reason
	}{
		"bash runspec":    {func(t *testing.T) []byte { return []byte("CODE_REPO=/w/code\nTEMPLATE=x\n") }, BashRunspec},
		"other command":   {func(t *testing.T) []byte { return shipped(t, secretLine, "command: echo token") }, BadCommand},
		"literal token":   {func(t *testing.T) []byte { return shipped(t, secretLine, "value: sk-literal") }, LiteralToken},
		"token in env":    {func(t *testing.T) []byte { return shipped(t, `AGENT_MODEL: "m"`, `ANTHROPIC_API_KEY: "sk"`) }, LiteralToken},
		"two secrets":     {func(t *testing.T) []byte { return shipped(t, secretLine, secretLine+"\n  other:\n    ref: op://v/i/f") }, TwoSecrets},
		"list at the top": {func(t *testing.T) []byte { return []byte("- a\n- b\n") }, BadYAML},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := Parse(name, c.data(t), "/h/.crew/p")
			var e *Error
			if !errors.As(err, &e) || e.Reason != c.want {
				t.Fatalf("want %s, got %v", c.want, err)
			}
		})
	}
}

// Flat carries every scalar under its dotted key, for doctor's placeholder check.
func TestFlat(t *testing.T) {
	s, err := Parse("x", shipped(t), "/h/.crew/p")
	if err != nil {
		t.Fatal(err)
	}
	if s.Flat["workspace.path"] != "/w/code" || s.Flat["secrets.anthropic.command"] != "cat '/h/.crew/p/secret'" {
		t.Fatalf("flat %v", s.Flat)
	}
}

func TestSize(t *testing.T) {
	for _, c := range []struct {
		mem, cpus string
		ok        bool
		args      string
	}{
		{"2g", "", true, "--memory 2g"},
		{"512m", "4", true, "--memory 512m --cpus 4"},
		{"2gb", "", false, ""},
		{"2g", "0", false, ""},
	} {
		s := &Spec{Memory: c.mem, CPUs: c.cpus}
		if s.SizeOK() != c.ok {
			t.Errorf("%s/%s: SizeOK %v", c.mem, c.cpus, !c.ok)
		}
		if c.ok && strings.Join(s.SizeArgs(), " ") != c.args {
			t.Errorf("%s/%s: args %v", c.mem, c.cpus, s.SizeArgs())
		}
	}
}

func TestEmpty(t *testing.T) {
	s, err := Parse("empty", nil, "/h/.crew/p")
	if err != nil || s.Template != DefaultTemplate || s.Memory != "2g" {
		t.Fatalf("%v %+v", err, s)
	}
}

// Retarget points the runspec at another repository, lets jobs and the signal default to its new directory and drops the own prompt; everything else is kept.
func TestRetarget(t *testing.T) {
	in := shipped(t, "# crew_jobDir:\n  #   default: /h/.crew/p/jobs", "crew_jobDir:\n    default: /x/jobs", "memory: 2g", "memory: 4g",
		"# crew_systemPrompt:", "crew_systemPrompt:", "#   description: the agent's", "  description: the agent's", "#   default: <absolute path to the prompt>", "  default: /x/prompt.md",
		"# kits:\n#   - ./network", "kits:\n  - ./network")
	out, err := Retarget(in, "/h/.crew/p/eval/code", "/h/.crew/p")
	if err != nil {
		t.Fatal(err)
	}
	s, err := Parse("retargeted", out, "/h/.crew/p/eval")
	if err != nil {
		t.Fatal(err)
	}
	if s.CodeRepo != "/h/.crew/p/eval/code" || s.JobDir != "/h/.crew/p/eval/jobs" || s.SignalFile != "/h/.crew/p/eval/signal" || s.SystemPrompt != "" {
		t.Errorf("repo %s jobs %s signal %s", s.CodeRepo, s.JobDir, s.SignalFile)
	}
	if s.Memory != "4g" || s.Secret.File != "/h/.crew/p/secret" || s.MaxWall != "6h" || !reflect.DeepEqual(s.Env, shippedEnv) {
		t.Errorf("lost settings: %+v", s)
	}
	if !reflect.DeepEqual(s.Kits, []string{"/h/.crew/p/network"}) {
		t.Errorf("kits %v, want the project's network directory", s.Kits)
	}
}

// Kits resolve as sbx env resolves them and become sbx create flags after the size; a kit with args is refused.
func TestKits(t *testing.T) {
	in := shipped(t, "# kits:\n#   - ./network", "kits:\n  - ./network\n  - ../shared\n  - /abs/kit\n  - org/kit:1\n  - k.zip\n  - org/kit:release.zip")
	s, err := Parse("x", in, "/h/.crew/p")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"/h/.crew/p/network", "/h/.crew/shared", "/abs/kit", "org/kit:1", "/h/.crew/p/k.zip", "org/kit:release.zip"}
	if !reflect.DeepEqual(s.Kits, want) {
		t.Errorf("kits %v, want %v", s.Kits, want)
	}
	if got := strings.Join(s.CreateArgs("sb")[:8], " "); got != "create --name sb -t "+DefaultTemplate+" --memory 2g --kit" {
		t.Errorf("create args %s", got)
	}
	if none, _ := Parse("x", shipped(t), "/h/.crew/p"); len(none.Kits) != 0 || len(none.CreateArgs("sb")) != 7 {
		t.Errorf("a spec without kits passes %v", none.CreateArgs("sb"))
	}
	_, err = Parse("x", shipped(t, "# kits:\n#   - ./network", "kits:\n  - source: ./tool\n    args:\n      v: \"1\""), "/h/.crew/p")
	var e *Error
	if !errors.As(err, &e) || e.Reason != BadKit {
		t.Errorf("a kit with args: %v", err)
	}
	_, err = Parse("x", shipped(t, "# kits:\n#   - ./network", "kits: ."), "/h/.crew/p")
	if !errors.As(err, &e) || e.Reason != BadKit {
		t.Errorf("kits not a list: %v", err)
	}
	if empty, err := Parse("x", shipped(t, "# kits:\n#   - ./network", "kits:"), "/h/.crew/p"); err != nil || len(empty.Kits) != 0 {
		t.Errorf("empty kits: %v %v", empty, err)
	}
	// sbx takes a kit's directory whole: never the project's directory, never one holding the secret file
	for _, k := range []string{".", "..", "/h"} {
		_, err = Parse("x", shipped(t, "# kits:\n#   - ./network", "kits:\n  - "+k), "/h/.crew/p")
		if !errors.As(err, &e) || e.Reason != BadKit {
			t.Errorf("kit %s: %v", k, err)
		}
	}
	_, err = Parse("x", shipped(t, "# kits:\n#   - ./network", "kits:\n  - /s", "/h/.crew/p/secret", "/s/secret"), "/h/.crew/p")
	if !errors.As(err, &e) || e.Reason != BadKit {
		t.Errorf("a kit holding the secret: %v", err)
	}
}

// The spec's environment becomes sbx exec flags in key order.
func TestEnvArgs(t *testing.T) {
	s := &Spec{Env: map[string]string{"B": "2", "A": "x=1"}}
	if got := strings.Join(s.EnvArgs(), " "); got != "-e A=x=1 -e B=2" {
		t.Fatalf("%s", got)
	}
}

// An explicitly empty env value is kept, to override the image's; a null one is absent.
func TestEnvEmpty(t *testing.T) {
	s, err := Parse("x", shipped(t, `DISABLE_TELEMETRY: "1"`, `DISABLE_TELEMETRY: ""`, `API_TIMEOUT_MS: "1200000"`, `API_TIMEOUT_MS:`), "/h/.crew/p")
	if err != nil {
		t.Fatal(err)
	}
	if v, ok := s.Env["DISABLE_TELEMETRY"]; !ok || v != "" {
		t.Errorf("empty value lost: %q %v", v, ok)
	}
	if _, ok := s.Env["API_TIMEOUT_MS"]; ok {
		t.Error("a null value is set")
	}
}
