# Independent FIFO reference

QueueWeave and SimPy 4.1.2 receive identical finite customer lists. Each customer has an ID, integer arrival time and integer service requirement, both in milliseconds. The system starts empty, all servers are identical, customers have unlimited patience, and the clock stops immediately before events at the horizon. Every case is a terminating experiment; no warm-up period is removed.

## What runs independently

The reference uses one SimPy process per customer and a native FIFO `simpy.Resource`. At arrival the process requests a resource slot, records the actual grant time, yields a service timeout, then records completion and releases the slot. Processes are initialized in input order so arrivals tied in time retain that order. The Go executable receives the realized input as JSON through its public `simulate` subcommand.

The observer samples the resource before each event, accumulating elapsed milliseconds multiplied by the waiting count and by the occupied slot count. It closes the final interval at the horizon. As a second check, it sums individual waiting and service intervals clipped to the same horizon. An unfinished customer contributes elapsed time but has no fabricated service completion.

For every ID the checker compares the observed start, finish, status and elapsed wait. It also compares terminal counts, number started, queue area and busy area exactly. Mean queue length (queue area divided by horizon) and utilization (busy area divided by server count times horizon) use absolute and relative tolerances of `1e-12`. SimPy resource slots are anonymous; the numbered server assignment and within-timestamp log ordering are outside this comparison.

## A case that can be checked by hand

With one server, horizon 12, and FIFO service, the following times are in milliseconds.

| Customer | Arrival | Service required | Observed start | Observed finish | At the horizon |
| --- | ---: | ---: | ---: | ---: | --- |
| A | 0 | 4 | 0 | 4 | Served |
| B | 1 | 3 | 4 | 7 | Served |
| C | 2 | 5 | 7 | — | In service |
| D | 7 | 1 | — | — | Waiting |
| E | 12 | 1 | — | — | Not arrived |

C's scheduled completion and E's arrival both occur at 12. Neither is processed. Waiting contributes 3 ms for B, 5 ms for C, and 5 ms for D. The queue area is therefore 13 customer-ms, giving a mean queue length of 13/12. The server is continuously occupied for 12 ms, giving a utilization of 1.

The remaining fixed cases include simultaneous releases with two servers, zero-time services, idle intervals with unsorted inputs, and an empty workload. The generated cases use Python's local `random.Random` instances. For seed `i`, the arrival stream uses `2*i+1` and the service stream uses `2*i+2`. Seeds 0 through 47 exercise one to four servers, exact time ties, zero durations and arrivals beyond closing. They are implementation checks on synthetic inputs; they do not estimate the performance of a real queue or a steady-state M/M/1 system. Priority, shortest-job-first and abandonment require separate evidence.

The recorded run used Python 3.14.6 and SimPy 4.1.2. The compiled Go executable matched the independent resource model on all 53 cases (five fixed plus 48 seeded), covering 1,579 customer records. The six reference tests passed with the executable supplied, including the two manually calculated occupancy examples above and in the test suite.

## Reproduce

In a separate Python environment install `simpy==4.1.2`. Build the Go command from the repository root, then pass its executable path to the checker.

```sh
go build -o queueweave ./cmd/queueweave
python validation/simpy_reference.py --binary ./queueweave
python -m unittest discover -s validation -p test_reference.py -v
```

On Windows use `queueweave.exe` and `.\queueweave.exe`. Set `QUEUEWEAVE_BIN` when running the unittest suite to include the Go comparison. Without that variable, the hand-calculated and internal SimPy checks run and the integration test is reported as skipped. The checker exits on the first mismatch and identifies the scenario, customer or metric.

The independent resource and half-open stopping conventions follow the [SimPy resource reference](https://simpy.readthedocs.io/en/4.1.2/api_reference/simpy.resources.html) and [environment guide](https://simpy.readthedocs.io/en/4.1.2/topical_guides/environments.html). The finite-horizon verification design also drew on the SimPy simulation-methodology guidance in [Kassis et al., *Scientific Agent Skills* (2026)](https://doi.org/10.48550/arXiv.2609.00065).

## 浏览器可访问性

Chrome for Testing 158、axe-core 4.14.1 检查了默认排队页、配对及配置搜索结果、模型说明和排班页增班前后五个状态。调整颜色后，两张方案卡片的小字对比度为 5.26∶1 和 5.30∶1；排班说明和挑战说明分别为 5.38∶1 和 5.44∶1。可把 `AXE_CORE_PATH` 指向本机 `axe-core@4.14.1` 的 `axe.min.js`，重新运行 `node tools/browser-smoke.mjs`。

用真实浏览器 200% 页面缩放检查排班编辑，1258 CSS 像素的视口变为 629，页面宽度也是 629。键盘可调整回放时间；新增第 5 班后焦点进入它的开始时间框，删除该班后移至第 4 班的移除按钮。自动扫描覆盖 WCAG 2、2.1、2.2 的 A/AA 标签，部分时间轴图形仍需人工判断。
