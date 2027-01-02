package board

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/cooodyli/bridgeSwarm/internal/swarm"
)

const (
	SourceBridgeSwarm = swarm.SourceBridgeSwarm
	SourceAGY         = swarm.SourceAGY

	viewMaxBytes       = 64 * 1024
	transcriptTailSize = 64 * 1024
)

// MemberLiveStatus represents real-time status for a member thread/conversation,
// typically supplied by a driver's live-status reader (e.g. T3 SQLite reader).
type MemberLiveStatus struct {
	Status       string // "working" | "waiting" | "" (empty = fall back to file/wake_mode)
	Activity     string // short description of current tool/activity
	ActivityKind string // "tool" | "thinking" | ""
	Steps        int    // optional step count
	Provider     string // optional provider name (e.g. "antigravity", "codex", "claude")
	Model        string // optional full model ID (e.g. "antigravity/gemini-4-neon")
}

// LiveStatusProvider resolves real-time worker status by conversation/thread ID.
// Implementations must be safe for concurrent use.
type LiveStatusProvider interface {
	GetMemberStatus(ctx context.Context, threadID string) (MemberLiveStatus, bool)
}

// SwarmListItem is one entry returned by GET /api/swarms.
type SwarmListItem struct {
	SwarmID       string  `json:"swarmId"`
	Title         string  `json:"title"`
	Source        string  `json:"source"`
	ThreadID      string  `json:"threadId,omitempty"`
	CreatedAt     *string `json:"createdAt"`
	UpdatedAt     string  `json:"updatedAt"`
	UpdatedAtMs   int64   `json:"updatedAtMs"`
	MemberCount   int     `json:"memberCount"`
	WorkerCount   int     `json:"workerCount"`
	ActiveWorkers int     `json:"activeWorkers"`
	KilledWorkers int     `json:"killedWorkers"`
}

// SwarmLocation identifies a discovered swarm directory on disk.
type SwarmLocation struct {
	ID        string
	Source    string // SourceBridgeSwarm or SourceAGY
	SwarmDir  string // directory containing members.json & board.jsonl
	BrainRoot string // for AGY swarms, the brain/ dir containing <convId>/.system_generated/logs/transcript.jsonl
}

type rawBoardMessage struct {
	Seq     int             `json:"seq"`
	Agent   string          `json:"agent"`
	Text    string          `json:"text"`
	Time    string          `json:"time"`
	Kind    string          `json:"kind,omitempty"`
	Channel string          `json:"channel,omitempty"`
	Control json.RawMessage `json:"control,omitempty"`
}

var (
	safeIDRe       = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:%-]{0,255}$`)
	roleWorkerRe   = regexp.MustCompile(`^(narrator|monitor)(?:-\d+)?$`)
	narratorNameRe = regexp.MustCompile(`^narrator(?:-(\d+))?$`)
)

func isValidSwarmID(id string) bool {
	if id == "" || strings.Contains(id, "..") {
		return false
	}
	return safeIDRe.MatchString(id)
}

// DefaultBridgeSwarmRoot returns the default root directory for bridgeSwarm swarms.
// Respects BSWARM_HOME if set; otherwise uses ~/.bridgeswarm/swarms.
func DefaultBridgeSwarmRoot() string {
	return filepath.Join(swarm.DefaultDataRoot(), "swarms")
}

// DefaultAGYBrainRoots returns all existing AGY brain directories on this machine:
//   - ~/.t3/userdata/providers/antigravity/*/antigravity-acp/brain
//   - ~/.gemini/antigravity/brain
func DefaultAGYBrainRoots() []string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return nil
	}
	var candidates []string
	t3Glob := filepath.Join(home, ".t3", "userdata", "providers", "antigravity", "*", "antigravity-acp", "brain")
	if matches, err := filepath.Glob(t3Glob); err == nil {
		sort.Strings(matches)
		candidates = append(candidates, matches...)
	}
	candidates = append(candidates, filepath.Join(home, ".gemini", "antigravity", "brain"))

	seen := make(map[string]struct{}, len(candidates))
	var out []string
	for _, dir := range candidates {
		clean := filepath.Clean(dir)
		if _, ok := seen[clean]; ok {
			continue
		}
		if fi, err := os.Stat(clean); err == nil && fi.IsDir() {
			seen[clean] = struct{}{}
			out = append(out, clean)
		}
	}
	return out
}

func (s *Server) bridgeRoot() string {
	if s.cfg.BridgeSwarmRoot != "" {
		return s.cfg.BridgeSwarmRoot
	}
	return DefaultBridgeSwarmRoot()
}

func (s *Server) agyRoots() []string {
	if s.cfg.AGYBrainRoots != nil {
		return s.cfg.AGYBrainRoots
	}
	return DefaultAGYBrainRoots()
}

func swarmDirUnder(root, id string) (string, bool) {
	if root == "" || !isValidSwarmID(id) {
		return "", false
	}
	std := filepath.Join(root, id, ".system_generated", "swarm")
	if fi, err := os.Stat(filepath.Join(std, "members.json")); err == nil && !fi.IsDir() {
		return std, true
	}
	return "", false
}

// discoverLocations scans both bridgeSwarm root and AGY brain roots.
func (s *Server) discoverLocations() []SwarmLocation {
	seen := make(map[string]struct{})
	var locs []SwarmLocation

	scanRoot := func(root, source string) {
		if root == "" {
			return
		}
		entries, err := os.ReadDir(root)
		if err != nil {
			return
		}
		for _, e := range entries {
			if !e.IsDir() {
				continue
			}
			id := e.Name()
			if !isValidSwarmID(id) {
				continue
			}
			if _, dup := seen[id]; dup {
				continue
			}
			dir, ok := swarmDirUnder(root, id)
			if !ok {
				continue
			}
			seen[id] = struct{}{}
			brainRoot := ""
			if source == SourceAGY {
				brainRoot = root
			}
			locs = append(locs, SwarmLocation{
				ID:        id,
				Source:    source,
				SwarmDir:  dir,
				BrainRoot: brainRoot,
			})
		}
	}

	scanRoot(s.bridgeRoot(), SourceBridgeSwarm)
	for _, agyRoot := range s.agyRoots() {
		scanRoot(agyRoot, SourceAGY)
	}
	return locs
}

// DiscoverSwarms returns all swarms across bridgeSwarm and AGY sources, sorted newest first.
func (s *Server) DiscoverSwarms(_ context.Context) []SwarmListItem {
	locs := s.discoverLocations()
	items := make([]SwarmListItem, 0, len(locs))
	for _, loc := range locs {
		item, ok := readSwarmListItem(loc)
		if ok {
			items = append(items, item)
		}
	}
	sort.Slice(items, func(i, j int) bool {
		if items[i].UpdatedAtMs != items[j].UpdatedAtMs {
			return items[i].UpdatedAtMs > items[j].UpdatedAtMs
		}
		return items[i].SwarmID < items[j].SwarmID
	})
	return items
}

func readSwarmListItem(loc SwarmLocation) (SwarmListItem, bool) {
	membersPath := filepath.Join(loc.SwarmDir, "members.json")
	data, err := os.ReadFile(membersPath)
	if err != nil {
		return SwarmListItem{}, false
	}
	var roster swarm.MembersFile
	if err := json.Unmarshal(data, &roster); err != nil {
		return SwarmListItem{}, false
	}

	var meta swarm.SwarmMeta
	if metaBytes, err := os.ReadFile(filepath.Join(loc.SwarmDir, "swarm.json")); err == nil {
		_ = json.Unmarshal(metaBytes, &meta)
	}

	mtimeMs := fileMtimeMs(membersPath)
	if bMs := fileMtimeMs(filepath.Join(loc.SwarmDir, "board.jsonl")); bMs > mtimeMs {
		mtimeMs = bMs
	}
	if pMs := fileMtimeMs(filepath.Join(loc.SwarmDir, "plan.json")); pMs > mtimeMs {
		mtimeMs = pMs
	}

	var workerCount, activeWorkers, killedWorkers int
	var threadID string
	for _, m := range roster.Members {
		if m == nil {
			continue
		}
		if m.Role == swarm.RoleCoordinator {
			if threadID == "" && m.T3ThreadID != "" {
				threadID = m.T3ThreadID
			}
			continue
		}
		workerCount++
		if m.Killed {
			killedWorkers++
		} else {
			activeWorkers++
		}
	}

	title := roster.Title
	if title == "" {
		title = loc.ID
	}
	var createdAt *string
	if meta.CreatedAt != "" {
		c := meta.CreatedAt
		createdAt = &c
	}

	return SwarmListItem{
		SwarmID:       loc.ID,
		Title:         title,
		Source:        loc.Source,
		ThreadID:      threadID,
		CreatedAt:     createdAt,
		UpdatedAt:     time.UnixMilli(mtimeMs).UTC().Format(time.RFC3339Nano),
		UpdatedAtMs:   mtimeMs,
		MemberCount:   len(roster.Members),
		WorkerCount:   workerCount,
		ActiveWorkers: activeWorkers,
		KilledWorkers: killedWorkers,
	}, true
}

// ResolveSwarm locates the swarm for a conversation/thread ID (either as owner or member).
func (s *Server) ResolveSwarm(convID string) (SwarmLocation, string, bool) {
	if !isValidSwarmID(convID) {
		return SwarmLocation{}, "", false
	}

	// Fast path: direct directory match under bridgeSwarm root, then AGY roots.
	if dir, ok := swarmDirUnder(s.bridgeRoot(), convID); ok {
		loc := SwarmLocation{ID: convID, Source: SourceBridgeSwarm, SwarmDir: dir}
		roster := readRosterFile(filepath.Join(dir, "members.json"))
		return loc, findMemberByConv(roster, convID), true
	}
	for _, agyRoot := range s.agyRoots() {
		if dir, ok := swarmDirUnder(agyRoot, convID); ok {
			loc := SwarmLocation{ID: convID, Source: SourceAGY, SwarmDir: dir, BrainRoot: agyRoot}
			roster := readRosterFile(filepath.Join(dir, "members.json"))
			return loc, findMemberByConv(roster, convID), true
		}
	}

	// Slow path: scan all swarms for matching member conversation_id/t3_thread_id or swarm_id.
	for _, loc := range s.discoverLocations() {
		roster := readRosterFile(filepath.Join(loc.SwarmDir, "members.json"))
		if member := findMemberByConv(roster, convID); member != "" {
			return loc, member, true
		}
		if metaBytes, err := os.ReadFile(filepath.Join(loc.SwarmDir, "swarm.json")); err == nil {
			var meta swarm.SwarmMeta
			if json.Unmarshal(metaBytes, &meta) == nil && meta.SwarmID == convID {
				return loc, findMemberByConv(roster, convID), true
			}
		}
	}

	return SwarmLocation{}, "", false
}

func readRosterFile(path string) *swarm.MembersFile {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var r swarm.MembersFile
	if err := json.Unmarshal(data, &r); err != nil {
		return nil
	}
	if r.Members == nil {
		r.Members = map[string]*swarm.MemberRecord{}
	}
	return &r
}

func findMemberByConv(roster *swarm.MembersFile, convID string) string {
	if roster == nil || convID == "" {
		return ""
	}
	names := make([]string, 0, len(roster.Members))
	for name := range roster.Members {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		m := roster.Members[name]
		if m == nil {
			continue
		}
		if m.ConversationID == convID || m.T3ThreadID == convID {
			return name
		}
	}
	return ""
}

func fileMtimeMs(path string) int64 {
	fi, err := os.Stat(path)
	if err != nil {
		return 0
	}
	return fi.ModTime().UnixMilli()
}

// ---------------------------------------------------------------------------
// Snapshot & mention/transcript helpers matching AGY app.js / hive.js contract
// ---------------------------------------------------------------------------

type MemberSnapshot struct {
	Name               string       `json:"name"`
	ConversationID     string       `json:"conversation_id"`
	T3ThreadID         string       `json:"t3_thread_id,omitempty"`
	Model              string       `json:"model"`
	Driver             string       `json:"driver,omitempty"`
	Role               string       `json:"role"`
	WakeMode           string       `json:"wake_mode"`
	Status             string       `json:"status"`
	WaitSince          int          `json:"wait_since"`
	LastReadSeq        int          `json:"last_read_seq"`
	Unread             int          `json:"unread"`
	LastNudgedSeq      int          `json:"last_nudged_seq"`
	LastParkBlockedSeq int          `json:"last_park_blocked_seq"`
	Killed             bool         `json:"killed"`
	Steps              int          `json:"steps"`
	Activity           string       `json:"activity"`
	ActivityKind       string       `json:"activityKind"`
	Replied            bool         `json:"replied"`
	ReplyAsk           string       `json:"replyAsk"`
	Narrator           bool         `json:"narrator"`
	RoleWorker         bool         `json:"roleWorker"`
	Failure            *StepFailure `json:"failure"`
	TranscriptMtime    int64        `json:"transcriptMtime"`
	WorkspaceMode      string       `json:"workspace_mode,omitempty"`
	Workspace          string       `json:"workspace,omitempty"`
	Posts              int          `json:"posts"`
	LastPostSeq        int          `json:"lastPostSeq"`
	LastPostTime       string       `json:"lastPostTime"`
	LastPostTs         *int64       `json:"lastPostTs"`
}

type StepFailure struct {
	Kind string `json:"kind"`
	Text string `json:"text"`
}

type MessageSnapshot struct {
	Seq      int             `json:"seq"`
	Agent    string          `json:"agent"`
	Text     string          `json:"text"`
	Time     string          `json:"time"`
	Ts       *int64          `json:"ts"`
	Mentions []string        `json:"mentions"`
	All      bool            `json:"all"`
	Channel  string          `json:"channel,omitempty"`
	Control  json.RawMessage `json:"control,omitempty"`
}

type EdgeSnapshot struct {
	From   string `json:"from"`
	To     string `json:"to"`
	Count  int    `json:"count"`
	Direct int    `json:"direct"`
	ViaAll int    `json:"viaAll"`
}

type ViewSnapshot struct {
	Exists    bool            `json:"exists"`
	Dir       string          `json:"dir,omitempty"`
	Source    string          `json:"source,omitempty"`
	JSON      json.RawMessage `json:"json"`
	JSONMtime int64           `json:"jsonMtime"`
	JSONError string          `json:"jsonError"`
	HTML      *string         `json:"html"`
	HTMLKey   string          `json:"htmlKey"`
	HTMLMtime int64           `json:"htmlMtime"`
	HTMLError string          `json:"htmlError"`
}

type RawFiles struct {
	Members string `json:"members"`
	Board   string `json:"board"`
	Plan    string `json:"plan,omitempty"`
	Swarm   string `json:"swarm,omitempty"`
	View    string `json:"view,omitempty"`
}

type NarratorSnapshot struct {
	Name            string `json:"name"`
	ConversationID  string `json:"conversation_id"`
	State           string `json:"state"`
	Reason          string `json:"reason"`
	Detail          string `json:"detail"`
	LastReadSeq     int    `json:"last_read_seq"`
	TranscriptMtime int64  `json:"transcriptMtime"`
}

type SystemAttentionItem struct {
	ID             string `json:"id"`
	Kind           string `json:"kind"`
	Member         string `json:"member"`
	ConversationID string `json:"conversation_id"`
	Text           string `json:"text"`
	Detail         string `json:"detail"`
	Since          int64  `json:"since,omitempty"`
}

type SwarmSnapshot struct {
	ConversationID  string                `json:"conversationId"`
	Swarm           string                `json:"swarm"`
	Member          *string               `json:"member"`
	ID              string                `json:"id"`
	Title           string                `json:"title"`
	Origin          string                `json:"origin"`
	ETag            string                `json:"etag"`
	RosterKey       string                `json:"rosterKey"`
	Head            int                   `json:"head"`
	Members         []MemberSnapshot      `json:"members"`
	Messages        []MessageSnapshot     `json:"messages"`
	Edges           []EdgeSnapshot        `json:"edges"`
	Narrator        *NarratorSnapshot     `json:"narrator"`
	NarratorState   string                `json:"narratorState"`
	View            ViewSnapshot          `json:"view"`
	Plan            json.RawMessage       `json:"plan,omitempty"`
	BuiltinOverview bool                  `json:"builtinOverview,omitempty"`
	GraphTab        bool                  `json:"graphTab,omitempty"`
	RawTab          bool                  `json:"rawTab,omitempty"`
	AllowedFiles    map[string]string     `json:"allowedFiles"`
	URLHosts        []string              `json:"urlHosts"`
	SystemAttention []SystemAttentionItem `json:"systemAttention"`
	Stall           *StallReport          `json:"stall,omitempty"`
	Raw             *RawFiles             `json:"raw,omitempty"`
}

type postStats struct {
	posts        int
	lastPostSeq  int
	lastPostTime string
	lastPostTs   *int64
}

func (s *Server) buildSnapshot(ctx context.Context, loc SwarmLocation, convID, viewerMember string, includeRaw bool) *SwarmSnapshot {
	membersPath := filepath.Join(loc.SwarmDir, "members.json")
	boardPath := filepath.Join(loc.SwarmDir, "board.jsonl")
	planPath := filepath.Join(loc.SwarmDir, "plan.json")
	viewJSONPath := filepath.Join(loc.SwarmDir, "view.json")
	viewHTMLPath := filepath.Join(loc.SwarmDir, "view.html")

	membersBytes, _ := os.ReadFile(membersPath)
	boardBytes, _ := os.ReadFile(boardPath)

	var roster swarm.MembersFile
	if len(membersBytes) > 0 {
		_ = json.Unmarshal(membersBytes, &roster)
	}
	if roster.Members == nil {
		roster.Members = map[string]*swarm.MemberRecord{}
	}

	rawMsgs := parseBoardJSONL(boardBytes)

	names := make([]string, 0, len(roster.Members))
	for name, m := range roster.Members {
		if m != nil {
			names = append(names, name)
		}
	}
	sort.Strings(names)

	// Process messages, mentions, post counts, and edges.
	posts := make(map[string]*postStats, len(names))
	edgeMap := make(map[string]*EdgeSnapshot)
	messages := make([]MessageSnapshot, 0, len(rawMsgs))
	head := 0

	for _, rm := range rawMsgs {
		if rm.Seq > head {
			head = rm.Seq
		}
		ts := parseBoardTimeMs(rm.Time)
		ch := rm.Channel
		if ch == "main" {
			ch = ""
		}
		if len(rm.Control) > 0 && string(rm.Control) != "null" {
			messages = append(messages, MessageSnapshot{
				Seq:      rm.Seq,
				Agent:    rm.Agent,
				Text:     rm.Text,
				Time:     rm.Time,
				Ts:       ts,
				Mentions: []string{},
				All:      false,
				Channel:  ch,
				Control:  rm.Control,
			})
			continue
		}

		mentions, isAll := swarm.ParseMentions(rm.Text, names)
		if mentions == nil {
			mentions = []string{}
		}
		ps := posts[rm.Agent]
		if ps == nil {
			ps = &postStats{}
			posts[rm.Agent] = ps
		}
		ps.posts++
		ps.lastPostSeq = rm.Seq
		ps.lastPostTime = rm.Time
		ps.lastPostTs = ts

		if !swarm.IsRoleWorker(rm.Agent, roster.Members[rm.Agent]) {
			directSet := make(map[string]struct{}, len(mentions))
			targets := make(map[string]struct{})
			for _, mName := range mentions {
				directSet[mName] = struct{}{}
				targets[mName] = struct{}{}
			}
			if isAll {
				for _, n := range names {
					targets[n] = struct{}{}
				}
			}
			delete(targets, rm.Agent)
			for to := range targets {
				if swarm.IsRoleWorker(to, roster.Members[to]) {
					continue
				}
				key := rm.Agent + "\x00" + to
				e := edgeMap[key]
				if e == nil {
					e = &EdgeSnapshot{From: rm.Agent, To: to}
					edgeMap[key] = e
				}
				e.Count++
				if _, ok := directSet[to]; ok {
					e.Direct++
				} else {
					e.ViaAll++
				}
			}
		}

		messages = append(messages, MessageSnapshot{
			Seq:      rm.Seq,
			Agent:    rm.Agent,
			Text:     rm.Text,
			Time:     rm.Time,
			Ts:       ts,
			Mentions: mentions,
			All:      isAll,
			Channel:  ch,
		})
	}
	if head == 0 && len(messages) > 0 {
		head = len(messages)
	}

	edges := make([]EdgeSnapshot, 0, len(edgeMap))
	for _, e := range edgeMap {
		edges = append(edges, *e)
	}
	sort.Slice(edges, func(i, j int) bool {
		if edges[i].From != edges[j].From {
			return edges[i].From < edges[j].From
		}
		return edges[i].To < edges[j].To
	})

	// Build member snapshots with LiveStatusProvider / transcript fallback.
	members := make([]MemberSnapshot, 0, len(names))
	for _, name := range names {
		m := roster.Members[name]
		role := roleOf(name, m)
		convForUI := m.ConversationID
		if convForUI == "" && m.T3ThreadID != "" {
			convForUI = m.T3ThreadID
		}
		lookupID := m.EffectiveThreadID()

		model := m.Model
		if model == "" {
			model = m.AppliedModel
		}
		if model == "" {
			model = m.DesiredModel
		}

		status := ""
		activity := m.Activity
		activityKind := m.ActivityKind
		steps := 0
		var transcriptMtime int64

		if m.Killed {
			status = "killed"
		} else {
			// 1. Optional LiveStatusProvider (e.g. T3 SQLite reader).
			if s.cfg.LiveStatus != nil && lookupID != "" {
				if live, ok := s.cfg.LiveStatus.GetMemberStatus(ctx, lookupID); ok {
					if live.Status == "working" || live.Status == "waiting" {
						status = live.Status
					}
					if live.Activity != "" {
						activity = live.Activity
					}
					if live.ActivityKind != "" {
						activityKind = live.ActivityKind
					}
					if live.Steps > 0 {
						steps = live.Steps
					}
					if model == "" {
						if live.Model != "" {
							model = live.Model
						} else if live.Provider != "" {
							model = live.Provider
						}
					}
				}
			}

			// 2. For AGY swarms, inspect transcript.jsonl tail if status not resolved yet.
			if status == "" && loc.Source == SourceAGY && loc.BrainRoot != "" && m.ConversationID != "" {
				if tr, ok := readAGYTranscriptSummary(loc.BrainRoot, m.ConversationID); ok {
					if tr.idle {
						status = "waiting"
					} else {
						status = "working"
					}
					if activity == "" && tr.activity != "" {
						activity = tr.activity
						activityKind = tr.activityKind
					}
					if steps == 0 {
						steps = tr.steps
					}
					transcriptMtime = tr.mtimeMs
				}
			}

			// 3. Fallback to wake_mode / EffectiveStatus.
			if status == "" {
				switch m.WakeMode {
				case swarm.WakeMentions, swarm.WakeAny, "anything":
					status = "waiting"
				case swarm.WakeWorking:
					status = "working"
				default:
					if m.EffectiveStatus() == "working" {
						status = "working"
					} else {
						status = "waiting"
					}
				}
			}
		}

		unread := head - m.LastReadSeq
		if unread < 0 {
			unread = 0
		}

		ps := posts[name]
		if ps == nil {
			ps = &postStats{}
		}

		members = append(members, MemberSnapshot{
			Name:               name,
			ConversationID:     convForUI,
			T3ThreadID:         m.T3ThreadID,
			Model:              model,
			Driver:             m.Driver,
			Role:               role,
			WakeMode:           m.WakeMode,
			Status:             status,
			WaitSince:          m.WaitSince,
			LastReadSeq:        m.LastReadSeq,
			Unread:             unread,
			LastNudgedSeq:      m.LastNudgedSeq,
			LastParkBlockedSeq: m.LastParkBlockedSeq,
			Killed:             m.Killed,
			Steps:              steps,
			Activity:           activity,
			ActivityKind:       activityKind,
			Narrator:           narratorNameRe.MatchString(name) || role == swarm.RoleNarrator,
			RoleWorker:         swarm.IsRoleWorker(name, m),
			TranscriptMtime:    transcriptMtime,
			WorkspaceMode:      m.WorkspaceMode,
			Workspace:          m.Workspace,
			Posts:              ps.posts,
			LastPostSeq:        ps.lastPostSeq,
			LastPostTime:       ps.lastPostTime,
			LastPostTs:         ps.lastPostTs,
		})
	}

	sort.Slice(members, func(i, j int) bool {
		ci := 1
		if members[i].Role == swarm.RoleCoordinator {
			ci = 0
		}
		cj := 1
		if members[j].Role == swarm.RoleCoordinator {
			cj = 0
		}
		if ci != cj {
			return ci < cj
		}
		return members[i].Name < members[j].Name
	})

	// Plan (plan.json).
	var planRaw json.RawMessage
	if pBytes, err := readLimitedFile(planPath, viewMaxBytes); err == nil && len(bytes.TrimSpace(pBytes)) > 0 {
		if json.Valid(pBytes) {
			planRaw = json.RawMessage(bytes.TrimSpace(pBytes))
		}
	}

	// View (view.json, view.html).
	viewSnap, rawViewJSON := readViewFiles(loc.SwarmDir, viewJSONPath, viewHTMLPath)

	// Narrator state.
	var narratorSnap *NarratorSnapshot
	narratorState := "absent"
	for i := range members {
		if members[i].Narrator {
			m := &members[i]
			st := "working"
			if m.Killed {
				st = "killed"
			} else if m.Status == "waiting" {
				st = "waiting"
			}
			narratorState = st
			narratorSnap = &NarratorSnapshot{
				Name:            m.Name,
				ConversationID:  m.ConversationID,
				State:           st,
				LastReadSeq:     m.LastReadSeq,
				TranscriptMtime: m.TranscriptMtime,
			}
			break
		}
	}

	// Compute on-demand deterministic stall report (zero side effects).
	stallReport := s.analyzeSnapshotStall(loc, roster, planRaw, rawMsgs, members, head)

	// RosterKey & ETag.
	rosterKeyHash := sha256.New()
	for _, n := range names {
		m := roster.Members[n]
		_, _ = rosterKeyHash.Write([]byte(n + "\x1f" + roleOf(n, m) + "\x1e"))
	}
	rosterKey := hex.EncodeToString(rosterKeyHash.Sum(nil))[:16]

	etagHash := sha256.New()
	_, _ = etagHash.Write([]byte(loc.ID + "|" + viewerMember + "|" + roster.Title + "|"))
	_, _ = etagHash.Write(membersBytes)
	_, _ = etagHash.Write([]byte("|"))
	_, _ = etagHash.Write(boardBytes)
	_, _ = etagHash.Write([]byte("|"))
	_, _ = etagHash.Write(planRaw)
	_, _ = etagHash.Write([]byte("|"))
	_, _ = etagHash.Write([]byte(rawViewJSON))
	for _, m := range members {
		_, _ = etagHash.Write([]byte("|" + m.Name + ":" + m.Status + ":" + m.Activity))
	}
	if stallReport.Stalled {
		_, _ = etagHash.Write([]byte("|stall:1:" + string(stallReport.Kind) + ":" + stallReport.Target))
	} else {
		_, _ = etagHash.Write([]byte("|stall:0"))
	}
	etag := hex.EncodeToString(etagHash.Sum(nil))[:32]

	title := roster.Title
	if title == "" {
		title = loc.ID
	}

	var memberPtr *string
	if viewerMember != "" {
		vm := viewerMember
		memberPtr = &vm
	}

	snap := &SwarmSnapshot{
		ConversationID:  convID,
		Swarm:           loc.ID,
		Member:          memberPtr,
		ID:              loc.ID,
		Title:           title,
		Origin:          loc.Source,
		ETag:            etag,
		RosterKey:       rosterKey,
		Head:            head,
		Members:         members,
		Messages:        messages,
		Edges:           edges,
		Narrator:        narratorSnap,
		NarratorState:   narratorState,
		View:            viewSnap,
		Plan:            planRaw,
		BuiltinOverview: s.builtinOverview(),
		GraphTab:        s.graphTab(),
		RawTab:          s.rawTab(),
		AllowedFiles:    map[string]string{},
		URLHosts:        []string{"docs.google.com"},
		SystemAttention: []SystemAttentionItem{},
		Stall:           &stallReport,
	}
	if includeRaw {
		snap.Raw = &RawFiles{
			Members: string(membersBytes),
			Board:   string(boardBytes),
			View:    rawViewJSON,
		}
	}
	return snap
}

func readRawFiles(loc SwarmLocation) *RawFiles {
	membersBytes, _ := os.ReadFile(filepath.Join(loc.SwarmDir, "members.json"))
	boardBytes, _ := os.ReadFile(filepath.Join(loc.SwarmDir, "board.jsonl"))
	planBytes, _ := readLimitedFile(filepath.Join(loc.SwarmDir, "plan.json"), viewMaxBytes)
	swarmBytes, _ := readLimitedFile(filepath.Join(loc.SwarmDir, "swarm.json"), viewMaxBytes)
	viewBytes, _ := readLimitedFile(filepath.Join(loc.SwarmDir, "view.json"), viewMaxBytes)
	return &RawFiles{
		Members: string(membersBytes),
		Board:   string(boardBytes),
		Plan:    string(planBytes),
		Swarm:   string(swarmBytes),
		View:    string(viewBytes),
	}
}

func readViewFiles(dir, jsonPath, htmlPath string) (ViewSnapshot, string) {
	v := ViewSnapshot{
		Dir:    dir,
		Source: "swarm",
		JSON:   json.RawMessage("null"),
	}
	var rawJSON string

	if fi, err := os.Stat(jsonPath); err == nil && !fi.IsDir() {
		v.Exists = true
		v.JSONMtime = fi.ModTime().UnixMilli()
		if fi.Size() > viewMaxBytes {
			v.JSONError = "too_large"
		} else if data, err := os.ReadFile(jsonPath); err == nil {
			rawJSON = string(data)
			trimmed := bytes.TrimSpace(data)
			if len(trimmed) > 0 && trimmed[0] == '{' && json.Valid(trimmed) {
				v.JSON = json.RawMessage(trimmed)
			} else {
				v.JSONError = "invalid"
			}
		}
	}

	if fi, err := os.Stat(htmlPath); err == nil && !fi.IsDir() {
		v.Exists = true
		v.HTMLMtime = fi.ModTime().UnixMilli()
		if fi.Size() > viewMaxBytes {
			v.HTMLError = "too_large"
		} else if data, err := os.ReadFile(htmlPath); err == nil {
			text := string(data)
			if strings.TrimSpace(text) == "" {
				v.HTMLError = "empty"
			} else {
				v.HTML = &text
				v.HTMLKey = dir + "|" + time.UnixMilli(v.HTMLMtime).UTC().Format(time.RFC3339Nano)
			}
		}
	}

	return v, rawJSON
}

func readLimitedFile(path string, maxBytes int64) ([]byte, error) {
	fi, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if fi.IsDir() || fi.Size() > maxBytes {
		return nil, os.ErrInvalid
	}
	return os.ReadFile(path)
}

func parseBoardJSONL(data []byte) []rawBoardMessage {
	var out []rawBoardMessage
	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	for sc.Scan() {
		line := bytes.TrimSpace(sc.Bytes())
		if len(line) == 0 {
			continue
		}
		var m rawBoardMessage
		if err := json.Unmarshal(line, &m); err == nil {
			out = append(out, m)
		}
	}
	return out
}

func parseBoardTimeMs(t string) *int64 {
	t = strings.TrimSpace(t)
	if t == "" {
		return nil
	}
	for _, layout := range []string{
		time.RFC3339Nano,
		time.RFC3339,
		swarm.AGYTimeFormat,
	} {
		if parsed, err := time.ParseInLocation(layout, t, time.Local); err == nil {
			ms := parsed.UnixMilli()
			return &ms
		}
	}
	return nil
}

func roleOf(name string, m *swarm.MemberRecord) string {
	if m != nil && m.Role != "" && m.Role != swarm.RoleWorker {
		return m.Role
	}
	if sub := roleWorkerRe.FindStringSubmatch(name); len(sub) > 1 {
		return sub[1]
	}
	if m != nil {
		return m.Role
	}
	return ""
}

// ---------------------------------------------------------------------------
// Lightweight AGY transcript tail reader (for AGY native swarms)
// ---------------------------------------------------------------------------

type agyTranscriptSummary struct {
	idle         bool
	activity     string
	activityKind string
	steps        int
	mtimeMs      int64
}

type agyTranscriptStep struct {
	StepIndex int    `json:"step_index"`
	Type      string `json:"type"`
	Status    string `json:"status"`
	Source    string `json:"source"`
	Content   string `json:"content"`
	Error     string `json:"error"`
	ToolCalls []struct {
		Name string         `json:"name"`
		Args map[string]any `json:"args"`
	} `json:"tool_calls"`
}

func readAGYTranscriptSummary(brainRoot, convID string) (agyTranscriptSummary, bool) {
	if !isValidSwarmID(convID) {
		return agyTranscriptSummary{}, false
	}
	path := filepath.Join(brainRoot, convID, ".system_generated", "logs", "transcript.jsonl")
	f, err := os.Open(path)
	if err != nil {
		return agyTranscriptSummary{}, false
	}
	defer f.Close()

	fi, err := f.Stat()
	if err != nil || fi.IsDir() {
		return agyTranscriptSummary{}, false
	}

	var buf []byte
	if fi.Size() > transcriptTailSize {
		if _, err := f.Seek(-transcriptTailSize, io.SeekEnd); err != nil {
			return agyTranscriptSummary{}, false
		}
		buf, err = io.ReadAll(f)
		if err != nil {
			return agyTranscriptSummary{}, false
		}
		if nl := bytes.IndexByte(buf, '\n'); nl >= 0 {
			buf = buf[nl+1:]
		}
	} else {
		buf, err = io.ReadAll(f)
		if err != nil {
			return agyTranscriptSummary{}, false
		}
	}

	rawLines := bytes.Split(buf, []byte{'\n'})
	steps := make([]agyTranscriptStep, 0, len(rawLines))
	for _, line := range rawLines {
		line = bytes.TrimSpace(line)
		if len(line) == 0 {
			continue
		}
		var st agyTranscriptStep
		if json.Unmarshal(line, &st) == nil && st.Type != "" {
			// Skip render-only SYSTEM_SDK cards.
			if st.Type == "SYSTEM_MESSAGE" && st.Source == "SYSTEM_SDK" && st.Status == "DONE" && st.Content == "" && st.Error == "" {
				continue
			}
			steps = append(steps, st)
		}
	}
	if len(steps) == 0 {
		return agyTranscriptSummary{}, false
	}

	out := agyTranscriptSummary{
		mtimeMs: fi.ModTime().UnixMilli(),
		steps:   len(steps),
	}
	last := steps[len(steps)-1]
	if last.StepIndex > 0 && last.StepIndex+1 > out.steps {
		out.steps = last.StepIndex + 1
	}

	// Determine whether the latest turn ended (final reply or completed swarm_wait).
	var genericResults []agyTranscriptStep
	for i := len(steps) - 1; i >= 0; i-- {
		st := steps[i]
		if st.Type == "GENERIC" {
			genericResults = append([]agyTranscriptStep{st}, genericResults...)
			continue
		}
		if st.Type == "PLANNER_RESPONSE" {
			if len(st.ToolCalls) == 0 {
				out.idle = len(genericResults) == 0
			} else {
				waitIdx := -1
				for idx, tc := range st.ToolCalls {
					if tc.Name == "swarm_wait" {
						waitIdx = idx
						break
					}
				}
				if waitIdx >= 0 && len(genericResults) >= len(st.ToolCalls) && genericResults[waitIdx].Status == "DONE" {
					out.idle = true
				}
			}
			// Extract activity label from newest non-wait tool call.
			for j := len(st.ToolCalls) - 1; j >= 0; j-- {
				tc := st.ToolCalls[j]
				if tc.Name == "swarm_wait" {
					continue
				}
				if label := describeAGYToolCall(tc.Name, tc.Args); label != "" {
					out.activity = label
					out.activityKind = "tool"
					break
				}
			}
			break
		}
		break
	}

	return out, true
}

func describeAGYToolCall(name string, args map[string]any) string {
	switch name {
	case "swarm_wait":
		return "Waiting for posts"
	case "read_board":
		return "Reading the board"
	case "post_message":
		return "Posting to the board"
	}
	if s, ok := args["toolSummary"].(string); ok && strings.TrimSpace(s) != "" {
		return strings.Trim(strings.TrimSpace(s), `"`)
	}
	for _, k := range []string{"Path", "AbsolutePath", "TargetFile"} {
		if p, ok := args[k].(string); ok && p != "" {
			p = strings.Trim(p, `"`)
			base := filepath.Base(p)
			switch name {
			case "read_file":
				return "Read " + base
			case "write_file":
				return "Write " + base
			case "edit_file":
				return "Edit " + base
			}
		}
	}
	return name
}
