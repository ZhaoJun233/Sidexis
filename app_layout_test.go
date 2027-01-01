package main

import (
	"context"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ZhaoJun233/sidexis/internal/config"
	"github.com/ZhaoJun233/sidexis/internal/hub"
	"github.com/ZhaoJun233/sidexis/internal/win32"
)

func TestLayoutPreservesCustomSize(t *testing.T) {
	d := &fakeWindowDriver{width: 400, height: 600, posX: 90, posY: 90}
	a := &App{cfg: config.DefaultConfig(), driver: d, cfgPath: filepath.Join(t.TempDir(), "config.json"), disableNative: true, runCtx: t.Context()}
	a.ToggleAlwaysOnTop()
	if d.width != 400 || d.height != 600 || d.posX != 90 || d.posY != 90 {
		t.Fatal(d)
	}
	a.persistDrag(win32.WorkArea{Right: 1920, Bottom: 1080}, 96, win32.WorkArea{Left: 96, Top: 96, Right: 496, Bottom: 696})
	if d.width != 400 || d.height != 600 || a.cfg.Placement == nil {
		t.Fatal(d)
	}
}

type blockedSizeDriver struct {
	fakeWindowDriver
	entered, release chan struct{}
	once             sync.Once
	following        atomic.Int32
}

func (d *blockedSizeDriver) SetSize(w, h int) {
	d.once.Do(func() { close(d.entered); <-d.release })
	d.fakeWindowDriver.SetSize(w, h)
}
func (d *blockedSizeDriver) SetPosition(x, y int) {
	d.following.Add(1)
	d.fakeWindowDriver.SetPosition(x, y)
}
func (d *blockedSizeDriver) SetAlwaysOnTop(top bool) {
	d.following.Add(1)
	d.fakeWindowDriver.SetAlwaysOnTop(top)
}

func TestLayoutLateSizeAndShutdown(t *testing.T) {
	for _, mode := range []string{"collapse", "shutdown"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			cfg := config.DefaultConfig()
			d := &blockedSizeDriver{entered: make(chan struct{}), release: make(chan struct{})}
			a := &App{cfg: cfg, driver: d, runCtx: ctx, runCancel: cancel, disableNative: true, hub: hub.New(hub.Options{InitialConfig: cfg})}
			a.wg.Go(func() { a.hub.Run(ctx) })
			defer a.shutdown(ctx)
			var once sync.Once
			release := func() { once.Do(func() { close(d.release) }) }
			defer release()
			wide := make(chan struct{})
			go func() { defer close(wide); a.SetWideMode(true) }()
			select {
			case <-d.entered:
			case <-ctx.Done():
				t.Fatal("未进入尺寸写入")
			}
			done := make(chan struct{})
			go func() {
				defer close(done)
				if mode == "shutdown" {
					a.shutdown(ctx)
				} else {
					a.ToggleCollapsed()
				}
			}()
			if mode == "shutdown" {
				select {
				case <-done:
					t.Fatal("未等待布局收尾")
				case <-time.After(250 * time.Millisecond):
				}
			} else {
				for !a.GetSnapshot().Config.Collapsed {
					if ctx.Err() != nil {
						t.Fatal("折叠未提交")
					}
					time.Sleep(time.Millisecond)
				}
			}
			release()
			for _, ch := range []chan struct{}{wide, done} {
				select {
				case <-ch:
				case <-time.After(2 * time.Second):
					t.Fatal("提交未结束")
				}
			}
			if mode == "shutdown" {
				a.ToggleWideMode()
				if d.following.Load() != 0 {
					t.Fatal("关停后继续写入位置或置顶")
				}
			} else if d.width != 40 || d.height != 150 || a.GetSnapshot().WideMode {
				t.Fatal(d)
			}
		})
	}
}
