#!/usr/bin/env bash
# Refresh the interpreter from the version pinned by go.mod.
set -euo pipefail
cd "$(dirname "$0")"
go mod download mvdan.cc/sh/v3
src=$(go list -m -f '{{.Dir}}' mvdan.cc/sh/v3)
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
for pkg in interp expand internal internal/arithm; do
    mkdir -p "$tmp/$pkg"
    for file in "$src/$pkg/"*.go; do
        case "$file" in *_test.go|*/valuekind_string.go) continue ;; esac
        sed -e 's|"mvdan.cc/sh/v3/internal|"github.com/amjadjibon/memsh/internal/sh/internal|g' \
            -e 's|"mvdan.cc/sh/v3/expand"|"github.com/amjadjibon/memsh/internal/sh/expand"|g' \
            "$file" > "$tmp/$pkg/${file##*/}"
    done
done
gofmt -w "$tmp"
git -C "$tmp" apply --no-index - < memsh.patch
cp "$src/LICENSE" "$tmp/LICENSE"
if [[ ${1:-} == --check ]]; then
    diff -u LICENSE "$tmp/LICENSE"
    for pkg in interp expand internal; do
        diff -ru -x memsh.go "$pkg" "$tmp/$pkg"
    done
else
    cp -R "$tmp/." .
fi
