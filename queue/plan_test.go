package queue_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"reflect"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/TTKK-TK/QueueWeave/queue"
)

func tinyPlan() queue.PlanConfig {
	return queue.PlanConfig{
		Workload: queue.WorkloadConfig{HorizonMS: 50, ArrivalsPerHour: 1_800_000, RushMultiplier: 1.5,
			MeanServiceMS: 8, MeanPatienceMS: 12, UrgentProbability: 0.3},
		Seed: -812, Replications: 8, Servers: []int{1, 2, 3}, Policies: []string{"fifo", "sjf", "priority"},
		Workers: 3, WaitThresholdMS: 4, MinOnTimeFraction: 0.5, MaxAbandonmentFraction: 0.4,
	}
}

func mustPlan(t *testing.T, c queue.PlanConfig) queue.PlanResult {
	t.Helper()
	r, err := queue.PlanCapacity(context.Background(), c)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestCapacitySearchPairsEveryCandidateAgainstIdenticalDemand(t *testing.T) {
	c := tinyPlan()
	r := mustPlan(t, c)
	// Obtain the separately exposed decimal replication seeds from the public
	// paired experiment, then calculate each candidate by the independent tick
	// reference used for kernel verification rather than calling Simulate.
	seeds, err := queue.RunExperiment(context.Background(), queue.ExperimentConfig{
		Workload: c.Workload, Seed: c.Seed, Replications: c.Replications, ServersA: 1, ServersB: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	type counts struct {
		arrivals, started, served, abandoned, waiting, inService, onTime, valid, validWait int
		wait                                                                               int64
	}
	want := make([]counts, len(r.Rows))
	for _, rep := range seeds.Runs {
		seed, err := strconv.ParseInt(rep.Seed, 10, 64)
		if err != nil {
			t.Fatal(err)
		}
		jobs, err := queue.GenerateWorkload(context.Background(), c.Workload, seed)
		if err != nil {
			t.Fatal(err)
		}
		for index, row := range r.Rows {
			v := &want[index]
			out, _, _ := reference(queue.Scenario{Servers: row.Servers, Policy: row.Policy, HorizonMS: c.Workload.HorizonMS, Jobs: jobs})
			started := 0
			if len(jobs) > 0 {
				v.valid++
			}
			for i, job := range out {
				if job.status == "not_arrived" {
					continue
				}
				v.arrivals++
				switch job.status {
				case "served":
					v.served++
				case "in_service":
					v.inService++
				case "abandoned":
					v.abandoned++
				case "waiting":
					v.waiting++
				}
				if job.start >= 0 {
					started++
					wait := job.start - jobs[i].ArrivalMS
					v.wait += wait
					if wait <= c.WaitThresholdMS {
						v.onTime++
					}
				}
			}
			v.started += started
			if started > 0 {
				v.validWait++
			}
		}
	}
	expectedMin := 0
	var expectedFrontier []queue.CapacityChoice
	for i, row := range r.Rows {
		v := want[i]
		if row.Replications != c.Replications || row.ValidReplications != v.valid || row.ValidWaitReplications != v.validWait ||
			row.Arrivals != v.arrivals || row.Started != v.started || row.Served != v.served || row.InService != v.inService ||
			row.Abandoned != v.abandoned || row.Waiting != v.waiting || row.OnTime != v.onTime {
			t.Fatalf("row counts %v; reference %+v", row, v)
		}
		wait := float64(v.wait) / float64(v.started)
		onTime := float64(v.onTime) / float64(v.arrivals)
		abandon := float64(v.abandoned) / float64(v.arrivals)
		if *row.MeanWaitMS != wait || *row.OnTimeFraction != onTime || *row.AbandonmentFraction != abandon {
			t.Fatalf("pooled denominators incorrect for %+v", row)
		}
		if row.Arrivals != row.Served+row.InService+row.Abandoned+row.Waiting || row.Arrivals != r.Rows[0].Arrivals {
			t.Fatalf("demand/partition mismatch: %+v", row)
		}
		feasible := onTime >= c.MinOnTimeFraction && abandon <= c.MaxAbandonmentFraction
		if row.MeetsTargets != feasible {
			t.Fatal("wrong feasibility", row)
		}
		if feasible && (expectedMin == 0 || row.Servers <= expectedMin) {
			if expectedMin == 0 || row.Servers < expectedMin {
				expectedFrontier = nil
				expectedMin = row.Servers
			}
			expectedFrontier = append(expectedFrontier, row.CapacityChoice)
		}
	}
	if expectedMin == 0 || r.MinServers == nil || *r.MinServers != expectedMin || !reflect.DeepEqual(r.Frontier, expectedFrontier) {
		t.Fatalf("frontier mismatch: result=%v reference=%v", r.Frontier, expectedFrontier)
	}
	if want[0].waiting+want[0].abandoned == 0 {
		t.Fatal("fixture must exercise unfinished and abandoned denominator")
	}
	if r.Evaluations != 72 {
		t.Fatalf("expected 72 runs, got %d", r.Evaluations)
	}
}

func TestCapacityDeterministicAcrossWorkersAndInputOrder(t *testing.T) {
	c := tinyPlan()
	c.Workers = 1
	p := mustPlan(t, c)
	a, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	c.Workers = 4
	c.Servers = []int{3, 1, 2}
	c.Policies = []string{"priority", "sjf", "fifo"}
	q := mustPlan(t, c)
	b, err := json.Marshal(q)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(a, b) {
		t.Fatal("parallel evaluation or request order changed output")
	}
	if c.Servers[0] != 3 || c.Policies[0] != "priority" {
		t.Fatal("input mutated")
	}
}

func TestCapacityFrontierIncludesTiedPoliciesAndUndefinedMetricsCannotQualify(t *testing.T) {
	c := tinyPlan()
	c.MinOnTimeFraction = 0
	c.MaxAbandonmentFraction = 1
	c.Servers = []int{2, 4}
	result := mustPlan(t, c)
	if result.MinServers == nil || *result.MinServers != 2 || len(result.Frontier) != 3 {
		t.Fatalf("all policies should qualify at smallest tested staffing: %+v", result.Frontier)
	}
	c.Workload.ArrivalsPerHour = 0
	empty := mustPlan(t, c)
	if empty.MinServers != nil || len(empty.Frontier) != 0 {
		t.Fatal("undefined rates suggested staffing")
	}
	for _, row := range empty.Rows {
		if row.ValidReplications != 0 || row.ValidWaitReplications != 0 || row.Replications != c.Replications ||
			row.MeanWaitMS != nil || row.OnTimeFraction != nil || row.AbandonmentFraction != nil || row.MeetsTargets {
			t.Fatalf("undefined denominators became observations: %+v", row)
		}
	}
	c = tinyPlan()
	c.Servers = []int{1}
	c.MinOnTimeFraction = 1
	c.MaxAbandonmentFraction = 0
	infeasible := mustPlan(t, c)
	if infeasible.MinServers != nil || len(infeasible.Frontier) != 0 || infeasible.Rows[0].OnTimeFraction == nil {
		t.Fatal("failed empirical search suggested a candidate")
	}
}

func TestCapacityRejectsInvalidAndExcessiveGrids(t *testing.T) {
	for _, mutate := range []func(*queue.PlanConfig){
		func(c *queue.PlanConfig) { c.Servers = []int{2, 2} }, func(c *queue.PlanConfig) { c.Servers = []int{17} },
		func(c *queue.PlanConfig) { c.Policies = nil }, func(c *queue.PlanConfig) { c.Policies = []string{"sjf", "sjf"} },
		func(c *queue.PlanConfig) { c.Policies = []string{"unknown"} }, func(c *queue.PlanConfig) { c.Replications = 0 },
		func(c *queue.PlanConfig) { c.Workers = 9 }, func(c *queue.PlanConfig) { c.MinOnTimeFraction = math.NaN() },
		func(c *queue.PlanConfig) { c.MaxAbandonmentFraction = 1.1 }, func(c *queue.PlanConfig) { c.WaitThresholdMS = -1 },
		func(c *queue.PlanConfig) {
			c.Workload = queue.DefaultWorkload()
			c.Workload.ArrivalsPerHour = 18000
			c.Replications = 30
		},
		func(c *queue.PlanConfig) {
			c.Servers = []int{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16}
			c.Replications = 500
		},
	} {
		c := tinyPlan()
		mutate(&c)
		if err := c.Validate(); err == nil {
			t.Fatalf("invalid plan accepted %+v", c)
		}
		if _, err := queue.PlanCapacity(context.Background(), c); err == nil {
			t.Fatal("plan skipped validation")
		}
	}
	if _, err := queue.PlanCapacity(nil, tinyPlan()); err == nil {
		t.Fatal("nil context accepted")
	}
}

func TestCapacityUsesInclusiveEmpiricalThresholds(t *testing.T) {
	c := tinyPlan()
	c.Servers = []int{2}
	c.Policies = []string{"fifo"}
	initial := mustPlan(t, c).Rows[0]
	c.MinOnTimeFraction = *initial.OnTimeFraction
	c.MaxAbandonmentFraction = *initial.AbandonmentFraction
	atEquality := mustPlan(t, c)
	if !atEquality.Rows[0].MeetsTargets || len(atEquality.Frontier) != 1 {
		t.Fatal("an observed rate exactly on its boundary must qualify")
	}
	c.MinOnTimeFraction = math.Nextafter(c.MinOnTimeFraction, 1)
	above := mustPlan(t, c)
	if above.Rows[0].MeetsTargets || above.MinServers != nil {
		t.Fatal("an unattained threshold qualified")
	}
}

func TestCapacityChecksRealizedBudgetAfterExpectedBudgetPasses(t *testing.T) {
	c := queue.DefaultPlan()
	c.Workload.ArrivalsPerHour, c.Workload.RushMultiplier = 20833, 1
	c.Seed, c.Replications, c.Workers = 2, 2, 4
	c.Servers = make([]int, queue.MaxServers)
	for i := range c.Servers {
		c.Servers[i] = i + 1
	}
	// 1,999,968 expected job evaluations. These independent replications
	// actually generate 41,761 arrivals across 48 choices -> 2,004,528.
	if err := c.Validate(); err != nil {
		t.Fatal("expected demand should pass:", err)
	}
	report, err := queue.PlanCapacity(context.Background(), c)
	if err == nil || !strings.Contains(err.Error(), "realized") || len(report.Rows) != 0 {
		t.Fatalf("expected a realized work limit with no partial report, got %v", err)
	}
}

func TestCapacityCancellationReturnsNoPartialReportOrLiveWorkers(t *testing.T) {
	c := queue.DefaultPlan()
	c.Replications = 50
	c.Workers = 4
	c.Workload.ArrivalsPerHour = 1800
	for i := 0; i < 3; i++ {
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan error, 1)
		go func() {
			r, err := queue.PlanCapacity(ctx, c)
			if len(r.Rows) > 0 || len(r.Frontier) > 0 {
				done <- fmt.Errorf("partial result returned")
				return
			}
			done <- err
		}()
		time.Sleep(2 * time.Millisecond)
		cancel()
		select {
		case err := <-done:
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("expected cancellation, got %v", err)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("workers failed to exit")
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := queue.PlanCapacity(ctx, c); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	buf := make([]byte, 128<<10)
	if n := runtime.Stack(buf, true); bytes.Contains(buf[:n], []byte("/queue.PlanCapacity.func")) {
		t.Fatal("a plan worker survived return")
	}
}

func BenchmarkPlanWorkers(b *testing.B) {
	for _, workers := range []int{1, 4} {
		b.Run(fmt.Sprintf("workers-%d", workers), func(b *testing.B) {
			c := queue.DefaultPlan()
			c.Workers = workers
			c.Replications = 12
			c.Workload.ArrivalsPerHour = 600
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				if _, err := queue.PlanCapacity(context.Background(), c); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
