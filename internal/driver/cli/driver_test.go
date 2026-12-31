package cli

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/cooodyli/bridgeSwarm/internal/driver"
)

func TestDefaultCommandBuilder(t *testing.T) {
	bin, args, err := DefaultCommandBuilder(driver.SpawnRequest{
		SwarmID:  "s1",
		Name:     "w1",
		Provider: "codex",
		Model:    "gpt-5.4",
		Brief:    "do work",
	}, "/tmp/work")
	if err != nil || bin != "codex" || len(args) < 4 {
		t.Fatalf("codex builder failed: bin=%q args=%v err=%v", bin, args, err)
	}

	bin, args, err = DefaultCommandBuilder(driver.SpawnRequest{
		SwarmID: "s1",
		Name:    "w2",
		Model:   "claude-sonnet-4",
		Brief:   "do work",
	}, "/tmp/work")
	if err != nil || bin != "claude" || len(args) < 2 {
		t.Fatalf("claude builder failed: bin=%q args=%v err=%v", bin, args, err)
	}

	bin, args, err = DefaultCommandBuilder(driver.SpawnRequest{
		SwarmID:  "s1",
		Name:     "w3",
		Provider: "gemini",
		Model:    "gemini-3-pro",
		Brief:    "do work",
	}, "/tmp/work")
	if err != nil || bin != "gemini" || len(args) < 2 {
		t.Fatalf("gemini builder failed: bin=%q args=%v err=%v", bin, args, err)
	}
}

func TestWorktreeAndSpawnLifecycle(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}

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
	if err := os.WriteFile(filepath.Join(repoDir, "README.md"), []byte("hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit("add", "README.md")
	runGit("commit", "-m", "initial")

	wtBase := filepath.Join(t.TempDir(), "worktrees")
	logDir := filepath.Join(t.TempDir(), "logs")

	d := NewDriver(Config{
		WorktreeBase: wtBase,
		LogDir:       logDir,
		CommandBuilder: func(_ driver.SpawnRequest, _ string) (string, []string, error) {
			if runtime.GOOS == "windows" {
				return "cmd", []string{"/C", "timeout", "/T", "5"}, nil
			}
			return "sleep", []string{"5"}, nil
		},
	})

	ctx := context.Background()
	res, err := d.Spawn(ctx, driver.SpawnRequest{
		SwarmID:   "swarm-test",
		Name:      "worker-a",
		Provider:  "codex",
		Workspace: "share",
		RepoDir:   repoDir,
	})
	if err != nil {
		t.Fatalf("Spawn failed: %v", err)
	}
	if res.PID <= 0 {
		t.Fatalf("expected positive PID, got %d", res.PID)
	}
	if res.WorktreePath == "" {
		t.Fatalf("expected worktree path")
	}
	if _, err := os.Stat(filepath.Join(res.WorktreePath, "README.md")); err != nil {
		t.Fatalf("expected README.md in worktree: %v", err)
	}

	st, err := d.Status(ctx, driver.StatusRequest{SwarmID: "swarm-test", Name: "worker-a"})
	if err != nil {
		t.Fatalf("Status failed: %v", err)
	}
	if st.State != "working" {
		t.Fatalf("expected working, got %q", st.State)
	}

	wake, err := d.Wake(ctx, driver.WakeRequest{SwarmID: "swarm-test", Name: "worker-a"})
	if err != nil || !wake.Delivered {
		t.Fatalf("expected Wake Delivered=true while running, got %+v err=%v", wake, err)
	}

	if err := d.Kill(ctx, driver.KillRequest{
		SwarmID:      "swarm-test",
		Name:         "worker-a",
		DeleteBranch: true,
	}); err != nil {
		t.Fatalf("Kill failed: %v", err)
	}

	if _, err := os.Stat(res.WorktreePath); !os.IsNotExist(err) {
		t.Fatalf("expected worktree %s to be removed, stat err=%v", res.WorktreePath, err)
	}
}

func TestWakeRespawnsExitedWorker(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script wake test uses /bin/sh")
	}

	markerFile := filepath.Join(t.TempDir(), "wake-marker.txt")
	var briefs []string
	d := NewDriver(Config{
		WorktreeBase: filepath.Join(t.TempDir(), "wt"),
		LogDir:       filepath.Join(t.TempDir(), "logs"),
		CommandBuilder: func(req driver.SpawnRequest, _ string) (string, []string, error) {
			briefs = append(briefs, req.Brief)
			// First turn exits immediately; wake turn writes marker with BSWARM_WAKE_SEQ.
			script := "printf '%s|%s\\n' \"$BSWARM_AGENT_NAME\" \"$BSWARM_WAKE_SEQ\" >> " + markerFile
			return "/bin/sh", []string{"-c", script}, nil
		},
	})

	ctx := context.Background()
	_, err := d.Spawn(ctx, driver.SpawnRequest{
		SwarmID:   "s-wake",
		Name:      "verifier",
		Provider:  "codex",
		Brief:     "Initial brief",
		Workspace: "inherit",
		RepoDir:   t.TempDir(),
	})
	if err != nil {
		t.Fatalf("Spawn failed: %v", err)
	}

	// Wait for first turn to exit.
	d.mu.Lock()
	wp1 := d.procs[procKey("s-wake", "verifier")]
	d.mu.Unlock()
	<-wp1.done

	wakeRes, err := d.Wake(ctx, driver.WakeRequest{
		SwarmID: "s-wake",
		Name:    "verifier",
		Seq:     42,
		Sender:  "author",
		Message: "@verifier [done] ready for check",
	})
	if err != nil {
		t.Fatalf("Wake failed: %v", err)
	}
	if !wakeRes.Delivered {
		t.Fatalf("expected Wake Delivered=true when respawning exited worker")
	}

	d.mu.Lock()
	wp2 := d.procs[procKey("s-wake", "verifier")]
	d.mu.Unlock()
	<-wp2.done

	if len(briefs) != 2 {
		t.Fatalf("expected 2 command invocations, got %d", len(briefs))
	}
	if got := briefs[1]; got == "" || !containsAll(got, "#42", "@author", "@verifier [done] ready for check") {
		t.Fatalf("unexpected wake prompt: %q", got)
	}
	raw, err := os.ReadFile(markerFile)
	if err != nil {
		t.Fatalf("read marker: %v", err)
	}
	if !containsAll(string(raw), "verifier|", "verifier|42") {
		t.Fatalf("unexpected marker output:\n%s", string(raw))
	}
}

func containsAll(s string, subs ...string) bool {
	for _, sub := range subs {
		if !containsStr(s, sub) {
			return false
		}
	}
	return true
}

func containsStr(s, sub string) bool {
	return len(sub) == 0 || (len(s) >= len(sub) && indexOf(s, sub) >= 0)
}

func indexOf(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}
