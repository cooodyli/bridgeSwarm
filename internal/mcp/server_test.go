package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"bridgeswarm/internal/driver"
	"bridgeswarm/internal/swarm"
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
