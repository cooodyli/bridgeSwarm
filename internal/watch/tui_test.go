package watch

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"bridgeswarm/internal/swarm"
	tea "github.com/charmbracelet/bubbletea"
)

func seedDemoSwarm(t *testing.T, dataRoot, swarmID string) {
	t.Helper()
	store := swarm.NewStore(dataRoot, swarmID)
	if err := store.Init(
		swarm.SwarmMeta{SwarmID: swarmID, Driver: "t3", Source: swarm.SourceBridgeSwarm},
		"Demo Watch Swarm",
		&swarm.MemberRecord{Role: swarm.RoleCoordinator, Model: "antigravity/gemini-4-carbon"},
	); err != nil {
		t.Fatalf("init store: %v", err)
	}
	if err := store.UpsertMember("backend", &swarm.MemberRecord{
		Role:       swarm.RoleWorker,
		Model:      "codex/gpt-5.4",
		T3ThreadID: "th-backend",
		WakeMode:   swarm.WakeWorking,
	}); err != nil {
		t.Fatalf("upsert backend: %v", err)
	}
	if err := store.UpsertMember("verifier", &swarm.MemberRecord{
		Role:       swarm.RoleWorker,
		Model:      "claude/sonnet-4",
		T3ThreadID: "th-verifier",
		WakeMode:   swarm.WakeMentions,
	}); err != nil {
		t.Fatalf("upsert verifier: %v", err)
	}
	if err := store.WritePlan(&swarm.PlanFile{
		Goal: &swarm.PlanGoal{Title: "Ship Watch TUI", Line: "5-tab Bubble Tea dashboard with Braille topology"},
		Tasks: map[string]string{
			"backend":  "Implement REST handler",
			"verifier": "Verify API contract",
		},
		Threads: []swarm.PlanThread{
			{ID: "t1", Title: "Core API", Goal: "Build and verify REST API", Tasks: []string{"backend", "verifier"}},
		},
	}); err != nil {
		t.Fatalf("write plan: %v", err)
	}
	if _, err := store.AppendMessage(swarm.BoardMessage{
		Agent: "coordinator",
		Text:  "@backend implement REST handler",
	}); err != nil {
		t.Fatalf("append msg 1: %v", err)
	}
	if _, err := store.AppendMessage(swarm.BoardMessage{
		Agent: "backend",
		Text:  "@verifier [done] REST handler ready",
	}); err != nil {
		t.Fatalf("append msg 2: %v", err)
	}
	if _, err := store.AppendMessage(swarm.BoardMessage{
		Agent: "verifier",
		Text:  "@coordinator [done] all checks green",
	}); err != nil {
		t.Fatalf("append msg 3: %v", err)
	}
}

func TestWatchRunOnceWithLiveStatusAndProgress(t *testing.T) {
	dataRoot := t.TempDir()
	seedDemoSwarm(t, dataRoot, "demo-swarm")

	// Live status reports backend=waiting (already posted [done]) and verifier=working (new turn).
	var buf bytes.Buffer
	err := Run(context.Background(), Options{
		DataRoot:      dataRoot,
		AGYBrainRoots: []string{},
		SwarmID:       "demo-swarm",
		Tab:           "overview",
		Width:         100,
		Height:        32,
		Once:          true,
		Out:           &buf,
		LiveStatus: func(_ context.Context, threadID string) (string, string, bool) {
			switch threadID {
			case "th-backend":
				return "waiting", "", true
			case "th-verifier":
				return "working", "Running go test", true
			default:
				return "", "", false
			}
		},
	})
	if err != nil {
		t.Fatalf("Run failed: %v", err)
	}

	out := buf.String()
	for _, want := range []string{"Demo Watch Swarm", "GOAL", "Ship Watch TUI", "@backend", "@verifier", "Running go test", "50% (1/2)"} {
		if !strings.Contains(out, want) {
			t.Fatalf("watch overview output missing %q:\n%s", want, out)
		}
	}
	// Verify Unicode Braille characters (U+2800..U+28FF) are present for topology curves.
	hasBraille := false
	for _, r := range out {
		if r >= 0x2800 && r <= 0x28FF {
			hasBraille = true
			break
		}
	}
	if !hasBraille {
		t.Fatalf("expected Unicode Braille topology curves in overview output:\n%s", out)
	}
}

func TestAllFiveTabsAndInteractiveStateMachine(t *testing.T) {
	dataRoot := t.TempDir()
	seedDemoSwarm(t, dataRoot, "demo-tabs")

	target, err := ResolveSwarmDir(dataRoot, "demo-tabs", []string{})
	if err != nil {
		t.Fatalf("ResolveSwarmDir: %v", err)
	}
	snap, err := LoadEnrichedSnapshot(context.Background(), target, func(_ context.Context, _ string) (string, string, bool) {
		return "waiting", "", true
	})
	if err != nil {
		t.Fatalf("LoadEnrichedSnapshot: %v", err)
	}
	if snap.Progress.Percent != 100 || snap.Progress.Done != 2 {
		t.Fatalf("expected 100%% (done:2), got %d%% (done:%d)", snap.Progress.Percent, snap.Progress.Done)
	}

	m := NewModel(context.Background(), target, snap, Options{Width: 100, Height: 34})

	// 1. Overview: toggle All links ('a') and verify Replay state machine ('r', replayTickMsg, ' ', 'left', 'right', 'l').
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'a'}})
	if !m.allLinks {
		t.Fatalf("expected allLinks=true after pressing 'a'")
	}
	ovAllLinks := m.View()
	if !strings.Contains(ovAllLinks, "all links (on)") {
		t.Fatalf("expected all links (on) in footer:\n%s", ovAllLinks)
	}

	// Start replay ('r')
	_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'r'}})
	if !m.replayMode || !m.replayPlaying || m.replayIdx != 0 || cmd == nil {
		t.Fatalf("expected replay started at idx 0, got mode=%v playing=%v idx=%d", m.replayMode, m.replayPlaying, m.replayIdx)
	}
	if !strings.Contains(m.View(), "Replaying 1/3") {
		t.Fatalf("expected Replaying 1/3 badge in header")
	}

	// Auto-advance via replayTickMsg
	m.Update(replayTickMsg(time.Now()))
	if m.replayIdx != 1 {
		t.Fatalf("expected replayIdx=1 after tick, got %d", m.replayIdx)
	}

	// Pause in place (' ')
	m.Update(tea.KeyMsg{Type: tea.KeySpace})
	if !m.replayMode || m.replayPlaying {
		t.Fatalf("expected paused replay, got mode=%v playing=%v", m.replayMode, m.replayPlaying)
	}
	if !strings.Contains(m.View(), "Paused 2/3") {
		t.Fatalf("expected Paused 2/3 badge in header")
	}

	// Step right ('right') -> idx 2, still paused
	m.Update(tea.KeyMsg{Type: tea.KeyRight})
	if m.replayIdx != 2 || m.replayPlaying {
		t.Fatalf("expected idx=2 paused after right, got idx=%d playing=%v", m.replayIdx, m.replayPlaying)
	}

	// Step left ('left') -> idx 1
	m.Update(tea.KeyMsg{Type: tea.KeyLeft})
	if m.replayIdx != 1 {
		t.Fatalf("expected idx=1 after left, got %d", m.replayIdx)
	}

	// Return to Live ('l')
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'l'}})
	if m.replayMode || m.replayPlaying {
		t.Fatalf("expected Live mode after 'l'")
	}

	// 2. Tasks tab ('2') + Status/Thread toggle ('s')
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'2'}})
	tasksStatus := m.View()
	if !strings.Contains(tasksStatus, "DONE (2)") || !strings.Contains(tasksStatus, "100%") {
		t.Fatalf("expected Status-grouped DONE (2) in Tasks tab:\n%s", tasksStatus)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'s'}})
	tasksThread := m.View()
	if !strings.Contains(tasksThread, "Core API") {
		t.Fatalf("expected plan.threads title 'Core API' after 's' toggle:\n%s", tasksThread)
	}

	// 3. Board tab ('3') + quick search ('/')
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'3'}})
	boardView := m.View()
	if !strings.Contains(boardView, "REST handler ready") || !strings.Contains(boardView, "all checks green") {
		t.Fatalf("expected board messages in Board tab:\n%s", boardView)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'/'}})
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("green")})
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	filteredView := m.View()
	if !strings.Contains(filteredView, "all checks green") || strings.Contains(filteredView, "REST handler ready") {
		t.Fatalf("expected search filter to keep only matching message:\n%s", filteredView)
	}

	// 4. Members tab ('4')
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'4'}})
	membersView := m.View()
	if !strings.Contains(membersView, "STANDING BY") || !strings.Contains(membersView, "├─") || !strings.Contains(membersView, "backend") {
		t.Fatalf("expected box-drawing tree in Members tab:\n%s", membersView)
	}

	// 5. Raw tab ('5') + toggle ('s') between members.json and board.jsonl
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'5'}})
	rawMembers := m.View()
	if !strings.Contains(rawMembers, "members.json") || !strings.Contains(rawMembers, "Demo Watch Swarm") {
		t.Fatalf("expected members.json in Raw tab:\n%s", rawMembers)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'s'}})
	rawBoard := m.View()
	if !strings.Contains(rawBoard, "board.jsonl") || !strings.Contains(rawBoard, "all checks green") {
		t.Fatalf("expected board.jsonl after 's' toggle in Raw tab:\n%s", rawBoard)
	}
}

func TestDualSourceDiscoveryAndAutoSelectLatest(t *testing.T) {
	dataRoot := t.TempDir()
	agyRoot := t.TempDir()

	// Seed an older bridgeSwarm swarm.
	seedDemoSwarm(t, dataRoot, "bs-older")

	// Seed a newer AGY native swarm in agyRoot/<id>/.system_generated/swarm.
	agyID := "agy-native-123"
	agyDir := filepath.Join(agyRoot, agyID, ".system_generated", "swarm")
	if err := os.MkdirAll(agyDir, 0o755); err != nil {
		t.Fatal(err)
	}
	time.Sleep(15 * time.Millisecond)
	if err := os.WriteFile(filepath.Join(agyDir, "members.json"), []byte(`{"title":"AGY Native Swarm","members":{"coordinator":{"role":"coordinator"}}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(agyDir, "board.jsonl"), []byte(`{"seq":1,"agent":"coordinator","text":"hello agy","time":"2026-12-31 09:00:00"}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Explicit AGY ID resolution.
	resolvedAGY, err := ResolveSwarmDir(dataRoot, agyID, []string{agyRoot})
	if err != nil {
		t.Fatalf("ResolveSwarmDir(agyID): %v", err)
	}
	if resolvedAGY.Source != swarm.SourceAGY || resolvedAGY.SwarmID != agyID {
		t.Fatalf("unexpected AGY resolution: %+v", resolvedAGY)
	}

	// Empty swarmID auto-selects most recently updated swarm (agy-native-123).
	latest, err := ResolveSwarmDir(dataRoot, "", []string{agyRoot})
	if err != nil {
		t.Fatalf("ResolveSwarmDir(auto): %v", err)
	}
	if latest.SwarmID != agyID {
		t.Fatalf("expected auto-selected latest %q, got %q", agyID, latest.SwarmID)
	}
}
