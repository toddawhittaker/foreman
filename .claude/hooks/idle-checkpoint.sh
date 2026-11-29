#!/bin/bash
# Idle checkpoint. The prompt cache goes cold after an hour, so if the session
# sits idle for 50 minutes, wake Claude once to write its resume point into the
# project's HANDOFF.md. One save per idle stretch: it does not re-arm until the
# user sends another prompt, so it cannot keep the cache warm by itself.
#
#   idle-checkpoint.sh arm     Stop hook (asyncRewake): wait 50 min, then wake
#   idle-checkpoint.sh disarm  UserPromptSubmit hook: cancel the wait, re-enable
set -u
# A copy of this hook installed in ~/.claude/hooks runs in every project.
# This project copy stands down then, so the hook does not fire twice.
here=$(cd "$(dirname "$0")" && pwd)
[ "$here" != "$HOME/.claude/hooks" ] && [ -x "$HOME/.claude/hooks/$(basename "$0")" ] && exit 0
command -v jq >/dev/null 2>&1 || exit 0
# Keep IDLE under the arm hook's timeout in settings.json (3500 seconds).
IDLE=${CHECKPOINT_IDLE:-$((50 * 60))}
STATE_DIR="${CHECKPOINT_STATE:-$HOME/.claude/hooks/state}"
mkdir -p "$STATE_DIR"

input=$(cat)
sid=$(jq -r '.session_id // empty' <<<"$input")
[ -n "$sid" ] || exit 0
pidfile="$STATE_DIR/$sid.pid"
saved="$STATE_DIR/$sid.saved"

cancel() {
  [ -f "$pidfile" ] && kill "$(cat "$pidfile")" 2>/dev/null
  rm -f "$pidfile"
}

case "${1:-}" in
  disarm)
    # Claude Code delivers this hook's own wake-up (and other background
    # events) as a prompt starting with <task-notification>. That is not the
    # user coming back, so leave the saved marker alone, or the save turn's
    # Stop would arm again and the checkpoint would repeat every 50 minutes.
    case "$(jq -r '.prompt // empty' <<<"$input")" in
      "<task-notification>"*) exit 0 ;;
    esac
    cancel
    rm -f "$saved"
    ;;
  arm)
    # Never act inside a subagent: the input names an agent, or its transcript lives under subagents/.
    [ -n "$(jq -r '.agent_id // empty' <<<"$input")" ] && exit 0
    case "$(jq -r '.transcript_path // empty' <<<"$input")" in */subagents/*) exit 0 ;; esac
    # Already saved this idle stretch: this Stop is the save turn finishing.
    [ -f "$saved" ] && exit 0
    cancel
    find "$STATE_DIR" -type f -mtime +7 -delete 2>/dev/null
    sleep "$IDLE" &
    echo $! >"$pidfile"
    wait $! || exit 0          # killed by disarm: the user came back
    rm -f "$pidfile"
    touch "$saved"
    handoff="${CLAUDE_PROJECT_DIR:-$PWD}/HANDOFF.md"
    echo "Idle for $((IDLE / 60)) minutes; the prompt cache may expire soon. If work is unfinished, rewrite the \"Resume point\" section at the top of $handoff so a new session can pick it up: what is in progress, what was decided and why, what is left, and the exact next step. Create the file if it is missing, with a first line \"Branch: <current branch>\", and leave its \"Log\" section alone. Use one tool call. Do not save task status to memory. If nothing is unfinished, write nothing. Then stop, ending your reply with one line that says whether the handoff file was updated. Do not start any other work." >&2
    exit 2
    ;;
esac
exit 0
