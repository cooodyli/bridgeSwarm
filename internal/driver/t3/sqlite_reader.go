package t3

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	_ "modernc.org/sqlite"
)

// ThreadStatus holds live execution state for a T3 thread read from statev2.sqlite.
type ThreadStatus struct {
	Status       string // "working", "waiting", or ""
	Activity     string
	ActivityKind string
	Steps        int
	Provider     string
	Model        string
	UpdatedAt    time.Time
}

// SQLiteReader reads T3 Code thread execution status from statev2.sqlite in strict read-only mode.
type SQLiteReader struct {
	dbPath string

	mu sync.Mutex
	db *sql.DB
}

// DefaultDBPath returns the default T3 statev2.sqlite path.
// Override with T3_STATE_DB environment variable.
func DefaultDBPath() string {
	if env := strings.TrimSpace(os.Getenv("T3_STATE_DB")); env != "" {
		return env
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".t3", "userdata", "statev2.sqlite")
}

// NewSQLiteReader creates a read-only SQLiteReader for the given database path.
// If dbPath is empty, DefaultDBPath() is used.
func NewSQLiteReader(dbPath string) *SQLiteReader {
	if strings.TrimSpace(dbPath) == "" {
		dbPath = DefaultDBPath()
	}
	return &SQLiteReader{dbPath: dbPath}
}

// DBPath returns the configured SQLite database path.
func (r *SQLiteReader) DBPath() string {
	return r.dbPath
}

// Close closes the underlying database handle if open.
func (r *SQLiteReader) Close() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.db == nil {
		return nil
	}
	err := r.db.Close()
	r.db = nil
	return err
}

func (r *SQLiteReader) openReadOnly() (*sql.DB, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.db != nil {
		return r.db, nil
	}
	if r.dbPath == "" {
		return nil, os.ErrNotExist
	}
	if _, err := os.Stat(r.dbPath); err != nil {
		return nil, err
	}

	// Build a pure-Go modernc.org/sqlite read-only URI with busy_timeout=2000ms.
	u := &url.URL{
		Scheme: "file",
		Path:   filepath.ToSlash(r.dbPath),
	}
	q := u.Query()
	q.Set("mode", "ro")
	q.Set("_busy_timeout", "2000")
	q.Set("_pragma", "query_only(1)")
	u.RawQuery = q.Encode()

	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(2)
	db.SetMaxIdleConns(1)
	db.SetConnMaxLifetime(2 * time.Minute)

	r.db = db
	return db, nil
}

// GetThreadStatus returns live working/waiting status, recent tool activity, and step count for threadID.
// Returns (zero, false) if the DB is unavailable or the thread has no recorded state.
func (r *SQLiteReader) GetThreadStatus(ctx context.Context, threadID string) (ThreadStatus, bool) {
	threadID = strings.TrimSpace(threadID)
	if threadID == "" {
		return ThreadStatus{}, false
	}
	db, err := r.openReadOnly()
	if err != nil {
		return ThreadStatus{}, false
	}

	qctx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()

	var result ThreadStatus
	found := false

	// 1. Primary source: orchestration_v2_projection_runs (indexed by (thread_id, ordinal)).
	var runStatus, provider, requestedAt, completedAt, runPayload string
	err = db.QueryRowContext(qctx, `
		SELECT status, COALESCE(provider, ''), COALESCE(requested_at, ''), COALESCE(completed_at, ''), COALESCE(payload_json, '')
		FROM orchestration_v2_projection_runs
		WHERE thread_id = ?
		ORDER BY ordinal DESC
		LIMIT 1
	`, threadID).Scan(&runStatus, &provider, &requestedAt, &completedAt, &runPayload)
	if err == nil {
		found = true
		result.Provider = provider
		result.Model = extractRunModel(provider, runPayload)
		result.Status = mapRunStatus(runStatus)
		if ts := parseTimestamp(completedAt); !ts.IsZero() {
			result.UpdatedAt = ts
		} else if ts := parseTimestamp(requestedAt); !ts.IsZero() {
			result.UpdatedAt = ts
		}
	}

	// 2. Fallback: orchestration_v2_projection_provider_sessions (indexed by thread_id).
	if !found {
		var sessStatus, sessProvider, updatedAt string
		err = db.QueryRowContext(qctx, `
			SELECT status, COALESCE(provider, ''), COALESCE(updated_at, '')
			FROM orchestration_v2_projection_provider_sessions
			WHERE thread_id = ?
			ORDER BY updated_at DESC
			LIMIT 1
		`, threadID).Scan(&sessStatus, &sessProvider, &updatedAt)
		if err == nil {
			found = true
			result.Provider = sessProvider
			result.Status = mapSessionStatus(sessStatus)
			result.UpdatedAt = parseTimestamp(updatedAt)
		}
	}

	if !found {
		return ThreadStatus{}, false
	}

	// 3. Step count from orchestration_v2_projection_turn_items (indexed by thread_id).
	var steps int
	if err := db.QueryRowContext(qctx, `
		SELECT COUNT(*)
		FROM orchestration_v2_projection_turn_items
		WHERE thread_id = ?
		  AND type IN ('command_execution', 'dynamic_tool', 'file_change', 'subagent', 'web_search', 'file_search')
	`, threadID).Scan(&steps); err == nil {
		result.Steps = steps
	}

	// 4. Latest tool/action activity from orchestration_v2_projection_turn_items (indexed by (thread_id, ordinal)).
	var itemType, itemStatus, payloadJSON, itemUpdatedAt string
	if err := db.QueryRowContext(qctx, `
		SELECT type, status, COALESCE(payload_json, ''), COALESCE(updated_at, '')
		FROM orchestration_v2_projection_turn_items
		WHERE thread_id = ?
		  AND type NOT IN ('checkpoint', 'user_message', 'system_notice')
		ORDER BY ordinal DESC
		LIMIT 1
	`, threadID).Scan(&itemType, &itemStatus, &payloadJSON, &itemUpdatedAt); err == nil {
		result.ActivityKind, result.Activity = summarizeTurnItem(itemType, itemStatus, payloadJSON)
		if ts := parseTimestamp(itemUpdatedAt); ts.After(result.UpdatedAt) {
			result.UpdatedAt = ts
		}
	}

	return result, true
}

func mapRunStatus(status string) string {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "running", "queued", "preparing", "starting":
		return "working"
	case "waiting", "completed", "cancelled", "failed", "interrupted", "rolled_back":
		return "waiting"
	default:
		return "waiting"
	}
}

func mapSessionStatus(status string) string {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "running", "working", "starting":
		return "working"
	case "ready", "idle", "waiting", "stopped":
		return "waiting"
	default:
		return "waiting"
	}
}

func summarizeTurnItem(itemType, itemStatus, payloadJSON string) (kind string, activity string) {
	switch itemType {
	case "command_execution":
		kind = "command"
	case "dynamic_tool", "subagent":
		kind = "tool"
	case "file_change", "file_search":
		kind = "file"
	case "reasoning":
		kind = "thinking"
	case "assistant_message":
		kind = "message"
	case "web_search":
		kind = "search"
	default:
		kind = itemType
	}

	var payload map[string]any
	if payloadJSON != "" {
		_ = json.Unmarshal([]byte(payloadJSON), &payload)
	}

	for _, key := range []string{"title", "toolName", "command", "name", "summary"} {
		if v, ok := payload[key].(string); ok {
			v = cleanOneLine(v, 80)
			if v != "" {
				return kind, v
			}
		}
	}

	switch itemType {
	case "command_execution":
		if itemStatus == "running" {
			return kind, "Running command"
		}
		return kind, "Ran command"
	case "dynamic_tool":
		if itemStatus == "running" {
			return kind, "Running tool"
		}
		return kind, "Called tool"
	case "file_change":
		return kind, "Changed files"
	case "file_search":
		return kind, "Searching files"
	case "web_search":
		return kind, "Searching web"
	case "reasoning":
		return kind, "Thinking"
	case "assistant_message":
		if itemStatus == "running" {
			return kind, "Responding"
		}
		return kind, "Replied"
	case "subagent":
		return kind, "Running subagent"
	default:
		return kind, itemType
	}
}

func cleanOneLine(s string, maxLen int) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	s = strings.Join(strings.Fields(s), " ")
	runes := []rune(s)
	if len(runes) > maxLen {
		return string(runes[:maxLen-1]) + "…"
	}
	return s
}

func parseTimestamp(s string) time.Time {
	s = strings.TrimSpace(s)
	if s == "" {
		return time.Time{}
	}
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339, "2006-01-02 15:04:05"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t
		}
	}
	return time.Time{}
}

func extractRunModel(provider, payloadJSON string) string {
	prov := strings.TrimSpace(provider)
	var p struct {
		Model          string `json:"model"`
		ExecutedModel  string `json:"executedModel"`
		ModelSelection *struct {
			InstanceID string `json:"instanceId"`
			Model      string `json:"model"`
		} `json:"modelSelection"`
	}
	if strings.TrimSpace(payloadJSON) != "" {
		_ = json.Unmarshal([]byte(payloadJSON), &p)
	}
	model := strings.TrimSpace(p.Model)
	if model == "" && p.ModelSelection != nil {
		model = strings.TrimSpace(p.ModelSelection.Model)
		if prov == "" {
			prov = strings.TrimSpace(p.ModelSelection.InstanceID)
		}
	}
	if model == "" {
		model = strings.TrimSpace(p.ExecutedModel)
	}
	if model == "" {
		return prov
	}
	if prov != "" && !strings.Contains(model, "/") {
		return prov + "/" + model
	}
	return model
}
