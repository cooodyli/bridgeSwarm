package swarm

import (
	"fmt"
	"path/filepath"
	"sync"
	"testing"
)

func TestStoreLifecycleAndMessages(t *testing.T) {
	root := t.TempDir()
	st := NewStore(root, "swarm-test-1")

	if st.Exists() {
		t.Fatalf("expected store not to exist before Init")
	}

	err := st.Init(SwarmMeta{Driver: "t3", Workdir: "/tmp/repo"}, "Test Swarm", &MemberRecord{
		T3ThreadID: "thread-coord",
		Model:      "gpt-5.4",
	})
	if err != nil {
		t.Fatalf("Init failed: %v", err)
	}
	if !st.Exists() {
		t.Fatalf("expected store to exist after Init")
	}

	meta, err := st.ReadMeta()
	if err != nil {
		t.Fatalf("ReadMeta failed: %v", err)
	}
	if meta.Version != 1 || meta.Backend != "local" || meta.SwarmID != "swarm-test-1" || meta.Source != SourceBridgeSwarm {
		t.Fatalf("unexpected meta: %+v", meta)
	}

	// Add members
	if err := st.UpsertMember("core", &MemberRecord{
		T3ThreadID: "thread-core",
		Model:      "claude-sonnet-4-6",
		Driver:     "t3",
	}); err != nil {
		t.Fatalf("UpsertMember core failed: %v", err)
	}
	if err := st.UpsertMember("worker-1", &MemberRecord{
		T3ThreadID: "thread-w1",
		WakeMode:   WakeMentions,
	}); err != nil {
		t.Fatalf("UpsertMember worker-1 failed: %v", err)
	}
	if err := st.UpsertMember("lurker", &MemberRecord{
		T3ThreadID: "thread-lurker",
		WakeMode:   WakeAny,
	}); err != nil {
		t.Fatalf("UpsertMember lurker failed: %v", err)
	}

	// Set title and plan
	if err := st.SetTitle("Updated Title"); err != nil {
		t.Fatalf("SetTitle failed: %v", err)
	}
	plan := &PlanFile{
		Goal:  &PlanGoal{Title: "Ship V1", Line: "Core + MCP"},
		Tasks: map[string]string{"core": "Build store", "worker-1": "Build tests"},
		Threads: []PlanThread{
			{ID: "t1", Title: "Core", Tasks: []string{"core", "worker-1"}},
		},
	}
	if err := st.WritePlan(plan); err != nil {
		t.Fatalf("WritePlan failed: %v", err)
	}
	gotPlan, err := st.ReadPlan()
	if err != nil || gotPlan == nil || gotPlan.Goal.Title != "Ship V1" {
		t.Fatalf("ReadPlan mismatch: %+v, err=%v", gotPlan, err)
	}

	// Append messages
	m1, err := st.AppendMessage(BoardMessage{Agent: "coordinator", Text: "@core please build store", Kind: "brief"})
	if err != nil {
		t.Fatalf("AppendMessage 1 failed: %v", err)
	}
	if m1.Seq != 1 || len(m1.Mentions) != 1 || m1.Mentions[0] != "core" {
		t.Fatalf("unexpected m1: %+v", m1)
	}

	m2, err := st.AppendMessage(BoardMessage{Agent: "core", Text: "@coordinator [done] store ready"})
	if err != nil {
		t.Fatalf("AppendMessage 2 failed: %v", err)
	}
	if m2.Seq != 2 {
		t.Fatalf("expected seq 2, got %d", m2.Seq)
	}

	m3, err := st.AppendMessage(BoardMessage{Agent: "coordinator", Text: "@worker check this out"})
	if err != nil {
		t.Fatalf("AppendMessage 3 failed: %v", err)
	}
	if m3.Seq != 3 {
		t.Fatalf("expected seq 3, got %d", m3.Seq)
	}

	// ReadMessages by since, limit, seqs
	since1, head, err := st.ReadMessages(1, 10, nil)
	if err != nil || head != 3 || len(since1) != 2 || since1[0].Seq != 2 || since1[1].Seq != 3 {
		t.Fatalf("ReadMessages(since=1) unexpected: len=%d head=%d err=%v", len(since1), head, err)
	}
	latest1, _, err := st.ReadMessages(0, 1, nil)
	if err != nil || len(latest1) != 1 || latest1[0].Seq != 3 {
		t.Fatalf("ReadMessages(limit=1) unexpected: %+v, err=%v", latest1, err)
	}
	bySeqs, _, err := st.ReadMessages(0, 0, []int{1, 3})
	if err != nil || len(bySeqs) != 2 || bySeqs[0].Seq != 1 || bySeqs[1].Seq != 3 {
		t.Fatalf("ReadMessages(seqs=[1,3]) unexpected: %+v, err=%v", bySeqs, err)
	}

	// MarkRead cursor monotonicity
	if err := st.MarkRead("worker-1", 3); err != nil {
		t.Fatalf("MarkRead failed: %v", err)
	}
	if err := st.MarkRead("worker-1", 1); err != nil {
		t.Fatalf("MarkRead lower seq failed: %v", err)
	}
	mf, err := st.ReadMembers()
	if err != nil {
		t.Fatalf("ReadMembers failed: %v", err)
	}
	if mf.Title != "Updated Title" {
		t.Fatalf("expected title Updated Title, got %q", mf.Title)
	}
	if mf.Members["worker-1"].LastReadSeq != 3 {
		t.Fatalf("expected last_read_seq=3, got %d", mf.Members["worker-1"].LastReadSeq)
	}

	// Verify WakeTargets for m3 (@worker matches worker-1 via copy prefix; lurker has WakeAny)
	targets := ResolveWakeTargets(m3, mf.Members)
	if len(targets) != 2 || targets[0].Name != "lurker" || targets[1].Name != "worker-1" || targets[1].ThreadID != "thread-w1" {
		t.Fatalf("unexpected wake targets: %+v", targets)
	}

	// Kill member
	if err := st.KillMember("lurker"); err != nil {
		t.Fatalf("KillMember failed: %v", err)
	}
	mf, _ = st.ReadMembers()
	if !mf.Members["lurker"].Killed || mf.Members["lurker"].EffectiveStatus() != "killed" {
		t.Fatalf("expected lurker killed: %+v", mf.Members["lurker"])
	}

	// NewStoreFromDir works on the same path
	st2 := NewStoreFromDir(filepath.Join(root, "swarms", "swarm-test-1", ".system_generated", "swarm"))
	if st2.SwarmID() != "swarm-test-1" {
		t.Fatalf("expected derived swarmID swarm-test-1, got %q", st2.SwarmID())
	}
}

func TestConcurrentAppends(t *testing.T) {
	root := t.TempDir()
	st := NewStore(root, "concurrent-swarm")
	if err := st.Init(SwarmMeta{}, "Concurrent", nil); err != nil {
		t.Fatalf("Init failed: %v", err)
	}

	const workers = 10
	const perWorker = 5
	var wg sync.WaitGroup
	errCh := make(chan error, workers*perWorker)

	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for j := 0; j < perWorker; j++ {
				_, err := st.AppendMessage(BoardMessage{
					Agent: fmt.Sprintf("w-%d", id),
					Text:  fmt.Sprintf("msg %d-%d", id, j),
				})
				if err != nil {
					errCh <- err
				}
			}
		}(i)
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatalf("concurrent append error: %v", err)
	}

	msgs, head, err := st.ReadMessages(0, 0, nil)
	if err != nil {
		t.Fatalf("ReadMessages failed: %v", err)
	}
	expected := workers * perWorker
	if len(msgs) != expected || head != expected {
		t.Fatalf("expected %d messages with head %d, got len=%d head=%d", expected, expected, len(msgs), head)
	}
	for i, m := range msgs {
		if m.Seq != i+1 {
			t.Fatalf("non-monotonic seq at index %d: got %d", i, m.Seq)
		}
	}
}

func TestMentionsAndDoneParsing(t *testing.T) {
	names := []string{"coordinator", "core", "worker-1", "worker-2", "verifier"}

	mentions, all := ParseMentions("Hey @core and @worker, check email foo@verifier.com", names)
	if all {
		t.Fatalf("did not expect @all")
	}
	// @core matches core; @worker matches worker-1 and worker-2; foo@verifier.com must NOT match verifier
	want := []string{"core", "worker-1", "worker-2"}
	if len(mentions) != len(want) {
		t.Fatalf("got mentions %v, want %v", mentions, want)
	}
	for i := range want {
		if mentions[i] != want[i] {
			t.Fatalf("got mentions %v, want %v", mentions, want)
		}
	}

	_, all = ParseMentions("@ALL please stop", names)
	if !all {
		t.Fatalf("expected @ALL to match all")
	}

	if !IsDoneMessage("@coordinator [done] finished cleanly") {
		t.Fatalf("expected IsDoneMessage true")
	}
	if !IsDoneMessage("@verifier **[DONE]**: all tests pass") {
		t.Fatalf("expected bold [DONE] true")
	}
	if IsDoneMessage("@coordinator still working on [done] later") {
		t.Fatalf("expected mid-sentence [done] false")
	}
}

func TestComputeProgress(t *testing.T) {
	mf := MembersFile{
		Title: "Progress Test",
		Members: map[string]*MemberRecord{
			"coordinator": {Role: RoleCoordinator, WakeMode: WakeMentions},
			"core":        {Role: RoleWorker, WakeMode: WakeMentions},
			"drivers":     {Role: RoleWorker, WakeMode: WakeWorking},
			"board":       {Role: RoleWorker, WakeMode: WakeMentions},
			"old":         {Role: RoleWorker, Killed: true, WakeMode: WakeStopped},
			"monitor":     {Role: RoleMonitor, WakeMode: WakeMentions},
		},
	}
	plan := &PlanFile{
		Tasks: map[string]string{
			"core":    "Core engine",
			"drivers": "Drivers",
			"board":   "Board",
		},
	}
	msgs := []BoardMessage{
		{Seq: 1, Agent: "core", Text: "@verifier [done] core finished"},
		{Seq: 2, Agent: "board", Text: "interim update"},
		{Seq: 3, Agent: "old", Text: "did some work"},
	}

	prog := ComputeProgress(mf, plan, msgs)
	// Workers: board (waiting), core (done), drivers (working), old (killed after post -> done). monitor & coordinator excluded.
	if prog.Total != 4 || prog.Done != 2 || prog.Working != 1 || prog.Waiting != 1 || prog.Killed != 1 || prog.Percent != 50 || prog.Closed {
		t.Fatalf("unexpected progress: %+v", prog)
	}

	// Now finish drivers and close via coordinator [done]
	mf.Members["drivers"].WakeMode = WakeMentions
	msgs = append(msgs,
		BoardMessage{Seq: 4, Agent: "drivers", Text: "@verifier [done] drivers done"},
		BoardMessage{Seq: 5, Agent: "coordinator", Text: "[done] all work complete"},
	)
	prog2 := ComputeProgress(mf, plan, msgs)
	if !prog2.Closed || prog2.Done != 4 || prog2.Percent != 100 {
		t.Fatalf("expected closed 100%% progress, got: %+v", prog2)
	}
}

func TestComputeProgressDoneWithWorkingWakeModeAndLiveOverride(t *testing.T) {
	// Reproduces live-test-cross-model: workers posted "@target [done] ..." and ended
	// their turn without calling bswarm_wait, leaving wake_mode="working" in members.json.
	mf := MembersFile{
		Title: "Live Cross-Model Test",
		Members: map[string]*MemberRecord{
			"coordinator":   {Role: RoleCoordinator, WakeMode: WakeWorking},
			"codex-auditor": {Role: RoleWorker, WakeMode: WakeWorking},
			"agy-verifier":  {Role: RoleWorker, WakeMode: WakeWorking},
		},
	}
	msgs := []BoardMessage{
		{Seq: 1, Agent: "coordinator", Text: "@codex-auditor audit repo"},
		{Seq: 2, Agent: "coordinator", Text: "@agy-verifier verify audit"},
		{Seq: 3, Agent: "codex-auditor", Text: "@agy-verifier [done] findings ready"},
		{Seq: 4, Agent: "agy-verifier", Text: "@coordinator [done] verified #3"},
		{Seq: 5, Agent: "coordinator", Text: "[done] all complete"},
	}

	prog := ComputeProgress(mf, nil, msgs)
	if prog.Total != 2 || prog.Done != 2 || prog.Working != 0 || prog.Percent != 100 || !prog.Closed {
		t.Fatalf("expected 100%% done and closed, got: %+v", prog)
	}

	// If a live SQLite status override reports an active tool/activity on a subsequent turn,
	// that worker must be counted as working again and the swarm must not be closed.
	mf.Members["agy-verifier"].Activity = "running go test ./..."
	progLive := ComputeProgress(mf, nil, msgs)
	if progLive.Total != 2 || progLive.Done != 1 || progLive.Working != 1 || progLive.Percent != 50 || progLive.Closed {
		t.Fatalf("expected 50%% with live working override, got: %+v", progLive)
	}

	// When live status transitions back to waiting (wake_mode=mentions, empty activity),
	// worker returns to done (100%).
	mf.Members["agy-verifier"].Activity = ""
	mf.Members["agy-verifier"].WakeMode = WakeMentions
	progDone := ComputeProgress(mf, nil, msgs)
	if progDone.Done != 2 || progDone.Working != 0 || progDone.Percent != 100 || !progDone.Closed {
		t.Fatalf("expected 100%% after live waiting transition, got: %+v", progDone)
	}
}

func TestReadMessagesFiltered(t *testing.T) {
	root := t.TempDir()
	st := NewStore(root, "filter-swarm")
	if err := st.Init(SwarmMeta{}, "Filter Test", nil); err != nil {
		t.Fatalf("Init failed: %v", err)
	}
	for _, name := range []string{"alice", "bob"} {
		if err := st.UpsertMember(name, &MemberRecord{Role: RoleWorker}); err != nil {
			t.Fatalf("UpsertMember %s: %v", name, err)
		}
	}

	// seq 1: brief to alice (default/empty channel -> treated as "main")
	_, _ = st.AppendMessage(BoardMessage{Agent: "coordinator", Text: "@alice build parser", Kind: "brief"})
	// seq 2: brief to bob on "ops" channel
	_, _ = st.AppendMessage(BoardMessage{Agent: "coordinator", Text: "@bob deploy ops", Kind: "brief", Channel: "ops"})
	// seq 3: alice posts update on explicit "main" channel
	_, _ = st.AppendMessage(BoardMessage{Agent: "alice", Text: "@coordinator working on parser", Channel: "main"})
	// seq 4: bob talks to coordinator (does not mention alice)
	_, _ = st.AppendMessage(BoardMessage{Agent: "bob", Text: "@coordinator ops ready", Channel: "ops"})
	// seq 5: coordinator broadcasts @all
	_, _ = st.AppendMessage(BoardMessage{Agent: "coordinator", Text: "@all sync up"})
	// seq 6: control message mentioning alice (must be skipped by MentionsOnly)
	_, _ = st.AppendMessage(BoardMessage{Agent: "coordinator", Text: "@alice control ping", Control: map[string]any{"type": "nudge"}})

	// 1. MentionsOnly for alice: should get seq 1 (@alice), seq 3 (sent by alice), seq 5 (@all); skips 2, 4, 6.
	msgs, head, err := st.ReadMessagesFiltered(0, 20, nil, ReadFilter{Agent: "alice", MentionsOnly: true})
	if err != nil {
		t.Fatalf("ReadMessagesFiltered mentions_only: %v", err)
	}
	if head != 6 {
		t.Fatalf("expected true head=6, got %d", head)
	}
	if len(msgs) != 3 || msgs[0].Seq != 1 || msgs[1].Seq != 3 || msgs[2].Seq != 5 {
		t.Fatalf("unexpected mentions_only msgs for alice: %+v", msgs)
	}

	// 2. MentionsOnly with since=1: should get seq 3 and seq 5.
	msgsSince, headSince, err := st.ReadMessagesFiltered(1, 20, nil, ReadFilter{Agent: "alice", MentionsOnly: true})
	if err != nil || headSince != 6 || len(msgsSince) != 2 || msgsSince[0].Seq != 3 || msgsSince[1].Seq != 5 {
		t.Fatalf("unexpected mentions_only since=1: head=%d msgs=%+v err=%v", headSince, msgsSince, err)
	}

	// 3. Channel="main" matches empty channel (1, 5, 6) and explicit "main" (3).
	mainMsgs, headMain, err := st.ReadMessagesFiltered(0, 20, nil, ReadFilter{Channel: "main"})
	if err != nil || headMain != 6 || len(mainMsgs) != 4 {
		t.Fatalf("expected 4 main messages, head=6, got len=%d head=%d err=%v", len(mainMsgs), headMain, err)
	}

	// 4. Channel="ops" matches only 2 and 4.
	opsMsgs, _, err := st.ReadMessagesFiltered(0, 20, nil, ReadFilter{Channel: "ops"})
	if err != nil || len(opsMsgs) != 2 || opsMsgs[0].Seq != 2 || opsMsgs[1].Seq != 4 {
		t.Fatalf("unexpected ops channel msgs: %+v, err=%v", opsMsgs, err)
	}

	// 5. BriefOnly=true matches 1 and 2.
	briefs, _, err := st.ReadMessagesFiltered(0, 20, nil, ReadFilter{BriefOnly: true})
	if err != nil || len(briefs) != 2 || briefs[0].Seq != 1 || briefs[1].Seq != 2 {
		t.Fatalf("unexpected brief_only msgs: %+v, err=%v", briefs, err)
	}

	// 6. Combined: BriefOnly + Channel="main" + MentionsOnly for alice -> only seq 1.
	combo, headCombo, err := st.ReadMessagesFiltered(0, 20, nil, ReadFilter{
		Agent:        "alice",
		MentionsOnly: true,
		Channel:      "main",
		BriefOnly:    true,
	})
	if err != nil || headCombo != 6 || len(combo) != 1 || combo[0].Seq != 1 {
		t.Fatalf("unexpected combined filter result: head=%d msgs=%+v err=%v", headCombo, combo, err)
	}
}

func TestAppendMessageDoneParking(t *testing.T) {
	st := NewStore(t.TempDir(), "parking")
	if err := st.Init(SwarmMeta{}, "Parking", nil); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name     string
		rec      MemberRecord
		wantMode string
	}{
		{"worker", MemberRecord{LastReadSeq: 99}, "waiting"},
		{"lead", MemberRecord{Role: RoleCoordinator}, WakeWorking},
		{"coordinator", MemberRecord{Role: RoleWorker}, WakeWorking},
		{"killed", MemberRecord{Killed: true, WakeMode: WakeStopped}, WakeStopped},
		{"queued-mode", MemberRecord{WakeMode: "queued"}, "queued"},
		{"queued-phase", MemberRecord{Phase: "QUEUED"}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := st.UpsertMember(tc.name, &tc.rec); err != nil {
				t.Fatal(err)
			}
			msg, err := st.AppendMessage(BoardMessage{Agent: tc.name, Text: "@coordinator [done] finished"})
			if err != nil {
				t.Fatal(err)
			}
			mf, err := st.ReadMembers()
			if err != nil {
				t.Fatal(err)
			}
			rec := mf.Members[tc.name]
			wantSince := 0
			if tc.wantMode == "waiting" {
				wantSince = msg.Seq
			}
			if rec.WakeMode != tc.wantMode || rec.WaitSince != wantSince || rec.LastReadSeq != max(tc.rec.LastReadSeq, msg.Seq) {
				t.Fatalf("unexpected member after done: %+v", rec)
			}
		})
	}
}

func TestSelfMentionsExcludedFromBoardAndEdges(t *testing.T) {
	st := NewStore(t.TempDir(), "mentions")
	if err := st.Init(SwarmMeta{}, "Mentions", nil); err != nil {
		t.Fatal(err)
	}
	input := []string{"COORDINATOR", "peer"}
	if _, err := st.AppendMessage(BoardMessage{Agent: "coordinator", Mentions: input, All: true}); err != nil {
		t.Fatal(err)
	}
	msgs, _, err := st.ReadMessages(0, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(msgs) != 1 || !msgs[0].All || len(msgs[0].Mentions) != 1 || msgs[0].Mentions[0] != "peer" || input[0] != "COORDINATOR" {
		t.Fatalf("stored messages %+v, caller slice %v", msgs, input)
	}
	legacy := []BoardMessage{
		{Agent: "coordinator", Mentions: input},
		{Agent: "COORDINATOR", Text: "@coordinator"},
	}
	edges := ComputeMentionEdges(legacy, []string{"coordinator", "peer"})
	if len(edges) != 1 || edges[0].To != "peer" {
		t.Fatalf("unexpected edges: %+v", edges)
	}
}
