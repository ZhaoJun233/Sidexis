package hub

import (
	"fmt"
	"strings"
	"testing"

	"github.com/ZhaoJun233/sidexis/internal/config"
	"github.com/ZhaoJun233/sidexis/internal/domain"
	"github.com/ZhaoJun233/sidexis/internal/ingestion/claude"
	"github.com/ZhaoJun233/sidexis/internal/ingestion/codex"
)

func (p *projectionFixture) claudeRow(t *testing.T, child, raw string) {
	t.Helper()
	events := claude.ParseTranscriptLineWithCorrelator([]byte(raw), claude.LineContext{SessionID: "shared", SubagentID: child}, claude.NewRequestCorrelator())
	if len(events) == 0 {
		t.Fatal(raw)
	}
	for _, ev := range events {
		if ev.SubagentID != child {
			t.Fatal(ev)
		}
		p.send("a", ev)
	}
}

func TestSharedSessionBillingScope(t *testing.T) {
	const child = `{"type":"cost-state","totalCostUSD":3,"modelUsage":{"claude-sonnet-4[200k]":{"inputTokens":1000000,"costUSD":3,"contextWindow":200000}}}`
	const parent = `{"type":"cost-state","totalCostUSD":21,"modelUsage":{"claude-sonnet-4":{"inputTokens":1000000,"costUSD":3},"claude-opus-4":{"inputTokens":1200000,"costUSD":18}}}`
	const reply = `{"type":"assistant","requestedModel":"gateway/other[1m]","message":{"id":"msg","model":"claude-sonnet-4","usage":{"input_tokens":1000000}}}`
	for _, order := range []string{"pcr", "rcp", "cpr", "rpc"} {
		for _, sub := range []string{"", "worker"} {
			p := newProjection(t)
			for _, k := range order {
				switch k {
				case 'c':
					p.claudeRow(t, "worker", child)
				case 'p':
					p.claudeRow(t, "", parent)
				case 'r':
					p.claudeRow(t, sub, reply)
				}
			}
			p.claudeRow(t, "worker", child)
			for _, pattern := range []string{"claude-sonnet-4", "sonnet", ""} {
				cfg := config.DefaultConfig()
				want := 21.
				if pattern != "" {
					cfg.CustomPricing = []domain.ModelPricingRule{{Pattern: pattern, InputPerMTok: 4}}
					want = 22
				}
				p.UpdateConfig(p.ctx, cfg)
				v := p.GetSnapshot(p.ctx).ActiveSession
				if len(v.Requests) != 1 || v.Requests[0].Model != "claude-sonnet-4" || v.Context.TotalInputTokens != 2200000 || !v.Context.HasCost || v.Context.EstimatedCostUSD != want || (sub == "") != (v.Context.WindowTokens == 1000000) {
					t.Fatal(order, sub, v.Context, v.Requests)
				}
			}
			p.retire("a")
			if p.GetSnapshot(p.ctx).ActiveSession != nil {
				t.Fatal("退休残留")
			}
		}
	}
	for _, name := range []string{"claude-sonnet-4-5", "vendor/claude-sonnet-4", "vendor[1m]/claude-sonnet-4"} {
		if domain.BillingModel(name) != name || usageModel(name, []domain.ModelUsage{{Model: "claude-sonnet-4"}}) != name {
			t.Fatal(name)
		}
	}
}

func TestSharedSessionSparseSnapshots(t *testing.T) {
	const full = `{"type":"cost-state","totalCostUSD":21,"modelUsage":{"claude-sonnet-4":{"inputTokens":1000000,"costUSD":3},"claude-opus-4":{"inputTokens":1200000,"costUSD":18}}}`
	const fee = `{"type":"cost-state","totalCostUSD":21}`
	const window = `{"type":"cost-state","modelUsage":{"claude-sonnet-4":{"contextWindow":1000000}}}`
	const reply = `{"type":"assistant","message":{"id":"m1","model":"claude-sonnet-4","usage":{"input_tokens":1000000}}}`
	for _, order := range []string{"fa", "af", "fqa", "fw", "fca"} {
		p := newProjection(t)
		for _, k := range order {
			switch k {
			case 'c':
				p.claudeRow(t, "worker", `{"type":"cost-state","modelUsage":{"claude-sonnet-4":{"inputTokens":1000000}}}`)
			case 'q':
				p.claudeRow(t, "", reply)
			case 'f':
				p.claudeRow(t, "", full)
			case 'a':
				p.claudeRow(t, "", fee)
			case 'w':
				p.claudeRow(t, "", window)
			}
		}
		for _, custom := range []bool{false, true, false} {
			cfg := config.DefaultConfig()
			known, cost := true, 21.
			if custom {
				cfg.CustomPricing = []domain.ModelPricingRule{{Pattern: "sonnet", InputPerMTok: 4}}
				known, cost = order == "af" || order == "fw", 22
			}
			p.UpdateConfig(p.ctx, cfg)
			m := p.meter()
			if m.TotalInputTokens != 2200000 || m.HasCost != known || known && m.EstimatedCostUSD != cost || order == "fw" && m.WindowTokens != 1000000 {
				t.Fatal(order, custom, m)
			}
		}
	}
	for _, tc := range []struct {
		amount string
		cost   float64
	}{{`"totalCostUSD":0,`, 0}, {`"totalCostUSD":3,`, 3}, {"", 3}} {
		p := newProjection(t)
		p.claudeRow(t, "", reply)
		p.claudeRow(t, "", `{"type":"cost-state",`+tc.amount+`"modelUsage":{"claude-sonnet-4":{"inputTokens":1000000}}}`)
		if m := p.meter(); !m.HasCost || m.EstimatedCostUSD != tc.cost {
			t.Fatal(tc, m)
		}
		p.claudeRow(t, "", `{"type":"assistant","message":{"id":"m2","model":"claude-sonnet-4","usage":{"input_tokens":500000}}}`)
		if m := p.meter(); !m.HasCost || m.EstimatedCostUSD != tc.cost+1.5 {
			t.Fatal(tc, m)
		}
	}
}

func TestSharedSessionSnapshotRefresh(t *testing.T) {
	const full = `{"type":"cost-state","totalCostUSD":21,"modelUsage":{"claude-sonnet-4":{"inputTokens":1000000,"costUSD":3},"claude-opus-4":{"inputTokens":1200000,"costUSD":18}}}`
	const zero = `{"type":"cost-state","modelUsage":{"claude-sonnet-4":{"inputTokens":0,"contextWindow":1000000}}}`
	for _, tc := range []struct {
		name, first, next string
		tokens            int64
		price, custom     float64
	}{
		{"amount-to-models", `{"type":"cost-state","totalCostUSD":3}`, `{"type":"cost-state","modelUsage":{"claude-sonnet-4":{"inputTokens":1000000,"costUSD":3},"claude-opus-4":{"inputTokens":1200000,"costUSD":18}}}`, 2200000, 21, 22},
		{"new-costs", full, `{"type":"cost-state","modelUsage":{"claude-sonnet-4":{"inputTokens":1000000,"costUSD":3},"claude-opus-4":{"inputTokens":2000000,"costUSD":30}}}`, 3000000, 33, 34},
		{"growth", full, `{"type":"cost-state","modelUsage":{"claude-sonnet-4":{"inputTokens":2000000},"claude-opus-4":{"inputTokens":1200000}}}`, 3200000, 24, 26},
		{"partial-zero", full, `{"type":"cost-state","modelUsage":{"claude-sonnet-4":{"inputTokens":1000000,"costUSD":0},"claude-opus-4":{"inputTokens":1200000}}}`, 2200000, 18, 22},
		{"zero-window", full, zero, 2200000, 21, 22},
		{"zero-window-with-totalCost-21", full, `{"totalCostUSD":21,` + zero[1:], 2200000, 21, -1},
		{"zero-window-with-totalCost-0", full, `{"totalCostUSD":0,` + zero[1:], 2200000, 0, -1},
		{"initial-zero", "", zero, 0, 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := newProjection(t)
			if tc.first != "" {
				p.claudeRow(t, "", tc.first)
			}
			p.claudeRow(t, "", tc.next)
			for _, custom := range []bool{false, true, false} {
				cfg, want := config.DefaultConfig(), tc.price
				if custom {
					cfg.CustomPricing = []domain.ModelPricingRule{{Pattern: "sonnet", InputPerMTok: 4}}
					want = tc.custom
				}
				p.UpdateConfig(p.ctx, cfg)
				m := p.meter()
				if m.TotalInputTokens != tc.tokens || m.HasCost != (want >= 0) || m.HasCost && m.EstimatedCostUSD != want || strings.Contains(tc.next, `"contextWindow"`) && m.WindowTokens != 1000000 {
					t.Fatal(custom, m)
				}
			}
		})
	}
}

func TestSharedSessionLastAllocation(t *testing.T) {
	const read = `,"cached_input_tokens":500000`
	const total = `,"total_token_usage":{"input_tokens":1000000,"cached_input_tokens":500000}`
	for _, mode := range []string{"last-only", "last-detail", "last-total", "total-last", "native", "two"} {
		p := newProjection(t)
		tracker := codex.NewRolloutTracker()
		send := func(raw string) {
			events, _ := codex.ParseRolloutLineWithTracker([]byte(raw), "a", "shared", "", p.clock.Now(), tracker)
			for _, ev := range events {
				p.send("a", ev)
			}
		}
		last := func(id, cache, cumulative string) {
			send(fmt.Sprintf(`{"type":"event_msg","payload":{"response_id":%q,"model":"gpt-5-codex","type":"token_count","info":{"last_token_usage":{"input_tokens":1000000%s}%s}}}`, id, cache, cumulative))
		}
		if mode != "last-only" && mode != "two" {
			send(`{"type":"token_usage_record","payload":{"response_id":"r","model":"gpt-5-codex","input_tokens":1000000,"cached_input_tokens":500000}}`)
		}
		if mode == "total-last" || mode == "native" {
			last("r", read, total)
		} else {
			last("r", "", "")
		}
		want, cost := int64(500000), 1.375
		switch mode {
		case "last-total", "native":
			last("r", read, total)
		case "total-last":
			last("r", "", "")
		case "two":
			last("r", read, "")
			last("s", read, "")
			want, cost = 1000000, 2.75
		default:
			last("r", read, "")
		}
		if m := p.meter(); m.CurrentTokens != 1000000 || m.TotalInputTokens != want || m.TotalCacheReadTokens != want || !m.HasCost || m.EstimatedCostUSD != cost {
			t.Fatal(mode, m)
		}
	}
}

func TestSharedSessionAmountEvidence(t *testing.T) {
	const reply = `{"type":"assistant","message":{"id":"m1","model":"claude-sonnet-4","usage":{"input_tokens":1000000}}}`
	for _, amount := range []int{0, 3} {
		for _, first := range []bool{true, false} {
			p := newProjection(t)
			fee := fmt.Sprintf(`{"type":"cost-state","totalCostUSD":%d}`, amount)
			if first {
				p.claudeRow(t, "", fee)
			}
			p.claudeRow(t, "", reply)
			if !first {
				p.claudeRow(t, "", fee)
			}
			for range 2 {
				if m := p.meter(); m.TotalInputTokens != 1000000 || !m.HasCost || m.EstimatedCostUSD != float64(amount) {
					t.Fatal(m)
				}
				p.claudeRow(t, "", fee)
			}
			cfg := config.DefaultConfig()
			cfg.CustomPricing = []domain.ModelPricingRule{{Pattern: "sonnet", InputPerMTok: 4}}
			p.UpdateConfig(p.ctx, cfg)
			if p.meter().HasCost {
				t.Fatal("仅总额不可分摊")
			}
			p.claudeRow(t, "", `{"type":"cost-state","totalCostUSD":3,"modelUsage":{"claude-sonnet-4":{"inputTokens":1000000,"costUSD":3}}}`)
			p.claudeRow(t, "", `{"type":"assistant","message":{"id":"m2","model":"claude-sonnet-4","usage":{"input_tokens":500000}}}`)
			if m := p.meter(); m.TotalInputTokens != 1500000 || !m.HasCost || m.EstimatedCostUSD != 6 {
				t.Fatal(m)
			}
		}
	}
}
