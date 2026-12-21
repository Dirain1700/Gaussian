"""Stage-local files; the Go owner decides which artifacts to publish."""

import hashlib
import json
import os
from pathlib import Path


def commit_file(temp, destination):
    with temp.open("rb") as stream:
        os.fsync(stream.fileno())
    temp.replace(destination)


def write_json(path, value):
    temp = path.with_suffix(".tmp")
    temp.write_text(json.dumps(value, allow_nan=False, indent=2) + "\n", encoding="utf-8")
    commit_file(temp, path)


def export_wavefunction(psi4, wfn, directory: Path):
    kinds = ("npy", "fchk")
    if wfn is None:
        return [{"kind": kind, "status": "failed", "error": "no converged orbitals available for export"}
                for kind in kinds]
    entries = []
    for kind in kinds:
        path = directory / f"final.{kind}"
        temp = directory / f".pending.{kind}"
        try:
            if kind == "npy":
                wfn.to_file(str(temp))
            else:
                psi4.fchk(wfn, str(temp))
            size = temp.stat().st_size
            if size == 0:
                raise ValueError(f"empty {kind} export")
            with temp.open("rb") as stream:
                digest = hashlib.file_digest(stream, "sha256").hexdigest()
            commit_file(temp, path)
            entries.append({"kind": kind, "status": "written", "path": path.name,
                            "size_bytes": size, "sha256": digest})
        except Exception as exc:
            temp.unlink(missing_ok=True)
            entries.append({"kind": kind, "status": "failed", "error": str(exc)})
    return entries
