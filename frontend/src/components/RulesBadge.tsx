import { FileText, RefreshCw } from 'lucide-react';
import type { AgentRulesView } from '../types/sidexis';

interface RulesBadgeButtonProps {
  rules?: AgentRulesView | null;
  expanded: boolean;
  onToggle: () => void;
}

// 会话元信息区的克制规则文件只读标识（仅在检测到工作区或全局规则文件时显示，不抢主视觉）
export function RulesBadgeButton({
  rules,
  expanded,
  onToggle,
}: RulesBadgeButtonProps) {
  const total = (rules?.workspaceCount ?? 0) + (rules?.globalCount ?? 0);
  if (!rules || total <= 0) {
    return null;
  }
  const hasWorkspace = rules.workspaceCount > 0;
  return (
    <button
      type="button"
      data-testid="rules-badge"
      aria-expanded={expanded}
      aria-label={`Agent 规则文件：工作区 ${rules.workspaceCount} 项，全局 ${rules.globalCount} 项`}
      title={`已识别规则文件（工作区 ${rules.workspaceCount} / 全局 ${rules.globalCount}，点击查看）`}
      onClick={onToggle}
      className={`inline-flex shrink-0 items-center gap-1 rounded border px-1.5 py-0.5 text-[10.5px] leading-none transition-colors hover:brightness-110 ${
        hasWorkspace
          ? 'border-sky-400/25 bg-sky-500/[0.09] text-sky-200'
          : 'border-white/12 bg-white/[0.04] text-[#CBD5E1]'
      }`}
    >
      <FileText className="h-2.5 w-2.5 shrink-0" />
      <span className="font-data">{total}</span>
    </button>
  );
}

interface RulesDetailCardProps {
  rules: AgentRulesView;
  privacyMode: boolean;
  onRefresh?: () => void;
}

// 规则文件纯只读详情条（隐私模式下仅展示数量，不暴露具体文件名与路径线索）
export function RulesDetailCard({
  rules,
  privacyMode,
  onRefresh,
}: RulesDetailCardProps) {
  const globalFiles = rules.globalFiles ?? [];
  const workspaceFiles = rules.workspaceFiles ?? [];
  const total = rules.workspaceCount + rules.globalCount;

  return (
    <div
      data-testid="rules-detail"
      className="sx-reveal mt-2 space-y-1.5 rounded-lg border border-white/[0.08] bg-black/25 px-2.5 py-2 text-[11px] text-[#CBD5E1]"
    >
      <div className="flex items-center justify-between gap-1.5">
        <span className="inline-flex min-w-0 items-center gap-1 font-medium text-[#F8FAFC]">
          <FileText className="h-3.5 w-3.5 shrink-0 text-sky-300" />
          <span className="truncate">本地规则文件（只读）</span>
        </span>
        <div className="flex shrink-0 items-center gap-1.5">
          <span className="font-data text-[10.5px] text-[#94A3B8]">
            {total > 0 ? `工作区 ${rules.workspaceCount} · 全局 ${rules.globalCount}` : '未检测到'}
          </span>
          {onRefresh && (
            <button
              type="button"
              aria-label="重新检测本地规则文件"
              title="只读重新检测"
              onClick={onRefresh}
              className="sx-mini"
            >
              <RefreshCw size={12} />
            </button>
          )}
        </div>
      </div>

      {privacyMode ? (
        <div data-testid="rules-privacy-note" className="text-[10.5px] text-[#94A3B8]">
          隐私模式下仅显示命中数量，已隐藏具体文件名与目录信息
        </div>
      ) : total === 0 ? (
        <div className="text-[10.5px] text-[#94A3B8]">
          未在全局目录或当前会话工作区检测到 AGENTS.md / CLAUDE.md
        </div>
      ) : (
        <div className="space-y-1 text-[10.5px]">
          {workspaceFiles.length > 0 && (
            <div className="flex flex-wrap items-center gap-1">
              <span className="text-[#94A3B8]">工作区</span>
              {workspaceFiles.map((file) => (
                <span
                  key={file}
                  className="font-data rounded border border-sky-400/25 bg-sky-500/[0.08] px-1.5 py-0.5 text-[10px] leading-none text-sky-200"
                >
                  {file}
                </span>
              ))}
            </div>
          )}
          {globalFiles.length > 0 && (
            <div className="flex flex-wrap items-center gap-1">
              <span className="text-[#94A3B8]">全局</span>
              {globalFiles.map((file) => (
                <span
                  key={file}
                  className="font-data rounded border border-white/12 bg-white/[0.04] px-1.5 py-0.5 text-[10px] leading-none text-[#CBD5E1]"
                >
                  {file}
                </span>
              ))}
            </div>
          )}
        </div>
      )}
    </div>
  );
}
