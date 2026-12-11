# crew-agent

A Claude Code plugin that runs a coding agent in a Docker Sandbox microVM. The agent works on a private clone of your repository; its commits come back to your branch when the job ends. The model token stays on the host — the sandbox only ever sees a placeholder. Whatever plans the work calls `crew spawn` with a task file and reads the result from a job directory: [CONTRACT.md](CONTRACT.md) is the whole interface.

## Why

- **Security** — the model token stays on the host; the agent sees a placeholder and holds no git credential. Network is your `sbx` policy plus the endpoint, and a project's own network kit when its spec lists one.
- **Isolation** — each job is a microVM on a private clone: full autonomy, no prompts, for short tasks or long ones where mistakes are cheap. Only its commits reach your branch.
- **Distribution** — the agent's tools come from a prebuilt image; pin it by digest in the spec and every host runs the same.
- **Nothing lost** — whatever the agent left uncommitted is committed before the sandbox goes.
- **Bounded** — turns, wall time and idle time are capped; a hung agent is stopped rather than burning your allowance.
- **Any model** — any Anthropic-compatible endpoint: a local or open-weight model, at the cost you choose.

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

**2.4** Optional: fills a snapshot's dependency, build and lint caches on your branch, so each task starts warm instead of downloading and building from nothing. Go by default; `crew_warmUp` in the spec sets another command. Run it again when `crew doctor` says the snapshot is stale; 5.2 explains it.

```bash
crew warm
```

With one project under `~/.crew/`, `--project` is optional everywhere. Section 5 explains the spec 2.1 writes.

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

## 4. Update and remove

**4.1** Updates the plugin; `crew` follows on its own:

```bash
claude plugin update crew-agent@crew
```

**4.2** Removes a project and everything it wrote; its warm snapshot stays in `sbx` until 5.2 removes it:

```bash
rm -rf ~/.crew/myapp
```

## 5. The agent's spec

2.1 writes `~/.crew/myapp/sbxenv.yaml`. It is Docker Sandboxes' own environment file, so `sbx env plan ~/.crew/myapp` validates it; crew reads the keys [CONTRACT.md](CONTRACT.md) lists. Edit it to pin an image, size the VM, change a limit or add a variable, then run `crew doctor`.

```yaml
schemaVersion: "1"
agent: claude

workspace:
  path: <absolute path to the code repo>  # cloned into the sandbox; the agent never writes it
  clone: true

sandboxOptions:
  memory: 2g
  # cpus: 4
  # template: docker.io/docker/sandbox-templates:claude-code

secrets:
  anthropic:
    command: cat '<secret file>'          # read on the host; the sandbox sees a placeholder

env:                                      # literal strings, visible inside the sandbox: never a token
  ANTHROPIC_BASE_URL: "https://<endpoint-host>/<anthropic-compatible-base>"
  AGENT_MODEL: "<model-name>"
  API_TIMEOUT_MS: "1200000"
  CLAUDE_CODE_ATTRIBUTION_HEADER: "0"
  CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC: "1"
  CLAUDE_CODE_MAX_OUTPUT_TOKENS: "65535"
  DISABLE_ERROR_REPORTING: "1"
  DISABLE_FEEDBACK_COMMAND: "1"
  DISABLE_TELEMETRY: "1"

args:                                     # crew's own limits
  crew_maxTurns:
    default: "300"
  crew_maxWall:
    default: "6h"                         # then the job stops: timeout
  crew_maxIdle:
    default: "30m"                        # no agent output this long: stalled
```

To give the agent your own prompt, add `crew_systemPrompt` to `args`: a host file in a directory of its own, outside the code repository — the sandbox reads that whole directory; it then defines the task file and the output. `CREW_HOME` moves `~/.crew`.

### 5.1 The project's network

The global network policy is `sbx`'s own, kept per host user in `sbx`'s state, not in a file: `sbx policy init balanced` sets it, `sbx policy ls` shows it, `sbx policy allow network …` and `sbx policy deny network …` change it, and every sandbox of that user gets it. crew adds one rule to each job's sandbox: the endpoint's host and port.

A project opens or closes hosts on top of it with a kit: a directory of its own beside the spec, any name, such as `network/`, holding only a copy of the plugin's `templates/network.yaml`, any file name. List the directory under `kits`; a relative path resolves against the spec's directory.

```yaml
kits:
  - ./network                             # ~/.crew/myapp/network/
```

```yaml
# syntax=docker/sandbox-kit:3
# ~/.crew/myapp/network/network.yaml
schemaVersion: "3"
kind: mixin
displayName: project network
capabilities:
  - type: com.docker.sandbox/network-policy@1
    config:
      runtime:
        allow:                            # opens a host the global policy denies
          - vuln.go.dev
        deny:                             # closes a host it allows; wins over every allow
          - api.anthropic.com
```

Every host the kit does not name follows the global policy. `sbx` takes a kit's directory whole, so crew refuses a kit that holds the project's directory or the secret file, `- .` among them. `crew doctor` validates each kit.

### 5.2 Warm snapshots and cached templates

`sbx` keeps every template it has pulled in its own image store, per host user, and reuses it: the pin is downloaded once, then each sandbox starts from the local copy. What starts empty in every sandbox is the project's own caches — modules, build and lint — so a task first downloads and builds what the last one already had.

`crew warm` (2.4) fills them once: a sandbox from the pin, with the spec's kits and environment, on a clone of your branch, runs `crew_warmUp` without the agent — Go's by default: module download, build, the tests compiled but never run, vet and the linters, whose findings never fail it. The sandbox is saved as a template, `crew-myapp-<hash>:warm-…`, and removed. `crew spawn` then starts each job from the newest snapshot made from the current pin and the image it names, and the job's footer says so; without one, from the pin.

- **Stale:** a `go.sum` committed since only makes it stale; spawn still starts from it, `crew doctor` warns, and `crew warm` again replaces it.
- **Unused:** a changed pin, or its tag pulled again to a new image, leaves it unused; `crew doctor` warns.
- **Broken:** a snapshot that fails to start where the pin starts is removed, and the job runs from the pin.
- `crew warm` holds the project's lock and refuses while a job runs; each run saves a new tag and removes the older ones.

`sbx template ls` lists the templates. Besides the pin and the snapshots, `sbx` keeps a `sandbox-kit-assembled` image for each template-and-kit combination and a `sbx-kit-src` image for each kit. `sbx template rm --force <repository>:<tag>` removes one; `crew doctor` names the snapshot. Plain `sbx template prune` leaves those kit images and deletes a pin pulled by digest, which the next sandbox then downloads again.

## 6. More

- [CONTRACT.md](CONTRACT.md) — configuration, a job's input and output, guarantees.
- [DEVELOPMENT.md](DEVELOPMENT.md) — how a job runs, `crew setup` in detail, versions, and how to change the plugin.
- Go projects: `crew setup --template <a Go image>`, allow the Go module hosts with `sbx policy allow network "proxy.golang.org:443,sum.golang.org:443,storage.googleapis.com:443,vuln.go.dev:443"` — or for one project in its network kit — and check with `crew eval go-build-env`.
