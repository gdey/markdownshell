#!/bin/sh
# package.sh OUT builds the octave plugin into OUT, a new folder:
# run.wasm, plugin.toml, README.md and LICENSES, the licenses of the
# modules it is built from. Signing (mdsh plugin sign OUT) and packing
# come after; .github/workflows/plugin-octave.yml does both.
set -eu
out="${1:?usage: package.sh OUT}"
here="$(cd "$(dirname "$0")" && pwd)"
mkdir "$out"
out="$(cd "$out" && pwd)"
cd "$here"

# go.mod names the exact Go release, and -trimpath with no build ID
# leaves nothing of the machine in the module, so a tag builds the
# same bytes anywhere.
GOOS=wasip1 GOARCH=wasm CGO_ENABLED=0 GOFLAGS=-mod=vendor GOWORK=off \
	go build -trimpath -ldflags=-buildid= -o "$out/run.wasm" .
cp plugin.toml README.md "$out/"

{
	echo "The octave plugin is built from these modules, under these licenses."
	# "# path version" lines; "# path => replacement" repeats a replace.
	awk '$1 == "#" && NF >= 3 && $3 != "=>" { print $2, $3 }' vendor/modules.txt |
		while read -r path version; do
			lic="vendor/$path/LICENSE"
			case "$path" in
			github.com/gdey/markdownshell/*) lic=../../LICENSE version="(mdsh)" ;;
			esac
			if [ ! -f "$lic" ]; then
				echo "$path has no LICENSE" >&2
				exit 1
			fi
			head="$path $version"
			printf '\n%s\n%s\n\n' "$head" "$(printf '%s' "$head" | tr -c '' '-')"
			cat "$lic"
		done
} >"$out/LICENSES"
