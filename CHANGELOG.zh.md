# 更新日志 (Changelog)

本文档记录 **bridgeSwarm** 的所有重要版本变更。

格式遵循 [Keep a Changelog](https://keepachangelog.com/zh-CN/1.1.0/)，版本号遵循 [语义化版本 (SemVer)](https://semver.org/lang/zh-CN/)。

## [0.1.3] - 2027-01-03

### 新增

- **`@bridgeswarm/t3-frontend` 侧边栏任务树预览与 `SwarmLiveStrip` 视觉升级**（[`f18c8bc`](https://github.com/cooodyli/bridgeSwarm/commit/f18c8bc)）：
  - 在 `SwarmDetailsSection`（`Swarm Progress`）下层新增带层级圆角连线的任务列表，按 `Running -> Error -> Waiting -> Done` 排序（与 Hive Board Tasks 模块完全对齐），最多展示 5 项并提供 `+ View all (N)` 入口。
  - 抽离公共组件 `ProviderStatusBadge`（`ProviderBadge.tsx`），内置抗锯齿纯矢量 Provider 图标（Antigravity、OpenAI、Claude、Gemini、CLI）+ 状态点、加粗 `@worker` 名称与统一 `Running` / `Waiting` / `Done` / `Error` 状态文案。
  - 升级输入框上方 `SwarmLiveStrip`：运行态 Worker 胶囊集成 `ProviderStatusBadge` + 加粗 `@worker` + 实时活动（最多 3 个并附圆角 `+N` 溢出徽章）；完成/空闲态升级为 `#seq` + 加粗发送者 + `✓ Done` 徽章并自动清理重复 `[done]` 前缀。
- **从 T3 SQLite 自动补全 Coordinator 真实模型与 Provider 图标**（[`b30db68`](https://github.com/cooodyli/bridgeSwarm/commit/b30db68)）：
  - 扩展 `internal/driver/t3/sqlite_reader.go`（`extractRunModel`）与 `internal/board/discovery.go`，从 `orchestration_v2_projection_runs` 读取 `modelSelection.model`，当 `members.json` 中 `coordinator.model` 为空时自动回填真实模型与 Provider。

### 修复

- **Hive Board Antigravity 图标抗锯齿、引号任务去重与筛选计数对齐**（[`d701f1d`](https://github.com/cooodyli/bridgeSwarm/commit/d701f1d)）：
  - 将 `bees.js` 中 Antigravity 图标由 `<mask>` + 11 个 `<feGaussianBlur>` 重写为纯矢量 `<clipPath>` + 平滑 `<radialGradient>` + `shape-rendering="geometricPrecision"`，彻底消除 12–16px 小尺寸锯齿。
  - 在 `app.js` 中自动剥离 `plan.tasks` 键名外层误带引号（`"..."` / `'...'`），避免侧边栏与看板出现幽灵重复任务。
  - 修复 `styles.css` 中 Tasks 筛选胶囊与分组标题内文字和数字基线不齐问题，统一继承字体族并启用 `font-variant-numeric: tabular-nums; line-height: 1;`。
- **支持 T3 MCP 启动的含冒号 Swarm ID 发现与查询**（[`8fdfad8`](https://github.com/cooodyli/bridgeSwarm/commit/8fdfad8)）：
  - 放宽 `internal/board/discovery.go` 中 `safeIDRe` 正则，允许 `:` 与 `%` 字符并扩展长度上限至 256（继续严格拦截 `..`、`/`、`\` 与前导 `.`/`:` 防路径穿越），修复 `mcp:launch:<hex>` 等 T3 MCP 启动线程无法被 `/api/swarms` 发现、导致看板与侧边栏不触发的问题。
- **`@bridgeswarm/t3-frontend` 统一 Tasks 进度口径与实时活跃态对齐**（[`5855741`](https://github.com/cooodyli/bridgeSwarm/commit/5855741)）：
  - 修复 `packages/t3-frontend/src/swarmBoard.logic.ts` 中 `classifyMemberState` 逻辑：仅在 `state`/`status` 均为空时回退读 `wake_mode`，避免 `members.json` 残留的 `wake_mode: "working"` 覆盖后端结合 T3 SQLite 算出的权威 `status: "waiting"`。
  - 将 `SwarmDetailsSection`（`Swarm Progress`）、`SwarmLiveStrip` 与 `SwarmPanel` 全面对齐 Hive Board `computeTasksData` 的 **Tasks 进度语义**：当 `plan.json` 显式定义了 `threads`/`tasks` 时仅统计显式任务，无显式任务时再回退统计 Worker。
  - 调整 `SwarmPanel.tsx` 顶部切换栏徽章：仅当真实 `workingCount > 0` 时展示脉冲绿点，全部完成后显示静态灰字 `done/total` 任务进度。

### 优化

- **统一 Hive Board 拓扑消息条与 `@mention` 胶囊样式并集成蜜蜂头像**（[`0429c8e`](https://github.com/cooodyli/bridgeSwarm/commit/0429c8e)）：
  - 将 Overview 拓扑下方实时消息条的发送者/接收者及 Board `@mention` 胶囊统一为 `.to-pill` 彩色胶囊，内置成员专属像素蜜蜂头像（与上方拓扑节点一一对应），修复胶囊内文字垂直居中并对齐 `#seq`、时间与 `✓ Done` 徽章基线。
- **精简 `skills/bswarm/SKILL.md` 的 T3 看板提示**（[`4489add`](https://github.com/cooodyli/bridgeSwarm/commit/4489add)）：
  - 移除 `preview_open` 主动打开浏览器标签页的规则（避免与自定义 T3 前端自动唤起的原生 Swarm 侧边栏重复），改为可选在启动回复中附带 `http://127.0.0.1:19388/?conversationId=<swarm_id>` 链接提示，兼顾非 T3 或未装前端组件的场景。

## [0.1.2] - 2027-01-01

### 新增

- **轻量级非阻塞版本更新检查**（[`327a1e0`](https://github.com/cooodyli/bridgeSwarm/commit/327a1e0)）：
  - 新增纯 Go 标准库 `internal/update` 模块，支持 24 小时原子缓存（`~/.bridgeswarm/update-check.json`）、2s 超时拉取 GitHub Releases、`BSWARM_NO_UPDATE_CHECK=1` 开关，并对 `dev` / `-dirty` 本地构建安全静默不误报。
  - CLI 支持 `bswarm version`（纯读缓存、零阻塞）与 `bswarm version --check`（强制刷新并输出 `pip` / `install.sh` 一行升级提示）；`mcp`/`post`/`read`/`wait`/`manage` 热路径全程零网络请求。
  - Hive Board 看板新增 `GET /api/update`（支持 `?refresh=1`）。

### 修复

- **发帖自 `@` 过滤与 Worker `[done]` 自动待机**（[`96d7ee8`](https://github.com/cooodyli/bridgeSwarm/commit/96d7ee8)）：
  - 在写盘 `mentions`、`ComputeMentionEdges` 与 `ResolveWakeTargets` 中按大小写无关自动剔除发帖人自身，避免正文中出现「完成后请 `@coordinator [done]`」导致拓扑自环或误触发自唤醒。
  - 非 Coordinator 且非 `killed`/`queued` 的 Worker 发出 `[done]` 后自动将 `wake_mode` 切为 `"waiting"` 并记录 `wait_since`，无需额外调 `bswarm_wait` 即可准确反映待机态。

### 优化

- **Coordinator Skill 加速引导与 T3 侧边栏自动唤起**（[`a78fe30`](https://github.com/cooodyli/bridgeSwarm/commit/a78fe30)、[`4ae8d10`](https://github.com/cooodyli/bridgeSwarm/commit/4ae8d10)）：
  - 更新 `skills/bswarm/SKILL.md`，补充多 Worker 场景默认使用 `owned_paths` + `context_files`、Verifier 默认配置 `depends_on` + `pre_verify_cmd` 的精简范例，并在 T3 Code 启动 `/bswarm` 时主动通过 `preview_open` 唤起右侧 Hive Board 侧边栏。
  - 在 `integrations/t3-frontend-patch/mount-bridgeswarm.patch` 中补齐 `autoOpenedSwarmIdRef` 自动展开逻辑，自定义 T3 前端检测到 Swarm 活跃时自动打开原生 Swarm 侧边栏。

## [0.1.1] - 2026-12-31

### 新增

- **零 CGO 单二进制 Go 编排引擎 (`CGO_ENABLED=0`)**：
  - 完整实现兼容 Antigravity 原生 4 文件协议的 Swarm 引擎（`swarm.json`、`members.json`、`plan.json`、`board.jsonl`），内置原子文件锁，并修复 `ComputeProgress` 完成态统计（[`5d2c762`](https://github.com/cooodyli/bridgeSwarm/commit/5d2c762)）。
  - 提供 5 个平铺 MCP stdio 原语（`bswarm_manage`、`bswarm_plan`、`bswarm_post`、`bswarm_read`、`bswarm_wait`）与一致的 CLI 子命令。
- **可插拔跨模型驱动层**（[`424d023`](https://github.com/cooodyli/bridgeSwarm/commit/424d023)、[`ffb489c`](https://github.com/cooodyli/bridgeSwarm/commit/ffb489c)）：
  - **`t3` 驱动**：生成 T3 Code `delegate_task` / `t3_thread_send` 编排指令，只读接入 T3 SQLite（纯 Go `modernc.org/sqlite`）获取实时线程状态；支持通过 `BSWARM_T3_WAKE_URL` 开启 **0-hop HTTP 直连唤醒**（未配置或失败时静默回退 `t3_thread_send`）。
  - **`cli` 驱动**：自动拉起独立 CLI 智能体（`codex`、`claude`、`gemini`）并支持 `git worktree` 物理隔离；内置**原生会话续接**（`claude --resume`、`codex exec resume`、`gemini --resume`）在多轮返工中保留 Prompt Cache，失败自动回退冷启动。
- **零 Token Go 确定性控制面与提速特性**（[`424d023`](https://github.com/cooodyli/bridgeSwarm/commit/424d023)、[`ffb489c`](https://github.com/cooodyli/bridgeSwarm/commit/ffb489c)）：
  - **Go 确定性停滞检测 (`GET /api/swarm/stall`)**：纯 Go 状态机精准归因（`unaddressed_result`、`unanswered_mention`、`coordinator_unread`、`idle_swarm`），带克制冷却去重退避与可选后台巡检（`bswarm board --stall-interval`），零 LLM Token 消耗。
  - **`depends_on` 自动解锁**：依赖未满足时先入队 `QUEUED`，上游全部 `[done]` 后由 Go 引擎毫秒级（`~23ms`）自动解锁下游，省去 Coordinator LLM 中转延迟。
  - **`pre_verify_cmd` 前置确定性跑测**：唤醒 Verifier 前自动执行构建/单测与 `git diff --stat`，以 `[pre-verify]` 块前置注入唤醒消息（Fail-Open 不阻塞）。
  - **多文件公平预算预热快照 (`context_files`)**：生成硬上限 `4KB`、按文件公平分配配额的 `[context-snapshot]`（浅层目录树 + 关键契约摘要），仅注入 Worker 启动上下文，不污染 `board.jsonl`。
  - **上下文作用域精准读取**：`bswarm_read` 支持 `mentions_only`、`channel`、`brief_only` 过滤，降低 68%–93% 上下文载荷。
- **克制型自治自愈护栏**（[`424d023`](https://github.com/cooodyli/bridgeSwarm/commit/424d023)、[`ffb489c`](https://github.com/cooodyli/bridgeSwarm/commit/ffb489c)）：
  - **软越界反馈 (`owned_paths`)**：`[done]` 时自动做轻量 `git diff` 越界核对，不拦截提交、不强迫人工介入，仅通过 `[ownership-note]` 提醒作者与 Verifier 自治复核。
  - **无进展环路自治升级**：检测到非 Coordinator 成员连续交替互 `@` 达 `>= 5` 轮时，不中断 Swarm，自动抄送 `@coordinator` 并附带 `[loop-hint]` 内部仲裁。
- **统一 Hive Board Web 看板 (`bswarm board`)**：
  - 100% Clean-Room MIT 重写 5 标签页 Web 看板（`Overview`、`Tasks`、`Board`、`Members`、`Raw`）与原创 22×18 像素蜜蜂引擎（双翼、触角、真实 Provider 矢量图标与状态动画）（[`939559b`](https://github.com/cooodyli/bridgeSwarm/commit/939559b)、[`9caf714`](https://github.com/cooodyli/bridgeSwarm/commit/9caf714)、[`76a5960`](https://github.com/cooodyli/bridgeSwarm/commit/76a5960)、[`9188c70`](https://github.com/cooodyli/bridgeSwarm/commit/9188c70)、[`7c8543a`](https://github.com/cooodyli/bridgeSwarm/commit/7c8543a)、[`eaaa995`](https://github.com/cooodyli/bridgeSwarm/commit/eaaa995)）。
  - 无损 CSS 缩放 360° 拓扑画布，支持 **Live 实时自动缩放聚焦镜头**（多节点场景下平滑缓动居中跟踪执行中的 Worker 集群，全部完成后自动拉远复位全景）、节点点击平滑聚焦、28px 对称 Replay/Live 工具栏、Overview 执行中任务聚焦卡片与 Portal 会话切换器（[`fc16101`](https://github.com/cooodyli/bridgeSwarm/commit/fc16101)、[`034b284`](https://github.com/cooodyli/bridgeSwarm/commit/034b284)、[`7eebff0`](https://github.com/cooodyli/bridgeSwarm/commit/7eebff0)、[`f9630c0`](https://github.com/cooodyli/bridgeSwarm/commit/f9630c0)、[`f8b17f2`](https://github.com/cooodyli/bridgeSwarm/commit/f8b17f2)、[`ffb489c`](https://github.com/cooodyli/bridgeSwarm/commit/ffb489c)）。
- **交互式终端 TUI (`bswarm watch`)**：
  - 基于 Bubble Tea + Lip Gloss 的 5 标签终端看板，内置盲文点阵 360° 拓扑图、鼠标支持、视口固定头尾栏、零卡顿行缓存滚动、Board 搜索/筛选/最新定位、可点击 4 文件 Raw 子标签、导出与打开目录以及 `BRIDGE SWARM` 遥测横幅（[`b8b26b7`](https://github.com/cooodyli/bridgeSwarm/commit/b8b26b7)、[`b1b3648`](https://github.com/cooodyli/bridgeSwarm/commit/b1b3648)、[`ba295a8`](https://github.com/cooodyli/bridgeSwarm/commit/ba295a8)、[`63db575`](https://github.com/cooodyli/bridgeSwarm/commit/63db575)、[`97bc43d`](https://github.com/cooodyli/bridgeSwarm/commit/97bc43d)、[`7355343`](https://github.com/cooodyli/bridgeSwarm/commit/7355343)、[`c9786f7`](https://github.com/cooodyli/bridgeSwarm/commit/c9786f7)、[`1bf63de`](https://github.com/cooodyli/bridgeSwarm/commit/1bf63de)）。
- **可选 T3 自定义前端组件包 (`@bridgeswarm/t3-frontend`)**：
  - 独立零依赖 React 组件（`SwarmGlyph` 22×18 动态蜂王图标、`SwarmLiveStrip`、`SwarmDetailsSection`、纯英文 UI 与自定义主题下拉切换器的 `SwarmPanel`、`useSwarmLiveState`）及轻量挂载补丁（`integrations/t3-frontend-patch/`）（[`617f380`](https://github.com/cooodyli/bridgeSwarm/commit/617f380)、[`38988c2`](https://github.com/cooodyli/bridgeSwarm/commit/38988c2)、[`8606c14`](https://github.com/cooodyli/bridgeSwarm/commit/8606c14)、[`2b6bf14`](https://github.com/cooodyli/bridgeSwarm/commit/2b6bf14)、[`ffb489c`](https://github.com/cooodyli/bridgeSwarm/commit/ffb489c)）。
- **发布工程、CI、基准评测与双语文档**：
  - 跨平台打包脚本（`scripts/install.sh`、`scripts/install.ps1`、`scripts/package_release.sh`、PEP 427 `scripts/build_wheels.py` 含 PyPI README 图片/链接自动绝对化转换）、GitHub Actions CI（`ci.yml`）与 Node 24 Release + PyPI OIDC Trusted Publishing 自动发布流水线（`release.yml`）（[`131a3f6`](https://github.com/cooodyli/bridgeSwarm/commit/131a3f6)、[`ffb489c`](https://github.com/cooodyli/bridgeSwarm/commit/ffb489c)、[`1fd92d0`](https://github.com/cooodyli/bridgeSwarm/commit/1fd92d0)、[`2bfc70d`](https://github.com/cooodyli/bridgeSwarm/commit/2bfc70d)）。
  - 可复现基准测试套件（`internal/benchmark/swarm_bench_test.go`）、`docs/BENCHMARK.md`、交互式 `docs/benchmark-report.html`、中英双语 README、像素风视觉资产与 Live 实时自动聚焦拓扑 GIF（[`ffb489c`](https://github.com/cooodyli/bridgeSwarm/commit/ffb489c)、[`9eb4410`](https://github.com/cooodyli/bridgeSwarm/commit/9eb4410)）。

[0.1.3]: https://github.com/cooodyli/bridgeSwarm/releases/tag/v0.1.3
[0.1.2]: https://github.com/cooodyli/bridgeSwarm/releases/tag/v0.1.2
[0.1.1]: https://github.com/cooodyli/bridgeSwarm/releases/tag/v0.1.1
