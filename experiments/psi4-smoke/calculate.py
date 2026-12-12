"""Inspected ethane fixture only; not the application's GJF converter."""

import argparse
import json
import math
from pathlib import Path
import re
import time
import traceback

import psi4


CASES = {
    "sp-6d": (False, 99, 590, False),
    "sp-5d": (True, 99, 590, False),
    "sp-6d-dense": (False, 175, 974, False),
    "opt-6d": (False, 99, 590, True),
}


class EthaneTrial:
    def __init__(self, directory: Path, case: str):
        self.directory = directory.resolve()
        self.case = case
        self.puream, radial, spherical, self.optimization = CASES[case]
        self.settings = {
            "basis": "6-31G(d)",
            "puream": self.puream,
            "reference": "rks",
            "scf_type": "direct",
            "df_scf_guess": False,
            "e_convergence": 1e-10,
            "d_convergence": 1e-10,
            "ints_tolerance": 1e-14,
            "maxiter": 128,
            "dft_radial_points": radial,
            "dft_spherical_points": spherical,
            "dft_radial_scheme": "treutler",
            "dft_nuclear_scheme": "treutler",
            "dft_pruning_scheme": "none",
            "g_convergence": "gau_tight",
            "geom_maxiter": 100,
        }

    def initial_atoms(self):
        if not self.optimization:
            reference = json.loads((self.directory / "gaussian-reference.json").read_text())
            return reference["atoms"]

        text = (self.directory / "et.original.gjf").read_text()
        routes = [line.strip().lower() for line in text.splitlines() if line.startswith("#")]
        if routes != ["# opt b3lyp/6-31g(d) geom=connectivity"]:
            raise ValueError("not the inspected Gaussian ethane Opt route")
        geometry = re.search(r"(?m)^\s*0\s+1\s*\n((?:[^\n]+\n)+)", text)
        if geometry is None:
            raise ValueError("missing neutral singlet Cartesian geometry")
        atoms = []
        for line in geometry[1].strip().splitlines():
            fields = line.split()
            if len(fields) != 4 or fields[0] not in ("C", "H"):
                raise ValueError("unexpected fixture atom")
            atoms.append({"element": fields[0], "xyz_angstrom": [float(x) for x in fields[1:]]})
        return atoms

    def run(self):
        atoms = self.initial_atoms()
        if [atom["element"] for atom in atoms] != ["C", "H", "H", "H", "C", "H", "H", "H"]:
            raise ValueError("not the inspected ordered ethane fixture")
        for atom in atoms:
            if len(atom["xyz_angstrom"]) != 3 or not all(math.isfinite(x) for x in atom["xyz_angstrom"]):
                raise ValueError("invalid coordinates")
        geometry = "\n".join(
            atom["element"] + " " + " ".join(format(x, ".12f") for x in atom["xyz_angstrom"])
            for atom in atoms
        )
        molecule = psi4.geometry(
            "0 1\n" + geometry + "\nunits angstrom\nsymmetry c1\nno_reorient\nno_com\n"
        )
        scratch = self.directory / (self.case + "-scratch")
        scratch.mkdir()
        psi4.core.IOManager.shared_object().set_default_path(str(scratch))
        psi4.core.set_output_file(str(self.directory / (self.case + ".out")), False)
        psi4.set_num_threads(1)
        psi4.set_memory("512 MiB")
        psi4.set_options(self.settings)
        result = {
            "engine": "Psi4 " + psi4.__version__,
            "case": self.case,
            "calculation_type": "optimization" if self.optimization else "single_point",
            "geometry_source": "et.original.gjf" if self.optimization else "Gaussian final archive",
            "functional": "B3LYP",
            "settings": self.settings,
            "threads": 1,
            "memory_bytes": psi4.get_memory(),
            "status": "running",
        }
        # Save exactly what was submitted, including charge, spin, frame and units.
        (self.directory / (self.case + ".input.json")).write_text(
            json.dumps({**result, "initial_atoms": atoms}, indent=2, allow_nan=False) + "\n"
        )
        started = time.monotonic()
        try:
            driver = psi4.optimize if self.optimization else psi4.energy
            energy, wavefunction = driver("b3lyp", molecule=molecule, return_wfn=True)
            basis = wavefunction.basisset()
            expected_nbf = 40 if self.puream else 42
            if basis.nbf() != expected_nbf or bool(basis.has_puream()) != self.puream:
                raise ValueError("unexpected angular representation or basis function count")
            if not math.isfinite(energy):
                raise ValueError("non-finite energy")
            functional = wavefunction.functional()
            functional.print_detail(3)
            final = wavefunction.molecule()
            final_atoms = [
                {"element": final.symbol(i), "xyz_angstrom": [
                    float(final.x(i) * psi4.constants.bohr2angstroms),
                    float(final.y(i) * psi4.constants.bohr2angstroms),
                    float(final.z(i) * psi4.constants.bohr2angstroms),
                ]}
                for i in range(final.natom())
            ]
            if not all(math.isfinite(x) for atom in final_atoms for x in atom["xyz_angstrom"]):
                raise ValueError("non-finite final geometry")
            result.update({
                "status": "converged",
                "energy_hartree": float(energy),
                "basis_functions": basis.nbf(),
                "basis_puream": bool(basis.has_puream()),
                "functional_name": functional.name(),
                "functional_description": functional.description(),
                "functional_citation": functional.citation(),
                "hf_exchange_fraction": functional.x_alpha(),
                "xc_library_description": functional.xclib_description(),
                "atoms": final_atoms,
            })
            final.save_xyz_file(str(self.directory / (self.case + ".xyz")), True)
            print(f"{self.case}: {energy:.12f} Eh, {basis.nbf()} functions, puream={self.puream}", flush=True)
        except Exception as error:
            result.update({"status": "failed", "error": str(error)})
            traceback.print_exc()
            raise
        finally:
            result["elapsed_calculation_seconds"] = time.monotonic() - started
            psi4.core.clean()
            psi4.core.close_outfile()
            (self.directory / (self.case + ".json")).write_text(
                json.dumps(result, indent=2, allow_nan=False) + "\n"
            )


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("directory", type=Path)
    parser.add_argument("case", choices=CASES)
    args = parser.parse_args()
    EthaneTrial(args.directory, args.case).run()
