#!/usr/bin/env bash
set -euo pipefail

# This is a local engine smoke test, not the application's GJF converter.
# The original Gaussian Pople basis defaults to 6D; ORCA uses 5D.
orca_test_root="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/../.." && pwd)"
orca_test_archive='/mnt/c/Users/haruzawa_/Downloads/orca_6_1_1_linux_x86-64_shared_openmpi418_nodmrg.tar.xz'
orca_test_source='/mnt/c/G16W/Scratch/et.gjf'
orca_test_reference='/mnt/c/G16W/Scratch/ET.LOG'
orca_test_dist='orca_6_1_1_linux_x86-64_shared_openmpi418_nodmrg'
orca_test_runtime="$orca_test_root/.runtime/$orca_test_dist"
orca_test_base="$orca_test_root/experiments/orca-smoke"
orca_test_profile="${1:-smoke}"
case "$orca_test_profile" in
  smoke)
    orca_test_keywords='B3LYP/G 6-31G(d) Opt NoAutoStart'
    orca_test_prefix='opt-5d'
    ;;
  gaussian-closer)
    # Exact electron-repulsion treatment and tighter numerics; still NOT 6D.
    orca_test_keywords='B3LYP/G 6-31G(d) Opt NORI DefGrid3 VeryTightSCF TightOpt NoAutoStart'
    orca_test_prefix='opt-5d-closer'
    ;;
  *)
    printf 'Usage: %s [smoke|gaussian-closer]\n' "$0" >&2
    exit 2
    ;;
esac

mkdir -p "$orca_test_root/.runtime" "$orca_test_base/runs"
if [[ ! -x "$orca_test_runtime/orca" || ! -f "$orca_test_runtime/.extraction-complete" ]]; then
  printf 'Extracting the user-provided ORCA archive locally...\n'
  tar -xJf "$orca_test_archive" -C "$orca_test_root/.runtime"
  touch "$orca_test_runtime/.extraction-complete"
fi

orca_test_run="$(mktemp -d "$orca_test_base/runs/$orca_test_prefix.XXXXXXXX")"
printf '%s\n' "$orca_test_run" > "$orca_test_base/runs/latest.txt"
cp -- "$orca_test_source" "$orca_test_run/et.original.gjf"

# Only accept the inspected ethane Opt fixture. Do not silently generalize.
awk '
  { sub(/\r$/, "") }
  /^#/ {
    route = tolower($0)
    gsub(/[[:space:]]+/, " ", route)
    sub(/[[:space:]]+$/, "", route)
    if (route != "# opt b3lyp/6-31g(d) geom=connectivity") exit 2
    ok = 1
  }
  END { if (!ok) exit 2 }
' "$orca_test_run/et.original.gjf"

{
  printf '# Derived smoke input: Gaussian B3LYP -> ORCA B3LYP/G.\n'
  printf '# ORCA uses spherical 5D, unlike the original Gaussian default 6D.\n'
  printf '! %s\n' "$orca_test_keywords"
  printf '%%maxcore 512\n%%pal nprocs 1 end\n'
  awk '
    { sub(/\r$/, "") }
    !geometry && $0 ~ /^[[:space:]]*0[[:space:]]+1[[:space:]]*$/ {
      geometry = 1
      print "* xyz 0 1"
      next
    }
    geometry && !done {
      if ($0 ~ /^[[:space:]]*$/) { done = 1; next }
      if (NF != 4 || ($1 != "C" && $1 != "H")) { bad = 1; exit 2 }
      for (i = 2; i <= 4; i++) {
        if ($i !~ /^[-+]?[0-9]*[.]?[0-9]+([Ee][-+]?[0-9]+)?$/) {
          bad = 1
          exit 2
        }
      }
      atoms++
      elements[$1]++
      print $1, $2, $3, $4
    }
    END {
      if (bad || !geometry || atoms != 8 || elements["C"] != 2 || elements["H"] != 6) exit 2
      print "*"
    }
  ' "$orca_test_run/et.original.gjf"
} > "$orca_test_run/et_opt_5d.inp"

export OMP_NUM_THREADS=1
export OPENBLAS_NUM_THREADS=1
export MKL_NUM_THREADS=1
export LD_LIBRARY_PATH="$orca_test_runtime${LD_LIBRARY_PATH:+:$LD_LIBRARY_PATH}"

if [[ "$orca_test_profile" == gaussian-closer ]]; then
  cp -- "$orca_test_reference" "$orca_test_run/ET.reference.LOG"
  mkdir -p "$orca_test_root/.runtime/go-cache"
  GOCACHE="$orca_test_root/.runtime/go-cache" GOMAXPROCS=1 \
    go build -p=1 -o "$orca_test_root/.runtime/orca-compare" "$orca_test_base/compare/main.go"
  "$orca_test_root/.runtime/orca-compare" prepare "$orca_test_run"
fi

{
  date -u --iso-8601=seconds
  uname -a
  getconf GNU_LIBC_VERSION
  printf 'Original GJF: %s\nArchive: %s\n' "$orca_test_source" "$orca_test_archive"
  printf 'Trial: one-process ethane Opt, MaxCore=512 MB, native spherical 5D.\n'
  printf 'Profile: %s\nKeywords: %s\n' "$orca_test_profile" "$orca_test_keywords"
  printf 'This is WSL validation, not the 2-core/2GB VPS acceptance test.\n'
  sha256sum "$orca_test_run/et.original.gjf" "$orca_test_run/et_opt_5d.inp" "$orca_test_runtime/orca"
} > "$orca_test_run/provenance.txt"
ldd "$orca_test_runtime/orca" > "$orca_test_run/ldd.txt" 2>&1 || true

printf 'Run directory: %s\n' "$orca_test_run"
cd -- "$orca_test_run"
set +e
if [[ -x /usr/bin/time ]]; then
  /usr/bin/time -v -o timing.txt timeout --signal=TERM --kill-after=15s 600 "$orca_test_runtime/orca" et_opt_5d.inp > orca.out 2> orca.err
else
  timeout --signal=TERM --kill-after=15s 600 "$orca_test_runtime/orca" et_opt_5d.inp > orca.out 2> orca.err
fi
orca_test_status=$?
set -e
printf '%s\n' "$orca_test_status" > exit-code.txt
printf 'ORCA process exit: %s\n' "$orca_test_status"
if [[ "$orca_test_status" -ne 0 ]]; then
  tail -35 orca.err
  tail -35 orca.out
  exit "$orca_test_status"
fi
if ! grep -Fq 'THE OPTIMIZATION HAS CONVERGED' orca.out || ! grep -Fq 'ORCA TERMINATED NORMALLY' orca.out; then
  printf 'Process exited, but successful optimization was not confirmed.\n' >&2
  tail -60 orca.out
  exit 1
fi
grep -E 'Program Version|THE OPTIMIZATION HAS CONVERGED|FINAL SINGLE POINT ENERGY|ORCA TERMINATED NORMALLY|TOTAL RUN TIME' orca.out
if [[ -f timing.txt ]]; then
  grep -E 'Elapsed|Maximum resident|Exit status' timing.txt
fi

if [[ "$orca_test_profile" == gaussian-closer ]]; then
  {
    printf '# Same geometry as the Gaussian reference, but ORCA still uses 5D.\n'
    printf '! B3LYP/G 6-31G(d) NORI DefGrid3 VeryTightSCF NoAutoStart\n'
    printf '%%maxcore 512\n%%pal nprocs 1 end\n* xyz 0 1\n'
    awk 'NR > 2 { print }' gaussian-final.xyz
    printf '*\n'
  } > gaussian_geometry_5d.inp
  set +e
  /usr/bin/time -v -o gaussian_geometry_timing.txt \
    timeout --signal=TERM --kill-after=15s 600 "$orca_test_runtime/orca" gaussian_geometry_5d.inp \
    > gaussian_geometry.out 2> gaussian_geometry.err
  orca_test_sp_status=$?
  set -e
  printf '%s\n' "$orca_test_sp_status" > gaussian_geometry_exit_code.txt
  if [[ "$orca_test_sp_status" -ne 0 ]] || ! grep -Fq 'ORCA TERMINATED NORMALLY' gaussian_geometry.out; then
    tail -40 gaussian_geometry.err
    tail -40 gaussian_geometry.out
    exit 1
  fi
  "$orca_test_root/.runtime/orca-compare" report "$orca_test_run" \
    "${ORCA_TEST_BASELINE:-$orca_test_base/runs/opt-5d.a22dk1ht}"
fi
