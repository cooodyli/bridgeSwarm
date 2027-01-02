# Changelog

All notable changes to **bridgeSwarm** are documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [0.1.3] - 2027-01-03

### Added

- **Sidebar Task Tree Preview & Polished `SwarmLiveStrip` in `@bridgeswarm/t3-frontend`** ([`f18c8bc`](https://github.com/cooodyli/bridgeSwarm/commit/f18c8bc)):
  - Added curved tree-connected task preview rows beneath `SwarmDetailsSection` (`Swarm Progress`), showing up to 5 tasks sorted by `Running -> Error -> Waiting -> Done` (aligned with Hive Board's Tasks view) plus a `+ View all (N)` footer.
  - Extracted shared `ProviderStatusBadge` (`ProviderBadge.tsx`) with crisp vector provider icons (anti-aliased Antigravity, OpenAI, Claude, Gemini, CLI) + status dots, bold `@worker` labels, and unified `Running` / `Waiting` / `Done` / `Error` status labels.
  - Upgraded `SwarmLiveStrip` active worker pills to use `ProviderStatusBadge` + bold `@worker` + live activity (up to 3 pills with rounded `+N` overflow badge), and refined idle/done previews with `#seq` + bold agent + `✓ Done` badge.
- **Coordinator Model & Provider Backfill from T3 SQLite** ([`b30db68`](https://github.com/cooodyli/bridgeSwarm/commit/b30db68)):
  - Extended `internal/driver/t3/sqlite_reader.go` (`extractRunModel`) and `internal/board/discovery.go` to read `modelSelection.model` from `orchestration_v2_projection_runs` and backfill `coordinator`'s real provider/model when `members.json` leaves it blank.

### Fixed

- **Hive Board SVG Anti-Aliasing, Quoted Task Keys & Filter Count Alignment** ([`d701f1d`](https://github.com/cooodyli/bridgeSwarm/commit/d701f1d)):
  - Replaced `<mask>` + 11 `<feGaussianBlur>` filters in the Antigravity provider mark (`bees.js`) with pure-vector `<clipPath>` + smooth `<radialGradient>` + `shape-rendering="geometricPrecision"` to eliminate aliasing at 12–16px.
  - Stripped accidental wrapping quotes (`"..."` / `'...'`) from `plan.tasks` keys in `app.js` to prevent phantom duplicate task entries.
  - Aligned numeric counts with text labels in Hive Board Tasks filter pills and section headers (`styles.css`) via inherited font family + `font-variant-numeric: tabular-nums; line-height: 1;`.
- **Support T3 MCP-Launched Colon Swarm IDs in Hive Board Discovery** ([`8fdfad8`](https://github.com/cooodyli/bridgeSwarm/commit/8fdfad8)):
  - Relaxed `safeIDRe` in `internal/board/discovery.go` to allow `:` and `%` (up to 256 chars, while continuing to reject path traversal `..`, `/`, `\`, and leading `.`/`:`), fixing silent discovery/API skips for T3 MCP-launched thread IDs such as `mcp:launch:<hex>` and delegated child thread IDs.
- **Unified Tasks Progress & Live Active Status in `@bridgeswarm/t3-frontend`** ([`5855741`](https://github.com/cooodyli/bridgeSwarm/commit/5855741)):
  - Fixed `classifyMemberState` in `packages/t3-frontend/src/swarmBoard.logic.ts` so stale `wake_mode: "working"` in `members.json` no longer overrides the backend's authoritative live `status: "waiting"` from T3 SQLite.
  - Aligned `SwarmDetailsSection` (`Swarm Progress`), `SwarmLiveStrip`, and `SwarmPanel` 1:1 with Hive Board's `computeTasksData` **Tasks** semantics: use explicit `plan.threads` / `plan.tasks` when defined and only fall back to roster workers when `plan.json` has no explicit tasks.
  - Updated `SwarmPanel.tsx` top switcher badge to display a pulsing emerald dot only when `workingCount > 0`, showing muted `done/total` task progress once idle/completed.

### Changed

- **Unified Hive Board Ticker & Mention Pills with Member Bee Avatars** ([`0429c8e`](https://github.com/cooodyli/bridgeSwarm/commit/0429c8e)):
  - Upgraded the Overview topology ticker sender and recipient badges (plus Board `@mention` pills) to use unified `.to-pill` capsules with each member's pixel-art bee avatar (`Bees.beeSrc`), symmetric vertical centering (`font-family: var(--sw-mono); line-height: 1.35;`), and aligned `#seq` / timestamp / `✓ Done` baseline metrics.
- **Cleaner T3 Board Link Guidance in `skills/bswarm/SKILL.md`** ([`4489add`](https://github.com/cooodyli/bridgeSwarm/commit/4489add)):
  - Removed `preview_open` auto-launch instructions from `skills/bswarm/SKILL.md` to avoid opening a duplicate browser tab alongside the native `@bridgeswarm/t3-frontend` Swarm sidebar, replacing it with an optional live Hive Board URL hint (`http://127.0.0.1:19388/?conversationId=<swarm_id>`) for non-T3 or standard T3 users.

## [0.1.2] - 2027-01-01

### Added

- **Lightweight Non-Blocking Release Update Checker** ([`327a1e0`](https://github.com/cooodyli/bridgeSwarm/commit/327a1e0)):
  - Added pure-stdlib `internal/update` package with 24-hour atomic cache (`~/.bridgeswarm/update-check.json`), 2s HTTP timeout against GitHub Releases, `BSWARM_NO_UPDATE_CHECK=1` opt-out, and safe no-op handling for `dev` and `-dirty` builds.
  - Wired `bswarm version` (cache-only instant hint) and `bswarm version --check` (forced refresh with one-line `pip` / `install.sh` upgrade hint), keeping `mcp`/`post`/`read`/`wait`/`manage` hot paths 100% network-free.
  - Exposed `GET /api/update` (with `?refresh=1`) on the Hive Board HTTP server.

### Fixed

- **Self-Mention Filtering & Worker `[done]` Auto-Parking** ([`96d7ee8`](https://github.com/cooodyli/bridgeSwarm/commit/96d7ee8)):
  - Automatically strips the author's own name (case-insensitively) from persisted `mentions`, `ComputeMentionEdges`, and `ResolveWakeTargets` so instructions like `"reply to @coordinator [done]"` never create self-loops or spurious self-wakes.
  - Automatically transitions non-coordinator, non-killed, non-queued workers to `wake_mode: "waiting"` (with `wait_since = seq`) upon posting `[done]`, keeping `members.json` and Hive Board state accurate without requiring an extra `bswarm_wait` call.

### Changed

- **Coordinator Skill Speedup Guidance & T3 Sidebar Auto-Open** ([`a78fe30`](https://github.com/cooodyli/bridgeSwarm/commit/a78fe30), [`4ae8d10`](https://github.com/cooodyli/bridgeSwarm/commit/4ae8d10)):
  - Updated `skills/bswarm/SKILL.md` with a concise default multi-worker pattern (`owned_paths` + `context_files` for authors; `depends_on` + `pre_verify_cmd` for verifiers), documented engine auto-hygiene behavior, and instructed coordinators in T3 Code to proactively open the right-hand Swarm sidebar via `preview_open` on `/bswarm` start.
  - Added `autoOpenedSwarmIdRef` auto-open hook to `integrations/t3-frontend-patch/mount-bridgeswarm.patch` so custom T3 frontends automatically open the native Swarm sidebar when a swarm becomes active.

## [0.1.1] - 2026-12-31

### Added

- **Single-Binary Go Orchestration Engine (`CGO_ENABLED=0`)**:
  - Implements the Antigravity-compatible 4-file Swarm protocol (`swarm.json`, `members.json`, `plan.json`, `board.jsonl`) with atomic file locking (`bswarm`) and fixed `ComputeProgress` done detection ([`5d2c762`](https://github.com/cooodyli/bridgeSwarm/commit/5d2c762)).
  - Exposes 5 flat MCP stdio tools (`bswarm_manage`, `bswarm_plan`, `bswarm_post`, `bswarm_read`, `bswarm_wait`) and identical CLI subcommands.
- **Pluggable Cross-Model Drivers** ([`424d023`](https://github.com/cooodyli/bridgeSwarm/commit/424d023), [`ffb489c`](https://github.com/cooodyli/bridgeSwarm/commit/ffb489c)):
  - **`t3` Driver**: Generates T3 Code `delegate_task` / `t3_thread_send` orchestration instructions, reads live thread state from T3 SQLite (`modernc.org/sqlite`, read-only), and supports optional **0-hop direct HTTP wake** via `BSWARM_T3_WAKE_URL` (with silent fallback to `t3_thread_send`).
  - **`cli` Driver**: Auto-spawns standalone CLI agents (`codex`, `claude`, `gemini`) with isolated `git worktree` support and **native session resume** (`claude --resume`, `codex exec resume`, `gemini --resume`) to preserve Prompt Cache across follow-up wakes.
- **Zero-Token Go Control Plane & Speedups** ([`424d023`](https://github.com/cooodyli/bridgeSwarm/commit/424d023), [`ffb489c`](https://github.com/cooodyli/bridgeSwarm/commit/ffb489c)):
  - **Deterministic Stall Detection (`GET /api/swarm/stall`)**: Pure-Go stall analyzer (`unaddressed_result`, `unanswered_mention`, `coordinator_unread`, `idle_swarm`) with restrained cooldown/dedup backoff and optional background watcher (`bswarm board --stall-interval`).
  - **`depends_on` Auto-Unlock**: Queues downstream workers until all dependencies post `[done]`, then unlocks automatically in Go (`~23ms`) without a Coordinator LLM relay hop.
  - **`pre_verify_cmd` Hook**: Deterministically runs verification commands + `git diff --stat` before waking a verifier and injects `[pre-verify]` into the wake message (fail-open).
  - **Warm Context Snapshot (`context_files`)**: Injects a fair-share, 4KB-capped `[context-snapshot]` (shallow repo tree + key contract excerpts) into worker spawn prompts without bloating `board.jsonl`.
  - **Scoped Context Reads**: `bswarm_read` supports `mentions_only`, `channel`, and `brief_only` filters, cutting context payload by 68%–93%.
- **Restrained Autonomous Self-Healing Guardrails** ([`424d023`](https://github.com/cooodyli/bridgeSwarm/commit/424d023), [`ffb489c`](https://github.com/cooodyli/bridgeSwarm/commit/ffb489c)):
  - **Soft Ownership Feedback (`owned_paths`)**: Non-blocking `git diff` scope check on `[done]`; flags out-of-scope edits via `[ownership-note]` for peer/verifier review without blocking progress.
  - **Autonomous Ping-Pong Loop Escalation**: Detects unproductive alternating `A <-> B` loops (default `>= 5` turns) and automatically copies `@coordinator` with `[loop-hint]` instead of hard-blocking for human approval.
- **Unified Hive Board Web UI (`bswarm board`)**:
  - 100% clean-room MIT rewrite of the 5-tab Web Board UI (`Overview`, `Tasks`, `Board`, `Members`, `Raw`) and original 22×18 pixel chibi-bee engine with double wings, forehead antennae, and authentic provider vector icons ([`939559b`](https://github.com/cooodyli/bridgeSwarm/commit/939559b), [`9caf714`](https://github.com/cooodyli/bridgeSwarm/commit/9caf714), [`76a5960`](https://github.com/cooodyli/bridgeSwarm/commit/76a5960), [`9188c70`](https://github.com/cooodyli/bridgeSwarm/commit/9188c70), [`7c8543a`](https://github.com/cooodyli/bridgeSwarm/commit/7c8543a), [`eaaa995`](https://github.com/cooodyli/bridgeSwarm/commit/eaaa995)).
  - Razor-sharp CSS-zoom 360° topology with **Live Auto-Follow Camera** (smooth cubic ease-out zoom/pan framing active working nodes in larger swarms and zooming back out when done), smooth node-click focus, mirror-symmetrical 28px Replay/Live transport toolbar, Overview Running-tasks spotlight card, and portal swarm switcher ([`fc16101`](https://github.com/cooodyli/bridgeSwarm/commit/fc16101), [`034b284`](https://github.com/cooodyli/bridgeSwarm/commit/034b284), [`7eebff0`](https://github.com/cooodyli/bridgeSwarm/commit/7eebff0), [`f9630c0`](https://github.com/cooodyli/bridgeSwarm/commit/f9630c0), [`f8b17f2`](https://github.com/cooodyli/bridgeSwarm/commit/f8b17f2), [`ffb489c`](https://github.com/cooodyli/bridgeSwarm/commit/ffb489c)).
- **Interactive Terminal TUI (`bswarm watch`)**:
  - Bubble Tea + Lip Gloss 5-tab TUI with Braille 360° topology, mouse support, viewport-pinned header/footer, cached zero-lag scrolling, Board search/filter/latest toolbar, clickable 4-file Raw sub-tabs, Export, Open Dir, and `BRIDGE SWARM` telemetry banner ([`b8b26b7`](https://github.com/cooodyli/bridgeSwarm/commit/b8b26b7), [`b1b3648`](https://github.com/cooodyli/bridgeSwarm/commit/b1b3648), [`ba295a8`](https://github.com/cooodyli/bridgeSwarm/commit/ba295a8), [`63db575`](https://github.com/cooodyli/bridgeSwarm/commit/63db575), [`97bc43d`](https://github.com/cooodyli/bridgeSwarm/commit/97bc43d), [`7355343`](https://github.com/cooodyli/bridgeSwarm/commit/7355343), [`c9786f7`](https://github.com/cooodyli/bridgeSwarm/commit/c9786f7), [`1bf63de`](https://github.com/cooodyli/bridgeSwarm/commit/1bf63de)).
- **Optional T3 Custom Frontend Package (`@bridgeswarm/t3-frontend`)**:
  - Standalone zero-dependency React components (`SwarmGlyph` 22×18 animated queen-bee, `SwarmLiveStrip`, `SwarmDetailsSection`, `SwarmPanel` with pure-English UI & custom theme-matched session switcher dropdown, `useSwarmLiveState`) and thin mounting patch (`integrations/t3-frontend-patch/`) ([`617f380`](https://github.com/cooodyli/bridgeSwarm/commit/617f380), [`38988c2`](https://github.com/cooodyli/bridgeSwarm/commit/38988c2), [`8606c14`](https://github.com/cooodyli/bridgeSwarm/commit/8606c14), [`2b6bf14`](https://github.com/cooodyli/bridgeSwarm/commit/2b6bf14), [`ffb489c`](https://github.com/cooodyli/bridgeSwarm/commit/ffb489c)).
- **Release Tooling, CI, Benchmarks & Documentation**:
  - Cross-platform release packaging (`scripts/install.sh`, `scripts/install.ps1`, `scripts/package_release.sh`, PEP 427 `scripts/build_wheels.py` with automatic GitHub raw/blob URL rewriting for PyPI README rendering), GitHub Actions CI (`ci.yml`), and Node 24 Release + PyPI OIDC Trusted Publishing (`release.yml`) ([`131a3f6`](https://github.com/cooodyli/bridgeSwarm/commit/131a3f6), [`ffb489c`](https://github.com/cooodyli/bridgeSwarm/commit/ffb489c), [`1fd92d0`](https://github.com/cooodyli/bridgeSwarm/commit/1fd92d0), [`2bfc70d`](https://github.com/cooodyli/bridgeSwarm/commit/2bfc70d)).
  - Reproducible benchmark suite (`internal/benchmark/swarm_bench_test.go`), `docs/BENCHMARK.md`, interactive `docs/benchmark-report.html`, bilingual READMEs (`README.md`, `README.zh.md`), pixel-art brand assets, and live topology demo GIF ([`ffb489c`](https://github.com/cooodyli/bridgeSwarm/commit/ffb489c), [`9eb4410`](https://github.com/cooodyli/bridgeSwarm/commit/9eb4410)).

[0.1.3]: https://github.com/cooodyli/bridgeSwarm/releases/tag/v0.1.3
[0.1.2]: https://github.com/cooodyli/bridgeSwarm/releases/tag/v0.1.2
[0.1.1]: https://github.com/cooodyli/bridgeSwarm/releases/tag/v0.1.1
