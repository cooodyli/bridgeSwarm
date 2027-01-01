package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/cooodyli/bridgeSwarm/internal/board"
	"github.com/cooodyli/bridgeSwarm/internal/driver"
	clidriver "github.com/cooodyli/bridgeSwarm/internal/driver/cli"
	t3driver "github.com/cooodyli/bridgeSwarm/internal/driver/t3"
	"github.com/cooodyli/bridgeSwarm/internal/mcp"
	"github.com/cooodyli/bridgeSwarm/internal/swarm"
	"github.com/cooodyli/bridgeSwarm/internal/update"
	_ "modernc.org/sqlite"
)

func TestCLISmokeManagePlanPostReadWatchVersion(t *testing.T) {
	home := t.TempDir()
	ctx := context.Background()

	execCLI := func(args ...string) string {
		t.Helper()
		var out, errBuf bytes.Buffer
		if err := run(ctx, args, &out, &errBuf); err != nil {
			t.Fatalf("run(%v) failed: %v\nstderr: %s", args, err, errBuf.String())
		}
		return out.String()
	}

	// version
	ver := execCLI("version")
	if !strings.Contains(ver, "bswarm ") {
		t.Fatalf("unexpected version output: %q", ver)
	}

	// manage init
	initOut := execCLI("--home", home, "manage", "--action", "init", "--swarm", "smoke-1", "--title", "Smoke Swarm", "--driver", "t3")
	var initRes map[string]any
	if err := json.Unmarshal([]byte(initOut), &initRes); err != nil {
		t.Fatalf("invalid init JSON: %v\n%s", err, initOut)
	}

	// manage add
	_ = execCLI("--home", home, "manage", "--action", "add", "--swarm", "smoke-1", "--name", "worker-1", "--model", "gpt-5.4", "--brief", "Build CLI")

	// plan set
	_ = execCLI("--home", home, "plan", "--swarm", "smoke-1", "--goal-title", "Ship v1", "--tasks-json", `{"worker-1":"Build CLI"}`)

	// post
	postOut := execCLI("--home", home, "post", "--swarm", "smoke-1", "--agent", "worker-1", "--text", "@coordinator [done] CLI built")
	if !strings.Contains(postOut, `"is_done": true`) {
		t.Fatalf("expected is_done=true in post output:\n%s", postOut)
	}

	// read
	readOut := execCLI("--home", home, "read", "--swarm", "smoke-1", "--agent", "coordinator", "--limit", "10")
	if !strings.Contains(readOut, "CLI built") {
		t.Fatalf("expected message in read output:\n%s", readOut)
	}

	// wait (park immediately with timeout 0)
	waitOut := execCLI("--home", home, "wait", "--swarm", "smoke-1", "--agent", "worker-1", "--timeout", "0")
	if !strings.Contains(waitOut, `"parked": true`) {
		t.Fatalf("expected parked=true in wait output:\n%s", waitOut)
	}

	// watch --once
	watchOut := execCLI("--home", home, "watch", "--once", "--swarm", "smoke-1")
	if !strings.Contains(watchOut, "Smoke Swarm") || !strings.Contains(watchOut, "worker-1") {
		t.Fatalf("unexpected watch output:\n%s", watchOut)
	}
}

// TestFullChainT3CrossModelFlow exercises the complete T3 cross-model swarm lifecycle:
// init -> add (delegate_task instruction) -> bind (t3_thread_id) -> plan ->
// post (@verifier [done] with wake_targets + t3_thread_send wake_instructions) ->
// read -> status (merged with T3 SQLite live state) -> Hive Board HTTP /api/swarms & /api/swarm.
func TestFullChainT3CrossModelFlow(t *testing.T) {
	home := t.TempDir()
	dbPath := seedTestT3SQLite(t, map[string]struct {
		runStatus string
		activity  string
	}{
		"th-backend":  {runStatus: "completed", activity: "go test ./..."},
		"th-verifier": {runStatus: "running", activity: "bswarm_read"},
	})

	ctx := context.Background()
	execCLI := func(args ...string) string {
		t.Helper()
		var out, errBuf bytes.Buffer
		if err := run(ctx, args, &out, &errBuf); err != nil {
			t.Fatalf("run(%v) failed: %v\nstderr: %s", args, err, errBuf.String())
		}
		return out.String()
	}

	swarmID := "t3-e2e-swarm"

	// 1. init
	_ = execCLI("--home", home, "manage", "--t3-db", dbPath, "--action", "init", "--swarm", swarmID, "--title", "T3 Cross-Model E2E", "--driver", "t3")

	// 2. add backend (without t3_thread_id -> returns delegate_task instruction)
	addBackendOut := execCLI("--home", home, "manage", "--t3-db", dbPath, "--action", "add", "--swarm", swarmID,
		"--name", "backend", "--provider", "codex", "--model", "gpt-5.4", "--workspace", "share", "--brief", "Implement backend API")
	var addBackendRes mcp.ManageResult
	if err := json.Unmarshal([]byte(addBackendOut), &addBackendRes); err != nil {
		t.Fatalf("unmarshal addBackendRes: %v\n%s", err, addBackendOut)
	}
	if addBackendRes.Instruction == nil || addBackendRes.Instruction.Tool != "delegate_task" {
		t.Fatalf("expected delegate_task instruction for backend, got %#v", addBackendRes.Instruction)
	}
	if addBackendRes.Instruction.Params["isolation"] != "worktree" {
		t.Fatalf("expected worktree isolation, got %#v", addBackendRes.Instruction.Params)
	}

	// 3. add verifier
	addVerifierOut := execCLI("--home", home, "manage", "--t3-db", dbPath, "--action", "add", "--swarm", swarmID,
		"--name", "verifier", "--provider", "claude", "--model", "claude-sonnet-4", "--brief", "Verify backend API")
	var addVerifierRes mcp.ManageResult
	if err := json.Unmarshal([]byte(addVerifierOut), &addVerifierRes); err != nil {
		t.Fatalf("unmarshal addVerifierRes: %v", err)
	}
	if addVerifierRes.Instruction == nil || addVerifierRes.Instruction.Tool != "delegate_task" {
		t.Fatalf("expected delegate_task instruction for verifier, got %#v", addVerifierRes.Instruction)
	}

	// 4. bind t3_thread_id for both workers (should not add extra brief messages)
	headBeforeBind := addVerifierRes.Head
	bindOut := execCLI("--home", home, "manage", "--t3-db", dbPath, "--action", "bind", "--swarm", swarmID, "--name", "backend", "--t3-thread-id", "th-backend")
	var bindRes mcp.ManageResult
	if err := json.Unmarshal([]byte(bindOut), &bindRes); err != nil {
		t.Fatalf("unmarshal bindRes: %v", err)
	}
	if bindRes.Member != "backend" || bindRes.ThreadID != "th-backend" {
		t.Fatalf("expected bound backend -> th-backend, got member=%q thread_id=%q", bindRes.Member, bindRes.ThreadID)
	}
	_ = execCLI("--home", home, "manage", "--t3-db", dbPath, "--action", "bind", "--swarm", swarmID, "--name", "verifier", "--t3-thread-id", "th-verifier")

	// 5. plan set
	_ = execCLI("--home", home, "plan", "--swarm", swarmID, "--goal-title", "Ship T3 Cross-Model API",
		"--tasks-json", `{"backend":"Implement backend API","verifier":"Verify backend API"}`)

	// 6. post from backend -> @verifier [done] -> returns wake_targets + t3_thread_send wake_instructions
	postOut := execCLI("--home", home, "post", "--t3-db", dbPath, "--swarm", swarmID, "--agent", "backend", "--text", "@verifier [done] backend API ready")
	var postRes mcp.PostResult
	if err := json.Unmarshal([]byte(postOut), &postRes); err != nil {
		t.Fatalf("unmarshal postRes: %v\n%s", err, postOut)
	}
	if postRes.Seq != headBeforeBind+1 {
		t.Fatalf("expected bind to not append brief messages (expected seq %d, got %d)", headBeforeBind+1, postRes.Seq)
	}
	if !postRes.IsDone {
		t.Fatalf("expected is_done=true")
	}
	if len(postRes.WakeTargets) != 1 || postRes.WakeTargets[0].Name != "verifier" || postRes.WakeTargets[0].ThreadID != "th-verifier" {
		t.Fatalf("unexpected wake_targets: %#v", postRes.WakeTargets)
	}
	if len(postRes.WakeInstructions) != 1 || postRes.WakeInstructions[0].Tool != "t3_thread_send" {
		t.Fatalf("expected 1 t3_thread_send wake instruction, got %#v", postRes.WakeInstructions)
	}
	if postRes.WakeInstructions[0].Params["threadId"] != "th-verifier" {
		t.Fatalf("expected wake instruction threadId=th-verifier, got %#v", postRes.WakeInstructions[0].Params)
	}

	// 7. read from verifier
	readOut := execCLI("--home", home, "read", "--t3-db", dbPath, "--swarm", swarmID, "--agent", "verifier")
	if !strings.Contains(readOut, "backend API ready") {
		t.Fatalf("expected message in verifier read output:\n%s", readOut)
	}

	// 8. manage status merges live T3 SQLite state
	statusOut := execCLI("--home", home, "manage", "--t3-db", dbPath, "--action", "status", "--swarm", swarmID)
	var statusRes mcp.ManageResult
	if err := json.Unmarshal([]byte(statusOut), &statusRes); err != nil {
		t.Fatalf("unmarshal statusRes: %v", err)
	}
	var verifierView *mcp.MemberStatusView
	for i := range statusRes.Members {
		if statusRes.Members[i].Name == "verifier" {
			verifierView = &statusRes.Members[i]
			break
		}
	}
	if verifierView == nil || verifierView.Status != "working" || verifierView.Activity != "bswarm_read" {
		t.Fatalf("expected verifier live status=working activity=bswarm_read from T3 SQLite, got %#v", verifierView)
	}

	// 9. Hive Board HTTP /api/swarms & /api/swarm?conversationId=...
	reader := t3driver.NewSQLiteReader(dbPath)
	defer reader.Close()
	boardSrv := board.NewServer(board.Config{
		BridgeSwarmRoot: filepath.Join(home, "swarms"),
		AGYBrainRoots:   []string{},
		LiveStatus:      &t3LiveStatusAdapter{reader: reader},
	})
	ts := httptest.NewServer(boardSrv.Handler())
	defer ts.Close()

	resp, err := http.Get(ts.URL + "/api/swarms")
	if err != nil {
		t.Fatalf("GET /api/swarms: %v", err)
	}
	defer resp.Body.Close()
	var swarmsPayload struct {
		Swarms []struct {
			SwarmID string `json:"swarmId"`
			Title   string `json:"title"`
			Source  string `json:"source"`
		} `json:"swarms"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&swarmsPayload); err != nil {
		t.Fatalf("decode /api/swarms: %v", err)
	}
	if len(swarmsPayload.Swarms) != 1 || swarmsPayload.Swarms[0].SwarmID != swarmID {
		t.Fatalf("unexpected /api/swarms payload: %+v", swarmsPayload)
	}

	resp2, err := http.Get(ts.URL + "/api/swarm?conversationId=" + swarmID)
	if err != nil {
		t.Fatalf("GET /api/swarm: %v", err)
	}
	defer resp2.Body.Close()
	var swarmPayload map[string]any
	if err := json.NewDecoder(resp2.Body).Decode(&swarmPayload); err != nil {
		t.Fatalf("decode /api/swarm: %v", err)
	}
	rawJSON, _ := json.Marshal(swarmPayload)
	if !strings.Contains(string(rawJSON), "T3 Cross-Model E2E") || !strings.Contains(string(rawJSON), "bswarm_read") {
		t.Fatalf("expected title and live T3 SQLite activity in /api/swarm payload:\n%s", string(rawJSON))
	}
}

// TestFullChainStandaloneCLIMultiAgentFlow exercises standalone CLI multi-agent orchestration:
// init (driver=cli) -> add author (real subprocess + git worktree) & verifier (real subprocess) ->
// author posts @verifier [done] -> Wake triggers verifier follow-up turn ->
// verifier reads board & posts @coordinator [done] -> kill cleans up worktree cleanly.
func TestFullChainStandaloneCLIMultiAgentFlow(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}

	home := t.TempDir()
	repoDir := initTempGitRepo(t)
	testBin, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}

	cliDrv := clidriver.NewDriver(clidriver.Config{
		WorktreeBase: filepath.Join(home, "worktrees"),
		LogDir:       filepath.Join(home, "logs"),
		CommandBuilder: func(req driver.SpawnRequest, _ string) (string, []string, error) {
			// Launch this test binary in helper-subprocess mode so it works identically on macOS/Linux/Windows.
			return testBin, []string{"-test.run=^TestCLIWorkerHelperProcess$", "--", home, req.SwarmID, req.Name}, nil
		},
	})

	// Make helper subprocess recognize it should run as a worker.
	t.Setenv("BSWARM_HELPER_WORKER", "1")

	ctx := context.Background()
	h := mcp.NewHandler(home).WithDrivers(map[string]driver.Driver{
		"cli": cliDrv,
	})

	swarmID := "cli-e2e-swarm"

	// 1. init (driver=cli, workdir=repoDir)
	if _, err := h.HandleManage(ctx, mcp.ManageArgs{
		SwarmID: swarmID,
		Action:  "init",
		Title:   "Standalone CLI E2E",
		Driver:  "cli",
		Workdir: repoDir,
	}); err != nil {
		t.Fatalf("init failed: %v", err)
	}

	// 2. add verifier first (spawns helper subprocess, parks via wait --timeout 0, exits)
	verAdd, err := h.HandleManage(ctx, mcp.ManageArgs{
		SwarmID:       swarmID,
		Action:        "add",
		Name:          "verifier",
		Model:         "claude-sonnet-4",
		WorkspaceMode: "inherit",
		Brief:         "Wait for author and verify output",
	})
	if err != nil {
		t.Fatalf("add verifier failed: %v", err)
	}
	if verAdd.PID <= 0 {
		t.Fatalf("expected verifier PID > 0, got %d", verAdd.PID)
	}

	// Wait briefly until verifier's initial turn parks and exits cleanly.
	waitUntil(t, 5*time.Second, func() bool {
		st, err := cliDrv.Status(ctx, driver.StatusRequest{SwarmID: swarmID, Name: "verifier"})
		return err == nil && st.State == "stopped"
	})

	// 3. add author with workspace_mode=share (creates git worktree + spawns real subprocess)
	authAdd, err := h.HandleManage(ctx, mcp.ManageArgs{
		SwarmID:       swarmID,
		Action:        "add",
		Name:          "author",
		Model:         "gpt-5.4",
		WorkspaceMode: "share",
		Brief:         "Create feature.txt in worktree and report done",
	})
	if err != nil {
		t.Fatalf("add author failed: %v", err)
	}
	if authAdd.PID <= 0 || authAdd.WorktreePath == "" {
		t.Fatalf("expected author PID and WorktreePath, got pid=%d wt=%q", authAdd.PID, authAdd.WorktreePath)
	}

	// Wait for author subprocess to create feature.txt in its worktree and post @verifier [done].
	waitUntil(t, 5*time.Second, func() bool {
		readRes, err := h.HandleRead(ctx, mcp.ReadArgs{SwarmID: swarmID, Limit: 20})
		if err != nil {
			return false
		}
		for _, m := range readRes.Messages {
			if m.Agent == "author" && strings.Contains(m.Text, "@verifier [done]") {
				return true
			}
		}
		return false
	})

	if _, err := os.Stat(filepath.Join(authAdd.WorktreePath, "feature.txt")); err != nil {
		t.Fatalf("expected author subprocess to create feature.txt in worktree %s: %v", authAdd.WorktreePath, err)
	}

	// 4. Coordinator relays/posts @verifier nudge through driver-wired handler -> triggers cliDrv.Wake ->
	// respawns verifier subprocess with BSWARM_WAKE_SEQ -> verifier reads board and posts @coordinator [done]!
	postRes, err := h.HandlePost(ctx, mcp.PostArgs{
		SwarmID: swarmID,
		Agent:   "coordinator",
		Text:    "@verifier please verify author's feature.txt",
	})
	if err != nil {
		t.Fatalf("coordinator post failed: %v", err)
	}
	if len(postRes.WakeTargets) != 1 || postRes.WakeTargets[0].Name != "verifier" {
		t.Fatalf("expected verifier in wake_targets, got %#v", postRes.WakeTargets)
	}

	// Wait for woken verifier subprocess to post @coordinator [done].
	waitUntil(t, 5*time.Second, func() bool {
		readRes, err := h.HandleRead(ctx, mcp.ReadArgs{SwarmID: swarmID, Limit: 30})
		if err != nil {
			return false
		}
		for _, m := range readRes.Messages {
			if m.Agent == "verifier" && strings.Contains(m.Text, "@coordinator [done]") {
				return true
			}
		}
		return false
	})

	// 5. Kill author & verifier -> verifies worktree cleanup!
	if _, err := h.HandleManage(ctx, mcp.ManageArgs{SwarmID: swarmID, Action: "kill", Name: "author"}); err != nil {
		t.Fatalf("kill author failed: %v", err)
	}
	if _, err := h.HandleManage(ctx, mcp.ManageArgs{SwarmID: swarmID, Action: "kill", Name: "verifier"}); err != nil {
		t.Fatalf("kill verifier failed: %v", err)
	}
	if _, err := os.Stat(authAdd.WorktreePath); !os.IsNotExist(err) {
		t.Fatalf("expected author worktree %s to be cleaned up on kill, stat err=%v", authAdd.WorktreePath, err)
	}
}

// TestCLIWorkerHelperProcess is invoked as a subprocess by TestFullChainStandaloneCLIMultiAgentFlow.
func TestCLIWorkerHelperProcess(t *testing.T) {
	if os.Getenv("BSWARM_HELPER_WORKER") != "1" {
		return
	}
	// Parse args after "--": <home> <swarmID> <agentName>
	var helperArgs []string
	for i, a := range os.Args {
		if a == "--" && i+1 < len(os.Args) {
			helperArgs = os.Args[i+1:]
			break
		}
	}
	if len(helperArgs) < 3 {
		return
	}
	home, swarmID, agentName := helperArgs[0], helperArgs[1], helperArgs[2]
	wakeSeq := os.Getenv("BSWARM_WAKE_SEQ")

	ctx := context.Background()
	var out, errBuf bytes.Buffer

	switch agentName {
	case "author":
		// Write a file inside the current working directory (the git worktree!).
		if err := os.WriteFile("feature.txt", []byte("implemented by author\n"), 0o644); err != nil {
			t.Fatalf("write feature.txt: %v", err)
		}
		if err := run(ctx, []string{"--home", home, "post", "--swarm", swarmID, "--agent", "author", "--text", "@verifier [done] feature.txt written in worktree"}, &out, &errBuf); err != nil {
			t.Fatalf("author post failed: %v (%s)", err, errBuf.String())
		}
	case "verifier":
		if wakeSeq == "" {
			// Initial turn: park on the board and exit.
			if err := run(ctx, []string{"--home", home, "wait", "--swarm", swarmID, "--agent", "verifier", "--timeout", "0"}, &out, &errBuf); err != nil {
				t.Fatalf("verifier initial wait failed: %v (%s)", err, errBuf.String())
			}
			return
		}
		// Woken turn: read board and post @coordinator [done].
		if err := run(ctx, []string{"--home", home, "read", "--swarm", swarmID, "--agent", "verifier", "--limit", "20"}, &out, &errBuf); err != nil {
			t.Fatalf("verifier read failed: %v (%s)", err, errBuf.String())
		}
		out.Reset()
		errBuf.Reset()
		if err := run(ctx, []string{"--home", home, "post", "--swarm", swarmID, "--agent", "verifier", "--text", "@coordinator [done] verified on wake #" + wakeSeq}, &out, &errBuf); err != nil {
			t.Fatalf("verifier post failed: %v (%s)", err, errBuf.String())
		}
	}
}

func seedTestT3SQLite(t *testing.T, threads map[string]struct {
	runStatus string
	activity  string
}) string {
	t.Helper()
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
		t.Fatalf("create sqlite schema: %v", err)
	}

	i := 0
	for tid, info := range threads {
		i++
		if _, err := db.Exec(
			`INSERT INTO orchestration_v2_projection_runs VALUES (?, ?, 1, 'codex', ?, '2026-12-30T15:00:00Z', NULL, '{}')`,
			"run-"+tid, tid, info.runStatus,
		); err != nil {
			t.Fatalf("insert run: %v", err)
		}
		if _, err := db.Exec(
			`INSERT INTO orchestration_v2_projection_turn_items VALUES (?, ?, 1, 'dynamic_tool', 'running', '2026-12-30T15:00:05Z', ?)`,
			"ti-"+tid, tid, `{"toolName":"`+info.activity+`"}`,
		); err != nil {
			t.Fatalf("insert turn_item: %v", err)
		}
	}
	return dbPath
}

func initTempGitRepo(t *testing.T) string {
	t.Helper()
	repoDir := filepath.Join(t.TempDir(), "repo")
	if err := os.MkdirAll(repoDir, 0o755); err != nil {
		t.Fatal(err)
	}
	runGit := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", repoDir}, args...)...)
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=test",
			"GIT_AUTHOR_EMAIL=test@example.com",
			"GIT_COMMITTER_NAME=test",
			"GIT_COMMITTER_EMAIL=test@example.com",
		)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v failed: %v (%s)", args, err, string(out))
		}
	}
	runGit("init")
	if err := os.WriteFile(filepath.Join(repoDir, "README.md"), []byte("repo\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit("add", "README.md")
	runGit("commit", "-m", "initial")
	return repoDir
}

func waitUntil(t *testing.T, timeout time.Duration, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("condition not met within %s", timeout)
}

func TestCLIOwnedPathsSoftFeedbackScopedReadAndLoopEscalation(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}

	home := t.TempDir()
	repoDir := initTempGitRepo(t)
	ctx := context.Background()

	execCLI := func(args ...string) string {
		t.Helper()
		var out, errBuf bytes.Buffer
		if err := run(ctx, args, &out, &errBuf); err != nil {
			t.Fatalf("run(%v) failed: %v\nstderr: %s", args, err, errBuf.String())
		}
		return out.String()
	}

	swarmID := "guard-cli-e2e"

	// 1. Init swarm with repoDir as workdir and t3 driver.
	_ = execCLI("--home", home, "manage", "--action", "init", "--swarm", swarmID,
		"--title", "Guardrails & Scoped Read CLI E2E", "--driver", "t3",
		"--workdir", repoDir, "--t3-thread-id", "th-coord")

	// 2. Add author with repeatable + comma-separated --owned-paths, and verifier.
	_ = execCLI("--home", home, "manage", "--action", "add", "--swarm", swarmID,
		"--name", "author", "--t3-thread-id", "th-author",
		"--owned-paths", "internal/swarm/,internal/mcp/*",
		"--owned-paths", "internal/driver/driver.go",
		"--brief", "Own core packages")
	_ = execCLI("--home", home, "manage", "--action", "add", "--swarm", swarmID,
		"--name", "verifier", "--t3-thread-id", "th-verifier",
		"--brief", "Verify author changes")

	// Verify owned_paths persisted and visible in status.
	statusOut := execCLI("--home", home, "manage", "--action", "status", "--swarm", swarmID)
	var statusRes mcp.ManageResult
	if err := json.Unmarshal([]byte(statusOut), &statusRes); err != nil {
		t.Fatalf("unmarshal status: %v", err)
	}
	var authorView *mcp.MemberStatusView
	for i := range statusRes.Members {
		if statusRes.Members[i].Name == "author" {
			authorView = &statusRes.Members[i]
		}
	}
	wantOwned := []string{"internal/swarm/", "internal/mcp/*", "internal/driver/driver.go"}
	if authorView == nil || !reflect.DeepEqual(authorView.OwnedPaths, wantOwned) {
		t.Fatalf("expected author OwnedPaths=%v, got %+v", wantOwned, authorView)
	}

	// Update owned_paths via bind.
	_ = execCLI("--home", home, "manage", "--action", "bind", "--swarm", swarmID,
		"--name", "author", "--owned-paths", "internal/swarm/")

	// 3. Modify an owned file and an out-of-scope file in repoDir, then post [done].
	if err := os.MkdirAll(filepath.Join(repoDir, "internal", "swarm"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repoDir, "internal", "swarm", "ok.go"), []byte("package swarm\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repoDir, "README.md"), []byte("edited outside owned_paths\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	doneOut := execCLI("--home", home, "post", "--swarm", swarmID, "--agent", "author",
		"--text", "@verifier [done] ready for review")
	var doneRes mcp.PostResult
	if err := json.Unmarshal([]byte(doneOut), &doneRes); err != nil {
		t.Fatalf("unmarshal doneRes: %v\n%s", err, doneOut)
	}
	if doneRes.Status != "posted" || !doneRes.IsDone {
		t.Fatalf("expected non-blocking posted [done], got %+v", doneRes)
	}
	if !reflect.DeepEqual(doneRes.OutOfScopeFiles, []string{"README.md"}) {
		t.Fatalf("expected out_of_scope_files=[README.md], got %v", doneRes.OutOfScopeFiles)
	}
	if len(doneRes.WakeInstructions) != 1 || !strings.Contains(doneRes.WakeInstructions[0].Params["message"].(string), "[ownership-note]") {
		t.Fatalf("expected [ownership-note] in wake instruction, got %+v", doneRes.WakeInstructions)
	}

	// 4. Scoped reads via CLI flags (--mentions-only, --channel, --brief-only).
	_ = execCLI("--home", home, "post", "--swarm", swarmID, "--agent", "verifier",
		"--channel", "ops", "--text", "@coordinator ops telemetry")

	// --mentions-only for author: gets seq 1 (brief to author) and seq 3 (sent by author), skips seq 2 (brief to verifier) and seq 4 (ops to coord).
	scopedOut := execCLI("--home", home, "read", "--swarm", swarmID, "--agent", "author", "--mentions-only")
	var scopedRes mcp.ReadResult
	if err := json.Unmarshal([]byte(scopedOut), &scopedRes); err != nil {
		t.Fatalf("unmarshal scopedRes: %v", err)
	}
	if scopedRes.Head != 4 || len(scopedRes.Messages) != 2 || scopedRes.Messages[0].Seq != 1 || scopedRes.Messages[1].Seq != 3 {
		t.Fatalf("unexpected --mentions-only read result: %+v", scopedRes)
	}

	// --channel ops -> only seq 4.
	opsOut := execCLI("--home", home, "read", "--swarm", swarmID, "--channel", "ops")
	var opsRes mcp.ReadResult
	if err := json.Unmarshal([]byte(opsOut), &opsRes); err != nil {
		t.Fatalf("unmarshal opsRes: %v", err)
	}
	if opsRes.Head != 4 || len(opsRes.Messages) != 1 || opsRes.Messages[0].Seq != 4 {
		t.Fatalf("unexpected --channel ops read result: %+v", opsRes)
	}

	// --brief-only --channel main -> seq 1 and seq 2.
	briefOut := execCLI("--home", home, "read", "--swarm", swarmID, "--channel", "main", "--brief-only")
	var briefRes mcp.ReadResult
	if err := json.Unmarshal([]byte(briefOut), &briefRes); err != nil {
		t.Fatalf("unmarshal briefRes: %v", err)
	}
	if briefRes.Head != 4 || len(briefRes.Messages) != 2 || briefRes.Messages[0].Seq != 1 || briefRes.Messages[1].Seq != 2 {
		t.Fatalf("unexpected --brief-only --channel main read result: %+v", briefRes)
	}

	// 5. Ping-pong loop auto-escalation via CLI (author <-> verifier for 5 alternating turns).
	// seq 3 was already author -> @verifier, and seq 4 was verifier -> @coordinator (breaks streak for verifier).
	// Start fresh 5 alternating turns:
	pingPong := []struct {
		agent string
		text  string
	}{
		{"author", "@verifier round 1"},
		{"verifier", "@author round 2"},
		{"author", "@verifier round 3"},
		{"verifier", "@author round 4"},
	}
	for i, turn := range pingPong {
		out := execCLI("--home", home, "post", "--swarm", swarmID, "--agent", turn.agent, "--text", turn.text)
		var pr mcp.PostResult
		if err := json.Unmarshal([]byte(out), &pr); err != nil {
			t.Fatalf("unmarshal pingPong %d: %v", i+1, err)
		}
		if pr.LoopEscalated {
			t.Fatalf("did not expect escalation on round %d: %+v", i+1, pr)
		}
	}

	// 5th consecutive alternating turn -> non-blocking post + auto-escalated to coordinator with [loop-hint].
	out5 := execCLI("--home", home, "post", "--swarm", swarmID, "--agent", "author", "--text", "@verifier round 5")
	var pr5 mcp.PostResult
	if err := json.Unmarshal([]byte(out5), &pr5); err != nil {
		t.Fatalf("unmarshal pr5: %v\n%s", err, out5)
	}
	if pr5.Status != "posted" || !pr5.LoopEscalated || pr5.LoopReason == "" {
		t.Fatalf("expected non-blocking loop escalation on round 5, got %+v", pr5)
	}
	hasCoordHint := false
	for _, inst := range pr5.WakeInstructions {
		if inst.Params["threadId"] == "th-coord" && strings.Contains(inst.Params["message"].(string), "[loop-hint]") {
			hasCoordHint = true
		}
	}
	if !hasCoordHint {
		t.Fatalf("expected coordinator [loop-hint] wake instruction, got %+v", pr5.WakeInstructions)
	}
}

type stubCLIDriver struct {
	wakeReqs []driver.WakeRequest
}

func (s *stubCLIDriver) Name() string { return "cli" }
func (s *stubCLIDriver) Spawn(_ context.Context, _ driver.SpawnRequest) (driver.SpawnResult, error) {
	return driver.SpawnResult{}, nil
}
func (s *stubCLIDriver) Wake(_ context.Context, req driver.WakeRequest) (driver.WakeResult, error) {
	s.wakeReqs = append(s.wakeReqs, req)
	return driver.WakeResult{Delivered: true, SessionID: "sess-nudge-2"}, nil
}
func (s *stubCLIDriver) Status(_ context.Context, _ driver.StatusRequest) (driver.StatusResult, error) {
	return driver.StatusResult{State: "waiting"}, nil
}
func (s *stubCLIDriver) Kill(_ context.Context, _ driver.KillRequest) error { return nil }

func TestBoardStallCallbackLogsAndWakesCLITarget(t *testing.T) {
	home := t.TempDir()
	st := swarm.NewStore(home, "stall-cli-1")
	if err := st.Init(swarm.SwarmMeta{Driver: "cli"}, "Stall Test", nil); err != nil {
		t.Fatalf("init: %v", err)
	}
	if err := st.UpsertMember("worker", &swarm.MemberRecord{
		Role:      swarm.RoleWorker,
		Driver:    "cli",
		SessionID: "sess-1",
	}); err != nil {
		t.Fatalf("upsert: %v", err)
	}

	var stderr bytes.Buffer
	stub := &stubCLIDriver{}
	cb := buildBoardStallCallback(home, &stderr, stub)
	cb(context.Background(), board.StallReport{
		SwarmID:          "stall-cli-1",
		Stalled:          true,
		Kind:             board.StallKindUnansweredMention,
		Target:           "worker",
		IdleSeconds:      240,
		HeadSeq:          3,
		Reason:           "worker did not reply to #3",
		SuggestedMessage: "@worker please respond to #3",
	})

	if !strings.Contains(stderr.String(), "[stall] swarm=stall-cli-1") {
		t.Fatalf("expected stall log on stderr, got: %q", stderr.String())
	}
	if len(stub.wakeReqs) != 1 || stub.wakeReqs[0].Name != "worker" || stub.wakeReqs[0].SessionID != "sess-1" {
		t.Fatalf("expected cli Wake for worker with sess-1, got: %+v", stub.wakeReqs)
	}
	mf, err := st.ReadMembers()
	if err != nil || mf.Members["worker"].SessionID != "sess-nudge-2" {
		t.Fatalf("expected updated SessionID=sess-nudge-2, got %+v, err=%v", mf.Members["worker"], err)
	}
}

func TestCLIDependsOnAutoUnlockPreVerifyAndContextFiles(t *testing.T) {
	home := t.TempDir()
	workdir := t.TempDir()
	if err := os.WriteFile(filepath.Join(workdir, "README.md"), []byte("# CLI Context\nWarm snapshot content\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(workdir, "api.txt"), []byte("Endpoint: /api/v1\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	ctx := context.Background()
	execCLI := func(args ...string) string {
		t.Helper()
		var out, errBuf bytes.Buffer
		if err := run(ctx, args, &out, &errBuf); err != nil {
			t.Fatalf("run(%v) failed: %v\nstderr: %s", args, err, errBuf.String())
		}
		return out.String()
	}

	swarmID := "dag-cli-e2e"

	// 1. Init with --context-files.
	_ = execCLI("--home", home, "manage", "--action", "init", "--swarm", swarmID,
		"--title", "DAG CLI E2E", "--driver", "t3", "--workdir", workdir,
		"--context-files", "README.md")

	// 2. Add worker-a with extra --context-files -> spawns immediately with merged [context-snapshot].
	addAOut := execCLI("--home", home, "manage", "--action", "add", "--swarm", swarmID,
		"--name", "worker-a", "--context-files", "api.txt", "--brief", "Implement API")
	var addARes mcp.ManageResult
	if err := json.Unmarshal([]byte(addAOut), &addARes); err != nil {
		t.Fatalf("unmarshal addARes: %v\n%s", err, addAOut)
	}
	if addARes.Status != "added" || addARes.Instruction == nil || addARes.Instruction.Tool != "delegate_task" {
		t.Fatalf("expected worker-a added with delegate_task, got %+v", addARes)
	}
	promptA, _ := addARes.Instruction.Params["prompt"].(string)
	if !strings.Contains(promptA, "[context-snapshot]") || !strings.Contains(promptA, "Warm snapshot content") || !strings.Contains(promptA, "Endpoint: /api/v1") {
		t.Fatalf("expected merged [context-snapshot] in worker-a delegate_task prompt, got:\n%s", promptA)
	}

	// Board must not contain [context-snapshot].
	readOut := execCLI("--home", home, "read", "--swarm", swarmID)
	if strings.Contains(readOut, "[context-snapshot]") {
		t.Fatalf("board.jsonl must not be bloated with [context-snapshot]:\n%s", readOut)
	}

	// 3. Add verifier with --depends-on worker-a and --pre-verify-cmd -> queued!
	addVerOut := execCLI("--home", home, "manage", "--action", "add", "--swarm", swarmID,
		"--name", "verifier", "--depends-on", "worker-a",
		"--pre-verify-cmd", "echo cli-preverify-green",
		"--brief", "Verify worker-a output")
	var addVerRes mcp.ManageResult
	if err := json.Unmarshal([]byte(addVerOut), &addVerRes); err != nil {
		t.Fatalf("unmarshal addVerRes: %v\n%s", err, addVerOut)
	}
	if addVerRes.Status != "queued" || addVerRes.Instruction != nil {
		t.Fatalf("expected verifier queued without instruction, got %+v", addVerRes)
	}

	// 4. worker-a posts [done] -> verifier auto-unlocks with [pre-verify] + [context-snapshot] in delegate_task instruction!
	doneOut := execCLI("--home", home, "post", "--swarm", swarmID, "--agent", "worker-a",
		"--text", "@coordinator [done] API implemented")
	var doneRes mcp.PostResult
	if err := json.Unmarshal([]byte(doneOut), &doneRes); err != nil {
		t.Fatalf("unmarshal doneRes: %v\n%s", err, doneOut)
	}
	if !reflect.DeepEqual(doneRes.UnlockedMembers, []string{"verifier"}) {
		t.Fatalf("expected unlocked_members=[verifier], got %v", doneRes.UnlockedMembers)
	}
	foundVerDelegate := false
	for _, inst := range doneRes.WakeInstructions {
		if inst.Tool == "delegate_task" && inst.Params["name"] == "verifier" {
			prompt, _ := inst.Params["prompt"].(string)
			if strings.Contains(prompt, "[pre-verify]") && strings.Contains(prompt, "cli-preverify-green") && strings.Contains(prompt, "[context-snapshot]") {
				foundVerDelegate = true
			}
		}
	}
	if !foundVerDelegate {
		t.Fatalf("expected delegate_task for verifier with [pre-verify] and [context-snapshot], got %+v", doneRes.WakeInstructions)
	}
}

func TestVersionPrintsCachedUpgradeHint(t *testing.T) {
	t.Setenv("BSWARM_NO_UPDATE_CHECK", "")
	home := t.TempDir()
	releases := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"tag_name":"v999999.0.0"}`))
	}))
	result := (update.Checker{Endpoint: releases.URL}).Check(context.Background(), home, Version, true)
	releases.Close()
	if !result.UpdateAvailable {
		t.Fatalf("failed to seed update cache: %+v", result)
	}

	var stdout, stderr bytes.Buffer
	if err := run(context.Background(), []string{"--home", home, "version"}, &stdout, &stderr); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(stdout.String()), "\n")
	if len(lines) != 2 || !strings.HasPrefix(lines[0], "bswarm "+Version+" ") ||
		lines[1] != "Update available: v999999.0.0 -> pip install -U bridgeswarm  or  curl -fsSL https://raw.githubusercontent.com/cooodyli/bridgeSwarm/main/scripts/install.sh | sh -s -- --setup" {
		t.Fatalf("unexpected version output: %q", stdout.String())
	}
}
