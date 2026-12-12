package config

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestSubscriptionImportRefreshRemove(t *testing.T) {
	now := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	doc := `{"provider":"Antigravity","account":"work","observedAt":"2026-12-11T11:58:00Z","pools":[{"pool":"Gemini","models":["Flash","Pro"],"remaining":0,"unit":"percent"},{"pool":"other","unit":"requests"}]}`
	cfg := DefaultConfig()
	add := func(id, raw string) error {
		return cfg.ChangeSubscription(SubscriptionChange{ID: id, Document: raw}, now)
	}
	for _, data := range []string{doc, strings.Replace(doc, "work", "home", 1)} {
		if err := add("", data); err != nil {
			t.Fatal(err)
		}
	}
	a, b := cfg.Subscriptions[0], cfg.Subscriptions[1]
	if a.ID == b.ID || !a.Pools[0].Shared || a.Pools[0].Ratio != 1 || a.Pools[1].Status != "unknown" {
		t.Fatal(a, b)
	}
	for _, bad := range []string{doc, doc + doc, strings.Replace(doc, "work", "home", 1), strings.Replace(doc, "11:58", "12:58", 1), strings.Replace(doc, "work", "sk-abcdefghijklmnop", 1), strings.Replace(doc, "\"remaining\":0", "\"remaining\":101", 1), strings.Replace(doc, "\"remaining\":0", "\"token\":123", 1)} {
		if add(a.ID, strings.Replace(bad, "11:58", "11:59", 1)) == nil && bad != doc {
			t.Fatal(bad)
		}
	}
	if add(a.ID, doc) == nil || add("", doc) == nil {
		t.Fatal("旧快照或重复别名被接受")
	}
	fresh := strings.Replace(strings.Replace(doc, "11:58", "12:00", 1), "\"remaining\":0", "\"remaining\":50", 1)
	if err := add(a.ID, fresh); err != nil || cfg.Subscriptions[0].Pools[0].Ratio != .5 || cfg.Subscriptions[1].Pools[0].Ratio != 1 {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(cfg)
	if strings.Contains(string(raw), "Flash") || strings.Contains(string(raw), "remaining\"") {
		t.Fatal("快照被持久化")
	}
	cfg.PrivacyMode = true
	if add("", strings.Replace(doc, "work", "new", 1)) == nil {
		t.Fatal("隐私模式允许导入")
	}
	if err := cfg.ChangeSubscription(SubscriptionChange{ID: a.ID, Remove: true}, now); err != nil || len(cfg.Subscriptions) != 1 || cfg.Subscriptions[0].ID != b.ID {
		t.Fatal(err)
	}
}

func TestQuotaEndpointCannotInheritSecret(t *testing.T) {
	cfg := DefaultConfig()
	cfg.QuotaRules = []QuotaRuleRecord{{ID: "same", Kind: QuotaKindCustomHTTP, Endpoint: "https://one.invalid", EncryptedSecret: "fixture"}}
	rules := []QuotaRulePatch{{ID: "same", Kind: QuotaKindCustomHTTP, Endpoint: "https://two.invalid"}}
	if cfg.ApplyPatch(Patch{QuotaRules: &rules}).QuotaRules[0].EncryptedSecret != "" {
		t.Fatal("新端点继承旧凭据")
	}
}
