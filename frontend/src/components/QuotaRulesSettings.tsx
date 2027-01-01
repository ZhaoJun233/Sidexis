import { useState } from 'react';
import { useQuotaRefresh } from '../utils/quota';
import {
  ChevronDown,
  ChevronRight,
  Coins,
  Gauge,
  Globe,
  KeyRound,
  Plus,
  Server,
  ShieldAlert,
  Trash2,
  Wallet,
  X,
} from 'lucide-react';
import type {
  AgentSourceConfig,
  ConfigPatch,
  QuotaItemView,
  QuotaRuleKind,
  QuotaRulePatch,
  QuotaRuleSummary,
} from '../types/sidexis';

export interface QuotaRulesSettingsProps {
  quotaRules: QuotaRuleSummary[];
  agents: AgentSourceConfig[];
  privacyMode: boolean;
  quotaAutoPollEnabled?: boolean;
  quotaPollIntervalSec?: number;
  snapshotVersion?: number | QuotaItemView[];
  onRefreshQuotas?: () => void | Promise<string | void>;
  onApplyPatch: (patch: ConfigPatch, okMsg: string) => Promise<void>;
  onError: (msg: string) => void;
}

const intervals = [900, 1800, 3600];
const forbiddenEnv = new Set(['OPENAI_API_KEY', 'ANTHROPIC_API_KEY', 'ANTHROPIC_AUTH_TOKEN', 'GEMINI_API_KEY',
  'GOOGLE_API_KEY', 'CODEX_API_KEY', 'GITHUB_TOKEN', 'GH_TOKEN']);

function validateExternal(endpoint: string, env: string) {
  // URL 会将 127.1 等简写规范化，回环例外仅匹配原始主机。
  const authority = /^https?:\/\/([^/?#]+)/i.exec(endpoint)?.[1];
  if (!authority || /[\s\\]/.test(endpoint) || !URL.canParse(endpoint)) return '请填写有效的 HTTPS 查询地址';
  if (authority.includes('@') || endpoint.includes('#')) return '查询地址不能包含用户信息或片段';
  if (endpoint.includes('?')) return '查询地址不能包含查询参数，请通过单独的凭据字段认证';
  if (/^http:/i.test(endpoint) && !/^(127\.0\.0\.1|localhost|\[::1\])(:\d+)?$/i.test(authority)) {
    return '远端必须使用 HTTPS，仅 127.0.0.1、::1 和 localhost 允许 HTTP';
  }
  if (env) {
    const name = /^\$\{(.+)\}$/.exec(env)?.[1] ?? env;
    if (!/^[A-Za-z_][A-Za-z0-9_]*$/.test(name)) return '环境变量名格式无效，请使用 MY_TOKEN 或 ${MY_TOKEN}';
    if (forbiddenEnv.has(name.toUpperCase())) return '禁止使用官方或高危环境变量，请设置独立的只读凭据';
  }
}

const OPENROUTER_DEFAULT_ENDPOINT = 'https://openrouter.ai/api/v1/key';
const BUDGET_USD_PRESETS = ['10', '20', '50', '100'] as const;

const SCENARIO_CARDS: {
  kind: QuotaRuleKind;
  title: string;
  desc: string;
  icon: typeof Wallet;
}[] = [
  {
    kind: 'new_api',
    title: 'New API 余额',
    desc: '自动 50万=$1 换算',
    icon: Server,
  },
  {
    kind: 'openrouter',
    title: 'OpenRouter 余额',
    desc: '自动填官方查询地址',
    icon: Coins,
  },
  {
    kind: 'local_budget',
    title: '本地日/月预算',
    desc: '按日志费用或 Token',
    icon: Wallet,
  },
  {
    kind: 'custom_http',
    title: '自定义 GET 接口',
    desc: '自定义 JSON 路径',
    icon: Globe,
  },
];

const fieldCls =
  'min-w-0 w-full rounded-md border border-white/[0.14] bg-[var(--sx-code-bg)] px-2.5 py-1.5 text-[12px] text-[#F8FAFC] placeholder-[#94A3B8] outline-none focus:border-sky-400/60';

function kindLabel(kind: string): string {
  switch (kind) {
    case 'new_api':
      return 'New API';
    case 'openrouter':
      return 'OpenRouter';
    case 'custom_http':
      return '自定义 GET';
    case 'local_budget':
    default:
      return '本地预算';
  }
}

function toQuotaPatches(list: QuotaRuleSummary[]): QuotaRulePatch[] {
  return list.map((r) => ({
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
}

// 第三方 API 余额与本地预算配置：以场景预设卡片替代超长平铺表单，低频项收纳于折叠高级区
export function QuotaRulesSettings({
  quotaRules,
  agents,
  privacyMode,
  quotaAutoPollEnabled = false,
  quotaPollIntervalSec = 900,
  snapshotVersion,
  onRefreshQuotas,
  onApplyPatch,
  onError,
}: QuotaRulesSettingsProps) {
  const refresh = useQuotaRefresh(snapshotVersion, privacyMode, onRefreshQuotas);
  const interval = quotaPollIntervalSec >= 30 && quotaPollIntervalSec <= 86400 ? quotaPollIntervalSec : 900;
  const [selectedKind, setSelectedKind] = useState<QuotaRuleKind | null>(null);
  const [advancedOpen, setAdvancedOpen] = useState(false);

  const [quotaName, setQuotaName] = useState('');
  const [quotaScope, setQuotaScope] = useState('global');
  const [quotaEndpoint, setQuotaEndpoint] = useState('');
  const [quotaAuthHeader, setQuotaAuthHeader] = useState('Authorization');
  const [quotaSecretMode, setQuotaSecretMode] = useState<'dpapi' | 'env'>('dpapi');
  const [quotaSecretInput, setQuotaSecretInput] = useState('');
  const [quotaUsedPath, setQuotaUsedPath] = useState('data.used');
  const [quotaLimitPath, setQuotaLimitPath] = useState('data.limit');
  const [quotaRemainingPath, setQuotaRemainingPath] = useState('');
  const [quotaResetPath, setQuotaResetPath] = useState('data.reset_at');
  const [budgetPeriod, setBudgetPeriod] = useState<'daily' | 'monthly'>('daily');
  const [budgetMetric, setBudgetMetric] = useState<'cost_usd' | 'tokens'>('cost_usd');
  const [budgetLimit, setBudgetLimit] = useState('20');
  const [quotaWarnPct, setQuotaWarnPct] = useState('80');
  const [quotaRedPct, setQuotaRedPct] = useState('95');

  const selectScenario = (kind: QuotaRuleKind) => {
    if (privacyMode) {
      return;
    }
    setSelectedKind(kind);
    setAdvancedOpen(false);
    setQuotaName('');
    setQuotaScope('global');
    setQuotaAuthHeader('Authorization');
    setQuotaSecretMode('dpapi');
    setQuotaSecretInput('');
    setQuotaWarnPct('80');
    setQuotaRedPct('95');
    if (kind === 'openrouter') {
      setQuotaEndpoint(OPENROUTER_DEFAULT_ENDPOINT);
    } else {
      setQuotaEndpoint('');
    }
    if (kind === 'custom_http') {
      setQuotaUsedPath('data.used');
      setQuotaLimitPath('data.limit');
      setQuotaRemainingPath('');
      setQuotaResetPath('data.reset_at');
    }
  };

  const handleAddRule = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!selectedKind || privacyMode) {
      return;
    }

    const warn = Number(quotaWarnPct) / 100;
    const red = Number(quotaRedPct) / 100;
    if (!Number.isFinite(warn) || !Number.isFinite(red) || warn <= 0.05 || red <= warn || red > 1) {
      onError('额度预警阈值无效：需满足 5% < 预警 < 红线 ≤ 100%');
      return;
    }

    const isHTTP = selectedKind !== 'local_budget';
    const endpoint =
      quotaEndpoint.trim() ||
      (selectedKind === 'openrouter' ? OPENROUTER_DEFAULT_ENDPOINT : '');
    if (isHTTP && !endpoint) {
      onError('请填写只读 HTTP GET 查询地址（远端需使用 HTTPS，本地支持 127.0.0.1）');
      return;
    }
    const limitVal = Number(budgetLimit);
    if (!isHTTP && (!Number.isFinite(limitVal) || limitVal <= 0)) {
      onError('本地预算上限必须大于 0');
      return;
    }

    const defaultLabel =
      selectedKind === 'new_api'
        ? 'New-API 余额'
        : selectedKind === 'openrouter'
          ? 'OpenRouter 余额'
          : selectedKind === 'custom_http'
            ? '自定义 GET 余额'
            : budgetPeriod === 'monthly'
              ? '每月预算上限'
              : '每日预算上限';

    const secretText = quotaSecretInput.trim();
    if (isHTTP) {
      const issue = validateExternal(endpoint, quotaSecretMode === 'env' ? secretText : '');
      if (issue) return onError(issue);
      if (quotaSecretMode === 'dpapi' && /^(sk-proj-|sk-ant-|AIza|ghp_|github_pat_)/.test(secretText)) {
        return onError('禁止使用官方密钥，请设置独立的只读凭据');
      }
    }
    const newRule: QuotaRulePatch = {
      id: `quota-${Date.now()}`,
      name: quotaName.trim() || defaultLabel,
      enabled: true,
      scope: quotaScope,
      kind: selectedKind,
      endpoint: isHTTP ? endpoint : '',
      authHeader: isHTTP ? quotaAuthHeader.trim() || 'Authorization' : '',
      secretEnv: isHTTP && quotaSecretMode === 'env' ? secretText : '',
      plainSecret: isHTTP && quotaSecretMode === 'dpapi' && secretText ? secretText : undefined,
      usedPath: selectedKind === 'custom_http' ? quotaUsedPath.trim() : '',
      limitPath: selectedKind === 'custom_http' ? quotaLimitPath.trim() : '',
      remainingPath: selectedKind === 'custom_http' ? quotaRemainingPath.trim() : '',
      resetAtPath: selectedKind === 'custom_http' ? quotaResetPath.trim() : '',
      budgetPeriod: !isHTTP ? budgetPeriod : '',
      budgetMetric: !isHTTP ? budgetMetric : '',
      budgetLimit: !isHTTP ? limitVal : 0,
      warnThreshold: warn,
      redThreshold: red,
    };

    await onApplyPatch(
      { quotaRules: [...toQuotaPatches(quotaRules), newRule] },
      `已添加规则「${newRule.name}」`,
    );
    setSelectedKind(null);
    setQuotaName('');
    setQuotaEndpoint('');
    setQuotaSecretInput('');
  };

  const handleToggleRule = async (id: string, enabled: boolean) => {
    if (enabled && !privacyMode) {
      const rule = quotaRules.find(q => q.id === id);
      if (rule && rule.kind !== 'local_budget') {
        const issue = validateExternal(rule.endpoint ?? '', rule.secretEnv ?? '');
        if (issue) return onError(issue);
      }
    }
    await onApplyPatch(
      { quotaChange: { id, enabled } },
      enabled ? '已启用该额度规则' : '已暂停该额度规则',
    );
  };

  const handleRemoveRule = async (id: string) => {
    await onApplyPatch({ quotaChange: { id, remove: true } }, '已删除额度规则');
  };

  const activeCard = SCENARIO_CARDS.find((c) => c.kind === selectedKind);

  return (
    <div className="min-w-0 space-y-2.5 text-[12px]">
      <div className="space-y-1.5">
        <label className="flex items-center justify-between gap-2">外部余额自动轮询
          <input type="checkbox" role="switch" checked={quotaAutoPollEnabled} disabled={privacyMode}
            onChange={e => void onApplyPatch({ quotaAutoPollEnabled: e.target.checked }, '自动轮询设置已更新')} />
        </label>
        <p className="text-[11px] text-slate-300">升级后默认关闭，本地预算保持独立核算。</p>
        <div className="flex flex-wrap items-center gap-2">
          <select aria-label="轮询间隔" className={`${fieldCls} flex-1`} disabled={privacyMode} value={interval}
            onChange={e => void onApplyPatch({ quotaPollIntervalSec: Number(e.target.value) }, '轮询间隔已更新')}>
            {!intervals.includes(interval) && <option value={interval}>自定义（{interval % 60 ? `${interval} 秒` : `${interval / 60} 分钟`}）</option>}
            {intervals.map(sec => <option key={sec} value={sec}>{sec / 60} 分钟</option>)}
          </select>
          <button type="button" className="text-sky-300" disabled={refresh.loading} onClick={refresh.run}>刷新余额与预算</button>
        </div>
        {refresh.feedback && <div role="status" className="text-slate-300">{refresh.feedback}</div>}
      </div>
      {quotaRules.length > 0 && (
        <div className="space-y-1.5">
          {quotaRules.map((q) => (
            <div
              key={q.id}
              className={`rounded-lg border px-2.5 py-2 transition-colors ${
                q.enabled
                  ? 'border-white/[0.11] bg-black/30'
                  : 'border-white/[0.06] bg-black/15 opacity-75'
              }`}
            >
              <div className="flex items-center justify-between gap-1.5">
                <div className="flex min-w-0 items-center gap-1.5">
                  <Gauge className="h-3.5 w-3.5 shrink-0 text-sky-300" />
                  <span className="truncate font-medium text-[#F8FAFC]">{q.name}</span>
                  <span className="shrink-0 rounded bg-white/[0.09] px-1.5 py-0.5 text-[10.5px] leading-none text-[#CBD5E1]">
                    {kindLabel(q.kind)}
                  </span>
                </div>
                <div className="flex shrink-0 items-center gap-1.5">
                  <button
                    type="button"
                    role="switch"
                    aria-label={`启停额度 ${q.name}`}
                    aria-checked={q.enabled}
                    onClick={() => void handleToggleRule(q.id, !q.enabled)}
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
                    onClick={() => void handleRemoveRule(q.id)}
                    className="rounded p-1 text-[#94A3B8] hover:bg-rose-500/20 hover:text-rose-300"
                  >
                    <Trash2 className="h-3.5 w-3.5" />
                  </button>
                </div>
              </div>

              <div className="mt-1 flex flex-wrap items-center gap-x-2 gap-y-0.5 text-[11px] text-[#94A3B8]">
                <span>{q.scope === 'global' ? '全局' : q.scope}</span>
                {!privacyMode && q.repairReason && <span role="alert">已暂停，需修复：{q.repairReason}</span>}
                {q.kind === 'local_budget' && q.budgetLimit ? (
                  <span className="tabular-nums font-data text-[#CBD5E1]">
                    {q.budgetPeriod === 'monthly' ? '按月' : '按日'}{' '}
                    {q.budgetMetric === 'tokens'
                      ? `${q.budgetLimit.toLocaleString()} Token`
                      : `$${q.budgetLimit}`}
                  </span>
                ) : null}
                {!privacyMode && q.secretEnv ? (
                  <span className="inline-flex min-w-0 items-center gap-0.5 text-emerald-300 [overflow-wrap:anywhere]">
                    <KeyRound className="h-3 w-3" />
                    {q.secretEnv}
                  </span>
                ) : !privacyMode && q.hasSecret ? (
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

      {privacyMode ? (
        <div
          data-testid="quota-privacy-notice"
          className="flex items-start gap-1.5 rounded-lg border border-amber-400/30 bg-amber-500/[0.10] px-2.5 py-2 text-[11.5px] text-amber-200"
        >
          <ShieldAlert className="mt-0.5 h-3.5 w-3.5 shrink-0" />
          <span>隐私模式下仅可启停或删除已有规则，禁止新增余额规则</span>
        </div>
      ) : (
        <div className="space-y-2">
          {/* 场景预设快捷卡片（2×2 网格，选中后只显示对应场景必需字段） */}
          <div className="grid grid-cols-2 gap-1.5" role="group" aria-label="余额与预算场景预设">
            {SCENARIO_CARDS.map((card) => {
              const Icon = card.icon;
              const active = selectedKind === card.kind;
              return (
                <button
                  key={card.kind}
                  type="button"
                  aria-pressed={active}
                  onClick={() => (active ? setSelectedKind(null) : selectScenario(card.kind))}
                  className={`flex flex-col items-start gap-0.5 rounded-lg border px-2.5 py-2 text-left !whitespace-normal transition-colors ${
                    active
                      ? 'border-sky-400/50 bg-sky-500/[0.18] text-[#F8FAFC]'
                      : 'border-white/[0.10] bg-black/25 text-[#E2E8F0] hover:border-white/[0.18] hover:bg-white/[0.06]'
                  }`}
                >
                  <span className="inline-flex items-center gap-1 text-[12px] font-medium">
                    <Icon className="h-3.5 w-3.5 shrink-0 text-sky-300" />
                    {card.title}
                  </span>
                  <span className="text-[11px] leading-snug text-[#94A3B8]">{card.desc}</span>
                </button>
              );
            })}
          </div>

          {/* 选中场景后的精简表单 */}
          {selectedKind && activeCard && (
            <form
              data-testid={`quota-preset-form-${selectedKind}`}
              onSubmit={(e) => void handleAddRule(e)}
              className="sx-reveal space-y-2 rounded-lg border border-white/[0.12] bg-black/25 p-2.5"
            >
              <div className="flex items-center justify-between gap-1.5">
                <strong className="text-[12.5px] text-[#F8FAFC]">{activeCard.title}</strong>
                <button
                  type="button"
                  aria-label="取消添加规则"
                  onClick={() => setSelectedKind(null)}
                  className="rounded p-1 text-[#94A3B8] hover:bg-white/[0.10] hover:text-[#F8FAFC]"
                >
                  <X size={13} />
                </button>
              </div>

              {selectedKind === 'local_budget' ? (
                <div className="space-y-2">
                  <div role="group" aria-label="预算周期" className="sx-segments sx-segments-grid-2 text-[11.5px]">
                    <button
                      type="button"
                      aria-pressed={budgetPeriod === 'daily'}
                      onClick={() => setBudgetPeriod('daily')}
                    >
                      每日预算
                    </button>
                    <button
                      type="button"
                      aria-pressed={budgetPeriod === 'monthly'}
                      onClick={() => setBudgetPeriod('monthly')}
                    >
                      每月预算
                    </button>
                  </div>

                  <div className="flex items-center gap-1.5">
                    <select
                      aria-label="预算指标"
                      value={budgetMetric}
                      onChange={(e) => {
                        const next = e.target.value as 'cost_usd' | 'tokens';
                        setBudgetMetric(next);
                        setBudgetLimit(next === 'tokens' ? '1000000' : '20');
                      }}
                      className="w-24 shrink-0 rounded-md border border-white/[0.14] bg-[var(--sx-code-bg)] px-2 py-1.5 text-[12px] text-[#F8FAFC]"
                    >
                      <option value="cost_usd">费用(USD)</option>
                      <option value="tokens">Token 量</option>
                    </select>
                    <input
                      type="number"
                      min="0"
                      step="any"
                      aria-label="预算上限"
                      value={budgetLimit}
                      onChange={(e) => setBudgetLimit(e.target.value)}
                      placeholder={budgetMetric === 'tokens' ? '1000000' : '20'}
                      className={`${fieldCls} tabular-nums font-data flex-1`}
                    />
                  </div>

                  {budgetMetric === 'cost_usd' && (
                    <div className="flex flex-wrap items-center gap-1 text-[11px] text-[#94A3B8]">
                      <span>常用上限：</span>
                      {BUDGET_USD_PRESETS.map((v) => (
                        <button
                          key={v}
                          type="button"
                          aria-pressed={budgetLimit === v}
                          onClick={() => setBudgetLimit(v)}
                          className="rounded border border-white/[0.12] bg-white/[0.05] px-1.5 py-0.5 text-[11px] text-[#CBD5E1] hover:bg-white/[0.12]"
                        >
                          ${v}
                        </button>
                      ))}
                    </div>
                  )}
                </div>
              ) : (
                <div className="space-y-2">
                  {selectedKind !== 'openrouter' && (
                    <input
                      type="text"
                      aria-label="只读额度查询地址"
                      value={quotaEndpoint}
                      onChange={(e) => setQuotaEndpoint(e.target.value)}
                      placeholder={
                        selectedKind === 'new_api'
                          ? 'https://中转站域名/api/user/self'
                          : 'https://api.example.com/quota 或 http://127.0.0.1:...'
                      }
                      className={`${fieldCls} font-data`}
                    />
                  )}

                  <div className="flex items-center gap-1.5">
                    <select
                      aria-label="凭据保存方式"
                      value={quotaSecretMode}
                      onChange={(e) => {
                        setQuotaSecretMode(e.target.value as 'dpapi' | 'env');
                        setQuotaSecretInput('');
                      }}
                      className="shrink-0 rounded-md border border-white/[0.14] bg-[var(--sx-code-bg)] px-2 py-1.5 text-[11.5px] text-[#F8FAFC]"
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
                          ? selectedKind === 'openrouter'
                            ? '输入只读 API Key'
                            : '输入只读 Token'
                          : selectedKind === 'openrouter'
                            ? '${OPENROUTER_API_KEY}'
                            : '${MY_RELAY_TOKEN}'
                      }
                      autoComplete="new-password"
                      className={`${fieldCls} font-data flex-1`}
                    />
                  </div>

                  {selectedKind === 'custom_http' && (
                    <div className="space-y-1">
                      <div className="text-[11px] text-[#94A3B8]">
                        JSON 路径映射（已用 / 总额 / 剩余任填两项即可自动推算）
                      </div>
                      <div className="grid grid-cols-2 gap-1.5">
                        <input
                          type="text"
                          aria-label="已用路径"
                          value={quotaUsedPath}
                          onChange={(e) => setQuotaUsedPath(e.target.value)}
                          placeholder="已用 data.used"
                          className={`${fieldCls} font-data text-[11.5px]`}
                        />
                        <input
                          type="text"
                          aria-label="总额路径"
                          value={quotaLimitPath}
                          onChange={(e) => setQuotaLimitPath(e.target.value)}
                          placeholder="总额 data.limit"
                          className={`${fieldCls} font-data text-[11.5px]`}
                        />
                        <input
                          type="text"
                          aria-label="剩余路径"
                          value={quotaRemainingPath}
                          onChange={(e) => setQuotaRemainingPath(e.target.value)}
                          placeholder="剩余（可选）"
                          className={`${fieldCls} font-data text-[11.5px]`}
                        />
                        <input
                          type="text"
                          aria-label="重置路径"
                          value={quotaResetPath}
                          onChange={(e) => setQuotaResetPath(e.target.value)}
                          placeholder="重置 data.reset_at"
                          className={`${fieldCls} font-data text-[11.5px]`}
                        />
                      </div>
                    </div>
                  )}

                  <p className="text-[11px] leading-relaxed text-[#94A3B8]">
                    {selectedKind === 'openrouter'
                      ? '已自动预填官方查询地址 openrouter.ai/api/v1/key；仅用于第三方余额查询，请勿填入官方订阅密钥。'
                      : selectedKind === 'new_api'
                        ? '内置 500,000 = $1 自动换算并兼容 data.used/limit；请勿填入官方订阅密钥。'
                        : '仅发起只读 HTTP GET 请求，携带凭据时远端强制 HTTPS。'}
                  </p>
                </div>
              )}

              {/* 折叠高级选项：名称、归属范围、Auth Header、OpenRouter 自定义端点、预警与红线 */}
              <div className="rounded-md border border-white/[0.08] bg-black/20">
                <button
                  type="button"
                  aria-expanded={advancedOpen}
                  onClick={() => setAdvancedOpen((v) => !v)}
                  className="flex w-full items-center justify-between px-2 py-1.5 text-[11.5px] text-[#CBD5E1] hover:text-[#F8FAFC]"
                >
                  <span className="inline-flex items-center gap-1">
                    {advancedOpen ? <ChevronDown size={13} /> : <ChevronRight size={13} />}
                    更多规则设置
                  </span>
                  <span className="text-[11px] text-[#94A3B8]">名称 / 范围 / 阈值</span>
                </button>

                {advancedOpen && (
                  <div className="space-y-2 border-t border-white/[0.06] p-2">
                    <input
                      type="text"
                      aria-label="额度规则名称"
                      value={quotaName}
                      onChange={(e) => setQuotaName(e.target.value)}
                      placeholder="规则名称（留空自动生成）"
                      className={fieldCls}
                    />

                    <select
                      aria-label="额度归属范围"
                      value={quotaScope}
                      onChange={(e) => setQuotaScope(e.target.value)}
                      className={fieldCls}
                    >
                      <option value="global">全局（全部工具）</option>
                      {agents.map((ag) => (
                        <option key={ag.id} value={ag.id}>
                          仅 {ag.name}
                        </option>
                      ))}
                    </select>

                    {selectedKind === 'openrouter' && (
                      <input
                        type="text"
                        aria-label="只读额度查询地址"
                        value={quotaEndpoint}
                        onChange={(e) => setQuotaEndpoint(e.target.value)}
                        placeholder={OPENROUTER_DEFAULT_ENDPOINT}
                        className={`${fieldCls} font-data`}
                      />
                    )}

                    {selectedKind !== 'local_budget' && (
                      <input
                        type="text"
                        aria-label="认证请求头"
                        value={quotaAuthHeader}
                        onChange={(e) => setQuotaAuthHeader(e.target.value)}
                        placeholder="Header（默认 Authorization）"
                        className={`${fieldCls} font-data`}
                      />
                    )}

                    <div className="flex items-center gap-2 text-[11.5px] text-[#CBD5E1]">
                      <label className="flex flex-1 items-center gap-1">
                        <span>预警%</span>
                        <input
                          type="number"
                          aria-label="额度预警百分比"
                          value={quotaWarnPct}
                          onChange={(e) => setQuotaWarnPct(e.target.value)}
                          className={`${fieldCls} tabular-nums font-data`}
                        />
                      </label>
                      <label className="flex flex-1 items-center gap-1">
                        <span>红线%</span>
                        <input
                          type="number"
                          aria-label="额度红线百分比"
                          value={quotaRedPct}
                          onChange={(e) => setQuotaRedPct(e.target.value)}
                          className={`${fieldCls} tabular-nums font-data`}
                        />
                      </label>
                    </div>
                  </div>
                )}
              </div>

              <button
                type="submit"
                className="inline-flex w-full items-center justify-center gap-1 rounded-md border border-sky-400/45 bg-sky-500/[0.22] px-2.5 py-1.5 text-[12px] font-medium text-sky-100 transition-colors hover:bg-sky-500/32"
              >
                <Plus className="h-3.5 w-3.5" />
                添加规则
              </button>
            </form>
          )}
        </div>
      )}
    </div>
  );
}
