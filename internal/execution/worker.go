// Package execution supervises one fixed runner stage per registered job.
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
	"strconv"
	"strings"
	"syscall"
	"time"

	"gaussian/internal/config"
	"gaussian/internal/jobs"
)

type Queue interface {
	Next(context.Context, string, jobs.Resources) (jobs.Work, bool, error)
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
	if !resume {
		log.Printf("starting job %s (run %s)", w.ID, w.RunID)
		err := launch(ctx, c, w, dir, unit)
		if ctx.Err() != nil {
			return ctx.Err()
		} // reconcile on next startup
		if err != nil {
			log.Printf("job %s: %v", w.ID, err)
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
		case <-time.After(2 * time.Second):
		}
	}
	outcome := inspect(w, dir)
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
	if fmt.Sprintf("%x", sha256.Sum256(w.Calculation)) != w.Hash {
		return errors.New("stored calculation hash mismatch")
	}
	r := w.Confirmation.Resources
	if !r.Valid() || w.Confirmation.Hours < 1 || w.Confirmation.Hours > jobs.MaxHours {
		return errors.New("invalid saved resource limits")
	}
	if w.Stage != "opt" && w.Stage != "single_point" {
		return errors.New("unsupported saved stage")
	}
	request, err := json.Marshal(map[string]any{"schema_version": 1, "job_id": w.ID, "run_id": w.RunID, "stage": w.Stage, "calculation_sha256": w.Hash})
	if err != nil {
		return err
	}
	req := filepath.Join(dir, "request.json")
	calc := filepath.Join(dir, "calculation.json")
	if err = os.WriteFile(req, request, 0600); err != nil {
		return err
	}
	if err = os.WriteFile(calc, w.Calculation, 0600); err != nil {
		return err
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
		"-p", "StandardOutput=append:" + filepath.Join(dir, "runner.log"), "-p", "StandardError=inherit",
		"--", c.Python, "-E", "-s", "-m", "runner.psi4_runner", req, calc, filepath.Join(dir, "stage"),
		"--threads", strconv.Itoa(r.Cores), "--memory-mib", strconv.Itoa(r.InternalMiB), "--check-cgroup-mib", strconv.Itoa(r.MemoryMiB)}
	cmd := exec.CommandContext(ctx, "systemd-run", args...)
	cmd.Stdout = file
	cmd.Stderr = file
	return cmd.Run()
}
