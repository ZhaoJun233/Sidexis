package domain

import (
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

const (
	// DefaultContextWindow 是未知模型的默认回退上下文窗口大小
	DefaultContextWindow = 200_000
	// Extended1MContextWindow 是带 [1m] 标记或原生 1M 模型的默认上下文窗口大小
	Extended1MContextWindow = 1_000_000
)

var modelBracketWindowRe = regexp.MustCompile(`(?i)\[(\d+(?:\.\d+)?)([km])\]`)

// ModelPricing 保存单个模型族的离线静态单价（美元 / 百万 Token）
type ModelPricing struct {
	InputPerMTok      float64
	CacheWritePerMTok float64
	CacheReadPerMTok  float64
	OutputPerMTok     float64
}

// CustomModelPricing 描述用户配置的自定义模型单价规则（按模型名精确或子串匹配，美元 / 百万 Token）
type CustomModelPricing struct {
	Pattern           string  `json:"pattern"`
	InputPerMTok      float64 `json:"inputPerMTok"`
	CacheWritePerMTok float64 `json:"cacheWritePerMTok"`
	CacheReadPerMTok  float64 `json:"cacheReadPerMTok"`
	OutputPerMTok     float64 `json:"outputPerMTok"`
}

// ModelSpec 描述解析后的模型上下文窗口和计费规格
type ModelSpec struct {
	ContextWindow int
	Pricing       ModelPricing
	HasCost       bool
}

type pricingRule struct {
	patterns []string
	pricing  ModelPricing
}

// 内置静态单价表，对齐 DESIGN.md 第 5.3 节约定
var builtinPricingRules = []pricingRule{
	{
		patterns: []string{"opus"},
		pricing: ModelPricing{
			InputPerMTok:      15.0,
			CacheWritePerMTok: 18.75,
			CacheReadPerMTok:  1.5,
			OutputPerMTok:     75.0,
		},
	},
	{
		patterns: []string{"sonnet"},
		pricing: ModelPricing{
			InputPerMTok:      3.0,
			CacheWritePerMTok: 3.75,
			CacheReadPerMTok:  0.3,
			OutputPerMTok:     15.0,
		},
	},
	{
		patterns: []string{"haiku"},
		pricing: ModelPricing{
			InputPerMTok:      0.8,
			CacheWritePerMTok: 1.0,
			CacheReadPerMTok:  0.08,
			OutputPerMTok:     4.0,
		},
	},
	{
		patterns: []string{"gpt-5", "codex"},
		pricing: ModelPricing{
			InputPerMTok:      2.5,
			CacheWritePerMTok: 2.5,
			CacheReadPerMTok:  0.25,
			OutputPerMTok:     10.0,
		},
	},
	{
		patterns: []string{"gpt-4.1", "gpt-4o"},
		pricing: ModelPricing{
			InputPerMTok:      2.5,
			CacheWritePerMTok: 2.5,
			CacheReadPerMTok:  1.25,
			OutputPerMTok:     10.0,
		},
	},
	{
		patterns: []string{"o3", "o4-mini"},
		pricing: ModelPricing{
			InputPerMTok:      2.0,
			CacheWritePerMTok: 2.0,
			CacheReadPerMTok:  0.5,
			OutputPerMTok:     8.0,
		},
	},
}

// ParseModelWindowTag 从模型名中的括号标签（如 [1m]、[200k]、[256k]）解析上下文窗口；无标签返回 0
func ParseModelWindowTag(model string) int {
	m := modelBracketWindowRe.FindStringSubmatch(strings.TrimSpace(model))
	if len(m) != 3 {
		return 0
	}
	val, err := strconv.ParseFloat(m[1], 64)
	if err != nil || val <= 0 {
		return 0
	}
	switch strings.ToLower(m[2]) {
	case "m":
		return int(val * 1_000_000)
	case "k":
		return int(val * 1_000)
	default:
		return 0
	}
}

// ResolveModelSpec 根据模型名、用户模型覆盖表和会话级覆盖计算上下文窗口与离线单价
func ResolveModelSpec(model string, overrides map[string]int, sessionOverride int) ModelSpec {
	return ResolveModelSpecWithNative(model, 0, overrides, sessionOverride)
}

// ResolveModelSpecWithNative 在 ResolveModelSpec 基础上支持数据源原生上报的实时最大上下文窗口
// 优先级：会话手动覆盖 > 用户配置模型覆盖 > 数据源原生窗口 > 模型名标签/内置规则 > 200K 默认回退
func ResolveModelSpecWithNative(model string, nativeWindow int, overrides map[string]int, sessionOverride int) ModelSpec {
	lower := strings.ToLower(strings.TrimSpace(model))

	window := DefaultContextWindow
	if tagWin := ParseModelWindowTag(lower); tagWin > 0 {
		window = tagWin
	} else if strings.Contains(lower, "gemini-2.5") || strings.Contains(lower, "gemini-3") || strings.Contains(lower, "gemini-4") {
		window = Extended1MContextWindow
	}

	// 若数据源原生上报了最大窗口（如 requestedModel 携带 [1m] 或 cost-state 上报），优先采用
	if nativeWindow > 0 {
		window = nativeWindow
	}

	// 用户配置的模型覆盖优先于内置与原生推断；优先匹配精确模型名，其次按子串匹配
	if len(overrides) > 0 && lower != "" {
		best, bestKey := "", ""
		for key, value := range overrides {
			needle := strings.ToLower(strings.TrimSpace(key))
			if value <= 0 || needle == "" || !strings.Contains(lower, needle) {
				continue
			}
			if len(needle) > len(best) || len(needle) == len(best) && (needle < best || needle == best && key < bestKey) {
				best, bestKey, window = needle, key, value
			}
		}
	}

	// 会话级手动覆盖具有最高优先级
	if sessionOverride > 0 {
		window = sessionOverride
	}

	spec := ModelSpec{
		ContextWindow: window,
		HasCost:       false,
	}

	for _, rule := range builtinPricingRules {
		for _, p := range rule.patterns {
			if strings.Contains(lower, p) {
				spec.Pricing = rule.pricing
				spec.HasCost = true
				return spec
			}
		}
	}

	return spec
}

// CalculateContextTokens 按统一口径计算当前上下文总占用 Token 数
func CalculateContextTokens(input, cacheCreate, cacheRead, output int64) int64 {
	total := clampNonNegative(input) +
		clampNonNegative(cacheCreate) +
		clampNonNegative(cacheRead) +
		clampNonNegative(output)
	return total
}

// CalculateCacheHitRate 计算缓存命中率，分母为 0 时安全返回 0
func CalculateCacheHitRate(input, cacheCreate, cacheRead int64) float64 {
	in := clampNonNegative(input)
	cc := clampNonNegative(cacheCreate)
	cr := clampNonNegative(cacheRead)
	denom := in + cc + cr
	if denom == 0 {
		return 0
	}
	return float64(cr) / float64(denom)
}

// ResolveModelPricing 按确定性顺序解析模型单价：用户自定义单价表优先于内置表，未命中返回 (零值, false)
func ResolveModelPricing(model string, customRules []ModelPricingRule) (ModelPricing, bool) {
	lower := strings.ToLower(strings.TrimSpace(model))
	if lower == "" {
		return ModelPricing{}, false
	}

	// 用户自定义单价规则按声明顺序做忽略大小写子串匹配，优先级高于内置表
	for _, rule := range customRules {
		needle := strings.ToLower(strings.TrimSpace(rule.Pattern))
		if needle == "" {
			continue
		}
		if strings.Contains(lower, needle) {
			return ModelPricing{
				InputPerMTok:      clampNonNegativeFloat(rule.InputPerMTok),
				CacheWritePerMTok: clampNonNegativeFloat(rule.CacheWritePerMTok),
				CacheReadPerMTok:  clampNonNegativeFloat(rule.CacheReadPerMTok),
				OutputPerMTok:     clampNonNegativeFloat(rule.OutputPerMTok),
			}, true
		}
	}

	for _, rule := range builtinPricingRules {
		for _, p := range rule.patterns {
			if strings.Contains(lower, p) {
				return rule.pricing, true
			}
		}
	}
	return ModelPricing{}, false
}

// EstimateCostUSD 根据内置模型离线单价估算费用；未知模型返回 (0, false)
func EstimateCostUSD(model string, input, cacheCreate, cacheRead, output int64) (float64, bool) {
	return EstimateCostUSDWithRules(model, nil, input, cacheCreate, cacheRead, output)
}

// EstimateCostUSDWithRules 结合自定义模型单价表与内置表估算单次或累计 USD 费用；未命中返回 (0, false)
func EstimateCostUSDWithRules(model string, customRules []ModelPricingRule, input, cacheCreate, cacheRead, output int64) (float64, bool) {
	pricing, ok := ResolveModelPricing(model, customRules)
	if !ok {
		return 0, false
	}
	const perMillion = 1_000_000.0
	cost := (float64(clampNonNegative(input))/perMillion)*pricing.InputPerMTok +
		(float64(clampNonNegative(cacheCreate))/perMillion)*pricing.CacheWritePerMTok +
		(float64(clampNonNegative(cacheRead))/perMillion)*pricing.CacheReadPerMTok +
		(float64(clampNonNegative(output))/perMillion)*pricing.OutputPerMTok
	return cost, true
}

// CalculateTokensPerSec 按 Q9 约定计算吐字速率（tok/s）：
// 优先采用去首字生成速率 output / (totalDuration - ttft)；无法剥离 TTFT 或 totalDuration <= ttft 时回退端到端速率并标注 approx=true
func CalculateTokensPerSec(outputTokens, totalDurationMs, ttftMs int64, ttftApprox bool) (float64, bool) {
	if outputTokens <= 0 || totalDurationMs <= 0 {
		return 0, false
	}
	if !ttftApprox && ttftMs > 0 && totalDurationMs > ttftMs {
		genSec := float64(totalDurationMs-ttftMs) / 1000.0
		if genSec > 0 {
			return float64(outputTokens) / genSec, false
		}
	}
	totalSec := float64(totalDurationMs) / 1000.0
	if totalSec <= 0 {
		return 0, false
	}
	return float64(outputTokens) / totalSec, true
}

// ComputeSpeedSummary 计算单会话请求速度概览（均值 / P95 TTFT、平均耗时、平均吐字速率与最新请求速率）
func ComputeSpeedSummary(items []RequestMetricView) SpeedSummaryView {
	if len(items) == 0 {
		return SpeedSummaryView{}
	}
	kpi := ComputeQueryKPI(items)
	last := items[len(items)-1]
	return SpeedSummaryView{
		RequestCount:      kpi.TotalRequests,
		AvgTTFTMs:         kpi.AvgTTFTMs,
		P95TTFTMs:         kpi.P95TTFTMs,
		AvgDurationMs:     kpi.AvgDurationMs,
		AvgTokensPerSec:   kpi.AvgTokensPerSec,
		LastTokensPerSec:  last.TokensPerSec,
		LastTokensApprox:  last.TokensPerSecApprox,
		LastTTFTMs:        last.TTFTMs,
		LastTTFTApprox:    last.TTFTApproximate,
		LastTotalDuration: last.TotalDurationMs,
	}
}

// ComputeQueryKPI 汇总请求明细集合的 KPI 指标（支持单会话与跨会话查询复用）
func ComputeQueryKPI(items []RequestMetricView) QueryKPI {
	if len(items) == 0 {
		return QueryKPI{}
	}
	var (
		totalCostUSD float64
		hasAnyCost   bool
		ttfts        []int64
		sumTTFT      int64
		durCount     int64
		sumDur       int64
		tpsCount     int64
		sumTPS       float64
		sumIn        int64
		sumCC        int64
		sumCR        int64
		sumOut       int64
	)

	for _, it := range items {
		if it.HasCost {
			totalCostUSD += it.CostUSD
			hasAnyCost = true
		}
		if it.TTFTMs > 0 {
			ttfts = append(ttfts, it.TTFTMs)
			sumTTFT += it.TTFTMs
		}
		if it.TotalDurationMs > 0 {
			sumDur += it.TotalDurationMs
			durCount++
		}
		if it.TokensPerSec > 0 && !math.IsNaN(it.TokensPerSec) && !math.IsInf(it.TokensPerSec, 0) {
			sumTPS += it.TokensPerSec
			tpsCount++
		}
		sumIn += clampNonNegative(it.InputTokens)
		sumCC += clampNonNegative(it.CacheCreationTokens)
		sumCR += clampNonNegative(it.CacheReadTokens)
		sumOut += clampNonNegative(it.OutputTokens)
	}

	var avgTTFT, p95TTFT, avgDur int64
	if len(ttfts) > 0 {
		avgTTFT = sumTTFT / int64(len(ttfts))
		sort.Slice(ttfts, func(i, j int) bool { return ttfts[i] < ttfts[j] })
		p95Idx := int(math.Ceil(float64(len(ttfts))*0.95)) - 1
		if p95Idx < 0 {
			p95Idx = 0
		}
		if p95Idx >= len(ttfts) {
			p95Idx = len(ttfts) - 1
		}
		p95TTFT = ttfts[p95Idx]
	}
	if durCount > 0 {
		avgDur = sumDur / durCount
	}
	avgTPS := 0.0
	if tpsCount > 0 {
		avgTPS = sumTPS / float64(tpsCount)
	}

	return QueryKPI{
		TotalRequests:   len(items),
		TotalCostUSD:    totalCostUSD,
		HasCost:         hasAnyCost,
		AvgTTFTMs:       avgTTFT,
		P95TTFTMs:       p95TTFT,
		AvgDurationMs:   avgDur,
		AvgTokensPerSec: avgTPS,
		CacheHitRate:    CalculateCacheHitRate(sumIn, sumCC, sumCR),
		TotalTokens:     sumIn + sumCC + sumCR + sumOut,
	}
}

func clampNonNegativeFloat(v float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 {
		return 0
	}
	return v
}

// ClassifyContextLevel 根据当前占用比例和黄/红线阈值判定三段状态
func ClassifyContextLevel(ratio, warnThreshold, redThreshold float64) string {
	if ratio >= redThreshold {
		return "red"
	}
	if ratio >= warnThreshold {
		return "yellow"
	}
	return "green"
}

func clampNonNegative(v int64) int64 {
	if v < 0 {
		return 0
	}
	return v
}
