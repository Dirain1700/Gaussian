"""Export this experiment's ethane wavefunction, not a general log converter."""

import argparse
import hashlib
import json
import math
from pathlib import Path

import psi4

from calculate import EthaneTrial


class GaussianExport:
    def __init__(self, source: Path, output: Path):
        self.source = source.resolve()
        self.output = output.resolve()

    def run(self):
        source_file = self.source / "opt-6d.json"
        source_bytes = source_file.read_bytes()
        result = json.loads(source_bytes)
        settings = EthaneTrial(self.source, "opt-6d").settings
        if (result["status"] != "converged" or result["functional"] != "B3LYP"
                or result["basis_functions"] != 42 or result["basis_puream"] is not False
                or result["settings"] != settings):
            raise ValueError("not the inspected converged 6D ethane optimization")
        atoms = result["atoms"]
        if [atom["element"] for atom in atoms] != ["C", "H", "H", "H", "C", "H", "H", "H"]:
            raise ValueError("unexpected atom sequence")
        if not all(len(atom["xyz_angstrom"]) == 3 and all(math.isfinite(x) for x in atom["xyz_angstrom"]) for atom in atoms):
            raise ValueError("invalid coordinates")
        geometry = "\n".join(
            atom["element"] + " " + " ".join(format(x, ".14f") for x in atom["xyz_angstrom"])
            for atom in atoms
        )
        # Never overwrite either the previous experiment or an existing export.
        self.output.mkdir()
        scratch = self.output / "scratch"
        scratch.mkdir()
        psi4.core.IOManager.shared_object().set_default_path(str(scratch))
        psi4.core.set_output_file(str(self.output / "export.out"), False)
        psi4.set_num_threads(1)
        psi4.set_memory("512 MiB")
        psi4.set_options(settings)
        molecule = psi4.geometry("0 1\n" + geometry + "\nunits angstrom\nsymmetry c1\nno_reorient\nno_com\n")
        try:
            # The earlier comparison saved no orbitals. Recompute at its final
            # geometry; this is a new single point, not a recovered checkpoint.
            energy, wfn = psi4.energy("b3lyp", molecule=molecule, return_wfn=True)
            if wfn.basisset().nbf() != 42 or wfn.basisset().has_puream():
                raise ValueError("unexpected basis representation")
            if not math.isfinite(energy) or abs(energy - result["energy_hartree"]) > 1e-9:
                raise ValueError("export single point disagrees with saved optimization energy")
            wfn.to_file(str(self.output / "ethane-psi4"))
            psi4.fchk(wfn, str(self.output / "ethane-psi4.fchk"))
            (self.output / "ethane-from-psi4.gjf").write_text(
                "%chk=ethane-from-psi4.chk\n#p B3LYP/6-31G(d) 6D 7F\n\n"
                "Single point at Psi4-optimized geometry; not Gaussian Opt restart\n\n"
                "0 1\n" + geometry + "\n\n"
            )
            (self.output / "source-opt-6d.json").write_bytes(source_bytes)
            (self.output / "export.py").write_bytes(Path(__file__).read_bytes())
            (self.output / "export.json").write_text(json.dumps({
                "engine": "Psi4 " + psi4.__version__,
                "status": "exported",
                "source": str(source_file),
                "source_sha256": hashlib.sha256(source_bytes).hexdigest(),
                "settings": settings,
                "energy_hartree": energy,
                "minus_source_opt_hartree": energy - result["energy_hartree"],
                "basis_functions": 42,
                "basis_representation": "Cartesian 6D",
                "threads": 1,
                "memory_bytes": psi4.get_memory(),
                "gaussview_read_verified": False,
                "gaussian_unfchk_verified": False,
                "gaussian_restart_verified": False,
                "notes": "FCHK contains a recomputed final-geometry wavefunction, not optimization history or frequencies. GJF requests a new Gaussian single point, not Opt=Restart.",
            }, indent=2, allow_nan=False) + "\n")
            print(f"Exported FCHK/NPY/GJF: {self.output}; E={energy:.12f} Eh")
        finally:
            psi4.core.clean()
            psi4.core.close_outfile()


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("source", type=Path)
    parser.add_argument("output", type=Path, help="New, not-yet-existing directory")
    args = parser.parse_args()
    GaussianExport(args.source, args.output).run()
