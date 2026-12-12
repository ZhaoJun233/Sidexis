package win32

import (
	"errors"
	"golang.org/x/sys/windows"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func TestRebindSerialAndExit(t *testing.T) {
	host := &TrayHost{hwnd: 1, doneCh: make(chan struct{})}
	posted := make(chan struct{}, 16)
	host.postRebind = func(windows.Handle) error { posted <- struct{}{}; return nil }
	var wait sync.WaitGroup
	for index := 0; index < 8; index++ {
		wait.Add(1)
		go func() {
			defer wait.Done()
			if err := host.RebindHotkey("Alt+Shift+S"); err != nil {
				t.Error(err)
			}
		}()
	}
	for index := 0; index < 8; index++ {
		select {
		case <-posted:
		case <-time.After(time.Second):
			t.Fatal("请求覆盖")
		}
		host.mu.Lock()
		request := host.pendingRebind
		host.pendingRebind = nil
		host.mu.Unlock()
		if request == nil {
			t.Fatal("丢失请求")
		}
		request.reply <- nil
	}
	wait.Wait()
	host.postRebind = func(windows.Handle) error { return errors.New("发送失败") }
	if host.RebindHotkey("Alt+Shift+S") == nil || host.pendingRebind != nil {
		t.Fatal("未清除请求")
	}
	host.postRebind = func(windows.Handle) error { close(host.doneCh); return nil }
	done := make(chan error, 1)
	go func() { done <- host.RebindHotkey("Alt+Shift+S") }()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("退出未报错")
		}
	case <-time.After(time.Second):
		t.Fatal("退出死锁")
	}
}
func TestExplorerSpaces(t *testing.T) {
	path := filepath.Join(t.TempDir(), "含 空格 file.jsonl")
	if err := os.WriteFile(path, nil, 0600); err != nil {
		t.Fatal(err)
	}
	args, err := ResolveExplorerCommand(path)
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := windows.DecomposeCommandLine(windows.ComposeCommandLine(append([]string{"explorer.exe"}, args...)))
	if err != nil || len(parsed) != 2 || parsed[1] != "/select,"+path {
		t.Fatal(parsed, err)
	}
}
