package watch

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/cooodyli/bridgeSwarm/internal/board"
	"github.com/cooodyli/bridgeSwarm/internal/swarm"
)

// DiscoveredSwarm represents a swarm directory found in either bridgeSwarm or AGY storage.
type DiscoveredSwarm struct {
	SwarmID   string
	Dir       string
	Source    string
	UpdatedAt time.Time
}

// DiscoverSwarms scans both bridgeSwarm (<dataRoot>/swarms) and AGY brain roots,
// returning swarms sorted by most recently updated first.
func DiscoverSwarms(dataRoot string, agyRoots []string) []DiscoveredSwarm {
	if strings.TrimSpace(dataRoot) == "" {
		dataRoot = swarm.DefaultDataRoot()
	}
	if agyRoots == nil {
		agyRoots = board.DefaultAGYBrainRoots()
	}

	var out []DiscoveredSwarm
	seen := make(map[string]struct{})

	scanRoot := func(root, source string) {
		if strings.TrimSpace(root) == "" {
			return
		}
		entries, err := os.ReadDir(root)
		if err != nil {
			return
		}
		for _, e := range entries {
			if !e.IsDir() {
				continue
			}
			id := e.Name()
			swarmDir := filepath.Join(root, id, ".system_generated", "swarm")
			membersPath := filepath.Join(swarmDir, "members.json")
			st, err := os.Stat(membersPath)
			if err != nil {
				continue
			}
			updated := st.ModTime()
			if bst, err := os.Stat(filepath.Join(swarmDir, "board.jsonl")); err == nil && bst.ModTime().After(updated) {
				updated = bst.ModTime()
			}
			if _, ok := seen[id]; ok {
				continue
			}
			seen[id] = struct{}{}
			out = append(out, DiscoveredSwarm{
				SwarmID:   id,
				Dir:       swarmDir,
				Source:    source,
				UpdatedAt: updated,
			})
		}
	}

	scanRoot(filepath.Join(dataRoot, "swarms"), swarm.SourceBridgeSwarm)
	for _, brainRoot := range agyRoots {
		scanRoot(brainRoot, swarm.SourceAGY)
	}

	sort.Slice(out, func(i, j int) bool {
		if !out[i].UpdatedAt.Equal(out[j].UpdatedAt) {
			return out[i].UpdatedAt.After(out[j].UpdatedAt)
		}
		return out[i].SwarmID < out[j].SwarmID
	})
	return out
}

// ResolveSwarmDir locates the swarm directory for swarmID across bridgeSwarm and AGY roots.
// If swarmID is empty, it automatically selects the most recently updated swarm.
func ResolveSwarmDir(dataRoot, swarmID string, agyRoots []string) (DiscoveredSwarm, error) {
	if strings.TrimSpace(dataRoot) == "" {
		dataRoot = swarm.DefaultDataRoot()
	}
	if agyRoots == nil {
		agyRoots = board.DefaultAGYBrainRoots()
	}

	id := strings.TrimSpace(swarmID)
	if id != "" {
		// 1. Direct bridgeSwarm lookup.
		bsDir := swarm.SwarmDir(dataRoot, id)
		if _, err := os.Stat(filepath.Join(bsDir, "members.json")); err == nil {
			return DiscoveredSwarm{
				SwarmID: id,
				Dir:     bsDir,
				Source:  swarm.SourceBridgeSwarm,
			}, nil
		}
		// 2. Direct AGY brain roots lookup.
		for _, brainRoot := range agyRoots {
			agyDir := filepath.Join(brainRoot, id, ".system_generated", "swarm")
			if _, err := os.Stat(filepath.Join(agyDir, "members.json")); err == nil {
				return DiscoveredSwarm{
					SwarmID: id,
					Dir:     agyDir,
					Source:  swarm.SourceAGY,
				}, nil
			}
		}
		// 3. Unique prefix match across discovered swarms.
		all := DiscoverSwarms(dataRoot, agyRoots)
		var matches []DiscoveredSwarm
		for _, item := range all {
			if strings.HasPrefix(item.SwarmID, id) {
				matches = append(matches, item)
			}
		}
		if len(matches) == 1 {
			return matches[0], nil
		}
		return DiscoveredSwarm{}, fmt.Errorf("watch: swarm %q not found in %s or AGY brain roots", id, filepath.Join(dataRoot, "swarms"))
	}

	all := DiscoverSwarms(dataRoot, agyRoots)
	if len(all) == 0 {
		return DiscoveredSwarm{}, fmt.Errorf("watch: no swarms found in %s or AGY brain roots", filepath.Join(dataRoot, "swarms"))
	}
	return all[0], nil
}

// LoadEnrichedSnapshot loads a swarm snapshot from dir, merges live T3 SQLite status
// into member records BEFORE computing progress, and returns the enriched snapshot.
func LoadEnrichedSnapshot(ctx context.Context, target DiscoveredSwarm, liveStatus LiveStatusFunc) (*swarm.SwarmSnapshot, error) {
	store := swarm.NewStoreFromDir(target.Dir)
	snap, err := store.Snapshot()
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(snap.Meta.SwarmID) == "" {
		snap.Meta.SwarmID = target.SwarmID
	}
	if strings.TrimSpace(snap.Meta.Source) == "" {
		snap.Meta.Source = target.Source
	}

	// Merge live T3 SQLite status before recomputing progress so working/waiting/done counts are 100% accurate.
	if liveStatus != nil {
		for _, m := range snap.Members.Members {
			if m == nil || m.Killed {
				continue
			}
			tid := m.EffectiveThreadID()
			if tid == "" {
				continue
			}
			st, act, ok := liveStatus(ctx, tid)
			if !ok {
				continue
			}
			if act != "" {
				m.Activity = act
			}
			switch st {
			case "working":
				m.WakeMode = swarm.WakeWorking
				if m.Activity == "" {
					m.Activity = "Working"
				}
			case "waiting":
				if m.WakeMode == swarm.WakeWorking || m.WakeMode == "" {
					m.WakeMode = swarm.WakeMentions
				}
			}
		}
	}

	snap.Progress = swarm.ComputeProgress(snap.Members, snap.Plan, snap.Messages)
	return snap, nil
}
