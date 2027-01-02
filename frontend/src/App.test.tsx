import { act, fireEvent, render, screen } from '@testing-library/react';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import App from './App';
import { EMPTY_SNAPSHOT, type AppSnapshot } from './types/sidexis';

// jsdom 31 仅接受编号为 1 的鼠标指针捕获，合成事件默认编号为 0。
const mousePointer = { pointerType: 'mouse', pointerId: 1 };

function buildRichSnapshot(overrides?: Partial<AppSnapshot>): AppSnapshot {
  const longText = 'A'.repeat(4205);
  return {
    ...EMPTY_SNAPSHOT,
    generatedAtMs: 1_700_000_000_000,
    activeSessionId: 'sess-1',
    pinned: false,
    mockActive: true,
    sessions: [
      {
        id: 'sess-1',
        source: 'mock',
        name: 'Sidexis 侧边栏开发',
        projectPath: 'C:\\Users\\dev\\Sidexis',
        model: 'claude-sonnet-4-5',
        status: 'active',
        contextRatio: 0.84,
        alertLevel: 'redline',
        runningSubagents: 1,
        updatedAtMs: 1_700_000_000_000,
      },
      {
        id: 'sess-2',
        source: 'mock',
        name: '后台压测会话',
        projectPath: 'D:\\Users\\dev\\bench',
        model: 'custom-relay/unknown',
        status: 'idle',
        contextRatio: 0.22,
        alertLevel: 'error',
        runningSubagents: 0,
        updatedAtMs: 1_699_999_000_000,
      },
    ],
    activeSession: {
      id: 'sess-1',
      source: 'mock',
      name: 'Sidexis 侧边栏开发',
      projectPath: 'C:\\Users\\dev\\Sidexis',
      logPath: 'C:\\Users\\dev\\.claude\\projects\\Sidexis\\sess-1.jsonl',
      model: 'claude-sonnet-4-5',
      status: 'active',
      startedAtMs: 1_699_999_500_000,
      updatedAtMs: 1_700_000_000_000,
      context: {
        currentTokens: 168_000,
        windowTokens: 200_000,
        ratio: 0.84,
        level: 'red',
        warnThreshold: 0.65,
        redThreshold: 0.8,
        totalInputTokens: 90_000,
        totalOutputTokens: 12_000,
        totalCacheCreationTokens: 20_000,
        totalCacheReadTokens: 110_000,
        cacheHitRate: 0.5,
        estimatedCostUsd: 0.42,
        hasCost: true,
        compactCount: 1,
        windowOverride: 0,
      },
      subagents: [
        {
          id: 'sub-explore',
          name: '扫描日志 Schema',
          agentType: 'Explore',
          model: 'claude-haiku-4-5',
          actionSummary: 'Grep: compact_boundary',
          spawnDepth: 1,
          isAsync: true,
          status: 'waiting_permission',
          startedAtMs: 1_699_999_980_000,
          updatedAtMs: 1_700_000_000_000,
          durationMs: 20_000,
          archived: false,
        },
        {
          id: 'sub-err',
          name: '边界单测任务',
          agentType: 'Verify',
          model: 'claude-sonnet-4-5',
          actionSummary: '检测到构建异常',
          spawnDepth: 2,
          isAsync: true,
          status: 'error',
          startedAtMs: 1_699_999_950_000,
          updatedAtMs: 1_700_000_000_000,
          durationMs: 50_000,
          archived: false,
        },
      ],
      archivedSubagents: [
        {
          id: 'sub-done',
          name: '历史归档子任务',
          agentType: 'Explore',
          actionSummary: '已完成',
          spawnDepth: 1,
          isAsync: true,
          status: 'completed',
          startedAtMs: 1_699_999_000_000,
          updatedAtMs: 1_699_999_040_000,
          finishedAtMs: 1_699_999_040_000,
          durationMs: 40_000,
          archived: true,
        },
      ],
      logs: [
        {
          id: 'log-1',
          kind: 'tool_call',
          timestampMs: 1_699_999_990_000,
          subagentId: 'sub-explore',
          subagentName: '扫描日志 Schema',
          title: 'Grep',
          summary: '搜索 compact_boundary',
          detail: longText,
          rawPayload: longText,
          toolName: 'Grep',
          isError: false,
        },
        {
          id: 'log-2',
          kind: 'compact',
          timestampMs: 1_699_999_995_000,
          title: '上下文压缩分割线',
          summary: '已压缩',
          isError: false,
        },
        {
          id: 'log-3',
          kind: 'error',
          timestampMs: 1_700_000_000_000,
          title: 'API 重试 (1/5)',
          summary: '429 Too Many Requests',
          detail: '{"status":429}',
          rawPayload: '{"status":429}',
          isError: true,
        },
      ],
      pendingPermissionCount: 1,
      errorCount: 1,
    },
    ...overrides,
  };
}

describe('Sidexis 前端核心交互', () => {
  beforeEach(() => {
    window.go = {
      main: {
        App: {
          SetMockMode: vi.fn().mockResolvedValue(undefined),
          ToggleCollapsed: vi.fn().mockResolvedValue(true),
          ToggleWideMode: vi.fn().mockResolvedValue(true),
          SetWideMode: vi.fn().mockResolvedValue(false),
          RefreshQuotas: vi.fn().mockResolvedValue(undefined),
          QueryRequests: vi.fn().mockResolvedValue({
            range: 'today',
            generatedAtMs: 1_700_000_000_000,
            kpi: {
              totalRequests: 2,
              totalCostUsd: 0.25,
              hasCost: true,
              avgTtftMs: 900,
              p95TtftMs: 1200,
              avgDurationMs: 6000,
              avgTokensPerSec: 75,
              cacheHitRate: 0.7,
              totalTokens: 50_000,
            },
            items: [],
          }),
          UpdateConfig: vi.fn().mockResolvedValue({}),
          DismissSubagentError: vi.fn().mockResolvedValue(undefined),
        },
      },
    };
  });

  it('无活跃会话时展示空状态并支持一键开启 Mock 演示', () => {
    render(<App initialSnapshot={EMPTY_SNAPSHOT} />);
    const btn = screen.getByRole('button', { name: /开启 Mock 演示回放/ });
    fireEvent.click(btn);
    expect(window.go?.main?.App?.SetMockMode).toHaveBeenCalledWith(true);
  });

  it('展开态正确渲染红线水位、费用隐藏与后台异常红点', () => {
    const snap = buildRichSnapshot();
    const { rerender } = render(<App initialSnapshot={snap} />);

    expect(screen.getByTestId('context-percent')).toHaveTextContent('84%');
    expect(screen.getByTestId('context-progress-bar').className).toContain('bg-rose-500');
    expect(screen.getByTestId('cost-display')).toHaveTextContent('$0.42');
    expect(screen.getByTestId('bg-alert-dot')).toBeInTheDocument();
    expect(screen.getByTestId('compact-divider')).toBeInTheDocument();

    // 开启隐藏费用后费用行不再渲染
    const hiddenCostSnap = buildRichSnapshot({
      config: { ...EMPTY_SNAPSHOT.config, hideCost: true },
    });
    rerender(<App initialSnapshot={hiddenCostSnap} />);
    expect(screen.queryByTestId('cost-display')).not.toBeInTheDocument();
  });

  it('支持子 Agent 卡片联动过滤日志、归档抽屉与手风琴超长展开', () => {
    render(<App initialSnapshot={buildRichSnapshot()} />);

    // 点击子 Agent 卡片后仅保留关联日志，隐藏无关报错节点
    fireEvent.click(screen.getByText('扫描日志 Schema'));
    expect(screen.getByText('搜索 compact_boundary')).toBeInTheDocument();
    expect(screen.queryByText('429 Too Many Requests')).not.toBeInTheDocument();

    // 点击日志条展开手风琴，超长文本默认截断并提供“展开全部”按钮
    fireEvent.click(screen.getByText('搜索 compact_boundary'));
    expect(screen.getByText(/已截断，共 4205 字符/)).toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: '展开全部' }));
    expect(screen.queryByText(/已截断/)).not.toBeInTheDocument();

    // 展开已归档抽屉可见归档子 Agent
    fireEvent.click(screen.getByRole('button', { name: /已归档 \(1\)/ }));
    expect(screen.getByText('历史归档子任务')).toBeInTheDocument();
  });

  it('支持智能滚动锁定：上滑暂停滚底并浮现回到底部按钮', () => {
    render(<App initialSnapshot={buildRichSnapshot()} />);
    const container = screen.getByTestId('log-scroll-container');

    Object.defineProperty(container, 'scrollHeight', { value: 600, configurable: true });
    Object.defineProperty(container, 'clientHeight', { value: 200, configurable: true });
    Object.defineProperty(container, 'scrollTop', { value: 100, writable: true, configurable: true });

    fireEvent.scroll(container);
    expect(screen.getByTestId('scroll-to-bottom-btn')).toBeInTheDocument();

    fireEvent.click(screen.getByTestId('scroll-to-bottom-btn'));
    expect(screen.queryByTestId('scroll-to-bottom-btn')).not.toBeInTheDocument();
  });

  it('标题和空白可以抓取，交互控件保留点击和滚动', () => {
    const invoke = vi.fn();
    window.WailsInvoke = invoke;
    const { container } = render(<App initialSnapshot={buildRichSnapshot()} />);
    for (const target of [screen.getByText('Sidexis'), container.querySelector('main')!, screen.getByLabelText('锁定会话')]) {
      fireEvent.pointerDown(target, { ...mousePointer, button: 0, buttons: 1, screenX: 10, screenY: 10 });
      fireEvent.pointerMove(target, { ...mousePointer, buttons: 1, screenX: 30, screenY: 20 });
      fireEvent.pointerUp(target, mousePointer);
      fireEvent.wheel(target, { deltaY: 40 });
    }
    expect(invoke.mock.calls).toEqual([['drag'], ['drag']]);
    delete window.WailsInvoke;
  });

  it('主卡按账号切换，选中池在折叠后延续，过期后胶囊明确回退上下文', () => {
    const q = { id: 'pool1', providerKind: 'subscription', accountId: 'a', account: '工作', provider: 'Claude',
      source: '用户导入', name: '每周', scope: 'global', unit: 'percent', used: 43, remaining: 57, limit: 100,
      ratio: .43, warnThreshold: .8, redThreshold: .95, status: 'ok', updatedAtMs: Date.now() };
    const weekly = { ...q, id: 'pool2', name: '每月', remaining: 28, used: 72, ratio: .72 };
    const snapshot = buildRichSnapshot({ quotas: [q, weekly, { ...q, id: 'pool3', accountId: 'b', account: '个人' }] });
    const { rerender } = render(<App initialSnapshot={snapshot}/>);
    expect(screen.getByText('1/2 账号')).toBeVisible();
    fireEvent.click(screen.getByTitle('下一个账号'));
    expect(screen.getByText('Claude · 个人')).toBeVisible();
    fireEvent.click(screen.getByLabelText('展开全部额度'));
    fireEvent.click(screen.getByText('每月'));
    expect(screen.getByRole('progressbar', {name: '订阅剩余'})).toHaveAttribute('aria-valuenow', '28');
    const collapsed = { ...snapshot, config: { ...snapshot.config, collapsed: true } };
    rerender(<App initialSnapshot={collapsed}/>);
    expect(screen.getByTestId('pill-percent')).toHaveTextContent('28%');
    rerender(<App initialSnapshot={{...collapsed, quotas: [q, {...weekly, resetAtMs: Date.now() - 1}]}}/>);
    expect(screen.getByTestId('collapsed-pill')).toHaveTextContent('上下文');
    expect(screen.getByTestId('pill-percent')).toHaveTextContent('84%');
    rerender(<App initialSnapshot={{...snapshot, quotas: [q]}}/>);
    expect(screen.getByRole('progressbar', {name: '订阅剩余'})).toHaveAttribute('aria-valuenow', '57');
  });

  it('仅有第三方余额时提示导入，无会话胶囊不显示余额百分比', () => {
    const snapshot = {...EMPTY_SNAPSHOT, quotas: [{ id: 'api', providerKind: 'new_api', name: '独立余额',
      unit: 'usd', scope: 'global', used: 8, remaining: 92, limit: 100, ratio: .08, status: 'ok',
      warnThreshold: .8, redThreshold: .95, updatedAtMs: Date.now() }]};
    const {rerender} = render(<App initialSnapshot={snapshot}/>);
    expect(screen.getByText('尚未导入订阅')).toBeVisible();
    expect(screen.queryByRole('progressbar', {name: '订阅剩余'})).toBeNull();
    fireEvent.click(screen.getByLabelText('展开全部额度'));
    expect(screen.getByText(/第三方余额 · New API/)).toBeVisible();
    rerender(<App initialSnapshot={{ ...snapshot, config: {...snapshot.config, collapsed: true} }}/>);
    expect(screen.getByTestId('pill-percent')).toHaveTextContent('--');
  });

  it('折叠胶囊态展示核心 4 信号且点击触发恢复展开', () => {
    const collapsedSnap = buildRichSnapshot({
      config: { ...EMPTY_SNAPSHOT.config, collapsed: true, dnd: true },
    });
    render(<App initialSnapshot={collapsedSnap} />);

    expect(screen.getByTestId('pill-percent')).toHaveTextContent('84%');
    expect(screen.getByTestId('pill-subagent-badge')).toHaveTextContent('1');
    expect(screen.getByTestId('pill-dnd-dot')).toHaveAttribute('title', '勿扰静音已开启');

    const target = screen.getByTestId('pill-percent');
    const dragPill = vi.fn();
    window.go!.main!.App!.DragPill = dragPill;
    fireEvent.pointerDown(target, { ...mousePointer, button: 0, buttons: 1, screenX: 10, screenY: 10 });
    fireEvent.pointerMove(target, { ...mousePointer, buttons: 1, screenX: 17, screenY: 18 });
    fireEvent.pointerUp(target, mousePointer);
    fireEvent.click(target, { detail: 1 });
    expect(dragPill).toHaveBeenCalledOnce();
    expect(window.go?.main?.App?.ToggleCollapsed).not.toHaveBeenCalled();
    fireEvent.pointerDown(target, { ...mousePointer, button: 0, buttons: 1, screenX: 10, screenY: 10 });
    fireEvent.pointerMove(target, { ...mousePointer, buttons: 1, screenX: 11, screenY: 11 });
    fireEvent.pointerUp(target, mousePointer);
    fireEvent.click(target, { detail: 1 });
    delete window.WailsInvoke;
    expect(window.go?.main?.App?.ToggleCollapsed).toHaveBeenCalledTimes(1);
  });

  it('水位变化保留累计值，且窗口覆盖和定位使用当前会话', () => {
    const snapshot = buildRichSnapshot();
    const bridge = window.go!.main!.App!;
    bridge.SetSessionWindowOverride = vi.fn().mockResolvedValue(undefined);
    bridge.OpenPathInExplorer = vi.fn().mockResolvedValue(undefined);
    const { rerender } = render(<App initialSnapshot={snapshot} />);
    expect(screen.getByText('232K')).toBeVisible();
    for (const [level, ratio, label] of [['green', .64, '安全区间'], ['yellow', .65, '注意水位'], ['red', .8, '临近压缩']] as const) {
      const session = snapshot.activeSession!;
      rerender(<App initialSnapshot={{ ...snapshot, activeSession: { ...session, context: { ...session.context, level, ratio } } }} />);
      expect(screen.getByText(label)).toBeVisible();
      expect(screen.getByTestId('context-progress-bar')).toHaveStyle({ width: `${ratio * 100}%` });
    }
    fireEvent.click(screen.getByLabelText('调整当前会话窗口'));
    fireEvent.click(screen.getByRole('button', { name: '128K' }));
    expect(bridge.SetSessionWindowOverride).toHaveBeenCalledWith('sess-1', 128000);
    fireEvent.click(screen.getByLabelText('定位会话目录'));
    expect(bridge.OpenPathInExplorer).toHaveBeenCalledWith(snapshot.activeSession!.id, 'log');
  });

  it('隐私推送清空展开态，拒绝旧首屏和旧代次推送，禁止复制明细', async () => {
    const initial = buildRichSnapshot();
    let resolve!: (snapshot: AppSnapshot) => void;
    let push!: (snapshot: AppSnapshot) => void;
    window.go!.main!.App!.GetSnapshot = () => new Promise(done => { resolve = done; });
    window.runtime = { EventsOn: (_, callback) => { push = callback; return () => {}; } };
    try {
      render(<App initialSnapshot={initial} />);
      fireEvent.click(screen.getByText('429 Too Many Requests'));
      expect(screen.getByRole('button', {name:'复制'})).toBeVisible();
      const privateSnap = { ...initial, viewGeneration: 1, config: { ...initial.config, privacyMode: true } };
      act(() => push(privateSnap));
      await act(async () => resolve(initial));
      act(() => push(initial));
      expect(screen.queryByRole('button', {name:'复制'})).toBeNull();
      fireEvent.click(screen.getByText('429 Too Many Requests'));
      expect(screen.queryByRole('button', {name:'复制'})).toBeNull();
      act(() => push({...privateSnap, wideMode: true}));
      expect(screen.getByRole('button', {name:'复制 CSV'})).toBeDisabled();
    } finally { delete window.runtime; }
  });

  it('宽查询传递快照代次，设置页使用全范围，隐私时禁止导出', async () => {
    const exportSummary = vi.fn().mockRejectedValue(new Error('测试中不下载'));
    window.go!.main!.App!.ExportMetricsSummary = exportSummary;
    const snap = buildRichSnapshot({ wideMode: true, viewGeneration: 27 });
    const view = render(<App initialSnapshot={snap} />);
    const clickExport = async () => { await act(async () => fireEvent.click(screen.getByRole('button', {name:'导出指标摘要'}))); };
    await clickExport();
    expect(exportSummary).toHaveBeenCalledWith(expect.objectContaining({mode:'filtered',range:'current',snapshotGeneration:27,format:'json'}));
    await act(async () => { fireEvent.click(screen.getByRole('button',{name:'打开设置'})); });
    fireEvent.click(screen.getByRole('tab',{name:'同步与高级'}));
    expect(screen.getByText('全范围摘要（不含界面筛选）')).toBeVisible();
    await clickExport();
    expect(exportSummary).toHaveBeenLastCalledWith({mode:'full',range:'current',format:'json'});
    await act(async () => { view.rerender(<App initialSnapshot={{...snap,viewGeneration:28,config:{...snap.config,privacyMode:true}}}/>); });
    expect(screen.getByRole('button',{name:'导出指标摘要'})).toBeDisabled();
    expect(exportSummary).toHaveBeenCalledTimes(2);
  });

  it('隐私刷新仍请求本地预算并显示后端反馈', async () => {
    const message = '隐私模式下仅请求刷新本地预算，已跳过外部余额查询';
    window.go!.main!.App!.RefreshQuotas = vi.fn().mockResolvedValue(message);
    const snapshot = buildRichSnapshot({config:{...EMPTY_SNAPSHOT.config, privacyMode:true}, quotas:[{
      id:'budget', providerKind:'local_budget', name:'预算', scope:'global', unit:'usd', remaining:8, used:2, limit:10, ratio:.2,
      warnThreshold:.8, redThreshold:.95, status:'ok', updatedAtMs:Date.now(),
    }]});
    render(<App initialSnapshot={snapshot}/>);
    fireEvent.click(screen.getByLabelText('展开全部额度'));
    fireEvent.click(screen.getByLabelText('刷新额度'));
    expect(await screen.findByText(message)).toBeVisible();
    expect(window.go!.main!.App!.RefreshQuotas).toHaveBeenCalledOnce();
  });

  it('日志详情排版不改变复制原文，剪贴板拒绝时不显示成功', async () => {
    const writeText = vi.fn().mockRejectedValueOnce(new Error('拒绝')).mockResolvedValue(undefined);
    vi.stubGlobal('navigator', { clipboard: { writeText } });
    try {
      render(<App initialSnapshot={buildRichSnapshot()} />);
      fireEvent.click(screen.getByText('429 Too Many Requests'));
      fireEvent.click(screen.getByRole('button', { name: '复制' }));
      const failure = await screen.findByText('复制失败');
      expect(writeText).toHaveBeenCalledWith('{"status":429}');
      fireEvent.click(failure);
      expect(await screen.findByText('已复制')).toBeVisible();
    } finally {
      vi.unstubAllGlobals();
    }
  });

  it('支持在 320px 面板内切换设置分段导航并修改主题与背景', async () => {
    render(<App initialSnapshot={buildRichSnapshot()} />);
    fireEvent.click(screen.getByRole('button', { name: '打开设置' }));
    expect(screen.getByText('偏好设置')).toBeInTheDocument();
    expect(screen.getByTestId('settings-panel-subscriptions')).toBeInTheDocument();

    // 切到「外观」分组切换主题与背景模式
    fireEvent.click(screen.getByRole('tab', { name: '外观' }));
    expect(screen.getByTestId('settings-panel-appearance')).toBeInTheDocument();

    fireEvent.click(screen.getByRole('button', { name: '浅色' }));
    expect(window.go?.main?.App?.UpdateConfig).toHaveBeenCalledWith({ theme: 'light' });
    fireEvent.click(screen.getByRole('button', { name: '透明玻璃' }));
    expect(window.go?.main?.App?.UpdateConfig).toHaveBeenCalledWith({ backdropMode: 'glass' });
    fireEvent.click(screen.getByRole('button', { name: '不透明' }));
    expect(window.go?.main?.App?.UpdateConfig).toHaveBeenCalledWith({ backdropMode: 'solid' });
    expect(await screen.findByText('背景模式已切换')).toBeInTheDocument();
  });

  it('展开壳体与折叠胶囊均正确透传主题与玻璃背景属性', () => {
    const lightGlass = buildRichSnapshot({
      config: { ...EMPTY_SNAPSHOT.config, theme: 'light', backdropMode: 'glass', collapsed: false },
    });
    const { rerender } = render(<App initialSnapshot={lightGlass} />);
    const shell = screen.getByTestId('sidexis-shell');
    expect(shell).toHaveAttribute('data-theme', 'light');
    expect(shell).toHaveAttribute('data-backdrop', 'glass');

    rerender(
      <App
        initialSnapshot={{
          ...lightGlass,
          config: { ...lightGlass.config, collapsed: true },
        }}
      />,
    );
    const pill = screen.getByTestId('collapsed-pill');
    expect(pill).toHaveAttribute('data-theme', 'light');
    expect(pill).toHaveAttribute('data-backdrop', 'glass');
  });

  it('主界面空态与过期刷新支持一步直达对应设置分组与录入面板', async () => {
    // 1. 额度空态点击「导入订阅账号」直接打开设置并展开快速录入面板
    const emptyWithDiscovery: AppSnapshot = {
      ...EMPTY_SNAPSHOT,
      discoverySummary: { pendingImportCount: 2, scannedAtMs: 1_700_000_000_000 },
    };
    const { unmount } = render(<App initialSnapshot={emptyWithDiscovery} />);
    await act(async () => {
      fireEvent.click(screen.getByRole('button', { name: /导入订阅账号/ }));
    });
    expect(screen.getByTestId('settings-panel-subscriptions')).toBeInTheDocument();
    expect(screen.getByTestId('subscription-import-panel')).toBeInTheDocument();

    // 返回空态后点击「发现本机工具（2）」一步直达「工具」分组
    fireEvent.click(screen.getByRole('button', { name: /返回观测面板/ }));
    await act(async () => {
      fireEvent.click(screen.getByRole('button', { name: /发现本机工具（2）/ }));
    });
    expect(screen.getByTestId('settings-panel-tools')).toBeInTheDocument();
    unmount();

    // 2. 过期手动订阅点击「去刷新」一步直达该账号的行内快捷刷新面板
    const expiredSnap: AppSnapshot = {
      ...EMPTY_SNAPSHOT,
      config: {
        ...EMPTY_SNAPSHOT.config,
        subscriptions: [{ id: 'sub-exp', provider: 'Claude', account: '工作' }],
      },
      quotas: [
        {
          id: 'subscription:sub-exp:0',
          accountId: 'sub-exp',
          provider: 'Claude',
          account: '工作',
          name: '主额度池',
          providerKind: 'subscription',
          scope: 'global',
          unit: 'percent',
          used: 50,
          limit: 100,
          remaining: 50,
          ratio: 0.5,
          warnThreshold: 0.8,
          redThreshold: 0.95,
          status: 'ok',
          updatedAtMs: Date.now() - 3_600_000,
          expiresAtMs: Date.now() - 1000,
        },
      ],
    };
    render(<App initialSnapshot={expiredSnap} />);
    await act(async () => {
      fireEvent.click(screen.getByRole('button', { name: '去刷新' }));
    });
    expect(screen.getByTestId('settings-panel-subscriptions')).toBeInTheDocument();
    expect(screen.getByTestId('quick-refresh-sub-exp')).toBeInTheDocument();
  });

  it('紧凑态展示额度条、底部请求明细切换与速度概览，宽查询态支持主/子任务筛选', () => {
    const rich = buildRichSnapshot({
      quotas: [
        {
          id: 'q-main',
          accountId: 'codex-demo',
          provider: 'OpenAI / Codex',
          account: '工作',
          name: 'Codex 5h 额度',
          scope: 'mock',
          providerKind: 'subscription',
          unit: 'percent',
          used: 82,
          limit: 100,
          remaining: 18,
          ratio: 0.82,
          warnThreshold: 0.8,
          redThreshold: 0.95,
          status: 'warn',
          updatedAtMs: 1_700_000_000_000,
        },
        {
          id: 'q-budget',
          name: '全局日预算',
          scope: 'global',
          providerKind: 'local_budget',
          unit: 'usd',
          used: 4.5,
          limit: 15,
          remaining: 10.5,
          ratio: 0.3,
          warnThreshold: 0.8,
          redThreshold: 0.95,
          status: 'ok',
          updatedAtMs: 1_700_000_000_000,
        },
      ],
    });
    if (rich.activeSession) {
      rich.activeSession.speed = {
        requestCount: 2,
        avgTtftMs: 900,
        p95TtftMs: 1150,
        avgDurationMs: 8500,
        avgTokensPerSec: 72.5,
        lastTokensPerSec: 65.0,
        lastTokensApprox: true,
        lastTtftMs: 0,
        lastTtftApprox: true,
        lastTotalDurationMs: 10_000,
      };
      rich.activeSession.requests = [
        {
          id: 'req-main',
          sessionId: 'sess-1',
          sessionName: 'Sidexis 侧边栏开发',
          source: 'mock',
          isSubagent: false,
          model: 'claude-sonnet-4-5',
          timestampMs: 1_700_000_000_000,
          totalDurationMs: 12_000,
          ttftMs: 1150,
          ttftApproximate: false,
          thinkingMs: 2500,
          toolStreamMs: 1400,
          tokensPerSec: 88.2,
          tokensPerSecApprox: false,
          inputTokens: 10_000,
          cacheCreationTokens: 0,
          cacheReadTokens: 30_000,
          outputTokens: 1000,
          costUsd: 0.054,
          hasCost: true,
          status: 'ok',
        },
        {
          id: 'req-sub',
          sessionId: 'sess-1',
          sessionName: 'Sidexis 侧边栏开发',
          source: 'mock',
          subagentId: 'sub-explore',
          subagentName: '扫描日志 Schema',
          isSubagent: true,
          model: 'custom-relay/unknown-neon',
          timestampMs: 1_700_000_005_000,
          totalDurationMs: 4000,
          ttftMs: 0,
          ttftApproximate: true,
          tokensPerSec: 50.0,
          tokensPerSecApprox: true,
          inputTokens: 4000,
          cacheCreationTokens: 0,
          cacheReadTokens: 0,
          outputTokens: 200,
          costUsd: 0,
          hasCost: false,
          status: 'ok',
        },
      ];
    }

    const { rerender } = render(<App initialSnapshot={rich} />);
    expect(screen.getByTestId('quota-strip')).toHaveTextContent('Codex 5h 额度');
    // 多条规则支持一键展开查看全部
    fireEvent.click(screen.getByRole('button', { name: '展开全部额度' }));
    expect(screen.getByTestId('quota-strip')).toHaveTextContent('全局日预算');

    // 底部抽屉支持切换至「请求明细」
    fireEvent.click(screen.getByRole('button', { name: /请求明细/ }));
    expect(screen.getByTestId('compact-requests-list')).toHaveTextContent('unknown-neon');

    // 切换至 ~560px 宽查询面板并验证「仅主会话」过滤子任务
    rerender(<App initialSnapshot={{ ...rich, wideMode: true }} />);
    expect(screen.getByTestId('wide-query-panel')).toBeInTheDocument();
    expect(screen.getByTestId('wide-query-panel')).toHaveTextContent('unknown-neon');
    fireEvent.change(screen.getByLabelText('按层级筛选'), { target: { value: 'main' } });
    expect(screen.getByTestId('wide-query-panel')).not.toHaveTextContent('unknown-neon');
  });
});
