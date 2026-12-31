package board

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/cooodyli/bridgeSwarm/internal/swarm"
)

// StallKind classifies the deterministic root cause of a stalled swarm.
type StallKind string

const (
	StallKindNone              StallKind = ""
	StallKindUnaddressedResult StallKind = "unaddressed_result"
	StallKindUnansweredMention StallKind = "unanswered_mention"
	StallKindCoordinatorUnread StallKind = "coordinator_unread"
	StallKindIdleSwarm         StallKind = "idle_swarm"
)

const (
	// DefaultStallIdleThreshold is the default idle duration after the latest
	// non-control board message before a swarm is considered stalled.
	DefaultStallIdleThreshold = 3 * time.Minute
	// DefaultStallCooldown is the default cooldown between repeated notifications
	// for the same unchanged stall signature.
	DefaultStallCooldown = 10 * time.Minute
	// DefaultStallMaxNudges is the default maximum number of notifications allowed
	// per unchanged stall signature before backing off completely.
	DefaultStallMaxNudges = 3
)

// StallOptions configures pure-Go stall analysis in AnalyzeStall.
type StallOptions struct {
	// IdleThreshold is the minimum elapsed idle time since the latest non-control
	// board message before reporting a stall (default DefaultStallIdleThreshold).
	IdleThreshold time.Duration
	// Now overrides the current wall-clock time (defaults to time.Now()).
	Now time.Time
}

// StallReport is the structured, zero-token stall analysis result.
type StallReport struct {
	SwarmID          string    `json:"swarm_id,omitempty"`
	Stalled          bool      `json:"stalled"`
	Kind             StallKind `json:"kind,omitempty"`
	Target           string    `json:"target,omitempty"`
	IdleSeconds      int       `json:"idle_seconds"`
	HeadSeq          int       `json:"head_seq"`
	Reason           string    `json:"reason,omitempty"`
	SuggestedMessage string    `json:"suggested_message,omitempty"`
}

// AnalyzeStall performs pure, side-effect-free deterministic stall analysis on
// an enriched swarm.SwarmSnapshot.
func AnalyzeStall(snap *swarm.SwarmSnapshot, opts StallOptions) StallReport {
	if snap == nil {
		return StallReport{}
	}

	now := opts.Now
	if now.IsZero() {
		now = time.Now()
	}
	threshold := opts.IdleThreshold
	if threshold <= 0 {
		threshold = DefaultStallIdleThreshold
	}

	swarmID := snap.Meta.SwarmID
	progress := swarm.ComputeProgress(snap.Members, snap.Plan, snap.Messages)

	// Find coordinator name (default "coordinator").
	leadName := swarm.RoleCoordinator
	for name, rec := range snap.Members.Members {
		if rec != nil && rec.Role == swarm.RoleCoordinator {
			leadName = name
			break
		}
	}

	// Collect non-control messages and per-agent latest posts.
	nonControl := make([]swarm.BoardMessage, 0, len(snap.Messages))
	lastByAgent := make(map[string]swarm.BoardMessage)
	lastPostSeq := make(map[string]int)
	headSeq := 0
	var lastNonControl *swarm.BoardMessage

	for i := range snap.Messages {
		m := snap.Messages[i]
		if m.Control != nil {
			continue
		}
		nonControl = append(nonControl, m)
		if m.Seq > headSeq {
			headSeq = m.Seq
		}
		lastByAgent[m.Agent] = m
		if m.Seq > lastPostSeq[m.Agent] {
			lastPostSeq[m.Agent] = m.Seq
		}
		cp := m
		lastNonControl = &cp
	}
	if headSeq == 0 {
		headSeq = snap.Head
	}

	base := StallReport{
		SwarmID: swarmID,
		Stalled: false,
		HeadSeq: headSeq,
	}

	// 1. Ignore closed swarms.
	if progress.Closed {
		return base
	}

	// 2. Collect live non-role members and verify at least one live non-role worker exists.
	memberNames := make([]string, 0, len(snap.Members.Members))
	liveNonRole := make(map[string]*swarm.MemberRecord)
	liveWorkers := 0
	for name, rec := range snap.Members.Members {
		if rec == nil {
			continue
		}
		memberNames = append(memberNames, name)
		if rec.Killed || swarm.IsRoleWorker(name, rec) {
			continue
		}
		liveNonRole[name] = rec
		if name != leadName && rec.Role != swarm.RoleCoordinator {
			liveWorkers++
		}
	}
	sort.Strings(memberNames)

	if liveWorkers == 0 {
		return base
	}

	// 3. Not stalled if any live non-role member (including coordinator) is actively working.
	// Uses the same isActivelyWorking semantics as swarm.ComputeProgress.
	isActivelyWorking := func(name string, rec *swarm.MemberRecord) bool {
		if rec == nil || rec.Killed || rec.EffectiveStatus() != "working" {
			return false
		}
		if lp, hasPost := lastByAgent[name]; hasPost && swarm.IsDoneMessage(lp.Text) && rec.Activity == "" {
			return false
		}
		return true
	}

	for name, rec := range liveNonRole {
		if isActivelyWorking(name, rec) {
			return base
		}
	}

	// 4. Must have at least one non-control board message whose elapsed idle time
	// meets or exceeds IdleThreshold.
	if lastNonControl == nil {
		return base
	}
	lastTime, ok := parseStallTime(lastNonControl.Time)
	if !ok {
		return base
	}
	idleDur := now.Sub(lastTime)
	if idleDur < 0 {
		idleDur = 0
	}
	base.IdleSeconds = int(idleDur.Seconds())
	if idleDur < threshold {
		return base
	}

	// 5. Deterministic root-cause classification.
	coordLastRead := 0
	if coordRec := snap.Members.Members[leadName]; coordRec != nil {
		coordLastRead = coordRec.LastReadSeq
	}
	idleStr := formatIdleDuration(idleDur)

	// 5a. unaddressed_result: worker posted [done] (or unaddressed message) after
	// coordinator's last_read_seq without mentioning @coordinator (and without an
	// active peer handoff to another waiting/stopped non-role worker).
	for i := len(nonControl) - 1; i >= 0; i-- {
		m := nonControl[i]
		if m.Seq <= coordLastRead {
			continue
		}
		if m.Agent == leadName || swarm.IsRoleWorker(m.Agent, snap.Members.Members[m.Agent]) {
			continue
		}
		mentions, all := messageMentions(m, memberNames)
		if all || containsName(mentions, leadName) {
			continue
		}
		// If the message explicitly addressed another live non-role peer, it is a
		// peer handoff rather than an unaddressed result (handled by unanswered_mention
		// if pending, or superseded by the peer's reply if already answered).
		addressedLivePeer := false
		for _, target := range mentions {
			if target == m.Agent || target == leadName {
				continue
			}
			if _, ok := liveNonRole[target]; ok {
				addressedLivePeer = true
				break
			}
		}
		if addressedLivePeer {
			continue
		}
		if swarm.IsDoneMessage(m.Text) || len(mentions) == 0 {
			return StallReport{
				SwarmID:          swarmID,
				Stalled:          true,
				Kind:             StallKindUnaddressedResult,
				Target:           leadName,
				IdleSeconds:      base.IdleSeconds,
				HeadSeq:          headSeq,
				Reason:           fmt.Sprintf("%s posted #%d without mentioning @%s (coordinator last_read_seq=%d); all live members idle for %s", m.Agent, m.Seq, leadName, coordLastRead, idleStr),
				SuggestedMessage: fmt.Sprintf("@%s #%d from %s was posted without mentioning you; please review and decide next steps.", leadName, m.Seq, m.Agent),
			}
		}
	}

	// 5b. unanswered_mention (non-coordinator workers): waiting/stopped worker was
	// @mentioned in a post newer than its own last post seq.
	for i := len(nonControl) - 1; i >= 0; i-- {
		m := nonControl[i]
		mentions, all := messageMentions(m, memberNames)
		var candidates []string
		if all {
			for _, name := range memberNames {
				if name == m.Agent || name == leadName {
					continue
				}
				if _, ok := liveNonRole[name]; ok {
					candidates = append(candidates, name)
				}
			}
		} else {
			for _, name := range mentions {
				if name == m.Agent || name == leadName {
					continue
				}
				if _, ok := liveNonRole[name]; ok {
					candidates = append(candidates, name)
				}
			}
		}
		sort.Strings(candidates)
		for _, name := range candidates {
			if lastPostSeq[name] >= m.Seq {
				continue
			}
			rec := liveNonRole[name]
			if rec != nil && rec.LastNudgedSeq >= m.Seq {
				return StallReport{
					SwarmID:          swarmID,
					Stalled:          true,
					Kind:             StallKindUnansweredMention,
					Target:           leadName,
					IdleSeconds:      base.IdleSeconds,
					HeadSeq:          headSeq,
					Reason:           fmt.Sprintf("@%s was mentioned in #%d by %s and already nudged (last_nudged_seq=%d) without progress; escalating to @%s", name, m.Seq, m.Agent, rec.LastNudgedSeq, leadName),
					SuggestedMessage: fmt.Sprintf("@%s @%s was mentioned in #%d and already nudged without response; please intervene or reassign.", leadName, name, m.Seq),
				}
			}
			return StallReport{
				SwarmID:          swarmID,
				Stalled:          true,
				Kind:             StallKindUnansweredMention,
				Target:           name,
				IdleSeconds:      base.IdleSeconds,
				HeadSeq:          headSeq,
				Reason:           fmt.Sprintf("@%s was mentioned in #%d by %s but has not replied (last_post_seq=%d); all live members idle for %s", name, m.Seq, m.Agent, lastPostSeq[name], idleStr),
				SuggestedMessage: fmt.Sprintf("@%s you were mentioned in #%d by %s and have not replied; please pick up or report status.", name, m.Seq, m.Agent),
			}
		}
	}

	// 5c. coordinator_unread: coordinator has unread non-control posts after last_read_seq.
	unreadCount := 0
	for _, m := range nonControl {
		if m.Seq > coordLastRead && m.Agent != leadName && !swarm.IsRoleWorker(m.Agent, snap.Members.Members[m.Agent]) {
			unreadCount++
		}
	}
	if unreadCount > 0 {
		return StallReport{
			SwarmID:          swarmID,
			Stalled:          true,
			Kind:             StallKindCoordinatorUnread,
			Target:           leadName,
			IdleSeconds:      base.IdleSeconds,
			HeadSeq:          headSeq,
			Reason:           fmt.Sprintf("@%s has %d unread message(s) after seq #%d (head=#%d); all live members idle for %s", leadName, unreadCount, coordLastRead, headSeq, idleStr),
			SuggestedMessage: fmt.Sprintf("@%s you have %d unread board message(s) after #%d (latest #%d); please review and advance the swarm.", leadName, unreadCount, coordLastRead, headSeq),
		}
	}

	// 5d. unanswered_mention (coordinator): coordinator was explicitly mentioned in a
	// post newer than its own last post seq (even if last_read_seq already caught up).
	for i := len(nonControl) - 1; i >= 0; i-- {
		m := nonControl[i]
		if m.Agent == leadName {
			continue
		}
		mentions, all := messageMentions(m, memberNames)
		if (all || containsName(mentions, leadName)) && lastPostSeq[leadName] < m.Seq {
			return StallReport{
				SwarmID:          swarmID,
				Stalled:          true,
				Kind:             StallKindUnansweredMention,
				Target:           leadName,
				IdleSeconds:      base.IdleSeconds,
				HeadSeq:          headSeq,
				Reason:           fmt.Sprintf("@%s was mentioned in #%d by %s but has not replied (last_post_seq=%d); all live members idle for %s", leadName, m.Seq, m.Agent, lastPostSeq[leadName], idleStr),
				SuggestedMessage: fmt.Sprintf("@%s you were mentioned in #%d by %s and have not replied; please review and decide next steps.", leadName, m.Seq, m.Agent),
			}
		}
	}

	// 5e. idle_swarm: everyone is idle and none of the above specific causes matched.
	return StallReport{
		SwarmID:          swarmID,
		Stalled:          true,
		Kind:             StallKindIdleSwarm,
		Target:           leadName,
		IdleSeconds:      base.IdleSeconds,
		HeadSeq:          headSeq,
		Reason:           fmt.Sprintf("all %d live member(s) are idle with no new messages since #%d (%s ago)", len(liveNonRole), headSeq, idleStr),
		SuggestedMessage: fmt.Sprintf("@%s all live members have been idle for %s since #%d; please assign next work or close the swarm with [done].", leadName, idleStr, headSeq),
	}
}

// StallDetectorConfig configures stateful per-swarm stall deduplication and backoff.
type StallDetectorConfig struct {
	// IdleThreshold is the minimum idle duration before classifying a stall (default 3m).
	IdleThreshold time.Duration
	// Cooldown is the minimum duration between repeated nudges for the same stall
	// signature (default 10m).
	Cooldown time.Duration
	// MaxNudges is the maximum number of nudges allowed per unchanged stall
	// signature (default 3).
	MaxNudges int
	// Now overrides the clock for deterministic testing (defaults to time.Now).
	Now func() time.Time
}

type stallSignature struct {
	SwarmID string
	Kind    StallKind
	Target  string
	HeadSeq int
}

type swarmStallState struct {
	lastHeadSeq int
	sig         stallSignature
	nudges      int
	lastFiredAt time.Time
}

// StallDetector wraps AnalyzeStall with restrained per-swarm backoff so repeated
// checks never spam unchanged stalls and immediately reset when headSeq advances.
type StallDetector struct {
	idleThreshold time.Duration
	cooldown      time.Duration
	maxNudges     int
	nowFn         func() time.Time

	mu     sync.Mutex
	states map[string]*swarmStallState
}

// NewStallDetector creates a new StallDetector with sensible defaults.
func NewStallDetector(cfg StallDetectorConfig) *StallDetector {
	idle := cfg.IdleThreshold
	if idle <= 0 {
		idle = DefaultStallIdleThreshold
	}
	cooldown := cfg.Cooldown
	if cooldown <= 0 {
		cooldown = DefaultStallCooldown
	}
	maxNudges := cfg.MaxNudges
	if maxNudges <= 0 {
		maxNudges = DefaultStallMaxNudges
	}
	nowFn := cfg.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	return &StallDetector{
		idleThreshold: idle,
		cooldown:      cooldown,
		maxNudges:     maxNudges,
		nowFn:         nowFn,
		states:        make(map[string]*swarmStallState),
	}
}

// Check analyzes snap and reports whether a stall notification should be emitted
// under the restrained backoff policy:
//   - Never fires on consecutive checks for the same signature (swarmID+kind+target+headSeq).
//   - Allows at most MaxNudges (default 3) notifications per unchanged stall, spaced
//     by at least Cooldown (default 10m).
//   - Resets immediately whenever headSeq advances.
func (d *StallDetector) Check(snap *swarm.SwarmSnapshot) (StallReport, bool) {
	now := d.nowFn()
	report := AnalyzeStall(snap, StallOptions{
		IdleThreshold: d.idleThreshold,
		Now:           now,
	})
	if snap == nil {
		return report, false
	}
	swarmID := report.SwarmID
	if swarmID == "" {
		swarmID = snap.Dir
	}

	d.mu.Lock()
	defer d.mu.Unlock()

	st, exists := d.states[swarmID]
	if exists && report.HeadSeq > st.lastHeadSeq {
		delete(d.states, swarmID)
		st = nil
		exists = false
	}

	if !report.Stalled {
		return report, false
	}

	sig := stallSignature{
		SwarmID: swarmID,
		Kind:    report.Kind,
		Target:  report.Target,
		HeadSeq: report.HeadSeq,
	}

	if !exists || st.sig != sig {
		d.states[swarmID] = &swarmStallState{
			lastHeadSeq: report.HeadSeq,
			sig:         sig,
			nudges:      1,
			lastFiredAt: now,
		}
		return report, true
	}

	if st.nudges >= d.maxNudges {
		return report, false
	}
	if now.Sub(st.lastFiredAt) < d.cooldown {
		return report, false
	}

	st.nudges++
	st.lastFiredAt = now
	return report, true
}

// Reset clears the tracked backoff state for swarmID.
func (d *StallDetector) Reset(swarmID string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	delete(d.states, swarmID)
}

// StartStallWatcher starts an optional background goroutine that periodically
// evaluates all discovered swarms with the server's StallDetector and invokes
// onStall whenever a stall passes backoff/dedup checks.
// If interval <= 0, StartStallWatcher is a no-op and spawns no goroutines.
func (s *Server) StartStallWatcher(ctx context.Context, interval time.Duration, onStall func(ctx context.Context, report StallReport)) {
	if interval <= 0 {
		return
	}
	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				s.checkAllSwarmsForStall(ctx, onStall)
			}
		}
	}()
}

func (s *Server) checkAllSwarmsForStall(ctx context.Context, onStall func(ctx context.Context, report StallReport)) {
	locs := s.discoverLocations()
	for _, loc := range locs {
		if ctx.Err() != nil {
			return
		}
		swarmSnap := s.buildEnrichedSwarmSnapshot(ctx, loc)
		if swarmSnap == nil {
			continue
		}
		report, shouldNotify := s.stallDetector.Check(swarmSnap)
		if shouldNotify && onStall != nil {
			onStall(ctx, report)
		}
	}
}

func (s *Server) stallIdleThreshold() time.Duration {
	if s.cfg.StallIdleThreshold > 0 {
		return s.cfg.StallIdleThreshold
	}
	return DefaultStallIdleThreshold
}

// analyzeSnapshotStall builds an enriched swarm.SwarmSnapshot from data already
// loaded by buildSnapshot (avoiding redundant disk/LiveStatusProvider reads) and
// runs pure on-demand AnalyzeStall.
func (s *Server) analyzeSnapshotStall(
	loc SwarmLocation,
	roster swarm.MembersFile,
	planRaw json.RawMessage,
	rawMsgs []rawBoardMessage,
	resolvedMembers []MemberSnapshot,
	head int,
) StallReport {
	statusByName := make(map[string]MemberSnapshot, len(resolvedMembers))
	for _, rm := range resolvedMembers {
		statusByName[rm.Name] = rm
	}

	clonedMembers := make(map[string]*swarm.MemberRecord, len(roster.Members))
	for name, m := range roster.Members {
		if m == nil {
			continue
		}
		cp := *m
		if rm, ok := statusByName[name]; ok && !cp.Killed {
			if rm.Activity != "" {
				cp.Activity = rm.Activity
			}
			if rm.ActivityKind != "" {
				cp.ActivityKind = rm.ActivityKind
			}
			switch rm.Status {
			case "working":
				cp.WakeMode = swarm.WakeWorking
			case "waiting":
				if cp.WakeMode == swarm.WakeWorking || cp.WakeMode == "" {
					cp.WakeMode = swarm.WakeMentions
				}
			}
		}
		clonedMembers[name] = &cp
	}

	var plan *swarm.PlanFile
	if len(planRaw) > 0 {
		var p swarm.PlanFile
		if json.Unmarshal(planRaw, &p) == nil {
			plan = &p
		}
	}

	msgs := make([]swarm.BoardMessage, 0, len(rawMsgs))
	for _, rm := range rawMsgs {
		var ctrl map[string]any
		if len(rm.Control) > 0 && string(rm.Control) != "null" {
			_ = json.Unmarshal(rm.Control, &ctrl)
			if ctrl == nil {
				ctrl = map[string]any{"raw": true}
			}
		}
		msgs = append(msgs, swarm.BoardMessage{
			Seq:     rm.Seq,
			Agent:   rm.Agent,
			Text:    rm.Text,
			Time:    rm.Time,
			Kind:    rm.Kind,
			Channel: rm.Channel,
			Control: ctrl,
		})
	}

	swarmSnap := &swarm.SwarmSnapshot{
		Meta: swarm.SwarmMeta{
			SwarmID: loc.ID,
			Source:  loc.Source,
		},
		Members: swarm.MembersFile{
			Title:   roster.Title,
			Members: clonedMembers,
		},
		Plan:     plan,
		Messages: msgs,
		Head:     head,
		Dir:      loc.SwarmDir,
	}
	return AnalyzeStall(swarmSnap, StallOptions{
		IdleThreshold: s.stallIdleThreshold(),
	})
}

// buildEnrichedSwarmSnapshot loads a swarm's 4-file state and enriches member
// records with LiveStatusProvider / AGY transcript status for stall analysis.
func (s *Server) buildEnrichedSwarmSnapshot(ctx context.Context, loc SwarmLocation) *swarm.SwarmSnapshot {
	membersBytes, err := os.ReadFile(filepath.Join(loc.SwarmDir, "members.json"))
	if err != nil {
		return nil
	}
	var roster swarm.MembersFile
	if err := json.Unmarshal(membersBytes, &roster); err != nil {
		return nil
	}
	if roster.Members == nil {
		roster.Members = map[string]*swarm.MemberRecord{}
	}

	var meta swarm.SwarmMeta
	if metaBytes, err := os.ReadFile(filepath.Join(loc.SwarmDir, "swarm.json")); err == nil {
		_ = json.Unmarshal(metaBytes, &meta)
	}
	if meta.SwarmID == "" {
		meta.SwarmID = loc.ID
	}
	if meta.Source == "" {
		meta.Source = loc.Source
	}

	var plan *swarm.PlanFile
	if planBytes, err := readLimitedFile(filepath.Join(loc.SwarmDir, "plan.json"), viewMaxBytes); err == nil && len(planBytes) > 0 {
		var p swarm.PlanFile
		if json.Unmarshal(planBytes, &p) == nil {
			plan = &p
		}
	}

	boardBytes, _ := os.ReadFile(filepath.Join(loc.SwarmDir, "board.jsonl"))
	rawMsgs := parseBoardJSONL(boardBytes)
	msgs := make([]swarm.BoardMessage, 0, len(rawMsgs))
	head := 0
	for _, rm := range rawMsgs {
		if rm.Seq > head {
			head = rm.Seq
		}
		var ctrl map[string]any
		if len(rm.Control) > 0 && string(rm.Control) != "null" {
			_ = json.Unmarshal(rm.Control, &ctrl)
			if ctrl == nil {
				ctrl = map[string]any{"raw": true}
			}
		}
		msgs = append(msgs, swarm.BoardMessage{
			Seq:     rm.Seq,
			Agent:   rm.Agent,
			Text:    rm.Text,
			Time:    rm.Time,
			Kind:    rm.Kind,
			Channel: rm.Channel,
			Control: ctrl,
		})
	}

	// Enrich members with LiveStatusProvider / AGY transcript status.
	for _, m := range roster.Members {
		if m == nil || m.Killed {
			continue
		}
		resolved := ""
		lookupID := m.EffectiveThreadID()
		if s.cfg.LiveStatus != nil && lookupID != "" {
			if live, ok := s.cfg.LiveStatus.GetMemberStatus(ctx, lookupID); ok {
				if live.Status == "working" || live.Status == "waiting" {
					resolved = live.Status
				}
				if live.Activity != "" {
					m.Activity = live.Activity
				}
				if live.ActivityKind != "" {
					m.ActivityKind = live.ActivityKind
				}
			}
		}
		if resolved == "" && loc.Source == SourceAGY && loc.BrainRoot != "" && m.ConversationID != "" {
			if tr, ok := readAGYTranscriptSummary(loc.BrainRoot, m.ConversationID); ok {
				if tr.idle {
					resolved = "waiting"
				} else {
					resolved = "working"
				}
				if m.Activity == "" && tr.activity != "" {
					m.Activity = tr.activity
					m.ActivityKind = tr.activityKind
				}
			}
		}
		switch resolved {
		case "working":
			m.WakeMode = swarm.WakeWorking
		case "waiting":
			if m.WakeMode == swarm.WakeWorking || m.WakeMode == "" {
				m.WakeMode = swarm.WakeMentions
			}
		}
	}

	return &swarm.SwarmSnapshot{
		Meta:     meta,
		Members:  roster,
		Plan:     plan,
		Messages: msgs,
		Head:     head,
		Progress: swarm.ComputeProgress(roster, plan, msgs),
		Dir:      loc.SwarmDir,
	}
}

func messageMentions(m swarm.BoardMessage, memberNames []string) ([]string, bool) {
	if len(m.Mentions) > 0 || m.All {
		return m.Mentions, m.All
	}
	return swarm.ParseMentions(m.Text, memberNames)
}

func containsName(list []string, target string) bool {
	for _, item := range list {
		if item == target {
			return true
		}
	}
	return false
}

func parseStallTime(t string) (time.Time, bool) {
	t = strings.TrimSpace(t)
	if t == "" {
		return time.Time{}, false
	}
	for _, layout := range []string{
		time.RFC3339Nano,
		time.RFC3339,
	} {
		if parsed, err := time.Parse(layout, t); err == nil {
			return parsed, true
		}
	}
	if parsed, err := time.ParseInLocation(swarm.AGYTimeFormat, t, time.Local); err == nil {
		return parsed, true
	}
	return time.Time{}, false
}

func formatIdleDuration(d time.Duration) string {
	secs := int(d.Seconds())
	if secs < 60 {
		return fmt.Sprintf("%ds", secs)
	}
	mins := secs / 60
	remSecs := secs % 60
	if mins < 60 {
		if remSecs == 0 {
			return fmt.Sprintf("%dm", mins)
		}
		return fmt.Sprintf("%dm%ds", mins, remSecs)
	}
	hrs := mins / 60
	remMins := mins % 60
	return fmt.Sprintf("%dh%dm", hrs, remMins)
}
