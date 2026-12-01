package queue_test

import (
	"encoding/json"
	"fmt"
	"math/rand"
	"reflect"
	"strings"
	"testing"

	"github.com/TTKK-TK/QueueWeave/queue"
)

func ms(value int64) *int64 { return &value }

func mustRun(t *testing.T, s queue.Scenario) queue.Result {
	t.Helper()
	result, err := queue.Simulate(s)
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func checkConservation(t *testing.T, s queue.Scenario, result queue.Result) {
	t.Helper()
	m := result.Summary
	if m.Total != m.Served+m.Abandoned+m.Waiting+m.InService+m.NotArrived || m.Started != m.Served+m.InService {
		t.Fatalf("unbalanced job counts: %+v", m)
	}
	var queueArea, busyArea int64
	for _, j := range result.Outcomes {
		if j.WaitMS != nil {
			queueArea += *j.WaitMS
		}
		if j.StartMS != nil {
			end := s.HorizonMS
			if j.EndMS != nil {
				end = *j.EndMS
			}
			busyArea += end - *j.StartMS
			if j.Server == nil || *j.Server < 1 || *j.Server > s.Servers || *j.StartMS < j.ArrivalMS {
				t.Fatalf("invalid assignment: %+v", j)
			}
		}
	}
	if m.QueueAreaMS != queueArea || m.BusyAreaMS != busyArea || m.Utilization < 0 || m.Utilization > 1 {
		t.Fatalf("integral mismatch: queue %d/%d, busy %d/%d, utilization %v", m.QueueAreaMS, queueArea, m.BusyAreaMS, busyArea, m.Utilization)
	}
}

func TestTiesDeadlineAndHorizon(t *testing.T) {
	s := queue.Scenario{HorizonMS: 10, Servers: 1, Policy: queue.PolicyFIFO, LogLimit: 50, Jobs: []queue.Job{
		{ID: "running", ArrivalMS: 0, ServiceMS: 5},
		{ID: "older", ArrivalMS: 1, ServiceMS: 7, PatienceMS: ms(4)},
		{ID: "impatient", ArrivalMS: 2, ServiceMS: 1, DeadlineMS: ms(5)},
		{ID: "new", ArrivalMS: 5, ServiceMS: 1, DeadlineMS: ms(10)},
		{ID: "outside", ArrivalMS: 10, ServiceMS: 1},
	}}
	r := mustRun(t, s)
	var atFive []string
	for _, event := range r.Log {
		if event.TimeMS >= s.HorizonMS {
			t.Fatal("logged event beyond horizon", event)
		}
		if event.TimeMS == 5 {
			atFive = append(atFive, event.Kind+":"+event.JobID)
		}
	}
	if want := []string{"complete:running", "arrival:new", "start:older", "abandon:impatient"}; !reflect.DeepEqual(atFive, want) {
		t.Fatalf("at 5 ms: %v", atFive)
	}
	m := r.Summary
	if m.Served != 1 || m.InService != 1 || m.Waiting != 1 || m.NotArrived != 1 || m.Abandoned != 1 ||
		m.QueueAreaMS != 12 || m.BusyAreaMS != 10 || m.MeanQueue != 1.2 || m.Utilization != 1 ||
		*m.MeanWaitMS != 2 || *m.MeanServedWaitMS != 0 || *m.MeanAbandonWaitMS != 3 || *m.P95WaitMS != 4 {
		t.Fatalf("unexpected summary: %+v", m)
	}
	if r.Outcomes[1].EndMS != nil || *r.Outcomes[1].StartMS != 5 || *r.Outcomes[3].WaitMS != 5 || r.Outcomes[4].WaitMS != nil {
		t.Fatal("bad censored outcomes", r.Outcomes)
	}
	checkConservation(t, s, r)
}

func TestPoliciesAreNonpreemptiveAndResolveEqualRanksByArrivalThenInput(t *testing.T) {
	jobs := []queue.Job{
		{ID: "running", ArrivalMS: 0, ServiceMS: 5, Priority: 9},
		{ID: "z", ArrivalMS: 1, ServiceMS: 3, Priority: 1},
		{ID: "a", ArrivalMS: 1, ServiceMS: 3, Priority: 1},
		{ID: "fast", ArrivalMS: 2, ServiceMS: 1, Priority: 10},
		{ID: "high", ArrivalMS: 2, ServiceMS: 8, Priority: -2},
	}
	for policy, want := range map[string][]string{
		"fifo":     {"running", "z", "a", "fast", "high"},
		"sjf":      {"running", "fast", "z", "a", "high"},
		"priority": {"running", "high", "z", "a", "fast"},
	} {
		s := queue.Scenario{Servers: 1, HorizonMS: 40, Policy: policy, Jobs: jobs, LogLimit: 50}
		r := mustRun(t, s)
		var got []string
		for _, event := range r.Log {
			if event.Kind == "start" {
				got = append(got, event.JobID)
			}
		}
		if !reflect.DeepEqual(got, want) || *r.Outcomes[0].EndMS != 5 {
			t.Fatalf("%s starts: %v", policy, got)
		}
		checkConservation(t, s, r)
	}
}

func TestLowestServerAndZeroWorkAtDeadline(t *testing.T) {
	s := queue.Scenario{Servers: 2, HorizonMS: 5, Jobs: []queue.Job{
		{ID: "z0", ServiceMS: 0, PatienceMS: ms(0)}, {ID: "z1", ServiceMS: 0, PatienceMS: ms(0)},
		{ID: "a", ServiceMS: 3}, {ID: "b", ServiceMS: 3},
		{ID: "at-release", ArrivalMS: 3, ServiceMS: 2}, {ID: "also", ArrivalMS: 3, ServiceMS: 2},
	}, LogLimit: 30}
	r := mustRun(t, s)
	servers := []int{1, 1, 1, 2, 1, 2}
	for i, j := range r.Outcomes {
		if j.Server == nil || *j.Server != servers[i] || *j.WaitMS != 0 {
			t.Fatalf("unexpected server/queue time: %+v", j)
		}
	}
	if r.Summary.Served != 4 || r.Summary.InService != 2 || r.Summary.BusyAreaMS != 10 || r.Summary.QueueAreaMS != 0 {
		t.Fatal("completion exactly at H classified incorrectly", r.Summary)
	}
	if r.Outcomes[4].EndMS != nil || r.Outcomes[5].EndMS != nil || *r.Outcomes[0].EndMS != 0 {
		t.Fatal("wrong end timestamps")
	}
	checkConservation(t, s, r)
}

func TestLogsAreBoundedAndOutcomesStayInInputOrder(t *testing.T) {
	s := queue.Scenario{HorizonMS: 5, Servers: 1, Jobs: []queue.Job{
		{ID: "second", ArrivalMS: 2, ServiceMS: 1}, {ID: "first", ServiceMS: 1},
	}, LogLimit: 2}
	r := mustRun(t, s)
	if len(r.Log) != 2 || r.EventCount != 6 || !r.LogTruncated || r.Outcomes[0].ID != "second" || r.Log[0].JobID != "first" {
		t.Fatal("unexpected bounded replay", r)
	}
	s.LogLimit = 0
	without := mustRun(t, s)
	if without.EventCount != 6 || without.LogTruncated || len(without.Log) != 0 || !reflect.DeepEqual(r.Outcomes, without.Outcomes) {
		t.Fatal("disabled replay must not change outcomes")
	}
	s.Jobs = nil
	empty := mustRun(t, s)
	if empty.Policy != "fifo" || empty.Summary.P95WaitMS != nil || empty.Summary.MeanWaitMS != nil || empty.Summary.Utilization != 0 {
		t.Fatal("empty statistics must leave undefined waits null", empty)
	}
	bytes, err := json.Marshal(empty)
	if err != nil || !strings.Contains(string(bytes), `"outcomes":[]`) || !strings.Contains(string(bytes), `"log":[]`) {
		t.Fatalf("empty output JSON: %s", bytes)
	}
}

func TestValidation(t *testing.T) {
	good := queue.Scenario{HorizonMS: 2, Servers: 1, Jobs: []queue.Job{{ID: "a", ServiceMS: 1}}}
	for _, edit := range []func(*queue.Scenario){
		func(s *queue.Scenario) { s.HorizonMS = 0 }, func(s *queue.Scenario) { s.Servers = 17 },
		func(s *queue.Scenario) { s.Policy = "unknown" }, func(s *queue.Scenario) { s.LogLimit = -1 },
		func(s *queue.Scenario) { s.Jobs[0].ID = "  " }, func(s *queue.Scenario) { s.Jobs[0].ID = strings.Repeat("x", 257) },
		func(s *queue.Scenario) { s.Jobs = append(s.Jobs, s.Jobs[0]) }, func(s *queue.Scenario) { s.Jobs[0].ArrivalMS = -1 },
		func(s *queue.Scenario) { s.Jobs[0].ServiceMS = queue.MaxHorizonMS + 1 },
		func(s *queue.Scenario) { s.Jobs[0].Priority = 1_000_000_001 },
		func(s *queue.Scenario) { s.Jobs[0].PatienceMS = ms(-1) },
		func(s *queue.Scenario) { s.Jobs[0].DeadlineMS = ms(1); s.Jobs[0].ArrivalMS = 2 },
		func(s *queue.Scenario) { s.Jobs[0].DeadlineMS, s.Jobs[0].PatienceMS = ms(1), ms(1) },
	} {
		bad := good
		bad.Jobs = append([]queue.Job(nil), good.Jobs...)
		edit(&bad)
		if err := queue.Validate(bad); err == nil {
			t.Fatalf("invalid input accepted: %+v", bad)
		}
		if _, err := queue.Simulate(bad); err == nil {
			t.Fatal("simulation skipped validation")
		}
	}
}

// Independent integer-tick reference: scans all jobs for each dispatch instead
// of using the production priority queue, sorted event streams or area jumps.
type refResult struct {
	status             string
	start, end, server int64 // -1 means undefined
}

func reference(s queue.Scenario) ([]refResult, int64, int64) {
	out := make([]refResult, len(s.Jobs))
	for i := range out {
		out[i] = refResult{"not_arrived", -1, -1, -1}
	}
	slots := make([]int, s.Servers)
	for i := range slots {
		slots[i] = -1
	}
	var queueArea, busyArea int64
	for tick := int64(0); tick < s.HorizonMS; tick++ {
		for k, i := range slots {
			if i >= 0 && out[i].start+s.Jobs[i].ServiceMS == tick {
				out[i].status, out[i].end, slots[k] = "served", tick, -1
			}
		}
		for i, j := range s.Jobs {
			if j.ArrivalMS == tick {
				out[i].status = "waiting"
			}
		}
		for server := range slots {
			for slots[server] < 0 {
				best := -1
				var bestRank, bestTime int64
				for i, j := range s.Jobs {
					if out[i].status != "waiting" {
						continue
					}
					var rank int64
					switch s.Policy {
					case "sjf":
						rank = j.ServiceMS
					case "priority":
						rank = int64(j.Priority)
					}
					if best < 0 || rank < bestRank || (rank == bestRank && j.ArrivalMS < bestTime) {
						best, bestRank, bestTime = i, rank, j.ArrivalMS
					}
				}
				if best < 0 {
					break
				}
				out[best].start, out[best].server = tick, int64(server+1)
				if s.Jobs[best].ServiceMS == 0 {
					out[best].status, out[best].end = "served", tick
				} else {
					slots[server], out[best].status = best, "in_service"
				}
			}
		}
		for i, j := range s.Jobs {
			expires := j.PatienceMS != nil && j.ArrivalMS+*j.PatienceMS == tick || j.DeadlineMS != nil && *j.DeadlineMS == tick
			if out[i].status == "waiting" && expires {
				out[i].status, out[i].end = "abandoned", tick
			}
			switch out[i].status {
			case "waiting":
				queueArea++
			case "in_service":
				busyArea++
			}
		}
	}
	return out, queueArea, busyArea
}

func optional(p *int64) int64 {
	if p == nil {
		return -1
	}
	return *p
}

func TestRandomizedAgainstTickReference(t *testing.T) {
	rng := rand.New(rand.NewSource(110037))
	for run := 0; run < 160; run++ {
		s := queue.Scenario{HorizonMS: int64(1 + rng.Intn(24)), Servers: 1 + rng.Intn(3), Jobs: make([]queue.Job, rng.Intn(22)), LogLimit: 100}
		for i := range s.Jobs {
			j := queue.Job{ID: fmt.Sprint(i), ArrivalMS: int64(rng.Intn(18)), ServiceMS: int64(rng.Intn(9)), Priority: rng.Intn(7) - 3}
			switch rng.Intn(3) {
			case 0:
				j.PatienceMS = ms(int64(rng.Intn(10)))
			case 1:
				j.DeadlineMS = ms(j.ArrivalMS + int64(rng.Intn(10)))
			}
			s.Jobs[i] = j
		}
		for _, policy := range []string{"fifo", "sjf", "priority"} {
			s.Policy = policy
			r := mustRun(t, s)
			want, qa, ba := reference(s)
			if qa != r.Summary.QueueAreaMS || ba != r.Summary.BusyAreaMS {
				t.Fatalf("run %d %s areas %d/%d, %d/%d", run, policy, qa, r.Summary.QueueAreaMS, ba, r.Summary.BusyAreaMS)
			}
			for i, j := range r.Outcomes {
				server := int64(-1)
				if j.Server != nil {
					server = int64(*j.Server)
				}
				got := refResult{j.Status, optional(j.StartMS), optional(j.EndMS), server}
				if got != want[i] {
					t.Fatalf("run %d %s job %d: %+v vs %+v", run, policy, i, got, want[i])
				}
			}
			checkConservation(t, s, r)
		}
	}
}

func TestFullCapacityBatch(t *testing.T) {
	n := queue.MaxJobs
	s := queue.Scenario{Servers: 16, HorizonMS: 10000, Jobs: make([]queue.Job, n), Policy: "fifo", LogLimit: 4}
	for i := range s.Jobs {
		s.Jobs[i] = queue.Job{ID: fmt.Sprint(i), ServiceMS: 1}
	}
	r := mustRun(t, s)
	if r.Summary.Served != n || r.Summary.BusyAreaMS != int64(n) || r.EventCount != 3*n || *r.Outcomes[n-1].StartMS != 6249 {
		t.Fatalf("100,000-job batch failed: %+v", r.Summary)
	}
	checkConservation(t, s, r)
}

func TestNearestRankPercentileAndMeanDenominators(t *testing.T) {
	s := queue.Scenario{Servers: 1, HorizonMS: 21}
	for i := 0; i < 20; i++ {
		s.Jobs = append(s.Jobs, queue.Job{ID: fmt.Sprint(i), ServiceMS: 1})
	}
	r := mustRun(t, s)
	if *r.Summary.P95WaitMS != 18 || *r.Summary.MeanWaitMS != 9.5 || *r.Summary.MeanServedWaitMS != 9.5 ||
		r.Summary.MeanAbandonWaitMS != nil {
		t.Fatalf("nearest rank and means: %+v", r.Summary)
	}
	// At 1 ms only the first job has started; it has not yet completed.
	s.HorizonMS = 1
	r = mustRun(t, s)
	if r.Summary.Served != 0 || r.Summary.MeanServedWaitMS != nil || *r.Summary.MeanWaitMS != 0 ||
		*r.Summary.P95WaitMS != 0 || r.Summary.Waiting != 19 {
		t.Fatalf("censored wait denominators: %+v", r.Summary)
	}
}

func TestSimulationDoesNotMutateOrAliasInputs(t *testing.T) {
	patience := int64(2)
	s := queue.Scenario{Servers: 1, HorizonMS: 8, Jobs: []queue.Job{
		{ID: "late", ArrivalMS: 4, ServiceMS: 1, PatienceMS: &patience},
		{ID: "early", ArrivalMS: 0, ServiceMS: 5, DeadlineMS: ms(3)},
	}}
	first := mustRun(t, s)
	second := mustRun(t, s)
	if !reflect.DeepEqual(first, second) || s.Jobs[0].ID != "late" {
		t.Fatal("repeat simulation changed ordering or inputs")
	}
	*first.Outcomes[0].DeadlineMS = 500
	*first.Outcomes[1].DeadlineMS = 600
	if patience != 2 || *s.Jobs[1].DeadlineMS != 3 || *second.Outcomes[0].DeadlineMS != 6 {
		t.Fatal("outcome unexpectedly aliases caller input")
	}
}
