package install

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

const (
	LaunchdLabel       = "com.bridgeswarm.board"
	LegacyLaunchdLabel = "com.local.agy-swarm-board"
	SystemdServiceName = "bridgeswarm-board.service"
	DefaultBoardAddr   = "127.0.0.1:19388"
)

// InstallOptions controls hot-swap installation of bswarm board service, skills, and MCP config.
type InstallOptions struct {
	BinaryPath       string
	Addr             string
	HomeDir          string
	GOOS             string
	SkillsSourceDir  string
	SkillsTargetDirs []string
	MCPConfigPath    string
	SkipServiceLoad  bool
}

// InstallResult summarizes what Install wrote and activated.
type InstallResult struct {
	BinaryPath            string   `json:"binary_path"`
	Addr                  string   `json:"addr"`
	ServiceFile           string   `json:"service_file,omitempty"`
	ServiceLoaded         bool     `json:"service_loaded"`
	DisabledLegacyService string   `json:"disabled_legacy_service,omitempty"`
	InstalledSkills       []string `json:"installed_skills,omitempty"`
	MCPConfigPath         string   `json:"mcp_config_path,omitempty"`
	MCPConfigJSON         string   `json:"mcp_config_json"`
	Notes                 []string `json:"notes,omitempty"`
}

// Install sets up:
//  1. User service (macOS launchd plist or Linux systemd user unit) for `bswarm board` on 127.0.0.1:19388.
//  2. Skills (`bswarm`, `bswarm-monitor`) copied into the user's skills directory.
//  3. MCP server configuration written to ~/.bridgeswarm/mcp-config.json (and returned as JSON).
func Install(opts InstallOptions) (*InstallResult, error) {
	home := opts.HomeDir
	if strings.TrimSpace(home) == "" {
		var err error
		home, err = os.UserHomeDir()
		if err != nil {
			return nil, fmt.Errorf("install: resolve home dir: %w", err)
		}
	}

	goos := opts.GOOS
	if strings.TrimSpace(goos) == "" {
		goos = runtime.GOOS
	}

	binPath := opts.BinaryPath
	if strings.TrimSpace(binPath) == "" {
		var err error
		binPath, err = os.Executable()
		if err != nil {
			return nil, fmt.Errorf("install: resolve executable: %w", err)
		}
	}
	if abs, err := filepath.Abs(binPath); err == nil {
		binPath = abs
	}

	addr := strings.TrimSpace(opts.Addr)
	if addr == "" {
		addr = DefaultBoardAddr
	}

	res := &InstallResult{
		BinaryPath: binPath,
		Addr:       addr,
	}

	// 1. Install board background service.
	switch goos {
	case "darwin":
		plistPath := launchdPlistPath(home, LaunchdLabel)
		if err := os.MkdirAll(filepath.Dir(plistPath), 0o755); err != nil {
			return nil, fmt.Errorf("install: mkdir LaunchAgents: %w", err)
		}
		plistContent := renderLaunchdPlist(binPath, addr, home)
		if err := os.WriteFile(plistPath, []byte(plistContent), 0o644); err != nil {
			return nil, fmt.Errorf("install: write plist: %w", err)
		}
		res.ServiceFile = plistPath

		if !opts.SkipServiceLoad {
			// Hot-swap: unload legacy swarm-board-proxy on 19388 if present so ports don't collide.
			legacyPlist := launchdPlistPath(home, LegacyLaunchdLabel)
			if _, err := os.Stat(legacyPlist); err == nil {
				_ = exec.Command("launchctl", "unload", legacyPlist).Run()
				res.DisabledLegacyService = LegacyLaunchdLabel
			}
			_ = exec.Command("launchctl", "unload", plistPath).Run()
			if out, err := exec.Command("launchctl", "load", "-w", plistPath).CombinedOutput(); err != nil {
				res.Notes = append(res.Notes, fmt.Sprintf("launchctl load warning: %v (%s)", err, strings.TrimSpace(string(out))))
			} else {
				res.ServiceLoaded = true
			}
		}

	case "linux":
		unitPath := systemdUnitPath(home)
		if err := os.MkdirAll(filepath.Dir(unitPath), 0o755); err != nil {
			return nil, fmt.Errorf("install: mkdir systemd user dir: %w", err)
		}
		unitContent := renderSystemdUnit(binPath, addr)
		if err := os.WriteFile(unitPath, []byte(unitContent), 0o644); err != nil {
			return nil, fmt.Errorf("install: write systemd unit: %w", err)
		}
		res.ServiceFile = unitPath

		if !opts.SkipServiceLoad {
			_ = exec.Command("systemctl", "--user", "daemon-reload").Run()
			if out, err := exec.Command("systemctl", "--user", "enable", "--now", SystemdServiceName).CombinedOutput(); err != nil {
				res.Notes = append(res.Notes, fmt.Sprintf("systemctl enable warning: %v (%s)", err, strings.TrimSpace(string(out))))
			} else {
				res.ServiceLoaded = true
			}
		}

	default:
		res.Notes = append(res.Notes, fmt.Sprintf("automatic background service not configured for %s; run `%s board --addr %s` manually", goos, binPath, addr))
	}

	// 2. Copy skills/bswarm and skills/bswarm-monitor into user skills dirs.
	srcSkillsDir := opts.SkillsSourceDir
	if strings.TrimSpace(srcSkillsDir) == "" {
		srcSkillsDir = discoverSkillsSourceDir(binPath)
	}
	targetDirs := opts.SkillsTargetDirs
	if len(targetDirs) == 0 {
		targetDirs = defaultSkillsTargetDirs(home)
	}

	if srcSkillsDir != "" {
		for _, skillName := range []string{"bswarm", "bswarm-monitor"} {
			src := filepath.Join(srcSkillsDir, skillName)
			if st, err := os.Stat(src); err != nil || !st.IsDir() {
				continue
			}
			for _, dstBase := range targetDirs {
				dst := filepath.Join(dstBase, skillName)
				if err := copyDir(src, dst); err != nil {
					return nil, fmt.Errorf("install: copy skill %s to %s: %w", skillName, dst, err)
				}
				res.InstalledSkills = append(res.InstalledSkills, dst)
			}
		}
	} else {
		res.Notes = append(res.Notes, "skills source directory not found; pass --skills-dir to install bswarm & bswarm-monitor skills")
	}

	// 3. Generate & write MCP config snippet for `bswarm mcp`.
	mcpCfg := map[string]any{
		"mcpServers": map[string]any{
			"bswarm": map[string]any{
				"command": binPath,
				"args":    []string{"mcp"},
			},
		},
	}
	rawJSON, err := json.MarshalIndent(mcpCfg, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("install: marshal mcp config: %w", err)
	}
	res.MCPConfigJSON = string(rawJSON)

	mcpPath := opts.MCPConfigPath
	if strings.TrimSpace(mcpPath) == "" {
		mcpPath = filepath.Join(home, ".bridgeswarm", "mcp-config.json")
	}
	if err := os.MkdirAll(filepath.Dir(mcpPath), 0o755); err != nil {
		return nil, fmt.Errorf("install: mkdir mcp config dir: %w", err)
	}
	if err := os.WriteFile(mcpPath, append(rawJSON, '\n'), 0o644); err != nil {
		return nil, fmt.Errorf("install: write mcp config: %w", err)
	}
	res.MCPConfigPath = mcpPath

	return res, nil
}

func launchdPlistPath(home, label string) string {
	return filepath.Join(home, "Library", "LaunchAgents", label+".plist")
}

func systemdUnitPath(home string) string {
	return filepath.Join(home, ".config", "systemd", "user", SystemdServiceName)
}

func renderLaunchdPlist(binPath, addr, home string) string {
	logDir := filepath.Join(home, ".bridgeswarm", "logs")
	_ = os.MkdirAll(logDir, 0o755)
	outLog := filepath.Join(logDir, "board.out.log")
	errLog := filepath.Join(logDir, "board.err.log")
	return fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key>
  <string>%s</string>

  <key>ProgramArguments</key>
  <array>
    <string>%s</string>
    <string>board</string>
    <string>--addr</string>
    <string>%s</string>
  </array>

  <key>RunAtLoad</key>
  <true/>

  <key>KeepAlive</key>
  <true/>

  <key>StandardOutPath</key>
  <string>%s</string>

  <key>StandardErrorPath</key>
  <string>%s</string>
</dict>
</plist>
`, xmlEscape(LaunchdLabel), xmlEscape(binPath), xmlEscape(addr), xmlEscape(outLog), xmlEscape(errLog))
}

func renderSystemdUnit(binPath, addr string) string {
	return fmt.Sprintf(`[Unit]
Description=bridgeSwarm Hive Board HTTP Server
After=network.target

[Service]
Type=simple
ExecStart=%s board --addr %s
Restart=on-failure
RestartSec=2

[Install]
WantedBy=default.target
`, binPath, addr)
}

func discoverSkillsSourceDir(binPath string) string {
	candidates := []string{}
	if wd, err := os.Getwd(); err == nil {
		candidates = append(candidates, filepath.Join(wd, "skills"))
	}
	binDir := filepath.Dir(binPath)
	candidates = append(candidates,
		filepath.Join(binDir, "skills"),
		filepath.Join(binDir, "..", "skills"),
	)
	for _, c := range candidates {
		if st, err := os.Stat(filepath.Join(c, "bswarm")); err == nil && st.IsDir() {
			return c
		}
	}
	return ""
}

func defaultSkillsTargetDirs(home string) []string {
	var dirs []string
	// Install into standard user skill directories if their parent config dirs exist.
	known := []struct {
		parent string
		skills string
	}{
		{filepath.Join(home, ".gemini", "config"), filepath.Join(home, ".gemini", "config", "skills")},
		{filepath.Join(home, ".claude"), filepath.Join(home, ".claude", "skills")},
		{filepath.Join(home, ".codex"), filepath.Join(home, ".codex", "skills")},
	}
	for _, k := range known {
		if st, err := os.Stat(k.parent); err == nil && st.IsDir() {
			dirs = append(dirs, k.skills)
		}
	}
	if len(dirs) == 0 {
		dirs = append(dirs, filepath.Join(home, ".bridgeswarm", "skills"))
	}
	return dirs
}

func copyDir(src, dst string) error {
	if err := os.MkdirAll(dst, 0o755); err != nil {
		return err
	}
	entries, err := os.ReadDir(src)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		srcPath := filepath.Join(src, entry.Name())
		dstPath := filepath.Join(dst, entry.Name())
		if entry.IsDir() {
			if err := copyDir(srcPath, dstPath); err != nil {
				return err
			}
			continue
		}
		if err := copyFile(srcPath, dstPath); err != nil {
			return err
		}
	}
	return nil
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()

	info, err := in.Stat()
	if err != nil {
		return err
	}
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, info.Mode().Perm())
	if err != nil {
		return err
	}
	defer out.Close()

	_, err = io.Copy(out, in)
	return err
}

func xmlEscape(s string) string {
	r := strings.NewReplacer(
		"&", "&amp;",
		"<", "&lt;",
		">", "&gt;",
		`"`, "&quot;",
		"'", "&apos;",
	)
	return r.Replace(s)
}
