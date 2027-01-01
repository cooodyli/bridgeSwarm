package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cooodyli/bridgeSwarm/internal/driver"
	"github.com/cooodyli/bridgeSwarm/internal/swarm"
)

func TestMCPServerProtocolAndTools(t *testing.T) {
	root := t.TempDir()
	srv := NewServer(root, "0.1.0-test")

	requests := []string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"bswarm_manage","arguments":{"swarm_id":"s1","action":"init","title":"Demo Swarm","driver":"t3"}}}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"bswarm_manage","arguments":{"swarm_id":"s1","action":"add","name":"worker","t3_thread_id":"t-worker","brief":"Implement feature X"}}}`,
		`{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"bswarm_plan","arguments":{"swarm_id":"s1","goal":{"title":"Goal 1"},"tasks":{"worker":"Feature X"}}}}`,
		`{"jsonrpc":"2.0","id":6,"method":"tools/call","params":{"name":"bswarm_post","arguments":{"swarm_id":"s1","agent":"worker","text":"@coordinator [done] feature X complete"}}}`,
		`{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"bswarm_read","arguments":{"swarm_id":"s1","agent":"coordinator","since":0,"limit":10}}}`,
		`{"jsonrpc":"2.0","id":8,"method":"tools/call","params":{"name":"bswarm_wait","arguments":{"swarm_id":"s1","agent":"worker","timeout_seconds":0}}}`,
	}

	in := strings.NewReader(strings.Join(requests, "\n") + "\n")
	var out bytes.Buffer
	if err := srv.Serve(context.Background(), in, &out); err != nil {
		t.Fatalf("Serve failed: %v", err)
	}

	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	// 8 responses (notification produces no response)
	if len(lines) != 8 {
		t.Fatalf("expected 8 responses, got %d:\n%s", len(lines), out.String())
	}

	// Verify initialize (id=1)
	var r1 map[string]any
	if err := json.Unmarshal([]byte(lines[0]), &r1); err != nil {
		t.Fatalf("unmarshal r1: %v", err)
	}
	res1 := r1["result"].(map[string]any)
	if res1["protocolVersion"] != ProtocolVersion {
		t.Fatalf("unexpected protocolVersion: %v", res1["protocolVersion"])
	}

	// Verify tools/list (id=2) lists all 5 tools
	var r2 struct {
		Result struct {
			Tools []struct {
				Name string `json:"name"`
			} `json:"tools"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(lines[1]), &r2); err != nil {
		t.Fatalf("unmarshal r2: %v", err)
	}
	if len(r2.Result.Tools) != 5 {
		t.Fatalf("expected 5 tools, got %d", len(r2.Result.Tools))
	}
	wantTools := map[string]bool{
		ToolManage: true, ToolPlan: true, ToolPost: true, ToolRead: true, ToolWait: true,
	}
	for _, tl := range r2.Result.Tools {
		if !wantTools[tl.Name] {
			t.Fatalf("unexpected tool name: %s", tl.Name)
		}
		delete(wantTools, tl.Name)
	}
	if len(wantTools) != 0 {
		t.Fatalf("missing tools: %v", wantTools)
	}

	// Verify bswarm_post (id=6 -> lines[5]) returns is_done=true and wake_targets containing coordinator
	var r6 struct {
		Result toolCallResult `json:"result"`
	}
	if err := json.Unmarshal([]byte(lines[5]), &r6); err != nil {
		t.Fatalf("unmarshal r6: %v", err)
	}
	if r6.Result.IsError || len(r6.Result.Content) != 1 {
		t.Fatalf("unexpected post result: %+v", r6.Result)
	}
	var postRes PostResult
	if err := json.Unmarshal([]byte(r6.Result.Content[0].Text), &postRes); err != nil {
		t.Fatalf("unmarshal postRes: %v", err)
	}
	if postRes.Seq != 2 || !postRes.IsDone || len(postRes.WakeTargets) != 1 || postRes.WakeTargets[0].Name != "coordinator" {
		t.Fatalf("unexpected PostResult: %+v", postRes)
	}

	// Verify bswarm_read (id=7 -> lines[6]) returns 2 messages
	var r7 struct {
		Result toolCallResult `json:"result"`
	}
	if err := json.Unmarshal([]byte(lines[6]), &r7); err != nil {
		t.Fatalf("unmarshal r7: %v", err)
	}
	var readRes ReadResult
	if err := json.Unmarshal([]byte(r7.Result.Content[0].Text), &readRes); err != nil {
		t.Fatalf("unmarshal readRes: %v", err)
	}
	if readRes.Head != 2 || len(readRes.Messages) != 2 {
		t.Fatalf("unexpected ReadResult: %+v", readRes)
	}

	// Verify bswarm_wait (id=8 -> lines[7]) parks worker
	var r8 struct {
		Result toolCallResult `json:"result"`
	}
	if err := json.Unmarshal([]byte(lines[7]), &r8); err != nil {
		t.Fatalf("unmarshal r8: %v", err)
	}
	var waitRes WaitResult
	if err := json.Unmarshal([]byte(r8.Result.Content[0].Text), &waitRes); err != nil {
		t.Fatalf("unmarshal waitRes: %v", err)
	}
	if waitRes.Woken || !waitRes.Parked || waitRes.WakeMode != "mentions" {
		t.Fatalf("unexpected WaitResult: %+v", waitRes)
	}
}

func TestHandleWaitBlockingWake(t *testing.T) {
	root := t.TempDir()
	ctx := context.Background()

	if _, err := HandleManage(ctx, root, ManageArgs{SwarmID: "s-wait", Action: "init", Title: "Wait Test"}); err != nil {
		t.Fatalf("init failed: %v", err)
	}
	if _, err := HandleManage(ctx, root, ManageArgs{SwarmID: "s-wait", Action: "add", Name: "alice"}); err != nil {
		t.Fatalf("add alice failed: %v", err)
	}

	go func() {
		time.Sleep(120 * time.Millisecond)
		_, _ = HandlePost(ctx, root, PostArgs{
			SwarmID: "s-wait",
			Agent:   "coordinator",
			Text:    "@alice wake up and check #1",
		})
	}()

	res, err := HandleWait(ctx, root, WaitArgs{
		SwarmID:        "s-wait",
		Agent:          "alice",
		TimeoutSeconds: 3,
		PollIntervalMs: 30,
	})
	if err != nil {
		t.Fatalf("HandleWait failed: %v", err)
	}
	if !res.Woken || len(res.Messages) != 1 || res.Messages[0].Seq != 1 {
		t.Fatalf("expected alice to be woken by seq 1, got: %+v", res)
	}
}

type mockDriver struct {
	name string

	mu         sync.Mutex
	spawnReqs  []driver.SpawnRequest
	wakeReqs   []driver.WakeRequest
	statusReqs []driver.StatusRequest
	killReqs   []driver.KillRequest

	spawnFn  func(driver.SpawnRequest) (driver.SpawnResult, error)
	wakeFn   func(driver.WakeRequest) (driver.WakeResult, error)
	statusFn func(driver.StatusRequest) (driver.StatusResult, error)
	killFn   func(driver.KillRequest) error
}

func (m *mockDriver) Name() string { return m.name }

func (m *mockDriver) Spawn(_ context.Context, req driver.SpawnRequest) (driver.SpawnResult, error) {
	m.mu.Lock()
	m.spawnReqs = append(m.spawnReqs, req)
	m.mu.Unlock()
	if m.spawnFn != nil {
		return m.spawnFn(req)
	}
	return driver.SpawnResult{}, nil
}

func (m *mockDriver) Wake(_ context.Context, req driver.WakeRequest) (driver.WakeResult, error) {
	m.mu.Lock()
	m.wakeReqs = append(m.wakeReqs, req)
	m.mu.Unlock()
	if m.wakeFn != nil {
		return m.wakeFn(req)
	}
	return driver.WakeResult{Delivered: true}, nil
}

func (m *mockDriver) Status(_ context.Context, req driver.StatusRequest) (driver.StatusResult, error) {
	m.mu.Lock()
	m.statusReqs = append(m.statusReqs, req)
	m.mu.Unlock()
	if m.statusFn != nil {
		return m.statusFn(req)
	}
	return driver.StatusResult{State: "unknown"}, nil
}

func (m *mockDriver) Kill(_ context.Context, req driver.KillRequest) error {
	m.mu.Lock()
	m.killReqs = append(m.killReqs, req)
	m.mu.Unlock()
	if m.killFn != nil {
		return m.killFn(req)
	}
	return nil
}

func TestBindAndT3DriverHooks(t *testing.T) {
	root := t.TempDir()
	ctx := context.Background()

	t3Mock := &mockDriver{
		name: "t3",
		spawnFn: func(req driver.SpawnRequest) (driver.SpawnResult, error) {
			return driver.SpawnResult{
				WorkerID: req.Name,
				Instruction: &driver.Instruction{
					Tool:   "delegate_task",
					Params: map[string]any{"name": req.Name, "isolation": "worktree"},
				},
			}, nil
		},
		wakeFn: func(req driver.WakeRequest) (driver.WakeResult, error) {
			return driver.WakeResult{
				Delivered: false,
				Instruction: &driver.Instruction{
					Tool:   "t3_thread_send",
					Params: map[string]any{"threadId": req.ThreadID, "message": req.Message},
				},
			}, nil
		},
		statusFn: func(req driver.StatusRequest) (driver.StatusResult, error) {
			if req.Name == "verifier" {
				return driver.StatusResult{State: "working", Activity: "running go test"}, nil
			}
			return driver.StatusResult{State: "waiting"}, nil
		},
	}

	h := NewHandler(root).RegisterDriver("t3", t3Mock)

	if _, err := h.HandleManage(ctx, ManageArgs{
		SwarmID: "t3-s1",
		Action:  "init",
		Title:   "T3 Swarm",
		Driver:  "t3",
		Workdir: "/tmp/repo",
	}); err != nil {
		t.Fatalf("init failed: %v", err)
	}

	// Add without thread_id -> should invoke t3.Spawn and return delegate_task instruction
	addRes, err := h.HandleManage(ctx, ManageArgs{
		SwarmID:       "t3-s1",
		Action:        "add",
		Name:          "verifier",
		Model:         "gpt-5.4",
		WorkspaceMode: "share",
		Brief:         "Verify everything",
	})
	if err != nil {
		t.Fatalf("add failed: %v", err)
	}
	if addRes.Instruction == nil || addRes.Instruction.Tool != "delegate_task" {
		t.Fatalf("expected delegate_task instruction, got: %+v", addRes.Instruction)
	}
	if addRes.BriefSeq != 1 {
		t.Fatalf("expected brief_seq=1, got %d", addRes.BriefSeq)
	}

	// Bind t3_thread_id, workspace, model without adding a new board message
	bindRes, err := h.HandleManage(ctx, ManageArgs{
		SwarmID:       "t3-s1",
		Action:        "bind",
		Name:          "verifier",
		T3ThreadID:    "thread-ver-123",
		Workspace:     "/tmp/wt-ver",
		WorkspaceMode: "worktree",
		Model:         "claude-opus-4-6",
		PID:           4242,
	})
	if err != nil {
		t.Fatalf("bind failed: %v", err)
	}
	if bindRes.Status != "bound" || bindRes.ThreadID != "thread-ver-123" || bindRes.PID != 4242 || bindRes.WorktreePath != "/tmp/wt-ver" {
		t.Fatalf("unexpected bindRes: %+v", bindRes)
	}
	// Verify board head did not advance on bind
	st := swarm.NewStore(root, "t3-s1")
	if head, _ := st.HeadSeq(); head != 1 {
		t.Fatalf("bind should not post to board; head=%d", head)
	}

	// Post @verifier -> should invoke t3.Wake and populate WakeInstructions
	postRes, err := h.HandlePost(ctx, PostArgs{
		SwarmID: "t3-s1",
		Agent:   "coordinator",
		Text:    "@verifier please check PR",
	})
	if err != nil {
		t.Fatalf("post failed: %v", err)
	}
	if len(postRes.WakeInstructions) != 1 || postRes.WakeInstructions[0].Tool != "t3_thread_send" {
		t.Fatalf("expected 1 t3_thread_send instruction, got: %+v", postRes.WakeInstructions)
	}
	if postRes.WakeInstructions[0].Params["threadId"] != "thread-ver-123" {
		t.Fatalf("unexpected threadId in wake instruction: %+v", postRes.WakeInstructions[0].Params)
	}

	// Status & Read(status:true) should merge live status from t3 driver
	statusRes, err := h.HandleManage(ctx, ManageArgs{SwarmID: "t3-s1", Action: "status"})
	if err != nil {
		t.Fatalf("status failed: %v", err)
	}
	var foundVer *MemberStatusView
	for i := range statusRes.Members {
		if statusRes.Members[i].Name == "verifier" {
			foundVer = &statusRes.Members[i]
		}
	}
	if foundVer == nil || foundVer.Status != "working" || foundVer.Activity != "running go test" {
		t.Fatalf("expected merged live status for verifier, got: %+v", foundVer)
	}

	readStatusRes, err := h.HandleRead(ctx, ReadArgs{SwarmID: "t3-s1", Status: true})
	if err != nil {
		t.Fatalf("read(status) failed: %v", err)
	}
	if readStatusRes.Progress == nil || readStatusRes.Progress.Working != 1 {
		t.Fatalf("expected progress.Working=1 after live merge, got: %+v", readStatusRes.Progress)
	}

	// Kill should invoke t3.Kill
	if _, err := h.HandleManage(ctx, ManageArgs{SwarmID: "t3-s1", Action: "kill", Name: "verifier"}); err != nil {
		t.Fatalf("kill failed: %v", err)
	}
	if len(t3Mock.killReqs) != 1 || t3Mock.killReqs[0].ThreadID != "thread-ver-123" {
		t.Fatalf("expected t3.Kill to be called with thread-ver-123, got: %+v", t3Mock.killReqs)
	}
}

func TestCLIDriverHooks(t *testing.T) {
	root := t.TempDir()
	ctx := context.Background()

	cliMock := &mockDriver{
		name: "cli",
		spawnFn: func(req driver.SpawnRequest) (driver.SpawnResult, error) {
			return driver.SpawnResult{
				WorkerID:     req.Name,
				PID:          9876,
				WorktreePath: "/tmp/wt-" + req.Name,
				Branch:       "bswarm/" + req.Name,
				LogPath:      "/tmp/logs/" + req.Name + ".log",
			}, nil
		},
		statusFn: func(req driver.StatusRequest) (driver.StatusResult, error) {
			return driver.StatusResult{State: "working", Activity: "editing main.go"}, nil
		},
	}

	srv := NewServer(root, "0.1.0-test").WithDrivers(map[string]driver.Driver{"cli": cliMock})

	if _, err := srv.Handler.HandleManage(ctx, ManageArgs{
		SwarmID: "cli-s1",
		Action:  "init",
		Title:   "CLI Swarm",
		Driver:  "cli",
		Workdir: "/tmp/repo",
	}); err != nil {
		t.Fatalf("init failed: %v", err)
	}

	addRes, err := srv.Handler.HandleManage(ctx, ManageArgs{
		SwarmID:       "cli-s1",
		Action:        "add",
		Name:          "coder",
		WorkspaceMode: "share",
		Brief:         "Write code",
	})
	if err != nil {
		t.Fatalf("add failed: %v", err)
	}
	if addRes.PID != 9876 || addRes.WorktreePath != "/tmp/wt-coder" || addRes.LogPath != "/tmp/logs/coder.log" {
		t.Fatalf("unexpected CLI addRes: %+v", addRes)
	}

	// Verify PID and Workspace were persisted into members.json
	mf, err := swarm.NewStore(root, "cli-s1").ReadMembers()
	if err != nil {
		t.Fatalf("ReadMembers failed: %v", err)
	}
	if mf.Members["coder"].PID != 9876 || mf.Members["coder"].Workspace != "/tmp/wt-coder" {
		t.Fatalf("expected persisted PID/Workspace, got: %+v", mf.Members["coder"])
	}

	// Post @coder -> should invoke cli.Wake
	if _, err := srv.Handler.HandlePost(ctx, PostArgs{
		SwarmID: "cli-s1",
		Agent:   "coordinator",
		Text:    "@coder please fix tests",
	}); err != nil {
		t.Fatalf("post failed: %v", err)
	}
	if len(cliMock.wakeReqs) != 1 || cliMock.wakeReqs[0].Name != "coder" {
		t.Fatalf("expected cli.Wake for coder, got: %+v", cliMock.wakeReqs)
	}

	// Kill -> should pass persisted PID & WorktreePath
	if _, err := srv.Handler.HandleManage(ctx, ManageArgs{
		SwarmID: "cli-s1",
		Action:  "kill",
		Name:    "coder",
	}); err != nil {
		t.Fatalf("kill failed: %v", err)
	}
	if len(cliMock.killReqs) != 1 || cliMock.killReqs[0].PID != 9876 || cliMock.killReqs[0].WorktreePath != "/tmp/wt-coder" {
		t.Fatalf("unexpected cli.Kill req: %+v", cliMock.killReqs)
	}
}

func TestScopedReadAndToolSchemas(t *testing.T) {
	// Verify new schema fields are exposed on bswarm_manage and bswarm_read.
	defs := ToolDefinitions()
	byName := make(map[string]toolDef, len(defs))
	for _, d := range defs {
		byName[d.Name] = d
	}
	manageProps := byName[ToolManage].InputSchema["properties"].(map[string]any)
	if _, ok := manageProps["owned_paths"]; !ok {
		t.Fatalf("expected owned_paths in bswarm_manage schema")
	}
	readProps := byName[ToolRead].InputSchema["properties"].(map[string]any)
	for _, field := range []string{"mentions_only", "channel", "brief_only"} {
		if _, ok := readProps[field]; !ok {
			t.Fatalf("expected %s in bswarm_read schema", field)
		}
	}

	root := t.TempDir()
	ctx := context.Background()
	h := NewHandler(root)

	if _, err := h.HandleManage(ctx, ManageArgs{SwarmID: "scope-s1", Action: "init", Title: "Scoped Read"}); err != nil {
		t.Fatalf("init: %v", err)
	}
	if _, err := h.HandleManage(ctx, ManageArgs{
		SwarmID: "scope-s1", Action: "add", Name: "alice", Brief: "Own core",
	}); err != nil {
		t.Fatalf("add alice: %v", err)
	}
	if _, err := h.HandleManage(ctx, ManageArgs{
		SwarmID: "scope-s1", Action: "add", Name: "bob", Brief: "Own ui",
	}); err != nil {
		t.Fatalf("add bob: %v", err)
	}
	// seq 3: bob talks to coordinator on ops channel
	if _, err := h.HandlePost(ctx, PostArgs{
		SwarmID: "scope-s1", Agent: "bob", Text: "@coordinator ui progress", Channel: "ops",
	}); err != nil {
		t.Fatalf("post 3: %v", err)
	}

	// Read mentions_only for alice -> only seq 1, head=3, and alice's last_read_seq advances to 3.
	res, err := h.HandleRead(ctx, ReadArgs{
		SwarmID:      "scope-s1",
		Agent:        "alice",
		MentionsOnly: true,
	})
	if err != nil {
		t.Fatalf("HandleRead mentions_only: %v", err)
	}
	if res.Head != 3 || len(res.Messages) != 1 || res.Messages[0].Seq != 1 {
		t.Fatalf("unexpected scoped ReadResult: %+v", res)
	}
	mf, err := swarm.NewStore(root, "scope-s1").ReadMembers()
	if err != nil {
		t.Fatalf("ReadMembers: %v", err)
	}
	if mf.Members["alice"].LastReadSeq != 3 {
		t.Fatalf("expected alice last_read_seq=3, got %d", mf.Members["alice"].LastReadSeq)
	}

	// BriefOnly + Channel="main" -> seq 1 and seq 2.
	briefRes, err := h.HandleRead(ctx, ReadArgs{
		SwarmID:   "scope-s1",
		Channel:   "main",
		BriefOnly: true,
	})
	if err != nil || briefRes.Head != 3 || len(briefRes.Messages) != 2 {
		t.Fatalf("unexpected brief+main ReadResult: %+v, err=%v", briefRes, err)
	}
}

func TestSessionIDPersistenceAndOwnedPaths(t *testing.T) {
	root := t.TempDir()
	ctx := context.Background()

	cliMock := &mockDriver{
		name: "cli",
		spawnFn: func(req driver.SpawnRequest) (driver.SpawnResult, error) {
			return driver.SpawnResult{
				WorkerID:  req.Name,
				SessionID: "sess-initial-1",
			}, nil
		},
		wakeFn: func(req driver.WakeRequest) (driver.WakeResult, error) {
			return driver.WakeResult{
				Delivered: true,
				SessionID: "sess-updated-2",
			}, nil
		},
	}

	h := NewHandler(root).RegisterDriver("cli", cliMock)
	if _, err := h.HandleManage(ctx, ManageArgs{
		SwarmID: "sess-s1", Action: "init", Title: "Session Test", Driver: "cli",
	}); err != nil {
		t.Fatalf("init: %v", err)
	}

	addRes, err := h.HandleManage(ctx, ManageArgs{
		SwarmID:    "sess-s1",
		Action:     "add",
		Name:       "coder",
		OwnedPaths: []string{"internal/swarm/"},
		Brief:      "Build it",
	})
	if err != nil {
		t.Fatalf("add: %v", err)
	}
	if addRes.SessionID != "sess-initial-1" {
		t.Fatalf("expected spawn SessionID=sess-initial-1, got %q", addRes.SessionID)
	}

	// Update owned_paths via bind.
	if _, err := h.HandleManage(ctx, ManageArgs{
		SwarmID:    "sess-s1",
		Action:     "bind",
		Name:       "coder",
		OwnedPaths: []string{"internal/swarm/", "internal/mcp/*"},
	}); err != nil {
		t.Fatalf("bind: %v", err)
	}

	// Status should expose OwnedPaths and SessionID.
	statusRes, err := h.HandleManage(ctx, ManageArgs{SwarmID: "sess-s1", Action: "status"})
	if err != nil {
		t.Fatalf("status: %v", err)
	}
	var coderView *MemberStatusView
	for i := range statusRes.Members {
		if statusRes.Members[i].Name == "coder" {
			coderView = &statusRes.Members[i]
		}
	}
	if coderView == nil || coderView.SessionID != "sess-initial-1" || !reflect.DeepEqual(coderView.OwnedPaths, []string{"internal/swarm/", "internal/mcp/*"}) {
		t.Fatalf("unexpected coder MemberStatusView: %+v", coderView)
	}

	// Post @coder -> WakeRequest must receive sess-initial-1, and WakeResult's sess-updated-2 must be persisted.
	if _, err := h.HandlePost(ctx, PostArgs{
		SwarmID: "sess-s1", Agent: "coordinator", Text: "@coder continue",
	}); err != nil {
		t.Fatalf("post: %v", err)
	}
	if len(cliMock.wakeReqs) != 1 || cliMock.wakeReqs[0].SessionID != "sess-initial-1" {
		t.Fatalf("expected WakeRequest.SessionID=sess-initial-1, got %+v", cliMock.wakeReqs)
	}
	mf, err := swarm.NewStore(root, "sess-s1").ReadMembers()
	if err != nil {
		t.Fatalf("ReadMembers: %v", err)
	}
	if mf.Members["coder"].SessionID != "sess-updated-2" {
		t.Fatalf("expected persisted SessionID=sess-updated-2, got %q", mf.Members["coder"].SessionID)
	}
}

func TestSoftOwnershipFeedbackOnDonePost(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}

	repo := t.TempDir()
	runGit := func(args ...string) {
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=test",
			"GIT_AUTHOR_EMAIL=test@example.com",
			"GIT_COMMITTER_NAME=test",
			"GIT_COMMITTER_EMAIL=test@example.com",
		)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v failed: %v\n%s", args, err, string(out))
		}
	}
	writeF := func(rel, content string) {
		full := filepath.Join(repo, rel)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatalf("mkdir: %v", err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatalf("write: %v", err)
		}
	}

	runGit("init")
	writeF("internal/swarm/a.go", "package swarm\n")
	writeF("cmd/bswarm/main.go", "package main\n")
	runGit("add", ".")
	runGit("commit", "-m", "init")

	// Modify one owned file and one out-of-scope file.
	writeF("internal/swarm/a.go", "package swarm\n// edited\n")
	writeF("cmd/bswarm/main.go", "package main\n// out of scope\n")

	root := t.TempDir()
	ctx := context.Background()
	t3Mock := &mockDriver{name: "t3"}
	h := NewHandler(root).RegisterDriver("t3", t3Mock)

	if _, err := h.HandleManage(ctx, ManageArgs{
		SwarmID: "own-s1", Action: "init", Title: "Ownership", Driver: "t3", Workdir: repo, T3ThreadID: "t-coord",
	}); err != nil {
		t.Fatalf("init: %v", err)
	}
	if _, err := h.HandleManage(ctx, ManageArgs{
		SwarmID: "own-s1", Action: "add", Name: "core", T3ThreadID: "t-core", OwnedPaths: []string{"internal/swarm/"},
	}); err != nil {
		t.Fatalf("add core: %v", err)
	}

	// Non-[done] post should not trigger ownership check.
	interim, err := h.HandlePost(ctx, PostArgs{
		SwarmID: "own-s1", Agent: "core", Text: "@coordinator still working",
	})
	if err != nil {
		t.Fatalf("interim post: %v", err)
	}
	if len(interim.OutOfScopeFiles) != 0 {
		t.Fatalf("did not expect out_of_scope_files on interim post, got %v", interim.OutOfScopeFiles)
	}

	// [done] post succeeds (non-blocking!), reports out-of-scope file, and appends note to WakeRequest.Message.
	doneRes, err := h.HandlePost(ctx, PostArgs{
		SwarmID: "own-s1", Agent: "core", Text: "@coordinator [done] finished core",
	})
	if err != nil {
		t.Fatalf("done post: %v", err)
	}
	if doneRes.Status != "posted" || !doneRes.IsDone {
		t.Fatalf("expected non-blocking posted [done], got %+v", doneRes)
	}
	if !reflect.DeepEqual(doneRes.OutOfScopeFiles, []string{"cmd/bswarm/main.go"}) {
		t.Fatalf("expected out_of_scope_files=[cmd/bswarm/main.go], got %v", doneRes.OutOfScopeFiles)
	}
	lastWake := t3Mock.wakeReqs[len(t3Mock.wakeReqs)-1]
	if lastWake.Name != "coordinator" || !strings.Contains(lastWake.Message, "[ownership-note]") || !strings.Contains(lastWake.Message, "cmd/bswarm/main.go") {
		t.Fatalf("expected [ownership-note] in wake message, got: %+v", lastWake)
	}
}

func TestAutonomousLoopEscalation(t *testing.T) {
	root := t.TempDir()
	ctx := context.Background()

	t3Mock := &mockDriver{
		name: "t3",
		wakeFn: func(req driver.WakeRequest) (driver.WakeResult, error) {
			return driver.WakeResult{
				Delivered: false,
				Instruction: &driver.Instruction{
					Tool:   "t3_thread_send",
					Params: map[string]any{"threadId": req.ThreadID, "message": req.Message},
				},
			}, nil
		},
	}

	h := NewHandler(root).RegisterDriver("t3", t3Mock)
	if _, err := h.HandleManage(ctx, ManageArgs{
		SwarmID: "loop-s1", Action: "init", Title: "Loop Guard", Driver: "t3", T3ThreadID: "t-coord",
	}); err != nil {
		t.Fatalf("init: %v", err)
	}
	if _, err := h.HandleManage(ctx, ManageArgs{
		SwarmID: "loop-s1", Action: "add", Name: "author", T3ThreadID: "t-author",
	}); err != nil {
		t.Fatalf("add author: %v", err)
	}
	if _, err := h.HandleManage(ctx, ManageArgs{
		SwarmID: "loop-s1", Action: "add", Name: "verifier", T3ThreadID: "t-verifier",
	}); err != nil {
		t.Fatalf("add verifier: %v", err)
	}

	turns := []struct {
		agent string
		text  string
	}{
		{"author", "@verifier please review"},
		{"verifier", "@author test failed"},
		{"author", "@verifier [done] fixed test"},
		{"verifier", "@author still failing"},
	}
	for i, turn := range turns {
		res, err := h.HandlePost(ctx, PostArgs{SwarmID: "loop-s1", Agent: turn.agent, Text: turn.text})
		if err != nil {
			t.Fatalf("turn %d post: %v", i+1, err)
		}
		if res.LoopEscalated {
			t.Fatalf("did not expect escalation on turn %d, got reason=%q", i+1, res.LoopReason)
		}
	}

	// 5th consecutive alternating turn -> non-blocking post + auto-escalate to coordinator.
	res5, err := h.HandlePost(ctx, PostArgs{
		SwarmID: "loop-s1", Agent: "author", Text: "@verifier tried another fix",
	})
	if err != nil {
		t.Fatalf("turn 5 post: %v", err)
	}
	if res5.Status != "posted" || !res5.LoopEscalated || res5.LoopReason == "" {
		t.Fatalf("expected non-blocking loop escalation on turn 5, got %+v", res5)
	}

	// Coordinator must be automatically included in WakeTargets and WakeInstructions with [loop-hint].
	hasCoordTarget := false
	for _, wt := range res5.WakeTargets {
		if wt.Name == "coordinator" {
			hasCoordTarget = true
		}
	}
	if !hasCoordTarget {
		t.Fatalf("expected coordinator in WakeTargets, got %+v", res5.WakeTargets)
	}

	hasCoordHint := false
	for _, inst := range res5.WakeInstructions {
		if inst.Params["threadId"] == "t-coord" {
			msg, _ := inst.Params["message"].(string)
			if strings.Contains(msg, "[loop-hint]") {
				hasCoordHint = true
			}
		}
	}
	if !hasCoordHint {
		t.Fatalf("expected [loop-hint] wake instruction for coordinator, got %+v", res5.WakeInstructions)
	}

	// Coordinator intervenes -> next message from verifier to author resets streak and does not escalate.
	if _, err := h.HandlePost(ctx, PostArgs{
		SwarmID: "loop-s1", Agent: "coordinator", Text: "@author @verifier pause and try a new plan",
	}); err != nil {
		t.Fatalf("coord intervention: %v", err)
	}
	resAfter, err := h.HandlePost(ctx, PostArgs{
		SwarmID: "loop-s1", Agent: "verifier", Text: "@author sounds good",
	})
	if err != nil {
		t.Fatalf("post after intervention: %v", err)
	}
	if resAfter.LoopEscalated {
		t.Fatalf("expected loop streak reset after coordinator intervention, got %+v", resAfter)
	}
}

func TestDependsOnAutoUnlockPreVerifyAndContextSnapshot(t *testing.T) {
	// Verify new schema fields on bswarm_manage.
	defs := ToolDefinitions()
	for _, d := range defs {
		if d.Name == ToolManage {
			props := d.InputSchema["properties"].(map[string]any)
			for _, field := range []string{"depends_on", "pre_verify_cmd", "context_files"} {
				if _, ok := props[field]; !ok {
					t.Fatalf("expected %s in bswarm_manage schema", field)
				}
			}
		}
	}

	root := t.TempDir()
	workdir := t.TempDir()
	if err := os.WriteFile(filepath.Join(workdir, "README.md"), []byte("# Context Doc\nKey architecture note\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(workdir, "spec.txt"), []byte("API spec v1\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	ctx := context.Background()
	t3Mock := &mockDriver{
		name: "t3",
		spawnFn: func(req driver.SpawnRequest) (driver.SpawnResult, error) {
			return driver.SpawnResult{
				WorkerID: req.Name,
				Instruction: &driver.Instruction{
					Tool:   "delegate_task",
					Params: map[string]any{"name": req.Name, "prompt": req.Brief},
				},
			}, nil
		},
		wakeFn: func(req driver.WakeRequest) (driver.WakeResult, error) {
			return driver.WakeResult{
				Delivered: false,
				Instruction: &driver.Instruction{
					Tool:   "t3_thread_send",
					Params: map[string]any{"threadId": req.ThreadID, "message": req.Message},
				},
			}, nil
		},
	}

	h := NewHandler(root).RegisterDriver("t3", t3Mock)

	// 1. Init with swarm-level context_files.
	if _, err := h.HandleManage(ctx, ManageArgs{
		SwarmID:      "dag-s1",
		Action:       "init",
		Title:        "DAG + PreVerify + Context",
		Driver:       "t3",
		Workdir:      workdir,
		ContextFiles: []string{"README.md"},
	}); err != nil {
		t.Fatalf("init: %v", err)
	}

	// 2. Add worker-a immediately (should prepend [context-snapshot] to SpawnRequest.Brief, NOT to board.jsonl).
	addA, err := h.HandleManage(ctx, ManageArgs{
		SwarmID:      "dag-s1",
		Action:       "add",
		Name:         "worker-a",
		Brief:        "Build module A",
		ContextFiles: []string{"spec.txt"},
	})
	if err != nil {
		t.Fatalf("add worker-a: %v", err)
	}
	if addA.Status != "added" || len(t3Mock.spawnReqs) != 1 {
		t.Fatalf("expected worker-a added and spawned, got status=%q spawns=%d", addA.Status, len(t3Mock.spawnReqs))
	}
	spawnBriefA := t3Mock.spawnReqs[0].Brief
	if !strings.Contains(spawnBriefA, "[context-snapshot]") || !strings.Contains(spawnBriefA, "Key architecture note") || !strings.Contains(spawnBriefA, "API spec v1") {
		t.Fatalf("expected merged [context-snapshot] in worker-a SpawnRequest.Brief, got:\n%s", spawnBriefA)
	}
	// Verify board.jsonl was NOT bloated with [context-snapshot].
	readA, err := h.HandleRead(ctx, ReadArgs{SwarmID: "dag-s1"})
	if err != nil || len(readA.Messages) != 1 || strings.Contains(readA.Messages[0].Text, "[context-snapshot]") {
		t.Fatalf("board.jsonl must not contain [context-snapshot], got: %+v", readA)
	}

	// 3. Add worker-b (no deps) and verifier (depends_on: [worker-a, worker-b], pre_verify_cmd).
	if _, err := h.HandleManage(ctx, ManageArgs{
		SwarmID:    "dag-s1",
		Action:     "add",
		Name:       "worker-b",
		T3ThreadID: "th-b",
		Brief:      "Build module B",
	}); err != nil {
		t.Fatalf("add worker-b: %v", err)
	}
	addVer, err := h.HandleManage(ctx, ManageArgs{
		SwarmID:      "dag-s1",
		Action:       "add",
		Name:         "verifier",
		DependsOn:    []string{"worker-a", "worker-b"},
		PreVerifyCmd: "echo preverify-ok",
		Brief:        "Verify A and B together",
	})
	if err != nil {
		t.Fatalf("add verifier: %v", err)
	}
	if addVer.Status != "queued" || addVer.BriefSeq != 0 || addVer.Instruction != nil {
		t.Fatalf("expected verifier to be queued without posting brief or spawning, got: %+v", addVer)
	}
	// Confirm verifier is QUEUED in members.json and not woken yet.
	st := swarm.NewStore(root, "dag-s1")
	mf, _ := st.ReadMembers()
	if mf.Members["verifier"].Phase != "QUEUED" || mf.Members["verifier"].WakeMode != "" {
		t.Fatalf("expected verifier Phase=QUEUED WakeMode='', got: %+v", mf.Members["verifier"])
	}

	// 4. worker-a posts [done] -> verifier still waiting on worker-b (not unlocked yet).
	postA, err := h.HandlePost(ctx, PostArgs{
		SwarmID: "dag-s1", Agent: "worker-a", Text: "@coordinator [done] A ready",
	})
	if err != nil {
		t.Fatalf("postA: %v", err)
	}
	if len(postA.UnlockedMembers) != 0 {
		t.Fatalf("did not expect unlock while worker-b is pending, got %v", postA.UnlockedMembers)
	}

	// 5. worker-b posts [done] -> verifier auto-unlocks, runs pre_verify_cmd, posts pending brief, and spawns with [context-snapshot] + [pre-verify]!
	postB, err := h.HandlePost(ctx, PostArgs{
		SwarmID: "dag-s1", Agent: "worker-b", Text: "@coordinator [done] B ready",
	})
	if err != nil {
		t.Fatalf("postB: %v", err)
	}
	if !reflect.DeepEqual(postB.UnlockedMembers, []string{"verifier"}) {
		t.Fatalf("expected verifier unlocked, got %v", postB.UnlockedMembers)
	}
	if len(t3Mock.spawnReqs) != 2 || t3Mock.spawnReqs[1].Name != "verifier" {
		t.Fatalf("expected verifier Spawn on unlock, got %+v", t3Mock.spawnReqs)
	}
	verBrief := t3Mock.spawnReqs[1].Brief
	if !strings.Contains(verBrief, "[context-snapshot]") || !strings.Contains(verBrief, "[pre-verify]") || !strings.Contains(verBrief, "preverify-ok") {
		t.Fatalf("expected [context-snapshot] and [pre-verify] in unlocked verifier SpawnRequest.Brief, got:\n%s", verBrief)
	}
	foundDelegate := false
	for _, inst := range postB.WakeInstructions {
		if inst.Tool == "delegate_task" && inst.Params["name"] == "verifier" {
			foundDelegate = true
		}
	}
	if !foundDelegate {
		t.Fatalf("expected delegate_task instruction for unlocked verifier in WakeInstructions, got %+v", postB.WakeInstructions)
	}

	// 6. Bind verifier thread_id and verify pre_verify_cmd also runs on normal Wake.
	if _, err := h.HandleManage(ctx, ManageArgs{
		SwarmID: "dag-s1", Action: "bind", Name: "verifier", T3ThreadID: "th-ver",
	}); err != nil {
		t.Fatalf("bind verifier: %v", err)
	}
	if _, err := h.HandlePost(ctx, PostArgs{
		SwarmID: "dag-s1", Agent: "coordinator", Text: "@verifier re-check after fix",
	}); err != nil {
		t.Fatalf("post wake verifier: %v", err)
	}
	lastWake := t3Mock.wakeReqs[len(t3Mock.wakeReqs)-1]
	if lastWake.Name != "verifier" || !strings.Contains(lastWake.Message, "[pre-verify]") || !strings.Contains(lastWake.Message, "preverify-ok") {
		t.Fatalf("expected [pre-verify] prepended on WakeRequest.Message, got: %+v", lastWake)
	}
}

func TestPostSelfMentionsAndDoneParking(t *testing.T) {
	root := t.TempDir()
	st := swarm.NewStore(root, "parking")
	if err := st.Init(swarm.SwarmMeta{}, "Parking", nil); err != nil {
		t.Fatal(err)
	}
	if err := st.UpsertMember("worker", &swarm.MemberRecord{}); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ agent, text, mode string }{
		{"coordinator", "reply to @coordinator [done]", "working"},
		{"coordinator", "@coordinator [done] finished", "working"},
		{"worker", "mention @worker [done] in instructions", "working"},
		{"worker", "@worker [done] finished", "waiting"},
		{"WORKER", "@worker follow-up", ""},
	} {
		res, err := HandlePost(t.Context(), root, PostArgs{SwarmID: "parking", Agent: tc.agent, Text: tc.text})
		if err != nil {
			t.Fatal(err)
		}
		if len(res.Mentions) != 0 || len(res.Message.Mentions) != 0 || len(res.WakeTargets) != 0 {
			t.Fatalf("self-mention leaked: %+v", res)
		}
		if tc.mode == "" {
			continue
		}
		mf, err := st.ReadMembers()
		if err != nil {
			t.Fatal(err)
		}
		rec := mf.Members[tc.agent]
		if rec.WakeMode != tc.mode || (tc.mode == "waiting" && rec.WaitSince != res.Seq) {
			t.Fatalf("after %q: %+v", tc.text, rec)
		}
	}
}
