package swarm

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
)

const (
	fileSwarm   = "swarm.json"
	fileMembers = "members.json"
	filePlan    = "plan.json"
	fileBoard   = "board.jsonl"
	fileLock    = ".lock"
)

var (
	memberNameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,23}$`)

	// per-directory in-process mutex registry so multiple Store instances pointing at the same
	// directory serialize cleanly alongside cross-process flock.
	dirMuRegistry sync.Map // map[string]*sync.Mutex
)

func mutexForDir(dir string) *sync.Mutex {
	clean := filepath.Clean(dir)
	if v, ok := dirMuRegistry.Load(clean); ok {
		return v.(*sync.Mutex)
	}
	mu := &sync.Mutex{}
	actual, _ := dirMuRegistry.LoadOrStore(clean, mu)
	return actual.(*sync.Mutex)
}

// ValidateMemberName validates a swarm member roster name.
func ValidateMemberName(name string) error {
	if !memberNameRe.MatchString(name) {
		return fmt.Errorf("invalid member name %q: must be lowercase [a-z0-9][a-z0-9_-]{0,23}", name)
	}
	if name == "all" {
		return fmt.Errorf("invalid member name %q: reserved", name)
	}
	return nil
}

// Store manages the 4-file AGY-compatible protocol for a single swarm directory.
type Store struct {
	dir     string
	swarmID string
	mu      *sync.Mutex
}

// NewStore creates a Store for <dataRoot>/swarms/<swarmID>/.system_generated/swarm.
func NewStore(dataRoot, swarmID string) *Store {
	dir := SwarmDir(dataRoot, swarmID)
	return &Store{
		dir:     dir,
		swarmID: swarmID,
		mu:      mutexForDir(dir),
	}
}

// NewStoreFromDir creates a Store directly from an existing .system_generated/swarm directory
// (works for both bridgeSwarm and AGY native swarm directories).
func NewStoreFromDir(dir string) *Store {
	clean := filepath.Clean(dir)
	// Derive swarmID from parent of .system_generated/swarm if possible.
	swarmID := filepath.Base(filepath.Dir(filepath.Dir(clean)))
	return &Store{
		dir:     clean,
		swarmID: swarmID,
		mu:      mutexForDir(clean),
	}
}

// Dir returns the absolute/clean path to the 4-file swarm directory.
func (s *Store) Dir() string { return s.dir }

// SwarmID returns the swarm identifier.
func (s *Store) SwarmID() string { return s.swarmID }

// Exists reports whether swarm.json or members.json exists in the swarm directory.
func (s *Store) Exists() bool {
	if _, err := os.Stat(filepath.Join(s.dir, fileSwarm)); err == nil {
		return true
	}
	if _, err := os.Stat(filepath.Join(s.dir, fileMembers)); err == nil {
		return true
	}
	return false
}

func (s *Store) withLock(fn func() error) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if err := os.MkdirAll(s.dir, 0o755); err != nil {
		return err
	}
	lf, err := os.OpenFile(filepath.Join(s.dir, fileLock), os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return err
	}
	defer lf.Close()

	if err := lockFile(lf); err != nil {
		return err
	}
	defer func() { _ = unlockFile(lf) }()

	return fn()
}

// writeFileAtomic writes data via temp file + fsync + atomic rename in the same directory.
func writeFileAtomic(dst string, data []byte) error {
	dir := filepath.Dir(dst)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()

	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmpName, 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmpName, dst); err != nil {
		return err
	}
	cleanup = false
	return nil
}

// Init initializes swarm.json, members.json, and an empty board.jsonl if not already present.
// Calling Init on an existing swarm updates title/coordinator metadata without wiping board.jsonl.
func (s *Store) Init(meta SwarmMeta, title string, coordinator *MemberRecord) error {
	return s.withLock(func() error {
		if meta.Version == 0 {
			meta.Version = 1
		}
		if meta.Backend == "" {
			meta.Backend = "local"
		}
		if meta.SwarmID == "" {
			meta.SwarmID = s.swarmID
		}
		if meta.CreatedAt == "" {
			meta.CreatedAt = time.Now().UTC().Format(time.RFC3339)
		}
		if meta.Source == "" {
			meta.Source = SourceBridgeSwarm
		}
		if err := s.writeMetaLocked(meta); err != nil {
			return err
		}

		mf, err := s.readMembersLocked()
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if mf.Members == nil {
			mf.Members = make(map[string]*MemberRecord)
		}
		if title != "" {
			mf.Title = title
		}
		if coordinator != nil {
			cp := *coordinator
			if cp.Role == "" {
				cp.Role = RoleCoordinator
			}
			if cp.DesiredState == "" {
				cp.DesiredState = "RUNNING"
			}
			if cp.Phase == "" {
				cp.Phase = "RUNNING"
			}
			if cp.WakeMode == "" {
				cp.WakeMode = WakeWorking
			}
			if cp.WorkspaceMode == "" {
				cp.WorkspaceMode = "inherit"
			}
			cp.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
			mf.Members[RoleCoordinator] = &cp
		} else if _, ok := mf.Members[RoleCoordinator]; !ok {
			mf.Members[RoleCoordinator] = &MemberRecord{
				ConversationID: meta.SwarmID,
				Role:           RoleCoordinator,
				DesiredState:   "RUNNING",
				Phase:          "RUNNING",
				WakeMode:       WakeWorking,
				WorkspaceMode:  "inherit",
				UpdatedAt:      time.Now().UTC().Format(time.RFC3339),
			}
		}
		if err := s.writeMembersLocked(mf); err != nil {
			return err
		}

		boardPath := filepath.Join(s.dir, fileBoard)
		if _, err := os.Stat(boardPath); errors.Is(err, os.ErrNotExist) {
			f, err := os.OpenFile(boardPath, os.O_CREATE|os.O_WRONLY, 0o644)
			if err != nil {
				return err
			}
			_ = f.Close()
		}
		return nil
	})
}

func (s *Store) readMetaLocked() (SwarmMeta, error) {
	var meta SwarmMeta
	data, err := os.ReadFile(filepath.Join(s.dir, fileSwarm))
	if err != nil {
		return meta, err
	}
	if err := json.Unmarshal(data, &meta); err != nil {
		return meta, err
	}
	return meta, nil
}

func (s *Store) writeMetaLocked(meta SwarmMeta) error {
	data, err := json.Marshal(meta)
	if err != nil {
		return err
	}
	return writeFileAtomic(filepath.Join(s.dir, fileSwarm), data)
}

// ReadMeta reads swarm.json.
func (s *Store) ReadMeta() (SwarmMeta, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.readMetaLocked()
}

// WriteMeta atomically writes swarm.json.
func (s *Store) WriteMeta(meta SwarmMeta) error {
	return s.withLock(func() error {
		return s.writeMetaLocked(meta)
	})
}

func (s *Store) readMembersLocked() (MembersFile, error) {
	var mf MembersFile
	data, err := os.ReadFile(filepath.Join(s.dir, fileMembers))
	if err != nil {
		return mf, err
	}
	if err := json.Unmarshal(data, &mf); err != nil {
		return mf, err
	}
	if mf.Members == nil {
		mf.Members = make(map[string]*MemberRecord)
	}
	return mf, nil
}

func (s *Store) writeMembersLocked(mf MembersFile) error {
	if mf.Members == nil {
		mf.Members = make(map[string]*MemberRecord)
	}
	data, err := json.MarshalIndent(mf, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(filepath.Join(s.dir, fileMembers), data)
}

// ReadMembers reads members.json.
func (s *Store) ReadMembers() (MembersFile, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.readMembersLocked()
}

// WriteMembers atomically writes members.json.
func (s *Store) WriteMembers(mf MembersFile) error {
	return s.withLock(func() error {
		return s.writeMembersLocked(mf)
	})
}

// SetTitle updates the swarm title in members.json.
func (s *Store) SetTitle(title string) error {
	return s.withLock(func() error {
		mf, err := s.readMembersLocked()
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				mf = MembersFile{Members: make(map[string]*MemberRecord)}
			} else {
				return err
			}
		}
		mf.Title = title
		return s.writeMembersLocked(mf)
	})
}

// UpsertMember inserts or replaces a member entry in members.json.
func (s *Store) UpsertMember(name string, rec *MemberRecord) error {
	if err := ValidateMemberName(name); err != nil {
		return err
	}
	return s.withLock(func() error {
		mf, err := s.readMembersLocked()
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				mf = MembersFile{Members: make(map[string]*MemberRecord)}
			} else {
				return err
			}
		}
		cp := *rec
		if cp.Role == "" {
			if name == RoleCoordinator {
				cp.Role = RoleCoordinator
			} else {
				cp.Role = RoleWorker
			}
		}
		if cp.DesiredState == "" {
			cp.DesiredState = "RUNNING"
		}
		if cp.Phase == "" {
			cp.Phase = "RUNNING"
		}
		if cp.WakeMode == "" && cp.Phase != "QUEUED" {
			cp.WakeMode = WakeWorking
		}
		if cp.WorkspaceMode == "" {
			cp.WorkspaceMode = "inherit"
		}
		if cp.Model != "" && cp.DesiredModel == "" {
			cp.DesiredModel = cp.Model
		}
		if cp.Model != "" && cp.AppliedModel == "" {
			cp.AppliedModel = cp.Model
		}
		cp.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
		mf.Members[name] = &cp
		return s.writeMembersLocked(mf)
	})
}

// UpdateMember mutates an existing member entry under lock.
func (s *Store) UpdateMember(name string, fn func(*MemberRecord) error) error {
	return s.withLock(func() error {
		mf, err := s.readMembersLocked()
		if err != nil {
			return err
		}
		rec, ok := mf.Members[name]
		if !ok || rec == nil {
			return fmt.Errorf("member %q not found", name)
		}
		if err := fn(rec); err != nil {
			return err
		}
		rec.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
		return s.writeMembersLocked(mf)
	})
}

// KillMember marks a member as permanently killed in members.json.
func (s *Store) KillMember(name string) error {
	return s.UpdateMember(name, func(rec *MemberRecord) error {
		rec.Killed = true
		rec.DesiredState = "STOPPED"
		rec.Phase = "STOPPED"
		rec.WakeMode = WakeStopped
		return nil
	})
}

// MarkRead advances a member's last_read_seq cursor monotonically.
func (s *Store) MarkRead(agent string, seq int) error {
	if agent == "" || seq <= 0 {
		return nil
	}
	return s.withLock(func() error {
		mf, err := s.readMembersLocked()
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return nil
			}
			return err
		}
		rec, ok := mf.Members[agent]
		if !ok || rec == nil {
			return nil
		}
		if seq > rec.LastReadSeq {
			rec.LastReadSeq = seq
			rec.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
			return s.writeMembersLocked(mf)
		}
		return nil
	})
}

// SetWakeMode updates a member's wake_mode and wait_since cursor.
func (s *Store) SetWakeMode(agent, wakeMode string, waitSince int) error {
	return s.UpdateMember(agent, func(rec *MemberRecord) error {
		rec.WakeMode = wakeMode
		if waitSince >= 0 {
			rec.WaitSince = waitSince
		}
		return nil
	})
}

// ReadPlan reads plan.json. Returns (nil, nil) if plan.json does not exist yet.
func (s *Store) ReadPlan() (*PlanFile, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.readPlanLocked()
}

func (s *Store) readPlanLocked() (*PlanFile, error) {
	data, err := os.ReadFile(filepath.Join(s.dir, filePlan))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	var plan PlanFile
	if err := json.Unmarshal(data, &plan); err != nil {
		return nil, err
	}
	return &plan, nil
}

// WritePlan atomically writes plan.json.
func (s *Store) WritePlan(plan *PlanFile) error {
	if plan == nil {
		return errors.New("plan cannot be nil")
	}
	return s.withLock(func() error {
		data, err := json.MarshalIndent(plan, "", "  ")
		if err != nil {
			return err
		}
		return writeFileAtomic(filepath.Join(s.dir, filePlan), data)
	})
}

func (s *Store) readAllMessagesLocked() ([]BoardMessage, int, error) {
	f, err := os.Open(filepath.Join(s.dir, fileBoard))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, 0, nil
		}
		return nil, 0, err
	}
	defer f.Close()

	var msgs []BoardMessage
	head := 0
	scanner := bufio.NewScanner(f)
	// Allow up to 4 MiB per JSONL line.
	scanner.Buffer(make([]byte, 64*1024), 4*1024*1024)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var m BoardMessage
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			// Mirror AGY board_cache: skip torn or unparseable lines.
			continue
		}
		if m.Seq > head {
			head = m.Seq
		}
		msgs = append(msgs, m)
	}
	if err := scanner.Err(); err != nil {
		return nil, 0, err
	}
	return msgs, head, nil
}

// AppendMessage appends a message to board.jsonl with a monotonically increasing seq.
// It also populates Mentions/All from current members and advances the author's last_read_seq.
func (s *Store) AppendMessage(msg BoardMessage) (BoardMessage, error) {
	var written BoardMessage
	err := s.withLock(func() error {
		_, head, err := s.readAllMessagesLocked()
		if err != nil {
			return err
		}
		msg.Seq = head + 1
		if msg.Time == "" {
			msg.Time = time.Now().Format(AGYTimeFormat)
		}

		mf, mfErr := s.readMembersLocked()
		if mfErr == nil && len(mf.Members) > 0 {
			names := make([]string, 0, len(mf.Members))
			for name := range mf.Members {
				names = append(names, name)
			}
			if len(msg.Mentions) == 0 && !msg.All {
				msg.Mentions, msg.All = ParseMentions(msg.Text, names)
			}
			if rec, ok := mf.Members[msg.Agent]; ok && rec != nil {
				if msg.AuthorConversationID == "" {
					msg.AuthorConversationID = rec.EffectiveThreadID()
				}
				park := rec.Role != RoleCoordinator && !strings.EqualFold(msg.Agent, RoleCoordinator) &&
					!rec.Killed && rec.WakeMode != "queued" && rec.Phase != "QUEUED" && IsDoneMessage(msg.Text)
				if park {
					rec.WakeMode = WakeWaiting
					rec.WaitSince = msg.Seq
				}
				if park || msg.Seq > rec.LastReadSeq {
					rec.LastReadSeq = max(rec.LastReadSeq, msg.Seq)
					rec.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
					if err := s.writeMembersLocked(mf); err != nil {
						return err
					}
				}
			}
		}
		// Callers may supply a shared mentions slice.
		msg.Mentions = slices.DeleteFunc(slices.Clone(msg.Mentions), func(name string) bool {
			return strings.EqualFold(name, msg.Agent)
		})

		line, err := json.Marshal(msg)
		if err != nil {
			return err
		}
		line = append(line, '\n')

		f, err := os.OpenFile(filepath.Join(s.dir, fileBoard), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
		if err != nil {
			return err
		}
		if _, err := f.Write(line); err != nil {
			_ = f.Close()
			return err
		}
		if err := f.Sync(); err != nil {
			_ = f.Close()
			return err
		}
		if err := f.Close(); err != nil {
			return err
		}
		written = msg
		return nil
	})
	return written, err
}

// ReadFilter specifies optional scope filters for reading board messages.
type ReadFilter struct {
	Agent        string
	MentionsOnly bool
	Channel      string
	BriefOnly    bool
}

func (f ReadFilter) active() bool {
	return (f.MentionsOnly && strings.TrimSpace(f.Agent) != "") ||
		strings.TrimSpace(f.Channel) != "" ||
		f.BriefOnly
}

func (f ReadFilter) matches(m BoardMessage) bool {
	if f.BriefOnly && m.Kind != "brief" {
		return false
	}
	if ch := strings.TrimSpace(f.Channel); ch != "" {
		msgCh := strings.TrimSpace(m.Channel)
		if msgCh == "" {
			msgCh = "main"
		}
		if !strings.EqualFold(msgCh, ch) {
			return false
		}
	}
	if f.MentionsOnly && strings.TrimSpace(f.Agent) != "" {
		if m.Control != nil {
			return false
		}
		agent := strings.TrimSpace(f.Agent)
		if !strings.EqualFold(m.Agent, agent) && !m.All && !MentionsMember(m.Text, agent) {
			found := false
			for _, mention := range m.Mentions {
				if strings.EqualFold(mention, agent) {
					found = true
					break
				}
			}
			if !found {
				return false
			}
		}
	}
	return true
}

// ReadMessages reads messages from board.jsonl.
// - If seqs is non-empty, returns only messages matching those seq numbers (ignoring since/limit).
// - If since > 0, returns the oldest messages with seq > since (up to limit if limit > 0).
// - If since == 0, returns the most recent limit messages (or all if limit <= 0).
func (s *Store) ReadMessages(since int, limit int, seqs []int) ([]BoardMessage, int, error) {
	return s.ReadMessagesFiltered(since, limit, seqs, ReadFilter{})
}

// ReadMessagesFiltered reads messages from board.jsonl with optional context scope filtering.
// The returned head is always the true board head seq across all messages.
func (s *Store) ReadMessagesFiltered(since int, limit int, seqs []int, filter ReadFilter) ([]BoardMessage, int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	all, head, err := s.readAllMessagesLocked()
	if err != nil {
		return nil, 0, err
	}

	applyFilter := filter.active()

	if len(seqs) > 0 {
		want := make(map[int]struct{}, len(seqs))
		for _, q := range seqs {
			want[q] = struct{}{}
		}
		var out []BoardMessage
		for _, m := range all {
			if _, ok := want[m.Seq]; !ok {
				continue
			}
			if applyFilter && !filter.matches(m) {
				continue
			}
			out = append(out, m)
		}
		return out, head, nil
	}

	if since > 0 {
		var out []BoardMessage
		for _, m := range all {
			if m.Seq <= since {
				continue
			}
			if applyFilter && !filter.matches(m) {
				continue
			}
			out = append(out, m)
			if limit > 0 && len(out) >= limit {
				break
			}
		}
		return out, head, nil
	}

	var filtered []BoardMessage
	if applyFilter {
		for _, m := range all {
			if filter.matches(m) {
				filtered = append(filtered, m)
			}
		}
	} else {
		filtered = all
	}

	if limit > 0 && len(filtered) > limit {
		return filtered[len(filtered)-limit:], head, nil
	}
	return filtered, head, nil
}

// HeadSeq returns the highest seq currently in board.jsonl (0 if empty).
func (s *Store) HeadSeq() (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, head, err := s.readAllMessagesLocked()
	return head, err
}

// Snapshot reads all 4 protocol files and computes mention edges and progress summary.
func (s *Store) Snapshot() (*SwarmSnapshot, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	meta, err := s.readMetaLocked()
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	if meta.SwarmID == "" {
		meta.SwarmID = s.swarmID
	}

	mf, err := s.readMembersLocked()
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	if mf.Members == nil {
		mf.Members = make(map[string]*MemberRecord)
	}

	plan, err := s.readPlanLocked()
	if err != nil {
		return nil, err
	}

	msgs, head, err := s.readAllMessagesLocked()
	if err != nil {
		return nil, err
	}

	names := make([]string, 0, len(mf.Members))
	for name := range mf.Members {
		names = append(names, name)
	}
	edges := ComputeMentionEdges(msgs, names)
	progress := ComputeProgress(mf, plan, msgs)

	return &SwarmSnapshot{
		Meta:     meta,
		Members:  mf,
		Plan:     plan,
		Messages: msgs,
		Head:     head,
		Edges:    edges,
		Progress: progress,
		Dir:      s.dir,
	}, nil
}
