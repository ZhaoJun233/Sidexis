import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, expect, it, vi } from 'vitest';
import type { RequestMetricView, SessionView } from '../types/sidexis';
import { ContextMeter } from './ContextMeter';
import { LogStream } from './LogStream';
import { WideQueryPanel } from './WideQueryPanel';

afterEach(() => { cleanup(); vi.restoreAllMocks(); });

it.each([false, true])('累计 Token 饱和显示保守下界，退休后恢复精确值，隐私=%s', privacy => {
  const meter = (saturated: boolean) => <ContextMeter session={{ model: 'sonnet', context: {
    totalInputTokens: saturated ? Number.MAX_SAFE_INTEGER : 2000, tokensSaturated: saturated,
    ratio: 0, level: 'normal', currentTokens: 0, windowTokens: 200000, hasCost: true, estimatedCostUsd: 9,
  }} as SessionView} hideCost={false} privacyMode={privacy} onOpenPath={vi.fn()} onSetWindowOverride={vi.fn()} />;
  const view = render(meter(true));
  expect(screen.getByText('≥9P')).toBeVisible();
  expect(screen.getByTestId('cost-display')).toHaveTextContent('$9.00');
  view.rerender(meter(false));
  expect(screen.getByText('2.0K')).toBeVisible();
  expect(screen.queryByText(/≥/)).toBeNull();
});

for (const wide of [true, false]) {
  it.each(['同名', '异名', '不同请求号'])(`${wide ? '宽查询' : '紧凑明细'}：%s只展开选中行，重排跟随，移除后不复活`, mode => {
    const errors = vi.spyOn(console, 'error');
    const rows = ['a', 'b'].map((rowKey, i) => ({ rowKey, sessionId: 'shared', sessionName: '共享',
      id: mode === '不同请求号' ? rowKey : 'r', source: mode === '异名' ? rowKey : 'Codex',
      sourceKind: 'codex', timestampMs: 1700000000000, model: 'gpt-5', status: 'ok', inputTokens: 300 + i * 300,
      cacheCreationTokens: 0, cacheReadTokens: 0, outputTokens: 0, totalDurationMs: 100, ttftMs: 10,
    } as RequestMetricView));
    const props = { currency: 'USD', exchangeRate: 7.2, hideCost: true, privacyMode: false,
      onToggleCurrency: vi.fn(), onCollapseWide: vi.fn(), onQueryRequests: vi.fn(), onExportMetricsSummary: vi.fn() };
    const panel = (items: RequestMetricView[]) => wide ? <WideQueryPanel {...props} activeSessionRequests={items} /> :
      <LogStream logs={[]} requests={items} selectedSubagentId={null} onClearSubagentFilter={vi.fn()} onOpenPath={vi.fn()} />;
    const view = render(panel(rows));
    if (!wide) fireEvent.click(screen.getByText('请求明细'));
    const buttons = () => Array.from(view.container.querySelectorAll(`${wide ? '.sx-table' : '[data-testid="compact-requests-list"]'} button[aria-expanded]`));
    const states = () => buttons().map(button => button.getAttribute('aria-expanded'));
    fireEvent.click(buttons()[0]);
    expect(states()).toEqual(['true', 'false']);
    if (wide) {
      fireEvent.change(screen.getByLabelText('排序字段'), { target: { value: 'tokens' } });
      expect(states()).toEqual(['false', 'true']);
      fireEvent.change(screen.getByLabelText('按状态筛选'), { target: { value: 'ok' } });
    } else view.rerender(panel([...rows].reverse().map(row => ({ ...row }))));
    expect(states()).toEqual(['false', 'true']);
    view.rerender(panel([rows[wide ? 0 : 1]]));
    expect(states()).toEqual(['true']);
    view.rerender(panel([rows[wide ? 1 : 0]]));
    expect(states()).toEqual(['false']);
    view.rerender(panel(rows));
    expect(states()).toEqual(['false', 'false']);
    expect(errors.mock.calls.filter(args => /same key|unique.*key/i.test(String(args)))).toEqual([]);
  });
}
