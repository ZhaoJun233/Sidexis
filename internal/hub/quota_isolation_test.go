package hub

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/ZhaoJun233/sidexis/internal/config"
	"github.com/ZhaoJun233/sidexis/internal/domain"
)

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

func TestSubscriptionExpiryAndLateEndpoint(t *testing.T) {
	now := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	clk := newFakeClock(now)
	cfg := config.DefaultConfig()
	err := cfg.ChangeSubscription(config.SubscriptionChange{Document: `{"provider":"Antigravity","account":"fixtureUser","observedAt":"2026-12-11T11:58:00Z","pools":[{"pool":"privatePool","remaining":72,"unit":"percent"}]}`}, now)
	if err != nil {
		t.Fatal(err)
	}
	alerts := make(chan domain.AlertEvent, 8)
	h := New(Options{InitialConfig: cfg, Clock: clk.Now, AlertsOut: alerts})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go h.Run(ctx)
	cfg.PrivacyMode = true
	cfg.QuotaRevision++
	h.UpdateConfig(ctx, cfg)
	h.SetExternalQuotas(ctx, []domain.QuotaItemView{{ID: "old", Status: "critical", Ratio: 1}})
	snap := h.GetSnapshot(ctx)
	raw, _ := json.Marshal(snap)
	if strings.Contains(string(raw), "fixtureUser") || strings.Contains(string(raw), "privatePool") || len(snap.Quotas) != 1 || len(alerts) > 0 {
		t.Fatal(string(raw))
	}
	clk.Advance(16 * time.Minute)
	if q := h.GetSnapshot(ctx).Quotas[0]; q.Status != "stale" || q.Remaining != 0 {
		t.Fatal(q)
	}
}
