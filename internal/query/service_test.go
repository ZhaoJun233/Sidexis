package query

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ZhaoJun233/sidexis/internal/config"
	"github.com/ZhaoJun233/sidexis/internal/domain"
)

func TestQueryServiceCrossSessionScanSkipsTranscriptsAndRedacts(t *testing.T) {
	now := time.Date(2026, 12, 11, 15, 0, 0, 0, time.Local)
	claudeRoot := t.TempDir()
	codexRoot := t.TempDir()

	// 1. 构造 Claude 主会话、子 Agent 与应被严格跳过的 transcripts/ 冷归档
	mainDir := filepath.Join(claudeRoot, "projects", "E--item-Sidexis")
	subDir := filepath.Join(mainDir, "sess-1", "subagents")
	coldDir := filepath.Join(claudeRoot, "transcripts")
	for _, d := range []string{subDir, coldDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatalf("创建目录失败: %v", err)
		}
	}

	reqTS := now.Add(-10 * time.Minute).UTC()
	mainJSONL := strings.Join([]string{
		`{"type":"api-request","requestRef":"req-main-1","startTime":"` + reqTS.Format(time.RFC3339Nano) + `","requestedModel":"claude-sonnet-4-5","sessionId":"sess-1"}`,
		`{"type":"assistant","requestRef":"req-main-1","timestamp":"` + reqTS.Add(800*time.Millisecond).Format(time.RFC3339Nano) + `","sessionId":"sess-1","message":{"id":"m1","model":"claude-sonnet-4-5","content":[{"type":"thinking","text":"plan"}]}}`,
		`{"type":"assistant","requestRef":"req-main-1","timestamp":"` + reqTS.Add(4800*time.Millisecond).Format(time.RFC3339Nano) + `","sessionId":"sess-1","message":{"id":"m1","model":"claude-sonnet-4-5","usage":{"input_tokens":1000,"cache_creation_input_tokens":0,"cache_read_input_tokens":4000,"output_tokens":400},"content":[{"type":"text","text":"done"}]}}`,
	}, "\n") + "\n"
	if err := os.WriteFile(filepath.Join(mainDir, "sess-1.jsonl"), []byte(mainJSONL), 0o644); err != nil {
		t.Fatalf("写入主日志失败: %v", err)
	}

	subJSONL := `{"type":"assistant","requestRef":"req-sub-1","isSidechain":true,"agentId":"sub1","timestamp":"` + reqTS.Add(1*time.Minute).Format(time.RFC3339Nano) + `","sessionId":"sess-1","message":{"id":"sm1","model":"gemini-4-neon","usage":{"input_tokens":500,"output_tokens":200},"content":[{"type":"text","text":"sub"}]}}` + "\n"
	if err := os.WriteFile(filepath.Join(subDir, "agent-sub1.jsonl"), []byte(subJSONL), 0o644); err != nil {
		t.Fatalf("写入子 Agent 日志失败: %v", err)
	}

	// 冷归档文件必须跳过
	coldJSONL := `{"type":"assistant","requestRef":"req-cold","timestamp":"` + reqTS.Format(time.RFC3339Nano) + `","sessionId":"cold","message":{"id":"cm1","model":"claude-opus-4","usage":{"input_tokens":9999,"output_tokens":999},"content":[{"type":"text","text":"cold"}]}}` + "\n"
	if err := os.WriteFile(filepath.Join(coldDir, "cold.jsonl"), []byte(coldJSONL), 0o644); err != nil {
		t.Fatalf("写入冷归档失败: %v", err)
	}

	// 2. 构造 Codex rollout 日志（含 response_id 1:1 去重与 task_complete TTFT）
	codexDayDir := filepath.Join(codexRoot, "sessions", "2026", "12", "11")
	if err := os.MkdirAll(codexDayDir, 0o755); err != nil {
		t.Fatalf("创建 Codex 目录失败: %v", err)
	}
	codexJSONL := strings.Join([]string{
		`{"timestamp":"` + reqTS.Format(time.RFC3339Nano) + `","type":"session_meta","payload":{"id":"codex-s1","cwd":"C:\\Users\\alice\\repo","model":"gpt-5-codex"}}`,
		`{"timestamp":"` + reqTS.Add(3*time.Second).Format(time.RFC3339Nano) + `","type":"token_usage_record","payload":{"response_id":"resp-1","model":"gpt-5-codex","input_tokens":2000,"cached_input_tokens":1000,"output_tokens":300,"duration_ms":3000}}`,
		`{"timestamp":"` + reqTS.Add(3*time.Second).Format(time.RFC3339Nano) + `","type":"token_usage_record","payload":{"response_id":"resp-1","model":"gpt-5-codex","input_tokens":2000,"cached_input_tokens":1000,"output_tokens":300,"duration_ms":3000}}`,
		`{"timestamp":"` + reqTS.Add(3100*time.Millisecond).Format(time.RFC3339Nano) + `","type":"event_msg","payload":{"type":"task_complete","response_id":"resp-1","time_to_first_token_ms":600}}`,
	}, "\n") + "\n"
	if err := os.WriteFile(filepath.Join(codexDayDir, "rollout-1.jsonl"), []byte(codexJSONL), 0o644); err != nil {
		t.Fatalf("写入 Codex 日志失败: %v", err)
	}

	cfg := config.DefaultConfig()
	cfg.Agents = []domain.AgentSourceConfig{
		{ID: "claude-default", Name: "Claude Code", Kind: config.AgentKindClaude, LogDir: claudeRoot, Enabled: true},
		{ID: "codex-1", Name: "Codex CLI", Kind: config.AgentKindCodex, LogDir: codexRoot, Enabled: true},
	}
	cfg.CustomPricing = []domain.ModelPricingRule{
		{Pattern: "gemini-4-neon", InputPerMTok: 1.0, OutputPerMTok: 4.0},
	}
	cfg.PrivacyMode = true

	svc := NewService(Options{
		Clock: func() time.Time { return now },
	})

	res, err := svc.Query(context.Background(), cfg, RangeToday, "", true)
	if err != nil {
		t.Fatalf("跨会话查询失败: %v", err)
	}
	// 期望：Claude 主会话 1 条 + Claude 子 Agent 1 条 + Codex 去重后 1 条 = 3 条（冷归档跳过）
	if res.KPI.TotalRequests != 3 {
		t.Fatalf("期望 3 条请求（跳过冷归档且去重），实际 %d: %+v", res.KPI.TotalRequests, res.Items)
	}
	if !res.KPI.HasCost || res.KPI.TotalCostUSD <= 0 {
		t.Fatalf("期望命中内置与自定义单价计算总费用，实际 %+v", res.KPI)
	}

	byID := make(map[string]domain.RequestMetricView)
	for _, it := range res.Items {
		byID[it.ID] = it
	}
	if mainReq, ok := byID["req-main-1"]; !ok || mainReq.TTFTMs != 800 || mainReq.TTFTApproximate || mainReq.TotalDurationMs != 4800 {
		t.Fatalf("Claude 主请求精确 TTFT 与耗时异常: %+v", mainReq)
	}
	if subReq, ok := byID["req-sub-1"]; !ok || !subReq.IsSubagent || !subReq.HasCost {
		t.Fatalf("Claude 子 Agent 自定义模型单价未生效: %+v", subReq)
	}
	if codexReq, ok := byID["resp-1"]; !ok || codexReq.TTFTMs != 600 || codexReq.TTFTApproximate {
		t.Fatalf("Codex task_complete TTFT 关联失败: %+v", codexReq)
	}
}
