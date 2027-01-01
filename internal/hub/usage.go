package hub

import (
	"cmp"
	"maps"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/ZhaoJun233/sidexis/internal/domain"
)

func (b *tokenBucket) add(v tokenBucket) {
	b.input, _ = domain.AddTokens(b.input, v.input)
	b.cacheCreate, _ = domain.AddTokens(b.cacheCreate, v.cacheCreate)
	b.cacheRead, _ = domain.AddTokens(b.cacheRead, v.cacheRead)
	b.output, _ = domain.AddTokens(b.output, v.output)
}

// 同一用量可同时出现在消息、逐笔和累计中，每列只补尚未覆盖的差额。
func (b tokenBucket) excess(covered tokenBucket) tokenBucket {
	return tokenBucket{max(0, b.input-covered.input), max(0, b.cacheCreate-covered.cacheCreate), max(0, b.cacheRead-covered.cacheRead), max(0, b.output-covered.output)}
}

// 同一笔含缓存输入先合并总量再拆分，补报缓存时非缓存列可以下降。
func (b tokenBucket) merge(v tokenBucket, inclusive bool) tokenBucket {
	if inclusive {
		a := domain.Allocation(b.input, b.cacheRead, b.cacheCreate).Merge(domain.Allocation(v.input, v.cacheRead, v.cacheCreate))
		b.input, b.cacheRead, b.cacheCreate = a.Split()
		b.output = max(b.output, v.output)
	} else {
		b.add(v.excess(b))
	}
	return b
}

func (rec *requestMetricRecord) setUsage(b tokenBucket) {
	rec.inputTokens, rec.cacheCreationTokens = b.input, b.cacheCreate
	rec.cacheReadTokens, rec.outputTokens = b.cacheRead, b.output
}

func (b tokenBucket) count() int64 {
	return domain.CalculateContextTokens(b.input, b.cacheCreate, b.cacheRead, b.output)
}

func (b tokenBucket) estimate(model string, rules []domain.ModelPricingRule) (float64, bool) {
	return domain.EstimateCostUSDWithRules(model, rules, b.input, b.cacheCreate, b.cacheRead, b.output)
}

// 逐笔去重独立于展示窗口，含缓存请求另保留回窗所需的非空测量值。
type pricedUsage struct {
	tokenBucket
	model        string
	inferred     bool
	sub          bool
	inclusive    bool
	usageAt      time.Time
	firstAt      time.Time // 同号请求的最早时刻，不随终态后移
	estimatedEnd bool
	at           time.Time
	status       domain.RequestStatus
	details      *requestDetails
}

func (u pricedUsage) billingModel(model string, s *sessionRecord, sub bool) string {
	if !sub && !u.usageAt.IsZero() && (model == "" || u.inferred) {
		return s.turns.At(u.usageAt, model)
	}
	if model == "" && !sub && !u.inclusive {
		return s.model
	}
	return model
}

func (s *sessionRecord) recordUsage(id string, r *domain.RequestMetricPayload, sub bool, observed, stamp time.Time, status domain.RequestStatus, wins bool, detail requestDetails) {
	item := s.requestUsage[id]
	if !r.ModelTimeEstimated && (item.firstAt.IsZero() || observed.Before(item.firstAt)) {
		item.firstAt = observed
	}
	if wins {
		item.at, item.estimatedEnd, item.sub, item.status = stamp, r.EstimatedEnd, sub, status
		item.model, item.inferred, item.usageAt = domain.RequestModel(r.Model, r.InferredModel, r.UsageAt, item.model, item.inferred, item.usageAt)
	} else {
		item.model, item.inferred, item.usageAt = domain.RequestModel(item.model, item.inferred, item.usageAt, r.Model, r.InferredModel, r.UsageAt)
	}
	if r.InclusiveInput {
		item.details = nil
		if detail != (requestDetails{}) {
			item.details = &detail
		}
	}
	item.inclusive = item.inclusive || r.InclusiveInput
	item.tokenBucket = item.tokenBucket.merge(tokenBucket{r.InputTokens, r.CacheCreationTokens, r.CacheReadTokens, r.OutputTokens}, r.InclusiveInput)
	// 零用量终态仍须保留含缓存语义，供迟到补报和历史合流使用。
	if item.inclusive || item.count() > 0 {
		s.requestUsage[id] = item
	}
}

// 短名仅在能唯一对应累计模型时归并，不能把同族不同版本的价格混用。
func usageModel(name string, models []domain.ModelUsage) string {
	var match string
	for _, m := range models {
		if strings.EqualFold(name, m.Model) {
			return m.Model
		}
		if domain.MatchesModelFamily(name, m.Model) {
			if match != "" {
				return name
			}
			match = m.Model
		}
	}
	return cmp.Or(match, name)
}

// 按模型匹配原生累计和逐笔。覆盖价替换对应原生金额，其他模型只补超出累计的用量。
func reconcileModels(native domain.CostStatePayload, requests map[string]tokenBucket, rules []domain.ModelPricingRule) (tokenBucket, float64, bool) {
	var total tokenBucket
	var sum, unchanged, replaced float64
	hasAmount := native.HasAmount || native.TotalCostUSD > 0
	known := !native.HasUnknownModelCost
	canSubtract, canSum, hasOverride := true, true, false
	for _, m := range native.Models {
		base := tokenBucket{m.InputTokens, m.CacheCreationTokens, m.CacheReadTokens, m.OutputTokens}
		total.add(base)
		if domain.HasCustomPricing(m.Model, rules) {
			hasOverride = true
			price, ok := base.estimate(m.Model, rules)
			sum += price
			known = known && ok
			replaced += m.CostUSD
			canSubtract = canSubtract && m.HasCost
		} else if m.HasCost {
			unchanged += m.CostUSD
		} else {
			canSum = false
			if !hasAmount {
				price, ok := base.estimate(m.Model, rules)
				unchanged += price
				known = known && ok
			}
		}
		if b, ok := requests[m.Model]; ok {
			requests[m.Model] = b.excess(base)
		}
	}
	// 未覆盖金额可直接求和，也可从可靠总价扣除已知被替换项。两种都不可得时不猜价。
	switch {
	case hasOverride && canSum:
		sum += unchanged
	case hasAmount && canSubtract && replaced <= native.TotalCostUSD:
		sum += native.TotalCostUSD - replaced
	case canSum || !hasAmount:
		sum += unchanged
	default:
		known = false
	}
	for _, model := range slices.Sorted(maps.Keys(requests)) {
		b := requests[model]
		if b.count() == 0 {
			continue
		}
		total.add(b)
		price, ok := b.estimate(model, rules)
		sum += price
		known = known && ok
	}
	return total, sum, known
}

func floorFrom(native domain.CostStatePayload) tokenBucket {
	return tokenBucket{native.InputTokens, native.CacheCreationTokens, native.CacheReadTokens, native.OutputTokens}
}

func sourceTotals(s *sessionRecord, rules []domain.ModelPricingRule) (tokenBucket, float64, bool) {
	native := s.nativeUsage
	byName := make(map[string]tokenBucket)
	for _, u := range s.requestUsage {
		name := domain.BillingModel(u.billingModel(u.model, s, u.sub))
		b := byName[name]
		b.add(u.tokenBucket)
		byName[name] = b
	}
	var messages tokenBucket
	for _, b := range s.messageUsageByID {
		messages.add(b)
	}
	// 没有分模型拆分的累计与消息只作为总量下限，不能另加一次。
	inclusive := native.InclusiveInput || s.inclusiveMessages
	floor := floorFrom(native).merge(messages, inclusive)
	model := domain.BillingModel(cmp.Or(native.Model, s.model))
	if !s.amountOnly && len(native.Models) == 0 && (native.HasAmount || native.TotalCostUSD > 0) {
		native.Models = []domain.ModelUsage{{Model: model, InputTokens: native.InputTokens, OutputTokens: native.OutputTokens,
			CacheCreationTokens: native.CacheCreationTokens, CacheReadTokens: native.CacheReadTokens, HasCost: true, CostUSD: native.TotalCostUSD}}
		if _, ok := domain.ResolveModelPricing(model, rules); !ok {
			native.HasUnknownModelCost = true
		}
	}
	requests := byName
	if len(native.Models) > 0 {
		requests = make(map[string]tokenBucket, len(byName))
		for name, usage := range byName {
			model := usageModel(name, native.Models)
			b := requests[model]
			b.add(usage)
			requests[model] = b
		}
	}
	// 子链快照只证明本模型的下限，不能替换主链，也不能直接累加多个范围。
	for _, child := range s.childUsage {
		for _, m := range child.Models {
			name := usageModel(m.Model, native.Models)
			b := requests[name]
			observed := tokenBucket{m.InputTokens, m.CacheCreationTokens, m.CacheReadTokens, m.OutputTokens}
			b.add(observed.excess(b))
			requests[name] = b
		}
	}
	total, sum, known := reconcileModels(native, requests, rules)
	if inclusive {
		// 只给未被逐笔覆盖的总量分配缓存，未归属的累计分项不能重写已定价请求。
		base := domain.Allocation(total.input, total.cacheRead, total.cacheCreate)
		observed := domain.Allocation(floor.input, floor.cacheRead, floor.cacheCreate)
		rest := domain.InputAllocation{Total: observed.Total - base.Total, Read: observed.Read - base.Read, Write: observed.Write - base.Write}
		input, read, write := rest.Split()
		floor.input, floor.cacheRead, floor.cacheCreate = total.input+input, total.cacheRead+read, total.cacheCreate+write
	}
	if rest := floor.excess(total); rest.count() > 0 {
		total.add(rest)
		price, ok := rest.estimate(model, rules)
		sum += price
		known = known && ok && len(native.Models) <= 1
	}
	if s.amountOnly {
		// 金额没有覆盖范围，不能把当前逐笔再加一遍，也不能假定可按模型分摊。
		known = !native.HasUnknownModelCost && !domain.HasCustomPricing(model, rules)
		for _, m := range native.Models {
			known = known && !domain.HasCustomPricing(m.Model, rules)
		}
		for name := range requests {
			known = known && !domain.HasCustomPricing(name, rules)
		}
		return total, native.TotalCostUSD, known
	}
	if total.count() == 0 && sum == 0 {
		_, ok := domain.ResolveModelPricing(model, rules)
		known = known && ok
	}
	return total, sum, known
}

func sessionTotals(head *sessionRecord, rules []domain.ModelPricingRule) (tokenBucket, float64, bool) {
	var parts []*sessionRecord
	for p := head; p != nil; p = p.nextSource {
		parts = append(parts, p)
	}
	slices.SortFunc(parts, func(a, b *sessionRecord) int {
		return cmp.Or(cmp.Compare(a.adapterKind, b.adapterKind), cmp.Compare(a.sourceID, b.sourceID))
	})
	var total tokenBucket
	var sum float64
	var known, missing bool
	for _, p := range parts {
		usage, cost, ok := sourceTotals(p, rules)
		total.add(usage)
		if !ok && (usage.count() > 0 || p.nativeUsage.HasUnknownModelCost || p.nativeUsage.TotalCostUSD > 0) {
			missing = true
		}
		known = known || ok
		sum += cost
	}
	if missing || math.IsInf(sum, 0) || math.IsNaN(sum) {
		return total, 0, false
	}
	return total, sum, known
}
