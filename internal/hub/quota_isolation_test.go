package hub

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/ZhaoJun233/sidexis/internal/config"
	"github.com/ZhaoJun233/sidexis/internal/domain"
	"github.com/ZhaoJun233/sidexis/internal/query"
)

func TestMockDisplayNameUsesRealIdentityAndBudget(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	now := time.Date(2026, 12, 11, 12, 0, 0, 0, time.Local)
	clock := func() time.Time { return now }
	cfg := config.DefaultConfig()
	cfg.Agents, cfg.MockMode = nil, true
	cfg.SessionAliases = map[string]string{"real": "真实别名"}
	h := New(Options{InitialConfig: cfg, Clock: clock})
	go h.Run(ctx)
	h.SetMockActive(ctx, true)
	for _, demo := range []bool{false, true} {
		ev := domain.SessionEvent{Source: "mock", AdapterKind: "claude", SourceID: "real-id", SessionID: "real", Timestamp: now}
		if demo {
			ev.IsMock, ev.AdapterKind, ev.SourceID, ev.SessionID = true, "mock", "mock", "demo"
		}
		ev.Type, ev.Error = domain.EventError, &domain.ErrorPayload{Message: "timeout"}
		h.Events() <- ev
		ev.Type, ev.RequestMetric = domain.EventRequestMetric, &domain.RequestMetricPayload{RequestID: "req", Model: "claude-sonnet-4-5", InputTokens: 1200, Status: "ok"}
		h.Events() <- ev
		ev.Type, ev.QuotaUpdate = domain.EventQuotaUpdate, &domain.QuotaUpdatePayload{ID: ev.SessionID, Scope: "mock", ProviderKind: "subscription", Limit: 100, Remaining: 70}
		h.Events() <- ev
	}
	h.SetMockSessionAlias(ctx, "real", "模拟别名")
	h.SelectSession(ctx, "real")
	s := h.GetSnapshot(ctx)
	if len(s.Quotas) != 1 || s.Quotas[0].ID != "demo" || len(s.Config.Subscriptions) != 0 || len(s.Sessions) != 2 {
		t.Fatal(s)
	}
	a := s.ActiveSession
	if a == nil || a.IsMock || a.Name != "真实别名" || len(a.Logs) != 1 || a.Logs[0].IsMock || len(a.Requests) != 1 || a.Requests[0].IsMock || a.Requests[0].CostUSD <= 0 {
		t.Fatal(a)
	}
	_, _, exists, isMock := h.GetSessionIdentity(ctx, "real")
	if !exists || isMock {
		t.Fatal("真实会话身份错误")
	}
	h.HideSession(ctx, "real", config.HiddenSessionRecord{Source: "mock", HiddenAtMs: now.UnixMilli()}, isMock)
	svc := query.NewService(query.Options{LiveProvider: h.GetAllSessionRequests, Clock: clock})
	if usage, err := svc.ComputeBudgetUsage(ctx, cfg, config.BudgetPeriodDaily, config.QuotaScopeGlobal); err != nil || usage.Truncated || usage.TotalTokens != 1200 || usage.CostUSD != a.Requests[0].CostUSD {
		t.Fatal(usage, err)
	}
	h.SetMockActive(ctx, false)
	h.ClearSourceSessions(ctx, "mock")
	s = h.GetSnapshot(ctx)
	if len(s.Quotas) != 0 || len(s.Config.HiddenSessions) != 1 || s.Config.HiddenSessions[0].SessionID != "real" {
		t.Fatal(s)
	}
	h.RestoreHiddenSession(ctx, "real")
	h.SelectSession(ctx, "real")
	if s = h.GetSnapshot(ctx); len(s.Sessions) != 1 || s.ActiveSession == nil || s.ActiveSession.Name != "真实别名" || len(s.ActiveSession.Requests) != 1 || len(s.ActiveSession.Logs) != 1 {
		t.Fatal(s)
	}
}

func TestStoppedMockRejectsLateEventsUntilRestart(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	h := New(Options{InitialConfig: config.DefaultConfig()})
	go h.Run(ctx)
	h.SetMockActive(ctx, true)
	h.SetMockActive(ctx, false)
	ev := domain.SessionEvent{IsMock: true, AdapterKind: "mock", Source: "演示", SessionID: "late", Type: domain.EventQuotaUpdate, QuotaUpdate: &domain.QuotaUpdatePayload{ID: "late"}}
	for _, clear := range []bool{false, true} {
		if clear {
			h.ClearSourceSessions(ctx, "mock")
		}
		h.Events() <- ev
		h.Events() <- domain.SessionEvent{IsMock: true, SessionID: "late-request", Type: domain.EventRequestMetric, RequestMetric: &domain.RequestMetricPayload{RequestID: "late"}}
		if s := h.GetSnapshot(ctx); s.MockActive || len(s.Sessions) != 0 || len(s.Quotas) != 0 || len(h.GetAllSessionRequests(ctx, "")) != 0 {
			t.Fatal(s)
		}
	}
	h.SetMockActive(ctx, true)
	h.Events() <- ev
	if s := h.GetSnapshot(ctx); !s.MockActive || len(s.Sessions) != 1 || len(s.Quotas) != 1 || s.Quotas[0].Scope != "mock" {
		t.Fatal(s)
	}
}

func TestSameModelAcrossChannelsDoesNotInheritSubscription(t *testing.T) {
	now := time.Now()
	alerts := make(chan domain.AlertEvent, 8)
	h := New(Options{InitialConfig: config.DefaultConfig(), AlertsOut: alerts})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go h.Run(ctx)
	for _, sid := range []string{"first", "relay"} {
		h.Events() <- domain.SessionEvent{ID: sid, Source: "codex", SessionID: sid, Type: domain.EventTokenUsage, Timestamp: now, TokenUsage: &domain.TokenUsagePayload{MessageID: sid, Model: "gpt-5", InputTokens: 5}}
		if sid == "first" {
			h.Events() <- domain.SessionEvent{ID: "limit", Source: "codex", SessionID: sid, Type: domain.EventQuotaUpdate, Timestamp: now, QuotaUpdate: &domain.QuotaUpdatePayload{ID: "native:codex:primary", ProviderKind: "native", Scope: "codex", Ratio: .99}}
		}
	}
	h.SetExternalQuotas(ctx, []domain.QuotaItemView{{ID: "balance", ProviderKind: "new_api", Scope: "codex", Status: "ok"}})
	snap := h.GetSnapshot(ctx)
	if len(snap.Quotas) != 1 || snap.Quotas[0].ID != "balance" || len(alerts) != 0 {
		t.Fatalf("未经账号确认的额度混入中转余额或触发告警: %+v, 告警 %d", snap.Quotas, len(alerts))
	}
}

func TestSubscriptionExpiryWithHistory(t *testing.T) {
	q := expiredSubscription(t, `"remaining":72,"unit":"percent"`)
	if q.ValueState != domain.QuotaValueRatio || q.Remaining != 72 || q.Limit != 100 || q.Used != 28 || q.Ratio != .28 {
		t.Fatal(q)
	}
	q = expiredSubscription(t, `"remaining":19,"unit":"credits"`)
	if q.ValueState != domain.QuotaValueExactOnly || q.Remaining != 19 || q.Limit != 0 || q.Ratio != 0 {
		t.Fatal(q)
	}
}

func TestSubscriptionExpiryWithoutHistory(t *testing.T) {
	q := expiredSubscription(t, `"remaining":null,"unit":"percent"`)
	if q.ValueState != domain.QuotaValueMissing || q.Remaining != 0 || q.Limit != 0 || q.Used != 0 || q.Ratio != 0 {
		t.Fatal(q)
	}
}

func expiredSubscription(t *testing.T, values string) domain.QuotaItemView {
	t.Helper()
	now := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	clk := newFakeClock(now)
	cfg := config.DefaultConfig()
	err := cfg.ChangeSubscription(config.SubscriptionChange{Document: `{"provider":"Antigravity","account":"fixtureUser","observedAt":"2026-12-11T11:58:00Z","pools":[{"pool":"privatePool",` + values + `}]}`}, now)
	if err != nil {
		t.Fatal(err)
	}
	alerts := make(chan domain.AlertEvent, 8)
	snapshots := make(chan domain.AppSnapshot, 4)
	h := New(Options{InitialConfig: cfg, Clock: clk.Now, AlertsOut: alerts, TickInterval: time.Hour, ThrottleInterval: time.Hour,
		OnSnapshot: func(s domain.AppSnapshot) { snapshots <- s }})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go h.Run(ctx)
	cfg.PrivacyMode = true
	cfg.QuotaRevision++
	h.UpdateConfig(ctx, cfg)
	h.SetExternalQuotas(ctx, []domain.QuotaItemView{{ID: "old", Status: "critical", Ratio: 1}})
	snap := <-snapshots
	raw, err := json.Marshal(snap)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "fixtureUser") || strings.Contains(string(raw), "privatePool") || len(snap.Quotas) != 1 || len(alerts) > 0 {
		t.Fatal(string(raw))
	}
	if snap.Quotas[0].Freshness != domain.QuotaFreshnessFresh {
		t.Fatal(snap.Quotas)
	}
	clk.Advance(16 * time.Minute)
	h.TickNow(ctx)
	select {
	case pushed := <-snapshots:
		if len(pushed.Quotas) != 1 || pushed.Quotas[0].Status != "stale" || pushed.Quotas[0].Freshness != domain.QuotaFreshnessExpired || len(alerts) != 0 {
			t.Fatal(pushed.Quotas)
		}
		return pushed.Quotas[0]
	default:
		t.Fatal("休眠后未推送订阅过期快照")
		return domain.QuotaItemView{}
	}
}

func TestExternalQuotaBatchRevision(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.QuotaRevision = 7
	alerts := make(chan domain.AlertEvent, 4)
	h := New(Options{InitialConfig: cfg, AlertsOut: alerts})
	ctx := t.Context()
	go h.Run(ctx)
	items := []domain.QuotaItemView{{ID: "current", ProviderKind: "new_api", Status: "ok", Limit: 100, UpdatedAtMs: time.Now().UnixMilli()}}
	h.SetExternalQuotaBatch(domain.QuotaBatch{Revision: 7, Items: items})
	items[0].ID = "mutated"
	late := domain.QuotaItemView{ID: "late", Revision: 7, Status: "critical", Limit: 100, Ratio: 1, UpdatedAtMs: time.Now().UnixMilli()}
	for _, batch := range []domain.QuotaBatch{{Revision: 6}, {Revision: 6, Items: []domain.QuotaItemView{late}}, {Revision: 8}} {
		h.SetExternalQuotaBatch(batch)
		if got := h.GetSnapshot(ctx).Quotas; len(got) != 1 || got[0].ID != "current" || len(alerts) != 0 {
			t.Fatalf("错误版本覆盖当前额度: %+v", got)
		}
	}
	h.SetExternalQuotas(ctx, nil)
	if got := h.GetSnapshot(ctx).Quotas; len(got) != 1 || got[0].ID != "current" {
		t.Fatal(got)
	}
	h.SetExternalQuotaBatch(domain.QuotaBatch{Revision: 7})
	if got := h.GetSnapshot(ctx).Quotas; len(got) != 0 {
		t.Fatal(got)
	}
}

func TestExternalQuotaTimerTransitions(t *testing.T) {
	for _, kind := range []string{"new_api", "local_budget"} {
		t.Run(kind, func(t *testing.T) {
			ctx := t.Context()
			clk := newFakeClock(time.Unix(1000, 0))
			alerts := make(chan domain.AlertEvent, 4)
			snapshots := make(chan domain.AppSnapshot, 8)
			h := New(Options{InitialConfig: config.DefaultConfig(), Clock: clk.Now, AlertsOut: alerts,
				TickInterval: time.Hour, ThrottleInterval: time.Hour, OnSnapshot: func(s domain.AppSnapshot) { snapshots <- s }})
			go h.Run(ctx)
			q := domain.QuotaItemView{ID: kind, ProviderKind: kind, Status: "critical", ValueState: domain.QuotaValueRatio,
				Used: 99, Limit: 100, Remaining: 1, Ratio: .99, UpdatedAtMs: clk.Now().UnixMilli(),
				ExpiresAtMs: clk.Now().Add(3 * time.Minute).UnixMilli(), ResetAtMs: clk.Now().Add(5 * time.Minute).UnixMilli()}
			if kind == "new_api" {
				q.AttemptState, q.ErrorCode = domain.QuotaAttemptFailed, "timeout"
				q.LastAttemptAtMs, q.ConsecutiveErrors = q.UpdatedAtMs+1, 2
			} else {
				q.AttemptState = domain.QuotaAttemptNone
				q.Status, q.Used, q.Remaining, q.Ratio = "ok", 10, 90, .1
			}
			check := func(freshness domain.QuotaFreshness, reset bool) {
				t.Helper()
				want := q
				want.Freshness, want.ResetPassed = freshness, reset
				if freshness == domain.QuotaFreshnessExpired {
					want.Status = "stale"
				}
				select {
				case s := <-snapshots:
					if len(s.Quotas) != 1 || s.Quotas[0] != want || len(alerts) != 0 {
						t.Fatalf("got %+v, want %+v, alerts %d", s.Quotas, want, len(alerts))
					}
				default:
					t.Fatalf("未推送 %s, reset=%v", freshness, reset)
				}
			}
			h.SetExternalQuotaBatch(domain.QuotaBatch{Items: []domain.QuotaItemView{q}})
			check(domain.QuotaFreshnessFresh, false)
			if kind == "local_budget" {
				clk.Advance(2 * time.Minute)
				h.TickNow(ctx)
				check(domain.QuotaFreshnessExpiring, false)
				clk.Advance(2 * time.Minute)
			} else {
				clk.Advance(4 * time.Minute)
			}
			h.TickNow(ctx)
			check(domain.QuotaFreshnessExpired, false)
			clk.Advance(time.Minute)
			h.TickNow(ctx)
			check(domain.QuotaFreshnessExpired, true)
			h.TickNow(ctx)
			if len(snapshots) != 0 {
				t.Fatal("状态未变时重复推送")
			}
		})
	}
}

func TestExternalQuotaZeroRemaining(t *testing.T) {
	alerts := make(chan domain.AlertEvent, 4)
	h := New(Options{InitialConfig: config.DefaultConfig(), AlertsOut: alerts})
	ctx := t.Context()
	go h.Run(ctx)
	q := domain.QuotaItemView{ID: "balance", ProviderKind: "new_api", Status: "critical", UpdatedAtMs: time.Now().UnixMilli(),
		ValueState: domain.QuotaValueMissing, Used: 100, Limit: 100, Remaining: 0, Ratio: 1}
	h.SetExternalQuotaBatch(domain.QuotaBatch{Items: []domain.QuotaItemView{q}})
	if got := h.GetSnapshot(ctx).Quotas[0]; got.ValueState != domain.QuotaValueMissing || got.Limit != 0 || got.Ratio != 0 || len(alerts) != 0 {
		t.Fatal(got)
	}
	q.ValueState = domain.QuotaValueRatio
	h.SetExternalQuotaBatch(domain.QuotaBatch{Items: []domain.QuotaItemView{q}})
	got := h.GetSnapshot(ctx).Quotas[0]
	if got.ValueState != domain.QuotaValueRatio || got.Remaining != 0 || got.Ratio != 1 || len(alerts) != 1 || (<-alerts).Kind != domain.AlertQuotaCritical {
		t.Fatal(got)
	}
}

func TestQuotaAlertEligibility(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*domain.QuotaItemView)
		want   bool
	}{
		{"zero remaining", func(*domain.QuotaItemView) {}, true},
		{"expiring", func(q *domain.QuotaItemView) { q.Freshness = domain.QuotaFreshnessExpiring }, true},
		{"subscription", func(q *domain.QuotaItemView) { q.ProviderKind = "subscription" }, false},
		{"missing", func(q *domain.QuotaItemView) { q.ValueState = domain.QuotaValueMissing }, false},
		{"exact only", func(q *domain.QuotaItemView) { q.ValueState = domain.QuotaValueExactOnly }, false},
		{"expired", func(q *domain.QuotaItemView) { q.Freshness = domain.QuotaFreshnessExpired }, false},
		{"unknown", func(q *domain.QuotaItemView) { q.Freshness = domain.QuotaFreshnessUnknown }, false},
		{"failed", func(q *domain.QuotaItemView) { q.AttemptState = domain.QuotaAttemptFailed }, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			q := domain.QuotaItemView{ID: "balance", ProviderKind: "new_api", Status: "critical", ValueState: domain.QuotaValueRatio,
				Freshness: domain.QuotaFreshnessFresh, AttemptState: domain.QuotaAttemptOK, Used: 100, Limit: 100, Remaining: 0, Ratio: 1}
			tc.change(&q)
			got := NewAlertEvaluator().EvaluateQuota(q, "", time.Now())
			if (got != nil) != tc.want || got != nil && got.Kind != domain.AlertQuotaCritical {
				t.Fatalf("告警结果不符: %+v", got)
			}
		})
	}
}
