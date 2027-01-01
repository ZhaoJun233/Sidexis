package main

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/ZhaoJun233/sidexis/internal/config"
	"github.com/ZhaoJun233/sidexis/internal/domain"
	"github.com/ZhaoJun233/sidexis/internal/hub"
	"github.com/ZhaoJun233/sidexis/internal/query"
	"github.com/ZhaoJun233/sidexis/internal/quota"
)

func budgetRules(metric string, limit float64) []config.QuotaRuleRecord {
	var rules []config.QuotaRuleRecord
	for _, period := range []string{"daily", "monthly"} {
		for _, scope := range []string{"global", "a"} {
			rules = append(rules, config.QuotaRuleRecord{ID: metric + period + scope, Kind: config.QuotaKindLocalBudget, Enabled: true, Scope: scope, BudgetMetric: metric, BudgetPeriod: period, BudgetLimit: limit, WarnThreshold: .8, RedThreshold: .95})
		}
	}
	return rules
}

func TestBudgetRootLoss(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "sessions")
	path := filepath.Join(dir, "rollout-a.jsonl")
	now := time.Date(2026, 12, 28, 12, 0, 0, 0, time.Local)
	clock := func() time.Time { return now }
	cfg := config.Config{Agents: []domain.AgentSourceConfig{{ID: "a", Enabled: true, Kind: "codex", LogDir: root}}, QuotaRules: budgetRules("tokens", 100000)}
	svc := query.NewService(query.Options{Clock: clock})
	manager := quota.NewManager(cfg, quota.Options{Clock: clock, BudgetUsage: svc.ComputeBudgetUsage})
	alerts := hub.NewAlertEvaluator()
	write := func() error {
		line := fmt.Sprintf(`{"timestamp":%q,"type":"token_usage_record","payload":{"response_id":"r1","model":"gpt-5-codex","input_tokens":110000,"duration_ms":100}}`+"\n", now.Format(time.RFC3339Nano))
		if err := os.WriteFile(path, []byte(line), 0600); err != nil {
			return err
		}
		return os.Chtimes(path, now, now)
	}
	check := func(used float64, fire bool) {
		t.Helper()
		now = now.Add(10 * time.Minute)
		items := manager.PollOnce(t.Context(), true)
		if len(items) != 4 {
			t.Fatal(items)
		}
		for _, v := range items {
			if used < 0 {
				if v.ValueState != domain.QuotaValueMissing || v.Freshness != domain.QuotaFreshnessUnknown || v.AttemptState != domain.QuotaAttemptFailed {
					t.Fatal(v)
				}
			} else if v.Used != used || v.Freshness != domain.QuotaFreshnessFresh {
				t.Fatal(v)
			}
			if got := alerts.EvaluateQuota(v, "", now); (got != nil) != fire {
				t.Fatal(v, got)
			}
		}
	}
	check(-1, false)
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := write(); err != nil {
		t.Fatal(err)
	}
	check(110000, true)
	if err := os.Rename(dir, dir+"-away"); err != nil {
		t.Fatal(err)
	}
	check(-1, false)
	if err := os.Rename(dir+"-away", dir); err != nil {
		t.Fatal(err)
	}
	check(110000, false)
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	check(0, false)
	if err := write(); err != nil {
		t.Fatal(err)
	}
	check(110000, true)
}

func TestBudgetPriceCoverage(t *testing.T) {
	now := time.Date(2026, 12, 28, 12, 0, 0, 0, time.Local)
	clock := func() time.Time { return now }
	cfg := config.Config{QuotaRules: append(budgetRules("cost_usd", 20), budgetRules("tokens", 6000000)...)}
	var rows []domain.RequestMetricView
	svc := query.NewService(query.Options{Clock: clock, LiveProvider: func(context.Context, string) []domain.RequestMetricView { return rows }})
	mgr := quota.NewManager(cfg, quota.Options{Clock: clock, BudgetUsage: svc.ComputeBudgetUsage})
	alerts := hub.NewAlertEvaluator()
	known := domain.RequestMetricView{ID: "a", SourceID: "a", TimestampMs: now.UnixMilli(), HasCost: true}
	missing := domain.RequestMetricView{ID: "b", SourceID: "a", TimestampMs: now.UnixMilli(), InputTokens: 5000000}
	check := func(cost float64, unknown, partial, fire bool) {
		t.Helper()
		now = now.Add(10 * time.Minute)
		items := mgr.PollOnce(t.Context(), true)
		if len(items) != 8 {
			t.Fatal(items)
		}
		for _, v := range items {
			if v.Unit == "tokens" {
				if v.UnknownCostRequests != 0 || v.Freshness != "fresh" || unknown && v.Used != 5000000 {
					t.Fatal(v)
				}
				continue
			}
			if v.Used != cost || v.PartialCost != partial || (v.UnknownCostRequests > 0) != unknown {
				t.Fatal(v)
			}
			if unknown {
				if v.ValueState != "missing" || v.Freshness != "unknown" || v.Status == "ok" {
					t.Fatal(v)
				}
			} else if v.Freshness != "fresh" || v.ValueState != "ratio" {
				t.Fatal(v)
			}
			if got := alerts.EvaluateQuota(v, "", now); (got != nil) != fire {
				t.Fatal(v, got)
			}
		}
	}
	check(0, false, false, false)
	rows = []domain.RequestMetricView{known}
	check(0, false, false, false)
	known.CostUSD = 22
	rows = []domain.RequestMetricView{known}
	check(22, false, false, true)
	rows = []domain.RequestMetricView{missing}
	check(0, true, false, false)
	known.CostUSD = 2
	rows = []domain.RequestMetricView{known, missing}
	check(2, true, true, false)
	known.CostUSD = 22
	rows = []domain.RequestMetricView{known}
	check(22, false, false, false)
}

func TestTokenBudgetAndExportBounds(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.Agents = []domain.AgentSourceConfig{}
	cfg.HideCost = true
	a, _ := newTestAppWithHome(t, t.TempDir(), cfg)
	for _, n := range []int64{domain.MaxExactTokens, domain.MaxExactTokens + 1, math.MaxInt64} {
		rows := []domain.RequestMetricView{{ID: "1", SourceID: "a", AdapterKind: "codex", TimestampMs: time.Now().UnixMilli(), InputTokens: n}}
		svc := query.NewService(query.Options{LiveProvider: func(context.Context, string) []domain.RequestMetricView { return rows }})
		cfg.QuotaRules = budgetRules("tokens", 2e16)
		mgr := quota.NewManager(cfg, quota.Options{BudgetUsage: svc.ComputeBudgetUsage})
		for _, item := range mgr.PollOnce(t.Context(), true) {
			if item.Used != float64(n) || n == math.MaxInt64 && item.Status != "critical" {
				t.Fatal(n, item)
			}
		}
		if n == math.MaxInt64 {
			rows[0].CacheReadTokens = n
			rows = append(rows, domain.RequestMetricView{ID: "2", SourceID: "a", AdapterKind: "codex", TimestampMs: rows[0].TimestampMs, InputTokens: n})
			svc = query.NewService(query.Options{LiveProvider: func(context.Context, string) []domain.RequestMetricView { return rows }})
			for _, item := range quota.NewManager(cfg, quota.Options{BudgetUsage: svc.ComputeBudgetUsage}).PollOnce(t.Context(), true) {
				if item.AttemptState != "failed" || item.ValueState != "missing" {
					t.Fatal(item)
				}
			}
		}
		a.mu.Lock()
		a.querySvc = svc
		a.mu.Unlock()
		q, err := a.QueryRequests("today", true)
		if err != nil {
			t.Fatal(err)
		}
		saturated := n > domain.MaxExactTokens
		for _, mode := range []domain.MetricsMode{"filtered", "full"} {
			for _, format := range []domain.MetricsFormat{"json", "csv"} {
				req := domain.MetricsExportRequest{Range: "today", Format: format, Mode: mode}
				if mode == "filtered" {
					req.SnapshotGeneration = q.SnapshotGeneration
					req.Filters = &domain.MetricsFilters{SourceKind: domain.SourceCodex}
				}
				out, err := a.ExportMetricsSummary(req)
				if err != nil {
					t.Fatal(err)
				}
				if format == "json" {
					var doc domain.MetricsSummary
					if err := json.Unmarshal([]byte(out.Content), &doc); err != nil || len(doc.BySource) != 1 {
						t.Fatal(err, out.Content)
					}
					for _, v := range []domain.MetricsAggregate{doc.Totals, doc.BySource[0].Totals} {
						if v.TokensSaturated != saturated || v.TotalTokens != domain.MaxExactTokens || v.TotalCostUSD != nil || n == math.MaxInt64 && v.CacheHitRate != 1.0/3 {
							t.Fatal(v)
						}
					}
				} else {
					records, err := csv.NewReader(strings.NewReader(out.Content)).ReadAll()
					if err != nil || len(records) != 3 || records[0][30] != "tokensSaturated" {
						t.Fatal(err, out.Content)
					}
					for _, row := range records[1:] {
						if row[30] != strconv.FormatBool(saturated) || row[27] != "" || n == math.MaxInt64 && row[20] != "0.3333333333333333" {
							t.Fatal(row)
						}
					}
				}
			}
		}
	}
	private := true
	if _, err := a.UpdateConfig(config.Patch{PrivacyMode: &private}); err != nil {
		t.Fatal(err)
	}
	for _, format := range []domain.MetricsFormat{"json", "csv"} {
		if out, err := a.ExportMetricsSummary(domain.MetricsExportRequest{Range: "today", Mode: "full", Format: format}); err == nil || out.Content != "" {
			t.Fatal(out, err)
		}
	}
}
