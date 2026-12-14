package domain

import (
	"math"
	"regexp"
	"strings"
)

var (
	// 匹配 Windows 反斜杠（含 JSON 双反斜杠转义）和正斜杠用户目录路径
	reWinBackslashUser = regexp.MustCompile(`(?i)(\\{1,2}users\\{1,2})([^\\/\s"'` + "`" + `:,;)\]}]+)`)
	reWinSlashUser     = regexp.MustCompile(`(?i)([a-z]:/users/)([^\\/\s"'` + "`" + `:,;)\]}]+)`)
	reUnixUser         = regexp.MustCompile(`(/(?:Users|home)/)([^\\/\s"'` + "`" + `:,;)\]}]+)`)

	// 匹配常见 API 密钥前缀与 Bearer 凭据
	reBearerToken = regexp.MustCompile(`(?i)\b(Bearer\s+)([A-Za-z0-9._~+/=-]{8,})`)
	reKnownKeys   = regexp.MustCompile(`\b(?:sk-(?:ant-|proj-)?[A-Za-z0-9_-]{12,}|gh[pou]_[A-Za-z0-9]{16,}|github_pat_[A-Za-z0-9_]{20,}|xox[baprs]-[A-Za-z0-9-]{10,}|AKIA[0-9A-Z]{16}|AIza[0-9A-Za-z_-]{20,})\b`)

	// 匹配疑似高熵长串候选词（不含空白与路径分隔符）
	reCandidateToken = regexp.MustCompile(`[A-Za-z0-9_+/=-]{32,}`)
	// 排除标准 UUID 及纯十六进制短哈希误伤
	reUUID = regexp.MustCompile(`(?i)^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
)

// RedactText 对任意文本执行隐私脱敏，替换用户目录名与常见密钥凭据
func RedactText(input string) string {
	if input == "" {
		return ""
	}
	out := reWinBackslashUser.ReplaceAllString(input, "${1}<user>")
	out = reWinSlashUser.ReplaceAllString(out, "${1}<user>")
	out = reUnixUser.ReplaceAllString(out, "${1}<user>")
	out = reBearerToken.ReplaceAllString(out, "${1}[REDACTED]")
	out = reKnownKeys.ReplaceAllString(out, "[REDACTED]")
	out = reCandidateToken.ReplaceAllStringFunc(out, func(tok string) string {
		if looksLikeHighEntropySecret(tok) {
			return "[REDACTED]"
		}
		return tok
	})
	return out
}

// RedactSnapshot 对推送给前端的完整快照返回脱敏副本，不修改原始状态
func RedactSnapshot(snap AppSnapshot) AppSnapshot {
	if len(snap.Sessions) > 0 {
		sessions := make([]SessionSummary, len(snap.Sessions))
		for i, s := range snap.Sessions {
			s.Source = RedactText(s.Source)
			s.Model = RedactText(s.Model)
			s.Name = RedactText(s.Name)
			s.DefaultName = RedactText(s.DefaultName)
			s.ProjectName = RedactText(s.ProjectName)
			s.ProjectPath = RedactText(s.ProjectPath)
			sessions[i] = s
		}
		snap.Sessions = sessions
	}

	if snap.ActiveSession != nil {
		sv := *snap.ActiveSession
		sv.Source = RedactText(sv.Source)
		sv.Model = RedactText(sv.Model)
		sv.Name = RedactText(sv.Name)
		sv.DefaultName = RedactText(sv.DefaultName)
		sv.ProjectPath = RedactText(sv.ProjectPath)
		sv.LogPath = RedactText(sv.LogPath)

		if len(sv.Subagents) > 0 {
			subs := make([]SubagentView, len(sv.Subagents))
			for i, sa := range sv.Subagents {
				sa.AgentType = RedactText(sa.AgentType)
				sa.Model = RedactText(sa.Model)
				sa.Name = RedactText(sa.Name)
				sa.ActionSummary = RedactText(sa.ActionSummary)
				subs[i] = sa
			}
			sv.Subagents = subs
		}

		if len(sv.ArchivedSubagents) > 0 {
			archived := make([]SubagentView, len(sv.ArchivedSubagents))
			for i, sa := range sv.ArchivedSubagents {
				sa.AgentType = RedactText(sa.AgentType)
				sa.Model = RedactText(sa.Model)
				sa.Name = RedactText(sa.Name)
				sa.ActionSummary = RedactText(sa.ActionSummary)
				archived[i] = sa
			}
			sv.ArchivedSubagents = archived
		}

		if len(sv.Logs) > 0 {
			logs := make([]LogEntry, len(sv.Logs))
			for i, entry := range sv.Logs {
				entry.SubagentName = RedactText(entry.SubagentName)
				entry.ToolName = RedactText(entry.ToolName)
				entry.Title = RedactText(entry.Title)
				entry.Summary = RedactText(entry.Summary)
				entry.Detail = RedactText(entry.Detail)
				entry.RawPayload = RedactText(entry.RawPayload)
				logs[i] = entry
			}
			sv.Logs = logs
		}

		if len(sv.Requests) > 0 {
			reqs := make([]RequestMetricView, len(sv.Requests))
			for i, r := range sv.Requests {
				r.Source = RedactText(r.Source)
				r.Model = RedactText(r.Model)
				r.SessionName = RedactText(r.SessionName)
				r.SubagentName = RedactText(r.SubagentName)
				r.ErrorSummary = RedactText(r.ErrorSummary)
				reqs[i] = r
			}
			sv.Requests = reqs
		}
		snap.ActiveSession = &sv
	}

	if len(snap.Quotas) > 0 {
		quotas := make([]QuotaItemView, len(snap.Quotas))
		for i, q := range snap.Quotas {
			if q.AccountID != "" {
				q.Account = "账号 · " + shortAccount(q.AccountID)
				q.Name, q.Models = "额度池", ""
			} else {
				q.Name = RedactText(q.Name)
			}
			q.Scope = RedactText(q.Scope)
			q.Unit = RedactText(q.Unit)
			q.ErrorMessage = RedactText(q.ErrorMessage)
			quotas[i] = q
		}
		snap.Quotas = quotas
	}

	if snap.Rules != nil {
		redacted := RedactRules(*snap.Rules)
		snap.Rules = &redacted
	}

	snap.Config = RedactConfig(snap.Config)
	return snap
}

// RedactRules 对规则文件只读探测结果返回脱敏副本，隐私模式下仅保留数量，隐藏具体文件列表与路径线索
func RedactRules(view AgentRulesView) AgentRulesView {
	view.GlobalFiles = nil
	view.WorkspaceFiles = nil
	return view
}

func shortAccount(id string) string { return id[:min(6, len(id))] }

func RedactConfig(cfg ConfigSummary) ConfigSummary {
	cfg.Subscriptions = append([]SubscriptionAccount(nil), cfg.Subscriptions...)
	for i, sub := range cfg.Subscriptions {
		cfg.Subscriptions[i].Account = "账号 · " + shortAccount(sub.ID)
		cfg.Subscriptions[i].Plan = ""
	}
	cfg.QuotaRules = append([]QuotaRuleSummary{}, cfg.QuotaRules...)
	for index := range cfg.QuotaRules {
		rule := &cfg.QuotaRules[index]
		for _, field := range []*string{&rule.Name, &rule.Scope, &rule.Endpoint, &rule.AuthHeader, &rule.SecretEnv, &rule.UsedPath, &rule.LimitPath, &rule.RemainingPath, &rule.ResetAtPath} {
			*field = RedactText(*field)
		}
	}
	cfg.CustomPricing = append([]ModelPricingRule{}, cfg.CustomPricing...)
	for index := range cfg.CustomPricing {
		cfg.CustomPricing[index].Pattern = RedactText(cfg.CustomPricing[index].Pattern)
	}
	windows := make(map[string]int, len(cfg.ModelWindowOverrides))
	for name, size := range cfg.ModelWindowOverrides {
		windows[RedactText(name)] = size
	}
	cfg.ModelWindowOverrides = windows
	if len(cfg.Agents) > 0 {
		agents := make([]AgentSourceConfig, len(cfg.Agents))
		for i, ag := range cfg.Agents {
			ag.Name = RedactText(ag.Name)
			ag.LogDir = RedactText(ag.LogDir)
			agents[i] = ag
		}
		cfg.Agents = agents
	}

	if len(cfg.HiddenSessions) > 0 {
		hidden := make([]HiddenSessionView, len(cfg.HiddenSessions))
		for i, hs := range cfg.HiddenSessions {
			hs.Source = RedactText(hs.Source)
			hs.Name = RedactText(hs.Name)
			hidden[i] = hs
		}
		cfg.HiddenSessions = hidden
	}

	// 隐私模式下完整遮盖 WebDAV 连接端点、远端路径、用户名与凭据环境变量名，防止投屏泄露私服或身份线索
	if cfg.WebDAVSync.Endpoint != "" {
		cfg.WebDAVSync.Endpoint = "[REDACTED]"
	}
	if cfg.WebDAVSync.RemotePath != "" {
		cfg.WebDAVSync.RemotePath = "[REDACTED]"
	}
	if cfg.WebDAVSync.Username != "" {
		cfg.WebDAVSync.Username = "[REDACTED]"
	}
	if cfg.WebDAVSync.SecretEnv != "" {
		cfg.WebDAVSync.SecretEnv = "[REDACTED]"
	}

	return cfg
}

// RedactDiscoveredAgents 对本机自动探测候选列表返回脱敏副本，不修改缓存原值
func RedactDiscoveredAgents(items []DiscoveredAgentView) []DiscoveredAgentView {
	if len(items) == 0 {
		return items
	}
	out := make([]DiscoveredAgentView, len(items))
	for i, it := range items {
		it.DisplayName = RedactText(it.DisplayName)
		it.SuggestedName = RedactText(it.SuggestedName)
		it.MatchedAgentName = RedactText(it.MatchedAgentName)
		it.DetectedPath = RedactText(it.DetectedPath)
		it.RealLogPath = RedactText(it.RealLogPath)
		it.SharedWithLabel = RedactText(it.SharedWithLabel)
		out[i] = it
	}
	return out
}

// RedactQueryResult 对跨会话查询结果返回脱敏副本，不修改原始数据
func RedactQueryResult(res QueryResult) QueryResult {
	if len(res.Items) == 0 {
		return res
	}
	items := make([]RequestMetricView, len(res.Items))
	for i, r := range res.Items {
		r.Source = RedactText(r.Source)
		r.Model = RedactText(r.Model)
		r.SessionName = RedactText(r.SessionName)
		r.SubagentName = RedactText(r.SubagentName)
		r.ErrorSummary = RedactText(r.ErrorSummary)
		items[i] = r
	}
	res.Items = items
	return res
}

// looksLikeHighEntropySecret 启发式识别长高熵凭据，避免误伤常规 UUID 或单一字符集标识符
func looksLikeHighEntropySecret(tok string) bool {
	if len(tok) < 32 || reUUID.MatchString(tok) {
		return false
	}
	if strings.Contains(tok, "[REDACTED]") {
		return false
	}
	var hasUpper, hasLower, hasDigit bool
	for i := 0; i < len(tok); i++ {
		c := tok[i]
		switch {
		case c >= 'A' && c <= 'Z':
			hasUpper = true
		case c >= 'a' && c <= 'z':
			hasLower = true
		case c >= '0' && c <= '9':
			hasDigit = true
		}
	}
	// 至少同时包含大写、小写与数字，才进一步计算香农熵
	if !(hasUpper && hasLower && hasDigit) {
		return false
	}
	return shannonEntropy(tok) >= 4.2
}

func shannonEntropy(s string) float64 {
	if len(s) == 0 {
		return 0
	}
	var freq [256]int
	for i := 0; i < len(s); i++ {
		freq[s[i]]++
	}
	length := float64(len(s))
	entropy := 0.0
	for _, count := range freq {
		if count == 0 {
			continue
		}
		p := float64(count) / length
		entropy -= p * math.Log2(p)
	}
	return entropy
}
