import { act, fireEvent, render, screen } from '@testing-library/react';
import { expect, it, vi } from 'vitest';
import { EMPTY_SNAPSHOT } from '../types/sidexis';
import { SubscriptionSettings } from './SubscriptionSettings';
import { QuotaStrip } from './QuotaStrip';

it('仅展示可用登录，绑定刷新目标并允许取消', async () => {
  const provider = 'OpenAI / Codex';
  const subscriptions = [{provider, id:'a', account:'家庭', linked:true, plan:'plus'}];
  const login = vi.fn().mockResolvedValueOnce(undefined).mockImplementation(() => new Promise(() => {}));
  const cancel = vi.fn().mockResolvedValue(undefined);
  const original = window.go;
  window.go = {main:{App:{SubscriptionLogins:async () => [provider], LoginSubscription:login, CancelSubscriptionLogin:cancel}}};
  try {
    const view = render(<SubscriptionSettings config={{...EMPTY_SNAPSHOT.config,subscriptions}} update={vi.fn()}/>);
    const button = await screen.findByText(`${provider} 登录导入`);
    await act(async () => {fireEvent.click(button);});
    expect(login).toHaveBeenCalledWith(provider, '');
    expect(screen.queryByText('Claude 登录导入')).toBeNull();
    fireEvent.click(screen.getByLabelText('刷新订阅 家庭'));
    expect(login).toHaveBeenLastCalledWith(provider, 'a');
    fireEvent.click(screen.getByText('取消登录'));
    expect(cancel).toHaveBeenCalledOnce();
    view.rerender(<SubscriptionSettings config={{...EMPTY_SNAPSHOT.config,subscriptions,privacyMode:true}} update={vi.fn()}/>);
    expect(screen.queryByText(/plus|登录导入/)).toBeNull();
  } finally { window.go = original; }
});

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
