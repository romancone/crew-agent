#!/usr/bin/env bash
# runs inside the sandbox, cwd = the clone; watch_agent execs it as <job> <task-file> <N> [<dir>]... with AGENT_MODEL, AGENT_MAX_TURNS, AGENT_SYSTEM_PROMPT set

set -uo pipefail
JOB="$1"; TASK_FILE="$2"; N="$3"; shift 3
TASK="$(basename "${TASK_FILE}" .md)"

ADD=()
for d in "$@"; do ADD+=(--add-dir "${d}"); done
claude --bare --model "${AGENT_MODEL}" \
  -p "Task file: ${TASK_FILE}. Attempt: ${N}." \
  --system-prompt-file "${AGENT_SYSTEM_PROMPT}" \
  --output-format stream-json --verbose \
  --dangerously-skip-permissions \
  ${ADD[@]+"${ADD[@]}"} \
  --max-turns "${AGENT_MAX_TURNS}" \
  > "${JOB}/trace.jsonl" 2>> "${JOB}/error.log" < /dev/null &
PID=$!
# TERM goes to claude, KILL after 30 s, so the closing commit always runs
trap 'kill -TERM "${PID}" 2>/dev/null; for i in $(seq 1 30); do kill -0 "${PID}" 2>/dev/null || break; sleep 1; done; kill -KILL "${PID}" 2>/dev/null' TERM INT

# heartbeat for the host; the tick is also the exit latency
while kill -0 "${PID}" 2>/dev/null; do
  sleep 5 & wait $!
  touch "${JOB}/.running" 2>/dev/null
done
wait "${PID}"; RC=$?

# exit 70 = closing commit failed; the host keeps the sandbox
if [[ -n "$(git status --porcelain)" ]]; then
  git add -A && git commit -q -m "agent: ${TASK} run-${N}" || { printf 'closing commit failed\n' >> "${JOB}/error.log"; RC=70; }
fi
exit "${RC}"
