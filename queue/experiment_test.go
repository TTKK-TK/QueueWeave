package queue

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"reflect"
	"strconv"
	"strings"
	"testing"
)

func TestGeneratedWorkloadsAreDeterministicAndStreamsStaySeparate(t *testing.T) {
	ctx := context.Background()
	config := DefaultWorkload()
	first, err := GenerateWorkload(ctx, config, 181)
	if err != nil || len(first) < 10 {
		t.Fatalf("generate: %v, %d arrivals", err, len(first))
	}
	again, _ := GenerateWorkload(ctx, config, 181)
	other, _ := GenerateWorkload(ctx, config, -181)
	if !reflect.DeepEqual(first, again) || reflect.DeepEqual(first, other) {
		t.Fatal("seed reproducibility or separation failed")
	}
	if err := Validate(Scenario{HorizonMS: config.HorizonMS, Servers: 1, Jobs: first}); err != nil {
		t.Fatal(err)
	}
	config.UrgentProbability = 1
	urgent, _ := GenerateWorkload(ctx, config, 181)
	config.MeanPatienceMS = 0
	patient, _ := GenerateWorkload(ctx, config, 181)
	config.MeanServiceMS *= 2
	slower, _ := GenerateWorkload(ctx, config, 181)
	for i, job := range first {
		if (i > 0 && first[i-1].ArrivalMS > job.ArrivalMS) || job.ArrivalMS < 0 || job.ArrivalMS >= config.HorizonMS {
			t.Fatalf("nonchronological job %d", i)
		}
		if urgent[i].Priority != 0 || urgent[i].ArrivalMS != job.ArrivalMS ||
			urgent[i].ServiceMS != job.ServiceMS || *urgent[i].PatienceMS != *job.PatienceMS {
			t.Fatal("changing class probability disturbed a different random stream")
		}
		if patient[i].PatienceMS != nil || patient[i].ServiceMS != job.ServiceMS || patient[i].ArrivalMS != job.ArrivalMS {
			t.Fatal("disabling abandonment disturbed service or arrivals")
		}
		if slower[i].ArrivalMS != job.ArrivalMS || slower[i].ServiceMS < 2*job.ServiceMS-1 ||
			slower[i].ServiceMS > 2*job.ServiceMS {
			t.Fatal("rescaling service did not preserve the common draw")
		}
	}
}

func TestPiecewiseRateHasNoArrivalsInsideZeroRateRush(t *testing.T) {
	w := DefaultWorkload()
	w.RushMultiplier = 0
	jobs, err := GenerateWorkload(context.Background(), w, 7)
	if err != nil {
		t.Fatal(err)
	}
	left, right := 0, 0
	for _, job := range jobs {
		switch {
		case job.ArrivalMS < w.HorizonMS/3:
			left++
		case job.ArrivalMS >= 2*w.HorizonMS/3:
			right++
		default:
			t.Fatalf("arrival in zero-intensity interval: %d", job.ArrivalMS)
		}
	}
	if left == 0 || right == 0 {
		t.Fatal("fixture must cover both ordinary-rate intervals")
	}
}

func TestPairedRunsReplayBothScenariosAndEstimateReplicationMeans(t *testing.T) {
	ctx := context.Background()
	c := DefaultExperiment()
	c.Replications = 9
	report, err := RunExperiment(ctx, c)
	if err != nil {
		t.Fatal(err)
	}
	unique := map[string]bool{}
	sum := 0.0
	for i, row := range report.Runs {
		if unique[row.Seed] || row.Index != i+1 {
			t.Fatalf("replication identity %d %q", row.Index, row.Seed)
		}
		unique[row.Seed] = true
		seed, err := strconv.ParseInt(row.Seed, 10, 64)
		if err != nil {
			t.Fatal(err)
		}
		jobs, err := GenerateWorkload(ctx, c.Workload, seed)
		if err != nil || row.Arrivals != len(jobs) {
			t.Fatalf("arrival replay failed: %v", err)
		}
		for _, side := range []struct {
			servers            int
			policy             string
			wait               *float64
			abandon            *float64
			started, abandoned int
		}{
			{c.ServersA, c.PolicyA, row.WaitAMS, row.AbandonmentA, row.StartedA, row.AbandonedA},
			{c.ServersB, c.PolicyB, row.WaitBMS, row.AbandonmentB, row.StartedB, row.AbandonedB},
		} {
			r, err := Simulate(Scenario{Servers: side.servers, Policy: side.policy, HorizonMS: c.Workload.HorizonMS, Jobs: jobs})
			if err != nil || !reflect.DeepEqual(r.Summary.MeanWaitMS, side.wait) || r.Summary.Started != side.started ||
				r.Summary.Abandoned != side.abandoned || !reflect.DeepEqual(abandonment(r.Summary), side.abandon) {
				t.Fatalf("could not reproduce %s replication %d: %v", side.policy, row.Index, err)
			}
		}
		sum += *row.WaitBMS - *row.WaitAMS
	}
	if report.WaitMS.ValidPairs != len(report.Runs) || *report.WaitMS.MeanDifference != sum/float64(len(report.Runs)) {
		t.Fatal("difference must average the paired replication-level differences")
	}
	// Extending a run or changing its bootstrap work cannot change earlier jobs.
	c.Replications++
	c.BootstrapSamples = 100
	longer, err := RunExperiment(ctx, c)
	if err != nil || !reflect.DeepEqual(report.Runs, longer.Runs[:len(report.Runs)]) {
		t.Fatalf("replication prefix changed: %v", err)
	}
}

func TestIdenticalPoliciesHaveZeroPairedDifferencesAndIntervals(t *testing.T) {
	c := DefaultExperiment()
	c.PolicyB = c.PolicyA
	c.Replications = 6
	first, err := RunExperiment(context.Background(), c)
	if err != nil {
		t.Fatal(err)
	}
	again, _ := RunExperiment(context.Background(), c)
	if !reflect.DeepEqual(first, again) {
		t.Fatal("experiment including bootstrap bounds must repeat for the same seed")
	}
	for _, m := range []PairedMetric{first.WaitMS, first.AbandonmentRate} {
		if m.ValidPairs != c.Replications || m.MeanDifference == nil || *m.MeanDifference != 0 || m.CI95 == nil ||
			m.CI95.Low != 0 || m.CI95.High != 0 {
			t.Fatalf("identical policies: %+v", m)
		}
	}
}

func TestMissingMetricsAndSinglePairAreNotTurnedIntoZeroObservations(t *testing.T) {
	f := func(x float64) *float64 { return &x }
	pairs := []observedPair{{f(10), nil}, {nil, f(8)}, {f(2), f(5)}, {f(4), f(3)}, {nil, nil}}
	metric, err := summarizePairs(context.Background(), pairs, 1000, newStream(1, 2))
	if err != nil || metric.ValidA != 3 || metric.ValidB != 3 || metric.ValidPairs != 2 ||
		*metric.MeanA != 16.0/3 || *metric.MeanB != 16.0/3 || *metric.MeanDifference != 1 ||
		metric.CI95 == nil || metric.CI95.Low != -1 || metric.CI95.High != 3 {
		t.Fatalf("missingness or bootstrap error: %+v, %v", metric, err)
	}
	one, _ := summarizePairs(context.Background(), []observedPair{{f(2), f(5)}}, 1000, newStream(1, 2))
	if one.CI95 != nil || *one.MeanDifference != 3 {
		t.Fatal("one pair supports a mean, not an uncertainty interval")
	}
	if p := abandonment(Summary{Total: 10, NotArrived: 2, Abandoned: 3}); p == nil || *p != 3.0/8 {
		t.Fatal("abandonment denominator must exclude jobs which did not arrive")
	}
	c := DefaultExperiment()
	c.Workload.ArrivalsPerHour = 0
	c.Replications = 4
	report, err := RunExperiment(context.Background(), c)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range []PairedMetric{report.WaitMS, report.AbandonmentRate} {
		if !reflect.DeepEqual(m, PairedMetric{}) {
			t.Fatalf("empty replication is not observed zero: %+v", m)
		}
	}
	encoded, _ := json.Marshal(report)
	if !strings.Contains(string(encoded), `"mean_difference":null`) || !strings.Contains(string(encoded), `"ci95":null`) {
		t.Fatal("undefined report metrics must encode as JSON null")
	}
}

func TestSwapAndNoBootstrap(t *testing.T) {
	c := DefaultExperiment()
	c.Replications = 8
	c.ServersB = 3
	first, err := RunExperiment(context.Background(), c)
	if err != nil {
		t.Fatal(err)
	}
	c.PolicyA, c.PolicyB = c.PolicyB, c.PolicyA
	c.ServersA, c.ServersB = c.ServersB, c.ServersA
	other, err := RunExperiment(context.Background(), c)
	if err != nil {
		t.Fatal(err)
	}
	for _, pair := range [][2]PairedMetric{{first.WaitMS, other.WaitMS}, {first.AbandonmentRate, other.AbandonmentRate}} {
		a, b := pair[0], pair[1]
		if *a.MeanDifference != -*b.MeanDifference || math.Abs(a.CI95.Low+b.CI95.High) > 1e-8 ||
			math.Abs(a.CI95.High+b.CI95.Low) > 1e-8 {
			t.Fatal("swapping policies must reverse the paired effect")
		}
	}
	c.BootstrapSamples = 0
	noCI, _ := RunExperiment(context.Background(), c)
	if noCI.WaitMS.CI95 != nil || noCI.AbandonmentRate.CI95 != nil || !reflect.DeepEqual(noCI.Runs, other.Runs) {
		t.Fatal("turning off bootstrap must leave per-replication metrics alone")
	}
}

type cancelOnCheck struct {
	context.Context
	cancel context.CancelFunc
	left   int
}

func (ctx *cancelOnCheck) Err() error {
	ctx.left--
	if ctx.left == 0 {
		ctx.cancel()
	}
	return ctx.Context.Err()
}

func TestBudgetsAndCancellation(t *testing.T) {
	for _, invalid := range []func(*ExperimentConfig){
		func(c *ExperimentConfig) { c.Replications = 0 },
		func(c *ExperimentConfig) { c.Replications = 501 },
		func(c *ExperimentConfig) { c.ServersB = 17 },
		func(c *ExperimentConfig) { c.PolicyA = "accidental" },
		func(c *ExperimentConfig) { c.BootstrapSamples = 2 },
		func(c *ExperimentConfig) { c.Workload.ArrivalsPerHour = math.NaN() },
		func(c *ExperimentConfig) { c.Workload.RushMultiplier = math.Inf(1) },
		func(c *ExperimentConfig) { c.Workload.MeanServiceMS = 0 },
		func(c *ExperimentConfig) { c.Workload.UrgentProbability = 1.2 },
		func(c *ExperimentConfig) { c.Workload.ArrivalsPerHour = 80_000 },
		func(c *ExperimentConfig) { c.Workload.ArrivalsPerHour = 10_000; c.Replications = 150 },
	} {
		c := DefaultExperiment()
		invalid(&c)
		if _, err := RunExperiment(context.Background(), c); err == nil {
			t.Fatalf("accepted invalid case: %+v", c)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := RunExperiment(ctx, DefaultExperiment()); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	ctx, cancel = context.WithCancel(context.Background())
	defer cancel()
	trap := &cancelOnCheck{Context: ctx, cancel: cancel, left: 3}
	w := DefaultWorkload()
	w.ArrivalsPerHour = 1000
	jobs, err := GenerateWorkload(trap, w, 9)
	if jobs != nil || !errors.Is(err, context.Canceled) {
		t.Fatalf("generator leaked partial data or ignored cancellation: %v", err)
	}
	ctx, cancel = context.WithCancel(context.Background())
	defer cancel()
	trap = &cancelOnCheck{Context: ctx, cancel: cancel, left: 3}
	value := 1.0
	pairs := []observedPair{{&value, &value}, {&value, &value}}
	m, err := summarizePairs(trap, pairs, 1000, newStream(1, 2))
	if !reflect.DeepEqual(m, PairedMetric{}) || !errors.Is(err, context.Canceled) {
		t.Fatalf("bootstrap leaked a partial estimate or ignored cancellation: %v", err)
	}
}
