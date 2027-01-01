import type { QueryKPI, RequestMetricView, RequestStatus } from '../types/sidexis';

export function requestStatus(status: string): RequestStatus {
  return status === 'ok' || status === 'error' || status === 'rate_limited' ? status : 'unknown';
}

export function failureCategory(row: RequestMetricView) {
  if (row.status === 'rate_limited') return row.errorCategory || 'rate_limit';
  if (row.status === 'error') return row.errorCategory || 'other';
}

function positive(value: number) {
  return Number.isFinite(value) && value > 0 ? value : 0;
}

function latency(values: number[]) {
  const n = values.length;
  if (!n) return { avg: 0, p95: 0, max: 0 };
  values.sort((a, b) => a - b);
  return {
    avg: Math.floor(values.reduce((sum, v) => sum + v, 0) / n),
    p95: values[Math.min(n - 1, Math.max(0, Math.ceil(n * 0.95) - 1))],
    max: values[n - 1],
  };
}

// 输入为查询服务或当前会话已按请求身份去重的终态快照。
export function computeRequestKPI(items: readonly RequestMetricView[]): Required<QueryKPI> & { terminalRequests: number } {
  const ttfts: number[] = [];
  const durations: number[] = [];
  let terminalRequests = 0, errorRequests = 0, unknownCostRequests = 0;
  let totalCostUsd = 0, speed = 0, speedCount = 0;
  let input = 0, creation = 0, read = 0, output = 0;
  for (const row of items) {
    const status = requestStatus(row.status);
    if (status !== 'unknown') terminalRequests++;
    if (status === 'error' || status === 'rate_limited') errorRequests++;
    if (row.hasCost && Number.isFinite(row.costUsd)) totalCostUsd += row.costUsd;
    else unknownCostRequests++;
    if (positive(row.ttftMs)) ttfts.push(row.ttftMs);
    if (positive(row.totalDurationMs)) durations.push(row.totalDurationMs);
    if (positive(row.tokensPerSec)) {
      speed += row.tokensPerSec;
      speedCount++;
    }
    input += positive(row.inputTokens);
    creation += positive(row.cacheCreationTokens);
    read += positive(row.cacheReadTokens);
    output += positive(row.outputTokens);
  }
  const ttft = latency(ttfts);
  const duration = latency(durations);
  const denominator = input + creation + read;
  const total = denominator + output;
  const hasCost = unknownCostRequests < items.length;
  return {
    totalRequests: items.length, terminalRequests, errorRequests,
    errorRate: terminalRequests ? errorRequests / terminalRequests : 0,
    totalCostUsd, hasCost, unknownCostRequests, partialCost: hasCost && unknownCostRequests > 0,
    avgTtftMs: ttft.avg, p95TtftMs: ttft.p95,
    avgDurationMs: duration.avg, p95DurationMs: duration.p95, maxDurationMs: duration.max,
    avgTokensPerSec: speedCount ? speed / speedCount : 0,
    cacheHitRate: denominator ? read / denominator : 0,
    totalTokens: Math.min(total, Number.MAX_SAFE_INTEGER),
    tokensSaturated: total > Number.MAX_SAFE_INTEGER,
  };
}
