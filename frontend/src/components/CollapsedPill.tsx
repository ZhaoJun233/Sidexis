import { Bell, BellOff, GripHorizontal } from 'lucide-react';
import { useWindowDrag } from '../hooks/useWindowDrag';
import type { AppSnapshot } from '../types/sidexis';
import { formatPercent, getContextLevelStyles } from '../utils/format';
import { quotaLabel, quotaState, type useQuotaSelection } from '../utils/quota';

interface CollapsedPillProps {
  selection: ReturnType<typeof useQuotaSelection>;
  snapshot: AppSnapshot;
  onExpand: () => void;
}

// 无法计算有效余量时明确标示上下文，避免把第三方余额当作订阅。
export function CollapsedPill({ snapshot, selection, onExpand }: CollapsedPillProps) {
  const session = snapshot.activeSession;
  const drag = useWindowDrag(true);
  const { current, now } = selection;
  const quota = current && quotaState(current, now);
  const remaining = quota?.usable ? quota.ratio : null;
  const fallback = selection.missingSelection ? '所选额度池已移除' : quota?.expired && quota.ratio !== null
    ? `订阅已过期（上次余量 ${formatPercent(quota.ratio)}）` : '无可用订阅比例';
  const ratio = remaining ?? session?.context.ratio ?? 0;
  const metric = current && remaining !== null ? `${quotaLabel(current.source, current.provider, current.account, current.name)} 剩余 ${formatPercent(remaining)}`.trim()
    : `${fallback}${session ? ` · 上下文占用 ${formatPercent(ratio)}` : ''}`;
  const level = session?.context.level ?? 'green';
  const styles = getContextLevelStyles(level);
  const fillPct = Math.max(0, Math.min(100, Math.round(ratio * 100)));

  const subagents = session?.subagents ?? [];
  const hasError = subagents.some((s) => s.status === 'error') || (session?.errorCount ?? 0) > 0;
  const hasWaiting =
    subagents.some((s) => s.status === 'waiting_permission') ||
    (session?.pendingPermissionCount ?? 0) > 0;
  const activeCount = subagents.filter(
    (s) => s.status === 'running' || s.status === 'waiting_permission',
  ).length;

  const badgeTone = hasError
    ? 'bg-rose-500/[0.24] text-rose-200 border-rose-400/50'
    : hasWaiting
      ? 'bg-amber-400/[0.14] text-amber-200 border-amber-400/35'
      : activeCount > 0
        ? 'bg-sky-500/[0.16] text-sky-200 border-sky-400/35'
        : 'bg-white/[0.07] text-[#A3AEC2] border-white/[0.12]';


  return (
    <button
      {...drag}
      type="button"
      data-testid="collapsed-pill"
      aria-label="展开 Sidexis 侧边栏"
      title={`${metric}\n拖动移动，点击展开 Sidexis（${snapshot.config.hotkey}）`}
      onClick={onExpand}
      data-backdrop={snapshot.config.backdropMode}
      data-theme={snapshot.config.theme ?? 'dark'}
      className="sx-shell sx-pill flex h-full w-full flex-col items-center border transition-colors"
    >
      <div className="flex h-4 w-full shrink-0 items-center justify-center text-[#94A3B8]">
        <GripHorizontal className="pointer-events-none h-3 w-3" />
      </div>

      <div
        className="flex min-h-0 w-full flex-1 flex-col items-center justify-between px-1.5 pt-0.5 pb-2"
      >
        <div className={`flex flex-col items-center gap-1 ${quota && remaining !== null ? quota.tone : session ? styles.text : 'text-slate-300'}`}>
          <span className="whitespace-nowrap text-[10px] leading-none">{remaining !== null ? '余量' : session ? '上下文' : '暂无'}</span>
          <div
            className="sx-pillar relative flex h-[42px] w-[9px] flex-col justify-end overflow-hidden rounded-full bg-white/10"
          >
            <div
              data-testid="pill-vertical-bar"
              className="w-full rounded-full bg-current transition-[height] duration-300 ease-out"
              style={{ height: `${fillPct}%` }}
            />
          </div>
          <span
            data-testid="pill-percent"
            className="tabular-nums text-[12px] font-semibold leading-none"
          >
            {remaining === null && !session ? '--' : formatPercent(ratio)}
          </span>
        </div>

        {/* 信号 2：活跃子 Agent 数量徽章 */}
        <span
          data-testid="pill-subagent-badge"
          title={`活跃子 Agent：${activeCount}`}
          className={`tabular-nums flex h-[20px] min-w-[24px] items-center justify-center gap-1 rounded-full border px-1 text-[12px] font-semibold leading-none ${badgeTone}`}
        >
          <span className={`size-[5px] rounded-full bg-current ${activeCount && !hasError ? 'sx-breathe' : ''}`} />
          {activeCount > 99 ? '99+' : activeCount}
        </span>

        {/* 信号 3：勿扰模式状态点 */}
        <span
          data-testid="pill-dnd-dot"
          title={snapshot.config.dnd ? '勿扰静音已开启' : '通知正常'}
          className={snapshot.config.dnd ? 'text-amber-300' : 'text-[#94A3B8]'}
        >
          {snapshot.config.dnd ? <BellOff size={13} /> : <Bell size={13} />}
        </span>
      </div>
    </button>
  );
}
