package hub

import (
	"fmt"
	"math"
	"testing"

	"github.com/ZhaoJun233/sidexis/internal/config"
	"github.com/ZhaoJun233/sidexis/internal/domain"
	"github.com/ZhaoJun233/sidexis/internal/ingestion/claude"
)

func TestSharedSessionModelCoverage(t *testing.T) {
	for _, reverse := range []bool{false, true} {
		p := newProjection(t)
		p.native("b", "opus", 200000, 3)
		a, b := `"claude-sonnet-4":{"inputTokens":1000000,"costUSD":3}`, `"claude-opus-4":{"inputTokens":1000000,"costUSD":15}`
		if reverse {
			a, b = b, a
		}
		load := func(unknown bool) {
			raw := fmt.Sprintf(`{"type":"cost-state","totalCostUSD":18,"hasUnknownModelCost":%t,"modelUsage":{%s,%s}}`, unknown, a, b)
			events := claude.ParseTranscriptLine([]byte(raw), claude.LineContext{SessionID: "shared"})
			if len(events) != 1 || len(events[0].CostState.Models) != 2 {
				t.Fatal(events)
			}
			p.send("a", events[0])
		}
		check := func(input int64, amount float64, known bool) {
			t.Helper()
			m := p.meter()
			if m.TotalInputTokens != input || m.EstimatedCostUSD != amount || m.HasCost != known {
				t.Fatal(reverse, m)
			}
		}
		cfg := config.DefaultConfig()
		cfg.CustomPricing = []domain.ModelPricingRule{{Pattern: "sonnet", InputPerMTok: 4}}
		load(false)
		check(2200000, 21, true)
		p.UpdateConfig(p.ctx, cfg)
		load(false)
		check(2200000, 22, true)
		for _, name := range []string{"sonnet", "opus"} {
			for range 2 {
				p.send("a", domain.SessionEvent{Type: domain.EventRequestMetric, RequestMetric: &domain.RequestMetricPayload{RequestID: name, Model: name, InputTokens: 1000000, IsSubagent: name == "opus"}})
				check(2200000, 22, true)
			}
		}
		load(true)
		check(2200000, 0, false)
		load(false)
		p.UpdateConfig(p.ctx, config.DefaultConfig())
		check(2200000, 21, true)
		p.retire("a")
		check(200000, 3, true)
	}
}

func TestSharedSessionRequestEvidence(t *testing.T) {
	for _, counts := range []string{"", "a", "b", "ab"} {
		p := newProjection(t)
		for _, id := range "ab" {
			n := int64(id-'a'+1) * 1000000
			for _, x := range []int64{n / 2, n, n} {
				p.send(string(id), domain.SessionEvent{Type: domain.EventRequestMetric, RequestMetric: &domain.RequestMetricPayload{RequestID: "r", Model: "gpt-5-codex", InputTokens: x}})
			}
		}
		if p.meter().CurrentTokens != 0 {
			t.Fatal("逐笔不应修改当前水位")
		}
		for _, id := range counts {
			n := int64(id-'a'+1) * 1000000
			p.send(string(id), domain.SessionEvent{Type: domain.EventTokenUsage, TokenUsage: &domain.TokenUsagePayload{MessageID: "m", InputTokens: n}})
			p.native(string(id), "", n, 0)
		}
		if m := p.meter(); m.TotalInputTokens != 3000000 || !m.HasCost || m.EstimatedCostUSD != 7.5 {
			t.Fatal(counts, m)
		}
		p.retire("b")
		if m := p.meter(); m.TotalInputTokens != 1000000 || m.EstimatedCostUSD != 2.5 {
			t.Fatal(m)
		}
		p.Events() <- domain.SessionEvent{SessionID: "shared", SourceID: "b", Source: "Codex", AdapterKind: "codex", SourceInstanceID: 2000000000, Timestamp: p.clock.Now(), Type: domain.EventRequestMetric, RequestMetric: &domain.RequestMetricPayload{RequestID: "r", Model: "unknown", InputTokens: 7}}
		if m := p.meter(); m.TotalInputTokens != 1000007 || m.HasCost {
			t.Fatal(m)
		}
	}
	p := newProjection(t)
	for i := range 501 {
		p.send("a", domain.SessionEvent{Type: domain.EventRequestMetric, RequestMetric: &domain.RequestMetricPayload{RequestID: fmt.Sprint(i), Model: "unknown", InputTokens: 1, CacheReadTokens: 2, CacheCreationTokens: 3, OutputTokens: 4}})
	}
	if m := p.meter(); m.HasCost || m.TotalInputTokens != 501 || m.TotalCacheReadTokens != 1002 || m.TotalCacheCreationTokens != 1503 || m.TotalOutputTokens != 2004 {
		t.Fatal(m)
	}
	for _, src := range []string{"a", "b"} {
		p.send(src, domain.SessionEvent{Type: domain.EventRequestMetric, RequestMetric: &domain.RequestMetricPayload{RequestID: "max", InputTokens: math.MaxInt64}})
	}
	if m := p.meter(); !m.TokensSaturated || m.TotalInputTokens != domain.MaxExactTokens {
		t.Fatal(m)
	}
}

func TestSharedSessionCompactScope(t *testing.T) {
	for _, mode := range []string{"other", "child", "main", "no-count", "fall"} {
		p := newProjection(t)
		usage := func(n int64) {
			p.send("a", domain.SessionEvent{Type: domain.EventTokenUsage, TokenUsage: &domain.TokenUsagePayload{InputTokens: n}})
		}
		usage(164000)
		p.meter()
		if len(p.notices) != 1 || (<-p.notices).Kind != domain.AlertRedline {
			t.Fatal(mode)
		}
		src, sub, post := "a", "", int64(1200)
		switch mode {
		case "other":
			src = "b"
		case "child":
			sub = "worker"
		case "no-count":
			post = 0
		}
		if mode == "fall" {
			usage(90000)
		} else {
			p.send(src, domain.SessionEvent{Type: domain.EventCompact, SubagentID: sub, Compact: &domain.CompactPayload{PostTokens: post}})
		}
		p.retire("b")
		v := p.GetSnapshot(p.ctx).ActiveSession
		if mode == "child" && (len(v.Logs) == 0 || v.Logs[len(v.Logs)-1].SubagentID != "worker") {
			t.Fatal(v.Logs)
		}
		if (mode == "main" || mode == "no-count") != (v.Context.CompactCount == 1) {
			t.Fatal(mode, v.Context)
		}
		if mode != "fall" && (mode == "main") != (v.Context.CurrentTokens == 1200) {
			t.Fatal(mode, v.Context)
		}
		usage(176000)
		p.meter()
		want := 1
		if mode == "other" || mode == "child" {
			want = 0
		}
		if len(p.notices) != want {
			t.Fatal(mode, len(p.notices))
		}
	}
}
