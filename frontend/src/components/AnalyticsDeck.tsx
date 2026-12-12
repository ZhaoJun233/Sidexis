import { useMemo, useState } from 'react';
import { BarChart3, ChevronDown, ChevronRight } from 'lucide-react';
import type { LogEntry, SessionView } from '../types/sidexis';
import {
  formatLatencyMs,
  formatPercent,
  formatTime,
  formatTokPerSec,
  formatTokens,
  getContextLevelStyles,
} from '../utils/format';

export interface HistoryPoint {
  ts: number;
  ratio: number;
  tokens: number;
}

interface AnalyticsDeckProps {
  session: SessionView;
  trendPoints: HistoryPoint[];
}

type ChartTab = 'tokens' | 'speed' | 'events' | 'trend';

interface TokenBarItem {
  key: 'cacheRead' | 'cacheWrite' | 'input' | 'output';
  label: string;
  tokens: number;
  share: number;
  color: string;
}

interface EventColItem {
  key: string;
  label: string;
  count: number;
  color: string;
}

// 统计图表面板：提供 Token 构成横向条形统计图、事件分布柱状统计图与实时水位趋势折线图
export function AnalyticsDeck({ session, trendPoints }: AnalyticsDeckProps) {
  const [activeTab, setActiveTab] = useState<ChartTab>('tokens');
  const [collapsed, setCollapsed] = useState(false);
  const [hoveredTokenKey, setHoveredTokenKey] = useState<TokenBarItem['key'] | null>(null);
  const [hoveredEventKey, setHoveredEventKey] = useState<string | null>(null);
  const [hoveredPointIdx, setHoveredPointIdx] = useState<number | null>(null);

  const { context, logs } = session;
  const levelStyles = getContextLevelStyles(context.level);

  // 真实 4 类 Token 构成数据（横向条形统计图）
  const tokenBars = useMemo<TokenBarItem[]>(() => {
    const raw: Omit<TokenBarItem, 'share'>[] = [
      {
        key: 'cacheRead',
        label: '缓存读',
        tokens: Math.max(0, context.totalCacheReadTokens || 0),
        color: 'var(--viz-cache-read)',
      },
      {
        key: 'cacheWrite',
        label: '缓存写',
        tokens: Math.max(0, context.totalCacheCreationTokens || 0),
        color: 'var(--viz-cache-write)',
      },
      {
        key: 'input',
        label: '新输入',
        tokens: Math.max(0, context.totalInputTokens || 0),
        color: 'var(--viz-input)',
      },
      {
        key: 'output',
        label: '输出',
        tokens: Math.max(0, context.totalOutputTokens || 0),
        color: 'var(--viz-output)',
      },
    ];
    const total = raw.reduce((acc, item) => acc + item.tokens, 0);
    if (total <= 0) {
      return [];
    }
    return raw.map((item) => ({
      ...item,
      share: item.tokens / total,
    }));
  }, [
    context.totalCacheReadTokens,
    context.totalCacheCreationTokens,
    context.totalInputTokens,
    context.totalOutputTokens,
  ]);

  const maxTokenVal = useMemo(
    () => Math.max(1, ...tokenBars.map((b) => b.tokens)),
    [tokenBars],
  );

  // 真实日志事件分布数据（垂直柱状统计图 + 高频工具排行）
  const { eventCols, topTools } = useMemo(() => {
    let toolCallCount = 0;
    let toolResultCount = 0;
    let subagentCount = 0;
    let errorCount = 0;
    const toolFreq = new Map<string, number>();

    for (const entry of logs as LogEntry[]) {
      if (entry.isError || entry.kind === 'error') {
        errorCount += 1;
      } else if (entry.kind === 'tool_call') {
        toolCallCount += 1;
      } else if (entry.kind === 'tool_result') {
        toolResultCount += 1;
      } else if (entry.kind === 'subagent') {
        subagentCount += 1;
      }
      if (entry.toolName) {
        toolFreq.set(entry.toolName, (toolFreq.get(entry.toolName) ?? 0) + 1);
      }
    }

    const cols: EventColItem[] = [
      { key: 'tool_call', label: '工具调用', count: toolCallCount, color: 'var(--viz-cache-read)' },
      { key: 'tool_result', label: '工具返回', count: toolResultCount, color: 'var(--viz-input)' },
      { key: 'subagent', label: '子任务', count: subagentCount, color: 'var(--viz-output)' },
      { key: 'error', label: '异常重试', count: errorCount, color: 'var(--viz-cache-write)' },
    ];

    const sortedTools = Array.from(toolFreq.entries())
      .sort((a, b) => b[1] - a[1])
      .slice(0, 4);

    return { eventCols: cols, topTools: sortedTools };
  }, [logs]);

  const maxEventCount = useMemo(
    () => Math.max(1, ...eventCols.map((c) => c.count)),
    [eventCols],
  );

  return (
    <section aria-label="统计图表" className="shrink-0 px-2.5 pt-2">
      <div className="sx-glass-panel rounded-xl px-3 py-2.5">
        {/* 图表区头部：标题 + 四视图切换器 + 折叠开关 */}
        <div className="flex items-center justify-between gap-1.5">
          <button
            type="button"
            aria-expanded={!collapsed}
            onClick={() => setCollapsed((v) => !v)}
            className="flex items-center gap-1 text-[13px] font-semibold tracking-[-0.01em] text-[#F8FAFC] transition-colors hover:text-sky-200"
          >
            {collapsed ? (
              <ChevronRight className="h-3.5 w-3.5 text-[#94A3B8]" />
            ) : (
              <ChevronDown className="h-3.5 w-3.5 text-[#94A3B8]" />
            )}
            <BarChart3 className="h-3.5 w-3.5 text-sky-300" />
            <span>统计图表</span>
          </button>

          {!collapsed && (
            <div className="sx-segments">
              {(
                [
                  { id: 'tokens', label: 'Token' },
                  { id: 'speed', label: '速度' },
                  { id: 'events', label: '事件' },
                  { id: 'trend', label: '趋势' },
                ] as { id: ChartTab; label: string }[]
              ).map((tab) => {
                const active = activeTab === tab.id;
                return (
                  <button
                    key={tab.id}
                    type="button"
                    aria-pressed={active}
                    onClick={() => setActiveTab(tab.id)}
                    className={`rounded-md px-1.5 py-0.5 text-[11.5px] font-medium transition-colors ${
                      active
                        ? 'bg-white/[0.15] text-[#F8FAFC]'
                        : 'text-[#CBD5E1] hover:text-[#F8FAFC]'
                    }`}
                  >
                    {tab.label}
                  </button>
                );
              })}
            </div>
          )}
        </div>

        {/* 图表主体 */}
        {!collapsed && (
          <div key={activeTab} className="sx-reveal mt-2.5">
            {activeTab === 'tokens' && (
              tokenBars.length === 0 ? (
                <div className="py-3 text-center text-[12px] text-[#94A3B8]">
                  暂无 Token 构成数据
                </div>
              ) : (
                <div className="space-y-1.5" role="img" aria-label="Token 构成横向条形统计图">
                  {tokenBars.map((bar) => {
                    const widthPct =
                      bar.tokens > 0
                        ? Math.max(4, Math.round((bar.tokens / maxTokenVal) * 100))
                        : 0;
                    const dimmed = hoveredTokenKey !== null && hoveredTokenKey !== bar.key;
                    return (
                      <div
                        key={bar.key}
                        onMouseEnter={() => setHoveredTokenKey(bar.key)}
                        onMouseLeave={() => setHoveredTokenKey(null)}
                        className="flex items-center gap-2 transition-opacity duration-150"
                        style={{ opacity: dimmed ? 0.86 : 1 }}
                      >
                        <div className="flex w-[42px] shrink-0 items-center text-[12px] text-[#CBD5E1]">
                          <span className="truncate">{bar.label}</span>
                        </div>

                        {/* 基线左侧直角、数据端 4px 圆角的横向条形图 */}
                        <div className="h-[6px] flex-1 overflow-hidden rounded-r-[4px] bg-white/[0.08]">
                          {widthPct > 0 && (
                            <div
                              className="h-full rounded-r-[4px] transition-[width] duration-300 ease-out"
                              style={{
                                width: `${widthPct}%`,
                                backgroundColor: bar.color,
                              }}
                            />
                          )}
                        </div>

                        <div className="tabular-nums font-data flex w-[84px] shrink-0 items-center justify-end gap-1.5 text-[11.5px]">
                          <span className="font-medium text-[#F8FAFC]">{formatTokens(bar.tokens)}</span>
                          <span className="w-[30px] text-right text-[#94A3B8]">
                            {Math.round(bar.share * 100)}%
                          </span>
                        </div>
                      </div>
                    );
                  })}
                </div>
              )
            )}

            {activeTab === 'speed' && (
              !session.speed || session.speed.requestCount === 0 ? (
                <div className="py-3 text-center text-[12px] text-[#94A3B8]">
                  暂无单次请求速度样本
                </div>
              ) : (
                <div data-testid="speed-overview" className="grid grid-cols-2 gap-2 text-[11.5px]">
                  <div className="rounded-lg border border-white/[0.09] bg-black/30 px-2.5 py-2">
                    <div className="text-[#94A3B8]">均值 / P95 TTFT</div>
                    <div className="tabular-nums font-data mt-0.5 text-[13px] font-semibold text-[#F8FAFC]">
                      {formatLatencyMs(session.speed.avgTtftMs)} /{' '}
                      {formatLatencyMs(session.speed.p95TtftMs)}
                    </div>
                  </div>
                  <div className="rounded-lg border border-white/[0.09] bg-black/30 px-2.5 py-2">
                    <div className="text-[#94A3B8]">平均 / 最近 (tok/s)</div>
                    <div className="tabular-nums font-data mt-0.5 text-[13px] font-semibold text-sky-200">
                      {formatTokPerSec(session.speed.avgTokensPerSec).split(' ')[0]} /{' '}
                      {formatTokPerSec(
                        session.speed.lastTokensPerSec,
                        session.speed.lastTokensApprox,
                      ).split(' ')[0]}
                    </div>
                  </div>
                  <div className="rounded-lg border border-white/[0.09] bg-black/30 px-2.5 py-1.5 text-[12px]">
                    <span className="text-[#94A3B8]">平均耗时 </span>
                    <strong className="tabular-nums font-data font-semibold text-[#E2E8F0]">
                      {formatLatencyMs(session.speed.avgDurationMs)}
                    </strong>
                  </div>
                  <div className="rounded-lg border border-white/[0.09] bg-black/30 px-2.5 py-1.5 text-[12px]">
                    <span className="text-[#94A3B8]">请求次数 </span>
                    <strong className="tabular-nums font-data font-semibold text-[#E2E8F0]">
                      {session.speed.requestCount} 次
                    </strong>
                  </div>
                </div>
              )
            )}

            {activeTab === 'events' && (
              <div>
                {/* 垂直柱状统计图：4 根等宽柱体 + 基线 + 柱顶数值 */}
                <div
                  role="img"
                  aria-label="事件分布柱状统计图"
                  className="grid grid-cols-4 gap-2 pt-1"
                >
                  {eventCols.map((col) => {
                    const heightPct =
                      col.count > 0
                        ? Math.max(12, Math.round((col.count / maxEventCount) * 100))
                        : 4;
                    const dimmed = hoveredEventKey !== null && hoveredEventKey !== col.key;
                    return (
                      <div
                        key={col.key}
                        onMouseEnter={() => setHoveredEventKey(col.key)}
                        onMouseLeave={() => setHoveredEventKey(null)}
                        className="flex flex-col items-center transition-opacity duration-150"
                        style={{ opacity: dimmed ? 0.86 : 1 }}
                      >
                        <span className="tabular-nums font-data mb-1 text-[12px] font-semibold text-[#F8FAFC]">
                          {col.count}
                        </span>
                        <div className="flex h-12 w-full items-end justify-center border-b border-white/[0.14] px-2">
                          <div
                            className="w-4 rounded-t-[4px] transition-[height] duration-300 ease-out"
                            style={{
                              height: `${heightPct}%`,
                              backgroundColor: col.count > 0 ? col.color : 'var(--sx-hairline)',
                            }}
                          />
                        </div>
                        <span className="mt-1.5 text-[11.5px] text-[#CBD5E1]">{col.label}</span>
                      </div>
                    );
                  })}
                </div>

                {/* 高频工具调用微胶囊 */}
                {topTools.length > 0 && (
                  <div className="mt-2 flex flex-wrap items-center gap-1.5 border-t border-white/[0.08] pt-2">
                    <span className="text-[11.5px] text-[#94A3B8]">工具</span>
                    {topTools.map(([tool, cnt]) => (
                      <span
                        key={tool}
                        className="font-data inline-flex items-center gap-1 rounded-md border border-white/[0.1] bg-white/[0.05] px-1.5 py-0.5 text-[11px] text-[#E2E8F0]"
                      >
                        <span title={tool} className="max-w-36 truncate">{tool}</span>
                        <span className="text-[#94A3B8]">×{cnt}</span>
                      </span>
                    ))}
                  </div>
                )}
              </div>
            )}

            {activeTab === 'trend' && (
              trendPoints.length < 2 ? (
                <div className="flex h-16 flex-col items-center justify-center gap-1 text-center">
                  <span className="text-[12.5px] font-medium text-[#CBD5E1]">等待下一次水位采样</span>
                  <span className="text-[11.5px] text-[#94A3B8]">
                    采集到 2 个以上真实变化点后自动绘制曲线
                  </span>
                </div>
              ) : (
                <TrendLineChart
                  points={trendPoints}
                  redThreshold={context.redThreshold}
                  stroke={levelStyles.stroke}
                  fillWash={levelStyles.fillWash}
                  hoveredIdx={hoveredPointIdx}
                  onHoverIdx={setHoveredPointIdx}
                />
              )
            )}
          </div>
        )}
      </div>
    </section>
  );
}

interface TrendLineChartProps {
  points: HistoryPoint[];
  redThreshold: number;
  stroke: string;
  fillWash: string;
  hoveredIdx: number | null;
  onHoverIdx: (idx: number | null) => void;
}

function TrendLineChart({
  points,
  redThreshold,
  stroke,
  fillWash,
  hoveredIdx,
  onHoverIdx,
}: TrendLineChartProps) {
  const width = 268;
  const height = 52;
  const padX = 6;
  const padY = 6;
  const innerW = width - padX * 2;
  const innerH = height - padY * 2;

  const maxY = Math.max(1, ...points.map((p) => p.ratio));
  const coords = points.map((p, idx) => {
    const x = padX + (idx / Math.max(1, points.length - 1)) * innerW;
    const y = padY + (1 - Math.max(0, p.ratio) / maxY) * innerH;
    return { x, y, ...p };
  });

  const linePath = coords
    .map((c, idx) => `${idx === 0 ? 'M' : 'L'} ${c.x.toFixed(1)} ${c.y.toFixed(1)}`)
    .join(' ');
  const areaPath = `${linePath} L ${coords[coords.length - 1].x.toFixed(1)} ${(height - padY).toFixed(1)} L ${coords[0].x.toFixed(1)} ${(height - padY).toFixed(1)} Z`;

  const redY = padY + (1 - Math.min(maxY, redThreshold) / maxY) * innerH;
  const activePoint = coords[hoveredIdx ?? -1] ?? coords[coords.length - 1];

  return (
    <div>
      <div className="mb-1.5 flex items-center justify-between text-[11.5px]">
        <span className="text-[#94A3B8]">采样点 {points.length}</span>
        <span className="tabular-nums font-data font-medium text-[#F8FAFC]">
          {formatTime(activePoint.ts)} · {formatPercent(activePoint.ratio)} (
          {formatTokens(activePoint.tokens)})
        </span>
      </div>

      <svg
        viewBox={`0 0 ${width} ${height}`}
        className="h-[52px] w-full overflow-visible"
        role="img"
        aria-label="上下文水位实时变化趋势图"
        onMouseLeave={() => onHoverIdx(null)}
      >
        <line
          x1={padX}
          y1={redY}
          x2={width - padX}
          y2={redY}
          stroke="rgba(244, 63, 94, 0.32)"
          strokeWidth={1}
        />
        <path d={areaPath} fill={fillWash} />
        <path
          d={linePath}
          fill="none"
          stroke={stroke}
          strokeWidth={2}
          strokeLinecap="round"
          strokeLinejoin="round"
        />
        {hoveredIdx !== null && coords[hoveredIdx] && (
          <line
            x1={coords[hoveredIdx].x}
            y1={padY}
            x2={coords[hoveredIdx].x}
            y2={height - padY}
            stroke="var(--sx-hairline-strong)"
            strokeWidth={1}
          />
        )}
        <circle
          cx={activePoint.x}
          cy={activePoint.y}
          r={4}
          fill={stroke}
          stroke="var(--sx-surface-1)"
          strokeWidth={2}
        />
        {coords.map((c, idx) => {
          const stepW = innerW / Math.max(1, coords.length - 1);
          const x = Math.max(0, c.x - stepW / 2);
          return (
            <rect
              key={`${c.ts}-${idx}`}
              x={x}
              y={0}
              width={Math.max(10, stepW)}
              height={height}
              fill="transparent"
              onMouseEnter={() => onHoverIdx(idx)}
            />
          );
        })}
      </svg>
    </div>
  );
}
