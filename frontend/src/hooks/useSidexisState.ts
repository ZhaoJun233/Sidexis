import { useCallback, useEffect, useRef, useState } from 'react';
import {
  EMPTY_SNAPSHOT,
  type AgentRulesView,
  type AppSnapshot,
  type ConfigPatch,
  type DiscoveredAgentView,
  type DockEdge,
  type MetricsExportRequest,
  type MetricsExportResult,
  type QueryRange,
  type QueryResult,
  type WebDAVSyncPatch,
  type WebDAVSyncResult,
} from '../types/sidexis';

// 声明 Wails v2 在 WebView2 中注入的全局桥接对象，确保脱离桌面运行时单测也能安全降级
interface WailsAppBridge {
  DragPill?: () => Promise<void>;
  GetSnapshot?: () => Promise<AppSnapshot>;
  SelectSession?: (sessionID: string) => Promise<void>;
  TogglePin?: () => Promise<boolean>;
  ToggleAlwaysOnTop?: () => Promise<boolean>;
  ToggleDND?: () => Promise<boolean>;
  TogglePrivacy?: () => Promise<boolean>;
  ToggleCollapsed?: () => Promise<boolean>;
  ToggleWideMode?: () => Promise<boolean>;
  SetWideMode?: (wide: boolean) => Promise<boolean>;
  RefreshQuotas?: () => Promise<string | void>;
  ExportMetricsSummary?: (req: MetricsExportRequest) => Promise<MetricsExportResult>;
  QueryRequests?: (timeRange: string, forceRefresh: boolean) => Promise<QueryResult>;
  SnapToEdge?: (edge: string) => Promise<void>;
  SetMockMode?: (enabled: boolean) => Promise<void>;
  DismissSubagentError?: (sessionID: string, subagentID: string) => Promise<void>;
  SetSessionWindowOverride?: (sessionID: string, tokens: number) => Promise<void>;
  UpdateConfig?: (patch: ConfigPatch) => Promise<unknown>;
  SubscriptionLogins?: () => Promise<string[]>;
  LoginSubscription?: (provider: string, id: string) => Promise<void>;
  CancelSubscriptionLogin?: () => Promise<void>;
  OpenPathInExplorer?: (sessionId: string, target: 'log' | 'project') => Promise<void>;
  HideToTray?: () => Promise<void>;
  ScanLocalAgents?: () => Promise<DiscoveredAgentView[]>;
  ImportDiscoveredAgents?: (candidateIDs: string[]) => Promise<unknown>;
  SetAgentEnabled?: (agentID: string, enabled: boolean) => Promise<unknown>;
  RemoveAgent?: (agentID: string) => Promise<unknown>;
  RenameSession?: (sessionID: string, customName: string) => Promise<void>;
  HideSession?: (sessionID: string) => Promise<void>;
  RestoreHiddenSession?: (sessionID: string) => Promise<void>;
  RestoreAllHiddenSessions?: () => Promise<void>;
  RefreshAgentRules?: () => Promise<AgentRulesView>;
  TestWebDAVSync?: (draft: WebDAVSyncPatch) => Promise<WebDAVSyncResult>;
  PushWebDAVSync?: () => Promise<WebDAVSyncResult>;
  PullWebDAVSync?: () => Promise<WebDAVSyncResult>;
}

interface WailsRuntimeBridge {
  EventsOn?: (eventName: string, callback: (data: AppSnapshot) => void) => () => void;
}

declare global {
  interface Window {
    WailsInvoke?: (message: string) => void;
    go?: {
      main?: {
        App?: WailsAppBridge;
      };
    };
    runtime?: WailsRuntimeBridge;
  }
}

export interface SidexisActions {
  selectSession: (sessionId: string) => Promise<void>;
  togglePin: () => Promise<void>;
  toggleAlwaysOnTop: () => Promise<void>;
  toggleDND: () => Promise<void>;
  togglePrivacy: () => Promise<void>;
  toggleCollapsed: () => Promise<void>;
  toggleWideMode: () => Promise<void>;
  setWideMode: (wide: boolean) => Promise<void>;
  refreshQuotas: () => Promise<string | void>;
  exportMetricsSummary: (req: MetricsExportRequest) => Promise<MetricsExportResult | null>;
  queryRequests: (timeRange: QueryRange, forceRefresh?: boolean) => Promise<QueryResult | null>;
  snapToEdge: (edge: DockEdge) => Promise<void>;
  setMockMode: (enabled: boolean) => Promise<void>;
  dismissSubagentError: (sessionId: string, subagentId: string) => Promise<void>;
  setSessionWindowOverride: (sessionId: string, tokens: number) => Promise<void>;
  updateConfig: (patch: ConfigPatch) => Promise<string | null>;
  openPathInExplorer: (sessionId: string, target: 'log' | 'project') => Promise<void>;
  hideToTray: () => Promise<void>;
  scanLocalAgents: () => Promise<DiscoveredAgentView[]>;
  importDiscoveredAgents: (candidateIds: string[]) => Promise<string | null>;
  setAgentEnabled: (agentId: string, enabled: boolean) => Promise<string | null>;
  removeAgent: (agentId: string) => Promise<string | null>;
  renameSession: (sessionId: string, customName: string) => Promise<string | null>;
  hideSession: (sessionId: string) => Promise<string | null>;
  restoreHiddenSession: (sessionId: string) => Promise<string | null>;
  restoreAllHiddenSessions: () => Promise<string | null>;
  refreshAgentRules: () => Promise<AgentRulesView | null>;
  testWebDAVSync: (
    draft: WebDAVSyncPatch,
  ) => Promise<{ result?: WebDAVSyncResult; error?: string }>;
  pushWebDAVSync: () => Promise<{ result?: WebDAVSyncResult; error?: string }>;
  pullWebDAVSync: () => Promise<{ result?: WebDAVSyncResult; error?: string }>;
}

function getBridge(): WailsAppBridge | undefined {
  return typeof window !== 'undefined' ? window.go?.main?.App : undefined;
}

// 统一封装 Wails 事件订阅与后端只读观测命令调用
export function useSidexisState(initialOverride?: AppSnapshot): {
  snapshot: AppSnapshot;
  actions: SidexisActions;
} {
  const [snapshot, setSnapshot] = useState<AppSnapshot>(initialOverride ?? EMPTY_SNAPSHOT);

  const latest = useRef(snapshot);
  const queryGeneration = useRef(0);
  const exportGeneration = useRef(0);
  const viewGeneration = useRef(0);
  const acceptSnapshot = useCallback((next: AppSnapshot) => {
    const prev = latest.current;
    if ((next.viewGeneration ?? 0) < (prev.viewGeneration ?? 0)) return;
    if (prev.config.privacyMode !== next.config.privacyMode || prev.viewGeneration !== next.viewGeneration || prev.activeSessionId !== next.activeSessionId) viewGeneration.current++;
    if (prev.config.hideCost !== next.config.hideCost) exportGeneration.current++;
    latest.current = next;
    setSnapshot(next);
  }, []);

  useEffect(() => {
    if (initialOverride) acceptSnapshot(initialOverride);
  }, [initialOverride, acceptSnapshot]);

  useEffect(() => {
    const bridge = getBridge();
    let active = true;
    let pushed = false;
    const unsubscribe = window.runtime?.EventsOn?.('sidexis:state', (nextSnap) => {
      if (active && nextSnap?.config) {
        pushed = true;
        acceptSnapshot(nextSnap);
      }
    });

    const initialView = viewGeneration.current;
    if (bridge?.GetSnapshot) {
      bridge
        .GetSnapshot()
        .then((snap) => {
          if (active && !pushed && initialView === viewGeneration.current && snap?.config) {
            acceptSnapshot(snap);
          }
        })
        .catch(() => {
          // 忽略非桌面环境下的拉取失败
        });
    }

    return () => {
      viewGeneration.current++;
      active = false;
      if (typeof unsubscribe === 'function') {
        unsubscribe();
      }
    };
  }, [acceptSnapshot]);

  const selectSession = useCallback(async (sessionId: string) => {
    await getBridge()?.SelectSession?.(sessionId);
  }, []);

  const togglePin = useCallback(async () => {
    await getBridge()?.TogglePin?.();
  }, []);

  const toggleAlwaysOnTop = useCallback(async () => {
    await getBridge()?.ToggleAlwaysOnTop?.();
  }, []);

  const toggleDND = useCallback(async () => {
    await getBridge()?.ToggleDND?.();
  }, []);

  const togglePrivacy = useCallback(async () => {
    viewGeneration.current++;
    await getBridge()?.TogglePrivacy?.();
  }, []);

  const toggleCollapsed = useCallback(async () => {
    await getBridge()?.ToggleCollapsed?.();
  }, []);

  const toggleWideMode = useCallback(async () => {
    const bridge = getBridge();
    if (bridge?.ToggleWideMode) {
      await bridge.ToggleWideMode();
      return;
    }
    setSnapshot((prev) => ({ ...prev, wideMode: !prev.wideMode }));
  }, []);

  const setWideMode = useCallback(async (wide: boolean) => {
    const bridge = getBridge();
    if (bridge?.SetWideMode) {
      await bridge.SetWideMode(wide);
      return;
    }
    setSnapshot((prev) => ({ ...prev, wideMode: wide }));
  }, []);

  const refreshQuotas = useCallback(async () => {
    const refresh = getBridge()?.RefreshQuotas;
    if (!refresh) throw new Error('额度刷新尚未就绪');
    return refresh();
  }, []);

  const queryRequests = useCallback(
    async (timeRange: QueryRange, forceRefresh = false): Promise<QueryResult | null> => {
      const bridge = getBridge();
      if (!bridge?.QueryRequests) {
        return null;
      }
      const generation = ++queryGeneration.current;
      const view = viewGeneration.current;
      const privacy = latest.current.config.privacyMode;
      const stale = () => generation !== queryGeneration.current || view !== viewGeneration.current || privacy !== latest.current.config.privacyMode;
      try {
        const result = await bridge.QueryRequests(timeRange, forceRefresh);
        return stale() ? null : result;
      } catch (error) {
        if (stale()) return null;
        throw error;
      }
    },
    [],
  );

  const snapToEdge = useCallback(async (edge: DockEdge) => {
    await getBridge()?.SnapToEdge?.(edge);
  }, []);

  const setMockMode = useCallback(async (enabled: boolean) => {
    await getBridge()?.SetMockMode?.(enabled);
  }, []);

  const dismissSubagentError = useCallback(async (sessionId: string, subagentId: string) => {
    await getBridge()?.DismissSubagentError?.(sessionId, subagentId);
  }, []);

  const setSessionWindowOverride = useCallback(async (sessionId: string, tokens: number) => {
    await getBridge()?.SetSessionWindowOverride?.(sessionId, tokens);
  }, []);

  const updateConfig = useCallback(async (patch: ConfigPatch): Promise<string | null> => {
    try {
      await getBridge()?.UpdateConfig?.(patch);
      return null;
    } catch (err) {
      return err instanceof Error ? err.message : String(err);
    }
  }, []);

  const openPathInExplorer = useCallback(async (sessionId: string, target: 'log' | 'project') => {
    if (!sessionId) {
      return;
    }
    await getBridge()?.OpenPathInExplorer?.(sessionId, target);
  }, []);

  const hideToTray = useCallback(async () => {
    await getBridge()?.HideToTray?.();
  }, []);

  const scanLocalAgents = useCallback(async (): Promise<DiscoveredAgentView[]> => {
    try {
      const list = await getBridge()?.ScanLocalAgents?.();
      return Array.isArray(list) ? list : [];
    } catch {
      return [];
    }
  }, []);

  const importDiscoveredAgents = useCallback(async (candidateIds: string[]): Promise<string | null> => {
    try {
      await getBridge()?.ImportDiscoveredAgents?.(candidateIds);
      return null;
    } catch (err) {
      return err instanceof Error ? err.message : String(err);
    }
  }, []);

  const setAgentEnabled = useCallback(async (agentId: string, enabled: boolean): Promise<string | null> => {
    try {
      await getBridge()?.SetAgentEnabled?.(agentId, enabled);
      return null;
    } catch (err) {
      return err instanceof Error ? err.message : String(err);
    }
  }, []);

  const removeAgent = useCallback(async (agentId: string): Promise<string | null> => {
    try {
      await getBridge()?.RemoveAgent?.(agentId);
      return null;
    } catch (err) {
      return err instanceof Error ? err.message : String(err);
    }
  }, []);

  const renameSession = useCallback(async (sessionId: string, customName: string): Promise<string | null> => {
    try {
      await getBridge()?.RenameSession?.(sessionId, customName);
      return null;
    } catch (err) {
      return err instanceof Error ? err.message : String(err);
    }
  }, []);

  const hideSession = useCallback(async (sessionId: string): Promise<string | null> => {
    try {
      await getBridge()?.HideSession?.(sessionId);
      return null;
    } catch (err) {
      return err instanceof Error ? err.message : String(err);
    }
  }, []);

  const restoreHiddenSession = useCallback(async (sessionId: string): Promise<string | null> => {
    try {
      await getBridge()?.RestoreHiddenSession?.(sessionId);
      return null;
    } catch (err) {
      return err instanceof Error ? err.message : String(err);
    }
  }, []);

  const restoreAllHiddenSessions = useCallback(async (): Promise<string | null> => {
    try {
      await getBridge()?.RestoreAllHiddenSessions?.();
      return null;
    } catch (err) {
      return err instanceof Error ? err.message : String(err);
    }
  }, []);

  const refreshAgentRules = useCallback(async (): Promise<AgentRulesView | null> => {
    try {
      const view = await getBridge()?.RefreshAgentRules?.();
      return view ?? null;
    } catch {
      return null;
    }
  }, []);

  const testWebDAVSync = useCallback(
    async (
      draft: WebDAVSyncPatch,
    ): Promise<{ result?: WebDAVSyncResult; error?: string }> => {
      const bridge = getBridge();
      if (!bridge?.TestWebDAVSync) {
        return { error: '当前非桌面运行环境，无法测试 WebDAV 连接' };
      }
      try {
        const result = await bridge.TestWebDAVSync(draft);
        return { result };
      } catch (err) {
        return { error: err instanceof Error ? err.message : String(err) };
      }
    },
    [],
  );

  const pushWebDAVSync = useCallback(
    async (): Promise<{ result?: WebDAVSyncResult; error?: string }> => {
      const bridge = getBridge();
      if (!bridge?.PushWebDAVSync) {
        return { error: '当前非桌面运行环境，无法上传配置' };
      }
      try {
        const result = await bridge.PushWebDAVSync();
        return { result };
      } catch (err) {
        return { error: err instanceof Error ? err.message : String(err) };
      }
    },
    [],
  );

  const pullWebDAVSync = useCallback(
    async (): Promise<{ result?: WebDAVSyncResult; error?: string }> => {
      const bridge = getBridge();
      if (!bridge?.PullWebDAVSync) {
        return { error: '当前非桌面运行环境，无法拉取配置' };
      }
      try {
        const result = await bridge.PullWebDAVSync();
        return { result };
      } catch (err) {
        return { error: err instanceof Error ? err.message : String(err) };
      }
    },
    [],
  );

  const exportMetricsSummary = useCallback(async (req: MetricsExportRequest) => {
    if (latest.current.config.privacyMode) throw new Error('隐私模式下已禁用导出');
    const bridge = getBridge();
    if (!bridge?.ExportMetricsSummary) throw new Error('指标摘要导出尚未就绪');
    const generation = ++exportGeneration.current;
    const view = viewGeneration.current;
    const stale = () => generation !== exportGeneration.current || view !== viewGeneration.current || latest.current.config.privacyMode;
    try {
      const result = await bridge.ExportMetricsSummary(req);
      if (stale()) return null;
      if (req.mode === 'filtered' && req.snapshotGeneration !== result.snapshotGeneration) {
        throw new Error('查询快照已变化，请刷新后重试');
      }
      return result;
    } catch (error) {
      if (stale()) return null;
      throw error;
    }
  }, []);

  return {
    snapshot,
    actions: {
      selectSession,
      togglePin,
      toggleAlwaysOnTop,
      toggleDND,
      togglePrivacy,
      toggleCollapsed,
      toggleWideMode,
      setWideMode,
      refreshQuotas,
      queryRequests,
      exportMetricsSummary,
      snapToEdge,
      setMockMode,
      dismissSubagentError,
      setSessionWindowOverride,
      updateConfig,
      openPathInExplorer,
      hideToTray,
      scanLocalAgents,
      importDiscoveredAgents,
      setAgentEnabled,
      removeAgent,
      renameSession,
      hideSession,
      restoreHiddenSession,
      restoreAllHiddenSessions,
      refreshAgentRules,
      testWebDAVSync,
      pushWebDAVSync,
      pullWebDAVSync,
    },
  };
}
