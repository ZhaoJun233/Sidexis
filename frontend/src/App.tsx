import { useEffect, useRef, useState } from 'react';
import { Play, Radar } from 'lucide-react';
import { AnalyticsDeck, type HistoryPoint } from './components/AnalyticsDeck';
import { CollapsedPill } from './components/CollapsedPill';
import { ContextMeter } from './components/ContextMeter';
import { LogStream } from './components/LogStream';
import { QuotaStrip } from './components/QuotaStrip';
import { ResizeHandles } from './components/ResizeHandles';
import { SettingsView, type SettingsLaunchIntent } from './components/SettingsView';
import { SubagentPanel } from './components/SubagentPanel';
import { TopBar } from './components/TopBar';
import { WideQueryPanel } from './components/WideQueryPanel';
import { useSidexisState } from './hooks/useSidexisState';
import { useWindowDrag } from './hooks/useWindowDrag';
import { useQuotaSelection } from './utils/quota';
import type { AppSnapshot, CurrencyCode } from './types/sidexis';

interface AppProps {
  // 允许单元测试直接注入快照，不依赖真实 Wails 桌面运行时
  initialSnapshot?: AppSnapshot;
}

const MAX_TREND_POINTS = 24;

// 额度选择独立于会话，在主窗口与胶囊之间共享。
export default function App({ initialSnapshot }: AppProps) {
  const { snapshot, actions } = useSidexisState(initialSnapshot);
  const selection = useQuotaSelection(snapshot.quotas ?? []);
  const drag = useWindowDrag();
  const [settingsOpen, setSettingsOpen] = useState(false);
  const [settingsIntent, setSettingsIntent] = useState<SettingsLaunchIntent | undefined>(undefined);
  const [selectedSubagentId, setSelectedSubagentId] = useState<string | null>(null);

  const openSettings = (intent?: SettingsLaunchIntent) => {
    setSettingsIntent(intent);
    setSettingsOpen(true);
  };

  // 按会话记录真实观测到的上下文水位历史（绝不伪造历史点）
  const historyMapRef = useRef<Record<string, HistoryPoint[]>>({});
  const [trendPoints, setTrendPoints] = useState<HistoryPoint[]>([]);

  // 切换聚焦会话时清空子 Agent 日志联动筛选
  useEffect(() => {
    setSelectedSubagentId(null);
  }, [snapshot.activeSessionId, snapshot.config.privacyMode]);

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
        selection={selection}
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
  const quotaStrip = <QuotaStrip selection={selection} currency={currency} exchangeRate={exchangeRate}
    hideCost={snapshot.config.hideCost} privacyMode={snapshot.config.privacyMode}
    snapshotVersion={snapshot.generatedAtMs} onRefresh={actions.refreshQuotas} onOpenSettings={openSettings} />;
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
      className="sx-shell relative flex h-full w-full flex-col overflow-hidden rounded-[8px] border"
    >
      <ResizeHandles />
      <TopBar
        key={String(snapshot.config.privacyMode)}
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
        onToggleSettings={() => {
          if (settingsOpen) {
            setSettingsOpen(false);
            return;
          }
          const shouldOpenTools =
            (snapshot.config.agents?.length ?? 0) === 0 &&
            (snapshot.discoverySummary?.pendingImportCount ?? 0) > 0;
          openSettings({ tab: shouldOpenTools ? 'tools' : 'subscriptions' });
        }}
        onToggleCollapsed={() => void actions.toggleCollapsed()}
        onHideToTray={() => void actions.hideToTray()}
      />

      {settingsOpen ? (
        <SettingsView
          snapshotVersion={snapshot.generatedAtMs}
          onRefreshQuotas={actions.refreshQuotas}
          mockActive={snapshot.mockActive}
          config={snapshot.config}
          quotas={snapshot.quotas}
          rules={snapshot.rules}
          discoverySummary={snapshot.discoverySummary}
          initialIntent={settingsIntent}
          onUpdateConfig={actions.updateConfig}
          onScanLocalAgents={actions.scanLocalAgents}
          onImportDiscoveredAgents={actions.importDiscoveredAgents}
          onSetAgentEnabled={actions.setAgentEnabled}
          onRemoveAgent={actions.removeAgent}
          onRestoreHiddenSession={actions.restoreHiddenSession}
          onRestoreAllHiddenSessions={actions.restoreAllHiddenSessions}
          onRefreshRules={() => void actions.refreshAgentRules()}
          onTestWebDAVSync={actions.testWebDAVSync}
          onPushWebDAVSync={actions.pushWebDAVSync}
          onExportMetricsSummary={actions.exportMetricsSummary}
          onPullWebDAVSync={actions.pullWebDAVSync}
          onClose={() => setSettingsOpen(false)}
        />
      ) : wideMode ? (
        <main key={`wide-${snapshot.config.privacyMode}-${snapshot.activeSessionId}`} className="sx-workspace sx-wide">
          {quotaStrip}
          <WideQueryPanel
            snapshotGeneration={snapshot.viewGeneration}
            onExportMetricsSummary={actions.exportMetricsSummary}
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
        <main key={`session-${snapshot.config.privacyMode}-${snapshot.activeSessionId}`} className="sx-workspace">
          {quotaStrip}
          <ContextMeter
            session={activeSession}
            rules={snapshot.rules}
            privacyMode={snapshot.config.privacyMode}
            hideCost={snapshot.config.hideCost}
            currency={currency}
            exchangeRate={exchangeRate}
            onToggleCurrency={handleToggleCurrency}
            onSetWindowOverride={(sid, tokens) =>
              void actions.setSessionWindowOverride(sid, tokens)
            }
            onOpenPath={(p) => void actions.openPathInExplorer(activeSession.id, p)}
            onRefreshRules={() => void actions.refreshAgentRules()}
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
            privacyMode={snapshot.config.privacyMode}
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
        <main className="sx-workspace">
          {quotaStrip}
          <div className="sx-glass-panel mx-2.5 my-2.5 flex flex-1 flex-col items-center justify-center gap-3.5 px-5 text-center">
          <img src="/sidexis.png" alt="Sidexis" width="54" height="54" draggable={false} />
          <div className="space-y-1.5">
            <h2 className="text-[15px] font-semibold tracking-[-0.01em] text-[#F8FAFC]">
              等待 Agent 会话
            </h2>
            <p className="text-[13px] leading-relaxed text-[#CBD5E1]">
              启动已接入的 Agent，或前往设置发现本机会话日志。Sidexis 只读观测会话。
            </p>
          </div>
          <div className="mt-0.5 flex flex-wrap items-center justify-center gap-2">
            <button
              type="button"
              onClick={() => openSettings({ tab: 'tools' })}
              className="inline-flex items-center gap-1.5 rounded-lg border border-sky-400/40 bg-sky-500/[0.22] px-3.5 py-2 text-[12.5px] font-medium text-sky-100 transition-colors duration-150 hover:border-sky-300/55 hover:bg-sky-500/30"
            >
              <Radar className="h-3.5 w-3.5" />
              {(snapshot.discoverySummary?.pendingImportCount ?? 0) > 0
                ? `发现本机工具（${snapshot.discoverySummary!.pendingImportCount}）`
                : '发现本机工具'}
            </button>
            <button
              type="button"
              onClick={() => void actions.setMockMode(true)}
              className="inline-flex items-center gap-1.5 rounded-lg border border-white/[0.14] bg-white/[0.06] px-3.5 py-2 text-[12.5px] font-medium text-[#E2E8F0] transition-colors duration-150 hover:bg-white/[0.12]"
            >
              <Play className="h-3.5 w-3.5" />
              开启 Mock 演示回放
            </button>
          </div>
          </div>
        </main>
      )}
    </div>
  );
}
