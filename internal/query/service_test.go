package query

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ZhaoJun233/sidexis/internal/config"
	"github.com/ZhaoJun233/sidexis/internal/domain"
)

func TestWindowAndGeneration(t *testing.T) {
	now := time.Date(2026, 12, 11, 23, 59, 59, 0, time.FixedZone("local", 8*3600))
	start := rangeStartTime(now, RangeToday)
	var epoch uint64
	svc := NewService(Options{Clock: func() time.Time { return now }, MockEpoch: func() uint64 { return epoch }, LiveProvider: func(context.Context, string) []domain.RequestMetricView {
		return []domain.RequestMetricView{{TimestampMs: start.UnixMilli(), ID: "today"}, {TimestampMs: start.AddDate(0, 0, -6).UnixMilli(), ID: "week"}, {TimestampMs: start.AddDate(0, 0, -6).UnixMilli() - 1, ID: "old"}, {TimestampMs: -1}, {TimestampMs: 0}, {TimestampMs: now.Add(6 * time.Minute).UnixMilli()}}
	}})
	query := func(window string, n int) uint64 {
		t.Helper()
		res, err := svc.Query(context.Background(), config.Config{}, window, "", false)
		if err != nil || len(res.Items) != n || res.SnapshotGeneration == 0 {
			t.Fatal(err, res)
		}
		return res.SnapshotGeneration
	}
	g := query(RangeToday, 1)
	if query(RangeToday, 1) != g {
		t.Fatal("cache miss")
	}
	w := query(Range7Days, 2)
	epoch++
	if query(Range7Days, 2) <= w {
		t.Fatal("epoch not invalidated")
	}
	g = query(RangeToday, 1)
	now = now.Add(time.Second)
	if query(RangeToday, 0) <= g {
		t.Fatal("midnight cache hit")
	}
	query(Range7Days, 1)
}

func TestSingleFlightCancelAndCacheIsolation(t *testing.T) {
	var calls atomic.Int32
	entered, release := make(chan struct{}), make(chan struct{})
	svc := NewService(Options{LiveProvider: func(ctx context.Context, _ string) []domain.RequestMetricView {
		if calls.Add(1) == 1 {
			close(entered)
			select {
			case <-release:
			case <-ctx.Done():
			}
		}
		return []domain.RequestMetricView{{TimestampMs: time.Now().UnixMilli(), ID: "original"}}
	}})
	query := func(ctx context.Context) (domain.QueryResult, error) {
		return svc.Query(ctx, config.Config{}, RangeToday, "", false)
	}
	results := make(chan domain.QueryResult, 20)
	for range 20 {
		go func() {
			r, err := query(context.Background())
			if err != nil {
				t.Error(err)
			}
			results <- r
		}()
	}
	<-entered
	waiter, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancel()
	if _, err := query(waiter); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
	close(release)
	for range 20 {
		r := <-results
		if r.SnapshotGeneration != 1 || len(r.Items) != 1 || r.Items[0].ID != "original" {
			t.Fatal(r)
		}
		r.Items[0].ID = "changed"
	}
	if calls.Load() != 1 {
		t.Fatal(calls.Load())
	}
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	svc = NewService(Options{LiveProvider: func(context.Context, string) []domain.RequestMetricView { calls.Add(1); stop(); return nil }})
	if _, err := query(ctx); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if _, err := query(context.Background()); err != nil || calls.Load() != 3 {
		t.Fatal(err, calls.Load())
	}
}

func TestDedupAndErrorCounts(t *testing.T) {
	now := time.Now()
	ts := now.UnixMilli()
	rows := []domain.RequestMetricView{
		{AdapterKind: "codex", Source: "mock", SourceID: "a|b", SessionID: "c", ID: "r", TimestampMs: ts - 1, Status: "error", ErrorCategory: domain.ErrorTimeout, ErrorSummary: "timeout", OutputTokens: 500},
		{AdapterKind: "codex", Source: "mock", SourceID: "a|b", SessionID: "c", ID: "r", TimestampMs: ts, Status: "ok", ErrorCategory: domain.ErrorTimeout, ErrorSummary: "timeout"},
		{AdapterKind: "codex", Source: "mock", SourceID: "a", SessionID: "b|c", ID: "r", TimestampMs: ts, Status: "rate_limited"},
		{AdapterKind: "private", Source: "claude", SourceID: "a", SessionID: "b|c", ID: "r", TimestampMs: ts, Status: "error", ErrorSummary: "TLS handshake"},
		{ID: "x", TimestampMs: ts, Status: "private", ErrorCategory: "raw"},
	}
	svc := NewService(Options{Clock: func() time.Time { return now }, LiveProvider: func(context.Context, string) []domain.RequestMetricView { return rows }})
	r, err := svc.Query(context.Background(), config.Config{}, RangeToday, "", false)
	if err != nil || len(r.Items) != 4 || r.KPI.ErrorRequests != 2 || domain.CountRequestErrors(r.Items) != (domain.ErrorCategoryCounts{Network: 1, RateLimit: 1}) {
		t.Fatal(err, r)
	}
	for _, it := range r.Items {
		if it.Status == "ok" && (it.ErrorCategory != "" || it.ErrorSummary != "" || it.SourceKind != domain.SourceCodex) || it.AdapterKind == "private" && it.SourceKind != domain.SourceOther || it.ID == "x" && (it.Status != "unknown" || it.ErrorCategory != "") {
			t.Fatal(it)
		}
	}
	private, err := svc.Query(context.Background(), config.Config{PrivacyMode: true}, RangeToday, "", false)
	if err != nil || private.SnapshotGeneration != r.SnapshotGeneration || domain.CountRequestErrors(private.Items) != domain.CountRequestErrors(r.Items) {
		t.Fatal(private, err)
	}
}

func TestBudgetScanTimeout(t *testing.T) {
	for _, scope := range []string{"global", "source"} {
		svc := NewService(Options{LiveProvider: func(ctx context.Context, _ string) []domain.RequestMetricView { <-ctx.Done(); return nil }})
		svc.timeout = time.Millisecond
		got, err := svc.ComputeBudgetUsage(t.Context(), config.Config{}, "daily", scope)
		if err == nil && !got.Truncated {
			t.Fatalf("%s 超时仍返回有效预算: %+v", scope, got)
		}
	}
}

func TestScanBoundsAndFatalErrors(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "projects")
	cfg := config.Config{Agents: []domain.AgentSourceConfig{{Kind: "claude", ID: "real", Name: "codex", LogDir: root, Enabled: true}}}
	svc := NewService(Options{})
	query := func() (domain.QueryResult, error) { return svc.Query(context.Background(), cfg, RangeToday, "", false) }
	if err := os.WriteFile(dir, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := query(); err == nil {
		t.Fatal("expected invalid root error")
	}
	if err := os.Remove(dir); err != nil {
		t.Fatal(err)
	}
	dir = filepath.Join(dir, "p")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"a", "b"} {
		if err := os.WriteFile(filepath.Join(dir, name+".jsonl"), []byte(`{"type":"system","subtype":"api_error","requestId":"r","error":{"status":403,"message":"failed to generate response"}}`), 0600); err != nil {
			t.Fatal(err)
		}
	}
	svc.files = 1
	if r, err := query(); err != nil || !r.Truncated || len(r.Items) != 1 || r.Items[0].ErrorCategory != domain.ErrorPermissionDenied || r.Items[0].SourceKind != domain.SourceClaude {
		t.Fatal(err, r)
	}
	svc.files = 2
	svc.requests = 1
	if r, err := query(); err != nil || !r.Truncated || len(r.Items) != 1 {
		t.Fatal(err, r)
	}
	svc.requests = 2
	svc.timeout = time.Nanosecond
	if r, err := query(); err != nil || !r.Truncated {
		t.Fatal(err, r)
	}
	svc.timeout = time.Second
	if r, err := query(); err != nil || r.Truncated || len(r.Items) != 2 {
		t.Fatal(err, r)
	}
}

func TestCurrentWindowAndMockBudget(t *testing.T) {
	now := time.Now()
	rows := make([]domain.RequestMetricView, 501)
	for i := range rows {
		rows[i] = domain.RequestMetricView{ID: strconv.Itoa(i), TimestampMs: now.UnixMilli() + int64(i), InputTokens: 1, IsMock: i != 0, Source: "mock"}
	}
	svc := NewService(Options{Clock: func() time.Time { return now }, LiveProvider: func(context.Context, string) []domain.RequestMetricView { return rows }})
	cfg := config.Config{MockMode: true}
	r, err := svc.Query(context.Background(), cfg, RangeCurrent, "s", false)
	if err != nil || len(r.Items) != 500 || r.Items[0].ID != "500" || rows[0].ID != "0" {
		t.Fatal(err, r.KPI)
	}
	again, err := svc.Query(context.Background(), cfg, RangeCurrent, "s", false)
	if err != nil || again.SnapshotGeneration != r.SnapshotGeneration {
		t.Fatal(err, again.SnapshotGeneration)
	}
	if usage, err := svc.ComputeBudgetUsage(context.Background(), cfg, "daily", "global"); err != nil || usage.Truncated || usage.TotalTokens != 1 {
		t.Fatal(usage, err)
	}
}

func TestQueryServiceCrossSessionScanSkipsTranscriptsAndRedacts(t *testing.T) {
	now := time.Date(2026, 12, 11, 15, 0, 0, 0, time.Local)
	claudeRoot := t.TempDir()
	codexRoot := t.TempDir()

	// 1. 构造 Claude 主会话、子 Agent 与应被严格跳过的 transcripts/ 冷归档
	mainDir := filepath.Join(claudeRoot, "projects", "E--item-Sidexis")
	subDir := filepath.Join(mainDir, "sess-1", "subagents")
	coldDir := filepath.Join(claudeRoot, "transcripts")
	for _, d := range []string{subDir, coldDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatalf("创建目录失败: %v", err)
		}
	}

	reqTS := now.Add(-10 * time.Minute).UTC()
	mainJSONL := strings.Join([]string{
		`{"type":"api-request","requestRef":"req-main-1","startTime":"` + reqTS.Format(time.RFC3339Nano) + `","requestedModel":"claude-sonnet-4-5","sessionId":"sess-1"}`,
		`{"type":"assistant","requestRef":"req-main-1","timestamp":"` + reqTS.Add(800*time.Millisecond).Format(time.RFC3339Nano) + `","sessionId":"sess-1","message":{"id":"m1","model":"claude-sonnet-4-5","content":[{"type":"thinking","text":"plan"}]}}`,
		`{"type":"assistant","requestRef":"req-main-1","timestamp":"` + reqTS.Add(4800*time.Millisecond).Format(time.RFC3339Nano) + `","sessionId":"sess-1","message":{"id":"m1","model":"claude-sonnet-4-5","usage":{"input_tokens":1000,"cache_creation_input_tokens":0,"cache_read_input_tokens":4000,"output_tokens":400},"content":[{"type":"text","text":"done"}]}}`,
	}, "\n") + "\n"
	if err := os.WriteFile(filepath.Join(mainDir, "sess-1.jsonl"), []byte(mainJSONL), 0o644); err != nil {
		t.Fatalf("写入主日志失败: %v", err)
	}

	subJSONL := `{"type":"assistant","requestRef":"req-sub-1","isSidechain":true,"agentId":"sub1","timestamp":"` + reqTS.Add(1*time.Minute).Format(time.RFC3339Nano) + `","sessionId":"sess-1","message":{"id":"sm1","model":"gemini-4-neon","usage":{"input_tokens":500,"output_tokens":200},"content":[{"type":"text","text":"sub"}]}}` + "\n"
	if err := os.WriteFile(filepath.Join(subDir, "agent-sub1.jsonl"), []byte(subJSONL), 0o644); err != nil {
		t.Fatalf("写入子 Agent 日志失败: %v", err)
	}

	// 冷归档文件必须跳过
	coldJSONL := `{"type":"assistant","requestRef":"req-cold","timestamp":"` + reqTS.Format(time.RFC3339Nano) + `","sessionId":"cold","message":{"id":"cm1","model":"claude-opus-4","usage":{"input_tokens":9999,"output_tokens":999},"content":[{"type":"text","text":"cold"}]}}` + "\n"
	if err := os.WriteFile(filepath.Join(coldDir, "cold.jsonl"), []byte(coldJSONL), 0o644); err != nil {
		t.Fatalf("写入冷归档失败: %v", err)
	}

	// 2. 构造 Codex rollout 日志（含 response_id 1:1 去重与 task_complete TTFT）
	codexDayDir := filepath.Join(codexRoot, "sessions", "2026", "12", "11")
	if err := os.MkdirAll(codexDayDir, 0o755); err != nil {
		t.Fatalf("创建 Codex 目录失败: %v", err)
	}
	codexJSONL := strings.Join([]string{
		`{"timestamp":"` + reqTS.Format(time.RFC3339Nano) + `","type":"session_meta","payload":{"id":"codex-s1","cwd":"C:\\Users\\alice\\repo","model":"gpt-5-codex"}}`,
		`{"timestamp":"` + reqTS.Add(3*time.Second).Format(time.RFC3339Nano) + `","type":"token_usage_record","payload":{"response_id":"resp-1","model":"gpt-5-codex","input_tokens":2000,"cached_input_tokens":1000,"output_tokens":300,"duration_ms":3000}}`,
		`{"timestamp":"` + reqTS.Add(3*time.Second).Format(time.RFC3339Nano) + `","type":"token_usage_record","payload":{"response_id":"resp-1","model":"gpt-5-codex","input_tokens":2000,"cached_input_tokens":1000,"output_tokens":300,"duration_ms":3000}}`,
		`{"timestamp":"` + reqTS.Add(3100*time.Millisecond).Format(time.RFC3339Nano) + `","type":"event_msg","payload":{"type":"task_complete","response_id":"resp-1","time_to_first_token_ms":600}}`,
	}, "\n") + "\n"
	if err := os.WriteFile(filepath.Join(codexDayDir, "rollout-1.jsonl"), []byte(codexJSONL), 0o644); err != nil {
		t.Fatalf("写入 Codex 日志失败: %v", err)
	}

	cfg := config.DefaultConfig()
	cfg.Agents = []domain.AgentSourceConfig{
		{ID: "claude-default", Name: "Claude Code", Kind: config.AgentKindClaude, LogDir: claudeRoot, Enabled: true},
		{ID: "codex-1", Name: "Codex CLI", Kind: config.AgentKindCodex, LogDir: codexRoot, Enabled: true},
	}
	cfg.CustomPricing = []domain.ModelPricingRule{
		{Pattern: "gemini-4-neon", InputPerMTok: 1.0, OutputPerMTok: 4.0},
	}
	cfg.PrivacyMode = true

	svc := NewService(Options{
		Clock: func() time.Time { return now },
	})

	res, err := svc.Query(context.Background(), cfg, RangeToday, "", true)
	if err != nil {
		t.Fatalf("跨会话查询失败: %v", err)
	}
	// 期望：Claude 主会话 1 条 + Claude 子 Agent 1 条 + Codex 去重后 1 条 = 3 条（冷归档跳过）
	if res.KPI.TotalRequests != 3 {
		t.Fatalf("期望 3 条请求（跳过冷归档且去重），实际 %d: %+v", res.KPI.TotalRequests, res.Items)
	}
	if !res.KPI.HasCost || res.KPI.TotalCostUSD <= 0 {
		t.Fatalf("期望命中内置与自定义单价计算总费用，实际 %+v", res.KPI)
	}

	for _, it := range res.Items {
		if it.Model != "" || it.Source != "" || it.ErrorSummary != "" || it.ID == "req-main-1" {
			t.Fatal("隐私查询残留原文")
		}
	}
	cfg.PrivacyMode = false
	res, err = svc.Query(context.Background(), cfg, RangeToday, "", false)
	if err != nil {
		t.Fatal(err)
	}
	byID := make(map[string]domain.RequestMetricView)
	for _, it := range res.Items {
		byID[it.ID] = it
	}
	if mainReq, ok := byID["req-main-1"]; !ok || mainReq.TTFTMs != 800 || mainReq.TTFTApproximate || mainReq.TotalDurationMs != 4800 {
		t.Fatalf("Claude 主请求精确 TTFT 与耗时异常: %+v", mainReq)
	}
	if subReq, ok := byID["req-sub-1"]; !ok || !subReq.IsSubagent || !subReq.HasCost {
		t.Fatalf("Claude 子 Agent 自定义模型单价未生效: %+v", subReq)
	}
	if codexReq, ok := byID["resp-1"]; !ok || codexReq.TTFTMs != 600 || codexReq.TTFTApproximate {
		t.Fatalf("Codex task_complete TTFT 关联失败: %+v", codexReq)
	}
}
