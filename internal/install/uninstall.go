package install

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

// UninstallOptions controls clean removal of bswarm service, skills, and MCP config.
type UninstallOptions struct {
	HomeDir          string
	GOOS             string
	SkillsTargetDirs []string
	MCPConfigPath    string
	RestoreLegacy    bool
	SkipServiceLoad  bool
}

// UninstallResult summarizes what Uninstall removed and restored.
type UninstallResult struct {
	RemovedServiceFile    string   `json:"removed_service_file,omitempty"`
	RestoredLegacyService string   `json:"restored_legacy_service,omitempty"`
	RemovedSkills         []string `json:"removed_skills,omitempty"`
	RemovedMCPConfig      string   `json:"removed_mcp_config,omitempty"`
	Notes                 []string `json:"notes,omitempty"`
}

// Uninstall cleanly reverses Install:
//  1. Unloads and removes the macOS launchd plist or Linux systemd user service.
//  2. Optionally restores the legacy com.local.agy-swarm-board service on macOS when present.
//  3. Removes installed `bswarm` and `bswarm-monitor` skill directories.
//  4. Removes ~/.bridgeswarm/mcp-config.json (preserving ~/.bridgeswarm/swarms data).
func Uninstall(opts UninstallOptions) (*UninstallResult, error) {
	home := opts.HomeDir
	if strings.TrimSpace(home) == "" {
		var err error
		home, err = os.UserHomeDir()
		if err != nil {
			return nil, fmt.Errorf("uninstall: resolve home dir: %w", err)
		}
	}

	goos := opts.GOOS
	if strings.TrimSpace(goos) == "" {
		goos = runtime.GOOS
	}

	res := &UninstallResult{}

	// 1. Remove background service.
	switch goos {
	case "darwin":
		plistPath := launchdPlistPath(home, LaunchdLabel)
		if !opts.SkipServiceLoad {
			_ = exec.Command("launchctl", "unload", plistPath).Run()
		}
		if _, err := os.Stat(plistPath); err == nil {
			if err := os.Remove(plistPath); err != nil {
				return nil, fmt.Errorf("uninstall: remove plist: %w", err)
			}
			res.RemovedServiceFile = plistPath
		}
		if opts.RestoreLegacy && !opts.SkipServiceLoad {
			legacyPlist := launchdPlistPath(home, LegacyLaunchdLabel)
			if _, err := os.Stat(legacyPlist); err == nil {
				if err := exec.Command("launchctl", "load", "-w", legacyPlist).Run(); err == nil {
					res.RestoredLegacyService = LegacyLaunchdLabel
				}
			}
		}

	case "linux":
		unitPath := systemdUnitPath(home)
		if !opts.SkipServiceLoad {
			_ = exec.Command("systemctl", "--user", "disable", "--now", SystemdServiceName).Run()
		}
		if _, err := os.Stat(unitPath); err == nil {
			if err := os.Remove(unitPath); err != nil {
				return nil, fmt.Errorf("uninstall: remove systemd unit: %w", err)
			}
			res.RemovedServiceFile = unitPath
		}
		if !opts.SkipServiceLoad {
			_ = exec.Command("systemctl", "--user", "daemon-reload").Run()
		}
	}

	// 2. Remove installed skills.
	targetDirs := opts.SkillsTargetDirs
	if len(targetDirs) == 0 {
		targetDirs = defaultSkillsTargetDirs(home)
		// Also check fallback dir.
		fallback := filepath.Join(home, ".bridgeswarm", "skills")
		foundFallback := false
		for _, d := range targetDirs {
			if d == fallback {
				foundFallback = true
				break
			}
		}
		if !foundFallback {
			targetDirs = append(targetDirs, fallback)
		}
	}
	for _, base := range targetDirs {
		for _, skillName := range []string{"bswarm", "bswarm-monitor"} {
			p := filepath.Join(base, skillName)
			if _, err := os.Stat(p); err == nil {
				if err := os.RemoveAll(p); err != nil {
					return nil, fmt.Errorf("uninstall: remove skill %s: %w", p, err)
				}
				res.RemovedSkills = append(res.RemovedSkills, p)
			}
		}
	}

	// 3. Remove MCP config file (keep swarm data intact).
	mcpPath := opts.MCPConfigPath
	if strings.TrimSpace(mcpPath) == "" {
		mcpPath = filepath.Join(home, ".bridgeswarm", "mcp-config.json")
	}
	if _, err := os.Stat(mcpPath); err == nil {
		if err := os.Remove(mcpPath); err != nil {
			return nil, fmt.Errorf("uninstall: remove mcp config: %w", err)
		}
		res.RemovedMCPConfig = mcpPath
	}

	res.Notes = append(res.Notes, "swarm history in ~/.bridgeswarm/swarms was preserved")
	return res, nil
}
