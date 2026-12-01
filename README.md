# QueueWeave · 排队实验室

在相同的到达、服务时间和耐心条件下，对照两种柜台配置或排队策略。Go 模型用于命令行，浏览器运行同一份源码编译的 WebAssembly。

**[打开排队实验室](https://ttkk-tk.github.io/QueueWeave/)**　·　[事件顺序与边界](docs/MODEL.md)　·　[独立 SimPy 核验](docs/VALIDATION.md)　·　[CSV 工单格式](docs/IMPORT.md)

![两种服务策略下的实际模拟曲线、柜台快照、等待时间和配对实验结果](docs/workbench.jpg)

## 一分钟试验

1. 默认 A、B 都有两个柜台，A 先到先服务，B 让服务时长较短的工单先开工。拖动时间滑块，两边显示同一时刻的真实队长和在办工单。
2. 点击 **运行配对实验**。默认设置的 30 轮合成客流中，B 相对 A 的已开工者平均等待变化是 **−23.97 秒**，95% 配对重抽样区间为 **−28.01 至 −20.15 秒**。这是该输入模型下的结果。
3. 点击 **搜索配置**，比较 1 至 6 台及三种顺序。也可用[两张工单的 CSV](examples/two-tickets.csv)手算：两人同时到达、各服务 1 秒，1 台时平均等 0.5 秒，2 台时均可立即开工。

## 从终端运行

Windows、macOS 和 Linux 都可直接使用便携版。解压后运行随包的 `sample.json`，两张工单共用一个柜台时，平均等待 500 毫秒。[下载与运行说明](docs/DOWNLOADS.md) · [GitHub Releases](https://github.com/TTKK-TK/QueueWeave/releases/latest)

使用源码运行：

```sh
go run ./cmd/queueweave defaults
go run ./cmd/queueweave import-csv --input examples/two-tickets.csv --horizon-ms 10000 > scenario.json
go run ./cmd/queueweave simulate --input scenario.json
go run ./cmd/serve -port 4176
```

打开 <http://127.0.0.1:4176>。仓库内已有浏览器模型；`go run ./cmd/buildweb` 用本机 Go 重新生成 WASM，并复制同版本的 Go 浏览器运行库。原生模型、命令行和容量搜索只用 Go 标准库。

## 柜台交班实验

打开[柜台交班实验](https://ttkk-tk.github.io/QueueWeave/shifts/)，把 13 张午间工单分别交给固定双台和可调整的排班表。示例第 10 分钟关闭 2 号台，它仍要用 8 分钟办完 A02。点时间轴查看柜台状态，再试试能否在 160 台·分内办完全部工单。[排班口径与手算对照](docs/SHIFTS.md)

```sh
go run ./cmd/queueweave shifts --input examples/shifts.json
```

## 验证范围

独立的 SimPy Resource 在 53 个无放弃的 FIFO 场景、1,579 名顾客上核对了有限时窗里的服务起止、期末状态、等待与时间积分。最短作业、优先级、同刻到期和零时长工单还用独立逐毫秒模型及边界测试核验。查看[配对实验方法](docs/EXPERIMENT.md)和[容量搜索口径](docs/CAPACITY.md)。

**English:** QueueWeave is a finite-horizon discrete-event queue laboratory. Replay identical demand under two staffing policies, run paired replications, and search an explicit staffing grid. The native CLI and browser share the Go implementation.
