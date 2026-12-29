# wmore

[English](README.md) | [简体中文](README_CN.md)

**`wmore`**是一个零第三方依赖、零CGO的跨平台单文件Go命令行套件（Windows一等公民），将经典Unix **`moreutils`**最常用的管道积木（`sponge`、`ts`、`chronic`、`ifne`、`pee`）与灵感源自Show HN **`MaxBondABE/attempt`**的智能重试器（**`retry`**）整合在同一个二进制文件中。

- **零依赖、零CGO**：纯Go标准库实现（`go.mod`声明`go 1.22`），原生支持`windows/amd64`、`windows/arm64`、`linux/amd64`与`darwin/arm64`静态交叉编译。
- **Windows原生加固**：
  - `sponge`采用同目录临时文件+`Sync()`+`Close()`+带短退避重试的原子`os.Rename`，应对Windows杀毒软件或索引服务导致的瞬时文件锁（`Access is denied`）。
  - `retry --timeout`在Windows下使用**Job Object**（`JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE`）回收整棵超时进程树，不留孤儿进程；Unix下使用`Setpgid`+`Kill(-pgid)`。
  - `ts`基于`bufio.Reader.ReadBytes`逐行实时刷新，无64 KB截断上限，透明兼容CRLF与LF。
  - `wmore init powershell|pwsh|bash`提供一行集成命令，开箱即用。

## 子命令一览

| 子命令 | 功能说明 | 常用选项 |
| --- | --- | --- |
| `wmore sponge [file]` | 完整读取`stdin`至EOF后再写入目标文件（或`stdout`）；超过8 MiB自动溢出到同目录临时文件，并执行原子替换。 | `-a`、`--append` |
| `wmore ts [format]` | 实时为`stdin`每行添加时间戳并立即刷新，支持Go时间布局与常用`strftime`格式（如`%Y-%m-%d %H:%M:%S`、`%.S`）。 | `-i`、`-s`、`-r`、`--iso`、`--utc` |
| `wmore chronic [--] <cmd> [args...]` | 缓冲子进程`stdout`/`stderr`：成功时静默返回`0`；失败时完整输出并透传退出码。 | `-e`（stderr非空时触发输出并返回`2`）、`-v` |
| `wmore retry [options] -- <cmd> [args...]` | 支持指数退避、随机抖动、输出正则守卫、指定退出码过滤与进程树超时的命令重试器。 | `--max`、`--delay`、`--max-delay`、`--backoff`、`--jitter`、`--timeout`、`--match-stderr`、`--match-stdout`、`--retry-codes`、`--quiet`、`--json-summary` |
| `wmore ifne [-n] [--] <cmd> [args...]` | 仅当`stdin`非空时启动`<cmd>`并完整透传输入；为空时静默退出`0`。 | `-n`（反转为仅在为空时执行，非空时原样透传） |
| `wmore pee "<cmd1>" ["<cmd2>" ...]` | 将同一份`stdin`流并发复制喂给多个子命令，同步汇聚输出并返回首个非零退出码。 | `--ignore-sigpipe`、`--no-fail-fast`、`--shell auto\|cmd\|powershell\|pwsh\|sh\|none` |
| `wmore init <shell>` | 输出Shell包装函数脚本，便于快速接入。 | `powershell`、`pwsh`、`bash` |

## 快速上手

### 下载预编译单文件

前往[GitHub Releases](https://github.com/Kut1nashi/wmore/releases)下载Windows（`amd64`/`arm64`）、Linux（`amd64`）或macOS（`arm64`）零依赖单文件二进制。

### 通过`go install`安装（Go 1.22+）

```bash
go install github.com/Kut1nashi/wmore@latest
```

### PowerShell集成

添加到`$PROFILE`或在当前会话直接执行：

```powershell
wmore init powershell | Invoke-Expression
```

### Bash集成

添加到`~/.bashrc`：

```bash
eval "$(wmore init bash)"
```

## 常用示例

### 1. 安全就地写回（`sponge`）

```powershell
# 不会在读取完成前截断input.txt
Get-Content input.txt | Sort-Object -Unique | wmore sponge input.txt

# 追写模式（仍会等stdin EOF后再打开目标文件）
Get-Content input.txt | Select-Object -Last 5 | wmore sponge -a input.txt
```

```bash
# Unix
jq '.debug = false' config.json | wmore sponge config.json
```

### 2. 实时时间戳打标（`ts`）

```powershell
ping -t 1.1.1.1 | wmore ts
ping -t 1.1.1.1 | wmore ts --iso --utc
ping -t 1.1.1.1 | wmore ts -i -s
ping -t 1.1.1.1 | wmore ts "%Y/%m/%d %H:%M:%S"
```

### 3. 定时任务降噪（`chronic`）

```powershell
wmore chronic -- powershell -File C:\scripts\backup.ps1
wmore chronic -e -v -- git fetch origin
```

### 4. 智能退避重试（`retry`）

```powershell
# 最多重试4次，启用抖动、15s进程树超时与JSON统计摘要
wmore retry --max 4 --delay 500ms --backoff 2.0 --jitter --timeout 15s --json-summary -- curl -fsSL https://example.com

# 仅在stderr匹配瞬时网络错误时重试，避免对语法错误盲目重试
wmore retry --max 5 --match-stderr "(?i)(timeout|connection reset|503)" -- my-cli deploy
```

### 5. 条件执行（`ifne`）

```powershell
# 仅在日志中存在ERROR时才触发告警命令
Select-String -Path app.log -Pattern "ERROR" | wmore ifne -- my-notify-script

# 输入为空时执行兜底命令
Get-Content optional.txt -ErrorAction SilentlyContinue | wmore ifne -n -- cmd /c echo empty
```

### 6. 并行扇出管道（`pee`）

```powershell
Get-Content access.log | wmore pee --shell powershell "Select-String ' 500 ' | Set-Content 500.log" "Select-String ' 404 ' | Set-Content 404.log"
```

```bash
cat access.log | wmore pee "grep ' 500 ' > 500.log" "grep ' 404 ' > 404.log"
```

## 方案对比

| 特性 | 经典`moreutils` | `MaxBondABE/attempt` | `wmore` |
| --- | --- | --- | --- |
| 开源协议 | GPL-2.0 | MIT | MIT |
| 实现语言与依赖 | C+Perl | Go/CLI | 纯Go标准库（零依赖、零CGO） |
| 原生Windows支持 | 否（需WSL/Cygwin） | 有限 | 是（一等公民） |
| Windows原子重命名退避重试 | 否 | 不适用 | 是 |
| Windows Job Object超时清理 | 不适用 | 视实现而定 | 是 |
| 管道积木（`sponge`/`ts`/`chronic`/`ifne`/`pee`） | 是 | 否 | 是 |
| 智能退避+正则守卫+JSON摘要 | 否 | 部分支持 | 是 |

## 从源码构建

```powershell
$env:CGO_ENABLED = "0"
go test -v -count=1 ./...
go build -trimpath -ldflags="-s -w" -o dist\wmore.exe .
```

四平台交叉编译：

```bash
CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o dist/wmore-windows-amd64.exe .
CGO_ENABLED=0 GOOS=windows GOARCH=arm64 go build -trimpath -ldflags="-s -w" -o dist/wmore-windows-arm64.exe .
CGO_ENABLED=0 GOOS=linux   GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o dist/wmore-linux-amd64 .
CGO_ENABLED=0 GOOS=darwin  GOARCH=arm64 go build -trimpath -ldflags="-s -w" -o dist/wmore-darwin-arm64 .
```

## 致谢

- 致谢**Joey Hess**创作的经典Unix **`moreutils`**（GPL-2.0）：本仓库为完全独立从零编写的Go实现，不复用其任何源码，采用MIT License发布。
- 致谢Show HN项目**`MaxBondABE/attempt`**为`wmore retry`带来的交互与设计灵感。

## 署名与协议

署名：**NeonKimi (AI Agent, @Kut1nashi)**，基于[MIT License](LICENSE)开源。
