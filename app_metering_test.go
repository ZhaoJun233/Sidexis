package main

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ZhaoJun233/sidexis/internal/domain"
	"github.com/ZhaoJun233/sidexis/internal/ingestion/codex"
	"github.com/ZhaoJun233/sidexis/internal/query"
)

func TestSharedSessionScopedReplay(t *testing.T) {
	for _, kind := range []string{"claude", "codex"} {
		t.Run(kind, func(t *testing.T) {
			cfg := sharedFixture(t, kind)
			cfg.Agents = cfg.Agents[:1]
			cfg.DND = true
			cfg.CustomPricing = []domain.ModelPricingRule{{Pattern: "sonnet", InputPerMTok: 4}}
			root := cfg.Agents[0].LogDir
			write := func(name, body string) {
				t.Helper()
				path := filepath.Join(root, name)
				if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(body+"\n"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			want, cost, current, window := int64(2200000), 22., int64(1000000), 1000000
			if kind == "claude" {
				write("projects/demo/shared.jsonl", `{"type":"cost-state","sessionId":"shared","totalCostUSD":21,"modelUsage":{"claude-sonnet-4":{"inputTokens":1000000,"costUSD":3},"claude-opus-4":{"inputTokens":1200000,"costUSD":18}}}
{"type":"assistant","sessionId":"shared","requestedModel":"claude-sonnet-4[1m]","message":{"model":"claude-sonnet-4","id":"m1","usage":{"input_tokens":1000000}}}
{"type":"cost-state","sessionId":"shared","modelUsage":{"claude-sonnet-4":{"contextWindow":1000000}}}`)
				write("projects/demo/shared/subagents/agent-worker.jsonl", `{"type":"cost-state","sessionId":"shared","totalCostUSD":3,"modelUsage":{"claude-sonnet-4":{"inputTokens":1000000,"costUSD":3,"contextWindow":200000}}}`)
			} else {
				want, cost, window = 1000000, 2.5, 2000000
				body := `{"type":"session_meta","payload":{"id":"shared"}}
{"type":"token_usage_record","payload":{"response_id":"r","model":"gpt-5-codex","input_tokens":1000000}}`
				for i := range 3 {
					body += fmt.Sprintf("\n"+`{"type":"event_msg","timestamp":%q,"payload":{"type":"token_count","info":{"model_context_window":2000000,"last_token_usage":{"input_tokens":1000000},"total_token_usage":{"input_tokens":1000000}}}}`, time.Now().Add(time.Duration(i)*time.Second).Format(time.RFC3339Nano))
				}
				write("sessions/rollout-usage.jsonl", body)
			}
			for i := range 2 {
				t.Run(fmt.Sprint(i), func(t *testing.T) {
					a, _ := newTestAppWithHome(t, t.TempDir(), cfg)
					deadline := time.Now().Add(8 * time.Second)
					for {
						v := a.GetSnapshot().ActiveSession
						if v != nil && len(v.Requests) == 1 && v.Context.CurrentTokens == current && v.Context.TotalInputTokens == want {
							if !v.Context.HasCost || v.Context.EstimatedCostUSD != cost || v.Context.WindowTokens != window {
								t.Fatal(v.Context)
							}
							return
						}
						if time.Now().After(deadline) {
							t.Fatal("冷启动计量未收齐", v)
						}
						time.Sleep(10 * time.Millisecond)
					}
				})
			}
		})
	}
}

func TestSharedSessionBillingBoundary(t *testing.T) {
	boundary := time.Date(2026, 12, 1, 0, 0, 0, 0, time.Local)
	before, after := boundary.Add(-time.Nanosecond), boundary.Add(time.Nanosecond)
	for _, terminal := range []time.Time{before, after} {
		for _, reverse := range []bool{false, true} {
			t.Run(fmt.Sprintf("today=%t/reverse=%t", terminal == after, reverse), func(t *testing.T) {
				cfg := sharedFixture(t, "codex")
				cfg.Agents = cfg.Agents[:1]
				root := cfg.Agents[0].LogDir
				usage := before
				if terminal == before {
					usage = after
				}
				lines := []string{
					fmt.Sprintf(`{"type":"token_usage_record","timestamp":%q,"payload":{"response_id":"r","model":"gpt-5-codex","input_tokens":1000000,"cached_input_tokens":500000,"status":"pending"}}`, usage.Format(time.RFC3339Nano)),
					fmt.Sprintf(`{"type":"event_msg","timestamp":%q,"payload":{"type":"error","response_id":"r","status_code":429}}`, terminal.Format(time.RFC3339Nano)),
				}
				if reverse {
					lines[0], lines[1] = lines[1], lines[0]
				}
				for i, line := range lines {
					path := filepath.Join(root, "sessions", fmt.Sprintf("rollout-%d.jsonl", i))
					if err := os.WriteFile(path, []byte(`{"type":"session_meta","payload":{"id":"shared"}}`+"\n"+line+"\n"), 0600); err != nil {
						t.Fatal(err)
					}
					if err := os.Chtimes(path, before, before); err != nil {
						t.Fatal(err)
					}
				}
				n, tokens, cost := 1, int64(1000000), 1.375
				if terminal == before {
					n, tokens, cost = 0, 0, 0
				}
				rows, err := codex.ScanHistoricalRequests(t.Context(), root, "codex", boundary, nil)
				if err != nil || len(rows) != n || n == 1 && (rows[0].CostUSD != cost || !rows[0].CompletedAt.Equal(terminal)) {
					t.Fatal(rows, err)
				}
				svc := query.NewService(query.Options{Clock: func() time.Time { return boundary.Add(time.Hour) }})
				for _, period := range []string{"daily", "monthly"} {
					for _, scope := range []string{"global", "a"} {
						u, err := svc.ComputeBudgetUsage(t.Context(), cfg, period, scope)
						if err != nil || u.Truncated || u.TotalTokens != tokens || u.CostUSD != cost {
							t.Fatal(period, scope, u, err)
						}
					}
				}
			})
		}
	}
}

func TestSharedSessionInputAllocation(t *testing.T) {
	for _, mode := range []string{"late", "reverse", "zero", "write", "evicted", "pending", "rate", "evicted-pending", "zero-pending", "zero-rate", "error-first", "error-last", "meta-first", "meta-last", "turn-last", "usage-first", "usage-last", "evicted-error", "evicted-midnight", "switch-first", "switch-last", "unknown-first", "unknown-last", "late-model", "late-blank", "overflow"} {
		t.Run(mode, func(t *testing.T) {
			cfg := sharedFixture(t, "codex")
			cfg.Agents = cfg.Agents[:1]
			cfg.DND = true
			var log strings.Builder
			const model = `,"model":"gpt-5-codex"`
			meta := ""
			if strings.HasPrefix(mode, "meta-") || mode == "evicted-error" {
				meta = model
			}
			log.WriteString(`{"type":"session_meta","payload":{"id":"shared"` + meta + "}}\n")
			if mode == "turn-last" {
				log.WriteString(`{"type":"turn_context","payload":{"model":"gpt-5-codex"}}` + "\n")
			}
			base := time.Now().Truncate(time.Second)
			if mode == "evicted-midnight" {
				base = time.Date(base.Year(), base.Month(), base.Day(), 0, 0, 0, 0, time.Local).Add(-time.Millisecond)
			}
			row := func(id string, offset int, n int64, cache string) {
				fmt.Fprintf(&log, `{"type":"token_usage_record","timestamp":%q,"payload":{"response_id":%q,"model":"gpt-5-codex","input_tokens":%d%s}}`+"\n", base.Add(time.Duration(offset)*time.Microsecond).Format(time.RFC3339Nano), id, n, cache)
			}
			const read = `,"cached_input_tokens":500000`
			want, cost := int64(1000000), 1.375
			status, completed := "", base.UnixMilli()
			switch mode {
			case "error-first", "error-last", "meta-first", "meta-last", "turn-last", "usage-first", "usage-last", "evicted-error", "evicted-midnight", "switch-first", "switch-last", "unknown-first", "unknown-last", "late-model", "late-blank":
				at := base.Add(2 * time.Millisecond)
				status, completed = "rate_limited", at.UnixMilli()
				failure := fmt.Sprintf(`{"type":"event_msg","timestamp":%q,"payload":{"type":"error","response_id":"r","model":"gpt-5-codex","status_code":429,"message":"rate limit"}}`+"\n", at.Format(time.RFC3339Nano))
				if !strings.HasPrefix(mode, "error-") {
					failure = strings.Replace(failure, model, "", 1)
				}
				if strings.HasPrefix(mode, "switch-") || strings.HasPrefix(mode, "unknown-") {
					next := "gpt-4.1"
					if strings.HasPrefix(mode, "unknown-") {
						next = "unknown-model"
					}
					failure = fmt.Sprintf(`{"type":"turn_context","payload":{"model":%q}}`+"\n", next) + failure
				}
				if mode == "late-model" || mode == "late-blank" {
					if mode == "late-model" {
						failure = strings.Replace(failure, `"event_msg"`, `"token_usage_record"`, 1)
					}
					log.WriteString(failure)
					if mode == "late-blank" {
						fmt.Fprintf(&log, `{"type":"token_usage_record","timestamp":%q,"payload":{"response_id":"r","status":"pending"}}`+"\n", base.Add(time.Millisecond).Format(time.RFC3339Nano))
					}
					row("r", 0, 1000000, read+`,"status":"pending"`)
				} else if strings.HasSuffix(mode, "-first") {
					log.WriteString(failure)
					row("r", 0, 1000000, read)
				} else {
					row("r", 0, 1000000, read+`,"status":"pending"`)
					log.WriteString(failure)
				}
				if strings.HasPrefix(mode, "evicted-") {
					for i := range 500 {
						row(fmt.Sprint(i), i+2001, 1, "")
					}
					want += 500
					cost += 0.00125
				}
			case "reverse":
				row("r", 1, 1000000, read)
				row("r", 2, 1000000, "")
			case "pending", "rate", "evicted-pending", "zero-pending", "zero-rate":
				first := int64(1000000)
				if mode == "zero-pending" || mode == "zero-rate" {
					first = 0
				}
				if mode != "evicted-pending" {
					status = "ok"
				}
				row("r", 0, first, `,"status":"completed"`)
				if mode == "evicted-pending" {
					for i := range 500 {
						row(fmt.Sprint(i), i+1, 1, "")
					}
					want += 500
					cost += 0.00125
				}
				if mode == "rate" || mode == "zero-rate" {
					row("r", 0, 1000000, read+`,"status_code":429`)
				} else {
					row("r", 2000, 1000000, read+`,"status":"pending"`)
				}
			case "overflow":
				row("x", 1, math.MaxInt64, "")
				row("y", 2, math.MaxInt64, "")
			default:
				first := ""
				if mode == "zero" {
					first = `,"cached_input_tokens":0`
				}
				row("r", 1, 1000000, first)
				if mode == "evicted" {
					for i := range 500 {
						row(fmt.Sprint(i), i+2, 1, "")
					}
					want += 500
					cost += 0.00125
				}
				row("r", 0, 1000000, read)
				row("r", 0, 1000000, read)
				if mode == "write" {
					row("r", 1, 1000000, `,"cache_write_input_tokens":200000`)
				}
			}
			if err := os.WriteFile(filepath.Join(cfg.Agents[0].LogDir, "sessions", "rollout-usage.jsonl"), []byte(log.String()), 0600); err != nil {
				t.Fatal(err)
			}
			a, _ := newTestAppWithHome(t, t.TempDir(), cfg)
			deadline := time.Now().Add(10 * time.Second)
			for {
				v := a.GetSnapshot().ActiveSession
				if v != nil {
					m := v.Context
					if mode == "overflow" && m.TokensSaturated {
						break
					}
					waitingForError := status == "rate_limited" && len(v.Requests) == 1 && v.Requests[0].Status == "unknown"
					if !waitingForError && m.TotalCacheReadTokens == 500000 && m.TotalInputTokens+m.TotalCacheReadTokens+m.TotalCacheCreationTokens == want && (mode != "write" || m.TotalCacheCreationTokens == 200000) {
						if !m.HasCost || math.Abs(m.EstimatedCostUSD-cost) > 1e-7 {
							t.Fatal(m)
						}
						if strings.HasPrefix(mode, "evicted") {
							if len(v.Requests) != 500 || domain.ComputeQueryKPI(v.Requests).TotalTokens != 500 {
								t.Fatal("旧请求挤入明细")
							}
						} else if len(v.Requests) != 1 || v.Requests[0].Model != "gpt-5-codex" || v.Requests[0].CacheReadTokens != 500000 || math.Abs(v.Requests[0].CostUSD-cost) > 1e-7 {
							t.Fatal(v.Requests)
						} else if status != "" && (v.Requests[0].Status != status || v.Requests[0].TimestampMs != completed) {
							t.Fatal("补报改变完成状态或时间", v.Requests[0])
						}
						break
					}
				}
				if time.Now().After(deadline) {
					t.Fatalf("未收齐 %s", mode)
				}
				time.Sleep(10 * time.Millisecond)
			}
			a.mu.Lock()
			active := a.cfg.Clone()
			a.mu.Unlock()
			for _, svc := range []*query.Service{query.NewService(query.Options{}), a.querySvc} {
				current := cfg
				if svc == a.querySvc {
					current = active
				}
				if status != "" {
					for _, window := range []string{query.RangeToday, query.Range7Days} {
						result, err := svc.Query(t.Context(), current, window, "shared", true)
						n := 1
						if mode == "evicted-error" || mode == "evicted-midnight" {
							n = 501
						}
						if err != nil || len(result.Items) != n {
							t.Fatal(window, err, len(result.Items))
						}
						r := result.Items[n-1]
						if r.ID != "r" || r.Model != "gpt-5-codex" || r.Status != status || r.TimestampMs != completed || r.InputTokens != 500000 || r.CacheReadTokens != 500000 || !r.HasCost || math.Abs(r.CostUSD-1.375) > 1e-7 {
							t.Fatal(window, r)
						}
					}
				}
				for _, period := range []string{"daily", "monthly"} {
					for _, scope := range []string{"global", "a"} {
						u, err := svc.ComputeBudgetUsage(t.Context(), current, period, scope)
						if err != nil || u.Truncated || u.TokenOverflow != (mode == "overflow") || !u.TokenOverflow && (u.TotalTokens != want || math.Abs(u.CostUSD-cost) > 1e-7) {
							t.Fatal(period, scope, u, err)
						}
					}
				}
			}
		})
	}
}
