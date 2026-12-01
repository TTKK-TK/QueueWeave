package queue

import (
	"context"
	"errors"
	"math/rand"
	"reflect"
	"testing"
)

func TestShiftBoundaryByHand(t *testing.T) {
	patience := int64(6)
	input := ShiftScenario{Scenario: Scenario{HorizonMS: 14, Servers: 2, Policy: PolicyFIFO, LogLimit: 30,
		Jobs: []Job{{ID: "A", ServiceMS: 6}, {ID: "B", ServiceMS: 10}, {ID: "C", ArrivalMS: 1, ServiceMS: 3},
			{ID: "D", ArrivalMS: 2, PatienceMS: &patience}, {ID: "E", ArrivalMS: 8, ServiceMS: 2}, {ID: "F", ArrivalMS: 11, ServiceMS: 3}}},
		Shifts: []RosterChange{{0, 2}, {3, 1}, {5, 0}, {8, 2}, {11, 1}}}
	out, err := SimulateShifts(context.Background(), input)
	if err != nil {
		t.Fatal(err)
	}
	want := []DeskTime{{6, 0, 6, 3}, {2, 2, 4, 4}, {0, 4, 4, 6}, {6, 0, 6, 2}, {3, 1, 4, 0}}
	for i, p := range out.Periods {
		if p.DeskTime != want[i] {
			t.Errorf("period %d got %+v want %+v", i, p.DeskTime, want[i])
		}
	}
	if out.Totals != (DeskTime{17, 7, 24, 15}) || *out.StaffedUtilization != 1 {
		t.Fatal(out)
	}
	r := out.Result
	if r.Summary.Served != 4 || r.Summary.Abandoned != 1 || r.Summary.InService != 1 || r.Summary.QueueAreaMS != 15 || r.Summary.BusyAreaMS != 24 {
		t.Fatal(r.Summary)
	}
	if r.Outcomes[3].Status != StatusAbandoned || *r.Outcomes[3].EndMS != 8 || *r.Outcomes[4].Server != 2 || r.Outcomes[5].EndMS != nil {
		t.Fatal(r.Outcomes)
	}
	if out.Periods[3].Started != 2 || out.Periods[3].Abandoned != 1 || out.Periods[4].Completed != 2 {
		t.Fatal(out.Periods)
	}
}

func TestShiftFixedCompatibilityAndClosedStarts(t *testing.T) {
	s := Scenario{HorizonMS: 8, Servers: 2, LogLimit: 20, Jobs: []Job{{ID: "a", ServiceMS: 3}, {ID: "b", ServiceMS: 4}, {ID: "c", ServiceMS: 1}}}
	fixed, _ := Simulate(s)
	scheduled, err := SimulateShifts(context.Background(), ShiftScenario{s, []RosterChange{{0, 2}}})
	if err != nil || !reflect.DeepEqual(fixed, scheduled.Result) {
		t.Fatal(fixed, scheduled, err)
	}
	closed, err := SimulateShifts(context.Background(), ShiftScenario{s, []RosterChange{{0, 0}}})
	if err != nil || closed.StaffedUtilization != nil || closed.Totals.QueueAreaMS != 24 || closed.Result.Summary.Waiting != 3 {
		t.Fatal(closed, err)
	}
	p := int64(3)
	s.Jobs = []Job{{ID: "instant", PatienceMS: &p}, {ID: "exact", PatienceMS: &p, ServiceMS: 1}}
	result, err := SimulateShifts(context.Background(), ShiftScenario{s, []RosterChange{{0, 0}, {3, 1}}})
	if err != nil || result.Result.Summary.Served != 2 || *result.Result.Outcomes[1].StartMS != 3 {
		t.Fatal(result, err)
	}
}

func TestShiftInvalidAndCanceled(t *testing.T) {
	s := Scenario{HorizonMS: 10, Servers: 2}
	for _, rows := range [][]RosterChange{nil, {{1, 1}}, {{0, 1}, {0, 2}}, {{0, 3}}, {{0, -1}}, {{0, 1}, {10, 1}}, make([]RosterChange, MaxShifts+1)} {
		if _, err := SimulateShifts(context.Background(), ShiftScenario{s, rows}); err == nil {
			t.Fatal(rows)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := SimulateShifts(ctx, ShiftScenario{s, []RosterChange{{0, 2}}}); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

// Independent small-grid reference. Advance one millisecond at a time, find the
// next eligible ticket by a full search and sum post-event occupancy directly.
// No heap, event scheduling code or common accounting helpers are used here.
func shiftReference(s Scenario, shifts []RosterChange) ([]DeskTime, []string, []int64, []int) {
	n := len(s.Jobs)
	states := make([]string, n)
	starts := make([]int64, n)
	assigned := make([]int, n)
	for i := range states {
		states[i] = StatusNotArrived
		starts[i] = -1
	}
	slots := make([]int, s.Servers)
	for i := range slots {
		slots[i] = -1
	}
	sums := make([]DeskTime, len(shifts))
	which := 0
	for tm := int64(0); tm < s.HorizonMS; tm++ {
		if which+1 < len(shifts) && shifts[which+1].AtMS == tm {
			which++
		}
		open := shifts[which].Open
		for k, i := range slots {
			if i >= 0 && starts[i]+s.Jobs[i].ServiceMS == tm {
				states[i] = StatusServed
				slots[k] = -1
			}
		}
		for i, j := range s.Jobs {
			if j.ArrivalMS == tm {
				states[i] = StatusWaiting
			}
		}
		for k := 0; k < open; k++ {
			for slots[k] < 0 {
				best := -1
				for i, j := range s.Jobs {
					if states[i] != StatusWaiting {
						continue
					}
					if best < 0 {
						best = i
						continue
					}
					other := s.Jobs[best]
					take := false
					switch {
					case s.Policy == PolicySJF && j.ServiceMS != other.ServiceMS:
						take = j.ServiceMS < other.ServiceMS
					case s.Policy == PolicyPriority && j.Priority != other.Priority:
						take = j.Priority < other.Priority
					default:
						take = j.ArrivalMS < other.ArrivalMS
					}
					if take {
						best = i
					}
				}
				if best < 0 {
					break
				}
				starts[best] = tm
				assigned[best] = k + 1
				if s.Jobs[best].ServiceMS == 0 {
					states[best] = StatusServed
					continue
				}
				states[best] = StatusInService
				slots[k] = best
			}
		}
		for i, j := range s.Jobs {
			if states[i] == StatusWaiting {
				if j.PatienceMS != nil && tm == j.ArrivalMS+*j.PatienceMS || j.DeadlineMS != nil && tm == *j.DeadlineMS {
					states[i] = StatusAbandoned
				} else {
					sums[which].QueueAreaMS++
				}
			}
		}
		sums[which].ScheduledMS += int64(open)
		for k, i := range slots {
			if i >= 0 {
				sums[which].BusyMS++
				if k >= open {
					sums[which].DrainingMS++
				}
			}
		}
	}
	return sums, states, starts, assigned
}

func TestShiftAgainstMillisecondReference(t *testing.T) {
	rng := rand.New(rand.NewSource(5582))
	for trial := 0; trial < 150; trial++ {
		s := Scenario{HorizonMS: 24, Servers: 1 + rng.Intn(4), Policy: []string{PolicyFIFO, PolicySJF, PolicyPriority}[trial%3]}
		for i := 0; i < 18; i++ {
			j := Job{ID: string(rune('a' + i)), ArrivalMS: int64(rng.Intn(26)), ServiceMS: int64(rng.Intn(9)), Priority: rng.Intn(3)}
			p := int64(rng.Intn(8))
			if i%3 == 0 {
				j.PatienceMS = &p
			} else if i%3 == 1 {
				deadline := j.ArrivalMS + p
				j.DeadlineMS = &deadline
			}
			s.Jobs = append(s.Jobs, j)
		}
		var shifts []RosterChange
		for _, at := range []int64{0, 4, 9, 13, 18, 21} {
			shifts = append(shifts, RosterChange{at, rng.Intn(s.Servers + 1)})
		}
		out, err := SimulateShifts(context.Background(), ShiftScenario{s, shifts})
		if err != nil {
			t.Fatal(err)
		}
		sums, states, starts, servers := shiftReference(s, shifts)
		for i, p := range out.Periods {
			if p.DeskTime != sums[i] {
				t.Fatalf("trial %d period %d: %+v vs %+v", trial, i, p.DeskTime, sums[i])
			}
		}
		for i, j := range out.Result.Outcomes {
			if j.Status != states[i] || (j.StartMS != nil) != (starts[i] >= 0) || j.StartMS != nil && (*j.StartMS != starts[i] || *j.Server != servers[i]) {
				t.Fatalf("trial %d job %d: %+v / %s %d %d", trial, i, j, states[i], starts[i], servers[i])
			}
		}
		if out.Totals.BusyMS != out.Result.Summary.BusyAreaMS || out.Totals.QueueAreaMS != out.Result.Summary.QueueAreaMS {
			t.Fatal(trial, out.Totals)
		}
	}
}
