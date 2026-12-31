package cli

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/cooodyli/bridgeSwarm/internal/driver"
)

func TestDefaultResumeCommandBuilder(t *testing.T) {
	wakeReq := driver.WakeRequest{
		SwarmID: "sw-1",
		Name:    "worker-1",
		Seq:     7,
		Sender:  "coordinator",
		Message: "@worker-1 please check",
	}

	t.Run("claude with session_id and model", func(t *testing.T) {
		bin, args, err := DefaultResumeCommandBuilder(wakeReq, driver.SpawnRequest{
			Provider: "claude",
			Model:    "claude-sonnet-4-6",
		}, "550e8400-e29b-41d4-a716-446655440000", "/tmp/wt")
		if err != nil {
			t.Fatalf("unexpected err: %v", err)
		}
		if bin != "claude" {
			t.Fatalf("bin = %q, want claude", bin)
		}
		if len(args) != 6 || args[0] != "--resume" || args[1] != "550e8400-e29b-41d4-a716-446655440000" || args[2] != "-p" || args[4] != "--model" || args[5] != "claude-sonnet-4-6" {
			t.Fatalf("unexpected claude resume args: %v", args)
		}
		if !containsAll(args[3], "#7", "@coordinator", "@worker-1 please check") {
			t.Fatalf("unexpected prompt in args[3]: %q", args[3])
		}
	})

	t.Run("claude without session_id returns error", func(t *testing.T) {
		_, _, err := DefaultResumeCommandBuilder(wakeReq, driver.SpawnRequest{
			Provider: "claude",
		}, "", "/tmp/wt")
		if err == nil {
			t.Fatalf("expected error when claude session_id is empty")
		}
	})

	t.Run("codex with explicit session_id", func(t *testing.T) {
		bin, args, err := DefaultResumeCommandBuilder(wakeReq, driver.SpawnRequest{
			Provider: "codex",
			Model:    "gpt-5.4",
		}, "0195b6c0-7e4a-7000-8000-123456789abc", "/tmp/wt")
		if err != nil {
			t.Fatalf("unexpected err: %v", err)
		}
		if bin != "codex" {
			t.Fatalf("bin = %q, want codex", bin)
		}
		wantPrefix := []string{"exec", "resume", "--model", "gpt-5.4", "0195b6c0-7e4a-7000-8000-123456789abc"}
		if len(args) != 6 || !reflect.DeepEqual(args[:5], wantPrefix) {
			t.Fatalf("unexpected codex resume args: %v", args)
		}
	})

	t.Run("codex without session_id uses --last", func(t *testing.T) {
		bin, args, err := DefaultResumeCommandBuilder(wakeReq, driver.SpawnRequest{
			Provider: "codex",
		}, "", "/tmp/wt")
		if err != nil {
			t.Fatalf("unexpected err: %v", err)
		}
		if bin != "codex" {
			t.Fatalf("bin = %q, want codex", bin)
		}
		wantPrefix := []string{"exec", "resume", "--last"}
		if len(args) != 4 || !reflect.DeepEqual(args[:3], wantPrefix) {
			t.Fatalf("unexpected codex --last args: %v", args)
		}
	})

	t.Run("gemini with session_id and model", func(t *testing.T) {
		bin, args, err := DefaultResumeCommandBuilder(wakeReq, driver.SpawnRequest{
			Provider: "gemini",
			Model:    "gemini-2.5-pro",
		}, "gem-session-987654", "/tmp/wt")
		if err != nil {
			t.Fatalf("unexpected err: %v", err)
		}
		if bin != "gemini" {
			t.Fatalf("bin = %q, want gemini", bin)
		}
		if len(args) != 6 || args[0] != "--resume" || args[1] != "gem-session-987654" || args[2] != "-p" || args[4] != "-m" || args[5] != "gemini-2.5-pro" {
			t.Fatalf("unexpected gemini resume args: %v", args)
		}
	})

	t.Run("gemini without session_id returns error", func(t *testing.T) {
		_, _, err := DefaultResumeCommandBuilder(wakeReq, driver.SpawnRequest{
			Provider: "gemini",
		}, "", "/tmp/wt")
		if err == nil {
			t.Fatalf("expected error when gemini session_id is empty")
		}
	})
}

func TestDefaultCommandBuilderClaudeSessionID(t *testing.T) {
	bin, args, err := DefaultCommandBuilder(driver.SpawnRequest{
		SwarmID:  "s1",
		Name:     "w-claude",
		Provider: "claude",
		Model:    "claude-sonnet-4-6",
		ThreadID: "550e8400-e29b-41d4-a716-446655440000",
		Brief:    "build feature",
	}, "/tmp/work")
	if err != nil || bin != "claude" {
		t.Fatalf("claude builder failed: bin=%q args=%v err=%v", bin, args, err)
	}
	joined := strings.Join(args, " ")
	if !strings.Contains(joined, "--session-id 550e8400-e29b-41d4-a716-446655440000") {
		t.Fatalf("expected --session-id in claude args, got %v", args)
	}
	if !strings.Contains(joined, "--model claude-sonnet-4-6") {
		t.Fatalf("expected --model in claude args, got %v", args)
	}
}

func TestExtractSessionID(t *testing.T) {
	tests := []struct {
		name     string
		provider string
		content  string
		want     string
	}{
		{
			name:     "claude json stream",
			provider: "claude",
			content:  `{"type":"system","subtype":"init","session_id":"550e8400-e29b-41d4-a716-446655440000"}` + "\n",
			want:     "550e8400-e29b-41d4-a716-446655440000",
		},
		{
			name:     "codex plain header",
			provider: "codex",
			content:  "OpenAI Codex v0.1\nsession id: 0195b6c0-7e4a-7000-8000-123456789abc\nmodel: gpt-5.4\n",
			want:     "0195b6c0-7e4a-7000-8000-123456789abc",
		},
		{
			name:     "codex jsonl thread_id",
			provider: "codex",
			content:  `{"type":"thread.started","thread_id":"thr_abc123456"}` + "\n",
			want:     "thr_abc123456",
		},
		{
			name:     "codex ignores --last flag",
			provider: "codex",
			content:  "running codex exec resume --last\n",
			want:     "",
		},
		{
			name:     "gemini plain session id",
			provider: "gemini",
			content:  "Gemini CLI\nSession ID: gem-sess-20260401\n",
			want:     "gem-sess-20260401",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := ExtractSessionID(tc.provider, tc.content); got != tc.want {
				t.Fatalf("ExtractSessionID(%q) = %q, want %q", tc.provider, got, tc.want)
			}
		})
	}
}

func TestSessionPersistenceAcrossDriverInstances(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script test uses /bin/sh")
	}

	logDir := filepath.Join(t.TempDir(), "logs")
	workDir := t.TempDir()

	// Instance 1: simulates `bswarm add` spawning a codex worker that prints its session ID to stdout.
	d1 := NewDriver(Config{
		LogDir: logDir,
		CommandBuilder: func(_ driver.SpawnRequest, _ string) (string, []string, error) {
			return "/bin/sh", []string{"-c", `echo "session id: codex-sess-778899"`}, nil
		},
	})

	ctx := context.Background()
	spawnRes, err := d1.Spawn(ctx, driver.SpawnRequest{
		SwarmID:   "sw-cross",
		Name:      "author",
		Provider:  "codex",
		Model:     "gpt-5.4",
		Brief:     "initial task",
		Workspace: "inherit",
		RepoDir:   workDir,
	})
	if err != nil {
		t.Fatalf("Spawn failed: %v", err)
	}
	if spawnRes.PID <= 0 {
		t.Fatalf("expected positive PID")
	}

	// Wait for d1's process to exit and flush sidecar metadata.
	d1.mu.Lock()
	wp1 := d1.procs[procKey("sw-cross", "author")]
	d1.mu.Unlock()
	<-wp1.done

	// Verify sidecar file exists on disk with extracted session_id.
	rec, found, err := LoadSession(logDir, "sw-cross", "author")
	if err != nil || !found {
		t.Fatalf("LoadSession failed: found=%v err=%v", found, err)
	}
	if rec.Provider != "codex" || rec.SessionID != "codex-sess-778899" || rec.Workdir != workDir || rec.Model != "gpt-5.4" {
		t.Fatalf("unexpected sidecar record: %+v", rec)
	}

	// Instance 2: brand-new Driver (empty d2.procs), simulating a separate `bswarm post` CLI invocation.
	var gotResumeSessionID, gotResumeWorkdir, gotResumeModel string
	resumeCalled := false
	freshCalled := false

	d2 := NewDriver(Config{
		LogDir: logDir,
		CommandBuilder: func(_ driver.SpawnRequest, _ string) (string, []string, error) {
			freshCalled = true
			return "/bin/sh", []string{"-c", "echo fresh"}, nil
		},
		ResumeCommandBuilder: func(_ driver.WakeRequest, origReq driver.SpawnRequest, sessionID, wd string) (string, []string, error) {
			resumeCalled = true
			gotResumeSessionID = sessionID
			gotResumeWorkdir = wd
			gotResumeModel = origReq.Model
			return "/bin/sh", []string{"-c", "echo resumed"}, nil
		},
	})

	wakeRes, err := d2.Wake(ctx, driver.WakeRequest{
		SwarmID: "sw-cross",
		Name:    "author",
		Seq:     12,
		Sender:  "coordinator",
		Message: "@author please follow up",
	})
	if err != nil {
		t.Fatalf("d2.Wake failed: %v", err)
	}
	if !wakeRes.Delivered {
		t.Fatalf("expected Delivered=true")
	}
	if wakeRes.SessionID != "codex-sess-778899" {
		t.Fatalf("expected WakeResult.SessionID = %q, got %q", "codex-sess-778899", wakeRes.SessionID)
	}
	if !resumeCalled || freshCalled {
		t.Fatalf("expected resumeCalled=true and freshCalled=false, got resume=%v fresh=%v", resumeCalled, freshCalled)
	}
	if gotResumeSessionID != "codex-sess-778899" {
		t.Fatalf("resume sessionID = %q, want codex-sess-778899", gotResumeSessionID)
	}
	if gotResumeWorkdir != workDir {
		t.Fatalf("resume workdir = %q, want %q", gotResumeWorkdir, workDir)
	}
	if gotResumeModel != "gpt-5.4" {
		t.Fatalf("resume model = %q, want gpt-5.4", gotResumeModel)
	}

	// Kill should clean up the sidecar file.
	if err := d2.Kill(ctx, driver.KillRequest{SwarmID: "sw-cross", Name: "author"}); err != nil {
		t.Fatalf("Kill failed: %v", err)
	}
	if _, exists, _ := LoadSession(logDir, "sw-cross", "author"); exists {
		t.Fatalf("expected sidecar session file to be deleted on Kill")
	}
}

func TestSpawnClaudeReturnsSessionIDMetadata(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script test uses /bin/sh")
	}

	logDir := filepath.Join(t.TempDir(), "logs")
	var capturedThreadID string
	d := NewDriver(Config{
		LogDir: logDir,
		CommandBuilder: func(req driver.SpawnRequest, _ string) (string, []string, error) {
			capturedThreadID = req.ThreadID
			return "/bin/sh", []string{"-c", "echo ok"}, nil
		},
	})

	res, err := d.Spawn(context.Background(), driver.SpawnRequest{
		SwarmID:  "sw-claude",
		Name:     "coder",
		Provider: "claude",
		Model:    "claude-sonnet-4-6",
		RepoDir:  t.TempDir(),
	})
	if err != nil {
		t.Fatalf("Spawn failed: %v", err)
	}

	sid, _ := res.Metadata["session_id"].(string)
	if sid == "" {
		t.Fatalf("expected SpawnResult.Metadata[session_id] to be populated, got %+v", res.Metadata)
	}
	if res.SessionID != sid {
		t.Fatalf("expected SpawnResult.SessionID (%q) == Metadata[session_id] (%q)", res.SessionID, sid)
	}
	if capturedThreadID != sid {
		t.Fatalf("expected CommandBuilder req.ThreadID (%q) == Metadata[session_id] (%q)", capturedThreadID, sid)
	}

	d.mu.Lock()
	wp := d.procs[procKey("sw-claude", "coder")]
	d.mu.Unlock()
	<-wp.done
}

func TestWakeFallbackWhenResumeFails(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script test uses /bin/sh")
	}

	cases := []struct {
		name          string
		resumeBuilder func(req driver.WakeRequest, origReq driver.SpawnRequest, sessionID, workdir string) (string, []string, error)
	}{
		{
			name: "resume builder error falls back to fresh spawn",
			resumeBuilder: func(_ driver.WakeRequest, _ driver.SpawnRequest, _, _ string) (string, []string, error) {
				return "", nil, errors.New("resume not supported")
			},
		},
		{
			name: "resume start binary missing falls back to fresh spawn",
			resumeBuilder: func(_ driver.WakeRequest, _ driver.SpawnRequest, _, _ string) (string, []string, error) {
				return "/nonexistent/bswarm-missing-cli-binary", []string{"--resume", "abc"}, nil
			},
		},
		{
			name: "resume quick non-zero exit falls back to fresh spawn",
			resumeBuilder: func(_ driver.WakeRequest, _ driver.SpawnRequest, _, _ string) (string, []string, error) {
				return "/bin/sh", []string{"-c", "echo 'session not found' >&2; exit 1"}, nil
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			logDir := filepath.Join(t.TempDir(), "logs")
			markerFile := filepath.Join(t.TempDir(), "fallback-marker.txt")
			resumeAttempts := 0
			freshAttempts := 0

			d := NewDriver(Config{
				LogDir:             logDir,
				ResumeProbeTimeout: 300 * time.Millisecond,
				CommandBuilder: func(req driver.SpawnRequest, _ string) (string, []string, error) {
					freshAttempts++
					script := "printf '%s\\n' \"$BSWARM_WAKE_SEQ\" >> " + markerFile
					return "/bin/sh", []string{"-c", script}, nil
				},
				ResumeCommandBuilder: func(req driver.WakeRequest, origReq driver.SpawnRequest, sessionID, workdir string) (string, []string, error) {
					resumeAttempts++
					return tc.resumeBuilder(req, origReq, sessionID, workdir)
				},
			})

			ctx := context.Background()
			_, err := d.Spawn(ctx, driver.SpawnRequest{
				SwarmID:  "sw-fb",
				Name:     "worker",
				Provider: "claude",
				RepoDir:  t.TempDir(),
			})
			if err != nil {
				t.Fatalf("Spawn failed: %v", err)
			}

			d.mu.Lock()
			wp1 := d.procs[procKey("sw-fb", "worker")]
			d.mu.Unlock()
			<-wp1.done

			wakeRes, err := d.Wake(ctx, driver.WakeRequest{
				SwarmID: "sw-fb",
				Name:    "worker",
				Seq:     99,
				Sender:  "coordinator",
				Message: "@worker retry",
			})
			if err != nil {
				t.Fatalf("Wake failed: %v", err)
			}
			if !wakeRes.Delivered {
				t.Fatalf("expected Delivered=true after fallback")
			}

			d.mu.Lock()
			wp2 := d.procs[procKey("sw-fb", "worker")]
			d.mu.Unlock()
			<-wp2.done

			if resumeAttempts != 1 {
				t.Fatalf("expected 1 resume attempt, got %d", resumeAttempts)
			}
			if freshAttempts != 2 {
				t.Fatalf("expected 2 total CommandBuilder calls (initial + fallback), got %d", freshAttempts)
			}
			raw, err := os.ReadFile(markerFile)
			if err != nil {
				t.Fatalf("read marker: %v", err)
			}
			if !strings.Contains(string(raw), "99") {
				t.Fatalf("expected fallback wake seq 99 in marker file, got %q", string(raw))
			}
		})
	}
}

func TestWakeAcceptsRequestSessionID(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script test uses /bin/sh")
	}

	logDir := filepath.Join(t.TempDir(), "logs")
	workDir := t.TempDir()

	// Spawn a codex worker that prints no session ID to stdout (sidecar SessionID stays empty).
	var gotResumeSID string
	d := NewDriver(Config{
		LogDir: logDir,
		CommandBuilder: func(_ driver.SpawnRequest, _ string) (string, []string, error) {
			return "/bin/sh", []string{"-c", "echo done"}, nil
		},
		ResumeCommandBuilder: func(_ driver.WakeRequest, _ driver.SpawnRequest, sessionID, _ string) (string, []string, error) {
			gotResumeSID = sessionID
			return "/bin/sh", []string{"-c", "echo resumed"}, nil
		},
	})

	ctx := context.Background()
	if _, err := d.Spawn(ctx, driver.SpawnRequest{
		SwarmID:  "sw-req-sid",
		Name:     "worker",
		Provider: "codex",
		RepoDir:  workDir,
	}); err != nil {
		t.Fatalf("Spawn failed: %v", err)
	}

	d.mu.Lock()
	wp1 := d.procs[procKey("sw-req-sid", "worker")]
	d.mu.Unlock()
	<-wp1.done

	wakeRes, err := d.Wake(ctx, driver.WakeRequest{
		SwarmID:   "sw-req-sid",
		Name:      "worker",
		SessionID: "ext-session-123456",
		Seq:       5,
		Sender:    "coordinator",
		Message:   "@worker continue",
	})
	if err != nil {
		t.Fatalf("Wake failed: %v", err)
	}
	if !wakeRes.Delivered || wakeRes.SessionID != "ext-session-123456" {
		t.Fatalf("unexpected WakeResult: %+v", wakeRes)
	}
	if gotResumeSID != "ext-session-123456" {
		t.Fatalf("ResumeCommandBuilder got sessionID=%q, want ext-session-123456", gotResumeSID)
	}
}
