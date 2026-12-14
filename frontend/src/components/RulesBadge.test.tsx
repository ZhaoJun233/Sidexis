import { fireEvent, render, screen } from '@testing-library/react';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import App from '../App';
import { EMPTY_SNAPSHOT, type AgentRulesView, type AppSnapshot } from '../types/sidexis';

function buildSnapshotWithRules(
  rules: AgentRulesView | null | undefined,
  privacyMode = false,
): AppSnapshot {
  return {
    ...EMPTY_SNAPSHOT,
    generatedAtMs: 1_700_000_000_000,
    activeSessionId: 'sess-1',
    sessions: [
      {
        id: 'sess-1',
        source: 'claude',
        name: '通用规则感知会话',
        projectPath: 'E:\\workspace\\demo',
        model: 'claude-sonnet-4-5',
        status: 'active',
        contextRatio: 0.4,
        alertLevel: 'none',
        runningSubagents: 0,
        updatedAtMs: 1_700_000_000_000,
      },
    ],
    activeSession: {
      id: 'sess-1',
      source: 'claude',
      name: '通用规则感知会话',
      projectPath: 'E:\\workspace\\demo',
      logPath: 'E:\\logs\\sess-1.jsonl',
      model: 'claude-sonnet-4-5',
      status: 'active',
      startedAtMs: 1_699_999_500_000,
      updatedAtMs: 1_700_000_000_000,
      context: {
        currentTokens: 80_000,
        windowTokens: 200_000,
        ratio: 0.4,
        level: 'green',
        warnThreshold: 0.65,
        redThreshold: 0.8,
        totalInputTokens: 50_000,
        totalOutputTokens: 10_000,
        totalCacheCreationTokens: 0,
        totalCacheReadTokens: 20_000,
        cacheHitRate: 0.28,
        estimatedCostUsd: 0.12,
        hasCost: true,
        compactCount: 0,
        windowOverride: 0,
      },
      subagents: [],
      archivedSubagents: [],
      logs: [],
      pendingPermissionCount: 0,
      errorCount: 0,
    },
    rules,
    config: {
      ...EMPTY_SNAPSHOT.config,
      privacyMode,
    },
  };
}

describe('本地通用 Agent 规则文件只读感知与隐私保护', () => {
  beforeEach(() => {
    window.go = {
      main: {
        App: {
          RefreshAgentRules: vi.fn().mockResolvedValue({
            globalCount: 1,
            workspaceCount: 1,
            globalFiles: ['~/.claude/CLAUDE.md'],
            workspaceFiles: ['AGENTS.md'],
          }),
          ScanLocalAgents: vi.fn().mockResolvedValue([]),
        },
      },
    };
  });

  it('未检测到规则文件时主侧边栏零占位', () => {
    render(
      <App
        initialSnapshot={buildSnapshotWithRules({
          globalCount: 0,
          workspaceCount: 0,
        })}
      />,
    );
    expect(screen.queryByTestId('rules-badge')).not.toBeInTheDocument();
  });

  it('检测到规则文件时展示克制徽标，点击展开工作区与全局文件并支持手动刷新', () => {
    render(
      <App
        initialSnapshot={buildSnapshotWithRules({
          globalCount: 1,
          workspaceCount: 2,
          globalFiles: ['~/.claude/CLAUDE.md'],
          workspaceFiles: ['AGENTS.md', 'CLAUDE.md'],
        })}
      />,
    );

    const badge = screen.getByTestId('rules-badge');
    expect(badge).toHaveTextContent('3');
    expect(screen.queryByTestId('rules-detail')).not.toBeInTheDocument();

    fireEvent.click(badge);
    const detail = screen.getByTestId('rules-detail');
    expect(detail).toHaveTextContent('工作区 2 · 全局 1');
    expect(detail).toHaveTextContent('AGENTS.md');
    expect(detail).toHaveTextContent('CLAUDE.md');
    expect(detail).toHaveTextContent('~/.claude/CLAUDE.md');

    fireEvent.click(screen.getByRole('button', { name: '重新检测本地规则文件' }));
    expect(window.go?.main?.App?.RefreshAgentRules).toHaveBeenCalledTimes(1);
  });

  it('隐私模式下仅显示命中数量，绝不展示具体文件名与路径线索', () => {
    render(
      <App
        initialSnapshot={buildSnapshotWithRules(
          {
            globalCount: 1,
            workspaceCount: 1,
            globalFiles: ['~/.claude/CLAUDE.md'],
            workspaceFiles: ['AGENTS.md'],
          },
          true,
        )}
      />,
    );

    fireEvent.click(screen.getByTestId('rules-badge'));
    const detail = screen.getByTestId('rules-detail');
    expect(detail).toHaveTextContent('工作区 1 · 全局 1');
    expect(screen.getByTestId('rules-privacy-note')).toHaveTextContent('隐私模式下仅显示命中数量');
    expect(detail).not.toHaveTextContent('AGENTS.md');
    expect(detail).not.toHaveTextContent('CLAUDE.md');
  });
});
