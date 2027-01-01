package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ZhaoJun233/sidexis/internal/config"
	"github.com/ZhaoJun233/sidexis/internal/domain"
	"github.com/ZhaoJun233/sidexis/internal/hub"
	"github.com/ZhaoJun233/sidexis/internal/ingestion/registry"
	"github.com/ZhaoJun233/sidexis/internal/query"
	"github.com/ZhaoJun233/sidexis/internal/quota"
	"golang.org/x/sys/windows"
)

func TestBudgetFirstLiveLoss(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "sessions")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	now := time.Now().Truncate(time.Second)
	var data strings.Builder
	for i := 0; i <= 500; i++ {
		n := 1
		if i == 0 {
			n = 110000
		}
		fmt.Fprintf(&data, `{"timestamp":%q,"type":"token_usage_record","payload":{"response_id":"r%d","model":"gpt-5-codex","input_tokens":%d,"duration_ms":100}}`+"\n", now.Add(time.Duration(i)*time.Millisecond).Format(time.RFC3339Nano), i, n)
	}
	if err := os.WriteFile(filepath.Join(dir, "rollout-live.jsonl"), []byte(data.String()), 0600); err != nil {
		t.Fatal(err)
	}
	a := domain.AgentSourceConfig{ID: "a", Kind: "codex", Name: "fixture", LogDir: root, Enabled: true}
	cfg := config.Config{Agents: []domain.AgentSourceConfig{a}, QuotaRules: budgetRules("tokens", 100000)}
	cfg.Normalize()
	h := hub.New(hub.Options{InitialConfig: cfg})
	adapter, _, err := registry.NewAdapter(a)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	var wg sync.WaitGroup
	wg.Go(func() { h.Run(ctx) })
	wg.Go(func() {
		if err := adapter.Start(ctx, h.Events()); err != nil && ctx.Err() == nil {
			t.Error(err)
		}
	})
	defer func() { cancel(); wg.Wait() }()
	deadline := time.Now().Add(10 * time.Second)
	for {
		rows := h.GetAllSessionRequests(ctx, "")
		if len(rows) == 500 && domain.ComputeQueryKPI(rows).TotalTokens == 500 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("未保留最近 500 条请求", len(rows))
		}
		time.Sleep(10 * time.Millisecond)
	}
	clock := func() time.Time { return now }
	for _, period := range []string{"daily", "monthly"} {
		t.Run(period, func(t *testing.T) {
			// Hub 收齐事件时适配器可能还在关闭文件，仅重试夹具改名的瞬时共享冲突。
			until := time.Now().Add(time.Second)
			for {
				err := os.Rename(dir, dir+"-lost")
				if err == nil {
					break
				}
				if !errors.Is(err, windows.ERROR_SHARING_VIOLATION) || time.Now().After(until) {
					t.Fatal(err)
				}
				time.Sleep(10 * time.Millisecond)
			}
			if cfg.QuotaRules[0].BudgetPeriod != period {
				cfg.QuotaRules = append(cfg.QuotaRules[2:], cfg.QuotaRules[:2]...)
			}
			svc := query.NewService(query.Options{Clock: clock, LiveProvider: h.GetAllSessionRequests})
			manager := quota.NewManager(cfg, quota.Options{Clock: clock, BudgetUsage: svc.ComputeBudgetUsage})
			alerts := hub.NewAlertEvaluator()
			for _, stage := range []string{"lost", "again", "restored"} {
				if stage == "restored" {
					if err := os.Rename(dir+"-lost", dir); err != nil {
						t.Fatal(err)
					}
				}
				views := manager.PollOnce(ctx, true)
				if len(views) != 4 {
					t.Fatal(views)
				}
				for _, v := range views {
					fired := alerts.EvaluateQuota(v, "", clock()) != nil
					if stage == "restored" {
						if v.Used != 110500 || v.Status != "critical" || !fired {
							t.Fatal(stage, v)
						}
					} else if fired || v.Freshness != domain.QuotaFreshnessUnknown || v.AttemptState != domain.QuotaAttemptFailed || v.ValueState != domain.QuotaValueMissing {
						t.Fatal(stage, v)
					}
				}
			}
		})
	}
}

func TestBudgetBuiltinHistory(t *testing.T) {
	home := t.TempDir()
	t.Setenv("USERPROFILE", home)
	cfg := config.DefaultConfig()
	path := filepath.Join(home, "config.json")
	app := &App{cfg: cfg, cfgPath: path}
	roots := &registry.HistoryRoots{OnBuiltinObserved: app.persistBuiltinHistory}
	svc := query.NewService(query.Options{HistoryRoots: roots})
	check := func(unknown bool) {
		t.Helper()
		u, err := svc.ComputeBudgetUsage(t.Context(), cfg, "daily", "global")
		if (err != nil) != unknown || u.TotalTokens != 0 {
			t.Fatal(u, err)
		}
	}
	check(false)
	spec := cfg.Agents[0]
	roots.Observe(spec)
	check(true)
	loaded, recovered, err := config.Load(path)
	if err != nil || recovered || !loaded.BuiltinHistorySeen {
		t.Fatal(err, recovered, loaded.BuiltinHistorySeen)
	}
	cfg = loaded
	svc = query.NewService(query.Options{})
	check(true)
	if err := os.MkdirAll(filepath.Join(spec.LogDir, "projects"), 0700); err != nil {
		t.Fatal(err)
	}
	check(false)
	cfg = config.DefaultConfig()
	svc = query.NewService(query.Options{LiveProvider: func(context.Context, string) []domain.RequestMetricView {
		return []domain.RequestMetricView{{SourceID: spec.ID, AdapterKind: spec.Kind}}
	}})
	if err := os.Remove(filepath.Join(spec.LogDir, "projects")); err != nil {
		t.Fatal(err)
	}
	check(true)
}

func TestBudgetRestartConfiguredSource(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "sessions")
	path := filepath.Join(root, "config.json")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 28, 12, 0, 0, 0, time.Local)
	clock := func() time.Time { return now }
	file := filepath.Join(dir, "rollout-budget.jsonl")
	line := fmt.Sprintf(`{"timestamp":%q,"type":"token_usage_record","payload":{"response_id":"restart","model":"gpt-5-codex","input_tokens":7000000,"duration_ms":100}}`+"\n", now.Format(time.RFC3339Nano))
	if err := os.WriteFile(file, []byte(line), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(file, now, now); err != nil {
		t.Fatal(err)
	}
	cfg := config.Config{Agents: []domain.AgentSourceConfig{{ID: "a", Name: "fixture", Kind: "codex", LogDir: root, Enabled: true}}, QuotaRules: []config.QuotaRuleRecord{budgetRules("cost_usd", 20)[0], budgetRules("tokens", 6000000)[3]}}
	if err := config.Save(path, cfg); err != nil {
		t.Fatal(err)
	}
	restart := func(lost bool) {
		t.Helper()
		loaded, recovered, err := config.Load(path)
		if err != nil || recovered {
			t.Fatal(err, recovered)
		}
		service := query.NewService(query.Options{Clock: clock})
		manager := quota.NewManager(loaded, quota.Options{Clock: clock, BudgetUsage: service.ComputeBudgetUsage})
		views := manager.PollOnce(t.Context(), true)
		if len(views) != 2 {
			t.Fatal(views)
		}
		for i, v := range views {
			if lost {
				if v.Freshness != domain.QuotaFreshnessUnknown || v.ValueState != domain.QuotaValueMissing || v.ErrorCode != "budget_incomplete" {
					t.Fatal(v)
				}
			} else if v.Used != []float64{17.5, 7000000}[i] || v.Freshness != domain.QuotaFreshnessFresh {
				t.Fatal(v)
			}
		}
	}
	restart(false)
	if err := os.Rename(dir, dir+"-away"); err != nil {
		t.Fatal(err)
	}
	restart(true)
	if err := os.Rename(dir+"-away", dir); err != nil {
		t.Fatal(err)
	}
	restart(false)
}

func TestBudgetObservation(t *testing.T) {
	now := time.Date(2026, 12, 28, 12, 0, 0, 0, time.Local)
	clock := func() time.Time { return now }
	opts := query.Options{Clock: clock}
	cfg := config.Config{QuotaRules: budgetRules("tokens", 100000)}
	for _, id := range []string{"a", "b"} {
		root := t.TempDir()
		dir := filepath.Join(root, "sessions")
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
		cfg.Agents = append(cfg.Agents, domain.AgentSourceConfig{ID: id, Kind: "codex", Enabled: true, LogDir: root})
	}
	cfg.Normalize()
	cfg = cfg.Clone()
	dir := filepath.Join(cfg.Agents[0].LogDir, "sessions")
	svc := query.NewService(opts)
	ctx := t.Context()
	first := now.UnixMilli()
	check := func(unknown bool) {
		t.Helper()
		for _, p := range []string{"daily", "monthly"} {
			for _, scope := range []string{"global", "a", "b"} {
				v, err := svc.ComputeBudgetUsage(ctx, cfg, p, scope)
				if (err != nil) != unknown || !unknown && (v.ObservedAtMs != first || v.TotalTokens != 0) {
					t.Fatal(p, scope, v, err)
				}
			}
		}
	}
	check(false)
	mgr := quota.NewManager(cfg, quota.Options{Clock: clock, BudgetUsage: svc.ComputeBudgetUsage})
	mgr.PollOnce(ctx, true)
	if err := os.Rename(dir, dir+"-lost"); err != nil {
		t.Fatal(err)
	}
	now = now.Add(20 * time.Second)
	check(false)
	for _, v := range mgr.PollOnce(ctx, true) {
		if v.UpdatedAtMs != first || v.ExpiresAtMs != first+120000 {
			t.Fatal(v)
		}
	}
	if _, err := svc.Query(ctx, cfg, "today", "", true); err == nil {
		t.Fatal("失联未被识别")
	}
	check(true)
	for _, v := range mgr.PollOnce(ctx, true) {
		if v.Freshness != domain.QuotaFreshnessUnknown || v.UpdatedAtMs > first || v.ValueState != domain.QuotaValueMissing {
			t.Fatal(v)
		}
	}
	svc = query.NewService(opts)
	check(true)
	first = now.UnixMilli()
	cfg.Agents[0].Enabled = false
	check(false)
	cfg.Agents[0].Enabled = true
	cfg.Agents[0].Name = "renamed"
	check(true)
	cfg.Agents[0].LogDir = t.TempDir()
	check(true)
	if err := os.Mkdir(filepath.Join(cfg.Agents[0].LogDir, "sessions"), 0700); err != nil {
		t.Fatal(err)
	}
	check(false)
}
