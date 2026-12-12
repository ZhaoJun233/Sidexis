import { useId, useState } from 'react';
import { FolderOpen, Layers, SlidersHorizontal } from 'lucide-react';
import type { CurrencyCode, SessionView } from '../types/sidexis';
import {
  formatCostWithCurrency,
  formatPercent,
  formatTokens,
  getContextLevelStyles,
  shortModelName,
} from '../utils/format';

interface ContextMeterProps {
  session: SessionView;
  hideCost: boolean;
  currency?: CurrencyCode | string;
  exchangeRate?: number;
  onToggleCurrency?: () => void;
  onSetWindowOverride: (sessionId: string, tokens: number) => void;
  onOpenPath: (target: 'log' | 'project') => void;
}

const WINDOW_PRESETS = [
  { label: '默认', value: 0 },
  { label: '128K', value: 128_000 },
  { label: '200K', value: 200_000 },
  { label: '1M', value: 1_000_000 },
];

export function ContextMeter({
  session,
  hideCost,
  currency = 'USD',
  exchangeRate = 7.2,
  onToggleCurrency,
  onSetWindowOverride,
  onOpenPath,
}: ContextMeterProps) {
  const [overrideOpen, setOverrideOpen] = useState(false);
  const gradient = useId();
  const { context } = session;
  const styles = getContextLevelStyles(context.level);
  const clampedPct = Math.max(0, Math.min(100, context.ratio * 100));
  const remaining = Math.max(0, context.windowTokens - context.currentTokens);
  const total = (context.totalCacheReadTokens || 0) + (context.totalCacheCreationTokens || 0) +
    (context.totalInputTokens || 0) + (context.totalOutputTokens || 0);
  const percent = formatPercent(context.ratio);
  const cost = formatCostWithCurrency(context.estimatedCostUsd, context.hasCost, currency, exchangeRate);

  return (
    <section aria-label="上下文水位" className="sx-meter shrink-0 px-2.5 pt-2.5">
      <div className="sx-glass-panel">
        <div className="flex items-center gap-3">
          <div className="sx-dial" style={{ color: styles.stroke }}
            title={`上下文占用 ${percent} · ${context.currentTokens.toLocaleString()} / ${context.windowTokens.toLocaleString()}`}>
            <svg viewBox="0 0 100 100" role="img" aria-label={`上下文圆盘占用 ${percent}`} fill="none">
              <defs>
                <linearGradient id={gradient} x1="0" y1="0" x2="1" y2="1">
                  <stop stopColor="currentColor" stopOpacity=".65" />
                  <stop offset=".67" stopColor="currentColor" />
                  <stop offset="1" stopColor="currentColor" stopOpacity=".9" />
                </linearGradient>
              </defs>
              <g transform="rotate(135 50 50)">
                <circle cx="50" cy="50" r="41" strokeWidth="6" stroke="var(--sx-hairline)" pathLength="100" strokeDasharray="75 100" strokeLinecap="round" />
                <circle cx="50" cy="50" r="41" strokeWidth="6" stroke={`url(#${gradient})`} pathLength="100"
                  strokeDasharray="75 100" strokeDashoffset={75 - clampedPct * .75}
                  strokeLinecap={clampedPct ? 'round' : 'butt'} className="transition-[stroke-dashoffset] duration-300" />
                {Array.from({ length: 41 }, (_, index) => (
                  <path key={index} d={index % 4 ? 'M47 0h2' : 'M46 0h4'}
                    transform={`translate(50 50) rotate(${index * 6.75})`} stroke={index % 4 ? 'var(--sx-hairline-strong)' : 'var(--sx-tick)'} />
                ))}
                <path d="M95 50h5" stroke="var(--color-amber-400)" strokeWidth="2" transform={`rotate(${context.warnThreshold * 270} 50 50)`} />
                <path d="M95 50h5" stroke="var(--color-rose-500)" strokeWidth="2" transform={`rotate(${context.redThreshold * 270} 50 50)`} />
              </g>
            </svg>
            <div className="absolute inset-0 flex flex-col items-center justify-center">
              <strong data-testid="context-percent" className="text-[25px] leading-tight font-semibold tracking-tight text-white">{percent}</strong>
              <span className="text-[12px] text-[#CBD5E1]">上下文</span>
            </div>
            <span className={`absolute bottom-0 rounded-full border px-2 py-0.5 text-[11px] ${styles.badge}`}>{styles.label}</span>
          </div>

          <div className="min-w-0 flex-1">
            <div className="flex items-center gap-1">
              <span title={session.model || '未知模型'} className="flex-1 truncate text-[13px] font-semibold">{shortModelName(session.model)}</span>
              <button type="button" title="手动覆盖当前会话上下文窗口" aria-label="调整当前会话窗口"
                aria-expanded={overrideOpen} onClick={() => setOverrideOpen(!overrideOpen)}
                className={`sx-mini ${context.windowOverride || overrideOpen ? 'text-sky-300' : ''}`}>
                <SlidersHorizontal size={14} />
              </button>
              {(session.projectPath || session.logPath) && (
                <button type="button" title="在资源管理器中定位日志或项目目录" aria-label="定位会话目录"
                  onClick={() => onOpenPath(session.logPath ? 'log' : 'project')} className="sx-mini">
                  <FolderOpen size={15} />
                </button>
              )}
            </div>
            <div className="mt-1 flex items-baseline gap-1.5">
              <strong className="text-[20px] font-semibold">{formatTokens(context.currentTokens)}</strong>
              <span className="text-[#94A3B8]">/ {formatTokens(context.windowTokens)}</span>
              {context.compactCount > 0 && (
                <span title={`已压缩 ${context.compactCount} 次`} className="ml-auto inline-flex items-center gap-1 text-[12px] text-violet-300">
                  <Layers size={13} />{context.compactCount}
                </span>
              )}
            </div>
            <div className="relative my-1.5 h-[4px] overflow-hidden rounded-full bg-white/10">
              <div data-testid="context-progress-bar" className={`h-full rounded-full transition-[width,background-color] duration-300 ${styles.bar}`}
                style={{ width: `${clampedPct}%` }} />
              <span title={`黄线预警 ${formatPercent(context.warnThreshold)}`} className="absolute inset-y-0 w-px bg-amber-300" style={{ left: `${context.warnThreshold * 100}%` }} />
              <span title={`红线预警 ${formatPercent(context.redThreshold)}`} className="absolute inset-y-0 w-px bg-rose-300" style={{ left: `${context.redThreshold * 100}%` }} />
            </div>
            <div className="text-[12px] text-[#CBD5E1]">剩余 {formatTokens(remaining)} Token</div>
          </div>
        </div>
        {overrideOpen && (
          <div className="sx-reveal mt-3 flex items-center justify-between gap-1 text-[12px]">
            窗口上限
            <div className="sx-segments">
              {WINDOW_PRESETS.map((preset) => (
                <button key={preset.value} type="button" aria-pressed={context.windowOverride === preset.value}
                  onClick={() => { onSetWindowOverride(session.id, preset.value); setOverrideOpen(false); }}>
                  {preset.label}
                </button>
              ))}
            </div>
          </div>
        )}
        <div className="sx-metrics">
          <div title={`输入 ${(context.totalInputTokens || 0).toLocaleString()} · 输出 ${(context.totalOutputTokens || 0).toLocaleString()}`}>
            累计 Token<strong>{formatTokens(total)}</strong>
          </div>
          <div>缓存命中<strong>{formatPercent(context.cacheHitRate)}</strong></div>
          {!hideCost && (
            <button type="button" data-testid="cost-display" title={`估算费用 ${cost}（点击切换 $/¥）`} onClick={onToggleCurrency}>
              估算费用<strong>{cost}</strong>
            </button>
          )}
        </div>
      </div>
    </section>
  );
}
