package main

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/ZhaoJun233/sidexis/internal/config"
	"github.com/ZhaoJun233/sidexis/internal/domain"
	"github.com/ZhaoJun233/sidexis/internal/query"
	"github.com/ZhaoJun233/sidexis/internal/telemetry"
)

func metricsApp(t *testing.T) *App {
	t.Helper()
	cfg := config.DefaultConfig()
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "sessions"), 0700); err != nil {
		t.Fatal(err)
	}
	cfg.Agents = []domain.AgentSourceConfig{{ID: "source-secret", Kind: "codex", Name: "mock", Enabled: true, LogDir: root}}
	cfg.CustomPricing = []domain.ModelPricingRule{{Pattern: "test-model", InputPerMTok: 2}}
	a, _ := newTestAppWithHome(t, t.TempDir(), cfg)
	now := time.Now()
	ev := domain.SessionEvent{AdapterKind: "codex", SourceID: "source-secret", SessionID: "session-secret", Source: "mock", Timestamp: now, Type: domain.EventSessionMeta, Meta: &domain.SessionMetaPayload{ExplicitName: true, Name: "private-alias", ProjectPath: `D:\private-path`}}
	a.hub.Events() <- ev
	ev.Type = domain.EventRequestMetric
	ev.Meta = nil
	for i, status := range []string{"ok", "error", "rate_limited", "unknown"} {
		ev.RequestMetric = &domain.RequestMetricPayload{RequestID: status, Model: "test-model", InputTokens: 100, Status: status, ErrorSummary: "timeout private@example.org", IsSubagent: i == 1}
		a.hub.Events() <- ev
	}
	for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline); {
		if snap := a.GetSnapshot(); snap.ActiveSession != nil && len(snap.ActiveSession.Requests) == 4 {
			return a
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("未收到四条请求")
	return nil
}

func exportJSON(t *testing.T, a *App, req domain.MetricsExportRequest) domain.MetricsSummary {
	t.Helper()
	result, err := a.ExportMetricsSummary(req)
	if err != nil || result.Content == "" || result.SnapshotGeneration != req.SnapshotGeneration {
		t.Fatal(result, err)
	}
	for _, s := range []string{"private", "secret", "test-model", "mock", "byModel", "@example.org"} {
		if strings.Contains(result.Content, s) {
			t.Fatal("敏感字段进入摘要", s)
		}
	}
	var out domain.MetricsSummary
	if err := json.Unmarshal([]byte(result.Content), &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestMetricsCurrentFiltersAndCosts(t *testing.T) {
	a := metricsApp(t)
	req := domain.MetricsExportRequest{Range: domain.MetricsRangeCurrent, Mode: domain.MetricsModeFull, Format: domain.MetricsFormatJSON}
	all := exportJSON(t, a, req)
	if all.Totals.TotalRequests != 4 || all.Totals.ErrorRate != 2.0/3 || all.Totals.StatusCounts.Unknown != 1 || all.Totals.TotalCostUSD == nil || len(all.BySource) != 1 || all.BySource[0].SourceKind != domain.SourceCodex {
		t.Fatal(all)
	}
	req.Mode = domain.MetricsModeFiltered
	req.SnapshotGeneration = a.GetSnapshot().ViewGeneration
	req.Filters = &domain.MetricsFilters{SourceKind: domain.SourceCodex, ModelQuery: " ALIAS ", Scope: domain.MetricsScopeSubagent, Status: domain.RequestError, ErrorCategory: domain.ErrorTimeout}
	if got := exportJSON(t, a, req); got.Totals.TotalRequests != 1 || got.Totals.ErrorCounts.Timeout != 1 {
		t.Fatal(got)
	}
	req.Filters.ModelQuery = "TEST-MODEL"
	if got := exportJSON(t, a, req); got.Totals.TotalRequests != 1 {
		t.Fatal(got)
	}
	req.Filters.ModelQuery = "missing"
	if got := exportJSON(t, a, req); got.Totals.TotalRequests != 0 {
		t.Fatal(got)
	}
	hide := true
	if _, err := a.UpdateConfig(config.Patch{HideCost: &hide}); err != nil {
		t.Fatal(err)
	}
	if result, err := a.ExportMetricsSummary(req); err == nil || result.Content != "" {
		t.Fatal("旧代次未拒绝")
	}
	req.Mode = domain.MetricsModeFull
	req.Filters = nil
	req.SnapshotGeneration = 0
	if got := exportJSON(t, a, req); got.Totals.TotalCostUSD != nil || got.BySource[0].Totals.TotalCostUSD != nil {
		t.Fatal(got)
	}
	req.Format = domain.MetricsFormatCSV
	result, err := a.ExportMetricsSummary(req)
	if err != nil {
		t.Fatal(err)
	}
	rows, err := csv.NewReader(strings.NewReader(result.Content)).ReadAll()
	if err != nil || len(rows) != 3 || rows[2][4] != "codex" || rows[1][27] != "" || strings.Contains(result.Content, "private") {
		t.Fatal(rows, err)
	}
}

func TestMetricsRemoteSnapshotCannotBeReplayed(t *testing.T) {
	a := metricsApp(t)
	if err := a.HideSession("session-secret"); err != nil {
		t.Fatal(err)
	}
	q, err := a.QueryRequests("today", true)
	if err != nil {
		t.Fatal(err)
	}
	req := domain.MetricsExportRequest{Range: domain.MetricsRangeToday, Mode: domain.MetricsModeFiltered, Format: domain.MetricsFormatJSON, SnapshotGeneration: q.SnapshotGeneration, Filters: &domain.MetricsFilters{ExcludeHidden: true}}
	if got := exportJSON(t, a, req); got.Totals.TotalRequests != 0 {
		t.Fatal(got)
	}
	req.Filters.ExcludeHidden = false
	if got := exportJSON(t, a, req); got.Totals.TotalRequests != 4 {
		t.Fatal(got)
	}
	if _, err := a.QueryRequests("today", false); err != nil {
		t.Fatal(err)
	}
	if result, err := a.ExportMetricsSummary(req); err == nil || result.Content != "" {
		t.Fatal("旧宽查询被复用")
	}
}

func TestMetricsLatest500AndSessionSwitch(t *testing.T) {
	a := metricsApp(t)
	now := time.Now().Add(time.Second)
	for i := 500; i >= 0; i-- {
		a.hub.Events() <- domain.SessionEvent{SessionID: "session-secret", AdapterKind: "codex", SourceID: "source-secret", Type: domain.EventRequestMetric, Timestamp: now.Add(time.Duration(i) * time.Millisecond), RequestMetric: &domain.RequestMetricPayload{RequestID: strconv.Itoa(i), Status: "ok", InputTokens: 1}}
	}
	snap := a.GetSnapshot()
	rows := snap.ActiveSession.Requests
	if len(rows) != 500 || rows[0].ID != "1" || rows[499].ID != "500" {
		t.Fatal(len(rows), rows[0].ID, rows[len(rows)-1].ID)
	}
	req := domain.MetricsExportRequest{Range: domain.MetricsRangeCurrent, Mode: domain.MetricsModeFiltered, SnapshotGeneration: snap.ViewGeneration, Format: domain.MetricsFormatJSON}
	if got := exportJSON(t, a, req); got.Totals.TotalRequests != 500 || got.Totals.TotalTokens != 500 {
		t.Fatal(got)
	}
	a.hub.Events() <- domain.SessionEvent{SessionID: "other", AdapterKind: "pi", Type: domain.EventSessionMeta, Meta: &domain.SessionMetaPayload{Name: "other"}}
	a.SelectSession("other")
	a.SelectSession("session-secret")
	if r, err := a.ExportMetricsSummary(req); err == nil || r.Content != "" {
		t.Fatal("往返切换复用了旧代次")
	}
}

func TestExportPrivacyChangeDuringScan(t *testing.T) {
	a := metricsApp(t)
	started, resume := make(chan struct{}), make(chan struct{})
	a.mu.Lock()
	a.querySvc = query.NewService(query.Options{LiveProvider: func(context.Context, string) []domain.RequestMetricView { close(started); <-resume; return nil }})
	a.mu.Unlock()
	done := make(chan error, 1)
	go func() {
		_, err := a.ExportMetricsSummary(domain.MetricsExportRequest{Mode: domain.MetricsModeFull, Range: domain.MetricsRangeToday, Format: domain.MetricsFormatCSV})
		done <- err
	}()
	<-started
	a.TogglePrivacy()
	a.TogglePrivacy()
	close(resume)
	if err := <-done; err == nil {
		t.Fatal("跨隐私切换仍导出")
	}
}

func TestPrivateMetricsNeverScan(t *testing.T) {
	a := metricsApp(t)
	if !a.TogglePrivacy() {
		t.Fatal("无法切换隐私模式")
	}
	a.mu.Lock()
	a.querySvc = query.NewService(query.Options{LiveProvider: func(context.Context, string) []domain.RequestMetricView {
		t.Error("隐私导出触发扫描")
		return nil
	}})
	a.mu.Unlock()
	for _, mode := range []domain.MetricsMode{domain.MetricsModeFiltered, domain.MetricsModeFull} {
		req := domain.MetricsExportRequest{Range: domain.MetricsRangeToday, Mode: mode, Format: domain.MetricsFormatJSON}
		if result, err := a.ExportMetricsSummary(req); err != telemetry.ErrPrivate || result.Content != "" {
			t.Fatal(result, err)
		}
	}
}
