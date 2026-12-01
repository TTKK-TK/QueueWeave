"""Independent finite-horizon FIFO verification with a real SimPy Resource."""

import argparse
from collections import Counter
import json
import math
import random
import subprocess

import simpy


def fifo_reference(scenario):
    """Return actual per-job outcomes and time integrals for the supported subset."""
    if scenario.get("policy") != "fifo":
        raise ValueError("The independent reference covers FIFO only.")
    horizon, capacity, jobs = scenario["horizon_ms"], scenario["servers"], scenario["jobs"]
    integer = lambda value: isinstance(value, int) and not isinstance(value, bool)
    if not integer(horizon) or not 0 < horizon <= 1_000_000 or not integer(capacity) or not 0 < capacity <= 16:
        raise ValueError("Invalid horizon or capacity for this bounded reference.")
    if len(jobs) > 5_000:
        raise ValueError("Reference cases are limited to 5,000 jobs.")
    env = simpy.Environment()
    resource = simpy.Resource(env, capacity=capacity)
    outcomes = {}

    def visit(job, record):
        yield env.timeout(job["arrival_ms"])
        record["status"] = "waiting"
        with resource.request() as ticket:
            yield ticket
            record["start_ms"] = env.now
            record["wait_ms"] = env.now - job["arrival_ms"]
            record["status"] = "in_service"
            yield env.timeout(job["service_ms"])
            record["end_ms"] = env.now
            record["status"] = "served"

    # Initializing all processes in input order gives equal arrival times the
    # input-order tiebreak. Resource itself owns the FIFO waiting discipline.
    for job in jobs:
        if job.get("deadline_ms") is not None or job.get("patience_ms") is not None:
            raise ValueError("Abandonment is outside the reference model.")
        if (not integer(job["arrival_ms"]) or job["arrival_ms"] < 0 or
                not integer(job["service_ms"]) or job["service_ms"] < 0 or job["id"] in outcomes):
            raise ValueError("Expected unique IDs and non-negative integer times.")
        record = {"status": "not_arrived", "start_ms": None, "end_ms": None, "wait_ms": None}
        outcomes[job["id"]] = record
        env.process(visit(job, record))

    queue_area = busy_area = last = steps = 0
    while env.peek() < horizon:
        next_time = env.peek()
        elapsed = next_time - last
        queue_area += elapsed * len(resource.queue)
        busy_area += elapsed * resource.count
        last = next_time
        env.step()
        steps += 1
        if steps > 12 * len(jobs) + 1:
            raise RuntimeError("Reference event bound exceeded.")
    queue_area += (horizon - last) * len(resource.queue)
    busy_area += (horizon - last) * resource.count

    customer_queue = customer_busy = 0
    for job in jobs:
        record = outcomes[job["id"]]
        if record["status"] == "waiting":
            record["wait_ms"] = horizon - job["arrival_ms"]
        customer_queue += record["wait_ms"] or 0
        if record["start_ms"] is not None:
            end = horizon if record["end_ms"] is None else record["end_ms"]
            customer_busy += end - record["start_ms"]
    if (queue_area, busy_area) != (customer_queue, customer_busy):
        raise AssertionError("Resource occupation and clipped individual intervals disagree.")
    counts = Counter(row["status"] for row in outcomes.values())
    summary = {key: counts[key] for key in ("served", "not_arrived", "waiting", "in_service", "abandoned")}
    summary.update(total=len(jobs), started=counts["served"] + counts["in_service"],
                   queue_area_ms=queue_area, busy_area_ms=busy_area, mean_queue=queue_area / horizon,
                   utilization=busy_area / (capacity * horizon))
    return {"outcomes": outcomes, "summary": summary}


def _case(horizon, servers, rows):
    return {"horizon_ms": horizon, "servers": servers, "policy": "fifo", "log_limit": 0,
            "jobs": [{"id": id_, "arrival_ms": arrival, "service_ms": service} for id_, arrival, service in rows]}


def fixed_cases():
    return {
        "boundary-backlog": _case(12, 1, [("A", 0, 4), ("B", 1, 3), ("C", 2, 5), ("D", 7, 1), ("E", 12, 1)]),
        "same-time-two-servers": _case(10, 2, [("A", 0, 3), ("B", 0, 3), ("C", 1, 6), ("D", 3, 2), ("E", 10, 1)]),
        "zero-service": _case(3, 1, [("first", 0, 0), ("second", 0, 0), ("long", 0, 3), ("last", 1, 0)]),
        "idle-intervals": _case(30, 2, [("later-listed-first", 20, 3), ("first-to-arrive", 5, 2)]),
        "empty": _case(10, 1, []),
    }


def seeded_case(seed):
    # Draw arrival and service times from distinct local PRNGs, then pass the
    # same realized table to both implementations. Arrival order stays unsorted.
    arrivals = random.Random(2 * seed + 1)
    services = random.Random(2 * seed + 2)
    horizon = 35 + (seed % 37)
    size = 12 + (7 * seed) % 49
    rows = [(f"J{i:03d}", arrivals.randrange(horizon + 9), services.randrange(16)) for i in range(size)]
    return _case(horizon, 1 + seed % 4, rows)


def go_result(binary, scenario):
    child = subprocess.run([binary, "simulate"], input=json.dumps(scenario), text=True, encoding="utf-8",
                           capture_output=True, timeout=15, check=False)
    if child.returncode != 0:
        raise RuntimeError("queueweave simulate failed: " + child.stderr.strip())
    return json.loads(child.stdout)


def compare_results(expected, actual):
    rows = actual["outcomes"]
    by_id = {row["id"]: row for row in rows}
    if len(by_id) != len(rows) or expected["outcomes"].keys() != by_id.keys():
        raise AssertionError("The engine and reference have different customer IDs.")
    for id_, target in expected["outcomes"].items():
        for key, want in target.items():
            got = by_id[id_][key]
            if got != want:
                raise AssertionError(f"Customer {id_}.{key}: SimPy={want!r}, Go={got!r}")
    for key, want in expected["summary"].items():
        got = actual["summary"][key]
        if key in {"mean_queue", "utilization"}:
            equal = math.isclose(got, want, rel_tol=1e-12, abs_tol=1e-12)
        else:
            equal = got == want
        if not equal:
            raise AssertionError(f"Summary {key}: SimPy={want!r}, Go={got!r}")


def validate(binary, seeds=48):
    if not 1 <= seeds <= 256:
        raise ValueError("Use 1 to 256 seeded cases.")
    if simpy.__version__ != "4.1.2":
        raise RuntimeError("Use the documented SimPy 4.1.2 reference version.")
    cases = fixed_cases()
    cases.update((f"seed-{i}", seeded_case(i)) for i in range(seeds))
    jobs = 0
    for label, scenario in cases.items():
        try:
            compare_results(fifo_reference(scenario), go_result(binary, scenario))
        except (AssertionError, KeyError, TypeError, ValueError, RuntimeError) as error:
            raise RuntimeError(f"Case {label}: {error}") from error
        jobs += len(scenario["jobs"])
    return {"simpy_version": simpy.__version__, "fixed_cases": len(fixed_cases()), "seeded_cases": seeds,
            "first_seed": 0, "last_seed": seeds - 1, "cases": len(cases), "customers": jobs, "mismatches": 0}


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--binary", required=True, help="QueueWeave executable to check")
    parser.add_argument("--seeds", type=int, default=48, help="Number of finite generated workloads (1–256)")
    args = parser.parse_args()
    print(json.dumps(validate(args.binary, args.seeds), indent=2))
