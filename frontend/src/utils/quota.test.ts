import { describe, expect, it } from 'vitest';
import type { QuotaItemView } from '../types/sidexis';
import { quotaState } from './quota';

const pool: QuotaItemView = {
  id: 'a', name: '主池', scope: 'global', providerKind: 'subscription', unit: 'percent',
  used: 100, remaining: 0, limit: 100, ratio: 1, warnThreshold: .8, redThreshold: .95,
  status: 'ok', updatedAtMs: 1000,
};

describe('额度值、新鲜度与最近尝试', () => {
  it('旧快照不能由上限反推未知值，余额零和比例零独立存在', () => {
    for (const status of ['unknown', 'stale', 'error']) {
      expect(quotaState({ ...pool, status }, 1000)).toMatchObject({ valueState: 'missing', ratio: null });
    }
    expect(quotaState(pool, 1000)).toMatchObject({ valueState: 'ratio', ratio: 0, usable: true });
    expect(quotaState({ ...pool, status: 'remaining', limit: 0 }, 1000)).toMatchObject({ valueState: 'value_only', ratio: null });
    expect(quotaState({ ...pool, valueState: 'missing' }, 1000).ratio).toBeNull();
    expect(quotaState({ ...pool, updatedAtMs: 0 }, 1000).freshness).toBe('unknown');
  });

  it('订阅预警与过期含等号，重置只在有效时提前预警', () => {
    expect(quotaState(pool, 600999).freshness).toBe('fresh');
    expect(quotaState(pool, 601000).freshness).toBe('expiring');
    expect(quotaState(pool, 901000).freshness).toBe('expired');
    expect(quotaState({ ...pool, resetAtMs: 301000 }, 2000).freshness).toBe('fresh');
    const early = { ...pool, resetAtMs: 401000, expiresAtMs: 901000 };
    expect(quotaState(early, 101000).freshness).toBe('expiring');
    expect(quotaState(early, 401000)).toMatchObject({ freshness: 'expired', resetPassed: true, ratio: 0, usable: false });
  });

  it('外部失败保留历史值且不延长过期时间，重置不改变外部新鲜度', () => {
    const item = { ...pool, providerKind: 'new_api', expiresAtMs: 4000, resetAtMs: 2000,
      remaining: 72, attemptState: 'failed', errorCode: 'timeout', valueState: 'ratio', status: 'error' } as const;
    expect(quotaState(item, 3000)).toMatchObject({ freshness: 'expiring', resetPassed: true });
    expect(quotaState(item, 4000)).toMatchObject({ freshness: 'expired', ratio: .72, attemptState: 'failed', errorCode: 'timeout', tone: 'text-slate-300' });
  });
});
