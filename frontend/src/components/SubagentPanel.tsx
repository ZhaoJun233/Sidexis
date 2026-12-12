import { useMemo, useState } from 'react';
import {
  AlertCircle,
  Archive,
  CheckCircle2,
  ChevronDown,
  ChevronRight,
  Clock,
  Slash,
  X,
} from 'lucide-react';
import type { SubagentStatus, SubagentView } from '../types/sidexis';
import { formatDuration, getSubagentStatusMeta, shortModelName } from '../utils/format';

interface SubagentPanelProps {
  sessionId: string;
  subagents: SubagentView[];
  archivedSubagents: SubagentView[];
  selectedSubagentId: string | null;
  onSelectSubagent: (subagentId: string | null) => void;
  onDismissError: (sessionId: string, subagentId: string) => void;
}

// 中部毛玻璃子 Agent 面板：层级树状连线、5 状态语义图标、按耗时比例缩放的迷你进度条与归档抽屉
export function SubagentPanel({
  sessionId,
  subagents,
  archivedSubagents,
  selectedSubagentId,
  onSelectSubagent,
  onDismissError,
}: SubagentPanelProps) {
  const [archiveOpen, setArchiveOpen] = useState(false);

  const maxDurationMs = useMemo(() => {
    const all = [...subagents, ...archivedSubagents];
    return Math.max(1, ...all.map((s) => s.durationMs || 0));
  }, [subagents, archivedSubagents]);

  if (subagents.length === 0 && archivedSubagents.length === 0) {
    return null;
  }

  const runningCount = subagents.filter((s) => s.status === 'running').length;
  const waitingCount = subagents.filter((s) => s.status === 'waiting_permission').length;
  const errorCount = subagents.filter((s) => s.status === 'error').length;

  return (
    <section aria-label="子 Agent 状态" className="shrink-0 px-2.5 pt-2">
      <div className="sx-glass-panel rounded-xl px-3 py-2.5">
        <div className="mb-1.5 flex flex-wrap items-center justify-between gap-1">
          <div className="flex flex-wrap items-center gap-1.5">
            <span className="text-[13px] font-semibold tracking-[-0.01em] text-[#F8FAFC]">
              子 Agent
            </span>
            <span className="tabular-nums font-data rounded bg-white/[0.1] px-1.5 py-0.5 text-[11px] font-medium leading-none text-[#CBD5E1]">
              {subagents.length}
            </span>
            {runningCount > 0 && (
              <span className="tabular-nums text-[11.5px] font-medium text-sky-300">{runningCount} 运行</span>
            )}
            {waitingCount > 0 && (
              <span className="tabular-nums text-[11.5px] font-medium text-amber-300">{waitingCount} 待审批</span>
            )}
            {errorCount > 0 && (
              <span className="tabular-nums text-[11.5px] font-medium text-rose-300">{errorCount} 报错</span>
            )}
          </div>

          {selectedSubagentId && (
            <button
              type="button"
              onClick={() => onSelectSubagent(null)}
              className="rounded px-1.5 py-0.5 text-[11.5px] font-medium text-sky-300 transition-colors hover:bg-sky-500/15"
            >
              取消筛选
            </button>
          )}
        </div>

        {/* 活跃与报错常驻列表 */}
        {subagents.length > 0 && (
          <div className="sx-agents space-y-1 overflow-y-auto pr-0.5">
            {subagents.map((sa) => (
              <SubagentRow
                key={sa.id}
                item={sa}
                maxDurationMs={maxDurationMs}
                selected={selectedSubagentId === sa.id}
                onToggleSelect={() =>
                  onSelectSubagent(selectedSubagentId === sa.id ? null : sa.id)
                }
                onDismiss={
                  sa.status === 'error'
                    ? () => onDismissError(sessionId, sa.id)
                    : undefined
                }
              />
            ))}
          </div>
        )}

        {/* 30 秒后自动折叠的已归档抽屉 */}
        {archivedSubagents.length > 0 && (
          <div className="mt-2 border-t border-white/[0.08] pt-1.5">
            <button
              type="button"
              aria-expanded={archiveOpen}
              onClick={() => setArchiveOpen((v) => !v)}
              className="flex w-full items-center gap-1.5 rounded-md px-1 py-1 text-[12px] text-[#CBD5E1] transition-colors hover:bg-white/[0.06] hover:text-[#F8FAFC]"
            >
              {archiveOpen ? (
                <ChevronDown className="h-3.5 w-3.5" />
              ) : (
                <ChevronRight className="h-3.5 w-3.5" />
              )}
              <Archive className="h-3.5 w-3.5 text-[#94A3B8]" />
              <span>已归档 ({archivedSubagents.length})</span>
            </button>

            {archiveOpen && (
              <div className="sx-reveal mt-1.5 max-h-28 space-y-1.5 overflow-y-auto pr-0.5">
                {archivedSubagents.map((sa) => (
                  <SubagentRow
                    key={sa.id}
                    item={sa}
                    maxDurationMs={maxDurationMs}
                    selected={selectedSubagentId === sa.id}
                    muted
                    onToggleSelect={() =>
                      onSelectSubagent(selectedSubagentId === sa.id ? null : sa.id)
                    }
                  />
                ))}
              </div>
            )}
          </div>
        )}
      </div>
    </section>
  );
}

interface SubagentRowProps {
  item: SubagentView;
  maxDurationMs: number;
  selected: boolean;
  muted?: boolean;
  onToggleSelect: () => void;
  onDismiss?: () => void;
}

function SubagentRow({
  item,
  maxDurationMs,
  selected,
  muted = false,
  onToggleSelect,
  onDismiss,
}: SubagentRowProps) {
  const statusMeta = getSubagentStatusMeta(item.status);
  const depth = Math.min(Math.max(0, (item.spawnDepth || 1) - 1), 3);
  const indentPx = depth * 12;
  const durationPct = Math.max(
    6,
    Math.min(100, Math.round(((item.durationMs || 0) / maxDurationMs) * 100)),
  );

  return (
    <div className="relative" style={{ paddingLeft: `${indentPx}px` }}>
      {depth > 0 && (
        <span
          aria-hidden="true"
          style={{ left: `${indentPx - 8}px` }}
          className="pointer-events-none absolute top-0 bottom-1/2 w-2 rounded-bl-[4px] border-b border-l border-white/[0.18]"
        />
      )}

      <div
        data-status={item.status}
        className={`sx-agent-row transition-colors ${muted ? 'bg-black/15' : ''}`}
      >
        <div className="flex items-center gap-1.5">
          <button
            type="button"
            onClick={onToggleSelect}
            aria-pressed={selected}
            className="flex min-w-0 flex-1 items-center gap-1.5 text-left"
            title={`${item.name || item.id} · 点击筛选关联日志`}
          >
            <StatusIcon status={item.status} />
            <span className="truncate text-[12.5px] font-medium text-[#F8FAFC]">
              {item.name || item.agentType || item.id}
            </span>
            <span
              className={`shrink-0 rounded border px-1.5 py-0.5 text-[11px] font-medium leading-none ${statusMeta.badgeClass}`}
            >
              {statusMeta.label}
            </span>
            <span className="tabular-nums font-data ml-auto shrink-0 text-[11.5px] text-[#CBD5E1]">
              {formatDuration(item.durationMs)}
            </span>
          </button>

          {onDismiss && (
            <button
              type="button"
              title="确认忽略此报错卡片"
              aria-label={`忽略报错 ${item.name || item.id}`}
              onClick={(e) => {
                e.stopPropagation();
                onDismiss();
              }}
              className="shrink-0 rounded p-0.5 text-rose-300/90 transition-colors hover:bg-rose-500/20 hover:text-rose-200"
            >
              <X className="h-3.5 w-3.5" />
            </button>
          )}
        </div>

        <button
          type="button"
          onClick={onToggleSelect}
          aria-pressed={selected}
          className="mt-1 flex w-full items-center justify-between gap-2 text-left text-[11.5px] text-[#CBD5E1]"
        >
          <span title={item.actionSummary} className="truncate">
            {item.actionSummary || item.agentType || '执行中…'}
          </span>
          {item.model && (
            <span title={item.model} className="font-data max-w-[45%] truncate text-[11px] text-[#94A3B8]">
              {shortModelName(item.model)}
            </span>
          )}
        </button>

        {/* 按当前会话最长耗时归一化的迷你对比条 */}
        <div className="mt-1.5 h-[2px] w-full overflow-hidden rounded-full bg-white/[0.08]">
          <div
            className={`h-full rounded-full transition-[width] duration-300 ease-out ${statusMeta.barClass}`}
            style={{ width: `${durationPct}%` }}
          />
        </div>
      </div>
    </div>
  );
}

function StatusIcon({ status }: { status: SubagentStatus }) {
  switch (status) {
    case 'running':
      return <span className="sx-breathe mx-[2px] size-2 shrink-0 rounded-full bg-sky-300" />;
    case 'waiting_permission':
      return <Clock className="h-3.5 w-3.5 shrink-0 text-amber-400 sx-breathe" />;
    case 'completed':
      return <CheckCircle2 className="h-3.5 w-3.5 shrink-0 text-emerald-400" />;
    case 'error':
      return <AlertCircle className="h-3.5 w-3.5 shrink-0 text-rose-400" />;
    case 'interrupted':
    default:
      return <Slash className="h-3.5 w-3.5 shrink-0 text-slate-400" />;
  }
}
