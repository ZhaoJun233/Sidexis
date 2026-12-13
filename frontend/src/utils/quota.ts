import { useEffect, useState } from 'react';
import type { QuotaItemView } from '../types/sidexis';

export function quotaState(q: QuotaItemView, now: number) {
  const expired = q.status === 'stale' || (q.resetAtMs || Infinity) <= now || (q.expiresAtMs || Infinity) <= now;
  const measured = !expired && ['ok', 'warn', 'critical'].includes(q.status) && q.limit > 0;
  const ratio = measured ? Math.min(1, Math.max(0, q.remaining / q.limit)) : null;
  const tone = ratio === null ? 'text-slate-300' : 1 - ratio >= (q.redThreshold || .95) ? 'text-rose-300'
    : 1 - ratio >= (q.warnThreshold || .8) ? 'text-amber-300' : 'text-emerald-300';
  return { expired, ratio, tone };
}

// 只保留选择标识，所有名称和数值均取自最新快照，切换隐私模式后不保留旧别名。
export function useQuotaSelection(quotas: QuotaItemView[]) {
  const [selected, select] = useState('');
  const [tick, setTick] = useState(Date.now);
  useEffect(() => {
    const timer = window.setInterval(() => setTick(Date.now()), 1000);
    return () => window.clearInterval(timer);
  }, []);
  const now = Math.max(tick, Date.now());
  const accounts = new Map<string, QuotaItemView[]>();
  const others: QuotaItemView[] = [];
  for (const q of quotas) {
    if (q.providerKind !== 'subscription' || !q.accountId) {
      others.push(q);
      continue;
    }
    const pools = accounts.get(q.accountId) ?? [];
    pools.push(q);
    accounts.set(q.accountId, pools);
  }
  const groups = Array.from(accounts.values());
  const pools = groups.flat();
  const preferred = (items: QuotaItemView[]) => items.find(q => quotaState(q, now).ratio !== null)
    ?? items.find(q => q.status === 'remaining' && !quotaState(q, now).expired) ?? items[0];
  const current = pools.find(q => q.id === selected) ?? preferred(pools);
  return { now, groups, others, current, preferred, select };
}
