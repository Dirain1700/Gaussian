#!/usr/bin/env bash
set -euo pipefail

# Reuses protected copies from the previous ORCA experiment, never Windows originals.
# This is only the inspected ethane fixture, not a general GJF converter.
psi4_test_root="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/../.." && pwd)"
psi4_test_source="${1:-$psi4_test_root/experiments/orca-smoke/runs/opt-5d-closer.ucbtCF2S}"
psi4_test_python="$psi4_test_root/.runtime/psi4/bin/python"
psi4_test_base="$psi4_test_root/experiments/psi4-smoke"
if [[ ! -x "$psi4_test_python" ]]; then
  printf 'Install the isolated Psi4 environment at .runtime/psi4 first.\n' >&2
  exit 2
fi

mkdir -p "$psi4_test_base/runs" "$psi4_test_root/.runtime/go-cache"
psi4_test_run="$(mktemp -d "$psi4_test_base/runs/ethane.XXXXXXXX")"
printf '%s\n' "$psi4_test_run" > "$psi4_test_base/runs/latest.txt"
cp -- "$psi4_test_source/et.original.gjf" "$psi4_test_run/et.original.gjf"
cp -- "$psi4_test_source/ET.reference.LOG" "$psi4_test_run/ET.reference.LOG"
sha256sum "$psi4_test_source/et.original.gjf" "$psi4_test_source/ET.reference.LOG" > "$psi4_test_run/source-sha256.txt"
cp -- "$psi4_test_base/calculate.py" "$psi4_test_run/calculate.py"
cp -- "${BASH_SOURCE[0]}" "$psi4_test_run/run.sh"
cp -- "$psi4_test_root/experiments/orca-smoke/compare/main.go" "$psi4_test_run/compare.go"
GOCACHE="$psi4_test_root/.runtime/go-cache" GOMAXPROCS=1 \
  go build -p=1 -o "$psi4_test_root/.runtime/engine-compare" "$psi4_test_run/compare.go"
"$psi4_test_root/.runtime/engine-compare" prepare "$psi4_test_run"

export OMP_NUM_THREADS=1 OPENBLAS_NUM_THREADS=1 MKL_NUM_THREADS=1
export PYTHONDONTWRITEBYTECODE=1
{
  date -u --iso-8601=seconds
  uname -a
  "$psi4_test_python" -c 'import psi4, sys; print(sys.version); print("Psi4", psi4.__version__)'
  printf 'One process/thread; Psi4 memory setting 512 MiB; 600-second timeout per case.\n'
  printf 'DIRECT ERI; no DF guess; no fitted energy offset; original atom order.\n'
  printf 'Grid counts are not proof of the same quadrature as Gaussian or ORCA.\n'
  printf 'This WSL experiment is not the 2-core/2GB VPS acceptance test.\n'
  sha256sum "$psi4_test_run/et.original.gjf" "$psi4_test_run/ET.reference.LOG" \
    "$psi4_test_run/calculate.py" "$psi4_test_run/compare.go"
} > "$psi4_test_run/provenance.txt"
MAMBA_ROOT_PREFIX="$psi4_test_root/.runtime/mamba-root" \
  "$psi4_test_root/.runtime/micromamba/bin/micromamba" --no-rc list \
  --prefix "$psi4_test_root/.runtime/psi4" --explicit > "$psi4_test_run/environment-explicit.txt"

printf 'Run directory: %s\n' "$psi4_test_run"
for psi4_test_case in sp-6d sp-5d sp-6d-dense opt-6d; do
  set +e
  /usr/bin/time -v -o "$psi4_test_run/$psi4_test_case.timing.txt" \
    timeout --signal=TERM --kill-after=15s 600 \
    "$psi4_test_python" "$psi4_test_run/calculate.py" "$psi4_test_run" "$psi4_test_case" \
    > "$psi4_test_run/$psi4_test_case.stdout" 2> "$psi4_test_run/$psi4_test_case.stderr"
  psi4_test_status=$?
  set -e
  printf '%s\n' "$psi4_test_status" > "$psi4_test_run/$psi4_test_case.exit-code.txt"
  if [[ "$psi4_test_status" -ne 0 ]]; then
    tail -40 "$psi4_test_run/$psi4_test_case.stderr"
    exit "$psi4_test_status"
  fi
  cat "$psi4_test_run/$psi4_test_case.stdout"
done
sha256sum --check "$psi4_test_run/source-sha256.txt"
"$psi4_test_root/.runtime/engine-compare" report-psi4 "$psi4_test_run" "$psi4_test_source"
