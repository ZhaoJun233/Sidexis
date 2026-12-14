// Package configsync 提供 Sidexis 非敏感偏好配置的白名单脱敏导出/合并，以及通用标准 WebDAV 同步契约。
// 本包严格排除所有 API 凭据、DPAPI 密文、订阅登录摘要、本地绝对路径与会话别名。
package configsync

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/ZhaoJun233/sidexis/internal/config"
	"github.com/ZhaoJun233/sidexis/internal/domain"
)

const (
	// BundleVersion 表示当前非敏感配置同步包格式版本
	BundleVersion = 1
	// MaxBundleBytes 限制单个配置同步包的最大合法体积（256 KiB）
	MaxBundleBytes = 256 * 1024
)

var (
	reWinAbsPath = regexp.MustCompile(`(?i)(?:^|[\s"'` + "`" + `])[a-z]:[\\/]`)
	reUNCPath    = regexp.MustCompile(`^\\\\[^\\]+\\`)
)

// QuotaRuleTemplate 表示剥离了全部本地凭据（EncryptedSecret / SecretEnv）的额度规则非凭据模板
type QuotaRuleTemplate struct {
	ID            string  `json:"id"`
	Name          string  `json:"name"`
	Enabled       bool    `json:"enabled"`
	Scope         string  `json:"scope"`
	Kind          string  `json:"kind"`
	Endpoint      string  `json:"endpoint,omitempty"`
	AuthHeader    string  `json:"authHeader,omitempty"`
	UsedPath      string  `json:"usedPath,omitempty"`
	LimitPath     string  `json:"limitPath,omitempty"`
	RemainingPath string  `json:"remainingPath,omitempty"`
	ResetAtPath   string  `json:"resetAtPath,omitempty"`
	BudgetPeriod  string  `json:"budgetPeriod,omitempty"`
	BudgetMetric  string  `json:"budgetMetric,omitempty"`
	BudgetLimit   float64 `json:"budgetLimit,omitempty"`
	WarnThreshold float64 `json:"warnThreshold"`
	RedThreshold  float64 `json:"redThreshold"`
}

// SafeConfigBundle 是严格按白名单导出的非敏感偏好配置同步包，结构级排除一切凭据与本机路径
type SafeConfigBundle struct {
	Version              int                       `json:"version"`
	ExportedAt           string                    `json:"exportedAt"`
	WarnThreshold        float64                   `json:"warnThreshold"`
	RedThreshold         float64                   `json:"redThreshold"`
	ModelWindowOverrides map[string]int            `json:"modelWindowOverrides,omitempty"`
	CustomPricing        []domain.ModelPricingRule `json:"customPricing,omitempty"`
	Currency             string                    `json:"currency"`
	ExchangeRate         float64                   `json:"exchangeRate"`
	QuotaTemplates       []QuotaRuleTemplate       `json:"quotaTemplates,omitempty"`
	QuotaPollIntervalSec int                       `json:"quotaPollIntervalSec"`
	BackdropMode         string                    `json:"backdropMode"`
	Theme                string                    `json:"theme"`
	AlwaysOnTop          bool                      `json:"alwaysOnTop"`
	DND                  bool                      `json:"dnd"`
	PrivacyMode          bool                      `json:"privacyMode"`
	HideCost             bool                      `json:"hideCost"`
	DockEdge             string                    `json:"dockEdge"`
	Hotkey               string                    `json:"hotkey"`
}

// ExportSummary 记录导出脱敏过程中的安全剥离统计，便于调用方向用户说明差异
type ExportSummary struct {
	StrippedSecrets    int `json:"strippedSecrets"`
	SkippedUnsafeItems int `json:"skippedUnsafeItems"`
}

// ExportSafeBundle 从本地配置按白名单导出非敏感同步包，自动剥离凭据并跳过含本机路径或密钥特征的条目
func ExportSafeBundle(cfg config.Config, now time.Time) (SafeConfigBundle, ExportSummary, error) {
	norm := cfg.Clone()
	norm.Normalize()
	if now.IsZero() {
		now = time.Now().UTC()
	}

	var summary ExportSummary
	bundle := SafeConfigBundle{
		Version:              BundleVersion,
		ExportedAt:           now.UTC().Format(time.RFC3339),
		WarnThreshold:        norm.WarnThreshold,
		RedThreshold:         norm.RedThreshold,
		Currency:             norm.Currency,
		ExchangeRate:         norm.ExchangeRate,
		QuotaPollIntervalSec: norm.QuotaPollIntervalSec,
		BackdropMode:         norm.BackdropMode,
		Theme:                norm.Theme,
		AlwaysOnTop:          norm.AlwaysOnTop,
		DND:                  norm.DND,
		PrivacyMode:          norm.PrivacyMode,
		HideCost:             norm.HideCost,
		DockEdge:             norm.DockEdge,
		Hotkey:               norm.Hotkey,
	}

	// 1. 导出模型窗口覆盖，过滤疑似路径或敏感文本键
	if len(norm.ModelWindowOverrides) > 0 {
		overrides := make(map[string]int, len(norm.ModelWindowOverrides))
		for k, v := range norm.ModelWindowOverrides {
			if v <= 0 || containsSensitiveText(k) {
				summary.SkippedUnsafeItems++
				continue
			}
			overrides[k] = v
		}
		if len(overrides) > 0 {
			bundle.ModelWindowOverrides = overrides
		}
	}

	// 2. 导出自定义模型单价规则
	for _, rule := range norm.CustomPricing {
		if containsSensitiveText(rule.Pattern) {
			summary.SkippedUnsafeItems++
			continue
		}
		bundle.CustomPricing = append(bundle.CustomPricing, rule)
	}

	// 3. 导出外部额度与本地预算的非凭据模板（强制剥离 EncryptedSecret / SecretEnv）
	for _, r := range norm.QuotaRules {
		if r.EncryptedSecret != "" || r.SecretEnv != "" {
			summary.StrippedSecrets++
		}
		tpl := QuotaRuleTemplate{
			ID:            r.ID,
			Name:          r.Name,
			Enabled:       r.Enabled,
			Scope:         r.Scope,
			Kind:          r.Kind,
			Endpoint:      r.Endpoint,
			AuthHeader:    r.AuthHeader,
			UsedPath:      r.UsedPath,
			LimitPath:     r.LimitPath,
			RemainingPath: r.RemainingPath,
			ResetAtPath:   r.ResetAtPath,
			BudgetPeriod:  r.BudgetPeriod,
			BudgetMetric:  r.BudgetMetric,
			BudgetLimit:   r.BudgetLimit,
			WarnThreshold: r.WarnThreshold,
			RedThreshold:  r.RedThreshold,
		}
		if err := validateQuotaTemplate(tpl); err != nil {
			summary.SkippedUnsafeItems++
			continue
		}
		bundle.QuotaTemplates = append(bundle.QuotaTemplates, tpl)
	}

	if err := ValidateBundle(bundle); err != nil {
		return SafeConfigBundle{}, summary, err
	}
	return bundle, summary, nil
}

// ValidateBundle 对同步包执行强类型与敏感内容零残留二次守卫
func ValidateBundle(b SafeConfigBundle) error {
	if b.Version != BundleVersion {
		return fmt.Errorf("不支持的配置同步包版本: %d", b.Version)
	}
	if b.ExportedAt != "" {
		if _, err := time.Parse(time.RFC3339, b.ExportedAt); err != nil {
			return errors.New("exportedAt 不是合法 RFC3339 时间")
		}
	}
	for _, text := range []string{b.Currency, b.BackdropMode, b.Theme, b.DockEdge, b.Hotkey} {
		if containsSensitiveText(text) {
			return errors.New("配置同步包偏好字段包含敏感文本或本机路径")
		}
	}
	for k, v := range b.ModelWindowOverrides {
		if strings.TrimSpace(k) == "" || v <= 0 || containsSensitiveText(k) {
			return errors.New("modelWindowOverrides 包含非法或敏感条目")
		}
	}
	for _, p := range b.CustomPricing {
		if strings.TrimSpace(p.Pattern) == "" || containsSensitiveText(p.Pattern) {
			return errors.New("customPricing 包含非法或敏感模式")
		}
		if p.InputPerMTok < 0 || p.CacheWritePerMTok < 0 || p.CacheReadPerMTok < 0 || p.OutputPerMTok < 0 {
			return errors.New("customPricing 单价不能为负数")
		}
	}
	seenIDs := make(map[string]struct{}, len(b.QuotaTemplates))
	for _, tpl := range b.QuotaTemplates {
		if err := validateQuotaTemplate(tpl); err != nil {
			return err
		}
		if _, dup := seenIDs[tpl.ID]; dup {
			return fmt.Errorf("quotaTemplates 存在重复规则 ID: %s", tpl.ID)
		}
		seenIDs[tpl.ID] = struct{}{}
	}
	return nil
}

// MarshalSafeBundle 校验并序列化同步包，同时再次断言序列化产物不含明文密钥或用户路径特征
func MarshalSafeBundle(b SafeConfigBundle) ([]byte, error) {
	if err := ValidateBundle(b); err != nil {
		return nil, err
	}
	data, err := json.MarshalIndent(b, "", "  ")
	if err != nil {
		return nil, err
	}
	data = append(data, '\n')
	if len(data) > MaxBundleBytes {
		return nil, errors.New("配置同步包超过 256 KiB 安全上限")
	}
	if domain.RedactText(string(data)) != string(data) {
		return nil, errors.New("安全守卫拦截：序列化产物命中敏感脱敏规则")
	}
	return data, nil
}

// ParseSafeBundle 严格反序列化远端同步包（拒绝未知字段、超限体积与敏感内容）
func ParseSafeBundle(raw []byte) (SafeConfigBundle, error) {
	if len(raw) == 0 || len(raw) > MaxBundleBytes {
		return SafeConfigBundle{}, errors.New("配置同步包为空或超过 256 KiB 安全上限")
	}
	var b SafeConfigBundle
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&b); err != nil {
		return SafeConfigBundle{}, fmt.Errorf("解析配置同步包失败: %w", err)
	}
	if err := dec.Decode(new(any)); err != io.EOF {
		return SafeConfigBundle{}, errors.New("配置同步包包含多余 JSON 内容")
	}
	if err := ValidateBundle(b); err != nil {
		return SafeConfigBundle{}, err
	}
	return b, nil
}

// ApplySafeBundle 将脱敏同步包安全合并入本地配置，严格保留本机路径、订阅账号、会话别名与本地 DPAPI 密文
func ApplySafeBundle(base config.Config, b SafeConfigBundle) (config.Config, error) {
	if err := ValidateBundle(b); err != nil {
		return config.Config{}, err
	}
	next := base.Clone()
	next.WarnThreshold = b.WarnThreshold
	next.RedThreshold = b.RedThreshold
	next.Currency = b.Currency
	next.ExchangeRate = b.ExchangeRate
	next.QuotaPollIntervalSec = b.QuotaPollIntervalSec
	next.BackdropMode = b.BackdropMode
	next.Theme = b.Theme
	next.AlwaysOnTop = b.AlwaysOnTop
	next.DND = b.DND
	next.PrivacyMode = b.PrivacyMode
	next.HideCost = b.HideCost
	next.DockEdge = b.DockEdge
	if strings.TrimSpace(b.Hotkey) != "" {
		next.Hotkey = b.Hotkey
	}

	next.ModelWindowOverrides = make(map[string]int, len(b.ModelWindowOverrides))
	for k, v := range b.ModelWindowOverrides {
		next.ModelWindowOverrides[k] = v
	}
	next.CustomPricing = append([]domain.ModelPricingRule(nil), b.CustomPricing...)

	// 合并额度规则模板时按 ID 原样保留本机已加密凭据与环境变量名，且不删除本机独有规则
	localByID := make(map[string]config.QuotaRuleRecord, len(base.QuotaRules))
	for _, r := range base.QuotaRules {
		localByID[r.ID] = r
	}
	mergedRules := make([]config.QuotaRuleRecord, 0, len(b.QuotaTemplates)+len(base.QuotaRules))
	consumed := make(map[string]struct{}, len(b.QuotaTemplates))
	for _, tpl := range b.QuotaTemplates {
		rec := config.QuotaRuleRecord{
			ID:            tpl.ID,
			Name:          tpl.Name,
			Enabled:       tpl.Enabled,
			Scope:         tpl.Scope,
			Kind:          tpl.Kind,
			Endpoint:      tpl.Endpoint,
			AuthHeader:    tpl.AuthHeader,
			UsedPath:      tpl.UsedPath,
			LimitPath:     tpl.LimitPath,
			RemainingPath: tpl.RemainingPath,
			ResetAtPath:   tpl.ResetAtPath,
			BudgetPeriod:  tpl.BudgetPeriod,
			BudgetMetric:  tpl.BudgetMetric,
			BudgetLimit:   tpl.BudgetLimit,
			WarnThreshold: tpl.WarnThreshold,
			RedThreshold:  tpl.RedThreshold,
		}
		if local, ok := localByID[tpl.ID]; ok && sameQuotaCredentialTarget(local, tpl) {
			rec.EncryptedSecret = local.EncryptedSecret
			rec.SecretEnv = local.SecretEnv
		}
		consumed[tpl.ID] = struct{}{}
		mergedRules = append(mergedRules, rec)
	}
	for _, local := range base.QuotaRules {
		if _, ok := consumed[local.ID]; !ok {
			mergedRules = append(mergedRules, local)
		}
	}
	next.QuotaRules = mergedRules
	next.Normalize()
	return next, nil
}

func sameQuotaCredentialTarget(local config.QuotaRuleRecord, tpl QuotaRuleTemplate) bool {
	localKind := strings.ToLower(strings.TrimSpace(local.Kind))
	tplKind := strings.ToLower(strings.TrimSpace(tpl.Kind))
	if localKind != tplKind {
		return false
	}
	localEndpoint := strings.TrimSpace(local.Endpoint)
	if localEndpoint == "" && localKind == config.QuotaKindOpenRouter {
		localEndpoint = "https://openrouter.ai/api/v1/key"
	}
	tplEndpoint := strings.TrimSpace(tpl.Endpoint)
	if tplEndpoint == "" && tplKind == config.QuotaKindOpenRouter {
		tplEndpoint = "https://openrouter.ai/api/v1/key"
	}
	if localEndpoint != tplEndpoint {
		return false
	}
	localAuth := strings.TrimSpace(local.AuthHeader)
	if localAuth == "" && localKind != config.QuotaKindLocalBudget {
		localAuth = "Authorization"
	}
	tplAuth := strings.TrimSpace(tpl.AuthHeader)
	if tplAuth == "" && tplKind != config.QuotaKindLocalBudget {
		tplAuth = "Authorization"
	}
	return localAuth == tplAuth
}

func validateQuotaTemplate(tpl QuotaRuleTemplate) error {
	if strings.TrimSpace(tpl.ID) == "" || strings.TrimSpace(tpl.Name) == "" {
		return errors.New("额度模板缺少 ID 或名称")
	}
	for _, s := range []string{
		tpl.ID, tpl.Name, tpl.Scope, tpl.Kind, tpl.Endpoint,
		tpl.AuthHeader, tpl.UsedPath, tpl.LimitPath, tpl.RemainingPath,
		tpl.ResetAtPath, tpl.BudgetPeriod, tpl.BudgetMetric,
	} {
		if containsSensitiveText(s) {
			return fmt.Errorf("额度模板 %q 包含敏感文本或本机路径", tpl.ID)
		}
	}
	if tpl.Endpoint != "" {
		u, err := url.Parse(tpl.Endpoint)
		if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.User != nil {
			return fmt.Errorf("额度模板 %q 的端点格式不安全", tpl.ID)
		}
		if u.Scheme == "http" && !isLoopbackHost(u.Hostname()) {
			return fmt.Errorf("额度模板 %q 的远端端点必须使用 HTTPS", tpl.ID)
		}
		for key := range u.Query() {
			lower := strings.ToLower(key)
			if strings.Contains(lower, "key") || strings.Contains(lower, "token") ||
				strings.Contains(lower, "secret") || strings.Contains(lower, "pass") ||
				strings.Contains(lower, "auth") {
				return fmt.Errorf("额度模板 %q 的 URL 查询参数疑似包含凭据", tpl.ID)
			}
		}
	}
	return nil
}

func containsSensitiveText(s string) bool {
	if s == "" {
		return false
	}
	if domain.RedactText(s) != s {
		return true
	}
	if reWinAbsPath.MatchString(s) || reUNCPath.MatchString(s) {
		return true
	}
	return false
}
