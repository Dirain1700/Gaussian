package config

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"gaussian/internal/jobs"
)

// Paths are relative to this file, independent of the service working directory.
type Worker struct {
	jobs.Resources
	CPUWeight    int    `json:"cpu_weight"`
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
	if !c.Valid() || c.CPUWeight < 0 || c.CPUWeight > 10000 ||
		c.DefaultHours < 1 || c.DefaultHours > c.MaxHours || c.MaxHours > jobs.MaxHours {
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
	policy := jobs.Policy
	if c.Cores != 1 || c.MemoryMiB != 1024 || c.InternalMiB != 512 || c.DefaultHours != 24 || c.MaxHours != jobs.MaxHours {
		policy = fmt.Sprintf("%s-%d-%d-%d-%d-%d", policy, c.Cores, c.MemoryMiB, c.InternalMiB, c.DefaultHours, c.MaxHours)
	}
	if c.Threads() != c.Cores {
		policy = fmt.Sprintf("%s-t%d", policy, c.Threads())
	}
	return policy
}
