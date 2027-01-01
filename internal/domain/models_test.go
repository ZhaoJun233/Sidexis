package domain

import (
	"encoding/json"
	"math"
	"os"
	"strconv"
	"testing"
)

func TestSharedTokenBoundaries(t *testing.T) {
	data, err := os.ReadFile("../../frontend/src/utils/token-boundaries.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases [][]json.RawMessage
	if err := json.Unmarshal(data, &cases); err != nil {
		t.Fatal(err)
	}
	for _, tc := range cases {
		var a, b, c, d string
		var rate float64
		var expected int64
		var saturated bool
		for i, dst := range []any{&a, &b, &expected, &saturated, &c, &d, &rate} {
			if err := json.Unmarshal(tc[i], dst); err != nil {
				t.Fatal(err)
			}
		}
		parse := func(s string) int64 {
			v, err := strconv.ParseInt(s, 10, 64)
			if err != nil {
				t.Fatal(err)
			}
			return v
		}
		k := ComputeQueryKPI([]RequestMetricView{{InputTokens: parse(a), CacheReadTokens: parse(b)}, {InputTokens: parse(c), CacheReadTokens: parse(d)}})
		if k.CacheHitRate != rate || k.TotalTokens != expected || k.TokensSaturated != saturated {
			t.Fatal(a, b, k)
		}
	}
}

func TestTimingNearestRank(t *testing.T) {
	for _, tc := range []struct{ n, avg, p95 int64 }{{0, 0, 0}, {1, 1, 1}, {2, 1, 2}, {19, 10, 19}, {20, 10, 19}, {21, 11, 20}} {
		var rows []RequestMetricView
		for i := tc.n; i > 0; i-- {
			rows = append(rows, RequestMetricView{TTFTMs: i, TotalDurationMs: i})
		}
		k := ComputeQueryKPI(rows)
		if k.AvgTTFTMs != tc.avg || k.AvgDurationMs != tc.avg || k.P95TTFTMs != tc.p95 || k.P95DurationMs != tc.p95 || k.MaxDurationMs != tc.n {
			t.Errorf("n=%d %+v", tc.n, k)
		}
	}
}

func TestKPIClosedStatusCostAndBounds(t *testing.T) {
	rows := []RequestMetricView{{Status: "ok", HasCost: true, CostUSD: 1, InputTokens: -2, CacheCreationTokens: 3, CacheReadTokens: 7, ErrorCategory: ErrorRateLimit}, {Status: "error", ErrorCategory: ErrorTimeout, TotalDurationMs: -1}, {Status: "rate_limited", ErrorCategory: ErrorRateLimit}, {Status: "private"}, {}}
	k := ComputeQueryKPI(rows)
	if k.TotalRequests != 5 || k.ErrorRequests != 2 || k.ErrorRate != 2.0/3 || k.TotalTokens != 10 || k.CacheHitRate != .7 || k.UnknownCostRequests != 4 || !k.PartialCost || k.TotalCostUSD != 1 || k.MaxDurationMs != 0 || k.AvgDurationMs != 0 || k.P95DurationMs != 0 {
		t.Fatal(k)
	}
	if counts := CountRequestErrors(rows); counts != (ErrorCategoryCounts{Timeout: 1, RateLimit: 1}) {
		t.Fatal(counts)
	}
	if k = ComputeQueryKPI(rows[3:]); k.ErrorRate != 0 || k.PartialCost || k.HasCost || k.UnknownCostRequests != 2 {
		t.Fatal(k)
	}
	k = ComputeQueryKPI([]RequestMetricView{{TotalDurationMs: math.MaxInt64, InputTokens: math.MaxInt64}, {TotalDurationMs: math.MaxInt64, CacheReadTokens: math.MaxInt64}})
	if k.AvgDurationMs != math.MaxInt64 || k.TotalTokens != MaxExactTokens || !k.TokensSaturated || k.CacheHitRate != .5 {
		t.Fatal(k)
	}
}

func TestResolveModelSpecAndCost(t *testing.T) {
	t.Run("内置模型窗口与单价估算", func(t *testing.T) {
		spec := ResolveModelSpec("claude-sonnet-4-5", nil, 0)
		if spec.ContextWindow != 200_000 {
			t.Fatalf("期望默认窗口 200000，实际 %d", spec.ContextWindow)
		}
		if !spec.HasCost {
			t.Fatal("期望 sonnet 具备内置单价")
		}
		cost, ok := EstimateCostUSD("claude-sonnet-4-5", 1_000_000, 0, 0, 1_000_000)
		if !ok {
			t.Fatal("期望估算成功")
		}
		if math.Abs(cost-18.0) > 1e-9 {
			t.Fatalf("期望费用 18.0，实际 %.6f", cost)
		}
	})

	t.Run("带1m标记模型自动识别百万窗口", func(t *testing.T) {
		spec := ResolveModelSpec("claude-opus-5-5[1m]", nil, 0)
		if spec.ContextWindow != 1_000_000 {
			t.Fatalf("期望 1000000 窗口，实际 %d", spec.ContextWindow)
		}
		if !spec.HasCost || spec.Pricing.InputPerMTok != 15.0 {
			t.Fatalf("期望沿用 opus 单价，实际 %+v", spec)
		}
	})

	t.Run("未知自定义模型回退200K窗口且费用未知", func(t *testing.T) {
		spec := ResolveModelSpec("custom-relay/mystery-model", nil, 0)
		if spec.ContextWindow != DefaultContextWindow {
			t.Fatalf("期望回退窗口 %d，实际 %d", DefaultContextWindow, spec.ContextWindow)
		}
		if spec.HasCost {
			t.Fatal("未知模型不应有费用")
		}
		if cost, ok := EstimateCostUSD("custom-relay/mystery-model", 1000, 0, 0, 500); ok || cost != 0 {
			t.Fatalf("期望未知模型返回 (0, false)，实际 (%v, %v)", cost, ok)
		}
	})

	t.Run("未知自定义模型带1m标记仍可识别百万窗口但费用未知", func(t *testing.T) {
		spec := ResolveModelSpec("ccs-relay/custom-neon[1m]", nil, 0)
		if spec.ContextWindow != Extended1MContextWindow {
			t.Fatalf("期望 1M 窗口，实际 %d", spec.ContextWindow)
		}
		if spec.HasCost {
			t.Fatal("未知中转模型费用应标为未知")
		}
	})

	t.Run("模型覆盖与会话覆盖优先级", func(t *testing.T) {
		overrides := map[string]int{
			"custom-relay": 512_000,
		}
		spec := ResolveModelSpec("custom-relay/foo", overrides, 0)
		if spec.ContextWindow != 512_000 {
			t.Fatalf("期望命中模型覆盖 512000，实际 %d", spec.ContextWindow)
		}
		specSession := ResolveModelSpec("custom-relay/foo", overrides, 128_000)
		if specSession.ContextWindow != 128_000 {
			t.Fatalf("期望会话覆盖优先 128000，实际 %d", specSession.ContextWindow)
		}
	})
}

func TestCacheHitRateAndContextLevel(t *testing.T) {
	if rate := CalculateCacheHitRate(0, 0, 0); rate != 0 || math.IsNaN(rate) {
		t.Fatalf("分母为 0 必须返回 0，实际 %v", rate)
	}
	if rate := CalculateCacheHitRate(100, 100, 800); math.Abs(rate-0.8) > 1e-9 {
		t.Fatalf("期望命中率 0.8，实际 %v", rate)
	}
	if got := CalculateContextTokens(1000, 2000, 3000, 500); got != 6500 {
		t.Fatalf("期望上下文总 Token 为 6500，实际 %d", got)
	}
	if got := ClassifyContextLevel(0.64, 0.65, 0.80); got != "green" {
		t.Fatalf("期望 green，实际 %s", got)
	}
	if got := ClassifyContextLevel(0.65, 0.65, 0.80); got != "yellow" {
		t.Fatalf("期望 yellow，实际 %s", got)
	}
	if got := ClassifyContextLevel(0.80, 0.65, 0.80); got != "red" {
		t.Fatalf("期望 red，实际 %s", got)
	}
}

func TestCustomPricingTokensPerSecAndQueryKPI(t *testing.T) {
	custom := []ModelPricingRule{
		{
			Pattern:           "gemini-4-neon",
			InputPerMTok:      1.25,
			CacheWritePerMTok: 1.5,
			CacheReadPerMTok:  0.125,
			OutputPerMTok:     5.0,
		},
		{
			// 自定义规则优先级高于内置 sonnet 表
			Pattern:           "sonnet",
			InputPerMTok:      2.0,
			CacheWritePerMTok: 2.0,
			CacheReadPerMTok:  0.2,
			OutputPerMTok:     10.0,
		},
	}

	cost, ok := EstimateCostUSDWithRules("server/group/gemini-4-neon", custom, 1_000_000, 0, 0, 1_000_000)
	if !ok || math.Abs(cost-6.25) > 1e-9 {
		t.Fatalf("自定义模型单价匹配失败: cost=%v ok=%v", cost, ok)
	}
	overrideCost, ok := EstimateCostUSDWithRules("claude-sonnet-4-5", custom, 1_000_000, 0, 0, 0)
	if !ok || math.Abs(overrideCost-2.0) > 1e-9 {
		t.Fatalf("自定义规则应覆盖内置表: cost=%v ok=%v", overrideCost, ok)
	}
	if unkCost, unkOK := EstimateCostUSDWithRules("gpt-6.2-astra", custom, 1000, 0, 0, 1000); unkOK || unkCost != 0 {
		t.Fatalf("未命中任何单价规则的模型必须返回 HasCost=false: (%v, %v)", unkCost, unkOK)
	}

	// Q9: 精确 TTFT -> 去首字生成速率
	tps, approx := CalculateTokensPerSec(500, 6000, 1000, false)
	if approx || math.Abs(tps-100.0) > 1e-9 {
		t.Fatalf("期望去首字精确速率 100 tok/s，实际 (%v, approx=%v)", tps, approx)
	}
	// 无法剥离 TTFT -> 端到端速率并标 ~
	tps2, approx2 := CalculateTokensPerSec(500, 5000, 0, true)
	if !approx2 || math.Abs(tps2-100.0) > 1e-9 {
		t.Fatalf("期望端到端近似速率 100 tok/s，实际 (%v, approx=%v)", tps2, approx2)
	}
	// totalDuration <= ttft -> 自动回退端到端速率并标 ~
	tps3, approx3 := CalculateTokensPerSec(200, 1000, 1200, false)
	if !approx3 || math.Abs(tps3-200.0) > 1e-9 {
		t.Fatalf("totalDuration<=ttft 时应回退端到端速率: (%v, approx=%v)", tps3, approx3)
	}

	kpi := ComputeQueryKPI([]RequestMetricView{
		{TTFTMs: 500, TotalDurationMs: 2000, TokensPerSec: 80, InputTokens: 100, CacheReadTokens: 900, OutputTokens: 100, CostUSD: 0.1, HasCost: true},
		{TTFTMs: 1000, TotalDurationMs: 4000, TokensPerSec: 120, InputTokens: 200, CacheReadTokens: 800, OutputTokens: 200, CostUSD: 0.2, HasCost: true},
	})
	if kpi.TotalRequests != 2 || kpi.AvgTTFTMs != 750 || kpi.P95TTFTMs != 1000 || math.Abs(kpi.TotalCostUSD-0.3) > 1e-9 {
		t.Fatalf("KPI 汇总异常: %+v", kpi)
	}
}
