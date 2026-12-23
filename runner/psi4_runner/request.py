"""Versioned, allow-listed runner inputs; the hash covers registered calculation bytes."""

import hashlib
import json
import math
import re
from dataclasses import dataclass
from pathlib import Path

ENGINE = "psi4"
VERSION = "1.11"
LEGACY = "rks-b3lyp-6d-direct-v1"
STAGED = "closed-shell-cartesian-direct-v2"
ELECTRONS = {"H": 1, "C": 6, "N": 7, "O": 8, "S": 16, "Cl": 17}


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


def read_atoms(raw, allowed):
    if not isinstance(raw, list) or not 1 <= len(raw) <= 200:
        raise ValueError("expected 1 to 200 ordered atoms")
    atoms = []
    for atom in raw:
        fields(atom, "element", "xyz")
        el, xyz = atom["element"], atom["xyz"]
        if not isinstance(el, str) or el not in allowed:
            raise ValueError("unsupported element for this profile")
        if not isinstance(xyz, list) or len(xyz) != 3 or not all(map(finite_number, xyz)):
            raise ValueError("expected three finite Cartesian coordinates")
        atoms.append((el, tuple(xyz)))
    if sum(ELECTRONS[el] for el, _ in atoms) % 2:
        raise ValueError("electron count inconsistent with closed-shell singlet")
    return tuple(atoms)


@dataclass(frozen=True)
class ScanPoint:
    index: int
    target: float
    kind: str
    atoms: tuple


@dataclass(frozen=True)
class Request:
    schema: int
    job_id: str
    run_id: str
    stage: str
    calculation_sha256: str
    profile: str
    method: str
    basis: str
    atoms: tuple
    derivative: str | None = None
    point: ScanPoint | None = None
    export: bool = True
    scan_hessian_update: str | None = None

    @classmethod
    def read(cls, request_path: Path, calculation_path: Path):
        req = json.loads(request_path.read_bytes(), object_pairs_hook=unique_object)
        base = ("schema_version", "job_id", "run_id", "stage", "calculation_sha256")
        schema = req.get("schema_version") if isinstance(req, dict) else None
        if type(schema) is not int or schema not in (1, 2):
            raise ValueError("unsupported schema_version")
        if schema == 1:
            fields(req, *base)
        else:
            fields(req, *base, "geometry", "point_index", "export")
        for key in ("job_id", "run_id"):
            if not isinstance(req[key], str) or not re.fullmatch(r"[a-zA-Z0-9_-]{1,128}", req[key]):
                raise ValueError(f"invalid {key}")

        raw = calculation_path.read_bytes()
        digest = hashlib.sha256(raw).hexdigest()
        if digest != req["calculation_sha256"]:
            raise ValueError("calculation_sha256 mismatch")
        calc = json.loads(raw, object_pairs_hook=unique_object)
        base = ("engine", "engine_version", "profile", "method", "basis", "angular",
                "charge", "multiplicity", "units", "atoms")
        stage = req["stage"]
        derivative = None
        scan_hessian_update = None
        if schema == 1:
            fields(calc, *base)
            valid = (stage in ("opt", "single_point")
                     and (calc["profile"], calc["method"], calc["basis"]) == (LEGACY, "B3LYP", "6-31G(d)"))
            allowed = ("H", "C", "N", "S") if stage == "opt" else ("H", "C")
        else:
            task = calc.get("task") if isinstance(calc, dict) else None
            if task == "scan":
                if "scan_hessian_update" in calc:
                    base += ("scan_hessian_update",)
                    scan_hessian_update = calc["scan_hessian_update"]
                    if scan_hessian_update not in ("bfgs", "none"):
                        raise ValueError("unsupported Scan Hessian update")
                fields(calc, *base, "task", "scan")
                valid = stage == "scan_point" and calc["method"] == "B3LYP" and calc["basis"] in ("6-31G", "6-31G(d)")
                allowed = ("H", "C", "N", "O", "S", "Cl")
            else:
                fields(calc, *base, "task", "frequency_derivative")
                derivative = "analytic_hessian" if calc["method"] == "HF" else "gradient_finite_difference"
                valid = (calc["basis"] == "6-31G(d)" and calc["frequency_derivative"] == derivative
                         and ((task == "freq" and stage == "freq" and calc["method"] in ("HF", "B3LYP"))
                              or (task == "opt_freq" and stage in ("opt", "freq") and calc["method"] == "B3LYP")))
                allowed = ("H", "C", "N", "O", "S")
                if calc["method"] == "B3LYP":
                    allowed += ("Cl",)
            valid = valid and calc["profile"] == STAGED
        if calc["engine"] != ENGINE:
            raise ValueError(f"job selected {calc['engine']!r}; this runner only executes psi4")
        if not valid or (calc["engine_version"], calc["angular"], calc["units"]) != (VERSION, "6D", "angstrom"):
            raise ValueError("unsupported stage, engine version or calculation profile")
        if (type(calc["charge"]) is not int or calc["charge"] != 0
                or type(calc["multiplicity"]) is not int or calc["multiplicity"] != 1):
            raise ValueError("only neutral closed-shell singlets are implemented")
        atoms = read_atoms(calc["atoms"], allowed)
        point, export = None, True
        if schema == 2:
            export = req["export"]
            if type(export) is not bool or export != (not (calc["task"] == "opt_freq" and stage == "freq")):
                raise ValueError("unexpected wavefunction output policy")
            requires_geometry = (calc["task"] == "opt_freq" and stage == "freq") or (stage == "scan_point" and req["point_index"] != 0)
            if requires_geometry:
                geometry = read_atoms(req["geometry"], allowed)
                if [el for el, _ in geometry] != [el for el, _ in atoms]:
                    raise ValueError("geometry must preserve atom order")
                atoms = geometry
            elif req["geometry"] is not None:
                raise ValueError("unexpected geometry override")
            if stage == "scan_point":
                point = read_point(calc["scan"], req["point_index"], len(atoms))
            elif req["point_index"] is not None:
                raise ValueError("unexpected point index")
        return cls(schema, req["job_id"], req["run_id"], stage, digest, calc["profile"],
                   calc["method"], calc["basis"], atoms, derivative, point, export, scan_hessian_update)

    def identity(self):
        return {"schema_version": self.schema, "job_id": self.job_id, "run_id": self.run_id,
                "stage": self.stage, "point_index": self.point.index if self.point else None,
                "calculation_sha256": self.calculation_sha256,
                "engine": ENGINE, "engine_version": VERSION, "profile": self.profile}


def read_point(scan, index, natoms):
    fields(scan, "kind", "atoms", "steps", "step", "start")
    kind, atoms = scan["kind"], scan["atoms"]
    if (kind not in ("B", "A", "D") or not isinstance(atoms, list) or len(atoms) != "BAD".index(kind) + 2
            or any(type(i) is not int or not 1 <= i <= natoms for i in atoms) or len(set(atoms)) != len(atoms)):
        raise ValueError("invalid scan coordinate")
    steps, step, start = scan["steps"], scan["step"], scan["start"]
    if (type(steps) is not int or not 1 <= steps < 10000 or type(index) is not int or not 0 <= index <= steps
            or not finite_number(step) or step == 0 or not finite_number(start)):
        raise ValueError("invalid scan increments or point index")
    end = start + steps * step
    if (not math.isfinite(end) or end == start or (kind == "B" and min(start, end) <= 0)
            or (kind == "A" and not 0 < min(start, end) <= max(start, end) < 180)
            or (kind == "D" and (abs(steps * step) > 360 + 1e-10 or abs(start) > 180))):
        raise ValueError("invalid scan range")
    return ScanPoint(index, start + index * step, kind, tuple(atoms))
