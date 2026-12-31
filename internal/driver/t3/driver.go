package t3

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/cooodyli/bridgeSwarm/internal/driver"
)

const (
	// DefaultWakeTimeout bounds 0-hop HTTP wake requests before silently falling back
	// to returning a host t3_thread_send instruction.
	DefaultWakeTimeout = 5 * time.Second

	envWakeURL   = "BSWARM_T3_WAKE_URL"
	envWakeToken = "BSWARM_T3_WAKE_TOKEN"
)

// WakeConfig configures optional 0-hop direct HTTP wake delivery for T3 threads.
// When URL is empty, or if a direct wake request fails, times out, or returns a
// non-2xx status code, Driver.Wake silently falls back to returning a
// t3_thread_send tool instruction.
type WakeConfig struct {
	URL        string
	Token      string
	Timeout    time.Duration
	HTTPClient *http.Client
}

type directWakePayload struct {
	SwarmID  string `json:"swarm_id"`
	Name     string `json:"name"`
	ThreadID string `json:"thread_id"`
	Message  string `json:"message"`
	Seq      int    `json:"seq"`
	Sender   string `json:"sender"`
}

// Driver implements driver.Driver for T3 Code.
// Because T3 Code orchestrates sub-threads via host MCP tools (delegate_task, t3_thread_send),
// Spawn and Wake return structured tool instructions for the coordinator to invoke
// (with optional 0-hop HTTP direct wake when BSWARM_T3_WAKE_URL / WakeConfig.URL is configured),
// while Status queries T3's local SQLite state database in read-only mode.
type Driver struct {
	reader  *SQLiteReader
	wakeCfg WakeConfig
}

// NewDriver creates a T3 driver backed by the given SQLiteReader.
// If reader is nil, a default reader pointing at DefaultDBPath() is created.
// Optional 0-hop wake settings are read from BSWARM_T3_WAKE_URL and BSWARM_T3_WAKE_TOKEN.
func NewDriver(reader *SQLiteReader) *Driver {
	return NewDriverWithConfig(reader, WakeConfig{
		URL:   strings.TrimSpace(os.Getenv(envWakeURL)),
		Token: strings.TrimSpace(os.Getenv(envWakeToken)),
	})
}

// NewDriverWithConfig creates a T3 driver with explicit WakeConfig.
// If reader is nil, a default reader pointing at DefaultDBPath() is created.
// If cfg.Timeout <= 0, DefaultWakeTimeout (5s) is used.
func NewDriverWithConfig(reader *SQLiteReader, cfg WakeConfig) *Driver {
	if reader == nil {
		reader = NewSQLiteReader("")
	}
	cfg.URL = strings.TrimSpace(cfg.URL)
	cfg.Token = strings.TrimSpace(cfg.Token)
	if cfg.Timeout <= 0 {
		cfg.Timeout = DefaultWakeTimeout
	}
	return &Driver{
		reader:  reader,
		wakeCfg: cfg,
	}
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

// Wake delivers a wake to a T3 worker thread on @mention.
// When WakeConfig.URL (or BSWARM_T3_WAKE_URL) is configured, Wake attempts a 0-hop
// HTTP POST directly to the T3 wake endpoint and returns Delivered=true on 2xx.
// If unconfigured or if the HTTP call fails / times out / returns non-2xx, Wake
// silently falls back to returning a t3_thread_send tool instruction.
func (d *Driver) Wake(ctx context.Context, req driver.WakeRequest) (driver.WakeResult, error) {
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

	if d.wakeCfg.URL != "" && d.sendDirectWake(ctx, req, msg) {
		return driver.WakeResult{
			Delivered: true,
			SessionID: req.SessionID,
		}, nil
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

func (d *Driver) sendDirectWake(ctx context.Context, req driver.WakeRequest, msg string) bool {
	body, err := json.Marshal(directWakePayload{
		SwarmID:  req.SwarmID,
		Name:     req.Name,
		ThreadID: req.ThreadID,
		Message:  msg,
		Seq:      req.Seq,
		Sender:   req.Sender,
	})
	if err != nil {
		return false
	}

	if ctx == nil {
		ctx = context.Background()
	}
	timeout := d.wakeCfg.Timeout
	if timeout <= 0 {
		timeout = DefaultWakeTimeout
	}
	wakeCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	httpReq, err := http.NewRequestWithContext(wakeCtx, http.MethodPost, d.wakeCfg.URL, bytes.NewReader(body))
	if err != nil {
		return false
	}
	httpReq.Header.Set("Content-Type", "application/json")
	if d.wakeCfg.Token != "" {
		httpReq.Header.Set("Authorization", "Bearer "+d.wakeCfg.Token)
	}

	client := d.wakeCfg.HTTPClient
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(httpReq)
	if err != nil {
		return false
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	_ = resp.Body.Close()

	return resp.StatusCode >= 200 && resp.StatusCode < 300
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
