package transcript

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ZhaoJun233/sidexis/internal/domain"
)

func TestFormatsAgreeWithHistory(t *testing.T) {
	plugin := `[{"ts":1700000000000,"say":"api_req_started","text":"{\"tokensIn\":12,\"tokensOut\":7,\"cacheReads\":3}"}]`
	for _, fixture := range []struct{ kind, path, data string }{
		{"pi", "project/session.jsonl", `{"type":"message","id":"a","message":{"role":"assistant","usage":{"input":12,"cacheRead":3,"output":7}}}`},
		{"gemini", "project/chats/session-a.json", `{"messages":[{"type":"gemini","id":"a","tokens":{"input":15,"cached":3,"output":5,"thoughts":2}}]}`},
		{"gemini", "project/chats/session-a.jsonl", `{"type":"gemini","id":"a","tokens":{"input":15,"cached":3,"output":7}}`},
		{"qwen", "project/chats/a.jsonl", `{"type":"assistant","uuid":"a","usageMetadata":{"promptTokenCount":15,"cachedContentTokenCount":3,"candidatesTokenCount":7}}`},
		{"antigravity", "a/b/logs/transcript_full.jsonl", `{"type":"PLANNER_RESPONSE","step_index":3,"input_tokens":12,"cache_read_tokens":3,"output_tokens":7}`},
		{"copilot", "a/events.jsonl", `{"type":"assistant.usage","id":"a","data":{"inputTokens":12,"outputTokens":7,"cacheReadTokens":3}}`},
		{"opencode", "ses_a/msg_a.json", `{"id":"msg_a","role":"assistant","tokens":{"input":12,"output":7,"cache":{"read":3}}}`},
		{"cline", "a/ui_messages.json", plugin}, {"roo", "a/ui_messages.json", plugin}, {"kilo", "a/ui_messages.json", plugin},
	} {
		t.Run(fixture.kind, func(t *testing.T) {
			adapter := Adapter{Kind: fixture.kind, Root: t.TempDir(), Source: "工作"}
			path := filepath.Join(adapter.Root, fixture.path)
			if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
				t.Fatal(err)
			}
			data := fixture.data
			if strings.HasSuffix(path, "jsonl") {
				data = "{bad\n" + data + "\n" + data + "\n" + data
			}
			if err := os.WriteFile(path, []byte(data), 0600); err != nil {
				t.Fatal(err)
			}
			state := &reader{seen: make(map[string][32]byte)}
			var metrics []domain.SessionEvent
			for range 2 {
				adapter.read(t.Context(), path, time.Now(), state, func(event domain.SessionEvent) {
					if event.RequestMetric != nil {
						metrics = append(metrics, event)
					}
				})
			}
			rows, err := adapter.History(t.Context(), time.Time{}, nil)
			if err != nil || len(rows) != 1 || len(metrics) != 1 {
				t.Fatalf("历史 %d / 实时 %d: %v", len(rows), len(metrics), err)
			}
			row := rows[0]
			if row.ID != metrics[0].RequestMetric.RequestID || row.SessionID != metrics[0].SessionID || row.InputTokens != 12 || row.CacheReadTokens != 3 || row.OutputTokens != 7 || row.HasCost {
				t.Fatalf("指标不一致: %+v", row)
			}
		})
	}
}

func TestCursorIncrementalAndCancellation(t *testing.T) {
	adapter := Adapter{Kind: "cursor", Root: t.TempDir(), Source: "Cursor"}
	path := filepath.Join(adapter.Root, "project", "agent-transcripts", "session", "a.jsonl")
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(`{"role":"user","message":{"content":[{"text":"测试"}]}}`+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	events := make(chan domain.SessionEvent, 4)
	finished := make(chan error, 1)
	go func() { finished <- adapter.Start(ctx, events) }()
	for {
		select {
		case <-ctx.Done():
			t.Fatal("未收到提示词")
		case event := <-events:
			if event.UserPrompt == nil {
				continue
			}
			if event.UserPrompt.Text != "测试" {
				t.Fatal(event)
			}
			cancel()
			if err := <-finished; err != nil {
				t.Fatal(err)
			}
			return
		}
	}
}
func TestRotationClearsReaderGeneration(t *testing.T) {
	adapter := Adapter{Kind: "pi", Source: "pi", Root: t.TempDir()}
	path := filepath.Join(adapter.Root, "a.jsonl")
	state := &reader{seen: map[string][32]byte{}}
	line := `{"type":"message","id":"a","message":{"role":"assistant","usage":{"input":12,"output":7}}}` + "\n"
	for index, first := range []string{"1\n", "2\n", "123\n"} {
		if err := os.WriteFile(path, []byte(first+line), 0600); err != nil {
			t.Fatal(err)
		}
		metrics, metadata := 0, 0
		adapter.read(t.Context(), path, time.Now(), state, func(event domain.SessionEvent) {
			if event.RequestMetric != nil {
				metrics++
			}
			if event.Meta != nil {
				metadata++
			}
		})
		if metrics != 1 || metadata != 1 || state.line != 2 {
			t.Fatal(index, metrics, metadata, state.line)
		}
	}
}
