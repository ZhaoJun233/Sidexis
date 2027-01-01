package telemetry

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"math"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/ZhaoJun233/sidexis/internal/domain"
)

func off() bool { return false }
func on() bool  { return true }

func fixture(format domain.MetricsFormat) (domain.MetricsExportRequest, domain.MetricsSummary) {
	req := domain.MetricsExportRequest{Range: "7d", Mode: "filtered", Format: format, SnapshotGeneration: 42,
		Filters: &domain.MetricsFilters{SourceKind: "pi", Status: "error", Scope: "main", ErrorCategory: "other", ModelQuery: `私人模型 C:\secret\alias sk-secret Prompt 回复`}}
	cost := 123.456
	a := domain.MetricsAggregate{
		TotalRequests: 40, StatusCounts: domain.RequestStatusCounts{OK: 10, Error: 25, RateLimited: 3, Unknown: 2},
		ErrorCounts:   domain.ErrorCategoryCounts{RateLimit: 1, Timeout: 2, Network: 3, ToolFailure: 4, PermissionDenied: 5, ContextLimit: 6, Other: 7},
		ErrorRequests: 28, ErrorRate: 0.74, TotalTokens: 9007199254740993, CacheHitRate: 0.25,
		AvgTTFTMs: 11, P95TTFTMs: 12, AvgDurationMs: 13, P95DurationMs: 14, MaxDurationMs: 15, AvgTokensPerSec: 16.5,
		TotalCostUSD: &cost, PartialCost: true, UnknownCostRequests: 8,
	}
	return req, domain.MetricsSummary{Range: req.Range, Mode: req.Mode, GeneratedAtMs: 123, Truncated: true, Totals: a,
		BySource: []domain.SourceMetrics{{SourceKind: "pi", Totals: a}}}
}

func provider(s domain.MetricsSummary) SummaryProvider {
	return func(context.Context, domain.MetricsExportRequest) (domain.MetricsSummary, error) { return s, nil }
}

func rejected(t *testing.T, ctx context.Context, e *Exporter, req domain.MetricsExportRequest, want error) {
	t.Helper()
	got, err := e.Export(ctx, req)
	if err == nil || (want != nil && !errors.Is(err, want)) || got != (domain.MetricsExportResult{}) || strings.Contains(err.Error(), "secret") {
		t.Fatalf("expected rejection (%v), got %d bytes, %v", want, len(got.Content), err)
	}
}

func TestClosedFormats(t *testing.T) {
	const aggregate = `{"totalRequests":40,"statusCounts":{"ok":10,"error":25,"rate_limited":3,"unknown":2},"errorCounts":{"rate_limit":1,"timeout":2,"network":3,"tool_failure":4,"permission_denied":5,"context_limit":6,"other":7},"errorRequests":28,"errorRate":0.74,"totalTokens":9007199254740993,"cacheHitRate":0.25,"avgTtftMs":11,"p95TtftMs":12,"avgDurationMs":13,"p95DurationMs":14,"maxDurationMs":15,"avgTokensPerSec":16.5,"totalCostUsd":123.456,"partialCost":true,"unknownCostRequests":8}`
	const header = "range,mode,generatedAtMs,truncated,sourceKind,totalRequests,ok,error,rate_limited,unknown,rate_limit,timeout,network,tool_failure,permission_denied,context_limit,other,errorRequests,errorRate,totalTokens,cacheHitRate,avgTtftMs,p95TtftMs,avgDurationMs,p95DurationMs,maxDurationMs,avgTokensPerSec,totalCostUsd,partialCost,unknownCostRequests,tokensSaturated\r\n"
	const values = ",40,10,25,3,2,1,2,3,4,5,6,7,28,0.74,9007199254740993,0.25,11,12,13,14,15,16.5,123.456,true,8,false\r\n"
	for format, want := range map[domain.MetricsFormat]string{
		"json": `{"range":"7d","mode":"filtered","generatedAtMs":123,"truncated":true,"totals":` + aggregate + `,"bySource":[{"sourceKind":"pi","totals":` + aggregate + `}]}`,
		"csv":  header + "7d,filtered,123,true," + values + "7d,filtered,123,true,pi" + values,
	} {
		req, s := fixture(format)
		e := NewExporter(func(ctx context.Context, r domain.MetricsExportRequest) (domain.MetricsSummary, error) {
			if !reflect.DeepEqual(r, req) || ctx != t.Context() {
				t.Fatal("request or context changed")
			}
			return s, nil
		}, off, off)
		got, err := e.Export(t.Context(), req)
		if err != nil || got != (domain.MetricsExportResult{Format: format, SnapshotGeneration: 42, Truncated: true, Content: want}) {
			t.Fatalf("%s: unexpected output %+v, %v", format, got, err)
		}
	}
}

func TestClosedEnums(t *testing.T) {
	never := NewExporter(func(context.Context, domain.MetricsExportRequest) (domain.MetricsSummary, error) {
		t.Fatal("invalid input reached provider")
		return domain.MetricsSummary{}, nil
	}, off, off)
	for _, mutate := range []func(*domain.MetricsExportRequest){
		func(r *domain.MetricsExportRequest) { r.Range = "30d" }, func(r *domain.MetricsExportRequest) { r.Mode = "secret" },
		func(r *domain.MetricsExportRequest) { r.Format = "xml" }, func(r *domain.MetricsExportRequest) { r.Filters.ErrorCategory = "secret" },
		func(r *domain.MetricsExportRequest) { r.Filters.Status = "secret" }, func(r *domain.MetricsExportRequest) { r.Filters.Scope = "secret" },
		func(r *domain.MetricsExportRequest) { r.Filters.SourceKind = "secret" },
	} {
		req, _ := fixture("json")
		mutate(&req)
		rejected(t, t.Context(), never, req, nil)
	}
	for _, format := range []domain.MetricsFormat{"json", "csv"} {
		req, s := fixture(format)
		for _, kind := range []domain.SourceKind{"团队甲", "=SUM(A1)", "", `C:\secret`, "pi\r\nsecret"} {
			s.BySource[0].SourceKind = kind
			rejected(t, t.Context(), NewExporter(provider(s), off, off), req, nil)
		}
		s.BySource = nil
		s.Mode = "secret"
		rejected(t, t.Context(), NewExporter(provider(s), off, off), req, nil)
		s.Mode, s.Range = req.Mode, "secret"
		rejected(t, t.Context(), NewExporter(provider(s), off, off), req, nil)
	}
}

func TestCSVText(t *testing.T) {
	for _, text := range []string{"=SUM(A1)", "+1", "-1", "@cmd", "\tX", "\rX"} {
		if CSVText(text) != "'"+text {
			t.Errorf("unsafe text %q", text)
		}
	}
	for _, text := range []string{"", "pi", "a,b", "x-y"} {
		if CSVText(text) != text {
			t.Errorf("changed text %q", text)
		}
	}
}

func TestPrivacyAndCancellation(t *testing.T) {
	req, s := fixture("json")
	never := func(context.Context, domain.MetricsExportRequest) (domain.MetricsSummary, error) {
		t.Fatal("blocked request reached provider")
		return s, nil
	}
	rejected(t, t.Context(), NewExporter(never, on, off), req, ErrPrivate)
	rejected(t, t.Context(), NewExporter(never, nil, off), req, nil)
	rejected(t, t.Context(), NewExporter(never, off, nil), req, nil)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	rejected(t, ctx, NewExporter(never, off, off), req, context.Canceled)
	ctx, cancel = context.WithCancel(t.Context())
	defer cancel()
	rejected(t, ctx, NewExporter(func(context.Context, domain.MetricsExportRequest) (domain.MetricsSummary, error) {
		cancel()
		return s, nil
	}, off, off), req, context.Canceled)
	private := false
	check := func() bool { return private }
	rejected(t, t.Context(), NewExporter(func(context.Context, domain.MetricsExportRequest) (domain.MetricsSummary, error) {
		private = true
		return s, nil
	}, check, off), req, ErrPrivate)
	private = false
	rejected(t, t.Context(), NewExporter(provider(s), check, func() bool { private = true; return false }), req, ErrPrivate)
	rejected(t, t.Context(), NewExporter(func(context.Context, domain.MetricsExportRequest) (domain.MetricsSummary, error) {
		return s, errors.New(`C:\secret`)
	}, off, off), req, nil)
}

func TestCosts(t *testing.T) {
	for _, format := range []domain.MetricsFormat{"json", "csv"} {
		for _, scenario := range []string{"hidden", "nil", "unknown"} {
			req, s := fixture(format)
			switch scenario {
			case "nil":
				s.Totals.TotalCostUSD = nil
			case "unknown":
				s.Totals.UnknownCostRequests = s.Totals.TotalRequests
			}
			s.BySource[0].Totals = s.Totals
			got, err := NewExporter(provider(s), off, func() bool { return scenario == "hidden" }).Export(t.Context(), req)
			if err != nil || strings.Contains(got.Content, "123.456") {
				t.Fatalf("%s: %+v %v", scenario, got, err)
			}
			if format == "json" {
				if !json.Valid([]byte(got.Content)) || strings.Contains(got.Content, "Cost") {
					t.Fatal(got.Content)
				}
			} else {
				rows, err := csv.NewReader(strings.NewReader(got.Content)).ReadAll()
				if err != nil || len(rows) != 3 {
					t.Fatal(got.Content, err)
				}
				for _, row := range rows[1:] {
					if strings.Join(row[27:30], "") != "" {
						t.Fatal(row)
					}
				}
			}
		}
	}
}

func TestFiniteAndSize(t *testing.T) {
	for _, format := range []domain.MetricsFormat{"json", "csv"} {
		for _, v := range []float64{math.NaN(), math.Inf(1), math.Inf(-1)} {
			for _, a := range []domain.MetricsAggregate{{ErrorRate: v}, {CacheHitRate: v}, {AvgTokensPerSec: v}, {TotalCostUSD: &v}} {
				req, s := fixture(format)
				s.BySource[0].Totals = a
				rejected(t, t.Context(), NewExporter(provider(s), off, on), req, nil)
				s.Totals, s.BySource = a, nil
				rejected(t, t.Context(), NewExporter(provider(s), off, off), req, nil)
			}
		}
		req, s := fixture(format)
		s.BySource = make([]domain.SourceMetrics, 6000)
		for i := range s.BySource {
			s.BySource[i] = domain.SourceMetrics{SourceKind: "pi", Totals: s.Totals}
		}
		rejected(t, t.Context(), NewExporter(provider(s), off, off), req, ErrTooLarge)
	}
}

func TestConcurrentSharedSummary(t *testing.T) {
	req, s := fixture("json")
	req.Mode, s.Mode, req.Filters = "full", "full", nil
	for _, r := range []domain.MetricsRange{"today", "current"} {
		req.Range, s.Range = r, r
		visible, hidden := NewExporter(provider(s), off, off), NewExporter(provider(s), off, on)
		var wg sync.WaitGroup
		for i := range 64 {
			wg.Go(func() {
				request, e, want := req, visible, 2
				if i%2 == 0 {
					request.Format = "csv"
				}
				if i%4 < 2 {
					e, want = hidden, 0
				}
				got, err := e.Export(t.Context(), request)
				if err != nil || strings.Count(got.Content, "123.456") != want {
					t.Errorf("shared costs changed: %+v %v", got, err)
				}
			})
		}
		wg.Wait()
	}
}
