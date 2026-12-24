#!/bin/sh
# Prints the licenses of everything built into the two programs. Needs web/node_modules.
set -eu
cd "$(dirname "$0")/.."

show() { # name, folder
	file=$(find "$2/" -maxdepth 1 -iname 'licen*' -type f | sort | head -n 1)
	[ -n "$file" ] || { echo "no license file for $1" >&2; exit 1; }
	printf '=== %s ===\n\n' "$1"
	cat "$file"
	printf '\n\n'
}

GOOS=linux CGO_ENABLED=1 go list -deps -f '{{with .Module}}{{if not .Main}}{{.Path}} {{.Dir}}{{end}}{{end}}' ./cmd/... |
	sort -u | while read -r name dir; do show "$name" "$dir"; done
printf '=== Go ===\n\n'
cat "$(go env GOROOT)/LICENSE"
printf '\n\n'
for name in next react react-dom scheduler; do show "$name" "web/node_modules/$name"; done
