package claude

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ZhaoJun233/sidexis/internal/domain"
)

func TestAssistantAPIError(t *testing.T) {
	events := ParseTranscriptLineWithCorrelator([]byte(`{"type":"assistant","sessionId":"s","isApiErrorMessage":true,"message":{"id":"m","content":[{"type":"text","text":"too many requests"}]}}`), LineContext{}, NewRequestCorrelator())
	if len(events) != 2 || events[0].Error == nil || events[1].RequestMetric.Status != "rate_limited" {
		t.Fatal(events)
	}
}

func TestClaudeFailureEvidence(t *testing.T) {
	for _, tc := range []struct {
		fields, status string
		code           int
	}{
		{`"error":"failed to generate response"`, "error", 0}, {`"error":"file.go:429","rateLimits":{}`, "error", 0}, {`"error":"request 429","rate_limits":null`, "error", 0}, {`"error":"X","rateLimits":[]`, "error", 0}, {`"error":{"status":429,"message":"X"}`, "rate_limited", 429}, {`"statusCode":403,"error":"denied"`, "error", 403}, {`"error":"too many requests"`, "rate_limited", 0}, {`"error":"rate_limit"`, "rate_limited", 0}, {`"error":"X","rateLimits":{"used":1}`, "rate_limited", 0}, {`"error":"` + strings.Repeat("界", 600) + `"`, "error", 0},
	} {
		events := ParseTranscriptLineWithCorrelator([]byte(`{"type":"system","subtype":"api_error","sessionId":"s","adapterKind":"mock","isMock":true,`+tc.fields+`}`), LineContext{}, NewRequestCorrelator())
		if len(events) < 2 {
			t.Fatal(events)
		}
		m := events[len(events)-1].RequestMetric
		if m == nil || m.AdapterKind != "claude" || m.IsMock || m.Status != tc.status || m.HTTPCode != tc.code || events[0].Error.HTTPCode != tc.code || len([]rune(m.ErrorSummary)) > 512 {
			t.Errorf("%s %+v", tc.fields, m)
		}
	}
}

func TestParseTranscriptLineSchemaAndFaultTolerance(t *testing.T) {
	now := time.Date(2026, 12, 11, 13, 0, 0, 0, time.UTC)
	lctx := LineContext{
		SessionID:    "sess-1",
		LogPath:      `D:\Users\dev\.claude\projects\demo\sess-1.jsonl`,
		FallbackTime: now,
	}

	t.Run("坏行与未知事件静默跳过", func(t *testing.T) {
		if evs := ParseTranscriptLine([]byte(`{"type":"assistant","broken":`), lctx); len(evs) != 0 {
			t.Fatalf("损坏 JSON 行应返回空切片，实际 %d", len(evs))
		}
		if evs := ParseTranscriptLine([]byte(`{"type":"queue-operation","uuid":"q1"}`), lctx); len(evs) != 0 {
			t.Fatalf("未知类型应忽略，实际 %d", len(evs))
		}
	})

	t.Run("解析 assistant 用量与工具调用", func(t *testing.T) {
		line := `{"type":"assistant","uuid":"u1","timestamp":"2026-12-11T13:01:00Z","sessionId":"sess-1","message":{"id":"msg_1","model":"claude-opus-5.5","usage":{"input_tokens":1000,"cache_creation_input_tokens":2000,"cache_read_input_tokens":5000,"output_tokens":300},"content":[{"type":"text","text":"thinking"},{"type":"tool_use","id":"tu_1","name":"Read","input":{"file_path":"C:\\example\\Sidexis\\main.go"}}]}}`
		evs := ParseTranscriptLine([]byte(line), lctx)
		var gotUsage, gotTool bool
		for _, ev := range evs {
			if ev.Type == domain.EventTokenUsage && ev.TokenUsage != nil {
				gotUsage = true
				if ev.TokenUsage.Model != "claude-opus-5.5" || ev.TokenUsage.CacheReadTokens != 5000 {
					t.Fatalf("Token 用量解析异常: %+v", ev.TokenUsage)
				}
			}
			if ev.Type == domain.EventToolCall && ev.ToolCall != nil {
				gotTool = true
				if ev.ToolCall.ToolName != "Read" || ev.ToolCall.ToolUseID != "tu_1" {
					t.Fatalf("工具调用解析异常: %+v", ev.ToolCall)
				}
			}
		}
		if !gotUsage || !gotTool {
			t.Fatalf("期望同时产出 TokenUsage 与 ToolCall，实际 %+v", evs)
		}
	})

	t.Run("解析 user 工具结果与子 Agent 关联", func(t *testing.T) {
		line := `{"type":"user","uuid":"u2","timestamp":"2026-12-11T13:01:05Z","sessionId":"sess-1","toolUseResult":{"agentId":"sub42","isAsync":true,"description":"探索日志"},"message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"tu_agent","is_error":false,"content":"spawned async agent"}]}}`
		evs := ParseTranscriptLine([]byte(line), lctx)
		var gotResult, gotSpawn bool
		for _, ev := range evs {
			if ev.Type == domain.EventToolResult && ev.ToolResult != nil {
				gotResult = true
				if ev.ToolResult.LinkedSubagentID != "sub42" || !ev.ToolResult.IsAsyncSubagent {
					t.Fatalf("tool_result 未关联子 Agent: %+v", ev.ToolResult)
				}
			}
			if ev.Type == domain.EventSubagentSpawn && ev.Subagent != nil && ev.Subagent.ID == "sub42" {
				gotSpawn = true
			}
		}
		if !gotResult || !gotSpawn {
			t.Fatalf("期望同时产出 ToolResult 与 SubagentSpawn，实际 %+v", evs)
		}
	})

	t.Run("解析 cost-state、api_error 对象与 compact_boundary", func(t *testing.T) {
		costLine := `{"type":"cost-state","sessionId":"sess-1","totalCostUSD":1.23,"hasUnknownModelCost":false,"modelUsage":{"claude-opus-5-5":{"inputTokens":100,"outputTokens":50,"cacheReadInputTokens":400,"cacheCreationInputTokens":20}}}`
		costEvs := ParseTranscriptLine([]byte(costLine), lctx)
		if len(costEvs) != 1 || costEvs[0].Type != domain.EventCostState || costEvs[0].CostState.TotalCostUSD != 1.23 {
			t.Fatalf("cost-state 解析失败: %+v", costEvs)
		}

		errLine := `{"type":"system","subtype":"api_error","uuid":"e1","sessionId":"sess-1","retryAttempt":2,"maxRetries":10,"retryInMs":1500,"error":{"message":"rate limit exceeded"}}`
		errEvs := ParseTranscriptLine([]byte(errLine), lctx)
		if len(errEvs) != 1 || errEvs[0].Type != domain.EventError || errEvs[0].Error.RetryAttempt != 2 {
			t.Fatalf("api_error 解析失败: %+v", errEvs)
		}

		compactLine := `{"type":"system","subtype":"compact_boundary","uuid":"c1","sessionId":"sess-1"}`
		compactEvs := ParseTranscriptLine([]byte(compactLine), lctx)
		if len(compactEvs) != 1 || compactEvs[0].Type != domain.EventCompact {
			t.Fatalf("compact_boundary 解析失败: %+v", compactEvs)
		}
	})
}

func TestClaudeAdapterEndToEndDiscoveryAndLiveTail(t *testing.T) {
	root := t.TempDir()
	sessionsDir := filepath.Join(root, "sessions")
	projDir := filepath.Join(root, "projects", "E--item-Sidexis")
	subDir := filepath.Join(projDir, "sid-live", "subagents")
	coldDir := filepath.Join(root, "transcripts")

	for _, d := range []string{sessionsDir, subDir, coldDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatalf("创建测试目录失败: %v", err)
		}
	}

	// 写入 sessions/<pid>.json 活跃索引
	if err := os.WriteFile(filepath.Join(sessionsDir, "9999.json"), []byte(`{"pid":9999,"sessionId":"sid-live","cwd":"C:\\example\\Sidexis","startedAt":1796964974356,"updatedAt":1796965669424,"name":"Sidexis主会话","status":"busy"}`), 0o644); err != nil {
		t.Fatalf("写入会话索引失败: %v", err)
	}
	// 写入 transcripts/ 冷归档，必须被跳过
	if err := os.WriteFile(filepath.Join(coldDir, "cold-session.jsonl"), []byte(`{"type":"user","sessionId":"cold-should-skip","message":{"role":"user","content":"cold"}}`+"\n"), 0o644); err != nil {
		t.Fatalf("写入冷归档失败: %v", err)
	}
	// 写入子 Agent meta 与 sidechain 日志
	if err := os.WriteFile(filepath.Join(subDir, "agent-abc123.meta.json"), []byte(`{"agentType":"Explore","description":"检查代码库","toolUseId":"tu_sub","spawnDepth":1,"model":"claude-haiku-4-5","finished":false}`), 0o644); err != nil {
		t.Fatalf("写入子 Agent meta 失败: %v", err)
	}
	if err := os.WriteFile(filepath.Join(subDir, "agent-abc123.jsonl"), []byte(`{"type":"assistant","isSidechain":true,"agentId":"abc123","sessionId":"sid-live","message":{"id":"sm1","model":"claude-haiku-4-5","content":[{"type":"tool_use","id":"stu1","name":"Grep","input":{"pattern":"Hub"}}]}}`+"\n"), 0o644); err != nil {
		t.Fatalf("写入子 Agent 日志失败: %v", err)
	}

	mainLog := filepath.Join(projDir, "sid-live.jsonl")
	if err := os.WriteFile(mainLog, []byte("corrupt-line-no-json\n"+`{"type":"user","uuid":"p1","sessionId":"sid-live","message":{"role":"user","content":"启动观测"}}`+"\n"), 0o644); err != nil {
		t.Fatalf("写入主日志失败: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	out := make(chan domain.SessionEvent, 64)
	adapter := NewAdapter(Options{
		RootDir:      root,
		PollInterval: 100 * time.Millisecond,
	})

	done := make(chan error, 1)
	go func() {
		done <- adapter.Start(ctx, out)
	}()

	// 追加新的一条 assistant 用量行验证实时增量消费
	go func() {
		time.Sleep(200 * time.Millisecond)
		f, err := os.OpenFile(mainLog, os.O_APPEND|os.O_WRONLY, 0o644)
		if err == nil {
			_, _ = f.WriteString(`{"type":"assistant","uuid":"a2","sessionId":"sid-live","message":{"id":"m2","model":"claude-sonnet-4-5","usage":{"input_tokens":500,"cache_creation_input_tokens":100,"cache_read_input_tokens":400,"output_tokens":50},"content":[]}}` + "\n")
			f.Close()
		}
	}()

	var gotMeta, gotPrompt, gotSubagent, gotLiveUsage bool
	deadline := time.After(4 * time.Second)
	for !(gotMeta && gotPrompt && gotSubagent && gotLiveUsage) {
		select {
		case ev := <-out:
			if ev.SessionID == "cold-should-skip" {
				t.Fatal("transcripts/ 冷归档会话不应被加载")
			}
			switch ev.Type {
			case domain.EventSessionMeta:
				if ev.Meta != nil && ev.Meta.Name == "Sidexis主会话" {
					gotMeta = true
				}
			case domain.EventUserPrompt:
				gotPrompt = true
			case domain.EventSubagentSpawn, domain.EventSubagentUpdate:
				if ev.SubagentID == "abc123" {
					gotSubagent = true
				}
			case domain.EventTokenUsage:
				if ev.SessionID == "sid-live" && ev.TokenUsage != nil && ev.TokenUsage.InputTokens == 500 {
					gotLiveUsage = true
				}
			}
		case <-deadline:
			t.Fatalf("等待事件超时: meta=%v prompt=%v subagent=%v liveUsage=%v", gotMeta, gotPrompt, gotSubagent, gotLiveUsage)
		}
	}

	cancel()
	if err := <-done; err != nil {
		t.Fatalf("Claude Adapter 退出失败: %v", err)
	}
}
