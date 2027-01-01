package claude

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/ZhaoJun233/sidexis/internal/domain"
)

func TestProjectAdmissionAndParent(t *testing.T) {
	for _, id := range []string{"..", "../outside", `..\outside`, "C:outside", "one/two"} {
		if validSessionSegment(id) {
			t.Fatal(id)
		}
	}
	root := t.TempDir()
	now := time.Now()
	write := func(path, text string) {
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for index := 0; index < 13; index++ {
		id := fmt.Sprintf("s%02d", index)
		dir := filepath.Join(root, "projects", id)
		if index == 10 {
			dir = filepath.Join(root, "projects", "zlast")
		}
		mainPath := filepath.Join(dir, id+".jsonl")
		write(mainPath, "{}\n")
		stamp := now.Add(-time.Duration(index) * time.Minute)
		if index == 12 {
			stamp = now.Add(-25 * time.Hour)
		}
		if err := os.Chtimes(mainPath, stamp, stamp); err != nil {
			t.Fatal(err)
		}
		write(filepath.Join(dir, id, "subagents", "agent-x.meta.json"), `{"agentType":"Explore","description":"demo"}`)
		write(filepath.Join(dir, id, "subagents", "agent-x.jsonl"), `{"type":"user","message":{"role":"user","content":"demo"}}`+"\n")
	}
	write(filepath.Join(root, "sessions", "1.json"), `{"sessionId":"../outside"}`)
	// 首个项目已排序、其余项目尚未发完时写入，覆盖发现与首次监听之间的交接。
	for _, size := range []int{0, 200} {
		t.Run(fmt.Sprint(size), func(t *testing.T) {
			path := filepath.Join(root, "projects", "zlast", "s10.jsonl")
			write(path, "{}\n")
			stamp := now.Add(-10 * time.Minute)
			if err := os.Chtimes(path, stamp, stamp); err != nil {
				t.Fatal(err)
			}
			out := make(chan domain.SessionEvent, size)
			adapter := NewAdapter(Options{RootDir: root, PollInterval: 20 * time.Millisecond})
			ctx, cancel := context.WithCancel(t.Context())
			done := make(chan error, 1)
			go func() { done <- adapter.Start(ctx, out) }()
			defer func() {
				cancel()
				if err := <-done; err != nil {
					t.Fatal(err)
				}
			}()
			seen := map[string]bool{}
			deadline := time.After(5 * time.Second)
			for {
				select {
				case ev := <-out:
					if ev.SessionID == "s11" || ev.SessionID == "s12" || ev.SessionID == "../outside" {
						t.Fatal(ev)
					}
					if ev.SessionID == "s10" {
						if len(seen) != 10 {
							t.Fatal(seen)
						}
						if ev.Subagent != nil {
							return
						}
						continue
					}
					if len(seen) == 0 {
						write(path, "{}\n{}\n")
					}
					seen[ev.SessionID] = true
				case <-deadline:
					t.Fatal("交接期间主日志更新没有准入子项", seen)
				}
			}
		})
	}
}
