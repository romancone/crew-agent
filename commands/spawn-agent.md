---
description: Start one agent job in a Docker Sandbox for a task file; returns at once
---

# Spawn Agent

Start one agent job in a Docker Sandbox for a task. Returns immediately; the Orchestrator is not blocked.

Contract: `CONTRACT.md` in this plugin — what a job takes, what it produces, how its commits reach the host.

## Steps

1. The task file is written to the schema in `CONTRACT.md` § 2 — a `Type:` line, optional `Skill:` paths inside a `--read` directory, the body — and complete: the agent reads nothing else unless the file or a `--read` directory gives it
2. `CODE_REPO` is checked out on the branch the task targets — the sandbox clones what is checked out
3. Attempt number N = one more than the highest `run-<N>` for this task under `JOB_DIR`, starting at `001`
4. Run:

```bash
"${CLAUDE_PLUGIN_ROOT}/bin/crew" spawn --task <task-file> [--read <dir>]... <N>
```

Example: `"${CLAUDE_PLUGIN_ROOT}/bin/crew" spawn --task /path/to/tasks/task-001-002-01.md --read /path/to/skills 001`

It prints the job directory and the sandbox name, then exits. A non-zero exit means nothing was started; the message names the cause. The project is `$PROJECT` from the environment, or the only directory under `~/.crew/`; pass `--project <name>` when neither applies.

## After spawning

Wait for the job directory to appear as a line in `SIGNAL_FILE`, then read `<job>/output.md`, status field first; `.failed` with `error.log`'s `classification:` line when there is no usable output. The agent's commits are already on the local branch, including a closing `agent: <task> run-<N>` commit for anything it left uncommitted. One job runs at a time.

## Cancel

```bash
"${CLAUDE_PLUGIN_ROOT}/bin/crew" cancel <job-dir>
```

Stops the job, keeps its commits, marks it `.failed` with `classification: cancelled`. A job left behind by a dead monitor needs nothing: the next `crew spawn` reconciles it as `orphaned`.
