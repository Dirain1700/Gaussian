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
	dir = filepath.Join(dir, "stage")
	fail := func(message string) jobs.Outcome { return jobs.Outcome{State: "failed", Message: message} }
	var result struct {
		identity
		Status string   `json:"compute_status"`
		Energy *float64 `json:"energy_eh"`
		SCF    bool     `json:"scf_converged"`
		Opt    bool     `json:"opt_converged"`
		Atoms  []struct {
			Element string
			XYZ     []float64
		}
		Units, Angular, Manifest string
		Functions                int `json:"basis_functions"`
		Error                    string
	}
	expected := identity{1, w.ID, w.RunID, w.Stage, w.Hash, "psi4", "1.11", "rks-b3lyp-6d-direct-v1"}
	if err := readRecord(filepath.Join(dir, "result.json"), &result); err != nil {
		return jobs.Outcome{State: "interrupted", Message: "終端結果がありません。実行ディレクトリの unit.log・runner.log を確認してください。自動再実行はしません。"}
	}
	if result.identity != expected {
		return fail("計算結果の識別子または条件が一致しません")
	}
	if result.Status == "failed" {
		return fail(result.Error)
	}
	if result.Status != "converged" || !result.SCF || (w.Stage == "opt" && !result.Opt) || result.Energy == nil || math.IsInf(*result.Energy, 0) || result.Units != "angstrom" || result.Angular != "6D" {
		return fail("収束状態・単位・基底表現を確認できません")
	}
	var calc struct{ Atoms []input.Atom }
	if err := json.Unmarshal(w.Calculation, &calc); err != nil || len(calc.Atoms) == 0 || len(result.Atoms) != len(calc.Atoms) {
		return fail("原子数が一致しません")
	}
	nbf := 0
	for i, a := range result.Atoms {
		if a.Element != calc.Atoms[i].Element || len(a.XYZ) != 3 {
			return fail("結果の構造が不正です")
		}
		if a.Element == "C" {
			nbf += 15
		} else {
			nbf += 2
		}
	}
	if result.Functions != nbf {
		return fail("基底関数数が一致しません")
	}
	outcome := jobs.Outcome{State: "succeeded", Energy: result.Energy, Export: "incomplete"}
	if result.Manifest == "manifest.json" && validManifest(dir, expected) {
		outcome.Export = "complete"
	} else {
		outcome.Message = "計算は収束しましたが、波動関数出力の一部を確認できません。"
	}
	return outcome
}

func validManifest(dir string, expected identity) bool {
	var manifest struct {
		identity
		Artifacts []struct {
			Kind, Status, Path, SHA256 string
			Size                       int64 `json:"size_bytes"`
		}
	}
	if err := readRecord(filepath.Join(dir, "manifest.json"), &manifest); err != nil || manifest.identity != expected || len(manifest.Artifacts) != 2 {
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
