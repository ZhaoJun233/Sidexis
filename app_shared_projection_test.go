package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ZhaoJun233/sidexis/internal/config"
	"github.com/ZhaoJun233/sidexis/internal/domain"
	"github.com/ZhaoJun233/sidexis/internal/notify"
)

func sharedFixture(t *testing.T, kind string) config.Config {
	t.Helper()
	home := t.TempDir()
	for _, key := range []string{"HOME", "USERPROFILE", "APPDATA", "LOCALAPPDATA", "CODEX_HOME", "CLAUDE_CONFIG_DIR"} {
		t.Setenv(key, home)
	}
	cfg := config.DefaultConfig()
	cfg.Agents = nil
	for _, id := range []string{"a", "b"} {
		root := filepath.Join(home, id)
		if err := os.MkdirAll(filepath.Join(root, "sessions"), 0700); err != nil {
			t.Fatal(err)
		}
		cfg.Agents = append(cfg.Agents, domain.AgentSourceConfig{ID: id, Kind: kind, Name: "Codex", Enabled: true, LogDir: root})
	}
	return cfg
}

func TestSharedSessionColdUsage(t *testing.T) {
	for _, kind := range []string{"claude", "codex"} {
		t.Run(kind, func(t *testing.T) {
			cfg := sharedFixture(t, kind)
			cfg.CustomPricing = []domain.ModelPricingRule{{Pattern: "sonnet", InputPerMTok: 4}}
			wantTokens, wantUSD := int64(2200000), 22.0
			for i, agent := range cfg.Agents {
				path := filepath.Join(agent.LogDir, "projects", "demo", "shared.jsonl")
				line := `{"type":"cost-state","sessionId":"shared","totalCostUSD":18,"modelUsage":{"claude-sonnet-4":{"inputTokens":1000000,"costUSD":3},"claude-opus-4":{"inputTokens":1000000,"costUSD":15}}}`
				if i == 1 {
					line = `{"type":"cost-state","sessionId":"shared","totalCostUSD":3,"modelUsage":{"claude-opus-4":{"inputTokens":200000,"costUSD":3}}}`
				}
				if kind == "codex" {
					wantTokens, wantUSD = 3000000, 7.5
					path = filepath.Join(agent.LogDir, "sessions", "rollout-"+agent.ID+".jsonl")
					line = `{"type":"session_meta","payload":{"id":"shared"}}` + "\n" + fmt.Sprintf(`{"type":"token_usage_record","payload":{"response_id":"r","model":"gpt-5-codex","input_tokens":%d}}`, (i+1)*1000000)
				}
				if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(line+"\n"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			// 每次都从同一份只读日志新建应用，不沿用上一轮内存累计。
			for round := range 2 {
				t.Run(fmt.Sprint(round), func(t *testing.T) {
					a, _ := newTestAppWithHome(t, t.TempDir(), cfg)
					deadline := time.Now().Add(8 * time.Second)
					for {
						v := a.GetSnapshot().ActiveSession
						if v != nil && v.Context.TotalInputTokens == wantTokens {
							if !v.Context.HasCost || v.Context.EstimatedCostUSD != wantUSD || v.Context.CurrentTokens != 0 {
								t.Fatal(v.Context)
							}
							return
						}
						if time.Now().After(deadline) {
							t.Fatalf("冷启动累计未收齐：%+v", v)
						}
						time.Sleep(10 * time.Millisecond)
					}
				})
			}
		})
	}
}

func TestSharedSessionWindow(t *testing.T) {
	for _, first := range []string{"a", "b"} {
		for _, equal := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/equal=%v", first, equal), func(t *testing.T) {
				cfg := sharedFixture(t, "codex")
				other := "b"
				if first == "b" {
					other = "a"
				}
				for i := range cfg.Agents {
					cfg.Agents[i].Enabled = filepath.Base(cfg.Agents[i].LogDir) == first
				}
				a, _ := newTestAppWithHome(t, t.TempDir(), cfg)
				base := time.Now().Truncate(time.Millisecond).Add(-time.Minute)
				send := func(id string, i int) {
					ts := base.Add(time.Duration(i*2)*time.Millisecond + 900*time.Microsecond)
					if id == "b" {
						ts = ts.Add(200 * time.Microsecond)
						if i == 299 {
							ts = ts.Add(time.Millisecond)
							if equal {
								ts = ts.Add(800 * time.Microsecond)
							}
						}
					}
					n := int64(1)
					if i == 300 && id == "a" {
						n = 110000
					}
					a.hub.Events() <- domain.SessionEvent{SessionID: "shared", Source: "Codex", SourceID: id, SourceInstanceID: a.runningAgents[id].instance, AdapterKind: "codex", Type: domain.EventRequestMetric, RequestMetric: &domain.RequestMetricPayload{RequestID: fmt.Sprint(id, i), CompletedAt: ts, Model: "gpt-5", Status: "ok", InputTokens: n}}
				}
				fill := func(id string, single bool) {
					for i := 0; i < 550; i++ {
						send(id, i)
						if single && (i == 499 || i == 500) {
							rows := a.hub.GetAllSessionRequests(t.Context(), "shared")
							if len(rows) != 500 || rows[0].ID != fmt.Sprint(id, i-499) {
								t.Fatal(i, len(rows), rows[0].ID)
							}
						}
					}
				}
				fill(first, true)
				enable := func(id string, on bool) {
					if _, err := a.SetAgentEnabled(id, on); err != nil {
						t.Fatal(err)
					}
				}
				enable(other, true)
				fill(other, false)
				check := func() {
					t.Helper()
					assertCurrentUsage(t, a, 110499)
					v := a.GetSnapshot().ActiveSession.Requests
					if len(v) != 500 || v[0].ID != "a300" {
						t.Fatal(len(v), v[0])
					}
				}
				check()
				send("b", 299)
				send("a", 1)
				check()
				enable("b", false)
				assertCurrentUsage(t, a, 110499)
				enable("b", true)
				fill("b", false)
				check()
			})
		}
	}
}

func TestSharedSessionNotifier(t *testing.T) {
	cfg := sharedFixture(t, "codex")
	cfg.Agents[0].Enabled = false
	cfg.DND = false
	path := filepath.Join(t.TempDir(), "config.json")
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	check(config.Save(path, cfg))
	file := func(id string) string {
		return filepath.Join(os.Getenv("HOME"), id, "sessions", "rollout-"+id+".jsonl")
	}
	usage := func(n int) string {
		return fmt.Sprintf(`{"type":"event_msg","timestamp":%q,"payload":{"type":"token_count","info":{"model_context_window":200000,"last_token_usage":{"input_tokens":%d}}}}`+"\n", time.Now().Format(time.RFC3339Nano), n)
	}
	for _, id := range []string{"a", "b"} {
		text := fmt.Sprintf(`{"type":"session_meta","timestamp":%q,"payload":{"id":"shared"}}`+"\n", time.Now().Format(time.RFC3339Nano))
		if id == "a" {
			text += usage(164000)
			for i := 1; i <= 4; i++ {
				text += fmt.Sprintf(`{"type":"event_msg","timestamp":%q,"payload":{"type":"error","message":"alpha-%d"}}`+"\n", time.Now().Format(time.RFC3339Nano), i)
			}
		}
		check(os.WriteFile(file(id), []byte(text), 0600))
	}
	ctx, cancel := context.WithTimeout(t.Context(), 22*time.Second)
	defer cancel()
	out := make(chan string, 16)
	a := &App{cfgPath: path, disableNative: true, driver: &fakeWindowDriver{}}
	a.notifier = notify.New(notify.Options{SendToast: func(_ context.Context, p string) error { out <- p; return nil }})
	a.startup(ctx)
	defer a.shutdown(ctx)
	wait := func(source string, cur int64, errors int) {
		t.Helper()
		for {
			v := a.GetSnapshot().ActiveSession
			if v != nil && v.SourceID == source && v.Context.CurrentTokens == cur && v.ErrorCount == errors {
				return
			}
			check(ctx.Err())
			time.Sleep(15 * time.Millisecond)
		}
	}
	wait("b", 0, 0)
	_, err := a.SetAgentEnabled("a", true)
	check(err)
	a.focusSessionFromProtocol("shared")
	wait("a", 164000, 4)
	_, err = a.SetAgentEnabled("b", false)
	check(err)
	f, err := os.OpenFile(file("a"), os.O_APPEND|os.O_WRONLY, 0600)
	check(err)
	_, err = f.WriteString(usage(176000))
	check(f.Close())
	check(err)
	wait("a", 176000, 4)
	var all string
	for i := 0; i < 3; i++ {
		select {
		case msg := <-out:
			if !strings.Contains(msg, "sidexis://session/shared") {
				t.Fatal(msg)
			}
			all += msg
		case <-ctx.Done():
			t.Fatal(ctx.Err(), all)
		}
	}
	if strings.Count(all, "上下文接近") != 1 || !strings.Contains(all, "alpha-1") || !strings.Contains(all, "3 条") || !strings.Contains(all, "alpha-4") || !a.GetSnapshot().Pinned {
		t.Fatal(all)
	}
}
