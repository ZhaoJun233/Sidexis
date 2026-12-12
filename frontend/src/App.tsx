import { useEffect, useRef, useState } from 'react';
import { Play } from 'lucide-react';
import { AnalyticsDeck, type HistoryPoint } from './components/AnalyticsDeck';
import { CollapsedPill } from './components/CollapsedPill';
import { ContextMeter } from './components/ContextMeter';
import { LogStream } from './components/LogStream';
import { QuotaStrip } from './components/QuotaStrip';
import { ResizeHandles } from './components/ResizeHandles';
import { SettingsView } from './components/SettingsView';
import { SubagentPanel } from './components/SubagentPanel';
import { TopBar } from './components/TopBar';
import { WideQueryPanel } from './components/WideQueryPanel';
import { useSidexisState } from './hooks/useSidexisState';
import { useWindowDrag } from './hooks/useWindowDrag';
import type { AppSnapshot, CurrencyCode } from './types/sidexis';

interface AppProps {
  // 允许单元测试直接注入快照，不依赖真实 Wails 桌面运行时
  initialSnapshot?: AppSnapshot;
}

const MAX_TREND_POINTS = 24;

// Sidexis 根视图：毛玻璃半透明外框，协调圆盘占用比例、多图统计台、子 Agent 层级与可折叠精简日志区
export default function App({ initialSnapshot }: AppProps) {
  const { snapshot, actions } = useSidexisState(initialSnapshot);
  const drag = useWindowDrag();
  const [settingsOpen, setSettingsOpen] = useState(false);
  const [selectedSubagentId, setSelectedSubagentId] = useState<string | null>(null);

  // 按会话记录真实观测到的上下文水位历史（绝不伪造历史点）
  const historyMapRef = useRef<Record<string, HistoryPoint[]>>({});
  const [trendPoints, setTrendPoints] = useState<HistoryPoint[]>([]);

  // 切换聚焦会话时清空子 Agent 日志联动筛选
  useEffect(() => {
    setSelectedSubagentId(null);
  }, [snapshot.activeSessionId]);

  const activeSession = snapshot.activeSession;

  useEffect(() => {
    if (!activeSession) {
      setTrendPoints([]);
      return;
    }
    const sid = activeSession.id;
    const ts = activeSession.updatedAtMs || Date.now();
    const ratio = Math.max(0, Math.min(1.2, activeSession.context.ratio));
    const tokens = activeSession.context.currentTokens;
    const list = historyMapRef.current[sid] ?? [];
    const last = list[list.length - 1];

    if (!last || Math.abs(last.ratio - ratio) >= 0.002 || last.tokens !== tokens) {
      const next = [...list, { ts, ratio, tokens }].slice(-MAX_TREND_POINTS);
      historyMapRef.current[sid] = next;
      setTrendPoints(next);
    } else {
      setTrendPoints(list);
    }
  }, [activeSession]);

  // 极简胶囊折叠态
  if (snapshot.config.collapsed) {
    return (
      <CollapsedPill
        snapshot={snapshot}
        onExpand={() => {
          void actions.toggleCollapsed();
        }}
      />
    );
  }

  const wideMode = Boolean(snapshot.wideMode);
  const currency = (snapshot.config.currency || 'USD') as CurrencyCode;
  const exchangeRate = snapshot.config.exchangeRate || 7.2;
  const quotas = snapshot.quotas || [];
  const hiddenSessionIds = (snapshot.config.hiddenSessions || []).map((hs) => hs.sessionId);

  const handleToggleCurrency = () => {
    const next: CurrencyCode = String(currency).toUpperCase() === 'CNY' ? 'USD' : 'CNY';
    void actions.updateConfig({ currency: next });
  };

  const selectedSubagent = activeSession
    ? [...activeSession.subagents, ...activeSession.archivedSubagents].find(
        (s) => s.id === selectedSubagentId,
      )
    : undefined;

  return (
    <div
      data-testid="sidexis-shell"
      {...drag}
      data-backdrop={snapshot.config.backdropMode}
      data-theme={snapshot.config.theme ?? 'dark'}
      data-wide={wideMode ? 'true' : 'false'}
      className="sx-shell relative flex h-full w-full flex-col overflow-hidden rounded-xl border"
    >
      <ResizeHandles />
      <TopBar
        sessions={snapshot.sessions}
        activeSessionId={snapshot.activeSessionId}
        pinned={snapshot.pinned}
        mockActive={snapshot.mockActive}
        wideMode={wideMode}
        discoverySummary={snapshot.discoverySummary}
        config={snapshot.config}
        settingsOpen={settingsOpen}
        onSelectSession={(id) => {
          setSettingsOpen(false);
          void actions.selectSession(id);
        }}
        onRenameSession={actions.renameSession}
        onHideSession={actions.hideSession}
        onTogglePin={() => void actions.togglePin()}
        onToggleAlwaysOnTop={() => void actions.toggleAlwaysOnTop()}
        onToggleDND={() => void actions.toggleDND()}
        onTogglePrivacy={() => void actions.togglePrivacy()}
        onToggleWideMode={() => {
          setSettingsOpen(false);
          void actions.toggleWideMode();
        }}
        onToggleSettings={() => setSettingsOpen((v) => !v)}
        onToggleCollapsed={() => void actions.toggleCollapsed()}
        onHideToTray={() => void actions.hideToTray()}
      />

      {settingsOpen ? (
        <SettingsView
          mockActive={snapshot.mockActive}
          config={snapshot.config}
          onUpdateConfig={actions.updateConfig}
          onScanLocalAgents={actions.scanLocalAgents}
          onImportDiscoveredAgents={actions.importDiscoveredAgents}
          onSetAgentEnabled={actions.setAgentEnabled}
          onRemoveAgent={actions.removeAgent}
          onRestoreHiddenSession={actions.restoreHiddenSession}
          onRestoreAllHiddenSessions={actions.restoreAllHiddenSessions}
          onClose={() => setSettingsOpen(false)}
        />
      ) : wideMode ? (
        <main className="sx-workspace sx-wide">
          <QuotaStrip
            quotas={quotas}
            currency={currency}
            exchangeRate={exchangeRate}
            hideCost={snapshot.config.hideCost}
            onRefresh={() => void actions.refreshQuotas()}
            onOpenSettings={() => setSettingsOpen(true)}
          />
          <WideQueryPanel
            activeSessionRequests={activeSession?.requests || []}
            hiddenSessionIds={hiddenSessionIds}
            currency={currency}
            exchangeRate={exchangeRate}
            hideCost={snapshot.config.hideCost}
            privacyMode={snapshot.config.privacyMode}
            onToggleCurrency={handleToggleCurrency}
            onQueryRequests={actions.queryRequests}
            onCollapseWide={() => void actions.setWideMode(false)}
          />
        </main>
      ) : activeSession ? (
        <main className="sx-workspace">
          <ContextMeter
            session={activeSession}
            hideCost={snapshot.config.hideCost}
            currency={currency}
            exchangeRate={exchangeRate}
            onToggleCurrency={handleToggleCurrency}
            onSetWindowOverride={(sid, tokens) =>
              void actions.setSessionWindowOverride(sid, tokens)
            }
            onOpenPath={(p) => void actions.openPathInExplorer(activeSession.id, p)}
          />

          <QuotaStrip
            quotas={quotas}
            currency={currency}
            exchangeRate={exchangeRate}
            hideCost={snapshot.config.hideCost}
            onRefresh={() => void actions.refreshQuotas()}
            onOpenSettings={() => setSettingsOpen(true)}
          />

          <AnalyticsDeck session={activeSession} trendPoints={trendPoints} />

          <SubagentPanel
            sessionId={activeSession.id}
            subagents={activeSession.subagents}
            archivedSubagents={activeSession.archivedSubagents}
            selectedSubagentId={selectedSubagentId}
            onSelectSubagent={setSelectedSubagentId}
            onDismissError={(sid, subId) =>
              void actions.dismissSubagentError(sid, subId)
            }
          />

          <LogStream
            logs={activeSession.logs}
            requests={activeSession.requests}
            currency={currency}
            exchangeRate={exchangeRate}
            hideCost={snapshot.config.hideCost}
            selectedSubagentId={selectedSubagentId}
            selectedSubagentName={selectedSubagent?.name}
            sessionLogPath={activeSession.logPath}
            sessionProjectPath={activeSession.projectPath}
            onClearSubagentFilter={() => setSelectedSubagentId(null)}
            onOpenPath={(p) => void actions.openPathInExplorer(activeSession.id, p)}
          />
        </main>
      ) : (
        /* 无活跃会话空态：清晰说明只读监听状态并提供一键 Mock 演示回放入口 */
        <main className="flex min-h-0 flex-1 flex-col">
          <QuotaStrip quotas={quotas} currency={currency} exchangeRate={exchangeRate}
            hideCost={snapshot.config.hideCost} onRefresh={() => void actions.refreshQuotas()}
            onOpenSettings={() => setSettingsOpen(true)} />
          <div className="flex flex-1 flex-col items-center justify-center gap-3.5 px-6 text-center">
          <img src="/sidexis.png" alt="Sidexis" width="54" height="54" draggable={false} />
          <div className="space-y-1.5">
            <h2 className="text-[15px] font-semibold tracking-[-0.01em] text-[#F8FAFC]">
              等待 Agent 会话
            </h2>
            <p className="text-[13px] leading-relaxed text-[#CBD5E1]">
              启动已接入的 Agent，或前往设置发现本机会话日志。Sidexis 只读观测会话。
            </p>
          </div>
          <button
            type="button"
            onClick={() => void actions.setMockMode(true)}
            className="mt-0.5 inline-flex items-center gap-1.5 rounded-lg border border-sky-400/40 bg-sky-500/[0.22] px-4 py-2 text-[13px] font-medium text-sky-100 transition-colors duration-150 hover:border-sky-300/55 hover:bg-sky-500/30"
          >
            <Play className="h-4 w-4" />
            开启 Mock 演示回放
          </button>
          </div>
        </main>
      )}
    </div>
  );
}
