import type {
  CurrencyCode,
  ErrorCategory,
  LogEntry,
  LogFilterKind,
  RequestMetricView,
  SubagentStatus,
} from '../types/sidexis';

// 将大数字格式化为紧凑可读的 Token 计数（如 142K / 1.0M）
export function formatTokens(tokens: number): string {
  const n = Math.max(0, Math.round(tokens || 0));
  if (n >= 1_000_000) {
    const val = n / 1_000_000;
    return val >= 10 ? `${val.toFixed(0)}M` : `${val.toFixed(1)}M`;
  }
  if (n >= 1_000) {
    const val = n / 1_000;
    return val >= 100 ? `${Math.round(val)}K` : `${val.toFixed(1)}K`;
  }
  return String(n);
}

// 将 0..1 比例格式化为整数百分比，并保护 NaN/负数
export function formatPercent(ratio: number): string {
  if (!Number.isFinite(ratio) || ratio <= 0) {
    return '0%';
  }
  const pct = Math.min(999, Math.round(ratio * 100));
  return `${pct}%`;
}

// 格式化离线估算费用（默认 USD）；未知模型时返回 "--"
export function formatCost(costUsd: number, hasCost: boolean): string {
  return formatCostWithCurrency(costUsd, hasCost, 'USD', 7.2);
}

// 按用户所选货币（USD / CNY）与可调汇率格式化费用；未知模型时严格显示 "--"
export function formatCostWithCurrency(
  costUsd: number,
  hasCost: boolean,
  currency: CurrencyCode | string = 'USD',
  exchangeRate = 7.2,
  perRequest = false,
): string {
  if (!hasCost || !Number.isFinite(costUsd) || costUsd < 0) {
    return '--';
  }
  const isCNY = String(currency).toUpperCase() === 'CNY';
  const rate = isCNY && Number.isFinite(exchangeRate) && exchangeRate > 0 ? exchangeRate : 1;
  const symbol = isCNY ? '¥' : '$';
  const val = costUsd * rate;
  if (perRequest) {
    if (val > 0 && val < 0.001) {
      return `<${symbol}0.001`;
    }
    if (val > 0 && val < 0.1) {
      return `${symbol}${val.toFixed(3)}`;
    }
    return `${symbol}${val.toFixed(2)}`;
  }
  if (val > 0 && val < 0.01) {
    return `<${symbol}0.01`;
  }
  return `${symbol}${val.toFixed(2)}`;
}

// 格式化首字延迟或单条请求毫秒耗时（支持 ~ 近似标注与 -- 未知标注）
export function formatLatencyMs(ms: number, approx = false): string {
  if (!Number.isFinite(ms) || ms <= 0) {
    return '--';
  }
  const prefix = approx ? '~' : '';
  if (ms < 1000) {
    return `${prefix}${Math.round(ms)}ms`;
  }
  const sec = ms / 1000;
  if (sec < 60) {
    return `${prefix}${sec >= 10 ? sec.toFixed(1) : sec.toFixed(2)}s`;
  }
  const mins = Math.floor(sec / 60);
  const remSec = Math.round(sec % 60);
  return `${prefix}${mins}m${remSec}s`;
}

// 格式化吐字速率（tok/s），无法剥离 TTFT 回退端到端速率时带 ~ 前缀
export function formatTokPerSec(tps: number, approx = false): string {
  if (!Number.isFinite(tps) || tps <= 0) {
    return '--';
  }
  const prefix = approx ? '~' : '';
  return `${prefix}${tps >= 100 ? Math.round(tps) : tps.toFixed(1)} tok/s`;
}

// 格式化额度重置倒计时
export function formatResetCountdown(resetAtMs?: number, nowMs = Date.now()): string {
  if (!resetAtMs || resetAtMs < 0 || !Number.isFinite(resetAtMs)) {
    return '重置时间未知';
  }
  const diffSec = Math.ceil((resetAtMs - nowMs) / 1000);
  if (diffSec <= 0) {
    return '重置窗口已过 · 待刷新';
  }
  if (diffSec < 60) return `${diffSec}s 后重置`;
  const days = Math.floor(diffSec / 86400);
  const hours = Math.floor((diffSec % 86400) / 3600);
  const mins = Math.floor((diffSec % 3600) / 60);
  if (days > 0) {
    return `${days}d${hours}h 后重置`;
  }
  if (hours > 0) {
    return `${hours}h${mins}m 后重置`;
  }
  return `${Math.max(1, mins)}m 后重置`;
}

// 格式化额度已用/上限值
export function formatQuotaAmount(
  val: number,
  unit: string,
  currency: CurrencyCode | string = 'USD',
  exchangeRate = 7.2,
  hideCost = false,
): string {
  if (!Number.isFinite(val) || val < 0) {
    return '--';
  }
  switch (unit) {
    case 'usd':
      if (hideCost) {
        return '•••';
      }
      return formatCostWithCurrency(val, true, currency, exchangeRate);
    case 'tokens':
      return formatTokens(val);
    case 'percent':
      return `${Math.round(val)}%`;
    default:
      return val >= 1000 ? formatTokens(val) : String(Math.round(val));
  }
}

// 前端脱敏防线：用于 CSV 导出时对敏感路径与密钥做二次脱敏保护
export function redactClientText(text: string): string {
  if (!text) {
    return '';
  }
  return text
    .replace(/([a-z]:\\{1,2}users\\{1,2})([^\\/\s"'`:,;)\]}]+)/gi, '$1<user>')
    .replace(/([a-z]:\/users\/)([^\\/\s"'`:,;)\]}]+)/gi, '$1<user>')
    .replace(/(\/(?:Users|home)\/)([^\\/\s"'`:,;)\]}]+)/g, '$1<user>')
    .replace(/\b(Bearer\s+)([A-Za-z0-9._~+/=-]{8,})/gi, '$1[REDACTED]')
    .replace(/\b(?:sk-(?:ant-|proj-)?[A-Za-z0-9_-]{12,}|gh[pou]_[A-Za-z0-9]{16,})\b/g, '[REDACTED]');
}

export const errorCategories = {
  rate_limit: { label: '限流 / 429', tone: 'amber' },
  timeout: { label: '超时', tone: 'amber' },
  network: { label: '网络异常', tone: 'sky' },
  tool_failure: { label: '工具失败', tone: 'rose' },
  permission_denied: { label: '权限拒绝', tone: 'rose' },
  context_limit: { label: '上下文超限', tone: 'violet' },
  other: { label: '其他', tone: 'muted' },
} satisfies Record<ErrorCategory, { label: string; tone: string }>;

function escapeCSVCell(val: string | number): string {
  const s = typeof val === 'string' && /^[=+@\t\r-]/.test(val) ? `'${val}` : String(val ?? '');
  if (/[",\r\n]/.test(s)) {
    return `"${s.replace(/"/g, '""')}"`;
  }
  return s;
}

// 将当前筛选后的请求明细导出为 RFC-4180 CSV（严格遵守隐私脱敏与隐藏费用开关）
export function buildRequestsCSV(
  items: RequestMetricView[],
  opts: {
    hideCost: boolean;
    privacyMode: boolean;
    currency?: CurrencyCode | string;
    exchangeRate?: number;
  },
): string {
  const currency = opts.currency || 'USD';
  const rate = opts.exchangeRate || 7.2;
  const headers = [
    '时间',
    '来源',
    '会话',
    '层级',
    '模型',
    '状态',
    'TTFT',
    '总耗时',
    '吐字速率',
    '输入Token',
    '缓存写Token',
    '缓存读Token',
    '输出Token',
  ];
  if (!opts.hideCost) {
    headers.push(`费用(${currency})`);
  }

  const lines = [headers.map(escapeCSVCell).join(',')];
  for (const r of items) {
    const clean = (s: string) => (opts.privacyMode ? redactClientText(s) : s);
    const scopeLabel = r.isSubagent ? `子任务:${clean(r.subagentName || r.subagentId || 'sub')}` : '主会话';
    const row: (string | number)[] = [
      r.timestampMs ? new Date(r.timestampMs).toISOString() : '',
      clean(r.source),
      clean(r.sessionName || r.sessionId),
      scopeLabel,
      clean(r.model || '未知模型'),
      clean(r.status || 'unknown'),
      formatLatencyMs(r.ttftMs, r.ttftApproximate),
      formatLatencyMs(r.totalDurationMs, false),
      formatTokPerSec(r.tokensPerSec, r.tokensPerSecApprox),
      r.inputTokens,
      r.cacheCreationTokens,
      r.cacheReadTokens,
      r.outputTokens,
    ];
    if (!opts.hideCost) {
      row.push(formatCostWithCurrency(r.costUsd, r.hasCost, currency, rate));
    }
    lines.push(row.map(escapeCSVCell).join(','));
  }
  return lines.join('\r\n');
}

// 格式化毫秒耗时为紧凑极客文案（如 8s / 2m15s）
export function formatDuration(ms: number): string {
  const totalSec = Math.max(0, Math.floor((ms || 0) / 1000));
  if (totalSec < 60) {
    return `${totalSec}s`;
  }
  const mins = Math.floor(totalSec / 60);
  const secs = totalSec % 60;
  if (mins < 60) {
    return secs === 0 ? `${mins}m` : `${mins}m${secs}s`;
  }
  const hours = Math.floor(mins / 60);
  const remMins = mins % 60;
  return `${hours}h${remMins}m`;
}

// 格式化时间戳为 HH:mm:ss
export function formatTime(tsMs: number): string {
  if (!tsMs) {
    return '--:--:--';
  }
  const d = new Date(tsMs);
  const hh = String(d.getHours()).padStart(2, '0');
  const mm = String(d.getMinutes()).padStart(2, '0');
  const ss = String(d.getSeconds()).padStart(2, '0');
  return `${hh}:${mm}:${ss}`;
}

// 按快捷胶囊（全部/仅工具/仅异常）与选中的子 Agent 叠加过滤日志流
export function filterLogs(
  logs: LogEntry[],
  filterKind: LogFilterKind,
  subagentId: string | null,
): LogEntry[] {
  return logs.filter((entry) => {
    if (subagentId && entry.subagentId !== subagentId) {
      return false;
    }
    switch (filterKind) {
      case 'tools':
        return entry.kind === 'tool_call' || entry.kind === 'tool_result';
      case 'errors':
        return entry.kind === 'error' || entry.isError;
      case 'all':
      default:
        return true;
    }
  });
}

// 返回上下文水位三段配色（绿/黄/红），包含同色系浅底轨道与语义徽章样式
export function getContextLevelStyles(level: string): {
  bar: string;
  track: string;
  text: string;
  badge: string;
  stroke: string;
  fillWash: string;
  glow: string;
  label: string;
} {
  switch (level) {
    case 'red':
      return {
        bar: 'bg-rose-500',
        track: 'bg-rose-500/[0.16]',
        text: 'text-rose-400',
        badge: 'border-rose-500/30 bg-rose-500/[0.12] text-rose-300',
        stroke: 'var(--color-rose-500)',
        fillWash: 'rgba(244, 63, 94, 0.12)',
        glow: '',
        label: '临近压缩',
      };
    case 'yellow':
      return {
        bar: 'bg-amber-400',
        track: 'bg-amber-400/[0.14]',
        text: 'text-amber-300',
        badge: 'border-amber-400/30 bg-amber-400/[0.11] text-amber-200',
        stroke: 'var(--color-amber-400)',
        fillWash: 'rgba(251, 191, 36, 0.11)',
        glow: '',
        label: '注意水位',
      };
    case 'green':
    default:
      return {
        bar: 'bg-emerald-400',
        track: 'bg-emerald-400/[0.12]',
        text: 'text-emerald-300',
        badge: 'border-emerald-400/25 bg-emerald-400/[0.10] text-emerald-300',
        stroke: 'var(--color-emerald-400)',
        fillWash: 'rgba(52, 211, 153, 0.10)',
        glow: '',
        label: '安全区间',
      };
  }
}

// 返回子 Agent 5 状态机对应的中文标签与样式
export function getSubagentStatusMeta(status: SubagentStatus): {
  label: string;
  badgeClass: string;
  dotClass: string;
  barClass: string;
} {
  switch (status) {
    case 'running':
      return {
        label: '运行中',
        badgeClass: 'bg-sky-500/[0.14] text-sky-200 border-sky-400/25',
        dotClass: 'bg-sky-400 sx-breathe',
        barClass: 'bg-sky-400/80',
      };
    case 'waiting_permission':
      return {
        label: '待审批',
        badgeClass: 'bg-amber-400/[0.16] text-amber-200 border-amber-400/30',
        dotClass: 'bg-amber-400 sx-breathe',
        barClass: 'bg-amber-400/85',
      };
    case 'completed':
      return {
        label: '已完成',
        badgeClass: 'bg-emerald-500/[0.13] text-emerald-200 border-emerald-400/25',
        dotClass: 'bg-emerald-400',
        barClass: 'bg-emerald-400/70',
      };
    case 'error':
      return {
        label: '报错',
        badgeClass: 'bg-rose-500/[0.16] text-rose-200 border-rose-500/35',
        dotClass: 'bg-rose-500',
        barClass: 'bg-rose-500/85',
      };
    case 'interrupted':
    default:
      return {
        label: '已中断',
        badgeClass: 'bg-slate-500/[0.16] text-slate-300 border-slate-400/25',
        dotClass: 'bg-slate-400',
        barClass: 'bg-slate-400/60',
      };
  }
}

// 简化模型名称用于紧凑展示
export function shortModelName(model: string): string {
  const m = (model || '').trim();
  if (!m) {
    return '未知模型';
  }
  return m.replace(/^claude-/, '');
}
