package execution

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gaussian/internal/jobs"
)

func TestResultRequiresIdentityAndPreservesEnergyOnExportFailure(t *testing.T) {
	dir := t.TempDir()
	w := jobs.Work{ID: "job", RunID: "run", Stage: "opt", Hash: "hash", Calculation: []byte(`{"atoms":[{"element":"H"},{"element":"H"}]}`)}
	if out := inspect(w, dir); out.State != "interrupted" || out.Energy != nil {
		t.Fatalf("missing result: %+v", out)
	}
	if err := os.Mkdir(filepath.Join(dir, "stage"), 0700); err != nil {
		t.Fatal(err)
	}
	raw := `{"job_id":"job","run_id":"run","schema_version":1,"stage":"opt","calculation_sha256":"hash","engine":"psi4","engine_version":"1.11","profile":"rks-b3lyp-6d-direct-v1","compute_status":"converged","energy_eh":-1.1,"scf_converged":true,"opt_converged":true,"angular":"6D","units":"angstrom","basis_functions":4,"atoms":[{"element":"H","xyz":[0,0,0]},{"element":"H","xyz":[0,0,0.7]}],"manifest":"manifest.json"}`
	file := filepath.Join(dir, "stage", "result.json")
	if err := os.WriteFile(file, []byte(raw), 0600); err != nil {
		t.Fatal(err)
	}
	out := inspect(w, dir)
	if out.State != "succeeded" || out.Export != "incomplete" || out.Energy == nil || *out.Energy != -1.1 {
		t.Fatalf("missing manifest: %+v", out)
	}
	if err := os.WriteFile(file, []byte(strings.Replace(raw, `"run_id":"run"`, `"run_id":"other"`, 1)), 0600); err != nil {
		t.Fatal(err)
	}
	if out := inspect(w, dir); out.State != "failed" || out.Energy != nil {
		t.Fatalf("mismatched run: %+v", out)
	}
}
