# Queue model and measurement contract

The simulator consumes a finite list of tickets and a fixed pool of identical servers. All input and event times are integer **milliseconds**. Services are nonpreemptive: a job that has started keeps its server until completion or the end of observation. Random workload generation, where used, happens before this deterministic kernel.

## A scenario

```json
{
  "name": "Deadline at server release",
  "horizon_ms": 10,
  "servers": 1,
  "policy": "fifo",
  "jobs": [
    {"id":"running","arrival_ms":0,"service_ms":5},
    {"id":"older","arrival_ms":1,"service_ms":7,"patience_ms":4},
    {"id":"impatient","arrival_ms":2,"service_ms":1,"deadline_ms":5},
    {"id":"new","arrival_ms":5,"service_ms":1,"deadline_ms":10},
    {"id":"outside","arrival_ms":10,"service_ms":1}
  ],
  "log_limit": 50
}
```

Patience counts from arrival. An absolute deadline uses the same origin as `arrival_ms`. A ticket may specify either field, or omit both to wait indefinitely. A server may start a job at exactly its deadline. After service starts the deadline has no effect.

## Same-time ordering

1. Finish currently running jobs that end now, releasing servers in ascending server-number order.
2. Register every arrival at this time in input order. All become candidates for the same dispatch.
3. Fill free servers in ascending server-number order. For FIFO choose earliest arrival. For SJF choose shortest declared service. For priority choose the lowest numeric priority (default 0). Break any remaining tie by earliest arrival, then original input position. Zero-service jobs finish immediately during this step, freeing the same server before the next assignment.
4. Abandon jobs still waiting whose deadline is now, in input order. Before advancing time, the queues and servers are in their settled state.

For the example above, the 5 ms events are: finish `running`, register `new`, start `older`, abandon `impatient`. The new arrival cannot overtake the older FIFO candidate. SJF uses the supplied job length; an operational policy would need that value or an estimate before dispatch.

## Half-open observation

Only events with time in **[0, horizon_ms)** are processed. A ticket arriving exactly at the horizon is `not_arrived`. A job scheduled to complete exactly there is `in_service` at the end of observation, with its work counted through the horizon. A waiting ticket with a deadline equal to the horizon remains `waiting`. No artificial departure is added when observation stops.

The `outcomes` list follows the original input order. Server numbers start at 1. Missing timestamps and assignments serialize as JSON null.

| Status | start_ms | end_ms | wait_ms |
| --- | --- | --- | --- |
| `served` | Actual start | Actual completion | Start minus arrival |
| `in_service` | Actual start | null | Start minus arrival |
| `abandoned` | null | Actual abandonment | Deadline minus arrival |
| `waiting` | null | null | Wait observed so far, horizon minus arrival |
| `not_arrived` | null | null | null |

## Summary statistics

- `started` includes both `served` and `in_service`. `mean_wait_ms` and nearest-rank `p95_wait_ms` use these started jobs. Sort the waits and choose rank `ceil(0.95 × started)` (one-based) for p95.
- `mean_served_wait_ms` uses only completed jobs. `mean_abandon_wait_ms` uses only abandoned jobs. A metric with an empty denominator is null.
- `queue_area_ms` integrates the number waiting over time. It equals the sum of observed waits across all arrived jobs, including the censored waits still accumulating at the horizon. `mean_queue` divides this area by the horizon.
- `busy_area_ms` integrates the number of busy servers. Each started job contributes service time clipped at the horizon. `utilization` divides the area by `servers × horizon_ms`; the result is a fraction from zero to one.
- `total = served + in_service + abandoned + waiting + not_arrived`. Distributions conditional on starting or completing service can change when a policy drops or delays different jobs; interpret them alongside these outcome counts.

In the worked example, one job finishes, one is in service, one abandons, one is waiting and one has not arrived. The two started waits are 0 and 4 ms (mean 2, p95 4). The three nonzero observed waits are 4, 3 and 5 ms, giving queue area 12 ticket-ms and mean queue 1.2. Busy area is 10 server-ms, so utilization is 1.

## Replay and limits

`log` records the requested prefix of transitions with `time_ms`, `kind`, `job_id`, optional one-based `server`, `queue_length` and `busy_servers`. The two counts describe the state **after** that transition. For a step chart use the last transition at each timestamp and extend it to the next timestamp. A truncated prefix cannot reconstruct the complete chart. With `log_limit: 0`, replay is disabled, the log is empty and `log_truncated` is false. `event_count` always describes the full observed run.

The kernel accepts at most 100,000 jobs, 16 servers and 300,000 log entries. The horizon is 1 to 31,536,000,000 ms (365 days). Input time fields range from 0 to 31,536,000,000 ms; absolute deadlines must also be at or after arrival. An arrival plus relative patience can be later than the horizon. Priorities range from −1,000,000,000 to 1,000,000,000. IDs are unique nonblank strings of up to 256 bytes.

Arrivals and deadlines are sorted once. Waiting jobs occupy a priority heap. Abandonments update the live count immediately; a stale heap entry is discarded once when encountered. Finding completions scans at most 16 server slots per event timestamp. With `N` jobs and `S` servers the work is O(N log N + NS), including p95, with O(N + log_limit) storage. The configured bounds keep integer time integrals below 2⁵³ for exact representation in JSON/JavaScript.

The Go tests include all three policies, deadline ties, zero service, censoring, mean denominators, an independent millisecond-by-millisecond reference on 480 seeded scenarios, and a 100,000-ticket case.
