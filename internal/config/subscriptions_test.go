package config

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/ZhaoJun233/sidexis/internal/domain"
)

func TestStableSubscriptionPoolIdentity(t *testing.T) {
	cfg := DefaultConfig()
	now := time.Now().UTC()
	account := ""
	refresh := func(names ...string) map[string]string {
		now = now.Add(time.Second)
		var pools []string
		for _, name := range names {
			value := "17"
			if name == "Week" {
				value = "86"
			}
			pools = append(pools, `{"pool":"`+name+`","remaining":`+value+`,"unit":"percent"}`)
		}
		doc := `{"provider":"Antigravity","account":"work","observedAt":"` + now.Format(time.RFC3339Nano) + `","pools":[` + strings.Join(pools, ",") + `]}`
		if err := cfg.ChangeSubscription(SubscriptionChange{ID: account, Document: doc}, now); err != nil {
			t.Fatal(err)
		}
		sub := cfg.Subscriptions[0]
		account = sub.ID
		ids := map[string]string{}
		private := domain.RedactSnapshot(domain.AppSnapshot{Quotas: sub.Pools})
		for i, q := range sub.Pools {
			ids[q.Name] = q.ID
			if q.ID != private.Quotas[i].ID || strings.Contains(q.ID, q.Name) {
				t.Fatal(q.ID)
			}
		}
		return ids
	}
	original := refresh("Hour", "Week")
	for _, ids := range []map[string]string{refresh("Hour", "Week"), refresh("Week", "Hour"), refresh("NewPool", "Week", "Hour"), refresh("Hour")} {
		if ids["Hour"] != original["Hour"] {
			t.Fatal(ids)
		}
	}
	if ids := refresh("Week"); ids["Week"] == original["Hour"] || ids["Week"] == original["Week"] {
		t.Fatal(ids)
	}
	if ids := refresh("Hour", "Week"); ids["Hour"] == original["Hour"] {
		t.Fatal(ids)
	}
}

func TestSubscriptionValuePresenceAndRestart(t *testing.T) {
	cfg := DefaultConfig()
	doc := `{"provider":"Antigravity","account":"work","observedAt":"2026-12-11T11:48:00Z","pools":[{"pool":"A","remaining":null,"unit":"percent"},{"pool":"B","remaining":0,"unit":"percent"},{"pool":"C","remaining":0,"unit":"credits","limit":null}]}`
	if err := cfg.ChangeSubscription(SubscriptionChange{Document: doc}, time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)); err != nil {
		t.Fatal(err)
	}
	for i, want := range []domain.QuotaValueState{domain.QuotaValueMissing, domain.QuotaValueRatio, domain.QuotaValueExactOnly} {
		v := cfg.Subscriptions[0].Pools[i]
		if v.ValueState != want || v.Freshness != domain.QuotaFreshnessExpiring || v.AttemptState != domain.QuotaAttemptNone || v.Remaining != 0 || i == 1 && v.Ratio != 1 {
			t.Fatal(v)
		}
	}
	raw, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	var restored Config
	if err := json.Unmarshal(raw, &restored); err != nil {
		t.Fatal(err)
	}
	restored.Normalize()
	v := restored.Subscriptions[0].Pools[0]
	if v.ValueState != domain.QuotaValueMissing || v.Freshness != domain.QuotaFreshnessUnknown || v.UpdatedAtMs != 0 {
		t.Fatal(v)
	}
}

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
