import { describe, expect, it } from 'vitest';
import type { LogEntry, RequestMetricView } from '../types/sidexis';
import {
  buildRequestsCSV,
  filterLogs,
  formatCost,
  formatCostWithCurrency,
  formatDuration,
  formatLatencyMs,
  formatPercent,
  formatTokPerSec,
  formatTokens,
  getContextLevelStyles,
} from './format';

describe('format 工具函数', () => {
  it('正确格式化 Token、百分比、费用与耗时', () => {
    expect(formatTokens(0)).toBe('0');
    expect(formatTokens(1500)).toBe('1.5K');
    expect(formatTokens(142_000)).toBe('142K');
    expect(formatTokens(1_000_000)).toBe('1.0M');

    expect(formatPercent(0)).toBe('0%');
    expect(formatPercent(Number.NaN)).toBe('0%');
    expect(formatPercent(0.724)).toBe('72%');

    expect(formatCost(0, false)).toBe('--');
    expect(formatCost(0.004, true)).toBe('<$0.01');
    expect(formatCost(1.456, true)).toBe('$1.46');

    expect(formatDuration(8_500)).toBe('8s');
    expect(formatDuration(75_000)).toBe('1m15s');
  });

  it('返回正确的三段上下文预警配色', () => {
    expect(getContextLevelStyles('green').bar).toContain('emerald');
    expect(getContextLevelStyles('yellow').bar).toContain('amber');
    expect(getContextLevelStyles('red').bar).toContain('rose');
  });

  it('支持快捷过滤胶囊与子 Agent 筛选叠加', () => {
    const logs: LogEntry[] = [
      { id: '1', kind: 'user_prompt', timestampMs: 1, title: '用户输入', summary: 'hi', isError: false },
      { id: '2', kind: 'tool_call', timestampMs: 2, subagentId: 'sub-1', title: 'Grep', summary: 'search', isError: false },
      { id: '3', kind: 'tool_result', timestampMs: 3, subagentId: 'sub-1', title: 'Grep 结果', summary: 'err', isError: true },
      { id: '4', kind: 'error', timestampMs: 4, title: 'API 重试', summary: '429', isError: true },
    ];

    expect(filterLogs(logs, 'all', null)).toHaveLength(4);
    expect(filterLogs(logs, 'tools', null).map((x) => x.id)).toEqual(['2', '3']);
    expect(filterLogs(logs, 'errors', null).map((x) => x.id)).toEqual(['3', '4']);
    expect(filterLogs(logs, 'errors', 'sub-1').map((x) => x.id)).toEqual(['3']);
  });

  it('正确格式化多币种费用、近似速度与隐私脱敏 CSV 导出', () => {
    expect(formatCostWithCurrency(1.0, true, 'CNY', 7.2)).toBe('¥7.20');
    expect(formatCostWithCurrency(1.0, false, 'CNY', 7.2)).toBe('--');
    expect(formatLatencyMs(0, true)).toBe('--');
    expect(formatLatencyMs(850, false)).toBe('850ms');
    expect(formatLatencyMs(1420, true)).toBe('~1.42s');
    expect(formatTokPerSec(68.4, false)).toBe('68.4 tok/s');
    expect(formatTokPerSec(42.1, true)).toBe('~42.1 tok/s');

    const rows: RequestMetricView[] = [
      {
        id: 'r1',
        sessionId: 's1',
        sessionName: 'C:\\Users\\alice\\secret-proj',
        source: 'claude',
        isSubagent: true,
        subagentId: 'sub1',
        subagentName: 'token sk-ant-1234567890abcdef',
        model: 'claude-sonnet-4-5',
        timestampMs: 1_700_000_000_000,
        totalDurationMs: 5000,
        ttftMs: 1000,
        ttftApproximate: false,
        tokensPerSec: 80,
        tokensPerSecApprox: false,
        inputTokens: 1000,
        cacheCreationTokens: 0,
        cacheReadTokens: 4000,
        outputTokens: 320,
        costUsd: 0.12,
        hasCost: true,
        status: 'ok',
      },
    ];

    const csvHidden = buildRequestsCSV(rows, {
      hideCost: true,
      privacyMode: true,
      currency: 'USD',
      exchangeRate: 7.2,
    });
    expect(csvHidden).not.toContain('alice');
    expect(csvHidden).not.toContain('sk-ant-1234567890');
    expect(csvHidden).not.toContain('费用(');
    expect(csvHidden).toContain('<user>');
    expect(csvHidden).toContain('[REDACTED]');

    const csvShown = buildRequestsCSV(rows, {
      hideCost: false,
      privacyMode: false,
      currency: 'CNY',
      exchangeRate: 7.2,
    });
    expect(csvShown).toContain('费用(CNY)');
    expect(csvShown).toContain('¥0.86');
  });
});
