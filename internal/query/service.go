package query

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/ZhaoJun233/sidexis/internal/config"
	"github.com/ZhaoJun233/sidexis/internal/domain"
	"github.com/ZhaoJun233/sidexis/internal/errcluster"
	"github.com/ZhaoJun233/sidexis/internal/ingestion/registry"
)

const (
	RangeCurrent    = "current"
	RangeToday      = "today"
	Range7Days      = "7d"
	defaultCacheTTL = 30 * time.Second
	maxRequests     = 50000
	maxFiles        = 4096
	scanTimeout     = 10 * time.Second
)

type LiveRequestProvider func(context.Context, string) []domain.RequestMetricView

type Options struct {
	HistoryRoots *registry.HistoryRoots
	LiveProvider LiveRequestProvider
	Clock        func() time.Time
	CacheTTL     time.Duration
	// MockEpoch also detects toggles between two successive queries.
	MockEpoch func() uint64
}

type cacheKey struct {
	managed        bool
	sourceRevision uint64
	window         string
	day            int64
	fingerprint    [32]byte
	mockEpoch      uint64
	mock           bool
}

type cachedScan struct {
	rootsRevision uint64
	key           cacheKey
	fetchedAt     time.Time
	generation    uint64
	items         []domain.RequestMetricView
	kpi           domain.QueryKPI
	truncated     bool
}

type flight struct {
	done   chan struct{}
	result cachedScan
	err    error
}

type Service struct {
	sourceRevision        uint64
	sourcesReady          <-chan struct{}
	roots                 *registry.HistoryRoots
	mu                    sync.Mutex
	liveProvider          LiveRequestProvider
	clock                 func() time.Time
	cacheTTL              time.Duration
	epoch                 func() uint64
	mock                  bool
	mockEpoch, generation uint64
	cache                 map[string]cachedScan
	flights               map[cacheKey]*flight
	failedScans           uint64
	currentSession        string
	files, requests       int
	timeout               time.Duration
}

func NewService(opts Options) *Service {
	if opts.Clock == nil {
		opts.Clock = time.Now
	}
	if opts.CacheTTL <= 0 {
		opts.CacheTTL = defaultCacheTTL
	}
	if opts.HistoryRoots == nil {
		opts.HistoryRoots = &registry.HistoryRoots{}
	}
	return &Service{
		roots:        opts.HistoryRoots,
		liveProvider: opts.LiveProvider, clock: opts.Clock, cacheTTL: opts.CacheTTL, epoch: opts.MockEpoch,
		cache: make(map[string]cachedScan), flights: make(map[cacheKey]*flight),
		files: maxFiles, requests: maxRequests, timeout: scanTimeout,
	}
}

// SwitchSources 立即隔离旧扫描，新代次等旧适配器退出并清理完会话后再读。
func (s *Service) SwitchSources(revision uint64, ready <-chan struct{}) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sourceRevision, s.sourcesReady = revision, ready
	clear(s.cache)
}

var errSourceChanged = errors.New("来源已切换，请重新查询")

func (s *Service) awaitSources(ctx context.Context, revision uint64) error {
	s.mu.Lock()
	current, ready := s.sourceRevision, s.sourcesReady
	s.mu.Unlock()
	if current != 0 && current != revision {
		return errSourceChanged
	}
	if ready != nil {
		select {
		case <-ready:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return ctx.Err()
}

func (s *Service) key(cfg config.Config, window string, now time.Time) (cacheKey, error) {
	var enabled []domain.AgentSourceConfig
	for _, ag := range cfg.Agents {
		if ag.Enabled {
			enabled = append(enabled, ag)
		}
	}
	data, err := json.Marshal(struct {
		BuiltinHistorySeen bool
		Agents             []domain.AgentSourceConfig
		Pricing            []domain.ModelPricingRule
		Aliases            map[string]string
	}{cfg.BuiltinHistorySeen, enabled, cfg.CustomPricing, cfg.SessionAliases})
	if err != nil {
		return cacheKey{}, err
	}
	s.mu.Lock()
	managed := s.sourceRevision != 0
	s.mu.Unlock()
	key := cacheKey{managed: managed, sourceRevision: cfg.SourceRevision, window: window, day: rangeStartTime(now, RangeToday).Unix(), fingerprint: sha256.Sum256(data), mock: cfg.MockMode}
	if s.epoch != nil {
		key.mockEpoch = s.epoch()
	} else {
		s.mu.Lock()
		if s.mock != cfg.MockMode {
			s.mock = cfg.MockMode
			s.mockEpoch++
		}
		key.mockEpoch = s.mockEpoch
		s.mu.Unlock()
	}
	return key, nil
}

// Query returns caller-owned rows. Cached scans retain no per-caller redaction.
func (s *Service) Query(ctx context.Context, cfg config.Config, timeRange, activeSessionID string, forceRefresh bool) (domain.QueryResult, error) {
	if err := ctx.Err(); err != nil {
		return domain.QueryResult{}, err
	}
	now := s.clock()
	window := strings.ToLower(strings.TrimSpace(timeRange))
	if window != RangeToday && window != Range7Days {
		window = RangeCurrent
	}
	key, err := s.key(cfg, window, now)
	if err != nil {
		return domain.QueryResult{}, err
	}
	var scan cachedScan
	if window == RangeCurrent {
		scan, err = s.current(ctx, cfg, key, activeSessionID, now, forceRefresh)
	} else {
		scan, err = s.scanRange(ctx, cfg, key, now, rangeStartTime(now, window), forceRefresh)
	}
	if err != nil {
		return domain.QueryResult{}, err
	}
	items := append([]domain.RequestMetricView{}, scan.items...)
	for i := range items {
		if alias := config.NormalizeSessionAlias(cfg.SessionAliases[items[i].SessionID]); alias != "" {
			items[i].SessionName = alias
		}
	}
	res := domain.QueryResult{WindowDayMs: key.day * 1000, Range: window, GeneratedAtMs: scan.fetchedAt.UnixMilli(), KPI: scan.kpi, Items: items}
	if cfg.PrivacyMode {
		res = domain.RedactQueryResult(res)
	}
	res.SnapshotGeneration, res.Truncated = scan.generation, scan.truncated
	if err := ctx.Err(); err != nil {
		return domain.QueryResult{}, err
	}
	return res, nil
}

// 有来源绑定的实时行必须匹配同一启用实例，不能仅凭 ID 认领旧目录。
func (key cacheKey) activeRow(cfg config.Config, row domain.RequestMetricView) bool {
	// 独立的纯内存提供者没有适配器根目录；应用绑定来源代次后拒收无归属行。
	if row.IsMock || row.SourceRoot == "" && !key.managed {
		return true
	}
	for _, ag := range cfg.Agents {
		if ag.Enabled && ag.ID == row.SourceID && ag.Kind == row.AdapterKind && ag.LogDir == row.SourceRoot {
			return true
		}
	}
	return false
}

func (s *Service) current(ctx context.Context, cfg config.Config, key cacheKey, session string, now time.Time, force bool) (cachedScan, error) {
	if err := s.awaitSources(ctx, key.sourceRevision); err != nil {
		return cachedScan{}, err
	}
	var rows []domain.RequestMetricView
	if s.liveProvider != nil && session != "" {
		rows = slices.DeleteFunc(slices.Clone(s.liveProvider(ctx, session)), func(row domain.RequestMetricView) bool { return !key.activeRow(cfg, row) })
	}
	if err := ctx.Err(); err != nil {
		return cachedScan{}, err
	}
	for i := range rows {
		normalize(&rows[i], 0)
	}
	sortRows(rows)
	if len(rows) > 500 {
		rows = slices.Clone(rows[:500])
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return cachedScan{}, err
	}
	if s.sourceRevision != 0 && key.sourceRevision != s.sourceRevision {
		return cachedScan{}, errSourceChanged
	}
	prev := s.cache[RangeCurrent]
	if !force && prev.key == key && s.currentSession == session && slices.Equal(rows, prev.items) {
		return prev, nil
	}
	s.generation++
	scan := cachedScan{key: key, fetchedAt: now, generation: s.generation, items: rows, kpi: domain.ComputeQueryKPI(rows)}
	s.currentSession = session
	s.cache[RangeCurrent] = scan
	return scan, nil
}

func (s *Service) scanRange(ctx context.Context, cfg config.Config, key cacheKey, now, since time.Time, force bool) (cachedScan, error) {
	if err := s.awaitSources(ctx, key.sourceRevision); err != nil {
		return cachedScan{}, err
	}
	s.mu.Lock()
	if f := s.flights[key]; f != nil {
		s.mu.Unlock()
		select {
		case <-ctx.Done():
			return cachedScan{}, ctx.Err()
		case <-f.done:
			return f.result, f.err
		}
	}
	if entry, ok := s.cache[key.window]; !force && ok && entry.key == key && entry.rootsRevision == s.roots.Revision() && !now.Before(entry.fetchedAt) && now.Sub(entry.fetchedAt) < s.cacheTTL {
		s.mu.Unlock()
		return entry, nil
	}
	f := &flight{done: make(chan struct{})}
	failedBefore := s.failedScans
	s.flights[key] = f
	s.mu.Unlock()

	scanCtx, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()
	scan, err := s.collect(scanCtx, cfg, key, now, since)
	scan.fetchedAt = s.clock()
	if ctx.Err() == nil && (err == nil || errors.Is(err, registry.ErrHistoryLimit) || errors.Is(err, context.DeadlineExceeded)) {
		scan.kpi = domain.ComputeQueryKPI(scan.items)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if ctx.Err() != nil {
		err = ctx.Err()
	} else if errors.Is(err, registry.ErrHistoryLimit) || errors.Is(err, context.DeadlineExceeded) || err == nil && scanCtx.Err() != nil {
		scan.truncated = true
		err = nil
	}
	// 强制重扫或其他范围证实失败后，旧缓存与同时在途的旧观测均不得续新。
	if s.sourceRevision != 0 && key.sourceRevision != s.sourceRevision {
		err = errSourceChanged
	} else if (key.window == RangeToday || key.window == Range7Days) && key.day != rangeStartTime(scan.fetchedAt, RangeToday).Unix() {
		err = errors.New("查询跨越自然日，请刷新后重试")
	} else if ctx.Err() == nil && (err != nil || scan.truncated) {
		s.failedScans++
		for window := range s.cache {
			if window != RangeCurrent {
				delete(s.cache, window)
			}
		}
	} else if err == nil && (failedBefore != s.failedScans || scan.rootsRevision != s.roots.Revision()) {
		err = errors.New("扫描期间历史来源发生变化，请刷新后重试")
	}
	if err == nil {
		s.generation++
		scan.generation = s.generation
		if !scan.truncated {
			s.cache[key.window] = scan
		}
	}
	f.result, f.err = scan, err
	delete(s.flights, key)
	close(f.done)
	return scan, err
}

type requestDedupKey struct{ AdapterKind, SourceID, SessionID, RequestID string }

func normalize(row *domain.RequestMetricView, code int) {
	row.RowKey = row.ViewKey()
	row.SourceKind = domain.SourceKindForAdapter(row.AdapterKind)
	row.Status = string(domain.NormalizeRequestStatus(row.Status))
	if row.Status != "error" && row.Status != "rate_limited" {
		row.ErrorSummary, row.ErrorCategory = "", ""
		return
	}
	row.ErrorSummary = domain.ErrorSummary(row.ErrorSummary)
	switch row.ErrorCategory {
	case domain.ErrorRateLimit, domain.ErrorContextLimit, domain.ErrorPermissionDenied, domain.ErrorTimeout, domain.ErrorNetwork, domain.ErrorToolFailure, domain.ErrorOther:
		return
	}
	row.ErrorCategory = errcluster.Classify(errcluster.Input{IsError: true, Kind: "request", Status: row.Status, HTTPCode: code, Summary: row.ErrorSummary})
}

func (s *Service) collect(ctx context.Context, cfg config.Config, key cacheKey, now, since time.Time) (cachedScan, error) {
	scan := cachedScan{key: key}
	history := s.roots.Begin(cfg.BuiltinHistorySeen)
	indices := make(map[requestDedupKey]int)
	end := now.Add(5 * time.Minute)
	outside := func(row domain.RequestMetricView) bool {
		at := row.Order().At
		return at.Before(since) || at.After(end)
	}
	budget := registry.HistoryBudget{Files: s.files, Records: s.requests}
	upsert := func(row domain.RequestMetricView, code int) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if row.TimestampMs <= 0 || !row.InclusiveInput && outside(row) || row.IsMock && (!key.mock || strings.HasPrefix(key.window, "budget:")) {
			return nil
		}
		normalize(&row, code)
		id := requestDedupKey{row.AdapterKind, row.SourceID, row.SessionID, row.ID}
		if idx, ok := indices[id]; ok {
			scan.items[idx] = domain.MergeRequestMetrics(row, scan.items[idx], cfg.CustomPricing)
			return nil
		}
		if len(scan.items) >= s.requests {
			return registry.ErrHistoryLimit
		}
		indices[id] = len(scan.items)
		scan.items = append(scan.items, row)
		return nil
	}
	var err error
	for _, ag := range cfg.Agents {
		if !ag.Enabled || strings.TrimSpace(ag.LogDir) == "" {
			continue
		}
		err = history.WalkHistory(ctx, ag, since, cfg.CustomPricing, &budget, upsert)
		if err != nil {
			break
		}
	}
	if err == nil && s.liveProvider != nil && ctx.Err() == nil {
		liveSources := make(map[string]bool)
		for _, row := range s.liveProvider(ctx, "") {
			if !key.activeRow(cfg, row) {
				continue
			}
			if !row.IsMock && row.SourceID != "" {
				liveSources[row.SourceID] = true
			}
			if err = upsert(row, 0); err != nil {
				break
			}
		}
		for _, ag := range cfg.Agents {
			if ag.Enabled && liveSources[ag.ID] {
				s.roots.Observe(ag)
			}
		}
	}
	if err == nil {
		scan.rootsRevision, err = history.Complete()
	}
	// 含缓存的用量与终态可能分属两天，按合并后的完成时间归账。
	scan.items = slices.DeleteFunc(scan.items, outside)
	history.Turns.Reprice(scan.items, cfg.CustomPricing)
	sortRows(scan.items)
	return scan, err
}

func sortRows(rows []domain.RequestMetricView) {
	sort.SliceStable(rows, func(i, j int) bool {
		return rows[i].Order().Compare(rows[j].Order()) > 0
	})
}

func rangeStartTime(now time.Time, r string) time.Time {
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	if r == Range7Days {
		return today.AddDate(0, 0, -6)
	}
	return today
}

// ComputeBudgetUsage 计入隐藏的真实会话，保留扫描完整性。
func (s *Service) ComputeBudgetUsage(ctx context.Context, cfg config.Config, period, scope string) (domain.BudgetUsage, error) {
	if err := ctx.Err(); err != nil {
		return domain.BudgetUsage{}, err
	}
	now := s.clock()
	since := rangeStartTime(now, RangeToday)
	window := "budget:daily"
	if strings.EqualFold(period, config.BudgetPeriodMonthly) {
		since = time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, now.Location())
		window = "budget:monthly"
	}
	key, err := s.key(cfg, window, now)
	if err != nil {
		return domain.BudgetUsage{}, err
	}
	scan, err := s.scanRange(ctx, cfg, key, now, since, false)
	if err != nil {
		return domain.BudgetUsage{}, err
	}
	observed := scan.fetchedAt.UnixMilli()
	if scan.truncated {
		return domain.BudgetUsage{Truncated: true, ObservedAtMs: observed}, nil
	}
	scope = strings.ToLower(strings.TrimSpace(scope))
	if scope == "" || scope == config.QuotaScopeGlobal {
		usage := scan.kpi.BudgetUsage(scan.items)
		usage.ObservedAtMs = observed
		return usage, ctx.Err()
	}
	var rows []domain.RequestMetricView
	for _, it := range scan.items {
		if strings.EqualFold(it.SourceID, scope) || it.SourceID == "" && strings.EqualFold(it.Source, scope) {
			rows = append(rows, it)
		}
	}
	kpi := domain.ComputeQueryKPI(rows)
	usage := kpi.BudgetUsage(rows)
	usage.ObservedAtMs = observed
	return usage, ctx.Err()
}
