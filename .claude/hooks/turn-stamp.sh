#!/bin/bash
# Stop hook: show the date and time, plus how many tokens of context the
# session is using, at the end of every turn. The count comes from the last
# main-thread API response in the transcript: input (uncached + cache write +
# cache read) plus that response's output, which is what the next turn resends.
# A copy of this hook installed in ~/.claude/hooks runs in every project.
# This project copy stands down then, so the hook does not fire twice.
here=$(cd "$(dirname "$0")" && pwd)
[ "$here" != "$HOME/.claude/hooks" ] && [ -x "$HOME/.claude/hooks/$(basename "$0")" ] && exit 0
command -v jq >/dev/null 2>&1 || exit 0
input=$(cat)
now=$(date '+%a %Y-%m-%d %H:%M:%S %Z')
tp=$(jq -r '.transcript_path // empty' <<<"$input")
ctx=""
if [ -n "$tp" ] && [ -f "$tp" ]; then
  ctx=$(tac "$tp" | jq -r 'try (select(.type == "assistant" and (.isSidechain | not) and .message.usage)
      | .message.usage
      | (.input_tokens // 0) + (.cache_creation_input_tokens // 0)
        + (.cache_read_input_tokens // 0) + (.output_tokens // 0)) catch empty' 2>/dev/null | head -1)
fi
if [ -n "$ctx" ]; then
  msg="$now · context $(numfmt --grouping "$ctx" 2>/dev/null || echo "$ctx") tokens"
else
  msg="$now"
fi
jq -cn --arg m "$msg" '{systemMessage: $m}'
