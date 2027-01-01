package domain

import (
	"fmt"
	"math"
	"regexp"
	"strings"
)

var (
	reWinBackslashUser = regexp.MustCompile(`(?i)(\\{1,2}users\\{1,2})([^\\/\s"'` + "`" + `:,;)\]}]+)`)
	reWinSlashUser     = regexp.MustCompile(`(?i)([a-z]:/users/)([^\\/\s"'` + "`" + `:,;)\]}]+)`)
	reUnixUser         = regexp.MustCompile(`(/(?:Users|home)/)([^\\/\s"'` + "`" + `:,;)\]}]+)`)
	reBearerToken      = regexp.MustCompile(`(?i)\b(Bearer\s+)([A-Za-z0-9._~+/=-]{8,})`)
	reKnownKeys        = regexp.MustCompile(`\b(?:sk-(?:ant-|proj-)?[A-Za-z0-9_-]{12,}|gh[pou]_[A-Za-z0-9]{16,}|github_pat_[A-Za-z0-9_]{20,}|xox[baprs]-[A-Za-z0-9-]{10,}|AKIA[0-9A-Z]{16}|AIza[0-9A-Za-z_-]{20,})\b`)
	reCandidateToken   = regexp.MustCompile(`[A-Za-z0-9_+/=-]{32,}`)
	reUUID             = regexp.MustCompile(`(?i)^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
)

// RedactText 仅供文本检查，隐私快照独立投影。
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

func privateCategory(c ErrorCategory) ErrorCategory {
	switch c {
	case ErrorRateLimit, ErrorTimeout, ErrorNetwork, ErrorPermissionDenied, ErrorToolFailure, ErrorContextLimit, ErrorOther:
		return c
	}
	return ""
}

func privateRequests(rows []RequestMetricView) []RequestMetricView {
	out := make([]RequestMetricView, len(rows))
	for i, r := range rows {
		out[i] = RequestMetricView{RowKey: r.ViewKey(), ErrorCategory: privateCategory(r.ErrorCategory), ID: fmt.Sprint(i), SessionID: r.SessionID, SessionName: "会话", SubagentID: r.SubagentID, IsSubagent: r.IsSubagent,
			TimestampMs: r.TimestampMs, TotalDurationMs: r.TotalDurationMs, TTFTMs: r.TTFTMs, TTFTApproximate: r.TTFTApproximate, ThinkingMs: r.ThinkingMs, ToolStreamMs: r.ToolStreamMs,
			TokensPerSec: r.TokensPerSec, TokensPerSecApprox: r.TokensPerSecApprox, InputTokens: r.InputTokens, CacheCreationTokens: r.CacheCreationTokens, CacheReadTokens: r.CacheReadTokens, OutputTokens: r.OutputTokens, CostUSD: r.CostUSD, HasCost: r.HasCost}
		switch r.Status {
		case "ok", "error", "rate_limited":
			out[i].Status = r.Status
		default:
			out[i].Status = "unknown"
		}
	}
	return out
}

func privateSubagents(rows []SubagentView) []SubagentView {
	out := make([]SubagentView, len(rows))
	for i, s := range rows {
		out[i] = SubagentView{ID: s.ID, ParentID: s.ParentID, Name: fmt.Sprintf("子任务 · %d", i+1), SpawnDepth: s.SpawnDepth, IsAsync: s.IsAsync, Status: s.Status, StartedAtMs: s.StartedAtMs, UpdatedAtMs: s.UpdatedAtMs, FinishedAtMs: s.FinishedAtMs, DurationMs: s.DurationMs, Archived: s.Archived}
	}
	return out
}

// 新增自由文本字段默认不进入隐私快照。会话标识仅用于受控操作。
func RedactSnapshot(s AppSnapshot) AppSnapshot {
	out := AppSnapshot{ViewGeneration: s.ViewGeneration, GeneratedAtMs: s.GeneratedAtMs, ActiveSessionID: s.ActiveSessionID, Pinned: s.Pinned, MockActive: s.MockActive, WideMode: s.WideMode, DiscoverySummary: s.DiscoverySummary, Config: RedactConfig(s.Config), Sessions: make([]SessionSummary, len(s.Sessions)), Quotas: make([]QuotaItemView, len(s.Quotas))}
	activeName := "会话"
	for i, v := range s.Sessions {
		name := fmt.Sprintf("会话 · %d", i+1)
		if v.ID == s.ActiveSessionID {
			activeName = name
		}
		out.Sessions[i] = SessionSummary{ID: v.ID, Name: name, Status: privateStatus(v.Status), CurrentTokens: v.CurrentTokens, WindowTokens: v.WindowTokens, ContextRatio: v.ContextRatio, AlertLevel: v.AlertLevel, RunningSubagents: v.RunningSubagents, UpdatedAtMs: v.UpdatedAtMs}
	}
	if v := s.ActiveSession; v != nil {
		logs := make([]LogEntry, len(v.Logs))
		for i, l := range v.Logs {
			logs[i] = LogEntry{ErrorCategory: privateCategory(l.ErrorCategory), ID: fmt.Sprint(i), TimestampMs: l.TimestampMs, SubagentID: l.SubagentID, Title: "执行记录", IsError: l.IsError}
			switch l.Kind {
			case "error", "tool_call", "tool_result", "subagent", "user", "assistant", "system", "permission", "compact", "request":
				logs[i].Kind = l.Kind
			default:
				logs[i].Kind = "other"
			}
		}
		out.ActiveSession = &SessionView{ID: v.ID, Name: activeName, Status: privateStatus(v.Status), StartedAtMs: v.StartedAtMs, UpdatedAtMs: v.UpdatedAtMs, Context: v.Context, Speed: v.Speed, Subagents: privateSubagents(v.Subagents), ArchivedSubagents: privateSubagents(v.ArchivedSubagents), Logs: logs, Requests: privateRequests(v.Requests), PendingPermissionCount: v.PendingPermissionCount, ErrorCount: v.ErrorCount}
	}
	for i, q := range s.Quotas {
		v := QuotaItemView{UnknownCostRequests: q.UnknownCostRequests, PartialCost: q.PartialCost, ID: q.ID, AccountID: q.AccountID, Name: "额度池", Shared: q.Shared, ValueState: q.ValueState, Freshness: q.Freshness, AttemptState: q.AttemptState, LastAttemptAtMs: q.LastAttemptAtMs, ConsecutiveErrors: q.ConsecutiveErrors, ResetPassed: q.ResetPassed, UpdatedAtMs: q.UpdatedAtMs, ExpiresAtMs: q.ExpiresAtMs, ResetAtMs: q.ResetAtMs, Used: q.Used, Limit: q.Limit, Remaining: q.Remaining, Ratio: q.Ratio, WarnThreshold: q.WarnThreshold, RedThreshold: q.RedThreshold, Status: privateStatus(q.Status)}
		if q.AccountID != "" {
			v.Account = "账号 · " + shortAccount(q.AccountID)
		}
		switch q.ProviderKind {
		case "subscription", "native", "local_budget", "openrouter", "new_api", "custom_http":
			v.ProviderKind = q.ProviderKind
		}
		switch q.Unit {
		case "usd", "percent", "tokens", "requests", "credits":
			v.Unit = q.Unit
		}
		out.Quotas[i] = v
	}
	if s.Rules != nil {
		r := RedactRules(*s.Rules)
		out.Rules = &r
	}
	return out
}

func privateStatus(status string) string {
	switch status {
	case "ok", "warn", "critical", "error", "remaining", "stale", "running", "idle", "completed", "waiting_permission", "interrupted", "active":
		return status
	}
	return "unknown"
}

func RedactRules(v AgentRulesView) AgentRulesView {
	return AgentRulesView{GlobalCount: v.GlobalCount, WorkspaceCount: v.WorkspaceCount, CheckedAtMs: v.CheckedAtMs}
}

func shortAccount(id string) string { return id[:min(6, len(id))] }

func RedactConfig(c ConfigSummary) ConfigSummary {
	out := ConfigSummary{WarnThreshold: c.WarnThreshold, RedThreshold: c.RedThreshold, Currency: c.Currency, ExchangeRate: c.ExchangeRate, QuotaAutoPollEnabled: c.QuotaAutoPollEnabled, QuotaPollIntervalSec: c.QuotaPollIntervalSec, BackdropMode: c.BackdropMode, Theme: c.Theme, AlwaysOnTop: c.AlwaysOnTop, DND: c.DND, PrivacyMode: c.PrivacyMode, HideCost: c.HideCost, Collapsed: c.Collapsed, DockEdge: c.DockEdge, Hotkey: c.Hotkey, AutoStart: c.AutoStart, AutoStartState: c.AutoStartState, MockMode: c.MockMode,
		Agents: []AgentSourceConfig{}, HiddenSessions: []HiddenSessionView{}, QuotaRules: []QuotaRuleSummary{}, CustomPricing: []ModelPricingRule{}, ModelWindowOverrides: map[string]int{}, WebDAVSync: WebDAVSyncSummary{HasPassword: c.WebDAVSync.HasPassword, LastSyncAtMs: c.WebDAVSync.LastSyncAtMs}}
	// 保留遮盖标记，防止切换后旧表单误清空真实配置。
	if len(c.CustomPricing) > 0 {
		out.CustomPricing = []ModelPricingRule{{Pattern: "[REDACTED]"}}
	}
	if len(c.ModelWindowOverrides) > 0 {
		out.ModelWindowOverrides["[REDACTED]"] = 0
	}
	for _, sub := range c.Subscriptions {
		out.Subscriptions = append(out.Subscriptions, SubscriptionAccount{ID: sub.ID, Account: "账号 · " + shortAccount(sub.ID), Linked: sub.Linked})
	}
	for i, r := range c.QuotaRules {
		out.QuotaRules = append(out.QuotaRules, QuotaRuleSummary{ID: r.ID, Name: fmt.Sprintf("规则 · %d", i+1), Kind: r.Kind, Enabled: r.Enabled, HasSecret: r.HasSecret, WarnThreshold: r.WarnThreshold, RedThreshold: r.RedThreshold})
	}
	for i, a := range c.Agents {
		out.Agents = append(out.Agents, AgentSourceConfig{ID: a.ID, Name: fmt.Sprintf("数据源 · %d", i+1), Kind: a.Kind, Enabled: a.Enabled})
	}
	for i, h := range c.HiddenSessions {
		out.HiddenSessions = append(out.HiddenSessions, HiddenSessionView{SessionID: h.SessionID, Name: fmt.Sprintf("会话 · %d", i+1), HiddenAtMs: h.HiddenAtMs})
	}
	return out
}

func RedactDiscoveredAgents(items []DiscoveredAgentView) []DiscoveredAgentView {
	out := make([]DiscoveredAgentView, len(items))
	for i, a := range items {
		out[i] = DiscoveredAgentView{CandidateID: a.CandidateID, Kind: a.Kind, DisplayName: fmt.Sprintf("数据源 · %d", i+1), Supported: a.Supported, IsSymlink: a.IsSymlink, CLIInstalled: a.CLIInstalled, SessionFileCount: a.SessionFileCount, LastActiveMs: a.LastActiveMs, Status: a.Status, MatchedAgentID: a.MatchedAgentID}
	}
	return out
}

func RedactQueryResult(res QueryResult) QueryResult {
	return QueryResult{SnapshotGeneration: res.SnapshotGeneration, Truncated: res.Truncated, Range: res.Range, GeneratedAtMs: res.GeneratedAtMs, KPI: res.KPI, Items: privateRequests(res.Items)}
}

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
