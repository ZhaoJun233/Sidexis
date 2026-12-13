import { useState } from 'react';
import { ChevronDown, ChevronLeft, ChevronRight, Gauge, Plus, RefreshCw, Settings } from 'lucide-react';
import type { QuotaItemView } from '../types/sidexis';
import { formatPercent, formatQuotaAmount } from '../utils/format';
import { quotaState, type useQuotaSelection } from '../utils/quota';

interface QuotaStripProps {
  selection: ReturnType<typeof useQuotaSelection>;
  currency: string;
  exchangeRate: number;
  hideCost: boolean;
  privacyMode: boolean;
  onRefresh: () => void;
  onOpenSettings: () => void;
}

const channels: Record<string, string> = {
  native: '模拟数据', local_budget: '本地预算', openrouter: '第三方余额 · OpenRouter',
  new_api: '第三方余额 · New API', custom_http: '第三方余额 · 自定义 GET',
};
const units: Record<string, string> = { percent: '%', credits: ' 积分', requests: ' 次', tokens: ' Token' };
const reset = (q: QuotaItemView) => q.resetAtMs ? new Date(q.resetAtMs).toLocaleString('zh-CN', {
  month: 'numeric', day: 'numeric', hour: '2-digit', minute: '2-digit',
}) + ' 重置' : '重置时间未知';
const pool = (q: QuotaItemView) => [q.shared && '共享', q.name, q.models].filter(Boolean).join(' · ');

export function QuotaStrip({ selection, currency, exchangeRate, hideCost, privacyMode, onRefresh, onOpenSettings }: QuotaStripProps) {
  const [expanded, setExpanded] = useState(false);
  const { groups, current: q, others, now, preferred, select } = selection;
  const index = groups.findIndex(group => group[0].accountId === q?.accountId);
  const choose = (item: QuotaItemView) => {
    select(item.id);
    setExpanded(false);
  };
  const move = (n: number) => choose(preferred(groups[(index + n + groups.length) % groups.length]));
  const amount = (item: QuotaItemView, n: number) => item.unit === 'usd'
    ? formatQuotaAmount(n, item.unit, currency, exchangeRate, hideCost) : `${n}${units[item.unit] || ''}`;
  const summary = (item: QuotaItemView) => {
    const { expired, ratio } = quotaState(item, now);
    if (expired) return '已过期';
    if (item.status === 'error') return item.errorMessage || '查询失败';
    if (item.status === 'remaining') return `剩余 ${amount(item, item.remaining)}`;
    if (ratio === null) return '未知';
    if (item.providerKind === 'subscription') return `剩余 ${formatPercent(ratio)}`;
    const local = item.providerKind === 'local_budget';
    return `${local ? '已用' : '剩余'} ${amount(item, local ? item.used : item.remaining)} / ${amount(item, item.limit)}`;
  };
  const state = q && quotaState(q, now);
  const age = q?.updatedAtMs ? Math.max(0, Math.floor((now - q.updatedAtMs) / 60000)) : null;
  const count = groups.length;
  const canExpand = count > 1 || groups[0]?.length > 1 || others.length > 0;
  return <section aria-label="订阅额度与预算" data-testid="quota-strip" className="sx-quota shrink-0 px-2.5 pt-2 text-[12px]">
    <div className="sx-glass-panel px-3 py-2">
      <div className="flex items-center gap-1.5">
        <Gauge size={15} className="text-sky-300"/><strong className="text-[13px]">订阅额度</strong>
        <div className="sx-pager ml-auto flex items-center text-slate-300">
          {count > 1 && <button type="button" title="上一个账号" onClick={() => move(-1)}><ChevronLeft size={14}/></button>}
          {canExpand && <button type="button" className="!flex !w-auto items-center gap-1 px-1" aria-label={expanded ? '收起全部额度' : '展开全部额度'}
            aria-expanded={expanded} onClick={() => setExpanded(!expanded)}>
            {count > 1 ? `${index + 1}/${count} 账号` : count ? '全部额度' : '余额与预算'}
            <ChevronDown size={13} className={expanded ? 'rotate-180' : ''}/>
          </button>}
          {count > 1 && <button type="button" title="下一个账号" onClick={() => move(1)}><ChevronRight size={14}/></button>}
          <button type="button" title="管理订阅与刷新" aria-label="管理订阅与刷新" onClick={onOpenSettings}><Settings size={14}/></button>
        </div>
      </div>
      {q ? <>
        <div className="mt-1 flex items-center gap-2">
          <strong className="truncate text-sky-200" title={`${q.provider} · ${q.account}`}>{q.provider} · {q.account}</strong>
          <span className="ml-auto shrink-0 text-[11px] text-slate-300">{q.source}</span>
        </div>
        <div className="my-1 flex items-center justify-between gap-2">
          {state.ratio !== null ? <span className={`shrink-0 ${state.tone}`}>剩余 <strong className="text-[30px] leading-tight font-semibold tabular-nums">{formatPercent(state.ratio)}</strong></span>
            : <strong className="min-w-0 break-words text-[16px] [overflow-wrap:anywhere]">{summary(q)}</strong>}
          <div className="min-w-0 text-right">
            <div className="truncate" title={pool(q)}>{pool(q)}</div>
            {state.ratio !== null && <div className="truncate text-[11px] text-slate-300">{q.unit === 'percent' ? `已用 ${formatPercent(1 - state.ratio)}` : `${amount(q, q.remaining)} / ${amount(q, q.limit)}`}</div>}
          </div>
        </div>
        {state.ratio !== null && <div role="progressbar" aria-label="订阅剩余" aria-valuenow={Math.round(state.ratio * 100)} className="h-2.5 overflow-hidden rounded-full bg-white/10">
          <div className={`h-full rounded-full bg-current transition-[width] ${state.tone}`} style={{width: `${state.ratio * 100}%`}}/>
        </div>}
        <div className="mt-1.5 flex flex-wrap items-center justify-between gap-x-1 text-[11px] text-slate-300">
          <span>{reset(q)}</span>
          {state.ratio === null && (state.expired || q.status !== 'remaining') ? <button type="button" className="text-sky-300" onClick={onOpenSettings}>{privacyMode ? '退出隐私模式后刷新' : '去刷新'}</button>
            : <span title={q.updatedAtMs ? new Date(q.updatedAtMs).toLocaleString() : ''}>{age === null ? '待刷新' : age ? `${age} 分钟前更新` : '刚刚更新'}</span>}
        </div>
      </> : <div className="flex items-center justify-between gap-1 py-2 text-slate-300">
        <span>尚未导入订阅</span>
        {privacyMode ? <span>退出隐私模式后导入</span> : <button type="button" className="flex items-center gap-1 text-sky-300" onClick={onOpenSettings}><Plus size={14}/>导入订阅账号</button>}
      </div>}
      {expanded && canExpand && <div className="sx-reveal mt-2 max-h-[29vh] space-y-2 overflow-y-auto border-t border-white/10 pt-2">
        {groups.map(group => <div key={group[0].accountId}>
          <div className="truncate text-sky-200" title={`${group[0].provider} · ${group[0].account}`}>{group[0].provider} · {group[0].account} · {group[0].source}</div>
          {group.map(item => <button key={item.id} type="button" aria-pressed={item.id === q.id} onClick={() => choose(item)}
            className="flex w-full items-center justify-between gap-2 rounded px-1.5 py-1 text-left hover:bg-white/10 aria-pressed:bg-sky-400/15">
            <span className="truncate" title={`${pool(item)} · ${reset(item)}`}>{pool(item)}</span>
            <span className={`max-w-1/2 truncate ${quotaState(item, now).tone}`}>{summary(item)}</span>
          </button>)}
        </div>)}
        {others.length > 0 && <div className="border-t border-white/10 pt-1">
          <div className="flex items-center justify-between">独立余额与预算<button type="button" className="sx-mini" title="刷新余额与预算" aria-label="刷新额度" onClick={onRefresh}><RefreshCw size={13}/></button></div>
          {others.map(item => <div key={item.id} className="mt-1 text-[11px] [overflow-wrap:anywhere]">
            <div className="text-slate-300">{channels[item.providerKind] || item.providerKind} · {item.name}</div>
            <span className={quotaState(item, now).tone}>{summary(item)}</span> · {reset(item)}
          </div>)}
        </div>}
      </div>}
    </div>
  </section>;
}
