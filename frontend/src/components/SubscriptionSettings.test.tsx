import { act, fireEvent, render, screen } from '@testing-library/react';
import { expect, it, vi } from 'vitest';
import { EMPTY_SNAPSHOT } from '../types/sidexis';
import { SubscriptionSettings } from './SubscriptionSettings';
import { QuotaStrip } from './QuotaStrip';

it('反重力账号单独刷新和移除', async () => {
  const update = vi.fn().mockResolvedValue(null);
  const subscriptions = ['工作','家庭'].map(account => ({id:account, provider:'Antigravity', account}));
  render(<SubscriptionSettings config={{...EMPTY_SNAPSHOT.config, subscriptions}} update={update}/>);
  fireEvent.click(screen.getByLabelText('刷新订阅 工作'));
  expect(screen.getByLabelText('订阅平台')).toHaveValue('Antigravity');
  expect(screen.getByLabelText('账号别名')).toBeDisabled();
  fireEvent.change(screen.getByLabelText(/采集时间/), {target:{value:'2026-01-01T12:00'}});
  fireEvent.change(screen.getByLabelText('额度池名称'), {target:{value:'Gemini'}});
  fireEvent.change(screen.getByLabelText('剩余额度'), {target:{value:'0'}});
  await act(async () => { fireEvent.click(screen.getByText('确认刷新')); });
  expect(update.mock.calls[0][0].subscriptionChange.id).toBe('工作');
  expect(JSON.parse(update.mock.calls[0][0].subscriptionChange.document).pools[0].remaining).toBe(0);
  await act(async () => {fireEvent.click(screen.getByLabelText('移除订阅 家庭'));});
  expect(update).toHaveBeenLastCalledWith({subscriptionChange:{id:'家庭',remove:true}});
});

it('过期隐藏数值，未知与零独立显示', () => {
  const now = Date.now();
  const q = { id:'a', accountId:'x', provider:'Antigravity', account:'工作', name:'Gemini', shared:true, providerKind:'subscription', scope:'global', unit:'percent', ratio:1, used:100, remaining:0, limit:100, status:'ok', warnThreshold:.8, redThreshold:.95, updatedAtMs:now };
  render(<QuotaStrip quotas={[q,{...q,id:'b',remaining:88,expiresAtMs:now-1},{...q,id:'c',status:'unknown'}]} currency="USD" hideCost={false} exchangeRate={7} onRefresh={vi.fn()} onOpenSettings={vi.fn()}/>);
  fireEvent.click(screen.getByLabelText('展开全部额度'));
  const strip = screen.getByTestId('quota-strip');
  expect(strip).toHaveTextContent('共享');
  expect(strip).toHaveTextContent('剩余 0%');
  expect(strip).toHaveTextContent('已过期');
  expect(strip).not.toHaveTextContent('88%');
  expect(screen.getByText('未知')).toBeVisible();
});
