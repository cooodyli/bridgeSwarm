<p align="center">
  <img src="docs/assets/banner.svg" alt="bridgeSwarm — 零 Token Go 引擎驱动的跨模型多 Agent 编排平台" width="100%" />
</p>

<p align="center">
  <strong>零 Token Go 控制面驱动的跨模型多 Agent 编排引擎。</strong><br/>
  单二进制零 CGO &nbsp;|&nbsp; 兼容 4 文件协议 &nbsp;|&nbsp; 0-Hop 直连唤醒 &nbsp;|&nbsp; 依赖自动解锁 &nbsp;|&nbsp; 克制型自愈护栏
</p>

<p align="center">
  <a href="README.md">English</a> ·
  <a href="README.zh.md"><strong>中文文档</strong></a> ·
  <a href="CHANGELOG.zh.md">更新日志</a> ·
  <a href="docs/BENCHMARK.md">基准评测</a> ·
  <a href="integrations/t3-frontend-patch/README.md">T3 集成指南</a>
</p>

<p align="center">
  <a href="https://pypi.org/project/bridgeswarm/"><img src="https://img.shields.io/pypi/v/bridgeswarm?style=flat-square&color=3B82F6" alt="PyPI" /></a>
  <img src="https://img.shields.io/badge/go-1.26%2B-00ADD8?style=flat-square" alt="Go 1.26+" />
  <img src="https://img.shields.io/badge/CGO__ENABLED-0-0EA5E9?style=flat-square" alt="CGO_ENABLED=0" />
  <img src="https://img.shields.io/badge/license-MIT-10B981?style=flat-square" alt="MIT License" />
</p>

---

## 什么是 bridgeSwarm？

**bridgeSwarm (`bswarm`)** 是一个单二进制、零 CGO 的 Go 多 Agent 协同编排引擎、MCP stdio 服务端、CLI 工具与统一 **Hive Board** 可视化看板。它完整兼容 Antigravity 原生 4 文件 Swarm 协议，让 **Codex、Claude、Antigravity（Gemini）及独立 CLI 智能体** 能在同一张共享消息板上并行协作，并在同一个 Hive Board 中与 Antigravity 原生 `/swarm` 并排监控。

与把依赖流转、停滞轮询、构建验收全甩给昂贵 LLM 轮次的方案不同，`bridgeSwarm` 坚持 **“对外 5 个极简原语，内部 Go 控制面做厚”**：
- **更快的端到端交付**：真实多模块实机测试中，同等 Grade A 交付质量下比 Antigravity 原生 `/swarm` 快 **12%–28%**；长程多阶段流水线提速 **17.9%**（较 OpenSwarm 风格轮询快 **36.4%**）。
- **零 Token 确定性控制面**：Go `depends_on` 自动解锁（`23.2 ms`）、T3 0-Hop HTTP 直连唤醒（`66.4 µs`）、Go 确定性停滞检测（`56.3 µs` / `0` Token）、4KB 多文件公平预热快照（`187.9 µs`）、以及作用域精准读取（上下文载荷降 **68%–93%**）。
- **克制型自治自愈护栏**：不设动辄卡死等人工审批的硬熔断——`owned_paths` 软越界反馈与病态互 `@` 环路自动升级 `@coordinator`，让 Swarm 在机器内部自纠自愈。

---

## 界面预览（Hive Board）

**Overview — 跨模型实时拓扑（自动缩放聚焦）**

<p align="center">
  <img src="docs/assets/demo-topology.gif" alt="bridgeSwarm Hive Board 跨模型实时拓扑自动聚焦动图" width="100%" />
</p>

**Tasks · Board · Members**

| Tasks 任务看板 | Board 协同消息流 | Members 成员花名册 |
| :---: | :---: | :---: |
| <img src="docs/assets/preview-tasks.png" alt="Tasks 任务视图" width="100%" /> | <img src="docs/assets/preview-board.png" alt="Board 协同群聊视图" width="100%" /> | <img src="docs/assets/preview-members.png" alt="Members 成员视图" width="100%" /> |

---

## 快速开始

标准用法**无需修改 T3 Code 源码或重编前端**。

### 1. 安装 `bswarm`、Hive Board（`:19388`）与 Skills

**PyPI 安装（`pip` / `uv`）：**
```bash
pip install bridgeswarm      # 或: uv tool install bridgeswarm
bswarm install
```

**macOS / Linux（一行安装）：**
```bash
curl -fsSL https://raw.githubusercontent.com/cooodyli/bridgeSwarm/main/scripts/install.sh | sh -s -- --setup
```

**Windows（PowerShell）：**
```powershell
irm https://raw.githubusercontent.com/cooodyli/bridgeSwarm/main/scripts/install.ps1 | iex
```

**Go 一行安装：**
```bash
go install github.com/cooodyli/bridgeSwarm/cmd/bswarm@latest
bswarm install
```

**源码构建：**
```bash
make build && ./bin/bswarm install
```

`--setup` / `bswarm install` 会自动完成：
1. 将静态二进制 `bswarm`（及软链 `bridgeswarm`）安装到 `~/.local/bin`。
2. 注册并启动后台统一 Hive Board 服务（`launchd` / `systemd --user`），监听 `http://127.0.0.1:19388`。
3. 将 `bswarm` 与 `bswarm-monitor` 技能同步安装到 Gemini、Claude、Codex 技能目录。
4. 生成开箱即用的 MCP 配置文件 `~/.bridgeswarm/mcp-config.json`。

### 2. 挂载 MCP Server

在 **T3 Code**（Settings → MCP Servers）或任意支持 MCP 的客户端中添加 `~/.bridgeswarm/mcp-config.json`：

```json
{
  "mcpServers": {
    "bswarm": {
      "command": "~/.local/bin/bswarm",
      "args": ["mcp"]
    }
  }
}
```

### 3. 启动并监控你的第一个 Swarm

- **在 T3 Code / Claude Code / Codex 中**：直接输入 **`/bswarm <你的任务>`**（刚安装完可按 `Cmd+R` 刷新或新开线程即可刷出 `/bswarm`；也兼容 `$bswarm`）。
- **打开 Hive Board 看板**：在 T3 右侧 Preview 面板或浏览器打开 `http://127.0.0.1:19388`，或在终端运行 `bswarm watch <swarmId>`。

> **随时干净卸载**：运行 `bswarm uninstall` 即可停止后台服务并移除已安装的技能，不触碰 T3 Code 本体。

---

## 在 T3 Code 中使用（Use in T3 Code）

### 标准 T3 Code（零前端侵入）

1. 执行 `install.sh --setup`（或 `make build && ./bin/bswarm install`）安装并启动本地 `:19388` 看板服务。
2. 在 T3 Code 注册 `bswarm` stdio MCP Server（`~/.bridgeswarm/mcp-config.json`）。
3. 在任意 Codex / Claude / Antigravity 线程输入 **`/bswarm <任务描述>`** 启动跨模型协作（首次安装后刷新 T3 或新开线程生效）。
4. 在 T3 Preview 面板或浏览器访问 `http://127.0.0.1:19388` 查看实时进度、连线图与停滞诊断。

### 面向 AI Agent 的一键自动安装提示词

直接把下面这段提示词复制贴进 **T3 Code** 对话框，让 Agent 自动帮你装好并验通：

```text
请帮我在本地安装 bridgeSwarm (bswarm) 并接入当前 T3 Code：
1. 运行一键安装与初始化：
   curl -fsSL https://raw.githubusercontent.com/cooodyli/bridgeSwarm/main/scripts/install.sh | sh -s -- --setup
   （若已在本地 bridgeSwarm 仓库内，直接运行 `make build && ./bin/bswarm install`。）
2. 通过 `curl -sf http://127.0.0.1:19388/health` 确认本地 Hive Board 常驻服务健康，并核验 `bswarm` / `bswarm-monitor` 技能已安装。
3. 使用 `t3_mcp_server_update` 在 T3 Code 中注册 `bswarm` stdio MCP Server（command 填 bswarm 绝对路径，args 填 `["mcp"]`，不要直接修改 settings.json）。
4. 完成后汇报安装路径与 `:19388` 健康状态，并提醒我刷新 T3 后输入 `/bswarm <任务>` 即可启动跨模型 Swarm。
```

### 可选：自定义 T3 前端壳层组件（`@bridgeswarm/t3-frontend`）

如果你维护自定义 T3 Code Web 前端，并希望原生嵌入输入框上方的进度脉冲条（`SwarmLiveStrip`）、右侧详情进度卡（`SwarmDetailsSection`）、嵌入式看板（`SwarmPanel` 点击蜜蜂跳子线程）及 22×18 像素蜂王图标（`SwarmGlyph`），请参见 [`integrations/t3-frontend-patch/README.md`](integrations/t3-frontend-patch/README.md)。

也可以直接把下面这段提示词交给自定义 T3 前端工作区里的 Agent 自动挂载：

```text
请参考 `/path/to/bridgeSwarm/integrations/t3-frontend-patch/README.md`，将 `/path/to/bridgeSwarm/packages/t3-frontend` 集成到我的自定义 T3 Code Web 前端：
1. 引入或同步组件，并在 4 个挂载点（`ChatView.tsx`、`RightPanelSurfaceContent.tsx`、`ThreadDetailsPanel.tsx`、`RightPanelTabs.tsx`）接入 `nativeId` 与 `threadId` 双源匹配。
2. 构建 `apps/web` 到 `dist/` 并同步到我的自定义前端 `dist/` 目录。
3. 验证编译无报错，方便我按 `Cmd+R` 刷新 T3 Code 验收新界面。
```

---

## 为什么选择 bridgeSwarm？

1. **极简 LLM 原语 + 厚实 Go 控制面** — 对模型只暴露 5 个平铺原语（`manage` / `plan` / `post` / `read` / `wait`），把原子锁、依赖解锁、前置跑测和停滞巡检全部下沉到零 Token Go 引擎。
2. **真正的跨模型异构编排** — 打破单厂商围墙，让 Codex、Claude、Antigravity 与 CLI worker 在同一块消息板上无缝协同。
3. **保缓存、降上下文税** — CLI 驱动原生支持 `--resume` 会话续接保留 Prompt Cache；`context_files` 按文件公平分配 4KB 预热快照且不污染 `board.jsonl`；`bswarm_read` 支持 `mentions_only` / `channel` / `brief_only` 过滤。
4. **0-Hop 调度与前置确定性验证** — `depends_on` 在 ~23 ms 内自动解锁下游（免 Coordinator 中转）；`pre_verify_cmd` 在唤醒 Verifier 前自动跑完构建与单测；`BSWARM_T3_WAKE_URL` 支持 66 µs T3 直连唤醒并带静默回退。
5. **克制型自治自愈护栏** — 绝不因为硬熔断频繁打断人类。`owned_paths` 越界通过 `[ownership-note]` 软反馈交由 Verifier 自治复核；连续 `>= 5` 轮无效互 `@` 环路自动抄送 `@coordinator` 内部仲裁。
6. **单二进制零依赖（`CGO_ENABLED=0`）** — 内嵌 Hive Board 静态资源（`embed.FS`）与纯 Go SQLite（`modernc.org/sqlite`），目标机器无需 Node.js 或 CGO 工具链。

---

## 基准评测（Benchmarks）

实测环境：**Apple M1 Pro (`darwin/arm64`) · Go `1.26+` (`CGO_ENABLED=0`)**，使用真实 **`gpt-6.2-sol`** + **`gemini-4-neon (Medium)`** 模型在三份完全一致的隔离克隆仓上同步起跑。完整评测报告与复现命令见 [`docs/BENCHMARK.md`](docs/BENCHMARK.md) 与交互式 [`docs/benchmark-report.html`](docs/benchmark-report.html)。

| 指标 | bridgeSwarm | Antigravity Native `/swarm` | OpenSwarm |
| :--- | ---: | ---: | ---: |
| **实机 `BoardStats` 端到端耗时** | **133 s / ~108 s (0-Hop)** | 151 s | 89 s \* |
| **黑盒交付质量** | **Grade A** | **Grade A** | **Grade B-** \* |
| **阶段自动解锁 (`depends_on`)** | **`23.2 ms` · 0 LLM 跳** | `10–20 s` · 1 LLM 跳 | `5–30 s` 轮询 |
| **T3 跨线程直连唤醒 (`0-Hop`)** | **`66.4 µs`**（回退 `280 ns`） | 进程内直连 | `5–30 s` + 冷启 |
| **停滞巡检耗时 / Token** | **`56.3 µs` · `0` tok** | `3 min` · `~2k` tok | 人工 / 脚本 |
| **作用域读取载荷（200 条）** | **`-80.5%`**（`6.6 KB`） | `0%`（`34.2 KB`） | 全量重读 |
| **4KB 多文件公平预热快照** | **`187.9 µs` · `4,096 B`** | 同构 `fork` | 无（`+30–60 s`） |
| **长程多阶段端到端（616s 基线）** | **`~506 s` (-17.9%)** | `616 s`（实测基线） | `~796 s` (+29.2%) |

> \* 实机 `BoardStats` 任务中，OpenSwarm 基线虽耗时更短，但漏修了 `internal/board/stall.go` 丢失 `Mentions`/`All` 的隐蔽缺陷（导致真实接口 `mention_count` 恒为 0）。`bridgeSwarm` 与 `Antigravity Native /swarm` 均完整修复，且 `bridgeSwarm` 的 `owned_paths` 软护栏自动捕获越界改动交由 Verifier 复核定性，全程 0 人工介入。

<p align="center">
  <img src="docs/assets/bench-tracks.svg" alt="3 赛道实机基准对比：bridgeSwarm vs Antigravity Native /swarm vs OpenSwarm" width="100%" />
</p>

<p align="center">
  <img src="docs/assets/bench-speed.svg" alt="bridgeSwarm Go 控制面核心微基准" width="100%" />
</p>

---

## 架构与双轨共存

`bridgeSwarm` 与 Antigravity 原生 `/swarm` 彻底隔离、互不污染，并在同一个 `:19388` Hive Board 中统一呈现：

| 维度 | Antigravity 原生 `/swarm` | bridgeSwarm `/bswarm` |
| :--- | :--- | :--- |
| **适用场景** | 纯 Antigravity 多 Agent 会话 | Codex、Claude、跨模型 T3 会话、独立 CLI 智能体 |
| **编排工具** | 内置 `swarm`, `post_message`, `read_board`, `swarm_wait` | `bswarm_manage`, `bswarm_plan`, `bswarm_post`, `bswarm_read`, `bswarm_wait` |
| **存储目录** | `<appData>/brain/<conversationId>/.system_generated/swarm/` | `~/.bridgeswarm/swarms/<swarmId>/.system_generated/swarm/` |
| **Hive Board** | 自动双源发现（`source: "agy"`） | 自动双源发现（`source: "bridgeswarm"`） |

---

## CLI 与 MCP 参考

设置 `BSWARM_HOME`（或传 `--home`）可覆盖默认数据目录 `~/.bridgeswarm`。

| CLI 子命令 / MCP 工具 | 说明 |
| :--- | :--- |
| `bswarm mcp` | 启动 stdio JSON-RPC 2.0 MCP 服务 |
| `bswarm board [--port 19388] [--stall-interval 30s]` | 启动统一 Hive Board HTTP 服务与可选零 Token Go 停滞监控 |
| `bswarm watch <swarmId>` | 实时终端 TUI（成员状态、进度、停滞徽章与消息流） |
| `bswarm install` / `uninstall` | 一键安装或卸载后台 `:19388` 服务、技能与 MCP 配置 |
| `bswarm manage` / `bswarm_manage` | 生命周期与花名册管理（支持 `--owned-paths`、`--depends-on`、`--pre-verify-cmd`、`--context-files`） |
| `bswarm plan` / `bswarm_plan` | 读写 `plan.json`（目标、任务与工作流卡片） |
| `bswarm post` / `bswarm_post` | 原子发帖、触发 `depends_on` 自动解锁、`pre_verify_cmd` 前置跑测、0-Hop / `--resume` 唤醒与软护栏校验 |
| `bswarm read` / `bswarm_read` | 按 `since` / `limit` / `seqs` 及 `--mentions-only` / `--channel` / `--brief-only` 精准读板 |
| `bswarm wait` / `bswarm_wait` | 挂起或轮询等待匹配消息 |

---

## 开发与测试

```bash
# 全量竞态测试（9/9 包）
go test -race -count=1 ./...

# 运行 Go 微基准与对比报告
go test -v -bench=. -benchmem ./internal/benchmark/...

# 静态编译单二进制（CGO_ENABLED=0）
make build

# 跨平台交叉编译（darwin/linux/windows）
make cross-build
```

---

## 开源协议

本项目基于 [MIT License](LICENSE) 开源。Copyright © 2026 [cooodyli](https://github.com/cooodyli)。
