import { act, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { expect, it, vi } from 'vitest';
import { EMPTY_SNAPSHOT, type QuotaItemView } from '../types/sidexis';
import { SubscriptionSettings } from './SubscriptionSettings';
import officialPools from '../utils/official-pools.json';
import App from '../App';

it('官方一键登录置顶展示，绑定刷新目标并允许取消，隐私模式隐藏', async () => {
  const provider = 'OpenAI / Codex';
  const subscriptions = [{ provider, id: 'a', account: '家庭', linked: true, plan: 'plus' }];
  const login = vi.fn().mockResolvedValueOnce(undefined).mockImplementation(() => new Promise(() => {}));
  const cancel = vi.fn().mockResolvedValue(undefined);
  const original = window.go;
  window.go = {
    main: {
      App: {
        SubscriptionLogins: async () => [provider],
        LoginSubscription: login,
        CancelSubscriptionLogin: cancel,
      },
    },
  };
  try {
    const view = render(
      <SubscriptionSettings config={{ ...EMPTY_SNAPSHOT.config, subscriptions }} update={vi.fn()} />,
    );
    const button = await screen.findByText(`${provider} 登录导入`);
    expect(screen.getByTestId('official-login-zone')).toBeInTheDocument();
    await act(async () => {
      fireEvent.click(button);
    });
    expect(login).toHaveBeenCalledWith(provider, '');
    expect(screen.queryByText('Claude 登录导入')).toBeNull();
    fireEvent.click(screen.getByLabelText('刷新订阅 家庭'));
    expect(login).toHaveBeenLastCalledWith(provider, 'a');
    fireEvent.click(screen.getByText('取消登录'));
    expect(cancel).toHaveBeenCalledOnce();
    view.rerender(
      <SubscriptionSettings
        config={{ ...EMPTY_SNAPSHOT.config, subscriptions, privacyMode: true }}
        update={vi.fn()}
      />,
    );
    expect(screen.queryByText(/plus|登录导入/)).toBeNull();
    expect(screen.getByTestId('subscription-privacy-notice')).toBeInTheDocument();
  } finally {
    window.go = original;
  }
});

it('手动账号支持行内快捷更新余量（免填采集时间与池名）和独立移除', async () => {
  const update = vi.fn().mockResolvedValue(null);
  const subscriptions = ['工作', '家庭'].map((account) => ({
    id: account,
    provider: 'Antigravity',
    account,
  }));
  const quotas: QuotaItemView[] = [
    {
      id: 'subscription:工作:0',
      accountId: '工作',
      provider: 'Antigravity',
      account: '工作',
      name: 'Gemini',
      models: 'Flash、Pro',
      shared: true,
      providerKind: 'subscription',
      scope: 'global',
      unit: 'percent',
      used: 40,
      limit: 100,
      remaining: 60,
      ratio: 0.4,
      warnThreshold: 0.8,
      redThreshold: 0.95,
      status: 'ok',
      updatedAtMs: Date.now() - 60_000,
    },
  ];
  render(
    <SubscriptionSettings
      config={{ ...EMPTY_SNAPSHOT.config, subscriptions }}
      quotas={quotas}
      update={update}
    />,
  );

  // 点击更新直接行内展开，仅修改剩余百分比与重置时间快捷项即可提交
  fireEvent.click(screen.getByLabelText('刷新订阅 工作'));
  expect(screen.getByTestId('quick-refresh-工作')).toBeInTheDocument();
  fireEvent.change(screen.getByLabelText('剩余额度'), { target: { value: '0' } });
  fireEvent.click(screen.getByRole('button', { name: '5小时后' }));
  await act(async () => {
    fireEvent.click(screen.getByRole('button', { name: '立即刷新' }));
  });

  expect(update.mock.calls[0][0].subscriptionChange.id).toBe('工作');
  const payload = JSON.parse(update.mock.calls[0][0].subscriptionChange.document);
  expect(payload.provider).toBe('Antigravity');
  expect(payload.account).toBe('工作');
  expect(payload.pools[0].pool).toBe('Gemini');
  expect(payload.pools[0].remaining).toBe(0);
  expect(payload.pools[0].shared).toBe(true);
  expect(payload.pools[0].resetAt).toMatch(/^\d{4}-\d{2}-\d{2}T/);

  await act(async () => {
    fireEvent.click(screen.getByLabelText('移除订阅 家庭'));
  });
  expect(update).toHaveBeenLastCalledWith({ subscriptionChange: { id: '家庭', remove: true } });
});

it('极简快速录入自动推荐别名与默认池名，并将多池/模型收纳至折叠区', async () => {
  const update = vi.fn().mockResolvedValue(null);
  render(
    <SubscriptionSettings
      config={{
        ...EMPTY_SNAPSHOT.config,
        subscriptions: [{ id: 's1', provider: 'Claude', account: '工作' }],
      }}
      autoOpenImport={true}
      update={update}
    />,
  );

  // 切换至已有「工作」的平台时自动建议「个人」
  fireEvent.change(screen.getByLabelText('订阅平台'), { target: { value: 'Claude' } });
  expect(screen.getByLabelText('账号别名')).toHaveValue('个人');

  // 默认不展开更多池设置，直接点 75% 与 24小时后 即可一键导入
  expect(screen.queryByLabelText('额度池名称')).toBeNull();
  fireEvent.click(screen.getByRole('button', { name: '75%' }));
  fireEvent.click(screen.getByRole('button', { name: '24小时后' }));
  await act(async () => {
    fireEvent.click(screen.getByRole('button', { name: '确认导入' }));
  });

  expect(update).toHaveBeenCalledTimes(1);
  const doc = JSON.parse(update.mock.calls[0][0].subscriptionChange.document);
  expect(doc.provider).toBe('Claude');
  expect(doc.account).toBe('个人');
  expect(doc.pools).toHaveLength(1);
  expect(doc.pools[0].pool).toBe('主额度池');
  expect(doc.pools[0].remaining).toBe(75);
  expect(doc.pools[0].resetAt).toMatch(/^\d{4}-\d{2}-\d{2}T/);
});

it('支持直接粘贴 JSON 导入、一键填入示例模板并给出人话错误提示', async () => {
  const update = vi.fn().mockResolvedValue(null);
  render(<SubscriptionSettings config={EMPTY_SNAPSHOT.config} update={update} />);

  fireEvent.click(screen.getByRole('button', { name: '导入 JSON' }));
  const textarea = screen.getByLabelText('粘贴订阅额度 JSON');

  // 粘贴非法 JSON：本地直接给出人话报错，不触发后端提交
  fireEvent.change(textarea, { target: { value: '{broken' } });
  fireEvent.click(screen.getByRole('button', { name: '解析并导入 JSON' }));
  expect(screen.getByTestId('subscription-error')).toHaveTextContent('JSON 格式有误');
  expect(update).not.toHaveBeenCalled();

  // 一键填入标准示例模板并成功提交
  fireEvent.click(screen.getByRole('button', { name: '填入示例模板' }));
  expect((textarea as HTMLTextAreaElement).value).toContain('"pools"');
  await act(async () => {
    fireEvent.click(screen.getByRole('button', { name: '解析并导入 JSON' }));
  });
  expect(update).toHaveBeenCalledTimes(1);
  expect(JSON.parse(update.mock.calls[0][0].subscriptionChange.document).pools[0].remaining).toBe(75);
});

it('无历史值没有进度，真实零仍然是有效余量', () => {
  const now = Date.now();
  const q = {
    id: 'a',
    accountId: 'x',
    provider: 'Antigravity',
    account: '工作',
    name: 'Gemini',
    shared: true,
    providerKind: 'subscription',
    scope: 'global',
    unit: 'percent',
    ratio: 1,
    used: 100,
    remaining: 0,
    limit: 100,
    status: 'ok',
    warnThreshold: 0.8,
    redThreshold: 0.95,
    updatedAtMs: now,
  };
  render(
    <App
      initialSnapshot={{
        ...EMPTY_SNAPSHOT,
        quotas: [q, { ...q, id: 'c', name: '没有余量', valueState: 'missing' }],
      }}
    />,
  );
  fireEvent.click(screen.getByLabelText('展开全部额度'));
  const strip = screen.getByTestId('quota-strip');
  expect(strip).toHaveTextContent('共享');
  expect(strip).toHaveTextContent('剩余 0%');
  expect(screen.getByRole('progressbar')).toHaveAttribute('aria-valuenow', '0');
  fireEvent.click(screen.getByRole('button', { name: /没有余量/ }));
  expect(strip).toHaveTextContent('暂无数据');
  expect(screen.queryByRole('progressbar')).toBeNull();
});

const expired: QuotaItemView = {
  id: 'pool', name: '小时', accountId: 'manual', account: '手动', provider: 'Claude', providerKind: 'subscription',
  unit: 'percent', scope: 'global', remaining: 88, limit: 100, used: 12, ratio: .12, warnThreshold: .8, redThreshold: .95,
  updatedAtMs: Date.now(), status: 'stale', freshness: 'expired', valueState: 'ratio', resetPassed: true,
};

it.each(['labelled', 'unlabelled'] as const)('官方协议 %s 池重排按原始身份保持选择', (kind) => {
  const snapshot = (step: number, collapsed: boolean) => ({ ...EMPTY_SNAPSHOT, config: { ...EMPTY_SNAPSHOT.config, collapsed },
    quotas: officialPools[kind][step].map(pool => ({ ...expired, ...pool, status: 'ok', freshness: 'fresh' as const, resetPassed: false })) });
  const view = render(<App initialSnapshot={snapshot(0, false)} />);
  fireEvent.click(screen.getByLabelText('展开全部额度'));
  fireEvent.click(screen.getByRole('button', { name: /17%/ }));
  for (const step of officialPools[kind].keys()) {
    view.rerender(<App initialSnapshot={snapshot(step, false)} />);
    expect(screen.getByTestId('quota-strip')).toHaveTextContent(step === 5 ? '当前仅预览' : '17%');
    view.rerender(<App initialSnapshot={snapshot(step, true)} />);
    expect(screen.getByTestId('collapsed-pill')).toHaveTextContent(step === 5 ? '暂无' : '17%');
  }
});

it('隐私投影缺省字段不污染额度名称和悬停提示', () => {
  const hour = { ...expired, ...officialPools.labelled[0][0], status: 'ok', freshness: 'fresh' as const, resetPassed: false,
    provider: '平台原名', source: '官方登录', account: 'alpha@example.invalid' };
  const hidden = { ...hour, provider: undefined, source: undefined, account: '账号 · 0123', name: '额度池' };
  const snapshot = (quotas: QuotaItemView[], collapsed = false, privacyMode = true) => ({ ...EMPTY_SNAPSHOT,
    config: { ...EMPTY_SNAPSHOT.config, privacyMode, collapsed }, quotas: [...quotas, { ...hidden, id: 'second', remaining: 8 }] });
  const view = render(<App initialSnapshot={snapshot([hour], false, false)} />);
  expect(screen.getByTestId('quota-strip')).toHaveTextContent('平台原名 · alpha@example.invalid');
  const check = (el: HTMLElement) => {
    for (const text of [el.textContent, el.title, ...Array.from(el.querySelectorAll('[title]'), node => node.getAttribute('title'))]) {
      expect(text ?? '').not.toMatch(/undefined|null|^\s*·|·\s*·|·\s*$|平台原名|官方登录|alpha|example.invalid|bravo|主窗口/m);
    }
  };
  view.rerender(<App initialSnapshot={snapshot([hidden])} />);
  check(screen.getByTestId('quota-strip'));
  fireEvent.click(screen.getByLabelText('展开全部额度'));
  check(screen.getByTestId('quota-strip'));
  fireEvent.click(screen.getByRole('button', { name: /17%/ }));
  for (const [pool, title] of [[hidden, '账号 · 0123 · 额度池 剩余 17%'], [{ ...hidden, freshness: 'expired' }, '上次余量'],
    [{ ...hidden, id: 'other' }, '所选额度池已移除']] as const) {
    view.rerender(<App initialSnapshot={snapshot([pool])} />);
    check(screen.getByTestId('quota-strip'));
    fireEvent.click(screen.getByLabelText('展开全部额度'));
    check(screen.getByTestId('quota-strip'));
    view.rerender(<App initialSnapshot={snapshot([pool], true)} />);
    const pill = screen.getByTestId('collapsed-pill');
    check(pill);
    expect(pill.title).toContain(title);
  }
});

it('手选池按身份保持，删除或过期不借用其他池的比例', () => {
  const hour: QuotaItemView = { ...expired, id: 'h', name: 'Hour', remaining: 17, status: 'ok', freshness: 'fresh', resetPassed: false };
  const week = { ...hour, id: 'w', name: 'Week', remaining: 86 };
  const head = { ...hour, id: 'n', name: 'New', remaining: 42 };
  const view = render(<App initialSnapshot={{ ...EMPTY_SNAPSHOT, quotas: [hour, week] }} />);
  fireEvent.click(screen.getByLabelText('展开全部额度'));
  fireEvent.click(screen.getByRole('button', { name: /Hour.*17%/ }));
  const pill = (quotas: QuotaItemView[]) => {
    view.rerender(<App initialSnapshot={{ ...EMPTY_SNAPSHOT, config: { ...EMPTY_SNAPSHOT.config, collapsed: true }, quotas }} />);
    return screen.getByTestId('collapsed-pill');
  };
  for (const pools of [[hour, week], [week, hour], [head, week, hour], [hour]]) expect(pill(pools)).toHaveTextContent('17%');
  expect(pill([week, { ...hour, freshness: 'expired' }])).toHaveTextContent('暂无');
  expect(pill([week])).toHaveTextContent('暂无');
  expect(screen.getByTestId('collapsed-pill').title).toContain('所选额度池已移除');
});

it('历史比例灰显，进度与胶囊悬停均明确为上次余量', () => {
  const snapshot = { ...EMPTY_SNAPSHOT, quotas: [expired] };
  const view = render(<App initialSnapshot={snapshot} />);
  expect(screen.getByText('88%').parentElement).toHaveClass('text-slate-300');
  expect(screen.getByText('已过期 · 点击刷新')).toBeVisible();
  expect(screen.getByText('重置窗口已过 · 待刷新')).toBeVisible();
  expect(screen.getByRole('progressbar', { name: '订阅上次剩余' })).toHaveAttribute('aria-valuenow', '88');
  const config = { ...snapshot.config, collapsed: true };
  view.rerender(<App initialSnapshot={{ ...snapshot, config }} />);
  expect(screen.getByTestId('collapsed-pill')).toHaveTextContent('暂无');
  expect(screen.getByTestId('collapsed-pill').title).toContain('订阅已过期（上次余量 88%）');
  view.rerender(<App initialSnapshot={{ ...snapshot, config, quotas: [{ ...expired, valueState: 'value_only' }] }} />);
  expect(screen.getByTestId('collapsed-pill').title).not.toContain('上次余量');
  view.rerender(<App initialSnapshot={{ ...snapshot, config, quotas: [expired, { ...expired, id: 'zero', remaining: 0, freshness: 'expiring', resetPassed: false }] }} />);
  expect(screen.getByTestId('pill-percent')).toHaveTextContent('0%');
});

it('混合队列先展示清单，取消后等待登录真正落定，逐池确认后才能刷新', async () => {
  const provider = 'Claude';
  const subscriptions = [
    { id: 'a', provider, account: '工作', linked: true },
    { id: 'unsupported', provider: 'Cursor', account: '家庭', linked: true },
    { id: 'b', provider, account: '备用', linked: true },
    { id: 'manual', provider, account: '手动' },
  ];
  let finish!: () => void;
  const login = vi.fn().mockImplementationOnce(() => new Promise<void>(resolve => { finish = resolve; })).mockResolvedValue(undefined);
  const cancel = vi.fn().mockResolvedValue(undefined);
  const update = vi.fn().mockResolvedValue(null);
  const original = window.go;
  window.go = { main: { App: { SubscriptionLogins: async () => [provider], LoginSubscription: login, CancelSubscriptionLogin: cancel } } };
  try {
    render(<SubscriptionSettings config={{ ...EMPTY_SNAPSHOT.config, subscriptions }} update={update}
      quotas={[expired, { ...expired, id: 'weekly', name: '每周', remaining: 72 }]} />);
    fireEvent.click(screen.getByText('一键逐个刷新'));
    expect(await screen.findByText(/当前构建不支持自动登录 · 已跳过/)).toBeVisible();
    expect(login).not.toHaveBeenCalled();
    fireEvent.click(screen.getByText('开始逐个刷新'));
    expect(login).toHaveBeenCalledWith(provider, 'a');
    await act(async () => fireEvent.click(screen.getByText('跳过')));
    expect(cancel).toHaveBeenCalledOnce();
    expect(login).toHaveBeenCalledOnce();
    await act(async () => finish());
    expect(login).toHaveBeenCalledTimes(2);
    expect(login).toHaveBeenLastCalledWith(provider, 'b');
    expect(screen.getByText('上次：72%')).toBeVisible();
    expect(screen.getByLabelText('每周 剩余额度')).toHaveValue(null);
    fireEvent.change(screen.getByLabelText('小时 剩余额度'), { target: { value: '0' } });
    expect(screen.getByText('立即刷新')).toBeDisabled();
    fireEvent.submit(screen.getByTestId('quick-refresh-manual'));
    expect(update).not.toHaveBeenCalled();
    fireEvent.click(screen.getAllByText('标为未知')[1]);
    await act(async () => fireEvent.click(screen.getByText('立即刷新')));
    expect(JSON.parse(update.mock.calls[0][0].subscriptionChange.document).pools.map((p: { remaining: number | null }) => p.remaining)).toEqual([0, null]);
    expect(screen.queryByText('跳过')).toBeNull();
  } finally { window.go = original; }
});

it('隐私切换取消授权，重建后不重放入口，旧回调不推进下一账号', async () => {
  const subscriptions = ['工作', '个人'].map(account => ({ id: account, account, provider: 'Claude', linked: true }));
  const config = { ...EMPTY_SNAPSHOT.config, subscriptions };
  let finish!: () => void;
  const login = vi.fn(() => new Promise<void>(resolve => { finish = resolve; }));
  const cancel = vi.fn().mockResolvedValue(undefined);
  const original = window.go;
  window.go = { main: { App: { SubscriptionLogins: async () => ['Claude'], LoginSubscription: login, CancelSubscriptionLogin: cancel } } };
  try {
    const props = { config, initialRefreshAccountId: '工作', update: vi.fn() };
    const view = render(<SubscriptionSettings {...props} />);
    await waitFor(() => expect(screen.getByText('开始逐个刷新')).toBeEnabled());
    expect(login).not.toHaveBeenCalled();
    fireEvent.click(screen.getByText('开始逐个刷新'));
    view.rerender(<SubscriptionSettings {...props} config={{ ...config, privacyMode: true }} />);
    expect(cancel).toHaveBeenCalledOnce();
    await act(async () => view.rerender(<SubscriptionSettings {...props} />));
    await act(async () => finish());
    expect(screen.queryByText('开始逐个刷新')).toBeNull();
    expect(screen.queryByText('跳过')).toBeNull();
    expect(login).toHaveBeenCalledOnce();
  } finally { window.go = original; }
});

it('切换重启占位账号清空草稿，JSON 必须匹配目标', async () => {
  const subscriptions = ['工作', '个人'].map(account => ({ id: account, account, provider: 'Claude' }));
  const update = vi.fn().mockResolvedValue(null);
  render(<SubscriptionSettings config={{ ...EMPTY_SNAPSHOT.config, subscriptions }} quotas={[{ ...expired, accountId: '工作', name: '待刷新', valueState: 'missing' }]} update={update} />);
  fireEvent.click(screen.getByLabelText('刷新订阅 工作'));
  expect(screen.getByLabelText('额度池名称')).toHaveValue('主额度池');
  fireEvent.click(screen.getByText('粘贴 / 文件 JSON'));
  fireEvent.click(screen.getByText('填入示例模板'));
  const text = (screen.getByLabelText('粘贴订阅额度 JSON') as HTMLTextAreaElement).value;
  fireEvent.click(screen.getByLabelText('刷新订阅 个人'));
  fireEvent.click(screen.getByText('粘贴 / 文件 JSON'));
  expect(screen.getByLabelText('粘贴订阅额度 JSON')).toHaveValue('');
  fireEvent.change(screen.getByLabelText('粘贴订阅额度 JSON'), { target: { value: text } });
  fireEvent.click(screen.getByText('解析并刷新 JSON'));
  expect(update).not.toHaveBeenCalled();
  expect(screen.getByRole('alert')).toHaveTextContent('不一致');
  fireEvent.click(screen.getByText('填入示例模板'));
  fireEvent.click(screen.getByText('解析并刷新 JSON'));
  await waitFor(() => expect(update.mock.calls[0][0].subscriptionChange.id).toBe('个人'));
});
