package swarm

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestMatchOwnedPathAndFilterOutOfScope(t *testing.T) {
	cases := []struct {
		file string
		pat  string
		want bool
	}{
		{"internal/swarm/guard.go", "internal/swarm/", true},
		{"internal/swarm/sub/a.go", "internal/swarm/", true},
		{"internal/swarm/guard.go", "internal/swarm", true},
		{"internal/swarm_extra/a.go", "internal/swarm", false},
		{"internal/swarm/guard.go", "internal/swarm/**", true},
		{"internal/driver/driver.go", "internal/driver/driver.go", true},
		{"internal/driver/cli/cli.go", "internal/driver/driver.go", false},
		{"internal/mcp/tools.go", "internal/mcp/*", true},
		{"internal/mcp/tools.go", "internal/mcp/*.go", true},
		{"internal/mcp/README.md", "internal/mcp/*.go", false},
		{"internal/swarm/guard.go", "*.go", true},
		{"README.md", "*.go", false},
		{"./internal/swarm/store.go", "./internal/swarm/", true},
	}
	for _, tc := range cases {
		if got := MatchOwnedPath(tc.file, tc.pat); got != tc.want {
			t.Errorf("MatchOwnedPath(%q, %q) = %v, want %v", tc.file, tc.pat, got, tc.want)
		}
	}

	changed := []string{
		"internal/swarm/guard.go",
		"./internal/mcp/tools.go",
		"internal/driver/driver.go",
		"cmd/bswarm/main.go",
		"internal/board/server.go",
		"cmd/bswarm/main.go", // duplicate
	}
	owned := []string{"internal/swarm/", "internal/mcp/*", "internal/driver/driver.go"}
	got := FilterOutOfScopePaths(changed, owned)
	want := []string{"cmd/bswarm/main.go", "internal/board/server.go"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("FilterOutOfScopePaths() = %v, want %v", got, want)
	}
}

func runGitTest(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=test",
		"GIT_AUTHOR_EMAIL=test@example.com",
		"GIT_COMMITTER_NAME=test",
		"GIT_COMMITTER_EMAIL=test@example.com",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v failed: %v\n%s", args, err, string(out))
	}
}

func writeTestFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", path, err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func TestCheckWorkspaceOwnershipWithGitRepo(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}

	// 1. Non-git directory fails open silently (returns nil).
	nonGit := t.TempDir()
	writeTestFile(t, filepath.Join(nonGit, "cmd/bswarm/main.go"), "package main\n")
	if got := CheckWorkspaceOwnership(nonGit, []string{"internal/swarm/"}); len(got) != 0 {
		t.Fatalf("expected nil for non-git dir, got %v", got)
	}

	// 2. Unborn HEAD git repo still detects untracked out-of-scope files.
	unborn := t.TempDir()
	runGitTest(t, unborn, "init")
	writeTestFile(t, filepath.Join(unborn, "internal/swarm/ok.go"), "package swarm\n")
	writeTestFile(t, filepath.Join(unborn, "cmd/bswarm/outside.go"), "package main\n")
	gotUnborn := CheckWorkspaceOwnership(unborn, []string{"internal/swarm/"})
	if !reflect.DeepEqual(gotUnborn, []string{"cmd/bswarm/outside.go"}) {
		t.Fatalf("unborn repo out-of-scope = %v, want [cmd/bswarm/outside.go]", gotUnborn)
	}

	// 3. Committed git repo with tracked modifications + untracked files.
	repo := t.TempDir()
	runGitTest(t, repo, "init")
	writeTestFile(t, filepath.Join(repo, "internal/swarm/store.go"), "package swarm\n// v1\n")
	writeTestFile(t, filepath.Join(repo, "internal/board/view.go"), "package board\n// v1\n")
	runGitTest(t, repo, "add", ".")
	runGitTest(t, repo, "commit", "-m", "initial")

	// Clean repo -> no out-of-scope files.
	if got := CheckWorkspaceOwnership(repo, []string{"internal/swarm/"}); len(got) != 0 {
		t.Fatalf("expected clean repo to have no out-of-scope files, got %v", got)
	}

	// Modify owned file + out-of-scope tracked file + create out-of-scope untracked file + owned untracked file.
	writeTestFile(t, filepath.Join(repo, "internal/swarm/store.go"), "package swarm\n// v2\n")
	writeTestFile(t, filepath.Join(repo, "internal/swarm/new.go"), "package swarm\n")
	writeTestFile(t, filepath.Join(repo, "internal/board/view.go"), "package board\n// v2\n")
	writeTestFile(t, filepath.Join(repo, "cmd/bswarm/extra.go"), "package main\n")

	got := CheckWorkspaceOwnership(repo, []string{"internal/swarm/"})
	want := []string{"cmd/bswarm/extra.go", "internal/board/view.go"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("CheckWorkspaceOwnership() = %v, want %v", got, want)
	}

	note := FormatOwnershipNote("core-guard", got)
	if !strings.Contains(note, "[ownership-note]") || !strings.Contains(note, "cmd/bswarm/extra.go") {
		t.Fatalf("unexpected ownership note: %q", note)
	}
}

func TestDetectPingPongLoop(t *testing.T) {
	mk := func(seq int, agent, text string, mentions ...string) BoardMessage {
		return BoardMessage{
			Seq:      seq,
			Agent:    agent,
			Text:     text,
			Mentions: mentions,
		}
	}

	// 4 alternating turns -> below DefaultLoopThreshold (5).
	msgs4 := []BoardMessage{
		mk(1, "alpha", "@beta please check", "beta"),
		mk(2, "beta", "@alpha fix lint", "alpha"),
		mk(3, "alpha", "@beta [done] fixed lint", "beta"),
		mk(4, "beta", "@alpha still failing", "alpha"),
	}
	if det := DetectPingPongLoop(msgs4, msgs4[len(msgs4)-1], DefaultLoopThreshold); det.Detected {
		t.Fatalf("did not expect loop at 4 turns, got %+v", det)
	}

	// 5th alternating turn (even with unrelated gamma chatter interleaved) -> detected!
	msgs5 := []BoardMessage{
		mk(1, "alpha", "@beta please check", "beta"),
		mk(2, "beta", "@alpha fix lint", "alpha"),
		mk(3, "gamma", "@delta unrelated update", "delta"),
		mk(4, "alpha", "@beta [done] fixed lint", "beta"),
		mk(5, "beta", "@alpha still failing", "alpha"),
		mk(6, "alpha", "@beta tried again", "beta"),
	}
	det := DetectPingPongLoop(msgs5, msgs5[len(msgs5)-1], DefaultLoopThreshold)
	if !det.Detected || det.Turns != 5 || det.Pair != [2]string{"alpha", "beta"} || det.StartSeq != 1 || det.EndSeq != 6 {
		t.Fatalf("expected 5-turn loop between alpha and beta, got %+v", det)
	}
	if hint := FormatLoopHint(det); !strings.Contains(hint, "[loop-hint]") {
		t.Fatalf("unexpected loop hint: %q", hint)
	}

	// [done] completion handoff to a new peer -> does NOT trigger.
	handoff := append(append([]BoardMessage{}, msgs4...), mk(5, "alpha", "@shepherd [done] ready to land", "shepherd"))
	if det := DetectPingPongLoop(handoff, handoff[len(handoff)-1], DefaultLoopThreshold); det.Detected {
		t.Fatalf("expected [done] handoff to new peer not to trigger loop, got %+v", det)
	}

	// Coordinator intervention resets the consecutive streak.
	withCoord := append(append([]BoardMessage{}, msgs5...),
		mk(7, RoleCoordinator, "@alpha @beta pause and switch approach", "alpha", "beta"),
		mk(8, "beta", "@alpha acknowledged", "alpha"),
	)
	if det := DetectPingPongLoop(withCoord, withCoord[len(withCoord)-1], DefaultLoopThreshold); det.Detected {
		t.Fatalf("expected coordinator intervention to reset loop streak, got %+v", det)
	}

	// Back-and-forth with coordinator never triggers.
	coordChat := []BoardMessage{
		mk(1, "alpha", "@coordinator q1", "coordinator"),
		mk(2, RoleCoordinator, "@alpha a1", "alpha"),
		mk(3, "alpha", "@coordinator q2", "coordinator"),
		mk(4, RoleCoordinator, "@alpha a2", "alpha"),
		mk(5, "alpha", "@coordinator q3", "coordinator"),
	}
	if det := DetectPingPongLoop(coordChat, coordChat[len(coordChat)-1], DefaultLoopThreshold); det.Detected {
		t.Fatalf("expected coordinator conversation not to trigger loop, got %+v", det)
	}
}
