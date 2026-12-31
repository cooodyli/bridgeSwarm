package swarm

import (
	"context"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestRunPreVerifyPassFailTimeoutAndGitStat(t *testing.T) {
	ctx := context.Background()

	// 1. Empty command -> zero result, empty note.
	if res := RunPreVerify(ctx, "", "   ", 0); res.Command != "" || FormatPreVerifyNote(res) != "" {
		t.Fatalf("expected empty result for empty command, got %+v", res)
	}

	// 2. Passing command with >40 output lines -> keeps last 40 lines.
	resPass := RunPreVerify(ctx, t.TempDir(), "i=1; while [ $i -le 50 ]; do echo line-$i; i=$((i+1)); done", 5*time.Second)
	if resPass.ExitCode != 0 || resPass.TimedOut || resPass.Err != "" {
		t.Fatalf("expected passing pre-verify, got %+v", resPass)
	}
	lines := strings.Split(resPass.OutputTail, "\n")
	if len(lines) != DefaultPreVerifyTailLines || lines[0] != "line-11" || lines[len(lines)-1] != "line-50" {
		t.Fatalf("expected last 40 lines (line-11..line-50), got len=%d first=%q last=%q", len(lines), lines[0], lines[len(lines)-1])
	}
	notePass := FormatPreVerifyNote(resPass)
	if !strings.Contains(notePass, "[pre-verify]") || !strings.Contains(notePass, "status=PASS") {
		t.Fatalf("unexpected pass note: %q", notePass)
	}

	// 3. Failing command -> fails open with non-zero exit code.
	resFail := RunPreVerify(ctx, t.TempDir(), "echo oops >&2; exit 2", 5*time.Second)
	if resFail.ExitCode != 2 || resFail.TimedOut || !strings.Contains(resFail.OutputTail, "oops") {
		t.Fatalf("expected exit=2 with oops tail, got %+v", resFail)
	}
	if note := FormatPreVerifyNote(resFail); !strings.Contains(note, "status=FAIL") || !strings.Contains(note, "exit=2") {
		t.Fatalf("unexpected fail note: %q", note)
	}

	// 4. Timeout -> TimedOut=true, fails open.
	resTimeout := RunPreVerify(ctx, t.TempDir(), "sleep 5", 100*time.Millisecond)
	if !resTimeout.TimedOut || resTimeout.ExitCode != -1 {
		t.Fatalf("expected timed out result, got %+v", resTimeout)
	}
	if note := FormatPreVerifyNote(resTimeout); !strings.Contains(note, "status=TIMEOUT") {
		t.Fatalf("unexpected timeout note: %q", note)
	}

	// 5. Git diff --stat captured when in a git repo with modifications.
	if _, err := exec.LookPath("git"); err == nil {
		repo := t.TempDir()
		runGitTest(t, repo, "init")
		writeTestFile(t, filepath.Join(repo, "a.go"), "package a\n")
		runGitTest(t, repo, "add", ".")
		runGitTest(t, repo, "commit", "-m", "init")
		writeTestFile(t, filepath.Join(repo, "a.go"), "package a\n// changed\n")

		resGit := RunPreVerify(ctx, repo, "echo ok", 5*time.Second)
		if !strings.Contains(resGit.DiffStat, "a.go") {
			t.Fatalf("expected git diff --stat to include a.go, got %q", resGit.DiffStat)
		}
		if note := FormatPreVerifyNote(resGit); !strings.Contains(note, "diff_stat:") {
			t.Fatalf("expected diff_stat in formatted note: %q", note)
		}
	}
}
