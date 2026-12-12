// crew — the crew-agent plugin's one binary: link, setup, secret, doctor, eval, warm, spawn, cancel, watch.
package main

import (
	"fmt"
	"os"

	"crew-agent/internal/agent"
	"crew-agent/internal/doctor"
	"crew-agent/internal/eval"
	"crew-agent/internal/link"
	"crew-agent/internal/plugin"
	"crew-agent/internal/project"
	"crew-agent/internal/setup"
)

const usage = `Usage: crew link [<dir>]                                put crew on PATH: <dir>/crew, ~/.local/bin by default
       crew setup [--project <name>] [--repo <path>] [--url <base-url>] [--model <name>] [--secret-file <path>] [--template <image>] [--token-stdin]
       crew secret [--project <name>] [--token-stdin]   replace the agent's token in the project's secret file
       crew doctor [--project <name>] [--probe]
       crew eval [--project <name>] <example>     one example from tests/evals/ as a real job, scored in a fresh sandbox
       crew warm [--project <name>]               fill a snapshot's caches on the repository's branch; crew spawn starts from it
       crew spawn [--project <name>] --task <file> [--read <dir>]... <N>
       crew cancel [--project <name>] <job-dir>
The token is never an argument: --token-stdin reads it from stdin, otherwise setup and secret ask for it at a hidden prompt.`

// flags are the options every subcommand shares; rest is what is left in order.
type flags struct {
	project, repo, url, model, secretFile, template, task, cancel, prompt string
	probe, tokenStdin                                                     bool
	reads, rest                                                           []string
}

func die(code int, f string, a ...any) {
	fmt.Fprintf(os.Stderr, f+"\n", a...)
	os.Exit(code)
}

func parse(cmd string, args []string) flags {
	var f flags
	need := func(i int) string {
		if i+1 >= len(args) {
			die(2, "%s", usage)
		}
		return args[i+1]
	}
	for i := 0; i < len(args); i++ {
		switch a := args[i]; a {
		case "--project":
			f.project = need(i)
			i++
		case "--probe":
			f.probe = true
		case "--repo":
			f.repo = need(i)
			i++
		case "--url":
			f.url = need(i)
			i++
		case "--model":
			f.model = need(i)
			i++
		case "--secret-file":
			f.secretFile = need(i)
			i++
		case "--template":
			f.template = need(i)
			i++
		case "--task":
			f.task = need(i)
			i++
		case "--cancel":
			f.cancel = need(i)
			i++
		case "--read":
			f.reads = append(f.reads, need(i))
			i++
		case "--prompt":
			f.prompt = need(i)
			i++
		case "--token-stdin":
			f.tokenStdin = true
		case "--token":
			die(2, "ERROR: the token is never an argument — it lands in shell history and ps; use --token-stdin or the hidden prompt")
		default:
			if len(a) > 8 && a[:8] == "--token=" {
				die(2, "ERROR: the token is never an argument — it lands in shell history and ps; use --token-stdin or the hidden prompt")
			}
			if a != "" && a[0] == '-' && cmd != "eval" {
				die(2, "%s", usage)
			}
			f.rest = append(f.rest, a)
		}
	}
	return f
}

func root() string {
	r, err := plugin.Root()
	if err != nil {
		die(2, "ERROR: %v", err)
	}
	return r
}

func resolve(name string) string {
	p, err := project.Resolve(name)
	if err != nil {
		die(2, "ERROR: %v", err)
	}
	return p
}

func main() {
	if len(os.Args) < 2 {
		die(2, "%s", usage)
	}
	// as the bash did: an orchestrator's session may run with a thin PATH
	os.Setenv("PATH", "/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin:"+os.Getenv("PATH"))
	cmd := os.Args[1]
	f := parse(cmd, os.Args[2:])
	switch cmd {
	case "-h", "--help", "help":
		fmt.Println(usage)
	case "link":
		dir := ""
		if len(f.rest) > 1 {
			die(2, "%s", usage)
		} else if len(f.rest) == 1 {
			dir = f.rest[0]
		}
		if err := link.Run(root(), dir, os.Stdout); err != nil {
			die(1, "ERROR: %v", err)
		}
	case "doctor":
		os.Exit(doctor.Run(doctor.Options{Project: resolve(f.project), Probe: f.probe, Root: root()}).Code())
	case "setup", "secret":
		o := setup.Options{Project: f.project, Repo: f.repo, URL: f.url, Model: f.model, SecretFile: f.secretFile,
			Template: f.template, TokenStdin: f.tokenStdin, Root: root()}
		run := setup.Run
		if cmd == "secret" {
			run = setup.Secret
		}
		err := run(o)
		if e, ok := err.(*setup.ExitError); ok {
			die(e.Code, "%s", e.Msg)
		} else if err != nil {
			die(1, "ERROR: %v", err)
		}
	case "spawn":
		if f.cancel != "" {
			cancel(f.project, f.cancel)
			return
		}
		n := ""
		if len(f.rest) > 0 {
			n = f.rest[len(f.rest)-1]
		}
		self, _ := os.Executable()
		j, err := agent.Spawn(agent.SpawnOptions{Project: f.project, Task: f.task, Reads: f.reads, N: n, Root: root(), Self: self})
		exitOn(err)
		fmt.Println(j.Dir)
		fmt.Println(j.Sandbox)
	case "cancel":
		if len(f.rest) != 1 {
			die(2, "%s", usage)
		}
		cancel(f.project, f.rest[0])
	case "watch":
		dir := ""
		if len(f.rest) > 0 {
			dir = f.rest[len(f.rest)-1]
		}
		exitOn(agent.Watch(agent.WatchOptions{Project: f.project, Task: f.task, Reads: f.reads, Prompt: f.prompt, Dir: dir, Root: root()}))
	case "warm":
		if len(f.rest) != 0 {
			die(2, "%s", usage)
		}
		_, err := agent.Warm(agent.WarmOptions{Project: f.project})
		exitOn(err)
	case "eval":
		names := f.rest
		self, _ := os.Executable()
		os.Exit(eval.Run(eval.Options{Project: f.project, Names: names, Root: root(), Self: self}))
	default:
		die(2, "%s", usage)
	}
}

func cancel(projectName, dir string) {
	msg, err := agent.Cancel(projectName, dir, os.Stderr)
	exitOn(err)
	fmt.Println(msg)
}

func exitOn(err error) {
	if err == nil {
		return
	}
	if r, ok := err.(*agent.Refused); ok {
		die(2, "%s", r.Msg)
	}
	die(1, "ERROR: %v", err)
}
