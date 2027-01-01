package registry

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/ZhaoJun233/sidexis/internal/domain"
	"github.com/ZhaoJun233/sidexis/internal/ingestion/transcript"
)

type identityFixture struct{}

func (identityFixture) Name() string { return "mock" }
func (identityFixture) Start(ctx context.Context, out chan<- domain.SessionEvent) error {
	select {
	case out <- domain.SessionEvent{Source: "mock", AdapterKind: "mock", IsMock: true, RequestMetric: &domain.RequestMetricPayload{IsMock: true, Status: "ok", ErrorSummary: "stale"}}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func TestTranscriptSnapshotCannotGrowAfterBudgetCheck(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "session.jsonl")
	row := []byte(`{"type":"message","id":"a","message":{"role":"assistant","usage":{"input":12,"output":7}}}` + "\n")
	if err := os.WriteFile(path, row, 0600); err != nil {
		t.Fatal(err)
	}
	file, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	var snapshot bytes.Buffer
	budget := HistoryBudget{Records: 1}
	err = readTranscriptSnapshot(t.Context(), file, &budget, &snapshot)
	file.Close()
	if err != nil || budget.Records != 0 {
		t.Fatal(err, budget)
	}
	if err := os.WriteFile(path, bytes.Repeat(row, 3), 0600); err != nil {
		t.Fatal(err)
	}
	n := 0
	adapter := transcript.Adapter{Kind: "pi", Root: root}
	if err := adapter.VisitSnapshot(t.Context(), path, snapshot.Bytes(), time.Now(), time.Time{}, nil, func(domain.RequestMetricView) error { n++; return nil }); err != nil || n != 1 {
		t.Fatal(err, n)
	}
}

func TestTrustedIdentity(t *testing.T) {
	for _, d := range All() {
		if d.Supported && string(domain.SourceKindForAdapter(d.Kind)) != d.Kind {
			t.Fatal(d.Kind)
		}
	}
	if domain.SourceKindForAdapter("mock") != domain.SourceOther || domain.SourceKindForAdapter("private") != domain.SourceOther {
		t.Fatal("open kind")
	}
	out := make(chan domain.SessionEvent, 1)
	a := identifiedAdapter{identityFixture{}, "pi", "id", 42}
	if err := a.Start(context.Background(), out); err != nil {
		t.Fatal(err)
	}
	ev := <-out
	if ev.SourceInstanceID != 42 || ev.AdapterKind != "pi" || ev.SourceID != "id" || ev.IsMock || ev.RequestMetric.IsMock || ev.RequestMetric.ErrorSummary != "" {
		t.Fatal(ev)
	}
	dir := t.TempDir()
	sessions := filepath.Join(dir, "sessions")
	if err := os.Mkdir(sessions, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sessions, "rollout-s.jsonl"), []byte(`{"type":"token_usage_record","payload":{"response_id":"r"}}`), 0600); err != nil {
		t.Fatal(err)
	}
	rows, err := ScanHistory(context.Background(), domain.AgentSourceConfig{Kind: "codex", Name: "mock", ID: "real", LogDir: dir}, time.Time{}, nil)
	if err != nil || len(rows) != 1 || rows[0].SourceKind != domain.SourceCodex || rows[0].SourceID != "real" || rows[0].IsMock {
		t.Fatal(rows, err)
	}
}

func TestRegistryDescriptorsAndFactories(t *testing.T) {
	all := All()
	if len(all) < 9 {
		t.Fatalf("期望至少声明 9 个 Agent 描述符，实际 %d", len(all))
	}

	if !IsSupportedKind("claude") || !IsSupportedKind("CODEX") {
		t.Fatalf("claude 与 codex 必须标记为已支持")
	}
	if IsSupportedKind("orca") || IsSupportedKind("qoder") || IsSupportedKind("unknown") {
		t.Fatalf("未适配或未知类型不应标记为已支持")
	}

	claudeSpec := domain.AgentSourceConfig{
		ID:      "claude-default",
		Name:    "Claude Code",
		Kind:    "claude",
		LogDir:  t.TempDir(),
		Enabled: true,
	}
	ad, src, err := NewAdapter(claudeSpec)
	if err != nil {
		t.Fatalf("构建 Claude 适配器失败: %v", err)
	}
	if src != "claude" || ad.Name() != "claude" {
		t.Fatalf("期望默认 Claude sourceName 为 claude，实际 src=%q name=%q", src, ad.Name())
	}

	codexSpec := domain.AgentSourceConfig{
		ID:      "codex-work",
		Name:    "Codex 工作号",
		Kind:    "codex",
		LogDir:  t.TempDir(),
		Enabled: true,
	}
	ad2, src2, err := NewAdapter(codexSpec)
	if err != nil {
		t.Fatalf("构建 Codex 适配器失败: %v", err)
	}
	if src2 != "Codex 工作号" || ad2.Name() != "Codex 工作号" {
		t.Fatalf("期望自定义名称作为 sourceName，实际 src=%q name=%q", src2, ad2.Name())
	}

	if _, _, err := NewAdapter(domain.AgentSourceConfig{ID: "c1", Kind: "orca", LogDir: t.TempDir()}); err == nil {
		t.Fatalf("不支持的 Agent 类型应返回错误")
	}
}

func TestCollectProfileRootsSkipsJunkAndPrioritizesEnv(t *testing.T) {
	home := t.TempDir()
	mustMkdir := func(name string) string {
		p := filepath.Join(home, name)
		if err := os.MkdirAll(p, 0o755); err != nil {
			t.Fatalf("创建目录失败 %s: %v", p, err)
		}
		return p
	}

	mustMkdir(".claude")
	mustMkdir(".claude-work")
	mustMkdir(".claude-backup")
	mustMkdir(".claude-old-2025")
	mustMkdir(".claude-cache")
	envDir := mustMkdir("custom-claude-env")

	desc, ok := Get("claude")
	if !ok {
		t.Fatalf("缺少 claude 描述符")
	}

	roots := desc.CandidateRoots(CandidateEnv{
		HomeDir: home,
		Getenv: func(k string) string {
			if k == "CLAUDE_CONFIG_DIR" {
				return envDir
			}
			return ""
		},
	})

	if len(roots) != 3 {
		t.Fatalf("期望命中 3 个有效候选（环境变量 + 默认 + work），实际 %d: %+v", len(roots), roots)
	}
	if roots[0].Path != envDir || roots[0].Priority != 0 {
		t.Fatalf("环境变量指定目录应具有最高优先级 0，实际 %+v", roots[0])
	}
	if roots[1].Path != filepath.Join(home, ".claude") || roots[1].Priority != 1 {
		t.Fatalf("标准默认目录应具有优先级 1，实际 %+v", roots[1])
	}
	if roots[2].Path != filepath.Join(home, ".claude-work") || roots[2].Priority != 2 {
		t.Fatalf("多配置子目录应具有优先级 2，实际 %+v", roots[2])
	}
}
