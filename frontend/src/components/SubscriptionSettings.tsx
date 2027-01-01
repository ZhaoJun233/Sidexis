import { useEffect, useMemo, useRef, useState } from 'react';
import {
  ChevronDown,
  ChevronRight,
  Code2,
  FileUp,
  LogIn,
  Plus,
  RefreshCw,
  ShieldAlert,
  Sparkles,
  Trash2,
  X,
} from 'lucide-react';
import type { ConfigPatch, ConfigSummary, QuotaItemView } from '../types/sidexis';
import {
  ALIAS_PRESETS,
  DEFAULT_POOL_NAME,
  REMAINING_PERCENT_PRESETS,
  RESET_PRESET_OPTIONS,
  SUBSCRIPTION_PLATFORMS,
  SUBSCRIPTION_UNIT_OPTIONS,
  buildRefreshQueue,
  expirePrefill,
  groupSubscriptionPools,
  needsConfirmation,
  unsupportedLogin,
  type Subscription,
  buildSubscriptionDocument,
  buildSubscriptionTemplate,
  createEmptyPoolDraft,
  platformDisplayLabel,
  poolDraftsFromQuotas,
  suggestAccountAlias,
  validateSubscriptionJSON,
  type PoolDraft,
  type ResetPreset,
  type SubscriptionUnit,
} from '../utils/subscription';
import { formatPercent } from '../utils/format';
import { quotaState } from '../utils/quota';

export interface SubscriptionSettingsProps {
  config: ConfigSummary;
  quotas?: QuotaItemView[];
  autoOpenImport?: boolean;
  initialRefreshAccountId?: string;
  update: (patch: ConfigPatch) => Promise<string | null>;
}

const fieldCls =
  'min-w-0 w-full rounded-md border border-white/[0.14] bg-[var(--sx-code-bg)] px-2 py-1.5 text-[12px] text-[#F8FAFC] placeholder-[#94A3B8] outline-none focus:border-sky-400/60';
const subtleBtnCls =
  'inline-flex items-center justify-center gap-1 rounded-md border border-white/[0.12] bg-white/[0.06] px-2 py-1 text-[11.5px] font-medium text-[#E2E8F0] transition-colors hover:bg-white/[0.13]';
const primaryBtnCls =
  'inline-flex items-center justify-center gap-1 rounded-md border border-sky-400/45 bg-sky-500/[0.22] px-2.5 py-1.5 text-[12px] font-medium text-sky-100 transition-colors hover:bg-sky-500/32';
const chipCls =
  'rounded border border-white/[0.12] bg-white/[0.05] px-1.5 py-0.5 text-[11px] text-[#CBD5E1] transition-colors hover:bg-white/[0.12] hover:text-[#F8FAFC]';

// 切页重建后也必须等同一个桥上的旧授权落定。
const settling = new WeakMap<object, Promise<void>>();

function PreviousValue({ draft, change }: { draft: PoolDraft; change: (patch: Partial<PoolDraft>) => void }) {
  if (draft.previous === undefined) return null;
  return <div className="flex flex-wrap items-center gap-1 text-[11px] text-slate-300">
    <span>上次：{draft.previous}{SUBSCRIPTION_UNIT_OPTIONS.find(u => u.value === draft.unit)?.label}</span>
    <button type="button" className={chipCls} onClick={() => change({ remaining: draft.previous, unknown: false })}>确认维持</button>
    <button type="button" className={chipCls} aria-pressed={!!draft.unknown && !draft.remaining}
      onClick={() => change({ remaining: '', unknown: true })}>标为未知</button>
  </div>;
}

function patchDraft(draft: PoolDraft, patch: Partial<PoolDraft>) {
  const next = { ...expirePrefill(draft), ...patch };
  if ('remaining' in patch) {
    next.prefilled = undefined;
    next.unknown = patch.unknown ?? false;
  }
  return next;
}

function summarizeAccountQuota(accountPools: QuotaItemView[]): string {
  if (accountPools.length === 0) {
    return '手动录入 · 待刷新';
  }
  const now = Date.now();
  const main = accountPools[0];
  const st = quotaState(main, now);
  const poolPrefix = accountPools.length > 1 ? `${accountPools.length} 个池 · ` : `${main.name} · `;
  const value = st.ratio !== null ? formatPercent(st.ratio) : st.valueState === 'value_only' ? main.remaining : null;
  if (value === null) return '待刷新';
  return `${poolPrefix}${st.expired ? '已过期 · 上次' : ''}剩余 ${value}`;
}

// 订阅账号设置：官方一键登录置顶 + 极简快捷录入 + JSON 粘贴/模板导入 + 行内快捷刷新余量
export function SubscriptionSettings({
  config,
  quotas = [],
  autoOpenImport = false,
  initialRefreshAccountId,
  update,
}: SubscriptionSettingsProps) {
  const subscriptions = config.subscriptions ?? [];

  // 按账号 ID 聚合当前内存中的实时额度池，供卡片摘要与行内快捷刷新自动带出既有池信息
  const poolsByAccount = useMemo(() => groupSubscriptionPools(quotas), [quotas]);
  const intent = config.privacyMode ? undefined : initialRefreshAccountId;
  // 旧快照兼容原来的手动直达，带三态的新快照只展开清单。
  const initialManualRefreshTarget = intent && subscriptions.some(s => s.id === intent && !s.linked)
    && poolsByAccount.get(intent)?.some(q => q.name !== '待刷新' && !q.valueState) ? intent : null;

  const defaultProvider = SUBSCRIPTION_PLATFORMS[0];
  const [importMode, setImportMode] = useState<'quick' | 'json' | null>(
    !config.privacyMode && autoOpenImport && !initialManualRefreshTarget ? 'quick' : null,
  );
  const [targetId, setTargetId] = useState('');
  const [provider, setProvider] = useState<string>(defaultProvider);
  const [account, setAccount] = useState<string>(() =>
    suggestAccountAlias(defaultProvider, subscriptions),
  );
  const [aliasTouched, setAliasTouched] = useState(false);
  const [poolDrafts, setPools] = useState<PoolDraft[]>([createEmptyPoolDraft(DEFAULT_POOL_NAME)]);
  const pools = poolDrafts.map(draft => expirePrefill(draft));
  const [morePoolsOpen, setMorePoolsOpen] = useState(false);
  const [customObserved, setCustomObserved] = useState('');
  const [jsonText, setJsonText] = useState('');

  // 行内快捷刷新状态（仅手动账号使用）
  const [quickRefreshId, setQuickRefreshId] = useState<string | null>(initialManualRefreshTarget);
  const [quickDrafts, setQuickPools] = useState<PoolDraft[]>(() =>
    initialManualRefreshTarget
      ? poolDraftsFromQuotas(poolsByAccount.get(initialManualRefreshTarget) ?? [])
      : [createEmptyPoolDraft(DEFAULT_POOL_NAME)],
  );

  const quickPools = quickDrafts.map(draft => expirePrefill(draft));
  const [error, setError] = useState('');
  const [statusMsg, setStatusMsg] = useState('');
  const [busy, setBusy] = useState(false);
  const [logins, setLogins] = useState<string[]>([]);
  const [pendingLogin, setPendingLogin] = useState('');

  const fileInputRef = useRef<HTMLInputElement>(null);
  const bridge = window.go?.main?.App;
  const [ready, setReady] = useState(!bridge?.SubscriptionLogins);
  const [preview, setPreview] = useState(Boolean(intent));
  const [queue, setQueue] = useState<Subscription[]>([]);
  const [cancelling, setCancelling] = useState(false);
  const queueGen = useRef(0);
  const activeLogin = useRef<Promise<void> | null>(null);
  const current = queue[0];
  const due = buildRefreshQueue(subscriptions, poolsByAccount, logins, Date.now());
  const cancelActive = async () => {
    const login = activeLogin.current;
    if (!login || !bridge) return;
    activeLogin.current = null;
    const done = Promise.allSettled([bridge.CancelSubscriptionLogin?.(), login]);
    settling.set(bridge, done.then(() => undefined));
    const [result] = await done;
    if (result.status === 'rejected') throw new Error('取消授权失败');
  };

  useEffect(() => {
    let live = true;
    if (!config.privacyMode && bridge?.SubscriptionLogins) {
      setReady(false);
      void bridge.SubscriptionLogins().then(list => { if (live) setLogins(list ?? []); }).catch(() => {
        if (live) { setLogins([]); setError('无法获取官方登录能力'); }
      }).finally(() => { if (live) setReady(true); });
    }
    if (config.privacyMode) {
      setQueue([]);
      setPreview(false);
      setPendingLogin('');
      setQuickRefreshId(null);
      setImportMode(null);
      setCancelling(false);
      setBusy(false);
      setJsonText('');
      setError('');
      setStatusMsg('');
    }
    return () => {
      live = false;
      queueGen.current++;
      void cancelActive().catch(() => console.warn('取消订阅授权失败'));
    };
  }, [bridge, config.privacyMode]);

  const flashStatus = (msg: string) => {
    setError('');
    setStatusMsg(msg);
    window.setTimeout(() => setStatusMsg(''), 2000);
  };

  const advance = () => {
    setQueue(rest => rest.slice(1));
    setQuickRefreshId(null);
    setImportMode(null);
    setJsonText('');
    setTargetId('');
  };

  const interrupt = async (skip: boolean) => {
    const gen = ++queueGen.current;
    setCancelling(true);
    setError('');
    try {
      await cancelActive();
      if (gen !== queueGen.current) return;
      advance();
      if (!skip) setQueue([]);
    } catch {
      if (gen === queueGen.current) setError('取消授权失败，请重试');
    } finally {
      if (gen === queueGen.current) { setPendingLogin(''); setCancelling(false); }
    }
  };

  const startLogin = async (platform: string, id = '') => {
    if (activeLogin.current || config.privacyMode) return;
    if (!bridge?.LoginSubscription || !logins.includes(platform)) return setError(unsupportedLogin);
    const gen = ++queueGen.current;
    setPendingLogin(platform);
    setError('');
    setStatusMsg('');
    try {
      const previous = settling.get(bridge);
      if (previous) await previous;
      if (gen !== queueGen.current) return;
      const login = bridge.LoginSubscription(platform, id);
      activeLogin.current = login;
      await login;
      if (gen !== queueGen.current) return;
      advance();
      flashStatus(id ? `已刷新「${platform}」订阅额度` : `已完成「${platform}」登录导入`);
    } catch {
      if (gen === queueGen.current) setError('官方登录未完成，请重试或跳过');
    } finally {
      if (gen === queueGen.current) { activeLogin.current = null; setPendingLogin(''); }
    }
  };

  const submitChange = async (
    change: ConfigPatch['subscriptionChange'],
    okMsg: string,
  ): Promise<boolean> => {
    if (config.privacyMode && !change?.remove) return false;
    if (change?.document && change.id && !subscriptions.some(s => s.id === change.id && !s.linked)) {
      setError('目标账号已变更，请重新选择');
      return false;
    }
    const gen = ++queueGen.current;
    setBusy(true);
    setError('');
    setStatusMsg('');
    const message = await update({ subscriptionChange: change }).catch(() => '订阅更新失败，请重试');
    if (gen !== queueGen.current) return false;
    setBusy(false);
    if (message) {
      setError(message);
      return false;
    }
    advance();
    flashStatus(okMsg);
    return true;
  };

  const openQuickCreate = (mode: 'quick' | 'json' = 'quick') => {
    queueGen.current++;
    const initialProvider = SUBSCRIPTION_PLATFORMS[0];
    setQuickRefreshId(null);
    setTargetId('');
    setProvider(initialProvider);
    setAccount(suggestAccountAlias(initialProvider, subscriptions));
    setAliasTouched(false);
    setPools([createEmptyPoolDraft(DEFAULT_POOL_NAME)]);
    setMorePoolsOpen(false);
    setCustomObserved('');
    setJsonText('');
    setError('');
    setImportMode(mode);
  };

  const openFullRefresh = (
    sub: { id: string; provider: string; account: string },
    mode: 'quick' | 'json' = 'quick',
  ) => {
    queueGen.current++;
    const existingPools = poolsByAccount.get(sub.id) ?? [];
    const drafts = poolDraftsFromQuotas(existingPools);
    setQuickRefreshId(null);
    setTargetId(sub.id);
    setProvider(sub.provider);
    setAccount(sub.account);
    setAliasTouched(true);
    setPools(drafts);
    setMorePoolsOpen(!existingPools.length || existingPools.some(q => q.name === '待刷新') || drafts.length > 1 || drafts[0]?.unit !== 'percent');
    setCustomObserved('');
    setJsonText('');
    setError('');
    setImportMode(mode);
  };

  const toggleInlineQuickRefresh = (sub: { id: string; provider: string; account: string }) => {
    queueGen.current++;
    if (!poolsByAccount.get(sub.id)?.some(q => q.name !== '待刷新')) return openFullRefresh(sub);
    if (quickRefreshId === sub.id) {
      setQuickRefreshId(null);
      setError('');
      return;
    }
    setImportMode(null);
    setTargetId('');
    setQuickRefreshId(sub.id);
    setQuickPools(poolDraftsFromQuotas(poolsByAccount.get(sub.id) ?? []));
    setError('');
  };

  // 仅显式开始和完成/跳过当前项会改变队首，快照重绘不能重放授权。
  useEffect(() => {
    if (!current || config.privacyMode) return;
    const sub = subscriptions.find(s => s.id === current.id);
    if (!sub || sub.provider !== current.provider || sub.account !== current.account || !!sub.linked !== !!current.linked) {
      setError('目标账号已变更，请跳过');
      return;
    }
    if (sub.linked) void startLogin(sub.provider, sub.id);
    else toggleInlineQuickRefresh(sub);
  }, [current]);

  const handleProviderChange = (nextProvider: string) => {
    setProvider(nextProvider);
    if (!targetId && !aliasTouched) {
      setAccount(suggestAccountAlias(nextProvider, subscriptions));
    }
  };

  const updatePool = (index: number, patch: Partial<PoolDraft>) => {
    setPools((prev) => prev.map((item, i) => (i === index ? patchDraft(item, patch) : item)));
  };

  const updateQuickPool = (index: number, patch: Partial<PoolDraft>) => {
    setQuickPools((prev) => prev.map((item, i) => (i === index ? patchDraft(item, patch) : item)));
  };

  const handleQuickCreateSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    const lastUpdatedAtMs = targetId
      ? Math.max(0, ...(poolsByAccount.get(targetId) ?? []).map((q) => q.updatedAtMs || 0))
      : 0;
    const built = buildSubscriptionDocument({
      provider,
      account,
      pools,
      customObserved,
      lastUpdatedAtMs,
    });
    if (built.error || !built.document) {
      setError(built.error || '请检查输入项');
      return;
    }
    await submitChange(
      { id: targetId || undefined, document: built.document },
      targetId ? `已刷新「${account}」订阅余量` : `已导入订阅「${account}」`,
    );
  };

  const handleInlineQuickRefreshSubmit = async (
    e: React.FormEvent,
    sub: { id: string; provider: string; account: string },
  ) => {
    e.preventDefault();
    const lastUpdatedAtMs = Math.max(
      0,
      ...(poolsByAccount.get(sub.id) ?? []).map((q) => q.updatedAtMs || 0),
    );
    const built = buildSubscriptionDocument({
      provider: sub.provider,
      account: sub.account,
      pools: quickPools,
      lastUpdatedAtMs,
    });
    if (built.error || !built.document) {
      setError(built.error || '请检查剩余额度或重置时间');
      return;
    }
    await submitChange(
      { id: sub.id, document: built.document },
      `已刷新「${sub.account}」余量`,
    );
  };

  const handleJsonSubmit = async (raw: string) => {
    const target = subscriptions.find(s => s.id === targetId && !s.linked);
    if (targetId && (!target || target.provider !== provider || target.account !== account)) return setError('目标账号已变更，请重新选择');
    const validated = validateSubscriptionJSON(raw, {
      targetProvider: target?.provider,
      targetAccount: target?.account,
    });
    if (validated.error || !validated.document) {
      setError(validated.error || 'JSON 校验失败');
      return;
    }
    await submitChange(
      { id: targetId || undefined, document: validated.document },
      targetId ? '已通过 JSON 刷新订阅额度' : '已通过 JSON 导入订阅账号',
    );
  };

  const handleFileSelected = async (selected: File) => {
    if (selected.size > 65536) {
      setError('额度文件超过 64 KB 上限');
      return;
    }
    const gen = ++queueGen.current;
    try {
      const text = await selected.text();
      if (gen !== queueGen.current || !fileInputRef.current) return;
      setJsonText(text);
      await handleJsonSubmit(text);
    } catch {
      if (gen === queueGen.current) setError('无法读取所选 JSON 文件');
    }
  };

  if (pendingLogin && !current && !config.privacyMode) {
    return (
      <div className="flex items-center justify-between gap-2 rounded-lg border border-sky-400/35 bg-sky-500/[0.12] px-2.5 py-2 text-[12px]">
        <span role="status" className="min-w-0 truncate text-sky-100">
          {pendingLogin} · 等待浏览器授权
        </span>
        <button
          type="button"
          className={subtleBtnCls}
          disabled={cancelling}
          onClick={() => void interrupt(false)}
        >
          <X size={13} />
          取消登录
        </button>
      </div>
    );
  }

  return (
    <fieldset disabled={busy} className="min-w-0 space-y-2.5 text-[12px] text-[#E2E8F0]">
      {config.privacyMode && (
        <div
          data-testid="subscription-privacy-notice"
          className="flex items-start gap-1.5 rounded-lg border border-amber-400/30 bg-amber-500/[0.10] px-2.5 py-2 text-[11.5px] text-amber-200"
        >
          <ShieldAlert className="mt-0.5 h-3.5 w-3.5 shrink-0" />
          <span>隐私模式下已隐藏套餐并禁用订阅登录、导入与刷新，仅保留移除功能</span>
        </div>
      )}

      {!config.privacyMode && subscriptions.length > 0 && <div className="space-y-1.5 [overflow-wrap:anywhere]">
        {current ? <>
          <div role="status" className="text-sky-200">{current.provider} · {current.account} · {cancelling ? '正在取消' : pendingLogin ? '等待浏览器授权' : current.linked ? '等待登录' : '请更新余量'}（剩余 {queue.length}）</div>
          <div className="flex flex-wrap gap-1.5">
            {current.linked && error && !pendingLogin && <button type="button" className={subtleBtnCls} onClick={() => void startLogin(current.provider, current.id)}>重试</button>}
            <button type="button" className={subtleBtnCls} disabled={cancelling} onClick={() => void interrupt(true)}>跳过</button>
            <button type="button" className={subtleBtnCls} disabled={cancelling} onClick={() => void interrupt(false)}>终止</button>
          </div>
        </> : <>
          <button type="button" className={`${subtleBtnCls} w-full`} aria-expanded={preview} onClick={() => setPreview(!preview)}>
            <RefreshCw size={13}/>一键逐个刷新
          </button>
          {preview && <>
            <div className="text-slate-300">{!ready ? '正在检查登录能力' : due.length ? '待刷新订阅 · 开始后逐个授权或填写余量' : '暂无待刷新订阅'}</div>
            {ready && due.map(({ sub, skipped }) => <div key={sub.id}>{sub.provider} · {sub.account} · {skipped ? unsupportedLogin : sub.linked ? '浏览器授权' : '手动更新'}</div>)}
            <button type="button" className={`${primaryBtnCls} w-full disabled:opacity-50`} disabled={!ready || !due.some(item => !item.skipped)}
              onClick={() => {
                queueGen.current++;
                setQuickRefreshId(null);
                setImportMode(null);
                setError('');
                setPreview(false);
                setQueue(due.filter(item => !item.skipped).map(item => item.sub));
              }}>开始逐个刷新</button>
          </>}
        </>}
      </div>}

      {/* 顶部醒目入口：官方一键登录置顶直达 */}
      {!current && !config.privacyMode && logins.length > 0 && (
        <div
          data-testid="official-login-zone"
          className="space-y-1.5 rounded-lg border border-sky-400/30 bg-sky-500/[0.10] p-2.5"
        >
          <div className="flex items-center justify-between gap-1.5 text-[11.5px]">
            <span className="inline-flex items-center gap-1 font-medium text-sky-200">
              <Sparkles size={13} />
              官方一键登录
            </span>
            <span className="text-[11px] text-[#94A3B8]">免手填 · 自动读取套餐</span>
          </div>
          <div className="space-y-1.5">
            {logins.map((s) => (
              <button
                key={s}
                type="button"
                className={`${primaryBtnCls} w-full`}
                onClick={() => void startLogin(s)}
              >
                <LogIn size={14} />
                {s} 登录导入
              </button>
            ))}
          </div>
        </div>
      )}

      {/* 已添加订阅账号列表（支持官方一键重登刷新 & 手动账号行内快捷更新余量） */}
      {subscriptions.length > 0 && (
        <div className="space-y-1.5">
          {subscriptions.map((sub) => {
            if (current && (current.linked || current.id !== sub.id)) return null;
            const accPools = poolsByAccount.get(sub.id) ?? [];
            const isQuickOpen = !config.privacyMode && quickRefreshId === sub.id;
            return (
              <div
                key={sub.id}
                className="rounded-lg border border-white/[0.10] bg-black/25 px-2.5 py-2"
              >
                <div className="flex items-center gap-1.5">
                  <div className="min-w-0 flex-1">
                    <div className="truncate font-medium text-[#F8FAFC]">
                      <span className="text-sky-300">{platformDisplayLabel(sub.provider)}</span> ·{' '}
                      {sub.account}
                    </div>
                    {!config.privacyMode && (
                      <div className="mt-0.5 truncate text-[11px] text-[#94A3B8]">
                        {sub.linked
                          ? `官方登录 · ${sub.plan || '套餐未知'}${accPools.some(q => q.name === '额度未提供') ? ' · 额度未提供' : ''}`
                          : summarizeAccountQuota(accPools)}
                      </div>
                    )}
                  </div>

                  <button
                    type="button"
                    className={subtleBtnCls}
                    title={sub.linked ? '重新登录刷新' : '快捷更新余量'}
                    aria-label={`刷新订阅 ${sub.account}`}
                    disabled={!!current || config.privacyMode || (sub.linked && (!ready || !logins.includes(sub.provider)))}
                    onClick={() =>
                      sub.linked
                        ? void startLogin(sub.provider, sub.id)
                        : toggleInlineQuickRefresh(sub)
                    }
                  >
                    <RefreshCw size={13} />
                    {!sub.linked && !config.privacyMode && <span>更新</span>}
                  </button>
                  <button
                    type="button"
                    className="rounded-md p-1.5 text-[#94A3B8] transition-colors hover:bg-rose-500/20 hover:text-rose-300"
                    title="移除此账号"
                    disabled={!!current}
                    aria-label={`移除订阅 ${sub.account}`}
                    onClick={() =>
                      void submitChange({ id: sub.id, remove: true }, `已移除订阅「${sub.account}」`)
                    }
                  >
                    <Trash2 size={13} />
                  </button>
                </div>

                {/* 手动订阅账号行内快捷刷新面板：只改剩余额度与重置快捷项 */}
                {isQuickOpen && (
                  <form
                    data-testid={`quick-refresh-${sub.id}`}
                    className="sx-reveal mt-2 space-y-2 border-t border-white/[0.08] pt-2"
                    onSubmit={(e) => void handleInlineQuickRefreshSubmit(e, sub)}
                  >
                    <div className="flex items-center justify-between gap-1 text-[11px]">
                      <span className="font-medium text-sky-200">快捷更新余量</span>
                      <div className="flex items-center gap-1">
                        <button
                          type="button"
                          onClick={() => openFullRefresh(sub, 'quick')}
                          className="rounded px-1.5 py-0.5 text-[#94A3B8] hover:bg-white/[0.08] hover:text-[#F8FAFC]"
                        >
                          完整编辑 / JSON
                        </button>
                        <button
                          type="button"
                          aria-label="收起快捷刷新"
                          hidden={!!current}
                          onClick={() => setQuickRefreshId(null)}
                          className="rounded p-0.5 text-[#94A3B8] hover:bg-white/[0.08] hover:text-[#F8FAFC]"
                        >
                          <X size={12} />
                        </button>
                      </div>
                    </div>

                    {quickPools.map((p, idx) => (
                      <div key={idx} className="space-y-1.5">
                        <PreviousValue draft={p} change={patch => updateQuickPool(idx, patch)} />
                        {quickPools.length > 1 && (
                          <div className="text-[11px] font-medium text-[#CBD5E1]">{p.pool}</div>
                        )}
                        <div className="flex items-center gap-1.5">
                          <input
                            type="number"
                            min="0"
                            max={p.unit === 'percent' ? '100' : undefined}
                            step="any"
                            aria-label={quickPools.length > 1 ? `${p.pool} 剩余额度` : '剩余额度'}
                            placeholder={p.unit === 'percent' ? '剩余 0–100（未知留空）' : '剩余额度（未知留空）'}
                            value={p.remaining}
                            onChange={(e) => updateQuickPool(idx, { remaining: e.target.value })}
                            className={`${fieldCls} tabular-nums font-data flex-1`}
                          />
                          <span className="shrink-0 text-[11.5px] text-[#94A3B8]">
                            {SUBSCRIPTION_UNIT_OPTIONS.find((u) => u.value === p.unit)?.label || '%'}
                          </span>
                        </div>

                        {p.unit === 'percent' && (
                          <div className="flex flex-wrap gap-1">
                            {REMAINING_PERCENT_PRESETS.map((pct) => (
                              <button
                                key={pct}
                                type="button"
                                onClick={() => updateQuickPool(idx, { remaining: String(pct) })}
                                aria-pressed={p.remaining === String(pct)}
                                className={chipCls}
                              >
                                {pct}%
                              </button>
                            ))}
                          </div>
                        )}

                        <ResetQuickPicker
                          preset={p.resetPreset}
                          customValue={p.customReset}
                          onChangePreset={(next) => updateQuickPool(idx, { resetPreset: next })}
                          onChangeCustom={(val) => updateQuickPool(idx, { customReset: val })}
                        />
                      </div>
                    ))}

                    <button type="submit" disabled={quickPools.some(needsConfirmation)} className={`${primaryBtnCls} w-full disabled:opacity-50`}>
                      <RefreshCw size={13} />
                      立即刷新
                    </button>
                  </form>
                )}
              </div>
            );
          })}
        </div>
      )}

      {error && !config.privacyMode && (
        <div
          role="alert"
          data-testid="subscription-error"
          className="rounded-lg border border-rose-500/45 px-2.5 py-1.5 text-[11.5px] text-rose-100"
        >
          {error}
        </div>
      )}
      {statusMsg && !config.privacyMode && (
        <div
          role="status"
          data-testid="subscription-status"
          className="rounded-lg border border-emerald-400/40 px-2.5 py-1.5 text-[11.5px] text-emerald-100"
        >
          {statusMsg}
        </div>
      )}

      {/* 手动快速录入 / JSON 粘贴与文件导入区 */}
      {!config.privacyMode &&
        (importMode === null ? current ? null : (
          <div className="flex items-center gap-1.5">
            <button
              type="button"
              className={`${subtleBtnCls} flex-1 py-1.5`}
              onClick={() => openQuickCreate('quick')}
            >
              <Plus size={14} />
              手动快速录入
            </button>
            <button
              type="button"
              className={`${subtleBtnCls} py-1.5`}
              onClick={() => openQuickCreate('json')}
            >
              <FileUp size={13} />
              导入 JSON
            </button>
          </div>
        ) : (
          <div
            data-testid="subscription-import-panel"
            className="sx-reveal space-y-2 rounded-lg border border-white/[0.12] bg-black/25 p-2.5"
          >
            <div className="flex items-center justify-between gap-1.5">
              <strong className="text-[12.5px] text-[#F8FAFC]">
                {targetId ? `编辑刷新 · ${account}` : '添加订阅账号'}
              </strong>
              <button
                type="button"
                aria-label="取消导入"
                hidden={!!current}
                onClick={() => {
                  setImportMode(null);
                  setTargetId('');
                  setError('');
                }}
                className="rounded p-1 text-[#94A3B8] hover:bg-white/[0.10] hover:text-[#F8FAFC]"
              >
                <X size={14} />
              </button>
            </div>

            <div role="group" aria-label="订阅录入方式" className="sx-segments sx-segments-grid-2 text-[11.5px]">
              <button
                type="button"
                aria-pressed={importMode === 'quick'}
                onClick={() => {
                  setError('');
                  setImportMode('quick');
                }}
              >
                快速录入
              </button>
              <button
                type="button"
                aria-pressed={importMode === 'json'}
                onClick={() => {
                  setError('');
                  setImportMode('json');
                }}
              >
                粘贴 / 文件 JSON
              </button>
            </div>

            {importMode === 'quick' ? (
              <form className="space-y-2" onSubmit={(e) => void handleQuickCreateSubmit(e)}>
                {/* 平台与别名 */}
                <div className="grid grid-cols-2 gap-1.5">
                  <select
                    className={fieldCls}
                    aria-label="订阅平台"
                    value={provider}
                    disabled={Boolean(targetId)}
                    onChange={(e) => handleProviderChange(e.target.value)}
                  >
                    {SUBSCRIPTION_PLATFORMS.map((s) => (
                      <option key={s} value={s}>
                        {platformDisplayLabel(s)}
                      </option>
                    ))}
                  </select>
                  <input
                    className={fieldCls}
                    aria-label="账号别名"
                    placeholder="账号别名（如 工作）"
                    required
                    disabled={Boolean(targetId)}
                    value={account}
                    onChange={(e) => {
                      setAliasTouched(true);
                      setAccount(e.target.value);
                    }}
                  />
                </div>

                {!targetId && (
                  <div className="flex flex-wrap items-center gap-1 text-[11px] text-[#94A3B8]">
                    <span>常用别名：</span>
                    {ALIAS_PRESETS.map((preset) => (
                      <button
                        key={preset}
                        type="button"
                        aria-pressed={account === preset}
                        onClick={() => {
                          setAliasTouched(true);
                          setAccount(preset);
                        }}
                        className={chipCls}
                      >
                        {preset}
                      </button>
                    ))}
                  </div>
                )}

                {!targetId && logins.includes(provider) && (
                  <button
                    type="button"
                    className={`${subtleBtnCls} w-full text-sky-300`}
                    onClick={() => void startLogin(provider)}
                  >
                    <LogIn size={13} />
                    改用 {provider} 官方一键登录
                  </button>
                )}

                <PreviousValue draft={pools[0]} change={patch => updatePool(0, patch)} />
                {/* 主池极简字段：剩余百分比 + 快捷重置时间 */}
                <div className="space-y-1.5 border-t border-white/[0.08] pt-2">
                  <div className="flex items-center gap-1.5">
                    <input
                      className={`${fieldCls} tabular-nums font-data flex-1`}
                      type="number"
                      min="0"
                      max={pools[0].unit === 'percent' ? '100' : undefined}
                      step="any"
                      aria-label="剩余额度"
                      placeholder={
                        pools[0].unit === 'percent' ? '剩余百分比 0–100（留空未知）' : '剩余额度（留空未知）'
                      }
                      value={pools[0].remaining}
                      onChange={(e) => updatePool(0, { remaining: e.target.value })}
                    />
                    <span className="shrink-0 text-[11.5px] text-[#94A3B8]">
                      {SUBSCRIPTION_UNIT_OPTIONS.find((u) => u.value === pools[0].unit)?.label || '%'}
                    </span>
                  </div>

                  {pools[0].unit === 'percent' && (
                    <div className="flex flex-wrap gap-1">
                      {REMAINING_PERCENT_PRESETS.map((pct) => (
                        <button
                          key={pct}
                          type="button"
                          aria-pressed={pools[0].remaining === String(pct)}
                          onClick={() => updatePool(0, { remaining: String(pct) })}
                          className={chipCls}
                        >
                          {pct}%
                        </button>
                      ))}
                    </div>
                  )}

                  <ResetQuickPicker
                    preset={pools[0].resetPreset}
                    customValue={pools[0].customReset}
                    onChangePreset={(next) => updatePool(0, { resetPreset: next })}
                    onChangeCustom={(val) => updatePool(0, { customReset: val })}
                  />
                </div>

                {/* 默认折叠：更多池设置（池名、单位、总额上限、模型列表、共享池、多池、采集时间） */}
                <div className="rounded-md border border-white/[0.08] bg-black/20">
                  <button
                    type="button"
                    aria-expanded={morePoolsOpen}
                    onClick={() => setMorePoolsOpen((v) => !v)}
                    className="flex w-full items-center justify-between px-2 py-1.5 text-[11.5px] text-[#CBD5E1] hover:text-[#F8FAFC]"
                  >
                    <span className="inline-flex items-center gap-1">
                      {morePoolsOpen ? <ChevronDown size={13} /> : <ChevronRight size={13} />}
                      更多池设置
                    </span>
                    <span className="text-[11px] text-[#94A3B8]">
                      {pools.length > 1 ? `${pools.length} 个池` : '池名 / 模型 / 多池'}
                    </span>
                  </button>

                  {morePoolsOpen && (
                    <div className="space-y-2 border-t border-white/[0.06] p-2">
                      {pools.map((p, i) => (
                        <div
                          key={i}
                          className={`space-y-1.5 ${i > 0 ? 'border-t border-white/[0.08] pt-2' : ''}`}
                        >
                          {i > 0 && <PreviousValue draft={p} change={patch => updatePool(i, patch)} />}
                          <div className="flex items-center gap-1.5">
                            <input
                              className={`${fieldCls} flex-1`}
                              aria-label={i === 0 ? '额度池名称' : `额度池 ${i + 1} 名称`}
                              placeholder={i === 0 ? `默认：${DEFAULT_POOL_NAME}` : `额度池 ${i + 1}`}
                              value={p.pool}
                              onChange={(e) => updatePool(i, { pool: e.target.value })}
                            />
                            <label className="flex shrink-0 items-center gap-1 text-[11.5px] text-[#CBD5E1]">
                              <input
                                type="checkbox"
                                checked={p.shared}
                                onChange={(e) => updatePool(i, { shared: e.target.checked })}
                              />
                              共享
                            </label>
                            {pools.length > 1 && (
                              <button
                                type="button"
                                aria-label="移除额度池"
                                onClick={() => setPools((prev) => prev.filter((_, n) => n !== i))}
                                className="rounded p-1 text-[#94A3B8] hover:bg-rose-500/20 hover:text-rose-300"
                              >
                                <X size={12} />
                              </button>
                            )}
                          </div>

                          <div className="flex items-center gap-1.5">
                            <select
                              className={`${fieldCls} w-20 shrink-0`}
                              aria-label={i === 0 ? '额度单位' : `额度池 ${i + 1} 单位`}
                              value={p.unit}
                              onChange={(e) =>
                                updatePool(i, { unit: e.target.value as SubscriptionUnit })
                              }
                            >
                              {SUBSCRIPTION_UNIT_OPTIONS.map((opt) => (
                                <option key={opt.value} value={opt.value}>
                                  {opt.label}
                                </option>
                              ))}
                            </select>

                            {i > 0 && (
                              <input
                                className={`${fieldCls} tabular-nums font-data flex-1`}
                                type="number"
                                min="0"
                                step="any"
                                aria-label={`额度池 ${i + 1} 剩余额度`}
                                placeholder="剩余（留空未知）"
                                value={p.remaining}
                                onChange={(e) => updatePool(i, { remaining: e.target.value })}
                              />
                            )}

                            {p.unit !== 'percent' && (
                              <input
                                className={`${fieldCls} tabular-nums font-data flex-1`}
                                type="number"
                                min="0"
                                step="any"
                                aria-label={i === 0 ? '总额上限' : `额度池 ${i + 1} 总额上限`}
                                placeholder="总额上限（可选）"
                                value={p.limit}
                                onChange={(e) => updatePool(i, { limit: e.target.value })}
                              />
                            )}
                          </div>

                          <input
                            className={fieldCls}
                            aria-label={i === 0 ? '模型列表' : `额度池 ${i + 1} 模型列表`}
                            placeholder="适用模型（可选，逗号分隔）"
                            value={p.models}
                            onChange={(e) => updatePool(i, { models: e.target.value })}
                          />

                          {i > 0 && (
                            <ResetQuickPicker
                              preset={p.resetPreset}
                              customValue={p.customReset}
                              onChangePreset={(next) => updatePool(i, { resetPreset: next })}
                              onChangeCustom={(val) => updatePool(i, { customReset: val })}
                            />
                          )}
                        </div>
                      ))}

                      <button
                        type="button"
                        className={`${subtleBtnCls} w-full`}
                        onClick={() =>
                          setPools((prev) => [
                            ...prev,
                            createEmptyPoolDraft(`额度池 ${prev.length + 1}`),
                          ])
                        }
                      >
                        <Plus size={13} />
                        添加额度池
                      </button>

                      <label className="block space-y-1 text-[11px] text-[#94A3B8]">
                        <span>采集时间（默认自动取此刻）</span>
                        <input
                          className={fieldCls}
                          type="datetime-local"
                          aria-label="采集时间"
                          value={customObserved}
                          onChange={(e) => setCustomObserved(e.target.value)}
                        />
                      </label>
                    </div>
                  )}
                </div>

                <button type="submit" disabled={pools.some(needsConfirmation)} className={`${primaryBtnCls} w-full disabled:opacity-50`}>
                  <FileUp size={13} />
                  {targetId ? '确认刷新' : '确认导入'}
                </button>
              </form>
            ) : (
              /* JSON 直接粘贴 + 文件导入 + 一键示例模板 */
              <div className="space-y-2">
                <div className="flex items-center gap-1.5">
                  <button
                    type="button"
                    className={`${subtleBtnCls} flex-1`}
                    onClick={() => fileInputRef.current?.click()}
                  >
                    <FileUp size={13} />
                    选择 JSON 文件
                  </button>
                  <button
                    type="button"
                    className={`${subtleBtnCls} flex-1`}
                    onClick={() => {
                      setError('');
                      setJsonText(buildSubscriptionTemplate(provider, account));
                    }}
                  >
                    <Code2 size={13} />
                    填入示例模板
                  </button>
                  <input
                    type="file"
                    ref={fileInputRef}
                    hidden
                    accept=".json"
                    aria-label="订阅额度文件"
                    onChange={(e) => {
                      const selected = e.target.files?.[0];
                      e.target.value = '';
                      if (selected) {
                        void handleFileSelected(selected);
                      }
                    }}
                  />
                </div>

                <textarea
                  aria-label="粘贴订阅额度 JSON"
                  rows={7}
                  value={jsonText}
                  onChange={(e) => { queueGen.current++; setJsonText(e.target.value); }}
                  placeholder={'直接粘贴单账号 JSON，或点击上方「填入示例模板」后按需修改…'}
                  className="font-data w-full resize-y rounded-md border border-white/[0.14] bg-[var(--sx-code-bg)] p-2 text-[11.5px] leading-relaxed text-[#F8FAFC] placeholder-[#94A3B8] outline-none focus:border-sky-400/60"
                />

                <p className="text-[11px] leading-relaxed text-[#94A3B8]">
                  仅导入单账号额度快照（含平台、别名、采集时间与额度池），勿含密钥或个人邮箱。
                </p>

                <button
                  type="button"
                  className={`${primaryBtnCls} w-full`}
                  onClick={() => void handleJsonSubmit(jsonText)}
                >
                  <FileUp size={13} />
                  {targetId ? '解析并刷新 JSON' : '解析并导入 JSON'}
                </button>
              </div>
            )}
          </div>
        ))}
    </fieldset>
  );
}

// 重置时间快捷选择器：一键选「不设置 / 5小时后 / 24小时后 / 自定义」，自动转 RFC3339
function ResetQuickPicker({
  preset,
  customValue,
  onChangePreset,
  onChangeCustom,
}: {
  preset: ResetPreset;
  customValue: string;
  onChangePreset: (next: ResetPreset) => void;
  onChangeCustom: (next: string) => void;
}) {
  return (
    <div className="space-y-1">
      <div className="flex items-center justify-between text-[11px] text-[#94A3B8]">
        <span>重置时间</span>
        {preset !== 'none' && preset !== 'custom' && (
          <span className="text-sky-300">提交时自动换算为标准时间</span>
        )}
      </div>
      <div className="grid grid-cols-4 gap-1">
        {RESET_PRESET_OPTIONS.map((opt) => (
          <button
            key={opt.id}
            type="button"
            aria-pressed={preset === opt.id}
            onClick={() => onChangePreset(opt.id)}
            className="rounded-md border border-white/[0.11] bg-white/[0.04] px-1 py-1 text-center text-[11px] text-[#CBD5E1] transition-colors hover:bg-white/[0.10] hover:text-[#F8FAFC]"
          >
            {opt.label}
          </button>
        ))}
      </div>
      {preset === 'custom' && (
        <input
          type="datetime-local"
          aria-label="自定义重置时间"
          value={customValue}
          onChange={(e) => onChangeCustom(e.target.value)}
          className={fieldCls}
        />
      )}
    </div>
  );
}
