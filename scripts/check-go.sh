#!/usr/bin/env bash
set -euo pipefail

cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.."
root=$PWD
operation=${1:?Usage: check-go.sh lint|format|format-check|test}
mapfile -d '' files < <(git ls-files --cached --others --exclude-standard -z -- '*.go')

if [[ ${#files[@]} -eq 0 ]]; then
    echo "SKIP Go: no Go sources yet."
    exit 0
fi

case "$operation" in
    format)
        gofmt -w "${files[@]}"
        ;;
    format-check)
        unformatted=$(gofmt -l "${files[@]}")
        if [[ -n "$unformatted" ]]; then
            printf 'Run pnpm format:go for:\n%s\n' "$unformatted" >&2
            exit 1
        fi
        ;;
    lint|test)
        if [[ "$operation" == lint ]]; then
            command -v golangci-lint >/dev/null
            go_command=(golangci-lint run --config "$root/.golangci.yaml")
        else
            go_command=(go test)
        fi
        # Discover the owning module of each source, including isolated experiments.
        declare -A packages=()
        for file in "${files[@]}"; do
            directory=$(dirname -- "$file")
            owner=$directory
            while [[ ! -f "$owner/go.mod" && "$owner" != . ]]; do
                owner=$(dirname -- "$owner")
            done
            if [[ -f "$owner/go.mod" ]]; then
                packages["$owner"]=module
            else
                packages["$directory"]=standalone
            fi
        done
        for directory in "${!packages[@]}"; do
            if [[ ${packages[$directory]} == module ]]; then
                (cd -- "$directory" && "${go_command[@]}" ./...)
            else
                (cd -- "$directory" && GO111MODULE=off "${go_command[@]}" .)
            fi
        done
        ;;
    *)
        echo "Unknown Go check: $operation" >&2
        exit 2
        ;;
esac
