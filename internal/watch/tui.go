package watch

import (
	"context"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"
	"time"

	"bridgeswarm/internal/swarm"
)

// LiveStatusFunc optionally enriches a member's status and activity using an external
// runtime reader (such as T3's read-only SQLite state reader).
type LiveStatusFunc func(ctx context.Context, threadID string) (status string, activity string, ok bool)

// Options configures the terminal watcher (`bswarm watch <swarmId>`).
type Options struct {
	DataRoot   string
	SwarmID    string
	Interval   time.Duration
	Limit      int
	Once       bool
	Out        io.Writer
	LiveStatus LiveStatusFunc
}

// Run polls the swarm store and renders a live terminal dashboard until ctx is cancelled
// (or once when opts.Once is true).
func Run(ctx context.Context, opts Options) error {
	if strings.TrimSpace(opts.SwarmID) == "" {
		return fmt.Errorf("watch: swarm ID is required")
	}
	if opts.Interval <= 0 {
		opts.Interval = time.Second
	}
	if opts.Limit <= 0 {
		opts.Limit = 15
	}
	if opts.Out == nil {
		opts.Out = os.Stdout
	}
	dataRoot := opts.DataRoot
	if strings.TrimSpace(dataRoot) == "" {
		dataRoot = swarm.DefaultDataRoot()
	}

	store := swarm.NewStore(dataRoot, opts.SwarmID)

	render := func() error {
		snap, err := store.Snapshot()
		if err != nil {
			return err
		}
		if !opts.Once {
			_, _ = io.WriteString(opts.Out, "\033[2J\033[H")
		}
		RenderSnapshot(ctx, opts.Out, snap, opts.Limit, opts.LiveStatus)
		return nil
	}

	if err := render(); err != nil {
		return err
	}
	if opts.Once {
		return nil
	}

	ticker := time.NewTicker(opts.Interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
			if err := render(); err != nil {
				fmt.Fprintf(opts.Out, "\n[watch error] %v\n", err)
			}
		}
	}
}

// RenderSnapshot writes a formatted terminal view of a swarm snapshot to w.
func RenderSnapshot(ctx context.Context, w io.Writer, snap *swarm.SwarmSnapshot, msgLimit int, liveStatus LiveStatusFunc) {
	if snap == nil {
		fmt.Fprintln(w, "(no swarm data)")
		return
	}
	if msgLimit <= 0 {
		msgLimit = 15
	}

	title := snap.Members.Title
	if strings.TrimSpace(title) == "" {
		title = snap.Meta.SwarmID
	}

	p := snap.Progress
	bar := progressBar(p.Percent, 20)

	fmt.Fprintf(w, "bridgeSwarm  %s\n", title)
	fmt.Fprintf(w, "Swarm: %s   Driver: %s   Head: #%d   Updated: %s\n",
		nonEmpty(snap.Meta.SwarmID, "unknown"),
		nonEmpty(snap.Meta.Driver, "t3"),
		snap.Head,
		time.Now().Format("15:04:05"),
	)
	fmt.Fprintf(w, "Progress: [%s] %d%%  (done:%d working:%d waiting:%d stopped:%d killed:%d / total:%d)\n",
		bar, p.Percent, p.Done, p.Working, p.Waiting, p.Stopped, p.Killed, p.Total,
	)
	if snap.Plan != nil && snap.Plan.Goal != nil && strings.TrimSpace(snap.Plan.Goal.Title) != "" {
		fmt.Fprintf(w, "Goal: %s\n", snap.Plan.Goal.Title)
	}

	fmt.Fprintln(w, strings.Repeat("─", 84))
	fmt.Fprintf(w, "%-16s %-11s %-10s %-18s %s\n", "MEMBER", "ROLE", "STATUS", "MODEL", "ACTIVITY")

	names := make([]string, 0, len(snap.Members.Members))
	for name := range snap.Members.Members {
		names = append(names, name)
	}
	sort.Slice(names, func(i, j int) bool {
		ri := snap.Members.Members[names[i]].Role
		rj := snap.Members.Members[names[j]].Role
		if ri == swarm.RoleCoordinator && rj != swarm.RoleCoordinator {
			return true
		}
		if rj == swarm.RoleCoordinator && ri != swarm.RoleCoordinator {
			return false
		}
		return names[i] < names[j]
	})

	for _, name := range names {
		m := snap.Members.Members[name]
		if m == nil {
			continue
		}
		status := m.EffectiveStatus()
		activity := m.Activity
		if liveStatus != nil && !m.Killed {
			if tid := m.EffectiveThreadID(); tid != "" {
				if st, act, ok := liveStatus(ctx, tid); ok {
					if st != "" {
						status = st
					}
					if act != "" {
						activity = act
					}
				}
			}
		}
		model := m.AppliedModel
		if model == "" {
			model = m.Model
		}
		if model == "" {
			model = m.DesiredModel
		}
		fmt.Fprintf(w, "%-16s %-11s %-10s %-18s %s\n",
			truncate(name, 16),
			truncate(nonEmpty(m.Role, swarm.RoleWorker), 11),
			statusBadge(status),
			truncate(nonEmpty(model, "-"), 18),
			truncate(nonEmpty(activity, "-"), 36),
		)
	}

	fmt.Fprintln(w, strings.Repeat("─", 84))
	fmt.Fprintf(w, "BOARD (latest %d of %d)\n", minInt(msgLimit, len(snap.Messages)), len(snap.Messages))

	start := 0
	if len(snap.Messages) > msgLimit {
		start = len(snap.Messages) - msgLimit
	}
	if len(snap.Messages) == 0 {
		fmt.Fprintln(w, "  (no messages yet)")
	}
	for _, msg := range snap.Messages[start:] {
		ts := msg.Time
		if len(ts) >= 19 {
			ts = ts[11:19]
		}
		snippet := strings.Join(strings.Fields(msg.Text), " ")
		fmt.Fprintf(w, "  #%-3d %s %-12s %s\n", msg.Seq, ts, truncate(msg.Agent, 12), truncate(snippet, 56))
	}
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

func statusBadge(status string) string {
	switch status {
	case "working":
		return "● working"
	case "waiting":
		return "○ waiting"
	case "killed":
		return "× killed"
	case "stopped":
		return "■ stopped"
	default:
		return truncate(status, 10)
	}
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
