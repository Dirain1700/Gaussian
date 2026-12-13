#!/usr/bin/env bash
set -euo pipefail

root=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd -P)

if (( $# > 1 )); then
    printf 'Usage: bash runner/setup-psi4.sh [new-environment-directory]\n' >&2
    exit 2
fi
if [[ $(uname -s) != Linux || $(uname -m) != x86_64 ]]; then
    printf 'The pinned Psi4 environment is for Linux x86_64.\n' >&2
    exit 2
fi

micromamba=${MICROMAMBA:-micromamba}
local_micromamba="$root/.runtime/micromamba/bin/micromamba"
if [[ -z ${MICROMAMBA:-} && -x $local_micromamba ]]; then
    micromamba=$local_micromamba
fi
if ! command -v "$micromamba" >/dev/null; then
    printf 'Micromamba was not found. See runner/README.md for installation.\n' >&2
    exit 2
fi

prefix=$(realpath -ms -- "${1:-$root/.runtime/psi4}")
mkdir -p -- "$(dirname -- "$prefix")"
if ! mkdir -- "$prefix"; then
    printf 'Use a new directory; this script does not change an existing environment.\n' >&2
    exit 1
fi

if ! "$micromamba" --no-rc --no-env create --yes \
    --root-prefix "$root/.runtime/mamba-root" \
    --prefix "$prefix" --file "$root/runner/psi4-linux-64.lock"; then
    printf 'Setup failed; %s may be incomplete. Use a new directory when retrying.\n' "$prefix" >&2
    exit 1
fi

cd -- "$root"
"$prefix/bin/python" -E -s - <<'PY'
import psi4

from runner.psi4_runner.request import VERSION

if psi4.__version__ != VERSION:
    raise SystemExit(f"Expected Psi4 {VERSION}, got {psi4.__version__}")
print(f"Psi4 {psi4.__version__} is ready.")
PY
"$prefix/bin/python" -E -s -m unittest runner.test_runner
printf 'Runner Python: %s\n' "$prefix/bin/python"
