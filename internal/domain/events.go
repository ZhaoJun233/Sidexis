package domain

import (
	"context"
	"time"
)

// Adapter 抽象单类 AI Agent 的实时日志采集能力，供 M1 与 M2 统一复用
type Adapter interface {
	Name() string
	Start(ctx context.Context, out chan<- SessionEvent) error
}

// EventType 标识所有适配器向 State Hub 输出的统一领域事件类型
type EventType string

const (
	EventSessionMeta    EventType = "session_meta"
	EventTokenUsage     EventType = "token_usage"
	EventCostState      EventType = "cost_state"
	EventToolCall       EventType = "tool_call"
	EventToolResult     EventType = "tool_result"
	EventSubagentSpawn  EventType = "subagent_spawn"
	EventSubagentUpdate EventType = "subagent_update"
	EventCompact        EventType = "compact"
	EventError          EventType = "error"
	EventUserPrompt     EventType = "user_prompt"
	EventRequestMetric  EventType = "request_metric"
	EventQuotaUpdate    EventType = "quota_update"
)

// SubagentStatus 定义子 Agent 的 5 状态机
type SubagentStatus string

const (
	SubagentRunning           SubagentStatus = "running"
	SubagentWaitingPermission SubagentStatus = "waiting_permission"
	SubagentCompleted         SubagentStatus = "completed"
	SubagentError             SubagentStatus = "error"
	SubagentInterrupted       SubagentStatus = "interrupted"
)

// SessionEvent 是所有数据源适配器输出的标准化强类型事件，不含任何特定 Agent 私有字段
type SessionEvent struct {
	ID         string    `json:"id"`
	Source     string    `json:"source"`
	SessionID  string    `json:"sessionId"`
	SubagentID string    `json:"subagentId,omitempty"`
	Type       EventType `json:"type"`
	Timestamp  time.Time `json:"timestamp"`

	Meta          *SessionMetaPayload   `json:"meta,omitempty"`
	TokenUsage    *TokenUsagePayload    `json:"tokenUsage,omitempty"`
	CostState     *CostStatePayload     `json:"costState,omitempty"`
	ToolCall      *ToolCallPayload      `json:"toolCall,omitempty"`
	ToolResult    *ToolResultPayload    `json:"toolResult,omitempty"`
	Subagent      *SubagentPayload      `json:"subagent,omitempty"`
	Compact       *CompactPayload       `json:"compact,omitempty"`
	Error         *ErrorPayload         `json:"error,omitempty"`
	UserPrompt    *UserPromptPayload    `json:"userPrompt,omitempty"`
	RequestMetric *RequestMetricPayload `json:"requestMetric,omitempty"`
	QuotaUpdate   *QuotaUpdatePayload   `json:"quotaUpdate,omitempty"`
}

// SessionMetaPayload 描述会话的基础元信息与文件路径
type SessionMetaPayload struct {
	Name         string    `json:"name"`
	ExplicitName bool      `json:"explicitName,omitempty"`
	ProjectName  string    `json:"projectName,omitempty"`
	ProjectPath  string    `json:"projectPath"`
	LogPath      string    `json:"logPath"`
	Model        string    `json:"model"`
	LastPrompt   string    `json:"lastPrompt,omitempty"`
	PID          int       `json:"pid,omitempty"`
	Status       string    `json:"status,omitempty"`
	StartedAt    time.Time `json:"startedAt,omitempty"`
}

// TokenUsagePayload 描述单次模型响应的上下文、Token 用量与请求速度指标
type TokenUsagePayload struct {
	RequestID             string `json:"requestId,omitempty"`
	MessageID             string `json:"messageId"`
	Model                 string `json:"model"`
	InputTokens           int64  `json:"inputTokens"`
	CacheCreationTokens   int64  `json:"cacheCreationTokens"`
	CacheReadTokens       int64  `json:"cacheReadTokens"`
	OutputTokens          int64  `json:"outputTokens"`
	ThinkingTokens        int64  `json:"thinkingTokens,omitempty"`
	TTFTMs                int64  `json:"ttftMs,omitempty"`
	TTFTExact             bool   `json:"ttftExact,omitempty"`
	DurationMs            int64  `json:"durationMs,omitempty"`
	ThinkingDurationMs    int64  `json:"thinkingDurationMs,omitempty"`
	ToolStreamMs          int64  `json:"toolStreamMs,omitempty"`
	StopReason            string `json:"stopReason,omitempty"`
	IsError               bool   `json:"isError,omitempty"`
	NativeContextWindow   int    `json:"nativeContextWindow,omitempty"`
	ContextWindowOverride int    `json:"contextWindowOverride,omitempty"`
}

// QuotaPayload 描述来自原生日志 rate_limits 或只读 HTTP 查询的订阅额度更新
type QuotaPayload struct {
	RuleID       string  `json:"ruleId"`
	Name         string  `json:"name"`
	Scope        string  `json:"scope"`
	Provider     string  `json:"provider"`
	Unit         string  `json:"unit"`
	Used         float64 `json:"used"`
	Limit        float64 `json:"limit"`
	Remaining    float64 `json:"remaining"`
	Ratio        float64 `json:"ratio"`
	PlanType     string  `json:"planType,omitempty"`
	ResetAtMs    int64   `json:"resetAtMs,omitempty"`
	Status       string  `json:"status"`
	ErrorMessage string  `json:"errorMessage,omitempty"`
	UpdatedAtMs  int64   `json:"updatedAtMs"`
}

// CostStatePayload 描述数据源原生提供的累计费用、用量汇总与上下文窗口元数据
type CostStatePayload struct {
	Model               string  `json:"model,omitempty"`
	ContextWindow       int     `json:"contextWindow,omitempty"`
	TotalCostUSD        float64 `json:"totalCostUsd"`
	HasUnknownModelCost bool    `json:"hasUnknownModelCost"`
	InputTokens         int64   `json:"inputTokens"`
	OutputTokens        int64   `json:"outputTokens"`
	CacheCreationTokens int64   `json:"cacheCreationTokens"`
	CacheReadTokens     int64   `json:"cacheReadTokens"`
}

// ToolCallPayload 描述一次工具调用发起节点
type ToolCallPayload struct {
	ToolUseID          string `json:"toolUseId"`
	ToolName           string `json:"toolName"`
	Summary            string `json:"summary"`
	RawInput           string `json:"rawInput"`
	IsSubagentLauncher bool   `json:"isSubagentLauncher"`
}

// ToolResultPayload 描述一次工具调用返回结果节点
type ToolResultPayload struct {
	ToolUseID        string `json:"toolUseId"`
	ToolName         string `json:"toolName,omitempty"`
	IsError          bool   `json:"isError"`
	Summary          string `json:"summary"`
	RawOutput        string `json:"rawOutput"`
	LinkedSubagentID string `json:"linkedSubagentId,omitempty"`
	IsAsyncSubagent  bool   `json:"isAsyncSubagent,omitempty"`
}

// SubagentPayload 描述子 Agent 的派生或状态更新信息
type SubagentPayload struct {
	ID            string         `json:"id"`
	ParentID      string         `json:"parentId,omitempty"`
	ToolUseID     string         `json:"toolUseId,omitempty"`
	Name          string         `json:"name"`
	AgentType     string         `json:"agentType"`
	Model         string         `json:"model,omitempty"`
	Description   string         `json:"description,omitempty"`
	ActionSummary string         `json:"actionSummary,omitempty"`
	SpawnDepth    int            `json:"spawnDepth"`
	IsAsync       bool           `json:"isAsync"`
	Status        SubagentStatus `json:"status"`
	StartedAt     time.Time      `json:"startedAt,omitempty"`
	FinishedAt    time.Time      `json:"finishedAt,omitempty"`
}

// CompactPayload 描述一次上下文压缩边界节点
type CompactPayload struct {
	Summary    string `json:"summary"`
	PostTokens int64  `json:"postTokens,omitempty"`
}

// ErrorPayload 描述 API 错误、工具异常或重试信息
type ErrorPayload struct {
	Message      string `json:"message"`
	Detail       string `json:"detail,omitempty"`
	RetryAttempt int    `json:"retryAttempt,omitempty"`
	MaxRetries   int    `json:"maxRetries,omitempty"`
	RetryInMs    int64  `json:"retryInMs,omitempty"`
	IsFatal      bool   `json:"isFatal"`
}

// UserPromptPayload 描述用户输入指令节点
type UserPromptPayload struct {
	Text string `json:"text"`
}

// RequestMetricPayload 描述单次 LLM API 请求的速度、Token 与状态指标（去重后 1:1 映射）
type RequestMetricPayload struct {
	RequestID           string    `json:"requestId"`
	Model               string    `json:"model"`
	StartedAt           time.Time `json:"startedAt,omitempty"`
	CompletedAt         time.Time `json:"completedAt,omitempty"`
	TotalDurationMs     int64     `json:"totalDurationMs"`
	TTFTMs              int64     `json:"ttftMs"`
	TTFTApproximate     bool      `json:"ttftApproximate"`
	ThinkingMs          int64     `json:"thinkingMs,omitempty"`
	ToolStreamMs        int64     `json:"toolStreamMs,omitempty"`
	InputTokens         int64     `json:"inputTokens"`
	CacheCreationTokens int64     `json:"cacheCreationTokens"`
	CacheReadTokens     int64     `json:"cacheReadTokens"`
	OutputTokens        int64     `json:"outputTokens"`
	Status              string    `json:"status"`
	ErrorSummary        string    `json:"errorSummary,omitempty"`
	IsSubagent          bool      `json:"isSubagent"`
	SubagentName        string    `json:"subagentName,omitempty"`
	NativeContextWindow int       `json:"nativeContextWindow,omitempty"`
}

// QuotaUpdatePayload 描述从被动原生日志或外部只读接口获取的额度快照更新
type QuotaUpdatePayload struct {
	AccountID     string  `json:"accountId,omitempty"`
	Account       string  `json:"account,omitempty"`
	Provider      string  `json:"provider,omitempty"`
	Models        string  `json:"models,omitempty"`
	Shared        bool    `json:"shared,omitempty"`
	ID            string  `json:"id"`
	Name          string  `json:"name"`
	Scope         string  `json:"scope"`
	ProviderKind  string  `json:"providerKind"`
	Unit          string  `json:"unit"`
	Used          float64 `json:"used"`
	Limit         float64 `json:"limit"`
	Remaining     float64 `json:"remaining"`
	Ratio         float64 `json:"ratio"`
	ResetAtMs     int64   `json:"resetAtMs,omitempty"`
	WarnThreshold float64 `json:"warnThreshold,omitempty"`
	RedThreshold  float64 `json:"redThreshold,omitempty"`
	Status        string  `json:"status"`
	ErrorMessage  string  `json:"errorMessage,omitempty"`
	UpdatedAtMs   int64   `json:"updatedAtMs"`
}
