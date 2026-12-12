package main

import (
	"encoding/json"
	"errors"
	"github.com/ZhaoJun233/sidexis/internal/config"
	"github.com/ZhaoJun233/sidexis/internal/domain"
	"github.com/ZhaoJun233/sidexis/internal/win32"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestConfigTransactions(t *testing.T) {
	for _, mode := range []string{"save", "auto", "hotkey"} {
		t.Run(mode, func(t *testing.T) {
			app := NewApp(false, "")
			app.cfg = config.DefaultConfig()
			app.cfgPath = t.TempDir()
			old := app.cfg.Hotkey
			bound := old
			start := false
			app.rebind = func(key string) error {
				if mode == "hotkey" {
					return errors.New("热键失败")
				}
				bound = key
				return nil
			}
			app.setAutoStart = func(enabled bool, _ string) error {
				start = enabled
				if enabled && mode == "auto" {
					return errors.New("自启失败")
				}
				return nil
			}
			key := "Ctrl+Alt+K"
			enabled := true
			if _, err := app.UpdateConfig(config.Patch{Hotkey: &key, AutoStart: &enabled}); err == nil || start || bound != old || app.cfg.Hotkey != old || app.cfg.AutoStart {
				t.Fatal(mode, err, start, bound)
			}
		})
	}
	app := NewApp(false, "")
	app.cfg = config.DefaultConfig()
	app.cfgPath = filepath.Join(t.TempDir(), "config.json")
	enabled := true
	var wait sync.WaitGroup
	for _, patch := range []config.Patch{{DND: &enabled}, {PrivacyMode: &enabled}, {HideCost: &enabled}} {
		wait.Add(1)
		go func() {
			defer wait.Done()
			if _, err := app.UpdateConfig(patch); err != nil {
				t.Error(err)
			}
		}()
	}
	wait.Wait()
	cfg, _, err := config.Load(app.cfgPath)
	if err != nil || !cfg.DND || !cfg.PrivacyMode || !cfg.HideCost {
		t.Fatal("补丁丢失", err)
	}
}
func TestBridgeSummaryPrivacy(t *testing.T) {
	app := NewApp(false, "")
	app.cfg = config.DefaultConfig()
	app.cfg.PrivacyMode = true
	app.cfg.Agents = []domain.AgentSourceConfig{{ID: "a", Name: "/Users/Demo/name", Kind: "claude", LogDir: `C:\Users\Demo\logs`}}
	app.cfg.QuotaRules = []config.QuotaRuleRecord{{ID: "q", Name: "test", Kind: config.QuotaKindOpenRouter, EncryptedSecret: "cipherfixture"}}
	summary, err := app.UpdateConfig(config.Patch{})
	raw, _ := json.Marshal(summary)
	if err != nil || strings.Contains(string(raw), "Demo") || strings.Contains(string(raw), "cipherfixture") || !strings.Contains(string(raw), "hasSecret") {
		t.Fatal(string(raw), err)
	}
}
func TestNoticeFollowsPageAppearance(t *testing.T) {
	app := NewApp(false, "")
	cfg := config.DefaultConfig()
	for _, theme := range []string{config.ThemeDark, config.ThemeLight} {
		for _, mode := range []string{config.BackdropSolid, config.BackdropAcrylic, config.BackdropGlass} {
			cfg = cfg.ApplyPatch(config.Patch{Theme: &theme, BackdropMode: &mode})
			got := app.buildTrayState(cfg).NoticeStyle
			if got.Light != (theme == config.ThemeLight) || got.Backdrop != mode {
				t.Fatal(theme, mode, got)
			}
		}
	}
}

func TestDragPersistence(t *testing.T) {
	state := dragState{}
	now := time.Now()
	if state.sample(now, 5, 6, true) || !state.sample(now.Add(time.Millisecond), 5, 7, false) || state.sample(now.Add(time.Second), 5, 7, false) || state.sample(now.Add(2*time.Second), 5, 7, false) {
		t.Fatal("防抖异常")
	}
	app := NewApp(false, "")
	app.cfg = config.DefaultConfig()
	app.cfg.Collapsed = true
	app.cfgPath = filepath.Join(t.TempDir(), "config.json")
	area := win32.WorkArea{Left: -2000, Top: -400, Right: 0, Bottom: 1100}
	base := win32.CalcDockRect(area, 144, true, "right", 0)
	app.persistDrag(area, 144, win32.WorkArea{Left: -960, Top: base.ScreenY + 60, Right: -900, Bottom: base.ScreenY + 285})
	cfg, _, err := config.Load(app.cfgPath)
	if cfg.Placement == nil {
		t.Fatal("未记录自由位置")
	}
	restored := base
	restored.Restore(area, cfg.Placement.X, cfg.Placement.Y)
	if restored.ScreenX != -960 || restored.ScreenY != base.ScreenY+60 {
		t.Fatal(restored)
	}
	if err != nil || cfg.VerticalOffset != 40 || win32.CalcDockRect(area, 144, true, "right", cfg.VerticalOffset).ScreenY != base.ScreenY+60 {
		t.Fatal(cfg.VerticalOffset, err)
	}
}
