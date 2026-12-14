// Package rules 提供对本地常见 Agent 规则文件（AGENTS.md / CLAUDE.md）的纯只读存在性感知。
// 本包仅执行只读文件元信息检查，不读取敏感正文、不写盘、不调用任何外部命令。
package rules

import (
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/ZhaoJun233/sidexis/internal/domain"
	"github.com/ZhaoJun233/sidexis/internal/ingestion"
)

// DetectOptions 配置规则文件只读探测器的可注入环境参数
type DetectOptions struct {
	HomeDir string
	Clock   func() time.Time
}

// Detect 纯只读检查全局用户目录与当前会话工作区下常见的 Agent 规则文件是否存在
func Detect(projectPath string, opts DetectOptions) domain.AgentRulesView {
	now := time.Now()
	if opts.Clock != nil {
		now = opts.Clock()
	}
	home := strings.TrimSpace(opts.HomeDir)
	if home == "" {
		home, _ = os.UserHomeDir()
	}

	globalFiles := detectGlobalRules(home)
	workspaceFiles := detectWorkspaceRules(projectPath)

	return domain.AgentRulesView{
		GlobalCount:    len(globalFiles),
		WorkspaceCount: len(workspaceFiles),
		GlobalFiles:    globalFiles,
		WorkspaceFiles: workspaceFiles,
		CheckedAtMs:    now.UnixMilli(),
	}
}

func detectGlobalRules(home string) []string {
	if home == "" {
		return nil
	}
	// 先解析 ~/.codex 与 ~/.claude 符号链接或目录联接，保持与本机真实路径一致
	codexDir := resolveDirBestEffort(filepath.Join(home, ".codex"))
	claudeDir := resolveDirBestEffort(filepath.Join(home, ".claude"))

	targets := []struct {
		label string
		path  string
	}{
		{label: "~/AGENTS.md", path: filepath.Join(home, "AGENTS.md")},
		{label: "~/.codex/AGENTS.md", path: filepath.Join(codexDir, "AGENTS.md")},
		{label: "~/.claude/CLAUDE.md", path: filepath.Join(claudeDir, "CLAUDE.md")},
	}

	var found []string
	for _, t := range targets {
		if isNonEmptyRegularFile(t.path) {
			found = append(found, t.label)
		}
	}
	return found
}

func detectWorkspaceRules(projectPath string) []string {
	projectPath = strings.TrimSpace(projectPath)
	if projectPath == "" {
		return nil
	}
	root := resolveDirBestEffort(projectPath)
	info, err := os.Stat(root)
	if err != nil || !info.IsDir() {
		return nil
	}

	candidates := []string{"AGENTS.md", "CLAUDE.md", ".claude/CLAUDE.md"}
	var found []string
	for _, rel := range candidates {
		full := filepath.Join(root, filepath.FromSlash(rel))
		if isNonEmptyRegularFile(full) {
			found = append(found, rel)
		}
	}
	return found
}

func resolveDirBestEffort(dir string) string {
	if dir == "" {
		return ""
	}
	if realPath, err := ingestion.ResolveRealPath(dir); err == nil && realPath != "" {
		return realPath
	}
	return filepath.Clean(dir)
}

func isNonEmptyRegularFile(path string) bool {
	if path == "" {
		return false
	}
	info, err := os.Stat(path)
	return err == nil && !info.IsDir() && info.Size() > 0
}
