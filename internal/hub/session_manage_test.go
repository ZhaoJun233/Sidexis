package hub

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/ZhaoJun233/sidexis/internal/config"
	"github.com/ZhaoJun233/sidexis/internal/domain"
)

func TestSessionNamingPriorityAndRestoreDefault(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	now := time.Date(2026, 12, 12, 10, 0, 0, 0, time.Local)
	alertsCh := make(chan domain.AlertEvent, 16)
	cfg := config.DefaultConfig()
	cfg.RedThreshold = 0.80

	h := New(Options{
		InitialConfig: cfg,
		Clock:         func() time.Time { return now },
		AlertsOut:     alertsCh,
	})
	go h.Run(ctx)

	// 1. 仅项目名兜底 -> 首条提示语覆盖 -> 原生 ExplicitName 覆盖
	h.Events() <- domain.SessionEvent{
		Source:    "claude",
		SessionID: "sess-alpha",
		Type:      domain.EventSessionMeta,
		Timestamp: now,
		Meta:      &domain.SessionMetaPayload{Name: "Sidexis", ProjectName: "Sidexis"},
	}
	h.Events() <- domain.SessionEvent{
		Source:     "claude",
		SessionID:  "sess-alpha",
		Type:       domain.EventUserPrompt,
		Timestamp:  now.Add(time.Second),
		UserPrompt: &domain.UserPromptPayload{Text: "重构发现模块与测试"},
	}
	snap := h.GetSnapshot(ctx)
	if snap.ActiveSession == nil || snap.ActiveSession.Name != "重构发现模块与测试" || snap.ActiveSession.HasCustomName {
		t.Fatalf("期望首条提问摘要成为默认名，实际 %+v", snap.ActiveSession)
	}

	h.Events() <- domain.SessionEvent{
		Source:    "claude",
		SessionID: "sess-alpha",
		Type:      domain.EventSessionMeta,
		Timestamp: now.Add(2 * time.Second),
		Meta:      &domain.SessionMetaPayload{Name: "原生标题", ExplicitName: true},
	}
	snap = h.GetSnapshot(ctx)
	if snap.ActiveSession.Name != "原生标题" || snap.ActiveSession.DefaultName != "原生标题" || snap.ActiveSession.HasCustomName {
		t.Fatalf("期望原生 ExplicitName 覆盖提示语摘要，实际 name=%q default=%q custom=%v",
			snap.ActiveSession.Name, snap.ActiveSession.DefaultName, snap.ActiveSession.HasCustomName)
	}

	// 2. 用户自定义别名优先级最高，并同步到请求明细与 Toast 告警
	cfgWithAlias := cfg.Clone()
	cfgWithAlias.SessionAliases = map[string]string{"sess-alpha": "我的核心重构会话"}
	h.UpdateConfig(ctx, cfgWithAlias)

	h.Events() <- domain.SessionEvent{
		Source:    "claude",
		SessionID: "sess-alpha",
		Type:      domain.EventRequestMetric,
		Timestamp: now.Add(3 * time.Second),
		RequestMetric: &domain.RequestMetricPayload{
			RequestID:    "req-1",
			Model:        "claude-sonnet-4-5",
			InputTokens:  1000,
			OutputTokens: 200,
			Status:       "ok",
		},
	}
	h.Events() <- domain.SessionEvent{
		Source:    "claude",
		SessionID: "sess-alpha",
		Type:      domain.EventTokenUsage,
		Timestamp: now.Add(4 * time.Second),
		TokenUsage: &domain.TokenUsagePayload{
			MessageID:   "msg-red",
			Model:       "claude-sonnet-4-5",
			InputTokens: 170000, // 85% > 80% 红线
		},
	}

	snap = h.GetSnapshot(ctx)
	if snap.ActiveSession.Name != "我的核心重构会话" || snap.ActiveSession.DefaultName != "原生标题" || !snap.ActiveSession.HasCustomName {
		t.Fatalf("自定义别名未生效或未保留 DefaultName: %+v", snap.ActiveSession)
	}
	if len(snap.ActiveSession.Requests) != 1 || snap.ActiveSession.Requests[0].SessionName != "我的核心重构会话" {
		t.Fatalf("请求明细未同步自定义会话名: %+v", snap.ActiveSession.Requests)
	}
	select {
	case alert := <-alertsCh:
		if alert.SessionName != "我的核心重构会话" {
			t.Fatalf("Toast 告警未同步自定义会话名，实际 %q", alert.SessionName)
		}
	case <-time.After(time.Second):
		t.Fatalf("预期触发红线告警")
	}

	// 3. 清空别名后无损回退至原生 DefaultName
	cfgCleared := cfg.Clone()
	cfgCleared.SessionAliases = map[string]string{}
	h.UpdateConfig(ctx, cfgCleared)

	snap = h.GetSnapshot(ctx)
	if snap.ActiveSession.Name != "原生标题" || snap.ActiveSession.HasCustomName {
		t.Fatalf("清空别名后应无损回退至原生标题，实际 name=%q custom=%v", snap.ActiveSession.Name, snap.ActiveSession.HasCustomName)
	}
}

func TestHideSessionFocusSwitchAndAutoResurfaceGuardrails(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	baseTime := time.Date(2026, 12, 12, 11, 0, 0, 0, time.Local)
	var mu sync.Mutex
	now := baseTime
	clock := func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		return now
	}

	unhiddenCh := make(chan string, 8)
	alertsCh := make(chan domain.AlertEvent, 16)
	h := New(Options{
		InitialConfig: config.DefaultConfig(),
		Clock:         clock,
		AlertsOut:     alertsCh,
		OnSessionUnhidden: func(sid string) {
			unhiddenCh <- sid
		},
	})
	go h.Run(ctx)

	// 创建两个会话：s1（较新）与 s2（较旧），并手动 Pin 到 s1
	h.Events() <- domain.SessionEvent{
		Source:    "claude",
		SessionID: "s2",
		Type:      domain.EventSessionMeta,
		Timestamp: baseTime,
		Meta:      &domain.SessionMetaPayload{Name: "备用会话", ExplicitName: true},
	}
	h.Events() <- domain.SessionEvent{
		Source:    "claude",
		SessionID: "s1",
		Type:      domain.EventSessionMeta,
		Timestamp: baseTime.Add(5 * time.Second),
		Meta:      &domain.SessionMetaPayload{Name: "主会话", ExplicitName: true},
	}
	h.SelectSession(ctx, "s1")

	snap := h.GetSnapshot(ctx)
	if snap.ActiveSessionID != "s1" || !snap.Pinned {
		t.Fatalf("期望聚焦 s1 且 pinned=true，实际 active=%q pinned=%v", snap.ActiveSessionID, snap.Pinned)
	}

	// 隐藏当前活跃会话 s1：应取消 pinned 并自动切至 s2
	hiddenAt := baseTime.Add(10 * time.Second)
	h.HideSession(ctx, "s1", config.HiddenSessionRecord{
		HiddenAtMs: hiddenAt.UnixMilli(),
		Name:       "主会话",
		Source:     "claude",
	}, false)

	snap = h.GetSnapshot(ctx)
	if snap.ActiveSessionID != "s2" || snap.Pinned {
		t.Fatalf("隐藏当前会话后应取消 Pin 并切至 s2，实际 active=%q pinned=%v", snap.ActiveSessionID, snap.Pinned)
	}
	if len(snap.Sessions) != 1 || snap.Sessions[0].ID != "s2" {
		t.Fatalf("可见会话列表应仅剩 s2，实际 %+v", snap.Sessions)
	}

	// 护栏 1：历史回放内容事件（<= HiddenAtMs）绝不复活且不推告警
	h.Events() <- domain.SessionEvent{
		Source:    "claude",
		SessionID: "s1",
		Type:      domain.EventError,
		Timestamp: hiddenAt, // 等于 HiddenAtMs，属于历史回放边界
		Error:     &domain.ErrorPayload{Message: "历史错误不应唤醒"},
	}
	snap = h.GetSnapshot(ctx)
	if len(snap.Sessions) != 1 {
		t.Fatalf("历史回放事件（<= HiddenAtMs）误复活了已隐藏会话")
	}
	select {
	case unexpected := <-alertsCh:
		t.Fatalf("已隐藏会话不应触发告警，实际收到: %+v", unexpected)
	default:
	}

	// 护栏 2：纯轮询元数据事件（EventSessionMeta，即使时间戳更新）绝不复活
	h.Events() <- domain.SessionEvent{
		Source:    "claude",
		SessionID: "s1",
		Type:      domain.EventSessionMeta,
		Timestamp: hiddenAt.Add(5 * time.Second),
		Meta:      &domain.SessionMetaPayload{Name: "主会话", ExplicitName: true},
	}
	snap = h.GetSnapshot(ctx)
	if len(snap.Sessions) != 1 {
		t.Fatalf("EventSessionMeta 误复活了已隐藏会话")
	}

	// 护栏 3：收到严格晚于 HiddenAtMs 的内容类实时事件（EventUserPrompt）应自动复活并回调通知
	h.Events() <- domain.SessionEvent{
		Source:     "claude",
		SessionID:  "s1",
		Type:       domain.EventUserPrompt,
		Timestamp:  hiddenAt.Add(6 * time.Second),
		UserPrompt: &domain.UserPromptPayload{Text: "继续昨天的工作"},
	}
	snap = h.GetSnapshot(ctx)
	if len(snap.Sessions) != 2 {
		t.Fatalf("续聊内容事件未能自动重现已隐藏会话，当前可见数=%d", len(snap.Sessions))
	}
	select {
	case sid := <-unhiddenCh:
		if sid != "s1" {
			t.Fatalf("期望异步解隐藏回调 s1，实际 %q", sid)
		}
	case <-time.After(time.Second):
		t.Fatalf("续聊自动重现后未触发 OnSessionUnhidden 异步回调")
	}
}

func TestMockSessionAliasAndHideIsolatedInMemory(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	now := time.Now()
	h := New(Options{
		InitialConfig: config.DefaultConfig(),
		Clock:         func() time.Time { return now },
	})
	go h.Run(ctx)

	h.Events() <- domain.SessionEvent{
		IsMock: true, AdapterKind: "mock",
		Source:    "mock",
		SessionID: "mock-1",
		Type:      domain.EventSessionMeta,
		Timestamp: now,
		Meta:      &domain.SessionMetaPayload{Name: "演示会话", ExplicitName: true},
	}

	h.SetMockSessionAlias(ctx, "mock-1", "临时演示标题")
	snap := h.GetSnapshot(ctx)
	if snap.ActiveSession == nil || snap.ActiveSession.Name != "临时演示标题" || !snap.ActiveSession.HasCustomName {
		t.Fatalf("Mock 内存别名未生效: %+v", snap.ActiveSession)
	}

	h.HideSession(ctx, "mock-1", config.HiddenSessionRecord{
		HiddenAtMs: now.UnixMilli(),
		Name:       "临时演示标题",
		Source:     "mock",
	}, true)
	snap = h.GetSnapshot(ctx)
	if len(snap.Sessions) != 0 || snap.ActiveSession != nil {
		t.Fatalf("隐藏最后一个可见会话后应进入空态，实际 sessions=%d", len(snap.Sessions))
	}
	if len(snap.Config.HiddenSessions) != 1 || snap.Config.HiddenSessions[0].SessionID != "mock-1" {
		t.Fatalf("已隐藏 Mock 会话应出现在快照恢复列表供随时恢复: %+v", snap.Config.HiddenSessions)
	}

	// 关闭 Mock 时彻底清空内存状态
	h.ClearSourceSessions(ctx, "mock")
	snap = h.GetSnapshot(ctx)
	if len(snap.Config.HiddenSessions) != 0 {
		t.Fatalf("ClearSourceSessions(mock) 后应清空 Mock 隐藏状态: %+v", snap.Config.HiddenSessions)
	}
}
