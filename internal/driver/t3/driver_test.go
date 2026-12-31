package t3

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cooodyli/bridgeSwarm/internal/driver"
	_ "modernc.org/sqlite"
)

func TestDriverSpawnAndWake(t *testing.T) {
	t.Setenv(envWakeURL, "")
	t.Setenv(envWakeToken, "")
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

func TestDirectWakeSuccess(t *testing.T) {
	var gotMethod, gotAuth, gotContentType string
	var gotPayload directWakePayload

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotMethod = r.Method
		gotAuth = r.Header.Get("Authorization")
		gotContentType = r.Header.Get("Content-Type")
		if err := json.NewDecoder(r.Body).Decode(&gotPayload); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		w.WriteHeader(http.StatusAccepted)
	}))
	defer srv.Close()

	t.Run("explicit WakeConfig", func(t *testing.T) {
		d := NewDriverWithConfig(
			NewSQLiteReader(filepath.Join(t.TempDir(), "missing.sqlite")),
			WakeConfig{
				URL:        srv.URL,
				Token:      "secret-token-123",
				Timeout:    2 * time.Second,
				HTTPClient: srv.Client(),
			},
		)
		defer d.Close()

		res, err := d.Wake(context.Background(), driver.WakeRequest{
			SwarmID:  "swarm-0hop",
			Name:     "worker-a",
			ThreadID: "thread-001",
			Message:  "@worker-a please review #12",
			Seq:      12,
			Sender:   "author",
		})
		if err != nil {
			t.Fatalf("Wake failed: %v", err)
		}
		if !res.Delivered {
			t.Fatalf("expected Delivered=true, got false")
		}
		if res.Instruction != nil {
			t.Fatalf("expected nil Instruction on 0-hop success, got %#v", res.Instruction)
		}
		if gotMethod != http.MethodPost {
			t.Fatalf("method = %q, want POST", gotMethod)
		}
		if gotAuth != "Bearer secret-token-123" {
			t.Fatalf("Authorization = %q, want Bearer secret-token-123", gotAuth)
		}
		if !strings.HasPrefix(gotContentType, "application/json") {
			t.Fatalf("Content-Type = %q, want application/json", gotContentType)
		}
		if gotPayload.SwarmID != "swarm-0hop" ||
			gotPayload.Name != "worker-a" ||
			gotPayload.ThreadID != "thread-001" ||
			gotPayload.Message != "@worker-a please review #12" ||
			gotPayload.Seq != 12 ||
			gotPayload.Sender != "author" {
			t.Fatalf("unexpected wake payload: %+v", gotPayload)
		}
	})

	t.Run("env vars via NewDriver", func(t *testing.T) {
		t.Setenv(envWakeURL, srv.URL)
		t.Setenv(envWakeToken, "env-token-456")

		d := NewDriver(NewSQLiteReader(filepath.Join(t.TempDir(), "missing.sqlite")))
		defer d.Close()

		res, err := d.Wake(context.Background(), driver.WakeRequest{
			SwarmID:  "swarm-env",
			Name:     "worker-b",
			ThreadID: "thread-002",
			Seq:      19,
			Sender:   "coordinator",
		})
		if err != nil {
			t.Fatalf("Wake failed: %v", err)
		}
		if !res.Delivered || res.Instruction != nil {
			t.Fatalf("expected 0-hop delivery via env vars, got %+v", res)
		}
		if gotAuth != "Bearer env-token-456" {
			t.Fatalf("Authorization = %q, want Bearer env-token-456", gotAuth)
		}
		if !strings.Contains(gotPayload.Message, "seq #19") {
			t.Fatalf("expected default wake message with seq #19, got %q", gotPayload.Message)
		}
	})
}

func TestDirectWakeNon2xxSilentFallback(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "internal error", http.StatusInternalServerError)
	}))
	defer srv.Close()

	d := NewDriverWithConfig(
		NewSQLiteReader(filepath.Join(t.TempDir(), "missing.sqlite")),
		WakeConfig{
			URL:        srv.URL,
			Timeout:    2 * time.Second,
			HTTPClient: srv.Client(),
		},
	)
	defer d.Close()

	res, err := d.Wake(context.Background(), driver.WakeRequest{
		SwarmID:  "swarm-500",
		Name:     "worker-a",
		ThreadID: "thread-500",
		Message:  "@worker-a retry",
		Seq:      3,
		Sender:   "coordinator",
	})
	if err != nil {
		t.Fatalf("expected silent fallback without error, got %v", err)
	}
	if res.Delivered {
		t.Fatalf("expected Delivered=false on 500 fallback")
	}
	if res.Instruction == nil || res.Instruction.Tool != "t3_thread_send" {
		t.Fatalf("expected t3_thread_send fallback instruction, got %#v", res.Instruction)
	}
	if got := res.Instruction.Params["threadId"]; got != "thread-500" {
		t.Fatalf("threadId = %v, want thread-500", got)
	}
	if got := res.Instruction.Params["message"]; got != "@worker-a retry" {
		t.Fatalf("message = %v, want @worker-a retry", got)
	}
}

func TestDirectWakeTimeoutAndUnreachableSilentFallback(t *testing.T) {
	t.Run("timeout falls back silently", func(t *testing.T) {
		unblock := make(chan struct{})
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			<-unblock
			w.WriteHeader(http.StatusOK)
		}))
		defer func() {
			close(unblock)
			srv.Close()
		}()

		d := NewDriverWithConfig(
			NewSQLiteReader(filepath.Join(t.TempDir(), "missing.sqlite")),
			WakeConfig{
				URL:        srv.URL,
				Timeout:    60 * time.Millisecond,
				HTTPClient: srv.Client(),
			},
		)
		defer d.Close()

		res, err := d.Wake(context.Background(), driver.WakeRequest{
			SwarmID:  "swarm-timeout",
			Name:     "worker-slow",
			ThreadID: "thread-slow",
			Seq:      4,
			Sender:   "coordinator",
		})
		if err != nil {
			t.Fatalf("expected silent fallback on timeout, got err=%v", err)
		}
		if res.Delivered || res.Instruction == nil || res.Instruction.Tool != "t3_thread_send" {
			t.Fatalf("expected t3_thread_send fallback instruction, got %+v", res)
		}
	})

	t.Run("unreachable endpoint falls back silently", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusOK)
		}))
		closedURL := srv.URL
		srv.Close()

		d := NewDriverWithConfig(
			NewSQLiteReader(filepath.Join(t.TempDir(), "missing.sqlite")),
			WakeConfig{
				URL:     closedURL,
				Timeout: 500 * time.Millisecond,
			},
		)
		defer d.Close()

		res, err := d.Wake(context.Background(), driver.WakeRequest{
			SwarmID:  "swarm-down",
			Name:     "worker-down",
			ThreadID: "thread-down",
			Seq:      5,
			Sender:   "coordinator",
		})
		if err != nil {
			t.Fatalf("expected silent fallback on unreachable endpoint, got err=%v", err)
		}
		if res.Delivered || res.Instruction == nil || res.Instruction.Tool != "t3_thread_send" {
			t.Fatalf("expected t3_thread_send fallback instruction, got %+v", res)
		}
	})
}

func TestDirectWakeUnconfiguredPreservesInstruction(t *testing.T) {
	d := NewDriverWithConfig(
		NewSQLiteReader(filepath.Join(t.TempDir(), "missing.sqlite")),
		WakeConfig{},
	)
	defer d.Close()

	res, err := d.Wake(context.Background(), driver.WakeRequest{
		SwarmID:  "swarm-plain",
		Name:     "worker-plain",
		ThreadID: "thread-plain",
		Seq:      8,
		Sender:   "coordinator",
	})
	if err != nil {
		t.Fatalf("Wake failed: %v", err)
	}
	if res.Delivered {
		t.Fatalf("expected Delivered=false when WakeURL is empty")
	}
	if res.Instruction == nil || res.Instruction.Tool != "t3_thread_send" {
		t.Fatalf("expected t3_thread_send instruction, got %#v", res.Instruction)
	}
	if got := res.Instruction.Params["threadId"]; got != "thread-plain" {
		t.Fatalf("threadId = %v, want thread-plain", got)
	}
}
