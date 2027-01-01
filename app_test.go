package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/wailsapp/wails/v2/pkg/options"

	"github.com/ZhaoJun233/sidexis/internal/config"
	"github.com/ZhaoJun233/sidexis/internal/domain"
	"github.com/ZhaoJun233/sidexis/internal/hub"
	"github.com/ZhaoJun233/sidexis/internal/ingestion"
	"github.com/ZhaoJun233/sidexis/internal/ingestion/claude"
	"github.com/ZhaoJun233/sidexis/internal/notify"
)

type fakeWindowDriver struct {
	mu           sync.Mutex
	snapshots    []domain.AppSnapshot
	width        int
	height       int
	posX         int
	posY         int
	alwaysOnTop  bool
	theme        string
	backdropMode string
	showCount    int
	hideCount    int
	unminCount   int
	quitCount    int
}

func (f *fakeWindowDriver) EmitState(snap domain.AppSnapshot) {
	f.mu.Lock()
	f.snapshots = append(f.snapshots, snap)
	f.mu.Unlock()
}

func (f *fakeWindowDriver) Show() {
	f.mu.Lock()
	f.showCount++
	f.mu.Unlock()
}

func (f *fakeWindowDriver) Hide() {
	f.mu.Lock()
	f.hideCount++
	f.mu.Unlock()
}

func (f *fakeWindowDriver) Unminimise() {
	f.mu.Lock()
	f.unminCount++
	f.mu.Unlock()
}

func (f *fakeWindowDriver) SetSize(width, height int) {
	f.mu.Lock()
	f.width = width
	f.height = height
	f.mu.Unlock()
}

func (f *fakeWindowDriver) SetPosition(x, y int) {
	f.mu.Lock()
	f.posX = x
	f.posY = y
	f.mu.Unlock()
}

func (f *fakeWindowDriver) GetPosition() (int, int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.posX, f.posY
}

func (f *fakeWindowDriver) SetAlwaysOnTop(top bool) {
	f.mu.Lock()
	f.alwaysOnTop = top
	f.mu.Unlock()
}

func (f *fakeWindowDriver) SetAppearance(theme, backdropMode string) {
	f.mu.Lock()
	f.theme = theme
	f.backdropMode = backdropMode
	f.mu.Unlock()
}

func (f *fakeWindowDriver) Quit() {
	f.mu.Lock()
	f.quitCount++
	f.mu.Unlock()
}

func TestAppOrchestrationMockProtocolAndGracefulShutdown(t *testing.T) {
	tmpDir := t.TempDir()
	cfgPath := filepath.Join(tmpDir, "config.json")
	emptyClaudeDir := filepath.Join(tmpDir, "claude-empty")

	// 预设空 Claude 目录，避免测试触碰本机真实 ~/.claude
	initCfg := config.DefaultConfig()
	initCfg.ClaudeDir = emptyClaudeDir
	if err := config.Save(cfgPath, initCfg); err != nil {
		t.Fatalf("写入测试配置失败: %v", err)
	}

	drv := &fakeWindowDriver{}
	app := NewApp(true, "")
	app.disableNative = true
	app.cfgPath = cfgPath
	app.driver = drv
	app.mockInterval = 15 * time.Millisecond
	app.notifier = notify.New(notify.Options{
		IsDND:     app.isDND,
		SendToast: func(_ context.Context, _ string) error { return nil },
	})

	rootCtx := context.Background()
	app.startup(rootCtx)
	defer app.shutdown(rootCtx)

	// 等待 Mock 适配器推进并产生完整会话快照
	var snap domain.AppSnapshot
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		snap = app.GetSnapshot()
		if snap.MockActive && len(snap.Sessions) >= 2 && snap.ActiveSession != nil && len(snap.ActiveSession.Logs) > 0 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}

	if !snap.MockActive || len(snap.Sessions) < 2 {
		t.Fatalf("Mock 模式未正确产出多会话快照: mockActive=%v sessions=%d", snap.MockActive, len(snap.Sessions))
	}

	// 验证折叠为胶囊态后尺寸正确缩小到 40x150
	if !app.ToggleCollapsed() {
		t.Fatalf("期望切换为折叠胶囊态")
	}
	drv.mu.Lock()
	collapsedW, collapsedH := drv.width, drv.height
	drv.mu.Unlock()
	if collapsedW != 40 || collapsedH != 150 {
		t.Fatalf("折叠胶囊尺寸不匹配: got %dx%d", collapsedW, collapsedH)
	}

	// 验证二次实例携带 sidexis://session/mock-session-research 拉起时自动展开并 Pin 锁定目标会话
	app.onSecondInstanceLaunch(options.SecondInstanceData{
		Args: []string{"sidexis.exe", "sidexis://session/mock-session-research"},
	})

	after := app.GetSnapshot()
	if after.Config.Collapsed {
		t.Fatalf("协议拉起后应自动退出胶囊折叠态")
	}
	if after.ActiveSessionID != "mock-session-research" || !after.Pinned {
		t.Fatalf("协议拉起未正确切换并 Pin 目标会话: active=%s pinned=%v", after.ActiveSessionID, after.Pinned)
	}

	// 验证隐私脱敏开关即时生效且不暴露用户名路径与 sk- 密钥
	if !app.TogglePrivacy() {
		t.Fatalf("开启隐私模式失败")
	}
	redactedSnap := app.GetSnapshot()
	if redactedSnap.ActiveSession == nil || redactedSnap.ActiveSession.ProjectPath != "" || redactedSnap.ActiveSession.LogPath != "" || redactedSnap.ActiveSession.Model != "" {
		t.Fatalf("隐私脱敏未在快照出口生效: %+v", redactedSnap.ActiveSession)
	}
	if app.hub.SessionPath(app.runCtx, redactedSnap.ActiveSession.ID, "project") == "" {
		t.Fatal("受控定位丢失路径")
	}
	if err := app.OpenPathInExplorer("missing-session", "project"); err == nil {
		t.Fatal("未知会话不应定位")
	}

	// 验证关闭 Mock 模式后自动清理模拟会话并原子落盘配置
	app.SetMockMode(false)
	cleared := app.GetSnapshot()
	if cleared.MockActive || len(cleared.Sessions) != 0 {
		t.Fatalf("关闭 Mock 后应清空模拟会话: mockActive=%v sessions=%d", cleared.MockActive, len(cleared.Sessions))
	}

	// 验证无效热键被拦截且不覆盖原配置
	badHotkey := "JustS"
	if _, err := app.UpdateConfig(config.Patch{Hotkey: &badHotkey}); err == nil {
		t.Fatalf("无修饰键的全局热键应被拒绝")
	}

	// 验证优雅退出能在超时前回收全部后台 goroutine
	done := make(chan struct{})
	go func() {
		app.shutdown(rootCtx)
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatalf("应用 shutdown 未能在 3 秒内回收全部 goroutine")
	}
}

func TestMockFinalStageAndRealSourceIsolation(t *testing.T) {
	cfg := config.DefaultConfig()
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "sessions"), 0700); err != nil {
		t.Fatal(err)
	}
	cfg.Agents = []domain.AgentSourceConfig{{ID: "real-source", Kind: "codex", Name: "mock", Enabled: true, LogDir: root}}
	cfg.DND = true
	app, _ := newTestAppWithHome(t, t.TempDir(), cfg)
	app.mockInterval = 5 * time.Millisecond
	app.SetMockMode(true)
	const id = "mock-session-sidexis"
	var snap domain.AppSnapshot
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		app.SelectSession(id)
		snap = app.GetSnapshot()
		if s := snap.ActiveSession; s != nil && s.ID == id && s.Context.CompactCount > 0 && len(s.Requests) == 21 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	s := snap.ActiveSession
	if s == nil || s.ID != id || !s.IsMock || s.Context.CompactCount == 0 || len(s.Requests) != 21 {
		t.Fatal("第五阶段未完成", s)
	}
	for _, r := range s.Requests {
		if !r.IsMock || r.TotalDurationMs <= 0 {
			t.Fatal(r)
		}
	}
	q, err := app.QueryRequests("current", false)
	if err != nil || q.KPI.TotalRequests != 21 || q.KPI.P95DurationMs != 24500 || q.KPI.MaxDurationMs != 36800 || q.KPI.ErrorRequests != 5 {
		t.Fatal(q.KPI, err)
	}
	if counts := domain.CountRequestErrors(q.Items); counts != (domain.ErrorCategoryCounts{ContextLimit: 1, RateLimit: 1, Timeout: 1, ToolFailure: 1, PermissionDenied: 1}) {
		t.Fatal(counts)
	}
	accounts := map[string]bool{}
	states := map[domain.QuotaFreshness]bool{}
	pools := 0
	retained, failed := false, false
	for _, item := range snap.Quotas {
		if item.ProviderKind == "subscription" {
			pools++
			accounts[item.AccountID] = true
			states[item.Freshness] = true
			if item.Freshness == domain.QuotaFreshnessExpired && item.Remaining == 86 && item.ValueState == domain.QuotaValueRatio {
				retained = true
			}
		} else if item.AttemptState == domain.QuotaAttemptFailed && item.ErrorCode == "timeout" && item.Remaining == 38 && item.LastAttemptAtMs > item.UpdatedAtMs {
			failed = true
		}
	}
	if len(accounts) != 3 || pools != 4 || !states[domain.QuotaFreshnessFresh] || !states[domain.QuotaFreshnessExpiring] || !retained || !failed || len(snap.Config.Subscriptions) != 0 {
		t.Fatal(snap.Quotas)
	}
	ev := domain.SessionEvent{SessionID: "real", Source: "mock", AdapterKind: "codex", SourceID: "real-source", Timestamp: time.Now(), Type: domain.EventRequestMetric, RequestMetric: &domain.RequestMetricPayload{RequestID: "real-r", Status: "ok", InputTokens: 37}}
	app.hub.Events() <- ev
	ev.Type = domain.EventQuotaUpdate
	ev.RequestMetric = nil
	ev.QuotaUpdate = &domain.QuotaUpdatePayload{ID: "not-mock", ProviderKind: "subscription"}
	app.hub.Events() <- ev
	if got := app.GetSnapshot(); len(got.Quotas) != len(snap.Quotas) {
		t.Fatal("真实来源伪装成模拟额度")
	}
	app.mu.Lock()
	active := app.cfg.Clone()
	app.mu.Unlock()
	if usage, err := app.querySvc.ComputeBudgetUsage(t.Context(), active, "daily", "global"); err != nil || usage.Truncated || usage.TotalTokens != 37 {
		t.Fatal("真实预算混入模拟请求", usage, err)
	}
	app.SetMockMode(false)
	clean := app.GetSnapshot()
	if clean.MockActive || len(clean.Quotas) != 0 || len(clean.Sessions) != 1 || clean.ActiveSession == nil || clean.ActiveSession.ID != "real" || clean.ActiveSession.IsMock || clean.ActiveSession.SourceKind != domain.SourceCodex {
		t.Fatal(clean)
	}
}

func TestRealClaudeDirReadOnlyObservation(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		t.Skip("无法解析用户主目录，跳过本机 Claude Code 只读验证")
	}
	claudeDir := filepath.Join(home, ".claude")
	if _, statErr := os.Stat(claudeDir); statErr != nil {
		t.Skip("本机未发现 ~/.claude 目录，跳过真实数据源只读验证")
	}

	realPath, resolveErr := ingestion.ResolveRealPath(claudeDir)
	if resolveErr != nil || realPath == "" {
		t.Fatalf("解析 ~/.claude 符号链接真实路径失败: %v", resolveErr)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 900*time.Millisecond)
	defer cancel()

	h := hub.New(hub.Options{
		InitialConfig: config.DefaultConfig(),
	})
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		h.Run(ctx)
	}()
	go func() {
		defer wg.Done()
		adapter := claude.NewAdapter(claude.Options{
			RootDir: claudeDir,
		})
		_ = adapter.Start(ctx, h.Events())
	}()

	time.Sleep(500 * time.Millisecond)
	snap := h.GetSnapshot(ctx)
	t.Logf("本机真实 ~/.claude 只读观测完成：realPath=%s sessions=%d activeID=%s", realPath, len(snap.Sessions), snap.ActiveSessionID)

	cancel()
	wg.Wait()
}

func TestAppQuotaDPAPISecretMaskingAndWideModeCollapseReset(t *testing.T) {
	tmpDir := t.TempDir()
	cfgPath := filepath.Join(tmpDir, "config.json")
	emptyClaudeDir := filepath.Join(tmpDir, "claude-empty")

	initCfg := config.DefaultConfig()
	initCfg.ClaudeDir = emptyClaudeDir
	if err := config.Save(cfgPath, initCfg); err != nil {
		t.Fatalf("写入测试配置失败: %v", err)
	}

	drv := &fakeWindowDriver{}
	app := NewApp(false, "")
	app.disableNative = true
	app.cfgPath = cfgPath
	app.driver = drv
	app.notifier = notify.New(notify.Options{
		IsDND:     app.isDND,
		SendToast: func(_ context.Context, _ string) error { return nil },
	})

	rootCtx := context.Background()
	app.startup(rootCtx)
	defer app.shutdown(rootCtx)

	plainSecret := "sk-live-super-secret-token-998877"
	rules := []config.QuotaRulePatch{
		{
			ID:          "or-1",
			Name:        "OpenRouter",
			Enabled:     false,
			Scope:       config.QuotaScopeGlobal,
			Kind:        config.QuotaKindOpenRouter,
			Endpoint:    "https://openrouter.ai/api/v1/key",
			PlainSecret: &plainSecret,
		},
	}
	if _, err := app.UpdateConfig(config.Patch{QuotaRules: &rules}); err != nil {
		t.Fatalf("保存含凭据的额度规则失败: %v", err)
	}

	// 1. 磁盘上不得出现明文秘钥，必须以 dpapi: 密文保存
	rawDisk, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatalf("读取落盘配置失败: %v", err)
	}
	if strings.Contains(string(rawDisk), plainSecret) {
		t.Fatal("config.json 严禁落盘明文秘钥")
	}
	if !strings.Contains(string(rawDisk), "dpapi:") {
		t.Fatalf("期望 config.json 保存 dpapi: 密文，实际: %s", string(rawDisk))
	}

	// 2. 推送给前端的快照严禁回传明文或密文，仅返回 hasSecret: true
	snap := app.GetSnapshot()
	snapJSON, _ := json.Marshal(snap)
	if strings.Contains(string(snapJSON), plainSecret) || strings.Contains(string(snapJSON), "dpapi:") {
		t.Fatalf("前端快照严禁包含明文或 DPAPI 密文: %s", string(snapJSON))
	}
	if len(snap.Config.QuotaRules) != 1 || !snap.Config.QuotaRules[0].HasSecret {
		t.Fatalf("期望前端快照返回 hasSecret=true: %+v", snap.Config.QuotaRules)
	}

	// 3. 展开宽查询视图（560px），折叠为胶囊时自动恢复 320px/wideMode=false
	if !app.ToggleWideMode() {
		t.Fatal("期望成功切换到宽查询模式")
	}
	drv.mu.Lock()
	wideW := drv.width
	drv.mu.Unlock()
	if wideW != 560 {
		t.Fatalf("宽查询模式期望宽度 560，实际 %d", wideW)
	}

	// 折叠胶囊时自动复位 wideMode
	app.ToggleCollapsed()
	snapAfterCollapse := app.GetSnapshot()
	if snapAfterCollapse.WideMode {
		t.Fatal("折叠为胶囊时应自动复位 wideMode=false")
	}
	// 再次展开应回到 320px 紧凑态
	app.ToggleCollapsed()
	drv.mu.Lock()
	restoredW := drv.width
	drv.mu.Unlock()
	if restoredW != 320 {
		t.Fatalf("从胶囊重新展开后应恢复 320px 紧凑态，实际 %d", restoredW)
	}

	// 4. 切换主题与背景模式应同步驱动原生窗口材质外观更新
	light := config.ThemeLight
	glass := config.BackdropGlass
	if _, err := app.UpdateConfig(config.Patch{Theme: &light, BackdropMode: &glass}); err != nil {
		t.Fatalf("更新主题与玻璃模式失败: %v", err)
	}
	drv.mu.Lock()
	gotTheme, gotBackdrop := drv.theme, drv.backdropMode
	drv.mu.Unlock()
	if gotTheme != config.ThemeLight || gotBackdrop != config.BackdropGlass {
		t.Fatalf("原生窗口外观未同步更新: theme=%q backdrop=%q", gotTheme, gotBackdrop)
	}
}
