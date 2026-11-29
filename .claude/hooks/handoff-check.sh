#!/bin/sh
# SessionStart hook: show the user one line when HANDOFF.md looks finished.
# The handoff names its branch on a "Branch: <name>" line. If that branch is
# gone, or everything on it is already in the default branch (a squash merge
# included), the work is done. With no branch to judge, the file's age is the
# fallback. It tells Claude nothing: deleting the file is the user's call.
# A copy of this hook installed in ~/.claude/hooks runs in every project.
# This project copy stands down then, so the hook does not fire twice.
here=$(cd "$(dirname "$0")" && pwd)
[ "$here" != "$HOME/.claude/hooks" ] && [ -x "$HOME/.claude/hooks/$(basename "$0")" ] && exit 0
command -v git >/dev/null 2>&1 && command -v jq >/dev/null 2>&1 || exit 0
dir=${CLAUDE_PROJECT_DIR:-$PWD}
file="$dir/HANDOFF.md"
[ -f "$file" ] || exit 0
cd "$dir" || exit 0
git rev-parse --git-dir >/dev/null 2>&1 || exit 0

say() { jq -cn --arg m "$1" '{systemMessage: $m}'; exit 0; }

# The default branch: what origin/HEAD points at, else main, else master.
base=$(git symbolic-ref --quiet --short refs/remotes/origin/HEAD 2>/dev/null)
base=${base#origin/}
if [ -z "$base" ]; then
  for b in main master; do
    git rev-parse --verify --quiet "refs/heads/$b" >/dev/null && { base=$b; break; }
  done
fi

# The backticks are literal: the name may be written as `name`.
# shellcheck disable=SC2016
branch=$(sed -n 's/^Branch:[[:space:]]*`\{0,1\}\([^`[:space:]]*\)`\{0,1\}.*/\1/p' "$file" | head -n 1)
if [ -n "$branch" ] && [ -n "$base" ] && [ "$branch" != "$base" ]; then
  if ! git rev-parse --verify --quiet "refs/heads/$branch" >/dev/null; then
    say "HANDOFF.md is for branch $branch, which no longer exists here. If its work is done, delete the file."
  fi
  # No commits of its own, yet not where the default branch is: it was merged
  # with a merge commit or a fast-forward, and the default branch moved on.
  if [ "$(git rev-list --count "$base..$branch" 2>/dev/null)" = 0 ]; then
    [ "$(git rev-parse "$branch")" != "$(git rev-parse "$base")" ] &&
      say "HANDOFF.md is for branch $branch, whose work is already in $base. If it is done, delete the file."
  # Commits of its own, and merging it into the default branch changes nothing:
  # a squash merge. Older git without merge-tree --write-tree skips this.
  else
    merged=$(git merge-tree --write-tree "$base" "$branch" 2>/dev/null | head -n 1)
    if [ -n "$merged" ] && [ "$merged" = "$(git rev-parse "$base^{tree}")" ]; then
      say "HANDOFF.md is for branch $branch, whose work is already in $base. If it is done, delete the file."
    fi
    exit 0
  fi
fi

# No branch to judge: fall back to how long the file has gone unchanged.
days=${HANDOFF_STALE_DAYS:-7}
[ -n "$(find "$file" -mtime +"$((days - 1))" 2>/dev/null)" ] || exit 0
say "HANDOFF.md has not changed in $days days or more. If its work is done, delete it; if not, it may be out of date."
