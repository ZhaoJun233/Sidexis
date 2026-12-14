package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	wailsruntime "github.com/wailsapp/wails/v2/pkg/runtime"

	"github.com/ZhaoJun233/sidexis/internal/config"
	"github.com/ZhaoJun233/sidexis/internal/discovery"
	"github.com/ZhaoJun233/sidexis/internal/domain"
	"github.com/ZhaoJun233/sidexis/internal/hub"
	"github.com/ZhaoJun233/sidexis/internal/ingestion/mock"
	"github.com/ZhaoJun233/sidexis/internal/ingestion/registry"
	"github.com/ZhaoJun233/sidexis/internal/notify"
	"github.com/ZhaoJun233/sidexis/internal/query"
	"github.com/ZhaoJun233/sidexis/internal/quota"
	"github.com/ZhaoJun233/sidexis/internal/rules"
	"github.com/ZhaoJun233/sidexis/internal/win32"
	"github.com/wailsapp/wails/v2/pkg/options"
)

// windowDriver 抽象 Wails 窗口与事件推送能力，便于生产环境直连 runtime 与单元测试隔离
type windowDriver interface {
	EmitState(snap domain.AppSnapshot)
	Show()
	Hide()
	Unminimise()
	SetSize(width, height int)
	SetPosition(x, y int)
	GetPosition() (int, int)
	SetAlwaysOnTop(top bool)
	Quit()
}

type wailsWindowDriver struct {
	ctx context.Context
}

func (d *wailsWindowDriver) EmitState(snap domain.AppSnapshot) {
	if d.ctx != nil {
		wailsruntime.EventsEmit(d.ctx, "sidexis:state", snap)
	}
}

func (d *wailsWindowDriver) Show() {
	if d.ctx != nil {
		wailsruntime.WindowShow(d.ctx)
	}
}

func (d *wailsWindowDriver) Hide() {
	if d.ctx != nil {
		wailsruntime.WindowHide(d.ctx)
	}
}

func (d *wailsWindowDriver) Unminimise() {
	if d.ctx != nil {
		wailsruntime.WindowUnminimise(d.ctx)
	}
}

func (d *wailsWindowDriver) SetSize(width, height int) {
	if d.ctx != nil {
		if width == win32.CollapsedWidthDIP && height == win32.CollapsedHeightDIP && win32.ResizeCollapsedPill() {
			return
		}
		wailsruntime.WindowSetSize(d.ctx, width, height)
	}
}

func (d *wailsWindowDriver) SetPosition(x, y int) {
	if d.ctx != nil {
		wailsruntime.WindowSetPosition(d.ctx, x, y)
	}
}

func (d *wailsWindowDriver) GetPosition() (int, int) {
	if d.ctx != nil {
		return wailsruntime.WindowGetPosition(d.ctx)
	}
	return 0, 0
}

func (d *wailsWindowDriver) SetAlwaysOnTop(top bool) {
	if d.ctx != nil {
		wailsruntime.WindowSetAlwaysOnTop(d.ctx, top)
	}
}

func (d *wailsWindowDriver) Quit() {
	if d.ctx != nil {
		wailsruntime.Quit(d.ctx)
	}
}

// App 负责向前端暴露 Wails 绑定方法、编排 5 段式后台流水线并统一管理优雅退出
type App struct {
	configMu         sync.Mutex
	loginCancel      context.CancelFunc
	loginFn          subscriptionLogin
	syncBusy         bool
	syncHTTPClient   *http.Client
	envLookup        func(string) string
	protectSecret    func(string) (string, error)
	unprotectSecret  func(string) (string, error)
	closing          bool
	pillDragMu       sync.Mutex
	rebind           func(string) error
	setAutoStart     func(bool, string) error
	mu               sync.Mutex
	wailsCtx         context.Context
	runCtx           context.Context
	runCancel        context.CancelFunc
	cliMockMode      bool
	initialSessionID string
	disableNative    bool

	cfgPath string
	cfg     config.Config
	exePath string

	driver   windowDriver
	hub      *hub.Hub
	notifier *notify.Notifier
	quotaMgr *quota.Manager
	querySvc *query.Service
	trayHost *win32.TrayHost
	alertsCh chan domain.AlertEvent
	unhideCh chan string
	rulesCh  chan string
	wideMode bool

	// 本机静默自动探测只读缓存（始终保留未脱敏真实路径，供按 CandidateID 安全导入）
	discoveryOpts   discovery.ScanOptions
	rulesOpts       rules.DetectOptions
	discoveredCache []domain.DiscoveredAgentView
	discoveredAtMs  int64

	runningAgents map[string]runningAgentHandle
	mockCancel    context.CancelFunc
	mockRunning   bool
	mockInterval  time.Duration

	wg           sync.WaitGroup
	shutdownOnce sync.Once
}

type runningAgentHandle struct {
	spec       domain.AgentSourceConfig
	sourceName string
	cancel     context.CancelFunc
}

// NewApp 创建桌面应用编排实例
func NewApp(mockMode bool, initialSessionID string) *App {
	return &App{
		cliMockMode:      mockMode,
		initialSessionID: strings.TrimSpace(initialSessionID),
		mockInterval:     1600 * time.Millisecond,
	}
}

// startup 在 Wails 窗口就绪后启动完整 5 段式并发流水线与 Win32 托盘热键宿主
func (a *App) startup(ctx context.Context) {
	a.mu.Lock()
	a.wailsCtx = ctx
	a.runCtx, a.runCancel = context.WithCancel(ctx)
	if a.driver == nil {
		a.driver = &wailsWindowDriver{ctx: ctx}
	}
	if a.cfgPath == "" {
		if p, err := config.DefaultPath(); err == nil {
			a.cfgPath = p
		}
	}
	if a.exePath == "" {
		if exe, err := os.Executable(); err == nil {
			a.exePath = exe
		}
	}

	cfg := config.DefaultConfig()
	if a.cfgPath != "" {
		loaded, recovered, err := config.Load(a.cfgPath)
		if err != nil {
			log.Printf("加载配置文件失败，回退默认值: %v", err)
		} else {
			cfg = loaded
			if recovered {
				log.Printf("检测到配置文件损坏，已备份原文件并回退默认配置")
			}
		}
	}
	a.cfg = cfg

	// 启动分级告警通道、非阻塞续聊复活回写通道与单所有权 State Hub
	a.alertsCh = make(chan domain.AlertEvent, 64)
	a.unhideCh = make(chan string, 32)
	a.rulesCh = make(chan string, 1)
	unhideCh := a.unhideCh
	rulesCh := a.rulesCh
	a.hub = hub.New(hub.Options{
		InitialConfig: cfg,
		OnSnapshot:    a.emitSnapshot,
		AlertsOut:     a.alertsCh,
		OnSessionUnhidden: func(sid string) {
			select {
			case unhideCh <- sid:
			default:
			}
		},
		OnActiveProjectChanged: func(projectPath string) {
			// 非阻塞覆盖投递最新项目目录，避免阻塞 Hub 单写者循环
			select {
			case rulesCh <- projectPath:
			default:
				select {
				case <-rulesCh:
				default:
				}
				select {
				case rulesCh <- projectPath:
				default:
				}
			}
		},
	})
	runCtx := a.runCtx
	nativeEnabled := !a.disableNative
	exePath := a.exePath
	wantMock := a.cliMockMode || cfg.MockMode
	agents := append([]domain.AgentSourceConfig(nil), cfg.Agents...)
	initialSID := a.initialSessionID
	a.mu.Unlock()

	// 1. 启动单写者 State Hub
	a.wg.Add(1)
	go func() {
		defer a.wg.Done()
		a.hub.Run(runCtx)
	}()

	// 1.5 启动异步续聊复活回写协程（不阻塞 Hub 单写者主循环）
	a.wg.Add(1)
	go func() {
		defer a.wg.Done()
		a.runUnhidePersistLoop(runCtx, unhideCh)
	}()

	// 2. 启动 Windows 托盘与全局热键宿主（非测试环境）
	if nativeEnabled {
		if exePath != "" && !a.cliMockMode {
			if err := win32.RegisterCustomProtocol(exePath); err != nil {
				log.Printf("注册 sidexis:// 协议失败（非致命）: %v", err)
			}
		}

		trayHost, err := win32.StartTrayHost(runCtx, a.buildTrayState(cfg), cfg.Hotkey, win32.TrayCallbacks{
			OnToggleCollapsed:   func() { a.ToggleCollapsed() },
			OnToggleAlwaysOnTop: func() { a.ToggleAlwaysOnTop() },
			OnToggleDND:         func() { a.ToggleDND() },
			OnToggleAutoStart:   func() { a.toggleAutoStartFromTray() },
			OnShow:              func() { a.showAndFocus(false) },
			OnNotice:            a.focusSessionFromProtocol,
			OnQuit:              func() { a.requestQuit() },
			OnHotkeyTriggered:   func() { a.handleGlobalHotkey() },
		})
		if err != nil {
			log.Printf("启动 Win32 托盘与全局热键失败（降级无托盘运行）: %v", err)
		} else {
			a.mu.Lock()
			a.trayHost = trayHost
			a.mu.Unlock()
		}
	}

	// 3. 启动独立 Notifier goroutine（受 DND 门控，失败自动降级托盘气泡）
	if a.notifier == nil {
		a.notifier = notify.New(notify.Options{
			IsDND:     a.isDND,
			IsPrivate: func() bool { a.mu.Lock(); defer a.mu.Unlock(); return a.cfg.PrivacyMode },
			SendToast: func(ctx context.Context, payload string) error {
				a.mu.Lock()
				th := a.trayHost
				a.mu.Unlock()
				if th == nil {
					return errors.New("托盘不可用")
				}
				return th.ShowNotice(ctx, payload)
			},
			Fallback: func(title, body string) error {
				a.mu.Lock()
				th := a.trayHost
				a.mu.Unlock()
				if th != nil {
					return th.ShowBalloon(title, body)
				}
				return nil
			},
		})
	}
	a.wg.Add(1)
	go func() {
		defer a.wg.Done()
		a.notifier.Run(runCtx, a.alertsCh)
	}()

	// 3.5 初始化无数据库跨会话查询服务与只读额度轮询器（默认 5 分钟低频轮询）
	a.mu.Lock()
	hRef := a.hub
	a.querySvc = query.NewService(query.Options{
		LiveProvider: hRef.GetAllSessionRequests,
	})
	a.quotaMgr = quota.NewManager(cfg, quota.Options{
		Decrypt:     win32.UnprotectString,
		BudgetUsage: a.querySvc.ComputeBudgetUsage,
		OnUpdate: func(items []domain.QuotaItemView) {
			hRef.SetExternalQuotas(runCtx, items)
		},
	})
	qMgr := a.quotaMgr
	a.mu.Unlock()

	a.wg.Add(1)
	go func() {
		defer a.wg.Done()
		qMgr.Run(runCtx)
	}()

	// 4. 启动所有已启用的多 Agent 只读日志适配器
	a.syncAgentAdapters(agents)

	// 4.5 启动后台静默只读探测（不改 config.json、不自动启适配器，仅在发现未接入 Agent 时推送柔和角标）
	a.wg.Add(1)
	go func() {
		defer a.wg.Done()
		a.refreshDiscoveryCache(runCtx)
	}()

	// 4.6 启动通用 Agent 规则文件纯只读感知后台协程（启动即检一次，后续随活跃会话工作区变更自动更新）
	a.wg.Add(1)
	go func() {
		defer a.wg.Done()
		a.runRulesLoop(runCtx, rulesCh)
	}()

	// 5. 若通过 --mock 或用户配置启用模拟模式，启动确定性 Mock 回放器
	if wantMock {
		a.startMockAdapter()
	}

	// 6. 恢复上次停靠位置、展开/胶囊形态与置顶状态
	a.applyWindowLayout()

	if nativeEnabled {
		a.wg.Add(1)
		go func() { defer a.wg.Done(); a.observeDrag(runCtx) }()
	}
	// 7. 若由 sidexis://session/<id> 冷启动拉起，立即展开并定位会话
	if initialSID != "" {
		a.focusSessionFromProtocol(initialSID)
	}
}

// shutdown 在应用退出时取消根上下文，按序回收 Watcher、Hub、Notifier、热键与托盘句柄
func (a *App) shutdown(_ context.Context) {
	a.shutdownOnce.Do(func() {
		a.mu.Lock()
		a.closing = true
		cancel := a.runCancel
		agents := a.runningAgents
		a.runningAgents = nil
		mockCancel := a.mockCancel
		trayHost := a.trayHost
		a.mockCancel = nil
		a.mockRunning = false
		a.mu.Unlock()

		if mockCancel != nil {
			mockCancel()
		}
		for _, h := range agents {
			if h.cancel != nil {
				h.cancel()
			}
		}
		if cancel != nil {
			cancel()
		}
		if trayHost != nil {
			trayHost.Close()
		}
		a.wg.Wait()
	})
}

// onSecondInstanceLaunch 处理二次启动或点击 Toast 通知触发的 sidexis:// 协议拉起
func (a *App) onSecondInstanceLaunch(data options.SecondInstanceData) {
	if sid, ok := win32.ExtractProtocolSessionIDFromArgs(data.Args); ok {
		a.focusSessionFromProtocol(sid)
		return
	}
	a.showAndFocus(true)
}

func (a *App) focusSessionFromProtocol(sessionID string) {
	a.showAndFocus(true)
	a.mu.Lock()
	h, ctx := a.hub, a.runCtx
	a.mu.Unlock()
	if h != nil && ctx != nil && sessionID != "" {
		h.FocusProtocolSession(ctx, sessionID)
	}
}

// Ping 提供健康检查接口
func (a *App) Ping() string {
	return "pong"
}

// GetSnapshot 拉取当前最新只读视图快照（供前端首屏初始化）
func (a *App) GetSnapshot() domain.AppSnapshot {
	a.mu.Lock()
	h := a.hub
	ctx := a.runCtx
	a.mu.Unlock()
	if h == nil || ctx == nil {
		return domain.AppSnapshot{}
	}
	return h.GetSnapshot(ctx)
}

// SelectSession 手动切换聚焦会话并自动进入 Pin 锁定
func (a *App) SelectSession(sessionID string) {
	a.mu.Lock()
	h := a.hub
	ctx := a.runCtx
	a.mu.Unlock()
	if h == nil || ctx == nil || strings.TrimSpace(sessionID) == "" {
		return
	}
	h.SelectSession(ctx, sessionID)
}

// TogglePin 切换自动跟随与 Pin 锁定状态
func (a *App) TogglePin() bool {
	a.mu.Lock()
	h := a.hub
	ctx := a.runCtx
	a.mu.Unlock()
	if h == nil || ctx == nil {
		return false
	}
	return h.TogglePin(ctx)
}

// ToggleAlwaysOnTop 切换窗口置顶状态并持久化配置
func (a *App) ToggleAlwaysOnTop() bool {
	a.configMu.Lock()
	defer a.configMu.Unlock()
	a.mu.Lock()
	nextVal := !a.cfg.AlwaysOnTop
	a.mu.Unlock()
	cfg, err := a.updateConfigLocked(config.Patch{AlwaysOnTop: &nextVal})
	if err != nil {
		return !nextVal
	}
	return cfg.AlwaysOnTop
}

// ToggleDND 切换勿扰静音模式并同步托盘菜单状态
func (a *App) ToggleDND() bool {
	a.configMu.Lock()
	defer a.configMu.Unlock()
	a.mu.Lock()
	nextVal := !a.cfg.DND
	a.mu.Unlock()
	cfg, err := a.updateConfigLocked(config.Patch{DND: &nextVal})
	if err != nil {
		return !nextVal
	}
	return cfg.DND
}

// TogglePrivacy 切换隐私脱敏模式并即时重推脱敏快照
func (a *App) TogglePrivacy() bool {
	a.configMu.Lock()
	defer a.configMu.Unlock()
	a.mu.Lock()
	nextVal := !a.cfg.PrivacyMode
	a.mu.Unlock()
	cfg, err := a.updateConfigLocked(config.Patch{PrivacyMode: &nextVal})
	if err != nil {
		return !nextVal
	}
	return cfg.PrivacyMode
}

// ToggleCollapsed 在 320px 展开态与 40x150px 贴边胶囊态之间切换
func (a *App) ToggleCollapsed() bool {
	a.configMu.Lock()
	defer a.configMu.Unlock()
	a.mu.Lock()
	nextVal := !a.cfg.Collapsed
	a.mu.Unlock()
	cfg, err := a.updateConfigLocked(config.Patch{Collapsed: &nextVal})
	if err != nil {
		return !nextVal
	}
	return cfg.Collapsed
}

// SnapToEdge 将窗口停靠吸附到当前显示器左边缘或右边缘并持久化偏好
func (a *App) SnapToEdge(edge string) {
	normalized := strings.ToLower(strings.TrimSpace(edge))
	if normalized != config.DockLeft && normalized != config.DockRight {
		return
	}
	_, _ = a.UpdateConfig(config.Patch{DockEdge: &normalized})
}

// SetMockMode 开启或关闭确定性 Mock 会话回放（关闭时自动清理模拟会话）
func (a *App) SetMockMode(enabled bool) {
	_, _ = a.UpdateConfig(config.Patch{MockMode: &enabled})
}

// DismissSubagentError 确认忽略报错子 Agent 卡片，使其离开主列表
func (a *App) DismissSubagentError(sessionID, subagentID string) {
	a.mu.Lock()
	h := a.hub
	ctx := a.runCtx
	a.mu.Unlock()
	if h == nil || ctx == nil {
		return
	}
	h.DismissSubagentError(ctx, sessionID, subagentID)
}

// SetSessionWindowOverride 为指定会话设置临时上下文窗口覆盖（0 表示恢复模型默认）
func (a *App) SetSessionWindowOverride(sessionID string, tokens int) {
	a.mu.Lock()
	h := a.hub
	ctx := a.runCtx
	a.mu.Unlock()
	if h == nil || ctx == nil {
		return
	}
	h.SetSessionWindowOverride(ctx, sessionID, tokens)
}

// HideToTray 隐藏主窗口至系统托盘（不退出进程）
func (a *App) HideToTray() {
	a.mu.Lock()
	drv := a.driver
	a.mu.Unlock()
	if drv != nil {
		drv.Hide()
	}
}

// ToggleWideMode 在 320px 紧凑侧边栏与 ~560px 宽查询视图之间切换（停靠右侧向左展开，停靠左侧向右展开）
func (a *App) ToggleWideMode() bool {
	a.mu.Lock()
	next := !a.wideMode
	a.mu.Unlock()
	return a.SetWideMode(next)
}

// SetWideMode 显式设置单窗体宽查询视图展开状态，自动完成贴边方向展开与边界钳制
func (a *App) SetWideMode(wide bool) bool {
	a.mu.Lock()
	if a.cfg.Collapsed {
		wide = false
	}
	a.wideMode = wide
	h := a.hub
	ctx := a.runCtx
	a.mu.Unlock()

	if h != nil && ctx != nil {
		h.SetWideMode(ctx, wide)
	}
	a.applyWindowLayout()
	return wide
}

// RefreshQuotas 手动立即刷新全部已配置的只读 HTTP 额度与本地预算规则
func (a *App) RefreshQuotas() {
	a.mu.Lock()
	qMgr := a.quotaMgr
	a.mu.Unlock()
	if qMgr != nil {
		qMgr.RefreshNow()
	}
}

// QueryRequests 执行无数据库跨会话只读查询（timeRange: "current" | "today" | "7d"）
func (a *App) QueryRequests(timeRange string, forceRefresh bool) (domain.QueryResult, error) {
	a.mu.Lock()
	svc := a.querySvc
	h := a.hub
	ctx := a.runCtx
	cfg := a.cfg.Clone()
	a.mu.Unlock()

	if svc == nil || ctx == nil {
		return domain.QueryResult{Range: timeRange, Items: []domain.RequestMetricView{}}, nil
	}
	activeID := ""
	if h != nil {
		activeID = h.GetSnapshot(ctx).ActiveSessionID
	}
	return svc.Query(ctx, cfg, timeRange, activeID, forceRefresh)
}

// OpenPathInExplorer 在 Windows 资源管理器中安全定位原日志文件或项目目录
func (a *App) OpenPathInExplorer(sessionID, target string) error {
	a.mu.Lock()
	h, ctx := a.hub, a.runCtx
	a.mu.Unlock()
	if h == nil || ctx == nil {
		return errors.New("尚无会话")
	}
	path := h.SessionPath(ctx, sessionID, target)
	if path == "" || win32.OpenPathInExplorer(path) != nil {
		return errors.New("无法定位会话目标")
	}
	return nil
}

// ScanLocalAgents 执行本机只读自动发现并返回五态差异候选列表（隐私模式下仅对返回副本脱敏，不污染缓存原值）
func (a *App) ScanLocalAgents() ([]domain.DiscoveredAgentView, error) {
	a.mu.Lock()
	runCtx := a.runCtx
	privacy := a.cfg.PrivacyMode
	a.mu.Unlock()

	raw := a.refreshDiscoveryCache(runCtx)
	a.mu.Lock()
	privacy = privacy || a.cfg.PrivacyMode
	a.mu.Unlock()
	if privacy {
		return domain.RedactDiscoveredAgents(raw), nil
	}
	copied := make([]domain.DiscoveredAgentView, len(raw))
	copy(copied, raw)
	return copied, nil
}

// ImportDiscoveredAgents 按 CandidateID 从未脱敏的探测缓存中批量导入已支持且未配置的本机 Agent
func (a *App) ImportDiscoveredAgents(candidateIDs []string) (domain.ConfigSummary, error) {
	a.configMu.Lock()
	defer a.configMu.Unlock()
	if len(candidateIDs) == 0 {
		a.mu.Lock()
		cfg := a.cfg.BridgeSummary()
		a.mu.Unlock()
		return cfg, nil
	}

	a.mu.Lock()
	hasCache := len(a.discoveredCache) > 0
	runCtx := a.runCtx
	a.mu.Unlock()
	if !hasCache {
		a.refreshDiscoveryCache(runCtx)
	}

	a.mu.Lock()
	cache := make(map[string]domain.DiscoveredAgentView, len(a.discoveredCache))
	for _, it := range a.discoveredCache {
		cache[it.CandidateID] = it
	}
	nextAgents := make([]domain.AgentSourceConfig, len(a.cfg.Agents))
	copy(nextAgents, a.cfg.Agents)
	a.mu.Unlock()

	existingIDs := make(map[string]struct{}, len(nextAgents))
	for _, ag := range nextAgents {
		existingIDs[ag.ID] = struct{}{}
	}

	seenCand := make(map[string]struct{}, len(candidateIDs))
	added := 0
	for _, cid := range candidateIDs {
		cid = strings.TrimSpace(cid)
		if cid == "" {
			continue
		}
		if _, dup := seenCand[cid]; dup {
			continue
		}
		seenCand[cid] = struct{}{}

		cand, ok := cache[cid]
		if !ok || !cand.Supported || cand.Status != domain.DiscoveryAvailable {
			continue
		}

		agentID := cand.CandidateID
		for suffix := 2; ; suffix++ {
			if _, dup := existingIDs[agentID]; !dup {
				break
			}
			agentID = fmt.Sprintf("%s-%d", cand.CandidateID, suffix)
		}
		existingIDs[agentID] = struct{}{}

		name := strings.TrimSpace(cand.SuggestedName)
		if name == "" {
			name = cand.DisplayName
		}
		nextAgents = append(nextAgents, domain.AgentSourceConfig{
			ID:      agentID,
			Name:    name,
			Kind:    cand.Kind,
			LogDir:  cand.DetectedPath,
			Enabled: true,
		})
		added++
	}

	if added == 0 {
		a.mu.Lock()
		cfg := a.cfg.BridgeSummary()
		a.mu.Unlock()
		return cfg, nil
	}

	cfg, err := a.updateConfigLocked(config.Patch{Agents: &nextAgents})
	if err != nil {
		return cfg, err
	}
	a.refreshDiscoveryCache(runCtx)
	return cfg, nil
}

// SetAgentEnabled 按 Agent ID 切换启用/暂停状态（不信任前端传回路径，避免隐私脱敏占位符回写）
func (a *App) SetAgentEnabled(agentID string, enabled bool) (domain.ConfigSummary, error) {
	a.configMu.Lock()
	defer a.configMu.Unlock()
	targetID := strings.TrimSpace(agentID)
	if targetID == "" {
		a.mu.Lock()
		cfg := a.cfg.BridgeSummary()
		a.mu.Unlock()
		return cfg, fmt.Errorf("agentID 不能为空")
	}

	a.mu.Lock()
	nextAgents := make([]domain.AgentSourceConfig, len(a.cfg.Agents))
	copy(nextAgents, a.cfg.Agents)
	runCtx := a.runCtx
	a.mu.Unlock()

	found := false
	for i := range nextAgents {
		if nextAgents[i].ID == targetID {
			nextAgents[i].Enabled = enabled
			found = true
			break
		}
	}
	if !found {
		a.mu.Lock()
		cfg := a.cfg.BridgeSummary()
		a.mu.Unlock()
		return cfg, fmt.Errorf("未找到指定 Agent: %s", targetID)
	}

	cfg, err := a.updateConfigLocked(config.Patch{Agents: &nextAgents})
	if err != nil {
		return cfg, err
	}
	a.refreshDiscoveryCache(runCtx)
	return cfg, nil
}

// RemoveAgent 按 Agent ID 移除已接入数据源并清理其运行中适配器与会话视图
func (a *App) RemoveAgent(agentID string) (domain.ConfigSummary, error) {
	a.configMu.Lock()
	defer a.configMu.Unlock()
	targetID := strings.TrimSpace(agentID)
	if targetID == "" {
		a.mu.Lock()
		cfg := a.cfg.BridgeSummary()
		a.mu.Unlock()
		return cfg, fmt.Errorf("agentID 不能为空")
	}

	a.mu.Lock()
	nextAgents := make([]domain.AgentSourceConfig, 0, len(a.cfg.Agents))
	found := false
	for _, ag := range a.cfg.Agents {
		if ag.ID == targetID {
			found = true
			continue
		}
		nextAgents = append(nextAgents, ag)
	}
	runCtx := a.runCtx
	a.mu.Unlock()

	if !found {
		a.mu.Lock()
		cfg := a.cfg.BridgeSummary()
		a.mu.Unlock()
		return cfg, fmt.Errorf("未找到指定 Agent: %s", targetID)
	}

	cfg, err := a.updateConfigLocked(config.Patch{Agents: &nextAgents})
	if err != nil {
		return cfg, err
	}
	a.refreshDiscoveryCache(runCtx)
	return cfg, nil
}

// RenameSession 为会话设置或清除自定义显示名（Mock 会话仅写 Hub 内存，真实会话原子落盘 config.json）
func (a *App) RenameSession(sessionID string, customName string) error {
	a.configMu.Lock()
	defer a.configMu.Unlock()
	sid := strings.TrimSpace(sessionID)
	if sid == "" {
		return fmt.Errorf("sessionID 不能为空")
	}

	a.mu.Lock()
	h := a.hub
	runCtx := a.runCtx
	a.mu.Unlock()

	source := ""
	if h != nil && runCtx != nil {
		source, _, _ = h.GetSessionInfo(runCtx, sid)
	}
	normalized := config.NormalizeSessionAlias(customName)

	// Mock 隔离：绝不把 Mock 演示会话的自定义名称写盘污染真实配置
	if source == "mock" {
		if h != nil && runCtx != nil {
			h.SetMockSessionAlias(runCtx, sid, normalized)
		}
		return nil
	}

	a.mu.Lock()
	next := a.cfg.Clone()
	if next.SessionAliases == nil {
		next.SessionAliases = make(map[string]string)
	}
	if normalized == "" {
		delete(next.SessionAliases, sid)
	} else {
		next.SessionAliases[sid] = normalized
	}
	next.Normalize()
	cfgPath := a.cfgPath
	a.mu.Unlock()

	if cfgPath != "" {
		if err := config.Save(cfgPath, next); err != nil {
			return err
		}
	}

	a.mu.Lock()
	a.cfg = next.Clone()
	a.mu.Unlock()

	if h != nil && runCtx != nil {
		h.UpdateConfig(runCtx, next)
	}
	return nil
}

// HideSession 纯只读地从实时列表隐藏指定会话（绝不删除原日志文件；Mock 会话仅记 Hub 内存）
func (a *App) HideSession(sessionID string) error {
	a.configMu.Lock()
	defer a.configMu.Unlock()
	sid := strings.TrimSpace(sessionID)
	if sid == "" {
		return fmt.Errorf("sessionID 不能为空")
	}

	a.mu.Lock()
	h := a.hub
	runCtx := a.runCtx
	a.mu.Unlock()

	source := ""
	displayName := ""
	if h != nil && runCtx != nil {
		source, displayName, _ = h.GetSessionInfo(runCtx, sid)
	}
	rec := config.HiddenSessionRecord{
		HiddenAtMs: time.Now().UnixMilli(),
		Name:       displayName,
		Source:     source,
	}

	// Mock 隔离：仅记 Hub 内存，不落盘 config.json
	if source == "mock" {
		if h != nil && runCtx != nil {
			h.HideSession(runCtx, sid, rec, true)
		}
		return nil
	}

	a.mu.Lock()
	next := a.cfg.Clone()
	if next.HiddenSessions == nil {
		next.HiddenSessions = make(map[string]config.HiddenSessionRecord)
	}
	next.HiddenSessions[sid] = rec
	next.Normalize()
	cfgPath := a.cfgPath
	a.mu.Unlock()

	if cfgPath != "" {
		if err := config.Save(cfgPath, next); err != nil {
			return err
		}
	}

	a.mu.Lock()
	a.cfg = next.Clone()
	a.mu.Unlock()

	if h != nil && runCtx != nil {
		h.HideSession(runCtx, sid, rec, false)
		h.UpdateConfig(runCtx, next)
	}
	return nil
}

// RestoreHiddenSession 恢复单条已隐藏会话至实时观测列表
func (a *App) RestoreHiddenSession(sessionID string) error {
	a.configMu.Lock()
	defer a.configMu.Unlock()
	sid := strings.TrimSpace(sessionID)
	if sid == "" {
		return fmt.Errorf("sessionID 不能为空")
	}

	a.mu.Lock()
	next := a.cfg.Clone()
	_, existedInCfg := next.HiddenSessions[sid]
	if existedInCfg {
		delete(next.HiddenSessions, sid)
		next.Normalize()
	}
	cfgPath := a.cfgPath
	h := a.hub
	runCtx := a.runCtx
	a.mu.Unlock()

	if existedInCfg && cfgPath != "" {
		if err := config.Save(cfgPath, next); err != nil {
			return err
		}
	}

	if existedInCfg {
		a.mu.Lock()
		a.cfg = next.Clone()
		a.mu.Unlock()
	}

	if h != nil && runCtx != nil {
		h.RestoreHiddenSession(runCtx, sid)
		if existedInCfg {
			h.UpdateConfig(runCtx, next)
		}
	}
	return nil
}

// RestoreAllHiddenSessions 一键恢复全部已隐藏会话至实时观测列表
func (a *App) RestoreAllHiddenSessions() error {
	a.configMu.Lock()
	defer a.configMu.Unlock()
	a.mu.Lock()
	next := a.cfg.Clone()
	hadRealHidden := len(next.HiddenSessions) > 0
	if hadRealHidden {
		next.HiddenSessions = make(map[string]config.HiddenSessionRecord)
		next.Normalize()
	}
	cfgPath := a.cfgPath
	h := a.hub
	runCtx := a.runCtx
	a.mu.Unlock()

	if hadRealHidden && cfgPath != "" {
		if err := config.Save(cfgPath, next); err != nil {
			return err
		}
	}

	if hadRealHidden {
		a.mu.Lock()
		a.cfg = next.Clone()
		a.mu.Unlock()
	}

	if h != nil && runCtx != nil {
		h.RestoreAllHiddenSessions(runCtx)
		if hadRealHidden {
			h.UpdateConfig(runCtx, next)
		}
	}
	return nil
}

// UpdateConfig 合入局部偏好配置、应用原生集成变更并原子落盘
func (a *App) UpdateConfig(patch config.Patch) (domain.ConfigSummary, error) {
	a.configMu.Lock()
	defer a.configMu.Unlock()
	return a.updateConfigLocked(patch)
}

func (a *App) updateConfigLocked(patch config.Patch) (domain.ConfigSummary, error) {
	// 0. 若额度规则携带明文凭据，先经 Windows 原生 DPAPI 加密后再进入配置合并，绝不落盘明文
	if patch.QuotaRules != nil {
		encryptedRules := make([]config.QuotaRulePatch, len(*patch.QuotaRules))
		copy(encryptedRules, *patch.QuotaRules)
		for i := range encryptedRules {
			if encryptedRules[i].PlainSecret != nil {
				plain := strings.TrimSpace(*encryptedRules[i].PlainSecret)
				encryptedRules[i].PlainSecret = nil
				if plain != "" {
					enc, err := win32.ProtectString(plain)
					if err != nil {
						return domain.ConfigSummary{}, err
					}
					encryptedRules[i].EncryptedSecret = enc
				}
			}
		}
		patch.QuotaRules = &encryptedRules
	}

	a.mu.Lock()
	prevPrivacy := a.cfg.PrivacyMode
	a.mu.Unlock()
	if err := a.prepareWebDAVSyncPatch(&patch, prevPrivacy); err != nil {
		a.mu.Lock()
		summary := a.cfg.BridgeSummary()
		a.mu.Unlock()
		return summary, err
	}

	a.mu.Lock()
	prev := a.cfg.Clone()
	next := prev.ApplyPatch(patch)
	if change := patch.SubscriptionChange; change != nil {
		if err := next.ChangeSubscription(*change, time.Now()); err != nil {
			a.mu.Unlock()
			return domain.ConfigSummary{}, err
		}
	}
	refreshRules := patch.QuotaChange != nil || patch.QuotaRules != nil || patch.QuotaPollIntervalSec != nil || patch.CustomPricing != nil || patch.Agents != nil
	if refreshRules {
		next.QuotaRevision++
	}
	trayHost := a.trayHost
	nativeEnabled := !a.disableNative
	exePath := a.exePath
	cfgPath := a.cfgPath
	h := a.hub
	qMgr := a.quotaMgr
	runCtx := a.runCtx
	a.mu.Unlock()

	rebind := a.rebind
	if rebind == nil && trayHost != nil {
		rebind = trayHost.RebindHotkey
	}
	autostart := a.setAutoStart
	if autostart == nil {
		autostart = win32.SetAutoStart
	}
	var undo []func() error
	rollback := func(cause error) (domain.ConfigSummary, error) {
		for index := len(undo) - 1; index >= 0; index-- {
			cause = errors.Join(cause, undo[index]())
		}
		return prev.BridgeSummary(), cause
	}
	if patch.Hotkey != nil {
		_, _, normalized, err := win32.ParseHotkey(next.Hotkey)
		if err != nil {
			return prev.BridgeSummary(), err
		}
		next.Hotkey = normalized
		if nativeEnabled && next.Hotkey != prev.Hotkey {
			if rebind == nil {
				return prev.BridgeSummary(), errors.New("托盘热键不可用")
			}
			if err := rebind(next.Hotkey); err != nil {
				return rollback(err)
			}
			undo = append(undo, func() error { return rebind(prev.Hotkey) })
		}
	}
	if patch.AutoStart != nil && nativeEnabled && next.AutoStart != prev.AutoStart {
		undo = append(undo, func() error { return autostart(prev.AutoStart, exePath) })
		if err := autostart(next.AutoStart, exePath); err != nil {
			return rollback(fmt.Errorf("更新开机自启设置失败: %w", err))
		}
	}
	if cfgPath != "" {
		if err := config.Save(cfgPath, next); err != nil {
			return rollback(err)
		}
	}
	a.mu.Lock()
	a.cfg = next.Clone()
	resetWide := false
	if a.loginCancel != nil && (next.PrivacyMode || patch.SubscriptionChange != nil && patch.SubscriptionChange.Remove) {
		a.loginCancel()
	}
	if next.Collapsed && a.wideMode {
		a.wideMode = false
		resetWide = true
	}
	a.mu.Unlock()

	// 4. 通知 State Hub 刷新视图与告警阈值
	if h != nil && runCtx != nil {
		if resetWide {
			h.SetWideMode(runCtx, false)
		}
		h.UpdateConfig(runCtx, next)
	}

	// 4.5 若修改了额度规则、轮询间隔、自定义单价或 Agent 列表，热更新只读额度管理器
	if qMgr != nil && refreshRules {
		qMgr.UpdateConfig(next)
	}

	// 5. 若修改了 Agent 列表或 Claude 日志根目录，热协调所有 Agent 适配器启停并刷新自动发现角标
	if patch.Agents != nil || next.ClaudeDir != prev.ClaudeDir {
		a.syncAgentAdapters(next.Agents)
		if runCtx != nil {
			a.refreshDiscoveryCache(runCtx)
		}
	}

	// 6. 同步 Mock 回放器启停
	if patch.MockMode != nil {
		if next.MockMode {
			a.startMockAdapter()
		} else {
			a.stopMockAdapter()
		}
	}

	// 7. 同步窗口贴边布局、置顶与托盘菜单状态
	if next.Collapsed != prev.Collapsed || patch.DockEdge != nil || patch.VerticalOffset != nil {
		a.applyWindowLayout()
	} else if next.AlwaysOnTop != prev.AlwaysOnTop {
		a.mu.Lock()
		drv := a.driver
		a.mu.Unlock()
		if drv != nil {
			drv.SetAlwaysOnTop(next.AlwaysOnTop)
		}
	}

	if trayHost != nil {
		trayHost.UpdateState(a.buildTrayState(next))
	}

	return next.BridgeSummary(), nil
}

func (a *App) emitSnapshot(snap domain.AppSnapshot) {
	a.mu.Lock()
	drv := a.driver
	a.mu.Unlock()
	if drv != nil {
		drv.EmitState(snap)
	}
}

func (a *App) isDND() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.cfg.DND
}

func (a *App) buildTrayState(cfg config.Config) win32.TrayState {
	tip := "Sidexis - AI Agent 观测侧边栏"
	if cfg.DND {
		tip = "Sidexis（勿扰静音）"
	}
	return win32.TrayState{
		NoticeStyle: win32.NoticeStyle{Light: cfg.Theme == config.ThemeLight, Backdrop: cfg.BackdropMode},
		Collapsed:   cfg.Collapsed,
		AlwaysOnTop: cfg.AlwaysOnTop,
		DND:         cfg.DND,
		AutoStart:   cfg.AutoStart,
		Tooltip:     tip,
	}
}

func (a *App) toggleAutoStartFromTray() {
	a.configMu.Lock()
	defer a.configMu.Unlock()
	a.mu.Lock()
	nextVal := !a.cfg.AutoStart
	a.mu.Unlock()
	if _, err := a.updateConfigLocked(config.Patch{AutoStart: &nextVal}); err != nil {
		log.Printf("托盘切换开机自启失败: %v", err)
	}
}

func (a *App) handleGlobalHotkey() {
	a.mu.Lock()
	drv := a.driver
	a.mu.Unlock()
	if drv != nil {
		drv.Unminimise()
		drv.Show()
	}
	a.ToggleCollapsed()
}

func (a *App) showAndFocus(forceExpand bool) {
	a.mu.Lock()
	drv := a.driver
	collapsed := a.cfg.Collapsed
	top := a.cfg.AlwaysOnTop
	a.mu.Unlock()

	if forceExpand && collapsed {
		val := false
		_, _ = a.UpdateConfig(config.Patch{Collapsed: &val})
	}
	if drv != nil {
		drv.Unminimise()
		drv.Show()
		drv.SetAlwaysOnTop(top)
	}
}

func (a *App) requestQuit() {
	a.mu.Lock()
	drv := a.driver
	a.mu.Unlock()
	if drv != nil {
		drv.Quit()
	}
}

func (a *App) applyWindowLayout() {
	a.mu.Lock()
	drv := a.driver
	cfg := a.cfg.Clone()
	wide := a.wideMode
	a.mu.Unlock()

	if drv == nil {
		return
	}

	curX, curY := drv.GetPosition()
	var work win32.WorkArea
	var dpi uint32
	if pos := cfg.Placement; pos != nil {
		work, dpi, _ = win32.GetMonitorWorkAreaForPoint(pos.MonitorX, pos.MonitorY)
	} else if curX != 0 || curY != 0 {
		work, dpi, _ = win32.GetMonitorWorkAreaForPoint(curX, curY)
	} else {
		work, dpi, _ = win32.GetPrimaryWorkArea()
	}

	targetWidth := win32.ExpandedWidthDIP
	if wide && !cfg.Collapsed {
		targetWidth = win32.WideQueryWidthDIP
	}
	rect := win32.CalcDockRectWithWidth(work, dpi, cfg.Collapsed, targetWidth, cfg.DockEdge, cfg.VerticalOffset)
	if !cfg.Collapsed && rect.LogicalHeight > 760 {
		rect.LogicalHeight = 760
		rect.PhysicalHeight = (760*int(dpi) + 48) / 96
		rect.ScreenY = work.Top + min(work.Height()-rect.PhysicalHeight, max(0, (work.Height()-rect.PhysicalHeight)/2+cfg.VerticalOffset*int(dpi)/96))
		rect.RelY = rect.ScreenY - work.Top
	}
	if pos := cfg.Placement; pos != nil {
		rect.Restore(work, pos.X, pos.Y)
	}
	if _, native := drv.(*wailsWindowDriver); !native || !win32.PlaceMain(rect) {
		drv.SetSize(rect.LogicalWidth, rect.LogicalHeight)
		drv.SetPosition(rect.RelX, rect.RelY)
	}
	// Wails SetPos 内部使用 HWND_TOP，定位后需重新确认置顶标志
	drv.SetAlwaysOnTop(cfg.AlwaysOnTop)
}

// runUnhidePersistLoop 消费 Hub 续聊自动重现产生的非阻塞通知，异步从 config.json 清理隐藏记录并原子落盘
func (a *App) runUnhidePersistLoop(ctx context.Context, ch <-chan string) {
	for {
		select {
		case <-ctx.Done():
			return
		case sid := <-ch:
			sid = strings.TrimSpace(sid)
			if sid == "" {
				continue
			}
			if err := a.RestoreHiddenSession(sid); err != nil {
				log.Printf("续聊自动重现异步落盘失败: %v", err)
			}
		}
	}
}

type dragState struct {
	x, y      int
	dragging  bool
	changedAt time.Time
}

func (state *dragState) sample(now time.Time, x, y int, down bool) bool {
	if x != state.x || y != state.y {
		state.x, state.y = x, y
		if down || state.dragging {
			state.changedAt = now
		} else {
			state.changedAt = time.Time{}
		}
	}
	state.dragging = down
	if down || state.changedAt.IsZero() {
		return false
	}
	state.changedAt = time.Time{}
	return true
}

// 胶囊比系统的最小跟踪宽度更窄，直接跟随物理光标，避免系统移动循环强制拉宽。
func (a *App) DragPill() {
	if !a.pillDragMu.TryLock() {
		return
	}
	defer a.pillDragMu.Unlock()
	a.mu.Lock()
	ctx, collapsed, disabled := a.runCtx, a.cfg.Collapsed, a.disableNative
	a.mu.Unlock()
	if !collapsed || disabled || ctx == nil {
		return
	}
	win32.DragPill(ctx, func() bool { a.mu.Lock(); defer a.mu.Unlock(); return a.cfg.Collapsed })
	if ctx.Err() != nil {
		return
	}
	r, ok := win32.MainBounds()
	if !ok {
		return
	}
	work, dpi, err := win32.GetMonitorWorkAreaForPoint(r.Left+r.Width()/2, r.Top+r.Height()/2)
	if err == nil {
		a.persistDrag(work, dpi, r)
	}
}

func (a *App) observeDrag(ctx context.Context) {
	ticker := time.NewTicker(32 * time.Millisecond)
	defer ticker.Stop()
	r, _ := win32.MainBounds()
	state := dragState{x: r.Left, y: r.Top}
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-ticker.C:
			a.mu.Lock()
			collapsed := a.cfg.Collapsed
			a.mu.Unlock()
			if collapsed {
				state = dragState{}
				continue
			}
			r, ok := win32.MainBounds()
			if !ok || !state.sample(now, r.Left, r.Top, win32.DragButtonDown()) {
				continue
			}
			work, dpi, err := win32.GetMonitorWorkAreaForPoint(r.Left+r.Width()/2, r.Top+r.Height()/2)
			if err != nil {
				continue
			}
			a.persistDrag(work, dpi, r)
		}
	}
}

func (a *App) persistDrag(work win32.WorkArea, dpi uint32, r win32.WorkArea) {
	a.configMu.Lock()
	defer a.configMu.Unlock()
	if current, ok := win32.MainBounds(); ok && current != r {
		return
	}
	x, y := work.Relative(r)
	d := win32.DockRect{PhysicalWidth: min(work.Width(), r.Width()), PhysicalHeight: min(work.Height(), r.Height())}
	d.Restore(work, x, y)
	if d.ScreenX != r.Left || d.ScreenY != r.Top || d.PhysicalWidth != r.Width() || d.PhysicalHeight != r.Height() {
		win32.PlaceMain(d)
	}
	a.mu.Lock()
	next, path := a.cfg.Clone(), a.cfgPath
	a.mu.Unlock()
	next.Placement = &config.Placement{MonitorX: work.Left + work.Width()/2, MonitorY: work.Top + work.Height()/2, X: x, Y: y}
	next.VerticalOffset = win32.VerticalOffsetForPosition(work, dpi, next.Collapsed, d.ScreenY)
	if path != "" {
		if err := config.Save(path, next); err != nil {
			log.Printf("保存拖动位置失败: %v", err)
			return
		}
	}
	a.mu.Lock()
	a.cfg = next
	a.mu.Unlock()
}

// refreshDiscoveryCache 执行一次纯只读本机 Agent 扫描、缓存原始未脱敏结果并向 Hub 推送柔和角标摘要
func (a *App) refreshDiscoveryCache(ctx context.Context) []domain.DiscoveredAgentView {
	a.mu.Lock()
	agents := append([]domain.AgentSourceConfig(nil), a.cfg.Agents...)
	opts := a.discoveryOpts
	h := a.hub
	a.mu.Unlock()

	items := discovery.ScanLocalAgents(agents, opts)
	nowMs := time.Now().UnixMilli()
	pendingCount := 0
	for _, it := range items {
		if it.Status == domain.DiscoveryAvailable {
			pendingCount++
		}
	}

	a.mu.Lock()
	a.discoveredCache = items
	a.discoveredAtMs = nowMs
	a.mu.Unlock()

	if h != nil && ctx != nil && ctx.Err() == nil {
		h.SetDiscoverySummary(ctx, domain.DiscoverySummary{
			PendingImportCount: pendingCount,
			ScannedAtMs:        nowMs,
		})
	}
	return items
}

// syncAgentAdapters 热协调多 Agent 适配器的启动、重启与停用（不重启应用）
func (a *App) syncAgentAdapters(agents []domain.AgentSourceConfig) {
	a.mu.Lock()
	if a.runCtx == nil || a.hub == nil {
		a.mu.Unlock()
		return
	}
	if a.runningAgents == nil {
		a.runningAgents = make(map[string]runningAgentHandle)
	}
	runCtx := a.runCtx
	h := a.hub
	eventsOut := h.Events()

	desired := make(map[string]domain.AgentSourceConfig, len(agents))
	for _, ag := range agents {
		if ag.Enabled && strings.TrimSpace(ag.LogDir) != "" {
			desired[ag.ID] = ag
		}
	}

	var toStop []runningAgentHandle
	for id, handle := range a.runningAgents {
		nextSpec, ok := desired[id]
		if !ok || handle.spec != nextSpec {
			toStop = append(toStop, handle)
			delete(a.runningAgents, id)
		}
	}

	var toStart []runningAgentHandle
	for id, spec := range desired {
		if _, exists := a.runningAgents[id]; exists {
			continue
		}
		adapter, sourceName, err := registry.NewAdapter(spec)
		if err != nil {
			log.Printf("跳过未支持的 Agent 适配器 [%s/%s]: %v", spec.ID, spec.Kind, err)
			continue
		}
		adapterCtx, cancel := context.WithCancel(runCtx)
		handle := runningAgentHandle{
			spec:       spec,
			sourceName: sourceName,
			cancel:     cancel,
		}
		a.runningAgents[id] = handle
		toStart = append(toStart, handle)

		a.wg.Add(1)
		go func(ad domain.Adapter, adCtx context.Context, name string) {
			defer a.wg.Done()
			if err := ad.Start(adCtx, eventsOut); err != nil && adCtx.Err() == nil {
				log.Printf("Agent 适配器 [%s] 运行异常: %v", name, err)
			}
		}(adapter, adapterCtx, handle.sourceName)
	}
	a.mu.Unlock()

	for _, handle := range toStop {
		if handle.cancel != nil {
			handle.cancel()
		}
		h.ClearSourceSessions(runCtx, handle.sourceName)
	}
	_ = toStart
}

func (a *App) startMockAdapter() {
	a.mu.Lock()
	if a.mockRunning || a.runCtx == nil || a.hub == nil {
		a.mu.Unlock()
		return
	}
	mockCtx, cancel := context.WithCancel(a.runCtx)
	a.mockCancel = cancel
	a.mockRunning = true
	interval := a.mockInterval
	h := a.hub
	runCtx := a.runCtx
	a.mu.Unlock()

	h.SetMockActive(runCtx, true)

	adapter := mock.NewAdapter(mock.Options{
		StepInterval: interval,
		Loop:         true,
	})
	a.wg.Add(1)
	go func() {
		defer a.wg.Done()
		if err := adapter.Start(mockCtx, h.Events()); err != nil && mockCtx.Err() == nil {
			log.Printf("Mock 回放适配器异常: %v", err)
		}
	}()
}

func (a *App) stopMockAdapter() {
	a.mu.Lock()
	cancel := a.mockCancel
	wasRunning := a.mockRunning
	a.mockCancel = nil
	a.mockRunning = false
	h := a.hub
	runCtx := a.runCtx
	a.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	if h != nil && runCtx != nil {
		h.SetMockActive(runCtx, false)
		if wasRunning {
			h.ClearSourceSessions(runCtx, "mock")
		}
	}
}
