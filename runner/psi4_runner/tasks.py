"""Fixed numerical profiles and one Psi4 calculation per process."""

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
            "reference": "rhf" if req.method == "HF" else "rks",
            "basis": req.basis, "puream": False,
            "scf_type": "direct", "df_scf_guess": False,
            "e_convergence": 1e-10, "d_convergence": 1e-10, "ints_tolerance": 1e-14,
            "maxiter": 128, "fail_on_maxiter": True, "g_convergence": "gau_tight",
            "geom_maxiter": 100, "dft_radial_points": 99, "dft_spherical_points": 590,
            "dft_radial_scheme": "treutler", "dft_nuclear_scheme": "treutler",
            "dft_pruning_scheme": "none",
        })
        atoms = req.atoms
        if req.point is not None:
            from .coordinates import seed

            atoms = seed(atoms, req.point)
            constraint = {"B": "distance", "A": "bend", "D": "dihedral"}[req.point.kind]
            psi4.set_options({f"optking__frozen_{constraint}": " ".join(map(str, req.point.atoms))})
            if req.scan_hessian_update is not None:
                psi4.set_options({"optking__hess_update": req.scan_hessian_update})
        # Only validated element symbols and numbers enter the molecule (not executable input).
        rows = [f"{el} {x:.17g} {y:.17g} {z:.17g}" for el, (x, y, z) in atoms]
        molecule = psi4.geometry("\n".join(["0 1", *rows, "units angstrom", "symmetry c1",
                                           "no_reorient", "no_com"]))
        method = req.method.lower()
        optimizing = req.stage in ("opt", "scan_point")
        if req.stage == "freq":
            order = 2 if req.derivative == "analytic_hessian" else 1
            energy, wfn = psi4.frequency(method, molecule=molecule, return_wfn=True,
                                         dertype=order, project_trans=True, project_rot=True)
        elif optimizing:
            energy, wfn = psi4.optimize(method, molecule=molecule, return_wfn=True)
        else:
            energy, wfn = psi4.energy(method, molecule=molecule, return_wfn=True)
        basis = wfn.basisset()
        counts = {"H": 2, "C": 9, "N": 9, "O": 9, "S": 13, "Cl": 13}
        expected = sum(counts[el] + (6 if el != "H" and req.basis == "6-31G(d)" else 0)
                       for el, _ in req.atoms)
        if basis.has_puream() or basis.nbf() != expected or not math.isfinite(energy):
            raise ValueError("energy or measured basis does not match requested profile")
        mol = wfn.molecule()
        atoms = []
        if mol.natom() != len(req.atoms):
            raise ValueError("output atom count mismatch")
        for i, (el, _) in enumerate(req.atoms):
            coords = [float(v * psi4.constants.bohr2angstroms)
                      for v in (mol.x(i), mol.y(i), mol.z(i))]
            if mol.symbol(i).upper() != el.upper() or not all(map(math.isfinite, coords)):
                raise ValueError("invalid output geometry")
            atoms.append({"element": el, "xyz": coords})
        result = {"compute_status": "converged", "energy_eh": energy, "basis_functions": basis.nbf(),
                  "angular": "6D", "units": "angstrom", "atoms": atoms, "scf_converged": True,
                  "opt_converged": True if optimizing else None}
        if req.point is not None:
            result["target"] = req.point.target
        if req.stage == "freq":
            result["frequency"] = frequency_data(psi4, wfn, req.derivative)
            if req.derivative == "gradient_finite_difference":
                # Psi4's finite-difference result has derivatives but no converged orbitals.
                wfn = None
        return result, export_wavefunction(psi4, wfn, output) if req.export else []
    finally:
        psi4.core.clean()
        psi4.core.close_outfile()


def frequency_data(psi4, wfn, derivative):
    analysis = wfn.frequency_analysis
    intensities = analysis.get("IR_intensity")
    modes = []
    for i, kind in enumerate(analysis["TRV"].data):
        if kind != "V":
            continue
        omega = analysis["omega"].data[i]
        wavenumber = float(-omega.imag if omega.imag > omega.real else omega.real)
        ir = float(intensities.data[i]) if intensities is not None else None
        if not math.isfinite(wavenumber) or (ir is not None and (not math.isfinite(ir) or ir < 0)):
            raise ValueError("invalid vibration output")
        modes.append({"wavenumber_cm_1": wavenumber, "ir_km_mol": ir})

    def variable(name):
        return float(psi4.core.variable(name)) if psi4.core.has_variable(name) else None

    return {"derivative": derivative, "modes": modes,
            "imaginary_count": sum(m["wavenumber_cm_1"] < 0 for m in modes),
            "temperature_k": psi4.core.get_option("THERMO", "T"),
            "pressure_pa": psi4.core.get_option("THERMO", "P"),
            "zpve_eh": variable("ZPVE"), "enthalpy_eh": variable("ENTHALPY"),
            "gibbs_eh": variable("GIBBS FREE ENERGY")}
