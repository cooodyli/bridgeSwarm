package install

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInstallAndUninstallDarwin(t *testing.T) {
	home := t.TempDir()
	skillsSrc := filepath.Join(t.TempDir(), "skills")
	for _, name := range []string{"bswarm", "bswarm-monitor"} {
		dir := filepath.Join(skillsSrc, name)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte("# "+name+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	targetSkills := filepath.Join(home, ".gemini", "config", "skills")
	if err := os.MkdirAll(filepath.Dir(targetSkills), 0o755); err != nil {
		t.Fatal(err)
	}

	res, err := Install(InstallOptions{
		BinaryPath:      "/usr/local/bin/bswarm",
		Addr:            "127.0.0.1:19388",
		HomeDir:         home,
		GOOS:            "darwin",
		SkillsSourceDir: skillsSrc,
		SkipServiceLoad: true,
	})
	if err != nil {
		t.Fatalf("Install failed: %v", err)
	}

	if !strings.HasSuffix(res.ServiceFile, LaunchdLabel+".plist") {
		t.Fatalf("unexpected service file: %s", res.ServiceFile)
	}
	plistBytes, err := os.ReadFile(res.ServiceFile)
	if err != nil {
		t.Fatalf("read plist: %v", err)
	}
	if !strings.Contains(string(plistBytes), "/usr/local/bin/bswarm") || !strings.Contains(string(plistBytes), "127.0.0.1:19388") {
		t.Fatalf("plist missing expected fields:\n%s", string(plistBytes))
	}

	if len(res.InstalledSkills) != 2 {
		t.Fatalf("expected 2 installed skills, got %v", res.InstalledSkills)
	}
	if _, err := os.Stat(filepath.Join(targetSkills, "bswarm", "SKILL.md")); err != nil {
		t.Fatalf("expected bswarm SKILL.md installed: %v", err)
	}

	var mcpParsed map[string]any
	if err := json.Unmarshal([]byte(res.MCPConfigJSON), &mcpParsed); err != nil {
		t.Fatalf("invalid MCPConfigJSON: %v", err)
	}
	if _, err := os.Stat(res.MCPConfigPath); err != nil {
		t.Fatalf("expected mcp config file: %v", err)
	}

	unres, err := Uninstall(UninstallOptions{
		HomeDir:         home,
		GOOS:            "darwin",
		SkipServiceLoad: true,
	})
	if err != nil {
		t.Fatalf("Uninstall failed: %v", err)
	}
	if unres.RemovedServiceFile != res.ServiceFile {
		t.Fatalf("expected removed service %s, got %s", res.ServiceFile, unres.RemovedServiceFile)
	}
	if _, err := os.Stat(res.ServiceFile); !os.IsNotExist(err) {
		t.Fatalf("expected plist removed")
	}
	if _, err := os.Stat(filepath.Join(targetSkills, "bswarm")); !os.IsNotExist(err) {
		t.Fatalf("expected bswarm skill removed")
	}
	if _, err := os.Stat(res.MCPConfigPath); !os.IsNotExist(err) {
		t.Fatalf("expected mcp config removed")
	}
}

func TestInstallAndUninstallLinux(t *testing.T) {
	home := t.TempDir()
	res, err := Install(InstallOptions{
		BinaryPath:      "/usr/local/bin/bswarm",
		Addr:            "127.0.0.1:19388",
		HomeDir:         home,
		GOOS:            "linux",
		SkipServiceLoad: true,
	})
	if err != nil {
		t.Fatalf("Install linux failed: %v", err)
	}
	if !strings.HasSuffix(res.ServiceFile, SystemdServiceName) {
		t.Fatalf("unexpected linux unit path: %s", res.ServiceFile)
	}
	unitBytes, err := os.ReadFile(res.ServiceFile)
	if err != nil {
		t.Fatalf("read unit: %v", err)
	}
	if !strings.Contains(string(unitBytes), "ExecStart=/usr/local/bin/bswarm board --addr 127.0.0.1:19388") {
		t.Fatalf("unexpected unit content:\n%s", string(unitBytes))
	}

	if _, err := Uninstall(UninstallOptions{
		HomeDir:         home,
		GOOS:            "linux",
		SkipServiceLoad: true,
	}); err != nil {
		t.Fatalf("Uninstall linux failed: %v", err)
	}
	if _, err := os.Stat(res.ServiceFile); !os.IsNotExist(err) {
		t.Fatalf("expected systemd unit removed")
	}
}
