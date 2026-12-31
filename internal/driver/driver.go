package driver

import (
	"context"
	"time"
)

// Driver abstracts how bridgeSwarm spawns, wakes, inspects, and kills worker agents.
// Implementations include:
//   - t3:  generates T3 Code delegate_task / t3_thread_send orchestration instructions
//          and reads live worker status from ~/.t3/userdata/statev2.sqlite.
//   - cli: spawns standalone CLI agents (codex / claude / gemini) with isolated git worktrees.
type Driver interface {
	Name() string
	Spawn(ctx context.Context, req SpawnRequest) (SpawnResult, error)
	Wake(ctx context.Context, req WakeRequest) (WakeResult, error)
	Status(ctx context.Context, req StatusRequest) (StatusResult, error)
	Kill(ctx context.Context, req KillRequest) error
}

// SpawnRequest describes a new worker to spawn.
type SpawnRequest struct {
	SwarmID   string
	Name      string
	Model     string
	Provider  string // e.g. "codex", "claude", "gemini", "antigravity"
	Brief     string
	Workspace string // "inherit", "share" (git worktree), or "branch"
	RepoDir   string // repository root for worktree creation
	Branch    string // optional branch name override
	ThreadID  string // optional existing thread ID
}

// SpawnResult describes the outcome of spawning a worker.
type SpawnResult struct {
	WorkerID     string         `json:"worker_id,omitempty"`
	ThreadID     string         `json:"thread_id,omitempty"`
	SessionID    string         `json:"session_id,omitempty"`
	PID          int            `json:"pid,omitempty"`
	WorktreePath string         `json:"worktree_path,omitempty"`
	Branch       string         `json:"branch,omitempty"`
	LogPath      string         `json:"log_path,omitempty"`
	Instruction  *Instruction   `json:"instruction,omitempty"`
	Metadata     map[string]any `json:"metadata,omitempty"`
}

// WakeRequest describes a message or nudge to deliver to a worker.
type WakeRequest struct {
	SwarmID   string
	Name      string
	ThreadID  string
	SessionID string
	Message   string
	Seq       int
	Sender    string
}

// WakeResult describes how the wake was delivered (or the tool instruction to run).
type WakeResult struct {
	Delivered   bool         `json:"delivered"`
	SessionID   string       `json:"session_id,omitempty"`
	Instruction *Instruction `json:"instruction,omitempty"`
}

// StatusRequest asks for live runtime status of a worker.
type StatusRequest struct {
	SwarmID  string
	Name     string
	ThreadID string
	PID      int
}

// StatusResult reports live worker execution state.
type StatusResult struct {
	State        string    `json:"state"` // "working", "waiting", "stopped", "killed", "unknown"
	Activity     string    `json:"activity,omitempty"`
	ActivityKind string    `json:"activity_kind,omitempty"`
	Steps        int       `json:"steps,omitempty"`
	Provider     string    `json:"provider,omitempty"`
	UpdatedAt    time.Time `json:"updated_at,omitempty"`
}

// KillRequest asks to terminate a worker and optionally clean up its workspace.
type KillRequest struct {
	SwarmID      string
	Name         string
	ThreadID     string
	PID          int
	WorktreePath string
	RepoDir      string
	Branch       string
	DeleteBranch bool
}

// Instruction represents a host-mediated tool call (e.g. T3 delegate_task / t3_thread_send)
// that an orchestrator agent should execute when the driver cannot invoke the host runtime directly.
type Instruction struct {
	Tool   string         `json:"tool"`
	Params map[string]any `json:"params"`
	Note   string         `json:"note,omitempty"`
}
