import { act, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import { EMPTY_SNAPSHOT } from '../types/sidexis';
import { SettingsView } from './SettingsView';
import { WebDAVSyncSettings } from './WebDAVSyncSettings';

describe('WebDAVSyncSettings 通用 WebDAV 配置同步分区', () => {
  it('默认远端路径免手填，支持自定义路径、保存 DPAPI 凭据并清除已存密钥', async () => {
    const onUpdateConfig = vi.fn().mockResolvedValue(null);
    const { rerender } = render(
      <WebDAVSyncSettings
        syncConfig={{ hasPassword: false }}
        privacyMode={false}
        onUpdateConfig={onUpdateConfig}
        onTestWebDAVSync={vi.fn()}
        onPushWebDAVSync={vi.fn()}
        onPullWebDAVSync={vi.fn()}
      />,
    );

    // 默认显示免手填远端路径提示，点击「自定义」才展开路径输入框
    expect(screen.getByText('sidexis/config-profile.v1.json')).toBeInTheDocument();
    expect(screen.queryByLabelText('WebDAV 远端文件路径')).toBeNull();
    fireEvent.click(screen.getByRole('button', { name: '自定义' }));

    fireEvent.change(screen.getByLabelText('WebDAV 端点地址'), {
      target: { value: 'https://dav.example.com/dav' },
    });
    fireEvent.change(screen.getByLabelText('WebDAV 远端文件路径'), {
      target: { value: 'sidexis/work.v1.json' },
    });
    fireEvent.change(screen.getByLabelText('WebDAV 用户名'), {
      target: { value: 'sync-user' },
    });
    const passInput = screen.getByLabelText('WebDAV 密码') as HTMLInputElement;
    expect(passInput.type).toBe('password');
    fireEvent.change(passInput, { target: { value: 'my-secret-pass' } });

    fireEvent.click(screen.getByRole('button', { name: '保存配置' }));

    await waitFor(() => {
      expect(onUpdateConfig).toHaveBeenCalledWith({
        webdavSync: {
          endpoint: 'https://dav.example.com/dav',
          remotePath: 'sidexis/work.v1.json',
          username: 'sync-user',
          secretEnv: '',
          plainPassword: 'my-secret-pass',
          clearPassword: false,
        },
      });
    });
    // 保存成功后必须立即清空明文密码输入
    expect(passInput.value).toBe('');
    expect(screen.getByTestId('webdav-sync-status')).toHaveTextContent('WebDAV 同步配置已保存');

    // 重新渲染为已保存 DPAPI 密文态：不回显密码明文，显示状态徽标并可清除密钥
    rerender(
      <WebDAVSyncSettings
        syncConfig={{
          endpoint: 'https://dav.example.com/dav',
          remotePath: 'sidexis/work.v1.json',
          username: 'sync-user',
          hasPassword: true,
          lastSyncAtMs: 1_700_000_000_000,
          lastSyncAction: 'push',
        }}
        privacyMode={false}
        onUpdateConfig={onUpdateConfig}
      />,
    );
    expect(screen.getByText('已 DPAPI 加密')).toBeInTheDocument();
    expect(screen.getByLabelText('WebDAV 密码')).toHaveValue('');

    fireEvent.click(screen.getByLabelText('清除已保存的 WebDAV 密钥'));
    await waitFor(() => {
      expect(onUpdateConfig).toHaveBeenLastCalledWith({
        webdavSync: {
          endpoint: 'https://dav.example.com/dav',
          remotePath: 'sidexis/work.v1.json',
          username: 'sync-user',
          secretEnv: '',
          plainPassword: undefined,
          clearPassword: true,
        },
      });
    });
  });

  it('支持环境变量认证、一键测试连接、上传脱敏配置、拉取合并与错误提示', async () => {
    const onUpdateConfig = vi.fn().mockResolvedValue(null);
    const onTestWebDAVSync = vi
      .fn()
      .mockResolvedValue({ result: { action: 'test', message: 'WebDAV 连接测试通过' } });
    const onPushWebDAVSync = vi.fn().mockResolvedValue({
      result: { action: 'push', message: '已上传脱敏配置（剥离 1 项凭据，跳过 0 项敏感或本机路径条目）' },
    });
    const onPullWebDAVSync = vi
      .fn()
      .mockResolvedValueOnce({
        result: { action: 'pull', message: '已拉取并合并非敏感偏好配置（保留本机路径、凭据、订阅与会话别名）' },
      })
      .mockResolvedValueOnce({
        error: '拉取配置快照失败：远端尚未存在配置快照或路径不存在（HTTP 404）',
      });

    render(
      <WebDAVSyncSettings
        syncConfig={{
          endpoint: 'https://dav.example.com/dav',
          username: 'env-user',
          secretEnv: '${SIDEXIS_WEBDAV_PASSWORD}',
          hasPassword: false,
        }}
        privacyMode={false}
        onUpdateConfig={onUpdateConfig}
        onTestWebDAVSync={onTestWebDAVSync}
        onPushWebDAVSync={onPushWebDAVSync}
        onPullWebDAVSync={onPullWebDAVSync}
      />,
    );

    expect(screen.getByLabelText('WebDAV 凭据保存方式')).toHaveValue('env');
    expect(screen.getByLabelText('WebDAV 密码环境变量')).toHaveValue('${SIDEXIS_WEBDAV_PASSWORD}');

    // 测试连接
    fireEvent.click(screen.getByRole('button', { name: '测试连接' }));
    await waitFor(() => {
      expect(onTestWebDAVSync).toHaveBeenCalledTimes(1);
      expect(screen.getByTestId('webdav-sync-status')).toHaveTextContent('WebDAV 连接测试通过');
    });

    // 展开自定义路径并修改后直接点击上传：自动先保存修改，再执行上传
    fireEvent.click(screen.getByRole('button', { name: '自定义' }));
    fireEvent.change(screen.getByLabelText('WebDAV 远端文件路径'), {
      target: { value: 'sidexis/custom.v1.json' },
    });
    fireEvent.click(screen.getByRole('button', { name: '上传脱敏配置' }));
    await waitFor(() => {
      expect(onUpdateConfig).toHaveBeenCalledTimes(1);
      expect(onPushWebDAVSync).toHaveBeenCalledTimes(1);
      expect(screen.getByTestId('webdav-sync-status')).toHaveTextContent('剥离 1 项凭据');
    });

    // 拉取并合并成功
    fireEvent.click(screen.getByRole('button', { name: '拉取并合并' }));
    await waitFor(() => {
      expect(onPullWebDAVSync).toHaveBeenCalledTimes(1);
      expect(screen.getByTestId('webdav-sync-status')).toHaveTextContent('已拉取并合并');
    });

    // 拉取失败展示清晰错误提示
    fireEvent.click(screen.getByRole('button', { name: '拉取并合并' }));
    await waitFor(() => {
      expect(screen.getByTestId('webdav-sync-error')).toHaveTextContent('HTTP 404');
    });
  });

  it('隐私模式在 SettingsView「同步与高级」分组中保持停留在当前页、完整隐藏敏感输入并丢弃晚到响应', async () => {
    const pendingTest: Array<(res: { result?: { action: string; message: string }; error?: string }) => void> = [];
    const onTestWebDAVSync = vi.fn(
      () =>
        new Promise<{ result?: { action: string; message: string }; error?: string }>((resolve) => {
          pendingTest.push(resolve);
        }),
    );
    const onPushWebDAVSync = vi.fn();
    const onPullWebDAVSync = vi.fn();

    const makeView = (privacyMode: boolean) => (
      <SettingsView
        config={{
          ...EMPTY_SNAPSHOT.config,
          privacyMode,
          webdavSync: {
            endpoint: privacyMode ? '[REDACTED]' : 'https://dav.secret.invalid/Users/Alice',
            remotePath: privacyMode ? '[REDACTED]' : 'team/alice.json',
            username: privacyMode ? '[REDACTED]' : 'alice-sync',
            secretEnv: privacyMode ? '[REDACTED]' : 'ALICE_DAV_TOKEN',
            hasPassword: false,
          },
        }}
        onUpdateConfig={vi.fn().mockResolvedValue(null)}
        onScanLocalAgents={vi.fn().mockResolvedValue([])}
        onImportDiscoveredAgents={vi.fn().mockResolvedValue(null)}
        onSetAgentEnabled={vi.fn().mockResolvedValue(null)}
        onRemoveAgent={vi.fn().mockResolvedValue(null)}
        onRestoreHiddenSession={vi.fn().mockResolvedValue(null)}
        onRestoreAllHiddenSessions={vi.fn().mockResolvedValue(null)}
        onTestWebDAVSync={onTestWebDAVSync}
        onPushWebDAVSync={onPushWebDAVSync}
        onPullWebDAVSync={onPullWebDAVSync}
        onClose={vi.fn()}
      />
    );

    const { container, rerender } = render(makeView(false));
    fireEvent.click(screen.getByRole('tab', { name: '同步与高级' }));
    expect(screen.getByLabelText('WebDAV 端点地址')).toHaveValue('https://dav.secret.invalid/Users/Alice');

    // 发起测试连接并在返回前切换进入隐私模式
    fireEvent.click(screen.getByRole('button', { name: '测试连接' }));
    expect(onTestWebDAVSync).toHaveBeenCalledTimes(1);

    rerender(makeView(true));
    // 隐私模式切换后仍停留在「同步与高级」分组，并立即清空敏感字段
    expect(screen.getByTestId('webdav-privacy-notice')).toBeInTheDocument();
    expect(container.innerHTML).not.toContain('dav.secret.invalid');
    expect(container.innerHTML).not.toContain('alice-sync');
    expect(container.innerHTML).not.toContain('ALICE_DAV_TOKEN');
    expect(screen.getByLabelText('WebDAV 端点地址')).toBeDisabled();
    expect(screen.getByLabelText('WebDAV 端点地址')).toHaveValue('');
    expect(screen.getByRole('button', { name: '保存配置' })).toBeDisabled();
    expect(screen.getByRole('button', { name: '测试连接' })).toBeDisabled();
    expect(screen.getByRole('button', { name: '上传脱敏配置' })).toBeDisabled();
    expect(screen.getByRole('button', { name: '拉取并合并' })).toBeDisabled();

    // 旧请求在隐私模式切换后晚到，绝不回填状态提示
    await act(async () => {
      pendingTest[0]({ result: { action: 'test', message: '不应出现的旧成功提示' } });
    });
    expect(screen.queryByTestId('webdav-sync-status')).toBeNull();
    expect(onPushWebDAVSync).not.toHaveBeenCalled();
    expect(onPullWebDAVSync).not.toHaveBeenCalled();
  });
});
