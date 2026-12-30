package t3

import (
	"context"
	"fmt"
	"strings"

	"bridgeswarm/internal/driver"
)

// Driver implements driver.Driver for T3 Code.
// Because T3 Code orchestrates sub-threads via host MCP tools (delegate_task, t3_thread_send),
// Spawn and Wake return structured tool instructions for the coordinator to invoke,
// while Status queries T3's local SQLite state database in read-only mode.
type Driver struct {
	reader *SQLiteReader
}

// NewDriver creates a T3 driver backed by the given SQLiteReader.
// If reader is nil, a default reader pointing at DefaultDBPath() is created.
func NewDriver(reader *SQLiteReader) *Driver {
	if reader == nil {
		reader = NewSQLiteReader("")
	}
	return &Driver{reader: reader}
}

// Reader returns the underlying SQLiteReader.
func (d *Driver) Reader() *SQLiteReader {
	return d.reader
}

// Close releases underlying resources.
func (d *Driver) Close() error {
	if d.reader != nil {
		return d.reader.Close()
	}
	return nil
}

func (d *Driver) Name() string {
	return "t3"
}

// Spawn returns a T3 delegate_task tool instruction configured for cross-model swarm execution.
func (d *Driver) Spawn(_ context.Context, req driver.SpawnRequest) (driver.SpawnResult, error) {
	if strings.TrimSpace(req.Name) == "" {
		return driver.SpawnResult{}, fmt.Errorf("t3 driver: worker name is required")
	}

	isolation := "inherit"
	switch strings.ToLower(strings.TrimSpace(req.Workspace)) {
	case "share", "branch", "worktree":
		isolation = "worktree"
	}

	prompt := buildWorkerPrompt(req)
	params := map[string]any{
		"name":      req.Name,
		"prompt":    prompt,
		"isolation": isolation,
	}
	if req.Provider != "" {
		params["provider"] = req.Provider
	}
	if req.Model != "" {
		params["model"] = req.Model
	}
	if req.RepoDir != "" {
		params["cwd"] = req.RepoDir
	}

	return driver.SpawnResult{
		WorkerID: req.Name,
		ThreadID: req.ThreadID,
		Instruction: &driver.Instruction{
			Tool:   "delegate_task",
			Params: params,
			Note: fmt.Sprintf(
				"Call delegate_task to launch worker @%s, then bind its returned threadId via bswarm_manage(action=\"bind\", swarm_id=%q, name=%q, thread_id=<threadId>).",
				req.Name, req.SwarmID, req.Name,
			),
		},
	}, nil
}

// Wake returns a T3 t3_thread_send tool instruction to wake a worker thread on @mention.
func (d *Driver) Wake(_ context.Context, req driver.WakeRequest) (driver.WakeResult, error) {
	if strings.TrimSpace(req.ThreadID) == "" {
		return driver.WakeResult{}, fmt.Errorf("t3 driver: thread_id is required to wake worker %q", req.Name)
	}

	msg := strings.TrimSpace(req.Message)
	if msg == "" {
		msg = fmt.Sprintf(
			"[bswarm] You were mentioned on swarm %s (seq #%d) by @%s. Call bswarm_read(swarm_id=%q) to inspect new messages and continue.",
			req.SwarmID, req.Seq, req.Sender, req.SwarmID,
		)
	}

	return driver.WakeResult{
		Delivered: false,
		Instruction: &driver.Instruction{
			Tool: "t3_thread_send",
			Params: map[string]any{
				"threadId": req.ThreadID,
				"message":  msg,
			},
			Note: fmt.Sprintf("Call t3_thread_send to wake @%s (%s).", req.Name, req.ThreadID),
		},
	}, nil
}

// Status queries T3's read-only SQLite projection tables for the worker's live state and activity.
func (d *Driver) Status(ctx context.Context, req driver.StatusRequest) (driver.StatusResult, error) {
	if strings.TrimSpace(req.ThreadID) == "" {
		return driver.StatusResult{State: "unknown"}, nil
	}
	if d.reader == nil {
		return driver.StatusResult{State: "unknown"}, nil
	}
	st, ok := d.reader.GetThreadStatus(ctx, req.ThreadID)
	if !ok {
		return driver.StatusResult{State: "unknown"}, nil
	}
	return driver.StatusResult{
		State:        st.Status,
		Activity:     st.Activity,
		ActivityKind: st.ActivityKind,
		Steps:        st.Steps,
		Provider:     st.Provider,
		UpdatedAt:    st.UpdatedAt,
	}, nil
}

// Kill is a no-op at the process level for T3 (threads are managed by T3 Code);
// swarm state marks the member killed via bswarm_manage(action="kill").
func (d *Driver) Kill(_ context.Context, _ driver.KillRequest) error {
	return nil
}

func buildWorkerPrompt(req driver.SpawnRequest) string {
	var b strings.Builder
	fmt.Fprintf(&b, "You are worker @%s in bridgeSwarm (swarm_id=%q).\n", req.Name, req.SwarmID)
	b.WriteString("Use bridgeSwarm MCP tools (bswarm_read, bswarm_post, bswarm_plan, bswarm_wait) or `bswarm` CLI to coordinate on the shared board.\n")
	b.WriteString("When finished, post your final result starting with `[done]` after the @mention (e.g. `@verifier [done] ...` or `@coordinator [done] ...`).\n\n")
	if strings.TrimSpace(req.Brief) != "" {
		b.WriteString("Assignment:\n")
		b.WriteString(req.Brief)
	}
	return b.String()
}
