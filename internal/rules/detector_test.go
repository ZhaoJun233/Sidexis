package rules

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/ZhaoJun233/sidexis/internal/domain"
)

func writeRuleFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("创建目录失败: %v", err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("写入规则文件失败: %v", err)
	}
}

func TestDetectGlobalAndWorkspaceRules(t *testing.T) {
	tmp := t.TempDir()
	home := filepath.Join(tmp, "home")
	workspace := filepath.Join(tmp, "workspace")

	writeRuleFile(t, filepath.Join(home, "AGENTS.md"), "# Global Agents\n")
	writeRuleFile(t, filepath.Join(home, ".claude", "CLAUDE.md"), "# Global Claude\n")
	// 空文件不应计入有效规则
	writeRuleFile(t, filepath.Join(home, ".codex", "AGENTS.md"), "")

	writeRuleFile(t, filepath.Join(workspace, "AGENTS.md"), "# Workspace Agents\n")
	writeRuleFile(t, filepath.Join(workspace, ".claude", "CLAUDE.md"), "# Workspace Claude\n")

	fixed := time.Date(2026, 12, 14, 16, 30, 0, 0, time.UTC)
	view := Detect(workspace, DetectOptions{
		HomeDir: home,
		Clock:   func() time.Time { return fixed },
	})

	if view.GlobalCount != 2 || !slices.Equal(view.GlobalFiles, []string{"~/AGENTS.md", "~/.claude/CLAUDE.md"}) {
		t.Fatalf("全局规则识别异常: %+v", view)
	}
	if view.WorkspaceCount != 2 || !slices.Equal(view.WorkspaceFiles, []string{"AGENTS.md", ".claude/CLAUDE.md"}) {
		t.Fatalf("工作区规则识别异常: %+v", view)
	}
	if view.CheckedAtMs != fixed.UnixMilli() {
		t.Fatalf("检查时间戳不匹配: %d", view.CheckedAtMs)
	}
}

func TestDetectEmptyEnvironmentAndRedaction(t *testing.T) {
	tmp := t.TempDir()
	view := Detect(filepath.Join(tmp, "missing"), DetectOptions{HomeDir: filepath.Join(tmp, "empty-home")})
	if view.GlobalCount != 0 || view.WorkspaceCount != 0 || len(view.GlobalFiles) != 0 || len(view.WorkspaceFiles) != 0 {
		t.Fatalf("空环境应返回零命中: %+v", view)
	}

	raw := domain.AgentRulesView{
		GlobalCount:    1,
		WorkspaceCount: 2,
		GlobalFiles:    []string{"~/.claude/CLAUDE.md"},
		WorkspaceFiles: []string{"AGENTS.md", "CLAUDE.md"},
	}
	snap := domain.RedactSnapshot(domain.AppSnapshot{Rules: &raw})
	if snap.Rules == nil {
		t.Fatal("脱敏后 Rules 不应为空")
	}
	if snap.Rules.GlobalCount != 1 || snap.Rules.WorkspaceCount != 2 {
		t.Fatalf("脱敏后应保留命中数量: %+v", snap.Rules)
	}
	if len(snap.Rules.GlobalFiles) != 0 || len(snap.Rules.WorkspaceFiles) != 0 {
		t.Fatalf("隐私模式必须清空具体文件列表: %+v", snap.Rules)
	}
	// 不修改原始结构
	if len(raw.WorkspaceFiles) != 2 {
		t.Fatal("脱敏不应修改原结构")
	}
}
