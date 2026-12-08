package runspec

import (
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"
)

// shipped is the plugin's templates/agent.runspec as crew setup fills it, with each old → new applied once.
func shipped(t *testing.T, edits ...string) []byte {
	t.Helper()
	b, err := os.ReadFile("../../../templates/agent.runspec")
	if err != nil {
		t.Fatal(err)
	}
	s := strings.NewReplacer("<project>", "p", "<home>", "/h", "<absolute path to the code repo>", "/w/code", "<secret file>", "/h/.crew/p/secret").Replace(string(b))
	for i := 0; i+1 < len(edits); i += 2 {
		if !strings.Contains(s, edits[i]) {
			t.Fatalf("the template has no %q", edits[i])
		}
		s = strings.Replace(s, edits[i], edits[i+1], 1)
	}
	return []byte(s)
}

const secretLine = "command: cat '/h/.crew/p/secret'"

// An accepted runspec loads into the fields spawn and doctor use, crew's defaults filled in.
func TestLoad(t *testing.T) {
	defaults := Spec{CodeRepo: "/w/code", Template: DefaultTemplate, Memory: "2g", MaxTurns: "300", MaxWall: "6h", MaxIdle: "30m",
		JobDir: "/h/.crew/p/jobs", SignalFile: "/h/.crew/p/signal", Secret: Secret{Kind: SecretFile, File: "/h/.crew/p/secret"}}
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
		"flow style": {func(t *testing.T) []byte {
			return []byte("workspace: {path: /w/code, clone: true}\nsandboxOptions: {memory: 3g}\nsecrets:\n  anthropic: {command: \"cat /h/s\"}\n")
		}, func(s *Spec) { s.Memory, s.Secret.File = "3g", "/h/s" }},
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

// Retarget points the runspec at another repository and lets jobs and the signal default to its new directory; everything else is kept.
func TestRetarget(t *testing.T) {
	in := shipped(t, "# crew_jobDir:\n  #   default: /h/.crew/p/jobs", "crew_jobDir:\n    default: /x/jobs", "memory: 2g", "memory: 4g")
	out, err := Retarget(in, "/h/.crew/p/eval/code")
	if err != nil {
		t.Fatal(err)
	}
	s, err := Parse("retargeted", out, "/h/.crew/p/eval")
	if err != nil {
		t.Fatal(err)
	}
	if s.CodeRepo != "/h/.crew/p/eval/code" || s.JobDir != "/h/.crew/p/eval/jobs" || s.SignalFile != "/h/.crew/p/eval/signal" {
		t.Errorf("repo %s jobs %s signal %s", s.CodeRepo, s.JobDir, s.SignalFile)
	}
	if s.Memory != "4g" || s.Secret.File != "/h/.crew/p/secret" || s.MaxWall != "6h" {
		t.Errorf("lost settings: %+v", s)
	}
}
