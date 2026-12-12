# crew-agent — public contract

The plugin runs one implementation task at a time in a Docker Sandbox and reports the result. It knows nothing about how the Orchestrator organises its work: no repository layout, no dashboard, no record lifecycle, no retry policy. Everything crosses the boundary in three forms — configuration, per-job inputs, and job results — all under `~/.crew/<project>/` of the user who spawns, except the inputs, which the Orchestrator names at spawn time.

## 1. Configuration

One file, `~/.crew/<project>/sbxenv.yaml`, read by `crew` — Docker Sandboxes' own environment file, so `sbx env plan ~/.crew/<project>` validates it. Nothing else on the host is read but the kits it names. crew reads the keys below; it accepts the others and ignores them. `CREW_HOME`, when set, replaces `~/.crew` in every path of this contract; change it only with no job running or orphaned and no sandbox kept for recovery, since jobs are found under the root they started in.

| Key | Required | Optional, with defaults |
|---|---|---|
| `workspace.path` | the repository the agent works on (`CODE_REPO` below) | |
| `secrets.<name>` | exactly one: `command` as `cat '<file>'` (a file holding the raw token) or `/usr/bin/security find-generic-password -s <service> -a <account> -w` (a macOS generic-password item), or `ref` (a 1Password `op://` reference) | |
| `env` | `ANTHROPIC_BASE_URL`, `AGENT_MODEL` — literal strings, passed into the sandbox verbatim; never `ANTHROPIC_AUTH_TOKEN` or `ANTHROPIC_API_KEY` | any other variable, such as `CLAUDE_CODE_*` and `API_TIMEOUT_MS` |
| `sandboxOptions` | | `template` (image id or tag; default the `claude-code` sandbox image), `memory` (`<n>m\|g`, 2g) and `cpus` (default every host CPU) — the VM's size |
| `kits` | | kit references, one string each, passed to `sbx create` as `--kit`: an explicit relative path (`.`, `./…`, `../…`) resolved against the spec's directory, anything else as written. A directory of its own, such as `- ./network` for `~/.crew/<project>/network/`, is a kit: its `network.yaml` (the plugin's `templates/network.yaml`) is the project's network on top of the global `sbx` policy — `allow` opens a host, `deny` closes one and wins over every allow. `sbx` takes a kit's directory whole, so one that holds the project's directory or the secret file is refused |
| `args.<name>.default` | | crew's own: `crew_maxTurns` (300), `crew_maxWall` (`MAX_WALL` below, 6h), `crew_maxIdle` (30m), `crew_jobDir` (`~/.crew/<project>/jobs`), `crew_signalFile` (`SIGNAL_FILE` below, `~/.crew/<project>/signal`), `crew_systemPrompt` (the agent's system prompt: a host file in a directory of its own, outside `CODE_REPO` — that whole directory is mounted read-only; default the plugin's `agent/system.md`), `crew_warmUp` (`crew warm`'s command in `CODE_REPO`, in bash; default Go's module, build, vet and test caches, then `golangci-lint` and `staticcheck`'s) |

`sandboxOptions.template` is a pin, not a choice: the image must derive from Docker's `claude-code` sandbox template — user `agent`, `claude`, `git`, `jq` present. `crew doctor --probe` checks that inside the image it is given; any other image voids §7.

`crew warm` makes the project's warm snapshot, `crew-<project>-<hash>:warm-<pin and image>-<go.sum files>-<time>`, on this host for this user: a sandbox from the pin, on a clone of `CODE_REPO`'s branch, with the spec's environment, kits and size, runs `crew_warmUp` without the agent and is saved under a new tag; the project's other snapshots are removed. It never ran the agent and holds no secret. It holds the project lock while it runs, so `crew spawn` refuses meanwhile, and refuses itself while a job runs. `crew spawn` starts a job's sandbox from the newest snapshot made from the current pin while the pin names the same image, and names it in `output.md`'s footer; without one, from the pin. A snapshot that fails to start where the pin starts is removed, and `crew spawn` says so on stderr. A `go.sum` committed since only makes the snapshot stale, and `crew doctor` says so; the pin's tag pulled again leaves it unused.

Known without configuration: the host user is whoever runs `crew spawn` (sbx state — login, image, secrets, policy — is per user); the sandbox user is `agent`, from the image; the endpoint host is the host part of `ANTHROPIC_BASE_URL`; the three `ANTHROPIC_DEFAULT_*_MODEL` tiers are `AGENT_MODEL` unless `env` gives them a value; the commit identity is the host user's git identity for `CODE_REPO` (`user.name` and `user.email` as `git config` resolves them there — the clone in the sandbox has none of its own).

Project resolution, for every executable: `--project <name>`, else `$PROJECT` from the environment, else the only directory under `~/.crew/`; two or more directories and none named is an error.

## 2. A job — input

```text
crew spawn [--project <name>] --task <file> [--read <dir>]... <N>
```

- `--task <file>` — the instruction, in the schema below. Its directory is mounted read-only into the sandbox at its own host path, so paths inside it resolve unchanged.
- `--read <dir>` — a directory the agent may read, mounted read-only at its host path. Repeatable. This is how the Orchestrator supplies reference material — skill files, documentation — wherever it keeps them.
- `<N>` — the attempt number, three digits. The plugin does not count attempts; the Orchestrator does.
- `CODE_REPO` must be a git checkout on the branch the task targets — the main working tree, not a linked `git worktree`, which `sbx --clone` refuses. The sandbox works on a private clone of that checkout; uncommitted host changes are not in it.

The job id is `<YYYYMMDD>/<HHMMSS>-<task>-run-<N>`, the spawn time in **UTC**, where `<task>` is the instruction's basename without `.md`. Every timestamp the plugin writes — job ids, the `Date:` line, the footer — is UTC; nothing is in host local time. `crew spawn` prints the job directory and the sandbox name, then exits; the job runs on. A non-zero exit means nothing was started, and the message names the cause.

### Task file schema

The agent reads the task file first and follows it. The plugin's prompt fixes the parts below and the output schema; everything else in the file is the Orchestrator's to write. With `crew_systemPrompt` the prompt is the Orchestrator's too: it defines the task file and `output.md`, and `crew spawn` no longer requires `Type:`; a final response under 50 characters is still `empty-content`.

- `Type:` — required, one of `feature`, `refactor`, `bugfix`, `investigation`. The first three change code and are validated by tests; `investigation` changes nothing and reports findings.
- `Skill:` — optional, absolute paths to files the agent reads before working, each inside a `--read` directory. A skill file may hold a `## Task gates` section: fenced `bash` commands the agent runs after its tests, each of which must exit 0 with no output before it may report `PASS`.
- The body — what to do, which files, what "done" means. The agent runs the project's tests before and after its change and its linter after; how to run them is the body's or the skill file's to say.

Reading order: the task file, then `docs/README.md` in `CODE_REPO` if it exists, then the skill files the task names, then the docs the task needs.

### Output schema

`output.md` is the agent's final response and nothing else. For `feature`, `refactor`, `bugfix`:

```text
Task:     <task>
Date:     YYYY-MM-DD HH:MM:SS UTC
Attempt:  <N>
Status:   PASS | FAIL
Type:     feature | refactor | bugfix
Tests before: N passed, N failed
Tests after:  N passed, N failed
Linter:   PASS | FAIL
Files changed:
- <file>
Notes: <brief>
```

For `investigation`:

```text
Task:     <task>
Date:     YYYY-MM-DD HH:MM:SS UTC
Attempt:  <N>
Status:   PASS | FAIL
Type:     investigation
Findings: <observed behaviour>
Hypothesis: <likely root cause>
Commands run:
- <command>: <output summary>
Files read:
- <file>
```

`FAIL` is the agent's own verdict — a failing test, a failing gate, a blocker it could not clear after two identical attempts — and it names what blocked. A `FAIL` is still a `.done` job: the agent finished and reported.

## 3. A job — output

`<job>` = `${JOB_DIR}/<YYYYMMDD>/<HHMMSS>-<task>-run-<N>/`

| File | When | Holds |
|---|---|---|
| `.running` | while the job runs | the host monitor's PID; mtime advances every 5 s while the agent is alive |
| `output.md` | on completion | the agent's final response in the schema above, then a run-metrics footer: start and end in UTC, turns, tokens, exec time, plugin version, `TEMPLATE` as given and the warm snapshot the sandbox started from, `sbx` version |
| `error.log` | always | the agent's stderr; on a failure the monitor appends one `classification: <kind>` line |
| `trace.jsonl` | always | the full stream-json trace |
| `.done` or `.failed` | at the end, exactly one | `.done`: the agent exited 0 with a non-empty `output.md`; `.failed`: anything else |

Classifications the monitor writes, each reported the moment it is known: `infra-error` (connection dropped, timed out, reset), `rate-limit` (the model endpoint returned 429 or equivalent), `timeout` (`MAX_WALL` reached — the sandbox is stopped), `max-turns` (`MAX_TURNS` reached before the agent reported), `stalled` (no trace output for `MAX_IDLE` — the sandbox is stopped; set it above the longest single command a task runs), `cancelled` (§5), `orphaned` (§5), `uncollected` (§6 — the agent finished but its commits are not on the local branch), `no-result-event`, `api-error`, `empty-content` (a final response under 50 characters).

The plugin never sleeps, counts or retries. Whether a `rate-limit` is retried, when, and how many times in a row before a human is asked, is the Orchestrator's policy applied on the Orchestrator's clock.

## 4. Completion signal

One line appended to `SIGNAL_FILE` — the job directory path — after the job's files are complete and its commits fetched. That line is the whole signal: how the Orchestrator notices it (polling, a file watch, a session hook) is the Orchestrator's, and so is everything the plugin does not do — there are no notifications, no session injection, no records. A condition that needs a human is a `.failed` job with its classification.

## 5. Cancel and reconcile

```text
crew cancel <job>
```

Stops the running job: `TERM` to the agent inside the sandbox, its commits fetched (§6), the sandbox removed, `.failed` with `classification: cancelled`, the signal line written. Idempotent on a job already finished.

Every `crew spawn`, `crew cancel` and `crew warm` reconciles before it does anything else: a `.running` whose PID is not a live `crew spawn` or `crew watch` process — a dead monitor, or a host reboot that handed the PID to something else — becomes `.failed` with `classification: orphaned`, its sandbox is removed if it still exists, and the signal line is written. `crew doctor` reports the same condition without acting on it. No orchestrator needs its own reaper, and a stale `.running` never blocks the next job.

## 6. Code

The agent works on the checked-out branch inside its private clone and never pushes: the clone's `origin` is the host repository mounted read-only, and no credential of any kind exists in the sandbox. It commits as it goes; **whatever is left uncommitted when the job ends is committed by the plugin** as `agent: <task> run-<N>` before the job is marked — nothing the agent wrote is ever lost to sandbox removal. The monitor then fetches every branch of the clone into `refs/sandboxes/<sandbox>/` in `CODE_REPO` and fast-forwards the local branch, before the sandbox is removed, because removal discards them. When that chain breaks — the closing commit fails, the fetch fails, the branch cannot be fast-forwarded (including a host working tree with uncommitted changes) — the job is `.failed` with `classification: uncollected`, `error.log` names where the commits are, and a sandbox that still holds unfetched work is kept for a human; `crew doctor` lists such sandboxes. Pushing is the Orchestrator's, with the host's credentials, when it accepts the job; so is squashing the plugin's closing commit.

## 7. Guarantees

- Nothing inside the sandbox can write the host's `CODE_REPO`, the task file, or any `--read` directory; it can read all of them. The agent's commits reach `CODE_REPO` only through the monitor's fast-forward (§6), and they are untrusted content — including repository configuration such as `.claude/`, hooks or `CLAUDE.md` — until the Orchestrator reviews them.
- The model credential is never in the sandbox, in the spec's `env`, in a job file, or in any output of this plugin.
- Every job ends with exactly one of `.done` or `.failed`, and every `.failed` carries a classification. There is no fourth state to infer.
- Every change the agent made is a commit on the local branch by the time the signal line is written.
- The sandbox is removed after its commits are fetched and its files are in the job directory; nothing of a finished job lives in `sbx` state except a sandbox kept under `uncollected`, which `error.log` and `crew doctor` both name.
- Two jobs never run at once for one project; a second `crew spawn` while a live `.running` exists refuses. `crew spawn` calls for one project come from one Orchestrator, one at a time; the lock recovers from a crashed spawn, not from concurrent spawners.
