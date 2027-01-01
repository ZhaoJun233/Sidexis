package main

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/ZhaoJun233/sidexis/internal/config"
	"github.com/ZhaoJun233/sidexis/internal/domain"
	"github.com/ZhaoJun233/sidexis/internal/query"
)

func TestSharedSessionLifecycle(t *testing.T) {
	for _, tc := range []struct{ identity, change, first, drop string }{
		{"fallback", "disable", "a", "a"}, {"fallback", "disable", "a", "b"}, {"fallback", "disable", "b", "a"},
		{"shared", "disable", "a", "a"}, {"shared", "disable", "b", "b"}, {"shared", "disable", "b", "a"},
		{"shared", "repath", "a", "a"}, {"shared", "remove", "a", "a"}, {"distinct", "disable", "a", "a"},
	} {
		t.Run(strings.Join([]string{tc.identity, tc.change, tc.first, tc.drop}, "/"), func(t *testing.T) {
			home := t.TempDir()
			for _, env := range []string{"USERPROFILE", "HOME", "APPDATA", "LOCALAPPDATA", "CLAUDE_CONFIG_DIR", "CODEX_HOME"} {
				t.Setenv(env, home)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
			defer cancel()
			check := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			cfg := config.DefaultConfig()
			cfg.DND = true
			cfg.QuotaRules = budgetRules("tokens", 100000)[:1]
			cfg.Agents = nil
			files := map[string]string{}
			tokens := map[string]int64{"a": 110000, "b": 300}
			stamp := time.Now().Format(time.RFC3339Nano)
			for _, id := range []string{"a", "b"} {
				root := filepath.Join(home, id)
				dir := filepath.Join(root, "sessions")
				check(os.MkdirAll(dir, 0700))
				name, req, line := "same", "r", ""
				if tc.identity != "fallback" {
					sid := "shared"
					if tc.identity == "distinct" {
						sid = id
					}
					name, req = id, "req-"+id
					line = fmt.Sprintf(`{"timestamp":%q,"type":"session_meta","payload":{"id":%q}}`+"\n", stamp, sid)
				}
				line += fmt.Sprintf(`{"timestamp":%q,"type":"token_usage_record","payload":{"response_id":%q,"model":"gpt-5-codex","input_tokens":%d,"duration_ms":100}}`+"\n", stamp, req, tokens[id])
				files[id] = filepath.Join(dir, "rollout-"+name+".jsonl")
				check(os.WriteFile(files[id], []byte(line), 0600))
				cfg.Agents = append(cfg.Agents, domain.AgentSourceConfig{Kind: "codex", ID: id, Name: id, LogDir: root, Enabled: id == tc.first})
			}
			path := filepath.Join(home, "config.json")
			check(config.Save(path, cfg))
			start := func() *App {
				a := &App{cfgPath: path, driver: &fakeWindowDriver{}, disableNative: true}
				a.startup(ctx)
				return a
			}
			a := start()
			defer func() { a.shutdown(ctx) }()
			wait := func(n int) {
				t.Helper()
				for len(a.hub.GetAllSessionRequests(ctx, "")) != n {
					check(ctx.Err())
					time.Sleep(5 * time.Millisecond)
				}
			}
			wait(1)
			second := "b"
			if tc.first == "b" {
				second = "a"
			}
			_, err := a.SetAgentEnabled(second, true)
			check(err)
			wait(2)
			if tc.identity != "distinct" {
				assertCurrentUsage(t, a, 110300)
			}
			if v := a.quotaMgr.PollOnce(ctx, true); len(v) != 1 || v[0].Used != 110300 {
				t.Fatal(v)
			}
			old := a.runningAgents[tc.drop].instance
			if old == 0 {
				t.Fatal("缺少来源实例")
			}
			if tc.identity == "shared" {
				a.hub.FocusProtocolSession(ctx, "shared")
				check(a.RenameSession("shared", "保留别名"))
				check(a.HideSession("shared"))
				if a.GetSnapshot().ActiveSession != nil {
					t.Fatal("隐藏未生效")
				}
				check(a.RestoreHiddenSession("shared"))
				a.SelectSession("shared")
			}
			switch tc.change {
			case "remove":
				_, err = a.RemoveAgent(tc.drop)
			case "repath":
				agents := cfg.Clone().Agents
				agents[0].LogDir = filepath.Join(home, "empty")
				agents[1].Enabled = true
				check(os.MkdirAll(filepath.Join(agents[0].LogDir, "sessions"), 0700))
				_, err = a.UpdateConfig(config.Patch{Agents: &agents})
			default:
				_, err = a.SetAgentEnabled(tc.drop, false)
			}
			check(err)
			tokens[tc.drop] = 0
			want := tokens["a"] + tokens["b"]
			verify := func() {
				t.Helper()
				assertCurrentUsage(t, a, want)
				s := a.GetSnapshot()
				if tc.identity == "shared" && (s.ActiveSessionID != "shared" || s.ActiveSession.Name != "保留别名") {
					t.Fatal(s.ActiveSessionID, s.ActiveSession.Name)
				}
				for _, window := range []string{"today", "7d"} {
					q, e := a.QueryRequests(window, true)
					check(e)
					if q.KPI.TotalTokens != want {
						t.Fatal(window, q.KPI)
					}
				}
				if v := a.quotaMgr.PollOnce(ctx, true); len(v) != 1 || v[0].Used != float64(want) || v[0].Freshness != "fresh" {
					t.Fatal(v)
				}
			}
			verify()
			if tc.change != "disable" {
				return
			}
			check(os.Rename(files[tc.drop], filepath.Join(home, "retired.txt")))
			_, err = a.SetAgentEnabled(tc.drop, true)
			check(err)
			if a.runningAgents[tc.drop].instance <= old {
				t.Fatal("复用退休实例")
			}
			verify()
			a.mu.Lock()
			active := a.cfg.Clone()
			a.mu.Unlock()
			base := time.Now()
			now := base
			svc := query.NewService(query.Options{LiveProvider: a.hub.GetAllSessionRequests, Clock: func() time.Time { return now }})
			for _, sec := range []int{0, 1, 10, 31} {
				now = base.Add(time.Duration(sec) * time.Second)
				for _, w := range []string{"today", "7d"} {
					q, e := svc.Query(ctx, active, w, "", false)
					check(e)
					if q.KPI.TotalTokens != want {
						t.Fatal(sec, w, q.KPI)
					}
				}
				for _, id := range []string{"global", "a", "b"} {
					period, n := "monthly", tokens[id]
					if id == "global" {
						period, n = "daily", want
					}
					u, e := svc.ComputeBudgetUsage(ctx, active, period, id)
					check(e)
					if u.TotalTokens != n {
						t.Fatal(sec, id, u)
					}
				}
			}
			a.shutdown(ctx)
			a = start()
			wait(1)
			verify()
		})
	}
}

func assertCurrentUsage(t *testing.T, a *App, want int64) {
	t.Helper()
	view := a.GetSnapshot()
	if view.ActiveSession == nil || domain.ComputeQueryKPI(view.ActiveSession.Requests).TotalTokens != want {
		t.Fatal("当前会话", view.ActiveSession)
	}
	q, err := a.QueryRequests("current", true)
	if err != nil || q.KPI.TotalTokens != want {
		t.Fatal(q.KPI, err)
	}
	for _, mode := range []domain.MetricsMode{"full", "filtered"} {
		for _, format := range []domain.MetricsFormat{"json", "csv"} {
			req := domain.MetricsExportRequest{Range: "current", Mode: mode, Format: format}
			if mode == "filtered" {
				req.SnapshotGeneration = view.ViewGeneration
			}
			out, err := a.ExportMetricsSummary(req)
			if err != nil {
				t.Fatal(mode, format, err)
			}
			if format == "json" {
				var doc domain.MetricsSummary
				if err := json.Unmarshal([]byte(out.Content), &doc); err != nil || doc.Totals.TotalTokens != want {
					t.Fatal(err, out.Content)
				}
			} else {
				rows, e := csv.NewReader(strings.NewReader(out.Content)).ReadAll()
				if e != nil || len(rows) < 2 || rows[0][19] != "totalTokens" || rows[1][19] != strconv.FormatInt(want, 10) {
					t.Fatal(e, rows)
				}
			}
		}
	}
}
