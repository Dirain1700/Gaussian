package jobs

import "time"

// ListEntry contains only the metadata needed for one row of the job history.
type ListEntry struct {
	ID            string    `json:"job_id"`
	Filename      string    `json:"filename"`
	Title         string    `json:"title"`
	Stage         string    `json:"stage"`
	State         string    `json:"state"`
	Created       time.Time `json:"created_at"`
	Cores         int       `json:"cores"`
	EngineThreads int       `json:"engine_threads"`
	MemoryMiB     int       `json:"job_memory_mib"`
	ScanCompleted int       `json:"scan_completed"`
	ScanTotal     int       `json:"scan_total"`
}
