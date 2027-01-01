package hub

import (
	"context"
	"encoding/json"
	"math"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/ZhaoJun233/sidexis/internal/config"
	"github.com/ZhaoJun233/sidexis/internal/domain"
)

type projectionFixture struct {
	*Hub
	ctx     context.Context
	clock   *fakeClock
	notices chan domain.AlertEvent
}

func newProjection(t *testing.T) *projectionFixture {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	t.Cleanup(cancel)
	clock := newFakeClock(time.Now())
	notices := make(chan domain.AlertEvent, 32)
	h := New(Options{InitialConfig: config.DefaultConfig(), Clock: clock.Now, TickInterval: time.Hour, AlertsOut: notices})
	go h.Run(ctx)
	return &projectionFixture{h, ctx, clock, notices}
}
func (p *projectionFixture) send(source string, ev domain.SessionEvent) {
	ev.SessionID, ev.Source, ev.SourceID, ev.AdapterKind = "shared", "Codex", source, "codex"
	ev.SourceInstanceID = 1000000000 + uint64(source[0])
	ev.Timestamp = p.clock.Now()
	p.Events() <- ev
}
func (p *projectionFixture) retire(source string) {
	p.RetireAdapter(p.ctx, source, 1000000000+uint64(source[0]))
}
func (p *projectionFixture) meter() domain.ContextMeterView {
	return p.GetSnapshot(p.ctx).ActiveSession.Context
}
func (p *projectionFixture) native(source, model string, n int64, cost float64) {
	p.send(source, domain.SessionEvent{Type: domain.EventCostState, CostState: &domain.CostStatePayload{Model: model, InputTokens: n, TotalCostUSD: cost}})
}

func TestSharedSessionCosts(t *testing.T) {
	for _, order := range []string{"ab", "ba"} {
		p := newProjection(t)
		for _, id := range order {
			n := int64(id - 'a' + 1)
			p.native(string(id), "sonnet", n*1000000, float64(n)*3)
		}
		assert := func(n int64, cost float64, known bool) {
			t.Helper()
			m := p.meter()
			if m.TotalInputTokens != n || m.HasCost != known || m.EstimatedCostUSD != cost {
				t.Fatal(order, m)
			}
		}
		for _, id := range "abababa" {
			p.send(string(id), domain.SessionEvent{Type: domain.EventSessionMeta, Meta: &domain.SessionMetaPayload{ExplicitName: true, Name: string(id)}})
			assert(3000000, 9, true)
		}
		p.native("c", "unpriced", 50, 2)
		assert(3000050, 0, false)
		p.retire("c")
		assert(3000000, 9, true)
		cfg := config.DefaultConfig()
		cfg.CustomPricing = []domain.ModelPricingRule{{Pattern: "sonnet", InputPerMTok: 4}}
		p.UpdateConfig(p.ctx, cfg)
		assert(3000000, 12, true)
		p.retire("b")
		assert(1000000, 4, true)
		// 500 笔主请求加 1 笔子任务，包含重复补报；费用不能随明细淘汰或重复叠加。
		for i := 0; i < 501; i++ {
			model := "sonnet"
			if i == 0 {
				model = "haiku"
			}
			ev := domain.SessionEvent{Type: domain.EventRequestMetric, RequestMetric: &domain.RequestMetricPayload{RequestID: strconv.Itoa(i), Model: model, InputTokens: 2000, IsSubagent: i == 0}}
			p.send("a", ev)
			p.send("a", ev)
		}
		if got := p.meter(); !got.HasCost || math.Abs(got.EstimatedCostUSD-4.0016) > 1e-9 {
			t.Fatal(got)
		}
		p.UpdateConfig(p.ctx, config.DefaultConfig())
		if got := p.meter(); math.Abs(got.EstimatedCostUSD-3.0016) > 1e-9 {
			t.Fatal(got)
		}
	}
}

func TestSharedSessionBounds(t *testing.T) {
	const limit = domain.MaxExactTokens
	for _, tc := range []struct {
		a, b      int64
		want      int64
		saturated bool
	}{{1000, 1000, 2000, false}, {limit - 2, 1, limit - 1, false}, {limit - 1, 1, limit, false}, {limit, 1, limit, true}, {1, math.MaxInt64, limit, true}, {math.MaxInt64, math.MaxInt64, limit, true}} {
		p := newProjection(t)
		p.native("a", "sonnet", tc.a, 3)
		before := p.meter()
		if before.TotalInputTokens != min(tc.a, limit) || before.TokensSaturated != (tc.a > limit) {
			t.Fatal(before)
		}
		p.native("b", "sonnet", tc.b, 6)
		m := p.meter()
		if m.TotalInputTokens != tc.want || m.TokensSaturated != tc.saturated || m.EstimatedCostUSD != 9 {
			t.Fatal(tc, m)
		}
		p.retire("b")
		if after := p.meter(); after != before {
			t.Fatal(after, before)
		}
	}
	p := newProjection(t)
	for _, id := range []string{"1", "2"} {
		p.send("a", domain.SessionEvent{Type: domain.EventTokenUsage, TokenUsage: &domain.TokenUsagePayload{MessageID: id, InputTokens: math.MaxInt64, OutputTokens: math.MaxInt64, CacheCreationTokens: math.MaxInt64, CacheReadTokens: math.MaxInt64}})
	}
	m := p.meter()
	if !m.TokensSaturated || m.TotalInputTokens != limit || m.TotalOutputTokens != limit || m.TotalCacheCreationTokens != limit || m.TotalCacheReadTokens != limit {
		t.Fatal(m)
	}
	p = newProjection(t)
	p.native("a", "sonnet", limit, 3)
	p.send("b", domain.SessionEvent{Type: domain.EventTokenUsage, TokenUsage: &domain.TokenUsagePayload{MessageID: "1", OutputTokens: 1}})
	if !p.meter().TokensSaturated {
		t.Fatal("跨列未饱和")
	}
}

func TestSharedSessionAlerts(t *testing.T) {
	for _, pending := range []string{"aaa", "bbb", "abab"} {
		p := newProjection(t)
		p.send("b", domain.SessionEvent{Type: domain.EventSessionMeta, Meta: &domain.SessionMetaPayload{Name: "B"}})
		usage := func(n int64) {
			p.send("a", domain.SessionEvent{Type: domain.EventTokenUsage, TokenUsage: &domain.TokenUsagePayload{InputTokens: n}})
		}
		errEvent := func(id, msg string) {
			p.send(id, domain.SessionEvent{Type: domain.EventError, Error: &domain.ErrorPayload{Message: msg}})
		}
		usage(164000)
		errEvent("a", "first")
		for i, id := range pending {
			errEvent(string(id), string(id)+strconv.Itoa(i))
		}
		p.retire("b")
		usage(176000)
		p.GetSnapshot(p.ctx)
		if len(p.notices) != 2 || (<-p.notices).Kind != domain.AlertRedline || (<-p.notices).Kind != domain.AlertError {
			t.Fatal(pending, "冷却期间重发")
		}
		p.clock.Advance(11 * time.Second)
		p.TickNow(p.ctx)
		n := strings.Count(pending, "a")
		if n > 0 {
			if len(p.notices) != 1 {
				t.Fatal(pending, "缺汇总")
			}
			a := <-p.notices
			if !strings.Contains(a.Body, strconv.Itoa(n)+" 条") || !strings.Contains(a.Body, "a2") || strings.Contains(a.Body, "b3") || a.SessionID != "shared" {
				t.Fatal(a)
			}
		}
		if len(p.notices) != 0 {
			t.Fatal("退休分支残留")
		}
		p.send("a", domain.SessionEvent{Type: domain.EventCompact, Compact: &domain.CompactPayload{Summary: "真实压缩"}})
		usage(176000)
		p.GetSnapshot(p.ctx)
		if len(p.notices) != 1 || (<-p.notices).Kind != domain.AlertRedline {
			t.Fatal("压缩后未重置")
		}
	}
}

func TestSharedSessionEqualTime(t *testing.T) {
	for _, reverse := range []bool{false, true} {
		p := newProjection(t)
		for i := 0; i <= 500; i++ {
			n := i
			if reverse {
				n = 500 - i
			}
			tokens := int64(1)
			if n == 0 {
				tokens = 110000
			}
			p.send("a", domain.SessionEvent{Type: domain.EventRequestMetric, RequestMetric: &domain.RequestMetricPayload{RequestID: "r" + strconv.Itoa(n), InputTokens: tokens}})
		}
		rows := p.GetAllSessionRequests(p.ctx, "shared")
		if len(rows) != 500 || domain.ComputeQueryKPI(rows).TotalTokens != 500 {
			t.Fatal(reverse, len(rows), rows[0].ID)
		}
	}
}

func TestSharedSessionRowKey(t *testing.T) {
	p := newProjection(t)
	for _, id := range []string{"a/private@example.com", "b/private@example.com"} {
		p.send(id, domain.SessionEvent{Type: domain.EventRequestMetric, RequestMetric: &domain.RequestMetricPayload{RequestID: "r", Model: "gpt-5", InputTokens: 300}})
	}
	s := p.GetSnapshot(p.ctx)
	r := s.ActiveSession.Requests
	if len(r) != 2 || r[0].RowKey == r[1].RowKey {
		t.Fatal(r)
	}
	private := domain.RedactSnapshot(s)
	for i, row := range private.ActiveSession.Requests {
		if row.RowKey != r[i].RowKey || !regexp.MustCompile(`^[a-f0-9]{64}$`).MatchString(row.RowKey) {
			t.Fatal(row)
		}
	}
	b, err := json.Marshal(private)
	if err != nil || strings.Contains(string(b), "example.com") || strings.Contains(string(b), "1000000097") {
		t.Fatal("泄漏", err)
	}
	p.retire(r[0].SourceID)
	if p.GetSnapshot(p.ctx).ActiveSession.Requests[0].RowKey != r[1].RowKey {
		t.Fatal("退休后串行")
	}
	// 界面可能跳过退休与复启之间的快照，旧行展开状态不能跟到新实例。
	p.Events() <- domain.SessionEvent{SessionID: "shared", Source: "Codex", SourceID: r[0].SourceID,
		SourceInstanceID: r[0].SourceInstanceID + 10, AdapterKind: "codex", Timestamp: p.clock.Now(),
		Type: domain.EventRequestMetric, RequestMetric: &domain.RequestMetricPayload{RequestID: "r", Model: "gpt-5", InputTokens: 300}}
	restarted := p.GetSnapshot(p.ctx).ActiveSession.Requests
	if len(restarted) != 2 || restarted[0].RowKey == r[0].RowKey || restarted[1].RowKey != r[1].RowKey {
		t.Fatal("复启后行键未隔离", restarted)
	}
}
