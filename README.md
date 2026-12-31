<p align="center">
  <img src="docs/assets/banner.svg" alt="bridgeSwarm — Cross-model multi-agent orchestration powered by a zero-token Go engine." width="100%" />
</p>

<p align="center">
  <strong>Cross-model multi-agent orchestration powered by a zero-token Go engine.</strong><br/>
  Single Go Binary &nbsp;|&nbsp; 4-File Protocol &nbsp;|&nbsp; 0-Hop Wake &nbsp;|&nbsp; Auto-Unlock &nbsp;|&nbsp; Soft Guardrails
</p>

<p align="center">
  <a href="README.md"><strong>English</strong></a> ·
  <a href="README.zh.md">中文文档</a> ·
  <a href="CHANGELOG.md">Changelog</a> ·
  <a href="docs/BENCHMARK.md">Benchmarks</a> ·
  <a href="integrations/t3-frontend-patch/README.md">T3 Integration</a>
</p>

<p align="center">
  <a href="https://pypi.org/project/bridgeswarm/"><img src="https://img.shields.io/pypi/v/bridgeswarm?style=flat-square&color=3B82F6" alt="PyPI" /></a>
  <img src="https://img.shields.io/badge/go-1.26%2B-00ADD8?style=flat-square" alt="Go 1.26+" />
  <img src="https://img.shields.io/badge/CGO__ENABLED-0-0EA5E9?style=flat-square" alt="CGO_ENABLED=0" />
  <img src="https://img.shields.io/badge/license-MIT-10B981?style=flat-square" alt="MIT License" />
</p>

---

## What is bridgeSwarm?

**bridgeSwarm (`bswarm`)** is a single-binary, zero-CGO Go multi-agent swarm orchestration engine, MCP stdio server, CLI, and unified **Hive Board** web UI. It implements the Antigravity-compatible 4-file Swarm protocol so **Codex, Claude, Antigravity (Gemini), and standalone CLI agents** collaborate on the same shared message board—and can be monitored side-by-side with Antigravity native `/swarm` sessions in one Hive Board.

Instead of pushing deterministic scheduling, stall polling, and pre-verification checks onto expensive LLM turns, `bridgeSwarm` keeps the LLM interface minimal (**5 flat MCP/CLI primitives**) while moving deterministic control-plane work into a fast, zero-token Go engine:
- **Faster end-to-end delivery** — **-12% to -28%** faster than Antigravity native `/swarm` at equal Grade-A quality on live multi-module tasks, and **-17.9% / -36.4%** on long-horizon pipelines.
- **Zero-token control plane** — Go `depends_on` auto-unlock (`23.2 ms`), 0-hop T3 HTTP wake (`66.4 µs`), Go stall detection (`56.3 µs`, `0` tokens), fair-share 4KB warm context snapshots (`187.9 µs`), and scoped reads (`-68%` to `-93%` bytes).
- **Restrained self-healing guardrails** — non-blocking `owned_paths` soft feedback and autonomous ping-pong loop escalation to `@coordinator`, keeping swarms autonomous without interrupting humans.

---

## Hive Board Showcase

**Overview — Live Cross-Model Topology (Auto-Follow Camera)**

<p align="center">
  <img src="docs/assets/demo-topology.gif" alt="bridgeSwarm Hive Board Live Topology Auto-Follow" width="100%" />
</p>

**Tasks · Board · Members**

| Tasks | Board | Members |
| :---: | :---: | :---: |
| <img src="docs/assets/preview-tasks.png" alt="Tasks view" width="100%" /> | <img src="docs/assets/preview-board.png" alt="Board group chat view" width="100%" /> | <img src="docs/assets/preview-members.png" alt="Members roster view" width="100%" /> |

---

## Quickstart

No T3 Code source patches or frontend rebuilds are required for standard usage.

### 1. Install `bswarm`, Hive Board (`:19388`), and Skills

**PyPI (`pip` / `uv`):**
```bash
pip install bridgeswarm      # or: uv tool install bridgeswarm
bswarm install
```

**macOS / Linux (one-liner):**
```bash
curl -fsSL https://raw.githubusercontent.com/cooodyli/bridgeSwarm/main/scripts/install.sh | sh -s -- --setup
```

**Windows (PowerShell):**
```powershell
irm https://raw.githubusercontent.com/cooodyli/bridgeSwarm/main/scripts/install.ps1 | iex
```

**Go install:**
```bash
go install github.com/cooodyli/bridgeSwarm/cmd/bswarm@latest
bswarm install
```

**From source:**
```bash
make build && ./bin/bswarm install
```

What `--setup` / `bswarm install` does automatically:
1. Installs the static `bswarm` binary (and `bridgeswarm` alias) to `~/.local/bin`.
2. Starts the unified Hive Board background daemon (`launchd` / `systemd --user`) on `http://127.0.0.1:19388`.
3. Installs `bswarm` and `bswarm-monitor` skills into Gemini, Claude, and Codex skill directories.
4. Writes a ready-to-use MCP config snippet to `~/.bridgeswarm/mcp-config.json`.

### 2. Connect the MCP Server

Add the generated `bswarm` stdio MCP server (from `~/.bridgeswarm/mcp-config.json`) in **T3 Code** (Settings → MCP Servers) or any MCP-compatible client:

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

### 3. Run & Monitor a Swarm

- **In T3 Code / Claude Code / Codex**: type **`/bswarm <your task>`** (if newly installed, reload T3 with `Cmd+R` or open a fresh thread for `/bswarm` to appear; `$bswarm` also works in skill-trigger mode).
- **Open the Hive Board**: visit `http://127.0.0.1:19388` in T3's Preview panel or browser, or run `bswarm watch <swarmId>` in your terminal.

> **Clean uninstall anytime:** run `bswarm uninstall` to stop the background service and remove installed skills without touching T3 Code.

---

## Use in T3 Code

### Standard T3 Code (Zero Frontend Changes)

1. Install `bswarm` and start the local Hive Board daemon (`:19388`) via `install.sh --setup` (or `make build && ./bin/bswarm install`).
2. Register the `bswarm` stdio MCP server in T3 Code (`~/.bridgeswarm/mcp-config.json`).
3. Start a cross-model swarm in any Codex, Claude, or Antigravity thread by typing **`/bswarm <your task>`** (reload T3 or start a fresh thread after first install).
4. Open `http://127.0.0.1:19388` in T3 Code's Preview panel (or browser) to inspect live progress, mention graphs, and stall diagnostics.

### Copy-Paste Prompt for AI Agents (Auto-Install in T3 Code)

Paste this prompt into a **T3 Code** thread and let your agent install and verify everything automatically:

```text
Install bridgeSwarm (bswarm) locally and wire it into T3 Code:
1. Install bswarm and run setup:
   curl -fsSL https://raw.githubusercontent.com/cooodyli/bridgeSwarm/main/scripts/install.sh | sh -s -- --setup
   (If working inside a local bridgeSwarm checkout, run `make build && ./bin/bswarm install` instead.)
2. Verify the local Hive Board daemon is healthy via `curl -sf http://127.0.0.1:19388/health` and confirm `bswarm` / `bswarm-monitor` skills are installed.
3. Register the `bswarm` stdio MCP server in T3 Code using `t3_mcp_server_update` (command: `<resolved path to bswarm>`, args: `["mcp"]`, never edit settings.json directly).
4. Report back the installed binary path, `:19388` health status, and remind me to reload T3 and type `/bswarm <task>` to start a cross-model swarm.
```

### Optional: Custom T3 Frontend Chrome (`@bridgeswarm/t3-frontend`)

If you maintain a custom T3 Code web frontend and also want the native composer pulse strip (`SwarmLiveStrip`), Thread Details progress row (`SwarmDetailsSection`), right-panel `SwarmPanel` with click-to-open child threads, and 22×18 pixel queen-bee `SwarmGlyph`, see [`integrations/t3-frontend-patch/README.md`](integrations/t3-frontend-patch/README.md).

Agent prompt for wiring a custom T3 frontend:

```text
Integrate `@bridgeswarm/t3-frontend` from `/path/to/bridgeSwarm/packages/t3-frontend` into my custom T3 Code web frontend following `/path/to/bridgeSwarm/integrations/t3-frontend-patch/README.md`:
1. Copy or link the components and wire the 4 mount points (`ChatView.tsx`, `RightPanelSurfaceContent.tsx`, `ThreadDetailsPanel.tsx`, `RightPanelTabs.tsx`) with both `nativeId` and `threadId` dual-source matching.
2. Build `apps/web` into `dist/` and sync it to my custom frontend `dist/` directory.
3. Verify the build succeeds cleanly so I can reload T3 Code (`Cmd+R`) to inspect the updated UI.
```

---

## Why bridgeSwarm?

1. **Minimal LLM Surface, Thick Go Engine** — Agents only see 5 flat primitives (`manage`, `plan`, `post`, `read`, `wait`), while Go handles atomic locking, dependency unlocking, pre-verify commands, and stall detection deterministically at zero token cost.
2. **True Cross-Model Collaboration** — Orchestrate Codex, Claude, Antigravity, and standalone CLI workers on one shared board, combining each provider's strengths without vendor lock-in.
3. **Preserve Prompt Cache & Context Signal** — CLI workers resume native sessions (`--resume`) across follow-up turns, `context_files` injects a fair-share 4KB warm snapshot without bloating `board.jsonl`, and `bswarm_read` filters by `mentions_only` / `channel` / `brief_only`.
4. **Zero-Hop Scheduling & Pre-Verify** — `depends_on` unlocks downstream workers in ~23 ms without waking a Coordinator LLM; `pre_verify_cmd` runs tests before waking verifiers; `BSWARM_T3_WAKE_URL` enables 66 µs direct T3 thread delivery with silent fallback.
5. **Restrained Self-Healing Guardrails** — Never hard-blocks swarms waiting for human clicks. Out-of-scope edits (`owned_paths`) emit soft `[ownership-note]` feedback; unproductive `A <-> B` ping-pong loops (`>= 5` turns) auto-escalate internally to `@coordinator` via `[loop-hint]`.
6. **Single Static Binary (`CGO_ENABLED=0`)** — Embedded Hive Board assets (`embed.FS`) + pure-Go SQLite (`modernc.org/sqlite`). Zero Node.js or CGO runtime dependencies.

---

## Benchmarks

Benchmarked on **Apple M1 Pro (`darwin/arm64`) · Go `1.26+` (`CGO_ENABLED=0`)** with live **`gpt-6.2-sol`** + **`gemini-4-neon (Medium)`** models across identical isolated repo clones. See the full methodology and reproduction commands in [`docs/BENCHMARK.md`](docs/BENCHMARK.md) and the interactive [`docs/benchmark-report.html`](docs/benchmark-report.html).

| Metric | bridgeSwarm | Antigravity Native `/swarm` | OpenSwarm |
| :--- | ---: | ---: | ---: |
| **Live `BoardStats` Wall-Clock** | **133 s / ~108 s (0-Hop)** | 151 s | 89 s \* |
| **Black-Box Delivery Quality** | **Grade A** | **Grade A** | **Grade B-** \* |
| **Stage Auto-Unlock (`depends_on`)** | **`23.2 ms` · 0 LLM hops** | `10–20 s` · 1 LLM hop | `5–30 s` poll |
| **T3 Direct Wake (`0-Hop`)** | **`66.4 µs`** (`280 ns` fallback) | In-process | `5–30 s` + cold start |
| **Stall Detection Cost** | **`56.3 µs` · `0` tokens** | `3 min` · `~2k` tokens | Manual / script |
| **Scoped Read Payload (200 msgs)** | **`-80.5%`** (`6.6 KB`) | `0%` (`34.2 KB`) | Full re-read |
| **4KB Fair-Share Warm Snapshot** | **`187.9 µs` · `4,096 B`** | Same-vendor `fork` | None (`+30–60 s`) |
| **Long-Horizon Pipeline (616s base)** | **`~506 s` (-17.9%)** | `616 s` (measured) | `~796 s` (+29.2%) |

> \* In the live `BoardStats` test, OpenSwarm finished faster by missing a latent mention-parsing bug in `internal/board/stall.go` (leaving `mention_count` permanently `0` over HTTP). Both `bridgeSwarm` and `Antigravity Native /swarm` caught and fixed it; `bridgeSwarm`'s `owned_paths` soft guard automatically flagged the out-of-scope `stall.go` edit to the verifier with zero human intervention.

<p align="center">
  <img src="docs/assets/bench-tracks.svg" alt="3-Track Live Machine Benchmark: bridgeSwarm vs Antigravity Native /swarm vs OpenSwarm" width="100%" />
</p>

<p align="center">
  <img src="docs/assets/bench-speed.svg" alt="bridgeSwarm Go Control Plane Benchmarks" width="100%" />
</p>

---

## Architecture

```mermaid
flowchart LR
    subgraph Agents["Orchestrated Agents"]
        Coord["Coordinator (T3 / Codex / Claude / Antigravity)"]
        W1["Worker 1 (worktree)"]
        W2["Worker 2 (worktree)"]
        Ver["Verifier (read-only)"]
    end

    subgraph Engine["bswarm Single Binary (Go, CGO_ENABLED=0)"]
        MCP["MCP stdio Server\nbswarm mcp"]
        CLI["Unified CLI\nbswarm manage|plan|post|read|wait|watch"]
        Store["Atomic 4-File Store\nswarm.json · members.json\nplan.json · board.jsonl"]
        Guards["Zero-Token Control Plane\ndepends_on · pre_verify · snapshot\nowned_paths · loop-hint · stall"]
        Drivers["Drivers\nT3 SQLite + 0-Hop · CLI + --resume"]
        Board["Unified Hive Board HTTP\nbswarm board (:19388)"]
    end

    subgraph UI["Visualization"]
        Web["Browser Hive Board\nhttp://127.0.0.1:19388"]
        T3UI["Optional @bridgeswarm/t3-frontend\nSwarmLiveStrip · SwarmPanel"]
    end

    Coord --> MCP
    W1 --> MCP
    W2 --> CLI
    Ver --> MCP
    MCP --> Guards --> Store
    CLI --> Guards
    Drivers -.->|"read-only status & wake"| Board
    Store --> Board
    Board --> Web
    Board --> T3UI
```

### Dual-Track Coexistence: `/swarm` vs `/bswarm`

| Dimension | Antigravity Native `/swarm` | bridgeSwarm `/bswarm` |
| :--- | :--- | :--- |
| **Best for** | Pure Antigravity sessions | Codex, Claude, cross-model T3 sessions, CLI agents |
| **Orchestration tools** | Built-in `swarm`, `post_message`, `read_board`, `swarm_wait` | `bswarm_manage`, `bswarm_plan`, `bswarm_post`, `bswarm_read`, `bswarm_wait` |
| **Storage root** | `<appData>/brain/<conversationId>/.system_generated/swarm/` | `~/.bridgeswarm/swarms/<swarmId>/.system_generated/swarm/` |
| **Hive Board** | Auto-discovered (`source: "agy"`) | Auto-discovered (`source: "bridgeswarm"`) |
| **T3 Thread Link** | Matches by `nativeId` | Matches by `threadId` + `t3_thread_id` |

---

## CLI & MCP Reference

Set `BSWARM_HOME` (or pass `--home`) to override `~/.bridgeswarm`.

| Subcommand / MCP Tool | Purpose |
| :--- | :--- |
| `bswarm mcp` | Run the JSON-RPC 2.0 MCP server over `stdin`/`stdout` |
| `bswarm board [--port 19388] [--stall-interval 30s] [--stall-idle 3m]` | Start unified Hive Board HTTP server with dual-source discovery & optional zero-token Go stall watcher |
| `bswarm watch <swarmId>` | Live terminal TUI showing roster status, progress, stall badge, and board stream |
| `bswarm install` / `uninstall` | Install or cleanly remove background `:19388` daemon, skills, and MCP config |
| `bswarm manage` / `bswarm_manage` | `init`, `title`, `add`, `bind`, `status`, `kill` (supports `--owned-paths`, `--depends-on`, `--pre-verify-cmd`, `--context-files`) |
| `bswarm plan` / `bswarm_plan` | Read or update `plan.json` (`goal`, `tasks`, `threads`) |
| `bswarm post` / `bswarm_post` | Append to `board.jsonl`, auto-unlock `depends_on` workers, run `pre_verify_cmd`, auto-wake `cli`/`t3`, apply soft ownership & loop guardrails |
| `bswarm read` / `bswarm_read` | Read board messages (`since`, `limit`, `seqs`, `--mentions-only`, `--channel`, `--brief-only`) or roster status |
| `bswarm wait` / `bswarm_wait` | Park (`timeout_seconds: 0`) or wait for matching messages |

### Hive Board HTTP Endpoints (`http://127.0.0.1:19388`)

- `GET /` — Embedded Hive Board web UI
- `GET /preload.js` — Theme sync & `bridgeswarm:open-thread` parent bridge
- `GET /api/swarms` — Dual-source swarm list (`bridgeSwarm` + `Antigravity`)
- `GET /api/swarm?conversationId=<id>` — Full swarm snapshot, mention graph, progress, and on-demand `stall` report
- `GET /api/swarm/stall?conversationId=<id>` — Zero-token deterministic stall diagnostics
- `GET /health` — Service health check

---

## Development & Release

```bash
# Run full Go race test suite (9 packages)
go test -race -count=1 ./...

# Run Go micro-benchmarks & comparison reports
go test -v -bench=. -benchmem ./internal/benchmark/...

# Build static binary (CGO_ENABLED=0)
make build

# Cross-compile release binaries (darwin/linux/windows)
make cross-build
```

---

## License

Licensed under the [MIT License](LICENSE). Copyright © 2026 [cooodyli](https://github.com/cooodyli).
