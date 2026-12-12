package ingestion

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestWatcherResolvesJunctionAndSkipsColdArchive(t *testing.T) {
	base := t.TempDir()
	realDir := filepath.Join(base, "real-claude")
	linkDir := filepath.Join(base, "link-claude")

	if err := os.MkdirAll(filepath.Join(realDir, "projects", "demo"), 0o755); err != nil {
		t.Fatalf("创建真实目录失败: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(realDir, "transcripts"), 0o755); err != nil {
		t.Fatalf("创建 transcripts 目录失败: %v", err)
	}
	if err := os.WriteFile(filepath.Join(realDir, "transcripts", "cold.jsonl"), []byte("{}\n"), 0o644); err != nil {
		t.Fatalf("写入冷归档文件失败: %v", err)
	}

	// Windows 上优先创建目录 Junction（免管理员权限，还原 ~/.claude 跨盘 Junction 实况）
	if runtime.GOOS == "windows" {
		cmd := exec.Command("cmd", "/c", "mklink", "/J", linkDir, realDir)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("创建 Windows Junction 失败: %v (%s)", err, string(out))
		}
	} else {
		if err := os.Symlink(realDir, linkDir); err != nil {
			t.Fatalf("创建符号链接失败: %v", err)
		}
	}

	resolved, err := ResolveRealPath(linkDir)
	if err != nil {
		t.Fatalf("ResolveRealPath 失败: %v", err)
	}
	wantReal, err := ResolveRealPath(realDir)
	if err != nil {
		t.Fatalf("ResolveRealPath(realDir) 失败: %v", err)
	}
	if !strings.EqualFold(filepath.Clean(resolved), filepath.Clean(wantReal)) {
		t.Fatalf("期望解析到真实路径 %q，实际 %q", wantReal, resolved)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	out := make(chan WatchEvent, 32)
	watcher := NewWatcher(WatcherOptions{
		RootDir:      linkDir,
		PollInterval: 100 * time.Millisecond,
		SkipDir: func(relPath string) bool {
			return strings.HasPrefix(relPath, "transcripts")
		},
		MatchFile: func(relPath string) bool {
			return strings.HasSuffix(relPath, ".jsonl")
		},
	})

	done := make(chan error, 1)
	go func() {
		done <- watcher.Run(ctx, out)
	}()

	// 给 watcher 一点时间完成初始挂载，随后在真实目录下写入新日志
	time.Sleep(150 * time.Millisecond)
	targetFile := filepath.Join(realDir, "projects", "demo", "live.jsonl")
	if err := os.WriteFile(targetFile, []byte(`{"type":"user"}`+"\n"), 0o644); err != nil {
		t.Fatalf("写入增量日志失败: %v", err)
	}

	deadline := time.After(3 * time.Second)
	gotLive := false
	for !gotLive {
		select {
		case ev := <-out:
			if strings.Contains(filepath.ToSlash(ev.Path), "/transcripts/") {
				t.Fatalf("冷归档目录 transcripts 不应触发监听事件: %s", ev.Path)
			}
			if strings.HasSuffix(strings.ToLower(ev.Path), "live.jsonl") {
				gotLive = true
			}
		case <-deadline:
			t.Fatal("超时未收到经由 Junction 解析后的文件变更事件")
		}
	}

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("取消上下文后 Watcher 退出异常: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Watcher 未在超时内优雅退出")
	}
}
