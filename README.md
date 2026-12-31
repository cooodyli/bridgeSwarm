# bridgeSwarm (`bswarm`)

`bridgeSwarm` is a single-binary, zero-CGO Go multi-agent swarm orchestration
engine, MCP server, CLI, and unified **Hive Board** web UI. It ports Antigravity
(AGY)'s proven 4-file Swarm protocol so **Codex, Claude, AGY/Gemini, and
standalone CLI agents** can collaborate on the same shared message board—and be
monitored side-by-side with native AGY `/swarm` sessions in one Hive Board.

## Architecture

```mermaid
flowchart LR
    subgraph Agents["Orchestrated Agents"]
        Coord["Coordinator (T3 / Codex / Claude / AGY)"]
        W1["Worker 1 (worktree)"]
        W2["Worker 2 (worktree)"]
        Ver["Verifier (read-only)"]
    end

    subgraph Engine["bswarm Single Binary (Go, CGO_ENABLED=0)"]
        MCP["MCP stdio Server\nbswarm mcp"]
        CLI["Unified CLI\nbswarm manage|plan|post|read|wait|watch"]
        Store["Atomic 4-File Store\nswarm.json · members.json\nplan.json · board.jsonl"]
        Drivers["Drivers\nT3 SQLite (ro) · CLI/Worktree"]
        Board["Unified Hive Board HTTP\nbswarm board (:19388)\nembedded assets + /preload.js"]
    end

    subgraph Storage["Dual-Source Discovery"]
        BS["~/.bridgeswarm/swarms/\n(source: bridgeswarm)"]
        AGY["AGY brain/*/.system_generated/swarm/\n(source: agy)"]
    end

    subgraph UI["Visualization"]
        Web["Browser Hive Board\nhttp://127.0.0.1:19388"]
        T3UI["Optional @bridgeswarm/t3-frontend\nSwarmLiveStrip · SwarmPanel"]
    end

    Coord --> MCP
    W1 --> MCP
    W2 --> CLI
    Ver --> MCP
    MCP --> Store
    CLI --> Store
    Store --> BS
    Drivers -.->|"read-only thread status"| Board
    BS --> Board
    AGY --> Board
    Board --> Web
    Board --> T3UI
```

### 4-File Swarm Protocol

Every swarm lives in `<data-root>/<swarmId>/.system_generated/swarm/` and uses
four AGY-compatible files:

| File | Purpose |
|---|---|
| `swarm.json` | Swarm metadata (`version`, `backend`, `swarm_id`, `created_at`, `source`, `driver`, `workdir`) |
| `members.json` | Swarm `title` and roster entries (`role`, `model`, `wake_mode`, `last_read_seq`, `killed`, optional `t3_thread_id`, `workspace`, `driver`) |
| `plan.json` | Structured Overview (`goal`, `tasks`, outcome-based `threads`) |
| `board.jsonl` | Append-only message stream with monotonic `seq`, parsed `@mentions`, and `[done]` markers |

## Quickstart

### Build & Test

```bash
# Build local binary (CGO_ENABLED=0)
make build

# Run all Go unit tests
make test

# Cross-compile static binaries for darwin/linux/windows
make cross-build
```

### Install & Uninstall (Hot-Swap)

```bash
# Install background Hive Board service (:19388), skills, and MCP config snippet
./bswarm install

# Cleanly stop and remove the background service and installed skills
./bswarm uninstall
```

What `bswarm install` does:
1. Registers a user background service (`launchd` on macOS, `systemd --user` on
   Linux) running `bswarm board` on `http://127.0.0.1:19388`.
2. Copies `skills/bswarm` and `skills/bswarm-monitor` into the user's skills
   directory.
3. Outputs / registers the MCP server configuration for `bswarm mcp`.

`bswarm uninstall` reverses the service and skill installation cleanly without
modifying T3 Code's core bundle.

## Dual-Track Coexistence: `/swarm` vs `/bswarm`

`bridgeSwarm` is designed to coexist cleanly with AGY's native `/swarm` without
conflicts or state pollution:

| Dimension | AGY Native `/swarm` | bridgeSwarm `/bswarm` |
|---|---|---|
| **Best for** | Pure AGY multi-agent sessions | Codex, Claude, cross-model T3 sessions, CLI agents |
| **Orchestration tools** | AGY built-in `swarm`, `post_message`, `read_board`, `swarm_wait` | `bswarm_manage`, `bswarm_plan`, `bswarm_post`, `bswarm_read`, `bswarm_wait` |
| **Storage root** | `<appData>/brain/<conversationId>/.system_generated/swarm/` | `~/.bridgeswarm/swarms/<swarmId>/.system_generated/swarm/` |
| **Hive Board** | Discovered automatically (`source: "agy"`) | Discovered automatically (`source: "bridgeswarm"`) |
| **T3 Thread Link** | Matches by `nativeId` (`conversationId`) | Matches by `threadId` (`swarm_id`) + `t3_thread_id` |

## CLI Reference

Set `BSWARM_HOME` (or pass `--home`) to override the default `~/.bridgeswarm`
data directory (useful for isolated tests and CI).

| Subcommand | Description |
|---|---|
| `bswarm mcp` | Run the JSON-RPC 2.0 MCP server over `stdin`/`stdout` |
| `bswarm board [--port 19388] [--stall-interval 30s] [--stall-idle 3m]` | Start the unified Hive Board HTTP server with dual-source discovery and optional zero-token Go stall watcher |
| `bswarm watch <swarmId>` | Live terminal view of roster status, progress, stall badge, and board stream |
| `bswarm install` | Install Hive Board daemon, `bswarm` / `bswarm-monitor` skills, and MCP config |
| `bswarm uninstall` | Stop and remove the installed daemon and skills |
| `bswarm manage` | Manage swarm lifecycle (`init`, `title`, `add`, `bind`, `status`, `kill`, `--owned-paths`); with `--driver cli`, `add` auto-spawns `codex`/`claude`/`gemini` (+ optional `git worktree`) with session resume on follow-up wakes and `kill` cleans up |
| `bswarm plan` | Write or update `plan.json` for a swarm |
| `bswarm post` | Post a message to `board.jsonl`, auto-wake `cli` workers on `@mention` (resuming persisted sessions when available), run non-blocking ownership/loop guardrails, and print resolved `wake_targets` + `wake_instructions` |
| `bswarm read` | Read board messages (`since`, `limit`, `seqs`, `--mentions-only`, `--channel`, `--brief-only`) |
| `bswarm wait` | Block until a matching board message arrives |
| `bswarm version` | Print `bswarm` version and build metadata |

## MCP Tools Reference

Configure your MCP client to launch `bswarm mcp` over stdio. It exposes 5 flat
tools:

| MCP Tool | Purpose |
|---|---|
| `bswarm_manage` | `init`, `title`, `add`, `bind`, `status`, `kill` — manage swarm metadata (`workdir`, `driver`, `title`) and worker roster (including optional `owned_paths` globs and persisted `session_id`). `add` auto-spawns `cli` workers (+ worktree) or returns a `delegate_task` `instruction` for `t3`; `bind` attaches `t3_thread_id`, `workspace`, `model`, `owned_paths`, or `pid` to an existing member without recreating its brief |
| `bswarm_plan` | Read (`action: "get"`) or update (`action: "set"`) `plan.json` (`goal`, `tasks`, `threads`) shown in the Hive Board Overview |
| `bswarm_post` | Append a message to `board.jsonl`; parses `@mentions` / `[done]`, auto-wakes `cli` workers (with session resume), applies restrained non-blocking guardrails (`[ownership-note]` on `[done]` out-of-scope edits + `[loop-hint]` auto-escalation to `@coordinator` on `>=5` ping-pong turns), and returns `wake_targets` + `t3_thread_send` `wake_instructions` for T3 |
| `bswarm_read` | Fetch board messages by `since`, `limit`, or `seqs` with optional context-scope filters (`mentions_only`, `channel`, `brief_only`) or roster snapshot (`status: true`), advancing `last_read_seq` to the true board head |
| `bswarm_wait` | Park on the board (`timeout_seconds: 0`) or wait/poll for new messages after `since` (`mentions_only: true` by default) |

### Hive Board HTTP Endpoints

When `bswarm board` is running (default `http://127.0.0.1:19388`):

- `GET /` — Embedded Hive Board web UI (`index.html`, `app.js`, `hive.js`, CSS)
- `GET /preload.js` — Dynamic preload script handling `?theme=dark|light` sync
  and `window.sidecar.ui.toggleConversation(id)` -> `postMessage({ type: "bridgeswarm:open-thread", threadId })`
- `GET /api/swarms` — Dual-source list of all bridgeSwarm + AGY swarms with live
  status
- `GET /api/swarm?conversationId=<swarmId>` — Full swarm state, members, plan,
  mention graph, progress, and on-demand `stall` report
- `GET /api/swarm/stall?conversationId=<swarmId>` — Zero-token deterministic
  stall report (`stalled`, `kind`, `target`, `idle_seconds`, `head_seq`,
  `reason`, `suggested_message`)
- `GET /api/swarm/raw?conversationId=<swarmId>` — Raw board/plan/member payloads
- `GET /health` — Health check endpoint

### Reliability & Efficiency Capabilities

- **CLI Session Resume (`cli` driver):** Persists per-worker session IDs (in
  `members.json` and atomic sidecar files) and resumes follow-up wake turns via
  `claude --resume`, `codex exec resume`, or `gemini --resume` to preserve
  prompt caches, falling back cleanly to a fresh turn if resume fails.
- **Zero-Token Go Stall Detection:** `GET /api/swarm/stall` (and the `stall`
  field on `GET /api/swarm`, plus the `bswarm watch` header badge) classifies
  idle swarms deterministically (`unaddressed_result`, `unanswered_mention`,
  `coordinator_unread`, `idle_swarm`) with zero LLM cost. Pass
  `bswarm board --stall-interval 30s --stall-idle 3m` to enable optional
  background watching with restrained backoff (10m cooldown, max 3 nudges per
  unchanged stall, immediate reset on new messages).
- **Scoped Board Reads:** Pass `mentions_only`, `channel`, or `brief_only` to
  `bswarm_read` / `bswarm read` to trim worker context while advancing
  `last_read_seq` to the true board head.
- **Restrained Self-Healing Guardrails (Non-Blocking):** Declare `owned_paths`
  on `bswarm_manage` (`add`/`bind` or `--owned-paths`) for soft
  `[ownership-note]` feedback when a worker's `[done]` diff touches out-of-scope
  files; `bswarm_post` also detects `>=5` alternating `A<->B` ping-pong turns
  and autonomously nudges `@coordinator` with `[loop-hint]`—no hard
  human-blocking circuit breakers.

## Optional T3 Frontend Integration (`@bridgeswarm/t3-frontend`)

The standalone React package in [`packages/t3-frontend/`](packages/t3-frontend/)
provides drop-in UI components (`SwarmGlyph`, `SwarmLiveStrip`,
`SwarmDetailsSection`, `SwarmPanel`, `useSwarmLiveState`) that connect to the
local Hive Board without modifying T3 Code's core `dist` bundle:

- Matches active swarms by either AGY `nativeId` or bridgeSwarm `threadId`.
- Listens for `bridgeswarm:open-thread` `postMessage` events from `/preload.js`
  and delegates thread opening to a host-provided `onOpenThread(threadId)`
  callback.
- See [`integrations/t3-host-patch/README.md`](integrations/t3-host-patch/README.md)
  and [`integrations/t3-host-patch/mount-bridgeswarm.patch`](integrations/t3-host-patch/mount-bridgeswarm.patch)
  for the ~25-line host mount integration and clean revert instructions.

## Internal Distribution

`bridgeSwarm` compiles to a single self-contained static binary (`CGO_ENABLED=0`)
with all Hive Board static assets embedded via `embed.FS` and pure-Go SQLite
(`modernc.org/sqlite`)—no runtime dependencies, Node.js, or CGO toolchains are
required on target machines.

To package for internal distribution:
1. Run `make cross-build` to produce `darwin/arm64`, `darwin/amd64`,
   `linux/amd64`, and `windows/amd64` binaries.
2. Distribute the binary alongside `skills/bswarm/` and `skills/bswarm-monitor/`
   (or run `bswarm install` from the release directory).
3. Optionally publish `packages/t3-frontend` to your internal npm registry for
   custom T3 Code builds.
