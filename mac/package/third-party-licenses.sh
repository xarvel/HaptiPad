#!/bin/sh
# Writes package/THIRD_PARTY_LICENSES.txt: the license texts of the Go standard library and of
# every module that goes into HaptiPad for Mac (both architectures). package/build.sh puts the
# file into the app. Run it after a change to go.mod; CI fails while the file is out of date.
set -eu
cd "$(dirname "$0")/.."
GO=${GO:-go}
OUT=package/THIRD_PARTY_LICENSES.txt
TMP=$(mktemp)
trap 'rm -f "$TMP"' EXIT

emit() { # title, directory
	echo "================================================================================"
	echo "$1"
	echo "================================================================================"
	for f in LICENSE LICENSE.txt LICENSE.md COPYING NOTICE PATENTS; do
		if [ -f "$2/$f" ]; then
			echo
			cat "$2/$f"
		fi
	done
	echo
}

{
	echo "HaptiPad for Mac contains the following third-party software."
	echo
	emit "Go: the standard library and runtime (https://go.dev)" "$("$GO" env GOROOT)"
	for arch in arm64 amd64; do
		GOOS=darwin GOARCH=$arch "$GO" list -deps \
			-f '{{if .Module}}{{if not .Module.Main}}{{.Module.Path}} {{.Module.Version}} {{.Module.Dir}}{{end}}{{end}}' .
	done | sort -u | while read -r path version dir; do
		emit "$path $version" "$dir"
	done
} > "$TMP"
mv "$TMP" "$OUT"
trap - EXIT
chmod 644 "$OUT"
echo "$OUT"
