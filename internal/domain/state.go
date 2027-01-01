package domain

import "time"

// AppSnapshot 是推送给前端的完整只读视图快照
type AppSnapshot struct {
	ViewGeneration   uint64           `json:"viewGeneration"`
	GeneratedAtMs    int64            `json:"generatedAtMs"`
	ActiveSessionID  string           `json:"activeSessionId"`
	Pinned           bool             `json:"pinned"`
	MockActive       bool             `json:"mockActive"`
	WideMode         bool             `json:"wideMode"`
	Sessions         []SessionSummary `json:"sessions"`
	ActiveSession    *SessionView     `json:"activeSession"`
	Quotas           []QuotaItemView  `json:"quotas"`
	DiscoverySummary DiscoverySummary `json:"discoverySummary"`
	Rules            *AgentRulesView  `json:"rules,omitempty"`
	Config           ConfigSummary    `json:"config"`
}

// AgentRulesView 描述全局目录与当前会话工作区中常见 Agent 规则文件的纯只读识别结果
type AgentRulesView struct {
	GlobalCount    int      `json:"globalCount"`
	WorkspaceCount int      `json:"workspaceCount"`
	GlobalFiles    []string `json:"globalFiles,omitempty"`
	WorkspaceFiles []string `json:"workspaceFiles,omitempty"`
	CheckedAtMs    int64    `json:"checkedAtMs,omitempty"`
}

// DiscoverySummary 汇总本机静默自动探测结果，驱动顶栏设置图标柔和角标
type DiscoverySummary struct {
	PendingImportCount int   `json:"pendingImportCount"`
	ScannedAtMs        int64 `json:"scannedAtMs"`
}

// AgentDiscoveryStatus 描述本机自动探测候选的 5 态差异状态
type AgentDiscoveryStatus string

const (
	DiscoveryAvailable          AgentDiscoveryStatus = "available"
	DiscoveryConfiguredDisabled AgentDiscoveryStatus = "configured_disabled"
	DiscoveryConfigured         AgentDiscoveryStatus = "configured"
	DiscoverySharedLogPool      AgentDiscoveryStatus = "shared_log_pool"
	DiscoveryUnsupported        AgentDiscoveryStatus = "unsupported"
)

// DiscoveredAgentView 描述单条本机自动识别出的 Agent 候选视图
type DiscoveredAgentView struct {
	CandidateID      string               `json:"candidateId"`
	Kind             string               `json:"kind"`
	DisplayName      string               `json:"displayName"`
	SuggestedName    string               `json:"suggestedName"`
	Supported        bool                 `json:"supported"`
	StorageFormat    string               `json:"storageFormat"`
	DetectedPath     string               `json:"detectedPath"`
	RealLogPath      string               `json:"realLogPath"`
	IsSymlink        bool                 `json:"isSymlink"`
	CLIInstalled     bool                 `json:"cliInstalled"`
	SessionFileCount int                  `json:"sessionFileCount"`
	LastActiveMs     int64                `json:"lastActiveMs,omitempty"`
	Status           AgentDiscoveryStatus `json:"status"`
	MatchedAgentID   string               `json:"matchedAgentId,omitempty"`
	MatchedAgentName string               `json:"matchedAgentName,omitempty"`
	SharedWithLabel  string               `json:"sharedWithLabel,omitempty"`
}

// HiddenSessionView 描述已隐藏会话列表项，供设置页恢复展示
type HiddenSessionView struct {
	SessionID  string `json:"sessionId"`
	Name       string `json:"name"`
	Source     string `json:"source"`
	HiddenAtMs int64  `json:"hiddenAtMs"`
}

// AgentSourceConfig 描述用户配置的单个可观测 AI Agent 数据源
type AgentSourceConfig struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Kind    string `json:"kind"`
	LogDir  string `json:"logDir"`
	Enabled bool   `json:"enabled"`
}

// ModelPricingRule 描述单条自定义模型单价规则（按子串忽略大小写匹配，顺序确定）
type ModelPricingRule struct {
	Pattern           string  `json:"pattern"`
	InputPerMTok      float64 `json:"inputPerMTok"`
	CacheWritePerMTok float64 `json:"cacheWritePerMTok"`
	CacheReadPerMTok  float64 `json:"cacheReadPerMTok"`
	OutputPerMTok     float64 `json:"outputPerMTok"`
}

// QuotaRuleSummary 是推送给前端的额度/预算规则摘要，严禁包含任何明文或密文凭据
type QuotaRuleSummary struct {
	ID            string  `json:"id"`
	Name          string  `json:"name"`
	Enabled       bool    `json:"enabled"`
	Scope         string  `json:"scope"`
	Kind          string  `json:"kind"`
	Endpoint      string  `json:"endpoint,omitempty"`
	AuthHeader    string  `json:"authHeader,omitempty"`
	SecretEnv     string  `json:"secretEnv,omitempty"`
	RepairReason  string  `json:"repairReason,omitempty"`
	HasSecret     bool    `json:"hasSecret"`
	UsedPath      string  `json:"usedPath,omitempty"`
	LimitPath     string  `json:"limitPath,omitempty"`
	RemainingPath string  `json:"remainingPath,omitempty"`
	ResetAtPath   string  `json:"resetAtPath,omitempty"`
	BudgetPeriod  string  `json:"budgetPeriod,omitempty"`
	BudgetMetric  string  `json:"budgetMetric,omitempty"`
	BudgetLimit   float64 `json:"budgetLimit,omitempty"`
	WarnThreshold float64 `json:"warnThreshold"`
	RedThreshold  float64 `json:"redThreshold"`
}

// WebDAVSyncSummary 是推送给前端的通用 WebDAV 配置同步摘要，严禁包含明文或 DPAPI 密文密码
type WebDAVSyncSummary struct {
	Endpoint       string `json:"endpoint,omitempty"`
	RemotePath     string `json:"remotePath,omitempty"`
	Username       string `json:"username,omitempty"`
	SecretEnv      string `json:"secretEnv,omitempty"`
	HasPassword    bool   `json:"hasPassword"`
	LastSyncAtMs   int64  `json:"lastSyncAtMs,omitempty"`
	LastSyncAction string `json:"lastSyncAction,omitempty"`
}

// WebDAVSyncResult 描述单次通用 WebDAV 测试连接、上传或拉取合并的非敏感反馈摘要
type WebDAVSyncResult struct {
	Action             string `json:"action"`
	RemotePath         string `json:"remotePath,omitempty"`
	SyncedAtMs         int64  `json:"syncedAtMs,omitempty"`
	StrippedSecrets    int    `json:"strippedSecrets,omitempty"`
	SkippedUnsafeItems int    `json:"skippedUnsafeItems,omitempty"`
	PausedQuotaCount   int    `json:"pausedQuotaCount"`
	MergedQuotaCount   int    `json:"mergedQuotaCount,omitempty"`
	MergedPricingCount int    `json:"mergedPricingCount,omitempty"`
	MergedWindowCount  int    `json:"mergedWindowCount,omitempty"`
	Message            string `json:"message"`
}

// AutoStartState 只投影启动项归属，不包含路径。
type AutoStartState string

const (
	AutoStartOwned      AutoStartState = "owned"
	AutoStartAbsent     AutoStartState = "absent"
	AutoStartConflict   AutoStartState = "conflict"
	AutoStartUnreadable AutoStartState = "unreadable"
)

func (s AutoStartState) ReadOnly() bool { return s == AutoStartConflict || s == AutoStartUnreadable }

// ConfigSummary 汇总前端渲染和设置页所需的当前偏好配置
type ConfigSummary struct {
	Subscriptions        []SubscriptionAccount `json:"subscriptions,omitempty"`
	Agents               []AgentSourceConfig   `json:"agents"`
	HiddenSessions       []HiddenSessionView   `json:"hiddenSessions"`
	WarnThreshold        float64               `json:"warnThreshold"`
	RedThreshold         float64               `json:"redThreshold"`
	ModelWindowOverrides map[string]int        `json:"modelWindowOverrides"`
	CustomPricing        []ModelPricingRule    `json:"customPricing"`
	Currency             string                `json:"currency"`
	ExchangeRate         float64               `json:"exchangeRate"`
	QuotaRules           []QuotaRuleSummary    `json:"quotaRules"`
	QuotaAutoPollEnabled bool                  `json:"quotaAutoPollEnabled"`
	QuotaPollIntervalSec int                   `json:"quotaPollIntervalSec"`
	WebDAVSync           WebDAVSyncSummary     `json:"webdavSync"`
	BackdropMode         string                `json:"backdropMode"`
	Theme                string                `json:"theme"`
	AlwaysOnTop          bool                  `json:"alwaysOnTop"`
	DND                  bool                  `json:"dnd"`
	PrivacyMode          bool                  `json:"privacyMode"`
	HideCost             bool                  `json:"hideCost"`
	Collapsed            bool                  `json:"collapsed"`
	DockEdge             string                `json:"dockEdge"`
	Hotkey               string                `json:"hotkey"`
	AutoStartState       AutoStartState        `json:"autoStartState,omitempty"`
	AutoStart            bool                  `json:"autoStart"`
	MockMode             bool                  `json:"mockMode"`
}

// SessionSummary 用于顶部多会话分组下拉列表及后台告警角标展示
type SessionSummary struct {
	ID               string  `json:"id"`
	Source           string  `json:"source"`
	Name             string  `json:"name"`
	DefaultName      string  `json:"defaultName,omitempty"`
	HasCustomName    bool    `json:"hasCustomName,omitempty"`
	ProjectName      string  `json:"projectName,omitempty"`
	ProjectPath      string  `json:"projectPath"`
	Model            string  `json:"model"`
	Status           string  `json:"status"`
	CurrentTokens    int64   `json:"currentTokens"`
	WindowTokens     int     `json:"windowTokens"`
	ContextRatio     float64 `json:"contextRatio"`
	AlertLevel       string  `json:"alertLevel"`
	RunningSubagents int     `json:"runningSubagents"`
	UpdatedAtMs      int64   `json:"updatedAtMs"`
}

// SessionView 是当前聚焦会话的完整观测详情
type SessionView struct {
	AdapterKind            string              `json:"-"`
	SourceID               string              `json:"-"`
	IsMock                 bool                `json:"-"`
	SourceKind             SourceKind          `json:"sourceKind,omitempty"`
	ID                     string              `json:"id"`
	Source                 string              `json:"source"`
	Name                   string              `json:"name"`
	DefaultName            string              `json:"defaultName,omitempty"`
	HasCustomName          bool                `json:"hasCustomName,omitempty"`
	ProjectPath            string              `json:"projectPath"`
	LogPath                string              `json:"logPath"`
	Model                  string              `json:"model"`
	Status                 string              `json:"status"`
	StartedAtMs            int64               `json:"startedAtMs"`
	UpdatedAtMs            int64               `json:"updatedAtMs"`
	Context                ContextMeterView    `json:"context"`
	Speed                  SpeedSummaryView    `json:"speed"`
	Subagents              []SubagentView      `json:"subagents"`
	ArchivedSubagents      []SubagentView      `json:"archivedSubagents"`
	Logs                   []LogEntry          `json:"logs"`
	Requests               []RequestMetricView `json:"requests"`
	PendingPermissionCount int                 `json:"pendingPermissionCount"`
	ErrorCount             int                 `json:"errorCount"`
}

// ContextMeterView 描述顶部上下文水位进度条与次级用量信息行
type ContextMeterView struct {
	CurrentTokens            int64   `json:"currentTokens"`
	WindowTokens             int     `json:"windowTokens"`
	Ratio                    float64 `json:"ratio"`
	Level                    string  `json:"level"`
	WarnThreshold            float64 `json:"warnThreshold"`
	RedThreshold             float64 `json:"redThreshold"`
	TokensSaturated          bool    `json:"tokensSaturated,omitempty"`
	TotalInputTokens         int64   `json:"totalInputTokens"`
	TotalOutputTokens        int64   `json:"totalOutputTokens"`
	TotalCacheCreationTokens int64   `json:"totalCacheCreationTokens"`
	TotalCacheReadTokens     int64   `json:"totalCacheReadTokens"`
	CacheHitRate             float64 `json:"cacheHitRate"`
	EstimatedCostUSD         float64 `json:"estimatedCostUsd"`
	HasCost                  bool    `json:"hasCost"`
	CompactCount             int     `json:"compactCount"`
	WindowOverride           int     `json:"windowOverride"`
}

// SubagentView 描述中部面板单个子 Agent 卡片状态
type SubagentView struct {
	ID            string         `json:"id"`
	ParentID      string         `json:"parentId,omitempty"`
	ToolUseID     string         `json:"toolUseId,omitempty"`
	Name          string         `json:"name"`
	AgentType     string         `json:"agentType"`
	Model         string         `json:"model,omitempty"`
	ActionSummary string         `json:"actionSummary"`
	SpawnDepth    int            `json:"spawnDepth"`
	IsAsync       bool           `json:"isAsync"`
	Status        SubagentStatus `json:"status"`
	StartedAtMs   int64          `json:"startedAtMs"`
	UpdatedAtMs   int64          `json:"updatedAtMs"`
	FinishedAtMs  int64          `json:"finishedAtMs,omitempty"`
	DurationMs    int64          `json:"durationMs"`
	Archived      bool           `json:"archived"`
}

// LogEntry 描述底部精简日志流的单个高信噪比节点
type LogEntry struct {
	SourceID      string        `json:"-"`
	SourceKind    SourceKind    `json:"sourceKind,omitempty"`
	AdapterKind   string        `json:"-"`
	IsMock        bool          `json:"-"`
	ErrorCategory ErrorCategory `json:"errorCategory,omitempty"`
	ID            string        `json:"id"`
	Kind          string        `json:"kind"`
	TimestampMs   int64         `json:"timestampMs"`
	SubagentID    string        `json:"subagentId,omitempty"`
	SubagentName  string        `json:"subagentName,omitempty"`
	Title         string        `json:"title"`
	Summary       string        `json:"summary"`
	Detail        string        `json:"detail,omitempty"`
	RawPayload    string        `json:"rawPayload,omitempty"`
	ToolUseID     string        `json:"toolUseId,omitempty"`
	ToolName      string        `json:"toolName,omitempty"`
	IsError       bool          `json:"isError"`
}

// AlertKind 定义分级通知告警类别
type AlertKind string

const (
	AlertRedline           AlertKind = "redline"
	AlertError             AlertKind = "error"
	AlertWaitingPermission AlertKind = "waiting_permission"
	AlertSubagentDone      AlertKind = "subagent_done"
	AlertQuotaWarn         AlertKind = "quota_warn"
	AlertQuotaCritical     AlertKind = "quota_critical"
)

// SubscriptionAccount 用本地随机标识区分同一平台的账号，不关联会话。
type SubscriptionAccount struct {
	ID       string `json:"id"`
	Provider string `json:"provider"`
	Account  string `json:"account"`
	Linked   bool   `json:"linked,omitempty"`
	Plan     string `json:"plan,omitempty"`
}

type QuotaValueState string

const (
	QuotaValueMissing   QuotaValueState = "missing"
	QuotaValueExactOnly QuotaValueState = "value_only"
	QuotaValueRatio     QuotaValueState = "ratio"
)

type QuotaFreshness string

const (
	QuotaFreshnessUnknown  QuotaFreshness = "unknown"
	QuotaFreshnessFresh    QuotaFreshness = "fresh"
	QuotaFreshnessExpiring QuotaFreshness = "expiring"
	QuotaFreshnessExpired  QuotaFreshness = "expired"
)

type QuotaAttemptState string

const (
	QuotaAttemptNone   QuotaAttemptState = "none"
	QuotaAttemptOK     QuotaAttemptState = "ok"
	QuotaAttemptFailed QuotaAttemptState = "failed"
)

// 空批次也携带配置版本。
type QuotaBatch struct {
	Revision int64
	Items    []QuotaItemView
}

// QuotaItemView 描述展示在额度条中的单条订阅额度或本地预算状态
type QuotaItemView struct {
	UnknownCostRequests int               `json:"unknownCostRequests,omitempty"`
	PartialCost         bool              `json:"partialCost,omitempty"`
	Revision            uint64            `json:"-"`
	ValueState          QuotaValueState   `json:"valueState,omitempty"`
	Freshness           QuotaFreshness    `json:"freshness,omitempty"`
	AttemptState        QuotaAttemptState `json:"attemptState,omitempty"`
	ErrorCode           string            `json:"errorCode,omitempty"`
	LastAttemptAtMs     int64             `json:"lastAttemptAtMs,omitempty"`
	ConsecutiveErrors   int               `json:"consecutiveErrors,omitempty"`
	ResetPassed         bool              `json:"resetPassed"`
	Provider            string            `json:"provider,omitempty"`
	Account             string            `json:"account,omitempty"`
	AccountID           string            `json:"accountId,omitempty"`
	Source              string            `json:"source,omitempty"`
	Models              string            `json:"models,omitempty"`
	Shared              bool              `json:"shared,omitempty"`
	ExpiresAtMs         int64             `json:"expiresAtMs,omitempty"`
	ID                  string            `json:"id"`
	Name                string            `json:"name"`
	Scope               string            `json:"scope"`
	ProviderKind        string            `json:"providerKind"`
	Unit                string            `json:"unit"`
	Used                float64           `json:"used"`
	Limit               float64           `json:"limit"`
	Remaining           float64           `json:"remaining"`
	Ratio               float64           `json:"ratio"`
	ResetAtMs           int64             `json:"resetAtMs,omitempty"`
	WarnThreshold       float64           `json:"warnThreshold"`
	RedThreshold        float64           `json:"redThreshold"`
	Status              string            `json:"status"`
	ErrorMessage        string            `json:"errorMessage,omitempty"`
	UpdatedAtMs         int64             `json:"updatedAtMs"`
}

// RequestMetricView 描述单次 LLM 请求的完整速度、Token 构成与费用视图
type RequestMetricView struct {
	EstimatedDuration   bool          `json:"-"`
	UsageAt             time.Time     `json:"-"`
	InferredModel       bool          `json:"-"`
	InclusiveInput      bool          `json:"-"`
	RowKey              string        `json:"rowKey"`
	EstimatedEnd        bool          `json:"-"`
	CompletedAt         time.Time     `json:"-"`
	SourceInstanceID    uint64        `json:"-"`
	SourceRoot          string        `json:"-"`
	AdapterKind         string        `json:"-"`
	SourceID            string        `json:"-"`
	IsMock              bool          `json:"-"`
	SourceKind          SourceKind    `json:"sourceKind,omitempty"`
	ErrorCategory       ErrorCategory `json:"errorCategory,omitempty"`
	ID                  string        `json:"id"`
	SessionID           string        `json:"sessionId"`
	SessionName         string        `json:"sessionName"`
	Source              string        `json:"source"`
	SubagentID          string        `json:"subagentId,omitempty"`
	SubagentName        string        `json:"subagentName,omitempty"`
	IsSubagent          bool          `json:"isSubagent"`
	Model               string        `json:"model"`
	TimestampMs         int64         `json:"timestampMs"`
	TotalDurationMs     int64         `json:"totalDurationMs"`
	TTFTMs              int64         `json:"ttftMs"`
	TTFTApproximate     bool          `json:"ttftApproximate"`
	ThinkingMs          int64         `json:"thinkingMs,omitempty"`
	ToolStreamMs        int64         `json:"toolStreamMs,omitempty"`
	TokensPerSec        float64       `json:"tokensPerSec"`
	TokensPerSecApprox  bool          `json:"tokensPerSecApprox"`
	InputTokens         int64         `json:"inputTokens"`
	CacheCreationTokens int64         `json:"cacheCreationTokens"`
	CacheReadTokens     int64         `json:"cacheReadTokens"`
	OutputTokens        int64         `json:"outputTokens"`
	CostUSD             float64       `json:"costUsd"`
	HasCost             bool          `json:"hasCost"`
	Status              string        `json:"status"`
	ErrorSummary        string        `json:"errorSummary,omitempty"`
}

// SpeedSummaryView 描述单个会话的速度概览指标
type SpeedSummaryView struct {
	RequestCount      int     `json:"requestCount"`
	AvgTTFTMs         int64   `json:"avgTtftMs"`
	P95TTFTMs         int64   `json:"p95TtftMs"`
	AvgDurationMs     int64   `json:"avgDurationMs"`
	AvgTokensPerSec   float64 `json:"avgTokensPerSec"`
	LastTokensPerSec  float64 `json:"lastTokensPerSec"`
	LastTokensApprox  bool    `json:"lastTokensApprox"`
	LastTTFTMs        int64   `json:"lastTtftMs"`
	LastTTFTApprox    bool    `json:"lastTtftApprox"`
	LastTotalDuration int64   `json:"lastTotalDurationMs"`
}

// QueryKPI 描述跨会话宽查询视图的顶部汇总 KPI
type QueryKPI struct {
	ErrorRequests       int     `json:"errorRequests"`
	ErrorRate           float64 `json:"errorRate"`
	P95DurationMs       int64   `json:"p95DurationMs"`
	MaxDurationMs       int64   `json:"maxDurationMs"`
	UnknownCostRequests int     `json:"unknownCostRequests"`
	PartialCost         bool    `json:"partialCost"`
	TotalRequests       int     `json:"totalRequests"`
	TotalCostUSD        float64 `json:"totalCostUsd"`
	HasCost             bool    `json:"hasCost"`
	AvgTTFTMs           int64   `json:"avgTtftMs"`
	P95TTFTMs           int64   `json:"p95TtftMs"`
	AvgDurationMs       int64   `json:"avgDurationMs"`
	AvgTokensPerSec     float64 `json:"avgTokensPerSec"`
	CacheHitRate        float64 `json:"cacheHitRate"`
	TokensSaturated     bool    `json:"tokensSaturated,omitempty"`
	TotalTokens         int64   `json:"totalTokens"`
}

// QueryResult 描述无数据库只读跨会话查询的返回结果
type QueryResult struct {
	WindowDayMs        int64               `json:"-"`
	SnapshotGeneration uint64              `json:"snapshotGeneration"`
	Truncated          bool                `json:"truncated"`
	Range              string              `json:"range"`
	GeneratedAtMs      int64               `json:"generatedAtMs"`
	KPI                QueryKPI            `json:"kpi"`
	Items              []RequestMetricView `json:"items"`
}

// 仅失败事件填写异常类别，成功或未知状态留空。
type ErrorCategory string

const (
	ErrorRateLimit        ErrorCategory = "rate_limit"
	ErrorTimeout          ErrorCategory = "timeout"
	ErrorNetwork          ErrorCategory = "network"
	ErrorToolFailure      ErrorCategory = "tool_failure"
	ErrorPermissionDenied ErrorCategory = "permission_denied"
	ErrorContextLimit     ErrorCategory = "context_limit"
	ErrorOther            ErrorCategory = "other"
)

type ErrorCategoryCounts struct {
	RateLimit        int `json:"rate_limit"`
	Timeout          int `json:"timeout"`
	Network          int `json:"network"`
	ToolFailure      int `json:"tool_failure"`
	PermissionDenied int `json:"permission_denied"`
	ContextLimit     int `json:"context_limit"`
	Other            int `json:"other"`
}

// 来源由适配器身份映射，禁止从显示名推断。
type SourceKind string

const (
	SourceClaude      SourceKind = "claude"
	SourceCodex       SourceKind = "codex"
	SourcePi          SourceKind = "pi"
	SourceGemini      SourceKind = "gemini"
	SourceQwen        SourceKind = "qwen"
	SourceCopilot     SourceKind = "copilot"
	SourceAntigravity SourceKind = "antigravity"
	SourceCursor      SourceKind = "cursor"
	SourceOpenCode    SourceKind = "opencode"
	SourceCline       SourceKind = "cline"
	SourceRoo         SourceKind = "roo"
	SourceKilo        SourceKind = "kilo"
	SourceOther       SourceKind = "other"
)

type MetricsRange string
type MetricsFormat string
type MetricsMode string
type MetricsScope string
type RequestStatus string

const (
	MetricsRangeCurrent  MetricsRange  = "current"
	MetricsRangeToday    MetricsRange  = "today"
	MetricsRange7Days    MetricsRange  = "7d"
	MetricsFormatJSON    MetricsFormat = "json"
	MetricsFormatCSV     MetricsFormat = "csv"
	MetricsModeFull      MetricsMode   = "full"
	MetricsModeFiltered  MetricsMode   = "filtered"
	MetricsScopeMain     MetricsScope  = "main"
	MetricsScopeSubagent MetricsScope  = "subagent"
	RequestOK            RequestStatus = "ok"
	RequestError         RequestStatus = "error"
	RequestRateLimited   RequestStatus = "rate_limited"
	RequestUnknown       RequestStatus = "unknown"
)

// 空筛选字段表示不限。检索文本仅供匹配，不进入摘要。
type MetricsFilters struct {
	ExcludeHidden bool          `json:"excludeHidden"`
	SourceKind    SourceKind    `json:"sourceKind,omitempty"`
	ModelQuery    string        `json:"modelQuery,omitempty"`
	Scope         MetricsScope  `json:"scope,omitempty"`
	Status        RequestStatus `json:"status,omitempty"`
	ErrorCategory ErrorCategory `json:"errorCategory,omitempty"`
}

// 筛选导出须匹配当前查询代次。隐私模式禁止所有导出。
type MetricsExportRequest struct {
	Range              MetricsRange    `json:"range"`
	Format             MetricsFormat   `json:"format"`
	Mode               MetricsMode     `json:"mode"`
	SnapshotGeneration uint64          `json:"snapshotGeneration,omitempty"`
	Filters            *MetricsFilters `json:"filters,omitempty"`
}

type RequestStatusCounts struct {
	OK          int `json:"ok"`
	Error       int `json:"error"`
	RateLimited int `json:"rate_limited"`
	Unknown     int `json:"unknown"`
}

// 单独声明导出字段，避免视图扩展时将明细带入摘要。
type MetricsAggregate struct {
	TotalRequests       int                 `json:"totalRequests"`
	StatusCounts        RequestStatusCounts `json:"statusCounts"`
	ErrorCounts         ErrorCategoryCounts `json:"errorCounts"`
	ErrorRequests       int                 `json:"errorRequests"`
	ErrorRate           float64             `json:"errorRate"`
	TotalTokens         int64               `json:"totalTokens"`
	TokensSaturated     bool                `json:"tokensSaturated,omitempty"`
	CacheHitRate        float64             `json:"cacheHitRate"`
	AvgTTFTMs           int64               `json:"avgTtftMs"`
	P95TTFTMs           int64               `json:"p95TtftMs"`
	AvgDurationMs       int64               `json:"avgDurationMs"`
	P95DurationMs       int64               `json:"p95DurationMs"`
	MaxDurationMs       int64               `json:"maxDurationMs"`
	AvgTokensPerSec     float64             `json:"avgTokensPerSec"`
	TotalCostUSD        *float64            `json:"totalCostUsd,omitempty"`
	PartialCost         bool                `json:"partialCost,omitempty"`
	UnknownCostRequests int                 `json:"unknownCostRequests,omitempty"`
}

type SourceMetrics struct {
	SourceKind SourceKind       `json:"sourceKind"`
	Totals     MetricsAggregate `json:"totals"`
}

type MetricsSummary struct {
	Range         MetricsRange     `json:"range"`
	Mode          MetricsMode      `json:"mode"`
	GeneratedAtMs int64            `json:"generatedAtMs"`
	Truncated     bool             `json:"truncated"`
	Totals        MetricsAggregate `json:"totals"`
	BySource      []SourceMetrics  `json:"bySource,omitempty"`
}

type MetricsExportResult struct {
	Format             MetricsFormat `json:"format"`
	SnapshotGeneration uint64        `json:"snapshotGeneration"`
	Truncated          bool          `json:"truncated"`
	Content            string        `json:"content"`
}

// AlertEvent 由 State Hub 产出并交由 Notifier 负责投递 Windows 通知
type AlertEvent struct {
	ID          string    `json:"id"`
	Kind        AlertKind `json:"kind"`
	SessionID   string    `json:"sessionId"`
	SessionName string    `json:"sessionName"`
	Title       string    `json:"title"`
	Body        string    `json:"body"`
	Timestamp   time.Time `json:"timestamp"`
}
