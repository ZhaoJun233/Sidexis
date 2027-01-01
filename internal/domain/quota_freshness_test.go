package domain

import "testing"

func TestQuotaValueStates(t *testing.T) {
	for _, tc := range []struct {
		name string
		item QuotaItemView
		want QuotaValueState
	}{
		{"占位", QuotaItemView{}, QuotaValueMissing},
		{"未提供余量", QuotaItemView{Status: "unknown", Limit: 100}, QuotaValueMissing},
		{"百分比为零", QuotaItemView{Status: "ok", Limit: 100, Used: 100, Ratio: 1}, QuotaValueRatio},
		{"余额为零", QuotaItemView{Status: "remaining", Unit: "credits"}, QuotaValueExactOnly},
		{"显式缺失优先", QuotaItemView{ValueState: QuotaValueMissing, Status: "ok", Limit: 100}, QuotaValueMissing},
		{"显式余额优先", QuotaItemView{ValueState: QuotaValueExactOnly}, QuotaValueExactOnly},
	} {
		t.Run(tc.name, func(t *testing.T) {
			item := tc.item
			item.ProviderKind = "subscription"
			got := ApplyQuotaFreshness(item, 1000)
			if got.ValueState != tc.want || got.AttemptState != QuotaAttemptNone || got.Freshness != QuotaFreshnessUnknown || got.ResetPassed || got.Ratio != item.Ratio || got.Remaining != 0 {
				t.Fatalf("状态或数值不符 %+v", got)
			}
		})
	}
}

func TestQuotaFreshnessBoundaries(t *testing.T) {
	const start = 1_700_000_000_000
	const m = 60_000
	for _, tc := range []struct {
		name, kind                             string
		expire, reset, wantWarning, wantExpire int64
	}{
		{"默认时限", "subscription", 0, 0, start + 10*m, start + 15*m},
		{"重置提前", "subscription", start + 15*m, start + 12*m, start + 7*m, start + 12*m},
		{"重置较晚", "subscription", start + 15*m, start + 20*m, start + 10*m, start + 15*m},
		{"到期与重置同刻", "subscription", start + 15*m, start + 15*m, start + 10*m, start + 15*m},
		{"预警等于采集时刻不参与", "subscription", 0, start + 5*m, start + 10*m, start + 5*m},
		{"预警早于采集不参与", "subscription", -1, start + 4*m, start + 10*m, start + 4*m},
		{"预警晚一毫秒", "subscription", 0, start + 5*m + 1, start + 1, start + 5*m + 1},
		{"预警与到期同刻", "subscription", start + 10*m, -1, start + 10*m, start + 10*m},
		{"外部向下取整", "external", start + 1001, 0, start + 667, start + 1001},
		{"预算", "local_budget", start + 900, -1, start + 600, start + 900},
	} {
		t.Run(tc.name, func(t *testing.T) {
			item := QuotaItemView{ProviderKind: tc.kind, UpdatedAtMs: start, ExpiresAtMs: tc.expire, ResetAtMs: tc.reset}
			if w, e := EffectiveQuotaExpiringMs(item), EffectiveQuotaExpireMs(item); w != tc.wantWarning || e != tc.wantExpire {
				t.Fatalf("预警 %d，到期 %d", w, e)
			}
			for _, point := range []int64{tc.wantWarning, tc.wantExpire, tc.reset} {
				if point <= 0 {
					continue
				}
				for now := point - 1; now <= point+1; now++ {
					want := QuotaFreshnessFresh
					if now >= tc.wantExpire {
						want = QuotaFreshnessExpired
					} else if now >= tc.wantWarning {
						want = QuotaFreshnessExpiring
					}
					got := ApplyQuotaFreshness(item, now)
					if got.Freshness != want || got.ResetPassed != (tc.reset > 0 && now >= tc.reset) {
						t.Fatalf("时刻 %d，应为 %s，实际 %+v", now, want, got)
					}
				}
			}
		})
	}
}

func TestQuotaInvalidTimestamps(t *testing.T) {
	for _, stamp := range []int64{-1, 0} {
		item := QuotaItemView{UpdatedAtMs: stamp, ExpiresAtMs: 1}
		if ApplyQuotaFreshness(item, 100).Freshness != QuotaFreshnessUnknown {
			t.Fatal(stamp)
		}
		item = QuotaItemView{UpdatedAtMs: 1, ExpiresAtMs: stamp, ResetAtMs: stamp, ResetPassed: true}
		if got := ApplyQuotaFreshness(item, 100); got.Freshness != QuotaFreshnessFresh || got.ResetPassed {
			t.Fatal(got)
		}
		if ApplyQuotaFreshness(item, stamp).Freshness != QuotaFreshnessUnknown {
			t.Fatal(stamp)
		}
	}
}

func TestQuotaFailedAttemptAcrossSleep(t *testing.T) {
	item := QuotaItemView{ProviderKind: "external", ValueState: QuotaValueRatio, AttemptState: QuotaAttemptFailed,
		UpdatedAtMs: 100, ExpiresAtMs: 400, ResetAtMs: 500, LastAttemptAtMs: 150, ErrorCode: "timeout", ConsecutiveErrors: 2,
		Remaining: 72, Limit: 100, Used: 28, Ratio: 0.28}
	before := ApplyQuotaFreshness(item, 160)
	if before.Freshness != QuotaFreshnessFresh {
		t.Fatal(before)
	}
	want := item
	want.Freshness = QuotaFreshnessExpired
	want.ResetPassed = true
	if got := ApplyQuotaFreshness(before, 600); got != want {
		t.Fatalf("休眠后状态不符 %+v", got)
	}
}
