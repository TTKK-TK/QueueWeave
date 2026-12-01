# 下载 QueueWeave 命令行版

下载与你的系统和处理器相符的 ZIP，将全部文件解压到同一个文件夹。程序可直接在终端运行，无需安装 Go。下表固定指向 v0.1.0，后续版本也会出现在[最新发布页](https://github.com/TTKK-TK/QueueWeave/releases/latest)。

| 系统 | Intel / AMD 64 位（x64） | ARM 64 位（arm64） |
| --- | --- | --- |
| Windows | [Windows x64](https://github.com/TTKK-TK/QueueWeave/releases/download/v0.1.0/queueweave_v0.1.0_windows_amd64.zip) | [Windows ARM64](https://github.com/TTKK-TK/QueueWeave/releases/download/v0.1.0/queueweave_v0.1.0_windows_arm64.zip) |
| macOS | [Intel Mac](https://github.com/TTKK-TK/QueueWeave/releases/download/v0.1.0/queueweave_v0.1.0_darwin_amd64.zip) | [Apple 芯片 Mac](https://github.com/TTKK-TK/QueueWeave/releases/download/v0.1.0/queueweave_v0.1.0_darwin_arm64.zip) |
| Linux | [Linux x86_64](https://github.com/TTKK-TK/QueueWeave/releases/download/v0.1.0/queueweave_v0.1.0_linux_amd64.zip) | [Linux aarch64](https://github.com/TTKK-TK/QueueWeave/releases/download/v0.1.0/queueweave_v0.1.0_linux_arm64.zip) |

Windows 的“设置 → 系统 → 系统信息”里可以查看系统类型。Mac 的“关于本机”会显示 Apple 芯片或 Intel 处理器。Linux 上运行 `uname -m` 可查看架构。

## 运行随包示例

在解压目录打开终端。Windows PowerShell 运行：

```powershell
.\queueweave.exe --version
.\queueweave.exe simulate --input sample.json
```

macOS 或 Linux 运行：

```sh
./queueweave --version
./queueweave simulate --input sample.json
```

第一条命令应输出 `queueweave v0.1.0`。第二条模拟两张同时到达的工单，结果里 `summary.served` 是 2，`summary.mean_wait_ms` 是 500。把 `sample.json` 中的 `servers` 从 1 改为 2，再运行一次，平均等待变为 0。

压缩包内还有 `two-tickets.csv`、命令示例 `USAGE.md` 和 Go 运行库的授权说明 `GO-LICENSE.txt`。每条命令读取本地文件，输出写到终端。macOS 或 Linux 解压后若提示缺少执行权限，可运行 `chmod +x ./queueweave`。

## 核对下载文件

下载同一版本的 [SHA256SUMS](https://github.com/TTKK-TK/QueueWeave/releases/download/v0.1.0/SHA256SUMS)。按下表算出 ZIP 的 SHA-256，与清单中同名文件的 64 位十六进制值对照，大小写均可。

| 系统 | 命令示例 |
| --- | --- |
| Windows PowerShell | `(Get-FileHash .\queueweave_v0.1.0_windows_amd64.zip -Algorithm SHA256).Hash` |
| macOS | `shasum -a 256 queueweave_v0.1.0_darwin_arm64.zip` |
| Linux | `sha256sum queueweave_v0.1.0_linux_amd64.zip` |

## 从源码复现发行包

从对应的 Git 标签检出源码，在仓库根目录使用 Go 1.27.4。输出目录必须是新目录，避免覆盖已经下载或生成的文件。

```sh
go run ./cmd/release -version v0.1.0 -out dist
go run ./cmd/release -version v0.1.0 -verify dist
```

第一条命令交叉编译六个程序，用固定的文件顺序、时间戳和权限生成 ZIP，再写入 SHA256SUMS。第二条校验六个 ZIP，在临时目录解压当前系统的程序，运行版本查询、JSON 示例和 CSV 导入后的模拟。

GitHub Actions 在 Windows、Linux 和 Intel Mac 的五种对应环境执行解压验证，通过后发布六个 ZIP 和校验清单。Apple 芯片 Mac 另有原生验证任务；若平台仍在排队，发布说明会标明该包已构建、尚待原生验证。原生运行后的结果会写回同一页。[发布记录](https://github.com/TTKK-TK/QueueWeave/releases/tag/v0.1.0) · [发布工作流](../.github/workflows/release.yml)

维护者可以在 `main` 手动运行工作流，或在 `.github/release-target.txt` 填入版本标签、标签对象 SHA 和被标记提交 SHA 后推送。工作流先验证三者吻合，再检出标签对应的提交构建。重试时，已公开文件必须与本次构建逐字节相同。
