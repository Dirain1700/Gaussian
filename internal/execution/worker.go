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
	Finish(context.Context, jobs.Work, jobs.Outcome) error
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
		return q.Finish(ctx, w, badCalculation)
	}
	tick := time.NewTicker(2 * time.Second)
	defer tick.Stop()
	if !resume {
		log.Printf("starting job %s (run %s)", w.ID, w.RunID)
		done := make(chan error, 1)
		go func() { done <- launch(ctx, c, w, dir, unit) }()
	launching:
		for {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case err := <-done:
				if err != nil {
					log.Printf("job %s: %v", w.ID, err)
				}
				break launching
			case <-tick.C:
				if err := progress.publish(ctx, q); err != nil {
					log.Printf("job %s: publish progress: %v", w.ID, err)
				}
			}
		}
	}
	// Loss of the launcher or its D-Bus connection is not proof that the unit stopped.
	for {
		out, err := exec.CommandContext(ctx, "systemctl", "--user", "show", "-p", "ActiveState", "--value", unit).Output()
		if err != nil {
			return fmt.Errorf("cannot inspect %s: %w", unit, err)
		}
		state := strings.TrimSpace(string(out))
		if state == "inactive" || state == "failed" {
			break
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-tick.C:
			if valid {
				if err := progress.publish(ctx, q); err != nil {
					return err
				}
			}
		}
	}
	if !valid {
		return q.Finish(ctx, w, badCalculation)
	}
	if err := progress.publish(ctx, q); err != nil {
		return err
	}
	outcome := progress.outcome()
	if err := q.Finish(ctx, w, outcome); err != nil {
		return err
	} // durable files allow a retry without a new calculation
	log.Printf("job %s: %s", w.ID, outcome.State)
	if outcome.State != "succeeded" {
		return fmt.Errorf("job %s: %s", w.ID, outcome.Message)
	}
	return nil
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
