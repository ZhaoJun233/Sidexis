package query

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/ZhaoJun233/sidexis/internal/config"
	"github.com/ZhaoJun233/sidexis/internal/domain"
	"github.com/ZhaoJun233/sidexis/internal/ingestion/registry"
)

const (
	// RangeCurrent 查询当前聚焦会话的实时请求明细
	RangeCurrent = "current"
	// RangeToday 查询今日（本地 00:00 起）跨会话请求明细
	RangeToday = "today"
	// Range7Days 查询近 7 天跨会话请求明细
	Range7Days = "7d"

	defaultCacheTTL = 30 * time.Second
)

// LiveRequestProvider 抽象从 State Hub 获取内存实时请求明细的能力
type LiveRequestProvider func(ctx context.Context, sessionID string) []domain.RequestMetricView

// Service 提供无数据库纯只读流式跨会话查询与内存短时缓存（严格跳过 transcripts 冷归档）
type Service struct {
	mu           sync.Mutex
	liveProvider LiveRequestProvider
	clock        func() time.Time
	cacheTTL     time.Duration
	cache        map[string]cachedScan
}

type cachedScan struct {
	fingerprint string
	fetchedAt   time.Time
	items       []domain.RequestMetricView
}

// Options 配置跨会话查询服务
type Options struct {
	LiveProvider LiveRequestProvider
	Clock        func() time.Time
	CacheTTL     time.Duration
}

// NewService 创建无数据库跨会话查询服务
func NewService(opts Options) *Service {
	if opts.Clock == nil {
		opts.Clock = time.Now
	}
	if opts.CacheTTL <= 0 {
		opts.CacheTTL = defaultCacheTTL
	}
	return &Service{
		liveProvider: opts.LiveProvider,
		clock:        opts.Clock,
		cacheTTL:     opts.CacheTTL,
		cache:        make(map[string]cachedScan),
	}
}

// Query 按时间范围（current / today / 7d）返回请求明细与汇总 KPI；遵守隐私脱敏配置
func (s *Service) Query(
	ctx context.Context,
	cfg config.Config,
	timeRange string,
	activeSessionID string,
	forceRefresh bool,
) (domain.QueryResult, error) {
	now := s.clock()
	normRange := strings.ToLower(strings.TrimSpace(timeRange))
	switch normRange {
	case RangeToday, Range7Days:
	default:
		normRange = RangeCurrent
	}

	var items []domain.RequestMetricView
	if normRange == RangeCurrent {
		if s.liveProvider != nil && activeSessionID != "" {
			items = s.liveProvider(ctx, activeSessionID)
		}
	} else {
		since := rangeStartTime(now, normRange)
		items = s.scanRange(ctx, cfg, normRange, since, forceRefresh)
	}

	// 覆写用户自定义会话别名，确保宽查询与 CSV 导出与顶栏名称保持单一真值一致
	if len(cfg.SessionAliases) > 0 && len(items) > 0 {
		copied := make([]domain.RequestMetricView, len(items))
		copy(copied, items)
		for i := range copied {
			if alias := config.NormalizeSessionAlias(cfg.SessionAliases[copied[i].SessionID]); alias != "" {
				copied[i].SessionName = alias
			}
		}
		items = copied
	}

	// 按时间倒序排列（最新请求在前）
	sort.Slice(items, func(i, j int) bool {
		if items[i].TimestampMs != items[j].TimestampMs {
			return items[i].TimestampMs > items[j].TimestampMs
		}
		return items[i].ID < items[j].ID
	})

	res := domain.QueryResult{
		Range:         normRange,
		GeneratedAtMs: now.UnixMilli(),
		KPI:           domain.ComputeQueryKPI(items),
		Items:         items,
	}
	if cfg.PrivacyMode {
		res = domain.RedactQueryResult(res)
	}
	return res, nil
}

// ComputeBudgetUsage 按日或按月统计指定归属粒度的费用（USD）与总 Token 量，供本地预算上限规则复用
func (s *Service) ComputeBudgetUsage(
	ctx context.Context,
	cfg config.Config,
	period string,
	scope string,
) (costUSD float64, totalTokens int64) {
	now := s.clock()
	loc := now.Location()
	var since time.Time
	cacheKey := "budget:" + period
	if strings.EqualFold(period, config.BudgetPeriodMonthly) {
		since = time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, loc)
	} else {
		since = time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)
	}

	items := s.scanRange(ctx, cfg, cacheKey, since, false)
	normScope := strings.ToLower(strings.TrimSpace(scope))
	for _, it := range items {
		if !matchesScope(it.Source, normScope, cfg.Agents) {
			continue
		}
		if it.HasCost {
			costUSD += it.CostUSD
		}
		totalTokens += it.InputTokens + it.CacheCreationTokens + it.CacheReadTokens + it.OutputTokens
	}
	return costUSD, totalTokens
}

func (s *Service) scanRange(
	ctx context.Context,
	cfg config.Config,
	cacheKey string,
	since time.Time,
	forceRefresh bool,
) []domain.RequestMetricView {
	now := s.clock()
	fp := buildConfigFingerprint(cfg)

	if !forceRefresh {
		s.mu.Lock()
		if entry, ok := s.cache[cacheKey]; ok && entry.fingerprint == fp && now.Sub(entry.fetchedAt) < s.cacheTTL {
			copied := make([]domain.RequestMetricView, len(entry.items))
			copy(copied, entry.items)
			s.mu.Unlock()
			return copied
		}
		s.mu.Unlock()
	}

	dedup := make(map[string]domain.RequestMetricView)
	upsert := func(it domain.RequestMetricView) {
		if !since.IsZero() && it.TimestampMs > 0 && time.UnixMilli(it.TimestampMs).Before(since) {
			return
		}
		key := it.Source + "|" + it.SessionID + "|" + it.ID
		if prev, exists := dedup[key]; exists {
			// 保留信息更完整的一份（例如已补齐精确 TTFT 或更高 Token）
			if prev.OutputTokens > it.OutputTokens || (!prev.TTFTApproximate && it.TTFTApproximate) {
				return
			}
		}
		dedup[key] = it
	}

	// 1. 通过统一注册表后台只读流式扫盘所有已启用数据源
	for _, ag := range cfg.Agents {
		if !ag.Enabled || strings.TrimSpace(ag.LogDir) == "" {
			continue
		}
		if list, err := registry.ScanHistory(ctx, ag, since, cfg.CustomPricing); err == nil {
			for _, it := range list {
				upsert(it)
			}
		}
	}

	// 2. 合并内存实时态请求（涵盖刚写入尚未落盘的流式数据及 Mock 演示会话）
	if s.liveProvider != nil {
		for _, it := range s.liveProvider(ctx, "") {
			upsert(it)
		}
	}

	out := make([]domain.RequestMetricView, 0, len(dedup))
	for _, it := range dedup {
		out = append(out, it)
	}

	s.mu.Lock()
	copied := make([]domain.RequestMetricView, len(out))
	copy(copied, out)
	s.cache[cacheKey] = cachedScan{
		fingerprint: fp,
		fetchedAt:   now,
		items:       copied,
	}
	s.mu.Unlock()

	return out
}

func rangeStartTime(now time.Time, r string) time.Time {
	loc := now.Location()
	todayStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)
	if r == Range7Days {
		return todayStart.AddDate(0, 0, -6)
	}
	return todayStart
}

func matchesScope(itemSource, normScope string, agents []domain.AgentSourceConfig) bool {
	if normScope == "" || normScope == config.QuotaScopeGlobal {
		return true
	}
	src := strings.ToLower(strings.TrimSpace(itemSource))
	if src == normScope {
		return true
	}
	for _, ag := range agents {
		if strings.EqualFold(ag.ID, normScope) {
			if strings.EqualFold(registry.ResolveSourceName(ag), src) || strings.EqualFold(ag.Name, src) {
				return true
			}
		}
	}
	return false
}

func buildConfigFingerprint(cfg config.Config) string {
	payload, _ := json.Marshal(struct {
		Agents         []domain.AgentSourceConfig `json:"agents"`
		Pricing        []domain.ModelPricingRule  `json:"pricing"`
		SessionAliases map[string]string          `json:"sessionAliases"`
		Mock           bool                       `json:"mock"`
	}{
		Agents:         cfg.Agents,
		Pricing:        cfg.CustomPricing,
		SessionAliases: cfg.SessionAliases,
		Mock:           cfg.MockMode,
	})
	sum := sha256.Sum256(payload)
	return fmt.Sprintf("%x", sum[:8])
}
