package quota

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/ZhaoJun233/sidexis/internal/config"
	"github.com/ZhaoJun233/sidexis/internal/domain"
)

const (
	defaultHTTPTimeout = 10 * time.Second
	maxResponseBytes   = 1 << 20 // 1MB 安全上限
	baseBackoff        = 30 * time.Second
	maxBackoff         = 5 * time.Minute
)

// SecretDecryptor 抽象 DPAPI 密文解密函数，方便在测试中替换
type SecretDecryptor func(encrypted string) (string, error)

// BudgetUsageProvider 抽象本地按日/按月用量查询能力
type BudgetUsageProvider func(ctx context.Context, cfg config.Config, period, scope string) (domain.BudgetUsage, error)

// Options 配置只读额度轮询管理器
type Options struct {
	Client      *http.Client
	Decrypt     SecretDecryptor
	BudgetUsage BudgetUsageProvider
	OnUpdate    func([]domain.QuotaItemView)
	Clock       func() time.Time
	EnvLookup   func(string) string
}

type ruleBackoffState struct {
	failures int
	at       time.Time
	failure  quotaError
}

type schedule struct {
	cfg       config.Config
	gen       uint64
	lastValid map[string]domain.QuotaItemView
	backoff   map[string]ruleBackoffState
}

// mu 只保护入口信箱与取消句柄，网络、回调和批次等待都在锁外。
type Manager struct {
	mu          sync.Mutex
	generation  atomic.Uint64
	latest      config.Config
	manual      bool
	cancel      context.CancelFunc
	wake        chan struct{}
	running     chan struct{}
	standalone  bool
	waiters     []chan []domain.QuotaItemView
	onBatch     func(domain.QuotaBatch)
	state       schedule
	client      *http.Client
	decrypt     SecretDecryptor
	budgetUsage BudgetUsageProvider
	onUpdate    func([]domain.QuotaItemView)
	clock       func() time.Time
	envLookup   func(string) string
}

// NewManager 创建只读额度管理器
func NewManager(initialCfg config.Config, opts Options) *Manager {
	if opts.Client == nil {
		opts.Client = &http.Client{Timeout: defaultHTTPTimeout}
	}
	if opts.Clock == nil {
		opts.Clock = time.Now
	}
	if opts.EnvLookup == nil {
		opts.EnvLookup = os.Getenv
	}
	m := &Manager{
		latest:      initialCfg.Clone(),
		client:      opts.Client,
		decrypt:     opts.Decrypt,
		budgetUsage: opts.BudgetUsage,
		onUpdate:    opts.OnUpdate,
		clock:       opts.Clock,
		envLookup:   opts.EnvLookup,
		state:       schedule{lastValid: make(map[string]domain.QuotaItemView), backoff: make(map[string]ruleBackoffState)},
		wake:        make(chan struct{}, 1),
	}
	m.generation.Store(1)
	return m
}

func (m *Manager) SetBatchCallback(fn func(domain.QuotaBatch)) {
	m.mu.Lock()
	m.onBatch = fn
	m.mu.Unlock()
}

func (m *Manager) signal() {
	select {
	case m.wake <- struct{}{}:
	default:
	}
}

func (m *Manager) UpdateConfig(cfg config.Config) {
	cloned := cfg.Clone()
	m.mu.Lock()
	m.generation.Add(1)
	cancel := m.cancel
	m.latest = cloned
	m.manual = false
	pending := m.waiters
	m.waiters = nil
	m.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	reply(pending, nil)
	m.signal()
}

func (m *Manager) RefreshNow() { m.RefreshWithFeedback() }

func (m *Manager) RefreshWithFeedback() string {
	m.mu.Lock()
	m.manual = true
	private := m.latest.PrivacyMode
	m.mu.Unlock()
	m.signal()
	if private {
		return "隐私模式下仅请求刷新本地预算，已跳过外部余额查询"
	}
	return "已请求刷新"
}

func (s *schedule) configure(cfg config.Config, gen uint64) {
	old := make(map[string]config.QuotaRuleRecord)
	for _, r := range s.cfg.QuotaRules {
		old[r.ID] = r
	}
	for _, r := range cfg.QuotaRules {
		prev := old[r.ID]
		prev.Name, prev.WarnThreshold, prev.RedThreshold = r.Name, r.WarnThreshold, r.RedThreshold
		if r.Enabled && prev == r && (r.Kind != config.QuotaKindLocalBudget || cfg.SourceRevision == s.cfg.SourceRevision) {
			delete(old, r.ID)
		}
	}
	for id := range old {
		delete(s.lastValid, id)
		delete(s.backoff, id)
	}
	s.cfg, s.gen = cfg, gen
}

func (s *schedule) interval() time.Duration {
	sec := s.cfg.QuotaPollIntervalSec
	if sec < 30 {
		sec = config.DefaultQuotaPollIntervalSec
	}
	return time.Duration(min(sec, 86400)) * time.Second
}

func (s *schedule) dueAt(r config.QuotaRuleRecord, now time.Time) time.Time {
	v, valid := s.lastValid[r.ID]
	if b, failed := s.backoff[r.ID]; failed {
		delay := s.interval()
		if b.failures <= 5 {
			delay = min(delay, maxBackoff, baseBackoff<<(b.failures-1))
		}
		if r.Kind == config.QuotaKindLocalBudget {
			reset := budgetReset(r, b.at)
			if !reset.After(now) {
				return now
			}
			if retry := b.at.Add(baseBackoff); retry.Before(reset) {
				return retry
			}
			return reset
		}
		return b.at.Add(delay)
	}
	if !valid {
		return now
	}
	if r.Kind == config.QuotaKindLocalBudget {
		return time.UnixMilli(min(v.UpdatedAtMs+60000, v.ResetAtMs))
	}
	return time.UnixMilli(v.UpdatedAtMs).Add(s.interval())
}

func (s *schedule) plan(now time.Time, manual, changed bool) ([]config.QuotaRuleRecord, time.Time) {
	var rules []config.QuotaRuleRecord
	var next time.Time
	for _, r := range s.cfg.QuotaRules {
		local := r.Kind == config.QuotaKindLocalBudget
		if !r.Enabled || r.RepairReason != "" || !local && (s.cfg.PrivacyMode || !manual && !s.cfg.QuotaAutoPollEnabled) {
			continue
		}
		due := s.dueAt(r, now)
		if manual || changed && local || !due.After(now) {
			rules = append(rules, r)
		} else if next.IsZero() || due.Before(next) {
			next = due
		}
	}
	return rules, next
}

type observation struct {
	view    domain.QuotaItemView
	at      time.Time
	failure quotaError
}

func budgetReset(rule config.QuotaRuleRecord, now time.Time) time.Time {
	if rule.BudgetPeriod == config.BudgetPeriodMonthly {
		return time.Date(now.Year(), now.Month()+1, 1, 0, 0, 0, 0, now.Location())
	}
	return time.Date(now.Year(), now.Month(), now.Day()+1, 0, 0, 0, 0, now.Location())
}

// 周期截止时间也是批次的周期键；手动批次也不能延后本地跨期。
func budgetBoundary(cfg config.Config, now time.Time) time.Time {
	var next time.Time
	for _, r := range cfg.QuotaRules {
		if r.Enabled && r.RepairReason == "" && r.Kind == config.QuotaKindLocalBudget {
			if end := budgetReset(r, now); next.IsZero() || end.Before(next) {
				next = end
			}
		}
	}
	return next
}

type pollBatchResult struct {
	boundary time.Time
	gen      uint64
	revision uint64
	items    map[string]observation
}

func (m *Manager) execute(ctx context.Context, gen uint64, cfg config.Config, rules []config.QuotaRuleRecord, boundary time.Time) pollBatchResult {
	result := pollBatchResult{boundary, gen, cfg.QuotaRevision, make(map[string]observation)}
	for _, rule := range rules {
		if ctx.Err() != nil || m.generation.Load() != gen {
			break
		}
		var o observation
		if rule.Kind == config.QuotaKindLocalBudget {
			o.view, o.failure = m.evalLocalBudget(ctx, cfg, rule, m.clock())
		} else {
			var err error
			o.view, err = m.fetchForGeneration(ctx, rule, m.clock(), gen)
			if err != nil && !errors.As(err, &o.failure) {
				o.failure = quotaError{code: networkError}
			}
		}
		o.at = m.clock()
		result.items[rule.ID] = o
	}
	return result
}

func (s *schedule) commit(result pollBatchResult, now time.Time) []domain.QuotaItemView {
	var items []domain.QuotaItemView
	for _, r := range s.cfg.QuotaRules {
		if !r.Enabled || r.RepairReason != "" {
			continue
		}
		local := r.Kind == config.QuotaKindLocalBudget
		if o, attempted := result.items[r.ID]; attempted {
			if o.failure.code != "" {
				if local && s.lastValid[r.ID].ResetAtMs <= now.UnixMilli() {
					delete(s.lastValid, r.ID)
				}
				s.backoff[r.ID] = ruleBackoffState{s.backoff[r.ID].failures + 1, o.at, o.failure}
			} else {
				delete(s.backoff, r.ID)
				v := o.view
				if local {
					v.ValueState = domain.QuotaValueMissing
					if v.Limit > 0 && v.UnknownCostRequests == 0 {
						v.ValueState = domain.QuotaValueRatio
					}
					v.AttemptState, v.LastAttemptAtMs = domain.QuotaAttemptOK, v.UpdatedAtMs
					v.ExpiresAtMs = min(v.ResetAtMs, v.UpdatedAtMs+120000)
				} else {
					v.UpdatedAtMs = o.at.UnixMilli()
					v.ExpiresAtMs = o.at.Add(2 * s.interval()).UnixMilli()
					v.AttemptState, v.LastAttemptAtMs = domain.QuotaAttemptOK, v.UpdatedAtMs
				}
				s.lastValid[r.ID] = v
			}
		}
		v, ok := s.lastValid[r.ID]
		if !ok {
			v = domain.QuotaItemView{ID: r.ID, ProviderKind: r.Kind, Scope: r.Scope, Status: "unknown", ValueState: domain.QuotaValueMissing}
		}
		v.Name, v.WarnThreshold, v.RedThreshold, v.Revision = r.Name, r.WarnThreshold, r.RedThreshold, result.revision
		if b, failed := s.backoff[r.ID]; failed {
			if local {
				v.ValueState = domain.QuotaValueMissing
				v.Ratio = 0
				v.Remaining = 0
			}
			v.Status, v.AttemptState = "error", domain.QuotaAttemptFailed
			v.LastAttemptAtMs, v.ConsecutiveErrors = b.at.UnixMilli(), b.failures
			v.ErrorCode, v.ErrorMessage = string(b.failure.code), b.failure.Error()
		}
		items = append(items, domain.ApplyQuotaFreshness(v, now.UnixMilli()))
	}
	return items
}

func reply(waiters []chan []domain.QuotaItemView, items []domain.QuotaItemView) {
	for _, ch := range waiters {
		ch <- append([]domain.QuotaItemView(nil), items...)
	}
}

// PollOnce 可独立同步运行，也可合并到已启动的调度循环。
func (m *Manager) PollOnce(ctx context.Context, force bool) []domain.QuotaItemView {
	ch := make(chan []domain.QuotaItemView, 1)
	if !m.acquire(ctx) {
		return nil
	}
	m.waiters = append(m.waiters, ch)
	m.manual = m.manual || force
	start := m.running == nil
	if start {
		m.running = make(chan struct{})
		m.standalone = true
	}
	m.mu.Unlock()
	if start {
		m.loop(ctx, true)
	} else {
		m.signal()
	}
	select {
	case items := <-ch:
		return items
	case <-ctx.Done():
		return nil
	}
}

// 独立 PollOnce 结束后再移交调度状态；成功返回时持有 mu。
func (m *Manager) acquire(ctx context.Context) bool {
	m.mu.Lock()
	for m.standalone {
		done := m.running
		m.mu.Unlock()
		select {
		case <-ctx.Done():
			return false
		case <-done:
		}
		m.mu.Lock()
	}
	return true
}

func (m *Manager) Run(ctx context.Context) {
	if !m.acquire(ctx) {
		return
	}
	if m.running != nil {
		m.mu.Unlock()
		return
	}
	m.running = make(chan struct{})
	m.mu.Unlock()
	m.loop(ctx, false)
}

func (m *Manager) loop(ctx context.Context, once bool) {
	s := &m.state
	timer := time.NewTimer(time.Hour)
	defer timer.Stop()
	defer func() {
		m.mu.Lock()
		close(m.running)
		m.running, m.standalone, m.cancel = nil, false, nil
		pending := m.waiters
		m.waiters = nil
		m.mu.Unlock()
		reply(pending, nil)
	}()
	initial := true
	var lastBoundary time.Time
	for ctx.Err() == nil {
		m.mu.Lock()
		gen := m.generation.Load()
		changed := gen != s.gen
		cfg := m.latest
		manual, pending := m.manual, m.waiters
		m.manual, m.waiters = false, nil
		batchCtx, cancel := context.WithCancel(ctx)
		m.cancel = cancel
		m.mu.Unlock()
		if changed {
			s.configure(cfg, gen)
		}
		now := m.clock()
		// 空闲唤醒与外部规则恰好同时到期时，也先提交本地新周期。
		localFirst := !lastBoundary.IsZero() && !now.Before(lastBoundary)
		lastBoundary = budgetBoundary(cfg, now)
		rules, next := s.plan(now, manual, changed)
		if localFirst && !lastBoundary.IsZero() {
			// 中止的手动外联不重试；新到的刷新请求留到本地提交后。
			if manual {
				m.mu.Lock()
				if gen == m.generation.Load() {
					m.manual = true
				}
				m.mu.Unlock()
			}
			rules = nil
			for _, r := range cfg.QuotaRules {
				if r.Enabled && r.RepairReason == "" && r.Kind == config.QuotaKindLocalBudget {
					rules = append(rules, r)
				}
			}
		}
		if !changed && !initial && !manual && len(pending) == 0 && len(rules) == 0 {
			cancel()
			var tick <-chan time.Time
			if !next.IsZero() {
				timer.Reset(next.Sub(now))
				tick = timer.C
			} else {
				timer.Stop()
			}
			select {
			case <-ctx.Done():
				return
			case <-m.wake:
			case <-tick:
			}
			continue
		}
		initial = false
		done := make(chan pollBatchResult, 1)
		var worker sync.WaitGroup
		boundary := lastBoundary
		var rollover <-chan time.Time
		if !boundary.IsZero() {
			timer.Reset(boundary.Sub(now))
			rollover = timer.C
		}
		worker.Go(func() { done <- m.execute(batchCtx, gen, cfg, rules, boundary) })
		var result pollBatchResult
	waiting:
		for {
			select {
			case <-rollover:
				cancel()
				rollover = nil
			case result = <-done:
				break waiting
			case <-ctx.Done():
				cancel()
				worker.Wait()
				reply(pending, nil)
				return
			case <-m.wake:
				if gen != m.generation.Load() {
					cancel()
				}
			}
		}
		worker.Wait()
		cancel()
		var items []domain.QuotaItemView
		completed := m.clock()
		m.mu.Lock()
		m.cancel = nil
		current := ctx.Err() == nil && result.gen == m.generation.Load() && result.revision == s.cfg.QuotaRevision
		if current && !result.boundary.IsZero() && !completed.Before(result.boundary) {
			// 等旧任务退出再开始下一批，跨期取消不更新失败计数。
			m.waiters = append(m.waiters, pending...)
			m.mu.Unlock()
			continue
		}
		if current {
			items = s.commit(result, completed)
		}
		fn := m.onBatch
		m.mu.Unlock()
		if current && result.gen == m.generation.Load() && ctx.Err() == nil {
			// 无法用 int64 表示的版本不得截断成另一个合法批次。
			if fn != nil {
				if result.revision <= math.MaxInt64 {
					fn(domain.QuotaBatch{Revision: int64(result.revision), Items: items})
				}
			} else if m.onUpdate != nil {
				m.onUpdate(items)
			}
		} else {
			items = nil
		}
		reply(pending, items)
		if once {
			return
		}
	}
}

func (m *Manager) evalLocalBudget(ctx context.Context, cfg config.Config, rule config.QuotaRuleRecord, now time.Time) (domain.QuotaItemView, quotaError) {
	if m.budgetUsage == nil {
		return domain.QuotaItemView{}, quotaError{code: budgetUnavailable}
	}
	usage, err := m.budgetUsage(ctx, cfg, rule.BudgetPeriod, rule.Scope)
	if err != nil || usage.Truncated {
		return domain.QuotaItemView{}, quotaError{code: budgetUnavailable}
	}
	observed := usage.ObservedAtMs
	if observed == 0 {
		observed = now.UnixMilli()
	}
	used := usage.CostUSD
	unit := "usd"
	if rule.BudgetMetric == config.BudgetMetricTokens {
		if usage.TokenOverflow {
			return domain.QuotaItemView{}, quotaError{code: budgetUnavailable}
		}
		used = float64(usage.TotalTokens)
		unit = "tokens"
		usage.UnknownCostRequests, usage.PartialCost = 0, false
	}
	limit := rule.BudgetLimit
	ratio := 0.0
	remaining := 0.0
	if limit > 0 {
		ratio = used / limit
		remaining = limit - used
		if remaining < 0 {
			remaining = 0
		}
	}

	resetAt := budgetReset(rule, now)

	status := classifyQuotaStatus(ratio, rule.WarnThreshold, rule.RedThreshold)
	if usage.UnknownCostRequests > 0 {
		status = "unknown"
		ratio, remaining = 0, 0
	}
	return domain.QuotaItemView{
		UnknownCostRequests: usage.UnknownCostRequests, PartialCost: usage.PartialCost,
		ID:            rule.ID,
		Name:          rule.Name,
		Scope:         rule.Scope,
		ProviderKind:  config.QuotaKindLocalBudget,
		Unit:          unit,
		Used:          used,
		Limit:         limit,
		Remaining:     remaining,
		Ratio:         ratio,
		ResetAtMs:     resetAt.UnixMilli(),
		WarnThreshold: rule.WarnThreshold,
		RedThreshold:  rule.RedThreshold,
		Status:        status,
		UpdatedAtMs:   observed,
	}, quotaError{}
}

type ErrorCode string

const (
	invalidEndpoint   ErrorCode = "invalid_endpoint"
	authRejected      ErrorCode = "auth_rejected"
	httpStatus        ErrorCode = "http_status"
	timeoutError      ErrorCode = "timeout"
	budgetUnavailable ErrorCode = "budget_incomplete"
	networkError      ErrorCode = "network_error"
	parseFailed       ErrorCode = "parse_failed"
	redirectBlocked   ErrorCode = "redirect_blocked"
	privacyBlocked    ErrorCode = "privacy_blocked"
)

type quotaError struct {
	code   ErrorCode
	status int
}

func (e quotaError) Error() string {
	switch e.code {
	case budgetUnavailable:
		return "预算扫描不完整，用量未知"
	case invalidEndpoint:
		return "查询地址不安全或格式无效"
	case authRejected:
		return "凭据被拒绝"
	case httpStatus:
		if e.status >= 100 && e.status <= 599 {
			return fmt.Sprintf("接口返回 HTTP %d", e.status)
		}
	case timeoutError:
		return "查询超时"
	case parseFailed:
		return "响应格式无法解析"
	case redirectBlocked:
		return "已拦截不安全跳转"
	case privacyBlocked:
		return "隐私模式下已跳过外部余额查询"
	}
	return "网络连接失败"
}

func transportFailure(ctx context.Context, err error) quotaError {
	var timed interface{ Timeout() bool }
	if errors.Is(ctx.Err(), context.DeadlineExceeded) || errors.Is(err, context.DeadlineExceeded) || errors.As(err, &timed) && timed.Timeout() {
		return quotaError{code: timeoutError}
	}
	return quotaError{code: networkError}
}

func (m *Manager) resolveSecret(rule config.QuotaRuleRecord) (string, error) {
	var val string
	var err error
	switch {
	case rule.SecretEnv != "":
		name, invalid := config.QuotaEnvName(rule.SecretEnv)
		if invalid != nil || rule.EncryptedSecret != "" {
			return "", quotaError{code: authRejected}
		}
		val = m.envLookup(name)
	case rule.EncryptedSecret != "":
		if m.decrypt == nil {
			return "", quotaError{code: authRejected}
		}
		val, err = m.decrypt(rule.EncryptedSecret)
	default:
		return "", nil
	}
	val = strings.TrimSpace(val)
	if err != nil || val == "" || strings.ContainsAny(val, "\r\n") {
		return "", quotaError{code: authRejected}
	}
	return val, nil
}

func (m *Manager) fetchHTTPQuota(ctx context.Context, rule config.QuotaRuleRecord, now time.Time) (domain.QuotaItemView, error) {
	return m.fetchForGeneration(ctx, rule, now, m.generation.Load())
}

func (m *Manager) fetchForGeneration(ctx context.Context, rule config.QuotaRuleRecord, now time.Time, gen uint64) (domain.QuotaItemView, error) {
	endpoint := strings.TrimSpace(rule.Endpoint)
	if endpoint == "" && rule.Kind == config.QuotaKindOpenRouter {
		endpoint = "https://openrouter.ai/api/v1/key"
	}
	rule.Endpoint = endpoint
	if err := config.ValidateQuotaRule(rule); err != nil {
		if err == config.ErrQuotaAuth {
			return domain.QuotaItemView{}, quotaError{code: authRejected}
		}
		return domain.QuotaItemView{}, quotaError{code: invalidEndpoint}
	}
	ctx, cancel := context.WithTimeout(ctx, defaultHTTPTimeout)
	defer cancel()
	secret, err := m.resolveSecret(rule)
	if err != nil {
		return domain.QuotaItemView{}, err
	}

	// 严格只读 HTTP GET，绝不写回或刷新任何外部凭据
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return domain.QuotaItemView{}, quotaError{code: invalidEndpoint}
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "Sidexis-ReadOnly-Observer/1.0")
	if secret != "" {
		for _, part := range strings.Fields(secret) {
			for _, prefix := range []string{"sk-proj-", "sk-ant-", "AIza", "ghp_", "github_pat_"} {
				if strings.HasPrefix(part, prefix) {
					return domain.QuotaItemView{}, quotaError{code: authRejected}
				}
			}
		}
		headerName := strings.TrimSpace(rule.AuthHeader)
		if headerName == "" {
			headerName = "Authorization"
		}
		headerVal := secret
		if strings.EqualFold(headerName, "Authorization") && !strings.Contains(secret, " ") {
			headerVal = "Bearer " + secret
		}
		req.Header.Set(headerName, headerVal)
	}

	client := *m.client
	blocked := false
	client.CheckRedirect = func(next *http.Request, via []*http.Request) error {
		if ctx.Err() != nil || m.generation.Load() != gen {
			return context.Canceled
		}
		if checkRedirect(next, via) != nil {
			blocked = true
			return quotaError{code: redirectBlocked}
		}
		if m.client.CheckRedirect != nil && (m.client.CheckRedirect(next, via) != nil || checkRedirect(next, via) != nil) {
			blocked = true
			return quotaError{code: redirectBlocked}
		}
		if m.generation.Load() != gen {
			return context.Canceled
		}
		return ctx.Err()
	}
	if ctx.Err() != nil || m.generation.Load() != gen {
		return domain.QuotaItemView{}, transportFailure(ctx, ctx.Err())
	}
	resp, err := client.Do(req)
	if blocked {
		return domain.QuotaItemView{}, quotaError{code: redirectBlocked}
	}
	if err != nil {
		return domain.QuotaItemView{}, transportFailure(ctx, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == 401 || resp.StatusCode == 403 {
		return domain.QuotaItemView{}, quotaError{code: authRejected}
	}
	if resp.StatusCode < 100 || resp.StatusCode > 599 {
		return domain.QuotaItemView{}, quotaError{code: networkError}
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return domain.QuotaItemView{}, quotaError{httpStatus, resp.StatusCode}
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	if err != nil || ctx.Err() != nil {
		return domain.QuotaItemView{}, transportFailure(ctx, err)
	}
	if len(body) > maxResponseBytes {
		return domain.QuotaItemView{}, quotaError{code: parseFailed}
	}

	var parsed any
	if err := json.Unmarshal(body, &parsed); err != nil {
		return domain.QuotaItemView{}, quotaError{code: parseFailed}
	}

	var used, limit, remaining float64
	if ok, exists := extractAnyPath(parsed, "success"); exists && ok == false {
		return domain.QuotaItemView{}, quotaError{code: parseFailed}
	}
	var resetAtMs int64
	unit := "usd"

	switch rule.Kind {
	case config.QuotaKindOpenRouter:
		used, limit, remaining, err = parseOpenRouterQuota(parsed)
	case config.QuotaKindNewAPI:
		used, limit, remaining, err = parseNewAPIQuota(parsed)
	case config.QuotaKindCustomHTTP:
		used, limit, remaining, resetAtMs, err = parseCustomHTTPQuota(parsed, rule)
	default:
		return domain.QuotaItemView{}, quotaError{code: parseFailed}
	}
	if err != nil || used < 0 || limit < 0 || remaining < 0 || math.IsInf(limit, 0) {
		return domain.QuotaItemView{}, quotaError{code: parseFailed}
	}
	ratio := 0.0
	if limit > 0 {
		ratio = used / limit
	}
	status := classifyQuotaStatus(ratio, rule.WarnThreshold, rule.RedThreshold)
	valueState := domain.QuotaValueRatio
	if limit <= 0 || math.IsInf(ratio, 0) {
		valueState = domain.QuotaValueExactOnly
		status = "unknown"
		ratio = 0
	}
	if resetAtMs > 0 && resetAtMs <= now.UnixMilli() {
		status = "stale"
	}
	return domain.QuotaItemView{
		ID:            rule.ID,
		Name:          rule.Name,
		Scope:         rule.Scope,
		ValueState:    valueState,
		ProviderKind:  rule.Kind,
		Unit:          unit,
		Used:          used,
		Limit:         limit,
		Remaining:     remaining,
		Ratio:         ratio,
		ResetAtMs:     resetAtMs,
		WarnThreshold: rule.WarnThreshold,
		RedThreshold:  rule.RedThreshold,
		Status:        status,
		UpdatedAtMs:   now.UnixMilli(),
	}, nil
}

// parseOpenRouterQuota 解析 OpenRouter GET /api/v1/auth/key 响应结构
func parseOpenRouterQuota(doc any) (used, limit, remaining float64, err error) {
	u, okU := extractFloatPath(doc, "data.usage")
	l, okL := extractFloatPath(doc, "data.limit")
	rem, okR := extractFloatPath(doc, "data.limit_remaining")
	if !okU && okL && okR {
		u = l - rem
		okU = true
	}
	if !okU || !okL && !okR {
		return 0, 0, 0, errors.New("OpenRouter 响应缺少 data.usage / data.limit 字段")
	}
	used = u
	limit = l
	remaining = rem
	if limit <= 0 && remaining > 0 {
		limit = used + remaining
	}
	if !okR && limit > 0 {
		remaining = limit - used
		if remaining < 0 {
			remaining = 0
		}
	}
	return used, limit, remaining, nil
}

// parseNewAPIQuota 解析 New-API / One-API 兼容余额结构（支持 500,000 quota = $1 换算及直接美元字段）
func parseNewAPIQuota(doc any) (used, limit, remaining float64, err error) {
	const quotaPerUSD = 500_000.0
	if qRem, okRem := extractFloatPath(doc, "data.quota"); okRem {
		qUsed, known := extractFloatPath(doc, "data.used_quota")
		if !known {
			return 0, 0, 0, errors.New("缺少已用额度")
		}
		remaining = qRem / quotaPerUSD
		used = qUsed / quotaPerUSD
		limit = remaining + used
		return used, limit, remaining, nil
	}
	// 兼容 /dashboard/billing/subscription 或直接返回 used/limit 的中转站
	u, okU := extractFloatPath(doc, "data.used")
	l, okL := extractFloatPath(doc, "data.limit")
	if okU && okL {
		used = u
		limit = l
		if limit > 0 {
			remaining = limit - used
			if remaining < 0 {
				remaining = 0
			}
		}
		return used, limit, remaining, nil
	}
	return 0, 0, 0, errors.New("New-API 响应缺少 data.quota 或 data.used 字段")
}

// parseCustomHTTPQuota 按用户配置的 JSON 点路径（如 data.used / data.limit / data.reset_at）提取额度信息
func parseCustomHTTPQuota(doc any, rule config.QuotaRuleRecord) (used, limit, remaining float64, resetAtMs int64, err error) {
	var okU, okL, okR bool
	if rule.UsedPath != "" {
		used, okU = extractFloatPath(doc, rule.UsedPath)
	}
	if rule.LimitPath != "" {
		limit, okL = extractFloatPath(doc, rule.LimitPath)
	}
	if rule.RemainingPath != "" {
		remaining, okR = extractFloatPath(doc, rule.RemainingPath)
	}
	remainingOnly := okR && rule.UsedPath == "" && rule.LimitPath == ""
	if !remainingOnly && !(okU && okL || okU && okR || okL && okR) {
		return 0, 0, 0, 0, errors.New("自定义 JSON 路径未匹配到有效数值")
	}
	if !okU && okL && okR {
		used = limit - remaining
		if used < 0 {
			used = 0
		}
	}
	if !okL && okU && okR {
		limit = used + remaining
	}
	if !okR && limit > 0 {
		remaining = limit - used
		if remaining < 0 {
			remaining = 0
		}
	}
	if rule.ResetAtPath != "" {
		if rawVal, ok := extractAnyPath(doc, rule.ResetAtPath); ok {
			resetAtMs = parseResetTimestampMs(rawVal)
		}
	}
	return used, limit, remaining, resetAtMs, nil
}

// ExtractJSONPath 按点分隔路径（支持数组下标如 items.0.value）从已解析 JSON 中取值
func ExtractJSONPath(doc any, path string) (any, bool) {
	return extractAnyPath(doc, path)
}

func extractAnyPath(doc any, path string) (any, bool) {
	trimmed := strings.TrimSpace(strings.TrimPrefix(path, "$."))
	if trimmed == "" {
		return nil, false
	}
	parts := strings.Split(trimmed, ".")
	cur := doc
	for _, seg := range parts {
		seg = strings.TrimSpace(seg)
		if seg == "" {
			continue
		}
		switch node := cur.(type) {
		case map[string]any:
			next, ok := node[seg]
			if !ok {
				return nil, false
			}
			cur = next
		case []any:
			idx, err := strconv.Atoi(seg)
			if err != nil || idx < 0 || idx >= len(node) {
				return nil, false
			}
			cur = node[idx]
		default:
			return nil, false
		}
	}
	return cur, true
}

func extractFloatPath(doc any, path string) (float64, bool) {
	val, ok := extractAnyPath(doc, path)
	if !ok || val == nil {
		return 0, false
	}
	switch v := val.(type) {
	case float64:
		return v, true
	case int64:
		return float64(v), true
	case string:
		f, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
		return f, err == nil && !math.IsNaN(f) && !math.IsInf(f, 0)
	default:
		return 0, false
	}
}

func parseResetTimestampMs(val any) int64 {
	switch v := val.(type) {
	case float64:
		n := int64(v)
		if n <= 0 {
			return 0
		}
		if n > 1_000_000_000_000 {
			return n
		}
		return n * 1000
	case string:
		s := strings.TrimSpace(v)
		if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
			return t.UnixMilli()
		}
		if t, err := time.Parse(time.RFC3339, s); err == nil {
			return t.UnixMilli()
		}
		if n, err := strconv.ParseInt(s, 10, 64); err == nil && n > 0 {
			if n > 1_000_000_000_000 {
				return n
			}
			return n * 1000
		}
	}
	return 0
}

func classifyQuotaStatus(ratio, warnT, redT float64) string {
	if warnT <= 0 {
		warnT = 0.80
	}
	if redT <= warnT {
		redT = 0.95
	}
	if ratio >= redT {
		return "critical"
	}
	if ratio >= warnT {
		return "warn"
	}
	return "ok"
}

func isLoopback(host string) bool { return config.IsQuotaLoopback(host) }

func checkRedirect(next *http.Request, via []*http.Request) error {
	if len(via) == 0 || len(via) >= 10 {
		return quotaError{code: redirectBlocked}
	}
	origin := via[0].URL
	if next.Context().Err() != nil || next.Method != http.MethodGet || config.ValidateQuotaEndpoint(next.URL.String()) != nil || next.URL.Scheme != origin.Scheme || !strings.EqualFold(next.URL.Host, origin.Host) {
		return quotaError{code: redirectBlocked}
	}
	return nil
}
