import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import {
  ArrowLeft,
  Bot,
  ChevronDown,
  ChevronRight,
  Coins,
  Eye,
  Link2,
  Plus,
  Radar,
  RefreshCw,
  RotateCcw,
  Trash2,
} from 'lucide-react';
import type {
  AgentDiscoveryStatus,
  AgentRulesView,
  AgentSourceConfig,
  AgentSourceKind,
  BackdropMode,
  ConfigPatch,
  ConfigSummary,
  CurrencyCode,
  DiscoveredAgentView,
  DiscoverySummary,
  DockEdge,
  ModelPricingRule,
  QuotaItemView,
  WebDAVSyncPatch,
  WebDAVSyncResult,
} from '../types/sidexis';
import { agentTypes } from '../types/sidexis';
import { QuotaRulesSettings } from './QuotaRulesSettings';
import { RulesDetailCard } from './RulesBadge';
import { SubscriptionSettings } from './SubscriptionSettings';
import { TelemetryExportSettings, type TelemetryExportProps } from './TelemetryExportSettings';
import { WebDAVSyncSettings } from './WebDAVSyncSettings';
import { formatTime } from '../utils/format';

export type SettingsTab = 'subscriptions' | 'tools' | 'appearance' | 'advanced';

export interface SettingsLaunchIntent {
  tab?: SettingsTab;
  openSubscriptionImport?: boolean;
  refreshSubscriptionId?: string;
}

export interface SettingsViewProps {
  onExportMetricsSummary?: TelemetryExportProps['onExportMetricsSummary'];
  mockActive?: boolean;
  config: ConfigSummary;
  quotas?: QuotaItemView[];
  snapshotVersion?: number;
  onRefreshQuotas?: () => void | Promise<string | void>;
  rules?: AgentRulesView | null;
  discoverySummary?: DiscoverySummary;
  initialIntent?: SettingsLaunchIntent;
  onUpdateConfig: (patch: ConfigPatch) => Promise<string | null>;
  onScanLocalAgents: () => Promise<DiscoveredAgentView[]>;
  onImportDiscoveredAgents: (candidateIds: string[]) => Promise<string | null>;
  onSetAgentEnabled: (agentId: string, enabled: boolean) => Promise<string | null>;
  onRemoveAgent: (agentId: string) => Promise<string | null>;
  onRestoreHiddenSession: (sessionId: string) => Promise<string | null>;
  onRestoreAllHiddenSessions: () => Promise<string | null>;
  onRefreshRules?: () => void;
  onTestWebDAVSync?: (
    draft: WebDAVSyncPatch,
  ) => Promise<{ result?: WebDAVSyncResult; error?: string }>;
  onPushWebDAVSync?: () => Promise<{ result?: WebDAVSyncResult; error?: string }>;
  onPullWebDAVSync?: () => Promise<{ result?: WebDAVSyncResult; error?: string }>;
  onClose: () => void;
}

const SETTINGS_TABS: { id: SettingsTab; label: string }[] = [
  { id: 'subscriptions', label: '订阅' },
  { id: 'tools', label: '工具' },
  { id: 'appearance', label: '外观' },
  { id: 'advanced', label: '同步与高级' },
];

function discoveryStatusBadge(status: AgentDiscoveryStatus): {
  label: string;
  className: string;
} {
  switch (status) {
    case 'available':
      return {
        label: '可导入',
        className: 'border-sky-400/40 bg-sky-500/[0.20] text-sky-200',
      };
    case 'configured_disabled':
      return {
        label: '已暂停',
        className: 'border-amber-400/40 bg-amber-500/[0.18] text-amber-200',
      };
    case 'configured':
      return {
        label: '已接入',
        className: 'border-emerald-400/35 bg-emerald-500/[0.16] text-emerald-200',
      };
    case 'shared_log_pool':
      return {
        label: '共享日志池',
        className: 'border-white/15 bg-white/[0.06] text-[#94A3B8]',
      };
    case 'unsupported':
    default:
      return {
        label: '待适配',
        className: 'border-white/12 bg-white/[0.05] text-[#94A3B8]',
      };
  }
}

// 320px 面板内分层设置视图：外层保留当前分组标签，内层随隐私模式切换重建以彻底清空敏感草稿
export function SettingsView(props: SettingsViewProps) {
  const [activeTab, setActiveTab] = useState<SettingsTab>(
    props.initialIntent?.tab ?? 'subscriptions',
  );
  // 子面板只在挂载时读取意图，隐私切换重建时不得重放。
  const [launch, setLaunch] = useState(props.initialIntent);
  useEffect(() => {
    if (launch) setLaunch(undefined);
  }, [launch]);

  const handleChangeTab = (tab: SettingsTab) => {
    setActiveTab(tab);
  };

  return (
    <SettingsSession
      key={String(props.config.privacyMode)}
      {...props}
      initialIntent={launch}
      activeTab={activeTab}
      onChangeTab={handleChangeTab}
    />
  );
}

interface SettingsSessionProps extends SettingsViewProps {
  activeTab: SettingsTab;
  onChangeTab: (tab: SettingsTab) => void;
}

function SettingsSession({
  mockActive,
  config,
  quotas,
  snapshotVersion,
  onRefreshQuotas,
  rules,
  discoverySummary,
  initialIntent,
  activeTab,
  onChangeTab,
  onUpdateConfig,
  onScanLocalAgents,
  onImportDiscoveredAgents,
  onSetAgentEnabled,
  onRemoveAgent,
  onRestoreHiddenSession,
  onRestoreAllHiddenSessions,
  onRefreshRules,
  onTestWebDAVSync,
  onPushWebDAVSync,
  onExportMetricsSummary,
  onPullWebDAVSync,
  onClose,
}: SettingsSessionProps) {
  const [warnPct, setWarnPct] = useState(String(Math.round(config.warnThreshold * 100)));
  const [redPct, setRedPct] = useState(String(Math.round(config.redThreshold * 100)));
  const [hotkey, setHotkey] = useState(config.hotkey);
  const [newModelKey, setNewModelKey] = useState('');
  const [newModelWindow, setNewModelWindow] = useState('200000');

  // 本机自动发现与折叠状态
  const [discovered, setDiscovered] = useState<DiscoveredAgentView[]>([]);
  const [hasScanned, setHasScanned] = useState(false);
  const [scanning, setScanning] = useState(false);
  const [selectedCandidates, setSelectedCandidates] = useState<string[]>([]);
  const [unsupportedOpen, setUnsupportedOpen] = useState(false);
  const [manualAddOpen, setManualAddOpen] = useState(false);
  const [hiddenOpen, setHiddenOpen] = useState(false);
  const [rulesOpen, setRulesOpen] = useState(false);

  // 高级微调项默认折叠，降低常规设置页的视觉噪音
  const [thresholdsOpen, setThresholdsOpen] = useState(false);
  const [windowOverridesOpen, setWindowOverridesOpen] = useState(false);
  const [pricingOpen, setPricingOpen] = useState(false);
  const [rateOpen, setRateOpen] = useState(false);

  // 新增自定义 Agent 表单状态
  const [agentName, setAgentName] = useState('');
  const [agentKind, setAgentKind] = useState<AgentSourceKind>('codex');
  const [agentLogDir, setAgentLogDir] = useState('');

  // 币种与汇率表单状态
  const [exchangeRateText, setExchangeRateText] = useState(
    String(config.exchangeRate || 7.2),
  );

  // 自定义模型单价表表单状态（$/MTok）
  const [pricePattern, setPricePattern] = useState('');
  const [priceIn, setPriceIn] = useState('2.5');
  const [priceCW, setPriceCW] = useState('3.125');
  const [priceCR, setPriceCR] = useState('0.25');
  const [priceOut, setPriceOut] = useState('10');

  const [errorMsg, setErrorMsg] = useState<string | null>(null);
  const [savedHint, setSavedHint] = useState<string | null>(null);

  const agents = config.agents || [];
  const hiddenSessions = config.hiddenSessions || [];
  const customPricing = config.customPricing || [];
  const quotaRules = config.quotaRules || [];
  const currentCurrency = (config.currency || 'USD').toUpperCase() as CurrencyCode;

  const scanVersion = useRef(0);
  const runDiscoveryScan = useCallback(async () => {
    const version = ++scanVersion.current;
    setScanning(true);
    try {
      const list = await onScanLocalAgents();
      if (version !== scanVersion.current) return;
      setDiscovered(list);
      setHasScanned(true);
      const availSet = new Set(
        list.filter((it) => it.status === 'available').map((it) => it.candidateId),
      );
      setSelectedCandidates((prev) => prev.filter((id) => availSet.has(id)));
    } finally {
      if (version === scanVersion.current) setScanning(false);
    }
  }, [onScanLocalAgents]);

  useEffect(() => {
    void runDiscoveryScan();
    return () => {
      scanVersion.current++;
    };
  }, [config.privacyMode, runDiscoveryScan]);

  // 远端配置拉取合并或其他窗口操作更新偏好后，同步刷新输入框显示值
  useEffect(() => {
    setWarnPct(String(Math.round(config.warnThreshold * 100)));
  }, [config.warnThreshold]);
  useEffect(() => {
    setRedPct(String(Math.round(config.redThreshold * 100)));
  }, [config.redThreshold]);
  useEffect(() => {
    setHotkey(config.hotkey);
  }, [config.hotkey]);
  useEffect(() => {
    setExchangeRateText(String(config.exchangeRate || 7.2));
  }, [config.exchangeRate]);

  const supportedDiscovered = useMemo(
    () => discovered.filter((it) => it.status !== 'unsupported'),
    [discovered],
  );
  const availableDiscovered = useMemo(
    () => discovered.filter((it) => it.status === 'available'),
    [discovered],
  );
  const unsupportedDiscovered = useMemo(
    () => discovered.filter((it) => it.status === 'unsupported'),
    [discovered],
  );

  const toolsBadgeCount = hasScanned
    ? availableDiscovered.length
    : discoverySummary?.pendingImportCount ?? 0;

  const flashSaved = (msg: string) => {
    setErrorMsg(null);
    setSavedHint(msg);
    window.setTimeout(() => setSavedHint(null), 1800);
  };

  const applyPatch = async (patch: ConfigPatch, okMsg: string) => {
    const err = await onUpdateConfig(patch);
    if (err) {
      setErrorMsg(err);
      return;
    }
    flashSaved(okMsg);
  };

  const handleAddAgent = async () => {
    const name = agentName.trim() || agentTypes[agentKind][0];
    const logDir = agentLogDir.trim();
    const nextItem: AgentSourceConfig = {
      id: `${agentKind}-${Date.now()}`,
      name,
      kind: agentKind,
      logDir,
      enabled: true,
    };
    await applyPatch({ agents: [...agents, nextItem] }, `已添加工具「${name}」`);
    setAgentName('');
    setAgentLogDir('');
    void runDiscoveryScan();
  };

  const handleToggleAgent = async (id: string, enabled: boolean) => {
    const err = await onSetAgentEnabled(id, enabled);
    if (err) {
      setErrorMsg(err);
      return;
    }
    flashSaved(enabled ? '已启用该工具监听' : '已暂停该工具监听');
    void runDiscoveryScan();
  };

  const handleRemoveAgent = async (id: string) => {
    const target = agents.find((a) => a.id === id);
    const err = await onRemoveAgent(id);
    if (err) {
      setErrorMsg(err);
      return;
    }
    flashSaved(`已移除「${target?.name || id}」`);
    void runDiscoveryScan();
  };

  const toggleSelectCandidate = (candidateId: string) => {
    setSelectedCandidates((prev) =>
      prev.includes(candidateId) ? prev.filter((id) => id !== candidateId) : [...prev, candidateId],
    );
  };

  const handleImportCandidates = async (ids: string[]) => {
    if (ids.length === 0) {
      return;
    }
    const err = await onImportDiscoveredAgents(ids);
    if (err) {
      setErrorMsg(err);
      return;
    }
    setSelectedCandidates((prev) => prev.filter((id) => !ids.includes(id)));
    flashSaved(`已接入 ${ids.length} 个本机工具`);
    void runDiscoveryScan();
  };

  const handleRestoreHidden = async (sessionId: string, name: string) => {
    const err = await onRestoreHiddenSession(sessionId);
    if (err) {
      setErrorMsg(err);
      return;
    }
    flashSaved(`已恢复会话「${name || sessionId}」`);
  };

  const handleRestoreAllHidden = async () => {
    const err = await onRestoreAllHiddenSessions();
    if (err) {
      setErrorMsg(err);
      return;
    }
    flashSaved('已恢复全部隐藏会话');
  };

  const handleSaveThresholds = async () => {
    const warn = Number(warnPct) / 100;
    const red = Number(redPct) / 100;
    if (
      !Number.isFinite(warn) ||
      !Number.isFinite(red) ||
      warn <= 0.05 ||
      red <= warn ||
      red > 0.99
    ) {
      setErrorMsg('阈值范围无效：需满足 5% < 黄线 < 红线 ≤ 99%');
      return;
    }
    await applyPatch({ warnThreshold: warn, redThreshold: red }, '预警阈值已更新');
  };

  const handleSaveHotkey = async () => {
    await applyPatch({ hotkey: hotkey.trim() }, '全局快捷键已生效');
  };

  const handleAddOverride = async () => {
    const key = newModelKey.trim();
    const tokens = Number(newModelWindow);
    if (!key || !Number.isFinite(tokens) || tokens < 1000) {
      setErrorMsg('请输入有效的模型名关键词及上下文窗口（≥1000）');
      return;
    }
    const next = { ...config.modelWindowOverrides, [key]: Math.round(tokens) };
    await applyPatch({ modelWindowOverrides: next }, '模型窗口覆盖已保存');
    setNewModelKey('');
  };

  const handleRemoveOverride = async (key: string) => {
    const next = { ...config.modelWindowOverrides };
    delete next[key];
    await applyPatch({ modelWindowOverrides: next }, '已移除模型窗口覆盖');
  };

  const handleSaveExchangeRate = async () => {
    const rate = Number(exchangeRateText);
    if (!Number.isFinite(rate) || rate <= 0 || rate > 1000) {
      setErrorMsg('汇率无效：请输入大于 0 的合理数值（默认 7.2）');
      return;
    }
    await applyPatch({ exchangeRate: rate }, '汇率已更新');
  };

  const handleAddPricingRule = async () => {
    const pattern = pricePattern.trim();
    const inVal = Number(priceIn);
    const cwVal = Number(priceCW);
    const crVal = Number(priceCR);
    const outVal = Number(priceOut);
    if (!pattern) {
      setErrorMsg('请输入模型匹配子串（如 gemini-4-neon 或 gpt-6.2-astra）');
      return;
    }
    if ([inVal, cwVal, crVal, outVal].some((n) => !Number.isFinite(n) || n < 0)) {
      setErrorMsg('单价必须为非负数字（美元 / 百万 Token）');
      return;
    }
    const nextRule: ModelPricingRule = {
      pattern,
      inputPerMTok: inVal,
      cacheWritePerMTok: cwVal,
      cacheReadPerMTok: crVal,
      outputPerMTok: outVal,
    };
    const next = [...customPricing.filter((r) => r.pattern !== pattern), nextRule];
    await applyPatch({ customPricing: next }, `已保存自定义模型单价「${pattern}」`);
    setPricePattern('');
  };

  const handleRemovePricingRule = async (pattern: string) => {
    const next = customPricing.filter((r) => r.pattern !== pattern);
    await applyPatch({ customPricing: next }, `已移除单价规则「${pattern}」`);
  };

  const overrides = Object.entries(config.modelWindowOverrides || {});
  const totalRulesCount = (rules?.workspaceCount ?? 0) + (rules?.globalCount ?? 0);

  return (
    <section
      aria-label="面板设置"
      className="sx-settings sx-reveal min-h-0 flex-1 overflow-y-auto px-3 pb-3 text-[13px]"
    >
      {/* 固定顶部返回栏与 4 分段主导航（单行适配 320px 零横向溢出） */}
      <div className="sx-settings-head sticky top-0 z-10 pb-2">
        <div className="flex h-10 items-center justify-between">
          <button
            type="button"
            onClick={onClose}
            className="inline-flex items-center gap-1.5 rounded-md px-1.5 py-1 text-[13px] font-medium text-[#CBD5E1] transition-colors hover:bg-white/[0.09] hover:text-[#F8FAFC]"
          >
            <ArrowLeft className="h-4 w-4" />
            返回观测面板
          </button>
          <span className="text-[13px] font-semibold tracking-[-0.01em] text-[#F8FAFC]">
            偏好设置
          </span>
        </div>

        <div
          role="tablist"
          aria-label="设置分组"
          className="sx-segments sx-settings-tabs text-[12px]"
        >
          {SETTINGS_TABS.map((tab) => {
            const selected = activeTab === tab.id;
            const showToolsBadge = tab.id === 'tools' && toolsBadgeCount > 0;
            return (
              <button
                key={tab.id}
                type="button"
                role="tab"
                id={`settings-tab-${tab.id}`}
                aria-selected={selected}
                onClick={() => {
                  setErrorMsg(null);
                  onChangeTab(tab.id);
                }}
                className="inline-flex min-w-0 items-center justify-center gap-1 px-1 py-1 font-medium"
              >
                <span>{tab.label}</span>
                {showToolsBadge && (
                  <span
                    data-testid="tools-tab-badge"
                    className="inline-flex h-4 min-w-4 items-center justify-center rounded-full bg-sky-400/90 px-1 text-[10px] font-semibold leading-none text-[#0B1220]"
                  >
                    {toolsBadgeCount > 9 ? '9+' : toolsBadgeCount}
                  </span>
                )}
              </button>
            );
          })}
        </div>
      </div>

      {errorMsg && (
        <div
          role="alert"
          className="sx-reveal sticky top-[82px] z-10 mb-2.5 rounded-lg border border-rose-500/45 px-3 py-2 text-[12px] text-rose-100"
        >
          {errorMsg}
        </div>
      )}
      {savedHint && (
        <div
          role="status"
          className="sx-reveal sticky top-[82px] z-10 mb-2.5 rounded-lg border border-emerald-400/40 px-3 py-2 text-[12px] text-emerald-100"
        >
          {savedHint}
        </div>
      )}

      {/* 分组一：订阅账号（官方一键登录 + 极简录入/JSON + 行内刷新）与第三方余额/本地预算 */}
      {activeTab === 'subscriptions' && (
        <div
          role="tabpanel"
          aria-labelledby="settings-tab-subscriptions"
          data-testid="settings-panel-subscriptions"
          className="space-y-2.5"
        >
          <SettingGroup title={`订阅账号（${config.subscriptions?.length || 0}）`}>
            <SubscriptionSettings
              config={config}
              quotas={quotas}
              autoOpenImport={initialIntent?.openSubscriptionImport}
              initialRefreshAccountId={initialIntent?.refreshSubscriptionId}
              update={onUpdateConfig}
            />
          </SettingGroup>

          <SettingGroup title={`第三方余额与本地预算（${quotaRules.length}）`}>
            <QuotaRulesSettings
              quotaRules={quotaRules}
              quotaAutoPollEnabled={config.quotaAutoPollEnabled}
              quotaPollIntervalSec={config.quotaPollIntervalSec}
              snapshotVersion={snapshotVersion ?? quotas}
              onRefreshQuotas={onRefreshQuotas ?? window.go?.main?.App?.RefreshQuotas}
              agents={agents}
              privacyMode={config.privacyMode}
              onApplyPatch={applyPatch}
              onError={setErrorMsg}
            />
          </SettingGroup>
        </div>
      )}

      {/* 分组二：本机工具自动发现（置顶 + 一键全量导入）、已接入列表、折叠手动路径/隐藏会话/规则感知 */}
      {activeTab === 'tools' && (
        <div
          role="tabpanel"
          aria-labelledby="settings-tab-tools"
          data-testid="settings-panel-tools"
          className="space-y-2.5"
        >
          <SettingGroup
            title="本机工具发现"
            action={
              <button
                type="button"
                aria-label="重新扫描本机 Agent"
                onClick={() => void runDiscoveryScan()}
                className="inline-flex items-center gap-1 rounded-md border border-white/[0.12] bg-white/[0.06] px-2 py-1 text-[11.5px] text-[#E2E8F0] transition-colors hover:bg-white/[0.14]"
              >
                <RefreshCw className={`h-3 w-3 ${scanning ? 'animate-spin text-sky-300' : ''}`} />
                重新扫描
              </button>
            }
          >
            {availableDiscovered.length > 0 && (
              <div className="space-y-1.5">
                <button
                  type="button"
                  data-testid="import-all-discovered-btn"
                  onClick={() =>
                    void handleImportCandidates(availableDiscovered.map((it) => it.candidateId))
                  }
                  className="inline-flex w-full items-center justify-center gap-1.5 rounded-md border border-sky-400/50 bg-sky-500/[0.25] px-2.5 py-2 text-[12px] font-medium text-sky-100 transition-colors hover:bg-sky-500/35"
                >
                  <Radar className="h-3.5 w-3.5" />
                  一键导入全部已发现（{availableDiscovered.length}）
                </button>

                {selectedCandidates.length > 0 && (
                  <button
                    type="button"
                    onClick={() => void handleImportCandidates(selectedCandidates)}
                    className="inline-flex w-full items-center justify-center gap-1.5 rounded-md border border-white/[0.14] bg-white/[0.06] px-2.5 py-1.5 text-[12px] font-medium text-[#E2E8F0] transition-colors hover:bg-white/[0.12]"
                  >
                    <Plus className="h-3.5 w-3.5" />
                    导入已选（{selectedCandidates.length}）
                  </button>
                )}
              </div>
            )}

            {supportedDiscovered.length === 0 ? (
              <div className="rounded-lg border border-white/[0.08] bg-black/20 px-2.5 py-3 text-center text-[11.5px] text-[#94A3B8]">
                {scanning ? '正在只读探测本机 Agent 目录…' : '未探测到更多已支持的本机工具目录'}
              </div>
            ) : (
              <div className="space-y-1.5">
                {supportedDiscovered.map((item) => {
                  const badge = discoveryStatusBadge(item.status);
                  const isAvailable = item.status === 'available';
                  const isShared = item.status === 'shared_log_pool';
                  const isDisabled = item.status === 'configured_disabled';
                  const checked = selectedCandidates.includes(item.candidateId);

                  return (
                    <div
                      key={item.candidateId}
                      className={`sx-candidate rounded-lg border px-2.5 py-2 text-[12px] ${
                        isShared
                          ? 'border-white/[0.05] bg-black/15'
                          : 'border-white/[0.10] bg-black/25'
                      }`}
                    >
                      <div className="flex items-center justify-between gap-1.5">
                        <div className="flex min-w-0 items-center gap-1.5">
                          {isAvailable && (
                            <input
                              type="checkbox"
                              aria-label={`勾选导入 ${item.suggestedName || item.displayName}`}
                              checked={checked}
                              onChange={() => toggleSelectCandidate(item.candidateId)}
                              className="h-3.5 w-3.5 shrink-0 accent-sky-400"
                            />
                          )}
                          <span className="truncate font-medium text-[#F8FAFC]">
                            {item.suggestedName || item.displayName}
                          </span>
                          <span
                            className={`shrink-0 rounded border px-1.5 py-0.5 text-[11px] leading-none ${badge.className}`}
                          >
                            {badge.label}
                          </span>
                        </div>

                        <div className="flex shrink-0 items-center gap-1">
                          {isAvailable && (
                            <button
                              type="button"
                              aria-label={`单条添加 ${item.suggestedName || item.displayName}`}
                              onClick={() => void handleImportCandidates([item.candidateId])}
                              className="rounded border border-sky-400/40 bg-sky-500/[0.20] px-2 py-0.5 text-[11px] font-medium text-sky-100 hover:bg-sky-500/32"
                            >
                              添加
                            </button>
                          )}
                          {isDisabled && item.matchedAgentId && (
                            <button
                              type="button"
                              aria-label={`一键启用 ${item.matchedAgentName || item.suggestedName}`}
                              onClick={() => void handleToggleAgent(item.matchedAgentId!, true)}
                              className="rounded border border-amber-400/45 bg-amber-500/[0.22] px-2 py-0.5 text-[11px] font-medium text-amber-100 hover:bg-amber-500/35"
                            >
                              一键启用
                            </button>
                          )}
                        </div>
                      </div>

                      <div
                        title={item.detectedPath}
                        className="font-data mt-1 truncate text-[11px] text-[#94A3B8]"
                      >
                        {item.detectedPath}
                      </div>

                      <div className="mt-1 flex flex-wrap items-center gap-x-2 gap-y-0.5 text-[11px] text-[#CBD5E1]">
                        <span>{item.cliInstalled ? 'CLI 已安装' : '仅本地目录'}</span>
                        <span className="tabular-nums font-data">{item.sessionFileCount} 个会话</span>
                        {item.lastActiveMs ? (
                          <span className="tabular-nums font-data text-[#94A3B8]">
                            活跃 {formatTime(item.lastActiveMs)}
                          </span>
                        ) : null}
                        {item.isSymlink && (
                          <span className="inline-flex items-center gap-0.5 text-[#94A3B8]">
                            <Link2 className="h-3 w-3" />
                            链接目录
                          </span>
                        )}
                      </div>

                      {isShared && item.sharedWithLabel && (
                        <div className="mt-1 text-[11px] text-[#94A3B8]">
                          与「{item.sharedWithLabel}」共用日志，无需重复导入
                        </div>
                      )}
                    </div>
                  );
                })}
              </div>
            )}

            {/* 默认折叠的待适配 Agent 探测区 */}
            {unsupportedDiscovered.length > 0 && (
              <div className="rounded-lg border border-white/[0.08] bg-black/20">
                <button
                  type="button"
                  onClick={() => setUnsupportedOpen((v) => !v)}
                  aria-expanded={unsupportedOpen}
                  className="flex w-full items-center justify-between px-2.5 py-1.5 text-[11.5px] text-[#94A3B8] hover:text-[#CBD5E1]"
                >
                  <span className="inline-flex items-center gap-1">
                    {unsupportedOpen ? (
                      <ChevronDown className="h-3.5 w-3.5" />
                    ) : (
                      <ChevronRight className="h-3.5 w-3.5" />
                    )}
                    待适配 Agent（{unsupportedDiscovered.length}）
                  </span>
                  <span>只读识别</span>
                </button>
                {unsupportedOpen && (
                  <div className="space-y-1.5 border-t border-white/[0.06] px-2.5 py-2">
                    <p className="text-[11.5px] text-[#94A3B8]">
                      未找到兼容的会话文件，或此版本只使用数据库。Sidexis 不会打开数据库。
                    </p>
                    {unsupportedDiscovered.map((item) => (
                      <div key={item.candidateId} className="text-[11.5px] text-[#94A3B8]">
                        <div className="flex items-center justify-between gap-1">
                          <span className="font-medium text-[#CBD5E1]">{item.displayName}</span>
                          <span className="font-data rounded border border-white/10 bg-white/[0.05] px-1.5 py-0.5 text-[11px]">
                            {item.storageFormat}
                          </span>
                        </div>
                        <div className="font-data truncate text-[11px]">{item.detectedPath}</div>
                      </div>
                    ))}
                  </div>
                )}
              </div>
            )}
          </SettingGroup>

          <SettingGroup title={`已接入观测工具（${agents.length}）`}>
            {agents.length === 0 ? (
              <div className="rounded-lg border border-dashed border-white/[0.12] px-2.5 py-3 text-center text-[12px] text-[#94A3B8]">
                尚未接入工具，可在上方一键导入已发现工具或手动添加目录
              </div>
            ) : (
              <div className="space-y-1.5">
                {agents.map((ag) => (
                  <div
                    key={ag.id}
                    className={`rounded-lg border px-2.5 py-2 transition-colors ${
                      ag.enabled
                        ? 'border-white/[0.11] bg-black/30'
                        : 'border-white/[0.06] bg-black/15'
                    }`}
                  >
                    <div className="flex items-center justify-between gap-1.5">
                      <div className="flex min-w-0 items-center gap-1.5">
                        <Bot className="h-3.5 w-3.5 shrink-0 text-sky-300" />
                        <span className="truncate text-[13px] font-medium text-[#F8FAFC]">
                          {ag.name}
                        </span>
                        <span
                          className={`shrink-0 rounded border px-1.5 py-0.5 text-[11px] leading-none ${
                            ag.kind === 'codex'
                              ? 'border-emerald-400/35 bg-emerald-500/[0.16] text-emerald-200'
                              : 'border-amber-400/35 bg-amber-500/[0.16] text-amber-200'
                          }`}
                        >
                          {ag.kind === 'codex' ? 'Codex' : ag.kind === 'claude' ? 'Claude' : ag.kind}
                        </span>
                      </div>

                      <div className="flex shrink-0 items-center gap-1.5">
                        <button
                          type="button"
                          role="switch"
                          aria-label={`启停 ${ag.name}`}
                          aria-checked={ag.enabled}
                          onClick={() => void handleToggleAgent(ag.id, !ag.enabled)}
                          className={`relative h-[18px] w-8 rounded-full border transition-colors ${
                            ag.enabled
                              ? 'border-sky-400/50 bg-sky-500/80'
                              : 'border-white/[0.14] bg-white/[0.15]'
                          }`}
                        >
                          <span
                            className={`absolute top-0.5 h-3 w-3 rounded-full bg-white transition-transform ${
                              ag.enabled ? 'translate-x-[14px]' : 'translate-x-0.5'
                            }`}
                          />
                        </button>

                        <button
                          type="button"
                          aria-label={`删除 Agent ${ag.name}`}
                          title="移除此工具"
                          onClick={() => void handleRemoveAgent(ag.id)}
                          className="rounded p-1 text-[#94A3B8] transition-colors hover:bg-rose-500/20 hover:text-rose-300"
                        >
                          <Trash2 className="h-3.5 w-3.5" />
                        </button>
                      </div>
                    </div>

                    <div
                      title={ag.logDir}
                      className="font-data mt-1 truncate text-[11px] text-[#94A3B8]"
                    >
                      {ag.logDir}
                    </div>
                  </div>
                ))}
              </div>
            )}

            {/* 折叠手动添加自定义路径 */}
            <div className="border-t border-white/[0.08] pt-2">
              <button
                type="button"
                onClick={() => setManualAddOpen((v) => !v)}
                disabled={config.privacyMode}
                aria-expanded={manualAddOpen}
                className="flex w-full items-center justify-between rounded-md px-1 py-1 text-[12px] text-[#CBD5E1] hover:bg-white/[0.06] hover:text-[#F8FAFC]"
              >
                <span className="inline-flex items-center gap-1">
                  {manualAddOpen ? (
                    <ChevronDown className="h-3.5 w-3.5" />
                  ) : (
                    <ChevronRight className="h-3.5 w-3.5" />
                  )}
                  {config.privacyMode ? '隐私模式下不可手动添加路径' : '手动添加自定义目录'}
                </span>
                <Plus className="h-3.5 w-3.5 text-[#94A3B8]" />
              </button>

              {manualAddOpen && (
                <div className="mt-2 space-y-2">
                  <div className="flex items-center gap-1.5">
                    <input
                      type="text"
                      aria-label="新 Agent 名称"
                      value={agentName}
                      onChange={(e) => setAgentName(e.target.value)}
                      placeholder="自定义名称（如 工作号 Claude）"
                      className="min-w-0 flex-1 rounded-md border border-white/[0.14] bg-[var(--sx-code-bg)] px-2.5 py-1.5 text-[12px] text-[#F8FAFC] placeholder-[#94A3B8] outline-none focus:border-sky-400/60"
                    />
                    <select
                      aria-label="新 Agent 类型"
                      value={agentKind}
                      onChange={(e) => setAgentKind(e.target.value as AgentSourceKind)}
                      className="rounded-md border border-white/[0.14] bg-[var(--sx-code-bg)] px-2 py-1.5 text-[12px] text-[#F8FAFC] outline-none focus:border-sky-400/60"
                    >
                      {Object.entries(agentTypes).map(([kind, [name]]) => (
                        <option value={kind} key={kind}>
                          {name}
                        </option>
                      ))}
                    </select>
                  </div>

                  <div className="flex items-center gap-1.5">
                    <input
                      type="text"
                      aria-label="新 Agent 日志目录"
                      value={agentLogDir}
                      onChange={(e) => setAgentLogDir(e.target.value)}
                      placeholder="配置根目录（可留空用默认路径）"
                      className="font-data min-w-0 flex-1 rounded-md border border-white/[0.14] bg-[var(--sx-code-bg)] px-2.5 py-1.5 text-[12px] text-[#F8FAFC] placeholder-[#94A3B8] outline-none focus:border-sky-400/60"
                    />
                    <button
                      type="button"
                      onClick={() => void handleAddAgent()}
                      className="inline-flex shrink-0 items-center gap-1 rounded-md border border-sky-400/40 bg-sky-500/[0.22] px-2.5 py-1.5 text-[12px] font-medium text-sky-100 transition-colors hover:bg-sky-500/32"
                    >
                      <Plus className="h-3.5 w-3.5" />
                      添加
                    </button>
                  </div>
                  <div className="text-[11.5px] text-[#94A3B8]">
                    默认：{agentTypes[agentKind][1]}
                    {agentKind === 'opencode' && ' · 仅旧版 storage/message JSON'}
                    {agentKind === 'cursor' && ' · 仅 agent-transcripts，可能不含用量'}
                    {agentKind === 'copilot' && ' · 仅 events.jsonl，可能不含用量'}
                  </div>
                </div>
              )}
            </div>
          </SettingGroup>

          {/* 已隐藏会话折叠恢复区 */}
          <CollapsibleGroup
            title={`已隐藏会话（${hiddenSessions.length}）`}
            summary={hiddenSessions.length === 0 ? '无' : '点击展开恢复'}
            open={hiddenOpen}
            onToggle={() => setHiddenOpen((v) => !v)}
            extraAction={
              hiddenSessions.length > 0 ? (
                <button
                  type="button"
                  onClick={() => void handleRestoreAllHidden()}
                  className="inline-flex shrink-0 items-center gap-1 rounded-md border border-sky-400/35 bg-sky-500/[0.18] px-2 py-0.5 text-[11px] font-medium text-sky-100 hover:bg-sky-500/30"
                >
                  <RotateCcw className="h-3 w-3" />
                  全部恢复
                </button>
              ) : undefined
            }
          >
            {hiddenSessions.length === 0 ? (
              <div className="inline-flex items-center gap-1 text-[12px] text-[#94A3B8]">
                <Eye className="h-3.5 w-3.5" />
                当前没有已隐藏会话
              </div>
            ) : (
              <div className="space-y-1.5">
                {hiddenSessions.map((hs) => (
                  <div
                    key={hs.sessionId}
                    className="flex items-center justify-between gap-2 rounded-md border border-white/[0.09] bg-black/30 px-2.5 py-1.5 text-[12px]"
                  >
                    <div className="min-w-0">
                      <div className="truncate font-medium text-[#F8FAFC]">
                        {hs.name || hs.sessionId}
                      </div>
                      <div className="font-data flex items-center gap-2 text-[11px] text-[#94A3B8]">
                        <span>{hs.source || 'session'}</span>
                        <span>隐藏于 {formatTime(hs.hiddenAtMs)}</span>
                      </div>
                    </div>
                    <button
                      type="button"
                      aria-label={`恢复会话 ${hs.name || hs.sessionId}`}
                      onClick={() => void handleRestoreHidden(hs.sessionId, hs.name)}
                      className="shrink-0 rounded border border-emerald-400/35 bg-emerald-500/[0.16] px-2 py-1 text-[11.5px] font-medium text-emerald-100 hover:bg-emerald-500/28"
                    >
                      恢复
                    </button>
                  </div>
                ))}
              </div>
            )}
          </CollapsibleGroup>

          {/* 本地规则文件只读感知（默认折叠） */}
          <CollapsibleGroup
            title="本地规则文件感知"
            summary={totalRulesCount > 0 ? `已识别 ${totalRulesCount} 个` : '只读'}
            open={rulesOpen}
            onToggle={() => setRulesOpen((v) => !v)}
          >
            {rules ? (
              <RulesDetailCard
                rules={rules}
                privacyMode={config.privacyMode}
                onRefresh={onRefreshRules}
              />
            ) : (
              <div className="flex items-center justify-between gap-2 text-[12px] text-[#94A3B8]">
                <span>尚未检测到 AGENTS.md / CLAUDE.md</span>
                {onRefreshRules && (
                  <button
                    type="button"
                    onClick={onRefreshRules}
                    className="inline-flex items-center gap-1 rounded-md border border-white/[0.14] bg-white/[0.06] px-2 py-1 text-[11.5px] text-[#E2E8F0] hover:bg-white/[0.12]"
                  >
                    <RefreshCw className="h-3 w-3" />
                    重新检测
                  </button>
                )}
              </div>
            )}
          </CollapsibleGroup>
        </div>
      )}

      {/* 分组三：外观、窗口行为、常用开关、币种与快捷键 */}
      {activeTab === 'appearance' && (
        <div
          role="tabpanel"
          aria-labelledby="settings-tab-appearance"
          data-testid="settings-panel-appearance"
          className="space-y-2.5"
        >
          <SettingGroup title="外观与贴边">
            <div className="flex items-center justify-between gap-2">
              <span className="text-[12.5px]">页面主题</span>
              <div role="group" aria-label="页面主题" className="sx-segments text-[12px]">
                {(['dark', 'light'] as const).map((theme) => (
                  <button
                    key={theme}
                    type="button"
                    className="inline-flex items-center gap-1.5"
                    onClick={() => void applyPatch({ theme }, '页面主题已切换')}
                    aria-pressed={(config.theme ?? 'dark') === theme}
                  >
                    <span className={`sx-swatch sx-swatch-${theme}`} />
                    {theme === 'dark' ? '深色' : '浅色'}
                  </button>
                ))}
              </div>
            </div>

            <div className="flex items-center justify-between gap-2">
              <span className="text-[12.5px] text-[#E2E8F0]">背景模式</span>
              <div role="group" aria-label="背景模式" className="sx-segments">
                {(
                  [
                    { id: 'glass', label: '透明玻璃' },
                    { id: 'acrylic', label: '半透明' },
                    { id: 'solid', label: '不透明' },
                  ] as { id: BackdropMode; label: string }[]
                ).map((opt) => (
                  <button
                    key={opt.id}
                    type="button"
                    onClick={() => void applyPatch({ backdropMode: opt.id }, '背景模式已切换')}
                    aria-pressed={config.backdropMode === opt.id}
                    className={`rounded-md px-2.5 py-1 text-[12px] font-medium transition-colors ${
                      config.backdropMode === opt.id
                        ? 'bg-white/[0.16] text-sky-200'
                        : 'text-[#CBD5E1] hover:text-[#F8FAFC]'
                    }`}
                  >
                    {opt.label}
                  </button>
                ))}
              </div>
            </div>

            <div className="flex items-center justify-between gap-2">
              <span className="text-[12.5px] text-[#E2E8F0]">停靠边缘</span>
              <div className="sx-segments">
                {(
                  [
                    { id: 'left', label: '左侧' },
                    { id: 'right', label: '右侧' },
                  ] as { id: DockEdge; label: string }[]
                ).map((opt) => (
                  <button
                    key={opt.id}
                    type="button"
                    onClick={() => void applyPatch({ dockEdge: opt.id }, '停靠边缘已更新')}
                    aria-pressed={config.dockEdge === opt.id}
                    className={`rounded-md px-2.5 py-1 text-[12px] font-medium transition-colors ${
                      config.dockEdge === opt.id
                        ? 'bg-white/[0.16] text-sky-200'
                        : 'text-[#CBD5E1] hover:text-[#F8FAFC]'
                    }`}
                  >
                    {opt.label}
                  </button>
                ))}
              </div>
            </div>
          </SettingGroup>

          <SettingGroup title="隐私、显示与系统集成">
            <ToggleRow
              label="隐藏费用估算"
              checked={config.hideCost}
              onChange={(val) => void applyPatch({ hideCost: val }, val ? '已隐藏费用' : '已显示费用')}
            />
            <ToggleRow
              label="隐私脱敏模式（路径/密钥）"
              checked={config.privacyMode}
              onChange={(val) =>
                void applyPatch({ privacyMode: val }, val ? '已开启隐私脱敏' : '已关闭隐私脱敏')
              }
            />
            {config.autoStartState === 'conflict' && <p role="status">启动项指向其他程序，当前只读。请检查后重启。</p>}
            {config.autoStartState === 'unreadable' && <p role="status">无法读取启动项，当前只读。请检查权限后重启。</p>}
            <ToggleRow
              label="开机自启动（当前用户）"
              disabled={config.autoStartState === 'conflict' || config.autoStartState === 'unreadable'}
              checked={config.autoStart}
              onChange={(val) =>
                void applyPatch({ autoStart: val }, val ? '已启用开机自启' : '已关闭开机自启')
              }
            />
            <ToggleRow
              label="Mock 演示回放模式"
              checked={mockActive ?? config.mockMode}
              onChange={(val) =>
                void applyPatch({ mockMode: val }, val ? '已启动 Mock 演示' : '已停止 Mock 演示')
              }
            />
          </SettingGroup>

          <SettingGroup title="费用币种与快捷键">
            <div className="flex items-center justify-between gap-2">
              <span className="inline-flex items-center gap-1.5 text-[12.5px] text-[#E2E8F0]">
                <Coins className="h-3.5 w-3.5 text-amber-300" />
                显示币种
              </span>
              <div className="sx-segments">
                {(
                  [
                    { id: 'USD', label: '$ USD' },
                    { id: 'CNY', label: '¥ CNY' },
                  ] as { id: CurrencyCode; label: string }[]
                ).map((opt) => (
                  <button
                    key={opt.id}
                    type="button"
                    onClick={() => void applyPatch({ currency: opt.id }, `已切换币种为 ${opt.label}`)}
                    aria-pressed={currentCurrency === opt.id}
                    className={`font-data rounded-md px-2.5 py-1 text-[12px] font-medium transition-colors ${
                      currentCurrency === opt.id
                        ? 'bg-white/[0.16] text-sky-200'
                        : 'text-[#CBD5E1] hover:text-[#F8FAFC]'
                    }`}
                  >
                    {opt.label}
                  </button>
                ))}
              </div>
            </div>

            {currentCurrency === 'CNY' || rateOpen ? (
              <div className="flex items-center justify-between gap-2">
                <span className="text-[12px] text-[#CBD5E1]">USD → CNY 汇率</span>
                <div className="flex items-center gap-1.5">
                  <input
                    type="number"
                    step="0.1"
                    aria-label="美元人民币汇率"
                    value={exchangeRateText}
                    onChange={(e) => setExchangeRateText(e.target.value)}
                    className="tabular-nums font-data w-16 rounded-md border border-white/[0.14] bg-[var(--sx-code-bg)] px-2 py-1 text-[12.5px] text-[#F8FAFC] outline-none focus:border-sky-400/60"
                  />
                  <button
                    type="button"
                    onClick={() => void handleSaveExchangeRate()}
                    className="rounded-md border border-sky-400/40 bg-sky-500/[0.20] px-2.5 py-1 text-[12px] font-medium text-sky-100 hover:bg-sky-500/30"
                  >
                    保存
                  </button>
                </div>
              </div>
            ) : (
              <div className="flex items-center justify-between text-[11.5px] text-[#94A3B8]">
                <span>当前换算汇率：1 USD = {config.exchangeRate || 7.2} CNY</span>
                <button
                  type="button"
                  onClick={() => setRateOpen(true)}
                  className="text-sky-300 hover:underline"
                >
                  调整汇率
                </button>
              </div>
            )}

            <div className="space-y-1 border-t border-white/[0.08] pt-2">
              <span className="text-[12px] text-[#CBD5E1]">全局唤起 / 折叠快捷键</span>
              <div className="flex items-center gap-1.5">
                <input
                  type="text"
                  aria-label="全局快捷键"
                  value={hotkey}
                  onChange={(e) => setHotkey(e.target.value)}
                  placeholder="Alt+Shift+S"
                  className="font-data min-w-0 flex-1 rounded-md border border-white/[0.14] bg-[var(--sx-code-bg)] px-2.5 py-1.5 text-[12.5px] text-[#F8FAFC] placeholder-[#94A3B8] outline-none focus:border-sky-400/60"
                />
                <button
                  type="button"
                  onClick={() => void handleSaveHotkey()}
                  className="rounded-md border border-sky-400/40 bg-sky-500/[0.20] px-3 py-1.5 text-[12px] font-medium text-sky-100 transition-colors hover:bg-sky-500/30"
                >
                  绑定
                </button>
              </div>
            </div>
          </SettingGroup>
        </div>
      )}

      {/* 分组四：通用 WebDAV 同步与默认折叠的低频专业配置（阈值、窗口覆盖、单价覆盖） */}
      {activeTab === 'advanced' && (
        <div
          role="tabpanel"
          aria-labelledby="settings-tab-advanced"
          data-testid="settings-panel-advanced"
          className="space-y-2.5"
        >
          <SettingGroup title="离线指标导出">
            <TelemetryExportSettings privacyMode={config.privacyMode} onExportMetricsSummary={onExportMetricsSummary} />
          </SettingGroup>
          <SettingGroup title="配置同步（通用 WebDAV）">
            <WebDAVSyncSettings
              syncConfig={config.webdavSync}
              privacyMode={config.privacyMode}
              onUpdateConfig={onUpdateConfig}
              onTestWebDAVSync={onTestWebDAVSync}
              onPushWebDAVSync={onPushWebDAVSync}
              onPullWebDAVSync={onPullWebDAVSync}
            />
          </SettingGroup>

          <CollapsibleGroup
            title="上下文预警阈值（%）"
            summary={`黄 ${Math.round(config.warnThreshold * 100)}% · 红 ${Math.round(config.redThreshold * 100)}%`}
            open={thresholdsOpen}
            onToggle={() => setThresholdsOpen((v) => !v)}
          >
            <div className="flex items-center gap-2">
              <label className="flex flex-1 items-center gap-1.5 text-[12px] text-amber-200">
                <span>黄线</span>
                <input
                  type="number"
                  min={10}
                  max={90}
                  aria-label="上下文黄线阈值"
                  value={warnPct}
                  onChange={(e) => setWarnPct(e.target.value)}
                  className="tabular-nums font-data w-14 rounded-md border border-white/[0.14] bg-[var(--sx-code-bg)] px-2 py-1 text-[12.5px] text-[#F8FAFC] outline-none focus:border-sky-400/60"
                />
              </label>
              <label className="flex flex-1 items-center gap-1.5 text-[12px] text-rose-200">
                <span>红线</span>
                <input
                  type="number"
                  min={15}
                  max={99}
                  aria-label="上下文红线阈值"
                  value={redPct}
                  onChange={(e) => setRedPct(e.target.value)}
                  className="tabular-nums font-data w-14 rounded-md border border-white/[0.14] bg-[var(--sx-code-bg)] px-2 py-1 text-[12.5px] text-[#F8FAFC] outline-none focus:border-sky-400/60"
                />
              </label>
              <button
                type="button"
                onClick={() => void handleSaveThresholds()}
                className="rounded-md border border-sky-400/40 bg-sky-500/[0.20] px-3 py-1.5 text-[12px] font-medium text-sky-100 transition-colors hover:bg-sky-500/30"
              >
                应用
              </button>
            </div>
          </CollapsibleGroup>

          <CollapsibleGroup
            title="自定义模型窗口覆盖"
            summary={`${overrides.length} 条`}
            open={windowOverridesOpen}
            onToggle={() => setWindowOverridesOpen((v) => !v)}
          >
            {config.privacyMode && (
              <p className="text-[11.5px] text-amber-200">隐私模式下此列表只读</p>
            )}
            <fieldset disabled={config.privacyMode} className="min-w-0 disabled:opacity-60">
              <div className="flex items-center gap-1.5">
                <input
                  type="text"
                  aria-label="窗口覆盖模型关键词"
                  value={newModelKey}
                  onChange={(e) => setNewModelKey(e.target.value)}
                  placeholder="模型关键词"
                  className="min-w-0 flex-1 rounded-md border border-white/[0.14] bg-[var(--sx-code-bg)] px-2.5 py-1.5 text-[12px] text-[#F8FAFC] placeholder-[#94A3B8] outline-none focus:border-sky-400/60"
                />
                <input
                  type="number"
                  aria-label="窗口上限 Token 数"
                  value={newModelWindow}
                  onChange={(e) => setNewModelWindow(e.target.value)}
                  placeholder="200000"
                  className="tabular-nums font-data w-20 rounded-md border border-white/[0.14] bg-[var(--sx-code-bg)] px-2 py-1.5 text-[12px] text-[#F8FAFC] outline-none focus:border-sky-400/60"
                />
                <button
                  type="button"
                  aria-label="添加模型窗口覆盖"
                  onClick={() => void handleAddOverride()}
                  className="rounded-md border border-white/[0.15] bg-white/[0.1] p-2 text-[#F8FAFC] transition-colors hover:bg-white/[0.18]"
                >
                  <Plus className="h-3.5 w-3.5" />
                </button>
              </div>

              {overrides.length > 0 && (
                <div className="mt-2 space-y-1.5">
                  {overrides.map(([k, v]) => (
                    <div
                      key={k}
                      className="flex items-center justify-between rounded-md border border-white/[0.09] bg-black/35 px-2.5 py-1.5 text-[12px]"
                    >
                      <span className="font-data truncate text-[#E2E8F0]">{k}</span>
                      <div className="flex items-center gap-2">
                        <span className="tabular-nums font-data text-[#CBD5E1]">
                          {v.toLocaleString()}
                        </span>
                        <button
                          type="button"
                          aria-label={`移除 ${k}`}
                          onClick={() => void handleRemoveOverride(k)}
                          className="text-[#94A3B8] transition-colors hover:text-rose-400"
                        >
                          <Trash2 className="h-3.5 w-3.5" />
                        </button>
                      </div>
                    </div>
                  ))}
                </div>
              )}
            </fieldset>
          </CollapsibleGroup>

          <CollapsibleGroup
            title="自定义模型单价表（$/MTok）"
            summary={`${customPricing.length} 条`}
            open={pricingOpen}
            onToggle={() => setPricingOpen((v) => !v)}
          >
            {config.privacyMode && (
              <p className="text-[11.5px] text-amber-200">隐私模式下此列表只读</p>
            )}
            <fieldset disabled={config.privacyMode} className="min-w-0 disabled:opacity-60">
              <div className="space-y-2">
                <input
                  type="text"
                  aria-label="单价模型匹配关键词"
                  value={pricePattern}
                  onChange={(e) => setPricePattern(e.target.value)}
                  placeholder="模型关键词，如 gpt-6.2-astra"
                  className="font-data w-full rounded-md border border-white/[0.14] bg-[var(--sx-code-bg)] px-2.5 py-1.5 text-[12px] text-[#F8FAFC] placeholder-[#94A3B8] outline-none focus:border-sky-400/60"
                />
                <div className="grid grid-cols-2 gap-2 text-[12px] text-[#CBD5E1]">
                  <label className="space-y-1">
                    <span>输入</span>
                    <input
                      type="number"
                      step="0.01"
                      aria-label="输入单价"
                      value={priceIn}
                      onChange={(e) => setPriceIn(e.target.value)}
                      className="tabular-nums font-data w-full rounded border border-white/[0.13] bg-[var(--sx-code-bg)] px-1.5 py-1 text-[12px] text-[#F8FAFC]"
                    />
                  </label>
                  <label className="space-y-1">
                    <span>缓存写</span>
                    <input
                      type="number"
                      step="0.01"
                      aria-label="缓存写单价"
                      value={priceCW}
                      onChange={(e) => setPriceCW(e.target.value)}
                      className="tabular-nums font-data w-full rounded border border-white/[0.13] bg-[var(--sx-code-bg)] px-1.5 py-1 text-[12px] text-[#F8FAFC]"
                    />
                  </label>
                  <label className="space-y-1">
                    <span>缓存读</span>
                    <input
                      type="number"
                      step="0.01"
                      aria-label="缓存读单价"
                      value={priceCR}
                      onChange={(e) => setPriceCR(e.target.value)}
                      className="tabular-nums font-data w-full rounded border border-white/[0.13] bg-[var(--sx-code-bg)] px-1.5 py-1 text-[12px] text-[#F8FAFC]"
                    />
                  </label>
                  <label className="space-y-1">
                    <span>输出</span>
                    <input
                      type="number"
                      step="0.01"
                      aria-label="输出单价"
                      value={priceOut}
                      onChange={(e) => setPriceOut(e.target.value)}
                      className="tabular-nums font-data w-full rounded border border-white/[0.13] bg-[var(--sx-code-bg)] px-1.5 py-1 text-[12px] text-[#F8FAFC]"
                    />
                  </label>
                </div>
                <button
                  type="button"
                  onClick={() => void handleAddPricingRule()}
                  className="inline-flex w-full items-center justify-center gap-1 rounded-md border border-sky-400/40 bg-sky-500/[0.20] px-2.5 py-1.5 text-[12px] font-medium text-sky-100 hover:bg-sky-500/30"
                >
                  <Plus className="h-3.5 w-3.5" />
                  保存自定义单价规则
                </button>
              </div>

              {customPricing.length > 0 && (
                <div className="mt-2 space-y-1.5">
                  {customPricing.map((r) => (
                    <div
                      key={r.pattern}
                      className="flex items-center justify-between gap-2 rounded-md border border-white/[0.09] bg-black/35 px-2.5 py-1.5 text-[12px]"
                    >
                      <div className="min-w-0">
                        <div className="font-data truncate font-medium text-[#F8FAFC]">
                          {r.pattern}
                        </div>
                        <div className="tabular-nums font-data text-[11px] text-[#94A3B8]">
                          入 ${r.inputPerMTok} · 写 ${r.cacheWritePerMTok} · 读 $
                          {r.cacheReadPerMTok} · 出 ${r.outputPerMTok}
                        </div>
                      </div>
                      <button
                        type="button"
                        aria-label={`移除单价 ${r.pattern}`}
                        onClick={() => void handleRemovePricingRule(r.pattern)}
                        className="shrink-0 text-[#94A3B8] hover:text-rose-400"
                      >
                        <Trash2 className="h-3.5 w-3.5" />
                      </button>
                    </div>
                  ))}
                </div>
              )}
            </fieldset>
          </CollapsibleGroup>
        </div>
      )}
    </section>
  );
}

function SettingGroup({
  title,
  action,
  children,
}: {
  title: string;
  action?: React.ReactNode;
  children: React.ReactNode;
}) {
  return (
    <div className="sx-glass-panel rounded-xl p-3">
      <div className="mb-2.5 flex items-center justify-between gap-2">
        <h2 className="text-[13.5px] font-semibold tracking-[-0.01em] text-[#F8FAFC]">{title}</h2>
        {action}
      </div>
      <div className="space-y-2.5">{children}</div>
    </div>
  );
}

function CollapsibleGroup({
  title,
  summary,
  open,
  onToggle,
  extraAction,
  children,
}: {
  title: string;
  summary?: string;
  open: boolean;
  onToggle: () => void;
  extraAction?: React.ReactNode;
  children: React.ReactNode;
}) {
  return (
    <div className="sx-glass-panel rounded-xl p-3">
      <div className="flex items-center justify-between gap-2">
        <button
          type="button"
          onClick={onToggle}
          aria-expanded={open}
          className="flex min-w-0 flex-1 items-center justify-between gap-2 text-left"
        >
          <span className="inline-flex min-w-0 items-center gap-1 text-[13px] font-semibold text-[#F8FAFC]">
            {open ? (
              <ChevronDown className="h-3.5 w-3.5 shrink-0 text-[#94A3B8]" />
            ) : (
              <ChevronRight className="h-3.5 w-3.5 shrink-0 text-[#94A3B8]" />
            )}
            <span className="truncate">{title}</span>
          </span>
          {summary && (
            <span className="shrink-0 text-[11px] font-normal text-[#94A3B8]">{summary}</span>
          )}
        </button>
        {extraAction}
      </div>
      {open && <div className="mt-2.5 space-y-2 border-t border-white/[0.08] pt-2.5">{children}</div>}
    </div>
  );
}

function ToggleRow({
  disabled,
  label,
  checked,
  onChange,
}: {
  label: string;
  disabled?: boolean;
  checked: boolean;
  onChange: (next: boolean) => void;
}) {
  return (
    <label className="flex cursor-pointer items-center justify-between gap-2">
      <span className="text-[12.5px] text-[#E2E8F0]">{label}</span>
      <button
        type="button"
        role="switch"
        disabled={disabled}
        aria-checked={checked}
        onClick={() => onChange(!checked)}
        className={`relative h-[20px] w-9 rounded-full border transition-colors duration-150 ${
          checked
            ? 'border-sky-400/50 bg-sky-500/80'
            : 'border-white/[0.14] bg-white/[0.15]'
        }`}
      >
        <span
          className={`absolute top-0.5 h-3.5 w-3.5 rounded-full bg-white transition-transform duration-150 ${
            checked ? 'translate-x-[16px]' : 'translate-x-0.5'
          }`}
        />
      </button>
    </label>
  );
}
