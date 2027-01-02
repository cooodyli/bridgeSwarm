package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/cooodyli/bridgeSwarm/internal/board"
	"github.com/cooodyli/bridgeSwarm/internal/driver"
	clidriver "github.com/cooodyli/bridgeSwarm/internal/driver/cli"
	t3driver "github.com/cooodyli/bridgeSwarm/internal/driver/t3"
	"github.com/cooodyli/bridgeSwarm/internal/install"
	"github.com/cooodyli/bridgeSwarm/internal/mcp"
	"github.com/cooodyli/bridgeSwarm/internal/swarm"
	"github.com/cooodyli/bridgeSwarm/internal/update"
	"github.com/cooodyli/bridgeSwarm/internal/watch"
)

// Version is set at build time via -ldflags "-X main.Version=...".
var Version = "0.1.0"

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := run(ctx, os.Args[1:], os.Stdout, os.Stderr); err != nil {
		fmt.Fprintf(os.Stderr, "bswarm: %v\n", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	return runWithDrivers(ctx, args, stdout, stderr, nil)
}

func runWithDrivers(ctx context.Context, args []string, stdout, stderr io.Writer, driverOverrides map[string]driver.Driver) error {
	// Parse optional global --home before subcommand.
	globalHome := ""
	for len(args) > 0 && strings.HasPrefix(args[0], "-") {
		switch {
		case args[0] == "--home" && len(args) >= 2:
			globalHome = args[1]
			args = args[2:]
		case strings.HasPrefix(args[0], "--home="):
			globalHome = strings.TrimPrefix(args[0], "--home=")
			args = args[1:]
		case args[0] == "-v" || args[0] == "--version":
			return cmdVersion(ctx, nil, globalHome, stdout, stderr)
		case args[0] == "-h" || args[0] == "--help":
			printUsage(stdout)
			return nil
		default:
			return fmt.Errorf("unknown global flag %q", args[0])
		}
	}

	if len(args) == 0 {
		printUsage(stdout)
		return nil
	}

	sub := args[0]
	rest := args[1:]

	switch sub {
	case "mcp":
		return cmdMCP(ctx, rest, globalHome, stderr, driverOverrides)
	case "board":
		return cmdBoard(ctx, rest, globalHome, stdout, stderr)
	case "watch":
		return cmdWatch(ctx, rest, globalHome, stdout, stderr)
	case "install":
		return cmdInstall(rest, stdout, stderr)
	case "uninstall":
		return cmdUninstall(rest, stdout, stderr)
	case "manage":
		return cmdManage(ctx, rest, globalHome, stdout, stderr, driverOverrides)
	case "plan":
		return cmdPlan(ctx, rest, globalHome, stdout, stderr)
	case "post":
		return cmdPost(ctx, rest, globalHome, stdout, stderr, driverOverrides)
	case "read":
		return cmdRead(ctx, rest, globalHome, stdout, stderr, driverOverrides)
	case "wait":
		return cmdWait(ctx, rest, globalHome, stdout, stderr, driverOverrides)
	case "version":
		return cmdVersion(ctx, rest, globalHome, stdout, stderr)
	case "help", "-h", "--help":
		printUsage(stdout)
		return nil
	default:
		return fmt.Errorf("unknown subcommand %q (run `bswarm help`)", sub)
	}
}

func resolveDataRoot(flagHome, globalHome string) string {
	if strings.TrimSpace(flagHome) != "" {
		return flagHome
	}
	if strings.TrimSpace(globalHome) != "" {
		return globalHome
	}
	return swarm.DefaultDataRoot()
}

func buildDrivers(dataRoot, t3DB string, overrides map[string]driver.Driver) (map[string]driver.Driver, func()) {
	reader := t3driver.NewSQLiteReader(t3DB)
	t3Drv := t3driver.NewDriver(reader)
	cliDrv := clidriver.NewDriver(clidriver.Config{
		WorktreeBase: filepath.Join(dataRoot, "worktrees"),
		LogDir:       filepath.Join(dataRoot, "logs"),
	})

	drivers := map[string]driver.Driver{
		"t3":  t3Drv,
		"cli": cliDrv,
	}
	for name, d := range overrides {
		if d != nil {
			drivers[name] = d
		}
	}
	cleanup := func() {
		_ = t3Drv.Close()
	}
	return drivers, cleanup
}

func newHandler(dataRoot, t3DB string, overrides map[string]driver.Driver) (*mcp.Handler, func()) {
	drivers, cleanup := buildDrivers(dataRoot, t3DB, overrides)
	return mcp.NewHandler(dataRoot).WithDrivers(drivers), cleanup
}

func cmdVersion(ctx context.Context, args []string, globalHome string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("version", flag.ContinueOnError)
	fs.SetOutput(stderr)
	check := fs.Bool("check", false, "refresh the latest release from GitHub")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return fmt.Errorf("version takes no positional arguments")
	}
	fmt.Fprintf(stdout, "bswarm %s (%s/%s, %s)\n", Version, runtime.GOOS, runtime.GOARCH, runtime.Version())
	home := resolveDataRoot("", globalHome)
	var result update.CheckResult
	if *check {
		result = update.Check(ctx, home, Version, true)
	} else {
		result = update.CheckCached(home, Version)
	}
	if result.UpdateAvailable {
		fmt.Fprintf(stdout, "Update available: %s -> pip install -U bridgeswarm  or  curl -fsSL https://raw.githubusercontent.com/cooodyli/bridgeSwarm/main/scripts/install.sh | sh -s -- --setup\n", result.Latest)
	}
	return nil
}

func cmdMCP(ctx context.Context, args []string, globalHome string, stderr io.Writer, overrides map[string]driver.Driver) error {
	fs := flag.NewFlagSet("mcp", flag.ContinueOnError)
	fs.SetOutput(stderr)
	home := fs.String("home", "", "override data root (default BSWARM_HOME or ~/.bridgeswarm)")
	t3DB := fs.String("t3-db", "", "path to T3 statev2.sqlite (default ~/.t3/userdata/statev2.sqlite)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	dataRoot := resolveDataRoot(*home, globalHome)
	drivers, cleanup := buildDrivers(dataRoot, *t3DB, overrides)
	defer cleanup()

	srv := mcp.NewServer(dataRoot, Version).WithDrivers(drivers)
	return srv.ServeStdio(ctx)
}

type t3LiveStatusAdapter struct {
	reader *t3driver.SQLiteReader
}

func (a *t3LiveStatusAdapter) GetMemberStatus(ctx context.Context, threadID string) (board.MemberLiveStatus, bool) {
	if a == nil || a.reader == nil {
		return board.MemberLiveStatus{}, false
	}
	st, ok := a.reader.GetThreadStatus(ctx, threadID)
	if !ok {
		return board.MemberLiveStatus{}, false
	}
	return board.MemberLiveStatus{
		Status:       st.Status,
		Activity:     st.Activity,
		ActivityKind: st.ActivityKind,
		Steps:        st.Steps,
		Provider:     st.Provider,
		Model:        st.Model,
	}, true
}

func cmdBoard(ctx context.Context, args []string, globalHome string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("board", flag.ContinueOnError)
	fs.SetOutput(stderr)
	addr := fs.String("addr", install.DefaultBoardAddr, "HTTP listen address")
	port := fs.Int("port", 0, "HTTP listen port on 127.0.0.1 (overrides --addr when > 0)")
	home := fs.String("home", "", "override data root (default BSWARM_HOME or ~/.bridgeswarm)")
	t3DB := fs.String("t3-db", "", "path to T3 statev2.sqlite (default ~/.t3/userdata/statev2.sqlite)")
	stallInterval := fs.Duration("stall-interval", 0, "optional background stall check interval (0 disables background polling, e.g. 30s)")
	stallIdle := fs.Duration("stall-idle", board.DefaultStallIdleThreshold, "idle duration before classifying a swarm as stalled")
	if err := fs.Parse(args); err != nil {
		return err
	}

	listenAddr := *addr
	if *port > 0 {
		listenAddr = fmt.Sprintf("127.0.0.1:%d", *port)
	}

	dataRoot := resolveDataRoot(*home, globalHome)
	reader := t3driver.NewSQLiteReader(*t3DB)
	defer reader.Close()

	var onStall func(context.Context, board.StallReport)
	if *stallInterval > 0 {
		cliDrv := clidriver.NewDriver(clidriver.Config{
			WorktreeBase: filepath.Join(dataRoot, "worktrees"),
			LogDir:       filepath.Join(dataRoot, "logs"),
		})
		onStall = buildBoardStallCallback(dataRoot, stderr, cliDrv)
	}

	srv := board.NewServer(board.Config{
		Addr:               listenAddr,
		BridgeSwarmRoot:    filepath.Join(dataRoot, "swarms"),
		UpdateHome:         dataRoot,
		Version:            Version,
		LiveStatus:         &t3LiveStatusAdapter{reader: reader},
		StallCheckInterval: *stallInterval,
		StallIdleThreshold: *stallIdle,
		OnStall:            onStall,
	})
	fmt.Fprintf(stdout, "bswarm board listening on http://%s\n", listenAddr)
	return srv.ListenAndServe(ctx)
}

func buildBoardStallCallback(dataRoot string, stderr io.Writer, cliDrv driver.Driver) func(context.Context, board.StallReport) {
	return func(ctx context.Context, report board.StallReport) {
		if stderr != nil {
			fmt.Fprintf(stderr, "[stall] swarm=%s kind=%s target=@%s idle=%ds head=#%d: %s\n",
				report.SwarmID, report.Kind, report.Target, report.IdleSeconds, report.HeadSeq, report.Reason)
		}
		if cliDrv == nil || report.SwarmID == "" || report.Target == "" {
			return
		}
		st := swarm.NewStore(dataRoot, report.SwarmID)
		if !st.Exists() {
			return
		}
		meta, err := st.ReadMeta()
		if err != nil {
			return
		}
		mf, err := st.ReadMembers()
		if err != nil {
			return
		}
		rec, ok := mf.Members[report.Target]
		if !ok || rec == nil || rec.Killed {
			return
		}
		effDriver := strings.ToLower(strings.TrimSpace(rec.Driver))
		if effDriver == "" {
			effDriver = strings.ToLower(strings.TrimSpace(meta.Driver))
		}
		if effDriver != "cli" {
			return
		}
		msg := strings.TrimSpace(report.SuggestedMessage)
		if msg == "" {
			msg = fmt.Sprintf("@%s [stall-nudge] %s", report.Target, report.Reason)
		}
		wakeRes, wakeErr := cliDrv.Wake(ctx, driver.WakeRequest{
			SwarmID:   report.SwarmID,
			Name:      report.Target,
			ThreadID:  rec.EffectiveThreadID(),
			SessionID: rec.SessionID,
			Message:   msg,
			Seq:       report.HeadSeq,
			Sender:    "monitor",
		})
		if wakeErr == nil && wakeRes.SessionID != "" && wakeRes.SessionID != rec.SessionID {
			_ = st.UpdateMember(report.Target, func(m *swarm.MemberRecord) error {
				m.SessionID = wakeRes.SessionID
				return nil
			})
		}
	}
}

func cmdWatch(ctx context.Context, args []string, globalHome string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("watch", flag.ContinueOnError)
	fs.SetOutput(stderr)
	home := fs.String("home", "", "override data root")
	swarmID := fs.String("swarm", "", "swarm ID (optional; defaults to most recently updated swarm)")
	swarmIDAlias := fs.String("swarm-id", "", "swarm ID (alias)")
	tab := fs.String("tab", "overview", "initial tab: overview, tasks, board, members, raw")
	interval := fs.Duration("interval", time.Second, "poll interval")
	limit := fs.Int("limit", 15, "number of recent board messages to display")
	width := fs.Int("width", 0, "viewport width in columns (optional)")
	height := fs.Int("height", 0, "viewport height in rows (optional)")
	once := fs.Bool("once", false, "render a single frame to stdout and exit")
	t3DB := fs.String("t3-db", "", "path to T3 statev2.sqlite")
	if err := fs.Parse(args); err != nil {
		return err
	}

	id := firstNonEmpty(*swarmID, *swarmIDAlias, fs.Arg(0))

	reader := t3driver.NewSQLiteReader(*t3DB)
	defer reader.Close()

	return watch.Run(ctx, watch.Options{
		DataRoot: resolveDataRoot(*home, globalHome),
		SwarmID:  id,
		Tab:      *tab,
		Interval: *interval,
		Limit:    *limit,
		Width:    *width,
		Height:   *height,
		Once:     *once,
		Out:      stdout,
		LiveStatus: func(ctx context.Context, threadID string) (string, string, bool) {
			st, ok := reader.GetThreadStatus(ctx, threadID)
			if !ok {
				return "", "", false
			}
			return st.Status, st.Activity, true
		},
	})
}

func cmdInstall(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("install", flag.ContinueOnError)
	fs.SetOutput(stderr)
	addr := fs.String("addr", install.DefaultBoardAddr, "board listen address")
	port := fs.Int("port", 0, "board listen port on 127.0.0.1 (overrides --addr when > 0)")
	binary := fs.String("binary", "", "path to bswarm binary (defaults to current executable)")
	skillsDir := fs.String("skills-dir", "", "source skills directory containing bswarm and bswarm-monitor")
	mcpConfig := fs.String("mcp-config", "", "output path for generated MCP config JSON")
	skipLoad := fs.Bool("skip-service-load", false, "write service file without loading via launchctl/systemctl")
	if err := fs.Parse(args); err != nil {
		return err
	}

	listenAddr := *addr
	if *port > 0 {
		listenAddr = fmt.Sprintf("127.0.0.1:%d", *port)
	}

	res, err := install.Install(install.InstallOptions{
		BinaryPath:      *binary,
		Addr:            listenAddr,
		SkillsSourceDir: *skillsDir,
		MCPConfigPath:   *mcpConfig,
		SkipServiceLoad: *skipLoad,
	})
	if err != nil {
		return err
	}
	return printJSON(stdout, res)
}

func cmdUninstall(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("uninstall", flag.ContinueOnError)
	fs.SetOutput(stderr)
	noRestore := fs.Bool("no-restore-legacy", false, "do not re-enable legacy com.local.agy-swarm-board on macOS")
	mcpConfig := fs.String("mcp-config", "", "path to MCP config JSON to remove")
	skipLoad := fs.Bool("skip-service-load", false, "remove service file without calling launchctl/systemctl")
	if err := fs.Parse(args); err != nil {
		return err
	}

	res, err := install.Uninstall(install.UninstallOptions{
		RestoreLegacy:   !*noRestore,
		MCPConfigPath:   *mcpConfig,
		SkipServiceLoad: *skipLoad,
	})
	if err != nil {
		return err
	}
	return printJSON(stdout, res)
}

type stringListFlag []string

func (s *stringListFlag) String() string {
	return strings.Join(*s, ",")
}

func (s *stringListFlag) Set(val string) error {
	for _, part := range strings.Split(val, ",") {
		part = strings.TrimSpace(part)
		if part != "" {
			*s = append(*s, part)
		}
	}
	return nil
}

func cmdManage(ctx context.Context, args []string, globalHome string, stdout, stderr io.Writer, overrides map[string]driver.Driver) error {
	fs := flag.NewFlagSet("manage", flag.ContinueOnError)
	fs.SetOutput(stderr)
	home := fs.String("home", "", "override data root")
	t3DB := fs.String("t3-db", "", "path to T3 statev2.sqlite")
	swarmID := fs.String("swarm", "", "swarm ID")
	swarmIDAlias := fs.String("swarm-id", "", "swarm ID (alias)")
	action := fs.String("action", "", "action: init, title, add, bind, status, kill")
	title := fs.String("title", "", "swarm title")
	name := fs.String("name", "", "member name")
	role := fs.String("role", "", "member role (coordinator, worker, monitor, narrator)")
	model := fs.String("model", "", "member model")
	provider := fs.String("provider", "", "member provider (codex, claude, gemini, antigravity)")
	brief := fs.String("brief", "", "worker assignment brief")
	threadID := fs.String("thread-id", "", "worker thread ID")
	t3ThreadID := fs.String("t3-thread-id", "", "T3 thread ID")
	workspace := fs.String("workspace", "", "workspace mode or path")
	workspaceMode := fs.String("workspace-mode", "", "workspace mode (inherit, share, branch)")
	var ownedPaths stringListFlag
	fs.Var(&ownedPaths, "owned-paths", "owned file/directory paths or globs (comma-separated or repeatable)")
	var dependsOn stringListFlag
	fs.Var(&dependsOn, "depends-on", "member names that must post [done] before auto-unlocking (comma-separated or repeatable)")
	preVerifyCmd := fs.String("pre-verify-cmd", "", "optional deterministic shell command run before waking/unlocking this member")
	var contextFiles stringListFlag
	fs.Var(&contextFiles, "context-files", "key repo files for bounded [context-snapshot] on spawn (comma-separated or repeatable)")
	branch := fs.String("branch", "", "optional git branch name for worktree")
	pid := fs.Int("pid", 0, "optional worker process PID")
	drv := fs.String("driver", "", "driver (t3, cli)")
	workdir := fs.String("workdir", "", "swarm working directory")
	agent := fs.String("agent", "", "calling agent name")
	if err := fs.Parse(args); err != nil {
		return err
	}

	act := firstNonEmpty(*action, fs.Arg(0))
	if act == "" {
		return fmt.Errorf("manage: --action (or positional action) is required")
	}

	dataRoot := resolveDataRoot(*home, globalHome)
	h, cleanup := newHandler(dataRoot, *t3DB, overrides)
	defer cleanup()

	wsMode := strings.TrimSpace(*workspaceMode)
	wsPath := strings.TrimSpace(*workspace)
	if wsMode == "" {
		switch strings.ToLower(wsPath) {
		case "inherit", "share", "branch", "worktree":
			wsMode = strings.ToLower(wsPath)
			wsPath = ""
		}
	}

	res, err := h.HandleManage(ctx, mcp.ManageArgs{
		SwarmID:       firstNonEmpty(*swarmID, *swarmIDAlias),
		Action:        act,
		Title:         *title,
		Name:          *name,
		Role:          *role,
		Model:         *model,
		Provider:      *provider,
		Brief:         *brief,
		ThreadID:      *threadID,
		T3ThreadID:    *t3ThreadID,
		Workspace:     wsPath,
		WorkspaceMode: wsMode,
		OwnedPaths:    []string(ownedPaths),
		DependsOn:     []string(dependsOn),
		PreVerifyCmd:  *preVerifyCmd,
		ContextFiles:  []string(contextFiles),
		Branch:        *branch,
		PID:           *pid,
		Driver:        *drv,
		Workdir:       *workdir,
		Agent:         *agent,
	})
	if err != nil {
		return err
	}
	return printJSON(stdout, res)
}

func cmdPlan(ctx context.Context, args []string, globalHome string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("plan", flag.ContinueOnError)
	fs.SetOutput(stderr)
	home := fs.String("home", "", "override data root")
	swarmID := fs.String("swarm", "", "swarm ID")
	swarmIDAlias := fs.String("swarm-id", "", "swarm ID (alias)")
	action := fs.String("action", "", "action: get or set")
	goalTitle := fs.String("goal-title", "", "plan goal title")
	goalLine := fs.String("goal-line", "", "plan goal summary line")
	tasksJSON := fs.String("tasks-json", "", "JSON object mapping worker name -> task description")
	threadsJSON := fs.String("threads-json", "", "JSON array of plan threads")
	rawJSON := fs.String("json", "", "raw JSON PlanArgs payload")
	if err := fs.Parse(args); err != nil {
		return err
	}

	var pa mcp.PlanArgs
	if strings.TrimSpace(*rawJSON) != "" {
		if err := json.Unmarshal([]byte(*rawJSON), &pa); err != nil {
			return fmt.Errorf("plan: parse --json: %w", err)
		}
	}
	if id := firstNonEmpty(*swarmID, *swarmIDAlias); id != "" {
		pa.SwarmID = id
	}
	if act := firstNonEmpty(*action, fs.Arg(0)); act != "" {
		pa.Action = act
	}
	if *goalTitle != "" || *goalLine != "" {
		pa.Goal = &swarm.PlanGoal{Title: *goalTitle, Line: *goalLine}
	}
	if strings.TrimSpace(*tasksJSON) != "" {
		var tasks map[string]string
		if err := json.Unmarshal([]byte(*tasksJSON), &tasks); err != nil {
			return fmt.Errorf("plan: parse --tasks-json: %w", err)
		}
		pa.Tasks = tasks
	}
	if strings.TrimSpace(*threadsJSON) != "" {
		var threads []swarm.PlanThread
		if err := json.Unmarshal([]byte(*threadsJSON), &threads); err != nil {
			return fmt.Errorf("plan: parse --threads-json: %w", err)
		}
		pa.Threads = threads
	}
	if pa.Action == "" {
		if pa.Goal != nil || len(pa.Tasks) > 0 || len(pa.Threads) > 0 {
			pa.Action = "set"
		} else {
			pa.Action = "get"
		}
	}

	res, err := mcp.HandlePlan(ctx, resolveDataRoot(*home, globalHome), pa)
	if err != nil {
		return err
	}
	return printJSON(stdout, res)
}

func cmdPost(ctx context.Context, args []string, globalHome string, stdout, stderr io.Writer, overrides map[string]driver.Driver) error {
	fs := flag.NewFlagSet("post", flag.ContinueOnError)
	fs.SetOutput(stderr)
	home := fs.String("home", "", "override data root")
	t3DB := fs.String("t3-db", "", "path to T3 statev2.sqlite")
	swarmID := fs.String("swarm", "", "swarm ID")
	swarmIDAlias := fs.String("swarm-id", "", "swarm ID (alias)")
	agent := fs.String("agent", "", "sender agent name")
	text := fs.String("text", "", "message text")
	kind := fs.String("kind", "", "optional message kind")
	channel := fs.String("channel", "", "optional channel")
	if err := fs.Parse(args); err != nil {
		return err
	}

	msgText := *text
	if msgText == "" && fs.NArg() > 0 {
		msgText = strings.Join(fs.Args(), " ")
	}

	dataRoot := resolveDataRoot(*home, globalHome)
	h, cleanup := newHandler(dataRoot, *t3DB, overrides)
	defer cleanup()

	res, err := h.HandlePost(ctx, mcp.PostArgs{
		SwarmID: firstNonEmpty(*swarmID, *swarmIDAlias),
		Agent:   *agent,
		Text:    msgText,
		Kind:    *kind,
		Channel: *channel,
	})
	if err != nil {
		return err
	}
	return printJSON(stdout, res)
}

func cmdRead(ctx context.Context, args []string, globalHome string, stdout, stderr io.Writer, overrides map[string]driver.Driver) error {
	fs := flag.NewFlagSet("read", flag.ContinueOnError)
	fs.SetOutput(stderr)
	home := fs.String("home", "", "override data root")
	t3DB := fs.String("t3-db", "", "path to T3 statev2.sqlite")
	swarmID := fs.String("swarm", "", "swarm ID")
	swarmIDAlias := fs.String("swarm-id", "", "swarm ID (alias)")
	agent := fs.String("agent", "", "reader agent name")
	since := fs.Int("since", 0, "return messages after this seq")
	limit := fs.Int("limit", 20, "max messages to return")
	seqsCSV := fs.String("seqs", "", "comma-separated sequence numbers")
	status := fs.Bool("status", false, "return roster status instead of messages")
	mentionsOnly := fs.Bool("mentions-only", false, "return only messages mentioning agent (or @all) or sent by agent")
	channel := fs.String("channel", "", "filter messages by channel (empty message channel treated as 'main')")
	briefOnly := fs.Bool("brief-only", false, "return only messages with kind == 'brief'")
	if err := fs.Parse(args); err != nil {
		return err
	}

	var seqs []int
	if strings.TrimSpace(*seqsCSV) != "" {
		for _, part := range strings.Split(*seqsCSV, ",") {
			part = strings.TrimSpace(part)
			if part == "" {
				continue
			}
			n, err := strconv.Atoi(part)
			if err != nil {
				return fmt.Errorf("read: invalid seq %q: %w", part, err)
			}
			seqs = append(seqs, n)
		}
	}

	dataRoot := resolveDataRoot(*home, globalHome)
	h, cleanup := newHandler(dataRoot, *t3DB, overrides)
	defer cleanup()

	res, err := h.HandleRead(ctx, mcp.ReadArgs{
		SwarmID:      firstNonEmpty(*swarmID, *swarmIDAlias),
		Agent:        *agent,
		Since:        *since,
		Limit:        *limit,
		Seqs:         seqs,
		Status:       *status,
		MentionsOnly: *mentionsOnly,
		Channel:      *channel,
		BriefOnly:    *briefOnly,
	})
	if err != nil {
		return err
	}
	return printJSON(stdout, res)
}

func cmdWait(ctx context.Context, args []string, globalHome string, stdout, stderr io.Writer, overrides map[string]driver.Driver) error {
	fs := flag.NewFlagSet("wait", flag.ContinueOnError)
	fs.SetOutput(stderr)
	home := fs.String("home", "", "override data root")
	t3DB := fs.String("t3-db", "", "path to T3 statev2.sqlite")
	swarmID := fs.String("swarm", "", "swarm ID")
	swarmIDAlias := fs.String("swarm-id", "", "swarm ID (alias)")
	agent := fs.String("agent", "", "waiting agent name")
	since := fs.Int("since", 0, "wait for messages after this seq")
	mentionsOnly := fs.Bool("mentions-only", true, "wake only on @agent or @all")
	timeoutSec := fs.Int("timeout", 0, "timeout in seconds (0 parks immediately)")
	pollMs := fs.Int("poll-ms", 250, "poll interval in milliseconds")
	if err := fs.Parse(args); err != nil {
		return err
	}

	dataRoot := resolveDataRoot(*home, globalHome)
	h, cleanup := newHandler(dataRoot, *t3DB, overrides)
	defer cleanup()

	res, err := h.HandleWait(ctx, mcp.WaitArgs{
		SwarmID:        firstNonEmpty(*swarmID, *swarmIDAlias),
		Agent:          *agent,
		Since:          *since,
		MentionsOnly:   mentionsOnly,
		TimeoutSeconds: *timeoutSec,
		PollIntervalMs: *pollMs,
	})
	if err != nil {
		return err
	}
	return printJSON(stdout, res)
}

func printJSON(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func printUsage(w io.Writer) {
	fmt.Fprintln(w, `bswarm - bridgeSwarm multi-agent orchestration CLI, MCP server & Hive Board

Usage:
  bswarm [--home <dir>] <command> [flags]

Commands:
  mcp         Run the JSON-RPC 2.0 MCP server over stdin/stdout
  board       Start the unified Hive Board HTTP server (default 127.0.0.1:19388)
  watch       Live terminal view of swarm members, progress, and board stream
  install     Install Hive Board background service, skills, and MCP config
  uninstall   Stop and remove installed service and skills
  manage      Manage swarm lifecycle (init, title, add, bind, status, kill)
  plan        Read or update plan.json for a swarm
  post        Post a message to board.jsonl and resolve wake targets
  read        Read board messages or roster status
  wait        Park or block waiting for new board messages
  version     Print version and build info (--check refreshes release info)`)
}
