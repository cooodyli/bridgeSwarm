package cli

import (
	"crypto/rand"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/cooodyli/bridgeSwarm/internal/driver"
)

// SessionRecord stores per-worker CLI session metadata in a lightweight JSON
// sidecar file under <LogDir>/sessions/<swarm>-<name>.json so session resume
// works across separate bswarm CLI invocations.
type SessionRecord struct {
	Provider     string    `json:"provider"`
	SessionID    string    `json:"session_id,omitempty"`
	Workdir      string    `json:"workdir"`
	Model        string    `json:"model,omitempty"`
	Workspace    string    `json:"workspace,omitempty"`
	WorktreePath string    `json:"worktree_path,omitempty"`
	RepoDir      string    `json:"repo_dir,omitempty"`
	Branch       string    `json:"branch,omitempty"`
	LogPath      string    `json:"log_path,omitempty"`
	PID          int       `json:"pid,omitempty"`
	UpdatedAt    time.Time `json:"updated_at"`
}

// SessionFilePath returns the sidecar JSON path for a worker's session metadata.
func SessionFilePath(logDir, swarmID, name string) string {
	safeSwarm := sanitizeSegment(swarmID)
	if safeSwarm == "" {
		safeSwarm = "default"
	}
	safeName := sanitizeSegment(name)
	if safeName == "" {
		safeName = "worker"
	}
	return filepath.Join(logDir, "sessions", fmt.Sprintf("%s-%s.json", safeSwarm, safeName))
}

// SaveSession atomically persists a worker's session metadata to its sidecar JSON file.
func SaveSession(logDir, swarmID, name string, rec SessionRecord) error {
	if strings.TrimSpace(logDir) == "" {
		return fmt.Errorf("cli session: logDir is required")
	}
	path := SessionFilePath(logDir, swarmID, name)
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("cli session: mkdir sessions dir: %w", err)
	}
	if rec.UpdatedAt.IsZero() {
		rec.UpdatedAt = time.Now().UTC()
	}

	raw, err := json.MarshalIndent(rec, "", "  ")
	if err != nil {
		return fmt.Errorf("cli session: marshal: %w", err)
	}
	raw = append(raw, '\n')

	tmp, err := os.CreateTemp(dir, ".session-*.tmp")
	if err != nil {
		return fmt.Errorf("cli session: create temp: %w", err)
	}
	tmpPath := tmp.Name()
	if _, err := tmp.Write(raw); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return fmt.Errorf("cli session: write temp: %w", err)
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("cli session: close temp: %w", err)
	}
	if err := os.Rename(tmpPath, path); err != nil {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("cli session: rename: %w", err)
	}
	return nil
}

// LoadSession reads a worker's persisted session metadata from its sidecar JSON file.
// It returns (zero, false, nil) when no sidecar file exists yet.
func LoadSession(logDir, swarmID, name string) (SessionRecord, bool, error) {
	if strings.TrimSpace(logDir) == "" {
		return SessionRecord{}, false, nil
	}
	path := SessionFilePath(logDir, swarmID, name)
	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return SessionRecord{}, false, nil
		}
		return SessionRecord{}, false, fmt.Errorf("cli session: read %s: %w", path, err)
	}
	var rec SessionRecord
	if err := json.Unmarshal(raw, &rec); err != nil {
		return SessionRecord{}, false, fmt.Errorf("cli session: unmarshal %s: %w", path, err)
	}
	return rec, true, nil
}

// DeleteSession removes a worker's sidecar session file if it exists.
func DeleteSession(logDir, swarmID, name string) error {
	if strings.TrimSpace(logDir) == "" {
		return nil
	}
	err := os.Remove(SessionFilePath(logDir, swarmID, name))
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

// DefaultResumeCommandBuilder builds a provider-specific CLI command to resume
// an existing worker session in its workdir with a follow-up wake prompt.
func DefaultResumeCommandBuilder(req driver.WakeRequest, origReq driver.SpawnRequest, sessionID, workdir string) (string, []string, error) {
	provider := detectProvider(origReq.Provider, origReq.Model)
	prompt := buildWakePrompt(req)
	sessionID = strings.TrimSpace(sessionID)

	switch provider {
	case "claude":
		if sessionID == "" {
			return "", nil, fmt.Errorf("cli driver resume: claude requires a session_id")
		}
		args := []string{"--resume", sessionID, "-p", prompt}
		if origReq.Model != "" {
			args = append(args, "--model", origReq.Model)
		}
		return "claude", args, nil

	case "codex":
		args := []string{"exec", "resume"}
		if origReq.Model != "" {
			args = append(args, "--model", origReq.Model)
		}
		if sessionID != "" {
			args = append(args, sessionID, prompt)
		} else {
			args = append(args, "--last", prompt)
		}
		return "codex", args, nil

	case "gemini":
		if sessionID == "" {
			return "", nil, fmt.Errorf("cli driver resume: gemini requires a session_id")
		}
		args := []string{"--resume", sessionID, "-p", prompt}
		if origReq.Model != "" {
			args = append(args, "-m", origReq.Model)
		}
		return "gemini", args, nil

	default:
		return "", nil, fmt.Errorf("cli driver resume: unsupported provider %q (expected codex, claude, or gemini)", provider)
	}
}

var (
	reJSONSessionID     = regexp.MustCompile(`"session_id"\s*:\s*"([A-Za-z0-9][A-Za-z0-9._-]{5,})"`)
	reJSONCodexID       = regexp.MustCompile(`"(?:thread_id|session_id)"\s*:\s*"([A-Za-z0-9][A-Za-z0-9._-]{5,})"`)
	rePlainSessionID    = regexp.MustCompile(`(?i)session[_\s-]+id\s*[:=]\s*["']?([A-Za-z0-9][A-Za-z0-9._-]{5,})["']?`)
	rePlainCodexID      = regexp.MustCompile(`(?i)(?:session|thread)[_\s-]+id\s*[:=]\s*["']?([A-Za-z0-9][A-Za-z0-9._-]{5,})["']?`)
	reClaudeResumeHint  = regexp.MustCompile(`(?i)claude\s+(?:--resume|-r)\s+([A-Za-z0-9][A-Za-z0-9._-]{5,})`)
	reCodexResumeHint   = regexp.MustCompile(`(?i)codex(?:\s+exec)?\s+resume\s+([A-Za-z0-9][A-Za-z0-9._-]{5,})`)
	reGeminiResumeHint  = regexp.MustCompile(`(?i)gemini\s+(?:--resume|-r)\s+([A-Za-z0-9][A-Za-z0-9._-]{5,})`)
)

// ExtractSessionID inspects worker log/stdout content and extracts the most recent
// provider-specific session or thread identifier, if present.
func ExtractSessionID(provider, content string) string {
	if strings.TrimSpace(content) == "" {
		return ""
	}
	var patterns []*regexp.Regexp
	switch strings.ToLower(strings.TrimSpace(provider)) {
	case "claude":
		patterns = []*regexp.Regexp{reJSONSessionID, rePlainSessionID, reClaudeResumeHint}
	case "codex":
		patterns = []*regexp.Regexp{reJSONCodexID, rePlainCodexID, reCodexResumeHint}
	case "gemini":
		patterns = []*regexp.Regexp{reJSONSessionID, rePlainSessionID, reGeminiResumeHint}
	default:
		patterns = []*regexp.Regexp{reJSONCodexID, rePlainCodexID}
	}

	for _, re := range patterns {
		if id := lastRegexMatch(re, content); id != "" {
			return id
		}
	}
	return ""
}

// ExtractSessionIDFromFile reads a bounded portion (header + tail) of a worker
// log file and attempts to extract a provider session ID.
func ExtractSessionIDFromFile(provider, logPath string) string {
	if strings.TrimSpace(logPath) == "" {
		return ""
	}
	f, err := os.Open(logPath)
	if err != nil {
		return ""
	}
	defer f.Close()

	info, err := f.Stat()
	if err != nil || info.Size() == 0 {
		return ""
	}

	const maxFullRead = 512 * 1024
	if info.Size() <= maxFullRead {
		raw, err := io.ReadAll(f)
		if err != nil {
			return ""
		}
		return ExtractSessionID(provider, string(raw))
	}

	// For large logs, inspect the first 64KB (banner/init) and last 256KB (result/footer).
	head := make([]byte, 64*1024)
	nHead, _ := io.ReadFull(f, head)
	tail := make([]byte, 256*1024)
	if _, err := f.Seek(-int64(len(tail)), io.SeekEnd); err == nil {
		nTail, _ := io.ReadFull(f, tail)
		if id := ExtractSessionID(provider, string(tail[:nTail])); id != "" {
			return id
		}
	}
	return ExtractSessionID(provider, string(head[:nHead]))
}

func lastRegexMatch(re *regexp.Regexp, content string) string {
	matches := re.FindAllStringSubmatch(content, -1)
	for i := len(matches) - 1; i >= 0; i-- {
		if len(matches[i]) >= 2 {
			candidate := strings.TrimSpace(matches[i][1])
			if candidate != "" && !strings.HasPrefix(candidate, "-") {
				return candidate
			}
		}
	}
	return ""
}

func newUUIDv4() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		now := time.Now().UnixNano()
		for i := range b {
			b[i] = byte(now >> (uint(i%8) * 8))
		}
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x",
		b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

func processAlive(pid int) bool {
	if pid <= 0 || runtime.GOOS == "windows" {
		return false
	}
	proc, err := os.FindProcess(pid)
	if err != nil {
		return false
	}
	err = proc.Signal(syscall.Signal(0))
	return err == nil || err == syscall.EPERM
}
