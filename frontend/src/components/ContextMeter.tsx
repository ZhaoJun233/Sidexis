import { useState } from 'react';
import { FolderOpen, Layers, SlidersHorizontal } from 'lucide-react';
import type { AgentRulesView, CurrencyCode, SessionView } from '../types/sidexis';
import { RulesBadgeButton, RulesDetailCard } from './RulesBadge';
import {
  formatCostWithCurrency,
  formatPercent,
  formatTokens,
  getContextLevelStyles,
  shortModelName,
} from '../utils/format';

interface ContextMeterProps {
  session: SessionView;
  rules?: AgentRulesView | null;
  privacyMode?: boolean;
  hideCost: boolean;
  currency?: CurrencyCode | string;
  exchangeRate?: number;
  onToggleCurrency?: () => void;
  onSetWindowOverride: (sessionId: string, tokens: number) => void;
  onOpenPath: (target: 'log' | 'project') => void;
  onRefreshRules?: () => void;
}

const WINDOW_PRESETS = [
  { label: '默认', value: 0 },
  { label: '128K', value: 128_000 },
  { label: '200K', value: 200_000 },
  { label: '1M', value: 1_000_000 },
];

export function ContextMeter({
  session,
  rules,
  privacyMode = false,
  hideCost,
  currency = 'USD',
  exchangeRate = 7.2,
  onToggleCurrency,
  onSetWindowOverride,
  onOpenPath,
  onRefreshRules,
}: ContextMeterProps) {
  const [overrideOpen, setOverrideOpen] = useState(false);
  const [rulesOpen, setRulesOpen] = useState(false);
  const { context } = session;
  const styles = getContextLevelStyles(context.level);
  const clampedPct = Math.max(0, Math.min(100, context.ratio * 100));
  const remaining = Math.max(0, context.windowTokens - context.currentTokens);
  const total = (context.totalCacheReadTokens || 0) + (context.totalCacheCreationTokens || 0) +
    (context.totalInputTokens || 0) + (context.totalOutputTokens || 0);
  const saturated = context.tokensSaturated || total > Number.MAX_SAFE_INTEGER;
  const tokenLabel = saturated ? `≥${Math.floor(Number.MAX_SAFE_INTEGER / 1e15)}P` : formatTokens(total);
  const percent = formatPercent(context.ratio);
  const cost = formatCostWithCurrency(context.estimatedCostUsd, context.hasCost, currency, exchangeRate);

  return (
    <section aria-label="上下文水位" className="sx-meter shrink-0 px-2.5 pt-2.5">
      <div className="sx-glass-panel">
        <div className="min-w-0 text-[12px]">
            <div className="flex items-center gap-1">
              <span>上下文</span>
              <span title={session.model || '未知模型'} className="flex-1 truncate text-slate-300">· {shortModelName(session.model)}</span>
              <RulesBadgeButton
                rules={rules}
                expanded={rulesOpen}
                onToggle={() => setRulesOpen((v) => !v)}
              />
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
            <div className="flex items-baseline gap-1.5" title={`剩余 ${formatTokens(remaining)} Token`}>
              <strong data-testid="context-percent" className={styles.text}>{percent}</strong>
              <span className="truncate text-slate-300">{formatTokens(context.currentTokens)} / {formatTokens(context.windowTokens)} Token</span>
              {context.compactCount > 0 && (
                <span title={`已压缩 ${context.compactCount} 次`} className="ml-auto inline-flex items-center gap-1 text-[12px] text-violet-300">
                  <Layers size={13} />{context.compactCount}
                </span>
              )}
              <span className={`ml-auto shrink-0 text-[11px] ${styles.text}`}>{styles.label}</span>
            </div>
            <div className="relative mt-1.5 h-[4px] overflow-hidden rounded-full bg-white/10">
              <div data-testid="context-progress-bar" className={`h-full rounded-full transition-[width,background-color] duration-300 ${styles.bar}`}
                style={{ width: `${clampedPct}%` }} />
              <span title={`黄线预警 ${formatPercent(context.warnThreshold)}`} className="absolute inset-y-0 w-px bg-amber-300" style={{ left: `${context.warnThreshold * 100}%` }} />
              <span title={`红线预警 ${formatPercent(context.redThreshold)}`} className="absolute inset-y-0 w-px bg-rose-300" style={{ left: `${context.redThreshold * 100}%` }} />
            </div>
        </div>
        {rulesOpen && rules && (rules.workspaceCount > 0 || rules.globalCount > 0) && (
          <RulesDetailCard
            rules={rules}
            privacyMode={privacyMode}
            onRefresh={onRefreshRules}
          />
        )}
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
          <div title={saturated ? `累计 Token ≥ ${Number.MAX_SAFE_INTEGER.toLocaleString()}` : `输入 ${(context.totalInputTokens || 0).toLocaleString()} · 输出 ${(context.totalOutputTokens || 0).toLocaleString()}`}>
            累计 Token<strong>{tokenLabel}</strong>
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
