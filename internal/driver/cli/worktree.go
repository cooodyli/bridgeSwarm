package cli

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
)

var unsafeNameRe = regexp.MustCompile(`[^a-zA-Z0-9._-]+`)

// WorktreeInfo describes a git worktree created for an isolated worker.
type WorktreeInfo struct {
	RepoDir string
	Path    string
	Branch  string
}

// CreateWorktree creates an isolated git worktree and branch for a worker under
// <worktreeBase>/<swarmID>/<workerName>.
func CreateWorktree(ctx context.Context, repoDir, worktreeBase, swarmID, workerName, branchOverride string) (WorktreeInfo, error) {
	if strings.TrimSpace(repoDir) == "" {
		return WorktreeInfo{}, fmt.Errorf("worktree: repoDir is required")
	}
	absRepo, err := filepath.Abs(repoDir)
	if err != nil {
		return WorktreeInfo{}, fmt.Errorf("worktree: resolve repoDir: %w", err)
	}

	safeSwarm := sanitizeSegment(swarmID)
	if safeSwarm == "" {
		safeSwarm = "default"
	}
	safeWorker := sanitizeSegment(workerName)
	if safeWorker == "" {
		return WorktreeInfo{}, fmt.Errorf("worktree: invalid worker name %q", workerName)
	}

	if strings.TrimSpace(worktreeBase) == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return WorktreeInfo{}, fmt.Errorf("worktree: user home: %w", err)
		}
		worktreeBase = filepath.Join(home, ".bridgeswarm", "worktrees")
	}

	wtPath := filepath.Join(worktreeBase, safeSwarm, safeWorker)
	if err := os.MkdirAll(filepath.Dir(wtPath), 0o755); err != nil {
		return WorktreeInfo{}, fmt.Errorf("worktree: mkdir parent: %w", err)
	}

	branch := strings.TrimSpace(branchOverride)
	if branch == "" {
		branch = fmt.Sprintf("bswarm/%s/%s", safeSwarm, safeWorker)
	}

	// If the worktree path already exists and is a valid git worktree, reuse it.
	if _, err := os.Stat(filepath.Join(wtPath, ".git")); err == nil {
		return WorktreeInfo{
			RepoDir: absRepo,
			Path:    wtPath,
			Branch:  branch,
		}, nil
	}

	// Try creating a new branch first; if the branch already exists, attach to it.
	cmd := exec.CommandContext(ctx, "git", "-C", absRepo, "worktree", "add", "-b", branch, wtPath, "HEAD")
	if out, err := cmd.CombinedOutput(); err != nil {
		retry := exec.CommandContext(ctx, "git", "-C", absRepo, "worktree", "add", wtPath, branch)
		if out2, err2 := retry.CombinedOutput(); err2 != nil {
			return WorktreeInfo{}, fmt.Errorf("worktree add failed: %w (%s; fallback: %s)", err, strings.TrimSpace(string(out)), strings.TrimSpace(string(out2)))
		}
	}

	return WorktreeInfo{
		RepoDir: absRepo,
		Path:    wtPath,
		Branch:  branch,
	}, nil
}

// RemoveWorktree removes a git worktree and optionally deletes its branch.
func RemoveWorktree(ctx context.Context, repoDir, wtPath, branch string, deleteBranch bool) error {
	wtPath = strings.TrimSpace(wtPath)
	switch strings.ToLower(wtPath) {
	case "", "inherit", "share", "branch", "worktree":
		return nil
	}
	if _, err := os.Stat(wtPath); os.IsNotExist(err) {
		return nil
	}

	var firstErr error
	if strings.TrimSpace(repoDir) != "" {
		cmd := exec.CommandContext(ctx, "git", "-C", repoDir, "worktree", "remove", "--force", wtPath)
		if out, err := cmd.CombinedOutput(); err != nil {
			firstErr = fmt.Errorf("git worktree remove: %w (%s)", err, strings.TrimSpace(string(out)))
		}
		// Prune stale metadata.
		_ = exec.CommandContext(ctx, "git", "-C", repoDir, "worktree", "prune").Run()
	}

	// Ensure directory is cleaned up even if git worktree remove couldn't find it.
	if _, err := os.Stat(wtPath); err == nil {
		if rmErr := os.RemoveAll(wtPath); rmErr != nil && firstErr == nil {
			firstErr = rmErr
		}
	}

	if deleteBranch && strings.TrimSpace(repoDir) != "" && strings.TrimSpace(branch) != "" {
		_ = exec.CommandContext(ctx, "git", "-C", repoDir, "branch", "-D", branch).Run()
	}

	return firstErr
}

func sanitizeSegment(s string) string {
	s = strings.TrimSpace(s)
	s = unsafeNameRe.ReplaceAllString(s, "-")
	s = strings.Trim(s, "-.")
	return s
}
