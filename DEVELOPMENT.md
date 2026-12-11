# Developing crew-agent

The [README](README.md) is for users. This file explains how the plugin works and how to change it. The interface itself is [CONTRACT.md](CONTRACT.md).

## Layout

| Path | What |
|---|---|
| `.claude-plugin/plugin.json` | name and version — bumping the version is the release |
| `CONTRACT.md` | the interface: configuration, a job's input and output, the signal |
| `bin/crew` | shim: runs `bin/<os>-<arch>/crew` for this host, fetching it on the first run |
| `bin/<os>-<arch>/crew` | the binary: built by `make -C go build`, or fetched from the release of `plugin.json`'s version and checked against its `SHA256SUMS`; never committed |
| `go/` | the binary's source and unit tests |
| `agent/system.md` | the agent's system prompt, read inside the VM |
| `scripts/agent-supervisor.sh` | runs inside the VM: `claude` on the task, heartbeat, closing commit |
| `commands/spawn-agent.md` | `/crew-agent:spawn-agent` for an orchestrator's session |
| `templates/` | what `crew setup` copies to `~/.crew/<project>/` |
| `tests/evals/<name>/` | examples for `crew eval`: `task.md` runs as a real job, `check.sh` scores it |

## Build and test

Checks formatting, vets, and runs the unit tests with the race detector:

```bash
make -C go check
```

Builds both binaries into `bin/`, where the shim runs them instead of fetching:

```bash
make -C go build
```

Loads the plugin from this checkout for one Claude Code session, without installing it:

```bash
claude --plugin-dir .
```

CI (`.github/workflows/ci.yml`) runs `make check` on Linux and macOS.

## Branches and releases

- **`dev` takes every change**, as a pull request; a maintainer pushes a change that leaves the version alone directly. **`main` is what users install**, and changes only by a release pull request from `dev`.
- **`next` batches version bumps without a release.** It stays a draft pull request to `dev`; CI runs on every push, and marking it ready and merging publishes the batch as one pre-release. Before merging, bring `next` up to date with `dev` and push, so the version check reruns against the current `dev`.
- **A change to `go/` bumps `version`** in `plugin.json` in the same pull request; CI fails otherwise, because each version's binaries are built once.
- **No tag is pushed by hand.** A push to `dev` with a new version publishes the GitHub pre-release `v<version>`, with both binaries and `SHA256SUMS`, which the shim fetches. Merging the release pull request into `main` promotes it to the latest release.
- **`<owner>/crew-agent@dev`** as the marketplace installs the development channel.
- **`.github/ruleset.json`** holds `dev` and `main` to pull requests with passing checks, which repository admins bypass; a maintainer applies it once with `gh api repos/{owner}/{repo}/rulesets --input .github/ruleset.json`.

Claude Code updates installed copies only when the version changes. After an update, restart any session that spawns agents. Every job's `output.md` records the plugin version, the image and the `sbx` version.

## How a job runs

1. **`crew spawn`** checks the task and the project, then creates the sandbox with `sbx create --clone`:
   - your repository read-only, with a private clone inside on the same branch;
   - the task's directory and each `--read` directory read-only;
   - the job directory writable;
   - the plugin read-only, for the supervisor and the prompt.

   It allows the endpoint's host, registers the token's locator with the `sbx` credential proxy, starts **`crew watch`** in the background, and returns.
2. **`crew watch`** runs the supervisor in the VM with one `sbx exec`. The supervisor runs `claude`, touches `.running` every 5 s, and commits anything left as `agent: <task> run-<N>` before it exits.
3. **Back on the host**, `crew watch` writes `output.md` from the agent's result, classifies the job, fetches the clone's branches, fast-forwards yours, removes the sandbox, then writes `.done` or `.failed` and one line in the signal file.

The VM is the permission boundary: inside it `claude` runs with every permission and is never asked. The sandbox is named `agent-<project>-<YYYYMMDD>-<HHMMSS>-<N>`, from the job id.

A job that cannot be collected — the closing commit fails, the fetch fails, or the branch will not fast-forward — ends `uncollected`. Its sandbox stays while it holds unfetched work, and `crew doctor` lists it.

## crew eval

Each example runs in `~/.crew/<project>/eval/`: the project's spec, pointed at a throwaway repository there, with the plugin's prompt in place of `crew_systemPrompt`. Your own repository is never touched. The agent's `Status: PASS` is not the score: `check.sh` runs in a fresh sandbox the agent never touched, on what reached the host. A new example is a directory under `tests/evals/` with a `task.md` and a `check.sh`.

## crew warm

Creates `crew-warm-<pid>` from the pin as `crew spawn` would, runs `crew_warmUp` in the clone with `sbx exec`, stops it and saves it with `sbx template save` as `crew-<project>-<8 hex of the name>:warm-<12 hex of the pin and its image id>-<12 hex of every go.sum at HEAD>-<unix time>`. The pin's image id is its `sbx template ls --all` entry, by digest, else by repository and tag. `crew spawn` takes the newest tag with the prefix of the pin and the image it names now, `--pull never`; the go.sum part only tells `crew doctor` the snapshot is stale. `crew doctor` names the snapshot; `sbx template rm --force <it>` removes one.

## crew link

Writes `~/.local/bin/crew`, a three-line script that runs the newest installed version's `crew`. A symlink would break at the next update, because the plugin's path includes its version.

## crew setup

Each missing flag is asked, with its default:

| Flag | Default |
|---|---|
| `--repo` | the checkout you are in; a path that does not exist yet becomes an empty repository with one commit |
| `--url` | `https://api.anthropic.com` |
| `--model` | `claude-sonnet-5` |
| `--secret-file` | `~/.crew/<project>/secret` |
| `--template` | not asked; the `claude-code` image without it |

The token is asked last, at a hidden prompt, and written to the secret file at mode 0600. It is never an argument — `--token` is refused. `crew secret` replaces it later, the same way; an empty token leaves the file as it is. To script setup, pass every flag and pipe the token in:

```bash
op read op://<vault>/<item>/<field> | crew setup --project <name> --repo <path> --url <url> --model <model> --secret-file <file> --token-stdin
```

What setup writes:

- **`sbxenv.yaml`** — Docker Sandboxes' environment file plus crew's limits as `crew_*` args. Block style only. The secret is `secrets.anthropic.command: cat '<file>'`; the template's comments show the macOS keychain and 1Password alternatives. `env` holds `ANTHROPIC_BASE_URL`, `AGENT_MODEL` and Claude Code's settings: literal strings, every one visible inside the sandbox, so never a token.
- **the secret file** — the bare token, mode 0600, never inside the repository, a task directory or a `--read` directory.

## Testing without a model

Put a stand-in `claude` script in a directory, pass it with `--read`, and put that directory first on `PATH` in the spec's `env` — a literal, so the image's whole `PATH` follows it. The supervisor then runs the stand-in instead of Claude Code:

| The stand-in | Proves |
|---|---|
| prints a stream-json `result` event and commits | `.done` |
| sleeps, with `crew_maxWall: "1m"` | `timeout` |
| sleeps, then `crew cancel` | `cancelled` |
| sleeps, then `kill -9` on the monitor | `orphaned` |
| exits 1 with `"api_error_status":429` | `rate-limit` |

## Rules

- **The contract comes first.** A need that is not in `CONTRACT.md` changes the contract before any code.
- **No orchestrator in the plugin.** Nothing here names an orchestrator's commands, files or records. The agent is "the Agent" and whoever calls `crew spawn` is "the Orchestrator".
- **No secret is read or printed**, except by `crew setup` and `crew secret`, which read the token blind and write it to the secret file. Checks prove the credential proxy with a dummy value.
- **No client content.** Paths, hosts, models and projects are placeholders in every template and doc: this plugin is public.
- **Test as the user who will spawn.** `sbx` state is per user:

```bash
sudo -u <user> -i "<plugin root>/bin/crew" doctor --project <project> --probe
```
