package hub

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/ZhaoJun233/sidexis/internal/config"
	"github.com/ZhaoJun233/sidexis/internal/domain"
)

const (
	defaultAutoSwitchDebounce   = 3 * time.Second
	defaultIdleTimeout          = 5 * time.Minute
	defaultPermissionMarkAfter  = 8 * time.Second
	defaultSubagentArchiveAfter = 30 * time.Second
	defaultThrottleInterval     = 100 * time.Millisecond
	defaultTickInterval         = 500 * time.Millisecond
	defaultMaxLogEntries        = 500
	defaultMaxRequestEntries    = 500
)

// Options 配置单所有权 State Hub 的运行参数与可注入时钟
type Options struct {
	InitialConfig        config.Config
	Clock                func() time.Time
	ThrottleInterval     time.Duration
	TickInterval         time.Duration
	AutoSwitchDebounce   time.Duration
	IdleTimeout          time.Duration
	PermissionMarkAfter  time.Duration
	PermissionAlertAfter time.Duration
	SubagentArchiveAfter time.Duration
	SubagentAlertMinDur  time.Duration
	ErrorCooldown        time.Duration
	OnSnapshot             func(domain.AppSnapshot)
	AlertsOut              chan<- domain.AlertEvent
	OnSessionUnhidden      func(sessionID string)
	OnActiveProjectChanged func(projectPath string)
}

type tokenBucket struct {
	input       int64
	cacheCreate int64
	cacheRead   int64
	output      int64
}

type pendingTool struct {
	toolUseID          string
	toolName           string
	summary            string
	subagentID         string
	startedAt          time.Time
	isSubagentLauncher bool
	markedWaiting      bool
	alertedWaiting     bool
}

type subagentRecord struct {
	id            string
	parentID      string
	toolUseID     string
	name          string
	agentType     string
	model         string
	actionSummary string
	spawnDepth    int
	isAsync       bool
	status        domain.SubagentStatus
	startedAt     time.Time
	updatedAt     time.Time
	finishedAt    time.Time
	archived      bool
	dismissed     bool
	doneAlerted   bool
	order         int
}

type requestMetricRecord struct {
	id                  string
	subagentID          string
	subagentName        string
	isSubagent          bool
	model               string
	timestamp           time.Time
	totalDurationMs     int64
	ttftMs              int64
	ttftApproximate     bool
	thinkingMs          int64
	toolStreamMs        int64
	inputTokens         int64
	cacheCreationTokens int64
	cacheReadTokens     int64
	outputTokens        int64
	status              string
	errorSummary        string
}

type sessionRecord struct {
	id              string
	source          string
	name            string
	hasExplicitName bool
	hasPromptName   bool
	projectName     string
	projectPath     string
	logPath         string
	model           string
	startedAt       time.Time
	updatedAt       time.Time

	currentInput        int64
	currentCacheCreate  int64
	currentCacheRead    int64
	currentOutput       int64
	nativeContextWindow int
	windowOverride      int
	compactCount        int

	hasNativeCost     bool
	nativeCostUSD     float64
	nativeUnknownCost bool
	nativeTotalInput  int64
	nativeTotalOutput int64
	nativeTotalCC     int64
	nativeTotalCR     int64
	messageUsageByID  map[string]tokenBucket

	requestsByID   map[string]*requestMetricRecord
	requestOrder   []string
	subagents      map[string]*subagentRecord
	nextSubOrder   int
	pendingTools   map[string]*pendingTool
	logs           []domain.LogEntry
	hasUnreadError bool
	errorCount     int
	logSeq         int64
}

type cmdKind int

const (
	cmdGetSnapshot cmdKind = iota
	cmdSelectSession
	cmdProtocolSession
	cmdSessionPath
	cmdTogglePin
	cmdDismissSubagentError
	cmdSetSessionWindowOverride
	cmdUpdateConfig
	cmdSetMockActive
	cmdClearSourceSessions
	cmdSetWideMode
	cmdSetExternalQuotas
	cmdGetAllRequests
	cmdTickNow
	cmdGetSessionInfo
	cmdSetMockAlias
	cmdHideSession
	cmdRestoreHiddenSession
	cmdRestoreAllHidden
	cmdSetDiscoverySummary
	cmdSetRules
	cmdActiveProjectPath
)

type sessionInfoReply struct {
	source      string
	displayName string
	exists      bool
}

type hubCommand struct {
	kind             cmdKind
	sessionID        string
	subagentID       string
	source           string
	alias            string
	hiddenRec        config.HiddenSessionRecord
	isMock           bool
	windowOverride   int
	cfg              config.Config
	mockActive       bool
	wideMode         bool
	externalQuotas   []domain.QuotaItemView
	discoverySummary domain.DiscoverySummary
	rules            *domain.AgentRulesView
	replySnapshot    chan domain.AppSnapshot
	replyRequests    chan []domain.RequestMetricView
	replySessionInfo chan sessionInfoReply
	replyPath        chan string
	target           string
	replyBool        chan bool
	replyDone        chan struct{}
}

// Hub 由单个 goroutine 独占维护所有会话内存状态，对外只通过 channel 与只读快照交互
type Hub struct {
	opts              Options
	clock             func() time.Time
	eventsCh          chan domain.SessionEvent
	cmdCh             chan hubCommand
	alerts            *AlertEvaluator
	onSnapshot             func(domain.AppSnapshot)
	alertsOut              chan<- domain.AlertEvent
	onSessionUnhidden      func(sessionID string)
	onActiveProjectChanged func(projectPath string)

	// 以下字段严格仅由 Run() 所在单写者 goroutine 读写
	cfg                     config.Config
	mockActive              bool
	wideMode                bool
	discoverySummary        domain.DiscoverySummary
	rules                   *domain.AgentRulesView
	lastNotifiedProjectPath string
	mockAliases             map[string]string
	mockHidden       map[string]config.HiddenSessionRecord
	sessions         map[string]*sessionRecord
	nativeQuotas     map[string]domain.QuotaItemView
	externalQuotas   []domain.QuotaItemView
	activeSessionID  string
	pinned           bool
	lastSwitchAt     time.Time
	pendingSessionID string
	pendingUntil     time.Time
	lastInspection   time.Time
	dirty            bool
}

// New 创建 State Hub 实例
func New(opts Options) *Hub {
	if opts.Clock == nil {
		opts.Clock = time.Now
	}
	if opts.ThrottleInterval <= 0 {
		opts.ThrottleInterval = defaultThrottleInterval
	}
	if opts.TickInterval <= 0 {
		opts.TickInterval = defaultTickInterval
	}
	if opts.AutoSwitchDebounce <= 0 {
		opts.AutoSwitchDebounce = defaultAutoSwitchDebounce
	}
	if opts.IdleTimeout <= 0 {
		opts.IdleTimeout = defaultIdleTimeout
	}
	if opts.PermissionMarkAfter <= 0 {
		opts.PermissionMarkAfter = defaultPermissionMarkAfter
	}
	if opts.PermissionAlertAfter <= 0 {
		opts.PermissionAlertAfter = DefaultPermissionAlertAfter
	}
	if opts.SubagentArchiveAfter <= 0 {
		opts.SubagentArchiveAfter = defaultSubagentArchiveAfter
	}
	if opts.SubagentAlertMinDur <= 0 {
		opts.SubagentAlertMinDur = DefaultSubagentAlertMinDuration
	}
	if opts.ErrorCooldown <= 0 {
		opts.ErrorCooldown = DefaultErrorCooldown
	}

	cfg := opts.InitialConfig
	cfg.Normalize()

	eval := NewAlertEvaluator()
	eval.errorCooldown = opts.ErrorCooldown
	eval.permissionAlertAfter = opts.PermissionAlertAfter
	eval.subagentAlertMinDur = opts.SubagentAlertMinDur

	return &Hub{
		opts:              opts,
		clock:             opts.Clock,
		eventsCh:          make(chan domain.SessionEvent, 512),
		cmdCh:             make(chan hubCommand, 64),
		alerts:            eval,
		onSnapshot:             opts.OnSnapshot,
		alertsOut:              opts.AlertsOut,
		onSessionUnhidden:      opts.OnSessionUnhidden,
		onActiveProjectChanged: opts.OnActiveProjectChanged,
		cfg:                    cfg,
		mockAliases:       make(map[string]string),
		mockHidden:        make(map[string]config.HiddenSessionRecord),
		sessions:          make(map[string]*sessionRecord),
		nativeQuotas:      make(map[string]domain.QuotaItemView),
	}
}

// Events 返回供各数据源适配器写入统一领域事件的只写 channel
func (h *Hub) Events() chan<- domain.SessionEvent {
	return h.eventsCh
}

// Run 启动单所有权事件聚合循环与 100ms 节流推送定时器，直至 ctx 取消退出
func (h *Hub) Run(ctx context.Context) {
	throttleTicker := time.NewTicker(h.opts.ThrottleInterval)
	defer throttleTicker.Stop()

	stateTicker := time.NewTicker(h.opts.TickInterval)
	defer stateTicker.Stop()

	for {
		select {
		case <-ctx.Done():
			return

		case ev := <-h.eventsCh:
			h.handleEvent(ev)

		case cmd := <-h.cmdCh:
			// 执行命令前先排空已入队的领域事件，保证因果一致性
			h.drainEvents()
			h.handleCommand(cmd)

		case <-stateTicker.C:
			h.drainEvents()
			h.evaluateTimers(h.clock())

		case <-throttleTicker.C:
			if h.dirty {
				h.dirty = false
				h.emitSnapshot()
			}
		}
	}
}

func (h *Hub) drainEvents() {
	for {
		select {
		case ev := <-h.eventsCh:
			h.handleEvent(ev)
		default:
			return
		}
	}
}

// GetSnapshot 通过 channel 同步向单写者请求当前不可变视图快照
func (h *Hub) GetSnapshot(ctx context.Context) domain.AppSnapshot {
	reply := make(chan domain.AppSnapshot, 1)
	cmd := hubCommand{kind: cmdGetSnapshot, replySnapshot: reply}
	select {
	case h.cmdCh <- cmd:
	case <-ctx.Done():
		return domain.AppSnapshot{}
	}
	select {
	case snap := <-reply:
		return snap
	case <-ctx.Done():
		return domain.AppSnapshot{}
	}
}

// SelectSession 手动切换聚焦会话并自动进入 Pin 锁定
func (h *Hub) SelectSession(ctx context.Context, sessionID string) {
	h.sendSync(ctx, hubCommand{kind: cmdSelectSession, sessionID: sessionID})
}

// TogglePin 切换自动跟随 / Pin 锁定状态并返回新状态
func (h *Hub) TogglePin(ctx context.Context) bool {
	reply := make(chan bool, 1)
	cmd := hubCommand{kind: cmdTogglePin, replyBool: reply}
	select {
	case h.cmdCh <- cmd:
	case <-ctx.Done():
		return false
	}
	select {
	case v := <-reply:
		return v
	case <-ctx.Done():
		return false
	}
}

// DismissSubagentError 确认忽略报错子 Agent，使其离开主列表
func (h *Hub) DismissSubagentError(ctx context.Context, sessionID, subagentID string) {
	h.sendSync(ctx, hubCommand{kind: cmdDismissSubagentError, sessionID: sessionID, subagentID: subagentID})
}

// SetSessionWindowOverride 为指定会话设置临时上下文窗口覆盖（0 表示恢复默认）
func (h *Hub) SetSessionWindowOverride(ctx context.Context, sessionID string, tokens int) {
	h.sendSync(ctx, hubCommand{kind: cmdSetSessionWindowOverride, sessionID: sessionID, windowOverride: tokens})
}

// UpdateConfig 将最新用户偏好同步到 Hub 并立即标记重推快照
func (h *Hub) UpdateConfig(ctx context.Context, cfg config.Config) {
	h.sendSync(ctx, hubCommand{kind: cmdUpdateConfig, cfg: cfg.Clone()})
}

// SetMockActive 标记当前是否处于 Mock 回放状态
func (h *Hub) SetMockActive(ctx context.Context, active bool) {
	h.sendSync(ctx, hubCommand{kind: cmdSetMockActive, mockActive: active})
}

// ClearSourceSessions 移除指定来源（如 "mock"）的会话数据
func (h *Hub) ClearSourceSessions(ctx context.Context, source string) {
	h.sendSync(ctx, hubCommand{kind: cmdClearSourceSessions, source: source})
}

// SetWideMode 同步当前单窗体宽查询视图展开状态
func (h *Hub) SetWideMode(ctx context.Context, wide bool) {
	h.sendSync(ctx, hubCommand{kind: cmdSetWideMode, wideMode: wide})
}

// SetExternalQuotas 由后台只读额度轮询器写入 HTTP / 本地预算额度结果，并在 Hub 单写者内触发告警评估
func (h *Hub) SetExternalQuotas(ctx context.Context, items []domain.QuotaItemView) {
	copied := make([]domain.QuotaItemView, len(items))
	copy(copied, items)
	h.sendSync(ctx, hubCommand{kind: cmdSetExternalQuotas, externalQuotas: copied})
}

// GetAllSessionRequests 返回当前内存中所有会话的请求明细副本（供当前会话查询与本地预算核算复用）
func (h *Hub) GetAllSessionRequests(ctx context.Context, sessionID string) []domain.RequestMetricView {
	reply := make(chan []domain.RequestMetricView, 1)
	cmd := hubCommand{kind: cmdGetAllRequests, sessionID: sessionID, replyRequests: reply}
	select {
	case h.cmdCh <- cmd:
	case <-ctx.Done():
		return nil
	}
	select {
	case items := <-reply:
		return items
	case <-ctx.Done():
		return nil
	}
}

// TickNow 立即触发一次定时规则评估（供单元测试与确定性推进使用）
func (h *Hub) TickNow(ctx context.Context) {
	h.sendSync(ctx, hubCommand{kind: cmdTickNow})
}

// GetSessionInfo 经 channel 查询指定会话的来源与当前展示名（不直接读写内部 map）
func (h *Hub) GetSessionInfo(ctx context.Context, sessionID string) (source, displayName string, exists bool) {
	reply := make(chan sessionInfoReply, 1)
	cmd := hubCommand{kind: cmdGetSessionInfo, sessionID: sessionID, replySessionInfo: reply}
	select {
	case h.cmdCh <- cmd:
	case <-ctx.Done():
		return "", "", false
	}
	select {
	case res := <-reply:
		return res.source, res.displayName, res.exists
	case <-ctx.Done():
		return "", "", false
	}
}

// SetMockSessionAlias 仅在 Hub 内存写入或清除 Mock 会话的自定义名称（绝不落盘 config.json）
func (h *Hub) SetMockSessionAlias(ctx context.Context, sessionID, alias string) {
	h.sendSync(ctx, hubCommand{kind: cmdSetMockAlias, sessionID: sessionID, alias: alias})
}

// HideSession 从实时观测列表隐藏指定会话（Mock 记内存，真实会话同步写入配置并重置告警状态）
func (h *Hub) HideSession(ctx context.Context, sessionID string, rec config.HiddenSessionRecord, isMock bool) {
	h.sendSync(ctx, hubCommand{kind: cmdHideSession, sessionID: sessionID, hiddenRec: rec, isMock: isMock})
}

// RestoreHiddenSession 恢复单条已隐藏会话至实时观测列表
func (h *Hub) RestoreHiddenSession(ctx context.Context, sessionID string) {
	h.sendSync(ctx, hubCommand{kind: cmdRestoreHiddenSession, sessionID: sessionID})
}

// RestoreAllHiddenSessions 一键恢复全部已隐藏会话至实时观测列表
func (h *Hub) RestoreAllHiddenSessions(ctx context.Context) {
	h.sendSync(ctx, hubCommand{kind: cmdRestoreAllHidden})
}

// SetDiscoverySummary 更新本机静默自动探测摘要并同步推送至前端快照
func (h *Hub) SetDiscoverySummary(ctx context.Context, summary domain.DiscoverySummary) {
	h.sendSync(ctx, hubCommand{kind: cmdSetDiscoverySummary, discoverySummary: summary})
}

// SetRules 更新本地通用 Agent 规则文件只读探测结果并同步推送至前端快照
func (h *Hub) SetRules(ctx context.Context, view domain.AgentRulesView) {
	cloned := cloneAgentRulesView(&view)
	h.sendSync(ctx, hubCommand{kind: cmdSetRules, rules: cloned})
}

// ActiveProjectPath 经 channel 获取当前聚焦会话的真实未脱敏项目目录（用于本地只读规则探测）
func (h *Hub) ActiveProjectPath(ctx context.Context) string {
	reply := make(chan string, 1)
	select {
	case h.cmdCh <- hubCommand{kind: cmdActiveProjectPath, replyPath: reply}:
	case <-ctx.Done():
		return ""
	}
	select {
	case p := <-reply:
		return p
	case <-ctx.Done():
		return ""
	}
}

func (h *Hub) sendSync(ctx context.Context, cmd hubCommand) {
	done := make(chan struct{}, 1)
	cmd.replyDone = done
	select {
	case h.cmdCh <- cmd:
	case <-ctx.Done():
		return
	}
	select {
	case <-done:
	case <-ctx.Done():
	}
}

func (h *Hub) handleCommand(cmd hubCommand) {
	switch cmd.kind {
	case cmdGetSnapshot:
		cmd.replySnapshot <- h.buildSnapshot(h.clock())

	case cmdSessionPath:
		var path string
		if sess := h.sessions[cmd.sessionID]; sess != nil && !h.isSessionHidden(cmd.sessionID) {
			switch cmd.target {
			case "log":
				path = sess.logPath
			case "project":
				path = sess.projectPath
			}
		}
		cmd.replyPath <- path
	case cmdSelectSession, cmdProtocolSession:
		h.pendingSessionID = ""
		if cmd.kind == cmdProtocolSession && h.sessions[cmd.sessionID] == nil {
			h.pendingSessionID = cmd.sessionID
			h.pendingUntil = h.clock().Add(30 * time.Second)
		}
		if sess, ok := h.sessions[cmd.sessionID]; ok && !h.isSessionHidden(cmd.sessionID) {
			h.activeSessionID = cmd.sessionID
			h.pinned = true
			h.lastSwitchAt = h.clock()
			if sess != nil {
				sess.hasUnreadError = false
			}
			h.dirty = true
			h.emitSnapshot()
		}
		close(cmd.replyDone)

	case cmdTogglePin:
		h.pinned = !h.pinned
		h.dirty = true
		h.emitSnapshot()
		cmd.replyBool <- h.pinned

	case cmdDismissSubagentError:
		if sess, ok := h.sessions[cmd.sessionID]; ok {
			if sa, exists := sess.subagents[cmd.subagentID]; exists {
				sa.dismissed = true
				sa.archived = true
				h.dirty = true
				h.emitSnapshot()
			}
		}
		close(cmd.replyDone)

	case cmdSetSessionWindowOverride:
		if sess, ok := h.sessions[cmd.sessionID]; ok {
			if cmd.windowOverride < 0 {
				cmd.windowOverride = 0
			}
			sess.windowOverride = cmd.windowOverride
			h.dirty = true
			h.emitSnapshot()
		}
		close(cmd.replyDone)

	case cmdUpdateConfig:
		if h.cfg.QuotaRevision != cmd.cfg.QuotaRevision {
			for _, old := range h.externalQuotas {
				for _, prev := range h.cfg.QuotaRules {
					if old.ID == prev.ID && !slices.Contains(cmd.cfg.QuotaRules, prev) {
						h.alerts.ResetQuota(old.ID)
					}
				}
			}
			h.externalQuotas = nil
		}
		prevHidden := h.cfg.HiddenSessions
		h.cfg = cmd.cfg.Clone()
		h.cfg.Normalize()
		for sid := range h.cfg.HiddenSessions {
			if _, wasHidden := prevHidden[sid]; !wasHidden {
				h.alerts.ResetSession(sid)
			}
		}
		if h.activeSessionID != "" && h.isSessionHidden(h.activeSessionID) {
			h.pinned = false
			h.activeSessionID = h.pickMostRecentVisibleSessionID()
		}
		h.dirty = true
		h.emitSnapshot()
		close(cmd.replyDone)

	case cmdSetMockActive:
		h.mockActive = cmd.mockActive
		h.dirty = true
		h.emitSnapshot()
		close(cmd.replyDone)

	case cmdClearSourceSessions:
		for id, sess := range h.sessions {
			if sess.source == cmd.source {
				delete(h.sessions, id)
				h.alerts.ResetSession(id)
			}
		}
		if cmd.source == "mock" {
			h.mockAliases = make(map[string]string)
			h.mockHidden = make(map[string]config.HiddenSessionRecord)
		}
		for qid, q := range h.nativeQuotas {
			if q.Scope == cmd.source {
				delete(h.nativeQuotas, qid)
				h.alerts.ResetQuota(qid)
			}
		}
		if _, ok := h.sessions[h.activeSessionID]; !ok || h.isSessionHidden(h.activeSessionID) {
			h.activeSessionID = h.pickMostRecentVisibleSessionID()
			h.pinned = false
		}
		h.dirty = true
		h.emitSnapshot()
		close(cmd.replyDone)

	case cmdSetWideMode:
		h.wideMode = cmd.wideMode
		h.dirty = true
		h.emitSnapshot()
		close(cmd.replyDone)

	case cmdSetExternalQuotas:
		if len(cmd.externalQuotas) > 0 && cmd.externalQuotas[0].Revision != h.cfg.QuotaRevision {
			close(cmd.replyDone)
			return
		}
		h.externalQuotas = cmd.externalQuotas
		now := h.clock()
		for _, q := range h.externalQuotas {
			if alert := h.alerts.EvaluateQuota(q, "", now); alert != nil {
				h.sendAlert(*alert)
			}
		}
		h.dirty = true
		h.emitSnapshot()
		close(cmd.replyDone)

	case cmdGetAllRequests:
		cmd.replyRequests <- h.collectRequests(cmd.sessionID)

	case cmdTickNow:
		h.evaluateTimers(h.clock())
		close(cmd.replyDone)

	case cmdGetSessionInfo:
		if sess, ok := h.sessions[cmd.sessionID]; ok {
			disp, _, _ := h.resolveSessionName(sess)
			cmd.replySessionInfo <- sessionInfoReply{
				source:      sess.source,
				displayName: disp,
				exists:      true,
			}
		} else {
			cmd.replySessionInfo <- sessionInfoReply{}
		}

	case cmdSetMockAlias:
		sid := strings.TrimSpace(cmd.sessionID)
		if sid != "" {
			norm := config.NormalizeSessionAlias(cmd.alias)
			if norm == "" {
				delete(h.mockAliases, sid)
			} else {
				h.mockAliases[sid] = norm
			}
			h.dirty = true
			h.emitSnapshot()
		}
		close(cmd.replyDone)

	case cmdHideSession:
		sid := strings.TrimSpace(cmd.sessionID)
		if sid != "" {
			rec := cmd.hiddenRec
			if rec.HiddenAtMs <= 0 {
				rec.HiddenAtMs = h.clock().UnixMilli()
			}
			if sess, ok := h.sessions[sid]; ok {
				if rec.Name == "" {
					rec.Name, _, _ = h.resolveSessionName(sess)
				}
				if rec.Source == "" {
					rec.Source = sess.source
				}
			}
			if cmd.isMock || rec.Source == "mock" {
				h.mockHidden[sid] = rec
			} else {
				if h.cfg.HiddenSessions == nil {
					h.cfg.HiddenSessions = make(map[string]config.HiddenSessionRecord)
				}
				h.cfg.HiddenSessions[sid] = rec
			}
			h.alerts.ResetSession(sid)
			if h.activeSessionID == sid {
				h.pinned = false
				h.activeSessionID = h.pickMostRecentVisibleSessionID()
			}
			h.dirty = true
			h.emitSnapshot()
		}
		close(cmd.replyDone)

	case cmdRestoreHiddenSession:
		sid := strings.TrimSpace(cmd.sessionID)
		if sid != "" {
			delete(h.mockHidden, sid)
			delete(h.cfg.HiddenSessions, sid)
			if h.activeSessionID == "" {
				h.activeSessionID = h.pickMostRecentVisibleSessionID()
			}
			h.dirty = true
			h.emitSnapshot()
		}
		close(cmd.replyDone)

	case cmdRestoreAllHidden:
		h.mockHidden = make(map[string]config.HiddenSessionRecord)
		h.cfg.HiddenSessions = make(map[string]config.HiddenSessionRecord)
		if h.activeSessionID == "" {
			h.activeSessionID = h.pickMostRecentVisibleSessionID()
		}
		h.dirty = true
		h.emitSnapshot()
		close(cmd.replyDone)

	case cmdSetDiscoverySummary:
		h.discoverySummary = cmd.discoverySummary
		h.dirty = true
		h.emitSnapshot()
		close(cmd.replyDone)

	case cmdSetRules:
		h.rules = cloneAgentRulesView(cmd.rules)
		h.dirty = true
		h.emitSnapshot()
		close(cmd.replyDone)

	case cmdActiveProjectPath:
		var path string
		if sess := h.sessions[h.activeSessionID]; sess != nil && !h.isSessionHidden(sess.id) {
			path = sess.projectPath
		}
		cmd.replyPath <- path
	}
}

func (h *Hub) handleEvent(ev domain.SessionEvent) {
	if ev.SessionID == "" {
		return
	}
	now := h.clock()
	ts := ev.Timestamp
	if ts.IsZero() {
		ts = now
	}

	// 续聊自动重现护栏：仅内容类实时事件且时间戳严格晚于 HiddenAtMs 才解除隐藏；历史回放与 EventSessionMeta 绝不复活
	if rec, hidden, isMock := h.getHiddenRecord(ev.SessionID); hidden {
		if isContentResurfaceEvent(ev.Type) && ts.UnixMilli() > rec.HiddenAtMs {
			if isMock {
				delete(h.mockHidden, ev.SessionID)
			} else {
				delete(h.cfg.HiddenSessions, ev.SessionID)
				if h.onSessionUnhidden != nil {
					h.onSessionUnhidden(ev.SessionID)
				}
			}
		}
	}

	sess := h.getOrCreateSession(ev.SessionID, ev.Source, ts)
	if ts.After(sess.updatedAt) {
		sess.updatedAt = ts
	}

	switch ev.Type {
	case domain.EventSessionMeta:
		h.applySessionMeta(sess, ev.Meta, ts)

	case domain.EventTokenUsage:
		h.applyTokenUsage(sess, ev, ts, now)

	case domain.EventCostState:
		h.applyCostState(sess, ev.CostState)

	case domain.EventToolCall:
		h.applyToolCall(sess, ev, ts)

	case domain.EventToolResult:
		h.applyToolResult(sess, ev, ts, now)

	case domain.EventSubagentSpawn, domain.EventSubagentUpdate:
		h.applySubagentEvent(sess, ev, ts, now)

	case domain.EventCompact:
		h.applyCompact(sess, ev, ts)

	case domain.EventError:
		h.applyError(sess, ev, ts, now)

	case domain.EventUserPrompt:
		h.applyUserPrompt(sess, ev, ts)

	case domain.EventRequestMetric:
		h.applyRequestMetric(sess, ev, ts)

	case domain.EventQuotaUpdate:
		// 真实会话日志缺少可信的端点与账号绑定，不作为订阅额度或告警依据。
		if ev.Source == "mock" {
			h.applyQuotaUpdate(ev, ts, now)
		}
	}

	// 自动跟随策略：仅对可见会话生效，未 Pin 时按 3 秒防抖切换至最近活跃会话
	if !h.isSessionHidden(sess.id) {
		if h.pendingSessionID == sess.id && now.Before(h.pendingUntil) {
			h.pendingSessionID = ""
			h.activeSessionID = sess.id
			h.pinned = true
			h.lastSwitchAt = now
			sess.hasUnreadError = false
		} else {
			h.maybeAutoFollow(sess.id, now)
		}
	}
	h.dirty = true
}

func (h *Hub) getOrCreateSession(id, source string, ts time.Time) *sessionRecord {
	sess, ok := h.sessions[id]
	if ok {
		if sess.source == "" && source != "" {
			sess.source = source
		}
		return sess
	}
	name := id
	if len(name) > 12 {
		name = name[:12]
	}
	sess = &sessionRecord{
		id:               id,
		source:           source,
		name:             name,
		startedAt:        ts,
		updatedAt:        ts,
		messageUsageByID: make(map[string]tokenBucket),
		requestsByID:     make(map[string]*requestMetricRecord),
		subagents:        make(map[string]*subagentRecord),
		pendingTools:     make(map[string]*pendingTool),
	}
	h.sessions[id] = sess
	return sess
}

func (h *Hub) applySessionMeta(sess *sessionRecord, meta *domain.SessionMetaPayload, ts time.Time) {
	if meta == nil {
		return
	}
	if meta.ProjectPath != "" {
		sess.projectPath = meta.ProjectPath
		if meta.ProjectName == "" {
			if base := baseDirName(meta.ProjectPath); base != "" {
				sess.projectName = base
			}
		}
	}
	if meta.ProjectName != "" {
		// 优先保留真实目录名，避免用编码后的目录名（如 E--item-Sidexis）覆盖真实 cwd 目录名
		if sess.projectName == "" || meta.ProjectPath != "" {
			sess.projectName = meta.ProjectName
		}
	}

	// 会话命名优先级：显式名称（sessions/<pid>.json 的 name / custom-title / Mock 名称） > 首条或最新人类提示语 > 项目目录兜底
	if meta.ExplicitName && strings.TrimSpace(meta.Name) != "" {
		sess.name = strings.TrimSpace(meta.Name)
		sess.hasExplicitName = true
	} else if !sess.hasExplicitName && meta.PID > 0 && strings.TrimSpace(meta.Name) != "" && strings.TrimSpace(meta.Name) != sess.projectName {
		sess.name = strings.TrimSpace(meta.Name)
		sess.hasExplicitName = true
	} else if !sess.hasExplicitName && strings.TrimSpace(meta.LastPrompt) != "" {
		if title := summarizeSessionTitle(meta.LastPrompt); title != "" {
			sess.name = title
			sess.hasPromptName = true
		}
	} else if !sess.hasExplicitName && !sess.hasPromptName && strings.TrimSpace(meta.Name) != "" {
		isRawIDFallback := sess.name == "" || sess.name == sess.id || strings.HasPrefix(sess.id, sess.name)
		// 对非 claude 来源（如 mock 适配器）或尚未命名的会话，允许写入初始可读名称
		if isRawIDFallback || sess.source == "mock" {
			sess.name = strings.TrimSpace(meta.Name)
			if sess.source == "mock" {
				sess.hasExplicitName = true
			}
		}
	}

	if meta.LogPath != "" {
		sess.logPath = meta.LogPath
	}
	if meta.Model != "" {
		sess.model = meta.Model
	}
	if !meta.StartedAt.IsZero() && (sess.startedAt.IsZero() || meta.StartedAt.Before(sess.startedAt)) {
		sess.startedAt = meta.StartedAt
	}
	if ts.After(sess.updatedAt) {
		sess.updatedAt = ts
	}
}

func (h *Hub) applyTokenUsage(sess *sessionRecord, ev domain.SessionEvent, ts, now time.Time) {
	u := ev.TokenUsage
	if u == nil {
		return
	}
	if u.Model != "" && ev.SubagentID == "" {
		// 若已有带窗口标签的同族模型名（如 [1m]），避免被无标签短名覆盖导致丢失标签
		if sess.model == "" || domain.ParseModelWindowTag(u.Model) > 0 || domain.ParseModelWindowTag(sess.model) == 0 {
			sess.model = u.Model
		}
	}
	if u.NativeContextWindow > 0 && ev.SubagentID == "" {
		sess.nativeContextWindow = u.NativeContextWindow
	}
	if u.ContextWindowOverride > 0 && ev.SubagentID == "" {
		sess.windowOverride = u.ContextWindowOverride
	}

	// 按去重后的 message.id 累计总用量（避免流式多次推送同消息重复计费）
	if u.MessageID != "" {
		prev := sess.messageUsageByID[u.MessageID]
		sess.messageUsageByID[u.MessageID] = tokenBucket{
			input:       maxInt64(prev.input, u.InputTokens),
			cacheCreate: maxInt64(prev.cacheCreate, u.CacheCreationTokens),
			cacheRead:   maxInt64(prev.cacheRead, u.CacheReadTokens),
			output:      maxInt64(prev.output, u.OutputTokens),
		}
	}

	// 主会话上下文水位仅取主链最新一次有效 usage，避免子 Agent 侧链干扰主水位
	if ev.SubagentID == "" {
		sess.currentInput = u.InputTokens
		sess.currentCacheCreate = u.CacheCreationTokens
		sess.currentCacheRead = u.CacheReadTokens
		sess.currentOutput = u.OutputTokens

		spec := domain.ResolveModelSpecWithNative(sess.model, sess.nativeContextWindow, h.cfg.ModelWindowOverrides, sess.windowOverride)
		curTokens := domain.CalculateContextTokens(sess.currentInput, sess.currentCacheCreate, sess.currentCacheRead, sess.currentOutput)
		ratio := float64(curTokens) / float64(spec.ContextWindow)
		if !h.isSessionHidden(sess.id) {
			dispName, _, _ := h.resolveSessionName(sess)
			if alert := h.alerts.EvaluateRedline(sess.id, dispName, ratio, h.cfg.RedThreshold, now); alert != nil {
				h.sendAlert(*alert)
			}
		}
	}
}

func (h *Hub) applyCostState(sess *sessionRecord, cs *domain.CostStatePayload) {
	if cs == nil {
		return
	}
	sess.hasNativeCost = true
	sess.nativeCostUSD = cs.TotalCostUSD
	sess.nativeUnknownCost = cs.HasUnknownModelCost
	if cs.Model != "" && (sess.model == "" || domain.ParseModelWindowTag(cs.Model) > 0) {
		sess.model = cs.Model
	}
	if cs.ContextWindow > 0 {
		sess.nativeContextWindow = cs.ContextWindow
	}
	if cs.InputTokens > 0 {
		sess.nativeTotalInput = cs.InputTokens
	}
	if cs.OutputTokens > 0 {
		sess.nativeTotalOutput = cs.OutputTokens
	}
	if cs.CacheCreationTokens > 0 {
		sess.nativeTotalCC = cs.CacheCreationTokens
	}
	if cs.CacheReadTokens > 0 {
		sess.nativeTotalCR = cs.CacheReadTokens
	}
}

func (h *Hub) applyToolCall(sess *sessionRecord, ev domain.SessionEvent, ts time.Time) {
	tc := ev.ToolCall
	if tc == nil {
		return
	}
	if tc.ToolUseID != "" {
		sess.pendingTools[tc.ToolUseID] = &pendingTool{
			toolUseID:          tc.ToolUseID,
			toolName:           tc.ToolName,
			summary:            tc.Summary,
			subagentID:         ev.SubagentID,
			startedAt:          ts,
			isSubagentLauncher: tc.IsSubagentLauncher,
		}
	}

	subName := h.subagentName(sess, ev.SubagentID)
	h.appendLog(sess, domain.LogEntry{
		ID:           h.nextLogID(sess, ev.ID),
		Kind:         "tool_call",
		TimestampMs:  ts.UnixMilli(),
		SubagentID:   ev.SubagentID,
		SubagentName: subName,
		Title:        tc.ToolName,
		Summary:      tc.Summary,
		Detail:       tc.RawInput,
		RawPayload:   tc.RawInput,
		ToolUseID:    tc.ToolUseID,
		ToolName:     tc.ToolName,
	})
}

func (h *Hub) applyToolResult(sess *sessionRecord, ev domain.SessionEvent, ts, now time.Time) {
	tr := ev.ToolResult
	if tr == nil {
		return
	}

	toolName := tr.ToolName
	if pt, ok := sess.pendingTools[tr.ToolUseID]; ok {
		if toolName == "" {
			toolName = pt.toolName
		}
		// 若该工具曾将对应子 Agent 启发式标为待审批，返回结果后恢复为运行中
		if pt.markedWaiting && pt.subagentID != "" {
			if sa, exists := sess.subagents[pt.subagentID]; exists && sa.status == domain.SubagentWaitingPermission {
				sa.status = domain.SubagentRunning
				sa.updatedAt = ts
			}
		}
		delete(sess.pendingTools, tr.ToolUseID)
	}
	if toolName == "" {
		toolName = "Tool"
	}

	subName := h.subagentName(sess, ev.SubagentID)
	h.appendLog(sess, domain.LogEntry{
		ID:           h.nextLogID(sess, ev.ID),
		Kind:         "tool_result",
		TimestampMs:  ts.UnixMilli(),
		SubagentID:   ev.SubagentID,
		SubagentName: subName,
		Title:        toolName + " 结果",
		Summary:      tr.Summary,
		Detail:       tr.RawOutput,
		RawPayload:   tr.RawOutput,
		ToolUseID:    tr.ToolUseID,
		ToolName:     toolName,
		IsError:      tr.IsError,
	})

	if tr.IsError {
		sess.errorCount++
		if !h.isSessionHidden(sess.id) {
			if sess.id != h.activeSessionID {
				sess.hasUnreadError = true
			}
			dispName, _, _ := h.resolveSessionName(sess)
			if alert := h.alerts.EvaluateError(sess.id, dispName, fmt.Sprintf("%s: %s", toolName, tr.Summary), now); alert != nil {
				h.sendAlert(*alert)
			}
		}
	}
}

func (h *Hub) applySubagentEvent(sess *sessionRecord, ev domain.SessionEvent, ts, now time.Time) {
	p := ev.Subagent
	if p == nil || p.ID == "" {
		return
	}

	sa, exists := sess.subagents[p.ID]
	prevStatus := domain.SubagentStatus("")
	if !exists {
		sess.nextSubOrder++
		startedAt := p.StartedAt
		if startedAt.IsZero() {
			startedAt = ts
		}
		depth := p.SpawnDepth
		if depth <= 0 {
			depth = 1
		}
		sa = &subagentRecord{
			id:         p.ID,
			parentID:   p.ParentID,
			toolUseID:  p.ToolUseID,
			name:       p.Name,
			agentType:  p.AgentType,
			model:      p.Model,
			spawnDepth: depth,
			isAsync:    p.IsAsync,
			status:     domain.SubagentRunning,
			startedAt:  startedAt,
			updatedAt:  ts,
			order:      sess.nextSubOrder,
		}
		sess.subagents[p.ID] = sa
	} else {
		prevStatus = sa.status
	}

	if p.ParentID != "" {
		sa.parentID = p.ParentID
	}
	if p.ToolUseID != "" {
		sa.toolUseID = p.ToolUseID
	}
	if p.Name != "" {
		sa.name = p.Name
	}
	if p.AgentType != "" {
		sa.agentType = p.AgentType
	}
	if p.Model != "" {
		sa.model = p.Model
	}
	if p.ActionSummary != "" {
		sa.actionSummary = p.ActionSummary
	} else if p.Description != "" && sa.actionSummary == "" {
		sa.actionSummary = p.Description
	}
	if p.SpawnDepth > 0 {
		sa.spawnDepth = p.SpawnDepth
	}
	if p.IsAsync {
		sa.isAsync = true
	}
	if p.Status != "" {
		sa.status = p.Status
	}
	if ts.After(sa.updatedAt) {
		sa.updatedAt = ts
	}

	if sa.status == domain.SubagentCompleted || sa.status == domain.SubagentError || sa.status == domain.SubagentInterrupted {
		if !p.FinishedAt.IsZero() {
			sa.finishedAt = p.FinishedAt
		} else if sa.finishedAt.IsZero() {
			sa.finishedAt = ts
		}
	}

	// 记录关键子 Agent 生命周期变化节点
	if !exists || prevStatus != sa.status {
		title := fmt.Sprintf("子 Agent %s", sa.name)
		if sa.name == "" {
			title = "子 Agent " + sa.id
		}
		summary := fmt.Sprintf("状态切换为 %s", sa.status)
		if sa.actionSummary != "" {
			summary = fmt.Sprintf("[%s] %s", sa.status, sa.actionSummary)
		}
		h.appendLog(sess, domain.LogEntry{
			ID:           h.nextLogID(sess, ev.ID),
			Kind:         "subagent",
			TimestampMs:  ts.UnixMilli(),
			SubagentID:   sa.id,
			SubagentName: sa.name,
			Title:        title,
			Summary:      summary,
			Detail:       sa.actionSummary,
			RawPayload:   sa.actionSummary,
			IsError:      sa.status == domain.SubagentError,
		})
	}

	// 异步子 Agent 完成超过 30 秒时触发完成通知
	if sa.status == domain.SubagentCompleted && !sa.doneAlerted && !h.isSessionHidden(sess.id) {
		dur := sa.finishedAt.Sub(sa.startedAt)
		dispName, _, _ := h.resolveSessionName(sess)
		if alert := h.alerts.EvaluateSubagentCompleted(sess.id, dispName, sa.name, sa.isAsync, dur, now); alert != nil {
			sa.doneAlerted = true
			h.sendAlert(*alert)
		}
	}

	// 子 Agent 报错时触发冷却聚合告警
	if sa.status == domain.SubagentError && prevStatus != domain.SubagentError {
		sess.errorCount++
		if !h.isSessionHidden(sess.id) {
			if sess.id != h.activeSessionID {
				sess.hasUnreadError = true
			}
			dispName, _, _ := h.resolveSessionName(sess)
			if alert := h.alerts.EvaluateError(sess.id, dispName, fmt.Sprintf("子 Agent「%s」报错：%s", sa.name, sa.actionSummary), now); alert != nil {
				h.sendAlert(*alert)
			}
		}
	}
}

func (h *Hub) applyCompact(sess *sessionRecord, ev domain.SessionEvent, ts time.Time) {
	sess.compactCount++
	h.alerts.OnCompact(sess.id)

	// 若压缩事件携带压缩后实时 Token 数，立即回落当前上下文水位，无需等待下一次模型回复
	if ev.Compact != nil && ev.Compact.PostTokens > 0 && ev.SubagentID == "" {
		sess.currentInput = ev.Compact.PostTokens
		sess.currentCacheCreate = 0
		sess.currentCacheRead = 0
		sess.currentOutput = 0
	}

	summary := "已执行上下文压缩"
	if ev.Compact != nil && ev.Compact.Summary != "" {
		summary = ev.Compact.Summary
	}
	h.appendLog(sess, domain.LogEntry{
		ID:          h.nextLogID(sess, ev.ID),
		Kind:        "compact",
		TimestampMs: ts.UnixMilli(),
		SubagentID:  ev.SubagentID,
		Title:       "上下文压缩分割线",
		Summary:     summary,
		Detail:      summary,
		RawPayload:  summary,
	})
}

func (h *Hub) applyError(sess *sessionRecord, ev domain.SessionEvent, ts, now time.Time) {
	if ev.Error == nil {
		return
	}
	sess.errorCount++
	if sess.id != h.activeSessionID {
		sess.hasUnreadError = true
	}

	title := "运行异常"
	if ev.Error.RetryAttempt > 0 {
		title = fmt.Sprintf("API 重试 (%d/%d)", ev.Error.RetryAttempt, ev.Error.MaxRetries)
	}
	h.appendLog(sess, domain.LogEntry{
		ID:           h.nextLogID(sess, ev.ID),
		Kind:         "error",
		TimestampMs:  ts.UnixMilli(),
		SubagentID:   ev.SubagentID,
		SubagentName: h.subagentName(sess, ev.SubagentID),
		Title:        title,
		Summary:      ev.Error.Message,
		Detail:       ev.Error.Detail,
		RawPayload:   ev.Error.Detail,
		IsError:      true,
	})

	if !h.isSessionHidden(sess.id) {
		dispName, _, _ := h.resolveSessionName(sess)
		if alert := h.alerts.EvaluateError(sess.id, dispName, ev.Error.Message, now); alert != nil {
			h.sendAlert(*alert)
		}
	}
}

func (h *Hub) applyUserPrompt(sess *sessionRecord, ev domain.SessionEvent, ts time.Time) {
	if ev.UserPrompt == nil || strings.TrimSpace(ev.UserPrompt.Text) == "" {
		return
	}
	text := strings.TrimSpace(ev.UserPrompt.Text)
	// 若主会话尚未拥有显式标题，用首条有效用户输入提炼可读会话标题，避免同项目多会话全部重名
	if ev.SubagentID == "" && !sess.hasExplicitName && !sess.hasPromptName {
		if title := summarizeSessionTitle(text); title != "" {
			sess.name = title
			sess.hasPromptName = true
		}
	}
	summary := text
	if r := []rune(summary); len(r) > 120 {
		summary = string(r[:120]) + "…"
	}
	h.appendLog(sess, domain.LogEntry{
		ID:          h.nextLogID(sess, ev.ID),
		Kind:        "user_prompt",
		TimestampMs: ts.UnixMilli(),
		SubagentID:  ev.SubagentID,
		Title:       "用户输入",
		Summary:     summary,
		Detail:      text,
		RawPayload:  text,
	})
}

func (h *Hub) applyRequestMetric(sess *sessionRecord, ev domain.SessionEvent, ts time.Time) {
	rm := ev.RequestMetric
	if rm == nil || strings.TrimSpace(rm.RequestID) == "" {
		return
	}
	reqID := strings.TrimSpace(rm.RequestID)
	subID := ev.SubagentID
	isSub := rm.IsSubagent || subID != ""

	// 同步记录模型名（主线程未设置模型时补充，不让子 Agent 污染主会话模型）
	if rm.Model != "" && !isSub && (sess.model == "" || domain.ParseModelWindowTag(rm.Model) > 0 || domain.ParseModelWindowTag(sess.model) == 0) {
		sess.model = rm.Model
	}
	if rm.NativeContextWindow > 0 && !isSub {
		sess.nativeContextWindow = rm.NativeContextWindow
	}

	subName := strings.TrimSpace(rm.SubagentName)
	if subName == "" && subID != "" {
		subName = h.subagentName(sess, subID)
	}

	rec, exists := sess.requestsByID[reqID]
	if !exists {
		rec = &requestMetricRecord{
			id:         reqID,
			subagentID: subID,
			isSubagent: isSub,
			timestamp:  ts,
			status:     "ok",
		}
		sess.requestsByID[reqID] = rec
		sess.requestOrder = append(sess.requestOrder, reqID)
		// 控制单会话请求明细内存上限，避免长时间会话无限增长
		if len(sess.requestOrder) > defaultMaxRequestEntries {
			evictID := sess.requestOrder[0]
			sess.requestOrder = sess.requestOrder[1:]
			delete(sess.requestsByID, evictID)
		}
	}

	if rm.Model != "" {
		rec.model = rm.Model
	}
	if subName != "" {
		rec.subagentName = subName
	}
	if !rm.CompletedAt.IsZero() {
		rec.timestamp = rm.CompletedAt
	} else if !ts.IsZero() {
		rec.timestamp = ts
	}
	if rm.TotalDurationMs > rec.totalDurationMs {
		rec.totalDurationMs = rm.TotalDurationMs
	}
	if rm.TTFTMs > 0 {
		// 精确 TTFT 优先覆盖近似 TTFT
		if rec.ttftMs == 0 || !rm.TTFTApproximate || rec.ttftApproximate {
			rec.ttftMs = rm.TTFTMs
			rec.ttftApproximate = rm.TTFTApproximate
		}
	} else if !exists {
		rec.ttftApproximate = rm.TTFTApproximate
	}
	if rm.ThinkingMs > rec.thinkingMs {
		rec.thinkingMs = rm.ThinkingMs
	}
	if rm.ToolStreamMs > rec.toolStreamMs {
		rec.toolStreamMs = rm.ToolStreamMs
	}
	rec.inputTokens = maxInt64(rec.inputTokens, rm.InputTokens)
	rec.cacheCreationTokens = maxInt64(rec.cacheCreationTokens, rm.CacheCreationTokens)
	rec.cacheReadTokens = maxInt64(rec.cacheReadTokens, rm.CacheReadTokens)
	rec.outputTokens = maxInt64(rec.outputTokens, rm.OutputTokens)
	if rm.Status != "" {
		rec.status = rm.Status
	}
	if rm.ErrorSummary != "" {
		rec.errorSummary = rm.ErrorSummary
	}
}

func (h *Hub) applyQuotaUpdate(ev domain.SessionEvent, ts, now time.Time) {
	q := ev.QuotaUpdate
	if q == nil || strings.TrimSpace(q.ID) == "" {
		return
	}
	warnT := q.WarnThreshold
	if warnT <= 0 {
		warnT = 0.80
	}
	redT := q.RedThreshold
	if redT <= warnT {
		redT = 0.95
	}
	status := q.Status
	if status == "" {
		switch {
		case q.Ratio >= redT:
			status = "critical"
		case q.Ratio >= warnT:
			status = "warn"
		default:
			status = "ok"
		}
	}
	updatedMs := q.UpdatedAtMs
	if updatedMs <= 0 {
		updatedMs = ts.UnixMilli()
	}
	scope := strings.TrimSpace(q.Scope)
	if scope == "" {
		scope = ev.Source
	}
	item := domain.QuotaItemView{
		AccountID:     q.AccountID,
		Account:       q.Account,
		Provider:      q.Provider,
		Source:        "模拟数据",
		Models:        q.Models,
		Shared:        q.Shared,
		ID:            q.ID,
		Name:          q.Name,
		Scope:         scope,
		ProviderKind:  q.ProviderKind,
		Unit:          q.Unit,
		Used:          q.Used,
		Limit:         q.Limit,
		Remaining:     q.Remaining,
		Ratio:         q.Ratio,
		ResetAtMs:     q.ResetAtMs,
		WarnThreshold: warnT,
		RedThreshold:  redT,
		Status:        status,
		ErrorMessage:  q.ErrorMessage,
		UpdatedAtMs:   updatedMs,
	}
	h.nativeQuotas[item.ID] = item
	if alert := h.alerts.EvaluateQuota(item, ev.SessionID, now); alert != nil {
		h.sendAlert(*alert)
	}
}

func (h *Hub) maybeAutoFollow(candidateID string, now time.Time) {
	if h.activeSessionID == "" {
		h.activeSessionID = candidateID
		h.lastSwitchAt = now
		return
	}
	if h.pinned || h.activeSessionID == candidateID {
		return
	}
	// 3 秒防抖：并发多会话写入时不频繁跳屏
	if now.Sub(h.lastSwitchAt) >= h.opts.AutoSwitchDebounce {
		h.activeSessionID = candidateID
		h.lastSwitchAt = now
	}
}

func (h *Hub) evaluateTimers(now time.Time) {
	changed := false
	if !now.Before(h.pendingUntil) {
		h.pendingSessionID = ""
	}
	previous := h.lastInspection
	h.lastInspection = now

	// 1. 冲刷到期的 10 秒报错聚合窗口
	for _, alert := range h.alerts.FlushErrorCooldowns(now) {
		if !h.isSessionHidden(alert.SessionID) {
			h.sendAlert(alert)
			changed = true
		}
	}

	for _, sess := range h.sessions {
		if !h.isSessionHidden(sess.id) {
			if previous.Sub(sess.updatedAt) < h.opts.IdleTimeout && now.Sub(sess.updatedAt) >= h.opts.IdleTimeout {
				changed = true
			}
			if sess.id == h.activeSessionID {
				for _, sub := range sess.subagents {
					if !sub.archived && !sub.dismissed && sub.finishedAt.IsZero() && now.Sub(sub.startedAt)/time.Second != previous.Sub(sub.startedAt)/time.Second {
						changed = true
						break
					}
				}
			}
		}
		// 2. 启发式待审批检测（>8s 标记状态，>15s 推 1 次提醒）
		for _, pt := range sess.pendingTools {
			if pt.isSubagentLauncher {
				continue
			}
			elapsed := now.Sub(pt.startedAt)
			if !pt.markedWaiting && elapsed > h.opts.PermissionMarkAfter {
				pt.markedWaiting = true
				changed = true
				if pt.subagentID != "" {
					if sa, ok := sess.subagents[pt.subagentID]; ok && sa.status == domain.SubagentRunning {
						sa.status = domain.SubagentWaitingPermission
						sa.updatedAt = now
					}
				}
			}
			if !pt.alertedWaiting && elapsed > h.opts.PermissionAlertAfter {
				pt.alertedWaiting = true
				changed = true
				if !h.isSessionHidden(sess.id) {
					dispName, _, _ := h.resolveSessionName(sess)
					h.sendAlert(h.alerts.BuildPermissionAlert(sess.id, dispName, pt.toolName, pt.summary, elapsed, now))
				}
			}
		}

		// 3. completed 状态子 Agent 30 秒后自动归档折叠；error 态永不自动归档
		for _, sa := range sess.subagents {
			if sa.archived || sa.dismissed {
				continue
			}
			if sa.status == domain.SubagentCompleted && !sa.finishedAt.IsZero() && now.Sub(sa.finishedAt) >= h.opts.SubagentArchiveAfter {
				sa.archived = true
				changed = true
			}
		}
	}

	if changed {
		h.dirty = true
	}
}

func (h *Hub) emitSnapshot() {
	if h.onSnapshot == nil {
		return
	}
	h.onSnapshot(h.buildSnapshot(h.clock()))
}

func (h *Hub) buildSnapshot(now time.Time) domain.AppSnapshot {
	if h.activeSessionID != "" && h.isSessionHidden(h.activeSessionID) {
		h.activeSessionID = ""
		h.pinned = false
	}
	if h.activeSessionID == "" && len(h.sessions) > 0 {
		h.activeSessionID = h.pickMostRecentVisibleSessionID()
	}

	summaries := make([]domain.SessionSummary, 0, len(h.sessions))
	for _, sess := range h.sessions {
		if h.isSessionHidden(sess.id) {
			continue
		}
		summaries = append(summaries, h.buildSessionSummary(sess, now))
	}

	// 活跃会话排在上方，超过 5 分钟无事件的 Idle 会话沉底
	sort.Slice(summaries, func(i, j int) bool {
		if summaries[i].Status != summaries[j].Status {
			return summaries[i].Status == "active"
		}
		if summaries[i].UpdatedAtMs != summaries[j].UpdatedAtMs {
			return summaries[i].UpdatedAtMs > summaries[j].UpdatedAtMs
		}
		return summaries[i].ID < summaries[j].ID
	})

	var activeView *domain.SessionView
	curProjectPath := ""
	if sess, ok := h.sessions[h.activeSessionID]; ok && !h.isSessionHidden(sess.id) {
		v := h.buildSessionView(sess, now)
		activeView = &v
		curProjectPath = sess.projectPath
	}
	if curProjectPath != h.lastNotifiedProjectPath {
		h.lastNotifiedProjectPath = curProjectPath
		if h.onActiveProjectChanged != nil {
			h.onActiveProjectChanged(curProjectPath)
		}
	}

	quotas := h.buildQuotaList(now)
	cfgSummary := h.cfg.ToSummary()
	cfgSummary.HiddenSessions = h.mergeHiddenSessionViews()

	snap := domain.AppSnapshot{
		GeneratedAtMs:    now.UnixMilli(),
		ActiveSessionID:  h.activeSessionID,
		Pinned:           h.pinned,
		MockActive:       h.mockActive,
		WideMode:         h.wideMode,
		Sessions:         summaries,
		ActiveSession:    activeView,
		Quotas:           quotas,
		DiscoverySummary: h.discoverySummary,
		Rules:            cloneAgentRulesView(h.rules),
		Config:           cfgSummary,
	}

	// 开启隐私脱敏模式时在快照出口统一执行脱敏，确保渲染与复制全链路脱敏
	if h.cfg.PrivacyMode {
		snap = domain.RedactSnapshot(snap)
	}
	return snap
}

func (h *Hub) buildSessionSummary(sess *sessionRecord, now time.Time) domain.SessionSummary {
	status := "active"
	if now.Sub(sess.updatedAt) >= h.opts.IdleTimeout {
		status = "idle"
	}

	spec := domain.ResolveModelSpecWithNative(sess.model, sess.nativeContextWindow, h.cfg.ModelWindowOverrides, sess.windowOverride)
	curTokens := domain.CalculateContextTokens(sess.currentInput, sess.currentCacheCreate, sess.currentCacheRead, sess.currentOutput)
	ratio := float64(curTokens) / float64(spec.ContextWindow)

	runningSubs := 0
	hasWaiting := false
	hasSubErr := false
	for _, sa := range sess.subagents {
		if sa.dismissed {
			continue
		}
		switch sa.status {
		case domain.SubagentRunning:
			runningSubs++
		case domain.SubagentWaitingPermission:
			runningSubs++
			hasWaiting = true
		case domain.SubagentError:
			hasSubErr = true
		}
	}
	for _, pt := range sess.pendingTools {
		if pt.markedWaiting {
			hasWaiting = true
			break
		}
	}

	alertLevel := "none"
	switch {
	case hasSubErr || sess.hasUnreadError:
		alertLevel = "error"
	case hasWaiting:
		alertLevel = "waiting"
	case ratio >= h.cfg.RedThreshold:
		alertLevel = "redline"
	case ratio >= h.cfg.WarnThreshold:
		alertLevel = "warning"
	}

	dispName, defName, hasCustom := h.resolveSessionName(sess)
	return domain.SessionSummary{
		ID:               sess.id,
		Source:           sess.source,
		Name:             dispName,
		DefaultName:      defName,
		HasCustomName:    hasCustom,
		ProjectName:      sess.projectName,
		ProjectPath:      sess.projectPath,
		Model:            sess.model,
		Status:           status,
		CurrentTokens:    curTokens,
		WindowTokens:     spec.ContextWindow,
		ContextRatio:     ratio,
		AlertLevel:       alertLevel,
		RunningSubagents: runningSubs,
		UpdatedAtMs:      sess.updatedAt.UnixMilli(),
	}
}

func (h *Hub) buildSessionView(sess *sessionRecord, now time.Time) domain.SessionView {
	status := "active"
	if now.Sub(sess.updatedAt) >= h.opts.IdleTimeout {
		status = "idle"
	}

	spec := domain.ResolveModelSpecWithNative(sess.model, sess.nativeContextWindow, h.cfg.ModelWindowOverrides, sess.windowOverride)
	curTokens := domain.CalculateContextTokens(sess.currentInput, sess.currentCacheCreate, sess.currentCacheRead, sess.currentOutput)
	ratio := float64(curTokens) / float64(spec.ContextWindow)
	level := domain.ClassifyContextLevel(ratio, h.cfg.WarnThreshold, h.cfg.RedThreshold)
	cacheRate := domain.CalculateCacheHitRate(sess.currentInput, sess.currentCacheCreate, sess.currentCacheRead)

	// 累计 Token 与费用：优先采用原生 cost-state（非未知模型时），否则按去重 message.id 估算
	var totalIn, totalCC, totalCR, totalOut int64
	for _, b := range sess.messageUsageByID {
		totalIn += b.input
		totalCC += b.cacheCreate
		totalCR += b.cacheRead
		totalOut += b.output
	}
	if sess.hasNativeCost {
		if sess.nativeTotalInput > totalIn {
			totalIn = sess.nativeTotalInput
		}
		if sess.nativeTotalOutput > totalOut {
			totalOut = sess.nativeTotalOutput
		}
		if sess.nativeTotalCC > totalCC {
			totalCC = sess.nativeTotalCC
		}
		if sess.nativeTotalCR > totalCR {
			totalCR = sess.nativeTotalCR
		}
	}

	// 构建逐条请求明细（含子 Agent 请求），使用自定义单价表优先计算每条费用与去首字吐字速率
	reqViews := h.buildSessionRequests(sess)
	speedSummary := domain.ComputeSpeedSummary(reqViews)

	// 累计费用：结合自定义单价表与逐条请求（含子 Agent）汇总；无自定义覆盖且无逐条请求时沿用原生 cost-state
	var costUSD float64
	hasCost := false
	var reqCostSum float64
	reqHasCost := false
	for _, r := range reqViews {
		if r.HasCost {
			reqCostSum += r.CostUSD
			reqHasCost = true
		}
	}
	_, customMatchedMain := domain.ResolveModelPricing(sess.model, h.cfg.CustomPricing)
	if len(h.cfg.CustomPricing) > 0 && reqHasCost {
		costUSD = reqCostSum
		hasCost = true
	} else if sess.hasNativeCost && !sess.nativeUnknownCost && (spec.HasCost || customMatchedMain) && !reqHasCost {
		costUSD = sess.nativeCostUSD
		hasCost = true
	} else if reqHasCost {
		costUSD = reqCostSum
		if sess.hasNativeCost && !sess.nativeUnknownCost && spec.HasCost && sess.nativeCostUSD > costUSD && len(h.cfg.CustomPricing) == 0 {
			costUSD = sess.nativeCostUSD
		}
		hasCost = true
	} else if est, ok := domain.EstimateCostUSDWithRules(sess.model, h.cfg.CustomPricing, totalIn, totalCC, totalCR, totalOut); ok {
		costUSD = est
		hasCost = true
	}

	activeSubs := make([]domain.SubagentView, 0)
	archivedSubs := make([]domain.SubagentView, 0)
	ordered := make([]*subagentRecord, 0, len(sess.subagents))
	for _, sa := range sess.subagents {
		ordered = append(ordered, sa)
	}
	sort.Slice(ordered, func(i, j int) bool {
		return ordered[i].order < ordered[j].order
	})

	pendingPermCount := 0
	for _, pt := range sess.pendingTools {
		// 主会话待审批工具直接计入；子 Agent 关联工具通过下方子 Agent 状态计数避免重复
		if pt.markedWaiting && pt.subagentID == "" {
			pendingPermCount++
		}
	}

	for _, sa := range ordered {
		if sa.dismissed {
			continue
		}
		end := now
		if !sa.finishedAt.IsZero() {
			end = sa.finishedAt
		}
		durMs := maxInt64(0, end.Sub(sa.startedAt).Milliseconds())
		view := domain.SubagentView{
			ID:            sa.id,
			ParentID:      sa.parentID,
			ToolUseID:     sa.toolUseID,
			Name:          sa.name,
			AgentType:     sa.agentType,
			Model:         sa.model,
			ActionSummary: sa.actionSummary,
			SpawnDepth:    sa.spawnDepth,
			IsAsync:       sa.isAsync,
			Status:        sa.status,
			StartedAtMs:   sa.startedAt.UnixMilli(),
			UpdatedAtMs:   sa.updatedAt.UnixMilli(),
			DurationMs:    durMs,
			Archived:      sa.archived,
		}
		if !sa.finishedAt.IsZero() {
			view.FinishedAtMs = sa.finishedAt.UnixMilli()
		}
		if sa.archived {
			archivedSubs = append(archivedSubs, view)
		} else {
			activeSubs = append(activeSubs, view)
			if sa.status == domain.SubagentWaitingPermission {
				pendingPermCount++
			}
		}
	}

	logsCopy := make([]domain.LogEntry, len(sess.logs))
	copy(logsCopy, sess.logs)

	dispName, defName, hasCustom := h.resolveSessionName(sess)
	return domain.SessionView{
		ID:            sess.id,
		Source:        sess.source,
		Name:          dispName,
		DefaultName:   defName,
		HasCustomName: hasCustom,
		ProjectPath:   sess.projectPath,
		LogPath:       sess.logPath,
		Model:         sess.model,
		Status:        status,
		StartedAtMs:   sess.startedAt.UnixMilli(),
		UpdatedAtMs:   sess.updatedAt.UnixMilli(),
		Context: domain.ContextMeterView{
			CurrentTokens:            curTokens,
			WindowTokens:             spec.ContextWindow,
			Ratio:                    ratio,
			Level:                    level,
			WarnThreshold:            h.cfg.WarnThreshold,
			RedThreshold:             h.cfg.RedThreshold,
			TotalInputTokens:         totalIn,
			TotalOutputTokens:        totalOut,
			TotalCacheCreationTokens: totalCC,
			TotalCacheReadTokens:     totalCR,
			CacheHitRate:             cacheRate,
			EstimatedCostUSD:         costUSD,
			HasCost:                  hasCost,
			CompactCount:             sess.compactCount,
			WindowOverride:           sess.windowOverride,
		},
		Speed:                  speedSummary,
		Subagents:              activeSubs,
		ArchivedSubagents:      archivedSubs,
		Logs:                   logsCopy,
		Requests:               reqViews,
		PendingPermissionCount: pendingPermCount,
		ErrorCount:             sess.errorCount,
	}
}

func (h *Hub) buildSessionRequests(sess *sessionRecord) []domain.RequestMetricView {
	if len(sess.requestOrder) == 0 {
		return []domain.RequestMetricView{}
	}
	out := make([]domain.RequestMetricView, 0, len(sess.requestOrder))
	for _, id := range sess.requestOrder {
		rec, ok := sess.requestsByID[id]
		if !ok {
			continue
		}
		model := rec.model
		if model == "" && !rec.isSubagent {
			model = sess.model
		}
		subName := rec.subagentName
		if subName == "" && rec.subagentID != "" {
			subName = h.subagentName(sess, rec.subagentID)
		}
		costUSD, hasCost := domain.EstimateCostUSDWithRules(
			model,
			h.cfg.CustomPricing,
			rec.inputTokens,
			rec.cacheCreationTokens,
			rec.cacheReadTokens,
			rec.outputTokens,
		)
		tps, tpsApprox := domain.CalculateTokensPerSec(rec.outputTokens, rec.totalDurationMs, rec.ttftMs, rec.ttftApproximate)
		dispName, _, _ := h.resolveSessionName(sess)
		out = append(out, domain.RequestMetricView{
			ID:                  rec.id,
			SessionID:           sess.id,
			SessionName:         dispName,
			Source:              sess.source,
			SubagentID:          rec.subagentID,
			SubagentName:        subName,
			IsSubagent:          rec.isSubagent,
			Model:               model,
			TimestampMs:         rec.timestamp.UnixMilli(),
			TotalDurationMs:     rec.totalDurationMs,
			TTFTMs:              rec.ttftMs,
			TTFTApproximate:     rec.ttftApproximate,
			ThinkingMs:          rec.thinkingMs,
			ToolStreamMs:        rec.toolStreamMs,
			TokensPerSec:        tps,
			TokensPerSecApprox:  tpsApprox,
			InputTokens:         rec.inputTokens,
			CacheCreationTokens: rec.cacheCreationTokens,
			CacheReadTokens:     rec.cacheReadTokens,
			OutputTokens:        rec.outputTokens,
			CostUSD:             costUSD,
			HasCost:             hasCost,
			Status:              rec.status,
			ErrorSummary:        rec.errorSummary,
		})
	}
	return out
}

func (h *Hub) collectRequests(sessionID string) []domain.RequestMetricView {
	if sessionID != "" {
		sess, ok := h.sessions[sessionID]
		if !ok {
			return []domain.RequestMetricView{}
		}
		return h.buildSessionRequests(sess)
	}
	var all []domain.RequestMetricView
	for _, sess := range h.sessions {
		all = append(all, h.buildSessionRequests(sess)...)
	}
	sort.Slice(all, func(i, j int) bool {
		if all[i].TimestampMs != all[j].TimestampMs {
			return all[i].TimestampMs > all[j].TimestampMs
		}
		return all[i].ID < all[j].ID
	})
	return all
}

// 订阅独立于当前会话，保持账号内额度池原有顺序。
func (h *Hub) buildQuotaList(now time.Time) []domain.QuotaItemView {
	merged := make([]domain.QuotaItemView, 0, len(h.nativeQuotas)+len(h.externalQuotas))
	for _, sub := range h.cfg.Subscriptions {
		if len(sub.Pools) == 0 {
			source := "用户导入"
			if sub.Fingerprint != "" {
				source = "官方登录"
			}
			merged = append(merged, domain.QuotaItemView{ID: "subscription:" + sub.ID, ProviderKind: "subscription", AccountID: sub.ID, Account: sub.Account, Provider: sub.Provider, Name: "待刷新", Source: source, Status: "unknown"})
		}
		merged = append(merged, sub.Pools...)
	}
	merged = append(merged, h.externalQuotas...)
	start := len(merged)
	for _, q := range h.nativeQuotas {
		merged = append(merged, q)
	}
	sort.Slice(merged[start:], func(i, j int) bool { return merged[start+i].ID < merged[start+j].ID })
	for i := range merged {
		q := &merged[i]
		if q.ResetAtMs > 0 && now.UnixMilli() >= q.ResetAtMs || q.ExpiresAtMs > 0 && now.UnixMilli() >= q.ExpiresAtMs {
			q.Status = "stale"
			q.Used, q.Limit, q.Remaining, q.Ratio = 0, 0, 0, 0
		}
	}
	return merged
}

func (h *Hub) appendLog(sess *sessionRecord, entry domain.LogEntry) {
	sess.logs = append(sess.logs, entry)
	if len(sess.logs) > defaultMaxLogEntries {
		sess.logs = sess.logs[len(sess.logs)-defaultMaxLogEntries:]
	}
}

func (h *Hub) nextLogID(sess *sessionRecord, base string) string {
	sess.logSeq++
	if base != "" {
		return fmt.Sprintf("%s-%d", base, sess.logSeq)
	}
	return fmt.Sprintf("log-%s-%d", sess.id, sess.logSeq)
}

func (h *Hub) subagentName(sess *sessionRecord, subID string) string {
	if subID == "" {
		return ""
	}
	if sa, ok := sess.subagents[subID]; ok && sa.name != "" {
		return sa.name
	}
	return subID
}

func (h *Hub) resolveSessionName(sess *sessionRecord) (displayName, defaultName string, hasCustom bool) {
	defaultName = sess.name
	if defaultName == "" {
		defaultName = sess.id
		if len(defaultName) > 12 {
			defaultName = defaultName[:12]
		}
	}
	var alias string
	if sess.source == "mock" {
		alias = h.mockAliases[sess.id]
	} else {
		alias = h.cfg.SessionAliases[sess.id]
	}
	alias = config.NormalizeSessionAlias(alias)
	if alias != "" {
		return alias, defaultName, true
	}
	return defaultName, defaultName, false
}

func (h *Hub) getHiddenRecord(sessionID string) (rec config.HiddenSessionRecord, hidden bool, isMock bool) {
	if r, ok := h.mockHidden[sessionID]; ok {
		return r, true, true
	}
	if r, ok := h.cfg.HiddenSessions[sessionID]; ok {
		return r, true, false
	}
	return config.HiddenSessionRecord{}, false, false
}

func (h *Hub) isSessionHidden(sessionID string) bool {
	_, hidden, _ := h.getHiddenRecord(sessionID)
	return hidden
}

// isContentResurfaceEvent 判断事件是否属于可触发已隐藏会话“续聊自动重现”的内容类实时事件
func isContentResurfaceEvent(t domain.EventType) bool {
	switch t {
	case domain.EventUserPrompt,
		domain.EventTokenUsage,
		domain.EventRequestMetric,
		domain.EventToolCall,
		domain.EventToolResult,
		domain.EventSubagentSpawn,
		domain.EventCompact,
		domain.EventError:
		return true
	default:
		return false
	}
}

func (h *Hub) mergeHiddenSessionViews() []domain.HiddenSessionView {
	merged := make(map[string]config.HiddenSessionRecord, len(h.cfg.HiddenSessions)+len(h.mockHidden))
	for sid, rec := range h.cfg.HiddenSessions {
		merged[sid] = rec
	}
	for sid, rec := range h.mockHidden {
		merged[sid] = rec
	}
	out := make([]domain.HiddenSessionView, 0, len(merged))
	for sid, rec := range merged {
		name := rec.Name
		if sess, ok := h.sessions[sid]; ok {
			disp, _, _ := h.resolveSessionName(sess)
			if disp != "" {
				name = disp
			}
		}
		if name == "" {
			name = sid
		}
		out = append(out, domain.HiddenSessionView{
			SessionID:  sid,
			Name:       name,
			Source:     rec.Source,
			HiddenAtMs: rec.HiddenAtMs,
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].HiddenAtMs != out[j].HiddenAtMs {
			return out[i].HiddenAtMs > out[j].HiddenAtMs
		}
		return out[i].SessionID < out[j].SessionID
	})
	return out
}

func (h *Hub) pickMostRecentVisibleSessionID() string {
	var bestID string
	var bestTime time.Time
	for id, sess := range h.sessions {
		if h.isSessionHidden(id) {
			continue
		}
		if bestID == "" || sess.updatedAt.After(bestTime) || (sess.updatedAt.Equal(bestTime) && id < bestID) {
			bestID = id
			bestTime = sess.updatedAt
		}
	}
	return bestID
}

func (h *Hub) sendAlert(alert domain.AlertEvent) {
	if h.alertsOut == nil {
		return
	}
	select {
	case h.alertsOut <- alert:
	default:
		// 告警通道满时不阻塞单写者主循环
	}
}

func maxInt64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}

// summarizeSessionTitle 从用户提示语中提炼简洁的会话标题，过滤内部标签包裹
func summarizeSessionTitle(raw string) string {
	for _, line := range strings.Split(raw, "\n") {
		s := strings.TrimSpace(line)
		if s == "" {
			continue
		}
		if strings.HasPrefix(s, "<") && strings.Contains(s, ">") {
			continue
		}
		s = strings.Join(strings.Fields(s), " ")
		runes := []rune(s)
		if len(runes) > 22 {
			return string(runes[:22]) + "…"
		}
		return s
	}
	return ""
}

func baseDirName(p string) string {
	trimmed := strings.TrimRight(strings.TrimSpace(p), `\/`)
	if trimmed == "" {
		return ""
	}
	idx := strings.LastIndexAny(trimmed, `\/`)
	if idx < 0 {
		return trimmed
	}
	return trimmed[idx+1:]
}

// SnapshotConfigOverrides 仅供测试核验配置副本隔离（确保不暴露内部 map 引用）
var _ = maps.Copy[map[string]int, map[string]int]

func (h *Hub) FocusProtocolSession(ctx context.Context, id string) {
	h.sendSync(ctx, hubCommand{kind: cmdProtocolSession, sessionID: id})
}

func cloneAgentRulesView(src *domain.AgentRulesView) *domain.AgentRulesView {
	if src == nil {
		return nil
	}
	cp := *src
	if len(src.GlobalFiles) > 0 {
		cp.GlobalFiles = append([]string(nil), src.GlobalFiles...)
	}
	if len(src.WorkspaceFiles) > 0 {
		cp.WorkspaceFiles = append([]string(nil), src.WorkspaceFiles...)
	}
	return &cp
}

func (h *Hub) SessionPath(ctx context.Context, id, target string) string {
	reply := make(chan string, 1)
	select {
	case h.cmdCh <- hubCommand{kind: cmdSessionPath, sessionID: id, target: target, replyPath: reply}:
	case <-ctx.Done():
		return ""
	}
	select {
	case path := <-reply:
		return path
	case <-ctx.Done():
		return ""
	}
}
