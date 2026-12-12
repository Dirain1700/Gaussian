// This fixture-specific diagnostic is not the application's log parser.
package main

import (
	"encoding/csv"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

const kjPerEh = 2625.499639479163
const kcalPerEh = 627.5094740628974

type atom struct {
	Element string     `json:"element"`
	XYZ     [3]float64 `json:"xyz_angstrom"`
}
type reference struct {
	Engine         string  `json:"engine"`
	Energy         float64 `json:"energy_hartree"`
	BasisFunctions int     `json:"basis_functions"`
	Basis          string  `json:"basis"`
	Atoms          []atom  `json:"atoms"`
}
type geometryDelta struct {
	CC                  float64 `json:"cc_bond_angstrom"`
	CCMinusGaussian     float64 `json:"cc_minus_gaussian_angstrom"`
	MeanCH              float64 `json:"mean_ch_bond_angstrom"`
	MeanCHMinusGaussian float64 `json:"mean_ch_minus_gaussian_angstrom"`
	MaxPairDistanceErr  float64 `json:"max_pair_distance_difference_angstrom"`
}
type sample struct {
	Name           string         `json:"name"`
	Energy         float64        `json:"energy_hartree"`
	DeltaEh        float64        `json:"minus_gaussian_hartree"`
	DeltaKJ        float64        `json:"minus_gaussian_kj_mol"`
	DeltaKcal      float64        `json:"minus_gaussian_kcal_mol"`
	BasisFunctions int            `json:"basis_functions"`
	Geometry       *geometryDelta `json:"geometry_comparison,omitempty"`
	SourceResult   string         `json:"source_result,omitempty"`
}

// Only the machine-readable results of experiments/psi4-smoke are accepted.
type psi4Result struct {
	Engine          string   `json:"engine"`
	Case            string   `json:"case"`
	Status          string   `json:"status"`
	CalculationType string   `json:"calculation_type"`
	Functional      string   `json:"functional"`
	Energy          *float64 `json:"energy_hartree"`
	BasisFunctions  int      `json:"basis_functions"`
	BasisPureAM     *bool    `json:"basis_puream"`
	Atoms           []atom   `json:"atoms"`
	Settings        struct {
		Basis      string `json:"basis"`
		PureAM     *bool  `json:"puream"`
		Reference  string `json:"reference"`
		SCFType    string `json:"scf_type"`
		DFSCFGuess *bool  `json:"df_scf_guess"`
	} `json:"settings"`
}

func must(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
func read(path string) string {
	b, err := os.ReadFile(path)
	must(err)
	return strings.ReplaceAll(string(b), "\r\n", "\n")
}
func number(s string) float64 {
	v, err := strconv.ParseFloat(strings.ReplaceAll(strings.ReplaceAll(s, "D", "E"), "d", "e"), 64)
	must(err)
	if math.IsNaN(v) || math.IsInf(v, 0) {
		must(fmt.Errorf("non-finite number: %s", s))
	}
	return v
}
func writeJSON(path string, value any) {
	b, err := json.MarshalIndent(value, "", "  ")
	must(err)
	must(os.WriteFile(path, append(b, '\n'), 0644))
}
func gaussian(dir string) reference {
	t := read(filepath.Join(dir, "ET.reference.LOG"))
	if !strings.Contains(t, "Optimization completed.") || !strings.Contains(t, "Normal termination of Gaussian") {
		must(fmt.Errorf("gaussian reference is not a normally completed optimization"))
	}
	energies := regexp.MustCompile(`SCF Done:\s+E\(RB3LYP\)\s*=\s*(-?\d+\.\d+)`).FindAllStringSubmatch(t, -1)
	if len(energies) == 0 {
		must(fmt.Errorf("missing Gaussian SCF energy"))
	}
	basis := regexp.MustCompile(`Standard basis:\s*([^\n]+)`).FindStringSubmatch(t)
	count := regexp.MustCompile(`(?m)^\s*(\d+) basis functions,`).FindStringSubmatch(t)
	if len(basis) != 2 || len(count) != 2 {
		must(fmt.Errorf("missing Gaussian basis information"))
	}
	r := reference{Engine: "Gaussian 16 C.01", Energy: number(energies[len(energies)-1][1]), BasisFunctions: int(number(count[1])), Basis: basis[1]}
	// Windows logs use | delimiters; other Gaussian logs can use backslashes.
	t = strings.ReplaceAll(t, `\`, "|")
	start := strings.LastIndex(t, "1|1|")
	if start < 0 {
		must(fmt.Errorf("missing Gaussian archive geometry"))
	}
	var compact strings.Builder
	for _, line := range strings.Split(t[start:], "\n") {
		compact.WriteString(strings.TrimSpace(line))
		if strings.Contains(line, "||@") {
			break
		}
	}
	for _, part := range strings.Split(compact.String(), "||") {
		if !strings.HasPrefix(part, "0,1|") {
			continue
		}
		for _, row := range strings.Split(part, "|")[1:] {
			f := strings.Split(row, ",")
			if len(f) != 4 || (f[0] != "C" && f[0] != "H") {
				must(fmt.Errorf("unexpected archive atom: %s", row))
			}
			r.Atoms = append(r.Atoms, atom{f[0], [3]float64{number(f[1]), number(f[2]), number(f[3])}})
		}
		break
	}
	if len(r.Atoms) != 8 || r.BasisFunctions != 42 || !strings.Contains(r.Basis, "6D") {
		must(fmt.Errorf("reference is not the inspected 8-atom/42-function/6D fixture"))
	}
	return r
}
func xyz(path string) []atom {
	lines := strings.Split(strings.TrimSpace(read(path)), "\n")
	if len(lines) < 3 {
		must(fmt.Errorf("invalid XYZ: %s", path))
	}
	n := int(number(lines[0]))
	var atoms []atom
	for _, line := range lines[2:] {
		f := strings.Fields(line)
		if len(f) != 4 {
			must(fmt.Errorf("invalid XYZ atom"))
		}
		atoms = append(atoms, atom{f[0], [3]float64{number(f[1]), number(f[2]), number(f[3])}})
	}
	if len(atoms) != n {
		must(fmt.Errorf("XYZ atom count mismatch"))
	}
	return atoms
}
func distance(a, b atom) float64 {
	var d float64
	for i := 0; i < 3; i++ {
		q := a.XYZ[i] - b.XYZ[i]
		d += q * q
	}
	return math.Sqrt(d)
}
func bonds(a []atom) (float64, float64) {
	cc := distance(a[0], a[4])
	ch := 0.0
	for _, pair := range [][2]int{{0, 1}, {0, 2}, {0, 3}, {4, 5}, {4, 6}, {4, 7}} {
		ch += distance(a[pair[0]], a[pair[1]])
	}
	return cc, ch / 6
}
func deltaGeometry(a, b []atom) *geometryDelta {
	if len(a) != 8 || len(b) != 8 {
		must(fmt.Errorf("unexpected geometry size"))
	}
	for i := range a {
		if a[i].Element != b[i].Element {
			must(fmt.Errorf("atom order mismatch"))
		}
	}
	cc, ch := bonds(a)
	gcc, gch := bonds(b)
	maxErr := 0.0
	for i := range a {
		for j := i + 1; j < len(a); j++ {
			maxErr = math.Max(maxErr, math.Abs(distance(a[i], a[j])-distance(b[i], b[j])))
		}
	}
	return &geometryDelta{cc, cc - gcc, ch, ch - gch, maxErr}
}
func orca(name, logPath, xyzPath string, r reference, optimization bool) sample {
	t := read(logPath)
	if !strings.Contains(t, "ORCA TERMINATED NORMALLY") || (optimization && !strings.Contains(t, "THE OPTIMIZATION HAS CONVERGED")) {
		must(fmt.Errorf("incomplete ORCA result: %s", logPath))
	}
	em := regexp.MustCompile(`(?m)^FINAL SINGLE POINT ENERGY\s+(-?\d+\.\d+)`).FindAllStringSubmatch(t, -1)
	bm := regexp.MustCompile(`(?m)^\s*Number of basis functions\s+\.\.\.\s+(\d+)`).FindStringSubmatch(t)
	if len(em) == 0 || len(bm) != 2 {
		must(fmt.Errorf("missing ORCA energy/basis"))
	}
	e := number(em[len(em)-1][1])
	de := e - r.Energy
	s := sample{Name: name, Energy: e, DeltaEh: de, DeltaKJ: de * kjPerEh, DeltaKcal: de * kcalPerEh, BasisFunctions: int(number(bm[1]))}
	if xyzPath != "" {
		s.Geometry = deltaGeometry(xyz(xyzPath), r.Atoms)
	}
	return s
}

func psi4(dir, name string, r reference) sample {
	var p psi4Result
	path := filepath.Join(dir, name+".json")
	must(json.Unmarshal([]byte(read(path)), &p))
	pure := name == "sp-5d"
	nbf := 42
	if pure {
		nbf = 40
	}
	kind := "single_point"
	if name == "opt-6d" {
		kind = "optimization"
	}
	if !strings.HasPrefix(p.Engine, "Psi4 ") || p.Case != name || p.Status != "converged" ||
		p.CalculationType != kind || p.Functional != "B3LYP" || p.Energy == nil ||
		p.BasisFunctions != nbf || p.BasisPureAM == nil || *p.BasisPureAM != pure ||
		p.Settings.Basis != "6-31G(d)" || p.Settings.PureAM == nil || *p.Settings.PureAM != pure ||
		p.Settings.Reference != "rks" || p.Settings.SCFType != "direct" ||
		p.Settings.DFSCFGuess == nil || *p.Settings.DFSCFGuess {
		must(fmt.Errorf("unexpected or incomplete Psi4 fixture result: %s", path))
	}
	e := *p.Energy
	if math.IsNaN(e) || math.IsInf(e, 0) || e >= 0 {
		must(fmt.Errorf("invalid Psi4 ethane energy: %s", path))
	}
	g := deltaGeometry(p.Atoms, r.Atoms)
	if kind == "single_point" && g.MaxPairDistanceErr > 1e-9 {
		must(fmt.Errorf("Psi4 single point did not preserve reference geometry: %s", path))
	}
	de := e - r.Energy
	return sample{Name: p.Engine + " " + name, Energy: e, DeltaEh: de, DeltaKJ: de * kjPerEh,
		DeltaKcal: de * kcalPerEh, BasisFunctions: nbf, Geometry: g, SourceResult: name + ".json"}
}

func report(dir string, r reference, samples []sample, mismatch string) {
	writeJSON(filepath.Join(dir, "comparison.json"), map[string]any{
		"reference": r, "samples": samples, "exact_gaussian_conditions_reproduced": false,
		"remaining_mismatch": mismatch, "energy_offset_fitted": false,
		"geometry_metric": "same-atom pair distances; invariant to rigid rotation/translation"})
	f, err := os.Create(filepath.Join(dir, "comparison.csv"))
	must(err)
	w := csv.NewWriter(f)
	must(w.Write([]string{"calculation", "energy_hartree", "minus_gaussian_kj_mol", "minus_gaussian_kcal_mol", "basis_functions"}))
	must(w.Write([]string{"Gaussian 16 C.01 reference", fmt.Sprintf("%.12f", r.Energy), "0", "0", strconv.Itoa(r.BasisFunctions)}))
	fmt.Printf("Gaussian reference: %.12f Eh (%d basis functions)\n", r.Energy, r.BasisFunctions)
	for _, s := range samples {
		must(w.Write([]string{s.Name, fmt.Sprintf("%.12f", s.Energy), fmt.Sprintf("%.9f", s.DeltaKJ), fmt.Sprintf("%.9f", s.DeltaKcal), strconv.Itoa(s.BasisFunctions)}))
		fmt.Printf("%s: %.12f Eh; delta = %.6f kJ/mol (%.6f kcal/mol)\n", s.Name, s.Energy, s.DeltaKJ, s.DeltaKcal)
		if s.Geometry != nil {
			fmt.Printf("  C-C %.9f A, delta C-C %+.9f A, mean C-H %.9f A, maximum pair-distance error %.9f A\n", s.Geometry.CC, s.Geometry.CCMinusGaussian, s.Geometry.MeanCH, s.Geometry.MaxPairDistanceErr)
		}
	}
	w.Flush()
	must(w.Error())
	must(f.Close())
}

func main() {
	if len(os.Args) < 3 {
		must(fmt.Errorf("usage: compare prepare RUN | compare report RUN BASELINE | compare report-psi4 RUN ORCA_RUN"))
	}
	dir := os.Args[2]
	r := gaussian(dir)
	switch os.Args[1] {
	case "prepare":
		var b strings.Builder
		fmt.Fprintf(&b, "%d\nGaussian final archive geometry, E %.12f Hartree\n", len(r.Atoms), r.Energy)
		for _, a := range r.Atoms {
			fmt.Fprintf(&b, "%s %.12f %.12f %.12f\n", a.Element, a.XYZ[0], a.XYZ[1], a.XYZ[2])
		}
		must(os.WriteFile(filepath.Join(dir, "gaussian-final.xyz"), []byte(b.String()), 0644))
		writeJSON(filepath.Join(dir, "gaussian-reference.json"), r)
	case "report":
		if len(os.Args) != 4 {
			must(fmt.Errorf("baseline run is required"))
		}
		baseline := os.Args[3]
		samples := []sample{
			orca("ORCA original 5D smoke", filepath.Join(baseline, "orca.out"), filepath.Join(baseline, "et_opt_5d.xyz"), r, true),
			orca("ORCA NORI/DefGrid3/VeryTightSCF/TightOpt", filepath.Join(dir, "orca.out"), filepath.Join(dir, "et_opt_5d.xyz"), r, true),
			orca("ORCA tightened 5D at Gaussian final geometry", filepath.Join(dir, "gaussian_geometry.out"), "", r, false),
		}
		report(dir, r, samples, "Gaussian Cartesian 6D / 42 functions vs ORCA spherical 5D / 40 functions; grid algorithms also differ")
	case "report-psi4":
		if len(os.Args) != 4 {
			must(fmt.Errorf("ORCA comparison run is required"))
		}
		orcaDir := os.Args[3]
		if read(filepath.Join(dir, "ET.reference.LOG")) != read(filepath.Join(orcaDir, "ET.reference.LOG")) {
			must(fmt.Errorf("Psi4 and ORCA comparisons must use the same Gaussian reference"))
		}
		samples := []sample{
			orca("ORCA tightened 5D Opt", filepath.Join(orcaDir, "orca.out"), filepath.Join(orcaDir, "et_opt_5d.xyz"), r, true),
			orca("ORCA tightened 5D at Gaussian final geometry", filepath.Join(orcaDir, "gaussian_geometry.out"), "", r, false),
		}
		for _, name := range []string{"sp-6d", "sp-5d", "sp-6d-dense", "opt-6d"} {
			samples = append(samples, psi4(dir, name, r))
		}
		report(dir, r, samples, "Psi4 6D preserves the reference orbital basis representation; ORCA and Psi4 5D are diagnostic controls, not equivalent conditions. Quadrature algorithms and optimization/convergence settings differ; no general Gaussian compatibility claim.")
	default:
		must(fmt.Errorf("unknown command"))
	}
}
