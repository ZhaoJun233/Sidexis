package main

import (
	"encoding/json"
	"github.com/ZhaoJun233/sidexis/internal/query"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ZhaoJun233/sidexis/internal/config"
	"github.com/ZhaoJun233/sidexis/internal/domain"
	"github.com/ZhaoJun233/sidexis/internal/notify"
	"github.com/ZhaoJun233/sidexis/internal/quota"
	"github.com/ZhaoJun233/sidexis/internal/win32"
)

func TestPrivacyQuotaPersistence(t *testing.T) {
	app := NewApp(false, "")
	app.disableNative = true
	app.cfg = config.DefaultConfig()
	app.cfgPath = filepath.Join(t.TempDir(), "config.json")
	const endpoint = "https://example.invalid/quota"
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

func TestPrivateClassificationAndGenerations(t *testing.T) {
	a := metricsApp(t)
	a.hub.Events() <- domain.SessionEvent{SessionID: "session-secret", Source: "mock", AdapterKind: "codex", SourceID: "source-secret", Type: domain.EventError, Error: &domain.ErrorPayload{Message: "private@example.org", HTTPCode: 403, Detail: `D:\private`}}
	if !a.TogglePrivacy() {
		t.Fatal("隐私切换失败")
	}
	snap := a.GetSnapshot()
	if len(snap.ActiveSession.Logs) == 0 || snap.ActiveSession.Logs[0].ErrorCategory != domain.ErrorPermissionDenied || snap.ViewGeneration == 0 {
		t.Fatal(snap.ActiveSession.Logs)
	}
	q, err := a.QueryRequests("current", false)
	if err != nil || q.SnapshotGeneration == 0 || len(q.Items) != 4 || q.KPI.ErrorRequests != 2 {
		t.Fatal(q, err)
	}
	if domain.CountRequestErrors(q.Items).Timeout != 1 {
		t.Fatal(q.Items)
	}
	raw, err := json.Marshal([]any{snap, q})
	if err != nil || strings.Contains(string(raw), "private") || strings.Contains(string(raw), "test-model") {
		t.Fatal("隐私投影残留原文", err)
	}
	bad := domain.RedactQueryResult(domain.QueryResult{SnapshotGeneration: 17, Truncated: true, Items: []domain.RequestMetricView{{ErrorCategory: "untrusted"}}})
	if bad.SnapshotGeneration != 17 || !bad.Truncated || bad.Items[0].ErrorCategory != "" {
		t.Fatal(bad)
	}
}

func TestPrivacyRoundTripRejectsLateQueryAndCancelsSync(t *testing.T) {
	a := NewApp(false, "")
	a.cfg = config.DefaultConfig()
	a.disableNative = true
	a.runCtx = t.Context()
	started, resume := make(chan struct{}), make(chan struct{})
	a.querySvc = query.NewService(query.Options{Clock: func() time.Time { close(started); <-resume; return time.Now() }})
	a.mu.Lock()
	syncCtx, finish := a.beginSyncLocked()
	a.mu.Unlock()
	defer finish()
	done := make(chan error, 1)
	go func() { _, err := a.QueryRequests("current", false); done <- err }()
	<-started
	on := a.TogglePrivacy()
	off := a.TogglePrivacy()
	close(resume)
	if err := <-done; err == nil || !on || off || syncCtx.Err() == nil {
		t.Fatal("跨隐私切换请求未失效", err)
	}
}

func TestQuotaPrivacyGate(t *testing.T) {
	app := NewApp(false, "")
	app.disableNative = true
	app.cfg = config.DefaultConfig()
	app.cfgPath = filepath.Join(t.TempDir(), "config.json")
	app.quotaMgr = quota.NewManager(app.cfg, quota.Options{})
	app.alertsCh = make(chan domain.AlertEvent, 2)
	app.alertsCh <- domain.AlertEvent{Body: "private@example.com"}
	app.notifier = notify.New(notify.Options{})
	if !app.TogglePrivacy() || len(app.alertsCh) != 0 || !strings.Contains(app.RefreshQuotas(), "本地预算") || app.viewGeneration != 1 {
		t.Fatal("隐私联动失败")
	}
	if app.RenameSession("s1", "会话 · 1") == nil {
		t.Fatal("隐私占位不应写入别名")
	}
	if app.TogglePrivacy() || app.viewGeneration != 2 || app.RefreshQuotas() != "已请求刷新" {
		t.Fatal("隐私关闭未同步")
	}
	if app.RenameSession("s1", "会话 · 1") == nil {
		t.Fatal("退出后旧占位不应写入别名")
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
