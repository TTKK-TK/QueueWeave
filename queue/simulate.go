package queue

import (
	"container/heap"
	"context"
	"sort"
)

const (
	StatusNotArrived = "not_arrived"
	StatusWaiting    = "waiting"
	StatusInService  = "in_service"
	StatusServed     = "served"
	StatusAbandoned  = "abandoned"
)

type waitingQueue struct {
	indices []int
	jobs    []Job
	policy  string
}

func (q waitingQueue) Len() int        { return len(q.indices) }
func (q waitingQueue) Swap(i, j int)   { q.indices[i], q.indices[j] = q.indices[j], q.indices[i] }
func (q *waitingQueue) Push(value any) { q.indices = append(q.indices, value.(int)) }
func (q *waitingQueue) Pop() any {
	last := len(q.indices) - 1
	value := q.indices[last]
	q.indices = q.indices[:last]
	return value
}
func (q waitingQueue) Less(i, j int) bool {
	left, right := q.indices[i], q.indices[j]
	a, b := q.jobs[left], q.jobs[right]
	if q.policy == PolicySJF && a.ServiceMS != b.ServiceMS {
		return a.ServiceMS < b.ServiceMS
	}
	if q.policy == PolicyPriority && a.Priority != b.Priority {
		return a.Priority < b.Priority
	}
	if a.ArrivalMS != b.ArrivalMS {
		return a.ArrivalMS < b.ArrivalMS
	}
	return left < right
}

type slot struct {
	job    int
	finish int64
}

func timePtr(value int64) *int64 { return &value }
func serverPtr(value int) *int   { return &value }

func mean(total int64, n int) *float64 {
	if n == 0 {
		return nil
	}
	value := float64(total) / float64(n)
	return &value
}

// Simulate processes all events in [0, HorizonMS). A completion exactly at the
// horizon remains in service in this snapshot; its elapsed work still counts.
func Simulate(s Scenario) (Result, error) {
	return simulate(context.Background(), s, nil)
}

func simulate(ctx context.Context, s Scenario, roster *shiftClock) (Result, error) {
	if err := Validate(s); err != nil {
		return Result{}, err
	}
	if s.Policy == "" {
		s.Policy = PolicyFIFO
	}
	logCapacity := s.LogLimit
	if limit := len(s.Jobs) * 3; logCapacity > limit {
		logCapacity = limit
	}
	out := Result{Name: s.Name, HorizonMS: s.HorizonMS, Servers: s.Servers, Policy: s.Policy,
		Outcomes: make([]Outcome, len(s.Jobs)), Log: make([]Event, 0, logCapacity)}
	arrivals := make([]int, 0, len(s.Jobs))
	var deadlines []int
	for i, j := range s.Jobs {
		job := Outcome{ID: j.ID, ArrivalMS: j.ArrivalMS, ServiceMS: j.ServiceMS, Priority: j.Priority, Status: StatusNotArrived}
		switch {
		case j.PatienceMS != nil:
			job.DeadlineMS = timePtr(j.ArrivalMS + *j.PatienceMS)
		case j.DeadlineMS != nil:
			job.DeadlineMS = timePtr(*j.DeadlineMS)
		}
		out.Outcomes[i] = job
		if j.ArrivalMS < s.HorizonMS {
			arrivals = append(arrivals, i)
			if job.DeadlineMS != nil && *job.DeadlineMS < s.HorizonMS {
				deadlines = append(deadlines, i)
			}
		}
	}
	sort.Slice(arrivals, func(i, j int) bool {
		a, b := arrivals[i], arrivals[j]
		if s.Jobs[a].ArrivalMS == s.Jobs[b].ArrivalMS {
			return a < b
		}
		return s.Jobs[a].ArrivalMS < s.Jobs[b].ArrivalMS
	})
	sort.Slice(deadlines, func(i, j int) bool {
		a, b := deadlines[i], deadlines[j]
		left, right := *out.Outcomes[a].DeadlineMS, *out.Outcomes[b].DeadlineMS
		if left == right {
			return a < b
		}
		return left < right
	})

	queue := waitingQueue{jobs: s.Jobs, policy: s.Policy}
	servers := make([]slot, s.Servers)
	for i := range servers {
		servers[i].job = -1
	}
	nextArrival, nextDeadline := 0, 0
	waiting, busy := 0, 0
	var now int64
	record := func(kind string, index, server int) {
		if roster != nil {
			roster.record(kind)
		}
		out.EventCount++
		if len(out.Log) < s.LogLimit {
			out.Log = append(out.Log, Event{TimeMS: now, Kind: kind, JobID: s.Jobs[index].ID,
				Server: server, QueueLength: waiting, BusyServers: busy})
		}
	}
	complete := func(server int) {
		index := servers[server].job
		job := &out.Outcomes[index]
		job.EndMS, job.Status = timePtr(now), StatusServed
		servers[server].job = -1
		busy--
		record("complete", index, server+1)
	}
	for now < s.HorizonMS {
		if err := ctx.Err(); err != nil {
			return Result{}, err
		}
		at := s.HorizonMS
		if nextArrival < len(arrivals) {
			at = s.Jobs[arrivals[nextArrival]].ArrivalMS
		}
		if nextDeadline < len(deadlines) {
			if deadline := *out.Outcomes[deadlines[nextDeadline]].DeadlineMS; deadline < at {
				at = deadline
			}
		}
		for _, server := range servers {
			if server.job >= 0 && server.finish < at {
				at = server.finish
			}
		}
		if roster != nil && roster.current().EndMS < at {
			at = roster.current().EndMS
		}
		delta := at - now
		if roster != nil {
			roster.integrate(delta, waiting, busy, servers)
		}
		out.Summary.QueueAreaMS += int64(waiting) * delta
		out.Summary.BusyAreaMS += int64(busy) * delta
		now = at
		if now == s.HorizonMS {
			break
		}
		open := len(servers)
		if roster != nil {
			if now == roster.current().EndMS {
				roster.index++
			}
			open = roster.current().Open
		}

		for i := range servers {
			if servers[i].job >= 0 && servers[i].finish == now {
				complete(i)
			}
		}
		for nextArrival < len(arrivals) && s.Jobs[arrivals[nextArrival]].ArrivalMS == now {
			i := arrivals[nextArrival]
			nextArrival++
			out.Outcomes[i].Status = StatusWaiting
			heap.Push(&queue, i)
			waiting++
			record("arrival", i, 0)
		}
		for server := range servers[:open] {
			for servers[server].job < 0 && waiting > 0 {
				i := heap.Pop(&queue).(int)
				job := &out.Outcomes[i]
				// A deadline removes a job from the live count immediately. Its old
				// heap entry can be discarded cheaply when it reaches the front.
				if job.Status != StatusWaiting {
					continue
				}
				waiting--
				busy++
				job.Status = StatusInService
				job.StartMS, job.WaitMS, job.Server = timePtr(now), timePtr(now-job.ArrivalMS), serverPtr(server+1)
				servers[server] = slot{job: i, finish: now + job.ServiceMS}
				record("start", i, server+1)
				if job.ServiceMS == 0 {
					complete(server)
				}
			}
		}
		for nextDeadline < len(deadlines) && *out.Outcomes[deadlines[nextDeadline]].DeadlineMS == now {
			i := deadlines[nextDeadline]
			nextDeadline++
			job := &out.Outcomes[i]
			if job.Status == StatusWaiting {
				waiting--
				job.Status, job.EndMS, job.WaitMS = StatusAbandoned, timePtr(now), timePtr(now-job.ArrivalMS)
				record("abandon", i, 0)
			}
		}
	}

	summary := &out.Summary
	summary.Total = len(s.Jobs)
	var startedSum, servedSum, abandonedSum int64
	var waits []int64
	for i := range out.Outcomes {
		job := &out.Outcomes[i]
		switch job.Status {
		case StatusServed:
			summary.Served++
			servedSum += *job.WaitMS
		case StatusAbandoned:
			summary.Abandoned++
			abandonedSum += *job.WaitMS
		case StatusWaiting:
			summary.Waiting++
			job.WaitMS = timePtr(s.HorizonMS - job.ArrivalMS)
		case StatusInService:
			summary.InService++
		case StatusNotArrived:
			summary.NotArrived++
		}
		if job.StartMS != nil {
			startedSum += *job.WaitMS
			waits = append(waits, *job.WaitMS)
		}
	}
	summary.Started = len(waits)
	summary.MeanWaitMS = mean(startedSum, len(waits))
	summary.MeanServedWaitMS = mean(servedSum, summary.Served)
	summary.MeanAbandonWaitMS = mean(abandonedSum, summary.Abandoned)
	if len(waits) > 0 {
		sort.Slice(waits, func(i, j int) bool { return waits[i] < waits[j] })
		summary.P95WaitMS = timePtr(waits[(95*len(waits)+99)/100-1])
	}
	summary.MeanQueue = float64(summary.QueueAreaMS) / float64(s.HorizonMS)
	summary.Utilization = float64(summary.BusyAreaMS) / float64(s.HorizonMS*int64(s.Servers))
	out.LogTruncated = s.LogLimit > 0 && out.EventCount > len(out.Log)
	return out, nil
}
