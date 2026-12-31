# Changelog

All notable changes to **bridgeSwarm** are documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [0.1.0] - 2026-12-31

### Added

- **Single-Binary Go Orchestration Engine (`CGO_ENABLED=0`)**:
  - Implements the Antigravity-compatible 4-file Swarm protocol (`swarm.json`, `members.json`, `plan.json`, `board.jsonl`) with atomic file locking (`bswarm`).
  - Exposes 5 flat MCP stdio tools (`bswarm_manage`, `bswarm_plan`, `bswarm_post`, `bswarm_read`, `bswarm_wait`) and identical CLI subcommands.
- **Pluggable Cross-Model Drivers**:
  - **`t3` Driver**: Generates T3 Code `delegate_task` / `t3_thread_send` orchestration instructions, reads live thread state from T3 SQLite (`modernc.org/sqlite`, read-only), and supports optional **0-hop direct HTTP wake** via `BSWARM_T3_WAKE_URL` (with silent fallback to `t3_thread_send`).
  - **`cli` Driver**: Auto-spawns standalone CLI agents (`codex`, `claude`, `gemini`) with isolated `git worktree` support and **native session resume** (`claude --resume`, `codex exec resume`, `gemini --resume`) to preserve Prompt Cache across follow-up wakes.
- **Zero-Token Go Control Plane & Speedups**:
  - **Deterministic Stall Detection (`GET /api/swarm/stall`)**: Pure-Go stall analyzer (`unaddressed_result`, `unanswered_mention`, `coordinator_unread`, `idle_swarm`) with restrained cooldown/dedup backoff and optional background watcher (`bswarm board --stall-interval`).
  - **`depends_on` Auto-Unlock**: Queues downstream workers until all dependencies post `[done]`, then unlocks automatically in Go without a Coordinator LLM relay hop.
  - **`pre_verify_cmd` Hook**: Deterministically runs verification commands + `git diff --stat` before waking a verifier and injects `[pre-verify]` into the wake message (fail-open).
  - **Warm Context Snapshot (`context_files`)**: Injects a fair-share, 4KB-capped `[context-snapshot]` (shallow repo tree + key contract excerpts) into worker spawn prompts without bloating `board.jsonl`.
  - **Scoped Context Reads**: `bswarm_read` supports `mentions_only`, `channel`, and `brief_only` filters, cutting context payload by 68%–93%.
- **Restrained Autonomous Self-Healing Guardrails**:
  - **Soft Ownership Feedback (`owned_paths`)**: Non-blocking `git diff` scope check on `[done]`; flags out-of-scope edits via `[ownership-note]` for peer/verifier review without blocking progress.
  - **Autonomous Ping-Pong Loop Escalation**: Detects unproductive alternating `A <-> B` loops (default `>= 5` turns) and automatically copies `@coordinator` with `[loop-hint]` instead of hard-blocking for human approval.
- **Unified Hive Board & Terminal Watcher**:
  - Embedded HTTP web UI (`bswarm board` on `:19388`) with dual-source discovery (`bridgeSwarm` + `Antigravity` native `/swarm`), live mention graph, Overview cards, and `/preload.js` theme/thread bridge.
  - Interactive terminal TUI (`bswarm watch <swarmId>`) with stall badge.
  - Hot-swap local installer (`bswarm install` / `bswarm uninstall`, `scripts/install.sh`, `scripts/install.ps1`).
- **Optional T3 Custom Frontend Package (`@bridgeswarm/t3-frontend`)**:
  - Standalone React components (`SwarmGlyph`, `SwarmLiveStrip`, `SwarmDetailsSection`, `SwarmPanel`, `useSwarmLiveState`) and thin integration guide (`integrations/t3-frontend-patch/`).
- **Reproducible Benchmarks & Documentation**:
  - Added `internal/benchmark/swarm_bench_test.go` (9 micro-benchmark groups + real-world `BoardStats` end-to-end case), `docs/BENCHMARK.md`, interactive `docs/benchmark-report.html`, and SVG/PNG charts.
