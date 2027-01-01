package swarm

import (
	"os"
	"path/filepath"
)

const (
	// EnvDataRoot overrides the default ~/.bridgeswarm root directory.
	EnvDataRoot = "BSWARM_HOME"

	SourceBridgeSwarm = "bridgeswarm"
	SourceAGY         = "agy"

	RoleCoordinator = "coordinator"
	RoleWorker      = "worker"
	RoleMonitor     = "monitor"
	RoleNarrator    = "narrator"

	WakeWorking  = "working"
	WakeWaiting  = "waiting"
	WakeMentions = "mentions"
	WakeAny      = "any"
	WakeStopped  = "stopped"

	// AGYTimeFormat is the timestamp format used in AGY board.jsonl entries.
	AGYTimeFormat = "2006-01-02 15:04:05"
)

// DefaultDataRoot returns BSWARM_HOME if set, otherwise ~/.bridgeswarm.
func DefaultDataRoot() string {
	if env := os.Getenv(EnvDataRoot); env != "" {
		return env
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ".bridgeswarm"
	}
	return filepath.Join(home, ".bridgeswarm")
}

// SwarmDir returns the 4-file protocol directory for a bridgeSwarm swarm ID:
// <dataRoot>/swarms/<swarmId>/.system_generated/swarm
func SwarmDir(dataRoot, swarmID string) string {
	if dataRoot == "" {
		dataRoot = DefaultDataRoot()
	}
	return filepath.Join(dataRoot, "swarms", swarmID, ".system_generated", "swarm")
}

// SwarmMeta is the schema of swarm.json (100% AGY-compatible plus optional bridgeSwarm fields).
type SwarmMeta struct {
	Version   int    `json:"version"`
	Backend   string `json:"backend"`
	SwarmID   string `json:"swarm_id"`
	CreatedAt string `json:"created_at"`
	Source       string   `json:"source,omitempty"`
	Driver       string   `json:"driver,omitempty"`
	Workdir      string   `json:"workdir,omitempty"`
	ContextFiles []string `json:"context_files,omitempty"`
}

// MemberRecord is a single member entry in members.json.
type MemberRecord struct {
	ConversationID     string   `json:"conversation_id,omitempty"`
	T3ThreadID         string   `json:"t3_thread_id,omitempty"`
	Role               string   `json:"role"`
	DesiredState       string   `json:"desired_state,omitempty"`
	DesiredModel       string   `json:"desired_model,omitempty"`
	AppliedModel       string   `json:"applied_model,omitempty"`
	Model              string   `json:"model,omitempty"`
	Workspace          string   `json:"workspace,omitempty"`
	WorkspaceMode      string   `json:"workspace_mode,omitempty"`
	Phase              string   `json:"phase,omitempty"`
	WakeMode           string   `json:"wake_mode,omitempty"`
	WaitSince          int      `json:"wait_since,omitempty"`
	LastReadSeq        int      `json:"last_read_seq,omitempty"`
	LastNudgedSeq      int      `json:"last_nudged_seq,omitempty"`
	LastParkBlockedSeq int      `json:"last_park_blocked_seq,omitempty"`
	Killed             bool     `json:"killed"`
	Channels           []string `json:"channels,omitempty"`
	OwnedPaths         []string `json:"owned_paths,omitempty"`
	DependsOn          []string `json:"depends_on,omitempty"`
	PendingBrief       string   `json:"pending_brief,omitempty"`
	PreVerifyCmd       string   `json:"pre_verify_cmd,omitempty"`
	ContextFiles       []string `json:"context_files,omitempty"`
	SessionID          string   `json:"session_id,omitempty"`
	Driver             string   `json:"driver,omitempty"`
	Activity           string   `json:"activity,omitempty"`
	ActivityKind       string   `json:"activity_kind,omitempty"`
	PID                int      `json:"pid,omitempty"`
	AddedBy            string   `json:"added_by,omitempty"`
	UpdatedAt          string   `json:"updated_at,omitempty"`
}

// EffectiveThreadID returns T3ThreadID if present, falling back to ConversationID.
func (m *MemberRecord) EffectiveThreadID() string {
	if m == nil {
		return ""
	}
	if m.T3ThreadID != "" {
		return m.T3ThreadID
	}
	return m.ConversationID
}

// EffectiveStatus returns normalized status: "killed", "working", "stopped", or "waiting".
func (m *MemberRecord) EffectiveStatus() string {
	if m == nil {
		return "stopped"
	}
	if m.Killed {
		return "killed"
	}
	switch m.WakeMode {
	case WakeWorking:
		return "working"
	case WakeStopped:
		return "stopped"
	}
	if m.Phase == "STOPPED" || m.DesiredState == "STOPPED" {
		return "stopped"
	}
	return "waiting"
}

// MembersFile is the schema of members.json.
type MembersFile struct {
	Title   string                   `json:"title"`
	Members map[string]*MemberRecord `json:"members"`
}

// PlanGoal describes the top-level swarm goal in plan.json.
type PlanGoal struct {
	Title string `json:"title"`
	Line  string `json:"line,omitempty"`
}

// PlanThread groups related tasks/workers into a named workstream thread in plan.json.
type PlanThread struct {
	ID    string   `json:"id"`
	Title string   `json:"title"`
	Goal  string   `json:"goal,omitempty"`
	Tasks []string `json:"tasks"`
}

// PlanFile is the schema of plan.json.
type PlanFile struct {
	Goal    *PlanGoal         `json:"goal,omitempty"`
	Tasks   map[string]string `json:"tasks,omitempty"`
	Threads []PlanThread      `json:"threads,omitempty"`
}

// BoardMessage is a single JSONL line in board.jsonl.
type BoardMessage struct {
	Seq                      int            `json:"seq"`
	Agent                    string         `json:"agent"`
	Text                     string         `json:"text"`
	Time                     string         `json:"time"`
	Kind                     string         `json:"kind,omitempty"`
	Channel                  string         `json:"channel,omitempty"`
	RequestID                string         `json:"request_id,omitempty"`
	AuthorConversationID     string         `json:"author_conversation_id,omitempty"`
	AuthorRootConversationID string         `json:"author_root_conversation_id,omitempty"`
	Mentions                 []string       `json:"mentions,omitempty"`
	All                      bool           `json:"all,omitempty"`
	Control                  map[string]any `json:"control,omitempty"`
}

// MentionEdge represents a directed @mention from one member to another at a board seq.
type MentionEdge struct {
	From   string `json:"from"`
	To     string `json:"to"`
	Seq    int    `json:"seq"`
	All    bool   `json:"all,omitempty"`
	IsDone bool   `json:"is_done,omitempty"`
}

// WakeTarget identifies a member that should be woken by a board post.
type WakeTarget struct {
	Name           string `json:"name"`
	ThreadID       string `json:"thread_id,omitempty"`
	ConversationID string `json:"conversation_id,omitempty"`
	Driver         string `json:"driver,omitempty"`
	WakeMode       string `json:"wake_mode,omitempty"`
}

// WorkstreamProgress represents a single worker's derived progress state.
type WorkstreamProgress struct {
	Name    string `json:"name"`
	Task    string `json:"task,omitempty"`
	Status  string `json:"status"` // "done" | "working" | "waiting" | "queued" | "stopped"
	Killed  bool   `json:"killed"`
	DoneSeq int    `json:"done_seq,omitempty"`
	LastSeq int    `json:"last_seq,omitempty"`
}

// ProgressSummary aggregates swarm progress aligned with AGY hive.js.
type ProgressSummary struct {
	Total       int                  `json:"total"`
	Done        int                  `json:"done"`
	Working     int                  `json:"working"`
	Waiting     int                  `json:"waiting"`
	Queued      int                  `json:"queued"`
	Stopped     int                  `json:"stopped"`
	Killed      int                  `json:"killed"`
	Percent     int                  `json:"percent"`
	Closed      bool                 `json:"closed"`
	Workstreams []WorkstreamProgress `json:"workstreams"`
}

// SwarmSnapshot is a full point-in-time read of a swarm's 4-file state plus derived metrics.
type SwarmSnapshot struct {
	Meta     SwarmMeta       `json:"meta"`
	Members  MembersFile     `json:"members"`
	Plan     *PlanFile       `json:"plan,omitempty"`
	Messages []BoardMessage  `json:"messages"`
	Head     int             `json:"head"`
	Edges    []MentionEdge   `json:"edges,omitempty"`
	Progress ProgressSummary `json:"progress"`
	Dir      string          `json:"dir,omitempty"`
}
