package main

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ZhaoJun233/sidexis/internal/config"
	"github.com/ZhaoJun233/sidexis/internal/domain"
	"github.com/ZhaoJun233/sidexis/internal/hub"
	"github.com/ZhaoJun233/sidexis/internal/query"
	"github.com/ZhaoJun233/sidexis/internal/quota"
)

func TestBudgetOnDiskRecordLimit(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "sessions")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	ts := now.Format(time.RFC3339Nano)
	f, err := os.Create(filepath.Join(dir, "rollout-1.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	w := bufio.NewWriter(f)
	for i := 0; i <= 50000; i++ {
		tokens := 1
		if i == 50000 {
			tokens = 50000
		}
		fmt.Fprintf(w, `{"timestamp":"%s","type":"token_usage_record","payload":{"response_id":"r%d","model":"gpt-5-codex","input_tokens":%d,"output_tokens":0,"duration_ms":100}}`+"\n", ts, i, tokens)
	}
	if err := w.Flush(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	cfg := config.Config{Agents: []domain.AgentSourceConfig{{Kind: "codex", ID: "fixture", Enabled: true, LogDir: root}}, QuotaRules: []config.QuotaRuleRecord{{ID: "budget", Enabled: true, Kind: config.QuotaKindLocalBudget, Scope: "global", BudgetMetric: config.BudgetMetricTokens, BudgetPeriod: "daily", BudgetLimit: 100000}}}
	clock := func() time.Time { return now }
	svc := query.NewService(query.Options{Clock: clock})
	usage, err := svc.ComputeBudgetUsage(t.Context(), cfg, "daily", "global")
	if err != nil || !usage.Truncated {
		t.Fatal(usage, err)
	}
	m := quota.NewManager(cfg, quota.Options{Clock: clock, BudgetUsage: svc.ComputeBudgetUsage})
	v := m.PollOnce(t.Context(), true)[0]
	if v.ValueState != domain.QuotaValueMissing || v.AttemptState != domain.QuotaAttemptFailed || v.Freshness != domain.QuotaFreshnessUnknown {
		t.Fatal(v)
	}
}

func TestBudgetScanCompleteness(t *testing.T) {
	now := time.Date(2026, 12, 28, 12, 0, 0, 0, time.Local)
	clock := func() time.Time { return now }
	for _, n := range []int{0, 1, 50000, 50001, -1} {
		t.Run(strconv.Itoa(n), func(t *testing.T) {
			cfg := config.Config{}
			rows := make([]domain.RequestMetricView, max(n, 0))
			for i := range rows {
				rows[i] = domain.RequestMetricView{ID: strconv.Itoa(i), SourceID: "a", SessionID: "s" + strconv.Itoa(i/500), AdapterKind: "codex", TimestampMs: now.UnixMilli(), InputTokens: 1, Status: "ok"}
			}
			if n > 50000 {
				rows[50000].InputTokens = 50000
			}
			if n < 0 {
				root := t.TempDir()
				if err := os.WriteFile(filepath.Join(root, "projects"), nil, 0600); err != nil {
					t.Fatal(err)
				}
				cfg.Agents = []domain.AgentSourceConfig{{ID: "a", Kind: "claude", LogDir: root, Enabled: true}}
			}
			svc := query.NewService(query.Options{Clock: clock, LiveProvider: func(context.Context, string) []domain.RequestMetricView { return rows }})
			for _, scope := range []string{"global", "a"} {
				cfg.QuotaRules = []config.QuotaRuleRecord{{ID: "budget", Enabled: true, Kind: config.QuotaKindLocalBudget, Scope: scope, BudgetMetric: config.BudgetMetricTokens, BudgetPeriod: config.BudgetPeriodDaily, BudgetLimit: 100000}}
				usage, err := svc.ComputeBudgetUsage(t.Context(), cfg, "daily", scope)
				if (err != nil) != (n < 0) || usage.Truncated != (n == 50001) {
					t.Fatal(scope, usage, err)
				}
				mgr := quota.NewManager(cfg, quota.Options{Clock: clock, BudgetUsage: svc.ComputeBudgetUsage})
				v := mgr.PollOnce(t.Context(), true)[0]
				if n >= 0 && n <= 50000 {
					if v.Used != float64(n) || v.Status != "ok" || v.Freshness != domain.QuotaFreshnessFresh || v.AttemptState != domain.QuotaAttemptOK {
						t.Fatal(scope, v)
					}
				} else if v.AttemptState != domain.QuotaAttemptFailed || v.ValueState != domain.QuotaValueMissing || v.Freshness != domain.QuotaFreshnessUnknown || v.UpdatedAtMs != 0 {
					t.Fatal(scope, v)
				}
			}
		})
	}
}

func TestBudgetIncompletePreservesAlert(t *testing.T) {
	for _, high := range []int64{85000, 99000} {
		now := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
		cfg := config.Config{QuotaRules: []config.QuotaRuleRecord{{ID: "budget", Enabled: true, Kind: config.QuotaKindLocalBudget, BudgetMetric: config.BudgetMetricTokens, BudgetLimit: 100000, WarnThreshold: .8, RedThreshold: .95}}}
		alerts := hub.NewAlertEvaluator()
		var result domain.BudgetUsage
		var failure error
		mgr := quota.NewManager(cfg, quota.Options{Clock: func() time.Time { return now }, BudgetUsage: func(context.Context, config.Config, string, string) (domain.BudgetUsage, error) {
			return result, failure
		}})
		for i, n := range []int64{high, 1, 0, high, 0, high} {
			now = now.Add(time.Minute * 10)
			result = domain.BudgetUsage{TotalTokens: n, Truncated: i == 1}
			failure = nil
			if i == 2 {
				failure = context.DeadlineExceeded
			}
			v := mgr.PollOnce(t.Context(), true)[0]
			bad := i == 1 || i == 2
			if (v.AttemptState == domain.QuotaAttemptFailed) != bad || bad && (v.ErrorCode != "budget_incomplete" || v.ValueState != domain.QuotaValueMissing) || !bad && (v.Used != float64(n) || v.ConsecutiveErrors != 0) {
				t.Fatal(i, v)
			}
			if got := alerts.EvaluateQuota(v, "", now); (got != nil) != (i == 0 || i == 5) {
				t.Fatal(i, v, got)
			}
		}
	}
}

type pausedLayoutDriver struct {
	fakeWindowDriver
	hold             atomic.Bool
	entered, release chan struct{}
}

func (d *pausedLayoutDriver) GetPosition() (int, int) {
	if d.hold.CompareAndSwap(true, false) {
		close(d.entered)
		<-d.release
	}
	return d.fakeWindowDriver.GetPosition()
}

func TestReviewWindowLateCommit(t *testing.T) {
	ctx, stop := context.WithTimeout(t.Context(), 5*time.Second)
	defer stop()
	cfg := config.DefaultConfig()
	cfg.Agents = nil
	cfg.Collapsed = false
	h := hub.New(hub.Options{InitialConfig: cfg})
	done := make(chan struct{})
	go func() { defer close(done); h.Run(ctx) }()
	defer func() { stop(); <-done }()
	d := &pausedLayoutDriver{entered: make(chan struct{}), release: make(chan struct{})}
	a := &App{cfg: cfg, cfgPath: filepath.Join(t.TempDir(), "config.json"), driver: d, runCtx: ctx, hub: h, disableNative: true}
	d.hold.Store(true)
	wideDone := make(chan struct{})
	go func() { defer close(wideDone); a.SetWideMode(true) }()
	select {
	case <-d.entered:
	case <-ctx.Done():
		t.Fatal("宽窗未到达屏障")
	}
	check := func() {
		t.Helper()
		snap := a.GetSnapshot()
		disk, _, err := config.Load(a.cfgPath)
		if err != nil {
			t.Fatal(err)
		}
		d.mu.Lock()
		defer d.mu.Unlock()
		if !disk.Collapsed || !snap.Config.Collapsed || snap.WideMode || d.width != 40 || d.height != 150 {
			t.Errorf("磁盘=%v Hub=%v 宽窗=%v 尺寸=%dx%d", disk.Collapsed, snap.Config.Collapsed, snap.WideMode, d.width, d.height)
		}
	}
	a.ToggleCollapsed()
	check()
	close(d.release)
	select {
	case <-wideDone:
	case <-ctx.Done():
		t.Fatal("宽窗提交未结束")
	}
	check()
}

func TestStartupAutoStartReconciliation(t *testing.T) {
	for _, state := range []domain.AutoStartState{domain.AutoStartOwned, domain.AutoStartAbsent, domain.AutoStartConflict, domain.AutoStartUnreadable} {
		t.Run(string(state), func(t *testing.T) {
			a := NewApp(false, "")
			a.disableNative = true
			a.driver = &fakeWindowDriver{}
			home := t.TempDir()
			t.Setenv("USERPROFILE", home)
			t.Setenv("APPDATA", home)
			t.Setenv("LOCALAPPDATA", home)
			a.cfgPath = filepath.Join(home, "config.json")
			a.exePath = `D:\Demo\sidexis.exe`
			cfg := config.DefaultConfig()
			cfg.Agents = []domain.AgentSourceConfig{}
			cfg.ClaudeDir = t.TempDir()
			cfg.AutoStart = state != domain.AutoStartOwned
			if state != domain.AutoStartOwned {
				if err := config.Save(a.cfgPath, cfg); err != nil {
					t.Fatal(err)
				}
			}
			a.queryAutoStart = func(path string) domain.AutoStartState {
				if path != a.exePath {
					t.Fatal(path)
				}
				return state
			}
			var writes []bool
			a.setAutoStart = func(v bool, _ string) error { writes = append(writes, v); return nil }
			a.startup(t.Context())
			defer a.shutdown(context.Background())
			snap := a.GetSnapshot().Config
			tray := a.buildTrayState(a.cfg)
			owned := state == domain.AutoStartOwned
			if len(writes) != 0 || snap.AutoStart != owned || snap.AutoStartState != state || tray.AutoStart != owned || tray.AutoStartReadOnly != state.ReadOnly() {
				t.Fatal(snap.AutoStart, snap.AutoStartState, tray, writes)
			}
			next := !owned
			if state.ReadOnly() {
				if _, err := a.UpdateConfig(config.Patch{AutoStart: &next}); err == nil || len(writes) != 0 {
					t.Fatal(err, writes)
				}
				return
			}
			a.toggleAutoStartFromTray()
			if len(writes) != 1 || writes[0] != next || a.GetSnapshot().Config.AutoStart != next {
				t.Fatal(writes)
			}
		})
	}
}
