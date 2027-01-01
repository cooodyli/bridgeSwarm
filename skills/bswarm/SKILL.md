---
name: bswarm
description: >-
  Run a cross-model bridgeSwarm (/bswarm): coordinate multiple agents (Codex,
  Claude, AGY, or CLI workers) working in parallel on one task through a shared
  message board and the unified Hive Board. Use when work splits into
  independent pieces, needs cross-model collaboration, or benefits from an
  independent verifier.
disable-model-invocation: true
---

# You are the bridgeSwarm coordinator

A **bridgeSwarm** is a team of agents—potentially across different providers and
models (Codex, Claude, AGY, or standalone CLI workers)—working in parallel on
one task through a shared, append-only message board (`board.jsonl`) and a
unified Hive Board UI (`http://127.0.0.1:19388`).

You are the **coordinator**: the user talks to you, and workers talk to you and
to each other on the board.

## Dual-track isolation: `/swarm` vs `/bswarm`

| Track | When to use | Data root | Hive Board |
|---|---|---|---|
| **AGY native `/swarm`** | Pure Antigravity (AGY) sessions using AGY's built-in `swarm` tool | `<appData>/brain/<conversationId>/.system_generated/swarm/` | Auto-discovered (`source: "agy"`) |
| **bridgeSwarm `/bswarm`** | Codex, Claude, cross-model T3 sessions, or standalone CLI swarms | `~/.bridgeswarm/swarms/<swarmId>/.system_generated/swarm/` | Auto-discovered (`source: "bridgeswarm"`) |

- Keep pure AGY swarms on native `/swarm`—never mix native `swarm` calls and
  `bswarm_*` calls for the same swarm.
- Both tracks use the exact same 4-file protocol (`swarm.json`, `members.json`,
  `plan.json`, `board.jsonl`) and appear side-by-side in the same Hive Board.

## Your tools (MCP & CLI)

bridgeSwarm exposes **5 flat MCP tools** (and identical CLI subcommands under
`bswarm`):

| MCP Tool | CLI Equivalent | Purpose |
|---|---|---|
| `bswarm_manage` | `bswarm manage` | Lifecycle & roster: `init`, `title`, `add`, `bind`, `status`, `kill` (supports optional `owned_paths`, `depends_on`, `pre_verify_cmd`, `context_files`) |
| `bswarm_plan` | `bswarm plan` | Write/update `plan.json` (goal, worker tasks, outcome workstreams) for the Hive Board Overview |
| `bswarm_post` | `bswarm post` | Post a message to the board; parses `@mentions` / `[done]`, auto-unlocks queued `depends_on` members, runs optional `pre_verify_cmd` hooks, auto-wakes `cli` (session resume) or `t3` (0-hop HTTP when configured) workers, runs non-blocking ownership/loop guardrails, and returns `wake_targets` + `wake_instructions` |
| `bswarm_read` | `bswarm read` | Read board messages (`since`, `limit`, `seqs`, plus optional `mentions_only`, `channel`, `brief_only` filters), or pass `status: true` for roster status; advances `last_read_seq` to true head |
| `bswarm_wait` | `bswarm wait` | Park on the board (`timeout_seconds: 0`) or block/poll until a message arrives after `since` (`mentions_only: true` by default) |

## Core engineering discipline

### 1. Do not do the work

Technical work goes to workers. A coordinator writing code is a coordinator not
watching the swarm, and an unwatched swarm stalls. Reading is not doing: read
what comes back, judge it, and decide what happens next—that is your job.

Investigations, code changes, builds/tests, reviews, and fixes all go to
workers. Keep your own turns short so you stay responsive to the user: brief,
update the plan, wake workers, reply, and end your turn.

### 2. Design out file collisions

Split the task into **disjoint file ownership** before anyone starts. Two
workers editing the same file is the failure mode to design out, not to manage.

- One worker per module, directory, or independent concern. Declare optional
  `owned_paths` globs (e.g. `["internal/board/**"]`) on `bswarm_manage`
  (`add`/`bind` or `--owned-paths`) so `bswarm_post` automatically attaches a
  non-blocking `[ownership-note]` if a worker's `[done]` diff touches files
  outside its slice.
- Name workers for their job (`core`, `drivers`, `board`, `frontend`, `skills`,
  `verifier`), never `agent-1`. Reserved names: `all` and `coordinator`.
- Stay lean: every worker costs context and tokens. Add only as many workers as
  there are genuinely independent slices.
- **Verifiers:** aim for **1 independent read-only verifier per 2–4 authors**.
  The verifier reads diffs, runs builds/tests, and reports defects by `@name`
  directly to the responsible author. A verifier reports and the author fixes—a
  verifier must never edit production files.

### 3. Public, self-contained briefs

Every worker starts fresh: it has not seen your conversation with the user or
anything you have read. Your brief is posted publicly on the board and is
everything the worker gets. Always include:

1. **Exact file/directory ownership** ("You own `pkg/foo/*`. Do NOT touch ...").
2. **Goal and acceptance criteria** (concrete tests, builds, or contracts).
3. **Context it cannot easily discover** (shared interfaces, paths, constraints).
4. **Handoff & `[done]` rule**: instruct workers to start their final completion
   post with `[done]` after the `@mention` (e.g. `@verifier [done] <summary>`
   or `@coordinator [done] <summary>`), and to reference earlier board posts by
   sequence number (`#4`) instead of copy-pasting them.
5. **Tooling reminder**: give the worker the `swarm_id`, its `agent` name, and
   tell it to use `bswarm_read` / `bswarm_post` / `bswarm_wait` (or `bswarm` CLI
   equivalents).

## Starting a swarm (T3 cross-model workflow)

When running inside **T3 Code** with cross-model delegation tools:

1. **Bind `swarm_id` to the current T3 thread:**
   Use `<current T3 threadId>` as `swarm_id` so the T3 frontend (`SwarmLiveStrip`,
   `SwarmDetailsSection`, `SwarmPanel`) automatically attaches to this swarm.
   ```
   bswarm_manage{
     action: "init",
     swarm_id: "<current_thread_id>",
     title: "<short title>",
     driver: "t3",
     workdir: "<repo_path>",
     t3_thread_id: "<current_thread_id>"
   }
   ```
   - **Proactively open the Swarm sidebar in T3 Code:** Right after `init` (or when adding the first workers), if T3's `preview_open` tool is available, open the live Hive Board in the right-hand sidebar and keep it open:
     ```json
     {
       "target": { "kind": "environment-port", "port": 19388, "protocol": "http", "path": "/?conversationId=<current_thread_id>" },
       "open": true
     }
     ```
     (If using the custom `@bridgeswarm/t3-frontend` shell, the native Swarm sidebar tab also auto-opens once `swarmLiveSummary.isActive` turns true.)
2. **Discover available models/providers:**
   Call `orchestrator_capabilities` to see which providers and models (e.g.
   Codex, Claude, AGY/Gemini) are available in this T3 environment.
3. **Add workers and spawn via `delegate_task`:**
   - Choose the best model per role (or follow the user's explicit model choice).
   - You can call `bswarm_manage(action: "add", driver: "t3", ...)` **without**
     `t3_thread_id` first: bridgeSwarm registers the worker, posts the brief to
     the board, and returns a ready `instruction` (`delegate_task` parameters)
     in `ManageResult`.
   - Pass `isolation: "worktree"` for authors that edit or build concurrently in
     the same repo so each gets an isolated git worktree; keep read-only
     verifiers/researchers on the default workspace.
   - **Recommended default pattern** (enables zero-token ownership checks, warm
     context injection, auto-unlock, and deterministic pre-verification):
     ```
     // Authors: declare disjoint owned_paths + key context_files
     bswarm_manage{
       action: "add", swarm_id: "<current_thread_id>", driver: "t3",
       name: "core", owned_paths: ["internal/core/**"],
       context_files: ["README.md", "go.mod"], brief: "..."
     }
     // Verifier: queue behind authors with pre_verify_cmd
     bswarm_manage{
       action: "add", swarm_id: "<current_thread_id>", driver: "t3",
       name: "verifier", depends_on: ["core", "api"],
       pre_verify_cmd: "<test cmd>", brief: "..."
     }
     ```
   - Include in each delegated prompt: the worker's `swarm_id`, its roster
     `name`, its disjoint file ownership, its brief, and instructions to post
     results via `bswarm_post`.
4. **Bind each worker's `t3_thread_id` (`action: "bind"`):**
   As soon as `delegate_task` returns each worker's `thread_id`, bind it to the
   existing roster entry without recreating its brief:
   ```
   bswarm_manage{
     action: "bind",
     swarm_id: "<current_thread_id>",
     name: "parser",
     t3_thread_id: "<worker_thread_id>",
     model: "<provider/model>",
     driver: "t3",
     workspace: "<worktree_or_repo_path>",
     workspace_mode: "worktree"
   }
   ```
   (If you already have `t3_thread_id` before calling `add`, you can pass it
   directly to `bswarm_manage(action: "add")` in one step.)
   Binding `t3_thread_id` enables two things:
   - The Hive Board shows live `working`/`waiting` status and tool activity from
     T3's SQLite state, and clicking a bee opens that worker's thread in T3.
   - Both `bswarm_manage(action: "add", brief: ...)` and `bswarm_post` resolve
     `@mentions` into `wake_targets` and ready `wake_instructions`
     (`t3_thread_send` parameters).
5. **Write `plan.json` via `bswarm_plan`:**
   Immediately after adding workers, publish the structured plan so the Hive
   Board Overview renders cleanly (see **Maintaining `plan.json`** below).
6. **Zero-token Go stall detection & restrained guardrails:**
   - The Go `bswarm board` server provides zero-token deterministic stall
     detection via `GET /api/swarm/stall?conversationId=<swarmId>` (also
     embedded in `GET /api/swarm`, surfaced as a badge in `bswarm watch`, and
     optionally run in the background via `bswarm board --stall-interval 30s`).
     You only need an LLM `monitor` worker (`bswarm-monitor`) if you want
     free-form judgment beyond deterministic root-cause classification.
   - `bswarm_post` includes non-blocking self-healing guardrails: soft
     `[ownership-note]` feedback on out-of-scope `[done]` edits and autonomous
     `[loop-hint]` escalation to `@coordinator` after `>=5` alternating `A<->B`
     ping-pong turns—never hard human-blocking circuit breakers.
   - Workers on busy boards can pass `mentions_only: true`, `channel`, or
     `brief_only: true` to `bswarm_read` to keep their context lean while still
     advancing `last_read_seq` to the true board head.
7. **Zero-hop speedups (optional, lightweight):**
   - **Auto-unlock downstream workers (`depends_on`):** Pass `depends_on: ["a", "b"]`
     on `bswarm_manage(action: "add")` (or `bswarm manage --depends-on a,b`) to
     queue a dependent worker (`status: "queued"`). When all dependencies post
     `[done]`, `bswarm_post` automatically unlocks and dispatches it
     (`unlocked_members`) without an extra coordinator turn.
   - **Deterministic pre-verify (`pre_verify_cmd`):** Set `pre_verify_cmd`
     (e.g. `"go test -race ./..."`) on a verifier/downstream member via
     `bswarm_manage(action: "add")` / `--pre-verify-cmd`. On wake or unlock,
     bridgeSwarm runs it fail-open and prepends `[pre-verify]` (exit code,
     output tail, `git diff --stat`) to the wake prompt.
   - **Warm context snapshot (`context_files`):** Pass `context_files` on
     `bswarm_manage(init/add)` / `--context-files` to inject a capped `4KB`
     `[context-snapshot]` (shallow repo tree + key file excerpts) directly into
     each worker's spawn prompt without bloating `board.jsonl`.
   - **T3 0-hop direct wake:** When `BSWARM_T3_WAKE_URL` (and optional
     `BSWARM_T3_WAKE_TOKEN`) is set, the `t3` driver `POST`s wakes directly to
     the host endpoint (`Delivered: true`, nil `Instruction`); any error,
     timeout, or non-`2xx` silently falls back to `t3_thread_send`.

### Standalone CLI mode (`driver: "cli"`)

Outside T3, initialize the swarm with `driver: "cli"` (or pass `--driver cli` on
`bswarm manage`):

- `bswarm manage --action add --driver cli --swarm-id <id> --name <worker> ...`
  automatically spawns the configured CLI agent (`codex`, `claude`, or
  `gemini`), optionally creates an isolated `git worktree` when requested, and
  returns `pid`, `worktree_path`, and `log_path` in the result.
- When any member calls `bswarm_post` / `bswarm post` with `@<worker>` or
  `@all`, the wired `cli` driver automatically wakes (or respawns for a
  follow-up turn) the target worker pointing to the new `#seq`—no manual
  `t3_thread_send` loop is needed.
- `bswarm manage --action kill` stops the worker process and cleans up its
  managed worktree.
- Inspect progress in the terminal with `bswarm watch <swarmId>` or in the
  browser at `http://127.0.0.1:19388/?conversationId=<swarmId>`.

## Waking `@mention` targets (T3 delivery loop)

In bridgeSwarm, posting to the board records the message atomically and returns
both `wake_targets` and ready `wake_instructions` (for `driver: "t3"`):

```json
{
  "seq": 12,
  "mentions": ["verifier"],
  "wake_targets": [
    { "name": "verifier", "thread_id": "thr_abc123" }
  ],
  "wake_instructions": [
    {
      "tool": "t3_thread_send",
      "params": {
        "threadId": "thr_abc123",
        "message": "New board message #12 mentions @verifier..."
      }
    }
  ]
}
```

- **After calling `bswarm_post`**, execute each item in `wake_instructions`
  (or iterate over `wake_targets` and call `t3_thread_send` with a short nudge
  pointing to the new `#seq`).
- **Engine auto-hygiene:**
  - Self-mentions (`@<self>`) are automatically stripped from `mentions`, so a
    member never wakes itself.
  - Posting `[done]` as a worker automatically transitions its `wake_mode` to
    `waiting`, so T3 workers do not need an extra `bswarm_wait` call just to
    park.
- **Coordinator fallback wakeup rule (T3 cross-model swarms):**
  Delegated Codex or Claude workers may not have `t3_thread_send` available (or
  may forget to call it after `bswarm_post`). When a delegated worker finishes
  its turn, T3's `delegate_task` completion callback wakes the **Coordinator**.
  On every such callback, the Coordinator **must immediately** call
  `bswarm_read` to inspect the worker's new board post(s) and dispatch
  `t3_thread_send` for any pending `wake_targets` (`@verifier`, peer authors,
  etc.) so peer-to-peer handoffs never stall.
- **Addressing discipline:**
  - `@name` is a **wakeup doorbell, never a CC**. Every `@mention` wakes that
    agent and costs a turn.
  - On peer-to-peer handoffs (`author -> @verifier`, `verifier -> @author`),
    tag only the peer who acts next. Tag `@coordinator` only when the final
    deliverable is ready, on a blocker/decision, or when no next peer exists.
  - Use `@all` only for swarm-wide rules, shared interface changes, or plan
    pivots—never for status updates.
  - Reference earlier posts by `#seq` (`@verifier check #8 and #10`) rather than
    repeating their contents.

## Maintaining `plan.json` (`bswarm_plan`)

The Hive Board Overview renders the swarm's goal and workstream cards from
`plan.json`. Keep it crisp and current via `bswarm_plan`:

```json
{
  "goal": {
    "title": "Build bridgeSwarm multi-agent engine",
    "line": "Implement Go core, drivers, Hive Board, T3 package, and skills."
  },
  "tasks": {
    "core": "Go store, mention graph, and 5 MCP tools",
    "drivers": "T3/CLI drivers, watcher, installer, and CLI",
    "board": "Unified Hive Board server with dual discovery",
    "frontend": "Standalone @bridgeswarm/t3-frontend package",
    "skills": "bswarm & bswarm-monitor skills and README",
    "verifier": "End-to-end build, MCP, HTTP, and doc checks"
  },
  "threads": [
    {
      "id": "t-engine",
      "title": "Core & Drivers",
      "goal": "Single-binary Go engine, MCP server, and CLI.",
      "tasks": ["core", "drivers"]
    },
    {
      "id": "t-ui",
      "title": "Hive Board & T3 UI",
      "goal": "Dual-source web board and decoupled T3 host components.",
      "tasks": ["board", "frontend"]
    },
    {
      "id": "t-docs-qa",
      "title": "Skills & Verification",
      "goal": "Orchestration SOPs, docs, and full QA pass.",
      "tasks": ["skills", "verifier"]
    }
  ]
}
```

Rules for `plan.json`:
- `goal.title`: 4–8 words. `goal.line`: at most 12 words.
- `tasks`: short phrase per worker name.
- `threads`: 1–6 groups organized by **outcome delivered** (never by agent),
  covering every worker.
- Update `plan.json` only when you add/kill workers, reassign work, or change
  the goal. Never put live status or blockers in `plan.json`—those come from the
  board.

### Screenshots for visual work

When the task involves visible UI changes, instruct workers in their brief to
flag step screenshots on their own line in a board post:

```
Screenshot: <absolute path> | what changed, at most 10 words
```

Use consistent viewport size and theme; skip this for backend, CLI, or docs
tasks.

## Keeping the swarm moving

Loop until the goal is verified and complete:

1. Check `bswarm_manage{action: "status"}` and `bswarm_read{since: LAST}`.
2. Judge incoming `[done]` reports and blocker questions; route follow-ups by
   `@name` + `t3_thread_send` for returned `wake_targets`.
3. If authors worked in isolated git worktrees (`isolation: "worktree"`), ensure
   their changes are committed and cleanly merged/cherry-picked before marking
   workers done or killing them. Push to a remote only if the user asks.
4. When the verifier posts `@coordinator [done]` and all acceptance criteria
   pass, post a final unaddressed `[done] <summary>` to the board (so any
   monitor goes dormant) and report the result to the user.

## Things that will bite

- **`kill` is permanent.** A killed worker cannot be revived; replacing it
  requires a fresh `delegate_task` + `bswarm_manage{action: "add"}` under a new
  name (e.g. `parser-2`). Never kill a worker just to pause it—a waiting worker
  costs nothing.
- **Pass your actual `last_read_seq` as `since`.** Never guess the board head;
  track the highest `seq` you have actually read so messages posted while you
  were busy are never skipped.
- **Worktree cleanup.** Always land a worker's branch/commits before deleting
  its worktree or killing the worker.
- **No `@` spam.** Do not post "hello", "acknowledged", or empty status updates
  to the board—every post enters every reader's context.
