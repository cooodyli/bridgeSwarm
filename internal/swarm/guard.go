package swarm

import (
	"bytes"
	"context"
	"fmt"
	"os/exec"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

// DefaultLoopThreshold is the default number of consecutive alternating @mention turns
// between a pair of non-coordinator members before auto-escalating to @coordinator.
const DefaultLoopThreshold = 5

const gitCheckTimeout = 3 * time.Second

// LoopDetection describes the outcome of ping-pong loop detection on a board post.
type LoopDetection struct {
	Detected bool      `json:"detected"`
	Pair     [2]string `json:"pair,omitempty"`
	Turns    int       `json:"turns,omitempty"`
	StartSeq int       `json:"start_seq,omitempty"`
	EndSeq   int       `json:"end_seq,omitempty"`
	Reason   string    `json:"reason,omitempty"`
}

func normalizeRelPath(p string) string {
	p = strings.TrimSpace(p)
	p = filepath.ToSlash(p)
	for strings.HasPrefix(p, "./") {
		p = strings.TrimPrefix(p, "./")
	}
	return strings.TrimPrefix(p, "/")
}

// MatchOwnedPath reports whether filePath falls within an owned path rule.
// Supported patterns:
//   - Directory prefixes with or without trailing slash (e.g. "internal/swarm/", "internal/swarm")
//   - Recursive globs ending in "/**" (e.g. "internal/swarm/**")
//   - Exact file paths (e.g. "internal/driver/driver.go")
//   - Shell-style glob patterns (e.g. "*.go", "internal/mcp/*", "internal/mcp/*.go")
func MatchOwnedPath(filePath, pattern string) bool {
	f := normalizeRelPath(filePath)
	raw := strings.TrimSpace(filepath.ToSlash(pattern))
	for strings.HasPrefix(raw, "./") {
		raw = strings.TrimPrefix(raw, "./")
	}
	raw = strings.TrimPrefix(raw, "/")
	if f == "" || raw == "" {
		return false
	}

	// Trailing slash means directory prefix.
	if strings.HasSuffix(raw, "/") {
		return strings.HasPrefix(f, raw) || f+"/" == raw
	}

	// Recursive /** suffix means directory prefix.
	if strings.HasSuffix(raw, "/**") {
		prefix := strings.TrimSuffix(raw, "/**")
		if prefix == "" {
			return true
		}
		return f == prefix || strings.HasPrefix(f, prefix+"/")
	}

	// Exact match or directory prefix (when pattern has no glob metacharacters).
	if !strings.ContainsAny(raw, "*?[") {
		return f == raw || strings.HasPrefix(f, raw+"/")
	}

	// Glob pattern match against full relative path.
	if ok, err := path.Match(raw, f); err == nil && ok {
		return true
	}

	// Basename glob (e.g. "*.go") matches files at any depth.
	if !strings.Contains(raw, "/") {
		if ok, err := path.Match(raw, path.Base(f)); err == nil && ok {
			return true
		}
	}

	return false
}

// FilterOutOfScopePaths returns the sorted, deduplicated subset of changedFiles
// that do not match any pattern in ownedPaths.
func FilterOutOfScopePaths(changedFiles, ownedPaths []string) []string {
	if len(changedFiles) == 0 || len(ownedPaths) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(changedFiles))
	var out []string
	for _, raw := range changedFiles {
		f := normalizeRelPath(raw)
		if f == "" {
			continue
		}
		if _, dup := seen[f]; dup {
			continue
		}
		seen[f] = struct{}{}

		matched := false
		for _, pat := range ownedPaths {
			if MatchOwnedPath(f, pat) {
				matched = true
				break
			}
		}
		if !matched {
			out = append(out, f)
		}
	}
	sort.Strings(out)
	return out
}

// CheckWorkspaceOwnership runs a lightweight git check in workdir against ownedPaths
// and returns any modified/untracked files outside ownedPaths.
// It fails open (returns nil) if workdir is empty, not a git repo, or git fails.
func CheckWorkspaceOwnership(workdir string, ownedPaths []string) []string {
	workdir = strings.TrimSpace(workdir)
	if workdir == "" || len(ownedPaths) == 0 {
		return nil
	}

	ctx, cancel := context.WithTimeout(context.Background(), gitCheckTimeout)
	defer cancel()

	// Verify workdir is inside a git work tree; fail open silently otherwise.
	if out, err := runGit(ctx, workdir, "rev-parse", "--is-inside-work-tree"); err != nil || strings.TrimSpace(out) != "true" {
		return nil
	}

	var changed []string

	// 1. Working tree + index changes (including untracked files).
	if statusOut, err := runGit(ctx, workdir, "status", "--porcelain", "-uall"); err == nil {
		changed = append(changed, parseGitPorcelain(statusOut)...)
	}

	// 2. Diff against HEAD if HEAD exists (ignores error on unborn HEAD).
	if diffOut, err := runGit(ctx, workdir, "diff", "--name-only", "HEAD"); err == nil {
		for _, line := range strings.Split(diffOut, "\n") {
			if trimmed := strings.TrimSpace(line); trimmed != "" {
				changed = append(changed, unquoteGitPath(trimmed))
			}
		}
	}

	return FilterOutOfScopePaths(changed, ownedPaths)
}

func runGit(ctx context.Context, dir string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = dir
	var stdout bytes.Buffer
	cmd.Stdout = &stdout
	if err := cmd.Run(); err != nil {
		return "", err
	}
	return stdout.String(), nil
}

func parseGitPorcelain(output string) []string {
	var files []string
	for _, line := range strings.Split(output, "\n") {
		if len(line) < 4 {
			continue
		}
		// Porcelain v1 format: XY <path> (or XY <orig> -> <new> for renames/copies).
		rest := strings.TrimSpace(line[3:])
		if rest == "" {
			continue
		}
		if idx := strings.Index(rest, " -> "); idx >= 0 {
			oldP := unquoteGitPath(strings.TrimSpace(rest[:idx]))
			newP := unquoteGitPath(strings.TrimSpace(rest[idx+4:]))
			if oldP != "" {
				files = append(files, oldP)
			}
			if newP != "" {
				files = append(files, newP)
			}
			continue
		}
		files = append(files, unquoteGitPath(rest))
	}
	return files
}

func unquoteGitPath(p string) string {
	if len(p) >= 2 && p[0] == '"' && p[len(p)-1] == '"' {
		if u, err := strconv.Unquote(p); err == nil {
			return u
		}
	}
	return p
}

// FormatOwnershipNote builds a concise, non-blocking note for wake targets
// when a member's [done] post has out-of-scope workspace modifications.
func FormatOwnershipNote(agent string, outOfScope []string) string {
	if len(outOfScope) == 0 {
		return ""
	}
	const maxShow = 5
	shown := outOfScope
	extra := 0
	if len(shown) > maxShow {
		extra = len(shown) - maxShow
		shown = shown[:maxShow]
	}
	list := strings.Join(shown, ", ")
	if extra > 0 {
		list = fmt.Sprintf("%s (+%d more)", list, extra)
	}
	return fmt.Sprintf("[ownership-note] %s modified files outside owned_paths: %s", agent, list)
}

func msgMentionsTarget(m BoardMessage, target string) bool {
	if m.All {
		return false
	}
	for _, mention := range m.Mentions {
		if strings.EqualFold(mention, target) {
			return true
		}
	}
	return matchesName(strings.ToLower(m.Text), strings.ToLower(target))
}

func msgMentionsAny(m BoardMessage, targets ...string) bool {
	if m.All {
		return true
	}
	for _, t := range targets {
		if msgMentionsTarget(m, t) {
			return true
		}
	}
	return false
}

// DetectPingPongLoop detects genuine unproductive alternating @mention ping-pong loops
// between a pair of non-coordinator members (A <-> B for >= threshold consecutive turns).
// It ignores control messages, coordinator messages, @all broadcasts, unrelated peers,
// and [done] completion handoffs to a new peer.
// If coordinator intervened between A and B, the consecutive streak resets at that intervention.
func DetectPingPongLoop(msgs []BoardMessage, latest BoardMessage, threshold int) LoopDetection {
	if threshold <= 0 {
		threshold = DefaultLoopThreshold
	}
	if latest.Control != nil || latest.All {
		return LoopDetection{}
	}
	sender := strings.TrimSpace(latest.Agent)
	if sender == "" || strings.EqualFold(sender, RoleCoordinator) {
		return LoopDetection{}
	}

	// Build candidate non-coordinator, non-self peers mentioned by latest.
	mentions := latest.Mentions
	if len(mentions) == 0 {
		nameSet := make(map[string]struct{}, len(msgs))
		var names []string
		for _, m := range msgs {
			if m.Agent != "" {
				if _, ok := nameSet[m.Agent]; !ok {
					nameSet[m.Agent] = struct{}{}
					names = append(names, m.Agent)
				}
			}
		}
		var all bool
		mentions, all = ParseMentions(latest.Text, names)
		if all {
			return LoopDetection{}
		}
	}
	var candidates []string
	seen := make(map[string]struct{})
	for _, target := range mentions {
		t := strings.TrimSpace(target)
		if t == "" || strings.EqualFold(t, sender) || strings.EqualFold(t, RoleCoordinator) {
			continue
		}
		key := strings.ToLower(t)
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		candidates = append(candidates, t)
	}
	if len(candidates) == 0 {
		return LoopDetection{}
	}

	// Build history slice ending with latest (avoiding duplication if latest is already in msgs).
	history := msgs
	if len(history) == 0 || history[len(history)-1].Seq != latest.Seq {
		history = make([]BoardMessage, len(msgs)+1)
		copy(history, msgs)
		history[len(msgs)] = latest
	}

	for _, peer := range candidates {
		expectedSender := sender
		expectedTarget := peer
		turns := 0
		startSeq := latest.Seq
		endSeq := latest.Seq

		for i := len(history) - 1; i >= 0; i-- {
			m := history[i]
			if m.Control != nil {
				continue
			}
			// If coordinator stepped in addressing either member (or @all), reset the streak.
			if strings.EqualFold(m.Agent, RoleCoordinator) {
				if msgMentionsAny(m, sender, peer) {
					break
				}
				continue
			}
			// Ignore messages from unrelated workers on other workstreams.
			if !strings.EqualFold(m.Agent, sender) && !strings.EqualFold(m.Agent, peer) {
				continue
			}

			if strings.EqualFold(m.Agent, expectedSender) && msgMentionsTarget(m, expectedTarget) {
				turns++
				startSeq = m.Seq
				expectedSender, expectedTarget = expectedTarget, expectedSender
			} else {
				break
			}
		}

		if turns >= threshold {
			pair := [2]string{sender, peer}
			if pair[0] > pair[1] {
				pair[0], pair[1] = pair[1], pair[0]
			}
			return LoopDetection{
				Detected: true,
				Pair:     pair,
				Turns:    turns,
				StartSeq: startSeq,
				EndSeq:   endSeq,
				Reason: fmt.Sprintf("ping-pong loop between %s and %s (%d alternating turns, #%d..#%d)",
					pair[0], pair[1], turns, startSeq, endSeq),
			}
		}
	}

	return LoopDetection{}
}

// FormatLoopHint formats the non-blocking escalation hint appended to coordinator's wake message.
func FormatLoopHint(det LoopDetection) string {
	if !det.Detected {
		return ""
	}
	return fmt.Sprintf("[loop-hint] %s — consider arbitrating or re-routing", det.Reason)
}
