package swarm

import (
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestMergeContextFilesAndBuildContextSnapshot(t *testing.T) {
	merged := MergeContextFiles([]string{"README.md", " go.mod ", ""}, []string{"go.mod", "internal/swarm/types.go"})
	want := []string{"README.md", "go.mod", "internal/swarm/types.go"}
	if !reflect.DeepEqual(merged, want) {
		t.Fatalf("MergeContextFiles() = %v, want %v", merged, want)
	}

	dir := t.TempDir()
	writeTestFile(t, filepath.Join(dir, "README.md"), "# Demo Repo\nHello world\n")
	writeTestFile(t, filepath.Join(dir, "internal/swarm/types.go"), "package swarm\ntype Foo struct{}\n")
	writeTestFile(t, filepath.Join(dir, ".git/HEAD"), "ref: refs/heads/main\n")
	writeTestFile(t, filepath.Join(dir, "node_modules/pkg/index.js"), "module.exports={}\n")
	writeTestFile(t, filepath.Join(dir, "bin/bswarm"), "binary\n")
	writeTestFile(t, filepath.Join(dir, "dist/app.js"), "bundle\n")

	snap := BuildContextSnapshot(dir, []string{"README.md", "missing.txt", "internal/swarm/types.go"}, 0)
	if !strings.HasPrefix(snap, "[context-snapshot]") {
		t.Fatalf("expected [context-snapshot] header, got:\n%s", snap)
	}
	if !strings.Contains(snap, "repo_tree:") || !strings.Contains(snap, "internal/") || !strings.Contains(snap, "  swarm/") {
		t.Fatalf("expected shallow repo tree in snapshot, got:\n%s", snap)
	}
	for _, skipped := range []string{".git", "node_modules", "bin/", "dist/"} {
		if strings.Contains(snap, skipped) {
			t.Fatalf("expected %q to be skipped from repo tree, got:\n%s", skipped, snap)
		}
	}
	if !strings.Contains(snap, "--- README.md ---") || !strings.Contains(snap, "Hello world") {
		t.Fatalf("expected README.md excerpt, got:\n%s", snap)
	}
	if !strings.Contains(snap, "--- internal/swarm/types.go ---") || !strings.Contains(snap, "type Foo struct{}") {
		t.Fatalf("expected types.go excerpt, got:\n%s", snap)
	}

	// Hard byte cap enforcement.
	large := strings.Repeat("x", 6000)
	writeTestFile(t, filepath.Join(dir, "big.txt"), large)
	capped := BuildContextSnapshot(dir, []string{"big.txt"}, 512)
	if len(capped) > 512 || !strings.HasSuffix(capped, "... (truncated)") {
		t.Fatalf("expected snapshot capped at <=512 bytes with truncation suffix, got len=%d tail=%q", len(capped), capped[len(capped)-20:])
	}
}

func TestBuildContextSnapshotFairBudgetPreventsStarvation(t *testing.T) {
	dir := t.TempDir()

	// Create many top-level files so repo_tree would otherwise be large.
	for i := 0; i < 60; i++ {
		writeTestFile(t, filepath.Join(dir, "dir_"+string(rune('a'+i%26))+string(rune('0'+i/26)), "file.txt"), "x\n")
	}

	// First file > 4KB (would previously starve the second file).
	bigFirst := "FIRST_FILE_MARKER\n" + strings.Repeat("alpha-line-content-0123456789\n", 200)
	secondFile := "SECOND_FILE_MARKER\nfunc HandleSwarmStats() {}\n"
	writeTestFile(t, filepath.Join(dir, "internal/swarm/types.go"), bigFirst)
	writeTestFile(t, filepath.Join(dir, "internal/board/server.go"), secondFile)

	snap := BuildContextSnapshot(dir, []string{"internal/swarm/types.go", "internal/board/server.go"}, DefaultContextMaxBytes)
	if len(snap) > DefaultContextMaxBytes {
		t.Fatalf("expected snapshot len <= %d, got %d", DefaultContextMaxBytes, len(snap))
	}

	// Verify repo_tree section was capped at <= maxBytes/4.
	idxFirst := strings.Index(snap, "\n--- internal/swarm/types.go ---\n")
	if idxFirst < 0 {
		t.Fatalf("missing first file header in snapshot:\n%s", snap)
	}
	treeSectionLen := idxFirst - len("[context-snapshot]")
	if treeSectionLen > DefaultContextMaxBytes/4 {
		t.Fatalf("expected repo_tree section <= %d bytes, got %d", DefaultContextMaxBytes/4, treeSectionLen)
	}

	// Both file headers and excerpts must appear within the 4KB cap.
	if !strings.Contains(snap, "FIRST_FILE_MARKER") {
		t.Fatalf("missing first file excerpt in snapshot:\n%s", snap)
	}
	if !strings.Contains(snap, "--- internal/board/server.go ---") || !strings.Contains(snap, "SECOND_FILE_MARKER") || !strings.Contains(snap, "HandleSwarmStats") {
		t.Fatalf("second file was starved; expected header and excerpt in snapshot:\n%s", snap)
	}
}
