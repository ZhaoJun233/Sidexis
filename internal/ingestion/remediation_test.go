package ingestion

import (
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestFileRotationAndConcurrency(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "log.jsonl")
	pool := NewTailPool()
	for index, content := range []string{"a\nx", "b\ny", "longer\npartial", "longer\npartial"} {
		if index == 3 {
			if err := os.Rename(path, path+".old"); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.WriteFile(path, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
		lines, rotated, err := pool.ReadBatch(root, path)
		if err != nil || rotated != (index > 0) || len(lines) != 1 || string(lines[0]) != content[:len(lines[0])] {
			t.Fatal(index, rotated, lines, err)
		}
	}
	if err := os.WriteFile(path, []byte("longer\npartial\n"), 0600); err != nil {
		t.Fatal(err)
	}
	var count atomic.Int32
	var group sync.WaitGroup
	for index := 0; index < 12; index++ {
		group.Add(1)
		go func() {
			defer group.Done()
			lines, err := pool.ReadNewLines(path)
			if err != nil {
				t.Error(err)
			}
			count.Add(int32(len(lines)))
		}()
	}
	group.Wait()
	if count.Load() != 1 {
		t.Fatal(count.Load())
	}
}
func TestJunctionIsolation(t *testing.T) {
	root, outside, container := t.TempDir(), t.TempDir(), t.TempDir()
	for _, dir := range []string{root, outside} {
		if err := os.WriteFile(filepath.Join(dir, "log.jsonl"), []byte("data"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	link := filepath.Join(container, "allowed")
	escape := filepath.Join(root, "escape")
	for path, target := range map[string]string{link: root, escape: outside} {
		cmd := exec.Command("pwsh", "-NoProfile", "-Command", `New-Item -ItemType Junction -Path $env:TEST_LINK -Target $env:TEST_TARGET -ErrorAction Stop`)
		cmd.Env = append(os.Environ(), "TEST_LINK="+path, "TEST_TARGET="+target)
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatal(err, string(output))
		}
	}
	if data, err := ReadLog(link, filepath.Join(link, "log.jsonl")); err != nil || string(data) != "data" {
		t.Fatal(err)
	}
	if _, err := ReadLog(link, filepath.Join(link, "escape", "log.jsonl")); err == nil {
		t.Fatal("越界读取")
	}
	if err := os.Symlink(filepath.Join(outside, "log.jsonl"), filepath.Join(root, "link.jsonl")); err == nil && WithinRoot(link, filepath.Join(root, "link.jsonl"), false) {
		t.Fatal("文件链接未被拦截")
	}
	physical, err := ResolveRealPath(link)
	if err != nil {
		t.Fatal(err)
	}
	events := make(chan WatchEvent, 8)
	done := make(chan error, 1)
	go func() {
		done <- NewWatcher(WatcherOptions{RootDir: link, PollInterval: time.Millisecond * 30}).Run(t.Context(), events)
	}()
	for index := 0; index < 2; index++ {
		select {
		case ev := <-events:
			if ev.Initial != (index == 0) || ev.Path != filepath.Join(physical, "log.jsonl") {
				t.Fatal(ev)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("未发现事件")
		case err := <-done:
			t.Fatal(err)
		}
		if index == 0 {
			if err := os.WriteFile(filepath.Join(root, "log.jsonl"), []byte("changed"), 0600); err != nil {
				t.Fatal(err)
			}
		}
	}
}
