package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ZhaoJun233/sidexis/internal/config"
	"github.com/ZhaoJun233/sidexis/internal/discovery"
	"github.com/ZhaoJun233/sidexis/internal/domain"
)

func newTestAppWithHome(t *testing.T, homeDir string, initialCfg config.Config) (*App, string) {
	t.Helper()
	cfgPath := filepath.Join(t.TempDir(), "config.json")
	if err := config.Save(cfgPath, initialCfg); err != nil {
		t.Fatalf("保存初始配置失败: %v", err)
	}

	app := NewApp(false, "")
	app.disableNative = true
	app.cfgPath = cfgPath
	app.driver = &fakeWindowDriver{}
	app.discoveryOpts = discovery.ScanOptions{
		HomeDir: homeDir,
		AppData: filepath.Join(homeDir, "AppData"),
		Getenv:  func(string) string { return "" },
		LookPath: func(bin string) (string, error) {
			if bin == "codex" || bin == "claude" {
				return `C:\bin\` + bin + ".exe", nil
			}
			return "", errors.New("not found")
		},
	}

	app.startup(context.Background())
	t.Cleanup(func() {
		app.shutdown(context.Background())
	})
	return app, cfgPath
}

func TestAppDiscoveryPrivacyNoRedactedWritebackAndIDOperations(t *testing.T) {
	// 构造含 Users 段的路径以验证隐私模式脱敏与防回写
	base := t.TempDir()
	fakeHome := filepath.Join(base, "Users", "alice")
	claudeDir := filepath.Join(fakeHome, ".claude")
	codexDir := filepath.Join(fakeHome, ".codex")
	if err := os.MkdirAll(filepath.Join(claudeDir, "projects"), 0o755); err != nil {
		t.Fatalf("创建测试目录失败: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(codexDir, "sessions"), 0o755); err != nil {
		t.Fatalf("创建测试目录失败: %v", err)
	}

	initCfg := config.DefaultConfig()
	initCfg.PrivacyMode = true
	initCfg.ClaudeDir = claudeDir
	initCfg.Agents = []domain.AgentSourceConfig{
		{
			ID:      "claude-default",
			Name:    "Claude Code",
			Kind:    "claude",
			LogDir:  claudeDir,
			Enabled: true,
		},
	}

	app, cfgPath := newTestAppWithHome(t, fakeHome, initCfg)

	// 等待启动静默扫描把 PendingImportCount=1 推入 Hub
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if app.GetSnapshot().DiscoverySummary.PendingImportCount == 1 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if got := app.GetSnapshot().DiscoverySummary.PendingImportCount; got != 1 {
		t.Fatalf("启动静默探测期望 PendingImportCount=1，实际 %d", got)
	}

	// 1. 隐私模式下 ScanLocalAgents 返回的路径必须已脱敏，且不包含真实用户名 alice
	scanned, err := app.ScanLocalAgents()
	if err != nil {
		t.Fatalf("ScanLocalAgents 失败: %v", err)
	}
	var codexCandID string
	for _, it := range scanned {
		if it.Kind == "codex" && it.Status == domain.DiscoveryAvailable {
			codexCandID = it.CandidateID
			if it.DetectedPath != "" || it.RealLogPath != "" {
				t.Fatalf("隐私模式下 ScanLocalAgents 应清空路径: %s", it.DetectedPath)
			}
		}
	}
	if codexCandID == "" {
		t.Fatalf("未探测到可导入的 Codex 候选: %+v", scanned)
	}

	// 2. 按 CandidateID 导入时必须写入缓存中的真实未脱敏路径，绝不回写 <user>/<USER_HOME>
	updatedCfg, err := app.ImportDiscoveredAgents([]string{codexCandID})
	if err != nil {
		t.Fatalf("ImportDiscoveredAgents 失败: %v", err)
	}
	if len(updatedCfg.Agents) != 2 {
		t.Fatalf("期望导入后有 2 个 Agent，实际 %d", len(updatedCfg.Agents))
	}
	var importedAgent domain.AgentSourceConfig
	for _, ag := range updatedCfg.Agents {
		if ag.Kind == "codex" {
			importedAgent = ag
		}
	}
	if importedAgent.LogDir != "" {
		t.Fatal("导入摘要未脱敏")
	}
	persisted, _, loadErr := config.Load(cfgPath)
	if loadErr != nil || len(persisted.Agents) != 2 || persisted.Agents[1].LogDir != codexDir {
		t.Fatal("落盘路径不准确", loadErr)
	}

	// 校验落盘文件不含任何脱敏占位符
	rawBytes, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatalf("读取落盘配置失败: %v", err)
	}
	rawJSON := string(rawBytes)
	if strings.Contains(rawJSON, "<user>") || strings.Contains(rawJSON, "<USER_HOME>") {
		t.Fatalf("config.json 中严禁出现脱敏占位符: %s", rawJSON)
	}

	// 3. 按 ID 禁用与移除 Agent，不受隐私模式影响
	cfgDisabled, err := app.SetAgentEnabled(importedAgent.ID, false)
	if err != nil {
		t.Fatalf("SetAgentEnabled 失败: %v", err)
	}
	for _, ag := range cfgDisabled.Agents {
		if ag.ID == importedAgent.ID && ag.Enabled {
			t.Fatalf("期望 %s 已禁用", importedAgent.ID)
		}
	}

	cfgRemoved, err := app.RemoveAgent(importedAgent.ID)
	if err != nil {
		t.Fatalf("RemoveAgent 失败: %v", err)
	}
	if len(cfgRemoved.Agents) != 1 {
		t.Fatalf("期望移除后剩余 1 个 Agent，实际 %d", len(cfgRemoved.Agents))
	}
}

func TestTrustedIdentityAndRetryTerminalState(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.Agents = []domain.AgentSourceConfig{}
	a, path := newTestAppWithHome(t, t.TempDir(), cfg)
	now := time.Now()
	ev := domain.SessionEvent{Source: "mock", AdapterKind: "claude", SourceID: "real", SessionID: "s", Type: domain.EventRequestMetric, Timestamp: now, RequestMetric: &domain.RequestMetricPayload{RequestID: "r", Status: "error", ErrorSummary: "permission denied"}}
	a.hub.Events() <- ev
	first := a.GetSnapshot()
	if first.ActiveSession == nil || first.ActiveSession.IsMock || first.ActiveSession.SourceKind != domain.SourceClaude || first.ActiveSession.Requests[0].ErrorCategory != domain.ErrorPermissionDenied {
		t.Fatal(first.ActiveSession)
	}
	retry := ev
	retry.Timestamp = now.Add(time.Second)
	retry.RequestMetric = &domain.RequestMetricPayload{RequestID: "r", Status: "ok", ErrorSummary: "old error"}
	a.hub.Events() <- retry
	a.hub.Events() <- ev
	after := a.GetSnapshot()
	if after.ViewGeneration <= first.ViewGeneration || len(after.ActiveSession.Requests) != 1 {
		t.Fatal(after)
	}
	row := after.ActiveSession.Requests[0]
	if row.Status != "ok" || row.ErrorSummary != "" || row.ErrorCategory != "" || row.IsMock || row.SourceID != "real" {
		t.Fatal(row)
	}
	if err := a.RenameSession("s", "真实会话"); err != nil {
		t.Fatal(err)
	}
	loaded, _, err := config.Load(path)
	if err != nil || loaded.SessionAliases["s"] != "真实会话" {
		t.Fatal("显示名混入模拟分支", err)
	}
	a.hub.ClearSourceSessions(a.runCtx, "mock")
	if a.GetSnapshot().ActiveSession == nil {
		t.Fatal("模拟清理误删真实会话")
	}
}

func TestAppRenameHideMockIsolationAndAsyncAutoResurface(t *testing.T) {
	home := t.TempDir()
	initCfg := config.DefaultConfig()
	initCfg.Agents = []domain.AgentSourceConfig{}
	app, cfgPath := newTestAppWithHome(t, home, initCfg)

	now := time.Now()
	// 注入一条真实会话和一条 Mock 会话
	app.hub.Events() <- domain.SessionEvent{
		Source:    "claude",
		SessionID: "real-s1",
		Type:      domain.EventSessionMeta,
		Timestamp: now,
		Meta:      &domain.SessionMetaPayload{Name: "默认真实名", ExplicitName: true},
	}
	app.hub.Events() <- domain.SessionEvent{
		IsMock: true, AdapterKind: "mock",
		Source:    "mock",
		SessionID: "mock-s1",
		Type:      domain.EventSessionMeta,
		Timestamp: now,
		Meta:      &domain.SessionMetaPayload{Name: "默认模拟名", ExplicitName: true},
	}
	_ = app.GetSnapshot()

	// 1. Mock 会话改名与隐藏绝不写盘 config.json
	if err := app.RenameSession("mock-s1", "演示专属名"); err != nil {
		t.Fatalf("Mock RenameSession 失败: %v", err)
	}
	if err := app.HideSession("mock-s1"); err != nil {
		t.Fatalf("Mock HideSession 失败: %v", err)
	}
	loaded, _, err := config.Load(cfgPath)
	if err != nil {
		t.Fatalf("读取 config.json 失败: %v", err)
	}
	if _, ok := loaded.SessionAliases["mock-s1"]; ok {
		t.Fatalf("Mock 别名不应写入 config.json")
	}
	if _, ok := loaded.HiddenSessions["mock-s1"]; ok {
		t.Fatalf("Mock 隐藏记录不应写入 config.json")
	}

	// 2. 真实会话改名与隐藏必须原子落盘 config.json
	if err := app.RenameSession("real-s1", "核心交付会话"); err != nil {
		t.Fatalf("真实 RenameSession 失败: %v", err)
	}
	if err := app.HideSession("real-s1"); err != nil {
		t.Fatalf("真实 HideSession 失败: %v", err)
	}
	loaded, _, err = config.Load(cfgPath)
	if err != nil {
		t.Fatalf("读取 config.json 失败: %v", err)
	}
	if loaded.SessionAliases["real-s1"] != "核心交付会话" {
		t.Fatalf("真实会话别名未落盘: %+v", loaded.SessionAliases)
	}
	hiddenRec, ok := loaded.HiddenSessions["real-s1"]
	if !ok || hiddenRec.HiddenAtMs <= 0 {
		t.Fatalf("真实会话隐藏记录未落盘: %+v", loaded.HiddenSessions)
	}

	// 3. 真实会话收到续聊内容事件后自动重现，并异步清理 config.json 中的隐藏记录
	app.hub.Events() <- domain.SessionEvent{
		Source:     "claude",
		SessionID:  "real-s1",
		Type:       domain.EventUserPrompt,
		Timestamp:  time.UnixMilli(hiddenRec.HiddenAtMs + 1000),
		UserPrompt: &domain.UserPromptPayload{Text: "续聊触发复活"},
	}

	deadline := time.Now().Add(2 * time.Second)
	clearedOnDisk := false
	for time.Now().Before(deadline) {
		cur, _, loadErr := config.Load(cfgPath)
		if loadErr == nil {
			if _, stillHidden := cur.HiddenSessions["real-s1"]; !stillHidden {
				clearedOnDisk = true
				break
			}
		}
		time.Sleep(25 * time.Millisecond)
	}
	if !clearedOnDisk {
		t.Fatalf("真实会话续聊自动重现后未异步清理 config.json 中的隐藏记录")
	}

	// 4. 恢复全部已隐藏会话（涵盖残留的 mock-s1）
	if err := app.RestoreAllHiddenSessions(); err != nil {
		t.Fatalf("RestoreAllHiddenSessions 失败: %v", err)
	}
	snap := app.GetSnapshot()
	if len(snap.Config.HiddenSessions) != 0 {
		t.Fatalf("RestoreAllHiddenSessions 后应清空全部隐藏记录，实际 %+v", snap.Config.HiddenSessions)
	}
}
