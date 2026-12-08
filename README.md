# crew-agent

A Claude Code plugin that runs a coding agent in a Docker Sandbox microVM. The agent works on a private clone of your repository; its commits come back to your branch when the job ends. The model token stays on the host — the sandbox only ever sees a placeholder. Whatever plans the work calls `crew spawn` with a task file and reads the result from a job directory: [CONTRACT.md](CONTRACT.md) is the whole interface.

## Before you start

- **Claude Code**, signed in.
- **git**, with `user.name` and `user.email` set — the agent's commits carry them.
- **`sbx`**, Docker Sandboxes, installed, signed in and with its network policy set, as the user who will run the agent:

| | Install | Then, once |
|---|---|---|
| macOS | `brew install docker/tap/sbx` | `sbx login` and `sbx policy init balanced` |
| Linux | `curl -fsSL https://get.docker.com \| sudo REPO_ONLY=1 sh`, `sudo apt-get install -y docker-sbx`, `sudo usermod -aG kvm "$(id -un)"`, log in again | `sbx login` and `sbx policy init balanced` |

- **An Anthropic-compatible endpoint**, a model it serves, and a token for it.

## 1. Install

**1.1** Adds this repository as the `crew` marketplace, `<owner>` as in its GitHub address:

```bash
claude plugin marketplace add <owner>/crew-agent
```

**1.2** Installs the plugin:

```bash
claude plugin install crew-agent@crew
```

**1.3** Puts `crew` on your PATH, in `~/.local/bin`. Once: it keeps running the newest installed version. The first run of each version downloads its binary from this repository's release with `curl` and checks it against `SHA256SUMS`. If it says the directory is not on your PATH, add the line it prints to your shell profile and open a new terminal.

```bash
"$(ls -d ~/.claude/plugins/cache/*/crew-agent/*/ | sort -V | tail -1)bin/crew" link
```

## 2. Set up a project

**2.1** Configures the agent for one repository; a path that does not exist yet becomes an empty repository. It asks for the agent's endpoint, model, then token at a hidden prompt, and checks the result. To replace the token later, run `crew secret`.

```bash
crew setup --project myapp --repo ~/code/myapp
```

**2.2** Starts a throwaway sandbox and makes one model call through it. It must print no `MISSING`.

```bash
crew doctor --probe
```

**2.3** Runs one example as a real job on a throwaway repository — your own is never touched — and scores it in a fresh sandbox. It must end with `PASS`. `crew eval` alone lists the examples.

```bash
crew eval sandbox-report
```

With one project under `~/.crew/`, `--project` is optional everywhere.

## 3. Run a task

**3.1** Writes a task. Its `Type:` line is one of `feature`, `refactor`, `bugfix`, `investigation`.

```bash
printf 'Type: feature\n\nAdd a README.md with one line: hello.\n' > ~/task-001.md
```

**3.2** Runs it as attempt `001`. It prints the job directory and returns; the agent works in the background.

```bash
crew spawn --task ~/task-001.md 001
```

**3.3** When the job ends, its directory holds `.done` or `.failed`, the agent's report in `output.md`, and the agent's commits are on your branch:

```bash
cat ~/.crew/myapp/jobs/*/*-task-001-run-001/output.md
```

Stop a running job with `crew cancel <job directory>`. Inside Claude Code, `/crew-agent:spawn-agent` does 3.2 for you.

## Update and remove

Updates the plugin; `crew` follows on its own:

```bash
claude plugin update crew-agent@crew
```

Removes a project and everything it wrote:

```bash
rm -rf ~/.crew/myapp
```

## More

- [CONTRACT.md](CONTRACT.md) — configuration, a job's input and output, guarantees.
- [DEVELOPMENT.md](DEVELOPMENT.md) — how a job runs, `crew setup` in detail, versions, and how to change the plugin.
- Go projects: `crew setup --template <a Go image>`, allow the Go module hosts with `sbx policy allow network "proxy.golang.org:443,sum.golang.org:443,storage.googleapis.com:443,vuln.go.dev:443"`, and check with `crew eval go-build-env`.
