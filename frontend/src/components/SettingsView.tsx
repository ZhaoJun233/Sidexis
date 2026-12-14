import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import {
  ArrowLeft,
  Bot,
  ChevronDown,
  ChevronRight,
  Coins,
  Eye,
  Gauge,
  KeyRound,
  Link2,
  Plus,
  RefreshCw,
  RotateCcw,
  Radar,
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
  DockEdge,
  ModelPricingRule,
  QuotaRuleKind,
  QuotaRulePatch,
  QuotaRuleSummary,
  WebDAVSyncPatch,
  WebDAVSyncResult,
} from '../types/sidexis';
import { agentTypes } from '../types/sidexis';
import { RulesDetailCard } from './RulesBadge';
import { SubscriptionSettings } from './SubscriptionSettings';
import { WebDAVSyncSettings } from './WebDAVSyncSettings';
import { formatTime } from '../utils/format';

interface SettingsViewProps {
  mockActive?: boolean;
  config: ConfigSummary;
  rules?: AgentRulesView | null;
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

// 320px 面板内毛玻璃设置视图：支持本机自动发现与多 Agent 管理、已隐藏会话恢复、阈值、外观与快捷键
export function SettingsView(props: SettingsViewProps) {
  return <SettingsSession key={String(props.config.privacyMode)} {...props} />;
}

function SettingsSession({
  mockActive,
  config,
  rules,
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
  onPullWebDAVSync,
  onClose,
}: SettingsViewProps) {
  const [warnPct, setWarnPct] = useState(String(Math.round(config.warnThreshold * 100)));
  const [redPct, setRedPct] = useState(String(Math.round(config.redThreshold * 100)));
  const [hotkey, setHotkey] = useState(config.hotkey);
  const [newModelKey, setNewModelKey] = useState('');
  const [newModelWindow, setNewModelWindow] = useState('200000');

  // 本机自动发现与手动添加折叠状态
  const [discovered, setDiscovered] = useState<DiscoveredAgentView[]>([]);
  const [scanning, setScanning] = useState(false);
  const [selectedCandidates, setSelectedCandidates] = useState<string[]>([]);
  const [unsupportedOpen, setUnsupportedOpen] = useState(false);
  const [manualAddOpen, setManualAddOpen] = useState(false);
  const [hiddenOpen, setHiddenOpen] = useState(false);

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

  // 订阅额度 / 本地预算规则表单状态
  const [quotaName, setQuotaName] = useState('');
  const [quotaKind, setQuotaKind] = useState<QuotaRuleKind>('local_budget');
  const [quotaScope, setQuotaScope] = useState('global');
  const [quotaEndpoint, setQuotaEndpoint] = useState('');
  const [quotaAuthHeader, setQuotaAuthHeader] = useState('Authorization');
  const [quotaSecretMode, setQuotaSecretMode] = useState<'dpapi' | 'env'>('dpapi');
  const [quotaSecretInput, setQuotaSecretInput] = useState('');
  const [quotaUsedPath, setQuotaUsedPath] = useState('data.used');
  const [quotaLimitPath, setQuotaLimitPath] = useState('data.limit');
  const [quotaResetPath, setQuotaResetPath] = useState('data.reset_at');
  const [budgetPeriod, setBudgetPeriod] = useState<'daily' | 'monthly'>('daily');
  const [budgetMetric, setBudgetMetric] = useState<'cost_usd' | 'tokens'>('cost_usd');
  const [budgetLimit, setBudgetLimit] = useState('20');
  const [quotaWarnPct, setQuotaWarnPct] = useState('80');
  const [quotaRedPct, setQuotaRedPct] = useState('95');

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
    return () => { scanVersion.current++; };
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
  const unsupportedDiscovered = useMemo(
    () => discovered.filter((it) => it.status === 'unsupported'),
    [discovered],
  );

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
    await applyPatch({ agents: [...agents, nextItem] }, `已添加 Agent「${name}」`);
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
    flashSaved(enabled ? '已启用该 Agent 监听' : '已暂停该 Agent 监听');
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
    flashSaved(`已接入 ${ids.length} 个本机 Agent`);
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
    if (
      [inVal, cwVal, crVal, outVal].some((n) => !Number.isFinite(n) || n < 0)
    ) {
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

  const toQuotaPatches = (list: QuotaRuleSummary[]): QuotaRulePatch[] =>
    list.map((r) => ({
      id: r.id,
      name: r.name,
      enabled: r.enabled,
      scope: r.scope,
      kind: r.kind,
      endpoint: r.endpoint,
      authHeader: r.authHeader,
      secretEnv: r.secretEnv,
      usedPath: r.usedPath,
      limitPath: r.limitPath,
      remainingPath: r.remainingPath,
      resetAtPath: r.resetAtPath,
      budgetPeriod: r.budgetPeriod,
      budgetMetric: r.budgetMetric,
      budgetLimit: r.budgetLimit,
      warnThreshold: r.warnThreshold,
      redThreshold: r.redThreshold,
    }));

  const handleAddQuotaRule = async () => {
    const warn = Number(quotaWarnPct) / 100;
    const red = Number(quotaRedPct) / 100;
    if (!Number.isFinite(warn) || !Number.isFinite(red) || warn <= 0.05 || red <= warn || red > 1) {
      setErrorMsg('额度预警阈值无效：需满足 5% < 预警 < 红线 ≤ 100%');
      return;
    }
    const isHTTP = quotaKind !== 'local_budget';
    const endpoint =
      quotaEndpoint.trim() ||
      (quotaKind === 'openrouter' ? 'https://openrouter.ai/api/v1/key' : '');
    if (isHTTP && !endpoint) {
      setErrorMsg('请填写只读 HTTP GET 查询地址（支持 http://127.0.0.1 与 https://）');
      return;
    }
    const limitVal = Number(budgetLimit);
    if (!isHTTP && (!Number.isFinite(limitVal) || limitVal <= 0)) {
      setErrorMsg('本地预算上限必须大于 0');
      return;
    }

    const defaultLabel =
      quotaKind === 'new_api'
        ? 'New-API 额度'
        : quotaKind === 'openrouter'
          ? 'OpenRouter 额度'
          : quotaKind === 'custom_http'
            ? '自定义 HTTP 额度'
            : budgetPeriod === 'monthly'
              ? '月度预算上限'
              : '每日预算上限';

    const secretText = quotaSecretInput.trim();
    const newRule: QuotaRulePatch = {
      id: `quota-${Date.now()}`,
      name: quotaName.trim() || defaultLabel,
      enabled: true,
      scope: quotaScope,
      kind: quotaKind,
      endpoint: isHTTP ? endpoint : '',
      authHeader: isHTTP ? quotaAuthHeader.trim() || 'Authorization' : '',
      secretEnv: isHTTP && quotaSecretMode === 'env' ? secretText : '',
      plainSecret: isHTTP && quotaSecretMode === 'dpapi' && secretText ? secretText : undefined,
      usedPath: quotaKind === 'custom_http' ? quotaUsedPath.trim() : '',
      limitPath: quotaKind === 'custom_http' ? quotaLimitPath.trim() : '',
      resetAtPath: quotaKind === 'custom_http' ? quotaResetPath.trim() : '',
      budgetPeriod: !isHTTP ? budgetPeriod : '',
      budgetMetric: !isHTTP ? budgetMetric : '',
      budgetLimit: !isHTTP ? limitVal : 0,
      warnThreshold: warn,
      redThreshold: red,
    };

    await applyPatch(
      { quotaRules: [...toQuotaPatches(quotaRules), newRule] },
      `已添加额度规则「${newRule.name}」`,
    );
    setQuotaName('');
    setQuotaEndpoint('');
    setQuotaSecretInput('');
  };

  const handleToggleQuotaRule = async (id: string, enabled: boolean) => {
    await applyPatch({ quotaChange: { id, enabled } }, enabled ? '已启用该额度规则' : '已暂停该额度规则');
  };

  const handleRemoveQuotaRule = async (id: string) => {
    await applyPatch({ quotaChange: { id, remove: true } }, '已删除额度规则');
  };

  const overrides = Object.entries(config.modelWindowOverrides || {});

  return (
    <section
      aria-label="面板设置"
      className="sx-settings sx-reveal min-h-0 flex-1 overflow-y-auto px-3 pb-3 text-[13px]"
    >
      <div className="sx-settings-head sticky top-0 z-10 flex items-center justify-between">
        <button
          type="button"
          onClick={onClose}
          className="inline-flex items-center gap-1.5 rounded-md px-2 py-1 text-[13px] font-medium text-[#CBD5E1] transition-colors hover:bg-white/[0.09] hover:text-[#F8FAFC]"
        >
          <ArrowLeft className="h-4 w-4" />
          返回观测面板
        </button>
        <span className="text-[13px] font-semibold tracking-[-0.01em] text-[#F8FAFC]">
          偏好设置
        </span>
      </div>

      {errorMsg && (
        <div role="alert" className="sx-reveal sticky top-[44px] z-10 mb-2.5 rounded-lg border border-rose-500/45 bg-[#422633] px-3 py-2 text-[12px] text-rose-100">
          {errorMsg}
        </div>
      )}
      {savedHint && (
        <div role="status" className="sx-reveal sticky top-[44px] z-10 mb-2.5 rounded-lg border border-emerald-400/40 bg-[#1a3836] px-3 py-2 text-[12px] text-emerald-100">
          {savedHint}
        </div>
      )}

      <div className="space-y-2.5">
        {/* 多 Agent 数据源管理：已接入列表（按 ID 启停/移除） + 本机自动发现 + 折叠手动添加 */}
        <SettingGroup title={`订阅账号（${config.subscriptions?.length || 0}）`}>
          <SubscriptionSettings config={config} update={onUpdateConfig} />
        </SettingGroup>
        <SettingGroup title={`观测 Agent 数据源（${agents.length}）`}>
          {agents.length === 0 ? (
            <div className="rounded-lg border border-dashed border-white/[0.12] px-2.5 py-3 text-center text-[12px] text-[#94A3B8]">
              尚未配置观测 Agent，请从下方自动发现导入或手动添加
            </div>
          ) : (
            <div className="space-y-2">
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
                        title="移除此 Agent"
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

          {/* 本机 Agent 自动发现（纯只读探测 + 双层物理去重 + 五态对比） */}
          <div className="mt-2.5 space-y-2 border-t border-white/[0.08] pt-2.5">
            <div className="flex items-center justify-between gap-2">
              <span className="inline-flex items-center gap-1 text-[12.5px] font-medium text-[#E2E8F0]">
                <Radar size={15} className="text-sky-300" />
                本机 Agent 自动发现
              </span>
              <button
                type="button"
                aria-label="重新扫描本机 Agent"
                onClick={() => void runDiscoveryScan()}
                className="inline-flex items-center gap-1 rounded-md border border-white/[0.12] bg-white/[0.06] px-2 py-1 text-[11.5px] text-[#E2E8F0] transition-colors hover:bg-white/[0.14]"
              >
                <RefreshCw className={`h-3 w-3 ${scanning ? 'animate-spin text-sky-300' : ''}`} />
                重新扫描
              </button>
            </div>

            {selectedCandidates.length > 0 && (
              <button
                type="button"
                onClick={() => void handleImportCandidates(selectedCandidates)}
                className="inline-flex w-full items-center justify-center gap-1.5 rounded-md border border-sky-400/45 bg-sky-500/[0.24] px-2.5 py-1.5 text-[12px] font-medium text-sky-100 transition-colors hover:bg-sky-500/35"
              >
                <Plus className="h-3.5 w-3.5" />
                导入已选（{selectedCandidates.length}）
              </button>
            )}

            {supportedDiscovered.length === 0 ? (
              <div className="rounded-lg border border-white/[0.08] bg-black/20 px-2.5 py-2.5 text-center text-[11.5px] text-[#94A3B8]">
                {scanning ? '正在只读探测本机 Agent 目录…' : '未探测到更多已支持的本机 Agent 目录'}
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
                    <p className="text-[12px] text-[#94A3B8]">未找到兼容的会话文件，或此版本只使用数据库。Sidexis 不会打开数据库。</p>
                    {unsupportedDiscovered.map((item) => (
                      <div key={item.candidateId} className="text-[11.5px] text-[#94A3B8]">
                        <div className="flex items-center justify-between gap-1">
                          <span className="font-medium text-[#CBD5E1]">{item.displayName}</span>
                          <span className="font-data rounded border border-white/10 bg-white/[0.05] px-1.5 py-0.5 text-[11px]">
                            {item.storageFormat}
                          </span>
                        </div>
                        <div className="font-data truncate text-[11.5px]">{item.detectedPath}</div>
                      </div>
                    ))}
                  </div>
                )}
              </div>
            )}
          </div>

          {/* 精简折叠的手动添加自定义路径表单 */}
          <div className="mt-2 border-t border-white/[0.08] pt-2">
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
                {config.privacyMode ? '隐私模式下不可手动添加路径' : '手动添加自定义路径'}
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
                    className="min-w-0 flex-1 rounded-md border border-white/[0.14] bg-black/40 px-2.5 py-1.5 text-[12px] text-[#F8FAFC] placeholder-[#94A3B8] outline-none focus:border-sky-400/60"
                  />
                  <select
                    aria-label="新 Agent 类型"
                    value={agentKind}
                    onChange={(e) => setAgentKind(e.target.value as AgentSourceKind)}
                    className="rounded-md border border-white/[0.14] bg-[#0F1626] px-2 py-1.5 text-[12px] text-[#F8FAFC] outline-none focus:border-sky-400/60"
                  >
                    {Object.entries(agentTypes).map(([kind, [name]]) => (
                      <option value={kind} key={kind}>{name}</option>
                    ))}
                  </select>
                </div>

                <div className="flex items-center gap-1.5">
                  <input
                    type="text"
                    aria-label="新 Agent 日志目录"
                    value={agentLogDir}
                    onChange={(e) => setAgentLogDir(e.target.value)}
                    placeholder="配置根目录（可留空）"
                    className="font-data min-w-0 flex-1 rounded-md border border-white/[0.14] bg-black/40 px-2.5 py-1.5 text-[12px] text-[#F8FAFC] placeholder-[#94A3B8] outline-none focus:border-sky-400/60"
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
                <div className="text-[12px] text-[#94A3B8]">
                  默认：{agentTypes[agentKind][1]}
                  {agentKind === 'opencode' && ' · 仅旧版 storage/message JSON'}
                  {agentKind === 'cursor' && ' · 仅 agent-transcripts，可能不含用量'}
                  {agentKind === 'copilot' && ' · 仅 events.jsonl，可能不含用量'}
                </div>
              </div>
            )}
          </div>
        </SettingGroup>

        {/* 已隐藏会话折叠恢复区（纯只读隐藏，随时单条恢复或全部恢复） */}
        <SettingGroup title={`已隐藏会话（${hiddenSessions.length}）`}>
          <div className="flex items-center justify-between gap-2">
            <button
              type="button"
              onClick={() => setHiddenOpen((v) => !v)}
              aria-expanded={hiddenOpen}
              className="inline-flex items-center gap-1 text-[12px] text-[#CBD5E1] hover:text-[#F8FAFC]"
            >
              {hiddenOpen ? (
                <ChevronDown className="h-3.5 w-3.5" />
              ) : (
                <ChevronRight className="h-3.5 w-3.5" />
              )}
              <Eye className="h-3.5 w-3.5 text-[#94A3B8]" />
              {hiddenSessions.length === 0
                ? '当前没有已隐藏会话'
                : hiddenOpen
                  ? '收起已隐藏会话'
                  : `展开查看 ${hiddenSessions.length} 个已隐藏会话`}
            </button>
            {hiddenSessions.length > 0 && (
              <button
                type="button"
                onClick={() => void handleRestoreAllHidden()}
                className="inline-flex shrink-0 items-center gap-1 rounded-md border border-sky-400/35 bg-sky-500/[0.18] px-2 py-1 text-[11.5px] font-medium text-sky-100 hover:bg-sky-500/30"
              >
                <RotateCcw className="h-3 w-3" />
                全部恢复
              </button>
            )}
          </div>

          {hiddenOpen && hiddenSessions.length > 0 && (
            <div className="space-y-1.5 border-t border-white/[0.08] pt-2">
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
        </SettingGroup>

        <SettingGroup title="外观与贴边">
          <div className="flex items-center justify-between gap-2">
            <span className="text-[12.5px]">页面主题</span>
            <div role="group" aria-label="页面主题" className="sx-segments text-[12px]">
              {(['dark', 'light'] as const).map((theme) => (
                <button key={theme} type="button" className="inline-flex items-center gap-1.5"
                  onClick={() => applyPatch({ theme }, '页面主题已切换')}
                  aria-pressed={(config.theme ?? 'dark') === theme}>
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
                  onClick={() => applyPatch({ backdropMode: opt.id }, '背景模式已切换')}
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
            <div className="flex rounded-lg border border-white/[0.11] bg-black/35 p-0.5">
              {(
                [
                  { id: 'left', label: '左侧' },
                  { id: 'right', label: '右侧' },
                ] as { id: DockEdge; label: string }[]
              ).map((opt) => (
                <button
                  key={opt.id}
                  type="button"
                  onClick={() => applyPatch({ dockEdge: opt.id }, '停靠边缘已更新')}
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

        <SettingGroup title="上下文预警阈值（%）">
          <div className="flex items-center gap-2">
            <label className="flex flex-1 items-center gap-1.5 text-[12px] text-amber-200">
              <span>黄线</span>
              <input
                type="number"
                min={10}
                max={90}
                value={warnPct}
                onChange={(e) => setWarnPct(e.target.value)}
                className="tabular-nums font-data w-14 rounded-md border border-white/[0.14] bg-black/40 px-2 py-1 text-[12.5px] text-[#F8FAFC] outline-none focus:border-sky-400/60"
              />
            </label>
            <label className="flex flex-1 items-center gap-1.5 text-[12px] text-rose-200">
              <span>红线</span>
              <input
                type="number"
                min={15}
                max={99}
                value={redPct}
                onChange={(e) => setRedPct(e.target.value)}
                className="tabular-nums font-data w-14 rounded-md border border-white/[0.14] bg-black/40 px-2 py-1 text-[12.5px] text-[#F8FAFC] outline-none focus:border-sky-400/60"
              />
            </label>
            <button
              type="button"
              onClick={handleSaveThresholds}
              className="rounded-md border border-sky-400/40 bg-sky-500/[0.20] px-3 py-1.5 text-[12px] font-medium text-sky-100 transition-colors hover:bg-sky-500/30"
            >
              应用
            </button>
          </div>
        </SettingGroup>

        <SettingGroup title="全局唤起 / 折叠快捷键">
          <div className="flex items-center gap-1.5">
            <input
              type="text"
              value={hotkey}
              onChange={(e) => setHotkey(e.target.value)}
              placeholder="Alt+Shift+S"
              className="font-data min-w-0 flex-1 rounded-md border border-white/[0.14] bg-black/40 px-2.5 py-1.5 text-[12.5px] text-[#F8FAFC] placeholder-[#94A3B8] outline-none focus:border-sky-400/60"
            />
            <button
              type="button"
              onClick={handleSaveHotkey}
              className="rounded-md border border-sky-400/40 bg-sky-500/[0.20] px-3 py-1.5 text-[12px] font-medium text-sky-100 transition-colors hover:bg-sky-500/30"
            >
              绑定
            </button>
          </div>
        </SettingGroup>

        <SettingGroup title="隐私、显示与系统集成">
          <ToggleRow
            label="隐藏费用估算"
            checked={config.hideCost}
            onChange={(val) => applyPatch({ hideCost: val }, val ? '已隐藏费用' : '已显示费用')}
          />
          <ToggleRow
            label="隐私脱敏模式（路径/密钥）"
            checked={config.privacyMode}
            onChange={(val) =>
              applyPatch({ privacyMode: val }, val ? '已开启隐私脱敏' : '已关闭隐私脱敏')
            }
          />
          <ToggleRow
            label="开机自启动（当前用户）"
            checked={config.autoStart}
            onChange={(val) =>
              applyPatch({ autoStart: val }, val ? '已启用开机自启' : '已关闭开机自启')
            }
          />
          <ToggleRow
            label="Mock 演示回放模式"
            checked={mockActive ?? config.mockMode}
            onChange={(val) =>
              applyPatch({ mockMode: val }, val ? '已启动 Mock 演示' : '已停止 Mock 演示')
            }
          />
        </SettingGroup>

        <SettingGroup title="自定义模型上下文窗口覆盖">
          {config.privacyMode && <p>隐私模式下此列表只读</p>}
          <fieldset disabled={config.privacyMode} className="min-w-0 disabled:opacity-60">
            <div className="flex items-center gap-1.5">
              <input
                type="text"
                value={newModelKey}
                onChange={(e) => setNewModelKey(e.target.value)}
                placeholder="模型关键词"
                className="min-w-0 flex-1 rounded-md border border-white/[0.14] bg-black/40 px-2.5 py-1.5 text-[12px] text-[#F8FAFC] placeholder-[#94A3B8] outline-none focus:border-sky-400/60"
              />
              <input
                type="number"
                value={newModelWindow}
                onChange={(e) => setNewModelWindow(e.target.value)}
                placeholder="200000"
                className="tabular-nums font-data w-20 rounded-md border border-white/[0.14] bg-black/40 px-2 py-1.5 text-[12px] text-[#F8FAFC] outline-none focus:border-sky-400/60"
              />
              <button
                type="button"
                aria-label="添加模型窗口覆盖"
                onClick={handleAddOverride}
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
                        onClick={() => handleRemoveOverride(k)}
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
        </SettingGroup>

        {/* 费用币种与汇率设置 */}
        <SettingGroup title="费用币种与汇率">
          <div className="flex items-center justify-between gap-2">
            <span className="inline-flex items-center gap-1.5 text-[12.5px] text-[#E2E8F0]">
              <Coins className="h-3.5 w-3.5 text-amber-300" />
              显示币种
            </span>
            <div className="flex rounded-lg border border-white/[0.11] bg-black/35 p-0.5">
              {(
                [
                  { id: 'USD', label: '$ USD' },
                  { id: 'CNY', label: '¥ CNY' },
                ] as { id: CurrencyCode; label: string }[]
              ).map((opt) => (
                <button
                  key={opt.id}
                  type="button"
                  onClick={() => applyPatch({ currency: opt.id }, `已切换币种为 ${opt.label}`)}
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

          <div className="flex items-center justify-between gap-2">
            <span className="text-[12.5px] text-[#CBD5E1]">USD → CNY 汇率</span>
            <div className="flex items-center gap-1.5">
              <input
                type="number"
                step="0.1"
                aria-label="美元人民币汇率"
                value={exchangeRateText}
                onChange={(e) => setExchangeRateText(e.target.value)}
                className="tabular-nums font-data w-16 rounded-md border border-white/[0.14] bg-black/40 px-2 py-1 text-[12.5px] text-[#F8FAFC] outline-none focus:border-sky-400/60"
              />
              <button
                type="button"
                onClick={handleSaveExchangeRate}
                className="rounded-md border border-sky-400/40 bg-sky-500/[0.20] px-2.5 py-1 text-[12px] font-medium text-sky-100 hover:bg-sky-500/30"
              >
                保存
              </button>
            </div>
          </div>
        </SettingGroup>

        {/* 自定义模型单价表（优先级高于内置表，单位 $/MTok） */}
        <SettingGroup title={`自定义模型单价表（$/MTok · ${customPricing.length}）`}>
          {config.privacyMode && <p>隐私模式下此列表只读</p>}
          <fieldset disabled={config.privacyMode} className="min-w-0 disabled:opacity-60">
            <div className="space-y-2">
              <input
                type="text"
                aria-label="单价模型匹配关键词"
                value={pricePattern}
                onChange={(e) => setPricePattern(e.target.value)}
                placeholder="模型关键词，如 gpt-6.2-astra"
                className="font-data w-full rounded-md border border-white/[0.14] bg-black/40 px-2.5 py-1.5 text-[12px] text-[#F8FAFC] placeholder-[#94A3B8] outline-none focus:border-sky-400/60"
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
                    className="tabular-nums font-data w-full rounded border border-white/[0.13] bg-black/40 px-1.5 py-1 text-[12px] text-[#F8FAFC]"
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
                    className="tabular-nums font-data w-full rounded border border-white/[0.13] bg-black/40 px-1.5 py-1 text-[12px] text-[#F8FAFC]"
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
                    className="tabular-nums font-data w-full rounded border border-white/[0.13] bg-black/40 px-1.5 py-1 text-[12px] text-[#F8FAFC]"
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
                    className="tabular-nums font-data w-full rounded border border-white/[0.13] bg-black/40 px-1.5 py-1 text-[12px] text-[#F8FAFC]"
                  />
                </label>
              </div>
              <button
                type="button"
                onClick={handleAddPricingRule}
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
                      <div className="font-data truncate font-medium text-[#F8FAFC]">{r.pattern}</div>
                      <div className="tabular-nums font-data text-[11px] text-[#94A3B8]">
                        入 ${r.inputPerMTok} · 写 ${r.cacheWritePerMTok} · 读 ${r.cacheReadPerMTok} · 出 $
                        {r.outputPerMTok}
                      </div>
                    </div>
                    <button
                      type="button"
                      aria-label={`移除单价 ${r.pattern}`}
                      onClick={() => handleRemovePricingRule(r.pattern)}
                      className="shrink-0 text-[#94A3B8] hover:text-rose-400"
                    >
                      <Trash2 className="h-3.5 w-3.5" />
                    </button>
                  </div>
                ))}
              </div>
            )}
          </fieldset>
        </SettingGroup>

        {/* 订阅额度与本地预算规则（支持多条规则、全局或指定 Agent、DPAPI 加密与环境变量引用） */}
        <SettingGroup title={`第三方余额与本地预算（${quotaRules.length}）`}>
          {quotaRules.length > 0 && (
            <div className="space-y-2">
              {quotaRules.map((q) => (
                <div
                  key={q.id}
                  className={`rounded-lg border px-2.5 py-2 text-[12px] ${
                    q.enabled
                      ? 'border-white/[0.11] bg-black/30'
                      : 'border-white/[0.06] bg-black/15'
                  }`}
                >
                  <div className="flex items-center justify-between gap-1.5">
                    <div className="flex min-w-0 items-center gap-1.5">
                      <Gauge className="h-3.5 w-3.5 shrink-0 text-sky-300" />
                      <span className="truncate font-medium text-[#F8FAFC]">{q.name}</span>
                      <span title={q.scope} className="max-w-[46%] truncate rounded bg-white/[0.09] px-1.5 py-0.5 text-[11px] leading-none text-[#CBD5E1]">
                        {q.scope === 'global' ? '全局' : q.scope}
                      </span>
                    </div>
                    <div className="flex shrink-0 items-center gap-1.5">
                      <button
                        type="button"
                        role="switch"
                        aria-label={`启停额度 ${q.name}`}
                        aria-checked={q.enabled}
                        onClick={() => handleToggleQuotaRule(q.id, !q.enabled)}
                        className={`relative h-[18px] w-8 rounded-full border transition-colors ${
                          q.enabled
                            ? 'border-sky-400/50 bg-sky-500/80'
                            : 'border-white/[0.14] bg-white/[0.15]'
                        }`}
                      >
                        <span
                          className={`absolute top-0.5 h-3 w-3 rounded-full bg-white transition-transform ${
                            q.enabled ? 'translate-x-[14px]' : 'translate-x-0.5'
                          }`}
                        />
                      </button>
                      <button
                        type="button"
                        aria-label={`删除额度 ${q.name}`}
                        onClick={() => handleRemoveQuotaRule(q.id)}
                        className="text-[#94A3B8] hover:text-rose-400"
                      >
                        <Trash2 className="h-3.5 w-3.5" />
                      </button>
                    </div>
                  </div>
                  <div className="mt-1.5 flex flex-wrap items-center gap-2 text-[11px] text-[#94A3B8]">
                    <span className="font-data">{q.kind}</span>
                    {q.secretEnv ? (
                      <span className="inline-flex items-center gap-0.5 text-emerald-300">
                        <KeyRound className="h-3 w-3" />
                        {q.secretEnv}
                      </span>
                    ) : q.hasSecret ? (
                      <span className="inline-flex items-center gap-0.5 text-emerald-300">
                        <KeyRound className="h-3 w-3" />
                        已 DPAPI 加密
                      </span>
                    ) : null}
                    <span className="tabular-nums font-data">
                      预警 {Math.round((q.warnThreshold || 0.8) * 100)}% / 红线{' '}
                      {Math.round((q.redThreshold || 0.95) * 100)}%
                    </span>
                  </div>
                </div>
              ))}
            </div>
          )}

          {config.privacyMode && <p className="mt-2">隐私模式下仅可启停或删除已有规则</p>}
          <fieldset disabled={config.privacyMode} className="min-w-0 disabled:opacity-60">
          <div className="mt-2 space-y-2 border-t border-white/[0.08] pt-2.5">
            <div className="flex items-center gap-1.5">
              <input
                type="text"
                aria-label="额度规则名称"
                value={quotaName}
                onChange={(e) => setQuotaName(e.target.value)}
                placeholder="规则名称（如 每日预算 / OpenRouter）"
                className="min-w-0 flex-1 rounded-md border border-white/[0.14] bg-black/40 px-2.5 py-1.5 text-[12px] text-[#F8FAFC] placeholder-[#94A3B8] outline-none focus:border-sky-400/60"
              />
            </div>

            <div className="grid grid-cols-2 gap-1.5">
              <select
                aria-label="额度规则模板"
                value={quotaKind}
                onChange={(e) => setQuotaKind(e.target.value as QuotaRuleKind)}
                className="rounded-md border border-white/[0.14] bg-[#0F1626] px-2 py-1.5 text-[12px] text-[#F8FAFC]"
              >
                <option value="local_budget">本地预算上限</option>
                <option value="new_api">New-API / One-API</option>
                <option value="openrouter">OpenRouter</option>
                <option value="custom_http">自定义 HTTP GET</option>
              </select>

              <select
                aria-label="额度归属范围"
                value={quotaScope}
                onChange={(e) => setQuotaScope(e.target.value)}
                className="rounded-md border border-white/[0.14] bg-[#0F1626] px-2 py-1.5 text-[12px] text-[#F8FAFC]"
              >
                <option value="global">全局（全部 Agent）</option>
                {agents.map((ag) => (
                  <option key={ag.id} value={ag.id}>
                    仅 {ag.name}
                  </option>
                ))}
              </select>
            </div>

            {quotaKind === 'local_budget' ? (
              <div className="grid grid-cols-3 gap-1.5">
                <select
                  aria-label="预算周期"
                  value={budgetPeriod}
                  onChange={(e) => setBudgetPeriod(e.target.value as 'daily' | 'monthly')}
                  className="rounded-md border border-white/[0.14] bg-[#0F1626] px-1.5 py-1.5 text-[12px] text-[#F8FAFC]"
                >
                  <option value="daily">按日</option>
                  <option value="monthly">按月</option>
                </select>
                <select
                  aria-label="预算指标"
                  value={budgetMetric}
                  onChange={(e) => setBudgetMetric(e.target.value as 'cost_usd' | 'tokens')}
                  className="rounded-md border border-white/[0.14] bg-[#0F1626] px-1.5 py-1.5 text-[12px] text-[#F8FAFC]"
                >
                  <option value="cost_usd">费用(USD)</option>
                  <option value="tokens">Token 量</option>
                </select>
                <input
                  type="number"
                  aria-label="预算上限"
                  value={budgetLimit}
                  onChange={(e) => setBudgetLimit(e.target.value)}
                  placeholder="20"
                  className="tabular-nums font-data rounded-md border border-white/[0.14] bg-black/40 px-2 py-1.5 text-[12px] text-[#F8FAFC]"
                />
              </div>
            ) : (
              <div className="space-y-2">
                <input
                  type="text"
                  aria-label="只读额度查询地址"
                  value={quotaEndpoint}
                  onChange={(e) => setQuotaEndpoint(e.target.value)}
                  placeholder={
                    quotaKind === 'openrouter'
                      ? 'https://openrouter.ai/api/v1/key'
                      : 'https://relay.example.com/api/user/self 或 http://127.0.0.1:...'
                  }
                  className="font-data w-full rounded-md border border-white/[0.14] bg-black/40 px-2.5 py-1.5 text-[12px] text-[#F8FAFC] placeholder-[#94A3B8]"
                />

                <div className="flex items-center gap-1.5">
                  <select
                    aria-label="凭据保存方式"
                    value={quotaSecretMode}
                    onChange={(e) => setQuotaSecretMode(e.target.value as 'dpapi' | 'env')}
                    className="rounded-md border border-white/[0.14] bg-[#0F1626] px-2 py-1.5 text-[11.5px] text-[#F8FAFC]"
                  >
                    <option value="dpapi">DPAPI 加密</option>
                    <option value="env">环境变量</option>
                  </select>
                  <input
                    type={quotaSecretMode === 'dpapi' ? 'password' : 'text'}
                    aria-label="只读凭据或环境变量"
                    value={quotaSecretInput}
                    onChange={(e) => setQuotaSecretInput(e.target.value)}
                    placeholder={
                      quotaSecretMode === 'dpapi'
                        ? '只读 Token（经 Windows DPAPI 加密）'
                        : '${OPENROUTER_API_KEY}'
                    }
                    className="font-data min-w-0 flex-1 rounded-md border border-white/[0.14] bg-black/40 px-2.5 py-1.5 text-[12px] text-[#F8FAFC] placeholder-[#94A3B8]"
                  />
                </div>

                {quotaKind === 'custom_http' && (
                  <div className="grid grid-cols-2 gap-1.5">
                    <input
                      type="text"
                      value={quotaAuthHeader}
                      onChange={(e) => setQuotaAuthHeader(e.target.value)}
                      placeholder="Header（Authorization）"
                      className="font-data rounded border border-white/[0.13] bg-black/40 px-2 py-1 text-[11.5px] text-[#F8FAFC] placeholder-[#94A3B8]"
                    />
                    <input
                      type="text"
                      value={quotaUsedPath}
                      onChange={(e) => setQuotaUsedPath(e.target.value)}
                      placeholder="已用路径 data.used"
                      className="font-data rounded border border-white/[0.13] bg-black/40 px-2 py-1 text-[11.5px] text-[#F8FAFC] placeholder-[#94A3B8]"
                    />
                    <input
                      type="text"
                      value={quotaLimitPath}
                      onChange={(e) => setQuotaLimitPath(e.target.value)}
                      placeholder="总额路径 data.limit"
                      className="font-data rounded border border-white/[0.13] bg-black/40 px-2 py-1 text-[11.5px] text-[#F8FAFC] placeholder-[#94A3B8]"
                    />
                    <input
                      type="text"
                      value={quotaResetPath}
                      onChange={(e) => setQuotaResetPath(e.target.value)}
                      placeholder="重置路径 data.reset_at"
                      className="font-data rounded border border-white/[0.13] bg-black/40 px-2 py-1 text-[11.5px] text-[#F8FAFC] placeholder-[#94A3B8]"
                    />
                  </div>
                )}
              </div>
            )}

            <div className="flex flex-wrap items-center gap-1.5 text-[12px] text-[#CBD5E1]">
              <span>预警%</span>
              <input
                type="number"
                value={quotaWarnPct}
                aria-label="额度预警百分比"
                onChange={(e) => setQuotaWarnPct(e.target.value)}
                className="tabular-nums font-data w-12 rounded border border-white/[0.13] bg-black/40 px-1.5 py-1 text-[12px] text-[#F8FAFC]"
              />
              <span>红线%</span>
              <input
                type="number"
                value={quotaRedPct}
                aria-label="额度红线百分比"
                onChange={(e) => setQuotaRedPct(e.target.value)}
                className="tabular-nums font-data w-12 rounded border border-white/[0.13] bg-black/40 px-1.5 py-1 text-[12px] text-[#F8FAFC]"
              />
              <button
                type="button"
                onClick={handleAddQuotaRule}
                className="inline-flex w-full items-center justify-center gap-1 rounded-md border border-sky-400/40 bg-sky-500/[0.22] px-2.5 py-1.5 text-[12px] font-medium text-sky-100 hover:bg-sky-500/32"
              >
                <Plus className="h-3.5 w-3.5" />
                添加规则
              </button>
            </div>
          </div>
          </fieldset>
        </SettingGroup>

        {/* 通用标准 WebDAV 非敏感偏好配置同步 */}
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

        {/* 本地常见 Agent 规则文件纯只读感知（不读取正文、不写盘、不调用外部命令） */}
        <SettingGroup title="本地规则文件感知（只读）">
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
        </SettingGroup>
      </div>
    </section>
  );
}

function SettingGroup({ title, children }: { title: string; children: React.ReactNode }) {
  return (
    <div className="sx-glass-panel rounded-xl p-3">
      <h2 className="mb-3 text-[14px] font-semibold tracking-[-0.01em] text-[#F8FAFC]">
        {title}
      </h2>
      <div className="space-y-2.5">{children}</div>
    </div>
  );
}

function ToggleRow({
  label,
  checked,
  onChange,
}: {
  label: string;
  checked: boolean;
  onChange: (next: boolean) => void;
}) {
  return (
    <label className="flex cursor-pointer items-center justify-between gap-2">
      <span className="text-[12.5px] text-[#E2E8F0]">{label}</span>
      <button
        type="button"
        role="switch"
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
