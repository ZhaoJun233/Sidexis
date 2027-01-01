package domain

import (
	"cmp"
	"crypto/rand"
	"crypto/sha256"
	"fmt"
	"slices"
	"sort"
	"time"
)

// 行键仅在本次运行内稳定，不把路径、原生标识或实例编号交给界面作键。
var rowSalt = rand.Text()

func (r RequestMetricView) ViewKey() string {
	identity := fmt.Sprintf("%s:%q:%q:%q:%q:%q:%d", rowSalt, r.AdapterKind, r.SourceID, r.SourceRoot, r.SessionID, r.ID, r.SourceInstanceID)
	return fmt.Sprintf("%x", sha256.Sum256([]byte(identity)))
}

// RequestOrder 完全等时优先保留字典序靠前的来源；同来源按请求号升序入窗，淘汰较小的请求号。
type RequestOrder struct {
	At                        time.Time
	Kind, Source, Session, ID string
}

func (a RequestOrder) Compare(b RequestOrder) int {
	return cmp.Or(a.At.Compare(b.At), cmp.Compare(b.Kind, a.Kind), cmp.Compare(b.Source, a.Source), cmp.Compare(b.Session, a.Session), cmp.Compare(a.ID, b.ID))
}

func (r RequestMetricView) Order() RequestOrder {
	at := r.CompletedAt
	if at.IsZero() {
		at = time.UnixMilli(r.TimestampMs)
	}
	return RequestOrder{at, r.AdapterKind, r.SourceID, r.SessionID, r.ID}
}

// CompareRequestEnd 保留不带错误类别的兼容比较。
func CompareRequestEnd(status RequestStatus, at time.Time, prior RequestStatus, before time.Time, inclusive bool) int {
	return CompareRequestEndWithCategoryAndSummary(status, ErrorOther, "", at, prior, ErrorOther, "", before, inclusive)
}

// CompareRequestEndWithCategory 保留不带错误摘要的兼容比较。
func CompareRequestEndWithCategory(status RequestStatus, category ErrorCategory, at time.Time, prior RequestStatus, priorCategory ErrorCategory, before time.Time, inclusive bool) int {
	return CompareRequestEndWithCategoryAndSummary(status, category, "", at, prior, priorCategory, "", before, inclusive)
}

// CompareRequestClock 先认明确终态，同类证据优先原始时刻，最后才按时间先后排序。
func CompareRequestClock(status RequestStatus, at time.Time, estimated bool, prior RequestStatus, before time.Time, priorEstimated bool) int {
	if status != prior {
		if status == RequestUnknown {
			return -1
		}
		if prior == RequestUnknown {
			return 1
		}
	}
	if estimated != priorEstimated {
		if estimated {
			return -1
		}
		return 1
	}
	return at.Compare(before)
}

// CompareRequestEndWithCategoryAndSummary 含缓存请求等时按成功、限流、普通失败排序，普通失败再按固定错误类别和摘要全序裁决。
func CompareRequestEndWithCategoryAndSummary(status RequestStatus, category ErrorCategory, summary string, at time.Time, prior RequestStatus, priorCategory ErrorCategory, priorSummary string, before time.Time, inclusive bool) int {
	if order := CompareRequestClock(status, at, false, prior, before, false); order != 0 {
		return order
	}
	return CompareRequestTie(status, category, summary, prior, priorCategory, priorSummary, inclusive)
}

// CompareRequestTie 只裁决同等可信、完成时刻相同的终态。
func CompareRequestTie(status RequestStatus, category ErrorCategory, summary string, prior RequestStatus, priorCategory ErrorCategory, priorSummary string, inclusive bool) int {
	if status != prior {
		if status == RequestOK {
			return 1
		}
		if prior == RequestOK {
			return -1
		}
		if inclusive {
			if status == RequestRateLimited {
				return 1
			}
			if prior == RequestRateLimited {
				return -1
			}
		}
	}
	if inclusive && (status == RequestError || status == RequestRateLimited) && status == prior {
		if order := cmp.Compare(errorCategoryRank(category), errorCategoryRank(priorCategory)); order != 0 {
			return order
		}
		if summary == "" && priorSummary != "" {
			return -1
		}
		if summary != "" && priorSummary == "" {
			return 1
		}
		return cmp.Compare(summary, priorSummary)
	}
	return 0
}

func errorCategoryRank(category ErrorCategory) int {
	switch category {
	case ErrorTimeout:
		return 6
	case ErrorNetwork:
		return 5
	case ErrorPermissionDenied:
		return 4
	case ErrorContextLimit:
		return 3
	case ErrorToolFailure:
		return 2
	case ErrorOther:
		return 1
	default:
		return 0
	}
}

// 实测耗时优先于步间推算，同类证据沿用较大的正值。
func RequestDuration(ms int64, estimated bool, other int64, otherEstimated bool) (int64, bool) {
	if other > 0 && (ms <= 0 || estimated && !otherEstimated || estimated == otherEstimated && other > ms) {
		return other, otherEstimated
	}
	return ms, estimated
}

// 补报的精确首字耗时优先，精度相同时使用终态记录。
func RequestTTFT(ms int64, approx bool, other int64, otherApprox bool) (int64, bool) {
	if other > 0 && (ms <= 0 || approx && !otherApprox) {
		return other, otherApprox
	}
	return ms, approx
}

func preferRequest(next, prev RequestMetricView) bool {
	if next.InclusiveInput && prev.InclusiveInput {
		status, prior := RequestStatus(next.Status), RequestStatus(prev.Status)
		if order := CompareRequestClock(status, next.Order().At, next.EstimatedEnd, prior, prev.Order().At, prev.EstimatedEnd); order != 0 {
			return order > 0
		}
		if order := CompareRequestTie(status, next.ErrorCategory, next.ErrorSummary, prior, prev.ErrorCategory, prev.ErrorSummary, true); order != 0 {
			return order > 0
		}
	}
	if next.Status != prev.Status {
		if next.Status == "unknown" || prev.Status == "unknown" {
			return prev.Status == "unknown"
		}
		if next.Status == "ok" || prev.Status == "ok" {
			if order := next.Order().Compare(prev.Order()); order != 0 {
				return order > 0
			}
			return next.Status == "ok"
		}
	}
	if next.OutputTokens != prev.OutputTokens {
		return next.OutputTokens > prev.OutputTokens
	}
	exactNext, exactPrev := next.TTFTMs > 0 && !next.TTFTApproximate, prev.TTFTMs > 0 && !prev.TTFTApproximate
	if exactNext != exactPrev {
		return exactNext
	}
	if order := next.Order().Compare(prev.Order()); order != 0 {
		return order > 0
	}
	return next.ErrorCategory != ErrorOther || prev.ErrorCategory == ErrorOther
}

// TurnModels 按原始时刻保存回合，迟到的头只影响其起点至下一回合之间的推断。
type TurnModels []turnModel

type turnModel struct {
	at    time.Time
	model string
}

func (h *TurnModels) Record(at time.Time, model string) {
	if at.IsZero() || model == "" {
		return
	}
	i := sort.Search(len(*h), func(i int) bool { return !(*h)[i].at.Before(at) })
	if i < len(*h) && (*h)[i].at.Equal(at) {
		(*h)[i].model = model
	} else {
		*h = slices.Insert(*h, i, turnModel{at, model})
	}
}

func (h TurnModels) At(at time.Time, fallback string) string {
	i := sort.Search(len(h), func(i int) bool { return h[i].at.After(at) })
	if i == 0 {
		return fallback
	}
	return h[i-1].model
}

// 终态胜者在前。显式模型优先；推断随原始计量归属，计时和错误不改变价格。
func RequestModel(model string, inferred bool, usageAt time.Time, other string, otherInferred bool, otherAt time.Time) (string, bool, time.Time) {
	earlier := !otherAt.IsZero() && (usageAt.IsZero() || otherAt.Before(usageAt))
	if model == "" || inferred {
		explicit := other != "" && !otherInferred
		if explicit || earlier || model == "" && usageAt.Equal(otherAt) {
			model, inferred = other, otherInferred
		}
	}
	if earlier {
		usageAt = otherAt
	}
	return model, inferred, usageAt
}

// 同号请求先选定终态，再从补报中保留模型与缓存分配。
func MergeRequestMetrics(row, prev RequestMetricView, rules []ModelPricingRule) RequestMetricView {
	if !preferRequest(row, prev) {
		row, prev = prev, row
	}
	if row.InclusiveInput && prev.InclusiveInput {
		row.Model, row.InferredModel, row.UsageAt = RequestModel(row.Model, row.InferredModel, row.UsageAt, prev.Model, prev.InferredModel, prev.UsageAt)
		allocation := Allocation(row.InputTokens, row.CacheReadTokens, row.CacheCreationTokens).Merge(Allocation(prev.InputTokens, prev.CacheReadTokens, prev.CacheCreationTokens))
		row.InputTokens, row.CacheReadTokens, row.CacheCreationTokens = allocation.Split()
		row.OutputTokens = max(row.OutputTokens, prev.OutputTokens)
		row.TotalDurationMs, row.EstimatedDuration = RequestDuration(row.TotalDurationMs, row.EstimatedDuration, prev.TotalDurationMs, prev.EstimatedDuration)
		row.TTFTMs, row.TTFTApproximate = RequestTTFT(row.TTFTMs, row.TTFTApproximate, prev.TTFTMs, prev.TTFTApproximate)
		row.TokensPerSec, row.TokensPerSecApprox = CalculateTokensPerSec(row.OutputTokens, row.TotalDurationMs, row.TTFTMs, row.TTFTApproximate)
		row.CostUSD, row.HasCost = EstimateCostUSDWithRules(row.Model, rules, row.InputTokens, row.CacheCreationTokens, row.CacheReadTokens, row.OutputTokens)
	}
	return row
}
