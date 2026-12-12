package claude

import (
	"fmt"
	"github.com/ZhaoJun233/sidexis/internal/domain"
	"os"
	"path/filepath"
	"testing"
	"time"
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
	for index := 0; index < 12; index++ {
		id := fmt.Sprintf("s%02d", index)
		dir := filepath.Join(root, "projects", id)
		mainPath := filepath.Join(dir, id+".jsonl")
		write(mainPath, "{}\n")
		stamp := now.Add(-time.Duration(index) * time.Minute)
		if index == 11 {
			stamp = now.Add(-25 * time.Hour)
		}
		if err := os.Chtimes(mainPath, stamp, stamp); err != nil {
			t.Fatal(err)
		}
		write(filepath.Join(dir, id, "subagents", "agent-x.meta.json"), `{"agentType":"Explore","description":"demo"}`)
		write(filepath.Join(dir, id, "subagents", "agent-x.jsonl"), `{"type":"user","message":{"role":"user","content":"demo"}}`+"\n")
	}
	write(filepath.Join(root, "sessions", "1.json"), `{"sessionId":"../outside"}`)
	out := make(chan domain.SessionEvent, 200)
	adapter := NewAdapter(Options{RootDir: root, PollInterval: 20 * time.Millisecond})
	go adapter.Start(t.Context(), out)
	seen := map[string]bool{}
	timer := time.NewTimer(600 * time.Millisecond)
	defer timer.Stop()
	for {
		select {
		case event := <-out:
			if event.SessionID == "s10" || event.SessionID == "s11" || event.SessionID == "../outside" {
				t.Fatal(event)
			}
			seen[event.SessionID] = true
		case <-timer.C:
			if len(seen) != 10 {
				t.Fatal(seen)
			}
			write(filepath.Join(root, "projects", "s10", "s10.jsonl"), "{}\n{}\n")
			deadline := time.After(2 * time.Second)
			for {
				select {
				case ev := <-out:
					if ev.SessionID == "s10" && ev.Subagent != nil {
						return
					}
				case <-deadline:
					t.Fatal("运行期主日志更新没有准入子项")
				}
			}
		}
	}
}
