import { act, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { buildRequestsCSV } from '../utils/format';
import type { QueryResult } from '../types/sidexis';
import { describe, expect, it, vi } from 'vitest';
import { TopBar } from './TopBar';
import { SettingsView } from './SettingsView';
import { WideQueryPanel } from './WideQueryPanel';
import {
  EMPTY_SNAPSHOT,
  type DiscoveredAgentView,
  type RequestMetricView,
  type SessionSummary,
} from '../types/sidexis';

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
    fireEvent.click(screen.getByRole('button', { name: '重命名会话 我的重构主线' }));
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

  it('切换隐私立即销毁扫描结果、提示和草稿，旧请求晚到不回填', async () => {
    const pending: Array<(items: DiscoveredAgentView[]) => void> = [];
    const scan = vi.fn(() => new Promise<DiscoveredAgentView[]>(resolve => pending.push(resolve)));
    const update = vi.fn().mockResolvedValue(null);
    const panel = (privacyMode: boolean) => (
      <SettingsView config={{ ...EMPTY_SNAPSHOT.config, privacyMode, quotaRules: [{
        id: 'demo', kind: 'custom_http', name: '合成额度', enabled: true, scope: 'global',
        endpoint: privacyMode ? '/Users/<user>/budget' : '/Users/Demo/budget',
        hasSecret: true, warnThreshold: 0.7, redThreshold: 0.9,
      }] }} onScanLocalAgents={scan} onUpdateConfig={update} onImportDiscoveredAgents={vi.fn()}
        onSetAgentEnabled={vi.fn()} onRemoveAgent={vi.fn()} onRestoreHiddenSession={vi.fn()}
        onRestoreAllHiddenSessions={vi.fn()} onClose={vi.fn()} />
    );
    const { container, rerender } = render(panel(false));
    const result = (name: string) => [{ ...discoveredMock[0], detectedPath: `/Users/${name}/.codex` }];
    await act(async () => pending[0](result('Demo')));
    expect(container.innerHTML).toContain('/Users/Demo/.codex');
    fireEvent.change(screen.getByLabelText('额度规则名称'), { target: { value: '/Users/Demo/draft' } });
    fireEvent.click(screen.getByLabelText('重新扫描本机 Agent'));
    rerender(panel(true));
    expect(scan).toHaveBeenCalledTimes(3);
    expect(container.innerHTML).not.toContain('/Users/Demo/');
    expect(screen.getByLabelText('额度规则名称')).toBeDisabled();
    await act(async () => pending[2](result('<user>')));
    await act(async () => pending[1](result('Demo')));
    expect(container.innerHTML).not.toContain('/Users/Demo/');
    expect(container.textContent).toContain('/Users/<user>/.codex');
    await act(async () => { fireEvent.click(screen.getByLabelText('启停额度 合成额度')); });
    expect(update).toHaveBeenLastCalledWith({ quotaChange: { id: 'demo', enabled: false } });
    await act(async () => { fireEvent.click(screen.getByLabelText('删除额度 合成额度')); });
    expect(update).toHaveBeenLastCalledWith({ quotaChange: { id: 'demo', remove: true } });
  });

  it('支持勾选批量导入、一键启用已暂停项、灰显共享日志池与恢复已隐藏会话', async () => {
    const onScanLocalAgents = vi.fn().mockResolvedValue(discoveredMock);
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

    // 旧硬编码 Codex 按钮必须已移除
    expect(screen.getByRole('switch', { name: 'Mock 演示回放模式' })).toHaveAttribute('aria-checked', 'true');
    expect(screen.queryByText(/一键接入本机 Codex CLI/)).not.toBeInTheDocument();

    // 等待自动探测完成
    await waitFor(() => {
      expect(screen.getByText('共享日志池')).toBeInTheDocument();
    });

    // 勾选 available 候选并批量导入
    fireEvent.click(screen.getByLabelText('勾选导入 Codex CLI'));
    fireEvent.click(screen.getByRole('button', { name: '导入已选（1）' }));
    await waitFor(() => {
      expect(onImportDiscoveredAgents).toHaveBeenCalledWith(['codex-aaa']);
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
    fireEvent.click(screen.getByRole('button', { name: /展开查看 1 个已隐藏会话/ }));
    fireEvent.click(screen.getByRole('button', { name: '恢复会话 旧调试会话' }));
    await waitFor(() => {
      expect(onRestoreHiddenSession).toHaveBeenCalledWith('hid-1');
    });

    fireEvent.click(screen.getByRole('button', { name: '全部恢复' }));
    await waitFor(() => {
      expect(onRestoreAllHiddenSessions).toHaveBeenCalledTimes(1);
    });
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
