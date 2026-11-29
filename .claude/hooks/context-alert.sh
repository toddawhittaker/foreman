#!/bin/sh
# UserPromptSubmit hook: show the user one line once the main conversation's
# context passes the threshold. The count is the one turn-stamp.sh prints:
# the last main-thread response's input plus its output. It tells the model nothing. When to start a
# new session is the user's call, and an instruction repeated on every prompt
# pushes a long session to wind down.
# A copy of this hook installed in ~/.claude/hooks runs in every project.
# This project copy stands down then, so the hook does not fire twice.
here=$(cd "$(dirname "$0")" && pwd)
[ "$here" != "$HOME/.claude/hooks" ] && [ -x "$HOME/.claude/hooks/$(basename "$0")" ] && exit 0
command -v jq >/dev/null 2>&1 || exit 0
threshold=${CONTEXT_ALERT_TOKENS:-256000}
input=$(cat)
# Never act inside a subagent: the input names an agent, or its transcript lives under subagents/.
[ -n "$(printf '%s' "$input" | jq -r '.agent_id // empty' 2>/dev/null)" ] && exit 0
transcript=$(printf '%s' "$input" | jq -r '.transcript_path // empty')
case "$transcript" in */subagents/*) exit 0 ;; esac
# Only prompts the user typed: agent reports and background notifications
# arrive as prompts too, and nobody is there to read the line.
prompt=$(printf '%s' "$input" | jq -r '.prompt // empty' 2>/dev/null | sed 's/^[[:space:]]*//' | head -c 40)
case "$prompt" in "<agent-message"*|"<task-notification"*|"[SYSTEM NOTIFICATION"*) exit 0 ;; esac
[ -n "$transcript" ] && [ -r "$transcript" ] || exit 0
used=$(tac "$transcript" | jq -r 'select(.type=="assistant" and .message.usage != null and (.isSidechain|not)) | .message.usage | (.input_tokens // 0) + (.cache_read_input_tokens // 0) + (.cache_creation_input_tokens // 0) + (.output_tokens // 0)' 2>/dev/null | head -n 1)
[ -n "$used" ] && [ "$used" -ge "$threshold" ] || exit 0
jq -cn --arg k "$((used / 1000))" --arg t "$((threshold / 1000))" \
  '{systemMessage: "Context is at about \($k)k tokens, past the \($t)k alert threshold. Every request now re-reads all of it."}'
