package hub

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ZhaoJun233/sidexis/internal/config"
	"github.com/ZhaoJun233/sidexis/internal/domain"
)

type fakeClock struct {
	mu  sync.Mutex
	now time.Time
}

func newFakeClock(start time.Time) *fakeClock {
	return &fakeClock{now: start}
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	c.now = c.now.Add(d)
	c.mu.Unlock()
}

func TestHubDebouncePinAndIdleSort(t *testing.T) {
	clk := newFakeClock(time.Date(2026, 12, 11, 14, 0, 0, 0, time.UTC))
	h := New(Options{
		InitialConfig:    config.DefaultConfig(),
		Clock:            clk.Now,
		ThrottleInterval: 20 * time.Millisecond,
		TickInterval:     time.Hour,
	})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go h.Run(ctx)

	// 会话 A 成为首个聚焦会话
	h.Events() <- domain.SessionEvent{
		SessionID: "sess-a", Source: "claude", Type: domain.EventSessionMeta, Timestamp: clk.Now(),
		Meta: &domain.SessionMetaPayload{Name: "A"},
	}
	snap := h.GetSnapshot(ctx)
	if snap.ActiveSessionID != "sess-a" {
		t.Fatalf("期望聚焦 sess-a，实际 %s", snap.ActiveSessionID)
	}

	// 1 秒后会话 B 写入，因未满 3 秒防抖不得跳屏
	clk.Advance(1 * time.Second)
	h.Events() <- domain.SessionEvent{
		SessionID: "sess-b", Source: "claude", Type: domain.EventSessionMeta, Timestamp: clk.Now(),
		Meta: &domain.SessionMetaPayload{Name: "B"},
	}
	snap = h.GetSnapshot(ctx)
	if snap.ActiveSessionID != "sess-a" {
		t.Fatalf("3 秒防抖期内不应切到 sess-b，实际 %s", snap.ActiveSessionID)
	}

	// 再推进 3 秒后会话 B 写入，应自动跟随切到 B
	clk.Advance(3 * time.Second)
	h.Events() <- domain.SessionEvent{
		SessionID: "sess-b", Source: "claude", Type: domain.EventUserPrompt, Timestamp: clk.Now(),
		UserPrompt: &domain.UserPromptPayload{Text: "hello"},
	}
	snap = h.GetSnapshot(ctx)
	if snap.ActiveSessionID != "sess-b" {
		t.Fatalf("超过 3 秒防抖应自动跟随 sess-b，实际 %s", snap.ActiveSessionID)
	}

	// 手动点击 sess-a 自动 Pin 锁定，超过 3 秒也不再跟随 B
	h.SelectSession(ctx, "sess-a")
	clk.Advance(10 * time.Second)
	h.Events() <- domain.SessionEvent{
		SessionID: "sess-b", Source: "claude", Type: domain.EventUserPrompt, Timestamp: clk.Now(),
		UserPrompt: &domain.UserPromptPayload{Text: "world"},
	}
	snap = h.GetSnapshot(ctx)
	if !snap.Pinned || snap.ActiveSessionID != "sess-a" {
		t.Fatalf("Pin 锁定后不应自动切回 sess-b: pinned=%v active=%s", snap.Pinned, snap.ActiveSessionID)
	}

	// 推进 6 分钟，仅给 sess-b 发新事件：sess-a 应降级 Idle 并沉到底部
	clk.Advance(6 * time.Minute)
	h.Events() <- domain.SessionEvent{
		SessionID: "sess-b", Source: "claude", Type: domain.EventUserPrompt, Timestamp: clk.Now(),
		UserPrompt: &domain.UserPromptPayload{Text: "active again"},
	}
	snap = h.GetSnapshot(ctx)
	if len(snap.Sessions) != 2 {
		t.Fatalf("期望 2 个会话，实际 %d", len(snap.Sessions))
	}
	if snap.Sessions[0].ID != "sess-b" || snap.Sessions[0].Status != "active" {
		t.Fatalf("活跃会话 sess-b 应排在第一位: %+v", snap.Sessions[0])
	}
	if snap.Sessions[1].ID != "sess-a" || snap.Sessions[1].Status != "idle" {
		t.Fatalf("超时 5 分钟的 sess-a 应降级 idle 并沉底: %+v", snap.Sessions[1])
	}
}

func TestHubWaitingPermissionSubagentArchiveAndAlerts(t *testing.T) {
	clk := newFakeClock(time.Date(2026, 12, 11, 14, 10, 0, 0, time.UTC))
	alertsCh := make(chan domain.AlertEvent, 32)
	h := New(Options{
		InitialConfig:    config.DefaultConfig(),
		Clock:            clk.Now,
		ThrottleInterval: 20 * time.Millisecond,
		TickInterval:     time.Hour,
		AlertsOut:        alertsCh,
	})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go h.Run(ctx)

	// 发起一个普通工具调用与一个子 Agent 启动调用（后者不应误判待审批）
	h.Events() <- domain.SessionEvent{
		SessionID: "s1", Source: "claude", Type: domain.EventSessionMeta, Timestamp: clk.Now(),
		Meta: &domain.SessionMetaPayload{Name: "主工程", Model: "claude-sonnet-4-5"},
	}
	h.Events() <- domain.SessionEvent{
		SessionID: "s1", Source: "claude", Type: domain.EventToolCall, Timestamp: clk.Now(),
		ToolCall: &domain.ToolCallPayload{ToolUseID: "tu-bash", ToolName: "Bash", Summary: "rm -rf build", IsSubagentLauncher: false},
	}
	h.Events() <- domain.SessionEvent{
		SessionID: "s1", Source: "claude", Type: domain.EventToolCall, Timestamp: clk.Now(),
		ToolCall: &domain.ToolCallPayload{ToolUseID: "tu-agent", ToolName: "Agent", Summary: "spawn", IsSubagentLauncher: true},
	}

	// 推进 9 秒：普通工具应标为待审批（>8s），但尚未超过 15s 不发通知
	clk.Advance(9 * time.Second)
	h.TickNow(ctx)
	snap := h.GetSnapshot(ctx)
	if snap.ActiveSession.PendingPermissionCount != 1 {
		t.Fatalf("期望 1 个待审批工具（排除 Agent 启动器），实际 %d", snap.ActiveSession.PendingPermissionCount)
	}
	if len(alertsCh) != 0 {
		t.Fatalf("9 秒时不应提前推送待审批通知，实际 %d", len(alertsCh))
	}

	// 再推进 7 秒（总 16 秒）：推送 1 次待审批通知
	clk.Advance(7 * time.Second)
	h.TickNow(ctx)
	if len(alertsCh) != 1 || (<-alertsCh).Kind != domain.AlertWaitingPermission {
		t.Fatal("16 秒时应推送 1 次 AlertWaitingPermission")
	}

	// 再推进 10 秒：同一 tool_use 不得重复推送
	clk.Advance(10 * time.Second)
	h.TickNow(ctx)
	if len(alertsCh) != 0 {
		t.Fatal("同一阻塞工具不应重复发送待审批通知")
	}

	// 派生 3 个子 Agent：短异步任务(10s)、长异步任务(35s)、报错子任务
	spawnAt := clk.Now()
	h.Events() <- domain.SessionEvent{
		SessionID: "s1", SubagentID: "sub-short", Source: "claude", Type: domain.EventSubagentSpawn, Timestamp: spawnAt,
		Subagent: &domain.SubagentPayload{ID: "sub-short", Name: "短任务", AgentType: "Explore", IsAsync: true, Status: domain.SubagentRunning, StartedAt: spawnAt},
	}
	h.Events() <- domain.SessionEvent{
		SessionID: "s1", SubagentID: "sub-long", Source: "claude", Type: domain.EventSubagentSpawn, Timestamp: spawnAt,
		Subagent: &domain.SubagentPayload{ID: "sub-long", Name: "长任务", AgentType: "Verify", IsAsync: true, Status: domain.SubagentRunning, StartedAt: spawnAt},
	}
	h.Events() <- domain.SessionEvent{
		SessionID: "s1", SubagentID: "sub-err", Source: "claude", Type: domain.EventSubagentSpawn, Timestamp: spawnAt,
		Subagent: &domain.SubagentPayload{ID: "sub-err", Name: "故障任务", AgentType: "Build", IsAsync: true, Status: domain.SubagentRunning, StartedAt: spawnAt},
	}

	// 10 秒后短任务完成：不应触发完成提醒
	clk.Advance(10 * time.Second)
	h.Events() <- domain.SessionEvent{
		SessionID: "s1", SubagentID: "sub-short", Source: "claude", Type: domain.EventSubagentUpdate, Timestamp: clk.Now(),
		Subagent: &domain.SubagentPayload{ID: "sub-short", Status: domain.SubagentCompleted, FinishedAt: clk.Now()},
	}
	_ = h.GetSnapshot(ctx)
	if len(alertsCh) != 0 {
		t.Fatal("耗时 <=30s 的异步子任务不应推送完成通知")
	}

	// 35 秒时（再推 25 秒）：长任务完成应推送 1 次完成通知，故障任务报错（应常驻主列表不自动归档）
	clk.Advance(25 * time.Second)
	h.Events() <- domain.SessionEvent{
		SessionID: "s1", SubagentID: "sub-long", Source: "claude", Type: domain.EventSubagentUpdate, Timestamp: clk.Now(),
		Subagent: &domain.SubagentPayload{ID: "sub-long", Status: domain.SubagentCompleted, FinishedAt: clk.Now()},
	}
	h.Events() <- domain.SessionEvent{
		SessionID: "s1", SubagentID: "sub-err", Source: "claude", Type: domain.EventSubagentUpdate, Timestamp: clk.Now(),
		Subagent: &domain.SubagentPayload{ID: "sub-err", Status: domain.SubagentError, ActionSummary: "compile failed", FinishedAt: clk.Now()},
	}
	_ = h.GetSnapshot(ctx)

	var gotSubDone, gotErrAlert bool
	for len(alertsCh) > 0 {
		a := <-alertsCh
		if a.Kind == domain.AlertSubagentDone {
			gotSubDone = true
		}
		if a.Kind == domain.AlertError {
			gotErrAlert = true
		}
	}
	if !gotSubDone || !gotErrAlert {
		t.Fatalf("期望收到异步长任务完成通知与报错通知: subDone=%v err=%v", gotSubDone, gotErrAlert)
	}

	// 再推进 31 秒：两个 completed 子 Agent 自动归档，error 子 Agent 必须继续留在主列表
	clk.Advance(31 * time.Second)
	h.TickNow(ctx)
	snap = h.GetSnapshot(ctx)
	if len(snap.ActiveSession.ArchivedSubagents) != 2 {
		t.Fatalf("期望 2 个 completed 子任务自动归档，实际 %d", len(snap.ActiveSession.ArchivedSubagents))
	}
	if len(snap.ActiveSession.Subagents) != 1 || snap.ActiveSession.Subagents[0].ID != "sub-err" {
		t.Fatalf("error 状态子任务应常驻主列表，实际 %+v", snap.ActiveSession.Subagents)
	}

	// 用户手动忽略后从主列表移除
	h.DismissSubagentError(ctx, "s1", "sub-err")
	snap = h.GetSnapshot(ctx)
	if len(snap.ActiveSession.Subagents) != 0 {
		t.Fatalf("确认忽略后主列表应清空，实际 %d", len(snap.ActiveSession.Subagents))
	}
}

func TestHubRedlineResetAndErrorCooldownAggregation(t *testing.T) {
	clk := newFakeClock(time.Date(2026, 12, 11, 15, 0, 0, 0, time.UTC))
	alertsCh := make(chan domain.AlertEvent, 32)
	h := New(Options{
		InitialConfig:    config.DefaultConfig(),
		Clock:            clk.Now,
		ThrottleInterval: 20 * time.Millisecond,
		TickInterval:     time.Hour,
		AlertsOut:        alertsCh,
	})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go h.Run(ctx)

	pushUsage := func(id string, tokens int64) {
		h.Events() <- domain.SessionEvent{
			SessionID: "s1", Source: "claude", Type: domain.EventTokenUsage, Timestamp: clk.Now(),
			TokenUsage: &domain.TokenUsagePayload{MessageID: id, Model: "claude-sonnet-4-5", InputTokens: tokens},
		}
		_ = h.GetSnapshot(ctx)
	}

	// 82% 首次跨红线 -> 推 1 次
	pushUsage("m1", 164_000)
	// 88% 再次增长 -> 同周期去重，不重复推
	pushUsage("m2", 176_000)
	if len(alertsCh) != 1 || (<-alertsCh).Kind != domain.AlertRedline {
		t.Fatalf("单压缩周期应仅推送 1 次红线告警")
	}

	// 触发 compact 边界后再次跨越 82% -> 应允许再次推送
	h.Events() <- domain.SessionEvent{
		SessionID: "s1", Source: "claude", Type: domain.EventCompact, Timestamp: clk.Now(),
		Compact: &domain.CompactPayload{Summary: "compacted"},
	}
	pushUsage("m3", 165_000)
	if len(alertsCh) != 1 || (<-alertsCh).Kind != domain.AlertRedline {
		t.Fatalf("compact 重置后跨越红线应重新推送 1 次")
	}

	// 回落到 65%（<70%）重置周期，再次跨到 85% -> 再推 1 次
	pushUsage("m4", 130_000)
	pushUsage("m5", 170_000)
	if len(alertsCh) != 1 || (<-alertsCh).Kind != domain.AlertRedline {
		t.Fatalf("回落低于 70%% 后再次跨红线应重新推送 1 次")
	}

	// 10 秒内突发 4 条错误：第 1 条立刻推送，后 3 条在 10 秒冷却结束后聚合为 1 条
	for i := 1; i <= 4; i++ {
		h.Events() <- domain.SessionEvent{
			SessionID: "s1", Source: "claude", Type: domain.EventError, Timestamp: clk.Now(),
			Error: &domain.ErrorPayload{Message: fmt.Sprintf("err-%d", i)},
		}
		_ = h.GetSnapshot(ctx)
		clk.Advance(1 * time.Second)
	}
	if len(alertsCh) != 1 {
		t.Fatalf("10 秒冷却窗口内应仅立即发出 1 条报错通知，实际 %d", len(alertsCh))
	}
	<-alertsCh

	// 推进跨过 10 秒冷却期并刷新 -> 聚合 3 条为 1 条摘要
	clk.Advance(8 * time.Second)
	h.TickNow(ctx)
	if len(alertsCh) != 1 {
		t.Fatalf("冷却到期后应汇总发出 1 条聚合报错通知，实际 %d", len(alertsCh))
	}
	agg := <-alertsCh
	if !strings.Contains(agg.Body, "3 条") {
		t.Fatalf("聚合报错正文应包含 3 条计数，实际: %s", agg.Body)
	}
}

func TestHubHighConcurrencyStressAndThrottle(t *testing.T) {
	var emitted atomic.Int64
	cfg := config.DefaultConfig()
	cfg.PrivacyMode = true

	h := New(Options{
		InitialConfig:    cfg,
		ThrottleInterval: 100 * time.Millisecond,
		TickInterval:     50 * time.Millisecond,
		OnSnapshot: func(snap domain.AppSnapshot) {
			emitted.Add(1)
			if snap.ActiveSession != nil && strings.Contains(snap.ActiveSession.ProjectPath, "secretuser") {
				t.Errorf("隐私脱敏开启时快照不得包含真实用户名: %s", snap.ActiveSession.ProjectPath)
			}
		},
	})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go h.Run(ctx)

	// 多协程高频并发写入多会话事件 + 并发读取快照，验证 -race 零竞态及 100ms 节流合并效果
	var wg sync.WaitGroup
	for s := 0; s < 4; s++ {
		sid := fmt.Sprintf("stress-%d", s)
		wg.Add(1)
		go func(id string) {
			defer wg.Done()
			for i := 0; i < 60; i++ {
				h.Events() <- domain.SessionEvent{
					ID:        fmt.Sprintf("%s-%d", id, i),
					Source:    "claude",
					SessionID: id,
					Type:      domain.EventSessionMeta,
					Timestamp: time.Now(),
					Meta: &domain.SessionMetaPayload{
						Name:        id,
						ProjectPath: `C:\Users\secretuser\code\` + id,
					},
				}
				h.Events() <- domain.SessionEvent{
					ID:        fmt.Sprintf("%s-u-%d", id, i),
					Source:    "claude",
					SessionID: id,
					Type:      domain.EventTokenUsage,
					Timestamp: time.Now(),
					TokenUsage: &domain.TokenUsagePayload{
						MessageID:   fmt.Sprintf("m-%d", i),
						Model:       "claude-sonnet-4-5",
						InputTokens: int64(1000 + i*100),
					},
				}
			}
		}(sid)
	}

	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; i < 20; i++ {
			_ = h.GetSnapshot(ctx)
			time.Sleep(5 * time.Millisecond)
		}
	}()

	wg.Wait()
	time.Sleep(150 * time.Millisecond)

	snap := h.GetSnapshot(ctx)
	if len(snap.Sessions) != 4 {
		t.Fatalf("期望聚合 4 个会话，实际 %d", len(snap.Sessions))
	}
	if emitted.Load() == 0 || emitted.Load() > 20 {
		t.Fatalf("100ms 节流推送次数应在合理区间 (1..20)，实际 %d", emitted.Load())
	}
}

func TestHubSessionNamingAndRealtimeContextWindow(t *testing.T) {
	now := time.Date(2026, 4, 1, 10, 0, 0, 0, time.UTC)
	h := New(Options{
		InitialConfig: config.DefaultConfig(),
		Clock:         func() time.Time { return now },
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go h.Run(ctx)

	// 会话 A：显式名称不应被后续 cwd 目录名覆盖，且原生 1M 上下文窗口实时生效
	h.Events() <- domain.SessionEvent{
		ID:        "a-meta-1",
		Source:    "claude",
		SessionID: "sess-a",
		Type:      domain.EventSessionMeta,
		Timestamp: now,
		Meta: &domain.SessionMetaPayload{
			Name:         "前端毛玻璃优化",
			ExplicitName: true,
			ProjectName:  "Sidexis",
			ProjectPath:  `C:\example\Sidexis`,
			PID:          1001,
		},
	}
	h.Events() <- domain.SessionEvent{
		ID:        "a-cwd-2",
		Source:    "claude",
		SessionID: "sess-a",
		Type:      domain.EventSessionMeta,
		Timestamp: now.Add(time.Second),
		Meta: &domain.SessionMetaPayload{
			Name:        "Sidexis",
			ProjectName: "Sidexis",
			ProjectPath: `C:\example\Sidexis`,
		},
	}
	h.Events() <- domain.SessionEvent{
		ID:        "a-usage-3",
		Source:    "claude",
		SessionID: "sess-a",
		Type:      domain.EventTokenUsage,
		Timestamp: now.Add(2 * time.Second),
		TokenUsage: &domain.TokenUsagePayload{
			MessageID:           "m-a1",
			Model:               "server/group/gemini-4-neon[1m]",
			InputTokens:         240_000,
			OutputTokens:        2_000,
			NativeContextWindow: 1_000_000,
		},
	}

	// 会话 B：同项目下无显式名称时，用首条有效用户输入提炼独立标题，并在压缩后立即更新 PostTokens
	h.Events() <- domain.SessionEvent{
		ID:        "b-cwd-1",
		Source:    "claude",
		SessionID: "sess-b",
		Type:      domain.EventSessionMeta,
		Timestamp: now.Add(3 * time.Second),
		Meta: &domain.SessionMetaPayload{
			Name:        "Sidexis",
			ProjectName: "Sidexis",
			ProjectPath: `C:\example\Sidexis`,
		},
	}
	h.Events() <- domain.SessionEvent{
		ID:        "b-prompt-2",
		Source:    "claude",
		SessionID: "sess-b",
		Type:      domain.EventUserPrompt,
		Timestamp: now.Add(4 * time.Second),
		UserPrompt: &domain.UserPromptPayload{
			Text: "排查托盘热键退出句柄释放问题",
		},
	}
	h.Events() <- domain.SessionEvent{
		ID:        "b-usage-3",
		Source:    "claude",
		SessionID: "sess-b",
		Type:      domain.EventTokenUsage,
		Timestamp: now.Add(5 * time.Second),
		TokenUsage: &domain.TokenUsagePayload{
			MessageID:   "m-b1",
			Model:       "claude-sonnet-4-5",
			InputTokens: 170_000,
		},
	}
	h.Events() <- domain.SessionEvent{
		ID:        "b-compact-4",
		Source:    "claude",
		SessionID: "sess-b",
		Type:      domain.EventCompact,
		Timestamp: now.Add(6 * time.Second),
		Compact: &domain.CompactPayload{
			Summary:    "已压缩",
			PostTokens: 18_500,
		},
	}

	snap := h.GetSnapshot(ctx)
	byID := make(map[string]domain.SessionSummary, len(snap.Sessions))
	for _, s := range snap.Sessions {
		byID[s.ID] = s
	}

	sa := byID["sess-a"]
	if sa.Name != "前端毛玻璃优化" {
		t.Fatalf("显式会话名被意外覆盖: got=%q", sa.Name)
	}
	if sa.ProjectName != "Sidexis" {
		t.Fatalf("期望 ProjectName=Sidexis, got=%q", sa.ProjectName)
	}
	if sa.CurrentTokens != 242_000 || sa.WindowTokens != 1_000_000 {
		t.Fatalf("期望实时上下文 242000/1000000, got=%d/%d", sa.CurrentTokens, sa.WindowTokens)
	}

	sb := byID["sess-b"]
	if sb.Name != "排查托盘热键退出句柄释放问题" {
		t.Fatalf("期望用首条有效用户输入作为会话标题, got=%q", sb.Name)
	}
	if sb.CurrentTokens != 18_500 || sb.WindowTokens != 200_000 {
		t.Fatalf("期望压缩后实时回落为 18500/200000, got=%d/%d", sb.CurrentTokens, sb.WindowTokens)
	}
}

func TestHubSubagentCostIncludedContextIsolatedAndQuotaAlerts(t *testing.T) {
	clk := newFakeClock(time.Date(2026, 12, 11, 16, 0, 0, 0, time.UTC))
	alertsCh := make(chan domain.AlertEvent, 16)
	h := New(Options{
		InitialConfig: config.DefaultConfig(),
		Clock:         clk.Now,
		AlertsOut:     alertsCh,
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go h.Run(ctx)

	// 主线程上下文为 50,000；子 Agent 上下文为 180,000（不得污染主线程上下文圆环，但必须计入请求明细与总费用）
	h.Events() <- domain.SessionEvent{
		ID: "main-usage", Source: "claude", SessionID: "s-iso", Type: domain.EventTokenUsage, Timestamp: clk.Now(),
		TokenUsage: &domain.TokenUsagePayload{MessageID: "m-1", Model: "claude-sonnet-4-5", InputTokens: 50_000, OutputTokens: 1_000},
	}
	h.Events() <- domain.SessionEvent{
		ID: "main-req", Source: "claude", SessionID: "s-iso", Type: domain.EventRequestMetric, Timestamp: clk.Now(),
		RequestMetric: &domain.RequestMetricPayload{
			RequestID: "req-main", Model: "claude-sonnet-4-5", TotalDurationMs: 5000, TTFTMs: 1000,
			InputTokens: 50_000, OutputTokens: 1_000, Status: "ok",
		},
	}
	h.Events() <- domain.SessionEvent{
		ID: "sub-usage", Source: "claude", SessionID: "s-iso", SubagentID: "sub-a", Type: domain.EventTokenUsage, Timestamp: clk.Now(),
		TokenUsage: &domain.TokenUsagePayload{MessageID: "m-sub", Model: "claude-haiku-4-5", InputTokens: 180_000, OutputTokens: 2_000},
	}
	h.Events() <- domain.SessionEvent{
		ID: "sub-req", Source: "claude", SessionID: "s-iso", SubagentID: "sub-a", Type: domain.EventRequestMetric, Timestamp: clk.Now(),
		RequestMetric: &domain.RequestMetricPayload{
			RequestID: "req-sub", Model: "claude-haiku-4-5", TotalDurationMs: 3000, TTFTMs: 500,
			InputTokens: 180_000, OutputTokens: 2_000, Status: "ok", IsSubagent: true, SubagentName: "探索子任务",
		},
	}

	snap := h.GetSnapshot(ctx)
	if snap.ActiveSession == nil {
		t.Fatal("期望存在活跃会话")
	}
	// 主线程水位严格隔离（50,000 + 1,000 = 51,000）
	if snap.ActiveSession.Context.CurrentTokens != 51_000 {
		t.Fatalf("子 Agent 不得污染主会话上下文水位: got=%d want=51000", snap.ActiveSession.Context.CurrentTokens)
	}
	// 请求明细包含主 + 子共 2 条，且总费用包含子 Agent 请求
	if len(snap.ActiveSession.Requests) != 2 {
		t.Fatalf("期望请求明细包含主+子共 2 条，实际 %d", len(snap.ActiveSession.Requests))
	}
	// 主请求: sonnet 50k*$3/M + 1k*$15/M = 0.165; 子请求: haiku 180k*$0.8/M + 2k*$4/M = 0.152 => 合计 0.317
	if !snap.ActiveSession.Context.HasCost || snap.ActiveSession.Context.EstimatedCostUSD < 0.31 || snap.ActiveSession.Context.EstimatedCostUSD > 0.32 {
		t.Fatalf("总费用应包含子 Agent 请求（约 0.317 USD），实际 %.4f", snap.ActiveSession.Context.EstimatedCostUSD)
	}

	// 额度跨越 80% 触发一次 warn，跨越 95% 升级触发一次 critical，重复推送不再重复告警
	h.SetExternalQuotas(ctx, []domain.QuotaItemView{
		{ID: "q1", Name: "全局日预算", Scope: "global", ProviderKind: "local_budget", Ratio: 0.85, WarnThreshold: 0.80, RedThreshold: 0.95, Status: "warn"},
	})
	h.SetExternalQuotas(ctx, []domain.QuotaItemView{
		{ID: "q1", Name: "全局日预算", Scope: "global", ProviderKind: "local_budget", Ratio: 0.88, WarnThreshold: 0.80, RedThreshold: 0.95, Status: "warn"},
	})
	if len(alertsCh) != 1 || (<-alertsCh).Kind != domain.AlertQuotaWarn {
		t.Fatalf("80%% 预警应仅触发 1 次")
	}

	h.SetExternalQuotas(ctx, []domain.QuotaItemView{
		{ID: "q1", Name: "全局日预算", Scope: "global", ProviderKind: "local_budget", Ratio: 0.97, WarnThreshold: 0.80, RedThreshold: 0.95, Status: "critical"},
	})
	if len(alertsCh) != 1 || (<-alertsCh).Kind != domain.AlertQuotaCritical {
		t.Fatalf("95%% 红线应升级触发 1 次 critical 告警")
	}
}
