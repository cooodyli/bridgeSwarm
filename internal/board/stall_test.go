package board

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cooodyli/bridgeSwarm/internal/swarm"
)

func makeStallTestSnap(now time.Time, idleAgo time.Duration, members map[string]*swarm.MemberRecord, msgs []swarm.BoardMessage) *swarm.SwarmSnapshot {
	ts := now.Add(-idleAgo).UTC().Format(time.RFC3339)
	outMsgs := make([]swarm.BoardMessage, len(msgs))
	head := 0
	for i, m := range msgs {
		if m.Time == "" {
			m.Time = ts
		}
		if m.Seq > head {
			head = m.Seq
		}
		outMsgs[i] = m
	}
	mf := swarm.MembersFile{
		Title:   "Stall Test Swarm",
		Members: members,
	}
	return &swarm.SwarmSnapshot{
		Meta: swarm.SwarmMeta{
			SwarmID: "stall-swarm-1",
			Source:  swarm.SourceBridgeSwarm,
		},
		Members:  mf,
		Messages: outMsgs,
		Head:     head,
		Progress: swarm.ComputeProgress(mf, nil, outMsgs),
	}
}

func TestAnalyzeStall_ClosedSwarm(t *testing.T) {
	now := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)
	snap := makeStallTestSnap(now, 15*time.Minute,
		map[string]*swarm.MemberRecord{
			"coordinator": {Role: swarm.RoleCoordinator, WakeMode: swarm.WakeMentions, LastReadSeq: 2},
			"worker-a":    {Role: swarm.RoleWorker, WakeMode: swarm.WakeMentions, LastReadSeq: 2},
		},
		[]swarm.BoardMessage{
			{Seq: 1, Agent: "worker-a", Text: "@coordinator [done] finished"},
			{Seq: 2, Agent: "coordinator", Text: "[done] all work merged"},
		},
	)
	report := AnalyzeStall(snap, StallOptions{Now: now})
	if report.Stalled {
		t.Fatalf("expected closed swarm not to be stalled, got %+v", report)
	}
}

func TestAnalyzeStall_NoLiveWorkers(t *testing.T) {
	now := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)
	snap := makeStallTestSnap(now, 10*time.Minute,
		map[string]*swarm.MemberRecord{
			"coordinator": {Role: swarm.RoleCoordinator, WakeMode: swarm.WakeMentions},
			"worker-a":    {Role: swarm.RoleWorker, WakeMode: swarm.WakeMentions, Killed: true},
			"monitor":     {Role: swarm.RoleMonitor, WakeMode: swarm.WakeMentions},
		},
		[]swarm.BoardMessage{
			{Seq: 1, Agent: "coordinator", Text: "bootstrapped"},
		},
	)
	report := AnalyzeStall(snap, StallOptions{Now: now})
	if report.Stalled {
		t.Fatalf("expected swarm with no live non-role workers not to be stalled, got %+v", report)
	}
}

func TestAnalyzeStall_ActiveWorkingNotStalled(t *testing.T) {
	now := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)

	// Case 1: Worker is actively working.
	snapWorker := makeStallTestSnap(now, 10*time.Minute,
		map[string]*swarm.MemberRecord{
			"coordinator": {Role: swarm.RoleCoordinator, WakeMode: swarm.WakeMentions, LastReadSeq: 1},
			"worker-a":    {Role: swarm.RoleWorker, WakeMode: swarm.WakeWorking, Activity: "Running go test"},
		},
		[]swarm.BoardMessage{
			{Seq: 1, Agent: "coordinator", Text: "@worker-a implement feature"},
		},
	)
	if r := AnalyzeStall(snapWorker, StallOptions{Now: now}); r.Stalled {
		t.Fatalf("expected active worker not to be stalled, got %+v", r)
	}

	// Case 2: Coordinator is actively working.
	snapCoord := makeStallTestSnap(now, 10*time.Minute,
		map[string]*swarm.MemberRecord{
			"coordinator": {Role: swarm.RoleCoordinator, WakeMode: swarm.WakeWorking, LastReadSeq: 2},
			"worker-a":    {Role: swarm.RoleWorker, WakeMode: swarm.WakeMentions},
		},
		[]swarm.BoardMessage{
			{Seq: 1, Agent: "coordinator", Text: "@worker-a do task"},
			{Seq: 2, Agent: "worker-a", Text: "@coordinator [done] done"},
		},
	)
	if r := AnalyzeStall(snapCoord, StallOptions{Now: now}); r.Stalled {
		t.Fatalf("expected active coordinator not to be stalled, got %+v", r)
	}

	// Case 3: Worker has wake_mode="working" but already posted [done] with empty activity
	// (same isActivelyWorking semantics as ComputeProgress -> treated as idle, so stalled!).
	snapStaleWorking := makeStallTestSnap(now, 10*time.Minute,
		map[string]*swarm.MemberRecord{
			"coordinator": {Role: swarm.RoleCoordinator, WakeMode: swarm.WakeMentions, LastReadSeq: 1},
			"worker-a":    {Role: swarm.RoleWorker, WakeMode: swarm.WakeWorking, Activity: ""},
		},
		[]swarm.BoardMessage{
			{Seq: 1, Agent: "coordinator", Text: "@worker-a do task"},
			{Seq: 2, Agent: "worker-a", Text: "@coordinator [done] task finished"},
		},
	)
	r := AnalyzeStall(snapStaleWorking, StallOptions{Now: now})
	if !r.Stalled || r.Kind != StallKindCoordinatorUnread {
		t.Fatalf("expected stale wake_mode=working after [done] to be stalled (coordinator_unread), got %+v", r)
	}
}

func TestAnalyzeStall_BelowIdleThreshold(t *testing.T) {
	now := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)
	snap := makeStallTestSnap(now, 90*time.Second,
		map[string]*swarm.MemberRecord{
			"coordinator": {Role: swarm.RoleCoordinator, WakeMode: swarm.WakeMentions, LastReadSeq: 1},
			"worker-a":    {Role: swarm.RoleWorker, WakeMode: swarm.WakeMentions},
		},
		[]swarm.BoardMessage{
			{Seq: 1, Agent: "coordinator", Text: "@worker-a build it"},
			{Seq: 2, Agent: "worker-a", Text: "[done] built"},
		},
	)
	r := AnalyzeStall(snap, StallOptions{IdleThreshold: 3 * time.Minute, Now: now})
	if r.Stalled {
		t.Fatalf("expected idle < threshold not to be stalled, got %+v", r)
	}
	if r.IdleSeconds != 90 {
		t.Fatalf("IdleSeconds = %d, want 90", r.IdleSeconds)
	}
}

func TestAnalyzeStall_AllFourKinds(t *testing.T) {
	now := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)

	t.Run("unaddressed_result", func(t *testing.T) {
		snap := makeStallTestSnap(now, 5*time.Minute,
			map[string]*swarm.MemberRecord{
				"coordinator": {Role: swarm.RoleCoordinator, WakeMode: swarm.WakeMentions, LastReadSeq: 1},
				"worker-a":    {Role: swarm.RoleWorker, WakeMode: swarm.WakeMentions, LastReadSeq: 2},
			},
			[]swarm.BoardMessage{
				{Seq: 1, Agent: "coordinator", Text: "@worker-a implement parser"},
				{Seq: 2, Agent: "worker-a", Text: "[done] parser implemented and tested"},
			},
		)
		r := AnalyzeStall(snap, StallOptions{Now: now})
		if !r.Stalled || r.Kind != StallKindUnaddressedResult || r.Target != "coordinator" || r.HeadSeq != 2 {
			t.Fatalf("unexpected report: %+v", r)
		}
		if !strings.Contains(r.SuggestedMessage, "@coordinator") {
			t.Fatalf("expected suggested_message to mention @coordinator, got %q", r.SuggestedMessage)
		}
	})

	t.Run("unanswered_mention_and_escalation", func(t *testing.T) {
		snap := makeStallTestSnap(now, 6*time.Minute,
			map[string]*swarm.MemberRecord{
				"coordinator": {Role: swarm.RoleCoordinator, WakeMode: swarm.WakeMentions, LastReadSeq: 1},
				"worker-a":    {Role: swarm.RoleWorker, WakeMode: swarm.WakeMentions, LastReadSeq: 2},
				"verifier":    {Role: swarm.RoleWorker, WakeMode: swarm.WakeStopped, LastReadSeq: 0},
			},
			[]swarm.BoardMessage{
				{Seq: 1, Agent: "coordinator", Text: "@worker-a build it"},
				{Seq: 2, Agent: "worker-a", Text: "@verifier [done] please verify the build"},
			},
		)
		r := AnalyzeStall(snap, StallOptions{Now: now})
		if !r.Stalled || r.Kind != StallKindUnansweredMention || r.Target != "verifier" || r.HeadSeq != 2 {
			t.Fatalf("expected unanswered_mention targeting verifier, got %+v", r)
		}
		if !strings.Contains(r.SuggestedMessage, "@verifier") {
			t.Fatalf("expected suggested_message to mention @verifier, got %q", r.SuggestedMessage)
		}

		// Once verifier has already been nudged at seq >= 2 without progress, escalate to coordinator.
		snap.Members.Members["verifier"].LastNudgedSeq = 2
		rEsc := AnalyzeStall(snap, StallOptions{Now: now})
		if !rEsc.Stalled || rEsc.Kind != StallKindUnansweredMention || rEsc.Target != "coordinator" {
			t.Fatalf("expected escalated unanswered_mention targeting coordinator, got %+v", rEsc)
		}
	})

	t.Run("coordinator_unread", func(t *testing.T) {
		snap := makeStallTestSnap(now, 4*time.Minute,
			map[string]*swarm.MemberRecord{
				"coordinator": {Role: swarm.RoleCoordinator, WakeMode: swarm.WakeMentions, LastReadSeq: 1},
				"worker-a":    {Role: swarm.RoleWorker, WakeMode: swarm.WakeMentions, LastReadSeq: 2},
			},
			[]swarm.BoardMessage{
				{Seq: 1, Agent: "coordinator", Text: "@worker-a ship engine"},
				{Seq: 2, Agent: "worker-a", Text: "@coordinator [done] engine shipped"},
			},
		)
		r := AnalyzeStall(snap, StallOptions{Now: now})
		if !r.Stalled || r.Kind != StallKindCoordinatorUnread || r.Target != "coordinator" || r.HeadSeq != 2 {
			t.Fatalf("expected coordinator_unread targeting coordinator, got %+v", r)
		}
	})

	t.Run("idle_swarm", func(t *testing.T) {
		snap := makeStallTestSnap(now, 7*time.Minute,
			map[string]*swarm.MemberRecord{
				"coordinator": {Role: swarm.RoleCoordinator, WakeMode: swarm.WakeMentions, LastReadSeq: 2},
				"worker-a":    {Role: swarm.RoleWorker, WakeMode: swarm.WakeMentions, LastReadSeq: 2},
			},
			[]swarm.BoardMessage{
				{Seq: 1, Agent: "worker-a", Text: "standing by"},
				{Seq: 2, Agent: "coordinator", Text: "planning next step"},
			},
		)
		r := AnalyzeStall(snap, StallOptions{Now: now})
		if !r.Stalled || r.Kind != StallKindIdleSwarm || r.Target != "coordinator" || r.HeadSeq != 2 {
			t.Fatalf("expected idle_swarm targeting coordinator, got %+v", r)
		}
	})
}

func TestStallDetector_BackoffDedupAndReset(t *testing.T) {
	cur := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)
	det := NewStallDetector(StallDetectorConfig{
		IdleThreshold: 3 * time.Minute,
		Cooldown:      10 * time.Minute,
		MaxNudges:     3,
		Now:           func() time.Time { return cur },
	})

	makeSnap := func(headSeq int, msgTime time.Time) *swarm.SwarmSnapshot {
		return makeStallTestSnap(cur, 0,
			map[string]*swarm.MemberRecord{
				"coordinator": {Role: swarm.RoleCoordinator, WakeMode: swarm.WakeMentions, LastReadSeq: 0},
				"worker-a":    {Role: swarm.RoleWorker, WakeMode: swarm.WakeMentions},
			},
			[]swarm.BoardMessage{
				{Seq: headSeq, Agent: "worker-a", Text: "[done] ready", Time: msgTime.UTC().Format(time.RFC3339)},
			},
		)
	}

	msgTime := cur.Add(-5 * time.Minute)
	snap := makeSnap(1, msgTime)

	// 1st check -> fires (nudge 1/3).
	r, ok := det.Check(snap)
	if !r.Stalled || !ok {
		t.Fatalf("check 1: expected stalled=true notify=true, got %+v, %v", r, ok)
	}

	// Consecutive check 1m later -> suppressed (cooldown 10m).
	cur = cur.Add(1 * time.Minute)
	r, ok = det.Check(snap)
	if !r.Stalled || ok {
		t.Fatalf("check 2 (1m later): expected stalled=true notify=false, got %+v, %v", r, ok)
	}

	// After 10m cooldown -> fires (nudge 2/3).
	cur = cur.Add(9 * time.Minute)
	r, ok = det.Check(snap)
	if !r.Stalled || !ok {
		t.Fatalf("check 3 (10m later): expected stalled=true notify=true, got %+v, %v", r, ok)
	}

	// After another 10m cooldown -> fires (nudge 3/3).
	cur = cur.Add(10 * time.Minute)
	r, ok = det.Check(snap)
	if !r.Stalled || !ok {
		t.Fatalf("check 4 (20m later): expected stalled=true notify=true, got %+v, %v", r, ok)
	}

	// After another 10m cooldown -> cap reached (3/3), must NOT fire.
	cur = cur.Add(10 * time.Minute)
	r, ok = det.Check(snap)
	if !r.Stalled || ok {
		t.Fatalf("check 5 (cap reached): expected stalled=true notify=false, got %+v, %v", r, ok)
	}

	// Advance headSeq -> resets immediately and fires again once idle > threshold!
	newMsgTime := cur.Add(-4 * time.Minute)
	snap2 := makeSnap(2, newMsgTime)
	r, ok = det.Check(snap2)
	if !r.Stalled || !ok || r.HeadSeq != 2 {
		t.Fatalf("check 6 (headSeq advanced): expected stalled=true notify=true head=2, got %+v, %v", r, ok)
	}
}

func TestServer_StartStallWatcher(t *testing.T) {
	bridgeRoot := t.TempDir()
	oldTime := time.Now().Add(-10 * time.Minute).UTC().Format(time.RFC3339)
	writeTestSwarm(t, bridgeRoot, "watcher-stall-1", "Watcher Stall Test",
		`{"title":"Watcher Stall Test","members":{"coordinator":{"t3_thread_id":"watcher-stall-1","role":"coordinator","wake_mode":"mentions","last_read_seq":1},"worker-a":{"t3_thread_id":"th-wa","role":"worker","wake_mode":"mentions"}}}`,
		`{"seq":1,"agent":"coordinator","text":"@worker-a go","time":"`+oldTime+`"}`+"\n"+
			`{"seq":2,"agent":"worker-a","text":"[done] finished","time":"`+oldTime+`"}`+"\n",
		"",
	)

	srv := NewServer(Config{
		BridgeSwarmRoot:    bridgeRoot,
		AGYBrainRoots:      []string{},
		StallIdleThreshold: 1 * time.Minute,
		StallCooldown:      10 * time.Minute,
	})

	// interval <= 0 must be a no-op.
	srv.StartStallWatcher(context.Background(), 0, func(_ context.Context, _ StallReport) {
		t.Errorf("unexpected callback when interval=0")
	})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var calls atomic.Int32
	gotCh := make(chan StallReport, 4)
	srv.StartStallWatcher(ctx, 20*time.Millisecond, func(_ context.Context, report StallReport) {
		calls.Add(1)
		gotCh <- report
	})

	select {
	case rep := <-gotCh:
		if !rep.Stalled || rep.Kind != StallKindUnaddressedResult || rep.Target != "coordinator" {
			t.Fatalf("unexpected watcher report: %+v", rep)
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("timed out waiting for stall watcher notification")
	}

	// Wait a couple more ticks to confirm backoff prevents duplicate consecutive notifications.
	time.Sleep(80 * time.Millisecond)
	cancel()
	if got := calls.Load(); got != 1 {
		t.Fatalf("expected exactly 1 notification under backoff, got %d", got)
	}
}
