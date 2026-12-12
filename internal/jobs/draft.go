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
	ErrMissing  = errors.New("not found")
	ErrExpired  = errors.New("draft expired")
	ErrConflict = errors.New("confirmed conditions or idempotency key do not match")
)

var uuidPattern = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

func ValidID(id string) bool { return uuidPattern.MatchString(id) }

const Policy = "psi4-1.11-opt-sp-v1"
const MaxHours = 168

type Resources struct {
	Cores       int `json:"cores"`
	MemoryMiB   int `json:"job_memory_mib"`
	InternalMiB int `json:"engine_memory_mib"`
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
	Resources   Resources    `json:"effective_resources"`
	Hours       int          `json:"time_limit_hours"`
	Diagnostics []string     `json:"diagnostics"`
	CanSubmit   bool         `json:"can_submit"`
	JobID       *string      `json:"submitted_job_id"`
}

func NewDraft(name string, raw []byte, parsed *input.Draft, expires time.Time, resources Resources, hours int, policy string) Draft {
	return Draft{Revision: 1, Policy: policy, Expires: expires, Original: Original{name, len(raw), fmt.Sprintf("%x", sha256.Sum256(raw))},
		Input: parsed, Engine: "psi4", Version: "1.11", Profile: "rks-b3lyp-6d-direct-v1",
		Resources: resources, Hours: hours, Diagnostics: []string{}, CanSubmit: true}
}

type Confirmation struct {
	DraftID   string    `json:"draft_id"`
	Revision  int       `json:"revision"`
	Policy    string    `json:"conditions_version"`
	Resources Resources `json:"effective_resources"`
	Hours     int       `json:"time_limit_hours"`
	Key       string    `json:"idempotency_key"`
}

// Calculation encodes the exact, immutable byte sequence required by the v1 runner.
func (d Draft) Calculation() ([]byte, error) {
	return json.Marshal(map[string]any{
		"engine": d.Engine, "engine_version": d.Version, "profile": d.Profile,
		"method": d.Input.Method, "basis": d.Input.Basis, "angular": d.Input.Angular,
		"charge": d.Input.Charge, "multiplicity": d.Input.Multiplicity, "units": d.Input.Units, "atoms": d.Input.Atoms,
	})
}

type Receipt struct {
	Outcome *Outcome  `json:"result,omitempty"`
	RunID   *string   `json:"run_id,omitempty"`
	Hours   int       `json:"time_limit_hours"`
	ID      string    `json:"job_id"`
	DraftID string    `json:"draft_id"`
	State   string    `json:"state"`
	Created time.Time `json:"created_at"`
}

func (r Resources) Valid() bool {
	return r.Cores >= 1 && r.Cores <= 1024 && r.InternalMiB >= 250 && r.MemoryMiB > r.InternalMiB && r.MemoryMiB <= 1<<30
}

// Work is the immutable input of an already claimed job. Only one job can be running.
type Work struct {
	ID, RunID, Stage, Hash, Owner string
	Calculation                   []byte
	Confirmation                  Confirmation
}
type Outcome struct {
	State   string   `json:"state"`
	Message string   `json:"message,omitempty"`
	Energy  *float64 `json:"energy_eh,omitempty"`
	Export  string   `json:"export_status,omitempty"`
}
