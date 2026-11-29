# shellcheck shell=bash
# Sourced by the hooks. Prints the bin directory of the nvm Node that
# <repo>/.nvmrc names: that exact version when it is installed, otherwise
# the highest installed one with the same major version. Prints nothing
# when there is none.
node_bin_for() {
  local repo="$1" want major dir
  [ -f "$repo/.nvmrc" ] || return 0
  want="$(tr -d ' \nv' <"$repo/.nvmrc")"
  major="${want%%.*}"
  [ -n "$major" ] || return 0
  dir="$HOME/.nvm/versions/node/v$want"
  if [ ! -x "$dir/bin/node" ]; then
    dir="$(find "$HOME/.nvm/versions/node" -maxdepth 1 -name "v$major.*" 2>/dev/null | sort -V | tail -n 1)"
  fi
  if [ -n "$dir" ] && [ -x "$dir/bin/node" ]; then
    printf '%s/bin\n' "$dir"
  fi
  return 0
}
