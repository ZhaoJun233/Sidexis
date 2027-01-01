package mock

import (
	"context"
	"fmt"
	"time"

	"github.com/ZhaoJun233/sidexis/internal/domain"
)

// Options 配置确定性 Mock 回放器参数
type Options struct {
	// StepInterval 控制每个回放阶段之间的时间间隔，默认 1600ms
	StepInterval time.Duration
	// Loop 为 true 时在一轮演示结束后自动循环（带冷却间隔）
	Loop bool
}

// Adapter 提供确定性多阶段回放，完整演示绿→黄→红水位、压缩重置、5状态子Agent与告警联动
type Adapter struct {
	opts Options
}

// NewAdapter 创建 Mock 回放适配器
func NewAdapter(opts Options) *Adapter {
	if opts.StepInterval <= 0 {
		opts.StepInterval = 1600 * time.Millisecond
	}
	return &Adapter{opts: opts}
}

// Name 返回适配器名称
func (a *Adapter) Name() string {
	return "mock"
}

// Start 按确定性时间轴向 State Hub 推送完整演示事件流
func (a *Adapter) Start(ctx context.Context, out chan<- domain.SessionEvent) error {
	round := 0
	for {
		round++
		steps := buildScenarioSteps(round)
		for idx, batch := range steps {
			if idx > 0 {
				timer := time.NewTimer(a.opts.StepInterval)
				select {
				case <-ctx.Done():
					timer.Stop()
					return nil
				case <-timer.C:
				}
			}
			now := time.Now()
			for _, ev := range batch {
				ev.AdapterKind, ev.SourceID, ev.IsMock = "mock", "mock", true
				ev.Timestamp = now
				if ev.Meta != nil && ev.Meta.StartedAt.IsZero() {
					ev.Meta.StartedAt = now
				}
				if ev.Subagent != nil && ev.Subagent.StartedAt.IsZero() {
					ev.Subagent.StartedAt = now
				}
				if ev.RequestMetric != nil {
					ev.RequestMetric.CompletedAt = now
					if ev.RequestMetric.TotalDurationMs > 0 {
						ev.RequestMetric.StartedAt = now.Add(-time.Duration(ev.RequestMetric.TotalDurationMs) * time.Millisecond)
					}
				}
				if ev.QuotaUpdate != nil {
					stampQuota(ev.QuotaUpdate, now)
				}
				select {
				case out <- ev:
				case <-ctx.Done():
					return nil
				}
			}
		}

		if !a.opts.Loop {
			<-ctx.Done()
			return nil
		}

		cooldown := time.NewTimer(replayPause(a.opts.StepInterval))
		select {
		case <-ctx.Done():
			cooldown.Stop()
			return nil
		case <-cooldown.C:
		}
	}
}

// 剧本中的重置偏移以秒计；历史余量的有效期从上次成功采集起算。
func stampQuota(q *domain.QuotaUpdatePayload, now time.Time) {
	observed := now
	switch q.ID {
	case "mock:primary:week":
		observed = now.Add(-12 * time.Minute)
	case "mock:second:5h":
		observed = now.Add(-18 * time.Minute)
	case "mock:relay:balance":
		observed = now.Add(-4 * time.Minute)
	}
	q.UpdatedAtMs = observed.UnixMilli()
	q.ExpiresAtMs = observed.Add(15 * time.Minute).UnixMilli()
	if q.ResetAtMs > 0 {
		q.ResetAtMs = now.Add(time.Duration(q.ResetAtMs) * time.Second).UnixMilli()
	}
	q.ValueState = domain.QuotaValueRatio
	q.LastAttemptAtMs = q.UpdatedAtMs
	q.AttemptState = domain.QuotaAttemptOK
	if q.ID == "mock:relay:balance" {
		q.LastAttemptAtMs = now.UnixMilli()
		q.AttemptState = domain.QuotaAttemptFailed
		q.ErrorCode, q.ErrorMessage, q.ConsecutiveErrors = "timeout", "余额查询超时", 2
	}
}

func buildScenarioSteps(round int) [][]domain.SessionEvent {
	primaryID := "mock-session-sidexis"
	bgID := "mock-session-research"
	prefix := fmt.Sprintf("r%d-", round)

	steps := [][]domain.SessionEvent{
		// 第 1 阶段：主会话启动（绿色安全水位 32%）+ 用户指令 + 工具读取
		{
			{
				ID:        prefix + "meta-1",
				Source:    "mock",
				SessionID: primaryID,
				Type:      domain.EventSessionMeta,
				Meta: &domain.SessionMetaPayload{
					Name:        "Sidexis 侧边栏开发",
					ProjectPath: `C:\Users\dev\workspace\Sidexis`,
					LogPath:     `C:\Users\dev\.claude\projects\Sidexis\mock-session-sidexis.jsonl`,
					Model:       "claude-sonnet-4-5",
					Status:      "busy",
				},
			},
			{
				ID:        prefix + "prompt-1",
				Source:    "mock",
				SessionID: primaryID,
				Type:      domain.EventUserPrompt,
				UserPrompt: &domain.UserPromptPayload{
					Text: "检查增量日志解析器并验证 Windows 符号链接监听与隐私脱敏规则",
				},
			},
			{
				ID:        prefix + "usage-1",
				Source:    "mock",
				SessionID: primaryID,
				Type:      domain.EventTokenUsage,
				TokenUsage: &domain.TokenUsagePayload{
					MessageID:           prefix + "msg-1",
					Model:               "claude-sonnet-4-5",
					InputTokens:         18_000,
					CacheCreationTokens: 12_000,
					CacheReadTokens:     32_000,
					OutputTokens:        2_000,
				},
			},
			{
				ID:        prefix + "req-1",
				Source:    "mock",
				SessionID: primaryID,
				Type:      domain.EventRequestMetric,
				RequestMetric: &domain.RequestMetricPayload{
					RequestID:           prefix + "req-1",
					Model:               "claude-sonnet-4-5",
					TotalDurationMs:     14_200,
					TTFTMs:              1_150,
					TTFTApproximate:     false,
					ThinkingMs:          3_800,
					ToolStreamMs:        1_900,
					InputTokens:         18_000,
					CacheCreationTokens: 12_000,
					CacheReadTokens:     32_000,
					OutputTokens:        2_000,
					Status:              "ok",
				},
			},
			{
				ID:        prefix + "quota-primary",
				Source:    "mock",
				SessionID: primaryID,
				Type:      domain.EventQuotaUpdate,
				QuotaUpdate: &domain.QuotaUpdatePayload{
					ID:            "mock:primary:5h",
					Name:          "5 小时",
					Provider:      "OpenAI / Codex",
					Account:       "工作",
					AccountID:     "demo01",
					Models:        "GPT-5、GPT-5 mini",
					Shared:        true,
					Scope:         "mock",
					ProviderKind:  "subscription",
					Unit:          "percent",
					Used:          42,
					Limit:         100,
					Remaining:     58,
					Ratio:         0.42,
					ResetAtMs:     8_100, // 2h15m 后重置
					WarnThreshold: 0.80,
					RedThreshold:  0.95,
					Status:        "ok",
				},
			},
			{
				ID: prefix + "quota-week", Source: "mock", SessionID: primaryID, Type: domain.EventQuotaUpdate,
				QuotaUpdate: &domain.QuotaUpdatePayload{
					ID: "mock:primary:week", ProviderKind: "subscription", Scope: "mock",
					Provider: "OpenAI / Codex", Account: "工作", AccountID: "demo01", Name: "每周",
					Unit: "percent", Used: 27, Limit: 100, Remaining: 73, Ratio: .27, ResetAtMs: 259200,
				},
			},
			{
				ID: prefix + "quota-personal", Source: "mock", SessionID: primaryID, Type: domain.EventQuotaUpdate,
				QuotaUpdate: &domain.QuotaUpdatePayload{
					ID: "mock:second:5h", ProviderKind: "subscription", Scope: "mock",
					Provider: "OpenAI / Codex", Account: "个人", AccountID: "demo02", Name: "5 小时",
					Unit: "percent", Used: 14, Limit: 100, Remaining: 86, Ratio: .14, ResetAtMs: 13500,
				},
			},
			{
				ID: prefix + "quota-team", Source: "mock", SessionID: primaryID, Type: domain.EventQuotaUpdate,
				QuotaUpdate: &domain.QuotaUpdatePayload{
					ID: "mock:team:week", ProviderKind: "subscription", Scope: "mock",
					Provider: "Claude", Account: "团队", AccountID: "demo03", Name: "每周",
					Unit: "percent", Used: 62, Limit: 100, Remaining: 38, Ratio: .62, ResetAtMs: 172800,
				},
			},
			{
				ID: prefix + "quota-relay", Source: "mock", SessionID: primaryID, Type: domain.EventQuotaUpdate,
				QuotaUpdate: &domain.QuotaUpdatePayload{
					ID: "mock:relay:balance", ProviderKind: "new_api", Scope: "mock", Name: "中转余额",
					Unit: "usd", Used: 12, Limit: 50, Remaining: 38, Ratio: .24,
				},
			},
			{
				ID:        prefix + "quota-budget",
				Source:    "mock",
				SessionID: primaryID,
				Type:      domain.EventQuotaUpdate,
				QuotaUpdate: &domain.QuotaUpdatePayload{
					ID:            "mock:global:daily",
					Name:          "全局日费用预算",
					Scope:         "mock",
					ProviderKind:  "local_budget",
					Unit:          "usd",
					Used:          6.40,
					Limit:         15.0,
					Remaining:     8.60,
					Ratio:         6.40 / 15.0,
					ResetAtMs:     28_800, // 8h 后重置
					WarnThreshold: 0.80,
					RedThreshold:  0.95,
					Status:        "ok",
				},
			},
			{
				ID:        prefix + "tc-1",
				Source:    "mock",
				SessionID: primaryID,
				Type:      domain.EventToolCall,
				ToolCall: &domain.ToolCallPayload{
					ToolUseID: prefix + "tu-1",
					ToolName:  "Read",
					Summary:   `internal/ingestion/watcher.go`,
					RawInput:  `{"file_path":"C:\\Users\\dev\\workspace\\Sidexis\\internal\\ingestion\\watcher.go","token":"sk-ant-mock1234567890abcdef"}`,
				},
			},
			{
				ID:        prefix + "tr-1",
				Source:    "mock",
				SessionID: primaryID,
				Type:      domain.EventToolResult,
				ToolResult: &domain.ToolResultPayload{
					ToolUseID: prefix + "tu-1",
					ToolName:  "Read",
					Summary:   "读取完成（168 行）",
					RawOutput: "ResolveRealPath 已接入 filepath.EvalSymlinks，Authorization: Bearer mockSecretToken998877",
				},
			},
		},

		// 第 2 阶段：派生异步子 Agent（层级 1 与层级 2），并建立后台未知模型会话
		{
			{
				ID:         prefix + "sub-1-spawn",
				Source:     "mock",
				SessionID:  primaryID,
				SubagentID: "agent-explore-1",
				Type:       domain.EventSubagentSpawn,
				Subagent: &domain.SubagentPayload{
					ID:            "agent-explore-1",
					Name:          "扫描 Claude Code 日志 Schema",
					AgentType:     "Explore",
					Model:         "claude-haiku-4-5",
					ActionSummary: "Grep: compact_boundary",
					SpawnDepth:    1,
					IsAsync:       true,
					Status:        domain.SubagentRunning,
				},
			},
			{
				ID:         prefix + "sub-2-spawn",
				Source:     "mock",
				SessionID:  primaryID,
				SubagentID: "agent-verify-2",
				Type:       domain.EventSubagentSpawn,
				Subagent: &domain.SubagentPayload{
					ID:            "agent-verify-2",
					ParentID:      "agent-explore-1",
					Name:          "执行边界单测与竞态检测",
					AgentType:     "Verify",
					Model:         "claude-sonnet-4-5",
					ActionSummary: "Bash: go test -race ./...",
					SpawnDepth:    2,
					IsAsync:       true,
					Status:        domain.SubagentRunning,
				},
			},
			{
				ID:        prefix + "bg-meta",
				Source:    "mock",
				SessionID: bgID,
				Type:      domain.EventSessionMeta,
				Meta: &domain.SessionMetaPayload{
					Name:        "自定义中转模型压测",
					ProjectPath: `D:\Users\dev\labs\relay-bench`,
					LogPath:     `D:\Users\dev\.claude\projects\relay-bench\mock-session-research.jsonl`,
					Model:       "custom-relay/unknown-neon",
					Status:      "busy",
				},
			},
			{
				ID:        prefix + "bg-usage",
				Source:    "mock",
				SessionID: bgID,
				Type:      domain.EventTokenUsage,
				TokenUsage: &domain.TokenUsagePayload{
					MessageID:           prefix + "bg-msg-1",
					Model:               "custom-relay/unknown-neon",
					InputTokens:         40_000,
					CacheCreationTokens: 0,
					CacheReadTokens:     0,
					OutputTokens:        4_000,
				},
			},
			{
				ID:        prefix + "bg-req-1",
				Source:    "mock",
				SessionID: bgID,
				Type:      domain.EventRequestMetric,
				RequestMetric: &domain.RequestMetricPayload{
					RequestID:       prefix + "bg-req-1",
					Model:           "custom-relay/unknown-neon",
					TotalDurationMs: 18_400,
					TTFTMs:          0,
					TTFTApproximate: true, // 纯 text 块无法反推真实 TTFT，诚实标注近似/未知
					InputTokens:     40_000,
					OutputTokens:    4_000,
					Status:          "ok",
				},
			},
			{
				ID:         prefix + "sub-1-req",
				Source:     "mock",
				SessionID:  primaryID,
				SubagentID: "agent-explore-1",
				Type:       domain.EventRequestMetric,
				RequestMetric: &domain.RequestMetricPayload{
					RequestID:           prefix + "sub-1-req",
					Model:               "claude-haiku-4-5",
					TotalDurationMs:     4_200,
					TTFTMs:              480,
					TTFTApproximate:     false,
					ToolStreamMs:        1_100,
					InputTokens:         6_400,
					CacheCreationTokens: 0,
					CacheReadTokens:     18_000,
					OutputTokens:        760,
					Status:              "ok",
					IsSubagent:          true,
					SubagentName:        "扫描 Claude Code 日志 Schema",
				},
			},
		},

		// 第 3 阶段：水位进入黄色预警（71%）+ 子 Agent 工具动作 + 待审批态展示
		{
			{
				ID:        prefix + "usage-2",
				Source:    "mock",
				SessionID: primaryID,
				Type:      domain.EventTokenUsage,
				TokenUsage: &domain.TokenUsagePayload{
					MessageID:           prefix + "msg-2",
					Model:               "claude-sonnet-4-5",
					InputTokens:         24_000,
					CacheCreationTokens: 16_000,
					CacheReadTokens:     98_000,
					OutputTokens:        4_000,
				},
			},
			{
				ID:        prefix + "req-2",
				Source:    "mock",
				SessionID: primaryID,
				Type:      domain.EventRequestMetric,
				RequestMetric: &domain.RequestMetricPayload{
					RequestID:           prefix + "req-2",
					Model:               "claude-sonnet-4-5",
					TotalDurationMs:     22_600,
					TTFTMs:              0,
					TTFTApproximate:     true, // 纯 text 响应无法剥离精确 TTFT，演示 ~ 近似吐字速率
					InputTokens:         24_000,
					CacheCreationTokens: 16_000,
					CacheReadTokens:     98_000,
					OutputTokens:        4_000,
					Status:              "ok",
				},
			},
			{
				ID:         prefix + "sub-1-tc",
				Source:     "mock",
				SessionID:  primaryID,
				SubagentID: "agent-explore-1",
				Type:       domain.EventToolCall,
				ToolCall: &domain.ToolCallPayload{
					ToolUseID: prefix + "tu-sub-1",
					ToolName:  "Grep",
					Summary:   "搜索 subagents/*.meta.json 解析引用",
					RawInput:  `{"pattern":"ParseSubagentMeta","path":"internal/ingestion"}`,
				},
			},
			{
				ID:         prefix + "sub-2-wait",
				Source:     "mock",
				SessionID:  primaryID,
				SubagentID: "agent-verify-2",
				Type:       domain.EventSubagentUpdate,
				Subagent: &domain.SubagentPayload{
					ID:            "agent-verify-2",
					ActionSummary: "等待用户审批 Bash 执行权限",
					Status:        domain.SubagentWaitingPermission,
				},
			},
		},

		// 第 4 阶段：水位跨越红线（84%）触发红线告警 + 后台会话触发报错角标
		{
			{
				ID:        prefix + "usage-3",
				Source:    "mock",
				SessionID: primaryID,
				Type:      domain.EventTokenUsage,
				TokenUsage: &domain.TokenUsagePayload{
					MessageID:           prefix + "msg-3",
					Model:               "claude-sonnet-4-5",
					InputTokens:         26_000,
					CacheCreationTokens: 20_000,
					CacheReadTokens:     116_000,
					OutputTokens:        6_000,
				},
			},
			{
				ID:        prefix + "req-3",
				Source:    "mock",
				SessionID: primaryID,
				Type:      domain.EventRequestMetric,
				RequestMetric: &domain.RequestMetricPayload{
					RequestID:           prefix + "req-3",
					Model:               "claude-sonnet-4-5",
					TotalDurationMs:     24_500,
					TTFTMs:              1_620,
					TTFTApproximate:     false,
					ThinkingMs:          6_400,
					ToolStreamMs:        3_100,
					InputTokens:         26_000,
					CacheCreationTokens: 20_000,
					CacheReadTokens:     116_000,
					OutputTokens:        6_000,
					Status:              "ok",
				},
			},
			{
				ID:        prefix + "quota-primary-warn",
				Source:    "mock",
				SessionID: primaryID,
				Type:      domain.EventQuotaUpdate,
				QuotaUpdate: &domain.QuotaUpdatePayload{
					ID:            "mock:primary:5h",
					Name:          "5 小时",
					Provider:      "OpenAI / Codex",
					Account:       "工作",
					AccountID:     "demo01",
					Models:        "GPT-5、GPT-5 mini",
					Shared:        true,
					Scope:         "mock",
					ProviderKind:  "subscription",
					Unit:          "percent",
					Used:          83,
					Limit:         100,
					Remaining:     17,
					Ratio:         0.83,
					ResetAtMs:     7_200,
					WarnThreshold: 0.80,
					RedThreshold:  0.95,
					Status:        "warn",
				},
			},
			{
				ID:        prefix + "bg-err",
				Source:    "mock",
				SessionID: bgID,
				Type:      domain.EventError,
				Error: &domain.ErrorPayload{
					Message:      "429 Too Many Requests，正在自动退避重试",
					Detail:       `{"status":429,"retry_after":5}`,
					RetryAttempt: 1,
					MaxRetries:   5,
					RetryInMs:    5000,
				},
			},
		},

		// 第 5 阶段：子 Agent 1 完成、子 Agent 2 报错常驻 + 触发真实压缩分割线重置水位至 27%
		{
			{
				ID:         prefix + "sub-1-done",
				Source:     "mock",
				SessionID:  primaryID,
				SubagentID: "agent-explore-1",
				Type:       domain.EventSubagentUpdate,
				Subagent: &domain.SubagentPayload{
					ID:            "agent-explore-1",
					ActionSummary: "Schema 对齐核验完毕（30s 后自动归档）",
					Status:        domain.SubagentCompleted,
				},
			},
			{
				ID:         prefix + "sub-2-err",
				Source:     "mock",
				SessionID:  primaryID,
				SubagentID: "agent-verify-2",
				Type:       domain.EventSubagentUpdate,
				Subagent: &domain.SubagentPayload{
					ID:            "agent-verify-2",
					ActionSummary: "检测到模拟构建异常（常驻主列表等待确认忽略）",
					Status:        domain.SubagentError,
				},
			},
			{
				ID: prefix + "sub-interrupted", Source: "mock", SessionID: primaryID, SubagentID: "agent-stopped", Type: domain.EventSubagentUpdate,
				Subagent: &domain.SubagentPayload{ID: "agent-stopped", Name: "索引扫描", ActionSummary: "模拟任务中断", Status: domain.SubagentInterrupted},
			},
			{
				ID:        prefix + "compact-1",
				Source:    "mock",
				SessionID: primaryID,
				Type:      domain.EventCompact,
				Compact: &domain.CompactPayload{
					Summary: "已执行上下文压缩（Compact Boundary），红线告警周期已重置",
				},
			},
			{
				ID:        prefix + "usage-4",
				Source:    "mock",
				SessionID: primaryID,
				Type:      domain.EventTokenUsage,
				TokenUsage: &domain.TokenUsagePayload{
					MessageID:           prefix + "msg-4",
					Model:               "claude-sonnet-4-5",
					InputTokens:         12_000,
					CacheCreationTokens: 8_000,
					CacheReadTokens:     32_000,
					OutputTokens:        2_000,
				},
			},
		},
	}

	// 前四阶段逐步补齐请求窗口。失败同时写入日志和请求，交由正式分类器归类。
	samples := []struct {
		ms              int64
		status, message string
	}{
		{3100, "ok", ""}, {5700, "ok", ""}, {820, "rate_limited", "HTTP 429 Too Many Requests，退避后重试"}, {6800, "ok", ""},
		{9400, "ok", ""}, {36800, "error", "日志索引查询 timeout，缩小扫描范围"}, {7200, "ok", ""}, {4900, "ok", ""},
		{2100, "error", "go test: exit status 1，增量解析断言失败"}, {8600, "ok", ""}, {1150, "error", "Bash: permission denied，改用只读检查"}, {4300, "ok", ""},
		{12600, "ok", ""}, {16500, "ok", ""}, {9800, "ok", ""}, {19100, "ok", ""}, {1560, "error", "context_length_exceeded，准备压缩日志上下文"},
	}
	for i, sample := range samples {
		stage := min(i/4, 3)
		id := fmt.Sprintf("%scheck-%02d", prefix, i+1)
		rm := &domain.RequestMetricPayload{RequestID: id, Model: "claude-sonnet-4-5", TotalDurationMs: sample.ms, Status: sample.status, ErrorSummary: sample.message}
		if sample.message == "" {
			rm.TTFTMs = 320 + sample.ms/20
			rm.InputTokens, rm.CacheReadTokens, rm.OutputTokens = 1200+int64(i)*180, 6400+int64(i)*900, sample.ms/12
		} else {
			steps[stage] = append(steps[stage], domain.SessionEvent{ID: id + "-error", Source: "mock", SessionID: primaryID, Type: domain.EventError, Error: &domain.ErrorPayload{Message: sample.message}})
		}
		steps[stage] = append(steps[stage], domain.SessionEvent{ID: id, Source: "mock", SessionID: primaryID, Type: domain.EventRequestMetric, RequestMetric: rm})
	}
	return steps
}

func replayPause(interval time.Duration) time.Duration { return max(35*time.Second, interval*3) }
