package discovery

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/ZhaoJun233/sidexis/internal/domain"
)

func TestScanLocalAgentsFiveStatesAndSharedJunctionPool(t *testing.T) {
	home := t.TempDir()
	appData := filepath.Join(home, "AppData", "Roaming")

	// 1. 已配置且启用：~/.claude
	claudeDefault := filepath.Join(home, ".claude")
	mustWriteFile(t, filepath.Join(claudeDefault, "projects", "proj-a", "sess-1.jsonl"), `{"type":"user"}`+"\n")
	// 冷归档 transcripts/ 必须被严格跳过，不计入 SessionFileCount
	mustWriteFile(t, filepath.Join(claudeDefault, "projects", "transcripts", "cold.jsonl"), `{"type":"user"}`+"\n")

	// 2. 已配置但禁用：~/.claude-work
	claudeWork := filepath.Join(home, ".claude-work")
	mustWriteFile(t, filepath.Join(claudeWork, "projects", "proj-b", "sess-2.jsonl"), `{"type":"user"}`+"\n")

	// 3. 可直接导入的主日志池：~/.codex + 共享日志池多配置 ~/.codex-bili-s1（sessions 指向同一物理目录）
	codexDefault := filepath.Join(home, ".codex")
	codexSessions := filepath.Join(codexDefault, "sessions")
	mustWriteFile(t, filepath.Join(codexSessions, "2026", "rollout-1.jsonl"), `{"type":"session_meta"}`+"\n")

	codexProfile := filepath.Join(home, ".codex-bili-s1")
	if err := os.MkdirAll(codexProfile, 0o755); err != nil {
		t.Fatalf("创建多配置目录失败: %v", err)
	}
	codexProfileSessions := filepath.Join(codexProfile, "sessions")
	cmd := exec.Command("cmd", "/c", "mklink", "/J", codexProfileSessions, codexSessions)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("创建 Windows Junction 失败: %v, output=%s", err, string(out))
	}

	// 4. 未适配 Agent：Cursor（仅目录存在，严禁打开 SQLite 文件）
	cursorDir := filepath.Join(appData, "Cursor")
	mustWriteFile(t, filepath.Join(cursorDir, "state.vscdb"), "not-opened-sqlite")

	configured := []domain.AgentSourceConfig{
		{
			ID:      "claude-default",
			Name:    "Claude Code",
			Kind:    "claude",
			LogDir:  claudeDefault,
			Enabled: true,
		},
		{
			ID:      "claude-work-id",
			Name:    "工作号 Claude",
			Kind:    "claude",
			LogDir:  claudeWork,
			Enabled: false,
		},
	}

	results := ScanLocalAgents(t.Context(), configured, ScanOptions{
		HomeDir: home,
		AppData: appData,
		Getenv:  func(string) string { return "" },
		LookPath: func(bin string) (string, error) {
			if bin == "codex" || bin == "claude" {
				return `C:\bin\` + bin + ".exe", nil
			}
			return "", errors.New("not found")
		},
	})

	byPath := make(map[string]domain.DiscoveredAgentView, len(results))
	for _, item := range results {
		byPath[canonicalPathKey(item.DetectedPath)] = item
	}

	// 校验 1：available（~/.codex）
	codexView, ok := byPath[canonicalPathKey(codexDefault)]
	if !ok {
		t.Fatalf("未发现默认 Codex 目录: %+v", results)
	}
	if codexView.Status != domain.DiscoveryAvailable {
		t.Fatalf("期望 ~/.codex 状态为 available，实际 %q", codexView.Status)
	}
	if !codexView.CLIInstalled || codexView.SessionFileCount != 1 || codexView.LastActiveMs <= 0 {
		t.Fatalf("期望 ~/.codex CLI=true、会话文件数=1、有活跃时间，实际 %+v", codexView)
	}

	// 校验 2：shared_log_pool（~/.codex-bili-s1）
	profileView, ok := byPath[canonicalPathKey(codexProfile)]
	if !ok {
		t.Fatalf("未发现多配置 Codex 目录: %+v", results)
	}
	if profileView.Status != domain.DiscoverySharedLogPool {
		t.Fatalf("期望 ~/.codex-bili-s1 标为 shared_log_pool，实际 %q", profileView.Status)
	}
	if !profileView.IsSymlink || profileView.SharedWithLabel == "" {
		t.Fatalf("期望共享日志池标记 IsSymlink=true 且含 SharedWithLabel，实际 %+v", profileView)
	}

	// 校验 3：configured（~/.claude），且 transcripts/ 已被跳过
	claudeView, ok := byPath[canonicalPathKey(claudeDefault)]
	if !ok {
		t.Fatalf("未发现默认 Claude 目录")
	}
	if claudeView.Status != domain.DiscoveryConfigured || claudeView.MatchedAgentID != "claude-default" {
		t.Fatalf("期望 ~/.claude 为 configured 且关联 claude-default，实际 %+v", claudeView)
	}
	if claudeView.SessionFileCount != 1 {
		t.Fatalf("transcripts/ 必须被跳过，期望会话文件数=1，实际 %d", claudeView.SessionFileCount)
	}

	// 校验 4：configured_disabled（~/.claude-work）
	workView, ok := byPath[canonicalPathKey(claudeWork)]
	if !ok {
		t.Fatalf("未发现 ~/.claude-work")
	}
	if workView.Status != domain.DiscoveryConfiguredDisabled || workView.MatchedAgentID != "claude-work-id" {
		t.Fatalf("期望 ~/.claude-work 为 configured_disabled 且带 MatchedAgentID，实际 %+v", workView)
	}

	// 校验 5：unsupported（Cursor）
	cursorView, ok := byPath[canonicalPathKey(cursorDir)]
	if !ok {
		t.Fatalf("未发现 Cursor 目录")
	}
	if cursorView.Status != domain.DiscoveryUnsupported || cursorView.Supported || cursorView.CLIInstalled {
		t.Fatalf("期望 Cursor 为 unsupported，实际 %+v", cursorView)
	}
}

func TestDiscoveryStopsOnShutdown(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if got := ScanLocalAgents(ctx, nil, ScanOptions{LookPath: func(string) (string, error) { t.Fatal("退出后继续查找命令"); return "", nil }}); got != nil {
		t.Fatal(got)
	}
}

func TestScanLocalAgentsReadOnlyAndNoSideEffects(t *testing.T) {
	home := t.TempDir()
	codexDir := filepath.Join(home, ".codex")
	logFile := filepath.Join(codexDir, "sessions", "rollout-readonly.jsonl")
	mustWriteFile(t, logFile, `{"type":"session_meta"}`+"\n")

	beforeInfo, err := os.Stat(logFile)
	if err != nil {
		t.Fatalf("读取文件元信息失败: %v", err)
	}
	// 稍微停顿确保如果被误写会有明显 mtime 变化
	time.Sleep(15 * time.Millisecond)

	items := ScanLocalAgents(t.Context(), nil, ScanOptions{
		HomeDir:  home,
		Getenv:   func(string) string { return "" },
		LookPath: func(string) (string, error) { return "", errors.New("not found") },
		MaxFiles: 50,
	})
	if len(items) != 1 || items[0].Status != domain.DiscoveryAvailable {
		t.Fatalf("期望只读探测返回 1 条 available，实际 %+v", items)
	}

	afterInfo, err := os.Stat(logFile)
	if err != nil {
		t.Fatalf("复查文件元信息失败: %v", err)
	}
	if !beforeInfo.ModTime().Equal(afterInfo.ModTime()) || beforeInfo.Size() != afterInfo.Size() {
		t.Fatalf("只读探测不得修改任何原生日志文件")
	}
}

func mustWriteFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("创建父目录失败 %s: %v", path, err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("写入测试文件失败 %s: %v", path, err)
	}
}
