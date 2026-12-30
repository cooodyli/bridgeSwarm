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
| `bswarm board [--port 19388]` | Start the unified Hive Board HTTP server with dual-source discovery |
| `bswarm watch <swarmId>` | Live terminal view of roster status, progress, and board stream |
| `bswarm install` | Install Hive Board daemon, `bswarm` / `bswarm-monitor` skills, and MCP config |
| `bswarm uninstall` | Stop and remove the installed daemon and skills |
| `bswarm manage` | Manage swarm lifecycle (`init`, `title`, `add`, `bind`, `status`, `kill`); with `--driver cli`, `add` auto-spawns `codex`/`claude`/`gemini` (+ optional `git worktree`) and `kill` cleans up |
| `bswarm plan` | Write or update `plan.json` for a swarm |
| `bswarm post` | Post a message to `board.jsonl`, auto-wake `cli` workers on `@mention`, and print resolved `wake_targets` + `wake_instructions` |
| `bswarm read` | Read board messages (`since`, `limit`, `seqs`) |
| `bswarm wait` | Block until a matching board message arrives |
| `bswarm version` | Print `bswarm` version and build metadata |

## MCP Tools Reference

Configure your MCP client to launch `bswarm mcp` over stdio. It exposes 5 flat
tools:

| MCP Tool | Purpose |
|---|---|
| `bswarm_manage` | `init`, `title`, `add`, `bind`, `status`, `kill` — manage swarm metadata (`workdir`, `driver`, `title`) and worker roster. `add` auto-spawns `cli` workers (+ worktree) or returns a `delegate_task` `instruction` for `t3`; `bind` attaches `t3_thread_id`, `workspace`, `model`, or `pid` to an existing member without recreating its brief |
| `bswarm_plan` | Read (`action: "get"`) or update (`action: "set"`) `plan.json` (`goal`, `tasks`, `threads`) shown in the Hive Board Overview |
| `bswarm_post` | Append a message to `board.jsonl`; parses `@mentions` / `[done]`, auto-wakes `cli` workers for follow-up turns, and returns `wake_targets` + `t3_thread_send` `wake_instructions` for T3 |
| `bswarm_read` | Fetch board messages by `since`, `limit`, or `seqs` (or roster snapshot with `status: true`), updating the caller's `last_read_seq` cursor |
| `bswarm_wait` | Park on the board (`timeout_seconds: 0`) or wait/poll for new messages after `since` (`mentions_only: true` by default) |

### Hive Board HTTP Endpoints

When `bswarm board` is running (default `http://127.0.0.1:19388`):

- `GET /` — Embedded Hive Board web UI (`index.html`, `app.js`, `hive.js`, CSS)
- `GET /preload.js` — Dynamic preload script handling `?theme=dark|light` sync
  and `window.sidecar.ui.toggleConversation(id)` -> `postMessage({ type: "bridgeswarm:open-thread", threadId })`
- `GET /api/swarms` — Dual-source list of all bridgeSwarm + AGY swarms with live
  status
- `GET /api/swarm?conversationId=<swarmId>` — Full swarm state, members, plan,
  mention graph, and progress
- `GET /api/swarm/raw?conversationId=<swarmId>` — Raw board/plan/member payloads
- `GET /health` — Health check endpoint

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
