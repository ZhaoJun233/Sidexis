package domain

// BudgetUsage 只有扫描完整且无错误时才可用于预算告警。
type BudgetUsage struct {
	ObservedAtMs        int64
	UnknownCostRequests int
	PartialCost         bool
	TokenOverflow       bool
	CostUSD             float64
	TotalTokens         int64
	Truncated           bool
}

const quotaMinuteMs = 60_000

func EffectiveQuotaExpireMs(item QuotaItemView) int64 {
	expire := max(item.ExpiresAtMs, 0)
	if item.ProviderKind != "subscription" {
		return expire
	}
	if item.ResetAtMs > 0 && (expire == 0 || item.ResetAtMs < expire) {
		return item.ResetAtMs
	}
	if expire == 0 && item.UpdatedAtMs > 0 {
		return item.UpdatedAtMs + 15*quotaMinuteMs
	}
	return expire
}

func EffectiveQuotaExpiringMs(item QuotaItemView) int64 {
	updated := item.UpdatedAtMs
	if updated <= 0 {
		return 0
	}
	if item.ProviderKind == "subscription" {
		warning := updated + 10*quotaMinuteMs
		if item.ResetAtMs > 0 && item.ResetAtMs-5*quotaMinuteMs > updated {
			return min(warning, item.ResetAtMs-5*quotaMinuteMs)
		}
		return warning
	}
	if item.ExpiresAtMs <= updated {
		return 0
	}
	// 先除后乘，避免长周期毫秒数翻倍溢出。
	delta := item.ExpiresAtMs - updated
	return updated + delta/3*2 + delta%3*2/3
}

// ApplyQuotaFreshness 仅更新状态副本，保留上次实测值与原始时间。
func ApplyQuotaFreshness(item QuotaItemView, nowMs int64) QuotaItemView {
	if item.ValueState == "" {
		// 旧订阅在缺失余量时仍可能有上限，须先确认采集状态。
		item.ValueState = QuotaValueMissing
		switch item.Status {
		case "remaining":
			item.ValueState = QuotaValueExactOnly
		case "ok", "warn", "critical":
			if item.Limit > 0 {
				item.ValueState = QuotaValueRatio
			}
		}
	}
	if item.AttemptState == "" {
		item.AttemptState = QuotaAttemptNone
	}
	item.ResetPassed = item.ResetAtMs > 0 && nowMs >= item.ResetAtMs
	item.Freshness = QuotaFreshnessUnknown
	if item.ProviderKind == "local_budget" && (item.UnknownCostRequests > 0 || item.AttemptState == QuotaAttemptFailed) {
		return item
	}
	if item.UpdatedAtMs <= 0 || nowMs <= 0 {
		return item
	}
	expire := EffectiveQuotaExpireMs(item)
	warning := EffectiveQuotaExpiringMs(item)
	switch {
	case expire > 0 && nowMs >= expire:
		item.Freshness = QuotaFreshnessExpired
	case warning > 0 && nowMs >= warning:
		item.Freshness = QuotaFreshnessExpiring
	default:
		item.Freshness = QuotaFreshnessFresh
	}
	return item
}
