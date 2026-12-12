package config

import (
	"encoding/json"
	"fmt"
	"gaussian/internal/jobs"
	"io"
	"os"
	"path/filepath"
)

// Paths are relative to this file, independent of the service working directory.
type Worker struct {
	jobs.Resources
	Python       string `json:"python"`
	RunnerRoot   string `json:"runner_root"`
	WorkDir      string `json:"work_dir"`
	DefaultHours int    `json:"default_hours"`
	MaxHours     int    `json:"max_hours"`
}

func ReadWorker(path string) (Worker, error) {
	var c Worker
	f, err := os.Open(path)
	if err != nil {
		return c, err
	}
	defer func() { _ = f.Close() }()
	dec := json.NewDecoder(f)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&c); err != nil {
		return c, err
	}
	if dec.Decode(new(any)) != io.EOF {
		return c, fmt.Errorf("expected one configuration object")
	}
	if !c.Valid() || c.DefaultHours < 1 || c.DefaultHours > c.MaxHours || c.MaxHours > jobs.MaxHours {
		return c, fmt.Errorf("invalid CPU, memory or time limits in %s", path)
	}
	base, err := filepath.Abs(filepath.Dir(path))
	if err != nil {
		return c, err
	}
	for _, p := range []*string{&c.Python, &c.RunnerRoot, &c.WorkDir} {
		if *p == "" {
			return c, fmt.Errorf("python, runner_root and work_dir are required")
		}
		if !filepath.IsAbs(*p) {
			*p = filepath.Join(base, *p)
		}
	}
	return c, nil
}

func (c Worker) Policy() string {
	if c.Cores == 1 && c.MemoryMiB == 1024 && c.InternalMiB == 512 && c.DefaultHours == 24 && c.MaxHours == jobs.MaxHours {
		return jobs.Policy
	}
	return fmt.Sprintf("%s-%d-%d-%d-%d-%d", jobs.Policy, c.Cores, c.MemoryMiB, c.InternalMiB, c.DefaultHours, c.MaxHours)
}
