package mock

import (
	"context"
	"testing"
	"time"

	"github.com/ZhaoJun233/sidexis/internal/domain"
)

func TestMockAdapterDeterministicPlayback(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	out := make(chan domain.SessionEvent, 64)
	adapter := NewAdapter(Options{
		StepInterval: 10 * time.Millisecond,
		Loop:         false,
	})

	done := make(chan error, 1)
	go func() {
		done <- adapter.Start(ctx, out)
	}()

	seen := map[domain.EventType]bool{}
	deadline := time.After(2 * time.Second)

	for !(seen[domain.EventSessionMeta] && seen[domain.EventTokenUsage] && seen[domain.EventSubagentSpawn] && seen[domain.EventCompact] && seen[domain.EventError]) {
		select {
		case ev := <-out:
			seen[ev.Type] = true
		case <-deadline:
			t.Fatalf("Mock 回放未覆盖完整演示事件集合: %+v", seen)
		}
	}

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Mock Adapter 退出异常: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("Mock Adapter 未按时停止")
	}
}
func TestScenarioArchiveAndInterruption(t *testing.T) {
	seen := map[domain.SubagentStatus]bool{}
	for _, batch := range buildScenarioSteps(1) {
		for _, event := range batch {
			if event.Subagent != nil {
				seen[event.Subagent.Status] = true
			}
		}
	}
	if !seen[domain.SubagentInterrupted] || !seen[domain.SubagentCompleted] || replayPause(time.Second) <= 30*time.Second {
		t.Fatal(seen)
	}
}
