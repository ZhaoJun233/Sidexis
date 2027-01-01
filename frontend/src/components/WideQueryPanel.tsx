import { useCallback, useLayoutEffect, useMemo, useRef, useState } from 'react';
import { ErrorFilters } from './LogStream';
import { requestRowKey, useExpandedRequest } from '../utils/requestRow';
import { SummaryExport, type TelemetryExportProps } from './TelemetryExportSettings';
import { computeRequestKPI, failureCategory, requestStatus } from '../utils/kpi';
import {
  ArrowDownUp,
  Bot,
  Check,
  ChevronDown,
  ChevronRight,
  Copy,
  Minimize2,
  RefreshCw,
  Search,
} from 'lucide-react';
import type {
  CurrencyCode,
  ErrorCategory,
  RequestStatus,
  SourceKind,
  QueryRange,
  QueryResult,
  RequestMetricView,
} from '../types/sidexis';
import {
  buildRequestsCSV,
  formatCostWithCurrency,
  formatLatencyMs,
  formatPercent,
  formatTime,
  formatTokPerSec,
  formatTokens,
  shortModelName,
} from '../utils/format';

interface WideQueryPanelProps extends TelemetryExportProps {
  snapshotGeneration?: number;
  activeSessionRequests: RequestMetricView[];
  hiddenSessionIds?: string[];
  currency: CurrencyCode | string;
  exchangeRate: number;
  hideCost: boolean;
  onToggleCurrency: () => void;
  onQueryRequests: (range: QueryRange, forceRefresh?: boolean) => Promise<QueryResult | null>;
  onCollapseWide: () => void;
}

type SortField = 'time' | 'cost' | 'duration' | 'ttft' | 'tokens';
type ScopeFilter = 'all' | 'main' | 'subagent';
type StatusFilter = 'all' | RequestStatus;

// ~560px 单窗体自适应宽查询视图：跨会话（当前/今日/近7天）、KPI、多维筛选排序、行内拆解与 CSV 导出
export function WideQueryPanel({
  activeSessionRequests,
  hiddenSessionIds = [],
  currency,
  exchangeRate,
  hideCost,
  privacyMode,
  snapshotGeneration,
  onExportMetricsSummary,
  onToggleCurrency,
  onQueryRequests,
  onCollapseWide,
}: WideQueryPanelProps) {
  const [timeRange, setTimeRange] = useState<QueryRange>('current');
  const sequence = useRef(0);
  const [remoteResult, setRemoteResult] = useState<{
    range: QueryRange;
    privacy: boolean;
    result: QueryResult | null;
  } | null>(null);
  const matching = remoteResult?.range === timeRange && remoteResult.privacy === privacyMode;
  const loading = timeRange !== 'current' && !matching;

  // 多维筛选与排序状态
  const [category, setCategory] = useState<ErrorCategory>();
  const [sourceFilter, setSourceFilter] = useState<SourceKind | 'all'>('all');
  const [modelQuery, setModelQuery] = useState('');
  const [statusFilter, setStatusFilter] = useState<StatusFilter>('all');
  const [scopeFilter, setScopeFilter] = useState<ScopeFilter>('all');
  const [excludeHidden, setExcludeHidden] = useState(false);
  const [sortField, setSortField] = useState<SortField>('time');
  const [sortAsc, setSortAsc] = useState(false);

  const [copyState, setCopyState] = useState<'idle' | 'copied' | 'failed'>('idle');

  const fetchRange = useCallback(
    async (range: QueryRange, forceRefresh = false) => {
      const version = ++sequence.current;
      setRemoteResult(null);
      setCopyState('idle');
      let result: QueryResult | null = null;
      try {
        const res = await onQueryRequests(range, forceRefresh);
        if (res?.range === range) result = res;
      } catch {
        result = null;
      }
      if (version === sequence.current) setRemoteResult({ range, privacy: privacyMode, result });
    },
    [onQueryRequests, privacyMode],
  );

  useLayoutEffect(() => {
    setModelQuery('');
    setSourceFilter('all');
    setScopeFilter('all');
    setCategory(undefined);
    setStatusFilter('all');
    setExcludeHidden(false);
  }, [privacyMode]);

  useLayoutEffect(() => {
    setCopyState('idle');
    setRemoteResult(null);
    if (timeRange !== 'current') void fetchRange(timeRange);
    return () => { sequence.current++; };
  }, [timeRange, privacyMode, fetchRange, snapshotGeneration]);

  const rawItems = useMemo<RequestMetricView[]>(() => {
    if (timeRange === 'current') return activeSessionRequests.slice(-500);
    return matching ? remoteResult?.result?.items ?? [] : [];
  }, [timeRange, activeSessionRequests, remoteResult, matching]);

  const availableSources = useMemo(() => {
    const set = new Set(rawItems.map(r => r.sourceKind || 'other'));
    return Array.from(set).sort();
  }, [rawItems]);

  const hiddenSet = useMemo(() => new Set(hiddenSessionIds), [hiddenSessionIds]);

  const filteredItems = useMemo(() => {
    const q = modelQuery.trim().toLowerCase();
    const list = rawItems.filter((r) => {
      if (excludeHidden && hiddenSet.has(r.sessionId)) {
        return false;
      }
      if (sourceFilter !== 'all' && (r.sourceKind || 'other') !== sourceFilter) {
        return false;
      }
      if (q && !(r.model || '').toLowerCase().includes(q) && !(r.sessionName || '').toLowerCase().includes(q)) {
        return false;
      }
      if (statusFilter !== 'all' && requestStatus(r.status) !== statusFilter) return false;
      if (category && failureCategory(r) !== category) return false;
      if (scopeFilter === 'main' && r.isSubagent) {
        return false;
      }
      if (scopeFilter === 'subagent' && !r.isSubagent) {
        return false;
      }
      return true;
    });

    const totalTok = (r: RequestMetricView) =>
      (r.inputTokens || 0) +
      (r.cacheCreationTokens || 0) +
      (r.cacheReadTokens || 0) +
      (r.outputTokens || 0);

    list.sort((a, b) => {
      let diff = 0;
      switch (sortField) {
        case 'cost':
          diff = (a.hasCost ? a.costUsd : -1) - (b.hasCost ? b.costUsd : -1);
          break;
        case 'duration':
          diff = (a.totalDurationMs || 0) - (b.totalDurationMs || 0);
          break;
        case 'ttft':
          diff = (a.ttftMs || 0) - (b.ttftMs || 0);
          break;
        case 'tokens':
          diff = totalTok(a) - totalTok(b);
          break;
        case 'time':
        default:
          diff = (a.timestampMs || 0) - (b.timestampMs || 0);
          break;
      }
      return sortAsc ? diff : -diff;
    });

    return list;
  }, [rawItems, excludeHidden, hiddenSet, sourceFilter, modelQuery, statusFilter, scopeFilter, category, sortField, sortAsc]);

  const [expandedId, setExpandedId] = useExpandedRequest(filteredItems);
  useLayoutEffect(() => setExpandedId(null), [privacyMode, timeRange, remoteResult?.result?.snapshotGeneration, setExpandedId]);
  const kpi = useMemo(() => computeRequestKPI(filteredItems), [filteredItems]);

  const handleCopyCSV = async () => {
    if (privacyMode) return;
    const generation = sequence.current;
    const csv = buildRequestsCSV(filteredItems, {
      hideCost,
      privacyMode,
      currency,
      exchangeRate,
    });
    try {
      await navigator.clipboard.writeText(csv);
      if (generation !== sequence.current) return;
      setCopyState('copied');
    } catch {
      if (generation !== sequence.current) return;
      setCopyState('failed');
    }
    window.setTimeout(() => { if (generation === sequence.current) setCopyState('idle'); }, 1600);
  };

  return (
    <section
      aria-label="宽查询面板"
      data-testid="wide-query-panel"
      className="sx-query sx-reveal flex flex-1 flex-col gap-2.5 px-2.5 pt-2 pb-2.5"
    >
      {/* 顶部工具栏：时间范围切换 + 手动刷新 + 货币切换 + 复制 CSV + 收回 320px */}
      <div className="sx-query-actions flex shrink-0 flex-wrap items-center justify-between gap-2">
        <div className="sx-segments">
          {(
            [
              { id: 'current', label: '当前会话' },
              { id: 'today', label: '今日' },
              { id: '7d', label: '近 7 天' },
            ] as { id: QueryRange; label: string }[]
          ).map((tab) => {
            const active = timeRange === tab.id;
            return (
              <button
                key={tab.id}
                type="button"
                aria-pressed={active}
                onClick={() => setTimeRange(tab.id)}
                className={`rounded-md px-2.5 py-1 text-[12px] font-medium transition-colors ${
                  active
                    ? 'bg-sky-500/[0.26] text-sky-100'
                    : 'text-[#CBD5E1] hover:text-[#F8FAFC]'
                }`}
              >
                {tab.label}
              </button>
            );
          })}
        </div>

        <div className="flex items-center gap-1.5">
          <button
            type="button"
            title="手动只读扫盘刷新"
            aria-label="刷新查询结果"
            onClick={() => void fetchRange(timeRange, true)}
            className="inline-flex items-center gap-1 rounded-md border border-white/[0.12] bg-white/[0.06] px-2 py-1 text-[12px] text-[#E2E8F0] transition-colors hover:bg-white/[0.14]"
          >
            <RefreshCw className={`h-3.5 w-3.5 ${loading ? 'animate-spin text-sky-300' : ''}`} />
            刷新
          </button>

          {!hideCost && (
            <button
              type="button"
              title="切换费用显示币种（USD / CNY）"
              aria-label="切换币种"
              onClick={onToggleCurrency}
              className="font-data rounded-md border border-white/[0.12] bg-white/[0.06] px-2 py-1 text-[12px] font-semibold text-sky-200 transition-colors hover:bg-white/[0.14]"
            >
              {String(currency).toUpperCase() === 'CNY' ? '¥ CNY' : '$ USD'}
            </button>
          )}

          <button
            type="button"
            disabled={privacyMode}
            title={privacyMode ? '隐私模式下已禁用明细导出' : undefined}
            onClick={() => void handleCopyCSV()}
            className="inline-flex items-center gap-1 rounded-md border border-white/[0.12] bg-white/[0.06] px-2 py-1 text-[12px] text-[#E2E8F0] transition-colors hover:bg-white/[0.14]"
          >
            {copyState === 'failed' ? <span role="alert">复制失败</span> : copyState === 'copied' ? (
              <>
                <Check className="h-3.5 w-3.5 text-emerald-400" />
                已复制 CSV
              </>
            ) : (
              <>
                <Copy className="h-3.5 w-3.5" />
                复制 CSV
              </>
            )}
          </button>

          <button
            type="button"
            title="收起宽查询视图，恢复 320px 紧凑侧边栏"
            aria-label="收起宽查询"
            onClick={onCollapseWide}
            className="inline-flex items-center gap-1 rounded-md border border-sky-400/35 bg-sky-500/[0.18] px-2 py-1 text-[12px] font-medium text-sky-100 transition-colors hover:bg-sky-500/28"
          >
            <Minimize2 className="h-3.5 w-3.5" />
            320px
          </button>
        </div>
      </div>

      <div className="sx-summary-line">
        {timeRange === 'current' && <span>仅含当前会话最近 500 条请求</span>}
        {matching && remoteResult?.result?.truncated && <strong className="text-amber-300">样本达到上限，统计为截断估算</strong>}
        <SummaryExport privacyMode={privacyMode} onExportMetricsSummary={onExportMetricsSummary}
          request={{ mode: 'filtered', range: timeRange,
            snapshotGeneration: timeRange === 'current' ? snapshotGeneration : matching ? remoteResult?.result?.snapshotGeneration : undefined,
            filters: {
              excludeHidden,
              sourceKind: sourceFilter === 'all' ? undefined : sourceFilter,
              modelQuery: modelQuery.trim() || undefined,
              status: statusFilter === 'all' ? undefined : statusFilter,
              scope: scopeFilter === 'all' ? undefined : scopeFilter,
              errorCategory: category,
            },
          }} />
      </div>
      <div className="sx-kpis sx-glass-panel grid shrink-0 grid-cols-3">
        <KpiCard label="总请求" value={String(kpi.totalRequests)} />
        <KpiCard label="错误率（失败 / 终态）" value={`${formatPercent(kpi.errorRate)} (${kpi.errorRequests}/${kpi.terminalRequests})`} />
        <KpiCard label="缓存命中率" value={formatPercent(kpi.cacheHitRate)} />
        <KpiCard label="平均耗时" value={formatLatencyMs(kpi.avgDurationMs)} />
        <KpiCard label="P95 耗时" value={formatLatencyMs(kpi.p95DurationMs)} />
        <KpiCard label="最慢请求" value={formatLatencyMs(kpi.maxDurationMs)} />
        <KpiCard label="均值 / P95 TTFT" value={`${formatLatencyMs(kpi.avgTtftMs)} / ${formatLatencyMs(kpi.p95TtftMs)}`} />
        <KpiCard label="平均速率" value={formatTokPerSec(kpi.avgTokensPerSec)} />
        {hideCost ? <KpiCard label="总 Token" value={`${kpi.tokensSaturated ? '≥' : ''}${formatTokens(kpi.totalTokens)}`} /> :
          <KpiCard label="预估总费用" partial={kpi.partialCost}
            value={formatCostWithCurrency(kpi.totalCostUsd, kpi.hasCost, currency, exchangeRate)} />}
      </div>

      {/* 多维筛选与排序条 */}
      <div className="sx-query-controls grid shrink-0 gap-1.5 text-[12px]">
        <div className="relative min-w-[130px] flex-1">
          <Search className="pointer-events-none absolute top-1/2 left-2.5 h-3.5 w-3.5 -translate-y-1/2 text-[#94A3B8]" />
          <input
            type="text"
            aria-label="筛选模型或会话"
            value={modelQuery}
            onChange={(e) => setModelQuery(e.target.value)}
            placeholder="模型名 / 会话筛选…"
            className="w-full rounded-md border border-white/[0.12] bg-[var(--sx-code-bg)] py-1.5 pr-2.5 pl-7 text-[12px] text-[#F8FAFC] placeholder-[#94A3B8] outline-none focus:border-sky-400/55"
          />
        </div>

        <select
          aria-label="按来源筛选"
          value={sourceFilter}
          onChange={(e) => setSourceFilter(e.target.value as SourceKind | 'all')}
          className="rounded-md border border-white/[0.12] bg-[var(--sx-code-bg)] px-2 py-1.5 text-[12px] text-[#E2E8F0] outline-none"
        >
          <option value="all">全部来源</option>
          {availableSources.map((src) => (
            <option key={src} value={src}>
              {src}
            </option>
          ))}
        </select>

        <select
          aria-label="按层级筛选"
          value={scopeFilter}
          onChange={(e) => setScopeFilter(e.target.value as ScopeFilter)}
          className="rounded-md border border-white/[0.12] bg-[var(--sx-code-bg)] px-2 py-1.5 text-[12px] text-[#E2E8F0] outline-none"
        >
          <option value="all">含子任务</option>
          <option value="main">仅主会话</option>
          <option value="subagent">仅子任务</option>
        </select>

        <select
          aria-label="按状态筛选"
          value={statusFilter}
          onChange={(e) => setStatusFilter(e.target.value as StatusFilter)}
          className="rounded-md border border-white/[0.12] bg-[var(--sx-code-bg)] px-2 py-1.5 text-[12px] text-[#E2E8F0] outline-none"
        >
          <option value="all">全部状态</option>
          <option value="ok">正常</option>
          <option value="error">失败</option>
          <option value="rate_limited">限流</option>
          <option value="unknown">未知</option>
        </select>

        <select
          aria-label="排序字段"
          value={sortField}
          onChange={(e) => setSortField(e.target.value as SortField)}
          className="rounded-md border border-white/[0.12] bg-[var(--sx-code-bg)] px-2 py-1.5 text-[12px] text-[#E2E8F0] outline-none"
        >
          <option value="time">按时间</option>
          <option value="cost">按费用</option>
          <option value="duration">按总耗时</option>
          <option value="ttft">按 TTFT</option>
          <option value="tokens">按 Token 量</option>
        </select>

        <button
          type="button"
          title={sortAsc ? '当前升序，点击切换降序' : '当前降序，点击切换升序'}
          aria-label="切换排序方向"
          onClick={() => setSortAsc((v) => !v)}
          className="inline-flex items-center gap-1 rounded-md border border-white/[0.12] bg-white/[0.06] px-2 py-1.5 text-[12px] text-[#E2E8F0] hover:bg-white/[0.14]"
        >
          <ArrowDownUp className="h-3.5 w-3.5" />
          {sortAsc ? '升' : '降'}
        </button>

        <label className="inline-flex cursor-pointer items-center gap-1.5 rounded-md border border-white/[0.12] bg-white/[0.05] px-2 py-1.5 text-[12px] text-[#E2E8F0] hover:bg-white/[0.1]">
          <input
            type="checkbox"
            aria-label="排除已隐藏会话"
            checked={excludeHidden}
            onChange={(e) => setExcludeHidden(e.target.checked)}
            className="h-3.5 w-3.5 accent-sky-400"
          />
          <span>排除已隐藏会话</span>
        </label>
      </div>

      <ErrorFilters categories={filteredItems.map(failureCategory)} selected={category} onSelect={setCategory}
        description="仅统计具备请求指标的数据源中筛选后的终态失败请求，再次点击取消筛选" />
      {matching && !remoteResult?.result && <span role="alert">查询失败，请刷新重试</span>}

      {/* 逐条请求明细列表（点击原地展开完整 Token 与思考/工具耗时拆解） */}
      <div className="sx-table sx-glass-panel min-h-[160px] flex-1 overflow-auto">
        <div className="sx-columns sticky top-0 z-10 border-b border-white/[0.1] py-2 text-[12px] font-medium text-[#94A3B8]">
          <span>时间</span>
          <span>模型 / 会话</span>
          <span className="text-right">TTFT</span>
          <span className="text-right">耗时</span>
          <span className="text-right">吐字速率</span>
          <span className="text-right">{hideCost ? 'Token' : '费用'}</span>
        </div>

        <div className="divide-y divide-white/[0.06]">
          {filteredItems.length === 0 ? (
            <div className="flex h-full min-h-[120px] items-center justify-center text-[13px] text-[#94A3B8]">
              {loading ? '正在只读流式扫描本地日志…' : '当前筛选条件下暂无请求记录'}
            </div>
          ) : (
            filteredItems.map((r) => {
              const rowKey = requestRowKey(r);
              const expanded = expandedId === rowKey;
              const isErr = !!failureCategory(r);
              const totalTok =
                (r.inputTokens || 0) +
                (r.cacheCreationTokens || 0) +
                (r.cacheReadTokens || 0) +
                (r.outputTokens || 0);
              const cacheDenom =
                (r.inputTokens || 0) + (r.cacheCreationTokens || 0) + (r.cacheReadTokens || 0);
              const cacheHit = cacheDenom > 0 ? (r.cacheReadTokens || 0) / cacheDenom : 0;

              return (
                <div
                  key={rowKey}
                  className={`rounded-md transition-colors ${
                    isErr ? 'bg-rose-500/[0.10]' : 'hover:bg-white/[0.05]'
                  }`}
                >
                  <button
                    type="button"
                    onClick={() => setExpandedId(expanded ? null : rowKey)}
                    aria-expanded={expanded}
                    className="sx-columns w-full py-2 text-left text-[12px]"
                  >
                    <span className="tabular-nums font-data flex items-center gap-0.5 text-[11.5px] text-[#94A3B8]">
                      {expanded ? (
                        <ChevronDown className="h-3 w-3 shrink-0" />
                      ) : (
                        <ChevronRight className="h-3 w-3 shrink-0" />
                      )}
                      {formatTime(r.timestampMs)}
                    </span>

                    <div className="grid min-w-0 gap-0.5">
                      <div className="flex min-w-0 items-center gap-1">
                      {r.isSubagent && (
                        <span
                          title={`子 Agent：${r.subagentName || r.subagentId || ''}`}
                          className="inline-flex shrink-0 items-center text-sky-300"
                        >
                          <Bot size={14} aria-label="子任务" />
                        </span>
                      )}
                      <span title={r.model} className="truncate font-semibold text-[#F8FAFC]">
                        {shortModelName(r.model)}
                      </span>
                      </div>
                      <span title={r.sessionName} className="truncate text-[11.5px] text-[#94A3B8]">
                        {r.sessionName || r.source}
                      </span>
                    </div>

                    <span className="tabular-nums font-data text-right text-[11.5px] text-[#E2E8F0]">
                      {formatLatencyMs(r.ttftMs, r.ttftApproximate)}
                    </span>

                    <span className="tabular-nums font-data text-right text-[11.5px] text-[#CBD5E1]">
                      {formatLatencyMs(r.totalDurationMs)}
                    </span>

                    <span className="tabular-nums font-data text-right text-[11.5px] text-sky-200">
                      {formatTokPerSec(r.tokensPerSec, r.tokensPerSecApprox)}
                    </span>

                    <span className="tabular-nums font-data text-right text-[12px] font-semibold text-[#F8FAFC]">
                      {hideCost
                        ? formatTokens(totalTok)
                        : formatCostWithCurrency(r.costUsd, r.hasCost, currency, exchangeRate)}
                    </span>
                  </button>

                  {/* 行内原地展开：完整 Token 构成、思考/工具流耗时拆解 */}
                  {expanded && (
                    <div className="sx-reveal border-t border-white/[0.08] bg-black/35 px-3 py-2.5 text-[12px] text-[#E2E8F0]">
                      <div className="sx-breakdown" role="img" aria-label="Token 构成">
                        {[r.inputTokens, r.cacheCreationTokens, r.cacheReadTokens, r.outputTokens].map((amount, index) => (
                          <span key={index} style={{ flexGrow: amount, backgroundColor: `var(--viz-${['input', 'cache-write', 'cache-read', 'output'][index]})` }} />
                        ))}
                      </div>
                      <div className="sx-token-labels grid grid-cols-2 gap-y-1.5 min-[460px]:grid-cols-[1fr_1fr_1.5fr_1fr]">
                        <div>
                          <span className="text-[#94A3B8]">新输入：</span>
                          <span className="tabular-nums font-data">{formatTokens(r.inputTokens)}</span>
                        </div>
                        <div>
                          <span className="text-[#94A3B8]">缓存写：</span>
                          <span className="tabular-nums font-data">
                            {formatTokens(r.cacheCreationTokens)}
                          </span>
                        </div>
                        <div>
                          <span className="text-[#94A3B8]">缓存读：</span>
                          <span className="tabular-nums font-data">
                            {formatTokens(r.cacheReadTokens)} ({formatPercent(cacheHit)})
                          </span>
                        </div>
                        <div>
                          <span className="text-[#94A3B8]">输出：</span>
                          <span className="tabular-nums font-data">{formatTokens(r.outputTokens)}</span>
                        </div>
                      </div>

                      <div className="mt-2 flex flex-wrap items-center gap-x-4 gap-y-1.5 border-t border-white/[0.07] pt-2 text-[12px] [overflow-wrap:anywhere]">
                        <span>
                          <span className="text-[#94A3B8]">思考耗时：</span>
                          <span className="tabular-nums font-data">
                            {formatLatencyMs(r.thinkingMs || 0)}
                          </span>
                          <DurationBar duration={r.thinkingMs} total={r.totalDurationMs} />
                        </span>
                        <span>
                          <span className="text-[#94A3B8]">工具流耗时：</span>
                          <span className="tabular-nums font-data">
                            {formatLatencyMs(r.toolStreamMs || 0)}
                          </span>
                          <DurationBar duration={r.toolStreamMs} total={r.totalDurationMs} />
                        </span>
                        <span>
                          <span className="text-[#94A3B8]">来源：</span>
                          <span className="font-data">{r.source}</span>
                        </span>
                        {r.isSubagent && (
                          <span>
                            <span className="text-[#94A3B8]">子 Agent：</span>
                            <span>{r.subagentName || r.subagentId}</span>
                          </span>
                        )}
                      </div>

                      {!privacyMode && r.errorSummary && (
                        <div className="mt-2 rounded border border-rose-500/35 bg-rose-500/[0.14] px-2.5 py-1.5 text-rose-200">
                          {r.errorSummary}
                        </div>
                      )}
                    </div>
                  )}
                </div>
              );
            })
          )}
        </div>
      </div>
    </section>
  );
}

function DurationBar({ duration, total }: { duration?: number; total: number }) {
  if (!duration || !total) return null;
  return (
    <span className="mt-1 block h-[3px] rounded-full bg-white/10">
      <span className="block h-full rounded-full bg-sky-300" style={{ width: `${Math.min(100, duration / total * 100)}%` }} />
    </span>
  );
}

function KpiCard({ label, value, partial }: { label: string; value: string; partial?: boolean }) {
  return (
    <div className="min-w-0 px-2 py-1">
      <div className="truncate text-[12px] text-[#94A3B8]">{label}{partial && <span className="ml-1 rounded bg-amber-500/15 px-1 text-amber-300">部分估算</span>}</div>
      <div title={value} className="truncate text-[14px] font-semibold tabular-nums text-[#F8FAFC]">
        {value}
      </div>
    </div>
  );
}
