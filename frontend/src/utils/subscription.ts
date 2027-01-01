import type { ConfigSummary, QuotaItemView } from '../types/sidexis';
import { quotaState } from './quota';

export type Subscription = NonNullable<ConfigSummary['subscriptions']>[number];
export const unsupportedLogin = '当前构建不支持自动登录 · 已跳过';

export function groupSubscriptionPools(quotas: QuotaItemView[]) {
  const result = new Map<string, QuotaItemView[]>();
  for (const q of quotas) {
    if (q.providerKind !== 'subscription' || !q.accountId || q.scope === 'mock' || q.source === '模拟数据' || q.id.startsWith('mock:')) continue;
    const pools = result.get(q.accountId) ?? [];
    pools.push(q);
    result.set(q.accountId, pools);
  }
  return result;
}

export function buildRefreshQueue(subscriptions: Subscription[], pools: Map<string, QuotaItemView[]>, supportedLogins: string[], now: number) {
  const seen = new Set<string>();
  return subscriptions.flatMap(sub => {
    if (!sub.id || seen.has(sub.id)) return [];
    seen.add(sub.id);
    const items = pools.get(sub.id) ?? [];
    const due = !items.length || items.some(q => {
      const state = quotaState(q, now);
      if (sub.linked && q.name === '额度未提供' && state.valueState === 'missing') return false;
      return state.valueState === 'missing' || state.freshness === 'expiring' || state.expired;
    });
    if (!due) return [];
    const skipped = Boolean(sub.linked && !supportedLogins.includes(sub.provider));
    return [{ sub, skipped }];
  });
}

// 与 Go 后端 internal/config/subscriptions.go 中 validProvider 保持一致的平台清单
export const SUBSCRIPTION_PLATFORMS = [
  'Antigravity',
  'OpenAI / Codex',
  'Claude',
  'Gemini CLI',
  'GitHub Copilot',
  'Cursor',
  'Kimi',
  'Qwen',
  'Windsurf',
  'Z.ai',
  'MiniMax',
  'Kilo Code',
  'OpenCode',
  '其他',
] as const;

export const ALIAS_PRESETS = ['工作', '个人', '备用'] as const;

export const REMAINING_PERCENT_PRESETS = [100, 75, 50, 25, 0] as const;

export const DEFAULT_POOL_NAME = '主额度池';

export type ResetPreset = 'none' | '5h' | '24h' | 'custom';

export const RESET_PRESET_OPTIONS: { id: ResetPreset; label: string }[] = [
  { id: 'none', label: '不设置' },
  { id: '5h', label: '5小时后' },
  { id: '24h', label: '24小时后' },
  { id: 'custom', label: '自定义' },
];

export type SubscriptionUnit = 'percent' | 'requests' | 'credits' | 'tokens' | 'usd';

export const SUBSCRIPTION_UNIT_OPTIONS: { value: SubscriptionUnit; label: string }[] = [
  { value: 'percent', label: '%' },
  { value: 'requests', label: '次' },
  { value: 'credits', label: '积分' },
  { value: 'tokens', label: 'Token' },
  { value: 'usd', label: '美元' },
];

export interface PoolDraft {
  prefilled?: QuotaItemView;
  previous?: string;
  unknown?: boolean;
  pool: string;
  models: string;
  remaining: string;
  limit: string;
  unit: SubscriptionUnit;
  resetPreset: ResetPreset;
  customReset: string;
  shared: boolean;
}

const VALID_PROVIDER_SET = new Set<string>(SUBSCRIPTION_PLATFORMS);
const VALID_UNIT_SET = new Set<string>(SUBSCRIPTION_UNIT_OPTIONS.map((o) => o.value));
const ALLOWED_TOP_KEYS = new Set(['provider', 'account', 'observedAt', 'pools']);
const ALLOWED_POOL_KEYS = new Set(['pool', 'models', 'shared', 'unit', 'remaining', 'limit', 'resetAt']);

export function platformDisplayLabel(provider: string): string {
  return provider === 'Antigravity' ? '反重力 · Gemini' : provider;
}

export function createEmptyPoolDraft(poolName = DEFAULT_POOL_NAME): PoolDraft {
  return {
    pool: poolName,
    models: '',
    remaining: '',
    limit: '',
    unit: 'percent',
    resetPreset: 'none',
    customReset: '',
    shared: false,
  };
}

// 为当前平台自动推荐不冲突的默认别名（工作 / 个人 / 备用 / 账号 N）
export function suggestAccountAlias(
  provider: string,
  existing: { provider: string; account: string }[] = [],
): string {
  const taken = new Set(
    existing
      .filter((item) => item.provider === provider)
      .map((item) => item.account.trim().toLowerCase()),
  );
  for (const preset of ALIAS_PRESETS) {
    if (!taken.has(preset.toLowerCase())) {
      return preset;
    }
  }
  for (let i = 1; i <= 99; i++) {
    const candidate = `账号 ${i}`;
    if (!taken.has(candidate.toLowerCase())) {
      return candidate;
    }
  }
  return '常用账号';
}

// 将时间戳格式化为本地 datetime-local 输入框值（YYYY-MM-DDTHH:mm）
export function formatLocalDateTimeInput(ms: number): string {
  const d = new Date(ms);
  const pad = (n: number) => String(n).padStart(2, '0');
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}T${pad(d.getHours())}:${pad(d.getMinutes())}`;
}

// 将重置时间快捷项或自定义本地时间转换为标准 RFC3339（ISO8601）
export function resolveResetAtISO(
  preset: ResetPreset,
  customLocal: string,
  nowMs = Date.now(),
): { iso: string | null; error?: string } {
  switch (preset) {
    case 'none':
      return { iso: null };
    case '5h':
      return { iso: new Date(nowMs + 5 * 3600 * 1000).toISOString() };
    case '24h':
      return { iso: new Date(nowMs + 24 * 3600 * 1000).toISOString() };
    case 'custom': {
      const trimmed = customLocal.trim();
      if (!trimmed) {
        return { iso: null };
      }
      const parsed = new Date(trimmed);
      if (Number.isNaN(parsed.getTime())) {
        return { iso: null, error: '自定义重置时间格式无效，请重新选择' };
      }
      return { iso: parsed.toISOString() };
    }
  }
}

// 生成安全的采集时间 RFC3339：默认使用此刻且确保不晚于当前时间、刷新时严格递增
export function buildObservedAtISO(
  customObserved: string,
  lastUpdatedAtMs = 0,
  nowMs = Date.now(),
): { iso: string; error?: string } {
  const trimmed = customObserved.trim();
  if (trimmed) {
    const parsed = new Date(trimmed);
    if (Number.isNaN(parsed.getTime())) {
      return { iso: '', error: '采集时间格式无效，请重新选择或留空自动使用此刻' };
    }
    if (parsed.getTime() > nowMs) {
      return { iso: '', error: '采集时间不能晚于当前时间' };
    }
    return { iso: parsed.toISOString() };
  }
  const candidate = Math.max(lastUpdatedAtMs > 0 ? lastUpdatedAtMs + 1 : 0, nowMs - 500);
  const safeMs = Math.min(candidate, nowMs);
  return { iso: new Date(safeMs).toISOString() };
}

// 根据既有内存额度池构造行内快捷刷新草稿，避免刷新时丢失池名、模型与单位
export function poolDraftsFromQuotas(accountQuotas: QuotaItemView[]): PoolDraft[] {
  const pools = accountQuotas.filter(q => q.name.trim() !== '待刷新');
  if (!pools.length) return [createEmptyPoolDraft()];
  return pools.map((q, index) => {
    const unit: SubscriptionUnit = VALID_UNIT_SET.has(q.unit)
      ? (q.unit as SubscriptionUnit)
      : 'percent';
    const state = quotaState(q, Date.now());
    const hasRemaining = state.valueState !== 'missing';
    const hasCustomLimit = unit !== 'percent' && Number.isFinite(q.limit) && q.limit > 0;
    const hasFutureReset = Boolean(q.resetAtMs && q.resetAtMs > Date.now());
    return {
      pool: q.name?.trim() || (index === 0 ? DEFAULT_POOL_NAME : `额度池 ${index + 1}`),
      models: q.models ? q.models.replace(/、/g, ', ') : '',
      remaining: hasRemaining && state.usable ? String(q.remaining) : '',
      prefilled: hasRemaining && state.usable ? q : undefined,
      previous: hasRemaining && !state.usable ? String(q.remaining) : undefined,
      limit: hasCustomLimit ? String(q.limit) : '',
      unit,
      resetPreset: hasFutureReset ? 'custom' : 'none',
      customReset: hasFutureReset && q.resetAtMs ? formatLocalDateTimeInput(q.resetAtMs) : '',
      shared: Boolean(q.shared),
    };
  });
}

// 输入框打开后可能跨过到期点，只有用户主动改过的值才免于再次确认。
export function expirePrefill(draft: PoolDraft, now = Date.now()): PoolDraft {
  if (!draft.prefilled || quotaState(draft.prefilled, now).usable) return draft;
  return { ...draft, previous: draft.remaining, remaining: '', prefilled: undefined };
}

export function needsConfirmation(p: PoolDraft) {
  return p.previous !== undefined && !p.remaining.trim() && !p.unknown;
}

// 将快捷录入 / 行内刷新表单组装为后端标准单账号 JSON 文档，并做前端友好校验
export function buildSubscriptionDocument(params: {
  provider: string;
  account: string;
  pools: PoolDraft[];
  customObserved?: string;
  lastUpdatedAtMs?: number;
  nowMs?: number;
}): { document?: string; error?: string } {
  const nowMs = params.nowMs ?? Date.now();
  const provider = params.provider.trim();
  const account = params.account.trim();
  if (!VALID_PROVIDER_SET.has(provider)) {
    return { error: '请选择有效的订阅平台' };
  }
  if (!account) {
    return { error: '请输入账号别名（例如：工作、个人）' };
  }
  if (/[\\/@]/.test(account)) {
    return { error: '账号别名请勿包含斜杠或邮箱地址（建议使用「工作」「个人」等简短标签）' };
  }

  const observed = buildObservedAtISO(params.customObserved || '', params.lastUpdatedAtMs || 0, nowMs);
  if (observed.error) {
    return { error: observed.error };
  }

  if (params.pools.length === 0) {
    return { error: '至少需要保留 1 个额度池' };
  }

  const seenPoolNames = new Set<string>();
  const builtPools = [];
  for (let i = 0; i < params.pools.length; i++) {
    const p = expirePrefill(params.pools[i], nowMs);
    const poolName = p.pool.trim() || (i === 0 ? DEFAULT_POOL_NAME : `额度池 ${i + 1}`);
    if (poolName === '待刷新') return { error: '请填写真实额度池名称' };
    if (needsConfirmation(p)) return { error: `请填写「${poolName}」的新余量或标为未知` };
    const lowerName = poolName.toLowerCase();
    if (seenPoolNames.has(lowerName)) {
      return { error: `额度池名称「${poolName}」重复，请修改后再提交` };
    }
    seenPoolNames.add(lowerName);

    const remainingText = p.remaining.trim();
    let remaining: number | null = null;
    if (remainingText !== '') {
      const val = Number(remainingText);
      if (!Number.isFinite(val) || val < 0) {
        return { error: `「${poolName}」剩余额度必须为非负数字` };
      }
      if (p.unit === 'percent' && val > 100) {
        return { error: `「${poolName}」剩余百分比需在 0 到 100 之间` };
      }
      if ((p.unit === 'requests' || p.unit === 'tokens') && !Number.isInteger(val)) {
        return { error: `「${poolName}」按次/Token 计费时剩余额度需为整数` };
      }
      remaining = val;
    }

    const limitText = p.limit.trim();
    let limit: number | null = null;
    if (p.unit !== 'percent' && limitText !== '') {
      const val = Number(limitText);
      if (!Number.isFinite(val) || val <= 0) {
        return { error: `「${poolName}」总额上限需大于 0` };
      }
      if ((p.unit === 'requests' || p.unit === 'tokens') && !Number.isInteger(val)) {
        return { error: `「${poolName}」按次/Token 计费时总额上限需为整数` };
      }
      if (remaining !== null && remaining > val) {
        return { error: `「${poolName}」剩余额度不能超过总额上限` };
      }
      limit = val;
    }

    const reset = resolveResetAtISO(p.resetPreset, p.customReset, nowMs);
    if (reset.error) {
      return { error: reset.error };
    }

    const models = p.models
      .split(/[,，、]/)
      .map((s) => s.trim())
      .filter(Boolean);

    builtPools.push({
      pool: poolName,
      models,
      unit: p.unit,
      shared: p.shared,
      remaining,
      ...(limit !== null ? { limit } : {}),
      resetAt: reset.iso,
    });
  }

  return {
    document: JSON.stringify({
      provider,
      account,
      observedAt: observed.iso,
      pools: builtPools,
    }),
  };
}

// 生成带有效当前时间的标准单账号 JSON 示例模板，方便用户直接修改并粘贴导入
export function buildSubscriptionTemplate(
  provider = 'Claude',
  account = '工作',
  nowMs = Date.now(),
): string {
  const safeProvider = VALID_PROVIDER_SET.has(provider) ? provider : 'Claude';
  const safeAccount = account.trim() && !/[\\/@]/.test(account) ? account.trim() : '工作';
  return JSON.stringify(
    {
      provider: safeProvider,
      account: safeAccount,
      observedAt: new Date(nowMs - 1000).toISOString(),
      pools: [
        {
          pool: DEFAULT_POOL_NAME,
          models: ['Sonnet', 'Opus'],
          shared: true,
          unit: 'percent',
          remaining: 75,
          resetAt: new Date(nowMs + 5 * 3600 * 1000).toISOString(),
        },
      ],
    },
    null,
    2,
  );
}

// 对直接粘贴或上传的订阅额度 JSON 做人话前置校验，给出具体字段级修复建议
export function validateSubscriptionJSON(
  raw: string,
  opts?: { targetProvider?: string; targetAccount?: string; nowMs?: number },
): { document?: string; error?: string } {
  const trimmed = raw.trim();
  if (!trimmed) {
    return { error: '请先粘贴订阅额度 JSON，或点击「填入示例模板」' };
  }
  if (new Blob([trimmed]).size > 65536) {
    return { error: 'JSON 内容超过 64 KB 上限，请仅粘贴单个账号的额度数据' };
  }

  let parsed: unknown;
  try {
    parsed = JSON.parse(trimmed);
  } catch {
    return { error: 'JSON 格式有误，请检查大括号、双引号或末尾是否有多余逗号' };
  }

  if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) {
    return { error: '请粘贴单个账号的 JSON 对象（以 { 开头），不支持数组' };
  }

  const record = parsed as Record<string, unknown>;
  for (const key of Object.keys(record)) {
    if (!ALLOWED_TOP_KEYS.has(key)) {
      return {
        error: `包含不支持的字段「${key}」，请仅保留 provider、account、observedAt 与 pools，勿包含密钥或个人信息`,
      };
    }
  }

  const provider = typeof record.provider === 'string' ? record.provider : '';
  if (!VALID_PROVIDER_SET.has(provider)) {
    return {
      error: `平台字段 provider「${provider || '空'}」不在支持列表中（如 Claude、OpenAI / Codex、Antigravity 等）`,
    };
  }

  const account = typeof record.account === 'string' ? record.account.trim() : '';
  if (!account || /[\\/@]/.test(account)) {
    return { error: '账号别名 account 缺失或包含非法字符（请勿填路径、斜杠或邮箱）' };
  }

  if (opts?.targetProvider && provider !== opts.targetProvider) {
    return { error: `JSON 中的平台「${provider}」与当前待刷新账号平台「${opts.targetProvider}」不一致` };
  }
  if (opts?.targetAccount && account !== opts.targetAccount) {
    return { error: `JSON 中的别名「${account}」与当前待刷新账号「${opts.targetAccount}」不一致` };
  }

  const observedRaw = typeof record.observedAt === 'string' ? record.observedAt : '';
  const observedDate = observedRaw ? new Date(observedRaw) : null;
  const nowMs = opts?.nowMs ?? Date.now();
  if (!observedDate || Number.isNaN(observedDate.getTime()) || observedDate.getTime() <= 0) {
    return { error: '缺少有效的采集时间 observedAt（需为 ISO 时间，如 2026-12-14T09:00:00Z）' };
  }
  if (observedDate.getTime() > nowMs + 1000) {
    return { error: '采集时间 observedAt 晚于当前时间，请修改为不晚于此刻的时间' };
  }

  if (!Array.isArray(record.pools) || record.pools.length === 0) {
    return { error: '额度池 pools 必须为非空数组（至少包含 1 个额度池）' };
  }
  if (record.pools.length > 64) {
    return { error: '单个账号最多包含 64 个额度池' };
  }

  const seenPools = new Set<string>();
  for (let i = 0; i < record.pools.length; i++) {
    const item = record.pools[i];
    const label = `第 ${i + 1} 个额度池`;
    if (!item || typeof item !== 'object' || Array.isArray(item)) {
      return { error: `${label}格式无效，需为 JSON 对象` };
    }
    const poolObj = item as Record<string, unknown>;
    for (const key of Object.keys(poolObj)) {
      if (!ALLOWED_POOL_KEYS.has(key)) {
        return { error: `${label}包含不支持的字段「${key}」，请移除无关或敏感字段` };
      }
    }
    const poolName = typeof poolObj.pool === 'string' ? poolObj.pool.trim() : '';
    if (!poolName || poolName === '待刷新' || /[\\/@]/.test(poolName)) {
      return { error: `${label}缺少有效的名称字段 pool` };
    }
    const lowerPool = poolName.toLowerCase();
    if (seenPools.has(lowerPool)) {
      return { error: `额度池名称「${poolName}」重复，请保证每个池名称唯一` };
    }
    seenPools.add(lowerPool);

    const unit = typeof poolObj.unit === 'string' ? poolObj.unit : '';
    if (!VALID_UNIT_SET.has(unit)) {
      return { error: `${label}的单位 unit「${unit || '空'}」无效（支持 percent / requests / credits / tokens / usd）` };
    }
    if (poolObj.remaining !== undefined && poolObj.remaining !== null) {
      if (typeof poolObj.remaining !== 'number' || !Number.isFinite(poolObj.remaining) || poolObj.remaining < 0) {
        return { error: `${label}的剩余额度 remaining 需为非负数字` };
      }
      if (unit === 'percent' && poolObj.remaining > 100) {
        return { error: `${label}的剩余百分比不能超过 100` };
      }
    }
    if (poolObj.resetAt !== undefined && poolObj.resetAt !== null) {
      if (typeof poolObj.resetAt !== 'string' || Number.isNaN(new Date(poolObj.resetAt).getTime())) {
        return { error: `${label}的重置时间 resetAt 格式无效（需为 ISO 时间或 null）` };
      }
    }
  }

  return { document: trimmed };
}
