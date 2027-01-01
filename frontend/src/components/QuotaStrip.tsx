import { useState } from 'react';
import { ChevronDown, ChevronLeft, ChevronRight, Gauge, Plus, RefreshCw, Settings } from 'lucide-react';
import type { QuotaItemView } from '../types/sidexis';
import type { SettingsLaunchIntent } from './SettingsView';
import { formatPercent, formatQuotaAmount, formatResetCountdown } from '../utils/format';
import { quotaLabel, quotaState, useQuotaRefresh, type useQuotaSelection } from '../utils/quota';

interface QuotaStripProps {
  selection: ReturnType<typeof useQuotaSelection>;
  currency: string;
  exchangeRate: number;
  hideCost: boolean;
  privacyMode: boolean;
  onRefresh: () => void | Promise<string | void>;
  snapshotVersion?: number;
  onOpenSettings: (intent?: SettingsLaunchIntent) => void;
}

const channels: Record<string, string> = {
  native: '模拟数据', local_budget: '本地预算', openrouter: '第三方余额 · OpenRouter',
  new_api: '第三方余额 · New API', custom_http: '第三方余额 · 自定义 GET',
};
const units: Record<string, string> = { percent: '%', credits: ' 积分', requests: ' 次', tokens: ' Token' };
const freshnessLabel = { unknown: '待刷新', fresh: '新鲜', expiring: '即将过期', expired: '已过期' };
const errors = new Map(Object.entries({
  invalid_endpoint: '查询地址不安全或格式无效', auth_rejected: '凭据被拒绝', http_status: '接口返回异常',
  timeout: '查询超时', network_error: '网络连接失败', parse_failed: '响应格式无法解析', redirect_blocked: '已拦截不安全跳转',
}));
const pool = (q: QuotaItemView) => quotaLabel(q.shared ? '共享' : '', q.name, q.models);

export function QuotaStrip({ selection, currency, exchangeRate, hideCost, privacyMode, onRefresh, snapshotVersion, onOpenSettings }: QuotaStripProps) {
  const [expanded, setExpanded] = useState(false);
  const refresh = useQuotaRefresh(snapshotVersion ?? selection.quotas, privacyMode, onRefresh);
  const { groups, current, missingSelection, others, now, preferred, select } = selection;
  const q = current ?? preferred(groups.flat());
  const index = groups.findIndex(group => group[0].accountId === q?.accountId);
  const choose = (item: QuotaItemView) => {
    select(item.id);
    setExpanded(false);
  };
  const move = (n: number) => choose(preferred(groups[(index + n + groups.length) % groups.length]));
  const amount = (item: QuotaItemView, n: number) => item.unit === 'usd'
    ? formatQuotaAmount(n, item.unit, currency, exchangeRate, hideCost) : `${n}${units[item.unit] || ''}`;
  const reset = (item: QuotaItemView) => item.resetPassed ? '重置窗口已过 · 待刷新' : formatResetCountdown(item.resetAtMs, now);
  const summary = (item: QuotaItemView) => {
    const { expired, ratio, valueState } = quotaState(item, now);
    const prefix = expired ? '上次' : '';
    if (item.providerKind === 'local_budget' && item.attemptState === 'failed') return '预算扫描不完整，用量未知';
    if (item.providerKind === 'local_budget' && (item.unknownCostRequests ?? 0) > 0) {
      return item.partialCost ? `部分估算 · 已用 ≥ ${amount(item, item.used)}（${item.unknownCostRequests} 条缺价）` : '费用未知 · 缺少单价';
    }
    if (valueState === 'value_only') return `${prefix}剩余 ${amount(item, item.remaining)}`;
    if (ratio === null) return '暂无数据';
    if (item.providerKind === 'subscription') return `${prefix}剩余 ${formatPercent(ratio)}`;
    const local = item.providerKind === 'local_budget';
    return `${prefix}${local ? '已用' : '剩余'} ${amount(item, local ? item.used : item.remaining)} / ${amount(item, item.limit)}`;
  };
  const status = (item: QuotaItemView) => {
    const info = quotaState(item, now);
    const sub = item.providerKind === 'subscription';
    const blocked = privacyMode && item.providerKind !== 'local_budget';
    const reason = !privacyMode && errors.get(info.errorCode ?? '');
    const label = info.valueState === 'missing' && !info.expired ? '待刷新' : freshnessLabel[info.freshness];
    const age = Math.max(0, Math.floor((now - item.updatedAtMs) / 60000));
    return <div className="mt-1 flex flex-wrap items-center justify-between gap-x-2 text-[11px] text-slate-300">
      <span>{reset(item)}</span>
      {label === '新鲜' ? <span title={item.updatedAtMs ? new Date(item.updatedAtMs).toLocaleString() : ''}>
        {label}{item.updatedAtMs > 0 && ` · ${age ? `${age} 分钟前更新` : '刚刚更新'}`}
      </span> : <button type="button" aria-label={sub ? '去刷新' : `刷新 ${item.name}`} disabled={blocked || (!sub && refresh.loading)}
        className="text-sky-300" onClick={sub ? () => onOpenSettings({ tab: 'subscriptions', refreshSubscriptionId: item.accountId }) : refresh.run}>
        {label} · {blocked ? '退出隐私模式后刷新' : '点击刷新'}
      </button>}
      {info.attemptState === 'failed' && <span className="text-amber-300">上次刷新失败{reason && ` · ${reason}`}</span>}
    </div>;
  };
  const state = q && quotaState(q, now);
  const count = groups.length;
  const canExpand = (selection.missingSelection && count > 0) || count > 1 || groups[0]?.length > 1 || others.length > 0;
  return <section aria-label="订阅额度与预算" data-testid="quota-strip" className="sx-quota min-w-0 shrink-0 px-2.5 pt-2 text-[12px] [overflow-wrap:anywhere]">
    <div className="sx-glass-panel px-3 py-2">
      <div className="flex flex-wrap items-center gap-1.5">
        <Gauge size={15} className="text-sky-300"/><strong className="text-[13px]">订阅额度</strong>
        <div className="sx-pager ml-auto flex items-center text-slate-300">
          {count > 1 && <button type="button" title="上一个账号" onClick={() => move(-1)}><ChevronLeft size={14}/></button>}
          {canExpand && <button type="button" className="!flex !w-auto items-center gap-1 px-1" aria-label={expanded ? '收起全部额度' : '展开全部额度'}
            aria-expanded={expanded} onClick={() => setExpanded(!expanded)}>
            {index >= 0 && count > 1 ? `${index + 1}/${count} 账号` : count ? '全部额度' : '余额与预算'}
            <ChevronDown size={13} className={expanded ? 'rotate-180' : ''}/>
          </button>}
          {count > 1 && <button type="button" title="下一个账号" onClick={() => move(1)}><ChevronRight size={14}/></button>}
          <button type="button" title="管理订阅与刷新" aria-label="管理订阅与刷新" onClick={() => onOpenSettings({ tab: 'subscriptions' })}><Settings size={14}/></button>
        </div>
      </div>
      {missingSelection && q && <div className="py-1 text-amber-300">所选池已移除，当前仅预览，请重新选择</div>}
      {q && state ? <>
        <div className="mt-1 flex items-center gap-2">
          <strong className="truncate text-sky-200" title={quotaLabel(q.provider, q.account)}>{quotaLabel(q.provider, q.account)}</strong>
          <span className="ml-auto max-w-1/2 truncate text-[11px] text-slate-300">{q.source}</span>
        </div>
        <div className="my-1 flex items-center justify-between gap-2">
          {state.ratio !== null ? <span className={`shrink-0 ${state.tone}`}>{state.expired ? '上次剩余' : '剩余'} <strong className="text-[30px] leading-tight font-semibold tabular-nums">{formatPercent(state.ratio)}</strong></span>
            : <strong className={`min-w-0 text-[16px] ${state.tone}`}>{summary(q)}</strong>}
          <div className="min-w-0 text-right">
            <div className="truncate" title={pool(q)}>{pool(q)}</div>
            {state.ratio !== null && <div className="truncate text-[11px] text-slate-300">{q.unit === 'percent' ? `已用 ${formatPercent(1 - state.ratio)}` : `${amount(q, q.remaining)} / ${amount(q, q.limit)}`}</div>}
          </div>
        </div>
        {state.ratio !== null && <div role="progressbar" aria-label={state.expired ? '订阅上次剩余' : '订阅剩余'} aria-valuetext={summary(q)} aria-valuenow={Math.round(state.ratio * 100)} className="h-2.5 overflow-hidden rounded-full bg-white/10">
          <div className={`h-full rounded-full bg-current transition-[width] ${state.tone}`} style={{width: `${state.ratio * 100}%`}}/>
        </div>}
        {status(q)}
      </> : <div className="flex items-center justify-between gap-1 py-2 text-slate-300">
        <span>尚未导入订阅</span>
        {privacyMode ? <span>退出隐私模式后导入</span> : <button type="button" className="flex items-center gap-1 text-sky-300" onClick={() => onOpenSettings({ tab: 'subscriptions', openSubscriptionImport: true })}><Plus size={14}/>导入订阅账号</button>}
      </div>}
      {expanded && canExpand && <div className="sx-reveal mt-2 max-h-[29vh] space-y-2 overflow-y-auto border-t border-white/10 pt-2">
        {groups.map(group => <div key={group[0].accountId}>
          <div className="truncate text-sky-200" title={quotaLabel(group[0].provider, group[0].account)}>{quotaLabel(group[0].provider, group[0].account, group[0].source)}</div>
          {group.map(item => {
            const info = quotaState(item, now);
            return <button key={item.id} type="button" aria-pressed={item.id === current?.id} onClick={() => choose(item)}
              className="flex w-full items-center justify-between gap-2 rounded px-1.5 py-1 text-left hover:bg-white/10 aria-pressed:bg-sky-400/15">
              <span className="truncate" title={quotaLabel(pool(item), reset(item))}>{pool(item)}</span>
              <span className={`max-w-2/3 shrink-0 text-right ${info.tone}`}>{summary(item)} · {freshnessLabel[info.freshness]}</span>
            </button>;
          })}
        </div>)}
        {others.length > 0 && <div className="border-t border-white/10 pt-1">
          <div className="flex items-center justify-between">独立余额与预算<button type="button" className="sx-mini" title="刷新余额与预算" aria-label="刷新额度" disabled={refresh.loading} onClick={refresh.run}><RefreshCw size={13}/></button></div>
          {refresh.feedback && <span role="status">{refresh.feedback}</span>}
          {others.map(item => <div key={item.id} className="mt-1 text-[11px] [overflow-wrap:anywhere]">
            <div className="text-slate-300">{quotaLabel(channels[item.providerKind] || item.providerKind, item.name)}</div>
            <span className={quotaState(item, now).tone}>{summary(item)}</span>
            {status(item)}
          </div>)}
        </div>}
      </div>}
    </div>
  </section>;
}
