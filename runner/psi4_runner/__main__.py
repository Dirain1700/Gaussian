"""Process one stage: python -m runner.psi4_runner REQUEST CALCULATION NEW_STAGE_DIR."""

import argparse
import os
from pathlib import Path
import sys

from .artifacts import write_json
from .request import Request
from .tasks import compute


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("request", type=Path)
    parser.add_argument("calculation", type=Path)
    parser.add_argument("output", type=Path, help="new stage directory; never overwritten")
    args = parser.parse_args()
    try:
        req = Request.read(args.request, args.calculation)
        output = args.output.resolve()
        output.mkdir(mode=0o700)
    except (ValueError, OverflowError, OSError) as exc:
        parser.exit(2, f"request rejected: {exc}\n")

    # Psi4 may create auxiliary files relative to cwd and reads thread settings at import.
    os.chdir(output)
    for key in ("OMP_NUM_THREADS", "OPENBLAS_NUM_THREADS", "MKL_NUM_THREADS"):
        os.environ[key] = "1"
    identity = req.identity()
    try:
        outcome, artifacts = compute(req, output)
    except Exception as exc:
        write_json(output / "result.json", {**identity, "compute_status": "failed", "error": str(exc)})
        print(exc, file=sys.stderr)
        return 1
    write_json(output / "manifest.json", {**identity, "artifacts": artifacts})
    write_json(output / "result.json", {**identity, **outcome, "manifest": "manifest.json",
                                       "export_status": "complete" if all(a["status"] == "written"
                                                                         for a in artifacts) else "incomplete"})
    return 0


if __name__ == "__main__":
    sys.exit(main())
