"""Version 1: a stage request refers to the exact bytes of calculation.json."""

import hashlib
import json
import math
import re
from dataclasses import dataclass
from pathlib import Path

ENGINE = "psi4"
VERSION = "1.11"
PROFILE = "rks-b3lyp-6d-direct-v1"


def fields(obj, *names):
    if not isinstance(obj, dict) or set(obj) != set(names):
        raise ValueError(f"expected exactly these fields: {', '.join(names)}")


def unique_object(pairs):
    obj = {}
    for key, value in pairs:
        if key in obj:
            raise ValueError(f"duplicate key: {key}")
        obj[key] = value
    return obj


def finite_number(value):
    return type(value) in (int, float) and math.isfinite(value)


@dataclass(frozen=True)
class Request:
    job_id: str
    run_id: str
    stage: str
    calculation_sha256: str
    atoms: tuple

    @classmethod
    def read(cls, request_path: Path, calculation_path: Path):
        req = json.loads(request_path.read_bytes(), object_pairs_hook=unique_object)
        fields(req, "schema_version", "job_id", "run_id", "stage", "calculation_sha256")
        if type(req["schema_version"]) is not int or req["schema_version"] != 1:
            raise ValueError("unsupported schema_version")
        for key in ("job_id", "run_id"):
            if not isinstance(req[key], str) or not re.fullmatch(r"[a-zA-Z0-9_-]{1,128}", req[key]):
                raise ValueError(f"invalid {key}")
        if req["stage"] not in ("single_point", "opt"):
            raise ValueError("only diagnostic single_point and opt are implemented")

        raw = calculation_path.read_bytes()
        digest = hashlib.sha256(raw).hexdigest()
        if digest != req["calculation_sha256"]:
            raise ValueError("calculation_sha256 mismatch")
        calc = json.loads(raw, object_pairs_hook=unique_object)
        fields(calc, "engine", "engine_version", "profile", "method", "basis", "angular",
               "charge", "multiplicity", "units", "atoms")
        if calc["engine"] != ENGINE:
            raise ValueError(f"job selected {calc['engine']!r}; this runner only executes psi4")
        if (calc["engine_version"], calc["profile"], calc["method"], calc["basis"],
            calc["angular"], calc["units"]) != (VERSION, PROFILE, "B3LYP", "6-31G(d)", "6D", "angstrom"):
            raise ValueError("unsupported engine version or calculation profile")
        if type(calc["charge"]) is not int or calc["charge"] != 0:
            raise ValueError("only neutral systems are implemented")
        if type(calc["multiplicity"]) is not int or calc["multiplicity"] != 1:
            raise ValueError("only closed-shell singlets are implemented")
        if not isinstance(calc["atoms"], list) or not 1 <= len(calc["atoms"]) <= 200:
            raise ValueError("expected 1 to 200 ordered atoms")
        atoms = []
        for atom in calc["atoms"]:
            fields(atom, "element", "xyz")
            xyz = atom["xyz"]
            if atom["element"] not in ("C", "H"):
                raise ValueError("only C and H are implemented in this profile")
            if not isinstance(xyz, list) or len(xyz) != 3 or not all(map(finite_number, xyz)):
                raise ValueError("expected three finite Cartesian coordinates")
            atoms.append((atom["element"], tuple(xyz)))
        if sum(el == "H" for el, _ in atoms) % 2:
            raise ValueError("electron count inconsistent with closed-shell singlet")
        return cls(req["job_id"], req["run_id"], req["stage"], digest, tuple(atoms))

    def identity(self):
        return {"schema_version": 1, "job_id": self.job_id, "run_id": self.run_id,
                "stage": self.stage, "point_index": None, "calculation_sha256": self.calculation_sha256,
                "engine": ENGINE, "engine_version": VERSION, "profile": PROFILE}
