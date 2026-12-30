package board

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type stubLiveStatus struct {
	statuses map[string]MemberLiveStatus
}

func (s *stubLiveStatus) GetMemberStatus(_ context.Context, threadID string) (MemberLiveStatus, bool) {
	st, ok := s.statuses[threadID]
	return st, ok
}

func writeTestSwarm(t *testing.T, root, id, title, membersJSON, boardJSONL, planJSON string) string {
	t.Helper()
	dir := filepath.Join(root, id, ".system_generated", "swarm")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", dir, err)
	}
	if err := os.WriteFile(filepath.Join(dir, "swarm.json"), []byte(`{"version":1,"backend":"file","swarm_id":"`+id+`","created_at":"2026-12-30T15:00:00Z"}`), 0o644); err != nil {
		t.Fatalf("write swarm.json: %v", err)
	}
	if membersJSON == "" {
		membersJSON = `{"title":"` + title + `","members":{"coordinator":{"conversation_id":"` + id + `","role":"coordinator","model":"gpt-5.4","wake_mode":"working"}}}`
	}
	if err := os.WriteFile(filepath.Join(dir, "members.json"), []byte(membersJSON), 0o644); err != nil {
		t.Fatalf("write members.json: %v", err)
	}
	if boardJSONL != "" {
		if err := os.WriteFile(filepath.Join(dir, "board.jsonl"), []byte(boardJSONL), 0o644); err != nil {
			t.Fatalf("write board.jsonl: %v", err)
		}
	}
	if planJSON != "" {
		if err := os.WriteFile(filepath.Join(dir, "plan.json"), []byte(planJSON), 0o644); err != nil {
			t.Fatalf("write plan.json: %v", err)
		}
	}
	return dir
}

func TestHealthAndCORS(t *testing.T) {
	srv := NewServer(Config{
		BridgeSwarmRoot: t.TempDir(),
		AGYBrainRoots:   []string{},
	})
	h := srv.Handler()

	// OPTIONS preflight
	optReq := httptest.NewRequest(http.MethodOptions, "/api/swarms", nil)
	optRec := httptest.NewRecorder()
	h.ServeHTTP(optRec, optReq)
	if optRec.Code != http.StatusNoContent {
		t.Fatalf("OPTIONS status = %d, want 204", optRec.Code)
	}
	if got := optRec.Header().Get("Access-Control-Allow-Origin"); got != "*" {
		t.Fatalf("CORS header = %q, want *", got)
	}

	// GET /health
	req := httptest.NewRequest(http.MethodGet, "/health", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("/health status = %d, want 200", rec.Code)
	}
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("unmarshal /health: %v", err)
	}
	if body["ok"] != true {
		t.Fatalf("/health body = %v, want ok=true", body)
	}
}

func TestDualSourceDiscoveryAndSwarmsEndpoint(t *testing.T) {
	bridgeRoot := t.TempDir()
	agyRoot := t.TempDir()

	writeTestSwarm(t, bridgeRoot, "thread-bswarm-1", "BridgeSwarm Build",
		`{"title":"BridgeSwarm Build","members":{"coordinator":{"t3_thread_id":"thread-bswarm-1","role":"coordinator","model":"claude-sonnet"},"worker-a":{"t3_thread_id":"thread-worker-a","role":"worker","model":"codex-5.4","wake_mode":"working"},"worker-b":{"t3_thread_id":"thread-worker-b","role":"worker","model":"gemini-2.5","killed":true}}}`,
		`{"seq":1,"agent":"coordinator","text":"@worker-a build core","time":"2026-12-30 15:01:00"}`+"\n",
		`{"goal":{"title":"Ship bridgeSwarm","line":"Unified Hive Board"}}`,
	)

	writeTestSwarm(t, agyRoot, "11111111-2222-3333-4444-555555555555", "Native AGY Swarm",
		`{"title":"Native AGY Swarm","members":{"coordinator":{"conversation_id":"11111111-2222-3333-4444-555555555555","role":"coordinator","model":"gemini-3-pro"},"researcher":{"conversation_id":"aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee","role":"worker","model":"gemini-3-pro","wake_mode":"mentions"}}}`,
		`{"seq":1,"agent":"coordinator","text":"@researcher inspect docs","time":"2026-12-30 15:00:00"}`+"\n",
		"",
	)

	srv := NewServer(Config{
		BridgeSwarmRoot: bridgeRoot,
		AGYBrainRoots:   []string{agyRoot},
	})
	h := srv.Handler()

	req := httptest.NewRequest(http.MethodGet, "/api/swarms", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("/api/swarms status = %d, want 200", rec.Code)
	}

	var resp struct {
		Swarms []SwarmListItem `json:"swarms"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal /api/swarms: %v", err)
	}
	if len(resp.Swarms) != 2 {
		t.Fatalf("got %d swarms, want 2: %+v", len(resp.Swarms), resp.Swarms)
	}

	byID := map[string]SwarmListItem{}
	for _, item := range resp.Swarms {
		byID[item.SwarmID] = item
	}
	bs, ok := byID["thread-bswarm-1"]
	if !ok || bs.Source != SourceBridgeSwarm {
		t.Fatalf("missing or wrong source for bridgeSwarm: %+v", bs)
	}
	if bs.WorkerCount != 2 || bs.ActiveWorkers != 1 || bs.KilledWorkers != 1 {
		t.Fatalf("unexpected bridgeSwarm worker counts: %+v", bs)
	}
	agy, ok := byID["11111111-2222-3333-4444-555555555555"]
	if !ok || agy.Source != SourceAGY {
		t.Fatalf("missing or wrong source for agy: %+v", agy)
	}
	if agy.WorkerCount != 1 || agy.ActiveWorkers != 1 {
		t.Fatalf("unexpected agy worker counts: %+v", agy)
	}
}

func TestSwarmSnapshotLiveStatusAndETag(t *testing.T) {
	bridgeRoot := t.TempDir()
	writeTestSwarm(t, bridgeRoot, "thread-root-99", "Cross-Model Swarm",
		`{"title":"Cross-Model Swarm","members":{"coordinator":{"t3_thread_id":"thread-root-99","role":"coordinator","model":"claude-opus","wake_mode":"working"},"core":{"t3_thread_id":"thread-core-1","role":"worker","model":"gpt-5.4","wake_mode":"mentions","last_read_seq":1}}}`,
		`{"seq":1,"agent":"coordinator","text":"@core implement store","time":"2026-12-30 15:01:00"}`+"\n"+
			`{"seq":2,"agent":"core","text":"@coordinator [done] store landed","time":"2026-12-30 15:02:00"}`+"\n",
		`{"goal":{"title":"Build engine"}}`,
	)

	live := &stubLiveStatus{
		statuses: map[string]MemberLiveStatus{
			"thread-core-1": {
				Status:       "working",
				Activity:     "Running go test ./internal/swarm/...",
				ActivityKind: "tool",
				Steps:        14,
			},
		},
	}

	srv := NewServer(Config{
		BridgeSwarmRoot: bridgeRoot,
		AGYBrainRoots:   []string{},
		LiveStatus:      live,
	})
	h := srv.Handler()

	// Resolve by worker's t3_thread_id as well as coordinator's swarmId.
	req := httptest.NewRequest(http.MethodGet, "/api/swarm?conversationId=thread-core-1", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("/api/swarm status = %d, want 200", rec.Code)
	}

	var snap SwarmSnapshot
	if err := json.Unmarshal(rec.Body.Bytes(), &snap); err != nil {
		t.Fatalf("unmarshal /api/swarm: %v", err)
	}
	if snap.Swarm != "thread-root-99" {
		t.Fatalf("snap.Swarm = %q, want thread-root-99", snap.Swarm)
	}
	if snap.Member == nil || *snap.Member != "core" {
		t.Fatalf("snap.Member = %v, want core", snap.Member)
	}
	if snap.Head != 2 || len(snap.Messages) != 2 {
		t.Fatalf("head=%d len(messages)=%d, want 2/2", snap.Head, len(snap.Messages))
	}
	if len(snap.Edges) != 2 {
		t.Fatalf("len(edges) = %d, want 2: %+v", len(snap.Edges), snap.Edges)
	}
	if snap.Raw == nil || snap.Raw.Members == "" || snap.Raw.Board == "" {
		t.Fatalf("expected raw files included by default")
	}

	var coreMember *MemberSnapshot
	for i := range snap.Members {
		if snap.Members[i].Name == "core" {
			coreMember = &snap.Members[i]
		}
	}
	if coreMember == nil {
		t.Fatalf("core member not found")
	}
	if coreMember.Status != "working" || coreMember.Activity != "Running go test ./internal/swarm/..." || coreMember.Steps != 14 {
		t.Fatalf("LiveStatusProvider not merged: %+v", coreMember)
	}
	if coreMember.ConversationID != "thread-core-1" {
		t.Fatalf("expected conversation_id populated from t3_thread_id, got %q", coreMember.ConversationID)
	}

	// ETag 304 via If-None-Match
	etagHeader := rec.Header().Get("ETag")
	if etagHeader == "" {
		t.Fatalf("expected ETag header")
	}
	req304 := httptest.NewRequest(http.MethodGet, "/api/swarm?conversationId=thread-core-1", nil)
	req304.Header.Set("If-None-Match", etagHeader)
	rec304 := httptest.NewRecorder()
	h.ServeHTTP(rec304, req304)
	if rec304.Code != http.StatusNotModified {
		t.Fatalf("If-None-Match status = %d, want 304", rec304.Code)
	}

	// Query ?etag= unchanged JSON contract (used by app.js)
	reqPoll := httptest.NewRequest(http.MethodGet, "/api/swarm?conversationId=thread-core-1&etag="+snap.ETag, nil)
	recPoll := httptest.NewRecorder()
	h.ServeHTTP(recPoll, reqPoll)
	if recPoll.Code != http.StatusOK {
		t.Fatalf("?etag= poll status = %d, want 200", recPoll.Code)
	}
	var pollResp map[string]any
	if err := json.Unmarshal(recPoll.Body.Bytes(), &pollResp); err != nil {
		t.Fatalf("unmarshal pollResp: %v", err)
	}
	if pollResp["unchanged"] != true {
		t.Fatalf("expected unchanged=true, got %v", pollResp)
	}

	// /api/swarm/raw
	reqRaw := httptest.NewRequest(http.MethodGet, "/api/swarm/raw?conversationId=thread-root-99", nil)
	recRaw := httptest.NewRecorder()
	h.ServeHTTP(recRaw, reqRaw)
	if recRaw.Code != http.StatusOK {
		t.Fatalf("/api/swarm/raw status = %d, want 200", recRaw.Code)
	}
	if !strings.Contains(recRaw.Body.String(), "Cross-Model Swarm") {
		t.Fatalf("/api/swarm/raw missing members.json content")
	}
}

func TestPreloadAndStaticAssets(t *testing.T) {
	srv := NewServer(Config{
		BridgeSwarmRoot: t.TempDir(),
		AGYBrainRoots:   []string{},
	})
	h := srv.Handler()

	// /preload.js
	req := httptest.NewRequest(http.MethodGet, "/preload.js", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("/preload.js status = %d, want 200", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, "javascript") {
		t.Fatalf("/preload.js content-type = %q", ct)
	}
	js := rec.Body.String()
	for _, want := range []string{
		"data-theme",
		"--background",
		"toggleConversation",
		"bridgeswarm:open-thread",
	} {
		// Note: JS uses r.dataset.theme rather than literal "data-theme"; check dataset.theme too.
		if want == "data-theme" {
			if !strings.Contains(js, "dataset.theme") {
				t.Fatalf("/preload.js missing dataset.theme")
			}
			continue
		}
		if !strings.Contains(js, want) {
			t.Fatalf("/preload.js missing %q", want)
		}
	}

	// Embedded static assets + 304 support
	for _, tc := range []struct {
		path string
		ct   string
		sub  string
	}{
		{"/", "text/html", `data-tab="team"`},
		{"/index.html", "text/html", `id="ov-flow-card"`},
		{"/app.js", "application/javascript", "renderOverviewFlow"},
		{"/app.js", "application/javascript", "renderModelPendant"},
		{"/app.js", "application/javascript", "renderBeeAvatar"},
		{"/app.js", "application/javascript", "renderFlow"},
		{"/app.js", "application/javascript", "OPENAI_LOGO_PATH"},
		{"/hive.js", "application/javascript", "beeFrameSrc"},
		{"/styles.css", "text/css", ".flow-card"},
		{"/styles.css", "text/css", ".pixel-bee"},
		{"/styles.css", "text/css", ".flow-strand"},
		{"/styles.css", "text/css", ".to-pill"},
		{"/hive.css", "text/css", "#tab-team.flow-on"},
		{"/gif.js", "application/javascript", "GIF"},
		{"/narrator_bootstrap.js", "text/plain", "window"},
	} {
		r := httptest.NewRequest(http.MethodGet, tc.path, nil)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != http.StatusOK {
			t.Fatalf("GET %s status = %d, want 200", tc.path, w.Code)
		}
		if !strings.Contains(w.Header().Get("Content-Type"), tc.ct) {
			t.Fatalf("GET %s content-type = %q, want %q", tc.path, w.Header().Get("Content-Type"), tc.ct)
		}
		if !strings.Contains(w.Body.String(), tc.sub) {
			t.Fatalf("GET %s body missing %q", tc.path, tc.sub)
		}
		etag := w.Header().Get("ETag")
		if etag == "" {
			t.Fatalf("GET %s missing ETag", tc.path)
		}
		r304 := httptest.NewRequest(http.MethodGet, tc.path, nil)
		r304.Header.Set("If-None-Match", etag)
		w304 := httptest.NewRecorder()
		h.ServeHTTP(w304, r304)
		if w304.Code != http.StatusNotModified {
			t.Fatalf("GET %s with If-None-Match status = %d, want 304", tc.path, w304.Code)
		}
	}
}
