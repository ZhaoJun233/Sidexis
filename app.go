package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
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
	SetAppearance(theme, backdropMode string)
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

// SetAppearance 同步 Wails 暗亮主题标志与原生 Win11 实时玻璃材质，避免失焦退灰或亮暗错配
func (d *wailsWindowDriver) SetAppearance(theme, backdropMode string) {
	if d.ctx != nil {
		if theme == config.ThemeLight {
			wailsruntime.WindowSetLightTheme(d.ctx)
		} else {
			wailsruntime.WindowSetDarkTheme(d.ctx)
		}
	}
	win32.ApplyMainWindowAppearance(theme, backdropMode)
}

func (d *wailsWindowDriver) Quit() {
	if d.ctx != nil {
		wailsruntime.Quit(d.ctx)
	}
}

// App 负责向前端暴露 Wails 绑定方法、编排 5 段式后台流水线并统一管理优雅退出
type App struct {
	configMu           sync.Mutex
	builtinObserved    atomic.Bool
	builtinWriteFailed atomic.Bool
	quitRequested      chan struct{}
	commitTail         chan struct{}
	quotaReady         chan struct{}
	viewGeneration     uint64
	mockEpoch          atomic.Uint64
	metrics            metricsState
	loginCancel        context.CancelFunc
	loginFn            subscriptionLogin
	syncBusy           bool
	syncCancel         context.CancelFunc
	syncHTTPClient     *http.Client
	envLookup          func(string) string
	protectSecret      func(string) (string, error)
	unprotectSecret    func(string) (string, error)
	closing            bool
	pillDragMu         sync.Mutex
	rebind             func(string) error
	queryAutoStart     func(string) domain.AutoStartState
	setAutoStart       func(bool, string) error
	mu                 sync.Mutex
	wailsCtx           context.Context
	runCtx             context.Context
	runCancel          context.CancelFunc
	cliMockMode        bool
	initialSessionID   string
	disableNative      bool

	cfgPath string
	cfg     config.Config
	exePath string

	driver           windowDriver
	hub              *hub.Hub
	notifier         *notify.Notifier
	quotaMgr         *quota.Manager
	querySvc         *query.Service
	trayHost         *win32.TrayHost
	alertsCh         chan domain.AlertEvent
	unhideCh         chan string
	rulesCh          chan string
	wideMode         bool
	layoutGeneration uint64
	layoutTail       chan struct{}
	layoutStop       chan struct{}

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
	instance   uint64
	done       chan struct{}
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
	if !a.disableNative || a.queryAutoStart != nil {
		queryStart := a.queryAutoStart
		if queryStart == nil {
			queryStart = win32.QueryAutoStart
		}
		cfg.AutoStartState = queryStart(a.exePath)
		cfg.AutoStart = cfg.AutoStartState == domain.AutoStartOwned
	}
	cfg.SourceRevision = 1
	a.cfg = cfg
	a.builtinObserved.Store(cfg.BuiltinHistorySeen)

	// 启动分级告警通道、非阻塞续聊复活回写通道与单所有权 State Hub
	a.alertsCh = make(chan domain.AlertEvent, 64)
	a.unhideCh = make(chan string, 32)
	a.rulesCh = make(chan string, 1)
	unhideCh := a.unhideCh
	rulesCh := a.rulesCh
	builtinObserved := make(chan struct{}, 1)
	roots := &registry.HistoryRoots{OnBuiltinObserved: func() {
		if a.builtinObserved.Swap(true) && !a.builtinWriteFailed.Load() {
			return
		}
		select {
		case builtinObserved <- struct{}{}:
		default:
		}
	}}
	a.hub = hub.New(hub.Options{
		OnSourceObserved: roots.Observe,
		InitialConfig:    cfg,
		OnSnapshot:       a.emitSnapshot,
		AlertsOut:        a.alertsCh,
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
		a.runUnhidePersistLoop(runCtx, unhideCh, builtinObserved)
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

	// 3.5 初始化跨会话查询和只读额度调度。
	a.mu.Lock()
	hRef := a.hub
	a.querySvc = query.NewService(query.Options{
		HistoryRoots: roots,
		LiveProvider: func(ctx context.Context, session string) []domain.RequestMetricView {
			rows := hRef.GetAllSessionRequests(ctx, session)
			// 只在 Hub 返回后读取运行句柄，旧实例不能凭相同目录重新取得归属。
			a.mu.Lock()
			defer a.mu.Unlock()
			return slices.DeleteFunc(rows, func(row domain.RequestMetricView) bool {
				return row.SourceInstanceID != 0 && a.runningAgents[row.SourceID].instance != row.SourceInstanceID
			})
		},
		MockEpoch: a.mockEpoch.Load,
	})
	a.initMetrics()
	a.querySvc.SwitchSources(cfg.SourceRevision, nil)
	a.quotaMgr = quota.NewManager(cfg, quota.Options{
		Decrypt:     win32.UnprotectString,
		BudgetUsage: a.querySvc.ComputeBudgetUsage,
	})
	qMgr := a.quotaMgr
	qMgr.SetBatchCallback(func(batch domain.QuotaBatch) {
		a.mu.Lock()
		ready, revision := a.quotaReady, a.cfg.QuotaRevision
		a.mu.Unlock()
		if batch.Revision != int64(revision) {
			return
		}
		if ready != nil {
			select {
			case <-ready:
			case <-runCtx.Done():
				return
			}
		}
		hRef.SetExternalQuotaBatch(batch)
	})
	a.mu.Unlock()
	a.configMu.Lock()
	a.applyConfigCommitted(cfg, cfg, config.Patch{})
	a.configMu.Unlock()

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

	// 6. 恢复上次停靠位置、展开/胶囊形态、置顶状态与原生玻璃材质
	a.applyWindowLayout()
	a.applyWindowAppearance()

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
func (a *App) shutdown(ctx context.Context) {
	a.shutdownOnce.Do(func() {
		log.Printf("退出：进入 shutdown %s", time.Now().Format(time.RFC3339Nano))
		a.mu.Lock()
		if a.quitRequested != nil {
			close(a.quitRequested)
		}
		a.mu.Unlock()
		a.stopLayouts()
		a.configMu.Lock()
		a.mu.Lock()
		cfg := a.cfg.Clone()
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
		a.applyConfigCommitted(cfg, cfg, config.Patch{})
		tail := a.commitTail
		a.configMu.Unlock()
		if tail != nil {
			select {
			case <-tail:
			case <-time.After(2 * time.Second):
				log.Print("等待配置联动收尾超时")
			}
		}
		if trayHost != nil {
			trayHost.Close()
		}
		a.wg.Wait()
		// 最后一条接入事件也可能在取消后才被 Hub 消费。收齐生产者后只补写一次。
		a.mu.Lock()
		pending := a.builtinObserved.Load() && !a.cfg.BuiltinHistorySeen
		a.mu.Unlock()
		if pending {
			flush, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
			defer cancel()
			done := make(chan struct{})
			go func() {
				defer close(done)
				if flush.Err() == nil {
					a.persistBuiltinHistory()
				}
			}()
			select {
			case <-done:
			case <-flush.Done():
				log.Print("退出：等待内置来源接入标记落盘超时")
			}
		}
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
	generation := a.viewGeneration
	a.mu.Unlock()
	if h == nil || ctx == nil {
		return domain.AppSnapshot{}
	}
	snap := h.GetSnapshot(ctx)
	a.mu.Lock()
	private := a.cfg.PrivacyMode || generation != a.viewGeneration
	a.mu.Unlock()
	if private && !snap.Config.PrivacyMode {
		snap.Config.PrivacyMode = true
		return domain.RedactSnapshot(snap)
	}
	return snap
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
	return a.changeWideMode(nil)
}

// SetWideMode 显式设置单窗体宽查询视图展开状态，自动完成贴边方向展开与边界钳制
func (a *App) SetWideMode(wide bool) bool {
	return a.changeWideMode(&wide)
}

func (a *App) changeWideMode(target *bool) bool {
	a.mu.Lock()
	if a.closing {
		wide := a.wideMode
		a.mu.Unlock()
		return wide
	}
	wide := !a.wideMode
	if target != nil {
		wide = *target
	}
	a.wideMode = wide && !a.cfg.Collapsed
	a.layoutGeneration++
	generation := a.layoutGeneration
	a.mu.Unlock()
	a.commitLayout(generation)
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.wideMode
}

// RefreshQuotas 手动立即刷新全部已配置的只读 HTTP 额度与本地预算规则
func (a *App) RefreshQuotas() string {
	a.mu.Lock()
	qMgr := a.quotaMgr
	a.mu.Unlock()
	if qMgr != nil {
		return qMgr.RefreshWithFeedback()
	}
	return "额度刷新尚未就绪"
}

// QueryRequests 执行无数据库跨会话只读查询（timeRange: "current" | "today" | "7d"）
func (a *App) QueryRequests(timeRange string, forceRefresh bool) (domain.QueryResult, error) {
	a.mu.Lock()
	svc := a.querySvc
	h := a.hub
	ctx := a.runCtx
	cfg := a.cfg.Clone()
	cfg.MockMode = a.mockRunning || cfg.MockMode
	generation := a.viewGeneration
	timeRange = strings.ToLower(strings.TrimSpace(timeRange))
	if timeRange != "today" && timeRange != "7d" {
		timeRange = "current"
	}
	serial := a.metrics.beginQuery(timeRange)
	a.mu.Unlock()

	if svc == nil || ctx == nil {
		return domain.QueryResult{Range: timeRange, Items: []domain.RequestMetricView{}}, nil
	}
	var snap domain.AppSnapshot
	if h != nil {
		snap = h.GetSnapshot(ctx)
	}
	result, err := svc.Query(ctx, cfg, timeRange, snap.ActiveSessionID, forceRefresh)
	if h != nil && h.GetSnapshot(ctx).ViewGeneration != snap.ViewGeneration {
		return domain.QueryResult{}, errMetricsStale
	}
	a.mu.Lock()
	changed, private := generation != a.viewGeneration, a.cfg.PrivacyMode
	if !changed && err == nil && !private {
		changed = !a.metrics.remember(timeRange, serial, snap.ViewGeneration, &result)
	}
	a.mu.Unlock()
	if changed {
		return domain.QueryResult{}, errors.New("视图已切换，请重新查询")
	}
	if private {
		if err != nil {
			return domain.QueryResult{}, errors.New("查询失败")
		}
		// 查询服务已按本次配置完成白名单投影，不能再次用脱敏后的序号派生行键。
		if cfg.PrivacyMode {
			return result, nil
		}
		return domain.RedactQueryResult(result), nil
	}
	return result, err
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
	generation := a.viewGeneration
	a.mu.Unlock()

	raw := a.refreshDiscoveryCache(runCtx)
	a.mu.Lock()
	privacy = privacy || a.cfg.PrivacyMode || generation != a.viewGeneration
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
		a.configMu.Unlock()
		a.refreshDiscoveryCache(runCtx)
		a.configMu.Lock()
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

	return a.updateConfigLocked(config.Patch{Agents: &nextAgents})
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

	return a.updateConfigLocked(config.Patch{Agents: &nextAgents})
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
	a.mu.Unlock()

	if !found {
		a.mu.Lock()
		cfg := a.cfg.BridgeSummary()
		a.mu.Unlock()
		return cfg, fmt.Errorf("未找到指定 Agent: %s", targetID)
	}

	return a.updateConfigLocked(config.Patch{Agents: &nextAgents})
}

// RenameSession 为会话设置或清除自定义显示名（Mock 会话仅写 Hub 内存，真实会话原子落盘 config.json）
func (a *App) RenameSession(sessionID string, customName string) error {
	sid := strings.TrimSpace(sessionID)
	if sid == "" {
		return fmt.Errorf("sessionID 不能为空")
	}

	a.mu.Lock()
	h := a.hub
	runCtx := a.runCtx
	a.mu.Unlock()

	isMock := false
	if h != nil && runCtx != nil {
		_, _, _, isMock = h.GetSessionIdentity(runCtx, sid)
	}
	normalized := config.NormalizeSessionAlias(customName)
	a.configMu.Lock()
	defer a.configMu.Unlock()
	a.mu.Lock()
	private := a.cfg.PrivacyMode
	a.mu.Unlock()
	if private || strings.HasPrefix(normalized, "会话 · ") {
		return errors.New("隐私模式或占位名称不可用于重命名")
	}

	// Mock 隔离：绝不把 Mock 演示会话的自定义名称写盘污染真实配置
	if isMock {
		if h != nil && runCtx != nil {
			a.afterCommit(func() { h.SetMockSessionAlias(runCtx, sid, normalized) })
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
		if err := a.saveConfig(cfgPath, &next); err != nil {
			return err
		}
	}

	a.mu.Lock()
	a.cfg = next.Clone()
	a.mu.Unlock()

	if h != nil && runCtx != nil {
		a.afterCommit(func() { h.UpdateConfig(runCtx, next) })
	}
	return nil
}

// HideSession 纯只读地从实时列表隐藏指定会话（绝不删除原日志文件；Mock 会话仅记 Hub 内存）
func (a *App) HideSession(sessionID string) error {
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
	isMock := false
	if h != nil && runCtx != nil {
		source, displayName, _, isMock = h.GetSessionIdentity(runCtx, sid)
	}
	rec := config.HiddenSessionRecord{
		HiddenAtMs: time.Now().UnixMilli(),
		Name:       displayName,
		Source:     source,
	}

	// Mock 隔离：仅记 Hub 内存，不落盘 config.json
	if isMock {
		if h != nil && runCtx != nil {
			h.HideSession(runCtx, sid, rec, true)
		}
		return nil
	}

	a.configMu.Lock()
	defer a.configMu.Unlock()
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
		if err := a.saveConfig(cfgPath, &next); err != nil {
			return err
		}
	}

	a.mu.Lock()
	a.cfg = next.Clone()
	a.mu.Unlock()

	if h != nil && runCtx != nil {
		a.afterCommit(func() { h.HideSession(runCtx, sid, rec, false); h.UpdateConfig(runCtx, next) })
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
		if err := a.saveConfig(cfgPath, &next); err != nil {
			return err
		}
	}

	if existedInCfg {
		a.mu.Lock()
		a.cfg = next.Clone()
		a.mu.Unlock()
	}

	if h != nil && runCtx != nil {
		a.afterCommit(func() {
			h.RestoreHiddenSession(runCtx, sid)
			if existedInCfg {
				h.UpdateConfig(runCtx, next)
			}
		})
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
		if err := a.saveConfig(cfgPath, &next); err != nil {
			return err
		}
	}

	if hadRealHidden {
		a.mu.Lock()
		a.cfg = next.Clone()
		a.mu.Unlock()
	}

	if h != nil && runCtx != nil {
		a.afterCommit(func() {
			h.RestoreAllHiddenSessions(runCtx)
			if hadRealHidden {
				h.UpdateConfig(runCtx, next)
			}
		})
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
	if a.closing {
		a.mu.Unlock()
		return domain.ConfigSummary{}, errors.New("应用正在退出")
	}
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
	refreshRules := next.PrivacyMode != prev.PrivacyMode || next.QuotaAutoPollEnabled != prev.QuotaAutoPollEnabled || next.ClaudeDir != prev.ClaudeDir || patch.QuotaChange != nil || patch.QuotaRules != nil || patch.QuotaPollIntervalSec != nil || patch.CustomPricing != nil || patch.Agents != nil
	if next.ClaudeDir != prev.ClaudeDir || patch.Agents != nil {
		next.SourceRevision++
	}
	if refreshRules {
		next.QuotaRevision++
	}
	trayHost := a.trayHost
	nativeEnabled := !a.disableNative
	exePath := a.exePath
	cfgPath := a.cfgPath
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
	if patch.AutoStart != nil && prev.AutoStartState.ReadOnly() {
		return rollback(errors.New("启动项被其他程序占用或无法读取，请检查后重启"))
	}
	if patch.AutoStart != nil && (nativeEnabled || a.setAutoStart != nil) && next.AutoStart != prev.AutoStart {
		next.AutoStartState = domain.AutoStartAbsent
		if next.AutoStart {
			next.AutoStartState = domain.AutoStartOwned
		}
		undo = append(undo, func() error { return autostart(prev.AutoStart, exePath) })
		if err := autostart(next.AutoStart, exePath); err != nil {
			return rollback(fmt.Errorf("更新开机自启设置失败: %w", err))
		}
	}
	if cfgPath != "" {
		if err := a.saveConfig(cfgPath, &next); err != nil {
			return rollback(err)
		}
	}
	a.applyConfigCommitted(prev, next, patch)
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.cfg.BridgeSummary(), nil
}

// 按落盘顺序联动，等待 Hub 时释放配置锁。
func (a *App) afterCommit(apply func()) {
	prior, done := a.commitTail, make(chan struct{})
	a.commitTail = done
	a.configMu.Unlock()
	defer a.configMu.Lock()
	defer close(done)
	if prior != nil {
		<-prior
	}
	apply()
}

func (a *App) applyConfigCommitted(prev, next config.Config, patch config.Patch) {
	a.mu.Lock()
	if a.closing {
		cancel := a.runCancel
		a.mu.Unlock()
		if cancel != nil {
			cancel()
		}
		return
	}
	h, runCtx, trayHost := a.hub, a.runCtx, a.trayHost
	if prev.PrivacyMode != next.PrivacyMode || prev.HideCost != next.HideCost || prev.QuotaRevision != next.QuotaRevision || prev.MockMode != next.MockMode {
		a.viewGeneration++
		a.metrics.invalidate()
	}
	var sourcesReady chan struct{}
	if next.SourceRevision != prev.SourceRevision && a.querySvc != nil {
		sourcesReady = make(chan struct{})
		a.querySvc.SwitchSources(next.SourceRevision, sourcesReady)
	}
	a.cfg = next.Clone()
	var ready chan struct{}
	if a.quotaMgr != nil && prev.QuotaRevision != next.QuotaRevision {
		ready = make(chan struct{})
		a.quotaReady = ready
		a.quotaMgr.UpdateConfig(next)
	}
	if trayHost != nil {
		trayHost.UpdateState(a.buildTrayState(next))
	}
	if next.PrivacyMode && a.syncCancel != nil {
		a.syncCancel()
	}
	if next.PrivacyMode && !prev.PrivacyMode && a.notifier != nil {
		a.notifier.DiscardPending(a.alertsCh)
	}
	layoutChanged := next.Collapsed != prev.Collapsed || next.DockEdge != prev.DockEdge || patch.DockEdge != nil || patch.VerticalOffset != nil
	if layoutChanged {
		a.layoutGeneration++
	}
	if a.loginCancel != nil && (next.PrivacyMode || patch.SubscriptionChange != nil && patch.SubscriptionChange.Remove) {
		a.loginCancel()
	}
	if next.Collapsed && a.wideMode {
		a.wideMode = false
	}
	a.mu.Unlock()

	a.afterCommit(func() {
		if sourcesReady != nil {
			a.stopChangedAgents(next.Agents)
		}
		// 4. 通知 State Hub 刷新视图与告警阈值
		if h != nil && runCtx != nil {
			h.UpdateConfig(runCtx, next)
		}

		if sourcesReady != nil {
			close(sourcesReady)
		}
		if ready != nil {
			close(ready)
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

		// 7. 同步窗口贴边布局、置顶、原生玻璃材质与托盘菜单状态
		if layoutChanged {
			a.applyWindowLayout()
		} else if next.AlwaysOnTop != prev.AlwaysOnTop {
			a.mu.Lock()
			generation := a.layoutGeneration
			a.mu.Unlock()
			a.withLayout(generation, func() { a.applyTop(generation) })
		}
		if next.Theme != prev.Theme || next.BackdropMode != prev.BackdropMode || next.Collapsed != prev.Collapsed {
			a.applyWindowAppearance()
		}

	})
}

func (a *App) emitSnapshot(snap domain.AppSnapshot) {
	a.mu.Lock()
	if snap.Config.PrivacyMode != a.cfg.PrivacyMode || a.closing {
		a.mu.Unlock()
		return
	}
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
	if a.builtinWriteFailed.Load() {
		tip = "Sidexis：接入标记未保存，请检查配置写入权限"
	}
	return win32.TrayState{
		NoticeStyle:       win32.NoticeStyle{Light: cfg.Theme == config.ThemeLight, Backdrop: cfg.BackdropMode},
		Collapsed:         cfg.Collapsed,
		AlwaysOnTop:       cfg.AlwaysOnTop,
		Private:           cfg.PrivacyMode,
		DND:               cfg.DND,
		AutoStartReadOnly: cfg.AutoStartState.ReadOnly(),
		AutoStart:         cfg.AutoStart,
		Tooltip:           tip,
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
	closing := a.closing
	a.mu.Unlock()
	if closing {
		return
	}

	if forceExpand && collapsed {
		val := false
		_, _ = a.UpdateConfig(config.Patch{Collapsed: &val})
	}
	if drv != nil {
		drv.Unminimise()
		drv.Show()
		a.mu.Lock()
		generation := a.layoutGeneration
		a.mu.Unlock()
		a.withLayout(generation, func() { a.applyTop(generation) })
		a.applyWindowAppearance()
	}
}

func (a *App) applyWindowAppearance() {
	a.mu.Lock()
	drv := a.driver
	theme := a.cfg.Theme
	backdrop := a.cfg.BackdropMode
	closing := a.closing
	a.mu.Unlock()
	if drv != nil && !closing {
		drv.SetAppearance(theme, backdrop)
	}
}

func (a *App) requestQuit() {
	a.mu.Lock()
	if a.quitRequested != nil {
		a.mu.Unlock()
		return
	}
	confirmed := make(chan struct{})
	a.quitRequested = confirmed
	drv, ctx, disabled := a.driver, a.runCtx, a.disableNative
	a.mu.Unlock()
	log.Printf("退出：收到托盘命令 %s", time.Now().Format(time.RFC3339Nano))
	a.stopLayouts()
	log.Printf("退出：布局收尾完成 %s", time.Now().Format(time.RFC3339Nano))
	if drv == nil {
		return
	}
	if disabled || ctx == nil {
		drv.Quit()
		return
	}
	if !finishQuit(ctx, confirmed, win32.MainMoving, drv.Quit, 3*time.Second) {
		a.mu.Lock()
		a.quitRequested = nil
		a.mu.Unlock()
	}
}

// 在消息线程退出前停止接单；原生调用不可中断，只有限期等待已进入的调用。
func (a *App) stopLayouts() {
	a.mu.Lock()
	if a.closing {
		a.mu.Unlock()
		return
	}
	a.closing = true
	if a.layoutStop != nil {
		close(a.layoutStop)
	}
	tail := a.layoutTail
	a.mu.Unlock()
	if tail != nil {
		select {
		case <-tail:
		case <-time.After(time.Second):
			log.Print("等待窗口布局收尾超时")
		}
	}
}

// 仅串行化实际写入，等待中的旧代次可直接退出。
func (a *App) withLayout(generation uint64, write func()) {
	for {
		a.mu.Lock()
		if a.closing || generation != a.layoutGeneration {
			a.mu.Unlock()
			return
		}
		if a.layoutStop == nil {
			a.layoutStop = make(chan struct{})
		}
		prior, stop := a.layoutTail, a.layoutStop
		if prior == nil {
			done := make(chan struct{})
			a.layoutTail = done
			a.mu.Unlock()
			defer func() { a.mu.Lock(); a.layoutTail = nil; close(done); a.mu.Unlock() }()
			write()
			return
		}
		a.mu.Unlock()
		select {
		case <-prior:
		case <-stop:
			return
		}
	}
}

func (a *App) layoutCurrent(generation uint64) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return !a.closing && generation == a.layoutGeneration
}
func (a *App) applyTop(generation uint64) {
	a.mu.Lock()
	drv, top := a.driver, a.cfg.AlwaysOnTop
	a.mu.Unlock()
	if drv != nil && a.layoutCurrent(generation) {
		drv.SetAlwaysOnTop(top)
	}
}

func (a *App) applyWindowLayout() {
	a.mu.Lock()
	generation := a.layoutGeneration
	a.mu.Unlock()
	a.commitLayout(generation)
}

func (a *App) commitLayout(generation uint64) {
	a.mu.Lock()
	if a.closing || generation != a.layoutGeneration {
		a.mu.Unlock()
		return
	}
	h, ctx := a.hub, a.runCtx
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
	a.withLayout(generation, func() {
		if h != nil && ctx != nil && a.layoutCurrent(generation) {
			h.SetWideMode(ctx, wide)
		}
		if !a.layoutCurrent(generation) {
			return
		}
		if _, native := drv.(*wailsWindowDriver); !native || !win32.PlaceMain(rect) {
			if !a.layoutCurrent(generation) {
				return
			}
			drv.SetSize(rect.LogicalWidth, rect.LogicalHeight)
			if !a.layoutCurrent(generation) {
				return
			}
			drv.SetPosition(rect.RelX, rect.RelY)
		}
		a.applyTop(generation)
	})
}

// 仅保存本机内置来源接入标记，不保存扫描结果或路径历史。
func (a *App) persistBuiltinHistory() {
	a.builtinObserved.Store(true)
	a.configMu.Lock()
	defer a.configMu.Unlock()
	a.mu.Lock()
	next, path := a.cfg.Clone(), a.cfgPath
	a.mu.Unlock()
	if next.BuiltinHistorySeen {
		return
	}
	next.BuiltinHistorySeen = true
	if path != "" {
		if err := a.saveConfig(path, &next); err != nil {
			log.Printf("保存内置来源接入标记失败: %v", err)
			a.builtinWriteFailed.Store(true)
			a.refreshHistoryTip()
			return
		}
	}
	a.mu.Lock()
	a.cfg.BuiltinHistorySeen = true
	a.mu.Unlock()
}

// 异步消费接入与会话重现通知，避免在 Hub 线程等待磁盘。
func (a *App) runUnhidePersistLoop(ctx context.Context, ch <-chan string, builtin <-chan struct{}) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-builtin:
			a.persistBuiltinHistory()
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
	a.mu.Lock()
	generation := a.layoutGeneration
	a.mu.Unlock()
	if current, ok := win32.MainBounds(); ok && current != r {
		return
	}
	a.configMu.Lock()
	defer a.configMu.Unlock()
	a.mu.Lock()
	if a.closing || generation != a.layoutGeneration {
		a.mu.Unlock()
		return
	}
	next, path := a.cfg.Clone(), a.cfgPath
	a.mu.Unlock()
	x, y := work.Relative(r)
	d := win32.DockRect{PhysicalWidth: min(work.Width(), r.Width()), PhysicalHeight: min(work.Height(), r.Height())}
	d.Restore(work, x, y)
	next.Placement = &config.Placement{MonitorX: work.Left + work.Width()/2, MonitorY: work.Top + work.Height()/2, X: x, Y: y}
	next.VerticalOffset = win32.VerticalOffsetForPosition(work, dpi, next.Collapsed, d.ScreenY)
	if path != "" {
		if err := a.saveConfig(path, &next); err != nil {
			log.Printf("保存拖动位置失败: %v", err)
			return
		}
	}
	a.mu.Lock()
	a.cfg = next
	a.mu.Unlock()
	if d.ScreenX != r.Left || d.ScreenY != r.Top || d.PhysicalWidth != r.Width() || d.PhysicalHeight != r.Height() {
		a.afterCommit(func() {
			a.withLayout(generation, func() {
				if current, ok := win32.MainBounds(); ok && current == r && a.layoutCurrent(generation) && !win32.PlaceMain(d) {
					log.Print("无法将拖动窗口移回工作区")
				}
			})
		})
	}
}

// refreshDiscoveryCache 执行一次纯只读本机 Agent 扫描、缓存原始未脱敏结果并向 Hub 推送柔和角标摘要
func (a *App) refreshDiscoveryCache(ctx context.Context) []domain.DiscoveredAgentView {
	a.mu.Lock()
	agents := append([]domain.AgentSourceConfig(nil), a.cfg.Agents...)
	opts := a.discoveryOpts
	h := a.hub
	a.mu.Unlock()

	if ctx == nil {
		return nil
	}
	items := discovery.ScanLocalAgents(ctx, agents, opts)
	if ctx.Err() != nil {
		return nil
	}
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

// 先停收并等待旧发送方退出；Hub 在处理清理命令前会排空队列。
func (a *App) stopChangedAgents(agents []domain.AgentSourceConfig) {
	a.mu.Lock()
	runCtx, h := a.runCtx, a.hub
	var stopped []runningAgentHandle
	for id, handle := range a.runningAgents {
		if !slices.Contains(agents, handle.spec) {
			handle.cancel()
			stopped = append(stopped, handle)
			delete(a.runningAgents, id)
		}
	}
	a.mu.Unlock()
	for _, handle := range stopped {
		select {
		case <-handle.done:
		case <-runCtx.Done():
			return
		}
		h.RetireAdapter(runCtx, handle.spec.ID, handle.instance)
	}
}

// syncAgentAdapters 启动尚未运行的来源。
func (a *App) syncAgentAdapters(agents []domain.AgentSourceConfig) {
	a.mu.Lock()
	if a.closing || a.runCtx == nil || a.hub == nil {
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
			instance:   adapter.InstanceID(),
			done:       make(chan struct{}),
			spec:       spec,
			sourceName: sourceName,
			cancel:     cancel,
		}
		a.runningAgents[id] = handle
		a.wg.Add(1)
		go func(ad domain.Adapter, adCtx context.Context, name string) {
			defer close(handle.done)
			defer a.wg.Done()
			if err := ad.Start(adCtx, eventsOut); err != nil && adCtx.Err() == nil {
				log.Printf("Agent 适配器 [%s] 运行异常: %v", name, err)
			}
		}(adapter, adapterCtx, handle.sourceName)
	}
	a.mu.Unlock()
}

func (a *App) startMockAdapter() {
	a.mu.Lock()
	if a.closing || a.mockRunning || a.runCtx == nil || a.hub == nil {
		a.mu.Unlock()
		return
	}
	mockCtx, cancel := context.WithCancel(a.runCtx)
	a.mockCancel = cancel
	a.mockRunning = true
	a.mockEpoch.Add(1)
	interval := a.mockInterval
	h := a.hub
	runCtx := a.runCtx
	a.wg.Add(1)
	a.mu.Unlock()

	h.SetMockActive(runCtx, true)

	adapter := mock.NewAdapter(mock.Options{
		StepInterval: interval,
		Loop:         true,
	})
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
	if wasRunning {
		a.mockEpoch.Add(1)
	}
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
