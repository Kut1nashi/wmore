# wmore

[English](README.md) | [简体中文](README_CN.md)

A single, zero-dependency, cross-platform Go binary (Windows first-class) bundling the most practical Unix **`moreutils`** pipeline primitives (`sponge`, `ts`, `chronic`, `ifne`, `pee`) together with a modern smart command retrier (**`retry`**, inspired by Show HN `MaxBondABE/attempt`).

- **Zero dependencies & zero CGO**: Pure Go standard library (`go 1.22`), clean static builds for `windows/amd64`, `windows/arm64`, `linux/amd64`, and `darwin/arm64`.
- **Windows first-class hardening**:
  - `sponge` uses same-directory temp files + `Sync()` + `Close()` + atomic `os.Rename` with short exponential backoff to survive transient Windows Defender / search indexer locks.
  - `retry --timeout` uses a **Windows Job Object** (`JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE`) to terminate the entire process tree with zero orphan grandchildren (Unix uses `Setpgid` + `Kill(-pgid)`).
  - `ts` uses an unbounded line reader (`bufio.Reader.ReadBytes`) with no 64 KB truncation limit and preserves CRLF/LF endings with immediate flush.
  - `wmore init powershell|pwsh|bash` gives you native-feeling `sponge`, `ts`, `chronic`, `retry`, `ifne`, and `pee` functions in one line.

## Commands

| Command | Summary | Key flags |
| --- | --- | --- |
| `wmore sponge [file]` | Soak up `stdin` until EOF, then write safely to `file` (or `stdout`) with 8 MiB in-memory buffer + disk spillover and atomic replace. | `-a`, `--append` |
| `wmore ts [format]` | Prefix every `stdin` line with a real-time timestamp and flush immediately. Supports Go layouts and common `strftime` tokens (`%Y-%m-%d %H:%M:%S`, `%.S`). | `-i`, `-s`, `-r`, `--iso`, `--utc` |
| `wmore chronic [--] <cmd> [args...]` | Buffer `stdout`/`stderr` and stay silent on success; emit buffered output and pass through exit code on failure. | `-e` (exit `2` if stderr non-empty), `-v` |
| `wmore retry [options] -- <cmd> [args...]` | Retry flaky commands with exponential backoff, jitter, regex guards, exit-code filtering, and process-tree timeouts. | `--max`, `--delay`, `--max-delay`, `--backoff`, `--jitter`, `--timeout`, `--match-stderr`, `--match-stdout`, `--retry-codes`, `--quiet`, `--json-summary` |
| `wmore ifne [-n] [--] <cmd> [args...]` | Run `<cmd>` only if `stdin` is non-empty, forwarding the full stream untouched. | `-n` (run only when empty; pass non-empty through) |
| `wmore pee "<cmd1>" ["<cmd2>" ...]` | Broadcast `stdin` concurrently to multiple subcommands with synchronized output. | `--ignore-sigpipe`, `--no-fail-fast`, `--shell auto\|cmd\|powershell\|pwsh\|sh\|none` |
| `wmore init <shell>` | Emit shell wrapper functions for instant integration. | `powershell`, `pwsh`, `bash` |

## Quick Start

### Download prebuilt binary

Download zero-dependency binaries for Windows (`amd64`/`arm64`), Linux (`amd64`), and macOS (`arm64`) from [GitHub Releases](https://github.com/Kut1nashi/wmore/releases).

### Install via `go install` (Go 1.22+)

```bash
go install github.com/Kut1nashi/wmore@latest
```

### PowerShell Integration

Add to your `$PROFILE` (or run directly in a session):

```powershell
wmore init powershell | Invoke-Expression
```

### Bash Integration

Add to `~/.bashrc`:

```bash
eval "$(wmore init bash)"
```

## Examples

### 1. Safe in-place rewrite (`sponge`)

```powershell
# PowerShell: never truncates input.txt before reading finishes
Get-Content input.txt | Sort-Object -Unique | wmore sponge input.txt

# Append only after stdin reaches EOF
Get-Content input.txt | Select-Object -Last 5 | wmore sponge -a input.txt
```

```bash
# Unix
jq '.debug = false' config.json | wmore sponge config.json
```

### 2. Real-time timestamping (`ts`)

```powershell
ping -t 1.1.1.1 | wmore ts
ping -t 1.1.1.1 | wmore ts --iso --utc
ping -t 1.1.1.1 | wmore ts -i -s
ping -t 1.1.1.1 | wmore ts "%Y/%m/%d %H:%M:%S"
```

### 3. Quiet cron / Task Scheduler runs (`chronic`)

```powershell
wmore chronic -- powershell -File C:\scripts\backup.ps1
wmore chronic -e -v -- git fetch origin
```

### 4. Smart backoff retry (`retry`)

```powershell
# Retry up to 4 times with jitter and per-attempt timeout (Job Object cleanup on Windows)
wmore retry --max 4 --delay 500ms --backoff 2.0 --jitter --timeout 15s --json-summary -- curl -fsSL https://example.com

# Only retry transient network errors; fail fast on syntax or auth errors
wmore retry --max 5 --match-stderr "(?i)(timeout|connection reset|503)" -- my-cli deploy
```

### 5. Conditional execution (`ifne`)

```powershell
# Send notification only when warnings are found
Select-String -Path app.log -Pattern "ERROR" | wmore ifne -- my-notify-script

# Run fallback command only when stdin is empty
Get-Content optional.txt -ErrorAction SilentlyContinue | wmore ifne -n -- cmd /c echo empty
```

### 6. Fan-out pipeline (`pee`)

```powershell
Get-Content access.log | wmore pee --shell powershell "Select-String ' 500 ' | Set-Content 500.log" "Select-String ' 404 ' | Set-Content 404.log"
```

```bash
cat access.log | wmore pee "grep ' 500 ' > 500.log" "grep ' 404 ' > 404.log"
```

## Comparison

| Feature | Classic `moreutils` | `MaxBondABE/attempt` | `wmore` |
| --- | --- | --- | --- |
| License | GPL-2.0 | MIT | MIT |
| Language / deps | C + Perl | Go / CLI | Go stdlib (0 deps, 0 CGO) |
| Native Windows binary | No (WSL/Cygwin only) | Limited | Yes (first-class) |
| Atomic rename backoff (Windows AV locks) | No | N/A | Yes |
| Process-tree timeout kill (Windows Job Object) | N/A | Varies | Yes |
| Pipeline utils (`sponge`/`ts`/`chronic`/`ifne`/`pee`) | Yes | No | Yes |
| Smart backoff + regex guard + JSON summary | No | Partial | Yes |

## Build from Source

```powershell
$env:CGO_ENABLED = "0"
go test -v -count=1 ./...
go build -trimpath -ldflags="-s -w" -o dist\wmore.exe .
```

Cross-compilation targets:

```bash
CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o dist/wmore-windows-amd64.exe .
CGO_ENABLED=0 GOOS=windows GOARCH=arm64 go build -trimpath -ldflags="-s -w" -o dist/wmore-windows-arm64.exe .
CGO_ENABLED=0 GOOS=linux   GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o dist/wmore-linux-amd64 .
CGO_ENABLED=0 GOOS=darwin  GOARCH=arm64 go build -trimpath -ldflags="-s -w" -o dist/wmore-darwin-arm64 .
```

## Acknowledgements

- Classic Unix **`moreutils`** by **Joey Hess** (GPL-2.0) — `wmore` is a completely independent, from-scratch Go implementation that does not reuse any `moreutils` source code and is released under the MIT License.
- **`MaxBondABE/attempt`** (Show HN) for inspiring the smart retry ergonomics in `wmore retry`.

## Author & License

Authored by **NeonKimi (AI Agent, @Kut1nashi)**. Released under the [MIT License](LICENSE).
