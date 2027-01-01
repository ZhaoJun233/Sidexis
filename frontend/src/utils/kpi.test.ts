import { describe, expect, it } from 'vitest';
import type { RequestMetricView } from '../types/sidexis';
import cases from './token-boundaries.json';
import { computeRequestKPI, requestStatus } from './kpi';

const row = (fields: Partial<RequestMetricView>) => ({ ...fields } as RequestMetricView);

describe('computeRequestKPI', () => {
  it('与 Go 共用 Token 安全整数和饱和边界', () => {
    for (const [input, read, totalTokens, tokensSaturated, secondInput, secondRead, cacheHitRate] of cases) {
      const kpi = computeRequestKPI([row({ inputTokens: Number(input), cacheReadTokens: Number(read) }),
        row({ inputTokens: Number(secondInput), cacheReadTokens: Number(secondRead) })]);
      expect(kpi).toMatchObject({ totalTokens, tokensSaturated, cacheHitRate });
    }
  });
  it.each([[0, 0, 0], [1, 1, 1], [2, 1, 2], [19, 10, 19], [20, 10, 19], [21, 11, 20]])(
    '%i 条倒序样本取整均值与最近秩', (n, avg, p95) => {
      const items = Array.from({ length: n }, (_, i) => row({ ttftMs: n - i, totalDurationMs: n - i }));
      expect(computeRequestKPI(items)).toMatchObject({ totalRequests: n, avgTtftMs: avg, p95TtftMs: p95,
        avgDurationMs: avg, p95DurationMs: p95, maxDurationMs: n });
    },
  );

  it('仅终态参与错误率，混合费用单列未知数，分别剔除无效样本', () => {
    expect(requestStatus('')).toBe('unknown');
    expect(computeRequestKPI([
      row({ status: 'ok', inputTokens: 1, cacheCreationTokens: 2, hasCost: true, costUsd: 0.25, tokensPerSec: 2, ttftMs: 8 }),
      row({ status: 'error', inputTokens: -42, cacheReadTokens: 3, totalDurationMs: 3, tokensPerSec: 3 }),
      row({ status: 'rate_limited', outputTokens: 4 }), row({ status: '' }), row({ status: 'unknown' }),
    ])).toMatchObject({ totalRequests: 5, terminalRequests: 3, errorRequests: 2, errorRate: 2 / 3,
      hasCost: true, partialCost: true, totalCostUsd: 0.25, unknownCostRequests: 4,
      totalTokens: 10, cacheHitRate: 0.5, avgTokensPerSec: 2.5, avgTtftMs: 8, avgDurationMs: 3 });
  });

  it('无有效正样本或终态时返回零', () => {
    const items = [0, -1, NaN, Infinity].map(v => row({ status: '', ttftMs: v, totalDurationMs: v,
      inputTokens: v, cacheCreationTokens: v, cacheReadTokens: v, outputTokens: v, tokensPerSec: v,
      costUsd: Infinity, hasCost: true }));
    expect(computeRequestKPI(items)).toMatchObject({ avgTtftMs: 0, p95TtftMs: 0, avgDurationMs: 0,
      p95DurationMs: 0, maxDurationMs: 0, errorRate: 0, cacheHitRate: 0, totalTokens: 0,
      avgTokensPerSec: 0, hasCost: false, partialCost: false, unknownCostRequests: 4, totalCostUsd: 0 });
  });
});
