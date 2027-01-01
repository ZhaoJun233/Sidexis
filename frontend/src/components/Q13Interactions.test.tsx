import { act, fireEvent, render, renderHook, screen, waitFor } from '@testing-library/react';
import { useSidexisState } from '../hooks/useSidexisState';
import { buildRequestsCSV, errorCategories } from '../utils/format';
import { LogStream } from './LogStream';
import { TelemetryExportSettings } from './TelemetryExportSettings';
import type { ErrorCategory, MetricsExportResult, QueryResult } from '../types/sidexis';
import { describe, expect, it, vi } from 'vitest';
import { TopBar } from './TopBar';
import { SettingsView } from './SettingsView';
import { QuotaRulesSettings } from './QuotaRulesSettings';
import App from '../App';
import { WideQueryPanel } from './WideQueryPanel';
import {
  EMPTY_SNAPSHOT,
  type DiscoveredAgentView,
  type RequestMetricView,
  type SessionSummary,
} from '../types/sidexis';

describe('额度刷新交互', () => {
  const props = { quotaRules: [], agents: [], privacyMode: false, onApplyPatch: vi.fn(), onError: vi.fn() };
  it('保留自定义间隔，刷新请求只在快照推进后结束，隐私时跳过', async () => {
    const refresh = vi.fn().mockResolvedValue(undefined);
    const initial = { ...props, quotaPollIntervalSec: 120, onRefreshQuotas: refresh, snapshotVersion: 1 };
    const view = render(<QuotaRulesSettings {...initial} />);
    const toggle = screen.getByRole('switch', { name: '外部余额自动轮询' });
    expect(toggle).not.toBeChecked();
    expect(screen.getByLabelText('轮询间隔')).toHaveDisplayValue('自定义（2 分钟）');
    fireEvent.click(toggle);
    expect(props.onApplyPatch).toHaveBeenCalledWith({ quotaAutoPollEnabled: true }, expect.any(String));
    fireEvent.change(screen.getByLabelText('轮询间隔'), { target: { value: '1800' } });
    expect(props.onApplyPatch).toHaveBeenCalledWith({ quotaPollIntervalSec: 1800 }, expect.any(String));
    const button = screen.getByText('刷新余额与预算');
    await act(async () => fireEvent.click(button));
    expect(button).toBeDisabled();
    expect(screen.getByRole('status')).toHaveTextContent('已请求刷新');
    view.rerender(<QuotaRulesSettings {...initial} snapshotVersion={2} />);
    expect(button).toBeEnabled();
    view.rerender(<QuotaRulesSettings {...initial} privacyMode />);
    fireEvent.click(button);
    expect(refresh).toHaveBeenCalledTimes(2);
    await waitFor(() => expect(screen.getByRole('status')).toHaveTextContent('隐私模式已跳过'));
  });

  it('远端明文、用户信息、片段、查询参数和高危变量被拦截，回环允许 HTTP', async () => {
    const save = vi.fn().mockResolvedValue(undefined);
    render(<QuotaRulesSettings {...props} onApplyPatch={save} />);
    fireEvent.click(screen.getByRole('button', { name: /New API 余额/ }));
    const input = screen.getByLabelText('只读额度查询地址');
    const submit = screen.getByText('添加规则');
    for (const value of ['http://example.org', 'http://127.1', 'https://a:b@example.org', 'https://example.org#x', 'https://example.org?token=example']) {
      fireEvent.change(input, { target: { value } });
      fireEvent.click(submit);
    }
    fireEvent.change(input, { target: { value: 'http://[::1]:8000/usage' } });
    fireEvent.change(screen.getByLabelText('凭据保存方式'), { target: { value: 'env' } });
    const env = screen.getByLabelText('只读凭据或环境变量');
    for (const value of ['invalid-env', '${OPENAI_API_KEY}', 'gh_token']) {
      fireEvent.change(env, { target: { value } });
      fireEvent.click(submit);
    }
    expect(save).not.toHaveBeenCalled();
    fireEvent.change(env, { target: { value: '${MY_RELAY_TOKEN}' } });
    await act(async () => fireEvent.click(submit));
    expect(save).toHaveBeenCalledOnce();
  });

  it('首屏快照未返回时首次宽查询点击仍转发到当前桥接', async () => {
    const old = window.go;
    const toggle = vi.fn().mockResolvedValue(true);
    window.go = { main: { App: { GetSnapshot: () => new Promise(() => {}), ToggleWideMode: toggle } } };
    try {
      render(<App />);
      fireEvent.click(screen.getByRole('button', { name: '宽查询视图' }));
      expect(toggle).toHaveBeenCalledOnce();
    } finally { window.go = old; }
  });

  it('费用缺价仅展示未知或已知下界，完整零值正常显示', () => {
    const budget = { id: 'cost', providerKind: 'local_budget', name: '费用预算', scope: 'global', unit: 'usd', used: 0,
      limit: 20, remaining: 0, ratio: 0, warnThreshold: .8, redThreshold: .95, updatedAtMs: Date.now(), status: 'unknown' };
    render(<App initialSnapshot={{ ...EMPTY_SNAPSHOT, quotas: [{ ...budget, unknownCostRequests: 1 },
      { ...budget, id: 'mixed', used: 2, unknownCostRequests: 1, partialCost: true },
      { ...budget, id: 'zero', remaining: 20, status: 'ok' }] }} />);
    fireEvent.click(screen.getByLabelText('展开全部额度'));
    expect(screen.getByText('费用未知 · 缺少单价')).toBeVisible();
    expect(screen.getByText(/部分估算 · 已用 ≥ \$2\.00/)).toBeVisible();
    expect(screen.getAllByText(/已用 \$0\.00/)).toHaveLength(1);
  });

  it('隐私下允许单卡刷新本地预算，外部余额仍禁用', async () => {
    const refresh = vi.fn().mockResolvedValue('隐私模式下仅请求刷新本地预算，已跳过外部余额查询');
    const old = window.go;
    window.go = { main: { App: { RefreshQuotas: refresh } } };
    try {
      const failed = { id: 'b', providerKind: 'local_budget', name: '日预算', scope: 'global', remaining: 0, used: 0,
        limit: 0, ratio: 0, unit: 'tokens', status: 'error', warnThreshold: .8, redThreshold: .95, updatedAtMs: 0, attemptState: 'failed' } as const;
      render(<App initialSnapshot={{ ...EMPTY_SNAPSHOT, config: { ...EMPTY_SNAPSHOT.config, privacyMode: true },
        quotas: [failed, { ...failed, id: 'ext', providerKind: 'new_api', name: '余额' }] }} />);
      fireEvent.click(screen.getByLabelText('展开全部额度'));
      const local = screen.getByRole('button', { name: '刷新 日预算' });
      expect(local).toBeEnabled();
      expect(local).not.toHaveTextContent('退出隐私模式');
      expect(screen.getByRole('button', { name: '刷新 余额' })).toBeDisabled();
      fireEvent.click(local);
      await waitFor(() => expect(screen.getByRole('status')).toHaveTextContent('已跳过外部余额查询'));
      expect(refresh).toHaveBeenCalledOnce();
    } finally { window.go = old; }
  });

  it('预算扫描不完整时不显示零用量或正常比例', () => {
    render(<App initialSnapshot={{ ...EMPTY_SNAPSHOT, quotas: [{ id: 'b', providerKind: 'local_budget', name: '日预算',
      scope: 'global', remaining: 0, used: 0, limit: 0, ratio: 0, unit: 'tokens', status: 'error', warnThreshold: .8,
      redThreshold: .95, updatedAtMs: 0, freshness: 'unknown', valueState: 'missing', attemptState: 'failed' }] }} />);
    fireEvent.click(screen.getByLabelText('展开全部额度'));
    expect(screen.getByText('预算扫描不完整，用量未知')).toBeVisible();
    expect(screen.queryByText(/已用 0|新鲜/)).toBeNull();
  });

  it('余额为零过期显示上次值与固定失败摘要，拒绝原始错误文本', () => {
    render(<App initialSnapshot={{ ...EMPTY_SNAPSHOT, quotas: [{ id: 'b', providerKind: 'new_api', name: '余额',
      scope: 'global', remaining: 0, used: 0, limit: 0, ratio: 0, unit: 'credits', status: 'error', warnThreshold: .8,
      redThreshold: .95, updatedAtMs: 123, freshness: 'expired', valueState: 'value_only', attemptState: 'failed',
      errorCode: 'timeout', errorMessage: 'sensitive.example.org' }] }} />);
    fireEvent.click(screen.getByLabelText('展开全部额度'));
    expect(screen.getByText('上次剩余 0 积分')).toHaveClass('text-slate-300');
    expect(screen.getByText('上次刷新失败 · 查询超时')).toBeVisible();
    expect(screen.queryByText(/sensitive/)).toBeNull();
    expect(screen.getByText('已过期 · 点击刷新')).toBeVisible();
  });
});

describe('TopBar 原地改名、防误触隐藏与自动发现角标', () => {
  const sessions: SessionSummary[] = [
    {
      id: 'sess-a',
      source: 'claude',
      name: '我的重构主线',
      defaultName: '原始标题 A',
      hasCustomName: true,
      projectName: 'Sidexis',
      projectPath: 'C:\\example\\Sidexis',
      model: 'claude-sonnet-4-5',
      status: 'active',
      currentTokens: 50_000,
      windowTokens: 200_000,
      contextRatio: 0.25,
      alertLevel: 'none',
      runningSubagents: 0,
      updatedAtMs: 1_700_000_000_000,
    },
    {
      id: 'sess-b',
      source: 'codex',
      name: '后台构建任务',
      defaultName: '后台构建任务',
      hasCustomName: false,
      projectName: 'Worker',
      projectPath: 'C:\\example\\Demo',
      model: 'gpt-5.3-codex',
      status: 'active',
      currentTokens: 40_000,
      windowTokens: 200_000,
      contextRatio: 0.2,
      alertLevel: 'none',
      runningSubagents: 0,
      updatedAtMs: 1_699_999_000_000,
    },
  ];


  it('支持原地改名、恢复默认、防误触隐藏确认并展示发现角标', async () => {
    const onSelectSession = vi.fn();
    const onRenameSession = vi.fn().mockResolvedValue(null);
    const onHideSession = vi.fn().mockResolvedValue(null);

    render(
      <TopBar
        sessions={sessions}
        activeSessionId="sess-a"
        pinned={false}
        mockActive={false}
        wideMode={false}
        discoverySummary={{ pendingImportCount: 2, scannedAtMs: 1_700_000_000_000 }}
        config={EMPTY_SNAPSHOT.config}
        settingsOpen={false}
        onSelectSession={onSelectSession}
        onRenameSession={onRenameSession}
        onHideSession={onHideSession}
        onTogglePin={vi.fn()}
        onToggleAlwaysOnTop={vi.fn()}
        onToggleDND={vi.fn()}
        onTogglePrivacy={vi.fn()}
        onToggleWideMode={vi.fn()}
        onToggleSettings={vi.fn()}
        onToggleCollapsed={vi.fn()}
        onHideToTray={vi.fn()}
      />,
    );

    // 校验设置齿轮角标显示待导入数量
    expect(screen.getByTestId('discovery-badge')).toHaveTextContent('2');

    // 打开下拉列表，验证 option 外层为 div（无嵌套 button）
    fireEvent.click(screen.getByRole('button', { name: '切换观测会话' }));
    const options = screen.getAllByRole('option');
    expect(options).toHaveLength(2);
    expect(options[0].tagName).toBe('DIV');

    // 原地重命名并按 Enter 保存
    fireEvent.click(screen.getByRole('button', { name: '重命名会话 我的重构主线' }));
    const input = screen.getByLabelText('自定义会话名');
    fireEvent.change(input, { target: { value: '全新标题' } });
    fireEvent.keyDown(input, { key: 'Enter' });

    await waitFor(() => {
      expect(onRenameSession).toHaveBeenCalledWith('sess-a', '全新标题');
    });

    // 再次打开重命名并点「恢复默认」
    fireEvent.click(await screen.findByRole('button', { name: '重命名会话 我的重构主线' }));
    fireEvent.click(screen.getByRole('button', { name: '恢复默认' }));
    await waitFor(() => {
      expect(onRenameSession).toHaveBeenCalledWith('sess-a', '');
    });

    // 原地防误触隐藏确认条：点击垃圾桶 -> 弹出提示 -> 点击移除才调用 HideSession
    fireEvent.click(screen.getByRole('button', { name: '隐藏会话 后台构建任务' }));
    expect(screen.getByText('仅隐藏，不删原日志')).toBeInTheDocument();
    expect(onHideSession).not.toHaveBeenCalled();

    fireEvent.click(screen.getByRole('button', { name: '移除' }));
    await waitFor(() => {
      expect(onHideSession).toHaveBeenCalledWith('sess-b');
    });
  });
});

describe('SettingsView 本机自动发现批量导入与已隐藏会话恢复', () => {
  const discoveredMock: DiscoveredAgentView[] = [
    {
      candidateId: 'codex-aaa',
      kind: 'codex',
      displayName: 'Codex CLI',
      suggestedName: 'Codex CLI',
      supported: true,
      storageFormat: 'jsonl',
      detectedPath: 'C:\\Users\\dev\\.codex',
      realLogPath: 'C:\\Users\\dev\\.codex\\sessions',
      isSymlink: false,
      cliInstalled: true,
      sessionFileCount: 12,
      lastActiveMs: 1_700_000_000_000,
      status: 'available',
    },
    {
      candidateId: 'claude-work-bbb',
      kind: 'claude',
      displayName: 'Claude Code',
      suggestedName: 'Claude (work)',
      supported: true,
      storageFormat: 'jsonl',
      detectedPath: 'C:\\Users\\dev\\.claude-work',
      realLogPath: 'C:\\Users\\dev\\.claude-work\\projects',
      isSymlink: false,
      cliInstalled: true,
      sessionFileCount: 4,
      status: 'configured_disabled',
      matchedAgentId: 'claude-work-id',
      matchedAgentName: '工作号 Claude',
    },
    {
      candidateId: 'codex-shared-ccc',
      kind: 'codex',
      displayName: 'Codex CLI',
      suggestedName: 'Codex (bili)',
      supported: true,
      storageFormat: 'jsonl',
      detectedPath: 'C:\\Users\\dev\\.codex-bili',
      realLogPath: 'C:\\Users\\dev\\.codex\\sessions',
      isSymlink: true,
      cliInstalled: true,
      sessionFileCount: 12,
      status: 'shared_log_pool',
      sharedWithLabel: 'Codex CLI',
    },
    {
      candidateId: 'cursor-ddd',
      kind: 'cursor',
      displayName: 'Cursor',
      suggestedName: 'Cursor',
      supported: false,
      storageFormat: 'sqlite',
      detectedPath: 'C:\\Users\\dev\\AppData\\Roaming\\Cursor',
      realLogPath: 'C:\\Users\\dev\\AppData\\Roaming\\Cursor',
      isSymlink: false,
      cliInstalled: false,
      sessionFileCount: 0,
      status: 'unsupported',
    },
  ];

  it.each(['conflict', 'unreadable'] as const)('自启状态 %s 为只读，不提交覆盖', async (autoStartState) => {
    const update = vi.fn();
    await act(async () => { render(<SettingsView initialIntent={{ tab: 'appearance' }} config={{ ...EMPTY_SNAPSHOT.config, autoStartState }}
      onUpdateConfig={update} onScanLocalAgents={vi.fn().mockResolvedValue([])} onImportDiscoveredAgents={vi.fn()} onSetAgentEnabled={vi.fn()}
      onRemoveAgent={vi.fn()} onRestoreHiddenSession={vi.fn()} onRestoreAllHiddenSessions={vi.fn()} onClose={vi.fn()} />); });
    const toggle = screen.getByRole('switch', { name: /开机自启动/ });
    expect(toggle).toBeDisabled();
    expect(screen.getByText(/当前只读/)).toBeVisible();
    fireEvent.click(toggle);
    expect(update).not.toHaveBeenCalled();
  });

  it('切换隐私立即销毁扫描结果、提示和草稿，旧请求晚到不回填', async () => {
    const pending: Array<(items: DiscoveredAgentView[]) => void> = [];
    const scan = vi.fn(() => new Promise<DiscoveredAgentView[]>((resolve) => pending.push(resolve)));
    const update = vi.fn().mockResolvedValue(null);
    const panel = (privacyMode: boolean) => (
      <SettingsView
        config={{
          ...EMPTY_SNAPSHOT.config,
          privacyMode,
          quotaRules: [
            {
              id: 'demo',
              kind: 'custom_http',
              name: '合成额度',
              enabled: true,
              scope: 'global',
              endpoint: privacyMode ? '/Users/<user>/budget' : '/Users/Demo/budget',
              secretEnv: 'MY_PRIVATE_BALANCE_TOKEN',
              hasSecret: true,
              warnThreshold: 0.7,
              redThreshold: 0.9,
            },
          ],
        }}
        onScanLocalAgents={scan}
        onUpdateConfig={update}
        onImportDiscoveredAgents={vi.fn()}
        onSetAgentEnabled={vi.fn()}
        onRemoveAgent={vi.fn()}
        onRestoreHiddenSession={vi.fn()}
        onRestoreAllHiddenSessions={vi.fn()}
        onClose={vi.fn()}
      />
    );
    const { container, rerender } = render(panel(false));
    const result = (name: string) => [{ ...discoveredMock[0], detectedPath: `/Users/${name}/.codex` }];

    // 在「订阅」页填入第三方规则草稿
    fireEvent.click(screen.getByRole('button', { name: /New API 余额/ }));
    fireEvent.change(screen.getByLabelText('只读额度查询地址'), {
      target: { value: '/Users/Demo/draft' },
    });

    // 切到「工具」页查看扫描结果并再次发起扫描
    fireEvent.click(screen.getByRole('tab', { name: /工具/ }));
    await act(async () => pending[0](result('Demo')));
    expect(container.innerHTML).toContain('/Users/Demo/.codex');
    fireEvent.click(screen.getByLabelText('重新扫描本机 Agent'));

    // 切换进入隐私模式：停留在「工具」页，立即销毁未脱敏结果，丢弃晚到的旧结果
    rerender(panel(true));
    expect(scan).toHaveBeenCalledTimes(3);
    expect(container.innerHTML).not.toContain('/Users/Demo/');
    await act(async () => pending[2](result('<user>')));
    await act(async () => pending[1](result('Demo')));
    expect(container.innerHTML).not.toContain('/Users/Demo/');
    expect(container.textContent).toContain('/Users/<user>/.codex');

    // 切回「订阅」页：草稿已彻底清空，禁止新增规则，但已有规则仍支持启停与删除
    fireEvent.click(screen.getByRole('tab', { name: '订阅' }));
    expect(container.innerHTML).not.toContain('/Users/Demo/');
    expect(screen.getByTestId('quota-privacy-notice')).toBeInTheDocument();
    expect(container.innerHTML).not.toContain('MY_PRIVATE_BALANCE_TOKEN');
    expect(container.innerHTML).not.toContain('已 DPAPI 加密');
    expect(screen.queryByLabelText('只读额度查询地址')).toBeNull();
    await act(async () => {
      fireEvent.click(screen.getByLabelText('启停额度 合成额度'));
    });
    expect(update).toHaveBeenLastCalledWith({ quotaChange: { id: 'demo', enabled: false } });
    await act(async () => {
      fireEvent.click(screen.getByLabelText('删除额度 合成额度'));
    });
    expect(update).toHaveBeenLastCalledWith({ quotaChange: { id: 'demo', remove: true } });
  });

  it('支持一键导入全部已发现、勾选批量导入、一键启用已暂停项、灰显共享日志池与恢复已隐藏会话', async () => {
    const discoveredMulti: DiscoveredAgentView[] = [
      ...discoveredMock,
      {
        candidateId: 'gemini-eee',
        kind: 'gemini',
        displayName: 'Gemini CLI',
        suggestedName: 'Gemini CLI',
        supported: true,
        storageFormat: 'json',
        detectedPath: 'C:\\Users\\dev\\.gemini',
        realLogPath: 'C:\\Users\\dev\\.gemini\\tmp',
        isSymlink: false,
        cliInstalled: true,
        sessionFileCount: 6,
        status: 'available',
      },
    ];
    const onScanLocalAgents = vi.fn().mockResolvedValue(discoveredMulti);
    const onImportDiscoveredAgents = vi.fn().mockResolvedValue(null);
    const onSetAgentEnabled = vi.fn().mockResolvedValue(null);
    const onRemoveAgent = vi.fn().mockResolvedValue(null);
    const onRestoreHiddenSession = vi.fn().mockResolvedValue(null);
    const onRestoreAllHiddenSessions = vi.fn().mockResolvedValue(null);

    render(
      <SettingsView
        mockActive={true}
        config={{
          ...EMPTY_SNAPSHOT.config,
          agents: [
            {
              id: 'claude-work-id',
              name: '工作号 Claude',
              kind: 'claude',
              logDir: 'C:\\Users\\dev\\.claude-work',
              enabled: false,
            },
          ],
          hiddenSessions: [
            {
              sessionId: 'hid-1',
              name: '旧调试会话',
              source: 'claude',
              hiddenAtMs: 1_700_000_000_000,
            },
          ],
        }}
        onUpdateConfig={vi.fn().mockResolvedValue(null)}
        onScanLocalAgents={onScanLocalAgents}
        onImportDiscoveredAgents={onImportDiscoveredAgents}
        onSetAgentEnabled={onSetAgentEnabled}
        onRemoveAgent={onRemoveAgent}
        onRestoreHiddenSession={onRestoreHiddenSession}
        onRestoreAllHiddenSessions={onRestoreAllHiddenSessions}
        onClose={vi.fn()}
      />,
    );

    // 切到「外观」页校验 Mock 开关状态
    fireEvent.click(screen.getByRole('tab', { name: '外观' }));
    expect(screen.getByRole('switch', { name: 'Mock 演示回放模式' })).toHaveAttribute(
      'aria-checked',
      'true',
    );

    // 「工具」标签页应显示待导入数量角标，切换后立即可见自动发现结果
    await waitFor(() => {
      expect(screen.getByTestId('tools-tab-badge')).toHaveTextContent('2');
    });
    fireEvent.click(screen.getByRole('tab', { name: /工具/ }));
    expect(screen.queryByText(/一键接入本机 Codex CLI/)).not.toBeInTheDocument();
    expect(screen.getByText('共享日志池')).toBeInTheDocument();

    // 一键导入全部已发现（2）
    fireEvent.click(screen.getByTestId('import-all-discovered-btn'));
    await waitFor(() => {
      expect(onImportDiscoveredAgents).toHaveBeenCalledWith(['codex-aaa', 'gemini-eee']);
    });

    // 仍保留单独勾选批量导入
    fireEvent.click(screen.getByLabelText('勾选导入 Codex CLI'));
    fireEvent.click(screen.getByRole('button', { name: '导入已选（1）' }));
    await waitFor(() => {
      expect(onImportDiscoveredAgents).toHaveBeenLastCalledWith(['codex-aaa']);
    });

    // 已配置但禁用项支持一键启用
    fireEvent.click(screen.getByRole('button', { name: '一键启用 工作号 Claude' }));
    await waitFor(() => {
      expect(onSetAgentEnabled).toHaveBeenCalledWith('claude-work-id', true);
    });

    // 待适配区默认折叠，展开后可见 Cursor
    expect(screen.queryByText('Cursor')).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: /待适配 Agent（1）/ }));
    expect(screen.getByText('Cursor')).toBeInTheDocument();

    // 已隐藏会话折叠恢复区：单条恢复与全部恢复
    fireEvent.click(screen.getByRole('button', { name: /已隐藏会话（1）/ }));
    fireEvent.click(screen.getByRole('button', { name: '恢复会话 旧调试会话' }));
    await waitFor(() => {
      expect(onRestoreHiddenSession).toHaveBeenCalledWith('hid-1');
    });

    fireEvent.click(screen.getByRole('button', { name: '全部恢复' }));
    await waitFor(() => {
      expect(onRestoreAllHiddenSessions).toHaveBeenCalledTimes(1);
    });
  });

  it('第三方余额与预算提供场景预设卡片，高级配置默认折叠按需展开', async () => {
    const onUpdateConfig = vi.fn().mockResolvedValue(null);
    render(
      <SettingsView
        config={EMPTY_SNAPSHOT.config}
        onUpdateConfig={onUpdateConfig}
        onScanLocalAgents={vi.fn().mockResolvedValue([])}
        onImportDiscoveredAgents={vi.fn().mockResolvedValue(null)}
        onSetAgentEnabled={vi.fn().mockResolvedValue(null)}
        onRemoveAgent={vi.fn().mockResolvedValue(null)}
        onRestoreHiddenSession={vi.fn().mockResolvedValue(null)}
        onRestoreAllHiddenSessions={vi.fn().mockResolvedValue(null)}
        onClose={vi.fn()}
      />,
    );

    // 选中 OpenRouter 余额预设：端点自动预填，仅需填写只读 API Key 即可提交
    fireEvent.click(screen.getByRole('button', { name: /OpenRouter 余额/ }));
    expect(screen.queryByLabelText('只读额度查询地址')).toBeNull();
    fireEvent.change(screen.getByLabelText('只读凭据或环境变量'), {
      target: { value: 'or-readonly-token' },
    });
    fireEvent.click(screen.getByRole('button', { name: '添加规则' }));

    await waitFor(() => {
      expect(onUpdateConfig).toHaveBeenCalledTimes(1);
    });
    const addedRule = onUpdateConfig.mock.calls[0][0].quotaRules[0];
    expect(addedRule.kind).toBe('openrouter');
    expect(addedRule.endpoint).toBe('https://openrouter.ai/api/v1/key');
    expect(addedRule.plainSecret).toBe('or-readonly-token');

    // 选中本地预算预设：一键切每月 + 快捷金额 $50
    fireEvent.click(screen.getByRole('button', { name: /本地日\/月预算/ }));
    fireEvent.click(screen.getByRole('button', { name: '每月预算' }));
    fireEvent.click(screen.getByRole('button', { name: '$50' }));
    fireEvent.click(screen.getByRole('button', { name: '添加规则' }));

    await waitFor(() => {
      expect(onUpdateConfig).toHaveBeenCalledTimes(2);
    });
    const budgetRule = onUpdateConfig.mock.calls[1][0].quotaRules[0];
    expect(budgetRule.kind).toBe('local_budget');
    expect(budgetRule.budgetPeriod).toBe('monthly');
    expect(budgetRule.budgetLimit).toBe(50);

    // 切至「同步与高级」：阈值、窗口覆盖与自定义单价默认折叠，点击按需展开
    fireEvent.click(screen.getByRole('tab', { name: '同步与高级' }));
    expect(screen.queryByLabelText('上下文黄线阈值')).toBeNull();
    expect(screen.queryByLabelText('单价模型匹配关键词')).toBeNull();
    fireEvent.click(screen.getByRole('button', { name: /自定义模型单价表/ }));
    expect(screen.getByLabelText('单价模型匹配关键词')).toBeInTheDocument();
  });
});

describe('指标桥接', () => {
  it('缺少绑定时明确报错，隐私往返使在途查询和全范围导出同时失效', async () => {
    const previous = window.go;
    let resolveQuery!: (value: QueryResult) => void;
    let resolveExport!: (value: MetricsExportResult) => void;
    const exportSummary = vi.fn(() => new Promise<MetricsExportResult>(resolve => { resolveExport = resolve; }));
    const req = { range: 'today', format: 'json', mode: 'full' } as const;
    window.go = undefined;
    try {
      const privateSnapshot = { ...EMPTY_SNAPSHOT, config: { ...EMPTY_SNAPSHOT.config, privacyMode: true } };
      const { result, rerender } = renderHook((privacyMode: boolean) =>
        useSidexisState(privacyMode ? privateSnapshot : EMPTY_SNAPSHOT), { initialProps: false });
      await expect(result.current.actions.exportMetricsSummary(req)).rejects.toThrow('尚未就绪');
      window.go = { main: { App: {
        ExportMetricsSummary: exportSummary,
        QueryRequests: () => new Promise<QueryResult>(resolve => { resolveQuery = resolve; }),
      } } };
      const query = result.current.actions.queryRequests('today');
      const summary = result.current.actions.exportMetricsSummary(req);
      rerender(true);
      await expect(result.current.actions.exportMetricsSummary(req)).rejects.toThrow('隐私模式');
      expect(exportSummary).toHaveBeenCalledOnce();
      rerender(false);
      resolveQuery({ range: 'today' } as QueryResult);
      resolveExport({ content: '{}', format: 'json', truncated: false, snapshotGeneration: 0 });
      await expect(query).resolves.toBeNull();
      await expect(summary).resolves.toBeNull();
    } finally { window.go = previous; }
  });
});

describe('WideQueryPanel 自定义会话名与排除已隐藏会话开关', () => {
  const reqs: RequestMetricView[] = [
    {
      id: 'r1',
      sessionId: 'sess-visible',
      sessionName: '可见自定义会话',
      source: 'claude',
      isSubagent: false,
      model: 'claude-sonnet-4-5',
      timestampMs: 1_700_000_000_000,
      totalDurationMs: 1500,
      ttftMs: 400,
      ttftApproximate: false,
      tokensPerSec: 60,
      tokensPerSecApprox: false,
      inputTokens: 1000,
      cacheCreationTokens: 0,
      cacheReadTokens: 500,
      outputTokens: 300,
      costUsd: 0.05,
      hasCost: true,
      status: 'ok',
    },
    {
      id: 'r2',
      sessionId: 'sess-hidden',
      sessionName: '已隐藏历史会话',
      source: 'codex',
      isSubagent: false,
      model: 'gpt-5.3-codex',
      timestampMs: 1_700_000_010_000,
      totalDurationMs: 2500,
      ttftMs: 600,
      ttftApproximate: false,
      tokensPerSec: 50,
      tokensPerSecApprox: false,
      inputTokens: 2000,
      cacheCreationTokens: 0,
      cacheReadTokens: 0,
      outputTokens: 400,
      costUsd: 0.1,
      hasCost: true,
      status: 'ok',
    },
  ];

  const categories = Object.keys(errorCategories) as ErrorCategory[];
  const failures = categories.map((errorCategory, i) => ({ ...reqs[0], id: String(i), sourceKind: 'claude' as const,
    sessionName: `失败-${i}`, errorCategory, status: i ? 'error' : 'rate_limited', hasCost: i !== 1 }));
  const panelProps = { activeSessionRequests: [...failures, reqs[0], { ...reqs[1], status: '' }],
    currency: 'USD', exchangeRate: 7.2, hideCost: false, privacyMode: false, snapshotGeneration: 5,
    onToggleCurrency: vi.fn(), onCollapseWide: vi.fn(), onQueryRequests: vi.fn() };

  it('按七类终态失败筛选，未知状态不进入错误率，隐藏费用移除部分估算', () => {
    const { rerender } = render(<WideQueryPanel {...panelProps} />);
    expect(screen.getByText('仅含当前会话最近 500 条请求')).toBeVisible();
    expect(screen.getByText('88% (7/8)')).toBeVisible();
    expect(screen.getByText('部分估算')).toBeVisible();
    expect(screen.getByText('P95 耗时')).toBeVisible();
    expect(screen.getByText('最慢请求')).toBeVisible();
    categories.forEach((key, i) => {
      const button = screen.getByRole('button', { name: `${errorCategories[key].label} 1` });
      fireEvent.click(button);
      expect(screen.getByText(`失败-${i}`)).toBeVisible();
      expect(screen.getByText('100% (1/1)')).toBeVisible();
      expect(screen.getAllByText(/^失败-/)).toHaveLength(1);
      fireEvent.click(button);
    });
    fireEvent.change(screen.getByLabelText('按状态筛选'), { target: { value: 'unknown' } });
    expect(screen.getByText('0% (0/0)')).toBeVisible();
    expect(screen.getByText('已隐藏历史会话')).toBeVisible();
    rerender(<WideQueryPanel {...panelProps} hideCost />);
    expect(screen.queryByText('预估总费用')).toBeNull();
  });

  it('导出跟随筛选与远端快照，切换隐私后销毁草稿且晚到响应无法下载', async () => {
    let finish!: (result: MetricsExportResult) => void;
    const onExportMetricsSummary = vi.fn(() => new Promise<MetricsExportResult>(resolve => { finish = resolve; }));
    const onQueryRequests = vi.fn().mockResolvedValue({ range: 'today', items: failures, snapshotGeneration: 42, truncated: true });
    const panel = (privacyMode: boolean) => <WideQueryPanel {...panelProps} privacyMode={privacyMode}
      onQueryRequests={onQueryRequests} onExportMetricsSummary={onExportMetricsSummary} />;
    const { rerender } = render(panel(false));
    fireEvent.click(screen.getByText('今日'));
    expect(await screen.findByText('样本达到上限，统计为截断估算')).toBeVisible();
    fireEvent.change(screen.getByLabelText('筛选模型或会话'), { target: { value: 'sonnet' } });
    fireEvent.change(screen.getByLabelText('按来源筛选'), { target: { value: 'claude' } });
    fireEvent.change(screen.getByLabelText('按层级筛选'), { target: { value: 'main' } });
    fireEvent.change(screen.getByLabelText('按状态筛选'), { target: { value: 'error' } });
    fireEvent.click(screen.getByLabelText('排除已隐藏会话'));
    fireEvent.click(screen.getByRole('button', { name: '超时 1' }));
    fireEvent.click(screen.getByText('导出指标摘要'));
    expect(onExportMetricsSummary).toHaveBeenCalledWith({ mode: 'filtered', range: 'today', snapshotGeneration: 42,
      format: 'json', filters: { excludeHidden: true, sourceKind: 'claude', scope: 'main', status: 'error', modelQuery: 'sonnet', errorCategory: 'timeout' } });
    rerender(panel(true));
    expect(screen.getByLabelText('筛选模型或会话')).toHaveValue('');
    expect(screen.getByLabelText('排除已隐藏会话')).not.toBeChecked();
    expect(screen.getByText('导出指标摘要')).toBeDisabled();
    expect(screen.getByText('复制 CSV')).toBeDisabled();
    rerender(panel(false));
    const click = vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(() => {});
    try {
      await act(async () => finish({ format: 'json', content: '{}', truncated: false, snapshotGeneration: 42 }));
      expect(click).not.toHaveBeenCalled();
      expect(screen.getByRole('button', { name: '超时 1' })).toHaveAttribute('aria-pressed', 'false');
    } finally { click.mockRestore(); }
  });

  it('异常日志只计所选子任务的错误，不计请求，隐私切换撤销展开和复制', () => {
    const logs = failures.map((r, i) => ({ id: r.id, kind: i ? 'tool_result' : 'error', isError: !!i,
      title: `日志-${i}`, summary: '详情摘要', rawPayload: '原始载荷', subagentId: 'a', timestampMs: 0, errorCategory: r.errorCategory }));
    const stream = (privacyMode: boolean) => <LogStream logs={[...logs, { ...logs[1], id: 'extra', subagentId: 'b' }]}
      requests={failures} selectedSubagentId="a" privacyMode={privacyMode} onClearSubagentFilter={vi.fn()} onOpenPath={vi.fn()} />;
    const { rerender } = render(stream(false));
    fireEvent.click(screen.getByText('异常'));
    categories.forEach(key => expect(screen.getByRole('button', { name: `${errorCategories[key].label} 1` })).toBeVisible());
    fireEvent.click(screen.getByRole('button', { name: '超时 1' }));
    expect(screen.getAllByText(/^日志-/)).toHaveLength(1);
    fireEvent.click(screen.getByText('日志-1'));
    expect(screen.getByText('复制')).toBeVisible();
    rerender(stream(true));
    expect(screen.queryByText('原始载荷')).toBeNull();
    expect(screen.queryByText('复制')).toBeNull();
    expect(screen.getByText('全部')).toHaveAttribute('aria-pressed', 'true');
    rerender(stream(false));
    expect(screen.queryByText('原始载荷')).toBeNull();
  });

  it('设置页使用全范围 CSV，按返回内容下载，隐私模式禁用全部控件', async () => {
    const onExportMetricsSummary = vi.fn().mockResolvedValue({ format: 'csv', content: 'total,2', snapshotGeneration: 7 });
    const panel = (privacyMode: boolean) => <TelemetryExportSettings privacyMode={privacyMode} onExportMetricsSummary={onExportMetricsSummary} />;
    const { rerender } = render(panel(false));
    expect(screen.getByText('全范围摘要（不含界面筛选）')).toBeVisible();
    fireEvent.change(screen.getByLabelText('摘要范围'), { target: { value: '7d' } });
    fireEvent.change(screen.getByLabelText('摘要格式'), { target: { value: 'csv' } });
    const click = vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(() => {});
    const create = vi.fn(() => 'blob:summary');
    vi.stubGlobal('URL', { createObjectURL: create, revokeObjectURL: vi.fn() });
    try {
      fireEvent.click(screen.getByText('导出指标摘要'));
      await waitFor(() => expect(click).toHaveBeenCalledOnce());
      expect(create).toHaveBeenCalledWith(expect.objectContaining({ size: 7 }));
      expect(onExportMetricsSummary).toHaveBeenCalledWith({ mode: 'full', range: '7d', format: 'csv' });
    } finally { click.mockRestore(); vi.unstubAllGlobals(); }
    rerender(panel(true));
    expect(screen.getByText('导出指标摘要')).toBeDisabled();
    screen.getAllByRole('combobox').forEach(select => expect(select).toBeDisabled());
  });

  it('隐私状态切换立即撤回旧数据，忽略跨范围乱序响应', async () => {
    const pending: Array<(name: string) => void> = [];
    const query = vi.fn((range: string) => new Promise<QueryResult>(resolve => {
      pending.push((sessionName) => resolve({ range, items: [{ ...reqs[0], sessionName }] } as QueryResult));
    }));
    const panel = (privacyMode: boolean) => (
      <WideQueryPanel activeSessionRequests={reqs} currency="USD" exchangeRate={7.2} hideCost={false}
        privacyMode={privacyMode} onToggleCurrency={vi.fn()} onQueryRequests={query} onCollapseWide={vi.fn()} />
    );
    const { rerender } = render(panel(false));
    fireEvent.click(screen.getByText('今日'));
    expect(screen.queryByText('可见自定义会话')).toBeNull();
    await act(async () => pending[0]('/Users/Demo/'));
    expect(screen.getByText('/Users/Demo/')).toBeInTheDocument();
    rerender(panel(true));
    expect(screen.queryByText('/Users/Demo/')).toBeNull();
    expect(screen.getByText(/正在只读流式扫描/)).toBeInTheDocument();
    fireEvent.click(screen.getByText('近 7 天'));
    await act(async () => pending[2]('安全结果'));
    await act(async () => pending[1]('过期结果'));
    expect(screen.queryByText('过期结果')).toBeNull();
    expect(screen.getByText('安全结果')).toBeInTheDocument();
  });

  it('清洗导出的模型和来源', () => {
    const csv = buildRequestsCSV([{ ...reqs[0], model: '/Users/Demo/model', source: '/Users/Demo/src' }], { hideCost: true, privacyMode: true });
    expect(csv).not.toContain('Demo');
  });
  it('默认展示全量并在勾选排除已隐藏会话后同步过滤列表与重算 KPI', () => {
    render(
      <WideQueryPanel
        activeSessionRequests={reqs}
        hiddenSessionIds={['sess-hidden']}
        currency="USD"
        exchangeRate={7.2}
        hideCost={false}
        privacyMode={false}
        onToggleCurrency={vi.fn()}
        onQueryRequests={vi.fn().mockResolvedValue(null)}
        onCollapseWide={vi.fn()}
      />,
    );

    expect(screen.getByText('可见自定义会话')).toBeInTheDocument();
    expect(screen.getByText('已隐藏历史会话')).toBeInTheDocument();
    expect(screen.getByText('2')).toBeInTheDocument();

    // 勾选「排除已隐藏会话」后应过滤 sess-hidden 并重算总请求为 1
    fireEvent.click(screen.getByLabelText('排除已隐藏会话'));
    expect(screen.getByText('可见自定义会话')).toBeInTheDocument();
    expect(screen.queryByText('已隐藏历史会话')).not.toBeInTheDocument();
    expect(screen.getByText('1')).toBeInTheDocument();
  });
});
