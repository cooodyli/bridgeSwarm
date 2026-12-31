package cli

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/cooodyli/bridgeSwarm/internal/driver"
)

const defaultResumeProbeTimeout = 200 * time.Millisecond

// Config configures the standalone CLI driver (OpenSwarm-style).
type Config struct {
	WorktreeBase string
	LogDir       string
	// CommandBuilder optionally overrides how CLI invocations are built (useful for tests).
	CommandBuilder func(req driver.SpawnRequest, workdir string) (bin string, args []string, err error)
	// ResumeCommandBuilder optionally overrides how CLI session resume invocations are built (useful for tests).
	ResumeCommandBuilder func(req driver.WakeRequest, origReq driver.SpawnRequest, sessionID, workdir string) (bin string, args []string, err error)
	// ResumeProbeTimeout controls how long Wake observes a resumed process for an
	// immediate non-zero exit before falling back to a fresh spawn. Defaults to 200ms.
	ResumeProbeTimeout time.Duration
}

type workerProc struct {
	cmd          *exec.Cmd
	pid          int
	workdir      string
	worktreePath string
	repoDir      string
	branch       string
	logPath      string
	provider     string
	sessionID    string
	origReq      driver.SpawnRequest
	done         chan struct{}
	exitErr      error
	startedAt    time.Time
	finishedAt   time.Time
}

func (wp *workerProc) sessionRecord(pid int) SessionRecord {
	return SessionRecord{
		Provider:     wp.provider,
		SessionID:    wp.sessionID,
		Workdir:      wp.workdir,
		Model:        wp.origReq.Model,
		Workspace:    wp.origReq.Workspace,
		WorktreePath: wp.worktreePath,
		RepoDir:      wp.repoDir,
		Branch:       wp.branch,
		LogPath:      wp.logPath,
		PID:          pid,
		UpdatedAt:    time.Now().UTC(),
	}
}

// Driver spawns standalone CLI coding agents (codex, claude, gemini) with optional git worktree isolation.
type Driver struct {
	cfg Config

	mu    sync.Mutex
	procs map[string]*workerProc // key: swarmID + "/" + name
}

// NewDriver creates a new standalone CLI driver.
func NewDriver(cfg Config) *Driver {
	if strings.TrimSpace(cfg.LogDir) == "" {
		if home, err := os.UserHomeDir(); err == nil {
			cfg.LogDir = filepath.Join(home, ".bridgeswarm", "logs")
		} else {
			cfg.LogDir = filepath.Join(os.TempDir(), "bridgeswarm-logs")
		}
	}
	if cfg.ResumeProbeTimeout <= 0 {
		cfg.ResumeProbeTimeout = defaultResumeProbeTimeout
	}
	return &Driver{
		cfg:   cfg,
		procs: make(map[string]*workerProc),
	}
}

func (d *Driver) Name() string {
	return "cli"
}

func procKey(swarmID, name string) string {
	return swarmID + "/" + name
}

// Spawn creates a worktree (when Workspace is "share" or "branch") and starts the target CLI agent process.
func (d *Driver) Spawn(ctx context.Context, req driver.SpawnRequest) (driver.SpawnResult, error) {
	if strings.TrimSpace(req.Name) == "" {
		return driver.SpawnResult{}, fmt.Errorf("cli driver: worker name is required")
	}

	workdir := req.RepoDir
	if strings.TrimSpace(workdir) == "" {
		var err error
		workdir, err = os.Getwd()
		if err != nil {
			return driver.SpawnResult{}, fmt.Errorf("cli driver: getwd: %w", err)
		}
	}

	var wtInfo WorktreeInfo
	switch strings.ToLower(strings.TrimSpace(req.Workspace)) {
	case "share", "branch", "worktree":
		var err error
		wtInfo, err = CreateWorktree(ctx, workdir, d.cfg.WorktreeBase, req.SwarmID, req.Name, req.Branch)
		if err != nil {
			return driver.SpawnResult{}, fmt.Errorf("cli driver: %w", err)
		}
		workdir = wtInfo.Path
	}

	provider := detectProvider(req.Provider, req.Model)
	sessionID := strings.TrimSpace(req.ThreadID)
	if provider == "claude" && sessionID == "" {
		sessionID = newUUIDv4()
	}

	spawnReq := req
	if sessionID != "" && strings.TrimSpace(spawnReq.ThreadID) == "" {
		spawnReq.ThreadID = sessionID
	}

	builder := d.cfg.CommandBuilder
	if builder == nil {
		builder = DefaultCommandBuilder
	}
	bin, args, err := builder(spawnReq, workdir)
	if err != nil {
		return driver.SpawnResult{}, err
	}

	if err := os.MkdirAll(d.cfg.LogDir, 0o755); err != nil {
		return driver.SpawnResult{}, fmt.Errorf("cli driver: mkdir log dir: %w", err)
	}
	logName := fmt.Sprintf("%s-%s-%d.log", sanitizeSegment(req.SwarmID), sanitizeSegment(req.Name), time.Now().Unix())
	logPath := filepath.Join(d.cfg.LogDir, logName)
	logFile, err := os.Create(logPath)
	if err != nil {
		return driver.SpawnResult{}, fmt.Errorf("cli driver: create log: %w", err)
	}

	// Do not bind the spawned background worker to the caller's short-lived request context.
	cmd := exec.Command(bin, args...)
	cmd.Dir = workdir
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	cmd.Env = append(os.Environ(),
		"BSWARM_SWARM_ID="+req.SwarmID,
		"BSWARM_AGENT_NAME="+req.Name,
	)

	if err := cmd.Start(); err != nil {
		_ = logFile.Close()
		return driver.SpawnResult{}, fmt.Errorf("cli driver: start %s: %w", bin, err)
	}

	wp := &workerProc{
		cmd:          cmd,
		pid:          cmd.Process.Pid,
		workdir:      workdir,
		worktreePath: wtInfo.Path,
		repoDir:      wtInfo.RepoDir,
		branch:       wtInfo.Branch,
		logPath:      logPath,
		provider:     provider,
		sessionID:    sessionID,
		origReq:      spawnReq,
		done:         make(chan struct{}),
		startedAt:    time.Now(),
	}

	_ = SaveSession(d.cfg.LogDir, req.SwarmID, req.Name, wp.sessionRecord(wp.pid))

	go func() {
		err := cmd.Wait()
		_ = logFile.Close()
		extracted := ExtractSessionIDFromFile(wp.provider, wp.logPath)

		d.mu.Lock()
		wp.exitErr = err
		wp.finishedAt = time.Now()
		if extracted != "" {
			wp.sessionID = extracted
			wp.origReq.ThreadID = extracted
		}
		rec := wp.sessionRecord(0)
		d.mu.Unlock()

		_ = SaveSession(d.cfg.LogDir, req.SwarmID, req.Name, rec)
		close(wp.done)
	}()

	d.mu.Lock()
	d.procs[procKey(req.SwarmID, req.Name)] = wp
	d.mu.Unlock()

	res := driver.SpawnResult{
		WorkerID:     req.Name,
		ThreadID:     sessionID,
		SessionID:    sessionID,
		PID:          wp.pid,
		WorktreePath: wtInfo.Path,
		Branch:       wtInfo.Branch,
		LogPath:      logPath,
	}
	if sessionID != "" {
		res.Metadata = map[string]any{
			"session_id": sessionID,
		}
	}
	return res, nil
}

// Wake delivers a follow-up prompt to a CLI worker.
// If the worker process is currently running, it returns Delivered=true.
// If the worker process has exited (or was spawned by an earlier bswarm CLI process
// and recorded in the session sidecar file), Wake attempts to resume the existing
// session in its workdir/worktree and falls back cleanly to a fresh follow-up turn
// if resuming fails.
func (d *Driver) Wake(_ context.Context, req driver.WakeRequest) (driver.WakeResult, error) {
	key := procKey(req.SwarmID, req.Name)

	var (
		workdir      string
		worktreePath string
		repoDir      string
		branch       string
		provider     string
		sessionID    string
		prevLogPath  string
		origReq      driver.SpawnRequest
	)

	d.mu.Lock()
	wp, ok := d.procs[key]
	d.mu.Unlock()

	if ok {
		select {
		case <-wp.done:
			// Worker exited: proceed to resume or respawn in existing workdir/worktree.
		default:
			// Worker process is actively running and will observe board updates via bswarm_read / bswarm_wait.
			d.mu.Lock()
			runningSID := wp.sessionID
			d.mu.Unlock()
			if runningSID == "" {
				runningSID = strings.TrimSpace(req.SessionID)
			}
			return driver.WakeResult{Delivered: true, SessionID: runningSID}, nil
		}

		d.mu.Lock()
		workdir = wp.workdir
		worktreePath = wp.worktreePath
		repoDir = wp.repoDir
		branch = wp.branch
		provider = wp.provider
		sessionID = wp.sessionID
		prevLogPath = wp.logPath
		origReq = wp.origReq
		d.mu.Unlock()

		if sessionID == "" {
			if rec, found, err := LoadSession(d.cfg.LogDir, req.SwarmID, req.Name); err == nil && found && rec.SessionID != "" {
				sessionID = rec.SessionID
			}
		}
	} else {
		rec, found, err := LoadSession(d.cfg.LogDir, req.SwarmID, req.Name)
		if err != nil || !found {
			return driver.WakeResult{Delivered: false}, nil
		}
		if processAlive(rec.PID) {
			aliveSID := strings.TrimSpace(rec.SessionID)
			if aliveSID == "" {
				aliveSID = strings.TrimSpace(req.SessionID)
			}
			return driver.WakeResult{Delivered: true, SessionID: aliveSID}, nil
		}

		workdir = rec.Workdir
		worktreePath = rec.WorktreePath
		repoDir = rec.RepoDir
		branch = rec.Branch
		provider = detectProvider(rec.Provider, rec.Model)
		sessionID = strings.TrimSpace(rec.SessionID)
		prevLogPath = rec.LogPath
		origReq = driver.SpawnRequest{
			SwarmID:   req.SwarmID,
			Name:      req.Name,
			Provider:  provider,
			Model:     rec.Model,
			Workspace: rec.Workspace,
			RepoDir:   rec.RepoDir,
			Branch:    rec.Branch,
			ThreadID:  sessionID,
		}
	}

	if sessionID == "" && prevLogPath != "" {
		sessionID = ExtractSessionIDFromFile(provider, prevLogPath)
	}
	if sessionID == "" && strings.TrimSpace(req.SessionID) != "" {
		sessionID = strings.TrimSpace(req.SessionID)
	}
	if sessionID == "" && strings.TrimSpace(req.ThreadID) != "" {
		sessionID = strings.TrimSpace(req.ThreadID)
	}
	if sessionID != "" && strings.TrimSpace(origReq.ThreadID) == "" {
		origReq.ThreadID = sessionID
	}
	if strings.TrimSpace(workdir) == "" {
		var err error
		workdir, err = os.Getwd()
		if err != nil {
			return driver.WakeResult{}, fmt.Errorf("cli driver wake: getwd: %w", err)
		}
	}

	// Attempt session resume when ResumeCommandBuilder is configured or when using
	// the default production builders (CommandBuilder == nil).
	if d.cfg.ResumeCommandBuilder != nil || d.cfg.CommandBuilder == nil {
		resumeBuilder := d.cfg.ResumeCommandBuilder
		if resumeBuilder == nil {
			resumeBuilder = DefaultResumeCommandBuilder
		}
		if bin, args, err := resumeBuilder(req, origReq, sessionID, workdir); err == nil {
			nextWP, startErr := d.startWakeProcess(req, origReq, provider, sessionID, workdir, worktreePath, repoDir, branch, bin, args, "resume")
			if startErr == nil {
				// Briefly observe the resumed process: if it fails immediately with a
				// non-zero exit (e.g. invalid/expired session ID or unsupported flag),
				// fall back cleanly to a fresh follow-up spawn.
				select {
				case <-nextWP.done:
					d.mu.Lock()
					exitErr := nextWP.exitErr
					finalSID := nextWP.sessionID
					d.mu.Unlock()
					if exitErr == nil {
						return driver.WakeResult{Delivered: true, SessionID: finalSID}, nil
					}
					// Clear broken session ID before falling back to fresh spawn.
					sessionID = ""
					origReq.ThreadID = ""
				case <-time.After(d.cfg.ResumeProbeTimeout):
					return driver.WakeResult{Delivered: true, SessionID: sessionID}, nil
				}
			}
		}
	}

	// Graceful fallback: spawn a fresh follow-up turn in the worker's workdir.
	followUpReq := origReq
	followUpReq.SwarmID = req.SwarmID
	followUpReq.Name = req.Name
	followUpReq.Brief = buildWakePrompt(req)
	if provider == "claude" && strings.TrimSpace(followUpReq.ThreadID) == "" {
		sessionID = newUUIDv4()
		followUpReq.ThreadID = sessionID
	}

	builder := d.cfg.CommandBuilder
	if builder == nil {
		builder = DefaultCommandBuilder
	}
	bin, args, err := builder(followUpReq, workdir)
	if err != nil {
		return driver.WakeResult{}, fmt.Errorf("cli driver wake: %w", err)
	}

	if _, err := d.startWakeProcess(req, followUpReq, provider, sessionID, workdir, worktreePath, repoDir, branch, bin, args, "wake"); err != nil {
		return driver.WakeResult{}, err
	}
	return driver.WakeResult{Delivered: true, SessionID: sessionID}, nil
}

func (d *Driver) startWakeProcess(
	req driver.WakeRequest,
	origReq driver.SpawnRequest,
	provider, sessionID, workdir, worktreePath, repoDir, branch string,
	bin string,
	args []string,
	kind string,
) (*workerProc, error) {
	if err := os.MkdirAll(d.cfg.LogDir, 0o755); err != nil {
		return nil, fmt.Errorf("cli driver wake: mkdir log dir: %w", err)
	}
	logName := fmt.Sprintf("%s-%s-%s-%d-%d.log", sanitizeSegment(req.SwarmID), sanitizeSegment(req.Name), kind, req.Seq, time.Now().UnixNano())
	logPath := filepath.Join(d.cfg.LogDir, logName)
	logFile, err := os.Create(logPath)
	if err != nil {
		return nil, fmt.Errorf("cli driver wake: create log: %w", err)
	}

	cmd := exec.Command(bin, args...)
	cmd.Dir = workdir
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	cmd.Env = append(os.Environ(),
		"BSWARM_SWARM_ID="+req.SwarmID,
		"BSWARM_AGENT_NAME="+req.Name,
		fmt.Sprintf("BSWARM_WAKE_SEQ=%d", req.Seq),
		"BSWARM_WAKE_SENDER="+req.Sender,
	)

	if err := cmd.Start(); err != nil {
		_ = logFile.Close()
		return nil, fmt.Errorf("cli driver wake: start %s: %w", bin, err)
	}

	nextWP := &workerProc{
		cmd:          cmd,
		pid:          cmd.Process.Pid,
		workdir:      workdir,
		worktreePath: worktreePath,
		repoDir:      repoDir,
		branch:       branch,
		logPath:      logPath,
		provider:     provider,
		sessionID:    sessionID,
		origReq:      origReq,
		done:         make(chan struct{}),
		startedAt:    time.Now(),
	}

	_ = SaveSession(d.cfg.LogDir, req.SwarmID, req.Name, nextWP.sessionRecord(nextWP.pid))

	go func() {
		err := cmd.Wait()
		_ = logFile.Close()
		extracted := ExtractSessionIDFromFile(nextWP.provider, nextWP.logPath)

		d.mu.Lock()
		nextWP.exitErr = err
		nextWP.finishedAt = time.Now()
		if extracted != "" {
			nextWP.sessionID = extracted
			nextWP.origReq.ThreadID = extracted
		}
		rec := nextWP.sessionRecord(0)
		d.mu.Unlock()

		_ = SaveSession(d.cfg.LogDir, req.SwarmID, req.Name, rec)
		close(nextWP.done)
	}()

	d.mu.Lock()
	d.procs[procKey(req.SwarmID, req.Name)] = nextWP
	d.mu.Unlock()

	return nextWP, nil
}

func buildWakePrompt(req driver.WakeRequest) string {
	var b strings.Builder
	fmt.Fprintf(&b, "You were woken on swarm %q by @%s (message #%d).\n", req.SwarmID, req.Sender, req.Seq)
	if strings.TrimSpace(req.Message) != "" {
		b.WriteString("Message:\n")
		b.WriteString(strings.TrimSpace(req.Message))
		b.WriteString("\n\n")
	}
	fmt.Fprintf(&b, "Run `bswarm read --swarm %s --agent %s` to inspect new messages, complete your step, and post back via `bswarm post`.\n", req.SwarmID, req.Name)
	return b.String()
}

// Status reports whether the spawned CLI process is running ("working") or exited ("waiting"/"stopped").
func (d *Driver) Status(_ context.Context, req driver.StatusRequest) (driver.StatusResult, error) {
	d.mu.Lock()
	wp, ok := d.procs[procKey(req.SwarmID, req.Name)]
	d.mu.Unlock()
	if !ok {
		if rec, found, err := LoadSession(d.cfg.LogDir, req.SwarmID, req.Name); err == nil && found {
			if processAlive(rec.PID) {
				return driver.StatusResult{
					State:        "working",
					Activity:     fmt.Sprintf("Running %s (pid %d)", rec.Provider, rec.PID),
					ActivityKind: "process",
					Provider:     rec.Provider,
					UpdatedAt:    rec.UpdatedAt,
				}, nil
			}
			return driver.StatusResult{
				State:        "stopped",
				Activity:     "Exited cleanly",
				ActivityKind: "process",
				Provider:     rec.Provider,
				UpdatedAt:    rec.UpdatedAt,
			}, nil
		}
		return driver.StatusResult{State: "unknown"}, nil
	}

	select {
	case <-wp.done:
		state := "stopped"
		activity := "Exited cleanly"
		if wp.exitErr != nil {
			activity = "Exited: " + wp.exitErr.Error()
		}
		return driver.StatusResult{
			State:        state,
			Activity:     activity,
			ActivityKind: "process",
			Provider:     wp.provider,
			UpdatedAt:    wp.finishedAt,
		}, nil
	default:
		return driver.StatusResult{
			State:        "working",
			Activity:     fmt.Sprintf("Running %s (pid %d)", wp.provider, wp.pid),
			ActivityKind: "process",
			Provider:     wp.provider,
			UpdatedAt:    wp.startedAt,
		}, nil
	}
}

// Kill terminates the worker process (if still running) and cleans up its git worktree and session sidecar.
func (d *Driver) Kill(ctx context.Context, req driver.KillRequest) error {
	key := procKey(req.SwarmID, req.Name)

	d.mu.Lock()
	wp, ok := d.procs[key]
	if ok {
		delete(d.procs, key)
	}
	d.mu.Unlock()

	var sidecar SessionRecord
	var hasSidecar bool
	if !ok {
		if rec, found, err := LoadSession(d.cfg.LogDir, req.SwarmID, req.Name); err == nil && found {
			sidecar = rec
			hasSidecar = true
		}
	}

	var errs []string

	if ok && wp.cmd != nil && wp.cmd.Process != nil {
		select {
		case <-wp.done:
		default:
			if err := wp.cmd.Process.Kill(); err != nil && !strings.Contains(err.Error(), "process already finished") {
				errs = append(errs, fmt.Sprintf("kill pid %d: %v", wp.pid, err))
			}
			select {
			case <-wp.done:
			case <-time.After(2 * time.Second):
			}
		}
	} else {
		pid := req.PID
		if pid <= 0 && hasSidecar {
			pid = sidecar.PID
		}
		if pid > 0 {
			if proc, err := os.FindProcess(pid); err == nil {
				_ = proc.Kill()
			}
		}
	}

	wtPath := req.WorktreePath
	repoDir := req.RepoDir
	branch := req.Branch
	if ok {
		if wtPath == "" {
			wtPath = wp.worktreePath
		}
		if repoDir == "" {
			repoDir = wp.repoDir
		}
		if branch == "" {
			branch = wp.branch
		}
	} else if hasSidecar {
		if wtPath == "" {
			wtPath = sidecar.WorktreePath
		}
		if repoDir == "" {
			repoDir = sidecar.RepoDir
		}
		if branch == "" {
			branch = sidecar.Branch
		}
	}
	if wtPath != "" {
		if err := RemoveWorktree(ctx, repoDir, wtPath, branch, req.DeleteBranch); err != nil {
			errs = append(errs, err.Error())
		}
	}

	_ = DeleteSession(d.cfg.LogDir, req.SwarmID, req.Name)

	if len(errs) > 0 {
		return fmt.Errorf("cli driver kill: %s", strings.Join(errs, "; "))
	}
	return nil
}

// DefaultCommandBuilder builds the CLI invocation for codex, claude, or gemini.
func DefaultCommandBuilder(req driver.SpawnRequest, workdir string) (string, []string, error) {
	provider := detectProvider(req.Provider, req.Model)
	prompt := buildCLIPrompt(req)

	switch provider {
	case "codex":
		args := []string{"exec", "--cd", workdir}
		if req.Model != "" {
			args = append(args, "--model", req.Model)
		}
		args = append(args, prompt)
		return "codex", args, nil
	case "claude":
		args := []string{"-p", prompt}
		if sid := strings.TrimSpace(req.ThreadID); sid != "" {
			args = append(args, "--session-id", sid)
		}
		if req.Model != "" {
			args = append(args, "--model", req.Model)
		}
		return "claude", args, nil
	case "gemini":
		args := []string{"-p", prompt}
		if req.Model != "" {
			args = append(args, "-m", req.Model)
		}
		return "gemini", args, nil
	default:
		return "", nil, fmt.Errorf("cli driver: unsupported provider %q (expected codex, claude, or gemini)", provider)
	}
}

func detectProvider(provider, model string) string {
	p := strings.ToLower(strings.TrimSpace(provider))
	if p != "" {
		return p
	}
	m := strings.ToLower(strings.TrimSpace(model))
	switch {
	case strings.Contains(m, "claude"):
		return "claude"
	case strings.Contains(m, "gemini"):
		return "gemini"
	case strings.Contains(m, "gpt"), strings.Contains(m, "o3"), strings.Contains(m, "o4"), strings.Contains(m, "codex"):
		return "codex"
	default:
		return "codex"
	}
}

func buildCLIPrompt(req driver.SpawnRequest) string {
	var b strings.Builder
	fmt.Fprintf(&b, "You are worker @%s in bridgeSwarm (swarm_id=%q).\n", req.Name, req.SwarmID)
	b.WriteString("Coordinate via `bswarm read`, `bswarm post`, `bswarm plan`, and `bswarm wait` (or the bridgeSwarm MCP tools).\n")
	b.WriteString("When done, post your final result starting with `[done]` after the @mention.\n\n")
	if strings.TrimSpace(req.Brief) != "" {
		b.WriteString("Assignment:\n")
		b.WriteString(req.Brief)
	}
	return b.String()
}
