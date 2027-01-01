package main

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/ZhaoJun233/sidexis/internal/domain"
	"github.com/ZhaoJun233/sidexis/internal/telemetry"
)

var errMetricsStale = errors.New("查询快照已变化，请刷新后重试")

// 仅保留今日和近七天各一份已交付快照，避免筛选导出重新扫盘改变口径。
type metricsState struct {
	exporter  *telemetry.Exporter
	serial    uint64
	latest    map[domain.MetricsRange]uint64
	snapshots map[domain.MetricsRange]metricsSnapshot
}

type metricsSnapshot struct {
	view   uint64
	result domain.QueryResult
}

func (m *metricsState) invalidate() {
	clear(m.latest)
	clear(m.snapshots)
}

func (m *metricsState) beginQuery(window string) uint64 {
	m.serial++
	if m.latest == nil {
		m.latest = make(map[domain.MetricsRange]uint64)
		m.snapshots = make(map[domain.MetricsRange]metricsSnapshot)
	}
	switch r := domain.MetricsRange(window); r {
	case domain.MetricsRangeToday, domain.MetricsRange7Days:
		m.latest[r] = m.serial
		delete(m.snapshots, r)
	}
	return m.serial
}

func (m *metricsState) remember(window string, serial, view uint64, result *domain.QueryResult) bool {
	if result.Range == "current" {
		result.SnapshotGeneration = view
		return true
	}
	r := domain.MetricsRange(window)
	if m.latest[r] != serial {
		return false
	}
	result.SnapshotGeneration = serial
	saved := *result
	saved.Items = slices.Clone(result.Items)
	m.snapshots[r] = metricsSnapshot{view, saved}
	return true
}

func (a *App) initMetrics() {
	a.metrics.exporter = telemetry.NewExporter(a.provideMetrics, func() bool {
		a.mu.Lock()
		defer a.mu.Unlock()
		return a.cfg.PrivacyMode || a.closing
	}, func() bool { a.mu.Lock(); defer a.mu.Unlock(); return a.cfg.HideCost })
}

// ExportMetricsSummary 只返回离线摘要，不写文件、不启动监听服务。
func (a *App) ExportMetricsSummary(req domain.MetricsExportRequest) (domain.MetricsExportResult, error) {
	var empty domain.MetricsExportResult
	a.mu.Lock()
	if a.cfg.PrivacyMode {
		a.mu.Unlock()
		return empty, telemetry.ErrPrivate
	}
	ctx, exporter, h, epoch := a.runCtx, a.metrics.exporter, a.hub, a.viewGeneration
	if a.closing || ctx == nil || exporter == nil || h == nil {
		a.mu.Unlock()
		return empty, errors.New("指标摘要导出尚未就绪")
	}
	a.wg.Add(1)
	a.mu.Unlock()
	defer a.wg.Done()
	if req.Mode == domain.MetricsModeFiltered && req.SnapshotGeneration == 0 {
		return empty, errMetricsStale
	}
	if req.Mode == domain.MetricsModeFull && (req.Filters != nil || req.SnapshotGeneration != 0) {
		return empty, errors.New("全范围摘要不接受筛选条件或快照代次")
	}
	exportDay := time.Now().Format(time.DateOnly)
	view := h.GetSnapshot(ctx).ViewGeneration
	result, err := exporter.Export(ctx, req)
	if err != nil {
		return empty, err
	}
	latest := h.GetSnapshot(ctx).ViewGeneration
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.cfg.PrivacyMode {
		return empty, telemetry.ErrPrivate
	}
	if a.closing || epoch != a.viewGeneration || ctx.Err() != nil || view != latest {
		return empty, errMetricsStale
	}
	if req.Range != domain.MetricsRangeCurrent && exportDay != time.Now().Format(time.DateOnly) {
		return empty, errMetricsStale
	}
	if req.Mode == domain.MetricsModeFiltered && req.Range != domain.MetricsRangeCurrent && a.metrics.latest[req.Range] != req.SnapshotGeneration {
		return empty, errMetricsStale
	}
	return result, nil
}

func (a *App) provideMetrics(ctx context.Context, req domain.MetricsExportRequest) (domain.MetricsSummary, error) {
	var empty domain.MetricsSummary
	a.mu.Lock()
	if a.cfg.PrivacyMode || a.closing {
		a.mu.Unlock()
		return empty, telemetry.ErrPrivate
	}
	h, svc, cfg := a.hub, a.querySvc, a.cfg.Clone()
	cfg.MockMode = cfg.MockMode || a.mockRunning
	saved := a.metrics.snapshots[req.Range]
	a.mu.Unlock()
	snap := h.GetSnapshot(ctx)
	if snap.Config.PrivacyMode {
		return empty, telemetry.ErrPrivate
	}
	var result domain.QueryResult
	switch {
	case req.Range == domain.MetricsRangeCurrent:
		if req.Mode == domain.MetricsModeFiltered && snap.ViewGeneration != req.SnapshotGeneration {
			return empty, errMetricsStale
		}
		result.GeneratedAtMs = snap.GeneratedAtMs
		if snap.ActiveSession != nil {
			result.Items = snap.ActiveSession.Requests
		}
	case req.Mode == domain.MetricsModeFiltered:
		result = saved.result
		if saved.view != snap.ViewGeneration || result.SnapshotGeneration != req.SnapshotGeneration {
			return empty, errMetricsStale
		}
	default:
		var err error
		result, err = svc.Query(ctx, cfg, string(req.Range), "", false)
		if err != nil {
			return empty, err
		}
	}
	if req.Range != domain.MetricsRangeCurrent {
		now := time.Now()
		start := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
		if result.WindowDayMs != start.UnixMilli() {
			return empty, errMetricsStale
		}
	}
	hidden := make(map[string]bool)
	for _, s := range snap.Config.HiddenSessions {
		hidden[s.SessionID] = true
	}
	all := make([]domain.RequestMetricView, 0, len(result.Items))
	for _, row := range result.Items {
		if err := ctx.Err(); err != nil {
			return empty, err
		}
		row.SourceKind = domain.SourceKindForAdapter(row.AdapterKind)
		if !matchesMetrics(row, req.Filters, hidden[row.SessionID]) {
			continue
		}
		all = append(all, row)
	}
	summary := domain.MetricsSummary{Range: req.Range, Mode: req.Mode, GeneratedAtMs: result.GeneratedAtMs, Truncated: result.Truncated, Totals: aggregateMetrics(all)}
	// 复用筛选副本，避免为每种来源再复制一份请求。
	slices.SortStableFunc(all, func(a, b domain.RequestMetricView) int {
		return strings.Compare(string(a.SourceKind), string(b.SourceKind))
	})
	for len(all) > 0 {
		kind := all[0].SourceKind
		n := 1
		for n < len(all) && all[n].SourceKind == kind {
			n++
		}
		summary.BySource = append(summary.BySource, domain.SourceMetrics{SourceKind: kind, Totals: aggregateMetrics(all[:n])})
		all = all[n:]
	}
	return summary, nil
}

func matchesMetrics(r domain.RequestMetricView, f *domain.MetricsFilters, hidden bool) bool {
	if f == nil {
		return true
	}
	if f.ExcludeHidden && hidden || f.SourceKind != "" && f.SourceKind != r.SourceKind || f.Scope == domain.MetricsScopeMain && r.IsSubagent || f.Scope == domain.MetricsScopeSubagent && !r.IsSubagent {
		return false
	}
	status := domain.NormalizeRequestStatus(r.Status)
	if f.Status != "" && status != f.Status {
		return false
	}
	if f.ErrorCategory != "" {
		if status != domain.RequestError && status != domain.RequestRateLimited {
			return false
		}
		if r.ErrorCategory == "" {
			r.ErrorCategory = domain.ErrorOther
		}
		if f.ErrorCategory != r.ErrorCategory {
			return false
		}
	}
	q := strings.ToLower(strings.TrimSpace(f.ModelQuery))
	return q == "" || strings.Contains(strings.ToLower(r.Model), q) || strings.Contains(strings.ToLower(r.SessionName), q)
}

func aggregateMetrics(rows []domain.RequestMetricView) domain.MetricsAggregate {
	k := domain.ComputeQueryKPI(rows)
	a := domain.MetricsAggregate{TotalRequests: k.TotalRequests, ErrorCounts: domain.CountRequestErrors(rows), ErrorRequests: k.ErrorRequests, ErrorRate: k.ErrorRate, TotalTokens: k.TotalTokens, TokensSaturated: k.TokensSaturated, CacheHitRate: k.CacheHitRate, AvgTTFTMs: k.AvgTTFTMs, P95TTFTMs: k.P95TTFTMs, AvgDurationMs: k.AvgDurationMs, P95DurationMs: k.P95DurationMs, MaxDurationMs: k.MaxDurationMs, AvgTokensPerSec: k.AvgTokensPerSec}
	if k.HasCost {
		a.TotalCostUSD = &k.TotalCostUSD
		a.PartialCost = k.PartialCost
		a.UnknownCostRequests = k.UnknownCostRequests
	}
	for _, r := range rows {
		switch domain.NormalizeRequestStatus(r.Status) {
		case domain.RequestOK:
			a.StatusCounts.OK++
		case domain.RequestError:
			a.StatusCounts.Error++
		case domain.RequestRateLimited:
			a.StatusCounts.RateLimited++
		default:
			a.StatusCounts.Unknown++
		}
	}
	return a
}
