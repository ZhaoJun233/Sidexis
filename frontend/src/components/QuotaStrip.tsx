import { useEffect, useState } from 'react';
import { ChevronDown, ChevronLeft, ChevronRight, ChevronUp, Gauge, RefreshCw, Settings } from 'lucide-react';
import type { QuotaItemView } from '../types/sidexis';
import { formatQuotaAmount } from '../utils/format';

interface QuotaStripProps {
  quotas: QuotaItemView[];
  currency: string;
  exchangeRate: number;
  hideCost: boolean;
  onRefresh: () => void;
  onOpenSettings: () => void;
}

const channels: Record<string, string> = {
  native: '模拟数据', local_budget: '本地预算', openrouter: '第三方余额 · OpenRouter',
  new_api: '第三方余额 · New API', custom_http: '第三方余额 · 自定义 GET',
};
const units: Record<string, string> = { percent: '%', credits: ' 积分', requests: ' 次', tokens: ' Token' };
const button = 'rounded p-1 text-slate-300 hover:bg-white/10';

export function QuotaStrip({ quotas, currency, exchangeRate, hideCost, onRefresh, onOpenSettings }: QuotaStripProps) {
  const [selected, setSelected] = useState('');
  const [expanded, setExpanded] = useState(false);
  const [now, setNow] = useState(Date.now);
  useEffect(() => {
    const timer = window.setInterval(() => setNow(Date.now()), 1000);
    return () => window.clearInterval(timer);
  }, []);
  const index = Math.max(0, quotas.findIndex(q => q.id === selected));
  const move = (n: number) => setSelected(quotas[(index + n + quotas.length) % quotas.length].id);
  const render = (q: QuotaItemView, primary: boolean) => {
    const stale = q.status === 'stale' || (q.resetAtMs || Infinity) <= now || (q.expiresAtMs || Infinity) <= now;
    const measured = !stale && ['ok','warn','critical'].includes(q.status) && q.limit > 0;
    const amount = (n: number) => q.unit === 'usd' ? formatQuotaAmount(n, q.unit, currency, exchangeRate, hideCost) : `${n}${units[q.unit] || ''}`;
    const origin = q.accountId ? `${q.provider} · ${q.account}` : channels[q.providerKind] || q.providerKind;
    const reset = q.resetAtMs ? new Date(q.resetAtMs).toLocaleString('zh-CN', {month:'numeric',day:'numeric',hour:'2-digit',minute:'2-digit'}) : '未知';
    const age = q.updatedAtMs ? `${Math.max(0, Math.floor((now - q.updatedAtMs) / 60000))} 分钟前` : '待刷新';
    const ratio = q.providerKind === 'local_budget' ? q.ratio : 1 - q.ratio;
    const color = !measured ? 'text-slate-300' : q.ratio >= (q.redThreshold || .95) ? 'text-rose-300' : q.ratio >= (q.warnThreshold || .8) ? 'text-amber-300' : 'text-emerald-300';
    const metric = stale ? '已过期 · 待刷新' : q.status === 'error' ? q.errorMessage || '查询失败' :
      q.status === 'remaining' ? `剩余 ${amount(q.remaining)}` : !measured ? '未知' :
      q.accountId ? `剩余 ${amount(q.remaining)}` : q.providerKind === 'local_budget' ? `已用 ${amount(q.used)} / ${amount(q.limit)}` : `剩余 ${amount(q.remaining)} / ${amount(q.limit)}`;
    return <div key={q.id} className="space-y-1 text-[12px]">
      <div className="flex items-center justify-between gap-1">
        <button type="button" className="flex min-w-0 items-center gap-1 text-sky-300" title={origin}
          onClick={() => primary ? onOpenSettings() : setSelected(q.id)}>
          <Gauge size={14} className="shrink-0"/><span className="truncate">{origin}</span>
        </button>
        {primary && <div className="sx-pager flex shrink-0 items-center">
          {quotas.length > 1 && <>
            <button type="button" aria-label="上一条额度" className={button} onClick={() => move(-1)}><ChevronLeft size={14}/></button>
            <span className="text-[11px] tabular-nums text-slate-300">{index+1}/{quotas.length}</span>
            <button type="button" aria-label="下一条额度" className={button} onClick={() => move(1)}><ChevronRight size={14}/></button>
            <button type="button" className={button} aria-label={expanded ? '收起全部额度' : '展开全部额度'} aria-expanded={expanded}
              onClick={() => setExpanded(!expanded)}>{expanded ? <ChevronUp size={14}/> : <ChevronDown size={14}/>}</button>
          </>}
          {q.accountId ? <button type="button" className={button} title="管理订阅与刷新" aria-label="管理订阅与刷新" onClick={onOpenSettings}><Settings size={14}/></button> :
            <button type="button" className={button} title="刷新余额与预算" aria-label="刷新额度" onClick={onRefresh}><RefreshCw size={14}/></button>}
        </div>}
      </div>
      <div className="flex flex-wrap items-center justify-between gap-x-1 text-slate-100">
        <span className="min-w-0 break-words [overflow-wrap:anywhere]">{q.shared && <span className="mr-1 text-sky-300">共享</span>}{q.name}{q.models && ` · ${q.models}`}</span>
        <strong className={`${color} break-words tabular-nums`}>{metric}</strong>
      </div>
      {measured && <div className="h-1 overflow-hidden rounded-full bg-white/10">
        <div className={`h-full rounded-full bg-current ${color}`} style={{width:`${Math.max(0, Math.min(100, 100 * ratio))}%`}} />
      </div>}
      <div className="text-[11px] text-slate-400" title={q.updatedAtMs ? new Date(q.updatedAtMs).toLocaleString() : ''}>
        {q.source || (q.status === 'error' ? '尝试' : '更新')} · {age} · 重置 {reset}
      </div>
    </div>;
  };
  return <section aria-label="订阅额度与预算" data-testid={quotas.length ? 'quota-strip' : undefined} className="sx-quota shrink-0 px-2.5 pt-2">
    <div className="sx-glass-panel px-3 py-2">
      {quotas.length ? render(quotas[index], true) : <div className="flex items-center justify-between text-[12px] text-slate-300">
        <span>暂无额度或预算规则</span><button type="button" className={button} onClick={onOpenSettings}>去配置</button>
      </div>}
      {expanded && quotas.length > 1 && <div className="sx-reveal mt-2 max-h-[28vh] space-y-3 overflow-y-auto border-t border-white/10 pt-2">
        {quotas.map((q,i) => i === index ? null : render(q, false))}
      </div>}
    </div>
  </section>;
}
