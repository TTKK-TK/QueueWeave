// Package queue simulates a fixed list of nonpreemptive jobs in integer milliseconds.
package queue

import (
	"fmt"
	"strings"
)

const (
	PolicyFIFO     = "fifo"
	PolicySJF      = "sjf"
	PolicyPriority = "priority"

	MaxJobs            = 100_000
	MaxServers         = 16
	MaxHorizonMS int64 = 365 * 24 * 60 * 60 * 1000
	MaxLogEvents       = 3 * MaxJobs
)

// Job is submitted once. A missing patience/deadline means it can wait indefinitely.
type Job struct {
	ID         string `json:"id"`
	ArrivalMS  int64  `json:"arrival_ms"`
	ServiceMS  int64  `json:"service_ms"`
	Priority   int    `json:"priority,omitempty"`
	PatienceMS *int64 `json:"patience_ms,omitempty"`
	DeadlineMS *int64 `json:"deadline_ms,omitempty"`
}

type Scenario struct {
	Name      string `json:"name,omitempty"`
	HorizonMS int64  `json:"horizon_ms"`
	Servers   int    `json:"servers"`
	Policy    string `json:"policy"`
	Jobs      []Job  `json:"jobs"`
	LogLimit  int    `json:"log_limit,omitempty"`
}

type Outcome struct {
	ID         string `json:"id"`
	Status     string `json:"status"`
	ArrivalMS  int64  `json:"arrival_ms"`
	ServiceMS  int64  `json:"service_ms"`
	Priority   int    `json:"priority"`
	DeadlineMS *int64 `json:"deadline_ms"`
	StartMS    *int64 `json:"start_ms"`
	EndMS      *int64 `json:"end_ms"`
	WaitMS     *int64 `json:"wait_ms"`
	Server     *int   `json:"server"`
}

type Summary struct {
	Total             int      `json:"total"`
	Started           int      `json:"started"`
	Served            int      `json:"served"`
	Abandoned         int      `json:"abandoned"`
	NotArrived        int      `json:"not_arrived"`
	Waiting           int      `json:"waiting"`
	InService         int      `json:"in_service"`
	MeanWaitMS        *float64 `json:"mean_wait_ms"`
	MeanServedWaitMS  *float64 `json:"mean_served_wait_ms"`
	MeanAbandonWaitMS *float64 `json:"mean_abandon_wait_ms"`
	P95WaitMS         *int64   `json:"p95_wait_ms"`
	QueueAreaMS       int64    `json:"queue_area_ms"`
	BusyAreaMS        int64    `json:"busy_area_ms"`
	MeanQueue         float64  `json:"mean_queue"`
	Utilization       float64  `json:"utilization"`
}

type Event struct {
	TimeMS      int64  `json:"time_ms"`
	Kind        string `json:"kind"`
	JobID       string `json:"job_id"`
	Server      int    `json:"server,omitempty"`
	QueueLength int    `json:"queue_length"`
	BusyServers int    `json:"busy_servers"`
}

type Result struct {
	Name         string    `json:"name,omitempty"`
	HorizonMS    int64     `json:"horizon_ms"`
	Servers      int       `json:"servers"`
	Policy       string    `json:"policy"`
	Outcomes     []Outcome `json:"outcomes"`
	Summary      Summary   `json:"summary"`
	Log          []Event   `json:"log"`
	EventCount   int       `json:"event_count"`
	LogTruncated bool      `json:"log_truncated"`
}

// Validate performs the same checks as Simulate, without running a scenario.
func Validate(s Scenario) error {
	if s.HorizonMS <= 0 || s.HorizonMS > MaxHorizonMS {
		return fmt.Errorf("horizon_ms must be between 1 and %d", MaxHorizonMS)
	}
	if s.Servers < 1 || s.Servers > MaxServers {
		return fmt.Errorf("servers must be between 1 and %d", MaxServers)
	}
	if s.Policy != "" && s.Policy != PolicyFIFO && s.Policy != PolicySJF && s.Policy != PolicyPriority {
		return fmt.Errorf("policy must be fifo, sjf, or priority")
	}
	if len(s.Jobs) > MaxJobs || s.LogLimit < 0 || s.LogLimit > MaxLogEvents {
		return fmt.Errorf("at most %d jobs and a log_limit of 0 to %d are supported", MaxJobs, MaxLogEvents)
	}
	if len(s.Name) > 256 {
		return fmt.Errorf("scenario name exceeds 256 bytes")
	}
	seen := make(map[string]bool, len(s.Jobs))
	for i, j := range s.Jobs {
		if strings.TrimSpace(j.ID) == "" || len(j.ID) > 256 || seen[j.ID] {
			return fmt.Errorf("jobs[%d]: id must be unique, nonempty, and at most 256 bytes", i)
		}
		seen[j.ID] = true
		if j.ArrivalMS < 0 || j.ArrivalMS > MaxHorizonMS || j.ServiceMS < 0 || j.ServiceMS > MaxHorizonMS {
			return fmt.Errorf("jobs[%d]: arrival_ms and service_ms must be between 0 and %d", i, MaxHorizonMS)
		}
		if j.Priority < -1_000_000_000 || j.Priority > 1_000_000_000 {
			return fmt.Errorf("jobs[%d]: priority is outside the supported range", i)
		}
		if j.DeadlineMS != nil && j.PatienceMS != nil {
			return fmt.Errorf("jobs[%d]: choose deadline_ms or patience_ms", i)
		}
		if j.PatienceMS != nil && (*j.PatienceMS < 0 || *j.PatienceMS > MaxHorizonMS) {
			return fmt.Errorf("jobs[%d]: invalid patience_ms", i)
		}
		if j.DeadlineMS != nil && (*j.DeadlineMS < j.ArrivalMS || *j.DeadlineMS > MaxHorizonMS) {
			return fmt.Errorf("jobs[%d]: deadline_ms must lie between arrival_ms and %d", i, MaxHorizonMS)
		}
	}
	return nil
}
