package execution

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"slices"

	"gaussian/internal/input"
	"gaussian/internal/jobs"
)

type identity struct {
	Schema  int    `json:"schema_version"`
	Job     string `json:"job_id"`
	Run     string `json:"run_id"`
	Stage   string `json:"stage"`
	Hash    string `json:"calculation_sha256"`
	Engine  string `json:"engine"`
	Version string `json:"engine_version"`
	Profile string `json:"profile"`
	Point   *int   `json:"point_index"`
}

func (i identity) matches(other identity) bool {
	if (i.Point == nil) != (other.Point == nil) || (i.Point != nil && *i.Point != *other.Point) {
		return false
	}
	i.Point, other.Point = nil, nil
	return i == other
}

func readRecord(path string, v any) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	const limit = 2 << 20
	raw, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return err
	}
	if len(raw) > limit {
		return errors.New("oversize runner metadata")
	}
	return json.Unmarshal(raw, v)
}

func inspect(w jobs.Work, dir string) jobs.Outcome {
	var calc jobs.Calculation
	if err := json.Unmarshal(w.Calculation, &calc); err != nil {
		return failed("保存した計算条件を読めません")
	}
	return inspectStage(filepath.Join(dir, "stage"), w, calc, w.Stage, nil, nil, true)
}

func failed(message string) jobs.Outcome {
	return jobs.Outcome{State: "failed", Message: message}
}

func inspectStage(dir string, w jobs.Work, calc jobs.Calculation, stage string, index *int, start []input.Atom, checkExport bool) jobs.Outcome {
	var result struct {
		identity
		Status string   `json:"compute_status"`
		Energy *float64 `json:"energy_eh"`
		SCF    bool     `json:"scf_converged"`
		Opt    bool     `json:"opt_converged"`
		Atoms  []struct {
			Element string
			XYZ     []*float64
		}
		Units, Angular, Manifest string
		Functions                int             `json:"basis_functions"`
		Target                   *float64        `json:"target"`
		Frequency                *jobs.Frequency `json:"frequency"`
		Error                    string
	}
	expected := identity{Schema: 1, Job: w.ID, Run: w.RunID, Stage: stage, Hash: w.Hash,
		Engine: "psi4", Version: "1.11", Profile: jobs.LegacyProfile}
	if calc.Profile == jobs.StagedProfile {
		expected.Schema, expected.Profile, expected.Point = 2, calc.Profile, index
	}
	if err := readRecord(filepath.Join(dir, "result.json"), &result); err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			return failed("終端結果を読めません")
		}
		return jobs.Outcome{State: "interrupted", Message: "終端結果がありません。実行ディレクトリの unit.log・runner.log を確認してください。自動再実行はしません。"}
	}
	if !result.matches(expected) {
		return failed("計算結果の識別子または条件が一致しません")
	}
	if result.Status == "failed" {
		return failed(result.Error)
	}
	if result.Status != "converged" || !result.SCF || ((stage == "opt" || stage == "scan_point") && !result.Opt) ||
		result.Energy == nil || !finite(*result.Energy) || result.Units != "angstrom" || result.Angular != "6D" {
		return failed("収束状態・単位・基底表現を確認できません")
	}
	if len(calc.Atoms) == 0 || len(result.Atoms) != len(calc.Atoms) {
		return failed("原子数が一致しません")
	}
	atoms := make([]input.Atom, len(result.Atoms))
	nbf := 0
	for i, a := range result.Atoms {
		if a.Element != calc.Atoms[i].Element || len(a.XYZ) != 3 {
			return failed("結果の構造が不正です")
		}
		atoms[i].Element = a.Element
		for j, value := range a.XYZ {
			if value == nil || !finite(*value) {
				return failed("結果の座標が不正です")
			}
			atoms[i].XYZ[j] = *value
		}
		nbf += input.BasisFunctions(a.Element, calc.Basis)
	}
	if nbf == 0 || result.Functions != nbf {
		return failed("基底関数数が一致しません")
	}
	if index != nil {
		if calc.Scan == nil {
			return failed("保存したScan条件を読めません")
		}
		if _, ok := calc.Scan.ScanActual(atoms, *index); !ok || result.Target == nil || math.Abs(*result.Target-calc.Scan.Target(*index)) > 1e-10 {
			return failed("Scanの目標値と収束後の座標が一致しません")
		}
	}
	if stage == "freq" {
		if start == nil {
			start = calc.Atoms
		}
		if !slices.EqualFunc(atoms, start, samePosition) || !validFrequency(result.Frequency, calc.Derivative, atoms) {
			return failed("指定構造の振動解析結果を確認できません")
		}
	}
	outcome := jobs.Outcome{State: "succeeded", Energy: result.Energy, Atoms: atoms, Frequency: result.Frequency}
	if checkExport {
		outcome.Export = "complete"
		if result.Manifest != "manifest.json" || !validManifest(dir, expected) {
			outcome.Export = "incomplete"
			outcome.Message = "計算は収束しましたが、波動関数出力の一部を確認できません。"
		}
	}
	return outcome
}

func samePosition(a, b input.Atom) bool {
	if a.Element != b.Element {
		return false
	}
	for i, value := range a.XYZ {
		if math.Abs(value-b.XYZ[i]) > 1e-6 {
			return false
		}
	}
	return true
}

func finite(v float64) bool { return !math.IsNaN(v) && !math.IsInf(v, 0) }

func validFrequency(f *jobs.Frequency, derivative string, atoms []input.Atom) bool {
	if f == nil || f.Derivative != derivative || f.Modes == nil ||
		!finite(f.Temperature) || !finite(f.Pressure) || f.Temperature <= 0 || f.Pressure <= 0 {
		return false
	}
	// A monatomic species has no modes. A linear molecule has one fewer
	// rotational degree of freedom than a nonlinear molecule.
	n := len(atoms)
	if n == 1 && len(f.Modes) != 0 || n == 2 && len(f.Modes) != 1 ||
		n > 2 && len(f.Modes) != 3*n-6 && len(f.Modes) != 3*n-5 {
		return false
	}
	imag := 0
	for _, mode := range f.Modes {
		if !finite(mode.Wavenumber) || mode.IR != nil && (!finite(*mode.IR) || *mode.IR < 0) {
			return false
		}
		if mode.Wavenumber < 0 {
			imag++
		}
	}
	for _, value := range []*float64{f.ZPVE, f.Enthalpy, f.Gibbs} {
		if value != nil && !finite(*value) {
			return false
		}
	}
	return f.Imaginary == imag
}

func validManifest(dir string, expected identity) bool {
	var manifest struct {
		identity
		Artifacts []struct {
			Kind, Status, Path, SHA256 string
			Size                       int64 `json:"size_bytes"`
		}
	}
	if err := readRecord(filepath.Join(dir, "manifest.json"), &manifest); err != nil || !manifest.matches(expected) || len(manifest.Artifacts) != 2 {
		return false
	}
	seen := map[string]bool{}
	for _, a := range manifest.Artifacts {
		if seen[a.Kind] || (a.Kind != "fchk" && a.Kind != "npy") || a.Status != "written" || a.Path != "final."+a.Kind || a.Size <= 0 {
			return false
		}
		seen[a.Kind] = true
		f, err := os.Open(filepath.Join(dir, a.Path))
		if err != nil {
			return false
		}
		h := sha256.New()
		size, err := io.Copy(h, f)
		_ = f.Close()
		if err != nil || size != a.Size || fmt.Sprintf("%x", h.Sum(nil)) != a.SHA256 {
			return false
		}
	}
	return true
}
