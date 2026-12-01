package queue

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
)

const MaxShifts = 256

// RosterChange opens the desks numbered 1 through Open starting at AtMS.
// A busy desk above this threshold finishes its ticket without taking another.
type RosterChange struct {
	AtMS int64 `json:"at_ms"`
	Open int   `json:"open"`
}

func (r *RosterChange) UnmarshalJSON(data []byte) error {
	var row struct {
		AtMS *int64 `json:"at_ms"`
		Open *int   `json:"open"`
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&row); err != nil {
		return err
	}
	if row.AtMS == nil || row.Open == nil {
		return fmt.Errorf("each shift requires integer at_ms and open fields")
	}
	r.AtMS, r.Open = *row.AtMS, *row.Open
	return nil
}

type ShiftScenario struct {
	Scenario Scenario       `json:"scenario"`
	Shifts   []RosterChange `json:"shifts"`
}

type DeskTime struct {
	ScheduledMS int64 `json:"scheduled_desk_ms"`
	DrainingMS  int64 `json:"draining_desk_ms"`
	BusyMS      int64 `json:"busy_desk_ms"`
	QueueAreaMS int64 `json:"queue_area_ms"`
}

type ShiftPeriod struct {
	StartMS int64 `json:"start_ms"`
	EndMS   int64 `json:"end_ms"`
	Open    int   `json:"open"`
	DeskTime
	Started   int `json:"started"`
	Completed int `json:"completed"`
	Abandoned int `json:"abandoned"`
}

type ShiftResult struct {
	Result  Result        `json:"result"`
	Periods []ShiftPeriod `json:"periods"`
	Totals  DeskTime      `json:"totals"`
	// Busy divided by scheduled-open desk time plus time spent completing
	// tickets after closing. No staffed desk time produces a null ratio.
	StaffedUtilization *float64 `json:"staffed_utilization"`
}

type shiftClock struct {
	periods []ShiftPeriod
	index   int
}

func (s *shiftClock) current() *ShiftPeriod { return &s.periods[s.index] }
func (s *shiftClock) integrate(dt int64, waiting, busy int, desks []slot) {
	row := s.current()
	row.ScheduledMS += dt * int64(row.Open)
	row.BusyMS += dt * int64(busy)
	row.QueueAreaMS += dt * int64(waiting)
	for _, desk := range desks[row.Open:] {
		if desk.job >= 0 {
			row.DrainingMS += dt
		}
	}
}
func (s *shiftClock) record(kind string) {
	row := s.current()
	switch kind {
	case "start":
		row.Started++
	case "complete":
		row.Completed++
	case "abandon":
		row.Abandoned++
	}
}

func SimulateShifts(ctx context.Context, input ShiftScenario) (ShiftResult, error) {
	if err := ctx.Err(); err != nil {
		return ShiftResult{}, err
	}
	s := input.Scenario
	if len(input.Shifts) < 1 || len(input.Shifts) > MaxShifts || input.Shifts[0].AtMS != 0 {
		return ShiftResult{}, fmt.Errorf("shifts must contain 1 to %d rows, beginning at 0 ms", MaxShifts)
	}
	rows := make([]ShiftPeriod, len(input.Shifts))
	for i, change := range input.Shifts {
		if change.AtMS < 0 || change.AtMS >= s.HorizonMS || i > 0 && change.AtMS <= input.Shifts[i-1].AtMS {
			return ShiftResult{}, fmt.Errorf("shifts[%d]: at_ms must increase strictly and precede horizon_ms", i)
		}
		if change.Open < 0 || change.Open > s.Servers {
			return ShiftResult{}, fmt.Errorf("shifts[%d]: open must lie between zero and the installed desk count", i)
		}
		rows[i] = ShiftPeriod{StartMS: change.AtMS, EndMS: s.HorizonMS, Open: change.Open}
		if i > 0 {
			rows[i-1].EndMS = change.AtMS
		}
	}
	result, err := simulate(ctx, s, &shiftClock{periods: rows})
	if err != nil {
		return ShiftResult{}, err
	}
	var totals DeskTime
	for _, p := range rows {
		totals.ScheduledMS += p.ScheduledMS
		totals.DrainingMS += p.DrainingMS
		totals.BusyMS += p.BusyMS
		totals.QueueAreaMS += p.QueueAreaMS
	}
	out := ShiftResult{Result: result, Periods: rows, Totals: totals}
	if available := totals.ScheduledMS + totals.DrainingMS; available > 0 {
		ratio := float64(totals.BusyMS) / float64(available)
		out.StaffedUtilization = &ratio
	}
	return out, nil
}
