package mcp

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/cooodyli/bridgeSwarm/internal/driver"
	"github.com/cooodyli/bridgeSwarm/internal/swarm"
)

// Tool names exposed over MCP and reused by CLI subcommands.
const (
	ToolManage = "bswarm_manage"
	ToolPlan   = "bswarm_plan"
	ToolPost   = "bswarm_post"
	ToolRead   = "bswarm_read"
	ToolWait   = "bswarm_wait"
)

// ManageArgs are the arguments for bswarm_manage / HandleManage.
type ManageArgs struct {
	SwarmID       string `json:"swarm_id"`
	Action        string `json:"action"` // init | title | add | bind | status | kill
	Title         string `json:"title,omitempty"`
	Name          string `json:"name,omitempty"`
	Role          string `json:"role,omitempty"`
	Model         string `json:"model,omitempty"`
	Provider      string `json:"provider,omitempty"`
	Brief         string `json:"brief,omitempty"`
	ThreadID      string `json:"thread_id,omitempty"`
	T3ThreadID    string `json:"t3_thread_id,omitempty"`
	Workspace     string   `json:"workspace,omitempty"`
	WorkspaceMode string   `json:"workspace_mode,omitempty"`
	OwnedPaths    []string `json:"owned_paths,omitempty"`
	DependsOn     []string `json:"depends_on,omitempty"`
	PreVerifyCmd  string   `json:"pre_verify_cmd,omitempty"`
	ContextFiles  []string `json:"context_files,omitempty"`
	Branch        string   `json:"branch,omitempty"`
	Driver        string   `json:"driver,omitempty"`
	Workdir       string   `json:"workdir,omitempty"`
	PID           int      `json:"pid,omitempty"`
	Agent         string   `json:"agent,omitempty"`
}

// MemberStatusView is a concise member summary returned by status queries.
type MemberStatusView struct {
	Name          string   `json:"name"`
	Role          string   `json:"role"`
	Status        string   `json:"status"`
	WakeMode      string   `json:"wake_mode,omitempty"`
	Model         string   `json:"model,omitempty"`
	ThreadID      string   `json:"thread_id,omitempty"`
	SessionID     string   `json:"session_id,omitempty"`
	Workspace     string   `json:"workspace,omitempty"`
	WorkspaceMode string   `json:"workspace_mode,omitempty"`
	OwnedPaths    []string `json:"owned_paths,omitempty"`
	DependsOn     []string `json:"depends_on,omitempty"`
	PreVerifyCmd  string   `json:"pre_verify_cmd,omitempty"`
	Driver        string   `json:"driver,omitempty"`
	PID           int      `json:"pid,omitempty"`
	LastReadSeq   int      `json:"last_read_seq"`
	WaitSince     int      `json:"wait_since,omitempty"`
	Killed        bool     `json:"killed"`
	Activity      string   `json:"activity,omitempty"`
}

// ManageResult is returned by HandleManage.
type ManageResult struct {
	Status       string                 `json:"status"`
	Action       string                 `json:"action"`
	SwarmID      string                 `json:"swarm_id"`
	Dir          string                 `json:"dir,omitempty"`
	Title        string                 `json:"title,omitempty"`
	Member       string                 `json:"member,omitempty"`
	ThreadID     string                 `json:"thread_id,omitempty"`
	SessionID    string                 `json:"session_id,omitempty"`
	BriefSeq     int                    `json:"brief_seq,omitempty"`
	Head         int                    `json:"head,omitempty"`
	PID          int                    `json:"pid,omitempty"`
	WorktreePath string                 `json:"worktree_path,omitempty"`
	Branch       string                 `json:"branch,omitempty"`
	LogPath      string                 `json:"log_path,omitempty"`
	Instruction  *driver.Instruction    `json:"instruction,omitempty"`
	Members      []MemberStatusView     `json:"members,omitempty"`
	Progress     *swarm.ProgressSummary `json:"progress,omitempty"`
	WakeTargets  []swarm.WakeTarget     `json:"wake_targets,omitempty"`
}

// PlanArgs are the arguments for bswarm_plan / HandlePlan.
type PlanArgs struct {
	SwarmID string             `json:"swarm_id"`
	Action  string             `json:"action,omitempty"` // get | set (auto-detected if empty)
	Goal    *swarm.PlanGoal    `json:"goal,omitempty"`
	Tasks   map[string]string  `json:"tasks,omitempty"`
	Threads []swarm.PlanThread `json:"threads,omitempty"`
}

// PlanResult is returned by HandlePlan.
type PlanResult struct {
	Status  string          `json:"status"`
	SwarmID string          `json:"swarm_id"`
	Plan    *swarm.PlanFile `json:"plan"`
}

// PostArgs are the arguments for bswarm_post / HandlePost.
type PostArgs struct {
	SwarmID string `json:"swarm_id"`
	Agent   string `json:"agent"`
	Text    string `json:"text"`
	Kind    string `json:"kind,omitempty"`
	Channel string `json:"channel,omitempty"`
}

// PostResult is returned by HandlePost.
type PostResult struct {
	Status           string                `json:"status"`
	SwarmID          string                `json:"swarm_id"`
	Seq              int                   `json:"seq"`
	Message          swarm.BoardMessage    `json:"message"`
	Mentions         []string              `json:"mentions,omitempty"`
	All              bool                  `json:"all,omitempty"`
	IsDone           bool                  `json:"is_done,omitempty"`
	OutOfScopeFiles  []string              `json:"out_of_scope_files,omitempty"`
	LoopEscalated    bool                  `json:"loop_escalated,omitempty"`
	LoopReason       string                `json:"loop_reason,omitempty"`
	UnlockedMembers  []string              `json:"unlocked_members,omitempty"`
	WakeTargets      []swarm.WakeTarget    `json:"wake_targets,omitempty"`
	WakeInstructions []*driver.Instruction `json:"wake_instructions,omitempty"`
}

// ReadArgs are the arguments for bswarm_read / HandleRead.
type ReadArgs struct {
	SwarmID      string `json:"swarm_id"`
	Agent        string `json:"agent,omitempty"`
	Since        int    `json:"since,omitempty"`
	Limit        int    `json:"limit,omitempty"`
	Seqs         []int  `json:"seqs,omitempty"`
	Status       bool   `json:"status,omitempty"`
	MentionsOnly bool   `json:"mentions_only,omitempty"`
	Channel      string `json:"channel,omitempty"`
	BriefOnly    bool   `json:"brief_only,omitempty"`
}

// ReadResult is returned by HandleRead.
type ReadResult struct {
	SwarmID  string                 `json:"swarm_id"`
	Messages []swarm.BoardMessage   `json:"messages,omitempty"`
	Head     int                    `json:"head"`
	Members  []MemberStatusView     `json:"members,omitempty"`
	Progress *swarm.ProgressSummary `json:"progress,omitempty"`
}

// WaitArgs are the arguments for bswarm_wait / HandleWait.
type WaitArgs struct {
	SwarmID        string `json:"swarm_id"`
	Agent          string `json:"agent"`
	Since          int    `json:"since,omitempty"`
	MentionsOnly   *bool  `json:"mentions_only,omitempty"`
	TimeoutSeconds int    `json:"timeout_seconds,omitempty"`
	PollIntervalMs int    `json:"poll_interval_ms,omitempty"`
}

// WaitResult is returned by HandleWait.
type WaitResult struct {
	SwarmID   string               `json:"swarm_id"`
	Agent     string               `json:"agent"`
	Woken     bool                 `json:"woken"`
	Parked    bool                 `json:"parked,omitempty"`
	TimedOut  bool                 `json:"timed_out,omitempty"`
	WakeMode  string               `json:"wake_mode"`
	WaitSince int                  `json:"wait_since"`
	Head      int                  `json:"head"`
	Messages  []swarm.BoardMessage `json:"messages,omitempty"`
}

// Handler bundles the 5 core tool handlers bound to a DataRoot (defaults to swarm.DefaultDataRoot())
// and optional pluggable runtime drivers (e.g. "t3", "cli").
type Handler struct {
	DataRoot string

	mu      sync.RWMutex
	drivers map[string]driver.Driver
}

// NewHandler creates a Handler using dataRoot (or swarm.DefaultDataRoot() if empty).
func NewHandler(dataRoot string) *Handler {
	return &Handler{
		DataRoot: dataRoot,
		drivers:  make(map[string]driver.Driver),
	}
}

// RegisterDriver attaches a pluggable Driver under name (e.g. "t3", "cli").
// If name is empty, d.Name() is used. Passing nil removes the driver.
func (h *Handler) RegisterDriver(name string, d driver.Driver) *Handler {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.drivers == nil {
		h.drivers = make(map[string]driver.Driver)
	}
	key := strings.ToLower(strings.TrimSpace(name))
	if key == "" && d != nil {
		key = strings.ToLower(strings.TrimSpace(d.Name()))
	}
	if key == "" {
		return h
	}
	if d == nil {
		delete(h.drivers, key)
	} else {
		h.drivers[key] = d
	}
	return h
}

// WithDrivers registers all entries from drivers on the Handler and returns h.
func (h *Handler) WithDrivers(drivers map[string]driver.Driver) *Handler {
	for name, d := range drivers {
		h.RegisterDriver(name, d)
	}
	return h
}

// Driver looks up a registered Driver by name (case-insensitive).
func (h *Handler) Driver(name string) driver.Driver {
	key := strings.ToLower(strings.TrimSpace(name))
	if key == "" {
		return nil
	}
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.drivers[key]
}

func (h *Handler) store(swarmID string) (*swarm.Store, error) {
	if strings.TrimSpace(swarmID) == "" {
		return nil, errors.New("swarm_id is required")
	}
	root := h.DataRoot
	if root == "" {
		root = swarm.DefaultDataRoot()
	}
	return swarm.NewStore(root, swarmID), nil
}

func effectiveDriverName(memberDriver, swarmDriver string) string {
	if d := strings.ToLower(strings.TrimSpace(memberDriver)); d != "" {
		return d
	}
	return strings.ToLower(strings.TrimSpace(swarmDriver))
}

func cleanOwnedPaths(paths []string) []string {
	if len(paths) == 0 {
		return nil
	}
	var out []string
	seen := make(map[string]struct{}, len(paths))
	for _, p := range paths {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		if _, dup := seen[p]; dup {
			continue
		}
		seen[p] = struct{}{}
		out = append(out, p)
	}
	return out
}

func allDependenciesDone(deps []string, msgs []swarm.BoardMessage) bool {
	if len(deps) == 0 {
		return true
	}
	doneAgents := make(map[string]struct{})
	for _, m := range msgs {
		if m.Control != nil {
			continue
		}
		if swarm.IsDoneMessage(m.Text) {
			doneAgents[strings.ToLower(strings.TrimSpace(m.Agent))] = struct{}{}
		}
	}
	for _, d := range deps {
		if _, ok := doneAgents[strings.ToLower(strings.TrimSpace(d))]; !ok {
			return false
		}
	}
	return true
}

func memberViews(mf swarm.MembersFile) []MemberStatusView {
	names := make([]string, 0, len(mf.Members))
	for name := range mf.Members {
		names = append(names, name)
	}
	sort.Strings(names)
	out := make([]MemberStatusView, 0, len(names))
	for _, name := range names {
		rec := mf.Members[name]
		if rec == nil {
			continue
		}
		out = append(out, MemberStatusView{
			Name:          name,
			Role:          rec.Role,
			Status:        rec.EffectiveStatus(),
			WakeMode:      rec.WakeMode,
			Model:         rec.Model,
			ThreadID:      rec.EffectiveThreadID(),
			SessionID:     rec.SessionID,
			Workspace:     rec.Workspace,
			WorkspaceMode: rec.WorkspaceMode,
			OwnedPaths:    rec.OwnedPaths,
			DependsOn:     rec.DependsOn,
			PreVerifyCmd:  rec.PreVerifyCmd,
			Driver:        rec.Driver,
			PID:           rec.PID,
			LastReadSeq:   rec.LastReadSeq,
			WaitSince:     rec.WaitSince,
			Killed:        rec.Killed,
			Activity:      rec.Activity,
		})
	}
	return out
}

// mergeLiveStatus enriches a SwarmSnapshot's members & progress using any registered drivers.
func (h *Handler) mergeLiveStatus(ctx context.Context, snap *swarm.SwarmSnapshot) {
	if snap == nil || len(snap.Members.Members) == 0 {
		return
	}
	changed := false
	for name, rec := range snap.Members.Members {
		if rec == nil || rec.Killed {
			continue
		}
		drvName := effectiveDriverName(rec.Driver, snap.Meta.Driver)
		drv := h.Driver(drvName)
		if drv == nil {
			continue
		}
		stRes, err := drv.Status(ctx, driver.StatusRequest{
			SwarmID:  snap.Meta.SwarmID,
			Name:     name,
			ThreadID: rec.EffectiveThreadID(),
			PID:      rec.PID,
		})
		if err != nil {
			continue
		}
		switch strings.ToLower(strings.TrimSpace(stRes.State)) {
		case "working":
			rec.WakeMode = swarm.WakeWorking
			changed = true
		case "waiting":
			if rec.WakeMode == swarm.WakeWorking || rec.WakeMode == "" {
				rec.WakeMode = swarm.WakeMentions
			}
			changed = true
		case "stopped":
			rec.WakeMode = swarm.WakeStopped
			rec.Phase = "STOPPED"
			changed = true
		case "killed":
			rec.Killed = true
			rec.WakeMode = swarm.WakeStopped
			changed = true
		}
		if stRes.Activity != "" {
			rec.Activity = stRes.Activity
			changed = true
		}
		if stRes.ActivityKind != "" {
			rec.ActivityKind = stRes.ActivityKind
			changed = true
		}
	}
	if changed {
		snap.Progress = swarm.ComputeProgress(snap.Members, snap.Plan, snap.Messages)
	}
}

// HandleManage executes bswarm_manage (init|title|add|bind|status|kill).
func (h *Handler) HandleManage(ctx context.Context, args ManageArgs) (*ManageResult, error) {
	st, err := h.store(args.SwarmID)
	if err != nil {
		return nil, err
	}
	action := strings.ToLower(strings.TrimSpace(args.Action))
	if action == "" {
		return nil, errors.New("action is required (init|title|add|bind|status|kill)")
	}

	threadID := args.T3ThreadID
	if threadID == "" {
		threadID = args.ThreadID
	}

	switch action {
	case "init":
		meta := swarm.SwarmMeta{
			Version:      1,
			Backend:      "local",
			SwarmID:      args.SwarmID,
			Source:       swarm.SourceBridgeSwarm,
			Driver:       args.Driver,
			Workdir:      args.Workdir,
			ContextFiles: cleanOwnedPaths(args.ContextFiles),
		}
		coord := &swarm.MemberRecord{
			ConversationID: args.SwarmID,
			T3ThreadID:     threadID,
			Role:           swarm.RoleCoordinator,
			Model:          args.Model,
			Driver:         args.Driver,
			Workspace:      args.Workdir,
			WorkspaceMode:  "inherit",
			WakeMode:       swarm.WakeWorking,
		}
		if err := st.Init(meta, args.Title, coord); err != nil {
			return nil, err
		}
		snap, err := st.Snapshot()
		if err != nil {
			return nil, err
		}
		return &ManageResult{
			Status:   "initialized",
			Action:   action,
			SwarmID:  args.SwarmID,
			Dir:      st.Dir(),
			Title:    snap.Members.Title,
			Head:     snap.Head,
			Members:  memberViews(snap.Members),
			Progress: &snap.Progress,
		}, nil

	case "title":
		if strings.TrimSpace(args.Title) == "" {
			return nil, errors.New("title is required for action=title")
		}
		if err := st.SetTitle(args.Title); err != nil {
			return nil, err
		}
		return &ManageResult{
			Status:  "updated",
			Action:  action,
			SwarmID: args.SwarmID,
			Title:   args.Title,
		}, nil

	case "add":
		if err := swarm.ValidateMemberName(args.Name); err != nil {
			return nil, err
		}
		if !st.Exists() {
			// Auto-init if add is called before explicit init.
			if err := st.Init(swarm.SwarmMeta{
				SwarmID: args.SwarmID,
				Source:  swarm.SourceBridgeSwarm,
				Driver:  args.Driver,
				Workdir: args.Workdir,
			}, args.Title, nil); err != nil {
				return nil, err
			}
		}
		meta, _ := st.ReadMeta()
		effDriver := effectiveDriverName(args.Driver, meta.Driver)

		role := args.Role
		if role == "" {
			role = swarm.RoleWorker
		}
		addedBy := args.Agent
		if addedBy == "" {
			addedBy = swarm.RoleCoordinator
		}
		wsMode := args.WorkspaceMode
		if wsMode == "" {
			wsMode = "inherit"
		}
		dependsOn := cleanOwnedPaths(args.DependsOn)
		ctxFiles := cleanOwnedPaths(args.ContextFiles)
		preVerifyCmd := strings.TrimSpace(args.PreVerifyCmd)
		briefText := strings.TrimSpace(args.Brief)

		queued := false
		if len(dependsOn) > 0 {
			allMsgs, _, _ := st.ReadMessages(0, 0, nil)
			if !allDependenciesDone(dependsOn, allMsgs) {
				queued = true
			}
		}

		rec := &swarm.MemberRecord{
			ConversationID: threadID,
			T3ThreadID:     threadID,
			Role:           role,
			Model:          args.Model,
			Workspace:      args.Workspace,
			WorkspaceMode:  wsMode,
			OwnedPaths:     cleanOwnedPaths(args.OwnedPaths),
			DependsOn:      dependsOn,
			PreVerifyCmd:   preVerifyCmd,
			ContextFiles:   ctxFiles,
			Driver:         effDriver,
			PID:            args.PID,
			WakeMode:       swarm.WakeWorking,
			AddedBy:        addedBy,
		}
		if queued {
			rec.Phase = "QUEUED"
			rec.WakeMode = ""
			rec.PendingBrief = briefText
		}
		if err := st.UpsertMember(args.Name, rec); err != nil {
			return nil, err
		}

		if queued {
			return &ManageResult{
				Status:   "queued",
				Action:   action,
				SwarmID:  args.SwarmID,
				Dir:      st.Dir(),
				Member:   args.Name,
				ThreadID: threadID,
			}, nil
		}

		res := &ManageResult{
			Status:   "added",
			Action:   action,
			SwarmID:  args.SwarmID,
			Dir:      st.Dir(),
			Member:   args.Name,
			ThreadID: threadID,
		}

		if briefText != "" {
			if !swarm.MentionsMember(briefText, args.Name) {
				briefText = fmt.Sprintf("@%s %s", args.Name, briefText)
			}
			msg, err := st.AppendMessage(swarm.BoardMessage{
				Agent: addedBy,
				Text:  briefText,
				Kind:  "brief",
			})
			if err != nil {
				return nil, err
			}
			res.BriefSeq = msg.Seq
			res.Head = msg.Seq
			mf, err := st.ReadMembers()
			if err == nil {
				res.WakeTargets = swarm.ResolveWakeTargets(msg, mf.Members)
			}
		}

		// Invoke registered driver Spawn hook when applicable:
		// - "cli" driver: launch worker process (+ optional worktree) and persist PID/Workspace.
		// - "t3" driver: when threadID is empty, generate delegate_task instruction.
		if drv := h.Driver(effDriver); drv != nil {
			shouldSpawn := effDriver == "cli" || (effDriver == "t3" && threadID == "") || (effDriver != "t3" && effDriver != "cli")
			if shouldSpawn {
				repoDir := args.Workdir
				if repoDir == "" {
					repoDir = meta.Workdir
				}
				spawnBrief := briefText
				if mergedCtx := swarm.MergeContextFiles(meta.ContextFiles, ctxFiles); len(mergedCtx) > 0 {
					if snap := swarm.BuildContextSnapshot(repoDir, mergedCtx, 0); snap != "" {
						if spawnBrief != "" {
							spawnBrief = snap + "\n\n" + spawnBrief
						} else {
							spawnBrief = snap
						}
					}
				}
				spawnRes, err := drv.Spawn(ctx, driver.SpawnRequest{
					SwarmID:   args.SwarmID,
					Name:      args.Name,
					Model:     args.Model,
					Provider:  args.Provider,
					Brief:     spawnBrief,
					Workspace: wsMode,
					RepoDir:   repoDir,
					Branch:    args.Branch,
					ThreadID:  threadID,
				})
				if err != nil {
					return nil, err
				}
				res.PID = spawnRes.PID
				res.WorktreePath = spawnRes.WorktreePath
				res.Branch = spawnRes.Branch
				res.LogPath = spawnRes.LogPath
				res.Instruction = spawnRes.Instruction
				if spawnRes.ThreadID != "" {
					res.ThreadID = spawnRes.ThreadID
				}
				if spawnRes.SessionID != "" {
					res.SessionID = spawnRes.SessionID
				}
				if spawnRes.PID > 0 || spawnRes.WorktreePath != "" || spawnRes.ThreadID != "" || spawnRes.SessionID != "" {
					_ = st.UpdateMember(args.Name, func(m *swarm.MemberRecord) error {
						if spawnRes.PID > 0 {
							m.PID = spawnRes.PID
						}
						if spawnRes.WorktreePath != "" {
							m.Workspace = spawnRes.WorktreePath
						}
						if spawnRes.ThreadID != "" {
							m.T3ThreadID = spawnRes.ThreadID
							m.ConversationID = spawnRes.ThreadID
						}
						if spawnRes.SessionID != "" {
							m.SessionID = spawnRes.SessionID
						}
						return nil
					})
				}
			}
		}

		return res, nil

	case "bind":
		if strings.TrimSpace(args.Name) == "" {
			return nil, errors.New("name is required for action=bind")
		}
		if !st.Exists() {
			return nil, fmt.Errorf("swarm %q not found", args.SwarmID)
		}
		var updated swarm.MemberRecord
		err := st.UpdateMember(args.Name, func(rec *swarm.MemberRecord) error {
			if threadID != "" {
				rec.T3ThreadID = threadID
				rec.ConversationID = threadID
			}
			if args.Workspace != "" {
				rec.Workspace = args.Workspace
			}
			if args.WorkspaceMode != "" {
				rec.WorkspaceMode = args.WorkspaceMode
			}
			if args.Model != "" {
				rec.Model = args.Model
				rec.DesiredModel = args.Model
				rec.AppliedModel = args.Model
			}
			if args.Driver != "" {
				rec.Driver = strings.ToLower(strings.TrimSpace(args.Driver))
			}
			if args.PID > 0 {
				rec.PID = args.PID
			}
			if len(args.OwnedPaths) > 0 {
				rec.OwnedPaths = cleanOwnedPaths(args.OwnedPaths)
			}
			if len(args.DependsOn) > 0 {
				rec.DependsOn = cleanOwnedPaths(args.DependsOn)
			}
			if strings.TrimSpace(args.PreVerifyCmd) != "" {
				rec.PreVerifyCmd = strings.TrimSpace(args.PreVerifyCmd)
			}
			if len(args.ContextFiles) > 0 {
				rec.ContextFiles = cleanOwnedPaths(args.ContextFiles)
			}
			updated = *rec
			return nil
		})
		if err != nil {
			return nil, err
		}
		return &ManageResult{
			Status:       "bound",
			Action:       action,
			SwarmID:      args.SwarmID,
			Dir:          st.Dir(),
			Member:       args.Name,
			ThreadID:     updated.EffectiveThreadID(),
			SessionID:    updated.SessionID,
			PID:          updated.PID,
			WorktreePath: updated.Workspace,
		}, nil

	case "status":
		if !st.Exists() {
			return nil, fmt.Errorf("swarm %q not found", args.SwarmID)
		}
		snap, err := st.Snapshot()
		if err != nil {
			return nil, err
		}
		h.mergeLiveStatus(ctx, snap)
		return &ManageResult{
			Status:   "ok",
			Action:   action,
			SwarmID:  args.SwarmID,
			Dir:      st.Dir(),
			Title:    snap.Members.Title,
			Head:     snap.Head,
			Members:  memberViews(snap.Members),
			Progress: &snap.Progress,
		}, nil

	case "kill":
		if strings.TrimSpace(args.Name) == "" {
			return nil, errors.New("name is required for action=kill")
		}
		meta, _ := st.ReadMeta()
		mf, mfErr := st.ReadMembers()
		if mfErr == nil {
			if rec, ok := mf.Members[args.Name]; ok && rec != nil {
				effDriver := effectiveDriverName(rec.Driver, meta.Driver)
				if drv := h.Driver(effDriver); drv != nil {
					if err := drv.Kill(ctx, driver.KillRequest{
						SwarmID:      args.SwarmID,
						Name:         args.Name,
						ThreadID:     rec.EffectiveThreadID(),
						PID:          rec.PID,
						WorktreePath: rec.Workspace,
						RepoDir:      meta.Workdir,
						Branch:       args.Branch,
					}); err != nil {
						return nil, err
					}
				}
			}
		}
		if err := st.KillMember(args.Name); err != nil {
			return nil, err
		}
		return &ManageResult{
			Status:  "killed",
			Action:  action,
			SwarmID: args.SwarmID,
			Member:  args.Name,
		}, nil

	default:
		return nil, fmt.Errorf("unsupported action %q: expected init|title|add|bind|status|kill", action)
	}
}

// HandlePlan executes bswarm_plan (reads or updates plan.json).
func (h *Handler) HandlePlan(_ context.Context, args PlanArgs) (*PlanResult, error) {
	st, err := h.store(args.SwarmID)
	if err != nil {
		return nil, err
	}
	action := strings.ToLower(strings.TrimSpace(args.Action))
	hasUpdates := args.Goal != nil || args.Tasks != nil || args.Threads != nil
	if action == "get" || (action == "" && !hasUpdates) {
		plan, err := st.ReadPlan()
		if err != nil {
			return nil, err
		}
		return &PlanResult{
			Status:  "ok",
			SwarmID: args.SwarmID,
			Plan:    plan,
		}, nil
	}

	existing, err := st.ReadPlan()
	if err != nil {
		return nil, err
	}
	if existing == nil {
		existing = &swarm.PlanFile{}
	}
	if args.Goal != nil {
		existing.Goal = args.Goal
	}
	if args.Tasks != nil {
		existing.Tasks = args.Tasks
	}
	if args.Threads != nil {
		existing.Threads = args.Threads
	}
	if err := st.WritePlan(existing); err != nil {
		return nil, err
	}
	return &PlanResult{
		Status:  "updated",
		SwarmID: args.SwarmID,
		Plan:    existing,
	}, nil
}

// HandlePost executes bswarm_post (appends to board.jsonl, resolves wake_targets, and triggers registered drivers).
func (h *Handler) HandlePost(ctx context.Context, args PostArgs) (*PostResult, error) {
	st, err := h.store(args.SwarmID)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(args.Agent) == "" {
		return nil, errors.New("agent is required")
	}
	if strings.TrimSpace(args.Text) == "" {
		return nil, errors.New("text is required")
	}
	if !st.Exists() {
		return nil, fmt.Errorf("swarm %q not found; initialize with bswarm_manage(action=\"init\") first", args.SwarmID)
	}

	msg, err := st.AppendMessage(swarm.BoardMessage{
		Agent:   args.Agent,
		Text:    args.Text,
		Kind:    args.Kind,
		Channel: args.Channel,
	})
	if err != nil {
		return nil, err
	}

	isDone := swarm.IsDoneMessage(msg.Text)
	meta, _ := st.ReadMeta()
	mf, err := st.ReadMembers()
	var (
		wakeTargets      []swarm.WakeTarget
		wakeInstructions []*driver.Instruction
		outOfScopeFiles  []string
		ownershipNote    string
		loopDet          swarm.LoopDetection
		unlockedMembers  []string
	)
	if err == nil {
		// Soft Ownership Feedback: non-blocking check on [done] posts when owned_paths is configured.
		if isDone {
			if senderRec := mf.Members[msg.Agent]; senderRec != nil && len(senderRec.OwnedPaths) > 0 {
				workdir := senderRec.Workspace
				if workdir == "" {
					workdir = meta.Workdir
				}
				if workdir != "" {
					outOfScopeFiles = swarm.CheckWorkspaceOwnership(workdir, senderRec.OwnedPaths)
					if len(outOfScopeFiles) > 0 {
						ownershipNote = swarm.FormatOwnershipNote(msg.Agent, outOfScopeFiles)
					}
				}
			}
		}

		wakeTargets = swarm.ResolveWakeTargets(msg, mf.Members)

		// Read full board history once for loop escalation and depends_on auto-unlock.
		allMsgs, _, readErr := st.ReadMessages(0, 0, nil)
		if readErr == nil {
			loopDet = swarm.DetectPingPongLoop(allMsgs, msg, swarm.DefaultLoopThreshold)
		}
		if loopDet.Detected {
			hasCoord := false
			for _, t := range wakeTargets {
				if t.Name == swarm.RoleCoordinator {
					hasCoord = true
					break
				}
			}
			if !hasCoord {
				if coordRec, ok := mf.Members[swarm.RoleCoordinator]; ok && coordRec != nil && !coordRec.Killed {
					wakeTargets = append(wakeTargets, swarm.WakeTarget{
						Name:           swarm.RoleCoordinator,
						ThreadID:       coordRec.EffectiveThreadID(),
						ConversationID: coordRec.ConversationID,
						Driver:         coordRec.Driver,
						WakeMode:       coordRec.WakeMode,
					})
					sort.Slice(wakeTargets, func(i, j int) bool {
						return wakeTargets[i].Name < wakeTargets[j].Name
					})
				}
			}
		}

		for _, target := range wakeTargets {
			effDriver := effectiveDriverName(target.Driver, meta.Driver)
			drv := h.Driver(effDriver)
			if drv == nil {
				continue
			}
			targetRec := mf.Members[target.Name]
			sessionID := ""
			if targetRec != nil {
				sessionID = targetRec.SessionID
			}

			wakeMsg := msg.Text
			if targetRec != nil && strings.TrimSpace(targetRec.PreVerifyCmd) != "" {
				wd := targetRec.Workspace
				if wd == "" {
					wd = meta.Workdir
				}
				if pvNote := swarm.FormatPreVerifyNote(swarm.RunPreVerify(ctx, wd, targetRec.PreVerifyCmd, 0)); pvNote != "" {
					wakeMsg = pvNote + "\n\n" + wakeMsg
				}
			}
			if ownershipNote != "" {
				wakeMsg += "\n" + ownershipNote
			}
			if loopDet.Detected && target.Name == swarm.RoleCoordinator {
				wakeMsg += "\n" + swarm.FormatLoopHint(loopDet)
			}

			wakeRes, wakeErr := drv.Wake(ctx, driver.WakeRequest{
				SwarmID:   args.SwarmID,
				Name:      target.Name,
				ThreadID:  target.ThreadID,
				SessionID: sessionID,
				Message:   wakeMsg,
				Seq:       msg.Seq,
				Sender:    msg.Agent,
			})
			if wakeErr == nil {
				if wakeRes.SessionID != "" && wakeRes.SessionID != sessionID {
					_ = st.UpdateMember(target.Name, func(m *swarm.MemberRecord) error {
						m.SessionID = wakeRes.SessionID
						return nil
					})
				}
				if wakeRes.Instruction != nil {
					wakeInstructions = append(wakeInstructions, wakeRes.Instruction)
				}
			}
		}

		// Lightweight depends_on Auto-Unlock on [done] posts.
		if isDone && readErr == nil {
			memberNames := make([]string, 0, len(mf.Members))
			for name := range mf.Members {
				memberNames = append(memberNames, name)
			}
			sort.Strings(memberNames)

			for _, name := range memberNames {
				rec := mf.Members[name]
				if rec == nil || rec.Killed || rec.Phase != "QUEUED" || len(rec.DependsOn) == 0 {
					continue
				}
				if !allDependenciesDone(rec.DependsOn, allMsgs) {
					continue
				}

				pendingBrief := strings.TrimSpace(rec.PendingBrief)
				_ = st.UpdateMember(name, func(m *swarm.MemberRecord) error {
					m.Phase = "RUNNING"
					m.WakeMode = swarm.WakeWorking
					m.PendingBrief = ""
					return nil
				})
				unlockedMembers = append(unlockedMembers, name)

				briefSeq := msg.Seq
				if pendingBrief != "" {
					if !swarm.MentionsMember(pendingBrief, name) {
						pendingBrief = fmt.Sprintf("@%s %s", name, pendingBrief)
					}
					addedBy := rec.AddedBy
					if addedBy == "" {
						addedBy = swarm.RoleCoordinator
					}
					if bm, bErr := st.AppendMessage(swarm.BoardMessage{
						Agent: addedBy,
						Text:  pendingBrief,
						Kind:  "brief",
					}); bErr == nil {
						briefSeq = bm.Seq
					}
				}

				wd := rec.Workspace
				if wd == "" {
					wd = meta.Workdir
				}
				var pvNote string
				if strings.TrimSpace(rec.PreVerifyCmd) != "" {
					pvNote = swarm.FormatPreVerifyNote(swarm.RunPreVerify(ctx, wd, rec.PreVerifyCmd, 0))
				}

				effDriver := effectiveDriverName(rec.Driver, meta.Driver)
				drv := h.Driver(effDriver)
				if drv == nil {
					continue
				}

				promptText := pendingBrief
				if promptText == "" {
					promptText = fmt.Sprintf("@%s dependencies complete (%s); proceed", name, strings.Join(rec.DependsOn, ", "))
				}
				if pvNote != "" {
					promptText = pvNote + "\n\n" + promptText
				}

				if rec.EffectiveThreadID() != "" || rec.PID > 0 {
					wakeRes, wakeErr := drv.Wake(ctx, driver.WakeRequest{
						SwarmID:   args.SwarmID,
						Name:      name,
						ThreadID:  rec.EffectiveThreadID(),
						SessionID: rec.SessionID,
						Message:   promptText,
						Seq:       briefSeq,
						Sender:    msg.Agent,
					})
					if wakeErr == nil {
						if wakeRes.SessionID != "" && wakeRes.SessionID != rec.SessionID {
							_ = st.UpdateMember(name, func(m *swarm.MemberRecord) error {
								m.SessionID = wakeRes.SessionID
								return nil
							})
						}
						if wakeRes.Instruction != nil {
							wakeInstructions = append(wakeInstructions, wakeRes.Instruction)
						}
					}
				} else {
					spawnBrief := promptText
					if mergedCtx := swarm.MergeContextFiles(meta.ContextFiles, rec.ContextFiles); len(mergedCtx) > 0 {
						if snap := swarm.BuildContextSnapshot(wd, mergedCtx, 0); snap != "" {
							spawnBrief = snap + "\n\n" + spawnBrief
						}
					}
					wsMode := rec.WorkspaceMode
					if wsMode == "" {
						wsMode = "inherit"
					}
					spawnRes, spawnErr := drv.Spawn(ctx, driver.SpawnRequest{
						SwarmID:   args.SwarmID,
						Name:      name,
						Model:     rec.Model,
						Brief:     spawnBrief,
						Workspace: wsMode,
						RepoDir:   wd,
					})
					if spawnErr == nil {
						if spawnRes.PID > 0 || spawnRes.WorktreePath != "" || spawnRes.ThreadID != "" || spawnRes.SessionID != "" {
							_ = st.UpdateMember(name, func(m *swarm.MemberRecord) error {
								if spawnRes.PID > 0 {
									m.PID = spawnRes.PID
								}
								if spawnRes.WorktreePath != "" {
									m.Workspace = spawnRes.WorktreePath
								}
								if spawnRes.ThreadID != "" {
									m.T3ThreadID = spawnRes.ThreadID
									m.ConversationID = spawnRes.ThreadID
								}
								if spawnRes.SessionID != "" {
									m.SessionID = spawnRes.SessionID
								}
								return nil
							})
						}
						if spawnRes.Instruction != nil {
							wakeInstructions = append(wakeInstructions, spawnRes.Instruction)
						}
					}
				}
			}
		}
	}

	return &PostResult{
		Status:           "posted",
		SwarmID:          args.SwarmID,
		Seq:              msg.Seq,
		Message:          msg,
		Mentions:         msg.Mentions,
		All:              msg.All,
		IsDone:           isDone,
		OutOfScopeFiles:  outOfScopeFiles,
		LoopEscalated:    loopDet.Detected,
		LoopReason:       loopDet.Reason,
		UnlockedMembers:  unlockedMembers,
		WakeTargets:      wakeTargets,
		WakeInstructions: wakeInstructions,
	}, nil
}

// HandleRead executes bswarm_read (reads board messages or roster status).
func (h *Handler) HandleRead(ctx context.Context, args ReadArgs) (*ReadResult, error) {
	st, err := h.store(args.SwarmID)
	if err != nil {
		return nil, err
	}
	if !st.Exists() {
		return nil, fmt.Errorf("swarm %q not found", args.SwarmID)
	}

	if args.Status {
		snap, err := st.Snapshot()
		if err != nil {
			return nil, err
		}
		h.mergeLiveStatus(ctx, snap)
		return &ReadResult{
			SwarmID:  args.SwarmID,
			Head:     snap.Head,
			Members:  memberViews(snap.Members),
			Progress: &snap.Progress,
		}, nil
	}

	limit := args.Limit
	if limit <= 0 && len(args.Seqs) == 0 {
		limit = 20
	}
	msgs, head, err := st.ReadMessagesFiltered(args.Since, limit, args.Seqs, swarm.ReadFilter{
		Agent:        args.Agent,
		MentionsOnly: args.MentionsOnly,
		Channel:      args.Channel,
		BriefOnly:    args.BriefOnly,
	})
	if err != nil {
		return nil, err
	}
	if args.Agent != "" && head > 0 {
		_ = st.MarkRead(args.Agent, head)
	}
	if msgs == nil {
		msgs = []swarm.BoardMessage{}
	}
	return &ReadResult{
		SwarmID:  args.SwarmID,
		Messages: msgs,
		Head:     head,
	}, nil
}

// HandleWait executes bswarm_wait (parks agent and optionally polls until a matching message arrives).
func (h *Handler) HandleWait(ctx context.Context, args WaitArgs) (*WaitResult, error) {
	st, err := h.store(args.SwarmID)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(args.Agent) == "" {
		return nil, errors.New("agent is required")
	}
	if !st.Exists() {
		return nil, fmt.Errorf("swarm %q not found", args.SwarmID)
	}

	mentionsOnly := true
	if args.MentionsOnly != nil {
		mentionsOnly = *args.MentionsOnly
	}
	wakeMode := swarm.WakeMentions
	if !mentionsOnly {
		wakeMode = swarm.WakeAny
	}

	mf, err := st.ReadMembers()
	if err != nil {
		return nil, err
	}
	head, err := st.HeadSeq()
	if err != nil {
		return nil, err
	}

	waitSince := args.Since
	if waitSince <= 0 {
		if rec, ok := mf.Members[args.Agent]; ok && rec != nil && rec.LastReadSeq > 0 {
			waitSince = rec.LastReadSeq
		} else {
			waitSince = head
		}
	}

	checkMessages := func() ([]swarm.BoardMessage, int, bool, error) {
		msgs, curHead, err := st.ReadMessages(waitSince, 0, nil)
		if err != nil {
			return nil, 0, false, err
		}
		var triggered bool
		for _, m := range msgs {
			if m.Control != nil || m.Agent == args.Agent {
				continue
			}
			if !mentionsOnly || swarm.MentionsMember(m.Text, args.Agent) {
				triggered = true
				break
			}
		}
		return msgs, curHead, triggered, nil
	}

	// Check immediately before parking.
	if msgs, curHead, triggered, err := checkMessages(); err != nil {
		return nil, err
	} else if triggered {
		_ = st.MarkRead(args.Agent, curHead)
		_ = st.SetWakeMode(args.Agent, swarm.WakeWorking, curHead)
		return &WaitResult{
			SwarmID:   args.SwarmID,
			Agent:     args.Agent,
			Woken:     true,
			WakeMode:  swarm.WakeWorking,
			WaitSince: waitSince,
			Head:      curHead,
			Messages:  msgs,
		}, nil
	}

	// Park member on the board.
	_ = st.SetWakeMode(args.Agent, wakeMode, waitSince)

	if args.TimeoutSeconds <= 0 {
		return &WaitResult{
			SwarmID:   args.SwarmID,
			Agent:     args.Agent,
			Woken:     false,
			Parked:    true,
			WakeMode:  wakeMode,
			WaitSince: waitSince,
			Head:      head,
		}, nil
	}

	pollMs := args.PollIntervalMs
	if pollMs <= 0 {
		pollMs = 250
	}
	deadline := time.NewTimer(time.Duration(args.TimeoutSeconds) * time.Second)
	defer deadline.Stop()
	ticker := time.NewTicker(time.Duration(pollMs) * time.Millisecond)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			curHead, _ := st.HeadSeq()
			return &WaitResult{
				SwarmID:   args.SwarmID,
				Agent:     args.Agent,
				Woken:     false,
				TimedOut:  true,
				WakeMode:  wakeMode,
				WaitSince: waitSince,
				Head:      curHead,
			}, ctx.Err()
		case <-deadline.C:
			curHead, _ := st.HeadSeq()
			return &WaitResult{
				SwarmID:   args.SwarmID,
				Agent:     args.Agent,
				Woken:     false,
				TimedOut:  true,
				WakeMode:  wakeMode,
				WaitSince: waitSince,
				Head:      curHead,
			}, nil
		case <-ticker.C:
			msgs, curHead, triggered, err := checkMessages()
			if err != nil {
				return nil, err
			}
			if triggered {
				_ = st.MarkRead(args.Agent, curHead)
				_ = st.SetWakeMode(args.Agent, swarm.WakeWorking, curHead)
				return &WaitResult{
					SwarmID:   args.SwarmID,
					Agent:     args.Agent,
					Woken:     true,
					WakeMode:  swarm.WakeWorking,
					WaitSince: waitSince,
					Head:      curHead,
					Messages:  msgs,
				}, nil
			}
		}
	}
}

// Package-level convenience wrappers for CLI subcommands.

func HandleManage(ctx context.Context, dataRoot string, args ManageArgs) (*ManageResult, error) {
	return NewHandler(dataRoot).HandleManage(ctx, args)
}

func HandlePlan(ctx context.Context, dataRoot string, args PlanArgs) (*PlanResult, error) {
	return NewHandler(dataRoot).HandlePlan(ctx, args)
}

func HandlePost(ctx context.Context, dataRoot string, args PostArgs) (*PostResult, error) {
	return NewHandler(dataRoot).HandlePost(ctx, args)
}

func HandleRead(ctx context.Context, dataRoot string, args ReadArgs) (*ReadResult, error) {
	return NewHandler(dataRoot).HandleRead(ctx, args)
}

func HandleWait(ctx context.Context, dataRoot string, args WaitArgs) (*WaitResult, error) {
	return NewHandler(dataRoot).HandleWait(ctx, args)
}
