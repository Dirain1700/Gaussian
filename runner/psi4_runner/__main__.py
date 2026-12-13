"""Process one stage: python -m runner.psi4_runner REQUEST CALCULATION NEW_STAGE_DIR."""

import argparse
import os
from pathlib import Path
import sys

from .artifacts import write_json
from .request import Request
from .tasks import compute


def within_cgroup_limits(group, cores, memory_mib):
    quota, period = (group / "cpu.max").read_text().split()
    return (quota != "max" and int(quota) <= cores * int(period)
            and (group / "memory.max").read_text().strip() == str(memory_mib * 1024**2)
            and (group / "memory.swap.max").read_text().strip() == "0")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("request", type=Path)
    parser.add_argument("calculation", type=Path)
    parser.add_argument("output", type=Path, help="new stage directory; never overwritten")
    parser.add_argument("--threads", type=int, default=1)
    parser.add_argument("--memory-mib", type=int, default=512)
    parser.add_argument("--check-cgroup-cores", type=int)
    parser.add_argument("--check-cgroup-mib", type=int)
    args = parser.parse_args()
    if not 1 <= args.threads <= 1024 or args.memory_mib < 250:
        parser.error("invalid runner resource settings")
    cores = args.threads  # Older workers used the same value for the quota and thread count.
    if args.check_cgroup_cores is not None:
        cores = args.check_cgroup_cores
        if not 1 <= cores <= 1024 or args.check_cgroup_mib is None:
            parser.error("invalid cgroup CPU limit")
    if args.check_cgroup_mib is not None:
        # Refuse to import Psi4 if the service manager did not delegate the controllers.
        group = next(line[3:] for line in Path("/proc/self/cgroup").read_text().splitlines() if line.startswith("0::"))
        cg = Path("/sys/fs/cgroup") / group.lstrip("/")
        if not within_cgroup_limits(cg, cores, args.check_cgroup_mib):
            parser.error("required cgroup limits not applied")
    try:
        req = Request.read(args.request, args.calculation)
        output = args.output.resolve()
        output.mkdir(mode=0o700)
    except (ValueError, OverflowError, OSError) as exc:
        parser.exit(2, f"request rejected: {exc}\n")

    # Psi4 may create auxiliary files relative to cwd and reads thread settings at import.
    os.chdir(output)
    os.environ["TMPDIR"] = str(output)
    for key in ("OMP_NUM_THREADS", "OPENBLAS_NUM_THREADS", "MKL_NUM_THREADS"):
        os.environ[key] = str(args.threads)
    identity = req.identity()
    try:
        outcome, artifacts = compute(req, output, args.threads, args.memory_mib)
    except Exception as exc:
        write_json(output / "result.json", {**identity, "compute_status": "failed", "error": str(exc)})
        print(exc, file=sys.stderr)
        return 1
    write_json(output / "manifest.json", {**identity, "artifacts": artifacts})
    write_json(output / "result.json", {**identity, **outcome, "manifest": "manifest.json",
                                       "export_status": ("not_requested" if not req.export else
                                                         "complete" if all(a["status"] == "written"
                                                                           for a in artifacts) else "incomplete")})
    return 0


if __name__ == "__main__":
    sys.exit(main())
