package queue

import (
	"context"
	"fmt"
	"math"
	"sort"
	"strconv"
)

// ExperimentConfig compares two nonpreemptive server configurations against
// the same jobs in each replication. Seeds vary between replications.
type ExperimentConfig struct {
	Workload         WorkloadConfig `json:"workload"`
	Seed             int64          `json:"seed"`
	Replications     int            `json:"replications"`
	ServersA         int            `json:"servers_a"`
	ServersB         int            `json:"servers_b"`
	PolicyA          string         `json:"policy_a"`
	PolicyB          string         `json:"policy_b"`
	BootstrapSamples int            `json:"bootstrap_samples"`
}

func DefaultExperiment() ExperimentConfig {
	return ExperimentConfig{
		Workload: DefaultWorkload(), Seed: 2026, Replications: 30,
		ServersA: 2, ServersB: 2, PolicyA: PolicyFIFO, PolicyB: PolicySJF, BootstrapSamples: 2000,
	}
}

func (c ExperimentConfig) Validate() error {
	if err := c.Workload.Validate(); err != nil {
		return err
	}
	if c.Replications < 1 || c.Replications > 500 {
		return fmt.Errorf("replications must be between 1 and 500")
	}
	if c.BootstrapSamples != 0 && (c.BootstrapSamples < 100 || c.BootstrapSamples > 10_000) {
		return fmt.Errorf("bootstrap_samples must be 0 (off), or between 100 and 10000")
	}
	if c.Workload.expectedJobs()*float64(c.Replications) > maxExperimentJobs {
		return fmt.Errorf("expected total arrivals must not exceed %d", maxExperimentJobs)
	}
	for _, s := range []Scenario{
		{HorizonMS: c.Workload.HorizonMS, Policy: c.PolicyA, Servers: c.ServersA},
		{HorizonMS: c.Workload.HorizonMS, Policy: c.PolicyB, Servers: c.ServersB},
	} {
		if err := Validate(s); err != nil {
			return err
		}
	}
	return nil
}

type Replication struct {
	Index        int      `json:"index"`
	Seed         string   `json:"seed"` // Decimal string retains all 64 bits in a browser.
	Arrivals     int      `json:"arrivals"`
	StartedA     int      `json:"started_a"`
	StartedB     int      `json:"started_b"`
	AbandonedA   int      `json:"abandoned_a"`
	AbandonedB   int      `json:"abandoned_b"`
	WaitAMS      *float64 `json:"wait_a_ms"`
	WaitBMS      *float64 `json:"wait_b_ms"`
	AbandonmentA *float64 `json:"abandonment_a"`
	AbandonmentB *float64 `json:"abandonment_b"`
}

type Interval struct {
	Low  float64 `json:"low"`
	High float64 `json:"high"`
}

// Side-specific means use that side's defined replication observations. A
// difference uses only replications with observations on both sides.
type PairedMetric struct {
	ValidA         int       `json:"valid_a"`
	ValidB         int       `json:"valid_b"`
	ValidPairs     int       `json:"valid_pairs"`
	MeanA          *float64  `json:"mean_a"`
	MeanB          *float64  `json:"mean_b"`
	MeanDifference *float64  `json:"mean_difference"`
	CI95           *Interval `json:"ci95"`
}

type ExperimentResult struct {
	Config          ExperimentConfig `json:"config"`
	WaitMS          PairedMetric     `json:"wait_ms"`
	AbandonmentRate PairedMetric     `json:"abandonment_rate"`
	Runs            []Replication    `json:"runs"`
}

func average(sum float64, count int) *float64 {
	if count == 0 {
		return nil
	}
	value := sum / float64(count)
	return &value
}

func abandonment(summary Summary) *float64 {
	return average(float64(summary.Abandoned), summary.Total-summary.NotArrived)
}

func quantile(sorted []float64, q float64) float64 {
	position := float64(len(sorted)-1) * q
	left := int(position)
	right := int(math.Ceil(position))
	return sorted[left] + (sorted[right]-sorted[left])*(position-float64(left))
}

type observedPair struct{ a, b *float64 }

func summarizePairs(ctx context.Context, pairs []observedPair, draws int, rng workloadRNG) (PairedMetric, error) {
	var metric PairedMetric
	var sumA, sumB, sumDifference float64
	differences := make([]float64, 0, len(pairs))
	for _, p := range pairs {
		if p.a != nil {
			sumA += *p.a
			metric.ValidA++
		}
		if p.b != nil {
			sumB += *p.b
			metric.ValidB++
		}
		if p.a != nil && p.b != nil {
			difference := *p.b - *p.a
			differences = append(differences, difference)
			sumDifference += difference
		}
	}
	metric.ValidPairs = len(differences)
	metric.MeanA = average(sumA, metric.ValidA)
	metric.MeanB = average(sumB, metric.ValidB)
	metric.MeanDifference = average(sumDifference, metric.ValidPairs)
	if err := ctx.Err(); err != nil {
		return PairedMetric{}, err
	}
	if draws == 0 || len(differences) < 2 {
		return metric, nil
	}
	boot := make([]float64, draws)
	for i := range boot {
		if i%32 == 0 {
			if err := ctx.Err(); err != nil {
				return PairedMetric{}, err
			}
		}
		var total float64
		for range differences {
			total += differences[rng.index(len(differences))]
		}
		boot[i] = total / float64(len(differences))
	}
	sort.Float64s(boot)
	metric.CI95 = &Interval{Low: quantile(boot, 0.025), High: quantile(boot, 0.975)}
	return metric, nil
}

func experimentSeed(base int64, index int) int64 {
	// The mix and odd increment each permute 64-bit integers. Distinct
	// replication indices therefore receive distinct seeds.
	return int64(mixSeed(uint64(base) + uint64(index+1)*streamIncrement))
}

// RunExperiment returns no partial report on invalid input, cancellation or
// a budget error. The core simulation finishes an in-flight replication side
// before checking cancellation again.
func RunExperiment(ctx context.Context, config ExperimentConfig) (ExperimentResult, error) {
	if ctx == nil {
		return ExperimentResult{}, fmt.Errorf("a context is required")
	}
	if err := ctx.Err(); err != nil {
		return ExperimentResult{}, err
	}
	if err := config.Validate(); err != nil {
		return ExperimentResult{}, err
	}
	if config.PolicyA == "" {
		config.PolicyA = PolicyFIFO
	}
	if config.PolicyB == "" {
		config.PolicyB = PolicyFIFO
	}
	result := ExperimentResult{Config: config, Runs: make([]Replication, 0, config.Replications)}
	waits := make([]observedPair, 0, config.Replications)
	abandonments := make([]observedPair, 0, config.Replications)
	totalJobs := 0
	simulate := func(jobs []Job, servers int, policy string) (Summary, error) {
		if err := ctx.Err(); err != nil {
			return Summary{}, err
		}
		r, err := Simulate(Scenario{HorizonMS: config.Workload.HorizonMS, Jobs: jobs, Servers: servers, Policy: policy})
		return r.Summary, err
	}
	for i := 0; i < config.Replications; i++ {
		seed := experimentSeed(config.Seed, i)
		jobs, err := GenerateWorkload(ctx, config.Workload, seed)
		if err != nil {
			return ExperimentResult{}, err
		}
		totalJobs += len(jobs)
		if totalJobs > maxExperimentJobs {
			return ExperimentResult{}, fmt.Errorf("realized total arrivals exceeded %d", maxExperimentJobs)
		}
		a, err := simulate(jobs, config.ServersA, config.PolicyA)
		if err != nil {
			return ExperimentResult{}, err
		}
		b, err := simulate(jobs, config.ServersB, config.PolicyB)
		if err != nil {
			return ExperimentResult{}, err
		}
		run := Replication{
			Index: i + 1, Seed: strconv.FormatInt(seed, 10), Arrivals: len(jobs), StartedA: a.Started, StartedB: b.Started,
			AbandonedA: a.Abandoned, AbandonedB: b.Abandoned, WaitAMS: a.MeanWaitMS, WaitBMS: b.MeanWaitMS,
			AbandonmentA: abandonment(a), AbandonmentB: abandonment(b),
		}
		result.Runs = append(result.Runs, run)
		waits = append(waits, observedPair{run.WaitAMS, run.WaitBMS})
		abandonments = append(abandonments, observedPair{run.AbandonmentA, run.AbandonmentB})
	}
	var err error
	result.WaitMS, err = summarizePairs(ctx, waits, config.BootstrapSamples, newStream(config.Seed, 0x626f6f7457616974))
	if err != nil {
		return ExperimentResult{}, err
	}
	result.AbandonmentRate, err = summarizePairs(ctx, abandonments, config.BootstrapSamples, newStream(config.Seed, 0x626f6f744162616e))
	if err != nil {
		return ExperimentResult{}, err
	}
	return result, nil
}
