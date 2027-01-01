import { useEffect, useRef, useState } from 'react';
import {
  CloudDownload,
  CloudUpload,
  FolderCog,
  KeyRound,
  PlugZap,
  RotateCcw,
  Save,
  ShieldAlert,
  Trash2,
} from 'lucide-react';
import type {
  ConfigPatch,
  WebDAVSyncPatch,
  WebDAVSyncResult,
  WebDAVSyncSummary,
} from '../types/sidexis';
import { formatTime } from '../utils/format';

export interface WebDAVSyncActionOutcome {
  result?: WebDAVSyncResult;
  error?: string;
}

export interface WebDAVSyncSettingsProps {
  syncConfig?: WebDAVSyncSummary;
  privacyMode: boolean;
  onUpdateConfig: (patch: ConfigPatch) => Promise<string | null>;
  onTestWebDAVSync?: (draft: WebDAVSyncPatch) => Promise<WebDAVSyncActionOutcome>;
  onPushWebDAVSync?: () => Promise<WebDAVSyncActionOutcome>;
  onPullWebDAVSync?: () => Promise<WebDAVSyncActionOutcome>;
}

const DEFAULT_REMOTE_PATH = 'sidexis/config-profile.v1.json';

// 通用标准 WebDAV 非敏感偏好配置同步分区（默认远端路径免手填，远端强制 HTTPS，凭据走 DPAPI 或环境变量）
export function WebDAVSyncSettings({
  syncConfig,
  privacyMode,
  onUpdateConfig,
  onTestWebDAVSync,
  onPushWebDAVSync,
  onPullWebDAVSync,
}: WebDAVSyncSettingsProps) {
  const initialRemotePath = privacyMode ? '' : syncConfig?.remotePath || '';
  const [endpoint, setEndpoint] = useState(privacyMode ? '' : syncConfig?.endpoint || '');
  const [remotePath, setRemotePath] = useState(initialRemotePath);
  const [customPathOpen, setCustomPathOpen] = useState(
    !privacyMode && Boolean(initialRemotePath && initialRemotePath !== DEFAULT_REMOTE_PATH),
  );
  const [username, setUsername] = useState(privacyMode ? '' : syncConfig?.username || '');
  const [secretMode, setSecretMode] = useState<'dpapi' | 'env'>(
    !privacyMode && syncConfig?.secretEnv ? 'env' : 'dpapi',
  );
  const [secretEnv, setSecretEnv] = useState(privacyMode ? '' : syncConfig?.secretEnv || '');
  const [plainPassword, setPlainPassword] = useState('');

  const [busyAction, setBusyAction] = useState<null | 'save' | 'test' | 'push' | 'pull' | 'clear'>(
    null,
  );
  const [statusMsg, setStatusMsg] = useState<string | null>(null);
  const [errorMsg, setErrorMsg] = useState<string | null>(null);

  const opVersion = useRef(0);
  useEffect(() => {
    return () => {
      opVersion.current++;
    };
  }, []);

  const savedEndpoint = privacyMode ? '' : syncConfig?.endpoint || '';
  const savedRemotePath = privacyMode ? '' : syncConfig?.remotePath || '';
  const savedUsername = privacyMode ? '' : syncConfig?.username || '';
  const savedSecretEnv = privacyMode ? '' : syncConfig?.secretEnv || '';
  const hasSavedPassword = Boolean(syncConfig?.hasPassword);

  const currentSecretEnv = secretMode === 'env' ? secretEnv.trim() : '';
  const hasUnsavedChanges =
    endpoint.trim() !== savedEndpoint ||
    remotePath.trim() !== savedRemotePath ||
    username.trim() !== savedUsername ||
    currentSecretEnv !== savedSecretEnv ||
    (secretMode === 'dpapi' && plainPassword !== '');

  const buildPatch = (clearPassword = false): WebDAVSyncPatch => ({
    endpoint: endpoint.trim(),
    remotePath: remotePath.trim(),
    username: username.trim(),
    secretEnv: secretMode === 'env' ? secretEnv.trim() : '',
    plainPassword:
      !clearPassword && secretMode === 'dpapi' && plainPassword !== '' ? plainPassword : undefined,
    clearPassword,
  });

  const handleSave = async () => {
    if (privacyMode || busyAction !== null) {
      return;
    }
    const version = ++opVersion.current;
    setBusyAction('save');
    setErrorMsg(null);
    setStatusMsg(null);
    try {
      const err = await onUpdateConfig({ webdavSync: buildPatch(false) });
      if (version !== opVersion.current) return;
      if (err) {
        setErrorMsg(err);
        return;
      }
      setPlainPassword('');
      setStatusMsg(endpoint.trim() ? 'WebDAV 同步配置已保存' : '已清空 WebDAV 同步配置');
    } finally {
      if (version === opVersion.current) setBusyAction(null);
    }
  };

  const handleClearPassword = async () => {
    if (privacyMode || busyAction !== null) {
      return;
    }
    const version = ++opVersion.current;
    setBusyAction('clear');
    setErrorMsg(null);
    setStatusMsg(null);
    try {
      const err = await onUpdateConfig({ webdavSync: buildPatch(true) });
      if (version !== opVersion.current) return;
      if (err) {
        setErrorMsg(err);
        return;
      }
      setPlainPassword('');
      setStatusMsg('已清除本地保存的 WebDAV 密文');
    } finally {
      if (version === opVersion.current) setBusyAction(null);
    }
  };

  const handleTest = async () => {
    if (privacyMode || busyAction !== null) {
      return;
    }
    if (!endpoint.trim()) {
      setErrorMsg('请先填写 WebDAV 端点地址');
      setStatusMsg(null);
      return;
    }
    if (!onTestWebDAVSync) {
      setErrorMsg('当前环境不支持测试 WebDAV 连接');
      return;
    }
    const version = ++opVersion.current;
    setBusyAction('test');
    setErrorMsg(null);
    setStatusMsg(null);
    try {
      const { result, error } = await onTestWebDAVSync(buildPatch(false));
      if (version !== opVersion.current) return;
      if (error) {
        setErrorMsg(error);
        return;
      }
      const base = result?.message || 'WebDAV 连接测试通过';
      setStatusMsg(hasUnsavedChanges ? `${base}（点上传/拉取将自动保存修改）` : base);
    } finally {
      if (version === opVersion.current) setBusyAction(null);
    }
  };

  const ensureSavedBeforeSync = async (version: number): Promise<boolean> => {
    if (!hasUnsavedChanges) {
      return true;
    }
    const saveErr = await onUpdateConfig({ webdavSync: buildPatch(false) });
    if (version !== opVersion.current) return false;
    if (saveErr) {
      setErrorMsg(saveErr);
      return false;
    }
    setPlainPassword('');
    return true;
  };

  const handlePush = async () => {
    if (privacyMode || busyAction !== null) {
      return;
    }
    if (!endpoint.trim()) {
      setErrorMsg('请先填写 WebDAV 端点地址');
      setStatusMsg(null);
      return;
    }
    if (!onPushWebDAVSync) {
      setErrorMsg('当前环境不支持上传配置');
      return;
    }
    const version = ++opVersion.current;
    setBusyAction('push');
    setErrorMsg(null);
    setStatusMsg(null);
    try {
      const ok = await ensureSavedBeforeSync(version);
      if (!ok || version !== opVersion.current) return;
      const { result, error } = await onPushWebDAVSync();
      if (version !== opVersion.current) return;
      if (error) {
        setErrorMsg(error);
        return;
      }
      setStatusMsg(result?.message || '已上传脱敏偏好配置');
    } finally {
      if (version === opVersion.current) setBusyAction(null);
    }
  };

  const handlePull = async () => {
    if (privacyMode || busyAction !== null) {
      return;
    }
    if (!endpoint.trim()) {
      setErrorMsg('请先填写 WebDAV 端点地址');
      setStatusMsg(null);
      return;
    }
    if (!onPullWebDAVSync) {
      setErrorMsg('当前环境不支持拉取配置');
      return;
    }
    const version = ++opVersion.current;
    setBusyAction('pull');
    setErrorMsg(null);
    setStatusMsg(null);
    try {
      const ok = await ensureSavedBeforeSync(version);
      if (!ok || version !== opVersion.current) return;
      const { result, error } = await onPullWebDAVSync();
      if (version !== opVersion.current) return;
      if (error) {
        setErrorMsg(error);
        return;
      }
      setStatusMsg(result?.message || '已拉取并合并非敏感偏好配置');
    } finally {
      if (version === opVersion.current) setBusyAction(null);
    }
  };

  const fieldCls =
    'font-data min-w-0 w-full rounded-md border border-white/[0.14] bg-[var(--sx-code-bg)] px-2.5 py-1.5 text-[12px] text-[#F8FAFC] placeholder-[#94A3B8] outline-none focus:border-sky-400/60';
  const secondaryBtnCls =
    'inline-flex min-w-0 items-center justify-center gap-1 rounded-md border border-white/[0.14] bg-white/[0.06] px-2 py-1.5 text-[11.5px] font-medium text-[#E2E8F0] transition-colors hover:bg-white/[0.12]';
  const primaryBtnCls =
    'inline-flex min-w-0 items-center justify-center gap-1 rounded-md border border-sky-400/40 bg-sky-500/[0.20] px-2 py-1.5 text-[11.5px] font-medium text-sky-100 transition-colors hover:bg-sky-500/30';

  return (
    <div data-testid="webdav-sync-section" className="min-w-0 space-y-2 text-[12px]">
      {privacyMode ? (
        <div
          data-testid="webdav-privacy-notice"
          className="flex items-start gap-1.5 rounded-lg border border-amber-400/30 bg-amber-500/[0.10] px-2.5 py-2 text-[11.5px] text-amber-200"
        >
          <ShieldAlert className="mt-0.5 h-3.5 w-3.5 shrink-0" />
          <span>隐私模式下已隐藏 WebDAV 连接信息并禁用外部配置同步</span>
        </div>
      ) : (
        <p className="text-[11.5px] leading-relaxed text-[#94A3B8]">
          仅按白名单同步非敏感偏好（主题、阈值、单价与无凭据模板），远端强制 HTTPS，绝不同步密钥、本机路径、订阅或会话别名。
        </p>
      )}

      <fieldset
        disabled={privacyMode || busyAction !== null}
        className="min-w-0 space-y-2 disabled:opacity-60"
      >
        <input
          type="url"
          aria-label="WebDAV 端点地址"
          value={privacyMode ? '' : endpoint}
          onChange={(e) => setEndpoint(e.target.value)}
          placeholder={
            privacyMode ? '隐私模式下已隐藏' : 'https://dav.example.com/dav'
          }
          autoComplete="off"
          className={fieldCls}
        />

        <input
          type="text"
          aria-label="WebDAV 用户名"
          value={privacyMode ? '' : username}
          onChange={(e) => setUsername(e.target.value)}
          placeholder={privacyMode ? '隐私模式下已隐藏' : '可选：WebDAV 用户名'}
          autoComplete="off"
          className={fieldCls}
        />

        <div className="flex min-w-0 items-center gap-1.5">
          <select
            aria-label="WebDAV 凭据保存方式"
            value={secretMode}
            onChange={(e) => {
              const nextMode = e.target.value as 'dpapi' | 'env';
              setSecretMode(nextMode);
              setPlainPassword('');
            }}
            className="shrink-0 rounded-md border border-white/[0.14] bg-[var(--sx-code-bg)] px-2 py-1.5 text-[11.5px] text-[#F8FAFC] outline-none focus:border-sky-400/60"
          >
            <option value="dpapi">DPAPI 加密</option>
            <option value="env">环境变量</option>
          </select>

          {secretMode === 'dpapi' ? (
            <input
              type="password"
              aria-label="WebDAV 密码"
              value={privacyMode ? '' : plainPassword}
              onChange={(e) => setPlainPassword(e.target.value)}
              placeholder={
                privacyMode
                  ? '隐私模式下已隐藏'
                  : hasSavedPassword
                    ? '已加密（留空保持不变）'
                    : '可选：密码 / 应用密码'
              }
              autoComplete="new-password"
              className="font-data min-w-0 flex-1 rounded-md border border-white/[0.14] bg-[var(--sx-code-bg)] px-2.5 py-1.5 text-[12px] text-[#F8FAFC] placeholder-[#94A3B8] outline-none focus:border-sky-400/60"
            />
          ) : (
            <input
              type="text"
              aria-label="WebDAV 密码环境变量"
              value={privacyMode ? '' : secretEnv}
              onChange={(e) => setSecretEnv(e.target.value)}
              placeholder={privacyMode ? '隐私模式下已隐藏' : '${SIDEXIS_WEBDAV_PASSWORD}'}
              autoComplete="off"
              className="font-data min-w-0 flex-1 rounded-md border border-white/[0.14] bg-[var(--sx-code-bg)] px-2.5 py-1.5 text-[12px] text-[#F8FAFC] placeholder-[#94A3B8] outline-none focus:border-sky-400/60"
            />
          )}
        </div>

        {/* 远端路径免手填：默认使用 sidexis/config-profile.v1.json，按需展开自定义 */}
        {!privacyMode && !customPathOpen ? (
          <div className="flex items-center justify-between gap-1.5 rounded-md border border-white/[0.08] bg-black/20 px-2 py-1.5 text-[11px] text-[#94A3B8]">
            <span title={DEFAULT_REMOTE_PATH} className="min-w-0 truncate">
              默认路径：<span className="font-data text-[10.5px] text-[#CBD5E1]">{DEFAULT_REMOTE_PATH}</span>
            </span>
            <button
              type="button"
              onClick={() => setCustomPathOpen(true)}
              className="inline-flex shrink-0 items-center gap-0.5 rounded px-1.5 py-0.5 text-sky-300 hover:bg-white/[0.08]"
            >
              <FolderCog className="h-3 w-3" />
              自定义
            </button>
          </div>
        ) : (
          <div className="space-y-1">
            <div className="flex items-center justify-between text-[11px] text-[#94A3B8]">
              <span>远端同步文件路径（留空用默认路径）</span>
              {!privacyMode && (
                <button
                  type="button"
                  onClick={() => {
                    setRemotePath('');
                    setCustomPathOpen(false);
                  }}
                  className="inline-flex items-center gap-0.5 rounded px-1 py-0.5 text-[#CBD5E1] hover:bg-white/[0.08]"
                >
                  <RotateCcw className="h-3 w-3" />
                  恢复默认
                </button>
              )}
            </div>
            <input
              type="text"
              aria-label="WebDAV 远端文件路径"
              value={privacyMode ? '' : remotePath}
              onChange={(e) => setRemotePath(e.target.value)}
              placeholder={privacyMode ? '隐私模式下已隐藏' : DEFAULT_REMOTE_PATH}
              autoComplete="off"
              className={fieldCls}
            />
          </div>
        )}

        {!privacyMode && (hasSavedPassword || savedSecretEnv || syncConfig?.lastSyncAtMs) && (
          <div className="flex flex-wrap items-center justify-between gap-1.5 rounded-md border border-white/[0.08] bg-black/25 px-2 py-1.5 text-[11px] text-[#CBD5E1]">
            <div className="flex min-w-0 flex-wrap items-center gap-2">
              {savedSecretEnv ? (
                <span className="inline-flex max-w-full items-center gap-0.5 truncate text-emerald-300">
                  <KeyRound className="h-3 w-3 shrink-0" />
                  <span className="font-data truncate">{savedSecretEnv}</span>
                </span>
              ) : hasSavedPassword ? (
                <span className="inline-flex items-center gap-0.5 text-emerald-300">
                  <KeyRound className="h-3 w-3 shrink-0" />
                  已 DPAPI 加密
                </span>
              ) : null}

              {syncConfig?.lastSyncAtMs ? (
                <span className="tabular-nums font-data text-[#94A3B8]">
                  上次{syncConfig.lastSyncAction === 'pull' ? '拉取' : '上传'}{' '}
                  {formatTime(syncConfig.lastSyncAtMs)}
                </span>
              ) : null}
            </div>

            {hasSavedPassword && (
              <button
                type="button"
                aria-label="清除已保存的 WebDAV 密钥"
                onClick={() => void handleClearPassword()}
                className="inline-flex shrink-0 items-center gap-0.5 rounded px-1.5 py-0.5 text-[11px] text-[#94A3B8] hover:bg-rose-500/20 hover:text-rose-300"
              >
                <Trash2 className="h-3 w-3" />
                清除密钥
              </button>
            )}
          </div>
        )}

        <div className="grid grid-cols-2 gap-1.5">
          <button type="button" onClick={() => void handlePush()} className={primaryBtnCls}>
            <CloudUpload className="h-3.5 w-3.5 shrink-0" />
            {busyAction === 'push' ? '上传中…' : '上传脱敏配置'}
          </button>
          <button type="button" onClick={() => void handlePull()} className={primaryBtnCls}>
            <CloudDownload className="h-3.5 w-3.5 shrink-0" />
            {busyAction === 'pull' ? '拉取中…' : '拉取并合并'}
          </button>
          <button type="button" onClick={() => void handleTest()} className={secondaryBtnCls}>
            <PlugZap className="h-3.5 w-3.5 shrink-0" />
            {busyAction === 'test' ? '测试中…' : '测试连接'}
          </button>
          <button type="button" onClick={() => void handleSave()} className={secondaryBtnCls}>
            <Save className="h-3.5 w-3.5 shrink-0" />
            {busyAction === 'save' ? '保存中…' : '保存配置'}
          </button>
        </div>

        {!privacyMode && hasUnsavedChanges && (
          <div className="text-[11px] text-[#94A3B8]">
            提示：直接点击「上传」或「拉取」会自动保存当前修改。
          </div>
        )}
      </fieldset>

      {!privacyMode && errorMsg && (
        <div
          role="alert"
          data-testid="webdav-sync-error"
          className="sx-reveal break-words rounded-lg border border-rose-500/45 px-2.5 py-1.5 text-[11.5px] text-rose-100"
        >
          {errorMsg}
        </div>
      )}
      {!privacyMode && statusMsg && (
        <div
          role="status"
          data-testid="webdav-sync-status"
          className="sx-reveal break-words rounded-lg border border-emerald-400/40 px-2.5 py-1.5 text-[11.5px] text-emerald-100"
        >
          {statusMsg}
        </div>
      )}
    </div>
  );
}
