import { describe, expect, it } from 'vitest';
import {
  DEFAULT_POOL_NAME,
  buildRefreshQueue,
  groupSubscriptionPools,
  buildObservedAtISO,
  buildSubscriptionDocument,
  buildSubscriptionTemplate,
  poolDraftsFromQuotas,
  resolveResetAtISO,
  suggestAccountAlias,
  validateSubscriptionJSON,
} from './subscription';

describe('subscription 工具函数', () => {
  it('仅按配置 ID 去重，任一池临期即入队，区分重启、模拟和官方未提供', () => {
    const accounts = ['a', 'b', 'c', 'd', 'e', 'f', 'a'].map(id => ({ id, provider: 'Claude', account: id, linked: ['c', 'd'].includes(id) }));
    const pool = { id: 'pool', name: '主池', scope: 'global', providerKind: 'subscription', unit: 'percent',
      used: 100, remaining: 0, limit: 100, ratio: 1, warnThreshold: .8, redThreshold: .95, status: 'ok', updatedAtMs: 1000 };
    const groups = groupSubscriptionPools([
      { ...pool, accountId: 'a' }, { ...pool, accountId: 'a', freshness: 'expiring' },
      { ...pool, accountId: 'b' }, { ...pool, accountId: 'b', scope: 'mock', freshness: 'expired' },
      { ...pool, accountId: 'c', name: '额度未提供', valueState: 'missing' },
      { ...pool, accountId: 'd', name: '待刷新', valueState: 'missing' },
      { ...pool, accountId: 'e', valueState: 'missing' }, { ...pool, accountId: 'demo01', source: '模拟数据' },
    ]);
    expect(buildRefreshQueue(accounts, groups, [], 2000).map(({ sub, skipped }) => [sub.id, skipped])).toEqual([
      ['a', false], ['d', true], ['e', false], ['f', false],
    ]);
    expect(buildRefreshQueue(accounts, groups, ['Claude'], 2000).every(item => !item.skipped)).toBe(true);
    expect(poolDraftsFromQuotas(groups.get('d')!)[0].pool).toBe(DEFAULT_POOL_NAME);
  });

  it('按平台自动推荐不冲突的账号别名', () => {
    expect(suggestAccountAlias('Claude', [])).toBe('工作');
    expect(
      suggestAccountAlias('Claude', [{ provider: 'Claude', account: '工作' }]),
    ).toBe('个人');
    expect(
      suggestAccountAlias('Claude', [
        { provider: 'Claude', account: '工作' },
        { provider: 'Claude', account: '个人' },
        { provider: 'Claude', account: '备用' },
      ]),
    ).toBe('账号 1');
    // 不同平台互不冲突
    expect(
      suggestAccountAlias('Cursor', [{ provider: 'Claude', account: '工作' }]),
    ).toBe('工作');
  });

  it('将重置时间快捷选项准确转为标准 RFC3339', () => {
    const base = Date.parse('2026-12-14T10:00:00.000Z');
    expect(resolveResetAtISO('none', '', base)).toEqual({ iso: null });
    expect(resolveResetAtISO('5h', '', base)).toEqual({
      iso: '2026-12-14T15:00:00.000Z',
    });
    expect(resolveResetAtISO('24h', '', base)).toEqual({
      iso: '2026-12-15T10:00:00.000Z',
    });
    expect(resolveResetAtISO('custom', 'not-a-date', base).error).toContain('无效');
  });

  it('自动采集时间保证不晚于当前时间且刷新时严格递增', () => {
    const now = Date.parse('2026-12-14T10:00:00.000Z');
    const autoFirst = buildObservedAtISO('', 0, now);
    expect(autoFirst.error).toBeUndefined();
    expect(Date.parse(autoFirst.iso)).toBeLessThanOrEqual(now);

    const lastMs = now - 100;
    const autoRefresh = buildObservedAtISO('', lastMs, now);
    expect(Date.parse(autoRefresh.iso)).toBeGreaterThan(lastMs);
    expect(Date.parse(autoRefresh.iso)).toBeLessThanOrEqual(now);

    const future = buildObservedAtISO('2026-12-14T11:00:00.000Z', 0, now);
    expect(future.error).toContain('晚于当前时间');
  });

  it('快捷录入默认填充主额度池并校验非法别名与越界百分比', () => {
    const now = Date.parse('2026-12-14T10:00:00.000Z');
    const ok = buildSubscriptionDocument({
      provider: 'Claude',
      account: '工作',
      nowMs: now,
      pools: [
        {
          pool: '',
          models: 'Sonnet, Opus',
          remaining: '65',
          limit: '',
          unit: 'percent',
          resetPreset: '5h',
          customReset: '',
          shared: true,
        },
      ],
    });
    expect(ok.error).toBeUndefined();
    const parsed = JSON.parse(ok.document!);
    expect(parsed.pools[0].pool).toBe(DEFAULT_POOL_NAME);
    expect(parsed.pools[0].remaining).toBe(65);
    expect(parsed.pools[0].resetAt).toBe('2026-12-14T15:00:00.000Z');
    expect(parsed.pools[0].models).toEqual(['Sonnet', 'Opus']);

    expect(
      buildSubscriptionDocument({
        provider: 'Claude',
        account: 'alice@example.com',
        pools: [
          {
            pool: '主池',
            models: '',
            remaining: '50',
            limit: '',
            unit: 'percent',
            resetPreset: 'none',
            customReset: '',
            shared: false,
          },
        ],
      }).error,
    ).toContain('邮箱');

    expect(
      buildSubscriptionDocument({
        provider: 'Claude',
        account: '工作',
        pools: [
          {
            pool: '主池',
            models: '',
            remaining: '120',
            limit: '',
            unit: 'percent',
            resetPreset: 'none',
            customReset: '',
            shared: false,
          },
        ],
      }).error,
    ).toContain('0 到 100');
  });

  it('标准示例模板通过 JSON 校验，非法粘贴 JSON 给出人话报错', () => {
    const now = Date.parse('2026-12-14T10:00:00.000Z');
    const template = buildSubscriptionTemplate('Claude', '个人', now);
    expect(validateSubscriptionJSON(template, { nowMs: now }).error).toBeUndefined();

    expect(validateSubscriptionJSON('{bad json').error).toContain('JSON 格式有误');
    expect(validateSubscriptionJSON('[]').error).toContain('单个账号的 JSON 对象');
    expect(
      validateSubscriptionJSON(
        JSON.stringify({
          provider: 'Claude',
          account: '工作',
          observedAt: '2026-12-14T09:59:00Z',
          apiKey: 'sk-secret',
          pools: [{ pool: '主池', unit: 'percent', remaining: 50 }],
        }),
        { nowMs: now },
      ).error,
    ).toContain('不支持的字段「apiKey」');
    expect(
      validateSubscriptionJSON(
        JSON.stringify({
          provider: 'UnknownTool',
          account: '工作',
          observedAt: '2026-12-14T09:59:00Z',
          pools: [{ pool: '主池', unit: 'percent', remaining: 50 }],
        }),
        { nowMs: now },
      ).error,
    ).toContain('不在支持列表中');
    expect(
      validateSubscriptionJSON(
        JSON.stringify({
          provider: 'Claude',
          account: '工作',
          observedAt: '2026-12-14T12:00:00Z',
          pools: [{ pool: '主池', unit: 'percent', remaining: 50 }],
        }),
        { nowMs: now },
      ).error,
    ).toContain('晚于当前时间');
  });

  it('从既有内存池恢复快捷刷新草稿时保留全部池名与模型信息', () => {
    const drafts = poolDraftsFromQuotas([
      {
        id: 'p1',
        accountId: 'acc1',
        provider: 'Antigravity',
        account: '工作',
        name: 'Flash',
        models: 'Gemini Flash、Pro',
        shared: true,
        providerKind: 'subscription',
        scope: 'global',
        unit: 'percent',
        used: 30,
        limit: 100,
        remaining: 70,
        ratio: 0.3,
        warnThreshold: 0.8,
        redThreshold: 0.95,
        status: 'ok',
        updatedAtMs: Date.now() - 10_000,
      },
      {
        id: 'p2',
        accountId: 'acc1',
        provider: 'Antigravity',
        account: '工作',
        name: '额度包',
        providerKind: 'subscription',
        scope: 'global',
        unit: 'requests',
        used: 20,
        limit: 100,
        remaining: 80,
        ratio: 0.2,
        warnThreshold: 0.8,
        redThreshold: 0.95,
        status: 'ok',
        updatedAtMs: Date.now() - 10_000,
      },
    ]);
    expect(drafts).toHaveLength(2);
    expect(drafts[0]).toMatchObject({
      pool: 'Flash',
      models: 'Gemini Flash, Pro',
      remaining: '70',
      shared: true,
      unit: 'percent',
    });
    expect(buildSubscriptionDocument({ provider: 'Claude', account: '工作', pools: drafts, nowMs: Date.now() + 900_000 }).error).toContain('新余量');
    expect(drafts[1]).toMatchObject({
      pool: '额度包',
      remaining: '80',
      limit: '100',
      unit: 'requests',
    });
  });
});
