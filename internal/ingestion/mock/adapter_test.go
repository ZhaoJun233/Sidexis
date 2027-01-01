package mock

import (
	"context"
	"testing"
	"time"

	"github.com/ZhaoJun233/sidexis/internal/config"
	"github.com/ZhaoJun233/sidexis/internal/domain"
	"github.com/ZhaoJun233/sidexis/internal/hub"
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

func TestReplayThroughHub(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	h := hub.New(hub.Options{InitialConfig: config.DefaultConfig()})
	go h.Run(ctx)
	h.SetMockActive(ctx, true)
	out := make(chan domain.SessionEvent)
	go NewAdapter(Options{StepInterval: time.Millisecond}).Start(ctx, out)
	const primary = "mock-session-sidexis"
	var batch time.Time
	for {
		select {
		case <-ctx.Done():
			t.Fatal("回放未完成")
		case ev := <-out:
			if !ev.IsMock || ev.AdapterKind != "mock" || ev.SourceID != "mock" {
				t.Fatal(ev)
			}
			if ev.ID == "r1-meta-1" || ev.ID == "r1-usage-3" {
				batch = ev.Timestamp
			}
			if q := ev.QuotaUpdate; q != nil {
				if ev.Timestamp != batch || q.UpdatedAtMs > batch.UnixMilli() || q.ExpiresAtMs != q.UpdatedAtMs+900000 || q.ResetAtMs != 0 && q.ResetAtMs <= batch.UnixMilli() {
					t.Fatal("额度时间未按批次推导", q)
				}
				if q.AttemptState == domain.QuotaAttemptOK && q.LastAttemptAtMs != q.UpdatedAtMs {
					t.Fatal(q)
				}
			}
			h.Events() <- ev
			if ev.ID != "r1-usage-4" {
				continue
			}
		}
		break
	}
	h.SelectSession(ctx, primary)
	snap := h.GetSnapshot(ctx)
	if snap.ActiveSession == nil || snap.ActiveSession.ID != primary || len(snap.Config.Subscriptions) != 0 || len(snap.Quotas) != 6 {
		t.Fatal(snap.ActiveSession, snap.Config.Subscriptions, snap.Quotas)
	}
	rows := snap.ActiveSession.Requests
	for _, row := range rows {
		if !row.IsMock || row.TotalDurationMs <= 0 {
			t.Fatal(row)
		}
	}
	k := domain.ComputeQueryKPI(rows)
	if len(rows) < 20 || k.P95DurationMs != 24500 || k.MaxDurationMs != 36800 || k.ErrorRequests != 5 || k.ErrorRate != 5.0/21 || k.AvgDurationMs <= 0 || k.CacheHitRate <= 0 || k.TotalCostUSD <= 0 {
		t.Fatal(k)
	}
	want := domain.ErrorCategoryCounts{RateLimit: 1, Timeout: 1, ToolFailure: 1, PermissionDenied: 1, ContextLimit: 1}
	if got := domain.CountRequestErrors(rows); got != want {
		t.Fatal(got)
	}
	logs := map[domain.ErrorCategory]int{}
	for _, l := range snap.ActiveSession.Logs {
		if l.IsError && l.IsMock {
			logs[l.ErrorCategory]++
		}
	}
	for _, cat := range []domain.ErrorCategory{domain.ErrorRateLimit, domain.ErrorTimeout, domain.ErrorToolFailure, domain.ErrorPermissionDenied, domain.ErrorContextLimit} {
		if logs[cat] != 1 {
			t.Fatal(logs)
		}
	}
	pools := map[string]domain.QuotaItemView{}
	for _, q := range snap.Quotas {
		if q.Scope != "mock" || q.Source != "模拟数据" || q.ValueState != domain.QuotaValueRatio || q.ExpiresAtMs == 0 || q.LastAttemptAtMs == 0 {
			t.Fatal(q)
		}
		pools[q.ID] = q
	}
	if pools["mock:primary:5h"].Freshness != domain.QuotaFreshnessFresh || pools["mock:primary:week"].Freshness != domain.QuotaFreshnessExpiring {
		t.Fatal(pools)
	}
	if q := pools["mock:second:5h"]; q.Freshness != domain.QuotaFreshnessExpired || q.Ratio != .14 || q.Remaining != 86 || q.AttemptState != domain.QuotaAttemptOK {
		t.Fatal(q)
	}
	if q := pools["mock:relay:balance"]; q.AttemptState != domain.QuotaAttemptFailed || q.ErrorCode != "timeout" || q.ConsecutiveErrors != 2 || q.LastAttemptAtMs-q.UpdatedAtMs != 240000 || q.Remaining != 38 || q.Ratio != .24 {
		t.Fatal(q)
	}
	h.SetMockActive(ctx, false)
	h.ClearSourceSessions(ctx, "mock")
	if s := h.GetSnapshot(ctx); len(s.Quotas) != 0 || len(s.Sessions) != 0 || s.MockActive {
		t.Fatal(s)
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
