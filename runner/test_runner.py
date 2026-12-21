"""Engine selection and artifact failures do not require an installed engine to test."""

import hashlib
import json
from pathlib import Path
import tempfile
import unittest
from unittest.mock import Mock

from runner.psi4_runner.__main__ import within_cgroup_limits
from runner.psi4_runner.artifacts import export_wavefunction
from runner.psi4_runner.request import Request


class BoundaryTests(unittest.TestCase):
    def setUp(self):
        directory = tempfile.TemporaryDirectory()
        self.addCleanup(directory.cleanup)
        self.root = Path(directory.name)
        self.calc = dict(engine="psi4", engine_version="1.11", profile="rks-b3lyp-6d-direct-v1",
                         method="B3LYP", basis="6-31G(d)", angular="6D", units="angstrom",
                         charge=0, multiplicity=1,
                         atoms=[dict(element="H", xyz=[0, 0, z]) for z in (0, 0.74)])

    def request(self, **stage):
        raw = json.dumps(self.calc).encode()
        calc = self.root / "calculation.json"
        req = self.root / "request.json"
        calc.write_bytes(raw)
        payload = dict(schema_version=1, job_id="job", run_id="run", stage="opt",
                       calculation_sha256=hashlib.sha256(raw).hexdigest())
        payload.update(stage)
        req.write_text(json.dumps(payload))
        return req, calc

    def test_engine_must_match_without_fallback(self):
        self.calc["engine"] = "orca"
        with self.assertRaisesRegex(ValueError, "only executes psi4"):
            Request.read(*self.request())

    def test_changed_bytes_are_rejected(self):
        req, calc = self.request()
        calc.write_bytes(calc.read_bytes() + b"\n")
        with self.assertRaisesRegex(ValueError, "sha256 mismatch"):
            Request.read(req, calc)

    def test_nitrogen_and_sulfur_are_only_allowed_for_standalone_opt(self):
        legacy = self.calc.copy()
        for element in ("N", "S"):
            with self.subTest(element=element):
                self.calc = dict(legacy, atoms=[dict(atom, element=element) for atom in legacy["atoms"]])
                self.assertEqual([el for el, _ in Request.read(*self.request()).atoms], [element, element])
                with self.assertRaisesRegex(ValueError, "unsupported element"):
                    Request.read(*self.request(stage="single_point"))

                self.calc.update(profile="closed-shell-cartesian-direct-v2", task="opt_freq",
                                 frequency_derivative="gradient_finite_difference")
                with self.assertRaisesRegex(ValueError, "unsupported element"):
                    Request.read(*self.request(schema_version=2, stage="opt", geometry=None,
                                               point_index=None, export=True))

    def test_cpu_quota_is_checked_against_budget(self):
        (self.root / "memory.max").write_text(str(1024**3))
        (self.root / "memory.swap.max").write_text("0")
        quota = self.root / "cpu.max"
        quota.write_text("200000 100000")
        self.assertTrue(within_cgroup_limits(self.root, 2, 1024))
        quota.write_text("400000 100000")
        self.assertFalse(within_cgroup_limits(self.root, 2, 1024))
        quota.write_text("max 100000")
        self.assertFalse(within_cgroup_limits(self.root, 2, 1024))

    def test_no_unknown_options_or_basis_substitution(self):
        for change in (dict(scf_type="df"), dict(angular="5D"), dict(charge=False)):
            with self.subTest(change=change), self.assertRaises(ValueError):
                original = self.calc.copy()
                self.calc.update(change)
                try:
                    Request.read(*self.request())
                finally:
                    self.calc = original

    def test_scan_hessian_update_is_allowlisted_and_optional(self):
        self.calc.update(profile="closed-shell-cartesian-direct-v2", task="scan",
                         scan=dict(kind="B", atoms=[1, 2], start=0.74, steps=1, step=0.01))
        stage = dict(schema_version=2, stage="scan_point", point_index=0,
                     geometry=None, export=True)
        self.assertIsNone(Request.read(*self.request(**stage)).scan_hessian_update)
        for choice in ("bfgs", "none"):
            with self.subTest(choice=choice):
                self.calc["scan_hessian_update"] = choice
                self.assertEqual(Request.read(*self.request(**stage)).scan_hessian_update, choice)
        for invalid in ("powell", None):
            with self.subTest(invalid=invalid):
                self.calc["scan_hessian_update"] = invalid
                with self.assertRaisesRegex(ValueError, "unsupported Scan Hessian update"):
                    Request.read(*self.request(**stage))

    def test_fchk_failure_does_not_discard_wavefunction(self):
        wfn = Mock()
        wfn.to_file.side_effect = lambda path: Path(path).write_bytes(b"wavefunction")
        psi4 = Mock()
        psi4.fchk.side_effect = IOError("export failed")
        npy, fchk = export_wavefunction(psi4, wfn, self.root)
        self.assertEqual(npy["status"], "written")
        self.assertEqual(npy["sha256"], hashlib.sha256(b"wavefunction").hexdigest())
        self.assertEqual(fchk["status"], "failed")
        self.assertFalse((self.root / "final.fchk").exists())
