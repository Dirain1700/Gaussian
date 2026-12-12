"""Fixed, versioned numerical profile. No user-supplied engine options."""

import math

from .artifacts import export_wavefunction
from .request import VERSION


def compute(req, output, threads, memory_mib):
    import psi4

    if psi4.__version__ != VERSION:
        raise ValueError(f"requested Psi4 {VERSION}, installed {psi4.__version__}")
    psi4.core.set_output_file(str(output / "psi4.out"), False)
    try:
        scratch = output / "scratch"
        scratch.mkdir()
        psi4.core.IOManager.shared_object().set_default_path(str(scratch))
        psi4.set_num_threads(threads)
        psi4.set_memory(f"{memory_mib} MiB")
        psi4.set_options({
            "reference": "rks", "basis": "6-31G(d)", "puream": False,
            "scf_type": "direct", "df_scf_guess": False,
            "e_convergence": 1e-10, "d_convergence": 1e-10, "ints_tolerance": 1e-14,
            "maxiter": 128, "fail_on_maxiter": True, "g_convergence": "gau_tight",
            "geom_maxiter": 100, "dft_radial_points": 99, "dft_spherical_points": 590,
            "dft_radial_scheme": "treutler", "dft_nuclear_scheme": "treutler",
            "dft_pruning_scheme": "none",
        })
        # Only validated element symbols and numbers enter the molecule (not executable input).
        rows = [f"{el} {x:.17g} {y:.17g} {z:.17g}" for el, (x, y, z) in req.atoms]
        molecule = psi4.geometry("\n".join(["0 1", *rows, "units angstrom", "symmetry c1",
                                           "no_reorient", "no_com"]))
        driver = psi4.optimize if req.stage == "opt" else psi4.energy
        energy, wfn = driver("b3lyp", molecule=molecule, return_wfn=True)
        basis = wfn.basisset()
        expected = sum(15 if el == "C" else 2 for el, _ in req.atoms)
        if basis.has_puream() or basis.nbf() != expected or not math.isfinite(energy):
            raise ValueError("energy or measured basis does not match requested profile")
        mol = wfn.molecule()
        atoms = []
        if mol.natom() != len(req.atoms):
            raise ValueError("output atom count mismatch")
        for i, (el, _) in enumerate(req.atoms):
            coords = [float(v * psi4.constants.bohr2angstroms)
                      for v in (mol.x(i), mol.y(i), mol.z(i))]
            if mol.symbol(i) != el or not all(map(math.isfinite, coords)):
                raise ValueError("invalid output geometry")
            atoms.append({"element": el, "xyz": coords})
        result = {"compute_status": "converged", "energy_eh": energy, "basis_functions": basis.nbf(),
                  "angular": "6D", "units": "angstrom", "atoms": atoms, "scf_converged": True,
                  "opt_converged": True if req.stage == "opt" else None}
        return result, export_wavefunction(psi4, wfn, output)
    finally:
        psi4.core.clean()
        psi4.core.close_outfile()
