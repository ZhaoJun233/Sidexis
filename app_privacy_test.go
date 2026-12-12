package main

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ZhaoJun233/sidexis/internal/config"
	"github.com/ZhaoJun233/sidexis/internal/domain"
	"github.com/ZhaoJun233/sidexis/internal/win32"
)

func TestPrivacyQuotaPersistence(t *testing.T) {
	app := NewApp(false, "")
	app.disableNative = true
	app.cfg = config.DefaultConfig()
	app.cfgPath = filepath.Join(t.TempDir(), "config.json")
	const endpoint = "https://example.invalid/Users/Demo/budget"
	cipher, err := win32.ProtectString("synthetic-only")
	if err != nil {
		t.Fatal(err)
	}
	app.cfg.QuotaRules = []config.QuotaRuleRecord{{ID: "demo", Name: "/Users/Demo/name", Enabled: true, Scope: "global", Kind: config.QuotaKindCustomHTTP, Endpoint: endpoint, EncryptedSecret: cipher}, {ID: "other", Kind: config.QuotaKindOpenRouter, Enabled: true, Name: "other"}}
	for index, raw := range []string{`{"privacyMode":true}`, `{"quotaChange":{"id":"demo","enabled":false}}`, `{"quotaChange":{"id":"demo","enabled":true}}`, `{"quotaRules":[{"id":"demo","name":"/Users/<user>/name","endpoint":"https://example.invalid/Users/<user>/budget","enabled":false,"clearSecret":true}]}`, `{"quotaChange":{"id":"other","remove":true}}`} {
		var patch config.Patch
		if err := json.Unmarshal([]byte(raw), &patch); err != nil {
			t.Fatal(err)
		}
		summary, err := app.UpdateConfig(patch)
		if err != nil {
			t.Fatal(err)
		}
		wire, _ := json.Marshal(summary)
		if strings.Contains(string(wire), "Demo") || strings.Contains(string(wire), cipher) || !summary.QuotaRules[0].HasSecret {
			t.Fatal("配置摘要不安全")
		}
		loaded, recovered, err := config.Load(app.cfgPath)
		if err != nil || recovered || len(loaded.QuotaRules) != map[bool]int{false: 2, true: 1}[index == 4] {
			t.Fatal(index, err)
		}
		rule := loaded.QuotaRules[0]
		if rule.Endpoint != endpoint || rule.Name != "/Users/Demo/name" || rule.Enabled != (index == 0 || index == 2) || rule.EncryptedSecret != cipher {
			t.Fatalf("第 %d 次更新破坏规则", index)
		}
	}
}

func TestMaskedTablesCannotReplaceOriginals(t *testing.T) {
	cfg := config.DefaultConfig()
	const original = "/Users/Demo/model"
	cfg.Agents = []domain.AgentSourceConfig{{ID: "codex-main", Kind: "codex", Name: original, LogDir: `D:\Users\Demo\.codex`, Enabled: true}}
	cfg.CustomPricing = []domain.ModelPricingRule{{Pattern: original, InputPerMTok: 2}}
	cfg.ModelWindowOverrides = map[string]int{original: 200000, "/Users/Other/model": 300000}
	cfg.PrivacyMode = true
	masked := cfg.BridgeSummary()
	for _, private := range []bool{true, false} {
		cfg.PrivacyMode = private
		next := cfg.ApplyPatch(config.Patch{Agents: &masked.Agents, CustomPricing: &masked.CustomPricing, ModelWindowOverrides: &masked.ModelWindowOverrides})
		if next.Agents[0].Name != original || next.Agents[0].LogDir != cfg.Agents[0].LogDir || next.CustomPricing[0].Pattern != original || len(next.ModelWindowOverrides) != 2 || next.ModelWindowOverrides[original] != 200000 {
			t.Fatal("摘要覆盖了原始配置", private)
		}
	}
}
