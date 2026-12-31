package swarm

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// DefaultContextMaxBytes is the default hard byte cap for BuildContextSnapshot.
const DefaultContextMaxBytes = 4096

var skippedTreeDirs = map[string]bool{
	".git":         true,
	"node_modules": true,
	"bin":          true,
	"dist":         true,
}

// MergeContextFiles merges two context file lists, trimming blanks and deduplicating
// while preserving order.
func MergeContextFiles(base, extra []string) []string {
	var out []string
	seen := make(map[string]struct{}, len(base)+len(extra))
	for _, list := range [][]string{base, extra} {
		for _, f := range list {
			f = strings.TrimSpace(f)
			if f == "" {
				continue
			}
			if _, dup := seen[f]; dup {
				continue
			}
			seen[f] = struct{}{}
			out = append(out, f)
		}
	}
	return out
}

type loadedContextFile struct {
	rel     string
	content string
}

// BuildContextSnapshot deterministically builds a concise [context-snapshot] block
// containing a shallow repo tree (depth <= 2) and fair-share truncated excerpts of
// all readable files, strictly capped at maxBytes (defaults to DefaultContextMaxBytes = 4096).
func BuildContextSnapshot(workdir string, files []string, maxBytes int) string {
	workdir = strings.TrimSpace(workdir)
	files = MergeContextFiles(files, nil)
	if workdir == "" && len(files) == 0 {
		return ""
	}
	if maxBytes <= 0 {
		maxBytes = DefaultContextMaxBytes
	}

	var loaded []loadedContextFile
	for _, rel := range files {
		full := rel
		if !filepath.IsAbs(rel) && workdir != "" {
			full = filepath.Join(workdir, rel)
		}
		data, err := os.ReadFile(full)
		if err != nil {
			continue
		}
		loaded = append(loaded, loadedContextFile{
			rel:     filepath.ToSlash(rel),
			content: strings.TrimRight(string(data), "\r\n"),
		})
	}

	var b strings.Builder
	b.WriteString("[context-snapshot]")

	if workdir != "" {
		if tree := buildShallowTree(workdir); tree != "" {
			treeSection := "\nrepo_tree:\n" + tree
			treeCap := maxBytes - b.Len()
			if len(loaded) > 0 && maxBytes/4 < treeCap {
				treeCap = maxBytes / 4
			}
			if treeCap > 0 {
				b.WriteString(truncateBytes(treeSection, treeCap))
			}
		}
	}

	for i, lf := range loaded {
		remainingFiles := len(loaded) - i
		remainingBudget := maxBytes - b.Len()
		if remainingBudget <= 0 {
			break
		}
		share := remainingBudget / remainingFiles
		if share <= 0 {
			break
		}
		section := fmt.Sprintf("\n--- %s ---\n%s", lf.rel, lf.content)
		b.WriteString(truncateBytes(section, share))
	}

	out := b.String()
	if out == "[context-snapshot]" {
		return ""
	}
	return truncateBytes(out, maxBytes)
}

func truncateBytes(s string, limit int) string {
	if limit <= 0 {
		return ""
	}
	if len(s) <= limit {
		return s
	}
	const suffix = "\n... (truncated)"
	if limit <= len(suffix) {
		return s[:limit]
	}
	return s[:limit-len(suffix)] + suffix
}

func buildShallowTree(root string) string {
	entries, err := os.ReadDir(root)
	if err != nil {
		return ""
	}
	sort.Slice(entries, func(i, j int) bool {
		return entries[i].Name() < entries[j].Name()
	})
	var lines []string
	for _, e := range entries {
		name := e.Name()
		if skippedTreeDirs[name] {
			continue
		}
		if e.IsDir() {
			lines = append(lines, name+"/")
			subEntries, subErr := os.ReadDir(filepath.Join(root, name))
			if subErr != nil {
				continue
			}
			sort.Slice(subEntries, func(i, j int) bool {
				return subEntries[i].Name() < subEntries[j].Name()
			})
			for _, se := range subEntries {
				sname := se.Name()
				if skippedTreeDirs[sname] {
					continue
				}
				if se.IsDir() {
					lines = append(lines, "  "+sname+"/")
				} else {
					lines = append(lines, "  "+sname)
				}
			}
		} else {
			lines = append(lines, name)
		}
	}
	return strings.Join(lines, "\n")
}
