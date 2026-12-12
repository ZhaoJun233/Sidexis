package quota

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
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
type BudgetUsageProvider func(ctx context.Context, cfg config.Config, period, scope string) (costUSD float64, totalTokens int64)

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
	failures  int
	nextTryAt time.Time
	lastView  domain.QuotaItemView
}

// Manager 负责严格只读 HTTP GET 额度轮询（New-API / OpenRouter / 自定义 JSON 路径）与本地预算兜底核算
type Manager struct {
	mu          sync.Mutex
	cfg         config.Config
	client      *http.Client
	decrypt     SecretDecryptor
	budgetUsage BudgetUsageProvider
	onUpdate    func([]domain.QuotaItemView)
	clock       func() time.Time
	envLookup   func(string) string
	backoff     map[string]*ruleBackoffState

	refreshCh chan bool
	cfgCh     chan config.Config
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
	return &Manager{
		cfg:         initialCfg.Clone(),
		client:      opts.Client,
		decrypt:     opts.Decrypt,
		budgetUsage: opts.BudgetUsage,
		onUpdate:    opts.OnUpdate,
		clock:       opts.Clock,
		envLookup:   opts.EnvLookup,
		backoff:     make(map[string]*ruleBackoffState),
		refreshCh:   make(chan bool, 4),
		cfgCh:       make(chan config.Config, 4),
	}
}

// UpdateConfig 热更新额度与预算规则并触发一次静默刷新
func (m *Manager) UpdateConfig(cfg config.Config) {
	cloned := cfg.Clone()
	select {
	case m.cfgCh <- cloned:
	default:
		// 丢弃积压旧配置再写入最新配置
		select {
		case <-m.cfgCh:
		default:
		}
		m.cfgCh <- cloned
	}
}

// RefreshNow 触发一次立即刷新（忽略退避窗口，供前端手动刷新按钮调用）
func (m *Manager) RefreshNow() {
	select {
	case m.refreshCh <- true:
	default:
	}
}

// Run 启动低频后台轮询循环（默认 5 分钟），随根 context 取消优雅退出
func (m *Manager) Run(ctx context.Context) {
	m.pollAll(ctx, true)

	interval := m.currentInterval()
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return

		case nextCfg := <-m.cfgCh:
			m.mu.Lock()
			clear(m.backoff)
			m.cfg = nextCfg
			m.mu.Unlock()
			nextInterval := m.currentInterval()
			if nextInterval != interval {
				interval = nextInterval
				ticker.Reset(interval)
			}
			m.pollAll(ctx, true)

		case force := <-m.refreshCh:
			m.pollAll(ctx, force)

		case <-ticker.C:
			m.pollAll(ctx, false)
		}
	}
}

// PollOnce 同步执行一次全量评估并返回最新额度视图（供单元测试与首屏调用）
func (m *Manager) PollOnce(ctx context.Context, force bool) []domain.QuotaItemView {
	return m.pollAll(ctx, force)
}

func (m *Manager) currentInterval() time.Duration {
	m.mu.Lock()
	sec := m.cfg.QuotaPollIntervalSec
	m.mu.Unlock()
	if sec < 30 {
		sec = config.DefaultQuotaPollIntervalSec
	}
	return time.Duration(sec) * time.Second
}

func (m *Manager) pollAll(ctx context.Context, force bool) []domain.QuotaItemView {
	m.mu.Lock()
	cfg := m.cfg.Clone()
	m.mu.Unlock()

	if len(cfg.QuotaRules) == 0 {
		if m.onUpdate != nil {
			m.onUpdate(nil)
		}
		return nil
	}

	now := m.clock()
	results := make([]domain.QuotaItemView, 0, len(cfg.QuotaRules))

	for _, rule := range cfg.QuotaRules {
		if !rule.Enabled {
			continue
		}
		if rule.Kind == config.QuotaKindLocalBudget {
			results = append(results, m.evalLocalBudget(ctx, cfg, rule, now))
			continue
		}

		// HTTP 只读查询：检查退避状态，失败时温和标红静默退避
		m.mu.Lock()
		bs := m.backoff[rule.ID]
		if !force && bs != nil && now.Before(bs.nextTryAt) {
			cached := bs.lastView
			m.mu.Unlock()
			results = append(results, cached)
			continue
		}
		m.mu.Unlock()

		view, err := m.fetchHTTPQuota(ctx, rule, now)
		m.mu.Lock()
		if err != nil {
			if bs == nil {
				bs = &ruleBackoffState{}
				m.backoff[rule.ID] = bs
			}
			bs.failures++
			delay := baseBackoff << minInt(bs.failures-1, 4)
			if delay > maxBackoff {
				delay = maxBackoff
			}
			bs.nextTryAt = now.Add(delay)
			view = domain.QuotaItemView{
				ID:            rule.ID,
				Name:          rule.Name,
				Scope:         rule.Scope,
				ProviderKind:  rule.Kind,
				Unit:          "usd",
				WarnThreshold: rule.WarnThreshold,
				RedThreshold:  rule.RedThreshold,
				Status:        "error",
				ErrorMessage:  err.Error(),
				UpdatedAtMs:   now.UnixMilli(),
			}
			bs.lastView = view
		} else {
			delete(m.backoff, rule.ID)
		}
		m.mu.Unlock()
		results = append(results, view)
	}

	for i := range results {
		results[i].Revision = cfg.QuotaRevision
		results[i].ExpiresAtMs = results[i].UpdatedAtMs + max(60_000, int64(cfg.QuotaPollIntervalSec)*2000)
	}
	if m.onUpdate != nil {
		m.onUpdate(results)
	}
	return results
}

func (m *Manager) evalLocalBudget(ctx context.Context, cfg config.Config, rule config.QuotaRuleRecord, now time.Time) domain.QuotaItemView {
	var costUSD float64
	var totalTokens int64
	if m.budgetUsage != nil {
		costUSD, totalTokens = m.budgetUsage(ctx, cfg, rule.BudgetPeriod, rule.Scope)
	}

	used := costUSD
	unit := "usd"
	if rule.BudgetMetric == config.BudgetMetricTokens {
		used = float64(totalTokens)
		unit = "tokens"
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

	// 计算自然日/自然月下次重置时间
	loc := now.Location()
	var resetAt time.Time
	if rule.BudgetPeriod == config.BudgetPeriodMonthly {
		resetAt = time.Date(now.Year(), now.Month()+1, 1, 0, 0, 0, 0, loc)
	} else {
		resetAt = time.Date(now.Year(), now.Month(), now.Day()+1, 0, 0, 0, 0, loc)
	}

	status := classifyQuotaStatus(ratio, rule.WarnThreshold, rule.RedThreshold)
	return domain.QuotaItemView{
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
		UpdatedAtMs:   now.UnixMilli(),
	}
}

func (m *Manager) resolveSecret(rule config.QuotaRuleRecord) (string, error) {
	if envSpec := strings.TrimSpace(rule.SecretEnv); envSpec != "" {
		envName := envSpec
		if strings.HasPrefix(envName, "${") && strings.HasSuffix(envName, "}") {
			envName = strings.TrimSpace(envName[2 : len(envName)-1])
		}
		if envName == "" {
			return "", errors.New("环境变量名为空")
		}
		switch strings.ToUpper(envName) {
		case "OPENAI_API_KEY", "ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN", "GEMINI_API_KEY", "GOOGLE_API_KEY", "CODEX_API_KEY", "GITHUB_TOKEN", "GH_TOKEN":
			return "", errors.New("请使用该渠道专属的额度凭据")
		}
		val := strings.TrimSpace(m.envLookup(envName))
		if val == "" {
			return "", errors.New("未读取到额度环境变量")
		}
		return val, nil
	}
	if strings.TrimSpace(rule.EncryptedSecret) != "" {
		if m.decrypt == nil {
			return "", errors.New("当前环境未启用 DPAPI 解密器")
		}
		return m.decrypt(rule.EncryptedSecret)
	}
	return "", nil
}

func (m *Manager) fetchHTTPQuota(ctx context.Context, rule config.QuotaRuleRecord, now time.Time) (domain.QuotaItemView, error) {
	endpoint := strings.TrimSpace(rule.Endpoint)
	if endpoint == "" && rule.Kind == config.QuotaKindOpenRouter {
		endpoint = "https://openrouter.ai/api/v1/key"
	}
	if err := validateReadOnlyEndpoint(endpoint); err != nil {
		return domain.QuotaItemView{}, err
	}

	u, _ := url.Parse(endpoint)
	if rule.Kind == config.QuotaKindOpenRouter && !isLoopback(u.Hostname()) && !strings.EqualFold(u.Host, "openrouter.ai") {
		return domain.QuotaItemView{}, errors.New("OpenRouter 模板仅支持官方域名")
	}
	secret, err := m.resolveSecret(rule)
	if err != nil {
		return domain.QuotaItemView{}, err
	}

	// 严格只读 HTTP GET，绝不写回或刷新任何外部凭据
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return domain.QuotaItemView{}, fmt.Errorf("构造请求失败: %w", err)
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "Sidexis-ReadOnly-Observer/1.0")
	if secret != "" {
		for _, prefix := range []string{"sk-proj-", "sk-ant-", "AIza", "ghp_", "github_pat_"} {
			if strings.HasPrefix(strings.TrimSpace(strings.TrimPrefix(secret, "Bearer ")), prefix) {
				return domain.QuotaItemView{}, errors.New("请勿将官方凭据用于第三方额度查询")
			}
		}
		if req.URL.Scheme != "https" && !isLoopback(req.URL.Hostname()) {
			return domain.QuotaItemView{}, errors.New("携带凭据的远端请求必须使用 HTTPS")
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
	client.CheckRedirect = func(next *http.Request, via []*http.Request) error {
		if err := checkRedirect(next, via); err != nil {
			return err
		}
		if m.client.CheckRedirect != nil {
			return m.client.CheckRedirect(next, via)
		}
		return nil
	}
	resp, err := client.Do(req)
	if err != nil {
		return domain.QuotaItemView{}, errors.New("额度接口请求失败")
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	if len(body) > maxResponseBytes {
		return domain.QuotaItemView{}, errors.New("额度响应过大")
	}
	if err != nil {
		return domain.QuotaItemView{}, fmt.Errorf("读取响应失败: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return domain.QuotaItemView{}, fmt.Errorf("接口返回 HTTP %d", resp.StatusCode)
	}

	var parsed any
	if err := json.Unmarshal(body, &parsed); err != nil {
		return domain.QuotaItemView{}, fmt.Errorf("解析 JSON 失败: %w", err)
	}

	var used, limit, remaining float64
	if ok, exists := extractAnyPath(parsed, "success"); exists && ok == false {
		return domain.QuotaItemView{}, errors.New("渠道返回查询失败")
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
		return domain.QuotaItemView{}, fmt.Errorf("不支持的额度模板: %s", rule.Kind)
	}
	if err != nil {
		return domain.QuotaItemView{}, err
	}

	if used < 0 || limit < 0 || remaining < 0 || math.IsInf(limit, 0) {
		return domain.QuotaItemView{}, errors.New("额度数值异常")
	}
	ratio := 0.0
	if limit > 0 {
		ratio = used / limit
	}
	status := classifyQuotaStatus(ratio, rule.WarnThreshold, rule.RedThreshold)
	if limit <= 0 || math.IsInf(ratio, 0) {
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

// validateReadOnlyEndpoint 仅允许 http/https 协议，支持 127.0.0.1/localhost 本地只读中转与远程 HTTPS
func validateReadOnlyEndpoint(raw string) error {
	if raw == "" {
		return errors.New("未配置额度查询 URL")
	}
	u, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("URL 格式无效: %w", err)
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "https" && scheme != "http" {
		return fmt.Errorf("仅支持 http/https 协议: %s", u.Scheme)
	}
	if u.User != nil {
		return errors.New("禁止在额度 URL 中嵌入凭据")
	}
	if u.Hostname() == "" {
		return errors.New("URL 缺少主机地址")
	}
	return nil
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
	if !(okU && okL || okU && okR || okL && okR) {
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

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}
func isLoopback(host string) bool {
	return strings.EqualFold(host, "localhost") || host == "127.0.0.1" || host == "::1"
}

func checkRedirect(next *http.Request, via []*http.Request) error {
	if len(via) == 0 || len(via) >= 10 {
		return errors.New("额度接口重定向次数异常")
	}
	origin := via[0].URL
	if next.URL.User != nil || next.URL.Scheme != origin.Scheme || !strings.EqualFold(next.URL.Host, origin.Host) {
		return errors.New("禁止额度接口跨源或降级重定向")
	}
	return nil
}
