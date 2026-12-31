package watch

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cooodyli/bridgeSwarm/internal/swarm"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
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
	for _, want := range []string{"Demo Watch Swarm", "GOAL", "Ship Watch TUI", "@backend", "@verifier", "Running go test", "2 Tasks 1/2"} {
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

func TestViewportExactHeightAndBoardAutoFollow(t *testing.T) {
	dataRoot := t.TempDir()
	seedDemoSwarm(t, dataRoot, "many-msgs")

	store := swarm.NewStore(dataRoot, "many-msgs")
	for i := 4; i <= 30; i++ {
		if _, err := store.AppendMessage(swarm.BoardMessage{
			Agent: "backend",
			Text:  "progress update message number " + string(rune('A'+(i%26))),
		}); err != nil {
			t.Fatalf("append msg %d: %v", i, err)
		}
	}

	target, err := ResolveSwarmDir(dataRoot, "many-msgs", []string{})
	if err != nil {
		t.Fatalf("ResolveSwarmDir: %v", err)
	}
	snap, err := LoadEnrichedSnapshot(context.Background(), target, nil)
	if err != nil {
		t.Fatalf("LoadEnrichedSnapshot: %v", err)
	}

	const h = 30
	m := NewModel(context.Background(), target, snap, Options{Width: 100, Height: h, Tab: "board"})

	// Verify ALL 5 tabs output exact height lines with header at top.
	for _, tab := range []Tab{TabOverview, TabTasks, TabBoard, TabMembers, TabRaw} {
		m.activeTab = tab
		view := m.View()
		lines := strings.Split(view, "\n")
		if len(lines) != h {
			t.Fatalf("tab %d: expected exact %d lines, got %d", tab, h, len(lines))
		}
		headerBlock := strings.Join(lines[:m.lastHeaderLines], "\n")
		if !strings.Contains(headerBlock, "Demo Watch Swarm") {
			t.Fatalf("tab %d: expected swarm title in top header, got:\n%s", tab, headerBlock)
		}
	}

	// Verify Board defaults to boardFollow=true showing the latest message (#30), not #1.
	m.activeTab = TabBoard
	if !m.boardFollow {
		t.Fatalf("expected boardFollow=true by default")
	}
	boardLatest := m.View()
	if !strings.Contains(boardLatest, "#30") {
		t.Fatalf("expected latest message #30 visible by default on Board:\n%s", boardLatest)
	}
	if strings.Contains(boardLatest, "#1 ") {
		t.Fatalf("expected oldest message #1 scrolled off top when following latest")
	}

	// Pressing 'g' jumps to top (#1) and disables boardFollow.
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'g'}})
	if m.boardFollow || m.scrollY != 0 {
		t.Fatalf("expected boardFollow=false scrollY=0 after 'g', got follow=%v scrollY=%d", m.boardFollow, m.scrollY)
	}
	boardTop := m.View()
	if !strings.Contains(boardTop, "#1 ") {
		t.Fatalf("expected #1 visible after pressing 'g':\n%s", boardTop)
	}

	// Pressing 'G' re-enables boardFollow and jumps back to #30.
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'G'}})
	if !m.boardFollow {
		t.Fatalf("expected boardFollow=true after 'G'")
	}
	if !strings.Contains(m.View(), "#30") {
		t.Fatalf("expected #30 visible after pressing 'G'")
	}

	// Pressing 'k' from follow mode disables boardFollow smoothly near the bottom.
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'k'}})
	if m.boardFollow {
		t.Fatalf("expected boardFollow=false after scrolling up with 'k'")
	}
}

func TestMouseTabClickAndWheelScroll(t *testing.T) {
	dataRoot := t.TempDir()
	seedDemoSwarm(t, dataRoot, "mouse-test")

	store := swarm.NewStore(dataRoot, "mouse-test")
	for i := 4; i <= 25; i++ {
		if _, err := store.AppendMessage(swarm.BoardMessage{
			Agent: "backend",
			Text:  "mouse scroll message",
		}); err != nil {
			t.Fatalf("append msg %d: %v", i, err)
		}
	}

	target, err := ResolveSwarmDir(dataRoot, "mouse-test", []string{})
	if err != nil {
		t.Fatalf("ResolveSwarmDir: %v", err)
	}
	snap, err := LoadEnrichedSnapshot(context.Background(), target, nil)
	if err != nil {
		t.Fatalf("LoadEnrichedSnapshot: %v", err)
	}

	m := NewModel(context.Background(), target, snap, Options{Width: 100, Height: 28, Tab: "overview"})
	// Initial render populates m.tabHits.
	_ = m.View()
	if len(m.tabHits) != 5 {
		t.Fatalf("expected 5 tab hit boxes, got %d", len(m.tabHits))
	}

	// Click [3] Board tab (index 2).
	boardHit := m.tabHits[2]
	m.Update(tea.MouseMsg{
		X:      boardHit.startX + 2,
		Y:      boardHit.row,
		Button: tea.MouseButtonLeft,
		Action: tea.MouseActionPress,
	})
	if m.activeTab != TabBoard {
		t.Fatalf("expected activeTab=TabBoard after clicking tab [3], got %d", m.activeTab)
	}

	// Render Board to populate boardTotalLines & lastBodyH.
	_ = m.View()
	if !m.boardFollow {
		t.Fatalf("expected boardFollow=true initially on Board")
	}

	// Mouse wheel up scrolls up by 3 lines and disables boardFollow.
	m.Update(tea.MouseMsg{
		Button: tea.MouseButtonWheelUp,
		Action: tea.MouseActionPress,
	})
	if m.boardFollow {
		t.Fatalf("expected boardFollow=false after MouseButtonWheelUp")
	}
	scrollAfterUp := m.scrollY

	// Mouse wheel down scrolls back down by 3 lines and re-enables boardFollow at bottom.
	m.Update(tea.MouseMsg{
		Button: tea.MouseButtonWheelDown,
		Action: tea.MouseActionPress,
	})
	if !m.boardFollow || m.scrollY < scrollAfterUp {
		t.Fatalf("expected boardFollow=true after scrolling back to bottom, got follow=%v scrollY=%d (was %d)", m.boardFollow, m.scrollY, scrollAfterUp)
	}

	// Click [4] Members tab (index 3).
	membersHit := m.tabHits[3]
	m.Update(tea.MouseMsg{
		X:      membersHit.startX + 1,
		Y:      membersHit.row,
		Button: tea.MouseButtonLeft,
		Action: tea.MouseActionPress,
	})
	if m.activeTab != TabMembers {
		t.Fatalf("expected activeTab=TabMembers after clicking tab [4], got %d", m.activeTab)
	}
}

func TestBoardRenderCacheAndClickableShowMoreLess(t *testing.T) {
	dataRoot := t.TempDir()
	seedDemoSwarm(t, dataRoot, "cache-expand")

	store := swarm.NewStore(dataRoot, "cache-expand")
	longBody := strings.Repeat("detailed verification output sentence with multiple words and findings. ", 12) + "TAIL_SENTINEL_MARKER"
	if _, err := store.AppendMessage(swarm.BoardMessage{
		Agent: "backend",
		Text:  longBody,
	}); err != nil {
		t.Fatalf("append long msg: %v", err)
	}

	target, err := ResolveSwarmDir(dataRoot, "cache-expand", []string{})
	if err != nil {
		t.Fatalf("ResolveSwarmDir: %v", err)
	}
	snap, err := LoadEnrichedSnapshot(context.Background(), target, nil)
	if err != nil {
		t.Fatalf("LoadEnrichedSnapshot: %v", err)
	}

	m := NewModel(context.Background(), target, snap, Options{Width: 96, Height: 30, Tab: "board"})

	// First View builds the Board cache once and shows collapsed "▸ Show more" (hiding TAIL_SENTINEL_MARKER).
	v1 := m.View()
	if m.renderCacheBuilds != 1 {
		t.Fatalf("expected 1 cache build after initial View, got %d", m.renderCacheBuilds)
	}
	if !strings.Contains(v1, "▸ Show more") {
		t.Fatalf("expected '▸ Show more' for long message:\n%s", v1)
	}
	if strings.Contains(v1, "TAIL_SENTINEL_MARKER") {
		t.Fatalf("expected long message tail hidden while collapsed")
	}

	// Repeated wheel/key scroll events MUST NOT rebuild the Lip Gloss line cache!
	for i := 0; i < 10; i++ {
		m.Update(tea.MouseMsg{Button: tea.MouseButtonWheelUp, Action: tea.MouseActionPress})
		_ = m.View()
	}
	for i := 0; i < 10; i++ {
		m.Update(tea.MouseMsg{Button: tea.MouseButtonWheelDown, Action: tea.MouseActionPress})
		_ = m.View()
	}
	if m.renderCacheBuilds != 1 {
		t.Fatalf("expected zero cache rebuilds on scroll (still 1), got %d", m.renderCacheBuilds)
	}

	// Click the collapsible bubble on screen to expand it!
	if len(m.boardBubbleHits) == 0 {
		t.Fatalf("expected at least 1 collapsible board bubble hit")
	}
	hit := m.boardBubbleHits[len(m.boardBubbleHits)-1]
	clickRow := m.lastBoardTopRow + (hit.lineStart - m.lastBoardScroll)
	m.Update(tea.MouseMsg{
		X:      10,
		Y:      clickRow,
		Button: tea.MouseButtonLeft,
		Action: tea.MouseActionPress,
	})
	vExpanded := m.View()
	if !strings.Contains(vExpanded, "▾ Show less") || !strings.Contains(vExpanded, "TAIL_SENTINEL_MARKER") {
		t.Fatalf("expected expanded message with '▾ Show less' and TAIL_SENTINEL_MARKER after click:\n%s", vExpanded)
	}

	// Click again to collapse it back.
	hit2 := m.boardBubbleHits[len(m.boardBubbleHits)-1]
	clickRow2 := m.lastBoardTopRow + (hit2.lineStart - m.lastBoardScroll)
	m.Update(tea.MouseMsg{
		X:      10,
		Y:      clickRow2,
		Button: tea.MouseButtonLeft,
		Action: tea.MouseActionPress,
	})
	vCollapsed := m.View()
	if !strings.Contains(vCollapsed, "▸ Show more") || strings.Contains(vCollapsed, "TAIL_SENTINEL_MARKER") {
		t.Fatalf("expected collapsed message after second click:\n%s", vCollapsed)
	}

	// Press 'e' to expand all.
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'e'}})
	vExpandAll := m.View()
	if !strings.Contains(vExpandAll, "▾ Show less") || !strings.Contains(vExpandAll, "TAIL_SENTINEL_MARKER") {
		t.Fatalf("expected 'e' key to expand all long messages:\n%s", vExpandAll)
	}
}

func TestSafeWidthClampAllTabsAndBoardToolbarFilters(t *testing.T) {
	dataRoot := t.TempDir()
	seedDemoSwarm(t, dataRoot, "cjk-toolbar")

	store := swarm.NewStore(dataRoot, "cjk-toolbar")
	if _, err := store.AppendMessage(swarm.BoardMessage{
		Agent: "backend",
		Text:  "@verifier 中文超长测试消息用于验证 macOS Terminal 不会因为宽字符或超长 JSON 行触发自动换行溢出问题 " + strings.Repeat("蜂群协同作战测试", 12),
	}); err != nil {
		t.Fatalf("append cjk msg: %v", err)
	}

	target, err := ResolveSwarmDir(dataRoot, "cjk-toolbar", []string{})
	if err != nil {
		t.Fatalf("ResolveSwarmDir: %v", err)
	}
	snap, err := LoadEnrichedSnapshot(context.Background(), target, nil)
	if err != nil {
		t.Fatalf("LoadEnrichedSnapshot: %v", err)
	}

	const width, height = 80, 26
	m := NewModel(context.Background(), target, snap, Options{Width: width, Height: height})

	// 1. Assert EVERY line across ALL 5 tabs (including Raw board.jsonl & CJK) has width <= width-1 and exact height lines.
	for _, tab := range []Tab{TabOverview, TabTasks, TabBoard, TabMembers, TabRaw} {
		m.activeTab = tab
		view := m.View()
		if strings.HasSuffix(view, "\n") {
			t.Fatalf("tab %d: View() must not end with trailing newline", tab)
		}
		lines := strings.Split(view, "\n")
		if len(lines) != height {
			t.Fatalf("tab %d: expected exact %d lines, got %d", tab, height, len(lines))
		}
		for idx, ln := range lines {
			if w := lipgloss.Width(ln); w > width-1 {
				t.Fatalf("tab %d line %d exceeds safe width %d (got %d): %q", tab, idx, width-1, w, ln)
			}
		}
	}

	// Also verify Raw board.jsonl (long JSON line with CJK).
	m.activeTab = TabRaw
	m.rawFileIdx = 1
	rawLines := strings.Split(m.View(), "\n")
	if len(rawLines) != height {
		t.Fatalf("raw board.jsonl: expected %d lines, got %d", height, len(rawLines))
	}
	for idx, ln := range rawLines {
		if w := lipgloss.Width(ln); w > width-1 {
			t.Fatalf("raw board.jsonl line %d exceeds safe width %d (got %d)", idx, width-1, w)
		}
	}

	// 2. Test Board Toolbar: From filter ('f'), To filter ('t'), Clear ('c'), and clicking [↓ Latest].
	m.activeTab = TabBoard
	vBoard := m.View()
	if !strings.Contains(vBoard, "[/ Search]") || !strings.Contains(vBoard, "[From: Anyone]") || !strings.Contains(vBoard, "[● Follow]") {
		t.Fatalf("expected Board toolbar pills:\n%s", vBoard)
	}

	// Cycle From filter ('f') -> @backend
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'f'}})
	if m.fromFilter != "backend" {
		t.Fatalf("expected fromFilter=backend, got %q", m.fromFilter)
	}
	vFrom := m.View()
	if !strings.Contains(vFrom, "[From: @backend]") || !strings.Contains(vFrom, "[× Clear]") {
		t.Fatalf("expected [From: @backend] and [× Clear] pills:\n%s", vFrom)
	}
	if strings.Contains(vFrom, "all checks green") {
		t.Fatalf("expected verifier message filtered out when From=@backend")
	}

	// Clear filters ('c')
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'c'}})
	if m.fromFilter != "" || m.toFilter != "" || m.searchQuery != "" {
		t.Fatalf("expected all filters cleared after 'c'")
	}

	// Scroll up -> toolbar shows [↓ Latest]; clicking [↓ Latest] re-enables boardFollow!
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'g'}})
	vScrolled := m.View()
	if !strings.Contains(vScrolled, "[↓ Latest]") {
		t.Fatalf("expected [↓ Latest] button when scrolled up:\n%s", vScrolled)
	}
	var latestHit *toolbarHit
	for i := range m.toolbarHits {
		if m.toolbarHits[i].action == "latest" {
			latestHit = &m.toolbarHits[i]
			break
		}
	}
	if latestHit == nil {
		t.Fatalf("expected latest toolbar hit")
	}
	m.Update(tea.MouseMsg{
		X:      latestHit.startX + 1,
		Y:      latestHit.row,
		Button: tea.MouseButtonLeft,
		Action: tea.MouseActionPress,
	})
	if !m.boardFollow {
		t.Fatalf("expected clicking [↓ Latest] to re-enable boardFollow")
	}
}

func TestRawFourSubTabsExportOpenDirAndTasksSubTabs(t *testing.T) {
	dataRoot := t.TempDir()
	seedDemoSwarm(t, dataRoot, "raw-actions")

	target, err := ResolveSwarmDir(dataRoot, "raw-actions", []string{})
	if err != nil {
		t.Fatalf("ResolveSwarmDir: %v", err)
	}
	snap, err := LoadEnrichedSnapshot(context.Background(), target, nil)
	if err != nil {
		t.Fatalf("LoadEnrichedSnapshot: %v", err)
	}

	exportDir := t.TempDir()
	openedDir := ""

	m := NewModel(context.Background(), target, snap, Options{Width: 100, Height: 28, Tab: "raw"})
	m.exportDir = exportDir
	m.openDirFn = func(dir string) error {
		openedDir = dir
		return nil
	}

	// Render Raw tab to populate rawSubTabHits.
	v0 := m.View()
	for _, want := range []string{"members.json", "board.jsonl", "plan.json", "swarm.json", "[↓ Export]", "[↗ Open Dir]"} {
		if !strings.Contains(v0, want) {
			t.Fatalf("Raw sub-tab bar missing %q:\n%s", want, v0)
		}
	}

	findRawHit := func(action string) toolbarHit {
		t.Helper()
		for _, h := range m.rawSubTabHits {
			if h.action == action {
				return h
			}
		}
		t.Fatalf("rawSubTabHit %q not found in %+v", action, m.rawSubTabHits)
		return toolbarHit{}
	}

	// Click plan.json (raw:2)
	planHit := findRawHit("raw:2")
	m.Update(tea.MouseMsg{X: planHit.startX + 1, Y: planHit.row, Button: tea.MouseButtonLeft, Action: tea.MouseActionPress})
	if m.rawFileIdx != 2 {
		t.Fatalf("expected rawFileIdx=2 (plan.json), got %d", m.rawFileIdx)
	}
	if vPlan := m.View(); !strings.Contains(vPlan, "Ship Watch TUI") {
		t.Fatalf("expected plan.json content after clicking plan.json:\n%s", vPlan)
	}

	// Click swarm.json (raw:3)
	swarmHit := findRawHit("raw:3")
	m.Update(tea.MouseMsg{X: swarmHit.startX + 1, Y: swarmHit.row, Button: tea.MouseButtonLeft, Action: tea.MouseActionPress})
	if m.rawFileIdx != 3 {
		t.Fatalf("expected rawFileIdx=3 (swarm.json), got %d", m.rawFileIdx)
	}
	if vSwarm := m.View(); !strings.Contains(vSwarm, "raw-actions") {
		t.Fatalf("expected swarm.json content after clicking swarm.json:\n%s", vSwarm)
	}

	// Click [↓ Export] -> writes bswarm-raw-actions-swarm.json to exportDir + shows toast!
	expHit := findRawHit("raw:export")
	m.Update(tea.MouseMsg{X: expHit.startX + 1, Y: expHit.row, Button: tea.MouseButtonLeft, Action: tea.MouseActionPress})
	exportedPath := filepath.Join(exportDir, "bswarm-raw-actions-swarm.json")
	exportedBytes, err := os.ReadFile(exportedPath)
	if err != nil {
		t.Fatalf("expected exported file at %s: %v", exportedPath, err)
	}
	if !strings.Contains(string(exportedBytes), "raw-actions") {
		t.Fatalf("exported file missing swarm content: %s", string(exportedBytes))
	}
	if vToast := m.View(); !strings.Contains(vToast, "✓ Exported bswarm-raw-actions-swarm.json") {
		t.Fatalf("expected export toast in footer:\n%s", vToast)
	}

	// Click [↗ Open Dir] -> calls mock opener with target.Dir + shows toast!
	openHit := findRawHit("raw:opendir")
	m.Update(tea.MouseMsg{X: openHit.startX + 1, Y: openHit.row, Button: tea.MouseButtonLeft, Action: tea.MouseActionPress})
	if openedDir != target.Dir {
		t.Fatalf("expected openDirFn called with %q, got %q", target.Dir, openedDir)
	}
	if vOpen := m.View(); !strings.Contains(vOpen, "✓ Opened ") {
		t.Fatalf("expected open dir toast in footer:\n%s", vOpen)
	}

	// Verify clickable Tasks sub-tabs (Status | Thread).
	m.activeTab = TabTasks
	_ = m.View()
	var threadHit *toolbarHit
	for i := range m.tasksSubTabHits {
		if m.tasksSubTabHits[i].action == "tasks:thread" {
			threadHit = &m.tasksSubTabHits[i]
			break
		}
	}
	if threadHit == nil {
		t.Fatalf("expected tasks:thread sub-tab hit")
	}
	m.Update(tea.MouseMsg{X: threadHit.startX + 1, Y: threadHit.row, Button: tea.MouseButtonLeft, Action: tea.MouseActionPress})
	if !m.tasksByThread {
		t.Fatalf("expected tasksByThread=true after clicking Thread sub-tab")
	}
}

func TestGovmcBannerTelemetryAndDynamicTabRow(t *testing.T) {
	dataRoot := t.TempDir()
	seedDemoSwarm(t, dataRoot, "banner-test")

	target, err := ResolveSwarmDir(dataRoot, "banner-test", []string{})
	if err != nil {
		t.Fatalf("ResolveSwarmDir: %v", err)
	}
	snap, err := LoadEnrichedSnapshot(context.Background(), target, nil)
	if err != nil {
		t.Fatalf("LoadEnrichedSnapshot: %v", err)
	}

	const width, height = 120, 36
	m := NewModel(context.Background(), target, snap, Options{Width: width, Height: height})

	view := m.View()
	lines := strings.Split(view, "\n")
	if len(lines) != height {
		t.Fatalf("expected exact %d lines at 120x36, got %d", height, len(lines))
	}
	for i, ln := range lines {
		if w := lipgloss.Width(ln); w > width-1 {
			t.Fatalf("line %d exceeds safe width %d (got %d): %q", i, width-1, w, ln)
		}
	}
	// Row 0 is the breathing line; 4-row BRIDGE SWARM block logo + ● Live + 2-column (Swarm / Fleet) telemetry.
	if strings.TrimSpace(lines[0]) != "" {
		t.Fatalf("expected empty breathing line at row 0, got %q", lines[0])
	}
	for _, want := range []string{"█▀▀▄", "● Live", "Swarm", "Fleet", "Demo Watch Swarm", "agents"} {
		if !strings.Contains(view, want) {
			t.Fatalf("full banner missing %q:\n%s", want, view)
		}
	}
	// Redundant metrics already shown in the tab bar must NOT appear in the banner.
	for _, unwanted := range []string{"Tasks done / total", "Board messages", "standing by", "hive watch"} {
		if strings.Contains(view, unwanted) {
			t.Fatalf("banner should not contain redundant metric %q:\n%s", unwanted, view)
		}
	}
	// Dynamic tabRow in full-banner mode is row 6 (1 breathing + 4 banner + 1 breathing).
	if len(m.tabHits) != 5 || m.tabHits[0].row != 6 {
		t.Fatalf("expected 5 tabHits at dynamic row 6, got %+v", m.tabHits)
	}

	// Click [5 Raw] on dynamic row 6.
	rawTab := m.tabHits[4]
	m.Update(tea.MouseMsg{X: rawTab.startX + 2, Y: rawTab.row, Button: tea.MouseButtonLeft, Action: tea.MouseActionPress})
	if m.activeTab != TabRaw {
		t.Fatalf("expected TabRaw after clicking dynamic tabRow, got %d", m.activeTab)
	}
}

func TestWatchStallBadgeInFullAndCompactHeaders(t *testing.T) {
	dataRoot := t.TempDir()
	seedDemoSwarm(t, dataRoot, "stall-tui-test")

	target, err := ResolveSwarmDir(dataRoot, "stall-tui-test", []string{})
	if err != nil {
		t.Fatalf("ResolveSwarmDir: %v", err)
	}
	// All members waiting (including coordinator), messages aged 6 minutes -> stalled (coordinator_unread).
	snap, err := LoadEnrichedSnapshot(context.Background(), target, func(_ context.Context, _ string) (string, string, bool) {
		return "waiting", "", true
	})
	if err != nil {
		t.Fatalf("LoadEnrichedSnapshot: %v", err)
	}
	snap.Members.Members["coordinator"].WakeMode = swarm.WakeMentions
	now := time.Now().Add(6 * time.Minute)

	// 1. Full banner mode (120x36): shows concise stall badge without shifting tabRow 6.
	mFull := NewModel(context.Background(), target, snap, Options{Width: 120, Height: 36})
	mFull.nowFn = func() time.Time { return now }
	fullView := mFull.View()
	for _, want := range []string{"⚠ Stalled", "coordinator_unread", "@coordinator"} {
		if !strings.Contains(fullView, want) {
			t.Fatalf("full header missing stall indicator %q:\n%s", want, fullView)
		}
	}
	if len(mFull.tabHits) != 5 || mFull.tabHits[0].row != 6 {
		t.Fatalf("stall badge shifted full header tabRow, got %+v", mFull.tabHits)
	}

	// 2. Compact header mode (96x22): shows concise stall badge without shifting tabRow 1.
	mCompact := NewModel(context.Background(), target, snap, Options{Width: 96, Height: 22})
	mCompact.nowFn = func() time.Time { return now }
	compactView := mCompact.View()
	if !strings.Contains(compactView, "⚠ Stalled") || !strings.Contains(compactView, "@coordinator") {
		t.Fatalf("compact header missing stall badge:\n%s", compactView)
	}
	if len(mCompact.tabHits) != 5 || mCompact.tabHits[0].row != 1 {
		t.Fatalf("stall badge shifted compact header tabRow, got %+v", mCompact.tabHits)
	}

	// 3. Replay mode hides the live stall badge.
	mFull.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'r'}})
	replayView := mFull.View()
	if strings.Contains(replayView, "⚠ Stalled") {
		t.Fatalf("expected replay mode to hide live stall badge:\n%s", replayView)
	}
}
