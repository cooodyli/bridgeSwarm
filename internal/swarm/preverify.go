package swarm

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"runtime"
	"strings"
	"time"
)

const (
	// DefaultPreVerifyTimeout is the default timeout for pre_verify_cmd execution.
	DefaultPreVerifyTimeout = 90 * time.Second
	// DefaultPreVerifyTailLines is the max number of trailing output lines kept.
	DefaultPreVerifyTailLines = 40
)

// PreVerifyResult captures the outcome of running a member's deterministic pre_verify_cmd.
type PreVerifyResult struct {
	Command    string `json:"command"`
	ExitCode   int    `json:"exit_code"`
	DurationMs int64  `json:"duration_ms"`
	OutputTail string `json:"output_tail,omitempty"`
	DiffStat   string `json:"diff_stat,omitempty"`
	TimedOut   bool   `json:"timed_out,omitempty"`
	Err        string `json:"err,omitempty"`
}

// RunPreVerify executes cmdStr in workdir with a bounded timeout, captures the trailing
// output lines and optional `git diff --stat`, and always fails open (never returns an error).
func RunPreVerify(ctx context.Context, workdir, cmdStr string, timeout time.Duration) PreVerifyResult {
	cmdStr = strings.TrimSpace(cmdStr)
	if cmdStr == "" {
		return PreVerifyResult{}
	}
	if timeout <= 0 {
		timeout = DefaultPreVerifyTimeout
	}
	if ctx == nil {
		ctx = context.Background()
	}

	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	var cmd *exec.Cmd
	if runtime.GOOS == "windows" {
		cmd = exec.CommandContext(runCtx, "cmd", "/C", cmdStr)
	} else {
		cmd = exec.CommandContext(runCtx, "sh", "-c", cmdStr)
	}
	if wd := strings.TrimSpace(workdir); wd != "" {
		cmd.Dir = wd
	}

	var combined bytes.Buffer
	cmd.Stdout = &combined
	cmd.Stderr = &combined

	start := time.Now()
	err := cmd.Run()
	elapsed := time.Since(start)

	res := PreVerifyResult{
		Command:    cmdStr,
		DurationMs: elapsed.Milliseconds(),
		OutputTail: tailLines(combined.String(), DefaultPreVerifyTailLines),
	}

	if err != nil {
		if errors.Is(runCtx.Err(), context.DeadlineExceeded) {
			res.TimedOut = true
			res.ExitCode = -1
			res.Err = "command timed out"
		} else {
			var exitErr *exec.ExitError
			if errors.As(err, &exitErr) {
				res.ExitCode = exitErr.ExitCode()
			} else {
				res.ExitCode = -1
			}
			res.Err = err.Error()
		}
	}

	if wd := strings.TrimSpace(workdir); wd != "" {
		gitCtx, gitCancel := context.WithTimeout(context.Background(), gitCheckTimeout)
		defer gitCancel()
		if statOut, gitErr := runGit(gitCtx, wd, "diff", "--stat"); gitErr == nil {
			res.DiffStat = strings.TrimSpace(statOut)
		}
	}

	return res
}

func tailLines(s string, maxLines int) string {
	s = strings.TrimRight(s, "\r\n")
	if s == "" || maxLines <= 0 {
		return ""
	}
	lines := strings.Split(s, "\n")
	if len(lines) > maxLines {
		lines = lines[len(lines)-maxLines:]
	}
	return strings.Join(lines, "\n")
}

// FormatPreVerifyNote formats a concise [pre-verify] block to prepend to a wake/spawn prompt.
func FormatPreVerifyNote(res PreVerifyResult) string {
	if strings.TrimSpace(res.Command) == "" {
		return ""
	}
	status := "PASS"
	switch {
	case res.TimedOut:
		status = "TIMEOUT"
	case res.ExitCode != 0 || res.Err != "":
		status = "FAIL"
	}

	var b strings.Builder
	fmt.Fprintf(&b, "[pre-verify] cmd=%q status=%s exit=%d duration=%dms", res.Command, status, res.ExitCode, res.DurationMs)
	if res.DiffStat != "" {
		b.WriteString("\ndiff_stat:\n")
		b.WriteString(res.DiffStat)
	}
	if res.OutputTail != "" {
		b.WriteString("\noutput_tail:\n")
		b.WriteString(res.OutputTail)
	} else if res.Err != "" {
		b.WriteString("\nerr: ")
		b.WriteString(res.Err)
	}
	return b.String()
}
