import { useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react';
import { requestRowKey, useExpandedRequest } from '../utils/requestRow';
import {
  AlertTriangle,
  ArrowDown,
  Bot,
  Check,
  ChevronDown,
  ChevronRight,
  Copy,
  FolderOpen,
  Layers,
  MessageSquare,
  Terminal,
  Wrench,
  X,
} from 'lucide-react';
import type {
  CurrencyCode,
  ErrorCategory,
  LogEntry,
  LogFilterKind,
  RequestMetricView,
} from '../types/sidexis';
import {
  errorCategories,
  filterLogs,
  formatCostWithCurrency,
  formatLatencyMs,
  formatTime,
  formatTokPerSec,
  formatTokens,
  shortModelName,
} from '../utils/format';

export function ErrorFilters({ categories, selected, onSelect, description }: {
  categories: (ErrorCategory | undefined)[];
  selected?: ErrorCategory;
  onSelect: (value?: ErrorCategory) => void;
  description: string;
}) {
  const counts = new Map<ErrorCategory, number>();
  for (const category of categories) {
    if (category) counts.set(category, (counts.get(category) ?? 0) + 1);
  }
  return (
    <div role="group" className="sx-error-filters" aria-label={description} title={description}>
      {(Object.keys(errorCategories) as ErrorCategory[]).map(key => (
        <button type="button" key={key} data-tone={errorCategories[key].tone} aria-pressed={selected === key}
          onClick={() => onSelect(selected === key ? undefined : key)}>
          {errorCategories[key].label} <span>{counts.get(key) ?? 0}</span>
        </button>
      ))}
    </div>
  );
}

const DETAIL_TRUNCATE_LIMIT = 4000;

interface LogStreamProps {
  privacyMode?: boolean;
  logs: LogEntry[];
  requests?: RequestMetricView[];
  currency?: CurrencyCode | string;
  exchangeRate?: number;
  hideCost?: boolean;
  selectedSubagentId: string | null;
  selectedSubagentName?: string;
  sessionLogPath?: string;
  sessionProjectPath?: string;
  onClearSubagentFilter: () => void;
  onOpenPath: (target: 'log' | 'project') => void;
}

const FILTER_OPTIONS: { key: LogFilterKind; label: string }[] = [
  { key: 'all', label: '全部' },
  { key: 'tools', label: '工具' },
  { key: 'errors', label: '异常' },
];

// 底部精简日志抽屉：单行清爽毛玻璃条目（点击才展开详情），支持一键折叠让主视图聚焦于统计仪表
export function LogStream({
  privacyMode = false,
  logs,
  requests = [],
  currency = 'USD',
  exchangeRate = 7.2,
  hideCost = false,
  selectedSubagentId,
  selectedSubagentName,
  sessionLogPath,
  sessionProjectPath,
  onClearSubagentFilter,
  onOpenPath,
}: LogStreamProps) {
  const [drawerTab, setDrawerTab] = useState<'logs' | 'requests'>('logs');
  const [filterKind, setFilterKind] = useState<LogFilterKind>('all');
  const [drawerCollapsed, setDrawerCollapsed] = useState(false);
  const [expandedIds, setExpandedIds] = useState<Record<string, boolean>>({});
  const [fullTextIds, setFullTextIds] = useState<Record<string, boolean>>({});
  const [copiedId, setCopiedId] = useState<string | null>(null);
  const [copyFailed, setCopyFailed] = useState(false);

  const listRef = useRef<HTMLDivElement>(null);
  const [scrollPaused, setScrollPaused] = useState(false);
  const [unreadCount, setUnreadCount] = useState(0);
  const prevCountRef = useRef(0);

  const [category, setCategory] = useState<ErrorCategory>();
  const retainedLogs = useMemo(
    () => filterLogs(logs.slice(-500), filterKind, selectedSubagentId),
    [logs, filterKind, selectedSubagentId],
  );
  const filteredLogs = useMemo(() => category && filterKind === 'errors'
    ? retainedLogs.filter(entry => (entry.errorCategory || 'other') === category) : retainedLogs,
  [category, filterKind, retainedLogs]);

  const filteredRequests = useMemo(() => {
    const list = selectedSubagentId
      ? requests.filter((r) => r.subagentId === selectedSubagentId)
      : requests;
    return [...list].reverse();
  }, [requests, selectedSubagentId]);
  const [expandedReqId, setExpandedReqId] = useExpandedRequest(filteredRequests);

  // 选中子 Agent 联动筛选时自动展开日志区
  useEffect(() => {
    if (selectedSubagentId && drawerCollapsed) {
      setDrawerCollapsed(false);
    }
  }, [selectedSubagentId, drawerCollapsed]);

  // 智能滚底：未手动暂停时自动贴底，暂停时累计未读新日志条数
  useEffect(() => {
    const prevCount = prevCountRef.current;
    const nextCount = filteredLogs.length;
    prevCountRef.current = nextCount;

    if (nextCount === 0) {
      setUnreadCount(0);
      return;
    }

    if (scrollPaused || drawerCollapsed) {
      if (nextCount > prevCount) {
        setUnreadCount((c) => c + (nextCount - prevCount));
      }
      return;
    }

    const el = listRef.current;
    if (el) {
      el.scrollTop = el.scrollHeight;
    }
  }, [filteredLogs.length, scrollPaused, drawerCollapsed, drawerTab]);

  const handleScroll = () => {
    const el = listRef.current;
    if (!el) {
      return;
    }
    const distanceToBottom = el.scrollHeight - el.scrollTop - el.clientHeight;
    const nearBottom = distanceToBottom <= 24;
    if (nearBottom) {
      if (scrollPaused) {
        setScrollPaused(false);
      }
      if (unreadCount > 0) {
        setUnreadCount(0);
      }
    } else if (!scrollPaused) {
      setScrollPaused(true);
    }
  };

  const scrollToBottom = () => {
    setScrollPaused(false);
    setUnreadCount(0);
    const el = listRef.current;
    if (el) {
      el.scrollTop = el.scrollHeight;
    }
  };

  const toggleExpand = (id: string) => {
    setExpandedIds((prev) => ({ ...prev, [id]: !prev[id] }));
  };

  const copyGeneration = useRef(0);
  useLayoutEffect(() => {
    setExpandedIds({});
    setExpandedReqId(null);
    setFullTextIds({});
    setCopiedId(null);
    setCopyFailed(false);
    setCategory(undefined);
    setFilterKind('all');
    return () => { copyGeneration.current++; };
  }, [privacyMode]);
  const handleCopy = async (entry: LogEntry) => {
    if (privacyMode) return;
    const generation = ++copyGeneration.current;
    const text = entry.rawPayload || entry.detail || `${entry.title}: ${entry.summary}`;
    try {
      await navigator.clipboard.writeText(text);
      if (generation !== copyGeneration.current) return;
      setCopyFailed(false);
    } catch {
      if (generation !== copyGeneration.current) return;
      setCopyFailed(true);
    }
    setCopiedId(entry.id);
    window.setTimeout(() => {
      if (generation === copyGeneration.current) setCopiedId((cur) => (cur === entry.id ? null : cur));
    }, 1400);
  };

  const targetExplorerPath = sessionLogPath || sessionProjectPath || '';

  return (
    <section
      aria-label="精简日志流"
      className={`relative flex min-h-0 flex-col px-2.5 pt-2 pb-2.5 ${
        drawerCollapsed ? 'shrink-0' : 'sx-log flex-1'
      }`}
    >
      <div className="sx-glass-panel flex min-h-0 flex-1 flex-col overflow-hidden rounded-xl">
        {/* 顶部控制条：可折叠「执行日志 / 请求明细」切换 + 紧凑分段筛选器 */}
        <div className="sx-log-head shrink-0">
          <div className="flex items-center gap-1">
            <button
              type="button"
              onClick={() => setDrawerCollapsed((v) => !v)}
              aria-expanded={!drawerCollapsed}
              aria-label="折叠或展开底部抽屉"
              className="rounded p-0.5 text-[#94A3B8] transition-colors hover:bg-white/[0.09] hover:text-[#F8FAFC]"
            >
              {drawerCollapsed ? (
                <ChevronRight className="h-3.5 w-3.5" />
              ) : (
                <ChevronDown className="h-3.5 w-3.5" />
              )}
            </button>

            <div className="sx-segments">
              <button
                type="button"
                aria-pressed={drawerTab === 'logs'}
                onClick={() => {
                  setDrawerTab('logs');
                  if (drawerCollapsed) setDrawerCollapsed(false);
                }}
                className={`inline-flex items-center gap-1 rounded px-1.5 py-0.5 text-[12px] font-medium transition-colors ${
                  drawerTab === 'logs'
                    ? 'bg-white/[0.15] text-[#F8FAFC]'
                    : 'text-[#CBD5E1] hover:text-[#F8FAFC]'
                }`}
              >
                <span>执行日志</span>
                <span className="tabular-nums font-data text-[11px] text-[#94A3B8]">
                  {filteredLogs.length}
                </span>
              </button>
              <button
                type="button"
                aria-pressed={drawerTab === 'requests'}
                onClick={() => {
                  setDrawerTab('requests');
                  if (drawerCollapsed) setDrawerCollapsed(false);
                }}
                className={`inline-flex items-center gap-1 rounded px-1.5 py-0.5 text-[12px] font-medium transition-colors ${
                  drawerTab === 'requests'
                    ? 'bg-white/[0.15] text-[#F8FAFC]'
                    : 'text-[#CBD5E1] hover:text-[#F8FAFC]'
                }`}
              >
                <span>请求明细</span>
                <span className="tabular-nums font-data text-[11px] text-[#94A3B8]">
                  {filteredRequests.length}
                </span>
              </button>
            </div>
          </div>

          {!drawerCollapsed && drawerTab === 'logs' && (
            <div className="sx-filters">
              {FILTER_OPTIONS.map((opt) => {
                const active = filterKind === opt.key;
                return (
                  <button
                    key={opt.key}
                    type="button"
                    aria-pressed={active}
                    onClick={() => { setFilterKind(opt.key); setCategory(undefined); }}
                    className={`rounded-md px-1.5 py-0.5 text-[11.5px] font-medium transition-colors duration-150 ${
                      active
                        ? 'bg-white/[0.15] text-[#F8FAFC]'
                        : 'text-[#CBD5E1] hover:text-[#F8FAFC]'
                    }`}
                  >
                    {opt.label}
                  </button>
                );
              })}
            </div>
          )}
        </div>

        {!drawerCollapsed && drawerTab === 'logs' && filterKind === 'errors' && (
          <ErrorFilters categories={retainedLogs.map(entry => entry.errorCategory || 'other')}
            selected={category} onSelect={setCategory} description="仅统计当前会话保留的异常日志，再次点击取消筛选" />
        )}

        {/* 子 Agent 联动筛选提示条 */}
        {!drawerCollapsed && selectedSubagentId && (
          <div className="sx-reveal flex shrink-0 items-center justify-between gap-2 border-b border-sky-400/25 bg-sky-500/[0.14] px-2.5 py-1.5 text-[12px] text-sky-200">
            <span className="truncate">
              仅看子 Agent：{selectedSubagentName || selectedSubagentId}
            </span>
            <button
              type="button"
              aria-label="清除子 Agent 过滤"
              onClick={onClearSubagentFilter}
              className="shrink-0 rounded p-0.5 transition-colors hover:bg-sky-400/25"
            >
              <X className="h-3.5 w-3.5" />
            </button>
          </div>
        )}

        {/* 紧凑请求明细模式 */}
        {!drawerCollapsed && drawerTab === 'requests' && (
          <div
            data-testid="compact-requests-list"
            className="sx-reveal min-h-0 flex-1 divide-y divide-white/[0.06] overflow-y-auto px-1.5 py-1"
          >
            {filteredRequests.length === 0 ? (
              <div className="flex h-full min-h-[56px] items-center justify-center text-[12.5px] text-[#94A3B8]">
                当前会话暂无逐条请求记录
              </div>
            ) : (
              filteredRequests.map((r) => {
                const rowKey = requestRowKey(r);
                const isExp = expandedReqId === rowKey;
                const isErr = r.status === 'error' || r.status === 'rate_limited';
                return (
                  <div
                    key={rowKey}
                    className={`rounded-md transition-colors ${
                      isErr ? 'bg-rose-500/[0.10]' : 'hover:bg-white/[0.05]'
                    }`}
                  >
                    <button
                      type="button"
                      onClick={() => setExpandedReqId(isExp ? null : rowKey)}
                      aria-expanded={isExp}
                      className="flex w-full items-center gap-1.5 px-1.5 py-2 text-left text-[11.5px]"
                    >
                      {r.isSubagent && (
                        <span className="shrink-0 rounded border border-cyan-400/35 bg-cyan-500/[0.16] px-1 py-0.5 text-[11px] leading-none text-cyan-200">
                          子
                        </span>
                      )}
                      <span title={r.model} className="font-data min-w-0 flex-1 truncate font-medium text-[#F8FAFC]">
                        {shortModelName(r.model)}
                      </span>
                      <span className="tabular-nums font-data shrink-0 text-[#CBD5E1]">
                        {formatLatencyMs(r.ttftMs, r.ttftApproximate)}
                      </span>
                      <span className="tabular-nums font-data shrink-0 text-sky-200">
                        {formatTokPerSec(r.tokensPerSec, r.tokensPerSecApprox)}
                      </span>
                      {!hideCost && (
                        <span className="tabular-nums font-data shrink-0 font-medium text-[#F8FAFC]">
                          {formatCostWithCurrency(r.costUsd, r.hasCost, currency, exchangeRate, true)}
                        </span>
                      )}
                    </button>
                    {isExp && (
                      <div className="sx-reveal space-y-1 border-t border-white/[0.08] bg-black/35 px-2.5 py-2 text-[11.5px] text-[#E2E8F0]">
                        <div className="flex flex-wrap gap-x-3 gap-y-1 font-data tabular-nums">
                          <span>耗时 {formatLatencyMs(r.totalDurationMs)}</span>
                          <span>入 {formatTokens(r.inputTokens)}</span>
                          <span>缓读 {formatTokens(r.cacheReadTokens)}</span>
                          <span>出 {formatTokens(r.outputTokens)}</span>
                        </div>
                        {(r.thinkingMs || r.toolStreamMs) ? (
                          <div className="flex flex-wrap gap-x-3 font-data tabular-nums text-[#CBD5E1]">
                            <span>思考 {formatLatencyMs(r.thinkingMs || 0)}</span>
                            <span>工具流 {formatLatencyMs(r.toolStreamMs || 0)}</span>
                          </div>
                        ) : null}
                        {!privacyMode && r.errorSummary && (
                          <div className="text-rose-300">{r.errorSummary}</div>
                        )}
                      </div>
                    )}
                  </div>
                );
              })
            )}
          </div>
        )}

        {/* 极清单行时间轴列表（默认单行低视觉负担，点击原位展开详情） */}
        {!drawerCollapsed && drawerTab === 'logs' && (
          <div
            ref={listRef}
            data-testid="log-scroll-container"
            onScroll={handleScroll}
            className="sx-reveal min-h-0 flex-1 divide-y divide-white/[0.06] overflow-y-auto px-1.5 py-1"
          >
            {filteredLogs.length === 0 ? (
              <div className="flex h-full min-h-[56px] items-center justify-center text-[12.5px] text-[#94A3B8]">
                当前筛选条件下暂无记录
              </div>
            ) : (
              filteredLogs.map((entry) => {
                if (entry.kind === 'compact') {
                  return (
                    <div
                      key={entry.id}
                      data-testid="compact-divider"
                      className="flex items-center gap-2 px-1 py-2 text-[11.5px] text-violet-200"
                    >
                      <span className="h-px flex-1 bg-violet-400/35" />
                      <span className="inline-flex shrink-0 items-center gap-1 rounded-full border border-violet-400/35 bg-violet-500/[0.16] px-2.5 py-0.5 font-medium">
                        <Layers className="h-3 w-3 text-violet-300" />
                        <span>上下文已压缩</span>
                      </span>
                      <span className="h-px flex-1 bg-violet-400/35" />
                    </div>
                  );
                }

                const isError = entry.isError || entry.kind === 'error';
                const isExpanded = !privacyMode && Boolean(expandedIds[entry.id]);
                const rawDetail = isExpanded ? entry.detail || entry.rawPayload || '' : '';
                const isOverLimit = rawDetail.length > DETAIL_TRUNCATE_LIMIT;
                const showFull = Boolean(fullTextIds[entry.id]);
                const displayedDetail =
                  isOverLimit && !showFull
                    ? `${rawDetail.slice(0, DETAIL_TRUNCATE_LIMIT)}\n…（已截断，共 ${rawDetail.length} 字符）`
                    : isExpanded && !isOverLimit ? formatDetail(rawDetail) : rawDetail;

                return (
                  <div
                    key={entry.id}
                    className={`rounded-md transition-colors ${
                      isError ? 'bg-rose-500/[0.10]' : 'hover:bg-white/[0.05]'
                    }`}
                  >
                    <button
                      type="button"
                      disabled={privacyMode}
                      onClick={() => toggleExpand(entry.id)}
                      title={privacyMode ? '隐私模式下已禁用展开与复制原文' : `${entry.title} · ${entry.summary}`}
                      aria-expanded={isExpanded}
                      className="sx-log-row flex w-full items-center gap-1.5 px-1.5 py-2 text-left"
                    >
                      <span className="shrink-0">{renderKindIcon(entry)}</span>
                      <span
                        className={`shrink-0 max-w-[100px] truncate text-[12.5px] font-medium ${
                          isError ? 'text-rose-200' : 'text-[#F8FAFC]'
                        }`}
                      >
                        {privacyMode ? (isError ? errorCategories[entry.errorCategory || 'other'].label : '日志') : entry.title}
                      </span>
                      <span className="min-w-0 flex-1 truncate text-[12.5px] text-[#CBD5E1]">
                        {entry.summary}
                      </span>
                      <span className="tabular-nums font-data shrink-0 text-[11.5px] text-[#94A3B8]">
                        {formatTime(entry.timestampMs)}
                      </span>
                    </button>

                    {/* 原位手风琴详情区 */}
                    {isExpanded && (
                      <div className="sx-reveal border-t border-white/[0.08] bg-black/35 px-2.5 py-2">
                        {displayedDetail ? (
                          <pre className="font-data max-h-52 overflow-auto whitespace-pre-wrap break-all rounded-md border border-white/[0.09] bg-black/50 p-2.5 text-[12px] leading-relaxed text-[#E2E8F0]">
                            {displayedDetail}
                          </pre>
                        ) : (
                          <div className="text-[12px] text-[#94A3B8]">无附加原始载荷</div>
                        )}

                        <div className="mt-2 flex items-center justify-between gap-1.5">
                          <div>
                            {isOverLimit && !showFull && (
                              <button
                                type="button"
                                onClick={() =>
                                  setFullTextIds((prev) => ({ ...prev, [entry.id]: true }))
                                }
                                className="rounded-md border border-sky-400/35 bg-sky-500/[0.18] px-2.5 py-1 text-[11.5px] font-medium text-sky-100 transition-colors hover:bg-sky-500/28"
                              >
                                展开全部
                              </button>
                            )}
                          </div>

                          <div className="flex items-center gap-1.5">
                            <button
                              type="button"
                              onClick={() => handleCopy(entry)}
                              className="inline-flex items-center gap-1 rounded-md border border-white/[0.12] bg-white/[0.07] px-2 py-1 text-[11.5px] text-[#E2E8F0] transition-colors hover:bg-white/[0.14]"
                            >
                              {copiedId === entry.id && copyFailed ? <span role="alert">复制失败</span> : copiedId === entry.id ? (
                                <>
                                  <Check className="h-3 w-3 text-emerald-400" />
                                  已复制
                                </>
                              ) : (
                                <>
                                  <Copy className="h-3 w-3" />
                                  复制
                                </>
                              )}
                            </button>

                            {targetExplorerPath && (
                              <button
                                type="button"
                                onClick={() => onOpenPath(sessionLogPath ? 'log' : 'project')}
                                className="inline-flex items-center gap-1 rounded-md border border-white/[0.12] bg-white/[0.07] px-2 py-1 text-[11.5px] text-[#E2E8F0] transition-colors hover:bg-white/[0.14]"
                              >
                                <FolderOpen className="h-3 w-3" />
                                定位原日志
                              </button>
                            )}
                          </div>
                        </div>
                      </div>
                    )}
                  </div>
                );
              })
            )}
          </div>
        )}
      </div>

      {/* 手动上滑暂停滚底时浮现的回底胶囊按钮 */}
      {!drawerCollapsed && drawerTab === 'logs' && scrollPaused && (
        <div className="pointer-events-none absolute inset-x-0 bottom-4 z-20 flex justify-center">
          <button
            type="button"
            data-testid="scroll-to-bottom-btn"
            onClick={scrollToBottom}
            className="sx-reveal pointer-events-auto inline-flex items-center gap-1.5 rounded-full border border-sky-400/45 bg-[var(--sx-float)] px-3.5 py-1.5 text-[12px] font-medium text-sky-200 shadow-[0_8px_24px_-4px_rgba(0,0,0,0.45)] backdrop-blur-md transition-colors hover:border-sky-400/65"
          >
            <ArrowDown className="h-3.5 w-3.5" />
            <span>
              回到底部{unreadCount > 0 ? `（+${unreadCount} 条新日志）` : ''}
            </span>
          </button>
        </div>
      )}
    </section>
  );
}

function formatDetail(text: string): string {
  if (!/^\s*[{[]/.test(text)) return text;
  try {
    return JSON.stringify(JSON.parse(text), null, 2);
  } catch {
    return text;
  }
}

function renderKindIcon(entry: LogEntry) {
  if (entry.isError || entry.kind === 'error') {
    return <AlertTriangle className="h-3.5 w-3.5 text-rose-400" />;
  }
  switch (entry.kind) {
    case 'tool_call':
      return <Wrench className="h-3.5 w-3.5 text-sky-300" />;
    case 'tool_result':
      return <Terminal className="h-3.5 w-3.5 text-emerald-300" />;
    case 'subagent':
      return <Bot className="h-3.5 w-3.5 text-cyan-300" />;
    case 'user_prompt':
      return <MessageSquare className="h-3.5 w-3.5 text-slate-200" />;
    default:
      return <Terminal className="h-3.5 w-3.5 text-slate-300" />;
  }
}
