// Package execution supervises a resource-limited unit per registered job.
package execution

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"gaussian/internal/config"
	"gaussian/internal/jobs"
)

type Queue interface {
	Next(context.Context, string, jobs.Resources) (jobs.Work, bool, error)
	RecordPoint(context.Context, jobs.Work, jobs.ScanPoint) error
	RecordOutcome(context.Context, jobs.Work, jobs.Outcome) error
	CancelRequested(context.Context, jobs.Work) (bool, error)
	Finish(context.Context, jobs.Work, jobs.Outcome) (string, error)
}

func Run(ctx context.Context, q Queue, c config.Worker, once bool) error {
	if err := os.MkdirAll(c.WorkDir, 0700); err != nil {
		return err
	}
	lock, err := os.OpenFile(filepath.Join(c.WorkDir, "worker.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer func() { _ = lock.Close() }()
	if err = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return fmt.Errorf("lock worker directory: %w", err)
	}
	for _, p := range []string{c.Python, filepath.Join(c.RunnerRoot, "runner/psi4_runner/__main__.py")} {
		if _, err := os.Stat(p); err != nil {
			return err
		}
	}
	if _, err := exec.LookPath("systemd-run"); err != nil {
		return err
	}
	if err := exec.CommandContext(ctx, "systemctl", "--user", "show", "--property=Version", "--value").Run(); err != nil {
		return fmt.Errorf("user systemd unavailable: %w", err)
	}
	host, err := os.Hostname()
	if err != nil {
		return err
	}
	owner := host + ":" + c.WorkDir
	for ctx.Err() == nil {
		w, resume, err := q.Next(ctx, owner, c.Resources)
		if err == nil && w.ID != "" {
			err = process(ctx, q, c, w, resume)
		}
		if once {
			return err
		}
		if ctx.Err() != nil {
			break
		}
		if err != nil {
			log.Printf("worker: %v", err)
		}
		select {
		case <-ctx.Done():
		case <-time.After(2 * time.Second):
		}
	}
	return nil
}

func process(ctx context.Context, q Queue, c config.Worker, w jobs.Work, resume bool) error {
	dir := filepath.Join(c.WorkDir, w.RunID)
	unit := "gaussian-" + w.RunID + ".service"
	progress := runProgress{work: w, dir: dir}
	valid := json.Unmarshal(w.Calculation, &progress.calc) == nil && fmt.Sprintf("%x", sha256.Sum256(w.Calculation)) == w.Hash
	if progress.calc.Profile == jobs.StagedProfile {
		valid = valid && progress.calc.Task == w.Stage
	}
	badCalculation := failed("保存した計算条件の完全性を確認できません")
	if !resume && !valid {
		_, err := q.Finish(ctx, w, badCalculation)
		return err
	}
	var launching <-chan struct{}
	if !resume {
		log.Printf("starting job %s (run %s)", w.ID, w.RunID)
		done := make(chan struct{})
		go func() {
			defer close(done)
			if err := launch(ctx, c, w, dir, unit); err != nil && ctx.Err() == nil {
				log.Printf("job %s: %v", w.ID, err)
			}
		}()
		launching = done
	}
	if err := progress.waitForUnit(ctx, q, unit, launching, valid); err != nil {
		return err
	}
	outcome := badCalculation
	if valid {
		if err := progress.publish(ctx, q); err != nil {
			return err
		}
		outcome = progress.outcome()
	}
	state, err := q.Finish(ctx, w, outcome)
	if err != nil {
		return err
	} // durable files allow a retry without a new calculation
	log.Printf("job %s: %s", w.ID, state)
	if state != "succeeded" && state != "cancelled" {
		return fmt.Errorf("job %s: %s", w.ID, outcome.Message)
	}
	return nil
}

func (p *runProgress) waitForUnit(ctx context.Context, q Queue, unit string, launching <-chan struct{}, valid bool) error {
	tick := time.NewTicker(2 * time.Second)
	defer tick.Stop()
	stopping := false
	for {
		// A missing unit is not terminal while systemd-run might still start it.
		// Once the launcher exits, check the unit itself, not the client's exit code.
		if launching == nil {
			active, err := unitActive(ctx, unit)
			if err != nil {
				return err
			}
			if !active {
				return nil
			}
		}
		select {
		case <-ctx.Done():
			if launching != nil {
				<-launching // reap the context-cancelled client before releasing the worker lock
			}
			return ctx.Err()
		case <-launching:
			launching = nil
		case <-tick.C:
			if !stopping {
				requested, err := q.CancelRequested(ctx, p.work)
				if err != nil {
					log.Printf("job %s: read cancellation: %v", p.work.ID, err)
				}
				stopping = requested
			}
			if stopping {
				if err := stopUnit(ctx, unit); err != nil {
					log.Printf("job %s: stop unit: %v", p.work.ID, err)
				}
			} else if valid {
				if err := p.publish(ctx, q); err != nil {
					log.Printf("job %s: publish progress: %v", p.work.ID, err)
				}
			}
		}
	}
}

func unitActive(ctx context.Context, unit string) (bool, error) {
	out, err := exec.CommandContext(ctx, "systemctl", "--user", "show", "-p", "ActiveState", "--value", unit).Output()
	if err != nil {
		return false, fmt.Errorf("cannot inspect %s: %w", unit, err)
	}
	switch strings.TrimSpace(string(out)) {
	case "inactive", "failed":
		return false, nil
	case "":
		return false, fmt.Errorf("cannot determine state of %s", unit)
	default:
		return true, nil
	}
}

func stopUnit(ctx context.Context, unit string) error {
	active, err := unitActive(ctx, unit)
	if err != nil || !active {
		return err
	}
	// systemd stops the whole cgroup, including an in-flight Psi4 child.
	return exec.CommandContext(ctx, "systemctl", "--user", "stop", unit).Run()
}

func launch(ctx context.Context, c config.Worker, w jobs.Work, dir, unit string) error {
	if err := os.Mkdir(dir, 0700); err != nil {
		return err
	}
	r := w.Confirmation.Resources
	if !r.Valid() || w.Confirmation.Hours < 1 || w.Confirmation.Hours > jobs.MaxHours {
		return errors.New("invalid saved resource limits")
	}
	calc := filepath.Join(dir, "calculation.json")
	if err := os.WriteFile(calc, w.Calculation, 0600); err != nil {
		return err
	}
	var command []string
	switch w.Stage {
	case "opt", "single_point":
		req := filepath.Join(dir, "request.json")
		if err := writeRecord(req, map[string]any{"schema_version": 1, "job_id": w.ID, "run_id": w.RunID, "stage": w.Stage, "calculation_sha256": w.Hash}); err != nil {
			return err
		}
		command = []string{c.Python, "-E", "-s", "-m", "runner.psi4_runner", req, calc, filepath.Join(dir, "stage")}
		command = append(command, runnerResourceArgs(r)...)
	case "freq", "opt_freq", "scan":
		if err := writeRecord(filepath.Join(dir, "plan.json"), stagePlan{Job: w.ID, Run: w.RunID, Hash: w.Hash, Python: c.Python, Resources: r}); err != nil {
			return err
		}
		// The build can replace the executable on disk before this worker is
		// restarted. Execute this worker's image, not the replacement.
		exe := fmt.Sprintf("/proc/%d/exe", os.Getpid())
		command = []string{exe, "run-stages", dir}
	default:
		return errors.New("unsupported saved stage")
	}
	file, err := os.OpenFile(filepath.Join(dir, "unit.log"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer func() { _ = file.Close() }()
	args := []string{"--user", "--wait", "--collect", "--unit=" + unit, "--service-type=exec",
		"--working-directory=" + c.RunnerRoot, "-p", "UMask=0077", "-p", "KillMode=control-group", "-p", "TimeoutStopSec=5s",
		"-p", fmt.Sprintf("MemoryMax=%dM", r.MemoryMiB), "-p", "MemorySwapMax=0", "-p", fmt.Sprintf("CPUQuota=%d%%", r.Cores*100),
		"-p", fmt.Sprintf("RuntimeMaxSec=%dh", w.Confirmation.Hours),
		"-p", "StandardOutput=append:" + filepath.Join(dir, "runner.log"), "-p", "StandardError=inherit"}
	if c.CPUWeight != 0 {
		args = append(args, "-p", fmt.Sprintf("CPUWeight=%d", c.CPUWeight))
	}
	args = append(args, "--")
	args = append(args, command...)
	cmd := exec.CommandContext(ctx, "systemd-run", args...)
	cmd.Stdout = file
	cmd.Stderr = file
	return cmd.Run()
}
