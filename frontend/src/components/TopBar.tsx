import { useEffect, useMemo, useRef, useState } from 'react';
import {
  BellOff,
  Check,
  ChevronDown,
  EyeOff,
  Folder,
  GripVertical,
  Lock,
  Minus,
  PanelRightClose,
  Pencil,
  Pin,
  PinOff,
  RotateCcw,
  Settings,
  TableProperties,
  Trash2,
  Unlock,
  X,
} from 'lucide-react';
import type { ConfigSummary, DiscoverySummary, SessionSummary } from '../types/sidexis';
import { formatPercent, formatTokens, shortModelName } from '../utils/format';

interface TopBarProps {
  sessions: SessionSummary[];
  activeSessionId: string;
  pinned: boolean;
  mockActive: boolean;
  wideMode: boolean;
  discoverySummary?: DiscoverySummary;
  config: ConfigSummary;
  settingsOpen: boolean;
  onSelectSession: (sessionId: string) => void;
  onRenameSession: (sessionId: string, customName: string) => Promise<string | null> | void;
  onHideSession: (sessionId: string) => Promise<string | null> | void;
  onTogglePin: () => void;
  onToggleAlwaysOnTop: () => void;
  onToggleDND: () => void;
  onTogglePrivacy: () => void;
  onToggleWideMode: () => void;
  onToggleSettings: () => void;
  onToggleCollapsed: () => void;
  onHideToTray: () => void;
}

function alertDotClass(level: string): string {
  switch (level) {
    case 'error':
      return 'bg-rose-500';
    case 'redline':
      return 'bg-rose-400';
    case 'waiting':
      return 'bg-amber-400 sx-breathe';
    case 'warning':
      return 'bg-amber-300';
    default:
      return '';
  }
}

function sessionBarClass(ratio: number, alertLevel: string): string {
  if (alertLevel === 'error' || alertLevel === 'redline' || ratio >= 0.8) {
    return 'bg-rose-500';
  }
  if (alertLevel === 'waiting' || alertLevel === 'warning' || ratio >= 0.65) {
    return 'bg-amber-400';
  }
  return 'bg-emerald-400/85';
}

// 统一映射 Agent 来源标签与配色，便于一眼区分不同 Agent 的会话
function getSourceMeta(source: string): {
  shortLabel: string;
  groupTitle: string;
  badgeClass: string;
} {
  switch ((source || '').toLowerCase()) {
    case 'claude':
      return {
        shortLabel: 'Claude',
        groupTitle: 'Claude Code',
        badgeClass: 'border-amber-400/30 bg-amber-500/[0.15] text-amber-200',
      };
    case 'codex':
      return {
        shortLabel: 'Codex',
        groupTitle: 'Codex CLI',
        badgeClass: 'border-emerald-400/30 bg-emerald-500/[0.15] text-emerald-200',
      };
    case 'mock':
      return {
        shortLabel: 'MOCK',
        groupTitle: 'Mock 演示回放',
        badgeClass: 'border-sky-400/30 bg-sky-500/[0.18] text-sky-200',
      };
    default:
      return {
        shortLabel: source ? source.toUpperCase() : 'AGENT',
        groupTitle: source || '其他 Agent',
        badgeClass: 'border-white/15 bg-white/[0.08] text-[#CBD3E1]',
      };
  }
}

function shortSessionId(id: string): string {
  const s = (id || '').trim();
  if (s.length <= 8) {
    return s;
  }
  return s.slice(0, 8);
}

// 顶部毛玻璃命令栏：承载无边框拖拽区、按 Agent 来源分组的多会话切换器与分组快捷控制
export function TopBar({
  sessions,
  activeSessionId,
  pinned,
  mockActive,
  wideMode,
  discoverySummary,
  config,
  settingsOpen,
  onSelectSession,
  onRenameSession,
  onHideSession,
  onTogglePin,
  onToggleAlwaysOnTop,
  onToggleDND,
  onTogglePrivacy,
  onToggleWideMode,
  onToggleSettings,
  onToggleCollapsed,
  onHideToTray,
}: TopBarProps) {
  const [dropdownOpen, setDropdownOpen] = useState(false);
  const [editingSessionId, setEditingSessionId] = useState<string | null>(null);
  const [renameDraft, setRenameDraft] = useState('');
  const [confirmHideId, setConfirmHideId] = useState<string | null>(null);
  const menuRef = useRef<HTMLDivElement>(null);

  useEffect(() => {
    if (!dropdownOpen) {
      setEditingSessionId(null);
      setConfirmHideId(null);
      return;
    }
    const handleOutside = (e: MouseEvent) => {
      if (menuRef.current && !menuRef.current.contains(e.target as Node)) {
        setDropdownOpen(false);
      }
    };
    const handleEsc = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        if (editingSessionId) {
          setEditingSessionId(null);
          return;
        }
        if (confirmHideId) {
          setConfirmHideId(null);
          return;
        }
        setDropdownOpen(false);
      }
    };
    document.addEventListener('mousedown', handleOutside);
    document.addEventListener('keydown', handleEsc);
    return () => {
      document.removeEventListener('mousedown', handleOutside);
      document.removeEventListener('keydown', handleEsc);
    };
  }, [dropdownOpen, editingSessionId, confirmHideId]);

  const startRename = (s: SessionSummary) => {
    setConfirmHideId(null);
    setEditingSessionId(s.id);
    setRenameDraft(s.name || '');
  };

  const commitRename = async (sessionId: string, nextName: string) => {
    await onRenameSession(sessionId, nextName);
    setEditingSessionId(null);
  };

  const commitHide = async (sessionId: string) => {
    await onHideSession(sessionId);
    setConfirmHideId(null);
  };

  const pendingImportCount = discoverySummary?.pendingImportCount ?? 0;

  const currentSession = sessions.find((s) => s.id === activeSessionId) ?? sessions[0];
  const currentSourceMeta = currentSession ? getSourceMeta(currentSession.source) : null;

  const bgAlertSessions = sessions.filter(
    (s) =>
      s.id !== activeSessionId &&
      (s.alertLevel === 'error' || s.alertLevel === 'redline' || s.alertLevel === 'waiting'),
  );
  const highestBgAlert = bgAlertSessions.some((s) => s.alertLevel === 'error')
    ? 'error'
    : bgAlertSessions.some((s) => s.alertLevel === 'redline')
      ? 'redline'
      : bgAlertSessions.some((s) => s.alertLevel === 'waiting')
        ? 'waiting'
        : 'none';

  // 按 Agent 来源分组，避免不同 Agent 与 Mock 会话混堆在一起
  const groupedSessions = useMemo(() => {
    const map = new Map<string, SessionSummary[]>();
    for (const s of sessions) {
      const key = (s.source || 'other').toLowerCase();
      const bucket = map.get(key) ?? [];
      bucket.push(s);
      map.set(key, bucket);
    }
    const order = ['claude', 'codex', 'mock'];
    const keys = Array.from(map.keys()).sort((a, b) => {
      const ia = order.indexOf(a);
      const ib = order.indexOf(b);
      if (ia !== -1 || ib !== -1) {
        return (ia === -1 ? 99 : ia) - (ib === -1 ? 99 : ib);
      }
      return a.localeCompare(b);
    });
    return keys.map((key) => ({
      source: key,
      meta: getSourceMeta(key),
      items: map.get(key) ?? [],
    }));
  }, [sessions]);

  return (
    <header className="sx-topbar relative shrink-0 select-none">
      {/* 显式拖拽把手 */}
      <div
        title="按住拖动窗口"
        className="sx-brand flex items-center gap-2"
      >
        <img src="/sidexis.png" width="21" height="21" alt="" draggable={false} />
        <span>Sidexis</span>
        <GripVertical size={15} />
      </div>

      {/* 左侧会话下拉切换器：窄态精炼来源短标，为会话标题留足可读宽度 */}
      <div ref={menuRef} className="sx-switcher wails-no-drag min-w-0">
        <button
          type="button"
          onClick={() => setDropdownOpen((v) => !v)}
          aria-label="切换观测会话"
          title={currentSession?.name || '切换观测会话'}
          aria-expanded={dropdownOpen}
          className={`flex max-w-full items-center gap-1 rounded-md border px-1 py-1 text-left transition-colors ${
            dropdownOpen
              ? 'border-white/[0.18] bg-white/[0.11]'
              : 'border-transparent hover:border-white/[0.12] hover:bg-white/[0.07]'
          }`}
        >
          {currentSourceMeta ? (
            <span
              title={currentSourceMeta.groupTitle}
              className={`max-w-[46%] shrink-0 truncate rounded border px-1.5 py-1 text-[11px] font-semibold leading-none ${currentSourceMeta.badgeClass}`}
            >
              {currentSourceMeta.shortLabel}
            </span>
          ) : (
            <span
              className={`h-2 w-2 shrink-0 rounded-full ${
                currentSession
                  ? currentSession.status === 'idle'
                    ? 'bg-slate-400'
                    : 'bg-sky-400 sx-breathe'
                  : 'bg-slate-500'
              }`}
            />
          )}
          <span className="min-w-0 truncate text-[13px] font-semibold tracking-[-0.01em] text-[#F8FAFC]">
            {currentSession ? currentSession.name : '暂无会话'}
          </span>
          {!currentSourceMeta && mockActive && (
            <span className="font-data shrink-0 rounded border border-sky-400/35 bg-sky-500/[0.20] px-1 py-0.5 text-[11px] font-medium tracking-wider text-sky-200">
              MOCK
            </span>
          )}
          {highestBgAlert !== 'none' && (
            <span
              data-testid="bg-alert-dot"
              title={`后台有 ${bgAlertSessions.length} 个会话存在告警`}
              className={`h-2 w-2 shrink-0 rounded-full ring-2 ring-[var(--sx-surface-0)] ${alertDotClass(highestBgAlert)}`}
            />
          )}
          <ChevronDown
            className={`h-3.5 w-3.5 shrink-0 text-[#CBD5E1] transition-transform duration-150 ${
              dropdownOpen ? 'rotate-180' : ''
            }`}
          />
        </button>

        {dropdownOpen && (
          <div
            role="listbox"
            aria-label="会话列表"
            className="sx-reveal sx-menu absolute top-full z-40 rounded-xl p-2.5"
          >
            <div className="mb-1.5 flex items-center justify-between gap-2 px-2 py-0.5 text-[11.5px] text-[#94A3B8]">
              <span>按 Agent 分组</span>
              <div className="flex items-center gap-2">
                {currentSession && (
                  <button
                    type="button"
                    aria-label="快捷重命名当前会话"
                    disabled={config.privacyMode}
                    onClick={() => startRename(currentSession)}
                    className="inline-flex items-center gap-1 rounded px-1.5 py-0.5 text-[11px] text-sky-200 transition-colors hover:bg-sky-500/20"
                  >
                    <Pencil className="h-3 w-3" />
                    重命名当前
                  </button>
                )}
                <span className="tabular-nums font-data text-[#CBD5E1]">{sessions.length} 个会话</span>
              </div>
            </div>

            {sessions.length === 0 ? (
              <div className="px-2.5 py-5 text-center text-[13px] text-[#CBD5E1]">
                暂无可观测会话
              </div>
            ) : (
              <div className="max-h-[min(440px,calc(100dvh-135px))] space-y-2.5 overflow-y-auto pr-0.5">
                {groupedSessions.map((group) => (
                  <div key={group.source}>
                    {/* Agent 来源分组头 */}
                    <div className="mb-1.5 flex items-center justify-between px-1.5">
                      <span
                        className={`inline-flex items-center gap-1 rounded border px-1.5 py-0.5 text-[11px] font-medium ${group.meta.badgeClass}`}
                      >
                        {group.meta.groupTitle}
                      </span>
                      <span className="tabular-nums font-data text-[11px] text-[#94A3B8]">
                        {group.items.length}
                      </span>
                    </div>

                    <div className="space-y-1.5">
                      {group.items.map((s) => {
                        const isCurrent = s.id === activeSessionId;
                        const isEditing = editingSessionId === s.id;
                        const isConfirmingHide = confirmHideId === s.id;
                        const dot = alertDotClass(s.alertLevel);
                        const ratioPct = Math.max(0, Math.min(100, Math.round(s.contextRatio * 100)));
                        const hasWindow = (s.windowTokens ?? 0) > 0;
                        return (
                          <div
                            key={s.id}
                            role="option"
                            tabIndex={0}
                            aria-selected={isCurrent}
                            onClick={() => {
                              if (isEditing || isConfirmingHide) {
                                return;
                              }
                              onSelectSession(s.id);
                              setDropdownOpen(false);
                            }}
                            onKeyDown={(e) => {
                              if (isEditing || isConfirmingHide) {
                                return;
                              }
                              if (e.target !== e.currentTarget) {
                                return;
                              }
                              if (e.key === 'Enter' || e.key === ' ') {
                                e.preventDefault();
                                onSelectSession(s.id);
                                setDropdownOpen(false);
                              }
                            }}
                            className={`group flex w-full cursor-pointer flex-col gap-1 rounded-lg border px-2.5 py-2 text-left transition-colors outline-none focus-visible:border-sky-400/70 ${
                              isCurrent
                                ? 'border-sky-400/45 bg-sky-500/[0.16] text-[#F8FAFC]'
                                : 'border-white/[0.06] bg-white/[0.03] text-[#E2E8F0] hover:border-white/[0.14] hover:bg-white/[0.07]'
                            }`}
                          >
                            {/* 第 1 行：状态点 + 会话标题 + 原地操作图标 + 实时百分比 */}
                            {isEditing ? (
                              <div
                                className="flex flex-col gap-1.5"
                                onClick={(e) => e.stopPropagation()}
                              >
                                <div className="flex items-center gap-1">
                                  <input
                                    type="text"
                                    autoFocus
                                    aria-label="自定义会话名"
                                    value={renameDraft}
                                    onChange={(e) => setRenameDraft(e.target.value)}
                                    onKeyDown={(e) => {
                                      if (e.key === 'Enter' && !e.nativeEvent.isComposing) {
                                        e.preventDefault();
                                        void commitRename(s.id, renameDraft);
                                      } else if (e.key === 'Escape') {
                                        e.preventDefault();
                                        e.stopPropagation();
                                        setEditingSessionId(null);
                                      }
                                    }}
                                    placeholder={s.defaultName || '留空恢复默认名称'}
                                    className="min-w-0 flex-1 rounded border border-sky-400/55 bg-black/50 px-2 py-1 text-[12px] text-[#F8FAFC] placeholder-[#94A3B8] outline-none"
                                  />
                                  <button
                                    type="button"
                                    aria-label="保存会话名"
                                    title="保存（Enter）"
                                    onClick={() => void commitRename(s.id, renameDraft)}
                                    className="rounded border border-sky-400/45 bg-sky-500/25 p-1 text-sky-100 hover:bg-sky-500/40"
                                  >
                                    <Check className="h-3.5 w-3.5" />
                                  </button>
                                  <button
                                    type="button"
                                    aria-label="取消重命名"
                                    title="取消（Esc）"
                                    onClick={() => setEditingSessionId(null)}
                                    className="rounded border border-white/15 bg-white/10 p-1 text-[#CBD5E1] hover:bg-white/20"
                                  >
                                    <X className="h-3.5 w-3.5" />
                                  </button>
                                </div>
                                {s.hasCustomName && (
                                  <div className="flex items-center justify-between text-[11px] text-[#94A3B8]">
                                    <span className="truncate">
                                      默认：{s.defaultName || shortSessionId(s.id)}
                                    </span>
                                    <button
                                      type="button"
                                      onClick={() => void commitRename(s.id, '')}
                                      className="inline-flex shrink-0 items-center gap-1 rounded px-1.5 py-0.5 text-amber-200 hover:bg-amber-400/15"
                                    >
                                      <RotateCcw className="h-3 w-3" />
                                      恢复默认
                                    </button>
                                  </div>
                                )}
                              </div>
                            ) : (
                              <div className="flex items-center gap-1.5">
                                <span
                                  className={`h-2 w-2 shrink-0 rounded-full ${
                                    dot || (s.status === 'idle' ? 'bg-slate-500' : 'bg-emerald-400')
                                  }`}
                                />
                                <span title={s.name} className="min-w-0 flex-1 truncate text-[13px] font-medium text-[#F8FAFC]">
                                  {s.name}
                                </span>
                                <div
                                  className="flex shrink-0 items-center gap-0.5 opacity-80 transition-opacity group-focus-within:opacity-100 group-hover:opacity-100"
                                  onClick={(e) => e.stopPropagation()}
                                >
                                  <button
                                    type="button"
                                    aria-label={`重命名会话 ${s.name}`}
                                    title="重命名会话"
                                    disabled={config.privacyMode}
                                    onClick={() => startRename(s)}
                                    className="rounded p-0.5 text-[#94A3B8] transition-colors hover:bg-white/[0.12] hover:text-sky-200"
                                  >
                                    <Pencil className="h-3 w-3" />
                                  </button>
                                  <button
                                    type="button"
                                    aria-label={`隐藏会话 ${s.name}`}
                                    title="从实时列表隐藏（不删原日志）"
                                    onClick={() => {
                                      setEditingSessionId(null);
                                      setConfirmHideId(s.id);
                                    }}
                                    className="rounded p-0.5 text-[#94A3B8] transition-colors hover:bg-rose-500/20 hover:text-rose-300"
                                  >
                                    <Trash2 className="h-3 w-3" />
                                  </button>
                                </div>
                                <span className="tabular-nums font-data shrink-0 text-[12px] font-semibold text-[#F8FAFC]">
                                  {formatPercent(s.contextRatio)}
                                </span>
                              </div>
                            )}

                            {/* 原地防误触确认条：仅隐藏，绝不删原生日志 */}
                            {isConfirmingHide && (
                              <div
                                onClick={(e) => e.stopPropagation()}
                                className="sx-reveal flex items-center justify-between gap-2 rounded-md border border-rose-400/35 bg-rose-500/[0.16] px-2 py-1 text-[11px] text-rose-100"
                              >
                                <span className="truncate">仅隐藏，不删原日志</span>
                                <div className="flex shrink-0 items-center gap-1">
                                  <button
                                    type="button"
                                    onClick={() => void commitHide(s.id)}
                                    className="rounded border border-rose-400/50 bg-rose-500/35 px-1.5 py-0.5 font-medium text-white hover:bg-rose-500/55"
                                  >
                                    移除
                                  </button>
                                  <button
                                    type="button"
                                    onClick={() => setConfirmHideId(null)}
                                    className="rounded border border-white/15 bg-white/10 px-1.5 py-0.5 text-[#E2E8F0] hover:bg-white/20"
                                  >
                                    取消
                                  </button>
                                </div>
                              </div>
                            )}

                            {/* 第 2 行：项目目录 + 实时上下文当前/最大窗口 */}
                            <div className="flex items-center justify-between gap-2 pl-3.5 text-[11.5px] text-[#CBD5E1]">
                              <span className="inline-flex min-w-0 items-center gap-1 truncate">
                                <Folder className="h-3 w-3 shrink-0 text-[#94A3B8]" />
                                <span className="truncate">
                                  {s.projectName || shortModelName(s.model)}
                                </span>
                              </span>
                              <span className="font-data ml-auto text-[11px] text-[#94A3B8]">#{shortSessionId(s.id)}</span>
                              <span className="tabular-nums font-data max-w-[44%] truncate text-[11.5px] text-[#CBD5E1]">
                                {hasWindow
                                  ? `${formatTokens(s.currentTokens ?? 0)} / ${formatTokens(s.windowTokens ?? 0)}`
                                  : shortModelName(s.model)}
                              </span>
                            </div>

                            {/* 第 3 行：迷你水位进度条 + 模型 + 活跃状态 */}
                            <div className="flex items-center gap-2 pl-3.5">
                              <div className="h-1.5 flex-1 overflow-hidden rounded-full bg-white/[0.12]">
                                <div
                                  className={`h-full rounded-full transition-[width,background-color] duration-200 ${sessionBarClass(s.contextRatio, s.alertLevel)}`}
                                  style={{ width: `${ratioPct}%` }}
                                />
                              </div>
                              <span className="max-w-[96px] truncate font-data text-[11px] text-[#94A3B8]">
                                {shortModelName(s.model)}
                              </span>
                              <span className="shrink-0 text-[11px] text-[#CBD5E1]">
                                {s.status === 'idle'
                                  ? '空闲'
                                  : s.runningSubagents > 0
                                    ? `${s.runningSubagents} 子任务`
                                    : '活跃'}
                              </span>
                            </div>
                          </div>
                        );
                      })}
                    </div>
                  </div>
                ))}
              </div>
            )}
          </div>
        )}
      </div>

      {/* 右侧分组控制区 */}
      <div className="contents">
        <IconToggle
          active={pinned}
          title={pinned ? '已锁定当前会话（点击恢复自动跟随）' : '自动跟随活跃会话（点击锁定）'}
          ariaLabel="锁定会话"
          activeClass="text-sky-200 bg-sky-500/[0.22] border-sky-400/35"
          onClick={onTogglePin}
        >
          {pinned ? <Lock className="h-3.5 w-3.5" /> : <Unlock className="h-3.5 w-3.5" />}
        </IconToggle>

        <IconToggle
          active={config.alwaysOnTop}
          title={config.alwaysOnTop ? '取消窗口置顶' : '窗口置顶'}
          ariaLabel="窗口置顶"
          activeClass="text-sky-200 bg-sky-500/[0.22] border-sky-400/35"
          onClick={onToggleAlwaysOnTop}
        >
          {config.alwaysOnTop ? <Pin className="h-3.5 w-3.5" /> : <PinOff className="h-3.5 w-3.5" />}
        </IconToggle>

        <IconToggle
          active={config.dnd}
          title={config.dnd ? '关闭勿扰静音' : '开启勿扰静音'}
          ariaLabel="勿扰静音"
          activeClass="text-amber-200 bg-amber-400/[0.22] border-amber-400/35"
          onClick={onToggleDND}
        >
          <BellOff className="h-3.5 w-3.5" />
        </IconToggle>

        <IconToggle
          active={config.privacyMode}
          title={config.privacyMode ? '关闭隐私脱敏' : '开启隐私脱敏'}
          ariaLabel="隐私脱敏"
          activeClass="text-emerald-200 bg-emerald-400/[0.22] border-emerald-400/35"
          onClick={onTogglePrivacy}
        >
          <EyeOff className="h-3.5 w-3.5" />
        </IconToggle>

        <IconToggle
          active={wideMode}
          title={wideMode ? '收起宽查询视图（恢复 320px）' : '展开宽查询视图（~560px）'}
          ariaLabel="宽查询视图"
          activeClass="text-sky-200 bg-sky-500/[0.24] border-sky-400/40"
          onClick={onToggleWideMode}
        >
          <TableProperties className="h-3.5 w-3.5" />
        </IconToggle>

        <IconToggle
          active={settingsOpen}
          title={
            pendingImportCount > 0
              ? `面板设置（发现 ${pendingImportCount} 个可接入本机 Agent）`
              : '面板设置'
          }
          ariaLabel="打开设置"
          activeClass="text-[#F8FAFC] bg-white/[0.16] border-white/[0.2]"
          onClick={onToggleSettings}
        >
          <span className="relative inline-flex items-center justify-center">
            <Settings className="h-3.5 w-3.5" />
            {pendingImportCount > 0 && (
              <span
                data-testid="discovery-badge"
                className="absolute -top-[6px] -right-[7px] flex h-[14px] min-w-[14px] items-center justify-center rounded-full bg-sky-300 px-0.5 text-[11px] font-semibold leading-none text-[#0B1220] ring-1 ring-[var(--sx-surface-0)]"
              >
                {pendingImportCount > 9 ? '9+' : pendingImportCount}
              </span>
            )}
          </span>
        </IconToggle>

        <IconToggle
          active={false}
          title={`折叠为胶囊态（${config.hotkey}）`}
          ariaLabel="折叠为胶囊"
          onClick={onToggleCollapsed}
        >
          <PanelRightClose className="h-3.5 w-3.5" />
        </IconToggle>

        <IconToggle
          active={false}
          title="隐藏到系统托盘"
          ariaLabel="隐藏到托盘"
          onClick={onHideToTray}
        >
          <Minus className="h-3.5 w-3.5" />
        </IconToggle>
      </div>
    </header>
  );
}

interface IconToggleProps {
  active: boolean;
  title: string;
  ariaLabel: string;
  activeClass?: string;
  onClick: () => void;
  children: React.ReactNode;
}

function IconToggle({
  active,
  title,
  ariaLabel,
  activeClass = 'text-sky-200 bg-sky-500/[0.22] border-sky-400/35',
  onClick,
  children,
}: IconToggleProps) {
  return (
    <button
      type="button"
      title={title}
      aria-label={ariaLabel}
      aria-pressed={active}
      onClick={onClick}
      className={`sx-command wails-no-drag flex items-center justify-center rounded-md border ${
        active
          ? activeClass
          : 'border-transparent text-[#CBD5E1] hover:bg-white/[0.09] hover:text-[#F8FAFC]'
      }`}
    >
      {children}
    </button>
  );
}
