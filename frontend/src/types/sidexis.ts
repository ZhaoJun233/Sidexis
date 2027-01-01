// 与 Go 后端 internal/domain/state.go 及 internal/config/config.go 对齐的前端类型契约

export type SubagentStatus =
  | 'running'
  | 'waiting_permission'
  | 'completed'
  | 'error'
  | 'interrupted';

export type ContextLevel = 'green' | 'yellow' | 'red';

export type AlertLevel = 'none' | 'warning' | 'redline' | 'waiting' | 'error';

export type BackdropMode = 'solid' | 'acrylic' | 'glass';
export type Theme = 'dark' | 'light';

export type DockEdge = 'left' | 'right';

export type LogFilterKind = 'all' | 'tools' | 'errors';

export const agentTypes = {
  claude: ['Claude Code', '~/.claude'],
  codex: ['Codex CLI', '~/.codex'],
  pi: ['Pi Coding Agent', '~/.pi/agent'],
  gemini: ['Gemini CLI', '~/.gemini'],
  qwen: ['Qwen Code', '~/.qwen'],
  copilot: ['GitHub Copilot CLI', '~/.copilot'],
  antigravity: ['Antigravity', '~/.gemini/antigravity'],
  cursor: ['Cursor', '~/.cursor'],
  opencode: ['OpenCode', '~/.local/share/opencode'],
  cline: ['Cline', 'VS Code / saoudrizwan.claude-dev'],
  roo: ['Roo Code', 'VS Code / rooveterinaryinc.roo-cline'],
  kilo: ['Kilo Code', 'VS Code / kilocode.kilo-code'],
} as const;

export type AgentSourceKind = keyof typeof agentTypes;

export type CurrencyCode = 'USD' | 'CNY';

export type QuotaRuleKind = 'new_api' | 'openrouter' | 'custom_http' | 'local_budget';

export type QueryRange = 'current' | 'today' | '7d';
export type ErrorCategory = 'rate_limit' | 'timeout' | 'network' | 'tool_failure' | 'permission_denied' | 'context_limit' | 'other';
export type ErrorCategoryCounts = Record<ErrorCategory, number>;
export type SourceKind = 'claude' | 'codex' | 'pi' | 'gemini' | 'qwen' | 'copilot' | 'antigravity' | 'cursor' | 'opencode' | 'cline' | 'roo' | 'kilo' | 'other';
export type RequestStatus = 'ok' | 'error' | 'rate_limited' | 'unknown';
export type RequestStatusCounts = Record<RequestStatus, number>;
export type MetricsRange = QueryRange;
export type MetricsFormat = 'json' | 'csv';
export type MetricsMode = 'full' | 'filtered';
export type MetricsScope = 'main' | 'subagent';

export interface MetricsFilters {
  excludeHidden: boolean;
  sourceKind?: SourceKind;
  modelQuery?: string;
  scope?: MetricsScope;
  status?: RequestStatus;
  errorCategory?: ErrorCategory;
}

export interface MetricsExportRequest {
  range: MetricsRange;
  format: MetricsFormat;
  mode: MetricsMode;
  snapshotGeneration?: number;
  filters?: MetricsFilters;
}

export interface MetricsAggregate {
  totalRequests: number;
  statusCounts: RequestStatusCounts;
  errorCounts: ErrorCategoryCounts;
  errorRequests: number;
  errorRate: number;
  totalTokens: number;
  cacheHitRate: number;
  avgTtftMs: number;
  p95TtftMs: number;
  avgDurationMs: number;
  p95DurationMs: number;
  maxDurationMs: number;
  avgTokensPerSec: number;
  totalCostUsd?: number;
  partialCost?: boolean;
  unknownCostRequests?: number;
}

export interface SourceMetrics {
  sourceKind: SourceKind;
  totals: MetricsAggregate;
}

export interface MetricsSummary {
  range: MetricsRange;
  mode: MetricsMode;
  generatedAtMs: number;
  truncated: boolean;
  totals: MetricsAggregate;
  bySource?: SourceMetrics[];
}

export interface MetricsExportResult {
  format: MetricsFormat;
  snapshotGeneration: number;
  truncated: boolean;
  content: string;
}

export type AgentDiscoveryStatus =
  | 'available'
  | 'configured_disabled'
  | 'configured'
  | 'shared_log_pool'
  | 'unsupported';

export interface DiscoverySummary {
  pendingImportCount: number;
  scannedAtMs: number;
}

export interface AgentRulesView {
  globalCount: number;
  workspaceCount: number;
  globalFiles?: string[];
  workspaceFiles?: string[];
  checkedAtMs?: number;
}

export interface DiscoveredAgentView {
  candidateId: string;
  kind: string;
  displayName: string;
  suggestedName: string;
  supported: boolean;
  storageFormat: string;
  detectedPath: string;
  realLogPath: string;
  isSymlink: boolean;
  cliInstalled: boolean;
  sessionFileCount: number;
  lastActiveMs?: number;
  status: AgentDiscoveryStatus;
  matchedAgentId?: string;
  matchedAgentName?: string;
  sharedWithLabel?: string;
}

export interface HiddenSessionView {
  sessionId: string;
  name: string;
  source: string;
  hiddenAtMs: number;
}

export interface AgentSourceConfig {
  id: string;
  name: string;
  kind: AgentSourceKind | string;
  logDir: string;
  enabled: boolean;
}

export interface ModelPricingRule {
  pattern: string;
  inputPerMTok: number;
  cacheWritePerMTok: number;
  cacheReadPerMTok: number;
  outputPerMTok: number;
}

export interface QuotaRuleSummary {
  id: string;
  name: string;
  enabled: boolean;
  scope: string;
  kind: QuotaRuleKind | string;
  endpoint?: string;
  authHeader?: string;
  secretEnv?: string;
  repairReason?: string;
  hasSecret: boolean;
  usedPath?: string;
  limitPath?: string;
  remainingPath?: string;
  resetAtPath?: string;
  budgetPeriod?: 'daily' | 'monthly' | string;
  budgetMetric?: 'cost_usd' | 'tokens' | string;
  budgetLimit?: number;
  warnThreshold: number;
  redThreshold: number;
}

export interface QuotaRulePatch {
  id: string;
  name: string;
  enabled: boolean;
  scope: string;
  kind: QuotaRuleKind | string;
  endpoint?: string;
  authHeader?: string;
  secretEnv?: string;
  plainSecret?: string;
  clearSecret?: boolean;
  usedPath?: string;
  limitPath?: string;
  remainingPath?: string;
  resetAtPath?: string;
  budgetPeriod?: 'daily' | 'monthly' | string;
  budgetMetric?: 'cost_usd' | 'tokens' | string;
  budgetLimit?: number;
  warnThreshold: number;
  redThreshold: number;
}

export interface WebDAVSyncSummary {
  endpoint?: string;
  remotePath?: string;
  username?: string;
  secretEnv?: string;
  hasPassword: boolean;
  lastSyncAtMs?: number;
  lastSyncAction?: 'push' | 'pull' | string;
}

export interface WebDAVSyncPatch {
  endpoint: string;
  remotePath?: string;
  username?: string;
  secretEnv?: string;
  plainPassword?: string;
  clearPassword?: boolean;
}

export interface WebDAVSyncResult {
  action: 'test' | 'push' | 'pull' | string;
  remotePath?: string;
  syncedAtMs?: number;
  strippedSecrets?: number;
  skippedUnsafeItems?: number;
  pausedQuotaCount?: number;
  mergedQuotaCount?: number;
  mergedPricingCount?: number;
  mergedWindowCount?: number;
  message: string;
}

export interface ConfigSummary {
  subscriptions?: { id: string; provider: string; account: string; linked?: boolean; plan?: string }[];
  agents: AgentSourceConfig[];
  hiddenSessions?: HiddenSessionView[];
  warnThreshold: number;
  redThreshold: number;
  modelWindowOverrides: Record<string, number>;
  customPricing?: ModelPricingRule[];
  currency?: CurrencyCode | string;
  exchangeRate?: number;
  quotaRules?: QuotaRuleSummary[];
  quotaAutoPollEnabled?: boolean;
  quotaPollIntervalSec?: number;
  webdavSync?: WebDAVSyncSummary;
  backdropMode: BackdropMode | string;
  theme?: Theme;
  alwaysOnTop: boolean;
  dnd: boolean;
  privacyMode: boolean;
  hideCost: boolean;
  collapsed: boolean;
  dockEdge: DockEdge | string;
  hotkey: string;
  autoStart: boolean;
  autoStartState?: 'owned' | 'absent' | 'conflict' | 'unreadable';
  mockMode: boolean;
}

export interface ConfigPatch {
  subscriptionChange?: { id?: string; document?: string; remove?: boolean };
  quotaChange?: { id: string; enabled: boolean } | { id: string; remove: true };
  claudeDir?: string;
  agents?: AgentSourceConfig[];
  warnThreshold?: number;
  redThreshold?: number;
  modelWindowOverrides?: Record<string, number>;
  customPricing?: ModelPricingRule[];
  currency?: CurrencyCode;
  exchangeRate?: number;
  quotaRules?: QuotaRulePatch[];
  quotaAutoPollEnabled?: boolean;
  quotaPollIntervalSec?: number;
  webdavSync?: WebDAVSyncPatch;
  backdropMode?: BackdropMode;
  theme?: Theme;
  alwaysOnTop?: boolean;
  dnd?: boolean;
  privacyMode?: boolean;
  hideCost?: boolean;
  collapsed?: boolean;
  dockEdge?: DockEdge;
  verticalOffset?: number;
  hotkey?: string;
  autoStart?: boolean;
  mockMode?: boolean;
}

export interface SessionSummary {
  id: string;
  source: string;
  name: string;
  defaultName?: string;
  hasCustomName?: boolean;
  projectName?: string;
  projectPath: string;
  model: string;
  status: 'active' | 'idle' | string;
  currentTokens?: number;
  windowTokens?: number;
  contextRatio: number;
  alertLevel: AlertLevel | string;
  runningSubagents: number;
  updatedAtMs: number;
}

export interface ContextMeterView {
  currentTokens: number;
  windowTokens: number;
  ratio: number;
  level: ContextLevel | string;
  warnThreshold: number;
  redThreshold: number;
  tokensSaturated?: boolean;
  totalInputTokens: number;
  totalOutputTokens: number;
  totalCacheCreationTokens: number;
  totalCacheReadTokens: number;
  cacheHitRate: number;
  estimatedCostUsd: number;
  hasCost: boolean;
  compactCount: number;
  windowOverride: number;
}

export interface SubagentView {
  id: string;
  parentId?: string;
  toolUseId?: string;
  name: string;
  agentType: string;
  model?: string;
  actionSummary: string;
  spawnDepth: number;
  isAsync: boolean;
  status: SubagentStatus;
  startedAtMs: number;
  updatedAtMs: number;
  finishedAtMs?: number;
  durationMs: number;
  archived: boolean;
}

export interface LogEntry {
  errorCategory?: ErrorCategory;
  id: string;
  kind: 'tool_call' | 'tool_result' | 'subagent' | 'compact' | 'error' | 'user_prompt' | string;
  timestampMs: number;
  subagentId?: string;
  subagentName?: string;
  title: string;
  summary: string;
  detail?: string;
  rawPayload?: string;
  toolUseId?: string;
  toolName?: string;
  isError: boolean;
}

export type QuotaValueState = 'missing' | 'value_only' | 'ratio';
export type QuotaFreshness = 'unknown' | 'fresh' | 'expiring' | 'expired';
export type QuotaAttemptState = 'none' | 'ok' | 'failed';

export interface QuotaItemView {
  unknownCostRequests?: number;
  partialCost?: boolean;
  valueState?: QuotaValueState;
  freshness?: QuotaFreshness;
  attemptState?: QuotaAttemptState;
  errorCode?: string;
  lastAttemptAtMs?: number;
  consecutiveErrors?: number;
  resetPassed?: boolean;
  accountId?: string;
  provider?: string;
  account?: string;
  models?: string;
  shared?: boolean;
  source?: string;
  expiresAtMs?: number;
  id: string;
  name: string;
  scope: string;
  providerKind: 'native' | QuotaRuleKind | string;
  unit: 'usd' | 'tokens' | 'percent' | 'requests' | string;
  used: number;
  limit: number;
  remaining: number;
  ratio: number;
  resetAtMs?: number;
  warnThreshold: number;
  redThreshold: number;
  status: 'ok' | 'warn' | 'critical' | 'error' | 'unknown' | string;
  errorMessage?: string;
  updatedAtMs: number;
}

export interface RequestMetricView {
  rowKey?: string;
  sourceKind?: SourceKind;
  errorCategory?: ErrorCategory;
  id: string;
  sessionId: string;
  sessionName: string;
  source: string;
  subagentId?: string;
  subagentName?: string;
  isSubagent: boolean;
  model: string;
  timestampMs: number;
  totalDurationMs: number;
  ttftMs: number;
  ttftApproximate: boolean;
  thinkingMs?: number;
  toolStreamMs?: number;
  tokensPerSec: number;
  tokensPerSecApprox: boolean;
  inputTokens: number;
  cacheCreationTokens: number;
  cacheReadTokens: number;
  outputTokens: number;
  costUsd: number;
  hasCost: boolean;
  status: 'ok' | 'error' | 'rate_limited' | string;
  errorSummary?: string;
}

export interface SpeedSummaryView {
  requestCount: number;
  avgTtftMs: number;
  p95TtftMs: number;
  avgDurationMs: number;
  avgTokensPerSec: number;
  lastTokensPerSec: number;
  lastTokensApprox: boolean;
  lastTtftMs: number;
  lastTtftApprox: boolean;
  lastTotalDurationMs: number;
}

export interface QueryKPI {
  tokensSaturated?: boolean;
  errorRequests?: number;
  errorRate?: number;
  p95DurationMs?: number;
  maxDurationMs?: number;
  unknownCostRequests?: number;
  partialCost?: boolean;
  totalRequests: number;
  totalCostUsd: number;
  hasCost: boolean;
  avgTtftMs: number;
  p95TtftMs: number;
  avgDurationMs: number;
  avgTokensPerSec: number;
  cacheHitRate: number;
  totalTokens: number;
}

export interface QueryResult {
  snapshotGeneration?: number;
  truncated?: boolean;
  range: QueryRange | string;
  generatedAtMs: number;
  kpi: QueryKPI;
  items: RequestMetricView[];
}

export interface SessionView {
  id: string;
  source: string;
  name: string;
  defaultName?: string;
  hasCustomName?: boolean;
  projectPath: string;
  logPath: string;
  model: string;
  status: 'active' | 'idle' | string;
  startedAtMs: number;
  updatedAtMs: number;
  context: ContextMeterView;
  speed?: SpeedSummaryView;
  subagents: SubagentView[];
  archivedSubagents: SubagentView[];
  logs: LogEntry[];
  requests?: RequestMetricView[];
  pendingPermissionCount: number;
  errorCount: number;
}

export interface AppSnapshot {
  viewGeneration?: number;
  generatedAtMs: number;
  activeSessionId: string;
  pinned: boolean;
  mockActive: boolean;
  wideMode?: boolean;
  sessions: SessionSummary[];
  activeSession: SessionView | null;
  quotas?: QuotaItemView[];
  discoverySummary?: DiscoverySummary;
  rules?: AgentRulesView | null;
  config: ConfigSummary;
}

// 默认空快照，确保首屏或无 Wails 运行时环境下渲染稳定
export const EMPTY_SNAPSHOT: AppSnapshot = {
  generatedAtMs: 0,
  activeSessionId: '',
  pinned: false,
  mockActive: false,
  wideMode: false,
  sessions: [],
  activeSession: null,
  quotas: [],
  discoverySummary: {
    pendingImportCount: 0,
    scannedAtMs: 0,
  },
  config: {
    agents: [],
    hiddenSessions: [],
    warnThreshold: 0.65,
    redThreshold: 0.8,
    modelWindowOverrides: {},
    customPricing: [],
    currency: 'USD',
    exchangeRate: 7.2,
    quotaRules: [],
    quotaAutoPollEnabled: false,
    quotaPollIntervalSec: 900,
    webdavSync: {
      hasPassword: false,
    },
    backdropMode: 'acrylic',
    theme: 'dark',
    alwaysOnTop: true,
    dnd: false,
    privacyMode: false,
    hideCost: false,
    collapsed: false,
    dockEdge: 'right',
    hotkey: 'Alt+Shift+S',
    autoStart: false,
    mockMode: false,
  },
};
