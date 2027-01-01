package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/ZhaoJun233/sidexis/internal/domain"
	"github.com/ZhaoJun233/sidexis/internal/ingestion/registry"
)

const (
	ThemeDark     = "dark"
	ThemeLight    = "light"
	BackdropGlass = "glass"
	// BackdropSolid 表示 100% 不透明纯底背景
	BackdropSolid = "solid"
	// BackdropAcrylic 表示 Windows 11 轻磨砂半透明背景
	BackdropAcrylic = "acrylic"

	// DockLeft 表示停靠显示器左边缘
	DockLeft = "left"
	// DockRight 表示停靠显示器右边缘
	DockRight = "right"

	// DefaultHotkey 是默认全局唤起/折叠快捷键
	DefaultHotkey = "Alt+Shift+S"

	// AgentKindClaude 表示 Claude Code 日志适配器类型
	AgentKindClaude = "claude"
	// AgentKindCodex 表示 Codex CLI 日志适配器类型
	AgentKindCodex = "codex"

	// CurrencyUSD 表示美元计价显示
	CurrencyUSD = "USD"
	// CurrencyCNY 表示人民币计价显示
	CurrencyCNY = "CNY"
	// DefaultExchangeRate 默认 USD -> CNY 换算汇率
	DefaultExchangeRate = 7.2
	// DefaultQuotaPollIntervalSec 默认外部只读额度接口轮询间隔（15 分钟）
	DefaultQuotaPollIntervalSec = 900

	// QuotaKindNewAPI 表示 New-API / One-API 兼容只读额度查询模板
	QuotaKindNewAPI = "new_api"
	// QuotaKindOpenRouter 表示 OpenRouter /api/v1/key 只读额度查询模板
	QuotaKindOpenRouter = "openrouter"
	// QuotaKindCustomHTTP 表示通用自定义 HTTP GET + JSON 路径映射模板
	QuotaKindCustomHTTP = "custom_http"
	// QuotaKindLocalBudget 表示本地按日/按月费用或 Token 预算上限规则
	QuotaKindLocalBudget = "local_budget"

	// QuotaScopeGlobal 表示全局（全部 Agent 合并）归属粒度
	QuotaScopeGlobal = "global"

	// BudgetPeriodDaily 表示按日统计本地预算
	BudgetPeriodDaily = "daily"
	// BudgetPeriodMonthly 表示按月统计本地预算
	BudgetPeriodMonthly = "monthly"

	// BudgetMetricCostUSD 表示按美元费用核算本地预算
	BudgetMetricCostUSD = "cost_usd"
	// BudgetMetricTokens 表示按总 Token 量核算本地预算
	BudgetMetricTokens = "tokens"

	// MaxSessionAliases 是持久化的自定义会话显示名条目上限
	MaxSessionAliases = 200
	// MaxSessionAliasRunes 是单条自定义会话显示名的最大字符数（按 Unicode rune 计）
	MaxSessionAliasRunes = 64
	// MaxHiddenSessions 是持久化的已隐藏会话记录上限
	MaxHiddenSessions = 200
)

// WebDAVSyncConfig 保存通用标准 WebDAV 配置同步的本机连接设置（仅存本机 config.json，永不写入脱敏同步包）
type WebDAVSyncConfig struct {
	Endpoint          string `json:"endpoint,omitempty"`
	RemotePath        string `json:"remotePath,omitempty"`
	Username          string `json:"username,omitempty"`
	SecretEnv         string `json:"secretEnv,omitempty"`
	EncryptedPassword string `json:"encryptedPassword,omitempty"`
	LastETag          string `json:"lastEtag,omitempty"`
	LastSyncAtMs      int64  `json:"lastSyncAtMs,omitempty"`
	LastSyncAction    string `json:"lastSyncAction,omitempty"`
}

// WebDAVSyncPatch 是前端提交的通用 WebDAV 同步配置更新载荷；PlainPassword 仅在入站时经 DPAPI 加密，绝不落盘明文
type WebDAVSyncPatch struct {
	Endpoint          string  `json:"endpoint"`
	RemotePath        string  `json:"remotePath,omitempty"`
	Username          string  `json:"username,omitempty"`
	SecretEnv         string  `json:"secretEnv,omitempty"`
	PlainPassword     *string `json:"plainPassword,omitempty"`
	ClearPassword     bool    `json:"clearPassword,omitempty"`
	EncryptedPassword string  `json:"-"`
}

// HiddenSessionRecord 记录被用户从实时列表隐藏的会话元信息（纯只读，绝不删原日志）
type HiddenSessionRecord struct {
	HiddenAtMs int64  `json:"hiddenAtMs"`
	Name       string `json:"name,omitempty"`
	Source     string `json:"source,omitempty"`
}

// QuotaRuleRecord 是持久化到 config.json 的额度/预算规则，凭据仅保存 DPAPI 密文或环境变量引用
type QuotaRuleRecord struct {
	RepairReason    string  `json:"-"`
	ID              string  `json:"id"`
	Name            string  `json:"name"`
	Enabled         bool    `json:"enabled"`
	Scope           string  `json:"scope"`
	Kind            string  `json:"kind"`
	Endpoint        string  `json:"endpoint,omitempty"`
	AuthHeader      string  `json:"authHeader,omitempty"`
	SecretEnv       string  `json:"secretEnv,omitempty"`
	EncryptedSecret string  `json:"encryptedSecret,omitempty"`
	UsedPath        string  `json:"usedPath,omitempty"`
	LimitPath       string  `json:"limitPath,omitempty"`
	RemainingPath   string  `json:"remainingPath,omitempty"`
	ResetAtPath     string  `json:"resetAtPath,omitempty"`
	BudgetPeriod    string  `json:"budgetPeriod,omitempty"`
	BudgetMetric    string  `json:"budgetMetric,omitempty"`
	BudgetLimit     float64 `json:"budgetLimit,omitempty"`
	WarnThreshold   float64 `json:"warnThreshold"`
	RedThreshold    float64 `json:"redThreshold"`
}

// QuotaRulePatch 是前端提交的额度规则更新载荷；PlainSecret 仅在入站时由应用层经 DPAPI 加密，绝不落盘明文
type QuotaRulePatch struct {
	ID              string  `json:"id"`
	Name            string  `json:"name"`
	Enabled         bool    `json:"enabled"`
	Scope           string  `json:"scope"`
	Kind            string  `json:"kind"`
	Endpoint        string  `json:"endpoint,omitempty"`
	AuthHeader      string  `json:"authHeader,omitempty"`
	SecretEnv       string  `json:"secretEnv,omitempty"`
	PlainSecret     *string `json:"plainSecret,omitempty"`
	ClearSecret     bool    `json:"clearSecret,omitempty"`
	EncryptedSecret string  `json:"-"`
	UsedPath        string  `json:"usedPath,omitempty"`
	LimitPath       string  `json:"limitPath,omitempty"`
	RemainingPath   string  `json:"remainingPath,omitempty"`
	ResetAtPath     string  `json:"resetAtPath,omitempty"`
	BudgetPeriod    string  `json:"budgetPeriod,omitempty"`
	BudgetMetric    string  `json:"budgetMetric,omitempty"`
	BudgetLimit     float64 `json:"budgetLimit,omitempty"`
	WarnThreshold   float64 `json:"warnThreshold"`
	RedThreshold    float64 `json:"redThreshold"`
}

// Config 保存 Sidexis 用户偏好，以单文件 JSON 持久化到 %APPDATA%\Sidexis\config.json
type Config struct {
	SourceRevision       uint64                         `json:"-"`
	Subscriptions        []SubscriptionRecord           `json:"subscriptions,omitempty"`
	QuotaRevision        uint64                         `json:"-"`
	BuiltinHistorySeen   bool                           `json:"builtinHistorySeen,omitempty"`
	ClaudeDir            string                         `json:"claudeDir"`
	Agents               []domain.AgentSourceConfig     `json:"agents"`
	SessionAliases       map[string]string              `json:"sessionAliases,omitempty"`
	HiddenSessions       map[string]HiddenSessionRecord `json:"hiddenSessions,omitempty"`
	WarnThreshold        float64                        `json:"warnThreshold"`
	RedThreshold         float64                        `json:"redThreshold"`
	ModelWindowOverrides map[string]int                 `json:"modelWindowOverrides"`
	CustomPricing        []domain.ModelPricingRule      `json:"customPricing"`
	Currency             string                         `json:"currency"`
	ExchangeRate         float64                        `json:"exchangeRate"`
	QuotaRules           []QuotaRuleRecord              `json:"quotaRules"`
	QuotaAutoPollEnabled bool                           `json:"quotaAutoPollEnabled"`
	QuotaPollIntervalSec int                            `json:"quotaPollIntervalSec"`
	WebDAVSync           WebDAVSyncConfig               `json:"webdavSync,omitempty"`
	BackdropMode         string                         `json:"backdropMode"`
	Theme                string                         `json:"theme"`
	AlwaysOnTop          bool                           `json:"alwaysOnTop"`
	DND                  bool                           `json:"dnd"`
	PrivacyMode          bool                           `json:"privacyMode"`
	HideCost             bool                           `json:"hideCost"`
	Collapsed            bool                           `json:"collapsed"`
	DockEdge             string                         `json:"dockEdge"`
	VerticalOffset       int                            `json:"verticalOffset"`
	Placement            *Placement                     `json:"placement,omitempty"`
	Hotkey               string                         `json:"hotkey"`
	AutoStartState       domain.AutoStartState          `json:"-"`
	AutoStart            bool                           `json:"autoStart"`
	MockMode             bool                           `json:"mockMode"`
}

// Placement 以工作区内参考点选屏，以可移动范围的比例还原不同尺寸和缩放下的位置。
type Placement struct {
	MonitorX int     `json:"monitorX"`
	MonitorY int     `json:"monitorY"`
	X        float64 `json:"x"`
	Y        float64 `json:"y"`
}

type QuotaChange struct {
	ID      string `json:"id"`
	Enabled *bool  `json:"enabled,omitempty"`
	Remove  bool   `json:"remove,omitempty"`
}

// Patch 表示前端设置页提交的局部配置更新载荷
type Patch struct {
	SubscriptionChange   *SubscriptionChange         `json:"subscriptionChange,omitempty"`
	QuotaChange          *QuotaChange                `json:"quotaChange,omitempty"`
	ClaudeDir            *string                     `json:"claudeDir,omitempty"`
	Agents               *[]domain.AgentSourceConfig `json:"agents,omitempty"`
	WarnThreshold        *float64                    `json:"warnThreshold,omitempty"`
	RedThreshold         *float64                    `json:"redThreshold,omitempty"`
	ModelWindowOverrides *map[string]int             `json:"modelWindowOverrides,omitempty"`
	CustomPricing        *[]domain.ModelPricingRule  `json:"customPricing,omitempty"`
	Currency             *string                     `json:"currency,omitempty"`
	ExchangeRate         *float64                    `json:"exchangeRate,omitempty"`
	QuotaRules           *[]QuotaRulePatch           `json:"quotaRules,omitempty"`
	QuotaAutoPollEnabled *bool                       `json:"quotaAutoPollEnabled,omitempty"`
	QuotaPollIntervalSec *int                        `json:"quotaPollIntervalSec,omitempty"`
	WebDAVSync           *WebDAVSyncPatch            `json:"webdavSync,omitempty"`
	BackdropMode         *string                     `json:"backdropMode,omitempty"`
	Theme                *string                     `json:"theme,omitempty"`
	AlwaysOnTop          *bool                       `json:"alwaysOnTop,omitempty"`
	DND                  *bool                       `json:"dnd,omitempty"`
	PrivacyMode          *bool                       `json:"privacyMode,omitempty"`
	HideCost             *bool                       `json:"hideCost,omitempty"`
	Collapsed            *bool                       `json:"collapsed,omitempty"`
	DockEdge             *string                     `json:"dockEdge,omitempty"`
	VerticalOffset       *int                        `json:"verticalOffset,omitempty"`
	Hotkey               *string                     `json:"hotkey,omitempty"`
	AutoStart            *bool                       `json:"autoStart,omitempty"`
	MockMode             *bool                       `json:"mockMode,omitempty"`
}

// DefaultConfig 返回开箱即用的默认配置
func DefaultConfig() Config {
	claudeDir := ""
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		claudeDir = filepath.Join(home, ".claude")
	}
	var agents []domain.AgentSourceConfig
	if claudeDir != "" {
		agents = append(agents, domain.AgentSourceConfig{
			ID:      "claude-default",
			Name:    "Claude Code",
			Kind:    AgentKindClaude,
			LogDir:  claudeDir,
			Enabled: true,
		})
	}
	return Config{
		ClaudeDir:            claudeDir,
		Agents:               agents,
		SessionAliases:       map[string]string{},
		HiddenSessions:       map[string]HiddenSessionRecord{},
		WarnThreshold:        0.65,
		RedThreshold:         0.80,
		ModelWindowOverrides: map[string]int{},
		CustomPricing:        []domain.ModelPricingRule{},
		Currency:             CurrencyUSD,
		ExchangeRate:         DefaultExchangeRate,
		QuotaRules:           []QuotaRuleRecord{},
		QuotaPollIntervalSec: DefaultQuotaPollIntervalSec,
		BackdropMode:         BackdropAcrylic,
		Theme:                ThemeDark,
		AlwaysOnTop:          true,
		DND:                  false,
		PrivacyMode:          false,
		HideCost:             false,
		Collapsed:            false,
		DockEdge:             DockRight,
		VerticalOffset:       0,
		Hotkey:               DefaultHotkey,
		AutoStart:            false,
		MockMode:             false,
	}
}

// DefaultPath 返回默认配置文件路径（%APPDATA%\Sidexis\config.json）
func DefaultPath() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("解析用户配置目录失败: %w", err)
	}
	return filepath.Join(dir, "Sidexis", "config.json"), nil
}

// Load 加载配置文件；若文件不存在返回默认值，若损坏则备份损坏副本并安全回退默认值
func Load(path string) (cfg Config, recovered bool, err error) {
	cfg = DefaultConfig()
	data, readErr := os.ReadFile(path)
	if readErr != nil {
		if errors.Is(readErr, os.ErrNotExist) {
			return cfg, false, nil
		}
		return cfg, false, fmt.Errorf("读取配置文件失败: %w", readErr)
	}

	// 清空默认 Agents 后反序列化，避免旧文件或用户显式编辑的列表与默认值错误合并
	cfg.Agents = nil
	if err := json.Unmarshal(data, &cfg); err != nil {
		// 配置文件损坏或截断时保留副本，不阻塞应用启动
		_ = backupCorruptFile(path)
		return DefaultConfig(), true, nil
	}

	cfg.Normalize()
	for i := range cfg.QuotaRules {
		r := &cfg.QuotaRules[i]
		if err := ValidateQuotaRule(*r); err != nil {
			r.Enabled = false
			r.RepairReason = "查询地址不安全或格式无效"
			if err == ErrQuotaAuth {
				r.RepairReason = "凭据被拒绝"
			}
		}
	}
	return cfg, false, nil
}

var (
	ErrQuotaEndpoint    = errors.New("查询地址不安全或格式无效")
	ErrQuotaAuth        = errors.New("凭据被拒绝")
	quotaEnvName        = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	quotaCredentialPath = regexp.MustCompile(`(?i)(sk-(proj-|ant-)|AIza|ghp_|github_pat_|(?:^|[/;])(?:api[_-]?)?(?:key|token|secret|auth|pass(?:word)?|sig(?:nature)?)(?:[=:]|/[^/]+))`)
)

func QuotaEnvName(spec string) (string, error) {
	if strings.HasPrefix(spec, "${") && strings.HasSuffix(spec, "}") {
		spec = spec[2 : len(spec)-1]
	}
	if !quotaEnvName.MatchString(spec) {
		return "", ErrQuotaAuth
	}
	switch strings.ToUpper(spec) {
	case "OPENAI_API_KEY", "ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN", "GEMINI_API_KEY", "GOOGLE_API_KEY", "CODEX_API_KEY", "GITHUB_TOKEN", "GH_TOKEN", "AWS_SECRET_ACCESS_KEY", "AWS_SESSION_TOKEN", "AZURE_OPENAI_API_KEY", "GITLAB_TOKEN":
		return "", ErrQuotaAuth
	}
	return spec, nil
}

func IsQuotaLoopback(host string) bool {
	return strings.EqualFold(host, "localhost") || host == "127.0.0.1" || host == "::1"
}

func ValidateQuotaEndpoint(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || u.User != nil || strings.ContainsAny(raw, "?#") {
		return ErrQuotaEndpoint
	}
	if strings.ContainsAny(u.Path, "?#\\%\r\n") || quotaCredentialPath.MatchString(u.Path) || domain.RedactText(u.Path) != u.Path || domain.RedactText(u.Hostname()) != u.Hostname() {
		return ErrQuotaEndpoint
	}
	if u.Scheme != "https" && !(u.Scheme == "http" && IsQuotaLoopback(u.Hostname())) {
		return ErrQuotaEndpoint
	}
	if port := u.Port(); port != "" {
		if n, err := strconv.ParseUint(port, 10, 16); err != nil || n == 0 {
			return ErrQuotaEndpoint
		}
	}
	return nil
}

// ValidateQuotaRule 供保存、旧配置迁移和实际发送共用。
func ValidateQuotaRule(r QuotaRuleRecord) error {
	if r.SecretEnv != "" {
		if _, err := QuotaEnvName(r.SecretEnv); err != nil || r.EncryptedSecret != "" {
			return ErrQuotaAuth
		}
	}
	if r.Kind == QuotaKindLocalBudget {
		return nil
	}
	if r.Kind == QuotaKindOpenRouter && r.Endpoint == "" {
		return nil
	}
	if err := ValidateQuotaEndpoint(r.Endpoint); err != nil {
		return err
	}
	if r.Kind == QuotaKindOpenRouter {
		u, _ := url.Parse(r.Endpoint)
		if !IsQuotaLoopback(u.Hostname()) && !strings.EqualFold(u.Host, "openrouter.ai") {
			return ErrQuotaEndpoint
		}
	}
	return nil
}

// Save 采用同目录临时文件 + Flush + 原子重命名的方式落盘配置文件
func Save(path string, cfg Config) error {
	cfg.Normalize()
	for _, r := range cfg.QuotaRules {
		// 仅加载迁移产生此标记，新建或重新编辑的规则必须重新校验。
		if !r.Enabled && r.RepairReason != "" {
			continue
		}
		if err := ValidateQuotaRule(r); err != nil {
			return err
		}
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("创建配置目录失败: %w", err)
	}

	payload, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return fmt.Errorf("序列化配置失败: %w", err)
	}
	payload = append(payload, '\n')

	tmpFile, err := os.CreateTemp(dir, "config-*.tmp")
	if err != nil {
		return fmt.Errorf("创建临时配置文件失败: %w", err)
	}
	tmpPath := tmpFile.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	if _, err := tmpFile.Write(payload); err != nil {
		_ = tmpFile.Close()
		return fmt.Errorf("写入临时配置失败: %w", err)
	}
	if err := tmpFile.Sync(); err != nil {
		_ = tmpFile.Close()
		return fmt.Errorf("刷盘临时配置失败: %w", err)
	}
	if err := tmpFile.Close(); err != nil {
		return fmt.Errorf("关闭临时配置失败: %w", err)
	}

	if err := os.Rename(tmpPath, path); err != nil {
		return fmt.Errorf("原子替换配置文件失败: %w", err)
	}
	cleanup = false
	return nil
}

// ApplyPatch 将局部更新合入当前配置并执行边界归一化
func (c Config) ApplyPatch(p Patch) Config {
	next := c.Clone()
	private := c.PrivacyMode || p.PrivacyMode != nil && *p.PrivacyMode
	if p.ClaudeDir != nil {
		dir := strings.TrimSpace(*p.ClaudeDir)
		// 隐私防回写保险：绝不将脱敏占位符写回配置
		if !private && !containsRedactedPathPlaceholder(dir) {
			next.ClaudeDir = dir
			// 兼容旧版单目录配置更新：同步刷新默认 claude-default 项
			for i := range next.Agents {
				if next.Agents[i].ID == "claude-default" {
					next.Agents[i].LogDir = next.ClaudeDir
					break
				}
			}
		}
	}
	if p.Agents != nil {
		existing := make(map[string]domain.AgentSourceConfig, len(c.Agents))
		for _, agent := range c.Agents {
			existing[agent.ID] = agent
		}
		updated := make([]domain.AgentSourceConfig, 0, len(*p.Agents))
		for _, agent := range *p.Agents {
			old, known := existing[agent.ID]
			if private && known || containsRedactedPathPlaceholder(agent.Name) || containsRedactedPathPlaceholder(agent.LogDir) {
				if !known {
					continue
				}
				old.Enabled = agent.Enabled
				agent = old
			}
			updated = append(updated, agent)
		}
		next.Agents = updated
	}
	if p.WarnThreshold != nil {
		next.WarnThreshold = *p.WarnThreshold
	}
	if p.RedThreshold != nil {
		next.RedThreshold = *p.RedThreshold
	}
	if p.ModelWindowOverrides != nil && !private && !maskedModels(*p.ModelWindowOverrides) {
		next.ModelWindowOverrides = make(map[string]int, len(*p.ModelWindowOverrides))
		for k, v := range *p.ModelWindowOverrides {
			key := strings.TrimSpace(k)
			if key != "" && v > 0 {
				next.ModelWindowOverrides[key] = v
			}
		}
	}
	if p.CustomPricing != nil && !private && !maskedPricing(*p.CustomPricing) {
		next.CustomPricing = make([]domain.ModelPricingRule, len(*p.CustomPricing))
		copy(next.CustomPricing, *p.CustomPricing)
	}
	if p.Currency != nil {
		next.Currency = strings.ToUpper(strings.TrimSpace(*p.Currency))
	}
	if p.ExchangeRate != nil {
		next.ExchangeRate = *p.ExchangeRate
	}
	if change := p.QuotaChange; change != nil {
		for index, rule := range next.QuotaRules {
			if rule.ID != change.ID {
				continue
			}
			if change.Remove {
				next.QuotaRules = append(next.QuotaRules[:index], next.QuotaRules[index+1:]...)
			} else if change.Enabled != nil {
				next.QuotaRules[index].Enabled = *change.Enabled
			}
			break
		}
	} else if p.QuotaRules != nil && (private || maskedQuota(*p.QuotaRules)) {
		enabled := make(map[string]bool, len(*p.QuotaRules))
		for _, rule := range *p.QuotaRules {
			enabled[rule.ID] = rule.Enabled
		}
		for index, rule := range next.QuotaRules {
			if value, ok := enabled[rule.ID]; ok {
				next.QuotaRules[index].Enabled = value
			}
		}
	} else if p.QuotaRules != nil {
		// 保留既有规则已加密落盘的凭据，除非显式清除或传入新密文
		existingSecrets := make(map[string]QuotaRuleRecord, len(c.QuotaRules))
		for _, r := range c.QuotaRules {
			if r.ID != "" && r.EncryptedSecret != "" {
				existingSecrets[r.ID] = r
			}
		}
		updated := make([]QuotaRuleRecord, 0, len(*p.QuotaRules))
		for _, rp := range *p.QuotaRules {
			enc := rp.EncryptedSecret
			if rp.ClearSecret {
				enc = ""
			} else if enc == "" {
				old := existingSecrets[rp.ID]
				if old.Endpoint == rp.Endpoint && old.Kind == rp.Kind && old.AuthHeader == rp.AuthHeader && old.SecretEnv == rp.SecretEnv && old.Name == rp.Name {
					enc = old.EncryptedSecret
				}
			}
			updated = append(updated, QuotaRuleRecord{
				ID:              rp.ID,
				Name:            rp.Name,
				Enabled:         rp.Enabled,
				Scope:           rp.Scope,
				Kind:            rp.Kind,
				Endpoint:        rp.Endpoint,
				AuthHeader:      rp.AuthHeader,
				SecretEnv:       rp.SecretEnv,
				EncryptedSecret: enc,
				UsedPath:        rp.UsedPath,
				LimitPath:       rp.LimitPath,
				RemainingPath:   rp.RemainingPath,
				ResetAtPath:     rp.ResetAtPath,
				BudgetPeriod:    rp.BudgetPeriod,
				BudgetMetric:    rp.BudgetMetric,
				BudgetLimit:     rp.BudgetLimit,
				WarnThreshold:   rp.WarnThreshold,
				RedThreshold:    rp.RedThreshold,
			})
		}
		next.QuotaRules = updated
	}
	if p.QuotaAutoPollEnabled != nil {
		next.QuotaAutoPollEnabled = *p.QuotaAutoPollEnabled
	}
	if p.QuotaPollIntervalSec != nil {
		next.QuotaPollIntervalSec = *p.QuotaPollIntervalSec
	}
	if p.WebDAVSync != nil && !private && !maskedWebDAVSync(*p.WebDAVSync) {
		ws := *p.WebDAVSync
		endpoint := strings.TrimSpace(ws.Endpoint)
		remotePath := strings.TrimSpace(ws.RemotePath)
		username := strings.TrimSpace(ws.Username)
		secretEnv := strings.TrimSpace(ws.SecretEnv)
		enc := strings.TrimSpace(ws.EncryptedPassword)
		if ws.ClearPassword || endpoint == "" || secretEnv != "" {
			enc = ""
		} else if enc == "" {
			// 仅当端点、用户名与认证方式未变更时沿用既有 DPAPI 密文，防止凭据被带入新目标
			if c.WebDAVSync.Endpoint == endpoint && c.WebDAVSync.Username == username && c.WebDAVSync.SecretEnv == "" {
				enc = c.WebDAVSync.EncryptedPassword
			}
		}
		updatedSync := WebDAVSyncConfig{
			Endpoint:          endpoint,
			RemotePath:        remotePath,
			Username:          username,
			SecretEnv:         secretEnv,
			EncryptedPassword: enc,
		}
		if endpoint != "" && c.WebDAVSync.Endpoint == endpoint && c.WebDAVSync.RemotePath == remotePath {
			updatedSync.LastETag = c.WebDAVSync.LastETag
			updatedSync.LastSyncAtMs = c.WebDAVSync.LastSyncAtMs
			updatedSync.LastSyncAction = c.WebDAVSync.LastSyncAction
		}
		next.WebDAVSync = updatedSync
	}
	if p.Theme != nil {
		next.Theme = strings.ToLower(strings.TrimSpace(*p.Theme))
	}
	if p.BackdropMode != nil {
		next.BackdropMode = strings.ToLower(strings.TrimSpace(*p.BackdropMode))
	}
	if p.AlwaysOnTop != nil {
		next.AlwaysOnTop = *p.AlwaysOnTop
	}
	if p.DND != nil {
		next.DND = *p.DND
	}
	if p.PrivacyMode != nil {
		next.PrivacyMode = *p.PrivacyMode
	}
	if p.HideCost != nil {
		next.HideCost = *p.HideCost
	}
	if p.Collapsed != nil {
		next.Collapsed = *p.Collapsed
	}
	if p.DockEdge != nil {
		next.Placement = nil
		next.DockEdge = strings.ToLower(strings.TrimSpace(*p.DockEdge))
	}
	if p.VerticalOffset != nil {
		next.Placement = nil
		next.VerticalOffset = *p.VerticalOffset
	}
	if p.Hotkey != nil {
		next.Hotkey = strings.TrimSpace(*p.Hotkey)
	}
	if p.AutoStart != nil {
		next.AutoStart = *p.AutoStart
	}
	if p.MockMode != nil {
		next.MockMode = *p.MockMode
	}
	next.Normalize()
	return next
}

// Clone 深拷贝配置对象，避免外部共享 map 或 slice 引发竞态
func (c Config) Clone() Config {
	cloned := c
	cloned.Subscriptions = append([]SubscriptionRecord(nil), c.Subscriptions...)
	for i, sub := range cloned.Subscriptions {
		cloned.Subscriptions[i].Pools = append([]domain.QuotaItemView(nil), sub.Pools...)
	}
	if c.Placement != nil {
		pos := *c.Placement
		cloned.Placement = &pos
	}
	cloned.ModelWindowOverrides = make(map[string]int, len(c.ModelWindowOverrides))
	maps.Copy(cloned.ModelWindowOverrides, c.ModelWindowOverrides)
	cloned.SessionAliases = make(map[string]string, len(c.SessionAliases))
	maps.Copy(cloned.SessionAliases, c.SessionAliases)
	cloned.HiddenSessions = make(map[string]HiddenSessionRecord, len(c.HiddenSessions))
	maps.Copy(cloned.HiddenSessions, c.HiddenSessions)
	if c.Agents != nil {
		cloned.Agents = make([]domain.AgentSourceConfig, len(c.Agents))
		copy(cloned.Agents, c.Agents)
	}
	if c.CustomPricing != nil {
		cloned.CustomPricing = make([]domain.ModelPricingRule, len(c.CustomPricing))
		copy(cloned.CustomPricing, c.CustomPricing)
	}
	if c.QuotaRules != nil {
		cloned.QuotaRules = make([]QuotaRuleRecord, len(c.QuotaRules))
		copy(cloned.QuotaRules, c.QuotaRules)
	}
	return cloned
}

// NormalizeSessionAlias 对自定义会话显示名执行空白裁剪、换行折叠与 64 runes 截断
func NormalizeSessionAlias(raw string) string {
	s := strings.NewReplacer("\r\n", " ", "\r", " ", "\n", " ").Replace(raw)
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	runes := []rune(s)
	if len(runes) > MaxSessionAliasRunes {
		s = strings.TrimSpace(string(runes[:MaxSessionAliasRunes]))
	}
	return s
}

func containsRedactedPathPlaceholder(p string) bool {
	if p == "" {
		return false
	}
	upper := strings.ToUpper(p)
	return strings.HasPrefix(p, "规则 · ") || strings.HasPrefix(p, "数据源 · ") || strings.Contains(upper, "[REDACTED]") || strings.Contains(upper, "<USER_HOME>") || strings.Contains(upper, "<USER>")
}

// Normalize 校验并修正所有配置边界字段，确保内部包消费合法配置
func (c *Config) Normalize() {
	c.normalizeSubscriptions()
	if p := c.Placement; p != nil && (p.X < 0 || p.X > 1 || p.Y < 0 || p.Y > 1 || p.MonitorX < -1<<31 || p.MonitorX >= 1<<31 || p.MonitorY < -1<<31 || p.MonitorY >= 1<<31) {
		c.Placement = nil
	}
	home, _ := os.UserHomeDir()
	if c.ClaudeDir == "" && home != "" {
		c.ClaudeDir = filepath.Join(home, ".claude")
	}

	// 兼容直接修改旧字段 ClaudeDir 后落盘的调用方：同步更新默认 claude-default 项的目录
	defaultClaudeDir := ""
	if home != "" {
		defaultClaudeDir = filepath.Join(home, ".claude")
	}
	if len(c.Agents) == 1 && c.Agents[0].ID == "claude-default" && c.ClaudeDir != "" &&
		c.Agents[0].LogDir == defaultClaudeDir && c.ClaudeDir != defaultClaudeDir {
		c.Agents[0].LogDir = c.ClaudeDir
	}

	// 兼容旧配置：未显式配置 agents 字段（nil）时自动迁入默认 Claude Code 项
	if c.Agents == nil {
		if c.ClaudeDir != "" {
			c.Agents = []domain.AgentSourceConfig{
				{
					ID:      "claude-default",
					Name:    "Claude Code",
					Kind:    AgentKindClaude,
					LogDir:  c.ClaudeDir,
					Enabled: true,
				},
			}
		} else {
			c.Agents = []domain.AgentSourceConfig{}
		}
	} else {
		seenIDs := make(map[string]struct{}, len(c.Agents))
		normalized := make([]domain.AgentSourceConfig, 0, len(c.Agents))
		for idx, a := range c.Agents {
			kind := strings.ToLower(strings.TrimSpace(a.Kind))
			if kind == "" {
				kind = AgentKindClaude
			}
			desc, ok := registry.Get(kind)
			if !ok || !desc.Supported {
				continue
			}
			logDir := strings.TrimSpace(a.LogDir)
			if logDir == "" && home != "" {
				roots := desc.CandidateRoots(registry.CandidateEnv{HomeDir: home, AppData: os.Getenv("APPDATA"), Getenv: os.Getenv})
				for _, root := range roots {
					if root.Priority <= 1 {
						logDir = root.Path
						break
					}
				}
			}
			if logDir == "" {
				continue
			}
			name := strings.TrimSpace(a.Name)
			if name == "" {
				name = desc.DisplayName
			}
			id := strings.TrimSpace(a.ID)
			if id == "" {
				id = fmt.Sprintf("%s-%d", kind, idx+1)
			}
			for {
				if _, dup := seenIDs[id]; !dup {
					break
				}
				id = fmt.Sprintf("%s-%d", id, idx+1)
			}
			seenIDs[id] = struct{}{}
			normalized = append(normalized, domain.AgentSourceConfig{
				ID:      id,
				Name:    name,
				Kind:    kind,
				LogDir:  logDir,
				Enabled: a.Enabled,
			})
		}
		c.Agents = normalized
	}

	if c.WarnThreshold <= 0.05 || c.WarnThreshold >= 0.95 {
		c.WarnThreshold = 0.65
	}
	if c.RedThreshold <= c.WarnThreshold || c.RedThreshold > 0.99 {
		if c.WarnThreshold+0.15 <= 0.95 {
			c.RedThreshold = c.WarnThreshold + 0.15
		} else {
			c.WarnThreshold = 0.65
			c.RedThreshold = 0.80
		}
	}
	if c.ModelWindowOverrides == nil {
		c.ModelWindowOverrides = map[string]int{}
	}
	cleaned := make(map[string]int, len(c.ModelWindowOverrides))
	for k, v := range c.ModelWindowOverrides {
		key := strings.TrimSpace(k)
		if key != "" && v > 0 {
			cleaned[key] = v
		}
	}
	c.ModelWindowOverrides = cleaned

	// 归一化自定义模型单价表：剔除空模式项与负值
	if c.CustomPricing == nil {
		c.CustomPricing = []domain.ModelPricingRule{}
	} else {
		validPricing := make([]domain.ModelPricingRule, 0, len(c.CustomPricing))
		for _, r := range c.CustomPricing {
			pat := strings.TrimSpace(r.Pattern)
			if pat == "" {
				continue
			}
			if r.InputPerMTok < 0 {
				r.InputPerMTok = 0
			}
			if r.CacheWritePerMTok < 0 {
				r.CacheWritePerMTok = 0
			}
			if r.CacheReadPerMTok < 0 {
				r.CacheReadPerMTok = 0
			}
			if r.OutputPerMTok < 0 {
				r.OutputPerMTok = 0
			}
			r.Pattern = pat
			validPricing = append(validPricing, r)
		}
		c.CustomPricing = validPricing
	}

	c.Currency = strings.ToUpper(strings.TrimSpace(c.Currency))
	if c.Currency != CurrencyUSD && c.Currency != CurrencyCNY {
		c.Currency = CurrencyUSD
	}
	if c.ExchangeRate <= 0 || c.ExchangeRate > 1000 {
		c.ExchangeRate = DefaultExchangeRate
	}
	if c.QuotaPollIntervalSec < 30 {
		c.QuotaPollIntervalSec = DefaultQuotaPollIntervalSec
	}
	c.QuotaPollIntervalSec = min(c.QuotaPollIntervalSec, 86400)

	// 归一化额度/预算规则列表
	if c.QuotaRules == nil {
		c.QuotaRules = []QuotaRuleRecord{}
	} else {
		seenRuleIDs := make(map[string]struct{}, len(c.QuotaRules))
		normRules := make([]QuotaRuleRecord, 0, len(c.QuotaRules))
		for idx, r := range c.QuotaRules {
			kind := strings.ToLower(strings.TrimSpace(r.Kind))
			switch kind {
			case QuotaKindNewAPI, QuotaKindOpenRouter, QuotaKindCustomHTTP, QuotaKindLocalBudget:
			default:
				kind = QuotaKindLocalBudget
			}
			id := strings.TrimSpace(r.ID)
			if id == "" {
				id = fmt.Sprintf("quota-%d", idx+1)
			}
			for {
				if _, dup := seenRuleIDs[id]; !dup {
					break
				}
				id = fmt.Sprintf("%s-%d", id, idx+1)
			}
			seenRuleIDs[id] = struct{}{}

			name := strings.TrimSpace(r.Name)
			if name == "" {
				switch kind {
				case QuotaKindNewAPI:
					name = "New-API 额度"
				case QuotaKindOpenRouter:
					name = "OpenRouter 额度"
				case QuotaKindCustomHTTP:
					name = "自定义 HTTP 额度"
				default:
					name = "本地预算上限"
				}
			}
			scope := strings.TrimSpace(r.Scope)
			if scope == "" {
				scope = QuotaScopeGlobal
			}
			period := strings.ToLower(strings.TrimSpace(r.BudgetPeriod))
			if period != BudgetPeriodDaily && period != BudgetPeriodMonthly {
				period = BudgetPeriodDaily
			}
			metric := strings.ToLower(strings.TrimSpace(r.BudgetMetric))
			if metric != BudgetMetricCostUSD && metric != BudgetMetricTokens {
				metric = BudgetMetricCostUSD
			}
			warn := r.WarnThreshold
			red := r.RedThreshold
			if warn <= 0.05 || warn >= 0.99 {
				warn = 0.80
			}
			if red <= warn || red > 1.0 {
				red = 0.95
				if red <= warn {
					warn = 0.80
				}
			}
			authHeader := strings.TrimSpace(r.AuthHeader)
			if authHeader == "" && kind != QuotaKindLocalBudget {
				authHeader = "Authorization"
			}
			endpoint := strings.TrimSpace(r.Endpoint)
			if endpoint == "" && kind == QuotaKindOpenRouter {
				endpoint = "https://openrouter.ai/api/v1/key"
			}
			limit := r.BudgetLimit
			if limit < 0 {
				limit = 0
			}
			normRules = append(normRules, QuotaRuleRecord{
				ID:              id,
				Name:            name,
				Enabled:         r.Enabled,
				Scope:           scope,
				Kind:            kind,
				Endpoint:        endpoint,
				AuthHeader:      authHeader,
				RepairReason:    r.RepairReason,
				SecretEnv:       r.SecretEnv,
				EncryptedSecret: strings.TrimSpace(r.EncryptedSecret),
				UsedPath:        strings.TrimSpace(r.UsedPath),
				LimitPath:       strings.TrimSpace(r.LimitPath),
				RemainingPath:   strings.TrimSpace(r.RemainingPath),
				ResetAtPath:     strings.TrimSpace(r.ResetAtPath),
				BudgetPeriod:    period,
				BudgetMetric:    metric,
				BudgetLimit:     limit,
				WarnThreshold:   warn,
				RedThreshold:    red,
			})
		}
		c.QuotaRules = normRules
	}

	if c.Theme != ThemeLight {
		c.Theme = ThemeDark
	}
	if c.BackdropMode != BackdropSolid && c.BackdropMode != BackdropAcrylic && c.BackdropMode != BackdropGlass {
		c.BackdropMode = BackdropAcrylic
	}
	if c.DockEdge != DockLeft && c.DockEdge != DockRight {
		c.DockEdge = DockRight
	}
	if c.Hotkey == "" {
		c.Hotkey = DefaultHotkey
	}

	// 归一化自定义会话显示名：裁剪空白、折叠换行、截断 64 runes、移除空条目，超限确定性裁剪
	normAliases := make(map[string]string, len(c.SessionAliases))
	for k, v := range c.SessionAliases {
		sid := strings.TrimSpace(k)
		alias := NormalizeSessionAlias(v)
		if sid != "" && alias != "" {
			normAliases[sid] = alias
		}
	}
	if len(normAliases) > MaxSessionAliases {
		keys := make([]string, 0, len(normAliases))
		for k := range normAliases {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		trimmed := make(map[string]string, MaxSessionAliases)
		for _, k := range keys[:MaxSessionAliases] {
			trimmed[k] = normAliases[k]
		}
		normAliases = trimmed
	}
	c.SessionAliases = normAliases

	// 归一化已隐藏会话记录：过滤空键与零时间戳，超出上限时优先淘汰 HiddenAtMs 最早者
	normHidden := make(map[string]HiddenSessionRecord, len(c.HiddenSessions))
	for k, rec := range c.HiddenSessions {
		sid := strings.TrimSpace(k)
		if sid == "" || rec.HiddenAtMs <= 0 {
			continue
		}
		normHidden[sid] = HiddenSessionRecord{
			HiddenAtMs: rec.HiddenAtMs,
			Name:       strings.TrimSpace(rec.Name),
			Source:     strings.TrimSpace(rec.Source),
		}
	}
	if len(normHidden) > MaxHiddenSessions {
		type hiddenEntry struct {
			id  string
			rec HiddenSessionRecord
		}
		list := make([]hiddenEntry, 0, len(normHidden))
		for id, rec := range normHidden {
			list = append(list, hiddenEntry{id: id, rec: rec})
		}
		sort.Slice(list, func(i, j int) bool {
			if list[i].rec.HiddenAtMs != list[j].rec.HiddenAtMs {
				return list[i].rec.HiddenAtMs > list[j].rec.HiddenAtMs
			}
			return list[i].id < list[j].id
		})
		trimmed := make(map[string]HiddenSessionRecord, MaxHiddenSessions)
		for _, item := range list[:MaxHiddenSessions] {
			trimmed[item.id] = item.rec
		}
		normHidden = trimmed
	}
	c.HiddenSessions = normHidden

	// 归一化通用 WebDAV 配置同步字段，环境变量与 DPAPI 密文互斥
	c.WebDAVSync.Endpoint = strings.TrimSpace(c.WebDAVSync.Endpoint)
	c.WebDAVSync.RemotePath = strings.TrimSpace(c.WebDAVSync.RemotePath)
	c.WebDAVSync.Username = strings.TrimSpace(c.WebDAVSync.Username)
	c.WebDAVSync.SecretEnv = strings.TrimSpace(c.WebDAVSync.SecretEnv)
	c.WebDAVSync.EncryptedPassword = strings.TrimSpace(c.WebDAVSync.EncryptedPassword)
	c.WebDAVSync.LastETag = strings.TrimSpace(c.WebDAVSync.LastETag)
	if c.WebDAVSync.SecretEnv != "" || c.WebDAVSync.Endpoint == "" {
		c.WebDAVSync.EncryptedPassword = ""
	}
	if c.WebDAVSync.LastSyncAtMs < 0 {
		c.WebDAVSync.LastSyncAtMs = 0
	}
	if c.WebDAVSync.LastSyncAction != "push" && c.WebDAVSync.LastSyncAction != "pull" {
		c.WebDAVSync.LastSyncAction = ""
	}
}

// ToSummary 转换为推送给前端的只读配置摘要（严禁回传任何明文或密文凭据）
func (c Config) ToSummary() domain.ConfigSummary {
	overrides := make(map[string]int, len(c.ModelWindowOverrides))
	maps.Copy(overrides, c.ModelWindowOverrides)
	agents := make([]domain.AgentSourceConfig, len(c.Agents))
	copy(agents, c.Agents)
	pricing := make([]domain.ModelPricingRule, len(c.CustomPricing))
	copy(pricing, c.CustomPricing)
	hiddenViews := make([]domain.HiddenSessionView, 0, len(c.HiddenSessions))
	for sid, rec := range c.HiddenSessions {
		hiddenViews = append(hiddenViews, domain.HiddenSessionView{
			SessionID:  sid,
			Name:       rec.Name,
			Source:     rec.Source,
			HiddenAtMs: rec.HiddenAtMs,
		})
	}
	sort.Slice(hiddenViews, func(i, j int) bool {
		if hiddenViews[i].HiddenAtMs != hiddenViews[j].HiddenAtMs {
			return hiddenViews[i].HiddenAtMs > hiddenViews[j].HiddenAtMs
		}
		return hiddenViews[i].SessionID < hiddenViews[j].SessionID
	})
	quotaSummaries := make([]domain.QuotaRuleSummary, 0, len(c.QuotaRules))
	for _, r := range c.QuotaRules {
		quotaSummaries = append(quotaSummaries, domain.QuotaRuleSummary{
			ID:            r.ID,
			Name:          r.Name,
			Enabled:       r.Enabled,
			Scope:         r.Scope,
			Kind:          r.Kind,
			Endpoint:      r.Endpoint,
			AuthHeader:    r.AuthHeader,
			SecretEnv:     r.SecretEnv,
			RepairReason:  r.RepairReason,
			HasSecret:     r.EncryptedSecret != "",
			UsedPath:      r.UsedPath,
			LimitPath:     r.LimitPath,
			RemainingPath: r.RemainingPath,
			ResetAtPath:   r.ResetAtPath,
			BudgetPeriod:  r.BudgetPeriod,
			BudgetMetric:  r.BudgetMetric,
			BudgetLimit:   r.BudgetLimit,
			WarnThreshold: r.WarnThreshold,
			RedThreshold:  r.RedThreshold,
		})
	}
	accounts := make([]domain.SubscriptionAccount, 0, len(c.Subscriptions))
	for _, sub := range c.Subscriptions {
		account := sub.SubscriptionAccount
		account.Linked = sub.Fingerprint != ""
		account.Plan = sub.CurrentPlan
		accounts = append(accounts, account)
	}
	return domain.ConfigSummary{
		Subscriptions:        accounts,
		Agents:               agents,
		HiddenSessions:       hiddenViews,
		WarnThreshold:        c.WarnThreshold,
		RedThreshold:         c.RedThreshold,
		ModelWindowOverrides: overrides,
		CustomPricing:        pricing,
		Currency:             c.Currency,
		ExchangeRate:         c.ExchangeRate,
		QuotaRules:           quotaSummaries,
		QuotaAutoPollEnabled: c.QuotaAutoPollEnabled,
		QuotaPollIntervalSec: c.QuotaPollIntervalSec,
		WebDAVSync: domain.WebDAVSyncSummary{
			Endpoint:       c.WebDAVSync.Endpoint,
			RemotePath:     c.WebDAVSync.RemotePath,
			Username:       c.WebDAVSync.Username,
			SecretEnv:      c.WebDAVSync.SecretEnv,
			HasPassword:    c.WebDAVSync.EncryptedPassword != "",
			LastSyncAtMs:   c.WebDAVSync.LastSyncAtMs,
			LastSyncAction: c.WebDAVSync.LastSyncAction,
		},
		BackdropMode:   c.BackdropMode,
		Theme:          c.Theme,
		AlwaysOnTop:    c.AlwaysOnTop,
		DND:            c.DND,
		PrivacyMode:    c.PrivacyMode,
		HideCost:       c.HideCost,
		Collapsed:      c.Collapsed,
		DockEdge:       c.DockEdge,
		Hotkey:         c.Hotkey,
		AutoStartState: c.AutoStartState,
		AutoStart:      c.AutoStart,
		MockMode:       c.MockMode,
	}
}

func backupCorruptFile(path string) error {
	backupPath := fmt.Sprintf("%s.corrupt.%d.bak", path, time.Now().UnixNano())
	return os.Rename(path, backupPath)
}
func (c Config) BridgeSummary() domain.ConfigSummary {
	summary := c.ToSummary()
	if c.PrivacyMode {
		return domain.RedactConfig(summary)
	}
	return summary
}
func maskedModels(models map[string]int) bool {
	for key := range models {
		if containsRedactedPathPlaceholder(key) {
			return true
		}
	}
	return false
}

func maskedPricing(prices []domain.ModelPricingRule) bool {
	for _, price := range prices {
		if containsRedactedPathPlaceholder(price.Pattern) {
			return true
		}
	}
	return false
}

func maskedQuota(rules []QuotaRulePatch) bool {
	for _, rule := range rules {
		for _, field := range []string{rule.ID, rule.Name, rule.Scope, rule.Endpoint, rule.AuthHeader, rule.SecretEnv, rule.UsedPath, rule.LimitPath, rule.RemainingPath, rule.ResetAtPath} {
			if containsRedactedPathPlaceholder(field) {
				return true
			}
		}
	}
	return false
}

func maskedWebDAVSync(ws WebDAVSyncPatch) bool {
	for _, field := range []string{ws.Endpoint, ws.RemotePath, ws.Username, ws.SecretEnv} {
		if containsRedactedPathPlaceholder(field) {
			return true
		}
	}
	return false
}
