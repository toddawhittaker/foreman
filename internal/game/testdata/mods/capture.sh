#!/bin/sh
# Captures the game's output for the data-stage mod failures in this folder
# (see ../README.md, "Data-stage mod failures"). Usage, from the repository
# root:
#   internal/game/testdata/mods/capture.sh <image tag@digest> <line> <case> <out dir>
# <line> is the factorio_version the mods declare (1.1, 2.0 or 2.1). <case> is
# conflict (fmneeder and fmremover), incompatible (fmneeder and fmexcl) or
# lua-error (fmbrokenlua). It writes run-mod-<case>.log, a server start as
# Foreman makes it (not for lua-error, whose start run-mod-lua-error.log was
# captured earlier with a mod of the same code named brokenlua), and
# modsettings-mod-<case>.log, a mod-settings run as Foreman makes it, with
# Foreman's control mod beside the case's mods.
set -eu
image=$1 line=$2 case=$3 out=$4
here=$(cd "$(dirname "$0")" && pwd)
ctl=$(cd "$here/../../modsettings" && pwd)
case $case in
conflict) mods="fmneeder fmremover" ;;
incompatible) mods="fmneeder fmexcl" ;;
lua-error) mods="fmbrokenlua" ;;
*) echo "unknown case $case" >&2; exit 2 ;;
esac
work=$(mktemp -d)
tag="fmcapture-$$"
cleanup() {
	docker rm -f "$tag-create" "$tag-run" "$tag-settings" >/dev/null 2>&1 || true
	rm -rf "$work"
}
trap cleanup EXIT
uid=$(id -u):$(id -g)

putmods() { # <dest mods folder> <mods...>
	dest=$1; shift
	mkdir -p "$dest"
	for m in "$@"; do
		mkdir -p "$dest/${m}_1.0.0"
		for f in "$here/$m"/*; do
			sed "s/FACTORIO_LINE/$line/" "$f" >"$dest/${m}_1.0.0/$(basename "$f")"
		done
	done
}

# Server start: a base-game save first, then the start script's flags.
if [ "$case" != lua-error ]; then
mkdir -p "$work/world/saves" "$work/world/mods" "$work/world/config"
head -c 24 /dev/urandom | od -An -tx1 | tr -d ' \n' >"$work/world/config/rcon-password"
docker run --name "$tag-create" -u "$uid" -v "$work/world:/factorio" --entrypoint /opt/factorio/bin/x64/factorio \
	"$image" --create /factorio/saves/capture.zip --mod-directory /factorio/mods >/dev/null
docker rm "$tag-create" >/dev/null
putmods "$work/world/mods" $mods
timeout 120 docker run --name "$tag-run" -i -u "$uid" --cap-drop ALL --security-opt no-new-privileges \
	-v "$work/world:/factorio" --entrypoint /bin/sh "$image" \
	-c 'pw=$(cat /factorio/config/rcon-password) || exit 1
exec /opt/factorio/bin/x64/factorio --start-server-load-latest --mod-directory /factorio/mods --rcon-password "$pw" --server-adminlist /factorio/config/server-adminlist.json --server-banlist /factorio/config/server-banlist.json --rcon-port 27015' \
	</dev/null >/dev/null 2>&1 || true
docker logs -t "$tag-run" >"$out/run-mod-$case.log" 2>&1
echo "run exit: $(docker inspect -f '{{.State.ExitCode}}' "$tag-run")" >&2
if grep -q -f "$work/world/config/rcon-password" "$out/run-mod-$case.log"; then
	echo "the RCON password is in the log" >&2; exit 1
fi
fi

# Mod settings: the work folder a mod-settings run mounts at /out.
mkdir -p "$work/out"
printf '[path]\nread-data=__PATH__executable__/../../data\nwrite-data=/tmp/factorio\n' >"$work/out/config.ini"
putmods "$work/out/mods" $mods
cdir="$work/out/mods/foreman-modsettings_1.0.0"
mkdir -p "$cdir"
cp "$ctl/control.lua" "$ctl/data-final-fixes.lua" "$cdir/"
deps='"base"'
for m in $mods; do deps="$deps,\"? $m\""; done
printf '{"name":"foreman-modsettings","version":"1.0.0","title":"Foreman mod settings","author":"Foreman","factorio_version":"%s","dependencies":[%s]}\n' "$line" "$deps" >"$cdir/info.json"
timeout 120 docker run --name "$tag-settings" -u "$uid" --network none --read-only --cap-drop ALL \
	--security-opt no-new-privileges --memory 2g --memory-swap 2g \
	--tmpfs /tmp/factorio:rw,noexec,nosuid,size=64m,mode=1777 -v "$work/out:/out" \
	--entrypoint /opt/factorio/bin/x64/factorio "$image" \
	--config /out/config.ini --mod-directory /out/mods --create /out/modsettings.zip --map-gen-seed 1 \
	>/dev/null 2>&1 || true
docker logs "$tag-settings" >"$out/modsettings-mod-$case.log" 2>&1
echo "settings exit: $(docker inspect -f '{{.State.ExitCode}}' "$tag-settings")" >&2
