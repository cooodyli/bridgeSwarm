# bridgeSwarm Benchmark 评测报告

对比 **bridgeSwarm**、**Antigravity Native `/swarm`** 与 **OpenSwarm（CLI 轮询基线）** 在真实多模块研发场景与核心控制面微基准下的速度、交付质量与 Token 成本表现。

- **测试环境**：Apple M1 Pro (`darwin/arm64`) · Go `1.27.3` (`CGO_ENABLED=0`)
- **实机模型**：`gpt-6.2-sol` (Codex) + `gemini-4-neon (Medium)` (Antigravity)
- **交互式 HTML 报告**：[benchmark-report.html](./benchmark-report.html)
- **可复现基准源码**：[`internal/benchmark/swarm_bench_test.go`](../internal/benchmark/swarm_bench_test.go)

---

## 一、调度架构对比

```mermaid
flowchart LR
    subgraph BS["bridgeSwarm（极简 5 原语 + Go 确定性控制面）"]
        direction TB
        BS_A["Authors (Cross-Model)<br/>4KB Fair-Share Snapshot + --resume"]
        BS_GO["Go Engine (0 Token)<br/>depends_on Auto-Unlock · pre_verify_cmd<br/>owned_paths Soft Guard · Go Stall Monitor"]
        BS_V["Verifier<br/>Direct Wake (66.4 µs 0-Hop)<br/>Receives [pre-verify] + [ownership-note]"]
        BS_A -->|"[done]"| BS_GO
        BS_GO -->|"1s Auto-Unlock + Pre-Verify"| BS_V
    end

    subgraph AG["Antigravity Native /swarm（宿主进程内 + LLM 调度）"]
        direction TB
        AG_A["Authors (Same Model)<br/>In-Process KV Cache"]
        AG_C["Coordinator LLM<br/>Read Board + Think + Relay (10-25s)"]
        AG_M["swarm_monitor LLM<br/>3m Cron Poll (~2k tok/check)"]
        AG_V["Verifier LLM<br/>Runs go test -race Manually"]
        AG_A -->|"@coordinator [done]"| AG_C
        AG_C -->|"@verifier"| AG_V
        AG_M -.->|"3m tick"| AG_C
    end

    subgraph OS["OpenSwarm（独立 CLI 轮询基线）"]
        direction TB
        OS_A["CLI Workers<br/>Cold Start · No Snapshot · No Guard"]
        OS_P["External Polling / Script<br/>5-30s Interval · Cold Respawn"]
        OS_V["Verifier CLI<br/>Cold Start + Runs Tests Manually"]
        OS_A -->|"Exit"| OS_P
        OS_P -->|"Respawn (Cache Lost)"| OS_V
    end
```

| 架构层次 | bridgeSwarm | Antigravity Native `/swarm` | OpenSwarm |
| :--- | :--- | :--- | :--- |
| **控制面执行者** | 常驻 Go 二进制（0 Token，微秒/毫秒级） | Coordinator LLM + Monitor LLM | 外部轮询脚本 / 人工 |
| **模型生态** | 跨厂商异构混编（Codex / Claude / Antigravity / CLI） | 单厂商同构继承 | 跨 CLI 独立进程 |
| **多轮缓存复用** | T3 线程原生复用 + CLI `--resume` | 宿主内存原生 KV Cache | 每轮退出冷重启，Cache 归零 |
| **防越界与死循环** | 软越界提示 + 环路自动升级 `@coordinator`（不阻断） | 纯 Prompt 软约束 | 无 |

---

## 二、真实场景实机基准对比（`BoardStats` 多模块任务）

同一仓库克隆（3 份隔离目录）、同一 `T0` 并行起跑，并发实现：
1. `stats-core`：`internal/swarm/stats.go` (`ComputeBoardStats`) + 单测；
2. `stats-api`：`internal/board/server.go` (`GET /api/swarm/stats`) + HTTP 单测；
3. `verifier`：独立只读审查 diff + `go test -race ./internal/swarm/... ./internal/board/...`。

![3-Track Live Machine Benchmark](./assets/bench-tracks.png)

> 矢量原图：[bench-tracks.svg](./assets/bench-tracks.svg)

| 指标 | bridgeSwarm | Antigravity Native `/swarm` | OpenSwarm |
| :--- | ---: | ---: | ---: |
| **Author 1 (`stats-core`)** | **47 s** | 73 s | 52 s |
| **Author 2 (`stats-api`)** | 83 s | 102 s | 60 s \* |
| **阶段交接 & 前置跑测** | **1 s (0-Hop)** / 26 s (中转) | 23 s | 人工 / 脚本 |
| **Verifier 终审** | **24 s** | 26 s | 29 s |
| **端到端总耗时** | **133 s / ~108 s (0-Hop)** | 151 s | 89 s \* |
| **黑盒交付质量** | **Grade A** | **Grade A** | **Grade B-** \* |
| **越界自动审计** | **命中 (0 人工介入)** | 无 | 无 (漏检) |
| **跨厂商模型混编** | **支持** | 单厂商 | 支持 |

> \* **黑盒质量审计注**：`OpenSwarm` 赛道未修复 `internal/board/stall.go` 中快照丢失 `Mentions`/`All` 的隐蔽缺陷，导致真实 HTTP `/api/swarm/stats` 返回的 `mention_count` 恒为 `0` 且 Verifier 漏检。`bridgeSwarm` 与 `Antigravity Native /swarm` 均完整修复；同时 `bridgeSwarm` 的 `owned_paths` 软护栏在不阻断发帖的前提下自动捕获 `stall.go` 越界改动并交由 Verifier 复核定性为“合理且必要改动”。

---

## 三、控制面微基准 & 长程端到端对比

![bridgeSwarm Go Control Plane Benchmarks](./assets/bench-speed.png)

> 矢量原图：[bench-speed.svg](./assets/bench-speed.svg)

| 指标 | bridgeSwarm | Antigravity Native `/swarm` | OpenSwarm |
| :--- | ---: | ---: | ---: |
| **板原子写 / 读 100 条** | `10.5 ms` / `139.7 µs` | 宿主内 4-file | 无统一板 |
| **阶段自动解锁 (`depends_on`)** | **`23.2 ms` · 0 跳** | `10–20 s` · 1 LLM 跳 | `5–30 s` 轮询 |
| **跨线程唤醒 (`T3 0-Hop`)** | **`66.4 µs`**（回退 `280 ns`） | 进程内直连 | `5–30 s` + 冷启 |
| **Verifier 前置跑测框架** | **`22.3 ms`**（自动注入） | `20–40 s+`（LLM 往返） | `20–40 s+`（冷启） |
| **4KB 多文件预热快照** | **`187.9 µs` · `4,096 B`** | 同构 `fork` | 无（`+30–60 s`） |
| **会话续接 & Cache** | **`18.9 µs`**（`--resume`） | 原生 KV Cache | 冷重启归零 |
| **作用域读取载荷（200 条）** | **`-80.5%`**（`6.6 KB`） | `0%`（`34.2 KB`） | 全量重读 |
| **停滞巡检耗时 / Token** | **`56.3 µs` / `0 tok`** | `3 min` / `~2k tok` | 人工轮询 |
| **全链路引擎闭环（复测）** | **`145.0 ms`** | 多轮 LLM | 无引擎闭环 |
| **长程多阶段端到端耗时** | **`~506 s` (-17.9%)** | `616 s`（实测基线） | `~796 s` (+29.2%) |

---

## 四、本地复现

```bash
# 1. 全量竞态测试（9/9 包）
go test -race -count=1 ./...

# 2. 运行完整 Go 引擎微基准与对比报告（含 BoardStats 实测闭环）
go test -v -bench=. -benchmem ./internal/benchmark/...

# 3. 静态构建单二进制（CGO_ENABLED=0）
make build
```
