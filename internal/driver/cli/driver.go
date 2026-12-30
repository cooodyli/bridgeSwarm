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

	"bridgeswarm/internal/driver"
)

// Config configures the standalone CLI driver (OpenSwarm-style).
type Config struct {
	WorktreeBase string
	LogDir       string
	// CommandBuilder optionally overrides how CLI invocations are built (useful for tests).
	CommandBuilder func(req driver.SpawnRequest, workdir string) (bin string, args []string, err error)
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
	origReq      driver.SpawnRequest
	done         chan struct{}
	exitErr      error
	startedAt    time.Time
	finishedAt   time.Time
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

	builder := d.cfg.CommandBuilder
	if builder == nil {
		builder = DefaultCommandBuilder
	}
	bin, args, err := builder(req, workdir)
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
		provider:     detectProvider(req.Provider, req.Model),
		origReq:      req,
		done:         make(chan struct{}),
		startedAt:    time.Now(),
	}

	go func() {
		defer logFile.Close()
		err := cmd.Wait()
		d.mu.Lock()
		wp.exitErr = err
		wp.finishedAt = time.Now()
		close(wp.done)
		d.mu.Unlock()
	}()

	d.mu.Lock()
	d.procs[procKey(req.SwarmID, req.Name)] = wp
	d.mu.Unlock()

	return driver.SpawnResult{
		WorkerID:     req.Name,
		PID:          wp.pid,
		WorktreePath: wtInfo.Path,
		Branch:       wtInfo.Branch,
		LogPath:      logPath,
	}, nil
}

// Wake delivers a follow-up prompt to a CLI worker.
// If the worker process is currently running, it returns Delivered=true.
// If the worker process has exited, Wake respawns a follow-up turn in the worker's
// existing workdir/worktree with a prompt pointing to the new board message (#seq),
// enabling multi-turn @mention handoffs in standalone CLI mode.
func (d *Driver) Wake(_ context.Context, req driver.WakeRequest) (driver.WakeResult, error) {
	key := procKey(req.SwarmID, req.Name)

	d.mu.Lock()
	wp, ok := d.procs[key]
	d.mu.Unlock()
	if !ok {
		return driver.WakeResult{Delivered: false}, nil
	}

	select {
	case <-wp.done:
		// Worker exited: respawn a follow-up turn in the existing workdir/worktree.
	default:
		// Worker process is actively running and will observe board updates via bswarm_read / bswarm_wait.
		return driver.WakeResult{Delivered: true}, nil
	}

	followUpBrief := buildWakePrompt(req)
	followUpReq := wp.origReq
	followUpReq.SwarmID = req.SwarmID
	followUpReq.Name = req.Name
	followUpReq.Brief = followUpBrief

	builder := d.cfg.CommandBuilder
	if builder == nil {
		builder = DefaultCommandBuilder
	}
	bin, args, err := builder(followUpReq, wp.workdir)
	if err != nil {
		return driver.WakeResult{}, fmt.Errorf("cli driver wake: %w", err)
	}

	if err := os.MkdirAll(d.cfg.LogDir, 0o755); err != nil {
		return driver.WakeResult{}, fmt.Errorf("cli driver wake: mkdir log dir: %w", err)
	}
	logName := fmt.Sprintf("%s-%s-wake-%d-%d.log", sanitizeSegment(req.SwarmID), sanitizeSegment(req.Name), req.Seq, time.Now().UnixNano())
	logPath := filepath.Join(d.cfg.LogDir, logName)
	logFile, err := os.Create(logPath)
	if err != nil {
		return driver.WakeResult{}, fmt.Errorf("cli driver wake: create log: %w", err)
	}

	cmd := exec.Command(bin, args...)
	cmd.Dir = wp.workdir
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
		return driver.WakeResult{}, fmt.Errorf("cli driver wake: start %s: %w", bin, err)
	}

	nextWP := &workerProc{
		cmd:          cmd,
		pid:          cmd.Process.Pid,
		workdir:      wp.workdir,
		worktreePath: wp.worktreePath,
		repoDir:      wp.repoDir,
		branch:       wp.branch,
		logPath:      logPath,
		provider:     wp.provider,
		origReq:      wp.origReq,
		done:         make(chan struct{}),
		startedAt:    time.Now(),
	}

	go func() {
		defer logFile.Close()
		err := cmd.Wait()
		d.mu.Lock()
		nextWP.exitErr = err
		nextWP.finishedAt = time.Now()
		close(nextWP.done)
		d.mu.Unlock()
	}()

	d.mu.Lock()
	d.procs[key] = nextWP
	d.mu.Unlock()

	return driver.WakeResult{Delivered: true}, nil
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

// Kill terminates the worker process (if still running) and cleans up its git worktree if created.
func (d *Driver) Kill(ctx context.Context, req driver.KillRequest) error {
	key := procKey(req.SwarmID, req.Name)

	d.mu.Lock()
	wp, ok := d.procs[key]
	if ok {
		delete(d.procs, key)
	}
	d.mu.Unlock()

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
	} else if req.PID > 0 {
		if proc, err := os.FindProcess(req.PID); err == nil {
			_ = proc.Kill()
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
	}
	if wtPath != "" {
		if err := RemoveWorktree(ctx, repoDir, wtPath, branch, req.DeleteBranch); err != nil {
			errs = append(errs, err.Error())
		}
	}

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
