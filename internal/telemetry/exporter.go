// Package telemetry serializes closed, read-only metrics summaries offline.
package telemetry

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/ZhaoJun233/sidexis/internal/domain"
)

const maxContentBytes = 512 << 10

var (
	ErrPrivate  = errors.New("隐私模式下禁止导出指标摘要")
	ErrTooLarge = errors.New("指标摘要超过 512 KiB")
)

// SummaryProvider must verify filtered snapshot generations against the live query.
type SummaryProvider func(context.Context, domain.MetricsExportRequest) (domain.MetricsSummary, error)
type PrivacyCheck func() bool
type HideCostCheck func() bool

type Exporter struct {
	provide  SummaryProvider
	private  PrivacyCheck
	hideCost HideCostCheck
}

func NewExporter(provide SummaryProvider, private PrivacyCheck, hideCost HideCostCheck) *Exporter {
	return &Exporter{provide: provide, private: private, hideCost: hideCost}
}

func (e *Exporter) Export(ctx context.Context, req domain.MetricsExportRequest) (domain.MetricsExportResult, error) {
	var empty domain.MetricsExportResult
	if e == nil || e.private == nil || e.hideCost == nil || e.provide == nil {
		return empty, errors.New("指标导出器未初始化")
	}
	if e.private() {
		return empty, ErrPrivate
	}
	if err := validateRequest(req); err != nil {
		return empty, err
	}
	if err := ctx.Err(); err != nil {
		return empty, err
	}
	s, err := e.provide(ctx, req)
	if e.private() {
		return empty, ErrPrivate
	}
	if ctx.Err() != nil {
		return empty, ctx.Err()
	}
	if err != nil {
		// Provider errors may contain local paths or raw query details.
		return empty, errors.New("获取指标摘要失败")
	}
	if s.Range != req.Range || s.Mode != req.Mode {
		return empty, errors.New("指标摘要与请求范围或模式不一致")
	}
	// Even an empty CSV aggregate requires at least 26 delimiters per row.
	if len(s.BySource) > maxContentBytes/26 {
		return empty, ErrTooLarge
	}
	s.BySource = slices.Clone(s.BySource)
	hide := e.hideCost()
	if err := prepare(&s.Totals, hide); err != nil {
		return empty, err
	}
	for i := range s.BySource {
		source := &s.BySource[i]
		if !validSource(source.SourceKind) {
			return empty, errors.New("指标摘要来源无效")
		}
		if err := prepare(&source.Totals, hide); err != nil {
			return empty, err
		}
	}
	content, err := encode(s, req.Format)
	if err != nil {
		return empty, err
	}
	if !hide && e.hideCost() {
		return empty, errors.New("费用显示设置已更改，请重新导出")
	}
	if e.private() {
		return empty, ErrPrivate
	}
	if err := ctx.Err(); err != nil {
		return empty, err
	}
	return domain.MetricsExportResult{Format: req.Format, SnapshotGeneration: req.SnapshotGeneration, Truncated: s.Truncated, Content: content}, nil
}

func validSource(kind domain.SourceKind) bool {
	switch kind {
	case domain.SourceClaude, domain.SourceCodex, domain.SourcePi, domain.SourceGemini,
		domain.SourceQwen, domain.SourceCopilot, domain.SourceAntigravity, domain.SourceCursor,
		domain.SourceOpenCode, domain.SourceCline, domain.SourceRoo, domain.SourceKilo, domain.SourceOther:
		return true
	}
	return false
}

func validateRequest(req domain.MetricsExportRequest) error {
	switch req.Range {
	case domain.MetricsRangeCurrent, domain.MetricsRangeToday, domain.MetricsRange7Days:
	default:
		return errors.New("指标导出范围无效")
	}
	if req.Format != domain.MetricsFormatJSON && req.Format != domain.MetricsFormatCSV {
		return errors.New("指标导出格式无效")
	}
	if req.Mode != domain.MetricsModeFull && req.Mode != domain.MetricsModeFiltered {
		return errors.New("指标导出模式无效")
	}
	f := req.Filters
	if f == nil {
		return nil
	}
	if f.SourceKind != "" && !validSource(f.SourceKind) {
		return errors.New("来源筛选无效")
	}
	switch f.ErrorCategory {
	case "", domain.ErrorRateLimit, domain.ErrorTimeout, domain.ErrorNetwork, domain.ErrorToolFailure,
		domain.ErrorPermissionDenied, domain.ErrorContextLimit, domain.ErrorOther:
	default:
		return errors.New("异常分类筛选无效")
	}
	switch f.Status {
	case "", domain.RequestOK, domain.RequestError, domain.RequestRateLimited, domain.RequestUnknown:
	default:
		return errors.New("请求状态筛选无效")
	}
	if f.Scope != "" && f.Scope != domain.MetricsScopeMain && f.Scope != domain.MetricsScopeSubagent {
		return errors.New("请求层级筛选无效")
	}
	return nil
}

func finite(v float64) bool { return !math.IsNaN(v) && !math.IsInf(v, 0) }

func prepare(a *domain.MetricsAggregate, hide bool) error {
	if !finite(a.ErrorRate) || !finite(a.CacheHitRate) || !finite(a.AvgTokensPerSec) ||
		(a.TotalCostUSD != nil && !finite(*a.TotalCostUSD)) {
		return errors.New("指标摘要包含非有限数值")
	}
	if hide || a.TotalCostUSD == nil || (a.TotalRequests > 0 && a.UnknownCostRequests >= a.TotalRequests) {
		a.TotalCostUSD, a.PartialCost, a.UnknownCostRequests = nil, false, 0
	}
	return nil
}

func encode(s domain.MetricsSummary, format domain.MetricsFormat) (string, error) {
	var content string
	if format == domain.MetricsFormatJSON {
		data, err := json.Marshal(s)
		if err != nil {
			return "", err
		}
		content = string(data)
	} else {
		var err error
		content, err = encodeCSV(s)
		if err != nil {
			return "", err
		}
	}
	if len(content) > maxContentBytes {
		return "", ErrTooLarge
	}
	return content, nil
}

// CSVText escapes untrusted text cells. Numeric cells use strconv directly.
func CSVText(text string) string {
	if text != "" && strings.ContainsRune("=+-@\t\r", rune(text[0])) {
		return "'" + text
	}
	return text
}

func encodeCSV(s domain.MetricsSummary) (string, error) {
	var b strings.Builder
	w := csv.NewWriter(&b)
	w.UseCRLF = true
	if err := w.Write([]string{
		"range", "mode", "generatedAtMs", "truncated", "sourceKind", "totalRequests",
		"ok", "error", "rate_limited", "unknown", "rate_limit", "timeout", "network", "tool_failure",
		"permission_denied", "context_limit", "other", "errorRequests", "errorRate", "totalTokens",
		"cacheHitRate", "avgTtftMs", "p95TtftMs", "avgDurationMs", "p95DurationMs", "maxDurationMs",
		"avgTokensPerSec", "totalCostUsd", "partialCost", "unknownCostRequests", "tokensSaturated",
	}); err != nil {
		return "", err
	}
	integer := func(v int64) string { return strconv.FormatInt(v, 10) }
	decimal := func(v float64) string { return strconv.FormatFloat(v, 'g', -1, 64) }
	count := strconv.Itoa
	write := func(kind domain.SourceKind, a domain.MetricsAggregate) error {
		status, c := a.StatusCounts, a.ErrorCounts
		var cost, partial, unknown string
		if a.TotalCostUSD != nil {
			cost, partial, unknown = decimal(*a.TotalCostUSD), strconv.FormatBool(a.PartialCost), count(a.UnknownCostRequests)
		}
		return w.Write([]string{
			CSVText(string(s.Range)), CSVText(string(s.Mode)), integer(s.GeneratedAtMs), strconv.FormatBool(s.Truncated), CSVText(string(kind)), count(a.TotalRequests),
			count(status.OK), count(status.Error), count(status.RateLimited), count(status.Unknown),
			count(c.RateLimit), count(c.Timeout), count(c.Network), count(c.ToolFailure), count(c.PermissionDenied), count(c.ContextLimit), count(c.Other),
			count(a.ErrorRequests), decimal(a.ErrorRate), integer(a.TotalTokens), decimal(a.CacheHitRate), integer(a.AvgTTFTMs), integer(a.P95TTFTMs),
			integer(a.AvgDurationMs), integer(a.P95DurationMs), integer(a.MaxDurationMs), decimal(a.AvgTokensPerSec), cost, partial, unknown, strconv.FormatBool(a.TokensSaturated),
		})
	}
	// The first row has an empty sourceKind and contains global totals.
	if err := write("", s.Totals); err != nil {
		return "", err
	}
	for _, source := range s.BySource {
		if err := write(source.SourceKind, source.Totals); err != nil {
			return "", err
		}
		if b.Len() > maxContentBytes {
			return "", ErrTooLarge
		}
	}
	w.Flush()
	return b.String(), w.Error()
}
