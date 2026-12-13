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

func TestMockSubscriptions(t *testing.T) {
	accounts := map[string]string{}
	pools := map[string]string{}
	for _, batch := range buildScenarioSteps(1) {
		for _, ev := range batch {
			q := ev.QuotaUpdate
			if q == nil {
				continue
			}
			if q.Scope != "mock" {
				t.Fatal("退出演示后仍会保留额度", q)
			}
			if q.ProviderKind != "subscription" {
				continue
			}
			if q.AccountID == "" || q.Account == "" || q.Provider == "" || q.ResetAtMs <= 0 || q.Remaining+q.Used != q.Limit {
				t.Fatal(q)
			}
			if prev, ok := pools[q.ID]; ok && prev != q.AccountID {
				t.Fatal("额度更新时账号发生变化", q)
			}
			pools[q.ID] = q.AccountID
			accounts[q.AccountID] = q.Provider
		}
	}
	if len(accounts) != 3 || len(pools) != 4 || accounts["demo01"] != accounts["demo02"] || accounts["demo03"] == accounts["demo01"] {
		t.Fatal(accounts, pools)
	}
}
