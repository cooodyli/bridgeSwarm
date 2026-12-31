package watch

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/cooodyli/bridgeSwarm/internal/board"
	"github.com/cooodyli/bridgeSwarm/internal/swarm"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

// LiveStatusFunc optionally enriches a member's status and activity using an external
// runtime reader (such as T3's read-only SQLite state reader).
type LiveStatusFunc func(ctx context.Context, threadID string) (status string, activity string, ok bool)

// Tab identifies one of the 5 TUI tabs aligned 1:1 with the Hive Board Sidebar.
type Tab int

const (
	TabOverview Tab = iota
	TabTasks
	TabBoard
	TabMembers
	TabRaw
)

// ParseTab parses a CLI tab name into a Tab value.
func ParseTab(name string) Tab {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "tasks", "2":
		return TabTasks
	case "board", "3":
		return TabBoard
	case "members", "team", "4":
		return TabMembers
	case "raw", "5":
		return TabRaw
	default:
		return TabOverview
	}
}

// Options configures the Bubble Tea terminal watcher (`bswarm watch [swarmId]`).
type Options struct {
	DataRoot      string
	AGYBrainRoots []string
	SwarmID       string
	Tab           string
	Interval      time.Duration
	Limit         int
	Width         int
	Height        int
	Once               bool
	Out                io.Writer
	LiveStatus         LiveStatusFunc
	StallIdleThreshold time.Duration
}

type (
	pollTickMsg   time.Time
	animTickMsg   time.Time
	replayTickMsg time.Time
	snapshotMsg   struct {
		snap     *swarm.SwarmSnapshot
		rawFiles [4]string
		err      error
	}
)

var rawFileNames = [4]string{
	"members.json",
	"board.jsonl",
	"plan.json",
	"swarm.json",
}

type tabHit struct {
	tab    Tab
	row    int
	startX int
	endX   int
}

type toolbarHit struct {
	action string // "search", "from", "to", "clear", "latest", "tasks:status", "tasks:thread", "raw:0..3", "raw:export", "raw:opendir"
	row    int
	startX int
	endX   int
}

type boardBubbleHit struct {
	seq       int
	lineStart int
	lineEnd   int
}

type tabCacheKey struct {
	tab             Tab
	width           int
	snapVersion     int
	searchMode      bool
	searchQuery     string
	fromFilter      string
	toFilter        string
	tasksByThread   bool
	rawFileIdx      int
	expandedVersion int
	spinnerFrame    int
}

// Model implements tea.Model for the 5-tab Bubble Tea + Lip Gloss swarm watcher.
type Model struct {
	ctx        context.Context
	target     DiscoveredSwarm
	liveStatus LiveStatusFunc
	interval   time.Duration

	snap        *swarm.SwarmSnapshot
	snapVersion int
	rawFiles    [4]string // members.json, board.jsonl, plan.json, swarm.json
	lastErr     error

	width  int
	height int

	activeTab       Tab
	tabHits         []tabHit
	toolbarHits     []toolbarHit
	tasksSubTabHits []toolbarHit
	rawSubTabHits   []toolbarHit
	scrollY         int
	lastHeaderLines int
	lastBodyH       int

	// Per-tab rendered line cache for zero-lag scrolling.
	cacheValid        bool
	cacheKey          tabCacheKey
	cachedLines       []string
	boardBubbleHits   []boardBubbleHit
	renderCacheBuilds int

	// Overview state
	allLinks      bool
	replayMode    bool
	replayPlaying bool
	replayIdx     int
	spinnerFrame  int
	pulsePhase    float64

	// Tasks state
	tasksByThread bool // false = Status (Running -> Waiting -> Done), true = Thread (plan.threads)

	// Board state
	boardFollow     bool
	boardTotalLines int
	lastBoardScroll int
	lastBoardTopRow int
	fromFilter      string
	toFilter        string
	expandedSeqs    map[int]bool
	expandAll       bool
	expandedVersion int
	searchMode      bool
	searchQuery     string

	// Raw state & injectable actions (for tests)
	rawFileIdx int // 0=members.json, 1=board.jsonl, 2=plan.json, 3=swarm.json
	exportDir  string
	exportFn   func(destPath, content string) error
	openDirFn  func(dir string) error

	// Transient 3-second toast notification
	toastText  string
	toastUntil time.Time

	// Deterministic stall detection config & injectable clock (for tests)
	stallIdleThreshold time.Duration
	nowFn              func() time.Time
}

// NewModel builds an initialized Bubble Tea Model for the given target and snapshot.
func NewModel(ctx context.Context, target DiscoveredSwarm, snap *swarm.SwarmSnapshot, opts Options) *Model {
	w := opts.Width
	if w <= 0 {
		w = 104
	}
	h := opts.Height
	if h <= 0 {
		h = 34
	}
	interval := opts.Interval
	if interval <= 0 {
		interval = time.Second
	}
	return &Model{
		ctx:             ctx,
		target:          target,
		liveStatus:      opts.LiveStatus,
		interval:        interval,
		snap:            snap,
		snapVersion:     1,
		rawFiles:        readRawFiles(target.Dir),
		width:           w,
		height:          h,
		activeTab:       ParseTab(opts.Tab),
		pulsePhase:      0.45,
		boardFollow:     true,
		expandedSeqs:    make(map[int]bool),
		lastHeaderLines:    3,
		exportFn:           defaultAtomicWrite,
		openDirFn:          defaultOpenDir,
		stallIdleThreshold: opts.StallIdleThreshold,
	}
}

// Run launches the Bubble Tea interactive TUI or renders a single frame when opts.Once is true.
func Run(ctx context.Context, opts Options) error {
	if opts.Interval <= 0 {
		opts.Interval = time.Second
	}
	if opts.Out == nil {
		opts.Out = os.Stdout
	}
	dataRoot := opts.DataRoot
	if strings.TrimSpace(dataRoot) == "" {
		dataRoot = swarm.DefaultDataRoot()
	}

	target, err := ResolveSwarmDir(dataRoot, opts.SwarmID, opts.AGYBrainRoots)
	if err != nil {
		return err
	}

	snap, err := LoadEnrichedSnapshot(ctx, target, opts.LiveStatus)
	if err != nil {
		return err
	}

	m := NewModel(ctx, target, snap, opts)

	if opts.Once {
		_, err := fmt.Fprintln(opts.Out, m.View())
		return err
	}

	p := tea.NewProgram(m, tea.WithAltScreen(), tea.WithMouseCellMotion(), tea.WithContext(ctx), tea.WithOutput(opts.Out))
	_, err = p.Run()
	return err
}

// RenderSnapshot renders a single Overview frame of snap to w (compatibility helper).
func RenderSnapshot(ctx context.Context, w io.Writer, snap *swarm.SwarmSnapshot, _ int, liveStatus LiveStatusFunc) {
	if snap == nil {
		fmt.Fprintln(w, "(no swarm data)")
		return
	}
	if liveStatus != nil {
		for _, m := range snap.Members.Members {
			if m == nil || m.Killed {
				continue
			}
			if tid := m.EffectiveThreadID(); tid != "" {
				if st, act, ok := liveStatus(ctx, tid); ok {
					if act != "" {
						m.Activity = act
					}
					if st == "working" {
						m.WakeMode = swarm.WakeWorking
					} else if st == "waiting" && m.WakeMode == swarm.WakeWorking {
						m.WakeMode = swarm.WakeMentions
					}
				}
			}
		}
		snap.Progress = swarm.ComputeProgress(snap.Members, snap.Plan, snap.Messages)
	}
	m := NewModel(ctx, DiscoveredSwarm{SwarmID: snap.Meta.SwarmID, Dir: snap.Dir, Source: snap.Meta.Source}, snap, Options{
		Width:  104,
		Height: 34,
	})
	fmt.Fprintln(w, m.View())
}

func (m *Model) Init() tea.Cmd {
	return tea.Batch(
		m.pollCmd(),
		m.animCmd(),
	)
}

func (m *Model) pollCmd() tea.Cmd {
	return tea.Tick(m.interval, func(t time.Time) tea.Msg {
		return pollTickMsg(t)
	})
}

func (m *Model) animCmd() tea.Cmd {
	return tea.Tick(120*time.Millisecond, func(t time.Time) tea.Msg {
		return animTickMsg(t)
	})
}

func (m *Model) replayCmd() tea.Cmd {
	return tea.Tick(950*time.Millisecond, func(t time.Time) tea.Msg {
		return replayTickMsg(t)
	})
}

func (m *Model) reloadSnapshotCmd() tea.Cmd {
	return func() tea.Msg {
		snap, err := LoadEnrichedSnapshot(m.ctx, m.target, m.liveStatus)
		return snapshotMsg{
			snap:     snap,
			rawFiles: readRawFiles(m.target.Dir),
			err:      err,
		}
	}
}

func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		if msg.Width > 0 {
			m.width = msg.Width
		}
		if msg.Height > 0 {
			m.height = msg.Height
		}
		return m, nil

	case pollTickMsg:
		return m, tea.Batch(m.reloadSnapshotCmd(), m.pollCmd())

	case animTickMsg:
		m.spinnerFrame = (m.spinnerFrame + 1) % len(spinnerFrames)
		m.pulsePhase += 0.12
		if m.pulsePhase > 0.92 {
			m.pulsePhase = 0.08
		}
		return m, m.animCmd()

	case replayTickMsg:
		if !m.replayMode || !m.replayPlaying {
			return m, nil
		}
		total := m.msgCount()
		if total == 0 || m.replayIdx >= total-1 {
			// Completed replay -> cleanly return to Live mode.
			m.replayMode = false
			m.replayPlaying = false
			return m, nil
		}
		m.replayIdx++
		m.pulsePhase = 0.12
		return m, m.replayCmd()

	case snapshotMsg:
		if msg.err != nil {
			m.lastErr = msg.err
			return m, nil
		}
		m.lastErr = nil
		changed := m.snap == nil ||
			msg.snap == nil ||
			m.snap.Head != msg.snap.Head ||
			m.snap.Progress.Done != msg.snap.Progress.Done ||
			m.snap.Progress.Working != msg.snap.Progress.Working ||
			m.rawFiles != msg.rawFiles
		m.snap = msg.snap
		m.rawFiles = msg.rawFiles
		if changed {
			m.snapVersion++
		}
		if m.replayMode && m.replayIdx >= m.msgCount() && m.msgCount() > 0 {
			m.replayIdx = m.msgCount() - 1
		}
		return m, nil

	case tea.KeyMsg:
		return m.handleKey(msg)

	case tea.MouseMsg:
		return m.handleMouse(msg)
	}
	return m, nil
}

func (m *Model) handleMouse(msg tea.MouseMsg) (tea.Model, tea.Cmd) {
	switch msg.Button {
	case tea.MouseButtonWheelUp:
		m.scrollBy(-3)
		return m, nil
	case tea.MouseButtonWheelDown:
		m.scrollBy(3)
		return m, nil
	case tea.MouseButtonLeft:
		if msg.Action == tea.MouseActionPress {
			for _, hit := range m.tabHits {
				if msg.Y == hit.row && msg.X >= hit.startX && msg.X <= hit.endX {
					if m.activeTab != hit.tab {
						m.activeTab = hit.tab
						m.scrollY = 0
					}
					return m, nil
				}
			}
			// Clickable Tasks sub-tabs (Status | Thread).
			if m.activeTab == TabTasks {
				for _, th := range m.tasksSubTabHits {
					if msg.Y == th.row && msg.X >= th.startX && msg.X <= th.endX {
						switch th.action {
						case "tasks:status":
							m.tasksByThread = false
							m.scrollY = 0
						case "tasks:thread":
							m.tasksByThread = true
							m.scrollY = 0
						}
						return m, nil
					}
				}
			}
			// Clickable Raw sub-tabs (members.json · board.jsonl · plan.json · swarm.json) + Export / Open Dir.
			if m.activeTab == TabRaw {
				for _, rh := range m.rawSubTabHits {
					if msg.Y == rh.row && msg.X >= rh.startX && msg.X <= rh.endX {
						switch rh.action {
						case "raw:0":
							m.rawFileIdx = 0
							m.scrollY = 0
						case "raw:1":
							m.rawFileIdx = 1
							m.scrollY = 0
						case "raw:2":
							m.rawFileIdx = 2
							m.scrollY = 0
						case "raw:3":
							m.rawFileIdx = 3
							m.scrollY = 0
						case "raw:export":
							m.triggerRawExport()
						case "raw:opendir":
							m.triggerOpenDir()
						}
						return m, nil
					}
				}
			}
			// Clickable Board toolbar pills (Search / From / To / Clear / ↓ Latest).
			if m.activeTab == TabBoard {
				for _, th := range m.toolbarHits {
					if msg.Y == th.row && msg.X >= th.startX && msg.X <= th.endX {
						switch th.action {
						case "search":
							m.searchMode = true
						case "from":
							m.cycleFromFilter()
						case "to":
							m.cycleToFilter()
						case "clear":
							m.clearBoardFilters()
						case "latest":
							m.boardFollow = true
						}
						return m, nil
					}
				}
			}
			// Clickable Show more / Show less on collapsible Board bubbles.
			if m.activeTab == TabBoard && msg.Y >= m.lastBoardTopRow && msg.Y < m.lastBoardTopRow+m.lastBodyH {
				contentLine := (msg.Y - m.lastBoardTopRow) + m.lastBoardScroll
				for _, bh := range m.boardBubbleHits {
					if contentLine >= bh.lineStart && contentLine <= bh.lineEnd {
						m.expandedSeqs[bh.seq] = !m.isSeqExpanded(bh.seq)
						m.expandedVersion++
						return m, nil
					}
				}
			}
		}
	}
	return m, nil
}

func (m *Model) isSeqExpanded(seq int) bool {
	if v, ok := m.expandedSeqs[seq]; ok {
		return v
	}
	return m.expandAll
}

func (m *Model) handleKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	k := msg.String()

	// Board search input mode.
	if m.searchMode {
		switch k {
		case "ctrl+c":
			return m, tea.Quit
		case "esc":
			m.searchMode = false
			m.searchQuery = ""
			m.scrollY = 0
			return m, nil
		case "enter":
			m.searchMode = false
			m.scrollY = 0
			return m, nil
		case "backspace":
			runes := []rune(m.searchQuery)
			if len(runes) > 0 {
				m.searchQuery = string(runes[:len(runes)-1])
				m.scrollY = 0
			}
			return m, nil
		default:
			if msg.Type == tea.KeyRunes {
				m.searchQuery += string(msg.Runes)
				m.scrollY = 0
			}
			return m, nil
		}
	}

	switch k {
	case "q", "ctrl+c":
		return m, tea.Quit

	// Tab switching.
	case "1":
		m.activeTab = TabOverview
		m.scrollY = 0
	case "2":
		m.activeTab = TabTasks
		m.scrollY = 0
	case "3":
		m.activeTab = TabBoard
		m.scrollY = 0
	case "4":
		m.activeTab = TabMembers
		m.scrollY = 0
	case "5":
		m.activeTab = TabRaw
		m.scrollY = 0
	case "tab":
		m.activeTab = (m.activeTab + 1) % 5
		m.scrollY = 0
	case "shift+tab":
		m.activeTab = (m.activeTab + 4) % 5
		m.scrollY = 0

	// Scrolling.
	case "j", "down":
		m.scrollBy(1)
	case "k", "up":
		m.scrollBy(-1)
	case "pgdown", "ctrl+d":
		step := maxInt(6, m.lastBodyH/2)
		m.scrollBy(step)
	case "pgup", "ctrl+u":
		step := maxInt(6, m.lastBodyH/2)
		m.scrollBy(-step)
	case "g":
		m.scrollY = 0
		if m.activeTab == TabBoard {
			m.boardFollow = false
		}
	case "G":
		if m.activeTab == TabBoard {
			m.boardFollow = true
		} else {
			m.scrollY = 1 << 20
		}

	// Overview controls.
	case "a":
		if m.activeTab == TabOverview {
			m.allLinks = !m.allLinks
		}
	case "r":
		if m.activeTab == TabOverview {
			if m.replayMode && m.replayPlaying {
				m.replayMode = false
				m.replayPlaying = false
				return m, nil
			}
			if m.msgCount() > 0 {
				m.replayMode = true
				m.replayPlaying = true
				m.replayIdx = 0
				m.pulsePhase = 0.12
				return m, m.replayCmd()
			}
		}
	case " ":
		if m.activeTab == TabOverview && m.msgCount() > 0 {
			if !m.replayMode {
				m.replayMode = true
				m.replayPlaying = false
				m.replayIdx = m.msgCount() - 1
				return m, nil
			}
			m.replayPlaying = !m.replayPlaying
			if m.replayPlaying {
				if m.replayIdx >= m.msgCount()-1 {
					m.replayIdx = 0
				}
				return m, m.replayCmd()
			}
		}
	case "left":
		if m.activeTab == TabOverview && m.msgCount() > 0 {
			if !m.replayMode {
				m.replayMode = true
				m.replayIdx = m.msgCount() - 1
			}
			m.replayPlaying = false
			if m.replayIdx > 0 {
				m.replayIdx--
			}
			m.pulsePhase = 0.45
		}
	case "right":
		if m.activeTab == TabOverview && m.msgCount() > 0 {
			if !m.replayMode {
				m.replayMode = true
				m.replayIdx = 0
			}
			m.replayPlaying = false
			if m.replayIdx < m.msgCount()-1 {
				m.replayIdx++
			}
			m.pulsePhase = 0.45
		}
	case "l":
		if m.activeTab == TabOverview {
			m.replayMode = false
			m.replayPlaying = false
		}

	// Tasks / Raw toggle & Raw actions.
	case "s", "]":
		switch m.activeTab {
		case TabTasks:
			m.tasksByThread = !m.tasksByThread
			m.scrollY = 0
		case TabRaw:
			m.rawFileIdx = (m.rawFileIdx + 1) % len(rawFileNames)
			m.scrollY = 0
		}
	case "[":
		if m.activeTab == TabRaw {
			m.rawFileIdx = (m.rawFileIdx + len(rawFileNames) - 1) % len(rawFileNames)
			m.scrollY = 0
		}
	case "x":
		if m.activeTab == TabRaw {
			m.triggerRawExport()
		}
	case "o":
		if m.activeTab == TabRaw {
			m.triggerOpenDir()
		}

	// Board quick search, filters & expand/collapse toggle.
	case "/":
		if m.activeTab == TabBoard {
			m.searchMode = true
		}
	case "f":
		if m.activeTab == TabBoard {
			m.cycleFromFilter()
		}
	case "t":
		if m.activeTab == TabBoard {
			m.cycleToFilter()
		}
	case "c":
		if m.activeTab == TabBoard {
			m.clearBoardFilters()
		}
	case "e":
		if m.activeTab == TabBoard {
			m.expandAll = !m.expandAll
			clear(m.expandedSeqs)
			m.expandedVersion++
		}
	}

	return m, nil
}

func (m *Model) sortedMemberNames() []string {
	if m.snap == nil {
		return nil
	}
	names := make([]string, 0, len(m.snap.Members.Members))
	for name := range m.snap.Members.Members {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

func (m *Model) cycleFromFilter() {
	options := append([]string{""}, m.sortedMemberNames()...)
	idx := 0
	for i, opt := range options {
		if opt == m.fromFilter {
			idx = i
			break
		}
	}
	m.fromFilter = options[(idx+1)%len(options)]
	m.scrollY = 0
}

func (m *Model) cycleToFilter() {
	options := append([]string{""}, m.sortedMemberNames()...)
	options = append(options, "all")
	idx := 0
	for i, opt := range options {
		if opt == m.toFilter {
			idx = i
			break
		}
	}
	m.toFilter = options[(idx+1)%len(options)]
	m.scrollY = 0
}

func (m *Model) clearBoardFilters() {
	m.searchMode = false
	m.searchQuery = ""
	m.fromFilter = ""
	m.toFilter = ""
	m.scrollY = 0
}

func (m *Model) scrollBy(delta int) {
	if m.activeTab == TabBoard {
		maxScroll := maxInt(0, m.boardTotalLines-maxInt(1, m.lastBodyH))
		if m.boardFollow {
			if delta < 0 {
				m.boardFollow = false
				m.scrollY = maxInt(0, maxScroll+delta)
			}
			return
		}
		m.scrollY += delta
		if m.scrollY < 0 {
			m.scrollY = 0
		}
		if m.scrollY >= maxScroll {
			m.scrollY = maxScroll
			m.boardFollow = true
		}
		return
	}
	m.scrollY += delta
	if m.scrollY < 0 {
		m.scrollY = 0
	}
}

func (m *Model) msgCount() int {
	if m.snap == nil {
		return 0
	}
	return len(m.snap.Messages)
}

func (m *Model) View() string {
	if m.snap == nil {
		return styleMuted.Render("Loading swarm...")
	}

	// Reserve 1 column safety margin (m.width - 1) so macOS Terminal.app never
	// triggers auto-wrap at the rightmost column on dividers, CJK, or Raw JSON.
	safeW := m.width - 1
	if safeW < 1 {
		safeW = 1
	}
	w := safeW
	if w < 44 {
		w = 44
	}
	h := m.height
	if h < 12 {
		h = 12
	}

	header := m.renderHeader(w)
	footer := m.renderFooter(w)

	headerLines := strings.Split(header, "\n")
	footerLines := strings.Split(footer, "\n")
	bodyH := h - len(headerLines) - len(footerLines)
	if bodyH < 4 {
		bodyH = 4
	}
	m.lastHeaderLines = len(headerLines)

	var body string
	switch m.activeTab {
	case TabOverview:
		m.lastBodyH = bodyH
		body = m.renderOverview(w, bodyH)
	case TabTasks:
		subBar := m.renderTasksSubBar(w, len(headerLines))
		tasksBodyH := bodyH - 1
		if tasksBodyH < 3 {
			tasksBodyH = 3
		}
		m.lastBodyH = tasksBodyH
		lines := m.getCachedTabLines(TabTasks, w)
		body = subBar + "\n" + viewportSlice(lines, m.scrollY, tasksBodyH)
	case TabBoard:
		toolbar := m.renderBoardToolbar(w, len(headerLines))
		boardBodyH := bodyH - 1
		if boardBodyH < 3 {
			boardBodyH = 3
		}
		m.lastBoardTopRow = len(headerLines) + 1
		m.lastBodyH = boardBodyH
		lines := m.getCachedTabLines(TabBoard, w)
		m.boardTotalLines = len(lines)
		scrollPos := m.scrollY
		if m.boardFollow {
			scrollPos = maxInt(0, len(lines)-boardBodyH)
		} else {
			maxScroll := maxInt(0, len(lines)-boardBodyH)
			if scrollPos > maxScroll {
				scrollPos = maxScroll
			}
		}
		m.lastBoardScroll = scrollPos
		body = toolbar + "\n" + viewportSlice(lines, scrollPos, boardBodyH)
	case TabMembers:
		m.lastBodyH = bodyH
		lines := m.getCachedTabLines(TabMembers, w)
		body = viewportSlice(lines, m.scrollY, bodyH)
	case TabRaw:
		subBar := m.renderRawSubBar(w, len(headerLines))
		rawBodyH := bodyH - 1
		if rawBodyH < 3 {
			rawBodyH = 3
		}
		m.lastBodyH = rawBodyH
		lines := m.getCachedTabLines(TabRaw, w)
		body = subBar + "\n" + viewportSlice(lines, m.scrollY, rawBodyH)
	}

	bodyLines := strings.Split(fitExactHeight(body, bodyH), "\n")
	finalLines := make([]string, 0, h)
	finalLines = append(finalLines, headerLines...)
	finalLines = append(finalLines, bodyLines...)
	finalLines = append(finalLines, footerLines...)

	if len(finalLines) > h {
		finalLines = finalLines[:h]
	}
	for len(finalLines) < h {
		finalLines = append(finalLines, "")
	}

	// Clamp EVERY line to <= safeW (m.width - 1) so no terminal can ever soft-wrap.
	lineClamp := lipgloss.NewStyle().MaxWidth(safeW)
	for i, ln := range finalLines {
		if lipgloss.Width(ln) > safeW {
			finalLines[i] = lineClamp.Render(ln)
		}
	}

	return strings.Join(finalLines, "\n")
}

func (m *Model) renderBoardToolbar(w, row int) string {
	m.toolbarHits = m.toolbarHits[:0]

	pillStyle := lipgloss.NewStyle().Foreground(colorSubtle)
	pillActive := lipgloss.NewStyle().Foreground(colorAccent).Bold(true)

	searchLabel := "[/ Search]"
	searchSt := pillStyle
	if m.searchMode {
		searchLabel = fmt.Sprintf("[/ %s_]", truncate(m.searchQuery, 18))
		searchSt = pillActive
	} else if m.searchQuery != "" {
		searchLabel = fmt.Sprintf("[/ %s]", truncate(m.searchQuery, 18))
		searchSt = pillActive
	}

	fromLabel := "[From: Anyone]"
	fromSt := pillStyle
	if m.fromFilter != "" {
		fromLabel = fmt.Sprintf("[From: @%s]", truncate(m.fromFilter, 14))
		fromSt = pillActive
	}

	toLabel := "[To: Anyone]"
	toSt := pillStyle
	if m.toFilter != "" {
		toLabel = fmt.Sprintf("[To: @%s]", truncate(m.toFilter, 14))
		toSt = pillActive
	}

	hasFilters := m.searchQuery != "" || m.fromFilter != "" || m.toFilter != ""

	type item struct {
		action string
		label  string
		style  lipgloss.Style
	}
	leftItems := []item{
		{"search", searchLabel, searchSt},
		{"from", fromLabel, fromSt},
		{"to", toLabel, toSt},
	}
	if hasFilters {
		leftItems = append(leftItems, item{"clear", "[× Clear]", lipgloss.NewStyle().Foreground(colorKilled).Bold(true)})
	}

	var leftParts []string
	curX := 0
	for i, it := range leftItems {
		if i > 0 {
			curX += 2 // "  "
		}
		iw := lipgloss.Width(it.label)
		m.toolbarHits = append(m.toolbarHits, toolbarHit{
			action: it.action,
			row:    row,
			startX: curX,
			endX:   curX + iw - 1,
		})
		curX += iw
		leftParts = append(leftParts, it.style.Render(it.label))
	}
	leftStr := strings.Join(leftParts, "  ")

	var rightLabel string
	var rightStyle lipgloss.Style
	if m.boardFollow {
		rightLabel = "[● Follow]"
		rightStyle = styleLiveBadge
	} else {
		rightLabel = "[↓ Latest]"
		rightStyle = lipgloss.NewStyle().Foreground(colorAccent).Bold(true)
	}
	rightW := lipgloss.Width(rightLabel)
	gap := w - curX - rightW
	if gap < 2 {
		gap = 2
	}
	rightStart := curX + gap
	m.toolbarHits = append(m.toolbarHits, toolbarHit{
		action: "latest",
		row:    row,
		startX: rightStart,
		endX:   rightStart + rightW - 1,
	})

	return leftStr + strings.Repeat(" ", gap) + rightStyle.Render(rightLabel)
}

func (m *Model) getCachedTabLines(tab Tab, w int) []string {
	key := tabCacheKey{
		tab:         tab,
		width:       w,
		snapVersion: m.snapVersion,
	}
	switch tab {
	case TabTasks:
		key.tasksByThread = m.tasksByThread
		if m.snap != nil && m.snap.Progress.Working > 0 {
			key.spinnerFrame = m.spinnerFrame
		}
	case TabBoard:
		key.searchMode = m.searchMode
		key.searchQuery = m.searchQuery
		key.fromFilter = m.fromFilter
		key.toFilter = m.toFilter
		key.expandedVersion = m.expandedVersion
	case TabMembers:
		if m.snap != nil && m.snap.Progress.Working > 0 {
			key.spinnerFrame = m.spinnerFrame
		}
	case TabRaw:
		key.rawFileIdx = m.rawFileIdx
	}

	if m.cacheValid && m.cacheKey == key {
		return m.cachedLines
	}

	var lines []string
	switch tab {
	case TabTasks:
		lines = m.buildTasksLines(w)
	case TabBoard:
		lines = m.buildBoardLines(w)
	case TabMembers:
		lines = m.buildMembersLines(w)
	case TabRaw:
		lines = m.buildRawLines(w)
	}

	m.cacheKey = key
	m.cachedLines = lines
	m.cacheValid = true
	m.renderCacheBuilds++
	return lines
}

func (m *Model) renderHeader(w int) string {
	title := strings.TrimSpace(m.snap.Members.Title)
	if title == "" {
		title = m.snap.Meta.SwarmID
	}

	var statusBadge string
	totalMsgs := m.msgCount()
	switch {
	case m.replayMode && m.replayPlaying:
		statusBadge = styleReplayBadge.Render(fmt.Sprintf("▶ Replaying %d/%d", m.replayIdx+1, totalMsgs))
	case m.replayMode:
		statusBadge = stylePausedBadge.Render(fmt.Sprintf("⏸ Paused %d/%d", m.replayIdx+1, totalMsgs))
	default:
		statusBadge = styleLiveBadge.Render("● Live")
	}

	p := m.snap.Progress
	stall := m.currentStallReport()

	var headerPrefix []string
	var tabRow int
	if m.width >= 104 && m.height >= 24 {
		// Full BridgeSwarm header: 1 breathing row + 4-row block logo & 2-col telemetry + 1 breathing row.
		headerPrefix = append(headerPrefix, "")
		headerPrefix = append(headerPrefix, m.renderBannerTelemetry(w, title, statusBadge, stall)...)
		headerPrefix = append(headerPrefix, "")
		tabRow = len(headerPrefix) // row 6
	} else {
		// Compact header for narrow/short terminals.
		brand := lipgloss.NewStyle().Bold(true).Foreground(colorLogoCyan).Render("Bridge") +
			lipgloss.NewStyle().Bold(true).Foreground(colorCoordGold).Render("Swarm")
		stallTag := ""
		titleBudget := maxInt(16, w-34)
		if stall.Stalled {
			stallText := fmt.Sprintf("⚠ Stalled %s → @%s", formatStallIdleShort(stall.IdleSeconds), stall.Target)
			stallTag = "  " + styleStallBadge.Render(stallText)
			titleBudget = maxInt(12, titleBudget-lipgloss.Width(stallText)-2)
		}
		topLeft := brand + "  " + statusBadge + stallTag + "  " + styleTitle.Render(truncate(title, titleBudget))
		headerPrefix = append(headerPrefix, topLeft)
		tabRow = 1
	}

	// 5 govmc-style borderless padded tabs (no brackets, no dot separators).
	memberCount := len(m.snap.Members.Members)
	tabs := []struct {
		tab   Tab
		label string
	}{
		{TabOverview, "1 Overview"},
		{TabTasks, fmt.Sprintf("2 Tasks %d/%d", p.Done, p.Total)},
		{TabBoard, fmt.Sprintf("3 Board %d", totalMsgs)},
		{TabMembers, fmt.Sprintf("4 Members %d", memberCount)},
		{TabRaw, "5 Raw"},
	}

	var tabParts []string
	m.tabHits = m.tabHits[:0]
	curX := 0
	activeStart, activeEnd := -1, -1
	for i, t := range tabs {
		if i > 0 {
			curX++ // 1-space gap
		}
		var rendered string
		if t.tab == m.activeTab {
			rendered = styleTabActive.Render(t.label)
		} else {
			rendered = styleTabInactive.Render(t.label)
		}
		wTab := lipgloss.Width(rendered)
		m.tabHits = append(m.tabHits, tabHit{
			tab:    t.tab,
			row:    tabRow,
			startX: curX,
			endX:   curX + wTab - 1,
		})
		if t.tab == m.activeTab {
			activeStart = curX
			activeEnd = curX + wTab - 1
		}
		curX += wTab
		tabParts = append(tabParts, rendered)
	}
	line2 := strings.Join(tabParts, " ")

	// Continuous hairline divider with the active tab's exact span highlighted in accent blue ━.
	ruleStyle := lipgloss.NewStyle().Foreground(colorBorder)
	barStyle := lipgloss.NewStyle().Foreground(colorTabActiveBar).Bold(true)
	var divider string
	if activeStart >= 0 && activeEnd >= activeStart && activeStart < w {
		clampedEnd := minInt(activeEnd, w-1)
		leftLen := activeStart
		barLen := clampedEnd - activeStart + 1
		rightLen := maxInt(0, w-clampedEnd-1)
		divider = ruleStyle.Render(strings.Repeat("─", leftLen)) +
			barStyle.Render(strings.Repeat("━", barLen)) +
			ruleStyle.Render(strings.Repeat("─", rightLen))
	} else {
		divider = ruleStyle.Render(strings.Repeat("─", w))
	}

	all := append(headerPrefix, line2, divider)
	return strings.Join(all, "\n")
}

func (m *Model) renderBannerTelemetry(w int, title, statusBadge string, stall board.StallReport) []string {
	bridgeArt := [3]string{
		"█▀▀▄ █▀▀▄ █ █▀▀▄ ▄▀▀▀ █▀▀ ",
		"█▀▀▄ █▄▄▀ █ █  █ █ ▀█ █▀▀ ",
		"█▄▄▀ █  █ █ █▄▄▀ ▀▄▄▀ █▄▄ ",
	}
	swarmArt := [3]string{
		" ▄▀▀▀ █   █ ▄▀▀▄ █▀▀▄ █▄ ▄█",
		" ▀▀▀▄ █ █ █ █▀▀█ █▄▄▀ █ ▀ █",
		" ▄▄▄▀ ▀▄▀▄▀ █  █ █  █ █   █",
	}
	const logoW = 53

	bridgeStyle := lipgloss.NewStyle().Foreground(colorLogoCyan).Bold(true)
	swarmStyle := lipgloss.NewStyle().Foreground(colorCoordGold).Bold(true)
	lblStyle := lipgloss.NewStyle().Foreground(colorTelemetryLbl)
	sepStr := lipgloss.NewStyle().Foreground(colorBorder).Render(" │ ")

	// 2 airy high-signal columns share remaining width after logo + 2 vertical dividers (2 * 3 = 6 cols).
	rem := w - logoW - 6
	colW := rem / 2
	if colW < 18 {
		colW = 18
	}

	p := m.snap.Progress
	src := nonEmpty(m.snap.Meta.Source, "bridgeswarm")
	shortID := m.snap.Meta.SwarmID
	if len(shortID) > 8 {
		shortID = shortID[:8]
	}

	totalMembers := len(m.snap.Members.Members)
	var fleetPulse string
	if p.Working > 0 {
		fleetPulse = styleWorkingText.Render(fmt.Sprintf("%d working", p.Working)) +
			styleMuted.Render(fmt.Sprintf(" / %d agents", totalMembers))
	} else {
		fleetPulse = styleSub.Render("Idle") +
			styleMuted.Render(fmt.Sprintf("  %d agents", totalMembers))
	}

	// Row 3 under the logo: real-time status + concise elapsed duration (no '·', no 'elapsed' word).
	elapsed := m.formatElapsedShort()
	liveLine := statusBadge
	if stall.Stalled {
		liveLine += "  " + styleStallBadge.Render(fmt.Sprintf("⚠ Stalled %s → @%s", formatStallIdleShort(stall.IdleSeconds), stall.Target))
	} else if elapsed != "" {
		liveLine += "   " + styleMuted.Render(elapsed)
	}

	col1 := [4]string{
		lblStyle.Render("Swarm"),
		styleTitle.Render(truncate(title, colW)),
		styleMuted.Render(truncate(fmt.Sprintf("%s  %s", src, shortID), colW)),
		"",
	}

	stallDetail := ""
	if stall.Stalled {
		stallDetail = styleStallBadge.Render(truncate("⚠ "+string(stall.Kind), colW))
	}

	col2 := [4]string{
		lblStyle.Render("Fleet"),
		fleetPulse,
		styleMuted.Render(truncate(m.summarizeModelsDetailed(), colW)),
		stallDetail,
	}

	padCol := func(s string, width int) string {
		clamped := lipgloss.NewStyle().MaxWidth(width).Render(s)
		cw := lipgloss.Width(clamped)
		if cw < width {
			return clamped + strings.Repeat(" ", width-cw)
		}
		return clamped
	}

	out := make([]string, 4)
	for i := 0; i < 4; i++ {
		var left string
		if i < 3 {
			left = padCol(bridgeStyle.Render(bridgeArt[i])+swarmStyle.Render(swarmArt[i]), logoW)
		} else {
			left = padCol(liveLine, logoW)
		}
		out[i] = left + sepStr + padCol(col1[i], colW) + sepStr + padCol(col2[i], colW)
	}
	return out
}

func (m *Model) currentStallReport() board.StallReport {
	if m.snap == nil || m.replayMode {
		return board.StallReport{}
	}
	now := time.Now()
	if m.nowFn != nil {
		now = m.nowFn()
	}
	return board.AnalyzeStall(m.snap, board.StallOptions{
		IdleThreshold: m.stallIdleThreshold,
		Now:           now,
	})
}

func formatStallIdleShort(idleSeconds int) string {
	if idleSeconds < 60 {
		return fmt.Sprintf("%ds", idleSeconds)
	}
	mins := idleSeconds / 60
	if mins < 60 {
		return fmt.Sprintf("%dm", mins)
	}
	hrs := mins / 60
	remMins := mins % 60
	if remMins == 0 {
		return fmt.Sprintf("%dh", hrs)
	}
	return fmt.Sprintf("%dh%dm", hrs, remMins)
}

func (m *Model) formatElapsedShort() string {
	var start time.Time
	if m.snap != nil {
		for _, ts := range []string{m.snap.Meta.CreatedAt} {
			if t := parseSwarmTime(ts); !t.IsZero() {
				start = t
				break
			}
		}
		if start.IsZero() && len(m.snap.Messages) > 0 {
			start = parseSwarmTime(m.snap.Messages[0].Time)
		}
	}
	if start.IsZero() {
		return ""
	}
	d := time.Since(start)
	if d < 0 {
		d = 0
	}
	hrs := int(d.Hours())
	mins := int(d.Minutes()) % 60
	secs := int(d.Seconds()) % 60
	if hrs > 0 {
		return fmt.Sprintf("%dh %02dm", hrs, mins)
	}
	if mins > 0 {
		return fmt.Sprintf("%dm %02ds", mins, secs)
	}
	return fmt.Sprintf("%ds", secs)
}

func (m *Model) summarizeModelsDetailed() string {
	if m.snap == nil {
		return "-"
	}
	seen := make(map[string]struct{})
	var list []string
	for _, rec := range m.snap.Members.Members {
		if mod := memberModel(rec); mod != "" {
			if _, ok := seen[mod]; !ok {
				seen[mod] = struct{}{}
				list = append(list, mod)
			}
		}
	}
	sort.Strings(list)
	switch len(list) {
	case 0:
		return "-"
	case 1:
		return list[0]
	default:
		short := make([]string, 0, minInt(2, len(list)))
		for _, mod := range list[:minInt(2, len(list))] {
			short = append(short, compactModelToken(mod))
		}
		return fmt.Sprintf("%d models  %s", len(list), strings.Join(short, " + "))
	}
}

func compactModelToken(mod string) string {
	parts := strings.Split(mod, "-")
	if len(parts) >= 2 {
		return parts[0] + "-" + parts[1]
	}
	return mod
}

func parseSwarmTime(s string) time.Time {
	s = strings.TrimSpace(s)
	if s == "" {
		return time.Time{}
	}
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339, swarm.AGYTimeFormat} {
		if layout == swarm.AGYTimeFormat {
			if t, err := time.ParseInLocation(layout, s, time.Local); err == nil {
				return t
			}
		} else if t, err := time.Parse(layout, s); err == nil {
			return t
		}
	}
	return time.Time{}
}

func (m *Model) renderFooter(w int) string {
	var hints string
	switch m.activeTab {
	case TabOverview:
		linkState := "off"
		if m.allLinks {
			linkState = "on"
		}
		hints = fmt.Sprintf("1-5/Tab switch · a all links (%s) · r replay · Space pause · ←/→ step · l live · q quit", linkState)
	case TabTasks:
		mode := "Status"
		if m.tasksByThread {
			mode = "Thread"
		}
		hints = fmt.Sprintf("1-5/Tab switch · s group (%s) · j/k scroll · q quit", mode)
	case TabBoard:
		if m.searchMode {
			hints = fmt.Sprintf("Search: %s_  (Enter apply · Esc clear)", m.searchQuery)
		} else {
			expLabel := "e expand"
			if m.expandAll {
				expLabel = "e collapse"
			}
			hints = fmt.Sprintf("1-5/Tab switch · / search · f from · t to · c clear · %s · j/k/wheel · g/G · q quit", expLabel)
		}
	case TabMembers:
		hints = "1-5/Tab switch · j/k scroll · q quit"
	case TabRaw:
		hints = fmt.Sprintf("1-5/Tab switch · s/[/] file (%s) · x export · o open dir · j/k/wheel · q quit", rawFileNames[m.rawFileIdx])
	}
	divider := lipgloss.NewStyle().Foreground(colorBorder).Render(strings.Repeat("─", w))
	if m.toastText != "" && time.Now().Before(m.toastUntil) {
		return divider + "\n" + styleDoneBadge.Render(truncate(m.toastText, w))
	}
	if m.lastErr != nil {
		hints = fmt.Sprintf("[poll error: %v]  %s", m.lastErr, hints)
	}
	return divider + "\n" + styleFooter.Render(truncate(hints, w))
}

func (m *Model) renderTasksSubBar(w, row int) string {
	m.tasksSubTabHits = m.tasksSubTabHits[:0]
	type item struct {
		action string
		label  string
		active bool
	}
	items := []item{
		{"tasks:status", "Status", !m.tasksByThread},
		{"tasks:thread", "Thread", m.tasksByThread},
	}
	var parts []string
	curX := 0
	for i, it := range items {
		if i > 0 {
			curX++ // 1-space gap
		}
		var rendered string
		if it.active {
			rendered = styleSubTabActive.Render(it.label)
		} else {
			rendered = styleSubTabInactive.Render(it.label)
		}
		iw := lipgloss.Width(rendered)
		m.tasksSubTabHits = append(m.tasksSubTabHits, toolbarHit{
			action: it.action,
			row:    row,
			startX: curX,
			endX:   curX + iw - 1,
		})
		curX += iw
		parts = append(parts, rendered)
	}
	left := strings.Join(parts, " ")

	p := m.snap.Progress
	right := styleSub.Render(fmt.Sprintf("%d%% (%d/%d done)", p.Percent, p.Done, p.Total))
	gap := w - curX - lipgloss.Width(right)
	if gap < 2 {
		gap = 2
	}
	return left + strings.Repeat(" ", gap) + right
}

func (m *Model) renderRawSubBar(w, row int) string {
	m.rawSubTabHits = m.rawSubTabHits[:0]
	var parts []string
	curX := 0
	for i, name := range rawFileNames {
		if i > 0 {
			curX++ // 1-space gap
		}
		var rendered string
		if i == m.rawFileIdx {
			rendered = styleSubTabActive.Render(name)
		} else {
			rendered = styleSubTabInactive.Render(name)
		}
		iw := lipgloss.Width(rendered)
		m.rawSubTabHits = append(m.rawSubTabHits, toolbarHit{
			action: fmt.Sprintf("raw:%d", i),
			row:    row,
			startX: curX,
			endX:   curX + iw - 1,
		})
		curX += iw
		parts = append(parts, rendered)
	}
	left := strings.Join(parts, " ")

	exportLabel := "[↓ Export]"
	openLabel := "[↗ Open Dir]"
	btnStyle := lipgloss.NewStyle().Foreground(colorTabActiveBar).Bold(true)
	rightW := lipgloss.Width(exportLabel) + 2 + lipgloss.Width(openLabel)
	gap := w - curX - rightW
	if gap < 2 {
		gap = 2
	}
	exportStart := curX + gap
	exportEnd := exportStart + lipgloss.Width(exportLabel) - 1
	openStart := exportEnd + 3
	openEnd := openStart + lipgloss.Width(openLabel) - 1

	m.rawSubTabHits = append(m.rawSubTabHits,
		toolbarHit{action: "raw:export", row: row, startX: exportStart, endX: exportEnd},
		toolbarHit{action: "raw:opendir", row: row, startX: openStart, endX: openEnd},
	)

	return left + strings.Repeat(" ", gap) + btnStyle.Render(exportLabel) + "  " + btnStyle.Render(openLabel)
}

func (m *Model) setToast(msg string) {
	m.toastText = msg
	m.toastUntil = time.Now().Add(3 * time.Second)
}

func (m *Model) rawContentForIdx(idx int) string {
	if idx < 0 || idx >= len(rawFileNames) {
		return ""
	}
	if s := m.rawFiles[idx]; strings.TrimSpace(s) != "" {
		return s
	}
	if m.snap == nil {
		return ""
	}
	switch idx {
	case 0:
		b, _ := json.MarshalIndent(m.snap.Members, "", "  ")
		return string(b)
	case 1:
		var buf strings.Builder
		for _, msg := range m.snap.Messages {
			b, _ := json.Marshal(msg)
			buf.Write(b)
			buf.WriteByte('\n')
		}
		return buf.String()
	case 2:
		if m.snap.Plan != nil {
			b, _ := json.MarshalIndent(m.snap.Plan, "", "  ")
			return string(b)
		}
		return "{}\n"
	case 3:
		b, _ := json.MarshalIndent(m.snap.Meta, "", "  ")
		return string(b)
	}
	return ""
}

func (m *Model) triggerRawExport() {
	fname := rawFileNames[m.rawFileIdx]
	shortID := m.target.SwarmID
	if shortID == "" && m.snap != nil {
		shortID = m.snap.Meta.SwarmID
	}
	if len(shortID) > 12 {
		shortID = shortID[:12]
	}
	if shortID == "" {
		shortID = "swarm"
	}
	outName := fmt.Sprintf("bswarm-%s-%s", shortID, fname)
	dir := m.exportDir
	if strings.TrimSpace(dir) == "" {
		if wd, err := os.Getwd(); err == nil {
			dir = wd
		}
	}
	destPath := filepath.Join(dir, outName)
	content := m.rawContentForIdx(m.rawFileIdx)
	fn := m.exportFn
	if fn == nil {
		fn = defaultAtomicWrite
	}
	if err := fn(destPath, content); err != nil {
		m.setToast(fmt.Sprintf("✗ Export failed: %v", err))
		return
	}
	m.setToast(fmt.Sprintf("✓ Exported %s", outName))
}

func (m *Model) triggerOpenDir() {
	dir := m.target.Dir
	if strings.TrimSpace(dir) == "" && m.snap != nil {
		dir = m.snap.Dir
	}
	if strings.TrimSpace(dir) == "" {
		m.setToast("✗ No swarm directory to open")
		return
	}
	fn := m.openDirFn
	if fn == nil {
		fn = defaultOpenDir
	}
	if err := fn(dir); err != nil {
		m.setToast(fmt.Sprintf("✗ Open dir failed: %v", err))
		return
	}
	m.setToast(fmt.Sprintf("✓ Opened %s", dir))
}

func defaultAtomicWrite(destPath, content string) error {
	dir := filepath.Dir(destPath)
	tmp, err := os.CreateTemp(dir, ".bswarm-export-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	if _, err := tmp.WriteString(content); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	return os.Rename(tmpName, destPath)
}

func defaultOpenDir(dir string) error {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", dir)
	case "windows":
		cmd = exec.Command("explorer", dir)
	default:
		cmd = exec.Command("xdg-open", dir)
	}
	return cmd.Start()
}

func (m *Model) renderOverview(w, bodyH int) string {
	// 1. Compact rounded Goal card.
	goalTitle := strings.TrimSpace(m.snap.Members.Title)
	goalLine := fmt.Sprintf("Progress %d%% · %d done · %d working · %d waiting",
		m.snap.Progress.Percent, m.snap.Progress.Done, m.snap.Progress.Working, m.snap.Progress.Waiting)
	if m.snap.Plan != nil && m.snap.Plan.Goal != nil {
		if strings.TrimSpace(m.snap.Plan.Goal.Title) != "" {
			goalTitle = m.snap.Plan.Goal.Title
		}
		if strings.TrimSpace(m.snap.Plan.Goal.Line) != "" {
			goalLine = m.snap.Plan.Goal.Line
		}
	}
	goalHeader := lipgloss.NewStyle().Bold(true).Foreground(colorAccent).Render("GOAL") + "  " +
		styleTitle.Render(truncate(goalTitle, maxInt(20, w-12)))
	goalContent := goalHeader + "\n" + styleSub.Render(truncate(goalLine, maxInt(24, w-6)))
	goalCard := styleGoalCard.Width(w - 2).Render(goalContent)
	goalH := strings.Count(goalCard, "\n") + 1

	// Determine visible messages & active message for Live vs Replay.
	visibleMsgs := m.snap.Messages
	var activeMsg *swarm.BoardMessage
	if len(m.snap.Messages) > 0 {
		if m.replayMode {
			idx := clampInt(m.replayIdx, 0, len(m.snap.Messages)-1)
			visibleMsgs = m.snap.Messages[:idx+1]
			cp := m.snap.Messages[idx]
			activeMsg = &cp
		} else {
			cp := m.snap.Messages[len(m.snap.Messages)-1]
			activeMsg = &cp
		}
	}

	// 3. Bottom 2-line structured Live Handoff Ticker.
	tickerCard := m.renderHandoffTicker(w, activeMsg)
	tickerH := strings.Count(tickerCard, "\n") + 1

	// 2. Middle 360° Omnidirectional Braille Topology Canvas.
	topoH := bodyH - goalH - tickerH
	if topoH < 4 {
		topoH = 4
	}
	topo := RenderTopology(TopologyRenderParams{
		Snapshot:      m.snap,
		Width:         w,
		Height:        topoH,
		AllLinks:      m.allLinks,
		SpinnerFrame:  m.spinnerFrame,
		PulsePhase:    m.pulsePhase,
		ActiveMessage: activeMsg,
		VisibleMsgs:   visibleMsgs,
	})

	return goalCard + "\n" + topo + "\n" + tickerCard
}

func (m *Model) renderHandoffTicker(w int, msg *swarm.BoardMessage) string {
	innerW := maxInt(30, w-6)
	if msg == nil {
		content := styleMuted.Render("LIVE HANDOFF") + "\n" + styleMuted.Render("No board messages yet.")
		return styleTickerCard.Width(w - 2).Render(content)
	}

	senderColor := memberColor(msg.Agent, m.isCoord(msg.Agent))
	senderStr := lipgloss.NewStyle().Bold(true).Foreground(senderColor).Render(msg.Agent)

	targetStr := styleMuted.Render("board")
	if msg.All {
		targetStr = lipgloss.NewStyle().Bold(true).Foreground(colorAccent).Render("@all")
	} else if len(msg.Mentions) > 0 {
		var pills []string
		for _, t := range msg.Mentions {
			tc := memberColor(t, m.isCoord(t))
			pills = append(pills, lipgloss.NewStyle().Bold(true).Foreground(tc).Render("@"+t))
		}
		targetStr = strings.Join(pills, " ")
	}

	doneTag := ""
	if swarm.IsDoneMessage(msg.Text) {
		doneTag = "  " + styleDoneBadge.Render("✓ Done")
	}

	line1 := fmt.Sprintf("%s  %s %s %s%s",
		styleMuted.Render(fmt.Sprintf("#%d", msg.Seq)),
		senderStr,
		styleMuted.Render("→"),
		targetStr,
		doneTag,
	)

	cleanText := strings.Join(strings.Fields(swarm.StripDonePrefix(msg.Text)), " ")
	excerptLines := wrapLines(cleanText, innerW, 2)
	line2 := styleSub.Render(strings.Join(excerptLines, "\n"))

	return styleTickerCard.Width(w - 2).Render(line1 + "\n" + line2)
}

func (m *Model) buildTasksLines(w int) []string {
	p := m.snap.Progress
	bar := progressBar(p.Percent, minInt(32, maxInt(14, w-46)))
	modeLabel := "Status (Running → Waiting → Done)"
	if m.tasksByThread {
		modeLabel = "Thread (plan.threads)"
	}

	var lines []string
	lines = append(lines, fmt.Sprintf("Progress: [%s] %d%%   %s   %s",
		lipgloss.NewStyle().Foreground(colorDone).Render(bar),
		p.Percent,
		styleSub.Render(fmt.Sprintf("done:%d working:%d waiting:%d killed:%d / total:%d", p.Done, p.Working, p.Waiting, p.Killed, p.Total)),
		styleMuted.Render("View: "+modeLabel),
	))
	lines = append(lines, "")

	latestByAgent := latestMessageByAgent(m.snap.Messages)

	if m.tasksByThread && m.snap.Plan != nil && len(m.snap.Plan.Threads) > 0 {
		wsMap := make(map[string]swarm.WorkstreamProgress, len(p.Workstreams))
		for _, ws := range p.Workstreams {
			wsMap[ws.Name] = ws
		}
		for _, th := range m.snap.Plan.Threads {
			lines = append(lines, lipgloss.NewStyle().Bold(true).Foreground(colorAccent).Render("▸ "+nonEmpty(th.Title, th.ID)))
			if strings.TrimSpace(th.Goal) != "" {
				lines = append(lines, "  "+styleMuted.Render(truncate(th.Goal, w-4)))
			}
			for _, taskName := range th.Tasks {
				ws, ok := wsMap[taskName]
				if !ok {
					ws = swarm.WorkstreamProgress{Name: taskName, Status: "queued"}
				}
				lines = append(lines, m.formatTaskRow(ws, latestByAgent[ws.Name], w-2))
			}
			lines = append(lines, "")
		}
	} else {
		// Group by Status: Running -> Waiting -> Done -> Killed
		groups := []struct {
			title string
			match func(swarm.WorkstreamProgress) bool
		}{
			{"RUNNING", func(ws swarm.WorkstreamProgress) bool { return ws.Status == "working" }},
			{"WAITING", func(ws swarm.WorkstreamProgress) bool {
				return ws.Status == "waiting" || ws.Status == "queued" || ws.Status == "stopped"
			}},
			{"DONE", func(ws swarm.WorkstreamProgress) bool { return ws.Status == "done" }},
			{"KILLED", func(ws swarm.WorkstreamProgress) bool { return ws.Status == "killed" }},
		}
		for _, g := range groups {
			var items []swarm.WorkstreamProgress
			for _, ws := range p.Workstreams {
				if g.match(ws) {
					items = append(items, ws)
				}
			}
			if len(items) == 0 {
				continue
			}
			lines = append(lines, styleMuted.Render(fmt.Sprintf("%s (%d)", g.title, len(items))))
			for _, ws := range items {
				lines = append(lines, m.formatTaskRow(ws, latestByAgent[ws.Name], w-2))
			}
			lines = append(lines, "")
		}
		if len(p.Workstreams) == 0 {
			lines = append(lines, styleMuted.Render("  (no worker tasks yet)"))
		}
	}

	return lines
}

func (m *Model) formatTaskRow(ws swarm.WorkstreamProgress, lastMsg *swarm.BoardMessage, maxW int) string {
	var badge string
	switch ws.Status {
	case "working":
		badge = styleWorkingText.Render(spinnerFrames[m.spinnerFrame%len(spinnerFrames)] + " Working")
	case "done":
		badge = styleDoneBadge.Render("✓ Done   ")
	case "killed":
		badge = styleKilledText.Render("× Killed ")
	default:
		badge = styleWaitingText.Render("○ Waiting")
	}

	ac := memberColor(ws.Name, false)
	assignee := lipgloss.NewStyle().Bold(true).Foreground(ac).Render("@" + ws.Name)

	seqStr := ""
	if ws.LastSeq > 0 {
		seqStr = styleMuted.Render(fmt.Sprintf("#%d", ws.LastSeq))
	}

	desc := strings.TrimSpace(ws.Task)
	if desc == "" && lastMsg != nil {
		desc = strings.Join(strings.Fields(swarm.StripDonePrefix(lastMsg.Text)), " ")
	}
	if desc == "" {
		desc = "(no task description)"
	}

	prefix := fmt.Sprintf("  %s  %-18s ", badge, assignee)
	avail := maxW - lipgloss.Width(prefix) - lipgloss.Width(seqStr) - 3
	if avail < 12 {
		avail = 12
	}
	return fmt.Sprintf("%s%s  %s", prefix, styleSub.Render(truncate(desc, avail)), seqStr)
}

func (m *Model) buildBoardLines(w int) []string {
	var lines []string
	m.boardBubbleHits = m.boardBubbleHits[:0]

	queryLower := strings.ToLower(strings.TrimSpace(m.searchQuery))
	bubbleW := minInt(w-4, maxInt(40, int(float64(w)*0.78)))

	shown := 0
	for _, msg := range m.snap.Messages {
		if m.fromFilter != "" && msg.Agent != m.fromFilter {
			continue
		}
		if m.toFilter != "" {
			if m.toFilter == "all" {
				if !msg.All {
					continue
				}
			} else {
				matched := false
				for _, target := range msg.Mentions {
					if target == m.toFilter {
						matched = true
						break
					}
				}
				if !matched {
					continue
				}
			}
		}
		if queryLower != "" {
			hay := strings.ToLower(msg.Agent + " " + msg.Text)
			if !strings.Contains(hay, queryLower) {
				continue
			}
		}
		shown++
		isCoord := m.isCoord(msg.Agent)
		ac := memberColor(msg.Agent, isCoord)
		nameStyled := lipgloss.NewStyle().Bold(true).Foreground(ac).Render(msg.Agent)

		modelTag := ""
		if rec := m.snap.Members.Members[msg.Agent]; rec != nil {
			if mod := memberModel(rec); mod != "" {
				modelTag = " " + styleMuted.Render("· "+mod)
			}
		}

		ts := msg.Time
		if len(ts) >= 19 {
			ts = ts[11:19]
		}
		meta := styleMuted.Render(fmt.Sprintf("#%d %s", msg.Seq, ts))

		header := nameStyled + modelTag + "  " + meta
		expanded := m.isSeqExpanded(msg.Seq)
		bodyText, collapsible := m.formatBoardMessageText(msg, bubbleW-4, expanded)

		var bubble string
		if isCoord {
			bubble = styleCoordBubble.Width(bubbleW).Render(header + "\n" + bodyText)
			pad := maxInt(0, w-lipgloss.Width(bubble))
			bubble = indentBlock(bubble, pad)
		} else {
			bubble = styleWorkerBubble.Width(bubbleW).Render(header + "\n" + bodyText)
		}

		lineStart := len(lines)
		lines = append(lines, strings.Split(bubble, "\n")...)
		lineEnd := len(lines) - 1
		if collapsible {
			m.boardBubbleHits = append(m.boardBubbleHits, boardBubbleHit{
				seq:       msg.Seq,
				lineStart: lineStart,
				lineEnd:   lineEnd,
			})
		}
		lines = append(lines, "")
	}

	if shown == 0 {
		lines = append(lines, styleMuted.Render("  (no matching board messages)"))
	}
	// Trim trailing blank spacer line so the newest message sits cleanly above the footer.
	for len(lines) > 1 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}

	return lines
}

var mentionTokenRe = regexp.MustCompile(`@[a-zA-Z0-9][a-zA-Z0-9_-]*`)

const (
	boardCollapseLines = 5
	boardCollapseChars = 420
)

func (m *Model) formatBoardMessageText(msg swarm.BoardMessage, maxW int, expanded bool) (string, bool) {
	text := strings.TrimSpace(msg.Text)
	var prefixParts []string
	if swarm.IsDoneMessage(text) {
		prefixParts = append(prefixParts, styleDoneBadge.Render("✓ Done"))
		text = swarm.StripDonePrefix(text)
	}

	// Highlight @mentions with each member's color.
	styled := mentionTokenRe.ReplaceAllStringFunc(text, func(tok string) string {
		name := strings.TrimPrefix(tok, "@")
		if strings.EqualFold(name, "all") {
			return lipgloss.NewStyle().Bold(true).Foreground(colorAccent).Render(tok)
		}
		if _, ok := m.snap.Members.Members[name]; ok {
			c := memberColor(name, m.isCoord(name))
			return lipgloss.NewStyle().Bold(true).Foreground(c).Render(tok)
		}
		return tok
	})

	fullText := strings.Join(strings.Fields(styled), " ")
	if len(prefixParts) > 0 {
		fullText = strings.Join(prefixParts, " ") + " " + fullText
	}

	allLines := wrapLines(fullText, maxW, 200)
	collapsible := len(allLines) > boardCollapseLines || len([]rune(text)) > boardCollapseChars

	if collapsible && !expanded {
		shown := allLines
		if len(shown) > boardCollapseLines {
			shown = append([]string{}, allLines[:boardCollapseLines]...)
			shown[boardCollapseLines-1] = truncate(shown[boardCollapseLines-1], maxInt(10, maxW-2)) + " …"
		}
		toggle := lipgloss.NewStyle().Foreground(colorAccent).Bold(true).Render("▸ Show more")
		return strings.Join(append(shown, toggle), "\n"), true
	}

	if collapsible && expanded {
		toggle := lipgloss.NewStyle().Foreground(colorAccent).Bold(true).Render("▾ Show less")
		return strings.Join(append(allLines, toggle), "\n"), true
	}

	return strings.Join(allLines, "\n"), false
}

func (m *Model) buildMembersLines(w int) []string {
	latestByAgent := latestMessageByAgent(m.snap.Messages)
	doneByAgent := make(map[string]bool)
	for _, msg := range m.snap.Messages {
		if swarm.IsDoneMessage(msg.Text) {
			doneByAgent[msg.Agent] = true
		}
	}

	var coordName string
	var coordRec *swarm.MemberRecord
	var activeNames, standingByNames []string

	for name, rec := range m.snap.Members.Members {
		if rec == nil {
			continue
		}
		if rec.Role == swarm.RoleCoordinator || name == "coordinator" {
			coordName = name
			coordRec = rec
			continue
		}
		st := resolveTopoStatus(rec, doneByAgent[name], false)
		if st == "working" {
			activeNames = append(activeNames, name)
		} else {
			standingByNames = append(standingByNames, name)
		}
	}
	sort.Strings(activeNames)
	sort.Strings(standingByNames)

	var lines []string
	// Coordinator root of the vertical box-drawing tree.
	if coordName == "" {
		coordName = "coordinator"
	}
	coordTitle := lipgloss.NewStyle().Bold(true).Foreground(colorCoordGold).Render("◆ " + coordName)
	coordMod := ""
	if mod := memberModel(coordRec); mod != "" {
		coordMod = "  " + styleMuted.Render(mod)
	}
	lines = append(lines, coordTitle+coordMod)

	renderGroup := func(label string, names []string) {
		if len(names) == 0 {
			return
		}
		lines = append(lines, "│")
		lines = append(lines, "├─ "+styleMuted.Render(fmt.Sprintf("%s (%d)", label, len(names))))
		for i, name := range names {
			rec := m.snap.Members.Members[name]
			branch := "│  ├─ "
			cont := "│  │  "
			if i == len(names)-1 {
				branch = "│  └─ "
				cont = "│     "
			}
			st := resolveTopoStatus(rec, doneByAgent[name], false)
			var stStr string
			switch st {
			case "working":
				stStr = styleWorkingText.Render(spinnerFrames[m.spinnerFrame%len(spinnerFrames)] + " Working")
			case "done":
				stStr = styleDoneBadge.Render("✓ Done")
			case "killed":
				stStr = styleKilledText.Render("× Killed")
			default:
				stStr = styleWaitingText.Render("○ Waiting")
			}

			ac := memberColor(name, false)
			nameStr := lipgloss.NewStyle().Bold(true).Foreground(ac).Render(name)
			modStr := ""
			if mod := memberModel(rec); mod != "" {
				modStr = "  " + styleMuted.Render(mod)
			}
			lastMsg := latestByAgent[name]
			seqStr := ""
			if lastMsg != nil {
				seqStr = "  " + styleMuted.Render(fmt.Sprintf("#%d", lastMsg.Seq))
			}

			lines = append(lines, branch+nameStr+"  "+stStr+modStr+seqStr)

			task := ""
			if m.snap.Plan != nil && m.snap.Plan.Tasks != nil {
				task = strings.TrimSpace(m.snap.Plan.Tasks[name])
			}
			if task != "" {
				lines = append(lines, cont+styleSub.Render("Task: "+truncate(task, maxInt(20, w-14))))
			}
			if rec != nil && strings.TrimSpace(rec.Activity) != "" && st == "working" {
				lines = append(lines, cont+styleWorkingText.Render("Now: "+truncate(rec.Activity, maxInt(20, w-14))))
			} else if lastMsg != nil {
				excerpt := strings.Join(strings.Fields(swarm.StripDonePrefix(lastMsg.Text)), " ")
				lines = append(lines, cont+styleMuted.Render(truncate(excerpt, maxInt(20, w-10))))
			}
		}
	}

	renderGroup("ACTIVE", activeNames)
	renderGroup("STANDING BY", standingByNames)

	if len(activeNames) == 0 && len(standingByNames) == 0 {
		lines = append(lines, "└─ "+styleMuted.Render("(no workers yet)"))
	}

	return lines
}

func (m *Model) buildRawLines(w int) []string {
	content := m.rawContentForIdx(m.rawFileIdx)
	if strings.TrimSpace(content) == "" {
		return []string{styleMuted.Render("  (file empty or not present)")}
	}
	var lines []string
	for _, rawLine := range strings.Split(strings.TrimRight(content, "\n"), "\n") {
		lines = append(lines, tintJSONLine(truncate(rawLine, maxInt(30, w-2))))
	}
	return lines
}

var jsonKeyRe = regexp.MustCompile(`"([^"]+)"\s*:`)

func tintJSONLine(line string) string {
	return jsonKeyRe.ReplaceAllStringFunc(line, func(tok string) string {
		colonIdx := strings.LastIndex(tok, ":")
		key := tok[:colonIdx]
		return lipgloss.NewStyle().Foreground(colorJSONKey).Render(key) + ":"
	})
}

func (m *Model) isCoord(agent string) bool {
	if strings.EqualFold(agent, "coordinator") {
		return true
	}
	if m.snap != nil {
		if rec := m.snap.Members.Members[agent]; rec != nil && rec.Role == swarm.RoleCoordinator {
			return true
		}
	}
	return false
}

func readRawFiles(dir string) [4]string {
	var out [4]string
	if strings.TrimSpace(dir) == "" {
		return out
	}
	for i, name := range rawFileNames {
		b, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			continue
		}
		if strings.HasSuffix(name, ".json") {
			var parsed any
			if json.Unmarshal(b, &parsed) == nil {
				if pretty, err := json.MarshalIndent(parsed, "", "  "); err == nil {
					out[i] = string(pretty)
					continue
				}
			}
		}
		out[i] = string(b)
	}
	return out
}

func latestMessageByAgent(msgs []swarm.BoardMessage) map[string]*swarm.BoardMessage {
	out := make(map[string]*swarm.BoardMessage)
	for i := range msgs {
		cp := msgs[i]
		out[cp.Agent] = &cp
	}
	return out
}

func fitExactHeight(s string, height int) string {
	if height < 1 {
		height = 1
	}
	lines := strings.Split(s, "\n")
	if len(lines) > height {
		lines = lines[:height]
	}
	for len(lines) < height {
		lines = append(lines, "")
	}
	return strings.Join(lines, "\n")
}

func viewportSlice(lines []string, scrollY, height int) string {
	if height < 1 {
		height = 1
	}
	maxScroll := len(lines) - height
	if maxScroll < 0 {
		maxScroll = 0
	}
	if scrollY > maxScroll {
		scrollY = maxScroll
	}
	if scrollY < 0 {
		scrollY = 0
	}
	end := scrollY + height
	if end > len(lines) {
		end = len(lines)
	}
	visible := append([]string{}, lines[scrollY:end]...)
	for len(visible) < height {
		visible = append(visible, "")
	}
	return strings.Join(visible, "\n")
}

func indentBlock(s string, spaces int) string {
	if spaces <= 0 {
		return s
	}
	pad := strings.Repeat(" ", spaces)
	parts := strings.Split(s, "\n")
	for i := range parts {
		parts[i] = pad + parts[i]
	}
	return strings.Join(parts, "\n")
}

func wrapLines(s string, width, maxLines int) []string {
	if width < 10 {
		width = 10
	}
	if maxLines < 1 {
		maxLines = 1
	}
	words := strings.Fields(s)
	if len(words) == 0 {
		return []string{""}
	}
	var out []string
	cur := ""
	for _, w := range words {
		if cur == "" {
			cur = w
			continue
		}
		if lipgloss.Width(cur)+1+lipgloss.Width(w) <= width {
			cur += " " + w
		} else {
			out = append(out, cur)
			if len(out) >= maxLines {
				out[maxLines-1] = truncate(out[maxLines-1]+" …", width)
				return out
			}
			cur = w
		}
	}
	if cur != "" {
		out = append(out, truncate(cur, width))
	}
	if len(out) > maxLines {
		out = out[:maxLines]
	}
	return out
}

func progressBar(percent, width int) string {
	if percent < 0 {
		percent = 0
	}
	if percent > 100 {
		percent = 100
	}
	filled := (percent * width) / 100
	return strings.Repeat("█", filled) + strings.Repeat("░", width-filled)
}

func nonEmpty(s, fallback string) string {
	if strings.TrimSpace(s) == "" {
		return fallback
	}
	return s
}

func truncate(s string, max int) string {
	runes := []rune(s)
	if len(runes) <= max {
		return s
	}
	if max <= 1 {
		return string(runes[:max])
	}
	return string(runes[:max-1]) + "…"
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
