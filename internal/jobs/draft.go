// Package jobs describes the input and execution conditions shown before submission.
package jobs

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"time"

	"gaussian/internal/input"
)

var (
	ErrMissing           = errors.New("not found")
	ErrExpired           = errors.New("draft expired")
	ErrConflict          = errors.New("confirmed conditions or idempotency key do not match")
	ErrScanHessianUpdate = errors.New("invalid Scan Hessian update")
)

var uuidPattern = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

func ValidID(id string) bool { return uuidPattern.MatchString(id) }

const Policy = "psi4-1.11-tasks-v2"
const LegacyProfile = "rks-b3lyp-6d-direct-v1"
const StagedProfile = "closed-shell-cartesian-direct-v2"
const MaxHours = 168

type Resources struct {
	Cores         int `json:"cores"`
	EngineThreads int `json:"engine_threads,omitempty"`
	MemoryMiB     int `json:"job_memory_mib"`
	InternalMiB   int `json:"engine_memory_mib"`
}
type Original struct {
	Name   string `json:"name"`
	Size   int    `json:"byte_size"`
	SHA256 string `json:"sha256"`
}
type Draft struct {
	ID          string       `json:"id"`
	Revision    int          `json:"revision"`
	Policy      string       `json:"conditions_version"`
	Expires     time.Time    `json:"expires_at"`
	Original    Original     `json:"original"`
	Input       *input.Draft `json:"conditions"`
	Engine      string       `json:"engine"`
	Version     string       `json:"engine_version"`
	Profile     string       `json:"profile"`
	Derivative  string       `json:"frequency_derivative,omitempty"`
	Resources   Resources    `json:"effective_resources"`
	Hours       int          `json:"time_limit_hours"`
	Diagnostics []string     `json:"diagnostics"`
	CanSubmit   bool         `json:"can_submit"`
	JobID       *string      `json:"submitted_job_id"`
}

func NewDraft(name string, raw []byte, parsed *input.Draft, expires time.Time, resources Resources, hours int, policy string) Draft {
	profile, derivative := LegacyProfile, ""
	switch parsed.Stage {
	case "freq", "opt_freq":
		profile = StagedProfile
		derivative = "gradient_finite_difference"
		if parsed.Method == "HF" {
			derivative = "analytic_hessian"
		}
	case "scan":
		profile = StagedProfile
	}
	return Draft{Revision: 1, Policy: policy, Expires: expires, Original: Original{name, len(raw), fmt.Sprintf("%x", sha256.Sum256(raw))},
		Input: parsed, Engine: "psi4", Version: "1.11", Profile: profile, Derivative: derivative,
		Resources: resources.WithDefaultThreads(), Hours: hours, Diagnostics: []string{}, CanSubmit: true}
}

type Confirmation struct {
	DraftID   string    `json:"draft_id"`
	Revision  int       `json:"revision"`
	Policy    string    `json:"conditions_version"`
	Resources Resources `json:"effective_resources"`
	Hours     int       `json:"time_limit_hours"`
	Key       string    `json:"idempotency_key"`

	ScanHessianUpdate ScanHessianUpdate `json:"scan_hessian_update,omitempty"`
}

type ScanHessianUpdate string

const (
	ScanHessianBFGS ScanHessianUpdate = "bfgs"
	ScanHessianNone ScanHessianUpdate = "none"
)

// An omitted value and an explicit BFGS choice describe the same registration.
func (c *Confirmation) NormalizeScanHessianUpdate(stage string) error {
	switch c.ScanHessianUpdate {
	case "":
		return nil
	case ScanHessianBFGS:
		if stage == "scan" {
			c.ScanHessianUpdate = ""
			return nil
		}
	case ScanHessianNone:
		if stage == "scan" {
			return nil
		}
	}
	return ErrScanHessianUpdate
}

type Calculation struct {
	Engine       string       `json:"engine"`
	Version      string       `json:"engine_version"`
	Profile      string       `json:"profile"`
	Method       string       `json:"method"`
	Basis        string       `json:"basis"`
	Angular      string       `json:"angular"`
	Units        string       `json:"units"`
	Charge       int          `json:"charge"`
	Multiplicity int          `json:"multiplicity"`
	Atoms        []input.Atom `json:"atoms"`
	Task         string       `json:"task,omitempty"`
	Derivative   string       `json:"frequency_derivative,omitempty"`
	Scan         *input.Scan  `json:"scan,omitempty"`

	ScanHessianUpdate ScanHessianUpdate `json:"scan_hessian_update,omitempty"`
}

// Calculation encodes the exact, immutable bytes hashed at submission.
func (d Draft) Calculation(update ScanHessianUpdate) ([]byte, error) {
	c := Calculation{Engine: d.Engine, Version: d.Version, Profile: d.Profile, Method: d.Input.Method,
		Basis: d.Input.Basis, Angular: d.Input.Angular, Units: d.Input.Units, Charge: d.Input.Charge,
		Multiplicity: d.Input.Multiplicity, Atoms: d.Input.Atoms}
	if c.Profile == StagedProfile {
		c.Task, c.Derivative, c.Scan = d.Input.Stage, d.Derivative, d.Input.Scan
		c.ScanHessianUpdate = update
	}
	return json.Marshal(c)
}

type Receipt struct {
	Outcome *Outcome    `json:"result,omitempty"`
	RunID   *string     `json:"run_id,omitempty"`
	Hours   int         `json:"time_limit_hours"`
	ID      string      `json:"job_id"`
	DraftID string      `json:"draft_id"`
	State   string      `json:"state"`
	Stage   string      `json:"stage,omitempty"`
	Scan    *input.Scan `json:"scan,omitempty"`
	Created time.Time   `json:"created_at"`

	ScanHessianUpdate ScanHessianUpdate `json:"scan_hessian_update,omitempty"`
}

func (r Resources) Valid() bool {
	return r.Cores >= 1 && r.Cores <= 1024 && r.EngineThreads >= 0 && r.EngineThreads <= 1024 &&
		r.InternalMiB >= 250 && r.MemoryMiB > r.InternalMiB && r.MemoryMiB <= 1<<30
}

// Threads keeps the engine thread count of jobs and configurations predating engine_threads.
func (r Resources) Threads() int {
	if r.EngineThreads == 0 {
		return r.Cores
	}
	return r.EngineThreads
}

func (r Resources) WithDefaultThreads() Resources {
	r.EngineThreads = r.Threads()
	return r
}

// Work is the immutable input of an already claimed job. Only one job can be running.
type Work struct {
	ID, RunID, Stage, Hash, Owner string
	Calculation                   []byte
	Confirmation                  Confirmation
}
type Outcome struct {
	State     string       `json:"state"`
	Message   string       `json:"message,omitempty"`
	Energy    *float64     `json:"energy_eh,omitempty"`
	Export    string       `json:"export_status,omitempty"`
	Atoms     []input.Atom `json:"atoms,omitempty"`
	Frequency *Frequency   `json:"frequency,omitempty"`
}

type Mode struct {
	Wavenumber float64  `json:"wavenumber_cm_1"`
	IR         *float64 `json:"ir_km_mol"`
}

type Frequency struct {
	Derivative  string   `json:"derivative"`
	Modes       []Mode   `json:"modes"`
	Imaginary   int      `json:"imaginary_count"`
	ZPVE        *float64 `json:"zpve_eh"`
	Enthalpy    *float64 `json:"enthalpy_eh"`
	Gibbs       *float64 `json:"gibbs_eh"`
	Temperature float64  `json:"temperature_k"`
	Pressure    float64  `json:"pressure_pa"`
}

type ScanPoint struct {
	Index  int          `json:"index"`
	Target float64      `json:"target"`
	Actual float64      `json:"actual"`
	Energy float64      `json:"energy_eh"`
	Atoms  []input.Atom `json:"atoms,omitempty"`
}
