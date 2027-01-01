package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/ZhaoJun233/sidexis/internal/config"
	"github.com/ZhaoJun233/sidexis/internal/domain"
	"github.com/ZhaoJun233/sidexis/internal/query"
)

func TestBuiltinHistoryRetry(t *testing.T) {
	for _, mode := range []string{"writable", "save", "scan", "shutdown"} {
		t.Run(mode, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("USERPROFILE", home)
			t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(home, ".claude"))
			t.Setenv("APPDATA", home)
			cfg := config.DefaultConfig()
			cfg.DND = true
			cfg.QuotaRules = budgetRules("tokens", 100000)[:1]
			path := filepath.Join(home, "config.json")
			if err := config.Save(path, cfg); err != nil {
				t.Fatal(err)
			}
			dir := filepath.Join(home, ".claude", "projects")
			if err := os.MkdirAll(filepath.Join(dir, "fixture"), 0700); err != nil {
				t.Fatal(err)
			}
			line := fmt.Sprintf(`{"type":"assistant","sessionId":"flag","timestamp":%q,"message":{"id":"m1","role":"assistant","model":"claude-sonnet-4","usage":{"input_tokens":110000,"output_tokens":1}}}`+"\n", time.Now().Format(time.RFC3339Nano))
			if err := os.WriteFile(filepath.Join(dir, "fixture", "flag.jsonl"), []byte(line), 0600); err != nil {
				t.Fatal(err)
			}
			if mode != "writable" {
				if err := os.Chmod(path, 0400); err != nil {
					t.Fatal(err)
				}
				defer os.Chmod(path, 0600)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			start := func() *App {
				a := &App{cfgPath: path, driver: &fakeWindowDriver{}, disableNative: true}
				a.startup(ctx)
				return a
			}
			a := start()
			defer a.shutdown(ctx)
			for !a.builtinObserved.Load() || mode != "writable" && !a.builtinWriteFailed.Load() || len(a.hub.GetAllSessionRequests(ctx, "")) == 0 {
				if ctx.Err() != nil {
					t.Fatal(ctx.Err())
				}
				time.Sleep(10 * time.Millisecond)
			}
			if err := os.Chmod(path, 0600); err != nil {
				t.Fatal(err)
			}
			switch mode {
			case "save":
				top := !cfg.AlwaysOnTop
				if _, err := a.UpdateConfig(config.Patch{AlwaysOnTop: &top}); err != nil {
					t.Fatal(err)
				}
			case "scan":
				if q, err := a.QueryRequests("today", true); err != nil || q.KPI.TotalTokens != 110001 {
					t.Fatal(q.KPI, err)
				}
				for a.builtinWriteFailed.Load() {
					if ctx.Err() != nil {
						t.Fatal(ctx.Err())
					}
					time.Sleep(time.Millisecond)
				}
			}
			a.shutdown(ctx)
			disk, backup, err := config.Load(path)
			if err != nil || backup || !disk.BuiltinHistorySeen || mode == "save" && disk.AlwaysOnTop == cfg.AlwaysOnTop {
				t.Fatal(err, backup, disk.BuiltinHistorySeen)
			}
			if err := os.Rename(dir, dir+"-away"); err != nil {
				t.Fatal(err)
			}
			restarted := start()
			defer restarted.shutdown(ctx)
			views := restarted.quotaMgr.PollOnce(ctx, true)
			if len(views) != 1 || views[0].Freshness != "unknown" || views[0].ValueState != "missing" {
				t.Fatal(views)
			}
		})
	}
}

type delayedSourceWindow struct {
	fakeWindowDriver
	once     sync.Once
	original string
}

func (d *delayedSourceWindow) EmitState(s domain.AppSnapshot) {
	for _, ag := range s.Config.Agents {
		if ag.ID == "a" && (!ag.Enabled || ag.LogDir != d.original) {
			d.once.Do(func() { time.Sleep(100 * time.Millisecond) })
		}
	}
	d.fakeWindowDriver.EmitState(s)
}

func TestSourceSwitchBarrier(t *testing.T) {
	home := t.TempDir()
	for _, key := range []string{"USERPROFILE", "HOME", "APPDATA", "LOCALAPPDATA", "CLAUDE_CONFIG_DIR", "CODEX_HOME"} {
		t.Setenv(key, home)
	}
	for _, mode := range []string{"single", "disable", "remove", "repath"} {
		t.Run(mode, func(t *testing.T) {
			source := func(id string, n int) domain.AgentSourceConfig {
				root := t.TempDir()
				dir := filepath.Join(root, "sessions")
				if err := os.Mkdir(dir, 0700); err != nil {
					t.Fatal(err)
				}
				if n > 0 {
					line := fmt.Sprintf(`{"timestamp":%q,"type":"token_usage_record","payload":{"response_id":"r","model":"gpt-5-codex","input_tokens":%d,"duration_ms":100}}`+"\n", time.Now().Format(time.RFC3339Nano), n)
					if err := os.WriteFile(filepath.Join(dir, "rollout-"+id+".jsonl"), []byte(line), 0600); err != nil {
						t.Fatal(err)
					}
				}
				return domain.AgentSourceConfig{Kind: "codex", ID: id, Name: id, LogDir: root, Enabled: true}
			}
			cfg := config.DefaultConfig()
			cfg.DND = true
			cfg.QuotaRules = budgetRules("tokens", 100000)[:1]
			cfg.Agents = []domain.AgentSourceConfig{source("a", 110000)}
			want := 300
			if mode == "single" {
				want = 0
			} else {
				cfg.Agents = append(cfg.Agents, source("b", 300))
			}
			path := filepath.Join(t.TempDir(), "config.json")
			if err := config.Save(path, cfg); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
			defer cancel()
			a := &App{cfgPath: path, driver: &delayedSourceWindow{original: cfg.Agents[0].LogDir}, disableNative: true}
			a.startup(ctx)
			defer a.shutdown(ctx)
			for len(a.hub.GetAllSessionRequests(ctx, "")) != len(cfg.Agents) {
				if ctx.Err() != nil {
					t.Fatal(ctx.Err())
				}
				time.Sleep(10 * time.Millisecond)
			}
			if v := a.quotaMgr.PollOnce(ctx, true); len(v) != 1 || v[0].Used != float64(want+110000) {
				t.Fatal(v)
			}
			agents := cfg.Clone().Agents
			switch mode {
			case "remove":
				agents = agents[1:]
			case "repath":
				agents[0] = source("a", 0)
			default:
				agents[0].Enabled = false
			}
			if _, err := a.UpdateConfig(config.Patch{Agents: &agents}); err != nil {
				t.Fatal(err)
			}
			if v := a.quotaMgr.PollOnce(ctx, true); len(v) != 1 || v[0].Used != float64(want) || v[0].Freshness != "fresh" {
				t.Fatal(v)
			}
			a.mu.Lock()
			next := a.cfg.Clone()
			a.mu.Unlock()
			now := time.Now()
			base := now
			svc := query.NewService(query.Options{Clock: func() time.Time { return now }, LiveProvider: a.hub.GetAllSessionRequests})
			for _, n := range []int{0, 1, 10, 31} {
				now = base.Add(time.Duration(n) * time.Second)
				u, err := svc.ComputeBudgetUsage(ctx, next, "daily", "global")
				if err != nil || u.TotalTokens != int64(want) {
					t.Fatal(n, u, err)
				}
			}
			if _, err := a.UpdateConfig(config.Patch{Agents: &cfg.Agents}); err != nil {
				t.Fatal(err)
			}
			if v := a.quotaMgr.PollOnce(ctx, true); len(v) != 1 || v[0].Used != float64(want+110000) {
				t.Fatal(v)
			}
		})
	}
}

func TestQuitIntent(t *testing.T) {
	d := &fakeWindowDriver{}
	a := &App{driver: d, disableNative: true}
	var wg sync.WaitGroup
	for range 10 {
		wg.Go(a.requestQuit)
	}
	wg.Wait()
	if d.quitCount != 1 {
		t.Fatal(d.quitCount)
	}
	for _, busy := range []bool{false, true} {
		calls, polls := 0, 0
		ack := make(chan struct{})
		ok := finishQuit(t.Context(), ack, func() (bool, error) { polls++; return busy && polls == 1, nil }, func() {
			if busy && polls < 2 {
				t.Fatal("交互未结束")
			}
			calls++
			close(ack)
		}, time.Second)
		if !ok || calls != 1 {
			t.Fatal(ok, calls)
		}
	}
	calls := 0
	if finishQuit(t.Context(), make(chan struct{}), func() (bool, error) { return false, nil }, func() { calls++ }, time.Millisecond) || calls != 2 {
		t.Fatal(calls)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	finishQuit(ctx, nil, func() (bool, error) { return true, nil }, func() { t.Fatal("取消后投递") }, time.Millisecond)
}
