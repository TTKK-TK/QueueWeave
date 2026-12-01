package queue

import (
	"context"
	"fmt"
	"runtime"
	"sort"
	"strconv"
	"sync"
)

const (
	MaxPlanWorkers        = 8
	MaxPlanRuns           = 10_000
	MaxPlanJobEvaluations = 2_000_000
)

// PlanConfig searches an explicit staff/policy grid on the same demand in each replication.
type PlanConfig struct {
	Workload               WorkloadConfig `json:"workload"`
	Seed                   int64          `json:"seed"`
	Replications           int            `json:"replications"`
	Servers                []int          `json:"servers"`
	Policies               []string       `json:"policies"`
	Workers                int            `json:"workers,omitempty"`
	WaitThresholdMS        int64          `json:"wait_threshold_ms"`
	MinOnTimeFraction      float64        `json:"min_on_time_fraction"`
	MaxAbandonmentFraction float64        `json:"max_abandonment_fraction"`
}

func DefaultPlan() PlanConfig {
	return PlanConfig{
		Workload: DefaultWorkload(), Seed: 2026, Replications: 30, Servers: []int{1, 2, 3, 4},
		Policies: []string{PolicyFIFO, PolicySJF, PolicyPriority}, Workers: 1,
		WaitThresholdMS: 30_000, MinOnTimeFraction: 0.8, MaxAbandonmentFraction: 0.1,
	}
}

func (c PlanConfig) Validate() error {
	if err := c.Workload.Validate(); err != nil {
		return err
	}
	if c.Replications < 1 || c.Replications > 500 || c.Workers < 0 || c.Workers > MaxPlanWorkers {
		return fmt.Errorf("replications must be 1–500 and workers 0–%d", MaxPlanWorkers)
	}
	if len(c.Servers) < 1 || len(c.Servers) > MaxServers || len(c.Policies) < 1 || len(c.Policies) > 3 {
		return fmt.Errorf("supply 1–%d distinct staffing levels and 1–3 distinct policies", MaxServers)
	}
	staff := make(map[int]bool, len(c.Servers))
	for _, n := range c.Servers {
		if n < 1 || n > MaxServers || staff[n] {
			return fmt.Errorf("servers must be distinct values between 1 and %d", MaxServers)
		}
		staff[n] = true
	}
	policies := make(map[string]bool, len(c.Policies))
	for _, p := range c.Policies {
		if (p != PolicyFIFO && p != PolicySJF && p != PolicyPriority) || policies[p] {
			return fmt.Errorf("policies must be a distinct subset of fifo, sjf, priority")
		}
		policies[p] = true
	}
	if c.WaitThresholdMS < 0 || c.WaitThresholdMS > MaxHorizonMS ||
		!inRange(c.MinOnTimeFraction, 0, 1) || !inRange(c.MaxAbandonmentFraction, 0, 1) {
		return fmt.Errorf("invalid wait threshold or fraction outside [0,1]")
	}
	runs := c.Replications * len(c.Servers) * len(c.Policies)
	if runs > MaxPlanRuns || float64(runs)*c.Workload.expectedJobs() > MaxPlanJobEvaluations {
		return fmt.Errorf("search exceeds %d runs or %d expected job evaluations", MaxPlanRuns, MaxPlanJobEvaluations)
	}
	return nil
}

type CapacityChoice struct {
	Servers int    `json:"servers"`
	Policy  string `json:"policy"`
}

type CapacityRow struct {
	CapacityChoice
	Replications          int      `json:"replications"`
	ValidReplications     int      `json:"valid_replications"`
	ValidWaitReplications int      `json:"valid_wait_replications"`
	Arrivals              int      `json:"arrivals"`
	Started               int      `json:"started"`
	Served                int      `json:"served"`
	Abandoned             int      `json:"abandoned"`
	Waiting               int      `json:"waiting"`
	InService             int      `json:"in_service"`
	OnTime                int      `json:"on_time"`
	MeanWaitMS            *float64 `json:"mean_wait_ms"`
	AbandonmentFraction   *float64 `json:"abandonment_fraction"`
	OnTimeFraction        *float64 `json:"on_time_fraction"`
	MeetsTargets          bool     `json:"meets_targets"`
}

type PlanResult struct {
	Workload               WorkloadConfig   `json:"workload"`
	Seed                   string           `json:"seed"`
	Replications           int              `json:"replications"`
	WaitThresholdMS        int64            `json:"wait_threshold_ms"`
	MinOnTimeFraction      float64          `json:"min_on_time_fraction"`
	MaxAbandonmentFraction float64          `json:"max_abandonment_fraction"`
	Evaluations            int              `json:"evaluations"`
	Rows                   []CapacityRow    `json:"rows"`
	Frontier               []CapacityChoice `json:"frontier"`
	MinServers             *int             `json:"min_servers"`
}

type capacityTask struct {
	row  int
	jobs []Job // one immutable slice shared by all choices of its replication
}

type capacityObservation struct {
	row, arrivals, started, served, abandoned, waiting, inService, onTime int
	waitSumMS                                                             int64
}

func capacityGrid(c PlanConfig) []CapacityChoice {
	staff := append([]int(nil), c.Servers...)
	sort.Ints(staff)
	requested := make(map[string]bool, len(c.Policies))
	for _, policy := range c.Policies {
		requested[policy] = true
	}
	grid := make([]CapacityChoice, 0, len(staff)*len(requested))
	for _, n := range staff {
		for _, policy := range []string{PolicyFIFO, PolicySJF, PolicyPriority} {
			if requested[policy] {
				grid = append(grid, CapacityChoice{Servers: n, Policy: policy})
			}
		}
	}
	return grid
}

func observeCapacity(c PlanConfig, choice CapacityChoice, t capacityTask) (capacityObservation, error) {
	run, err := Simulate(Scenario{Servers: choice.Servers, Policy: choice.Policy, Jobs: t.jobs, HorizonMS: c.Workload.HorizonMS})
	if err != nil {
		return capacityObservation{}, err
	}
	m := run.Summary
	o := capacityObservation{row: t.row, arrivals: m.Total - m.NotArrived, started: m.Started, served: m.Served,
		abandoned: m.Abandoned, waiting: m.Waiting, inService: m.InService}
	for _, job := range run.Outcomes {
		if job.StartMS != nil {
			o.waitSumMS += *job.WaitMS
			if *job.WaitMS <= c.WaitThresholdMS {
				o.onTime++
			}
		}
	}
	return o, nil
}

// PlanCapacity evaluates every candidate on each replication. Counts and wait
// sums are accumulated as integers, so worker completion order cannot affect
// reported percentages or boundary decisions. No partial report is returned.
func PlanCapacity(ctx context.Context, c PlanConfig) (PlanResult, error) {
	if ctx == nil {
		return PlanResult{}, fmt.Errorf("a context is required")
	}
	if err := ctx.Err(); err != nil {
		return PlanResult{}, err
	}
	if err := c.Validate(); err != nil {
		return PlanResult{}, err
	}
	grid := capacityGrid(c)
	runs := len(grid) * c.Replications
	workers := c.Workers
	if workers < 1 || runtime.GOARCH == "wasm" {
		workers = 1
	}
	if workers > runs {
		workers = runs
	}
	work, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	tasks := make(chan capacityTask, workers)
	observations := make(chan capacityObservation, workers)
	var group sync.WaitGroup
	group.Add(1)
	go func() {
		defer group.Done()
		defer close(tasks)
		actual := 0
		for i := 0; i < c.Replications; i++ {
			jobs, err := GenerateWorkload(work, c.Workload, experimentSeed(c.Seed, i))
			if err != nil {
				cancel(err)
				return
			}
			actual += len(jobs) * len(grid)
			if actual > MaxPlanJobEvaluations {
				cancel(fmt.Errorf("realized search exceeded %d job evaluations", MaxPlanJobEvaluations))
				return
			}
			for row := range grid {
				select {
				case <-work.Done():
					return
				case tasks <- capacityTask{row: row, jobs: jobs}:
				}
			}
		}
	}()
	for i := 0; i < workers; i++ {
		group.Add(1)
		go func() {
			defer group.Done()
			for t := range tasks {
				if work.Err() != nil {
					return
				}
				observation, err := observeCapacity(c, grid[t.row], t)
				if err != nil {
					cancel(err)
					return
				}
				select {
				case <-work.Done():
					return
				case observations <- observation:
				}
			}
		}()
	}
	go func() { group.Wait(); close(observations) }()
	result := PlanResult{
		Workload: c.Workload, Seed: strconv.FormatInt(c.Seed, 10), Replications: c.Replications,
		WaitThresholdMS: c.WaitThresholdMS, MinOnTimeFraction: c.MinOnTimeFraction,
		MaxAbandonmentFraction: c.MaxAbandonmentFraction, Evaluations: runs,
		Rows: make([]CapacityRow, len(grid)), Frontier: make([]CapacityChoice, 0),
	}
	for i, choice := range grid {
		result.Rows[i].CapacityChoice = choice
	}
	sums := make([]int64, len(grid))
	for o := range observations {
		row := &result.Rows[o.row]
		row.Replications++
		if o.arrivals > 0 {
			row.ValidReplications++
		}
		if o.started > 0 {
			row.ValidWaitReplications++
		}
		row.Arrivals += o.arrivals
		row.Started += o.started
		row.Served += o.served
		row.Abandoned += o.abandoned
		row.Waiting += o.waiting
		row.InService += o.inService
		row.OnTime += o.onTime
		sums[o.row] += o.waitSumMS
	}
	if err := context.Cause(work); err != nil {
		return PlanResult{}, err
	}
	for i := range result.Rows {
		row := &result.Rows[i]
		row.MeanWaitMS = mean(sums[i], row.Started)
		row.AbandonmentFraction = mean(int64(row.Abandoned), row.Arrivals)
		row.OnTimeFraction = mean(int64(row.OnTime), row.Arrivals)
		if row.Arrivals == 0 {
			continue
		}
		row.MeetsTargets = *row.OnTimeFraction >= c.MinOnTimeFraction && *row.AbandonmentFraction <= c.MaxAbandonmentFraction
		if row.MeetsTargets {
			if result.MinServers == nil {
				result.MinServers = serverPtr(row.Servers)
			}
			if row.Servers == *result.MinServers {
				result.Frontier = append(result.Frontier, grid[i])
			}
		}
	}
	return result, nil
}
