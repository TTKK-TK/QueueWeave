# Capacity search with paired demand

Use one demand model to compare an explicit grid of server counts and nonpreemptive policies. For each replication QueueWeave generates **one** list of arrivals, service requirements, priorities and deadlines. Every grid cell receives that exact immutable list. The next replication uses its own seed from the same deterministic mapping as `RunExperiment`.

```go
cfg := queue.DefaultPlan()
cfg.Servers = []int{1, 2, 4}
cfg.Policies = []string{queue.PolicyFIFO, queue.PolicySJF}
cfg.Replications = 30
cfg.Workers = 4
cfg.WaitThresholdMS = 30_000
cfg.MinOnTimeFraction = 0.80
cfg.MaxAbandonmentFraction = 0.10
report, err := queue.PlanCapacity(ctx, cfg)
```

The JSON fields on `PlanConfig` are `workload`, `seed`, `replications`, `servers`, `policies`, `workers`, `wait_threshold_ms`, `min_on_time_fraction` and `max_abandonment_fraction`. The workload fields and finite observation horizon follow [the experiment model](EXPERIMENT.md). A wait threshold of zero counts immediate service starts.

## Reading a row

Each `rows` entry describes one pair of `servers` and `policy`. The row pools customer counts across all replications. A replication with many arrivals therefore weighs more than a quiet one. This estimand describes the fraction of **arriving customers**, while the separate paired-experiment tool estimates the mean replication-level difference.

| Field | Calculation |
| --- | --- |
| `replications` | All completed replications, including those without arrivals. |
| `valid_replications` / `valid_wait_replications` | Replications with at least one arrival / at least one observed start. |
| `mean_wait_ms` | Sum of waits at service start divided by the number who started. It includes jobs still in service at the horizon. |
| `abandonment_fraction` | Observed abandonments divided by all arrivals before the horizon. |
| `on_time_fraction` | Starts with wait **≤ wait_threshold_ms**, divided by **all arrivals**. Jobs that abandoned or are still waiting have not met this start target at the horizon, even if their observed wait is currently short. |
| `meets_targets` | Both empirical fraction requirements are defined and satisfied, including equality at the boundary. |

The raw counts `arrivals`, `started`, `served`, `abandoned`, `waiting`, `in_service` and `on_time` accompany every row. Check `arrivals = served + in_service + abandoned + waiting`. A fraction with zero arrivals and a mean wait with zero starts are JSON null.

For example, suppose 100 tickets arrive, 72 start within the threshold, another 13 start late, 10 abandon and 5 are still waiting. The on-time fraction is 72/100, the observed abandonment fraction is 10/100, and the mean wait uses the 85 started tickets. A target of 75% on time is missed.

## The minimum-staff result

`min_servers` is the smallest **tested** staffing level with any qualifying row. `frontier` lists every qualifying policy tied at that level. If no defined row meets the targets, `min_servers` is null and `frontier` is empty. The tool exhaustively evaluates the given grid, including nonconsecutive staffing levels; it does not assume that all policy outcomes change monotonically with staffing.

This is a suggestion from the supplied synthetic workloads and observation horizon. It gives neither a service-level guarantee for real arrivals nor an optimum over untested policies or staffing levels. For a staffing decision, compare uncertainty across fresh replications and validate the demand model against the intended setting.

## Reproducibility and cost

Rows sort by ascending server count, then FIFO, SJF and priority. Integer counts and wait sums are accumulated before division. A different worker count or a different order of the requested grid produces byte-identical JSON. The output includes the base seed as a decimal string, workload/threshold settings and the number of simulations; worker count is an execution setting.

Choose 1–8 native workers (zero defaults to one). WebAssembly runs one worker. A bounded task queue shares each demand list between its policy runs. Completed job-level outcomes are reduced to counters and released. Cancellation returns an error with no partial report and waits for in-flight workers to exit; one ongoing simulation may finish first.

The grid allows 1–16 distinct server counts, a subset of the three policies, and 1–500 replications. The combined cap is 10,000 simulations and 2,000,000 job evaluations. Expected demand is checked before starting; realized ticket count times grid size is checked as each replication is generated.

The native benchmark uses 12 replications, 1–4 servers, all three policies, and an ordinary arrival rate of 600/hour. Reproduce it with:

```sh
go test ./queue -run '^$' -bench BenchmarkPlanWorkers -benchtime=3x -count=3
```

On one Windows amd64 machine (Core i5-10310U, Go 1.27.4), the three single-worker measurements were 57.69, 57.00 and 57.06 ms per search. Four workers took 22.71, 21.89 and 24.18 ms. The ratio of the medians was 2.51× for this workload; short searches and other hardware may behave differently.
