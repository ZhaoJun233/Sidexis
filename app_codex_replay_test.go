package main

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ZhaoJun233/sidexis/internal/config"
	"github.com/ZhaoJun233/sidexis/internal/domain"
	"github.com/ZhaoJun233/sidexis/internal/hub"
	"github.com/ZhaoJun233/sidexis/internal/ingestion/codex"
	"github.com/ZhaoJun233/sidexis/internal/query"
)

// 同一批原始行分别交给实时解析器和磁盘扫描，固定零点以同时验证日界、月界。
type codexReplay struct {
	cfg      config.Config
	live     *hub.Hub
	clock    func() time.Time
	trackers map[int]*codex.RolloutTracker
}

func newCodexReplay(t *testing.T, day time.Time) *codexReplay {
	return newMeterReplay(t, day, nil)
}

func newMeterReplay(t *testing.T, day time.Time, alerts chan domain.AlertEvent) *codexReplay {
	cfg := sharedFixture(t, "codex")
	cfg.Agents = cfg.Agents[:1]
	cfg.PrivacyMode = false
	if alerts != nil {
		cfg.DND = false
	}
	now := func() time.Time { return day.Add(time.Hour) }
	h := hub.New(hub.Options{InitialConfig: cfg, Clock: now, AlertsOut: alerts})
	go h.Run(t.Context())
	return &codexReplay{cfg, h, now, make(map[int]*codex.RolloutTracker)}
}

func (r *codexReplay) append(t *testing.T, file int, lines ...string) {
	t.Helper()
	path := filepath.Join(r.cfg.Agents[0].LogDir, "sessions", fmt.Sprintf("rollout-%d.jsonl", file))
	if r.trackers[file] == nil {
		r.trackers[file] = codex.NewRolloutTracker()
		lines = append([]string{`{"type":"session_meta","payload":{"id":"shared"}}`}, lines...)
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.WriteString(strings.Join(lines, "\n") + "\n")
	if e := f.Close(); e != nil {
		t.Fatal(e)
	}
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range lines {
		events, _ := codex.ParseRolloutLineWithTracker([]byte(line), "Codex", "shared", path, r.clock(), r.trackers[file])
		for _, ev := range events {
			ev.SetAdapterIdentity("codex", "a")
			r.live.Events() <- ev
		}
	}
}

func codexLine(at time.Time, kind, payload string) string {
	return fmt.Sprintf(`{"type":%q,"timestamp":%q,"payload":{%s}}`, kind, at.Format(time.RFC3339Nano), payload)
}

func (r *codexReplay) fill(t *testing.T, at time.Time, start, end int, model string) {
	var lines []string
	for i := start; i < end; i++ {
		lines = append(lines, codexLine(at.Add(time.Duration(i)*time.Nanosecond), "token_usage_record", fmt.Sprintf(`"response_id":"f%03d","model":%q,"input_tokens":1,"duration_ms":100,"time_to_first_token_ms":5`, i, model)))
	}
	r.append(t, 0, lines...)
}

func (r *codexReplay) checkBudget(t *testing.T, tokens int64, price float64, missing int, check func([]domain.RequestMetricView)) {
	t.Helper()
	for _, provider := range []query.LiveRequestProvider{nil, r.live.GetAllSessionRequests} {
		svc := query.NewService(query.Options{Clock: r.clock, LiveProvider: provider})
		q, err := svc.Query(t.Context(), r.cfg, query.RangeToday, "shared", true)
		if err != nil || q.Truncated {
			t.Fatal(err, q.Truncated)
		}
		check(q.Items)
		for _, period := range []string{"daily", "monthly"} {
			for _, scope := range []string{"global", "a"} {
				u, err := svc.ComputeBudgetUsage(t.Context(), r.cfg, period, scope)
				if err != nil || u.Truncated || u.TotalTokens != tokens || math.Abs(u.CostUSD-price) > 1e-9 || u.UnknownCostRequests != missing {
					t.Fatal(period, scope, u, err)
				}
			}
		}
	}
}

func TestCodexTurnModelAfterSupplement(t *testing.T) {
	day := time.Date(2026, 1, 2, 0, 0, 0, 0, time.Local)
	line := func(sec int, payload string) string {
		return codexLine(day.Add(time.Duration(sec)*time.Second), "token_usage_record", `"response_id":"r","input_tokens":50000,`+payload)
	}
	pending := line(1, `"model":"gpt-5-codex","status":"pending"`)
	failure := line(2, `"status_code":429`)
	primary := line(2, `"model":"gpt-5-codex","status":"completed"`)
	old := codexLine(day, "turn_context", `"model":"gpt-5-codex"`)
	current := codexLine(day.Add(4*time.Second), "turn_context", `"model":"gpt-4.1"`)
	completion := codexLine(day.Add(5*time.Second), "event_msg", `"type":"task_complete","response_id":"r","duration_ms":1500,"time_to_first_token_ms":40`)
	equal := codexLine(day.Add(2*time.Second), "turn_context", `"model":"gpt-4.1"`)
	newRequest := codexLine(day.Add(4*time.Second), "token_usage_record", `"response_id":"new","model":"gpt-4.1","input_tokens":20000`)
	usage := codexLine(day.Add(6*time.Second), "event_msg", `"type":"token_count","info":{"last_token_usage":{"input_tokens":90000},"total_token_usage":{"input_tokens":90000}}`)
	for _, tc := range []struct {
		name   string
		lines  []string
		status string
	}{
		{"equal-pending", []string{failure, equal, pending}, "rate_limited"},
		{"equal-reverse", []string{pending, equal, failure}, "rate_limited"},
		{"equal-timing", []string{primary, equal, completion}, "ok"},
		{"equal-replay", []string{primary, equal, primary}, "ok"},
		{"new-request", []string{old, primary, newRequest, completion}, "ok"},
		{"estimated-header", []string{`{"type":"session_meta","payload":{"id":"shared","model":"gpt-5-codex"}}`, primary, newRequest, primary}, "ok"},
		{"pending", []string{failure, current, pending}, "rate_limited"},
		{"reverse", []string{pending, current, failure}, "rate_limited"},
		{"replay", []string{primary, current, primary}, "ok"},
		{"timing", []string{primary, current, completion}, "ok"},
		{"inferred", []string{old, line(2, `"status":"completed"`), current, completion}, "ok"},
		{"untimed", []string{`{"type":"session_meta","payload":{"id":"shared","model":"gpt-5-codex"}}`, primary, current, completion}, "ok"},
		{"later", []string{primary, current, line(5, `"model":"gpt-5-codex","status":"completed"`), completion}, "ok"},
	} {
		for _, window := range []int{100_000, 1_000_000} {
			t.Run(fmt.Sprintf("%s/%d", tc.name, window), func(t *testing.T) {
				cfg := sharedFixture(t, "codex")
				cfg.Agents = cfg.Agents[:1]
				cfg.DND, cfg.PrivacyMode = false, false
				cfg.ModelWindowOverrides = map[string]int{"gpt-4.1": window, "gpt-5-codex": 1_100_000 - window}
				now := func() time.Time { return day.Add(time.Hour) }
				alerts := make(chan domain.AlertEvent, 10)
				h := hub.New(hub.Options{InitialConfig: cfg, Clock: now, AlertsOut: alerts})
				go h.Run(t.Context())
				r := &codexReplay{cfg, h, now, make(map[int]*codex.RolloutTracker)}
				r.append(t, 0, tc.lines...)
				r.append(t, 0, usage)
				v := h.GetSnapshot(t.Context()).ActiveSession
				red := 0
				for len(alerts) > 0 {
					if (<-alerts).Kind == domain.AlertRedline {
						red++
					}
				}
				wantRed := 0
				if window == 100_000 {
					wantRed = 1
				}
				c := v.Context
				if v.Model != "gpt-4.1" || c.WindowTokens != window || c.Ratio != 90000/float64(window) || red != wantRed || !c.HasCost || math.Abs(c.EstimatedCostUSD-0.225) > 1e-9 {
					t.Errorf("model=%s context=%+v red=%d", v.Model, c, red)
				}
				wantRows := 1
				if slices.Contains(tc.lines, newRequest) {
					wantRows++
				}
				if len(v.Requests) != wantRows {
					t.Fatal(v.Requests)
				}
				row := v.Requests[0]
				if row.ID != "r" || row.Model != "gpt-5-codex" || string(row.Status) != tc.status || !row.HasCost || math.Abs(row.CostUSD-0.125) > 1e-9 || tc.lines[len(tc.lines)-1] == completion && (row.TTFTMs != 40 || row.TotalDurationMs != 1500) {
					t.Fatal(v.Requests)
				}
				r.append(t, 0, codexLine(day.Add(7*time.Second), "token_usage_record", `"response_id":"newer","model":"gpt-5-codex","input_tokens":1`))
				if got := h.GetSnapshot(t.Context()).ActiveSession.Model; got != "gpt-5-codex" {
					t.Fatal(got)
				}
			})
		}
	}
}

func TestCodexRequestPricingAcrossTurns(t *testing.T) {
	day := time.Date(2026, 1, 2, 0, 0, 0, 0, time.Local)
	old := codexLine(day, "turn_context", `"model":"gpt-5-codex"`)
	current := codexLine(day.Add(4*time.Second), "turn_context", `"model":"gpt-4.1"`)
	const tokens = `,"input_tokens":1000000,"cached_input_tokens":500000`
	const timing = `,"duration_ms":1500,"time_to_first_token_ms":40`
	line := func(sec int, fields string) string {
		return codexLine(day.Add(time.Duration(sec)*time.Second), "token_usage_record", `"response_id":"r","status":"completed"`+fields)
	}
	for _, tc := range []struct {
		name          string
		first, second []string
		model         string
		price         float64
	}{
		{"reverse", []string{old, current, line(6, timing), line(2, tokens)}, nil, "gpt-5-codex", 1.375},
		{"split", []string{old, line(2, tokens)}, []string{current, line(6, timing)}, "gpt-5-codex", 1.375},
		{"split-reverse", []string{current, line(6, timing)}, []string{old, line(2, tokens)}, "gpt-5-codex", 1.375},
		{"error", []string{old, line(2, tokens+timing), current, codexLine(day.Add(6*time.Second), "event_msg", `"type":"error","response_id":"r","status_code":429`)}, nil, "gpt-5-codex", 1.375},
		{"late-header", []string{current, old, line(2, tokens+timing)}, nil, "gpt-5-codex", 1.375},
		{"equal-header", []string{codexLine(day.Add(4*time.Second), "session_meta", `"id":"shared","model":"gpt-5-codex"`), current, line(5, tokens+timing)}, nil, "gpt-4.1", 1.875},
		{"timing", []string{old, line(2, tokens), current, line(6, timing)}, nil, "gpt-5-codex", 1.375},
		{"duplicate", []string{old, line(2, tokens), current, line(6, tokens+timing)}, nil, "gpt-5-codex", 1.375},
		{"explicit", []string{old, line(2, tokens), current, line(6, timing+`,"model":"gpt-4.1"`)}, nil, "gpt-4.1", 1.875},
		{"stale-header", []string{old, current, old, line(5, tokens+timing)}, nil, "gpt-4.1", 1.875},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newCodexReplay(t, day)
			r.append(t, 0, tc.first...)
			if tc.second != nil {
				r.append(t, 1, tc.second...)
			}
			check := func(rows []domain.RequestMetricView) {
				t.Helper()
				if len(rows) != 1 {
					t.Fatal(rows)
				}
				x := rows[0]
				status := domain.RequestOK
				if tc.name == "error" {
					status = domain.RequestRateLimited
				}
				if x.Model != tc.model || !x.HasCost || x.CostUSD != tc.price || x.Status != string(status) || x.TotalDurationMs != 1500 || x.TTFTMs != 40 {
					t.Fatal(x)
				}
			}
			v := r.live.GetSnapshot(t.Context()).ActiveSession
			if v.Model != "gpt-4.1" {
				t.Fatal(v.Model)
			}
			check(v.Requests)
			rows, err := codex.ScanHistoricalRequests(t.Context(), r.cfg.Agents[0].LogDir, "codex", day, nil)
			if err != nil {
				t.Fatal(err)
			}
			check(rows)
			r.checkBudget(t, 1000000, tc.price, 0, check)
		})
	}
}

func TestCodexLateTurnPricing(t *testing.T) {
	day := time.Date(2026, 1, 2, 0, 0, 0, 0, time.Local)
	line := func(sec int, kind, fields string) string {
		return codexLine(day.Add(time.Duration(sec)*time.Second), kind, fields)
	}
	base := line(0, "turn_context", `"model":"gpt-4.1"`)
	turn := line(2, "turn_context", `"model":"gpt-5-codex"`)
	usage := line(3, "token_usage_record", `"response_id":"r","status":"pending","input_tokens":1000000,"cached_input_tokens":500000`)
	failure := line(4, "event_msg", `"response_id":"r","type":"error","status_code":429`)
	metric := line(4, "token_usage_record", `"response_id":"r","status_code":429,"duration_ms":1500,"time_to_first_token_ms":40`)
	future := line(5, "turn_context", `"model":"gpt-4.1"`)
	for _, tc := range []struct {
		name  string
		lines []string
	}{
		{"ordered", []string{base, turn, usage, failure}},
		{"late-error", []string{base, usage, turn, failure, usage}},
		{"late-metric", []string{base, usage, turn, metric}},
		{"after-end", []string{base, usage, failure, future, turn}},
		{"other-file", []string{base, usage, failure}},
		{"default", []string{usage, `{"type":"turn_context","payload":{"model":"gpt-5-codex"}}`, failure}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newCodexReplay(t, day)
			r.append(t, 0, tc.lines...)
			if tc.name == "other-file" {
				r.append(t, 1, turn)
			}
			check := func(rows []domain.RequestMetricView) {
				t.Helper()
				if len(rows) != 1 || rows[0].Status != "rate_limited" || rows[0].Model != "gpt-5-codex" || !rows[0].HasCost || rows[0].CostUSD != 1.375 || rows[0].CacheReadTokens != 500000 {
					t.Fatal(rows)
				}
				if tc.name == "late-metric" && (rows[0].TotalDurationMs != 1500 || rows[0].TTFTMs != 40) {
					t.Fatal(rows)
				}
			}
			v := r.live.GetSnapshot(t.Context()).ActiveSession
			check(v.Requests)
			if v.Context.EstimatedCostUSD != 1.375 || tc.name == "after-end" && v.Model != "gpt-4.1" {
				t.Fatal(v.Context, v.Model)
			}
			rows, err := codex.ScanHistoricalRequests(t.Context(), r.cfg.Agents[0].LogDir, "codex", day, nil)
			if err != nil {
				t.Fatal(err)
			}
			check(rows)
			r.checkBudget(t, 1000000, 1.375, 0, check)
		})
	}
}

func TestCodexTrustedModelAndWindow(t *testing.T) {
	day := time.Date(2026, 1, 2, 0, 0, 0, 0, time.Local)
	old := codexLine(day, "session_meta", `"id":"shared","model":"gpt-5-codex","context_window":1000000`)
	current := codexLine(day.Add(10*time.Second), "session_meta", `"id":"shared","model":"gpt-4.1","context_window":100000`)
	fallback := `{"type":"session_meta","payload":{"id":"shared","model":"gpt-5-codex","context_window":1000000}}`
	for _, late := range []string{old, fallback} {
		r := newCodexReplay(t, day)
		r.append(t, 0, old, current, late)
		v := r.live.GetSnapshot(t.Context()).ActiveSession
		if v.Model != "gpt-4.1" || v.Context.WindowTokens != 100000 {
			t.Fatal(v.Model, v.Context)
		}
	}
	r := newCodexReplay(t, day)
	r.append(t, 0, codexLine(day, "event_msg", `"type":"error","response_id":"r","status_code":504`),
		codexLine(day, "token_usage_record", `"response_id":"r","model":"gpt-4.1","status_code":504,"input_tokens":100`))
	if v := r.live.GetSnapshot(t.Context()).ActiveSession; v.Model != "gpt-4.1" {
		t.Fatal(v.Model, v.Requests)
	}
}

func TestCodexWindowAndModelClocks(t *testing.T) {
	day := time.Date(2026, 1, 2, 0, 0, 0, 0, time.Local)
	const estimated = `{"type":"token_usage_record","payload":{"response_id":"r","model":"gpt-4.1","input_tokens":1000}}`
	const old = `{"type":"session_meta","payload":{"id":"shared","model":"gpt-5-codex"}}`
	confirm := codexLine(day.Add(time.Second), "token_usage_record", `"response_id":"r","model":"gpt-4.1","input_tokens":1000`)
	newer := codexLine(day.Add(2*time.Second), "turn_context", `"model":"gpt-5-codex"`)
	for _, tc := range []struct {
		name  string
		lines []string
		want  string
	}{
		{"confirm", []string{old, estimated, confirm, old}, "gpt-4.1"},
		{"other-owner", []string{estimated, strings.Replace(estimated, `"r"`, `"s"`, 1), confirm, old}, "gpt-5-codex"},
		{"later-turn", []string{estimated, newer, confirm}, "gpt-5-codex"},
		{"timing-only", []string{estimated, codexLine(day, "token_usage_record", `"response_id":"r","duration_ms":25`), old}, "gpt-5-codex"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newCodexReplay(t, day)
			r.append(t, 0, tc.lines...)
			if v := r.live.GetSnapshot(t.Context()).ActiveSession; v.Model != tc.want {
				t.Fatal(v.Model)
			}
		})
	}
	for _, window := range []int{100000, 1000000} {
		t.Run(fmt.Sprint(window), func(t *testing.T) {
			alerts := make(chan domain.AlertEvent, 8)
			r := newMeterReplay(t, day, alerts)
			stale := codexLine(day, "event_msg", fmt.Sprintf(`"type":"task_started","model_context_window":%d`, 1100000-window))
			refresh := codexLine(day.Add(3*time.Second), "session_meta", fmt.Sprintf(`"id":"shared","context_window":%d`, window))
			last := codexLine(day, "event_msg", fmt.Sprintf(`"type":"token_count","info":{"model_context_window":%d,"last_token_usage":{"input_tokens":90000}}`, 1100000-window))
			r.append(t, 0, stale, refresh, stale, confirm, last)
			v := r.live.GetSnapshot(t.Context()).ActiveSession
			if v.Model != "gpt-4.1" || v.Context.WindowTokens != window || v.Context.Ratio != 90000/float64(window) {
				t.Fatal(v.Model, v.Context)
			}
			red := false
			for len(alerts) > 0 {
				if (<-alerts).Kind == domain.AlertRedline {
					red = true
				}
			}
			if red != (window == 100000) {
				t.Fatal(red)
			}
		})
	}
}

func TestRolloutModelConfirmation(t *testing.T) {
	day := time.Date(2026, 1, 2, 0, 0, 0, 0, time.Local)
	const body = `"response_id":"q","model":"gpt-5-codex","input_tokens":1000`
	estimate := `{"type":"token_usage_record","payload":{` + body + `}}`
	confirm := codexLine(day.Add(4*time.Second), "token_usage_record", body)
	turn := func(n int) string {
		return codexLine(day.Add(time.Duration(n)*time.Second), "turn_context", `"model":"gpt-4.1"`)
	}
	for _, tc := range []struct {
		name          string
		first, second []string
		want          string
	}{
		{"direct", []string{confirm}, nil, "gpt-5-codex"},
		{"estimate", []string{estimate}, nil, "gpt-4.1"},
		{"repeat", []string{estimate, estimate, confirm, confirm}, nil, "gpt-5-codex"},
		{"replayed-header", []string{estimate}, []string{turn(0), confirm}, "gpt-5-codex"},
		{"split", []string{estimate}, []string{confirm}, "gpt-5-codex"},
		{"reverse", []string{confirm}, []string{estimate}, "gpt-5-codex"},
		{"equal", []string{estimate, turn(4), confirm}, nil, "gpt-4.1"},
		{"newer", []string{estimate, turn(5), confirm}, nil, "gpt-4.1"},
		{"timing", []string{estimate, codexLine(day.Add(time.Second), "token_usage_record", `"response_id":"q","duration_ms":1500`)}, nil, "gpt-4.1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newCodexReplay(t, day)
			r.append(t, 0, turn(0))
			r.append(t, 0, tc.first...)
			if tc.second != nil {
				r.append(t, 1, tc.second...)
			}
			v := r.live.GetSnapshot(t.Context()).ActiveSession
			if v.Model != tc.want || len(v.Requests) != 1 || v.Requests[0].Model != "gpt-5-codex" {
				t.Fatal(v.Model, v.Requests)
			}
		})
	}
}

func TestRolloutLateConfirmation(t *testing.T) {
	day := time.Date(2026, 2, 1, 0, 0, 0, 0, time.Local)
	const body = `"response_id":"q","status":"completed","input_tokens":99000,"model":"gpt-5-codex"`
	old := codexLine(day.Add(-12*time.Second), "turn_context", `"model":"gpt-4.1"`)
	estimate := `{"type":"token_usage_record","payload":{` + body + `}}`
	end := day.Add(-3 * time.Second)
	for _, order := range []string{"OR", "ORR", "OER", "EOR", "ERO", "EEORR", "EORN"} {
		for _, window := range []int{100000, 1000000} {
			t.Run(fmt.Sprintf("%s/%d", order, window), func(t *testing.T) {
				alerts := make(chan domain.AlertEvent, 8)
				r := newMeterReplay(t, day, alerts)
				r.cfg.ModelWindowOverrides = map[string]int{"gpt-4.1": 1100000 - window, "gpt-5-codex": window}
				r.live.UpdateConfig(t.Context(), r.cfg)
				want := end
				for _, event := range order {
					switch event {
					case 'O':
						r.append(t, 0, old)
					case 'E':
						r.append(t, 1, estimate)
					case 'R', 'N':
						if event == 'N' {
							want = day.Add(3 * time.Second)
						}
						r.append(t, 2, codexLine(want, "token_usage_record", body))
					}
				}
				r.append(t, 0, codexLine(day.Add(7*time.Second), "event_msg", `"type":"token_count","info":{"last_token_usage":{"input_tokens":90000},"total_token_usage":{"input_tokens":99000}}`))
				v := r.live.GetSnapshot(t.Context()).ActiveSession
				red := 0
				for len(alerts) > 0 {
					if (<-alerts).Kind == domain.AlertRedline {
						red++
					}
				}
				c := v.Context
				if v.Model != "gpt-5-codex" || c.WindowTokens != window || c.Ratio != 90000/float64(window) || red != 100000/window || c.TotalInputTokens != 99000 || !c.HasCost || math.Abs(c.EstimatedCostUSD-.2475) > 1e-9 {
					t.Error(v.Model, c, red)
				}
				r.checkCompletion(t, day, want)
			})
		}
	}
}

func TestRolloutConfirmedEnd(t *testing.T) {
	day := time.Date(2026, 2, 1, 0, 0, 0, 0, time.Local)
	const body = `"response_id":"q","status":"completed","input_tokens":99000,"model":"gpt-5-codex"`
	end := day.Add(-time.Second)
	real := codexLine(end, "token_usage_record", body)
	estimate := `{"type":"token_usage_record","payload":{` + body + `}}`
	for _, tc := range []struct {
		name  string
		lines []string
		want  time.Time
	}{
		{"real-first", []string{real, estimate}, end},
		{"estimate-first", []string{estimate, real}, end},
		{"estimate-only", []string{estimate}, day.Add(time.Hour)},
		{"pending", []string{estimate, codexLine(end, "token_usage_record", strings.Replace(body, "completed", "pending", 1))}, day.Add(time.Hour)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newCodexReplay(t, day)
			r.append(t, 0, tc.lines...)
			r.append(t, 0, codexLine(day.Add(time.Minute), "event_msg", `"type":"user_message","message":"无用量"`))
			r.checkCompletion(t, day, tc.want)
		})
	}
}

func (r *codexReplay) checkCompletion(t *testing.T, day, want time.Time) {
	t.Helper()
	for file := range r.trackers {
		path := filepath.Join(r.cfg.Agents[0].LogDir, "sessions", fmt.Sprintf("rollout-%d.jsonl", file))
		if err := os.Chtimes(path, r.clock(), r.clock()); err != nil {
			t.Fatal(err)
		}
	}
	rows, err := codex.ScanHistoricalRequests(t.Context(), r.cfg.Agents[0].LogDir, "codex", time.Time{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, list := range [][]domain.RequestMetricView{rows, r.live.GetSnapshot(t.Context()).ActiveSession.Requests} {
		if len(list) != 1 || list[0].ID != "q" || list[0].Status != "ok" || !list[0].CompletedAt.Equal(want) || !list[0].HasCost || math.Abs(list[0].CostUSD-.2475) > 1e-9 {
			t.Error(list, want)
		}
	}
	var count int64
	if !want.Before(day) {
		count = 1
	}
	r.checkBudget(t, count*99000, float64(count)*.2475, 0, func(items []domain.RequestMetricView) {
		if int64(len(items)) != count {
			t.Error(items)
		}
	})
}

func TestRolloutMeterOrder(t *testing.T) {
	day := time.Date(2026, 1, 2, 0, 0, 0, 0, time.Local)
	meter := func(sec, window, last, total, cache int) string {
		return codexLine(day.Add(time.Duration(sec)*time.Second), "event_msg", fmt.Sprintf(`"type":"token_count","info":{"model_context_window":%d,"last_token_usage":{"input_tokens":%d},"total_token_usage":{"input_tokens":%d,"cached_input_tokens":%d}}`, window, last, total, cache))
	}
	old := meter(1, 1000000, 90000, 90000, 0)
	latest := meter(4, 100000, 9000, 99000, 0)
	for _, mode := range []string{"ordered", "reverse", "repeat", "split", "untimed"} {
		t.Run(mode, func(t *testing.T) {
			alerts := make(chan domain.AlertEvent, 8)
			r := newMeterReplay(t, day, alerts)
			r.append(t, 0, codexLine(day, "turn_context", `"model":"gpt-5-codex"`))
			if mode != "reverse" {
				r.append(t, 0, old)
			}
			r.append(t, 1, latest)
			switch mode {
			case "repeat":
				r.append(t, 1, latest, old)
			case "reverse", "split":
				r.append(t, 0, old)
			case "untimed":
				r.append(t, 0, `{"type":"event_msg","payload":{"type":"token_count","info":{"last_token_usage":{"input_tokens":90000},"total_token_usage":{"input_tokens":120000}}}}`)
			}
			v := r.live.GetSnapshot(t.Context()).ActiveSession.Context
			if v.CurrentTokens != 9000 || v.WindowTokens != 100000 || v.Ratio != .09 || v.TotalInputTokens != 99000 || !v.HasCost || math.Abs(v.EstimatedCostUSD-.2475) > 1e-9 || len(alerts) != 0 {
				t.Fatal(v, len(alerts))
			}
			// 原生累计不生成逐笔；同一笔明细只进入日月预算一次。
			r.checkBudget(t, 0, 0, 0, func(rows []domain.RequestMetricView) {
				if len(rows) != 0 {
					t.Fatal(rows)
				}
			})
			r.append(t, 0, codexLine(day.Add(5*time.Second), "token_usage_record", `"response_id":"r","model":"gpt-5-codex","input_tokens":99000`))
			r.append(t, 1, old)
			r.checkBudget(t, 99000, .2475, 0, func(rows []domain.RequestMetricView) {
				if len(rows) != 1 {
					t.Fatal(rows)
				}
			})
		})
	}
	for _, reverse := range []bool{false, true} {
		t.Run(fmt.Sprint("cache-", reverse), func(t *testing.T) {
			r := newCodexReplay(t, day)
			a, b := latest, meter(4, 100000, 9000, 99000, 40000)
			if reverse {
				a, b = b, a
			}
			r.append(t, 0, a)
			r.append(t, 1, b)
			if v := r.live.GetSnapshot(t.Context()).ActiveSession.Context; v.TotalInputTokens != 59000 || v.TotalCacheReadTokens != 40000 {
				t.Fatal(v)
			}
			// 文件重建产生新追踪器；新一代的可信累计不继承旧峰值和缓存。
			delete(r.trackers, 1)
			r.append(t, 1, meter(5, 100000, 2000, 2000, 0))
			r.append(t, 0, a)
			if v := r.live.GetSnapshot(t.Context()).ActiveSession.Context; v.TotalInputTokens != 2000 || v.TotalCacheReadTokens != 0 || v.CurrentTokens != 2000 {
				t.Fatal(v)
			}
		})
	}
	t.Run("counter-time", func(t *testing.T) {
		r := newCodexReplay(t, day)
		r.append(t, 0, `{"type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"input_tokens":200000}}}}`, latest,
			meter(2, 100000, 1000, 300000, 0), meter(6, 100000, 1000, 100000, 0))
		if v := r.live.GetSnapshot(t.Context()).ActiveSession.Context; v.TotalInputTokens != 100000 || v.CurrentTokens != 1000 {
			t.Fatal(v)
		}
	})
	t.Run("redline", func(t *testing.T) {
		alerts := make(chan domain.AlertEvent, 8)
		r := newMeterReplay(t, day, alerts)
		r.append(t, 0, latest, meter(5, 100000, 90000, 189000, 0), latest, meter(6, 100000, 91000, 280000, 0))
		check := func(want int) {
			t.Helper()
			r.live.GetSnapshot(t.Context())
			if len(alerts) != want {
				t.Fatal(len(alerts), want)
			}
		}
		check(1)
		r.append(t, 0, meter(7, 100000, 9000, 289000, 0), meter(8, 100000, 90000, 379000, 0))
		check(2)
		r.append(t, 0, codexLine(day.Add(3*time.Second), "compacted", ""), meter(9, 100000, 91000, 470000, 0))
		check(2)
		r.append(t, 0, codexLine(day.Add(10*time.Second), "compacted", ""), meter(11, 100000, 91000, 561000, 0))
		check(3)
	})
}

func TestCodexStepStartsAtLatestTurn(t *testing.T) {
	day := time.Date(2026, 1, 2, 0, 0, 0, 0, time.Local)
	for _, stale := range []string{
		codexLine(day, "turn_context", `"model":"gpt-5-codex"`),
		codexLine(day, "event_msg", `"type":"task_started"`),
		codexLine(day, "event_msg", `"type":"user_message","message":"old"`),
	} {
		r := newCodexReplay(t, day)
		r.append(t, 0, codexLine(day, "session_meta", `"id":"shared"`),
			codexLine(day.Add(599*time.Second), "turn_context", `"model":"gpt-4.1"`), stale,
			codexLine(day.Add(600*time.Second), "token_usage_record", `"response_id":"r","output_tokens":100`))
		if x := r.live.GetSnapshot(t.Context()).ActiveSession.Requests[0]; !x.EstimatedDuration || x.TotalDurationMs != 1000 {
			t.Errorf("%s: %+v", stale, x)
		}
	}
}

func TestSharedSessionModelEvidence(t *testing.T) {
	day := time.Date(2026, 12, 2, 0, 0, 0, 0, time.Local)
	for _, mode := range []string{"gpt-5-codex", "gpt-4.1", "replay-usage", "replay-error"} {
		t.Run(mode, func(t *testing.T) {
			r := newCodexReplay(t, day)
			usage := codexLine(day, "token_usage_record", `"response_id":"r","status":"pending","input_tokens":1000000,"cached_input_tokens":500000`)
			failure := codexLine(day.Add(time.Second), "event_msg", `"response_id":"r","type":"error","status_code":429`)
			r.append(t, 0, usage, failure)
			model := mode
			if strings.HasPrefix(mode, "replay-") {
				model = "gpt-4.1"
				r.append(t, 0, codexLine(day.Add(2*time.Second), "turn_context", `"model":"gpt-4.1"`))
			}
			prev := 0
			for _, n := range []int{1, 499, 500} {
				r.fill(t, day.Add(2*time.Second), prev, n, model)
				switch mode {
				case "replay-usage":
					r.append(t, 0, usage)
				case "replay-error":
					r.append(t, 0, failure)
				}
				prev = n
				v := r.live.GetSnapshot(t.Context()).ActiveSession
				if v.Context.HasCost || n < 500 && (v.Requests[0].Model != "" || v.Requests[0].HasCost) {
					t.Fatal(n, v.Context, v.Requests[0])
				}
				r.checkBudget(t, 1000000+int64(n), float64(n)*.0000025, 1, func(rows []domain.RequestMetricView) {
					if len(rows) != n+1 || rows[n].ID != "r" || rows[n].Model != "" || rows[n].HasCost {
						t.Fatal(n, len(rows), rows[len(rows)-1])
					}
				})
			}
			r.append(t, 0, codexLine(day, "token_usage_record", `"response_id":"r","status":"pending","model":"gpt-5-codex"`))
			v := r.live.GetSnapshot(t.Context()).ActiveSession
			if !v.Context.HasCost || math.Abs(v.Context.EstimatedCostUSD-1.37625) > 1e-9 {
				t.Fatal(v.Context)
			}
			r.checkBudget(t, 1000500, 1.37625, 0, func(rows []domain.RequestMetricView) {
				if len(rows) != 501 || rows[500].Model != "gpt-5-codex" || rows[500].CostUSD != 1.375 {
					t.Fatal(len(rows))
				}
			})
		})
	}
}

func TestSharedSessionWindowRollback(t *testing.T) {
	day := time.Date(2026, 12, 2, 0, 0, 0, 0, time.Local)
	for mask := range 16 {
		t.Run(fmt.Sprintf("full-error-reverse-fillFirst-%04b", mask), func(t *testing.T) {
			r := newCodexReplay(t, day)
			n := 499 + mask&1
			kind, extra := "token_usage_record", ""
			if mask&2 != 0 {
				kind, extra = "event_msg", `"type":"error",`
			}
			a := codexLine(day.Add(900*time.Nanosecond), "token_usage_record", `"response_id":"r","status":"pending","model":"gpt-5-codex","input_tokens":1000000,"cached_input_tokens":500000`)
			b := codexLine(day.Add(-time.Nanosecond), kind, extra+`"response_id":"r","status_code":429`)
			if mask&4 != 0 {
				a, b = b, a
			}
			if mask&8 != 0 {
				r.fill(t, day, 0, n, "gpt-5-codex")
			}
			r.append(t, 0, a)
			if mask&8 == 0 {
				r.fill(t, day, 0, n, "gpt-5-codex")
			}
			r.append(t, 0, b)
			svc := query.NewService(query.Options{LiveProvider: r.live.GetAllSessionRequests, Clock: r.clock})
			week, err := svc.Query(t.Context(), r.cfg, query.Range7Days, "shared", true)
			if err != nil || len(week.Items) != n+1 || week.Items[n].ID != "r" || week.Items[n].Status != "rate_limited" {
				t.Fatal(err, len(week.Items))
			}
			current, err := svc.Query(t.Context(), r.cfg, query.RangeCurrent, "shared", true)
			compact := r.live.GetSnapshot(t.Context()).ActiveSession.Requests
			if err != nil || len(current.Items) != 500 || len(compact) != 500 {
				t.Fatal(err, len(current.Items), len(compact))
			}
			// 填充行按纳秒递增，目标在前一天，独立推导全量降序前 500 个编号。
			for i, row := range current.Items {
				want := "r"
				if i < n {
					want = fmt.Sprintf("f%03d", n-1-i)
				}
				if row.ID != want || compact[499-i].ID != want || week.Items[i].ID != want || i < n && (row.TTFTMs != 5 || row.TotalDurationMs != 100) {
					t.Fatal(i, want, row, compact[499-i])
				}
			}
			for _, period := range []string{"daily", "monthly"} {
				tokens, price := int64(n), float64(n)*.0000025
				if period == "monthly" {
					tokens += 1000000
					price += 1.375
				}
				u, err := svc.ComputeBudgetUsage(t.Context(), r.cfg, period, "global")
				if err != nil || u.TotalTokens != tokens || math.Abs(u.CostUSD-price) > 1e-9 {
					t.Fatal(period, u, err)
				}
			}
		})
	}
}

func TestSharedSessionFailureModel(t *testing.T) {
	day := time.Date(2026, 12, 2, 0, 0, 0, 0, time.Local)
	for _, tc := range []struct {
		name, usage, model string
		code               int
		delta              time.Duration
	}{
		{"summary", `"status_code":504`, "gpt-5-codex", 504, 0},
		{"category", `"status":"error"`, "gpt-5-codex", 504, 0},
		{"status", `"status_code":500`, "gpt-5-codex", 429, 0},
		{"earlier", `"status_code":504`, "gpt-5-codex", 504, -time.Nanosecond},
		{"pending", `"status":"pending"`, "gpt-5-codex", 429, time.Nanosecond},
		{"tag", `"status_code":500`, "gpt-5-codex[1m]", 504, 0},
	} {
		for _, reverse := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/reverse=%t", tc.name, reverse), func(t *testing.T) {
				r := newCodexReplay(t, day)
				if tc.model == "gpt-5-codex" {
					r.cfg.ModelWindowOverrides = map[string]int{tc.model: 1_000_000}
					r.live.UpdateConfig(t.Context(), r.cfg)
				}
				a := codexLine(day, "event_msg", fmt.Sprintf(`"type":"error","response_id":"r","status_code":%d,"message":"stage B"`, tc.code))
				b := codexLine(day.Add(tc.delta), "token_usage_record", fmt.Sprintf(`"response_id":"r",%s,"model":%q,"input_tokens":100000`, tc.usage, tc.model))
				if reverse {
					a, b = b, a
				}
				r.append(t, 0, a, b, codexLine(day.Add(time.Second), "event_msg", `"type":"token_count","info":{"last_token_usage":{"input_tokens":180000},"total_token_usage":{"input_tokens":180000}}`))
				v := r.live.GetSnapshot(t.Context()).ActiveSession
				if v.Model != tc.model || v.Requests[0].ErrorSummary != "stage B" || v.Context.WindowTokens != 1_000_000 || !v.Context.HasCost || math.Abs(v.Context.EstimatedCostUSD-0.45) > 1e-9 {
					t.Fatal(v.Model, v.Requests, v.Context)
				}
			})
		}
	}
}

func TestSharedSessionFailureSummary(t *testing.T) {
	day := time.Date(2026, 12, 2, 0, 0, 0, 0, time.Local)
	for _, code := range []int{504, 500, 429} {
		for _, delta := range []time.Duration{0, time.Nanosecond} {
			t.Run(fmt.Sprintf("%d/%s", code, delta), func(t *testing.T) {
				r := newCodexReplay(t, day)
				// 先到的摘要仅在等时保留；晚一纳秒的无摘要终态不得沿用旧错误。
				r.append(t, 0,
					codexLine(day, "event_msg", fmt.Sprintf(`"type":"error","response_id":"r","status_code":%d,"message":"stage B"`, code)),
					codexLine(day.Add(delta), "token_usage_record", fmt.Sprintf(`"response_id":"r","status_code":%d,"output_tokens":1,"time_to_first_token_ms":5`, code)))
				want := "stage B"
				if delta > 0 {
					want = ""
				}
				svc := query.NewService(query.Options{Clock: r.clock, LiveProvider: r.live.GetAllSessionRequests})
				start := 0
				for _, n := range []int{499, 500} {
					r.fill(t, day.Add(time.Second), start, n, "gpt-5-codex")
					start = n
					for _, span := range []string{query.RangeCurrent, query.RangeToday} {
						q, err := svc.Query(t.Context(), r.cfg, span, "shared", true)
						if err != nil {
							t.Fatal(err)
						}
						if span == query.RangeCurrent && n == 500 {
							if len(q.Items) != 500 || q.Items[499].ID == "r" {
								t.Fatal("目标请求未出窗")
							}
							continue
						}
						if len(q.Items) != n+1 || q.Items[n].ID != "r" || q.Items[n].ErrorSummary != want {
							t.Fatalf("%s n=%d: 预期目标摘要 %q", span, n, want)
						}
						if domain.RedactQueryResult(q).Items[n].ErrorSummary != "" {
							t.Fatal("隐私模式泄漏错误摘要")
						}
					}
				}
			})
		}
	}
}

func TestSharedSessionFailureTie(t *testing.T) {
	day := time.Date(2026, 12, 2, 0, 0, 0, 0, time.Local)
	for mask := range 16 {
		t.Run(fmt.Sprintf("delta-reverse-output-ttft-%04b", mask), func(t *testing.T) {
			r := newCodexReplay(t, day)
			a := codexLine(day, "token_usage_record", fmt.Sprintf(`"response_id":"r","status_code":500,"model":"gpt-5-codex","output_tokens":%d,"duration_ms":100,"time_to_first_token_ms":%d`, mask>>1&1, (mask&1)*5))
			b := codexLine(day.Add(time.Duration(mask>>3)), "event_msg", `"type":"error","response_id":"r","status_code":429`)
			if mask&4 != 0 {
				a, b = b, a
			}
			r.append(t, 0, a, b)
			prev := 0
			for _, n := range []int{0, 499, 500} {
				if n > 0 {
					r.fill(t, day.Add(time.Second), prev, n, "gpt-5-codex")
					prev = n
				}
				check := func(rows []domain.RequestMetricView, visible bool) {
					t.Helper()
					counts := domain.CountRequestErrors(rows)
					if !visible {
						if counts.RateLimit != 0 || counts.Other != 0 {
							t.Fatal(n, counts)
						}
						return
					}
					if len(rows) != n+1 || counts.RateLimit != 1 || counts.Other != 0 || rows[n].ID != "r" || !matchesMetrics(rows[n], &domain.MetricsFilters{Status: domain.RequestRateLimited, ErrorCategory: domain.ErrorRateLimit}, false) {
						t.Fatal(n, counts, len(rows))
					}
				}
				for _, provider := range []query.LiveRequestProvider{nil, r.live.GetAllSessionRequests} {
					svc := query.NewService(query.Options{Clock: r.clock, LiveProvider: provider})
					for _, window := range []string{query.RangeToday, query.RangeCurrent} {
						if provider == nil && window == query.RangeCurrent {
							continue
						}
						q, err := svc.Query(t.Context(), r.cfg, window, "shared", true)
						if err != nil || q.Truncated {
							t.Fatal(err, q.Truncated)
						}
						check(q.Items, n < 500 || window != query.RangeCurrent)
					}
				}
			}
		})
	}
}

func TestSharedSessionMeasuredDuration(t *testing.T) {
	day := time.Date(2026, 12, 2, 0, 0, 0, 0, time.Local)
	for _, mode := range []string{"forward", "reverse", "split", "split-reverse", "estimated", "completion"} {
		t.Run(mode, func(t *testing.T) {
			r := newCodexReplay(t, day)
			measured := `,"duration_ms":100`
			want := int64(100)
			if mode == "estimated" || mode == "completion" {
				measured = ""
			}
			if mode == "estimated" {
				want = 2001
			}
			a := codexLine(day, "token_usage_record", `"response_id":"r","model":"gpt-5-codex","status_code":500,"output_tokens":1,"time_to_first_token_ms":5`+measured)
			b := codexLine(day.Add(2001*time.Millisecond), "token_usage_record", `"response_id":"r","status_code":429`)
			if strings.HasSuffix(mode, "reverse") {
				a, b = b, a
			}
			file := 0
			if strings.HasPrefix(mode, "split") {
				file = 1
			}
			// 分文件也制造有效步间推算，不能只验证耗时为空的合并。
			r.append(t, 0, codexLine(day, "turn_context", `"cwd":"fixture"`), a)
			r.append(t, file, codexLine(day, "turn_context", `"cwd":"fixture"`), b)
			if mode == "completion" {
				r.append(t, 0, codexLine(day.Add(3*time.Second), "event_msg", `"response_id":"r","type":"task_complete","duration_ms":100`))
			}
			check := func(rows []domain.RequestMetricView, n int) {
				t.Helper()
				if len(rows) != n+1 {
					t.Fatal(n, len(rows))
				}
				for _, x := range rows {
					if x.ID == "r" {
						if x.TotalDurationMs != want || x.EstimatedDuration != (mode == "estimated") || x.TTFTMs != 5 || x.TTFTApproximate || x.OutputTokens != 1 || math.Abs(x.TokensPerSec-1000/float64(want-5)) > 1e-9 || x.TokensPerSecApprox || x.ErrorCategory != domain.ErrorRateLimit {
							t.Fatal(n, x)
						}
						return
					}
				}
				t.Fatal("缺少目标请求")
			}
			for _, n := range []int{0, 500} {
				if n == 0 {
					check(r.live.GetSnapshot(t.Context()).ActiveSession.Requests, 0)
				} else {
					r.fill(t, day.Add(4*time.Second), 0, n, "gpt-5-codex")
				}
				rows, err := codex.ScanHistoricalRequests(t.Context(), r.cfg.Agents[0].LogDir, "codex", day, nil)
				if err != nil {
					t.Fatal(err)
				}
				check(rows, n)
				for _, provider := range []query.LiveRequestProvider{nil, r.live.GetAllSessionRequests} {
					svc := query.NewService(query.Options{Clock: r.clock, LiveProvider: provider})
					for _, window := range []string{query.RangeToday, query.Range7Days} {
						q, err := svc.Query(t.Context(), r.cfg, window, "shared", true)
						if err != nil || q.Truncated {
							t.Fatal(err, q.Truncated)
						}
						check(q.Items, n)
					}
				}
			}
		})
	}
}

func TestSharedSessionFailureEvidence(t *testing.T) {
	day := time.Date(2026, 12, 1, 0, 0, 0, 0, time.Local)
	for mask := range 16 {
		t.Run(fmt.Sprintf("ttft-output-reverse-split-%04b", mask), func(t *testing.T) {
			r := newCodexReplay(t, day)
			ttft, output := int64(mask&1)*5, int64(mask>>1&1)
			end := day.Add(time.Nanosecond)
			a := codexLine(day.Add(-time.Nanosecond), "token_usage_record", fmt.Sprintf(`"response_id":"r","status_code":429,"model":"gpt-5-codex","input_tokens":1000000,"cached_input_tokens":500000,"output_tokens":%d,"duration_ms":100,"time_to_first_token_ms":%d`, output, ttft))
			b := codexLine(end, "event_msg", `"type":"error","response_id":"r","status_code":429`)
			if mask&4 != 0 {
				a, b = b, a
			}
			r.append(t, 0, a)
			r.append(t, mask>>3, b)
			prev := 0
			for _, n := range []int{0, 499, 500} {
				if n > 0 {
					r.fill(t, day.Add(time.Second), prev, n, "gpt-5-codex")
					prev = n
				}
				check := func(row domain.RequestMetricView) {
					speed, approx := domain.CalculateTokensPerSec(output, 100, row.TTFTMs, row.TTFTApproximate)
					if row.ID != "r" || !row.CompletedAt.Equal(end) || row.Status != "rate_limited" || row.InputTokens != 500000 || row.CacheReadTokens != 500000 || row.OutputTokens != output || row.TotalDurationMs != 100 || ttft > 0 && (row.TTFTMs != ttft || row.TTFTApproximate) || row.TokensPerSec != speed || row.TokensPerSecApprox != approx {
						t.Fatal(n, row)
					}
				}
				current := r.live.GetSnapshot(t.Context()).ActiveSession.Requests
				if len(current) != min(n+1, 500) {
					t.Fatal(n, len(current))
				}
				if n < 500 {
					check(current[0])
				}
				r.checkBudget(t, 1000000+output+int64(n), 1.375+float64(output)*.00001+float64(n)*.0000025, 0, func(rows []domain.RequestMetricView) {
					if len(rows) != n+1 {
						t.Fatal(n, len(rows))
					}
					check(rows[n])
				})
			}
		})
	}
}
