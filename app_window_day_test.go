package main

import (
	"context"
	"testing"
	"time"

	"github.com/ZhaoJun233/sidexis/internal/config"
	"github.com/ZhaoJun233/sidexis/internal/domain"
	"github.com/ZhaoJun233/sidexis/internal/hub"
	"github.com/ZhaoJun233/sidexis/internal/query"
)

func TestWindowDayExport(t *testing.T) {
	now := time.Now()
	day := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	for _, window := range []string{"today", "7d"} {
		t.Run(window, func(t *testing.T) {
			cfg := config.Config{Agents: []domain.AgentSourceConfig{}}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			h := hub.New(hub.Options{InitialConfig: cfg})
			a := &App{cfg: cfg, hub: h, runCtx: ctx, runCancel: cancel, driver: &fakeWindowDriver{}, disableNative: true}
			a.wg.Go(func() { h.Run(ctx) })
			defer a.shutdown(ctx)
			clock := day.Add(-time.Second)
			old := day.Add(-12 * time.Hour)
			if window == "7d" {
				old = old.AddDate(0, 0, -6)
			}
			cross := false
			a.querySvc = query.NewService(query.Options{Clock: func() time.Time { return clock }, LiveProvider: func(context.Context, string) []domain.RequestMetricView {
				if cross {
					clock = day.Add(time.Second)
				}
				return []domain.RequestMetricView{{ID: "old", TimestampMs: old.UnixMilli(), InputTokens: 110000}}
			}})
			a.initMetrics()
			export := func(serial uint64, allowed bool) {
				t.Helper()
				for _, format := range []domain.MetricsFormat{"json", "csv"} {
					out, err := a.ExportMetricsSummary(domain.MetricsExportRequest{Range: domain.MetricsRange(window), Mode: domain.MetricsModeFiltered, SnapshotGeneration: serial, Format: format})
					if (err == nil) != allowed || (out.Content != "") != allowed {
						t.Fatal(format, allowed, err)
					}
				}
			}
			q, err := a.QueryRequests(window, true)
			if err != nil || q.KPI.TotalTokens != 110000 {
				t.Fatal(q, err)
			}
			saved := a.metrics.snapshots[domain.MetricsRange(window)]
			saved.result.GeneratedAtMs = day.Add(time.Second).UnixMilli()
			a.metrics.snapshots[domain.MetricsRange(window)] = saved
			export(q.SnapshotGeneration, false)
			cross = true
			if _, err := a.QueryRequests(window, true); err == nil {
				t.Fatal("跨日结果不应交付")
			}
			export(q.SnapshotGeneration, false)
			fresh, err := a.QueryRequests(window, false)
			if err != nil || len(fresh.Items) != 0 || fresh.WindowDayMs != day.UnixMilli() {
				t.Fatal(fresh, err)
			}
			export(fresh.SnapshotGeneration, true)
		})
	}
}
