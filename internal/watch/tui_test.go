package watch

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"bridgeswarm/internal/swarm"
)

func TestWatchRunOnceWithLiveStatus(t *testing.T) {
	dataRoot := t.TempDir()
	store := swarm.NewStore(dataRoot, "demo-swarm")

	if err := store.Init(
		swarm.SwarmMeta{SwarmID: "demo-swarm", Driver: "t3", Source: swarm.SourceBridgeSwarm},
		"Demo Watch Swarm",
		&swarm.MemberRecord{Role: swarm.RoleCoordinator, Model: "claude-opus-4"},
	); err != nil {
		t.Fatalf("init store: %v", err)
	}
	if err := store.UpsertMember("backend", &swarm.MemberRecord{
		Role:       swarm.RoleWorker,
		Model:      "gpt-5.4",
		T3ThreadID: "th-backend",
		WakeMode:   swarm.WakeMentions,
	}); err != nil {
		t.Fatalf("upsert member: %v", err)
	}
	if _, err := store.AppendMessage(swarm.BoardMessage{
		Agent: "coordinator",
		Text:  "@backend implement REST handler",
	}); err != nil {
		t.Fatalf("append message: %v", err)
	}

	var buf bytes.Buffer
	err := Run(context.Background(), Options{
		DataRoot: dataRoot,
		SwarmID:  "demo-swarm",
		Once:     true,
		Out:      &buf,
		LiveStatus: func(_ context.Context, threadID string) (string, string, bool) {
			if threadID == "th-backend" {
				return "working", "Running go test", true
			}
			return "", "", false
		},
	})
	if err != nil {
		t.Fatalf("Run failed: %v", err)
	}

	out := buf.String()
	for _, want := range []string{"Demo Watch Swarm", "backend", "● working", "Running go test", "implement REST handler"} {
		if !strings.Contains(out, want) {
			t.Fatalf("watch output missing %q:\n%s", want, out)
		}
	}
}
