package quota

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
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
		BudgetUsage: func(_ context.Context, _ config.Config, period, scope string) (domain.BudgetUsage, error) {
			return domain.BudgetUsage{CostUSD: 9.6, TotalTokens: 120_000}, nil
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

func TestBatchRevisionDoesNotWrap(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.QuotaRevision = 1<<63 - 1
	m := NewManager(cfg, Options{})
	var revisions []int64
	m.SetBatchCallback(func(b domain.QuotaBatch) { revisions = append(revisions, b.Revision) })
	m.PollOnce(t.Context(), false)
	cfg.QuotaRevision++
	m.UpdateConfig(cfg)
	m.PollOnce(t.Context(), false)
	if len(revisions) != 1 || revisions[0] != 1<<63-1 {
		t.Fatal(revisions)
	}
}

func TestCancelDuringRedirect(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cfg := externalConfig()
		cfg.QuotaAutoPollEnabled = true
		var hits atomic.Int32
		client := &http.Client{Transport: quotaTransport(func(*http.Request) (*http.Response, error) {
			hits.Add(1)
			resp := quotaResponse(302, "")
			resp.Header.Set("Location", "/next")
			return resp, nil
		}), CheckRedirect: func(next *http.Request, _ []*http.Request) error { <-next.Context().Done(); return nil }}
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		m := NewManager(cfg, Options{Client: client})
		go m.Run(ctx)
		synctest.Wait()
		cfg.PrivacyMode = true
		m.UpdateConfig(cfg)
		synctest.Wait()
		if hits.Load() != 1 {
			t.Fatal(hits.Load())
		}
	})
}

func TestSchedulerRetryAndManualOnly(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cfg := externalConfig()
		cfg.QuotaAutoPollEnabled = true
		var hits atomic.Int64
		m := NewManager(cfg, Options{Client: &http.Client{Transport: quotaTransport(func(*http.Request) (*http.Response, error) { hits.Add(1); return quotaResponse(502, ""), nil })}})
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		go m.Run(ctx)
		synctest.Wait()
		for i, seconds := range []int{30, 60, 120, 240, 300, 900} {
			time.Sleep(time.Duration(seconds)*time.Second - time.Millisecond)
			synctest.Wait()
			if got := int(hits.Load()); got != i+1 {
				t.Fatal(seconds, got)
			}
			time.Sleep(time.Millisecond)
			synctest.Wait()
			if got := int(hits.Load()); got != i+2 {
				t.Fatal(seconds, got)
			}
		}
		cfg.QuotaAutoPollEnabled = false
		m.UpdateConfig(cfg)
		m.RefreshNow()
		synctest.Wait()
		if hits.Load() != 8 {
			t.Fatal(hits.Load())
		}
		time.Sleep(24 * time.Hour)
		synctest.Wait()
		if hits.Load() != 8 {
			t.Fatal(hits.Load())
		}
	})
}

func TestPreserveValidAndInvalidateChangedRule(t *testing.T) {
	for _, change := range []func(*config.QuotaRuleRecord){
		func(r *config.QuotaRuleRecord) { r.Endpoint = "https://two.invalid" },
		func(r *config.QuotaRuleRecord) { r.Scope = "codex" },
		func(r *config.QuotaRuleRecord) { r.Kind = config.QuotaKindCustomHTTP },
		func(r *config.QuotaRuleRecord) { r.UsedPath = "other" },
		func(r *config.QuotaRuleRecord) { r.EncryptedSecret = "another" },
		func(r *config.QuotaRuleRecord) { r.EncryptedSecret = ""; r.SecretEnv = "MY_ENV" },
	} {
		now := time.Unix(1900000000, 0)
		cfg := externalConfig()
		cfg.QuotaRules[0].EncryptedSecret = "cipher"
		var hits int
		m := NewManager(cfg, Options{Clock: func() time.Time { return now }, Decrypt: func(string) (string, error) { return "test", nil }, Client: &http.Client{Transport: quotaTransport(func(*http.Request) (*http.Response, error) {
			hits++
			if hits == 2 {
				return quotaResponse(200, `{"data":{"used":5,"limit":10}}`), nil
			}
			return quotaResponse(502, ""), nil
		})}})
		m.PollOnce(t.Context(), true)
		good := m.PollOnce(t.Context(), true)[0]
		now = now.Add(time.Hour)
		bad := m.PollOnce(t.Context(), true)[0]
		if good.AttemptState != domain.QuotaAttemptOK || bad.ConsecutiveErrors != 1 || bad.Used != 5 || bad.UpdatedAtMs != good.UpdatedAtMs || bad.ExpiresAtMs != good.ExpiresAtMs || bad.Freshness != domain.QuotaFreshnessExpired || bad.AttemptState != domain.QuotaAttemptFailed {
			t.Fatal(good, bad)
		}
		change(&cfg.QuotaRules[0])
		m.UpdateConfig(cfg)
		empty := m.PollOnce(t.Context(), false)[0]
		if empty.ValueState != domain.QuotaValueMissing || empty.ConsecutiveErrors != 0 || empty.UpdatedAtMs != 0 {
			t.Fatal(empty)
		}
	}
}

func TestCancelBodyDiscardBatchAndJoin(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cfg := externalConfig()
		cfg.QuotaAutoPollEnabled = true
		cfg.QuotaRevision = 1
		second := cfg.QuotaRules[0]
		second.ID = "second"
		cfg.QuotaRules = append(cfg.QuotaRules, second)
		var hits int
		var batches []domain.QuotaBatch
		m := NewManager(cfg, Options{Client: &http.Client{Transport: quotaTransport(func(r *http.Request) (*http.Response, error) {
			hits++
			resp := quotaResponse(200, "")
			resp.Body = io.NopCloser(blockedReader{r.Context()})
			return resp, nil
		})}})
		m.SetBatchCallback(func(b domain.QuotaBatch) { batches = append(batches, b) })
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		exited := false
		go func() { m.Run(ctx); exited = true }()
		synctest.Wait()
		if hits != 1 {
			t.Fatal(hits)
		}
		for range 100 {
			m.RefreshNow()
		}
		cfg.QuotaAutoPollEnabled = false
		cfg.QuotaRevision++
		m.UpdateConfig(cfg)
		synctest.Wait()
		if hits != 1 || len(batches) != 1 || batches[0].Revision != 2 || batches[0].Items[0].ConsecutiveErrors != 0 {
			t.Fatal(hits, batches)
		}
		cfg.QuotaRules = nil
		cfg.QuotaRevision++
		m.UpdateConfig(cfg)
		synctest.Wait()
		if len(batches) != 2 || batches[1].Revision != 3 || len(batches[1].Items) != 0 {
			t.Fatal(batches)
		}
		cfg.QuotaRules = []config.QuotaRuleRecord{second}
		cfg.QuotaAutoPollEnabled = true
		m.UpdateConfig(cfg)
		synctest.Wait()
		cancel()
		synctest.Wait()
		if !exited || hits != 2 || len(batches) != 2 {
			t.Fatal(exited, hits, batches)
		}
	})
}

func TestManualBurstCoalesces(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var hits int
		release := make(chan struct{})
		m := NewManager(externalConfig(), Options{Client: &http.Client{Transport: quotaTransport(func(*http.Request) (*http.Response, error) { hits++; <-release; return quotaResponse(502, ""), nil })}})
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		go m.Run(ctx)
		synctest.Wait()
		m.RefreshNow()
		synctest.Wait()
		for range 100 {
			m.RefreshNow()
		}
		synctest.Wait()
		if hits != 1 {
			t.Fatal(hits)
		}
		close(release)
		synctest.Wait()
		if hits != 2 {
			t.Fatal(hits)
		}
	})
}

func TestReviewMidnight(t *testing.T) {
	for _, order := range []string{"local-first", "external-first"} {
		t.Run(order, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				start := time.Now()
				base := time.Date(2026, 12, 31, 23, 59, 58, 0, time.UTC)
				clock := func() time.Time { return base.Add(time.Since(start)) }
				cfg := config.DefaultConfig()
				cfg.QuotaAutoPollEnabled = false
				for _, p := range []string{config.BudgetPeriodDaily, config.BudgetPeriodMonthly} {
					cfg.QuotaRules = append(cfg.QuotaRules, config.QuotaRuleRecord{ID: p, Enabled: true, Kind: config.QuotaKindLocalBudget, BudgetPeriod: p, BudgetMetric: config.BudgetMetricTokens, BudgetLimit: 100000})
				}
				for _, id := range []string{"a", "b", "c"} {
					r := config.QuotaRuleRecord{ID: id, Kind: config.QuotaKindNewAPI, Endpoint: "https://fixture.invalid", Enabled: true}
					if order == "local-first" {
						cfg.QuotaRules = append(cfg.QuotaRules, r)
					} else {
						cfg.QuotaRules = append([]config.QuotaRuleRecord{r}, cfg.QuotaRules...)
					}
				}
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				var calls, canceled int
				client := &http.Client{Transport: quotaTransport(func(r *http.Request) (*http.Response, error) {
					calls++
					select {
					case <-r.Context().Done():
						canceled++
						return nil, r.Context().Err()
					case <-time.After(8 * time.Second):
						return quotaResponse(200, `{"data":{"used":1,"limit":100}}`), nil
					}
				})}
				var latest []domain.QuotaItemView
				m := NewManager(cfg, Options{Client: client, Clock: clock, BudgetUsage: func(context.Context, config.Config, string, string) (domain.BudgetUsage, error) {
					if clock().Day() == 31 {
						return domain.BudgetUsage{TotalTokens: 90000}, nil
					}
					return domain.BudgetUsage{}, nil
				}, OnUpdate: func(items []domain.QuotaItemView) {
					latest = items
					for _, v := range items {
						if v.AttemptState == domain.QuotaAttemptFailed || clock().Day() == 1 && v.Used != 0 {
							t.Errorf("跨期提交错误：%+v", v)
						}
					}
				}})
				go m.Run(ctx)
				synctest.Wait()
				if len(latest) != 5 || latest[0].Used+latest[4].Used != 90000 {
					t.Fatal(latest)
				}
				m.RefreshNow()
				synctest.Wait()
				if calls != 1 {
					t.Fatal(calls)
				}
				time.Sleep(2 * time.Second)
				synctest.Wait()
				for _, v := range latest {
					if v.ProviderKind == config.QuotaKindLocalBudget && (v.Used != 0 || v.UpdatedAtMs != clock().UnixMilli() || v.Freshness != domain.QuotaFreshnessFresh) {
						t.Fatal(v)
					}
				}
				time.Sleep(25 * time.Second)
				synctest.Wait()
				if calls != 1 || canceled != 1 {
					t.Fatal(calls, canceled)
				}
				cancel()
				synctest.Wait()
			})
		})
	}
}

func TestBudgetBoundaryInPrivacy(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		midnight := time.Date(2026, 2, 1, 0, 0, 0, 0, time.Local)
		clock := func() time.Time { return midnight.Add(time.Since(start) - 5*time.Second) }
		cfg := externalConfig()
		cfg.PrivacyMode = true
		cfg.QuotaAutoPollEnabled = true
		for _, p := range []string{config.BudgetPeriodDaily, config.BudgetPeriodMonthly} {
			cfg.QuotaRules = append(cfg.QuotaRules, config.QuotaRuleRecord{ID: p, Kind: config.QuotaKindLocalBudget, Enabled: true, BudgetPeriod: p, BudgetLimit: 10})
		}
		var hits int
		var items []domain.QuotaItemView
		m := NewManager(cfg, Options{Clock: clock, Client: &http.Client{Transport: quotaTransport(func(*http.Request) (*http.Response, error) { hits++; return quotaResponse(502, ""), nil })}, BudgetUsage: func(context.Context, config.Config, string, string) (domain.BudgetUsage, error) {
			if clock().Before(midnight) {
				return domain.BudgetUsage{CostUSD: 8}, nil
			}
			return domain.BudgetUsage{}, nil
		}, OnUpdate: func(v []domain.QuotaItemView) { items = v }})
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		go m.Run(ctx)
		synctest.Wait()
		if items[1].Used != 8 || items[2].ResetAtMs != midnight.UnixMilli() || !strings.Contains(m.RefreshWithFeedback(), "隐私模式") {
			t.Fatal(items)
		}
		synctest.Wait()
		time.Sleep(5 * time.Second)
		synctest.Wait()
		for _, v := range items[1:] {
			if hits != 0 || v.Used != 0 || v.UpdatedAtMs != midnight.UnixMilli() || v.ResetAtMs <= v.UpdatedAtMs {
				t.Fatal(hits, v)
			}
		}
	})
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
	cfg.QuotaAutoPollEnabled = true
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
