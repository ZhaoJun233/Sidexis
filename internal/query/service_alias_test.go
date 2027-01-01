package query

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/ZhaoJun233/sidexis/internal/config"
	"github.com/ZhaoJun233/sidexis/internal/domain"
)

func TestQueryAppliesSessionAliasesAndInvalidatesCache(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 12, 14, 0, 0, 0, time.Local)
	ts := now.Add(-10 * time.Minute).UTC().Format(time.RFC3339Nano)

	// 构造一条真实 Codex rollout 日志用于今日历史扫描
	rolloutPath := filepath.Join(dir, "sessions", "2026", "rollout-sess-q1.jsonl")
	if err := os.MkdirAll(filepath.Dir(rolloutPath), 0o755); err != nil {
		t.Fatalf("创建目录失败: %v", err)
	}
	content := `{"timestamp":"` + ts + `","type":"session_meta","payload":{"session_id":"sess-q1","cwd":"E:\\work\\demo","model":"gpt-5.3-codex"}}` + "\n" +
		`{"timestamp":"` + ts + `","type":"token_usage_record","payload":{"response_id":"resp-1","model":"gpt-5.3-codex","input_tokens":1000,"output_tokens":500,"duration_ms":2000}}` + "\n"
	if err := os.WriteFile(rolloutPath, []byte(content), 0o644); err != nil {
		t.Fatalf("写入 rollout 文件失败: %v", err)
	}

	svc := NewService(Options{
		Clock:    func() time.Time { return now },
		CacheTTL: time.Minute,
	})

	cfg := config.DefaultConfig()
	cfg.Agents = []domain.AgentSourceConfig{
		{
			ID:      "codex-1",
			Name:    "Codex CLI",
			Kind:    "codex",
			LogDir:  dir,
			Enabled: true,
		},
	}

	// 第一次查询：无别名，应返回默认目录名
	res1, err := svc.Query(context.Background(), cfg, RangeToday, "", false)
	if err != nil {
		t.Fatalf("Query 失败: %v", err)
	}
	if len(res1.Items) != 1 || res1.Items[0].SessionName != "demo" {
		t.Fatalf("期望无别名时返回原生会话名 demo，实际 %+v", res1.Items)
	}

	// 第二次查询：写入自定义别名后（即便未 forceRefresh），指纹变化应触发新结果覆写 SessionName
	cfg.SessionAliases = map[string]string{"sess-q1": "重构宽查询面板"}
	res2, err := svc.Query(context.Background(), cfg, RangeToday, "", false)
	if err != nil {
		t.Fatalf("Query 失败: %v", err)
	}
	if len(res2.Items) != 1 || res2.Items[0].SessionName != "重构宽查询面板" {
		t.Fatalf("期望自定义别名同步覆盖宽查询 SessionName，实际 %+v", res2.Items)
	}

	if res2.SnapshotGeneration <= res1.SnapshotGeneration || res2.Items[0].SourceKind != domain.SourceCodex || res2.Items[0].SourceID != "codex-1" {
		t.Fatal(res2)
	}

	// 隐藏会话后，本地预算核算仍必须按全量真实日志计费
	cfg.HiddenSessions = map[string]config.HiddenSessionRecord{
		"sess-q1": {HiddenAtMs: now.UnixMilli(), Name: "重构宽查询面板", Source: "Codex CLI"},
	}
	usage, budgetErr := svc.ComputeBudgetUsage(context.Background(), cfg, config.BudgetPeriodDaily, config.QuotaScopeGlobal)
	if budgetErr != nil || usage.Truncated {
		t.Fatal(usage, budgetErr)
	}
	totalTokens := usage.TotalTokens
	if totalTokens != 1500 {
		t.Fatalf("本地预算必须按全量真实日志计费，不受隐藏影响；期望 1500，实际 %d", totalTokens)
	}
}
