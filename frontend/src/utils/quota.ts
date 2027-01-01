import { useEffect, useState } from 'react';
import type { QuotaItemView } from '../types/sidexis';

export function quotaLabel(...parts: (string | undefined | null)[]) {
  return parts.filter(part => part?.trim()).join(' · ');
}

export function quotaState(q: QuotaItemView, now: number) {
  const subscription = q.providerKind === 'subscription';
  const updated = q.updatedAtMs;
  const reset = (q.resetAtMs ?? 0) > 0 ? q.resetAtMs! : 0;
  const resetPassed = q.resetPassed === true || (reset > 0 && now >= reset);
  let expiry = Math.max(0, q.expiresAtMs ?? 0);
  let warning = 0;
  if (subscription) {
    if (reset && (!expiry || reset < expiry)) expiry = reset;
    if (!expiry && updated > 0) expiry = updated + 900_000;
    warning = updated + 600_000;
    if (reset - 300_000 > updated) warning = Math.min(warning, reset - 300_000);
  } else if (expiry > updated) {
    warning = updated + Math.floor((expiry - updated) * 2 / 3);
  }
  // 快照间的每秒时钟只能推进新鲜度，不能让已过期的值复活。
  const expired = q.freshness === 'expired' || (!q.freshness && q.status === 'stale') ||
    (subscription && resetPassed) || (expiry > 0 && now >= expiry);
  const freshness = expired ? 'expired' : q.freshness === 'unknown' || (!q.freshness && !(updated > 0)) ? 'unknown'
    : q.freshness === 'expiring' || (updated > 0 && warning > 0 && now >= warning) ? 'expiring' : 'fresh';
  const attemptState = q.attemptState ?? (q.status === 'error' || q.errorCode ? 'failed' : 'none');
  const inferred = q.status === 'remaining' ? 'value_only' : ['ok', 'warn', 'critical'].includes(q.status) && q.limit > 0 ? 'ratio' : 'missing';
  const valueState = Number.isFinite(q.remaining) ? (q.valueState ?? inferred) : 'missing';
  const ratio = valueState === 'ratio' && Number.isFinite(q.limit) && q.limit > 0
    ? Math.min(1, Math.max(0, q.remaining / q.limit)) : null;
  const usable = freshness === 'fresh' || freshness === 'expiring';
  const tone = !usable || ratio === null ? 'text-slate-300' : 1 - ratio >= (q.redThreshold || .95) ? 'text-rose-300'
    : 1 - ratio >= (q.warnThreshold || .8) ? 'text-amber-300' : 'text-emerald-300';
  return { expired, ratio, tone, usable, freshness, valueState, attemptState, errorCode: q.errorCode, resetPassed } as const;
}

// 兼容尚未传入 generatedAtMs 的调用方，用快照原始数组引用区分时钟重绘。
export function useQuotaRefresh(version: number | QuotaItemView[] | undefined, privacyMode: boolean, refresh?: () => void | Promise<string | void>) {
  const [request, setRequest] = useState<{ version: typeof version } | null>(null);
  const [feedback, setFeedback] = useState('');
  useEffect(() => {
    if (request && version !== request.version) setRequest(null);
  }, [request, version, privacyMode]);
  const run = async () => {
    if (request) return;
    if (!refresh) return setFeedback('当前环境不支持刷新');
    const pending = { version };
    setFeedback('');
    setRequest(pending);
    try {
      const message = await refresh();
      if (privacyMode) {
        setRequest(current => current === pending ? null : current);
        setFeedback(message || '隐私模式已跳过外部刷新，仅请求刷新本地预算');
      }
    } catch {
      setRequest(current => current === pending ? null : current);
      setFeedback('刷新请求失败，请重试');
    }
  };
  return { run, loading: !!request, feedback: request ? '已请求刷新' : feedback };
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
  const preferred = (items: QuotaItemView[]) => items.find(q => {
    const state = quotaState(q, now);
    return state.usable && state.ratio !== null;
  }) ?? items.find(q => {
    const state = quotaState(q, now);
    return state.usable && state.valueState === 'value_only';
  }) ?? items[0];
  const current = selected ? pools.find(q => q.id === selected) : preferred(pools);
  return { missingSelection: !!selected && !current, now, groups, others, current, preferred, select, quotas };
}
