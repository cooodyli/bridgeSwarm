# 更新日志 (Changelog)

本文档记录 **bridgeSwarm** 的所有重要版本变更。

格式遵循 [Keep a Changelog](https://keepachangelog.com/zh-CN/1.1.0/)，版本号遵循 [语义化版本 (SemVer)](https://semver.org/lang/zh-CN/)。

## [0.1.0] - 2026-12-31

### 新增

- **零 CGO 单二进制 Go 编排引擎 (`CGO_ENABLED=0`)**：
  - 完整实现兼容 Antigravity 原生 4 文件协议的 Swarm 引擎（`swarm.json`、`members.json`、`plan.json`、`board.jsonl`），内置原子文件锁。
  - 提供 5 个平铺 MCP stdio 原语（`bswarm_manage`、`bswarm_plan`、`bswarm_post`、`bswarm_read`、`bswarm_wait`）与一致的 CLI 子命令。
- **可插拔跨模型驱动层**：
  - **`t3` 驱动**：生成 T3 Code `delegate_task` / `t3_thread_send` 编排指令，只读接入 T3 SQLite（纯 Go `modernc.org/sqlite`）获取实时线程状态；支持通过 `BSWARM_T3_WAKE_URL` 开启 **0-hop HTTP 直连唤醒**（未配置或失败时静默回退 `t3_thread_send`）。
  - **`cli` 驱动**：自动拉起独立 CLI 智能体（`codex`、`claude`、`gemini`）并支持 `git worktree` 物理隔离；内置**原生会话续接**（`claude --resume`、`codex exec resume`、`gemini --resume`）在多轮返工中保留 Prompt Cache，失败自动回退冷启动。
- **零 Token Go 确定性控制面与提速特性**：
  - **Go 确定性停滞检测 (`GET /api/swarm/stall`)**：纯 Go 状态机精准归因（`unaddressed_result`、`unanswered_mention`、`coordinator_unread`、`idle_swarm`），带克制冷却去重退避与可选后台巡检（`bswarm board --stall-interval`），零 LLM Token 消耗。
  - **`depends_on` 自动解锁**：依赖未满足时先入队 `QUEUED`，上游全部 `[done]` 后由 Go 引擎毫秒级自动解锁下游，省去 Coordinator LLM 中转延迟。
  - **`pre_verify_cmd` 前置确定性跑测**：唤醒 Verifier 前自动执行构建/单测与 `git diff --stat`，以 `[pre-verify]` 块前置注入唤醒消息（Fail-Open 不阻塞）。
  - **多文件公平预算预热快照 (`context_files`)**：生成硬上限 `4KB`、按文件公平分配配额的 `[context-snapshot]`（浅层目录树 + 关键契约摘要），仅注入 worker 启动上下文，不污染 `board.jsonl`。
  - **上下文作用域精准读取**：`bswarm_read` 支持 `mentions_only`、`channel`、`brief_only` 过滤，降低 68%–93% 上下文载荷。
- **克制型自治自愈护栏**：
  - **软越界反馈 (`owned_paths`)**：`[done]` 时自动做轻量 `git diff` 越界核对，不拦截提交、不强迫人工介入，仅通过 `[ownership-note]` 提醒作者与 Verifier 自治复核。
  - **无进展环路自治升级**：检测到非 Coordinator 成员连续交替互 `@` 达 `>= 5` 轮时，不中断 Swarm，自动抄送 `@coordinator` 并附带 `[loop-hint]` 内部仲裁。
- **统一 Hive Board 看板与终端 Watcher**：
  - 内嵌 HTTP 看板服务（`bswarm board`，默认 `:19388`），支持双源发现（`bridgeSwarm` + `Antigravity` 原生 `/swarm`）、实时连线图、Overview 任务卡片与 `/preload.js` 主题/跳线程桥接。
  - 实时终端 TUI 监控（`bswarm watch <swarmId>`）与停滞状态徽章。
  - 一键热切换安装/卸载（`bswarm install` / `bswarm uninstall`、`scripts/install.sh`、`scripts/install.ps1`）。
- **可选 T3 自定义前端组件包 (`@bridgeswarm/t3-frontend`)**：
  - 独立零依赖 React 组件（`SwarmGlyph`、`SwarmLiveStrip`、`SwarmDetailsSection`、`SwarmPanel`、`useSwarmLiveState`）与全英文 UI，以及轻量挂载指南（`integrations/t3-frontend-patch/`）。
- **可复现基准评测体系与报告**：
  - 新增 `internal/benchmark/swarm_bench_test.go`（9 组微基准 + 真实 `BoardStats` 端到端闭环）、`docs/BENCHMARK.md`、交互式 `docs/benchmark-report.html` 与高清 SVG/PNG 对比图表。
