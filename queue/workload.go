package queue

import (
	"context"
	"fmt"
	"math"
	"strconv"
)

const (
	msPerHour         = 3_600_000.0
	maxExpectedJobs   = 40_000
	maxGeneratedJobs  = 50_000
	maxExperimentJobs = 1_000_000
	streamIncrement   = 0x9e3779b97f4a7c15
)

// WorkloadConfig describes finite synthetic demand on [0, HorizonMS).
// The middle third uses RushMultiplier times the ordinary arrival rate.
type WorkloadConfig struct {
	HorizonMS         int64   `json:"horizon_ms"`
	ArrivalsPerHour   float64 `json:"arrivals_per_hour"`
	RushMultiplier    float64 `json:"rush_multiplier"`
	MeanServiceMS     int64   `json:"mean_service_ms"`
	MeanPatienceMS    int64   `json:"mean_patience_ms"`
	UrgentProbability float64 `json:"urgent_probability"`
}

func DefaultWorkload() WorkloadConfig {
	return WorkloadConfig{
		HorizonMS: 3_600_000, ArrivalsPerHour: 72, RushMultiplier: 2.5,
		MeanServiceMS: 75_000, MeanPatienceMS: 180_000, UrgentProbability: 0.20,
	}
}

func (w WorkloadConfig) expectedJobs() float64 {
	rushWidth := (2*w.HorizonMS)/3 - w.HorizonMS/3
	return w.ArrivalsPerHour / msPerHour *
		(float64(w.HorizonMS-rushWidth) + w.RushMultiplier*float64(rushWidth))
}

func inRange(v, low, high float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0) && v >= low && v <= high
}

func (w WorkloadConfig) Validate() error {
	if w.HorizonMS <= 0 || w.HorizonMS > MaxHorizonMS {
		return fmt.Errorf("workload horizon_ms must be between 1 and %d", MaxHorizonMS)
	}
	if !inRange(w.ArrivalsPerHour, 0, 36_000_000) || !inRange(w.RushMultiplier, 0, 100) {
		return fmt.Errorf("arrivals_per_hour must be 0–36000000 and rush_multiplier must be 0–100")
	}
	if w.MeanServiceMS <= 0 || w.MeanServiceMS > MaxHorizonMS || w.MeanPatienceMS < 0 || w.MeanPatienceMS > MaxHorizonMS {
		return fmt.Errorf("mean_service_ms must be positive and mean_patience_ms nonnegative, each at most %d", MaxHorizonMS)
	}
	if !inRange(w.UrgentProbability, 0, 1) {
		return fmt.Errorf("urgent_probability must be between 0 and 1")
	}
	if w.expectedJobs() > maxExpectedJobs {
		return fmt.Errorf("expected arrivals per workload must not exceed %d", maxExpectedJobs)
	}
	return nil
}

// SplitMix64 is a small reproducible generator for synthetic workloads.
// Streams are local to one call and distinguished by a fixed domain tag.
type workloadRNG struct{ state uint64 }

func mixSeed(z uint64) uint64 {
	z = (z ^ (z >> 30)) * 0xbf58476d1ce4e5b9
	z = (z ^ (z >> 27)) * 0x94d049bb133111eb
	return z ^ (z >> 31)
}

func newStream(seed int64, tag uint64) workloadRNG {
	return workloadRNG{state: mixSeed(uint64(seed) ^ tag)}
}

func (r *workloadRNG) next() uint64 {
	r.state += streamIncrement
	return mixSeed(r.state)
}

func (r *workloadRNG) uniform() float64 {
	// Exact 52-bit midpoints avoid both endpoints before applying the logarithm.
	return (float64(r.next()>>12) + 0.5) / (1 << 52)
}

func (r *workloadRNG) exponential() float64 { return -math.Log1p(-r.uniform()) }

func (r *workloadRNG) index(n int) int {
	size := uint64(n)
	// Discard the short initial residue range to give each index equal weight.
	threshold := -size % size
	for {
		x := r.next()
		if x >= threshold {
			return int(x % size)
		}
	}
}

func recordedDuration(ms float64) int64 {
	if ms >= float64(MaxHorizonMS) {
		return MaxHorizonMS
	}
	return int64(math.Max(1, math.Ceil(ms)))
}

// GenerateWorkload samples arrivals, service, patience and priority from four
// independent seed-derived streams. Changing patience cannot reshuffle arrivals.
func GenerateWorkload(ctx context.Context, config WorkloadConfig, seed int64) ([]Job, error) {
	if ctx == nil {
		return nil, fmt.Errorf("a context is required")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := config.Validate(); err != nil {
		return nil, err
	}
	arrival := newStream(seed, 0x6172726976616c)
	service := newStream(seed, 0x73657276696365)
	patience := newStream(seed, 0x70617469656e6365)
	priority := newStream(seed, 0x7072696f72697479)
	jobs := make([]Job, 0, int(math.Ceil(config.expectedJobs())))
	edges := [...]int64{0, config.HorizonMS / 3, (2 * config.HorizonMS) / 3, config.HorizonMS}
	rates := [...]float64{config.ArrivalsPerHour, config.ArrivalsPerHour * config.RushMultiplier, config.ArrivalsPerHour}
	for phase, rate := range rates {
		if rate == 0 || edges[phase] == edges[phase+1] {
			continue
		}
		clock := float64(edges[phase])
		for {
			clock += arrival.exponential() * msPerHour / rate
			if clock >= float64(edges[phase+1]) {
				break
			}
			if len(jobs) >= maxGeneratedJobs {
				return nil, fmt.Errorf("realized arrivals exceeded %d; reduce workload intensity", maxGeneratedJobs)
			}
			if len(jobs)%128 == 0 {
				if err := ctx.Err(); err != nil {
					return nil, err
				}
			}
			job := Job{
				ID: "job-" + strconv.Itoa(len(jobs)+1), ArrivalMS: int64(clock),
				ServiceMS: recordedDuration((service.exponential() + service.exponential()) * float64(config.MeanServiceMS) / 2),
				Priority:  1,
			}
			if priority.uniform() < config.UrgentProbability {
				job.Priority = 0
			}
			if config.MeanPatienceMS != 0 {
				duration := recordedDuration(patience.exponential() * float64(config.MeanPatienceMS))
				job.PatienceMS = &duration
			}
			jobs = append(jobs, job)
		}
	}
	return jobs, nil
}
