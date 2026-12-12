package quota

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ZhaoJun233/sidexis/internal/config"
	"github.com/ZhaoJun233/sidexis/internal/domain"
)

func TestQuotaManagerHTTPTemplatesEnvAndLocalBudget(t *testing.T) {
	var newAPIMethod, openRouterAuth, customHeader string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/user/self":
			newAPIMethod = r.Method
			w.Header().Set("Content-Type", "application/json")
			// 500,000 quota = $1 USD => remaining=$8, used=$2, limit=$10
			_, _ = w.Write([]byte(`{"success":true,"data":{"quota":4000000,"used_quota":1000000}}`))
		case "/openrouter":
			openRouterAuth = r.Header.Get("Authorization")
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"data":{"usage":12.5,"limit":25.0,"limit_remaining":12.5}}`))
		case "/custom":
			customHeader = r.Header.Get("X-API-Key")
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"result":{"metrics":{"used":85,"limit":100,"reset_at":"2026-12-12T00:00:00Z"}}}`))
		default:
			w.WriteHeader(http.StatusInternalServerError)
		}
	}))
	defer srv.Close()

	now := time.Date(2026, 12, 11, 15, 0, 0, 0, time.UTC)
	cfg := config.DefaultConfig()
	cfg.QuotaRules = []config.QuotaRuleRecord{
		{
			ID:              "r-newapi",
			Name:            "中转 New-API",
			Enabled:         true,
			Scope:           "claude",
			Kind:            config.QuotaKindNewAPI,
			Endpoint:        srv.URL + "/api/user/self",
			EncryptedSecret: "enc:newapi-tok",
			WarnThreshold:   0.80,
			RedThreshold:    0.95,
		},
		{
			ID:            "r-openrouter",
			Name:          "OpenRouter",
			Enabled:       true,
			Scope:         config.QuotaScopeGlobal,
			Kind:          config.QuotaKindOpenRouter,
			Endpoint:      srv.URL + "/openrouter",
			SecretEnv:     "${TEST_OR_KEY}",
			WarnThreshold: 0.80,
			RedThreshold:  0.95,
		},
		{
			ID:            "r-custom",
			Name:          "自定义中转",
			Enabled:       true,
			Scope:         "codex",
			Kind:          config.QuotaKindCustomHTTP,
			Endpoint:      srv.URL + "/custom",
			AuthHeader:    "X-API-Key",
			SecretEnv:     "TEST_CUSTOM_KEY",
			UsedPath:      "result.metrics.used",
			LimitPath:     "result.metrics.limit",
			ResetAtPath:   "result.metrics.reset_at",
			WarnThreshold: 0.80,
			RedThreshold:  0.95,
		},
		{
			ID:            "r-budget",
			Name:          "每日美元预算",
			Enabled:       true,
			Scope:         config.QuotaScopeGlobal,
			Kind:          config.QuotaKindLocalBudget,
			BudgetPeriod:  config.BudgetPeriodDaily,
			BudgetMetric:  config.BudgetMetricCostUSD,
			BudgetLimit:   10.0,
			WarnThreshold: 0.80,
			RedThreshold:  0.95,
		},
	}

	mgr := NewManager(cfg, Options{
		Client: srv.Client(),
		Clock:  func() time.Time { return now },
		Decrypt: func(enc string) (string, error) {
			if enc == "enc:newapi-tok" {
				return "secret-newapi", nil
			}
			return "", nil
		},
		EnvLookup: func(k string) string {
			if k == "TEST_OR_KEY" {
				return "or-env-secret"
			}
			if k == "TEST_CUSTOM_KEY" {
				return "custom-raw-key"
			}
			return ""
		},
		BudgetUsage: func(_ context.Context, _ config.Config, period, scope string) (float64, int64) {
			return 9.6, 120_000
		},
	})

	items := mgr.PollOnce(context.Background(), true)
	if len(items) != 4 {
		t.Fatalf("期望返回 4 条额度结果，实际 %d", len(items))
	}
	if newAPIMethod != http.MethodGet {
		t.Fatalf("必须严格使用只读 GET，实际 %s", newAPIMethod)
	}
	if openRouterAuth != "Bearer or-env-secret" {
		t.Fatalf("OpenRouter Authorization 异常: %q", openRouterAuth)
	}
	if customHeader != "custom-raw-key" {
		t.Fatalf("自定义 Header 异常: %q", customHeader)
	}

	byID := make(map[string]domain.QuotaItemView)
	for _, it := range items {
		byID[it.ID] = it
	}
	if byID["r-newapi"].Used != 2.0 || byID["r-newapi"].Limit != 10.0 || byID["r-newapi"].Status != "ok" {
		t.Fatalf("New-API 解析不匹配: %+v", byID["r-newapi"])
	}
	if byID["r-openrouter"].Used != 12.5 || byID["r-openrouter"].Remaining != 12.5 {
		t.Fatalf("OpenRouter 解析不匹配: %+v", byID["r-openrouter"])
	}
	if byID["r-custom"].Status != "warn" || byID["r-custom"].ResetAtMs == 0 {
		t.Fatalf("自定义 HTTP 85%% 应触发 warn 且解析 reset_at: %+v", byID["r-custom"])
	}
	if byID["r-budget"].Status != "critical" || byID["r-budget"].Used != 9.6 {
		t.Fatalf("本地预算 96%% 应触发 critical: %+v", byID["r-budget"])
	}
}

func TestQuotaManagerSilentBackoffOnFailure(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer srv.Close()

	now := time.Date(2026, 12, 11, 16, 0, 0, 0, time.UTC)
	cfg := config.DefaultConfig()
	cfg.QuotaRules = []config.QuotaRuleRecord{
		{
			ID:       "r-fail",
			Name:     "故障中转",
			Enabled:  true,
			Scope:    config.QuotaScopeGlobal,
			Kind:     config.QuotaKindNewAPI,
			Endpoint: srv.URL + "/broken",
		},
	}

	mgr := NewManager(cfg, Options{
		Client: srv.Client(),
		Clock:  func() time.Time { return now },
	})

	first := mgr.PollOnce(context.Background(), false)
	if len(first) != 1 || first[0].Status != "error" || first[0].ErrorMessage == "" {
		t.Fatalf("失败时应返回温和 error 态: %+v", first)
	}
	if hits.Load() != 1 {
		t.Fatalf("期望首次请求 1 次，实际 %d", hits.Load())
	}

	// 10 秒后非强制轮询应命中静默退避，不再发 HTTP 请求
	now = now.Add(10 * time.Second)
	_ = mgr.PollOnce(context.Background(), false)
	if hits.Load() != 1 {
		t.Fatalf("退避期内不应重复打接口，实际 %d", hits.Load())
	}

	// 手动强制刷新应绕过退避
	_ = mgr.PollOnce(context.Background(), true)
	if hits.Load() != 2 {
		t.Fatalf("手动刷新应绕过退避立即请求，实际 %d", hits.Load())
	}
}
