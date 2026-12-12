import { Bell, BellOff, GripHorizontal } from 'lucide-react';
import type { AppSnapshot } from '../types/sidexis';
import { formatPercent, getContextLevelStyles } from '../utils/format';

interface CollapsedPillProps {
  snapshot: AppSnapshot;
  onExpand: () => void;
}

// 极简毛玻璃胶囊折叠态（40px × 150px）：竖向水位灯柱、预警刻度、活跃子 Agent 徽章与勿扰状态点
export function CollapsedPill({ snapshot, onExpand }: CollapsedPillProps) {
  const session = snapshot.activeSession;
  const ratio = session?.context.ratio ?? 0;
  const level = session?.context.level ?? 'green';
  const warnBottomPct = Math.max(
    8,
    Math.min(92, Math.round((session?.context.warnThreshold ?? 0.65) * 100)),
  );
  const redBottomPct = Math.max(
    warnBottomPct + 4,
    Math.min(96, Math.round((session?.context.redThreshold ?? 0.8) * 100)),
  );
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
    <div
      data-backdrop={snapshot.config.backdropMode}
      data-theme={snapshot.config.theme ?? 'dark'}
      className="sx-shell sx-pill flex h-full w-full flex-col items-center border transition-colors"
    >
      {/* 顶部微拖拽条 */}
      <div
        title="按住拖动胶囊"
        className="wails-drag flex h-4 w-full shrink-0 cursor-grab items-center justify-center text-[#94A3B8] transition-colors hover:text-[#CBD5E1] active:cursor-grabbing"
      >
        <GripHorizontal className="pointer-events-none h-3 w-3" />
      </div>

      {/* 主体点击区域：点击整颗胶囊切换回 320px 展开态 */}
      <button
        type="button"
        data-testid="collapsed-pill"
        aria-label="展开 Sidexis 侧边栏"
        title={`点击展开 Sidexis（${snapshot.config.hotkey}）`}
        onClick={onExpand}
        className="wails-no-drag flex min-h-0 w-full flex-1 flex-col items-center justify-between px-1.5 pt-0.5 pb-2"
      >
        {/* 信号 1：带黄/红线微刻度的竖向 Token 上下文水位条 + 百分比 */}
        <div className="flex flex-col items-center gap-1">
          <div
            className={`sx-pillar relative flex h-[55px] w-[9px] flex-col justify-end overflow-hidden rounded-full ${styles.track}`}
          >
            <div
              data-testid="pill-vertical-bar"
              className={`w-full rounded-full transition-[height] duration-300 ease-out ${styles.bar}`}
              style={{ height: `${fillPct}%` }}
            />
            <span
              aria-hidden="true"
              className="pointer-events-none absolute right-0 left-0 h-px bg-amber-300/80"
              style={{ bottom: `${warnBottomPct}%` }}
            />
            <span
              aria-hidden="true"
              className="pointer-events-none absolute right-0 left-0 h-px bg-rose-300/90"
              style={{ bottom: `${redBottomPct}%` }}
            />
          </div>
          <span
            data-testid="pill-percent"
            className={`tabular-nums text-[13px] font-semibold leading-none ${styles.text}`}
          >
            {formatPercent(ratio)}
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
      </button>
    </div>
  );
}
