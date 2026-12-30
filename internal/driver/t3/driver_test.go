package t3

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"

	"bridgeswarm/internal/driver"
	_ "modernc.org/sqlite"
)

func TestDriverSpawnAndWake(t *testing.T) {
	d := NewDriver(NewSQLiteReader(filepath.Join(t.TempDir(), "missing.sqlite")))
	defer d.Close()

	if d.Name() != "t3" {
		t.Fatalf("expected name t3, got %q", d.Name())
	}

	spawnRes, err := d.Spawn(context.Background(), driver.SpawnRequest{
		SwarmID:   "swarm-1",
		Name:      "backend",
		Provider:  "codex",
		Model:     "gpt-5.4",
		Brief:     "Implement API",
		Workspace: "share",
		RepoDir:   "/tmp/repo",
	})
	if err != nil {
		t.Fatalf("Spawn failed: %v", err)
	}
	if spawnRes.Instruction == nil || spawnRes.Instruction.Tool != "delegate_task" {
		t.Fatalf("expected delegate_task instruction, got %#v", spawnRes.Instruction)
	}
	if got := spawnRes.Instruction.Params["isolation"]; got != "worktree" {
		t.Fatalf("expected isolation=worktree, got %v", got)
	}
	if got := spawnRes.Instruction.Params["provider"]; got != "codex" {
		t.Fatalf("expected provider=codex, got %v", got)
	}

	wakeRes, err := d.Wake(context.Background(), driver.WakeRequest{
		SwarmID:  "swarm-1",
		Name:     "backend",
		ThreadID: "thread-abc",
		Seq:      7,
		Sender:   "coordinator",
	})
	if err != nil {
		t.Fatalf("Wake failed: %v", err)
	}
	if wakeRes.Instruction == nil || wakeRes.Instruction.Tool != "t3_thread_send" {
		t.Fatalf("expected t3_thread_send instruction, got %#v", wakeRes.Instruction)
	}
	if got := wakeRes.Instruction.Params["threadId"]; got != "thread-abc" {
		t.Fatalf("expected threadId=thread-abc, got %v", got)
	}
}

func TestSQLiteReaderStatusAndActivity(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "statev2.sqlite")
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer db.Close()

	schema := `
	CREATE TABLE orchestration_v2_projection_runs (
		run_id TEXT PRIMARY KEY,
		thread_id TEXT NOT NULL,
		ordinal INTEGER NOT NULL,
		provider TEXT NOT NULL,
		status TEXT NOT NULL,
		requested_at TEXT NOT NULL,
		completed_at TEXT,
		payload_json TEXT NOT NULL
	);
	CREATE TABLE orchestration_v2_projection_provider_sessions (
		provider_session_id TEXT PRIMARY KEY,
		thread_id TEXT,
		provider TEXT NOT NULL,
		status TEXT NOT NULL,
		model TEXT,
		updated_at TEXT NOT NULL,
		payload_json TEXT NOT NULL
	);
	CREATE TABLE orchestration_v2_projection_turn_items (
		turn_item_id TEXT PRIMARY KEY,
		thread_id TEXT NOT NULL,
		ordinal INTEGER NOT NULL,
		type TEXT NOT NULL,
		status TEXT NOT NULL,
		updated_at TEXT NOT NULL,
		payload_json TEXT NOT NULL
	);
	`
	if _, err := db.Exec(schema); err != nil {
		t.Fatalf("create schema: %v", err)
	}

	_, err = db.Exec(`
		INSERT INTO orchestration_v2_projection_runs VALUES
			('r1', 'th-working', 1, 'codex', 'completed', '2026-12-30T10:00:00Z', '2026-12-30T10:01:00Z', '{}'),
			('r2', 'th-working', 2, 'codex', 'running',   '2026-12-30T10:02:00Z', NULL, '{}'),
			('r3', 'th-idle',    1, 'claude', 'completed', '2026-12-30T09:00:00Z', '2026-12-30T09:05:00Z', '{}');

		INSERT INTO orchestration_v2_projection_provider_sessions VALUES
			('s1', 'th-sess-only', 'antigravity', 'ready', 'gemini-3', '2026-12-30T10:03:00Z', '{}');

		INSERT INTO orchestration_v2_projection_turn_items VALUES
			('ti1', 'th-working', 1, 'command_execution', 'completed', '2026-12-30T10:02:10Z', '{"title":"go test ./..."}'),
			('ti2', 'th-working', 2, 'dynamic_tool',      'running',   '2026-12-30T10:02:20Z', '{"toolName":"bswarm_post"}'),
			('ti3', 'th-idle',    1, 'file_change',       'completed', '2026-12-30T09:04:00Z', '{"title":"Edited main.go"}');
	`)
	if err != nil {
		t.Fatalf("seed rows: %v", err)
	}
	_ = db.Close()

	reader := NewSQLiteReader(dbPath)
	defer reader.Close()
	d := NewDriver(reader)

	st, err := d.Status(context.Background(), driver.StatusRequest{ThreadID: "th-working"})
	if err != nil {
		t.Fatalf("Status(th-working): %v", err)
	}
	if st.State != "working" {
		t.Fatalf("expected working, got %q", st.State)
	}
	if st.Activity != "bswarm_post" || st.ActivityKind != "tool" {
		t.Fatalf("unexpected activity: kind=%q activity=%q", st.ActivityKind, st.Activity)
	}
	if st.Steps != 2 {
		t.Fatalf("expected 2 steps, got %d", st.Steps)
	}

	stIdle, err := d.Status(context.Background(), driver.StatusRequest{ThreadID: "th-idle"})
	if err != nil {
		t.Fatalf("Status(th-idle): %v", err)
	}
	if stIdle.State != "waiting" {
		t.Fatalf("expected waiting, got %q", stIdle.State)
	}
	if stIdle.Activity != "Edited main.go" || stIdle.ActivityKind != "file" {
		t.Fatalf("unexpected idle activity: kind=%q activity=%q", stIdle.ActivityKind, stIdle.Activity)
	}

	stSess, ok := reader.GetThreadStatus(context.Background(), "th-sess-only")
	if !ok || stSess.Status != "waiting" {
		t.Fatalf("expected session fallback waiting, got ok=%v status=%q", ok, stSess.Status)
	}

	if _, ok := reader.GetThreadStatus(context.Background(), "non-existent"); ok {
		t.Fatalf("expected false for unknown thread")
	}
}
