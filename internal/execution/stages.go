package execution

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"

	"gaussian/internal/input"
	"gaussian/internal/jobs"
)

// stagePlan is passed only by the worker, in its private run directory.
// The transient unit contains this Go process and every Python child.
type stagePlan struct {
	Job, Run, Hash, Python string
	Resources              jobs.Resources
}

func (p stagePlan) work() jobs.Work {
	return jobs.Work{ID: p.Job, RunID: p.Run, Hash: p.Hash}
}

func writeRecord(path string, value any) error {
	raw, err := json.Marshal(value)
	if err != nil {
		return err
	}
	return os.WriteFile(path, raw, 0600)
}

func pointDir(dir string, index int) string {
	return filepath.Join(dir, "points", fmt.Sprintf("%05d", index))
}

// RunStages is the internal entry point inside an already resource-limited unit.
func RunStages(dir string) error {
	var p stagePlan
	if err := readRecord(filepath.Join(dir, "plan.json"), &p); err != nil {
		return err
	}
	w := p.work()
	if !jobs.ValidID(w.ID) || !jobs.ValidID(w.RunID) || !filepath.IsAbs(p.Python) || !p.Resources.Valid() {
		return errors.New("invalid stage plan")
	}
	raw, err := os.ReadFile(filepath.Join(dir, "calculation.json"))
	if err != nil {
		return err
	}
	if fmt.Sprintf("%x", sha256.Sum256(raw)) != w.Hash {
		return errors.New("stored calculation hash mismatch")
	}
	var calc jobs.Calculation
	if err := json.Unmarshal(raw, &calc); err != nil {
		return err
	}
	if calc.Profile != jobs.StagedProfile {
		return errors.New("unsupported stage plan profile")
	}
	switch calc.Task {
	case "freq":
		_, err = p.runStage(dir, "stage", calc, "freq", nil, nil, true)
		return err
	case "opt_freq":
		opt, err := p.runStage(dir, "stage", calc, "opt", nil, nil, true)
		if err != nil {
			return err
		}
		_, err = p.runStage(dir, "freq", calc, "freq", nil, opt.Atoms, false)
		return err
	case "scan":
		if calc.Scan == nil || calc.Scan.Steps < 1 || calc.Scan.Steps >= input.MaxScanPoints {
			return errors.New("invalid saved Scan")
		}
		if err := os.Mkdir(filepath.Join(dir, "points"), 0700); err != nil {
			return err
		}
		var atoms []input.Atom
		for i := 0; i <= calc.Scan.Steps; i++ {
			stageDir := pointDir(dir, i)
			out, err := p.runStage(dir, filepath.Join("points", filepath.Base(stageDir)), calc, "scan_point", &i, atoms, true)
			if err != nil {
				return fmt.Errorf("scan point %d: %w", i, err)
			}
			atoms = out.Atoms
			if i > 0 {
				// Keep only the newest converged point's wavefunction. Its result
				// and manifest have already been verified before removing the old one.
				for _, name := range []string{"final.npy", "final.fchk"} {
					err := os.Remove(filepath.Join(pointDir(dir, i-1), name))
					if err != nil && !errors.Is(err, os.ErrNotExist) {
						return err
					}
				}
			}
		}
		return nil
	default:
		return errors.New("unsupported stage plan task")
	}
}

func (p stagePlan) runStage(dir, output string, calc jobs.Calculation, stage string, point *int, geometry []input.Atom, export bool) (jobs.Outcome, error) {
	outDir := filepath.Join(dir, output)
	request := outDir + ".request.json"
	if err := writeRecord(request, map[string]any{"schema_version": 2, "job_id": p.Job, "run_id": p.Run,
		"calculation_sha256": p.Hash, "stage": stage, "point_index": point, "geometry": geometry, "export": export}); err != nil {
		return jobs.Outcome{}, err
	}
	args := []string{"-E", "-s", "-m", "runner.psi4_runner", request, filepath.Join(dir, "calculation.json"), outDir}
	args = append(args, runnerResourceArgs(p.Resources)...)
	cmd := exec.Command(p.Python, args...)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		return jobs.Outcome{}, err
	}
	out := inspectStage(outDir, p.work(), calc, stage, point, geometry, export)
	if out.State != "succeeded" {
		return out, errors.New(out.Message)
	}
	return out, nil
}

func runnerResourceArgs(r jobs.Resources) []string {
	return []string{"--threads", strconv.Itoa(r.Threads()), "--memory-mib", strconv.Itoa(r.InternalMiB),
		"--check-cgroup-cores", strconv.Itoa(r.Cores), "--check-cgroup-mib", strconv.Itoa(r.MemoryMiB)}
}

// runProgress reads each published point at most once per supervisor lifetime.
// Reconciliation after restart replays validated points without repeating a calculation.
type runProgress struct {
	work jobs.Work
	calc jobs.Calculation
	dir  string
	next int
	opt  *jobs.Outcome
}

func (p *runProgress) publish(ctx context.Context, q Queue) error {
	if p.calc.Scan != nil {
		for p.next <= p.calc.Scan.Steps {
			out := inspectStage(pointDir(p.dir, p.next), p.work, p.calc, "scan_point", &p.next, nil, false)
			if out.State != "succeeded" {
				break
			}
			actual, _ := p.calc.Scan.ScanActual(out.Atoms, p.next)
			point := jobs.ScanPoint{Index: p.next, Target: p.calc.Scan.Target(p.next), Actual: actual, Energy: *out.Energy, Atoms: out.Atoms}
			if err := q.RecordPoint(ctx, p.work, point); err != nil {
				return err
			}
			p.next++
		}
	}
	if p.calc.Task == "opt_freq" && p.opt == nil {
		out := inspectStage(filepath.Join(p.dir, "stage"), p.work, p.calc, "opt", nil, nil, true)
		if out.State == "succeeded" {
			out.State = "running"
			if err := q.RecordOutcome(ctx, p.work, out); err != nil {
				return err
			}
			p.opt = &out
		}
	}
	return nil
}

func (p *runProgress) outcome() jobs.Outcome {
	switch p.calc.Task {
	case "freq":
		return inspectStage(filepath.Join(p.dir, "stage"), p.work, p.calc, "freq", nil, nil, true)
	case "opt_freq":
		if p.opt == nil {
			return inspectStage(filepath.Join(p.dir, "stage"), p.work, p.calc, "opt", nil, nil, true)
		}
		freq := inspectStage(filepath.Join(p.dir, "freq"), p.work, p.calc, "freq", nil, p.opt.Atoms, false)
		freq.Export = p.opt.Export
		if freq.State != "succeeded" {
			freq.Atoms, freq.Energy = p.opt.Atoms, p.opt.Energy
			freq.Message = "Optは収束しましたが、Freqは完了しませんでした。 " + freq.Message
		} else {
			freq.Message = p.opt.Message
		}
		return freq
	case "scan":
		if p.calc.Scan == nil {
			return failed("保存したScan条件を読めません")
		}
		if p.next > p.calc.Scan.Steps {
			i := p.next - 1
			return inspectStage(pointDir(p.dir, i), p.work, p.calc, "scan_point", &i, nil, true)
		}
		out := inspectStage(pointDir(p.dir, p.next), p.work, p.calc, "scan_point", &p.next, nil, false)
		out.Message = fmt.Sprintf("Scan点 %d（0始まり）で停止。 %s", p.next, out.Message)
		if p.next > 0 {
			i := p.next - 1
			last := inspectStage(pointDir(p.dir, i), p.work, p.calc, "scan_point", &i, nil, true)
			out.Export, out.Energy, out.Atoms = last.Export, last.Energy, last.Atoms
		}
		return out
	default:
		return inspect(p.work, p.dir)
	}
}
