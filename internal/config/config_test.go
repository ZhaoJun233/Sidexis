package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ZhaoJun233/sidexis/internal/domain"
)

func TestAppearanceAndSourceRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	theme, mode := "LIGHT", "glass"
	agents := []domain.AgentSourceConfig{{ID: "work", Kind: "pi", Enabled: true}}
	updated := DefaultConfig().ApplyPatch(Patch{Theme: &theme, BackdropMode: &mode, Agents: &agents})
	if err := Save(path, updated); err != nil {
		t.Fatal(err)
	}
	loaded, recovered, err := Load(path)
	view := loaded.ToSummary()
	if err != nil || recovered || view.Theme != ThemeLight || view.BackdropMode != BackdropGlass || len(view.Agents) != 1 || view.Agents[0].Kind != "pi" || filepath.Base(view.Agents[0].LogDir) != "agent" {
		t.Fatalf("主题、材质或来源未保留: %+v, %v", view, err)
	}
	invalid := "unknown"
	if fallback := loaded.ApplyPatch(Patch{Theme: &invalid}); fallback.Theme != ThemeDark || fallback.BackdropMode != BackdropGlass {
		t.Fatal("非法主题应独立回退")
	}
}

func TestConfigLoadSaveAndCorruptFallback(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "Sidexis", "config.json")

	t.Run("文件不存在时返回默认配置", func(t *testing.T) {
		cfg, recovered, err := Load(cfgPath)
		if err != nil {
			t.Fatalf("加载不存在配置不应报错: %v", err)
		}
		if recovered {
			t.Fatal("不存在文件不应标记为损坏恢复")
		}
		if cfg.WarnThreshold != 0.65 || cfg.RedThreshold != 0.80 || cfg.Hotkey != DefaultHotkey {
			t.Fatalf("默认值不符预期: %+v", cfg)
		}
	})

	t.Run("原子落盘并重新读取", func(t *testing.T) {
		orig := DefaultConfig()
		orig.WarnThreshold = 0.60
		orig.RedThreshold = 0.85
		orig.HideCost = true
		orig.PrivacyMode = true
		orig.ModelWindowOverrides["custom-model"] = 400_000

		if err := Save(cfgPath, orig); err != nil {
			t.Fatalf("保存配置失败: %v", err)
		}

		// 检查同目录不残留临时文件
		entries, err := os.ReadDir(filepath.Dir(cfgPath))
		if err != nil {
			t.Fatalf("读取配置目录失败: %v", err)
		}
		for _, e := range entries {
			if strings.HasSuffix(e.Name(), ".tmp") {
				t.Fatalf("发现未清理的临时文件: %s", e.Name())
			}
		}

		loaded, recovered, err := Load(cfgPath)
		if err != nil || recovered {
			t.Fatalf("重新加载失败: err=%v recovered=%v", err, recovered)
		}
		if loaded.WarnThreshold != 0.60 || loaded.RedThreshold != 0.85 || !loaded.HideCost || !loaded.PrivacyMode {
			t.Fatalf("读取结果不匹配: %+v", loaded)
		}
		if loaded.ModelWindowOverrides["custom-model"] != 400_000 {
			t.Fatalf("自定义模型窗口未持久化: %+v", loaded.ModelWindowOverrides)
		}
	})

	t.Run("配置文件损坏或截断时自动备份并回退默认值", func(t *testing.T) {
		if err := os.WriteFile(cfgPath, []byte(`{"warnThreshold": 0.7, "broken":`), 0o644); err != nil {
			t.Fatalf("写入损坏文件失败: %v", err)
		}

		cfg, recovered, err := Load(cfgPath)
		if err != nil {
			t.Fatalf("损坏配置不得阻塞启动: %v", err)
		}
		if !recovered {
			t.Fatal("损坏配置应返回 recovered=true")
		}
		if cfg.WarnThreshold != 0.65 || cfg.RedThreshold != 0.80 {
			t.Fatalf("损坏后应回退默认值: %+v", cfg)
		}

		// 确认已生成损坏备份副本
		entries, err := os.ReadDir(filepath.Dir(cfgPath))
		if err != nil {
			t.Fatalf("读取目录失败: %v", err)
		}
		foundBackup := false
		for _, e := range entries {
			if strings.Contains(e.Name(), ".corrupt.") && strings.HasSuffix(e.Name(), ".bak") {
				foundBackup = true
				break
			}
		}
		if !foundBackup {
			t.Fatal("未找到损坏配置备份文件")
		}
	})
}

func TestApplyPatchAndNormalize(t *testing.T) {
	base := DefaultConfig()
	warn := 0.90
	red := 0.50 // 故意非法：红线低于黄线
	edge := "top"
	mode := "unknown"
	patched := base.ApplyPatch(Patch{
		WarnThreshold: &warn,
		RedThreshold:  &red,
		DockEdge:      &edge,
		BackdropMode:  &mode,
	})
	if patched.RedThreshold <= patched.WarnThreshold {
		t.Fatalf("归一化后红线必须高于黄线: warn=%v red=%v", patched.WarnThreshold, patched.RedThreshold)
	}
	if patched.DockEdge != DockRight {
		t.Fatalf("非法停靠方向应回退 right，实际 %s", patched.DockEdge)
	}
	if patched.BackdropMode != BackdropAcrylic {
		t.Fatalf("非法背景模式应回退 acrylic，实际 %s", patched.BackdropMode)
	}
}

func TestSessionAliasesAndHiddenSessionsNormalizeAndTrim(t *testing.T) {
	cfg := DefaultConfig()
	// 测试换行折叠、空白裁剪、64 runes 截断与空条目剔除
	longAlias := "  " + strings.Repeat("中", 70) + "\r\n尾部  "
	cfg.SessionAliases = map[string]string{
		"s1":  "  主线\r\n重构\n任务  ",
		"s2":  longAlias,
		"s3":  "   \r\n  ",
		"   ": "无效键",
	}
	// 注入超过 200 条别名验证确定性裁剪
	for i := 0; i < 210; i++ {
		cfg.SessionAliases[fmt.Sprintf("alias-%03d", i)] = fmt.Sprintf("名称-%03d", i)
	}

	// 注入非法隐藏项与超过 200 条隐藏记录验证淘汰最早者
	cfg.HiddenSessions = map[string]HiddenSessionRecord{
		"invalid-zero": {HiddenAtMs: 0, Name: "零时间戳", Source: "claude"},
		"":             {HiddenAtMs: 9999, Name: "空ID", Source: "claude"},
	}
	for i := 1; i <= 205; i++ {
		cfg.HiddenSessions[fmt.Sprintf("hid-%03d", i)] = HiddenSessionRecord{
			HiddenAtMs: int64(i * 1000),
			Name:       fmt.Sprintf("隐藏会话-%03d", i),
			Source:     "claude",
		}
	}

	cfg.Normalize()

	if len(cfg.SessionAliases) != MaxSessionAliases {
		t.Fatalf("别名总数应裁剪至 %d，实际 %d", MaxSessionAliases, len(cfg.SessionAliases))
	}
	// 验证 NormalizeSessionAlias 单独行为
	if got := NormalizeSessionAlias("  主线\r\n重构\n任务  "); got != "主线 重构 任务" {
		t.Fatalf("换行折叠与空白裁剪不符合预期: %q", got)
	}
	if got := NormalizeSessionAlias(longAlias); len([]rune(got)) != MaxSessionAliasRunes {
		t.Fatalf("期望截断至 %d runes，实际 %d", MaxSessionAliasRunes, len([]rune(got)))
	}

	if len(cfg.HiddenSessions) != MaxHiddenSessions {
		t.Fatalf("隐藏会话总数应裁剪至 %d，实际 %d", MaxHiddenSessions, len(cfg.HiddenSessions))
	}
	if _, exists := cfg.HiddenSessions["hid-001"]; exists {
		t.Fatal("最早的隐藏记录 hid-001 应被淘汰")
	}
	if _, exists := cfg.HiddenSessions["hid-205"]; !exists {
		t.Fatal("最新的隐藏记录 hid-205 应被保留")
	}

	summary := cfg.ToSummary()
	if len(summary.HiddenSessions) != MaxHiddenSessions {
		t.Fatalf("ToSummary 隐藏列表长度不符: %d", len(summary.HiddenSessions))
	}
	if summary.HiddenSessions[0].SessionID != "hid-205" {
		t.Fatalf("ToSummary 应按 HiddenAtMs 倒序排列，首条实际为 %s", summary.HiddenSessions[0].SessionID)
	}
}

func TestApplyPatchPreventsRedactedPlaceholderWriteback(t *testing.T) {
	base := DefaultConfig()
	realClaude := `C:\Users\alice\.claude`
	realCodex := `D:\Users\alice\.codex`
	base.ClaudeDir = realClaude
	base.Agents = []domain.AgentSourceConfig{
		{ID: "claude-default", Name: "Claude Code", Kind: AgentKindClaude, LogDir: realClaude, Enabled: true},
		{ID: "codex-main", Name: "Codex CLI", Kind: AgentKindCodex, LogDir: realCodex, Enabled: true},
	}

	redactedAgents := []domain.AgentSourceConfig{
		{ID: "claude-default", Name: "Claude Code", Kind: AgentKindClaude, LogDir: `<USER_HOME>\.claude`, Enabled: true},
		{ID: "codex-main", Name: "Codex CLI", Kind: AgentKindCodex, LogDir: `D:\Users\<user>\.codex`, Enabled: false},
	}
	redactedClaudeDir := `<USER_HOME>\.claude`

	next := base.ApplyPatch(Patch{
		ClaudeDir: &redactedClaudeDir,
		Agents:    &redactedAgents,
	})

	if next.ClaudeDir != realClaude {
		t.Fatalf("ClaudeDir 不得被脱敏占位符覆盖: got=%q want=%q", next.ClaudeDir, realClaude)
	}
	if next.Agents[0].LogDir != realClaude {
		t.Fatalf("claude-default LogDir 不得被 <USER_HOME> 覆盖: got=%q", next.Agents[0].LogDir)
	}
	if next.Agents[1].LogDir != realCodex || next.Agents[1].Enabled != false {
		t.Fatalf("codex-main 应保留真实路径且应用启用态变更: %+v", next.Agents[1])
	}
}
