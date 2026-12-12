import { useEffect, useState } from 'react';
import {
  AlertCircle,
  ChevronDown,
  ChevronLeft,
  ChevronRight,
  ChevronUp,
  Gauge,
  History,
  RefreshCw,
} from 'lucide-react';
import type { CurrencyCode, QuotaItemView } from '../types/sidexis';
import { formatPercent, formatQuotaAmount, formatResetCountdown } from '../utils/format';

interface QuotaStripProps {
  quotas: QuotaItemView[];
  currency: CurrencyCode | string;
  exchangeRate: number;
  hideCost: boolean;
  onRefresh: () => void;
  onOpenSettings: () => void;
}

function quotaTone(status: string, ratio: number, warnT: number, redT: number): {
  bar: string;
  text: string;
} {
  if (status === 'error') {
    return {
      bar: 'bg-rose-500/70',
      text: 'text-rose-300',
    };
  }
  const w = warnT > 0 ? warnT : 0.8;
  const r = redT > w ? redT : 0.95;
  if (status === 'critical' || ratio >= r) {
    return {
      bar: 'bg-rose-500',
      text: 'text-rose-300',
    };
  }
  if (status === 'warn' || ratio >= w) {
    return {
      bar: 'bg-amber-400',
      text: 'text-amber-200',
    };
  }
  return {
    bar: 'bg-emerald-400',
    text: 'text-emerald-300',
  };
}

// 紧贴 ContextMeter 下方的单行紧凑「额度 / 预算」条，多规则时支持左右切换与一键展开
export function QuotaStrip({
  quotas,
  currency,
  exchangeRate,
  hideCost,
  onRefresh,
  onOpenSettings,
}: QuotaStripProps) {
  const [activeIdx, setActiveIdx] = useState(0);
  const [expanded, setExpanded] = useState(false);
  const [refreshing, setRefreshing] = useState(false);

  useEffect(() => {
    if (activeIdx >= quotas.length) {
      setActiveIdx(0);
    }
  }, [quotas.length, activeIdx]);

  const handleRefresh = () => {
    setRefreshing(true);
    onRefresh();
    window.setTimeout(() => setRefreshing(false), 700);
  };

  if (quotas.length === 0) {
    return (
      <section aria-label="订阅额度与预算" className="sx-quota shrink-0 px-2.5 pt-2">
        <div className="sx-glass-panel flex items-center justify-between gap-2 rounded-lg px-2.5 py-2 text-[12px]">
          <div className="flex min-w-0 items-center gap-1.5 text-[#CBD5E1]">
            <Gauge className="h-3.5 w-3.5 shrink-0 text-sky-300" />
            <span className="truncate">暂无额度或预算规则</span>
          </div>
          <button
            type="button"
            onClick={onOpenSettings}
            className="shrink-0 rounded-md border border-white/[0.14] bg-white/[0.07] px-2 py-0.5 text-[11.5px] font-medium text-[#E2E8F0] transition-colors hover:bg-white/[0.14] hover:text-[#F8FAFC]"
          >
            去配置
          </button>
        </div>
      </section>
    );
  }

  const primary = quotas[activeIdx] ?? quotas[0];
  const tone = quotaTone(primary.status, primary.ratio, primary.warnThreshold, primary.redThreshold);
  const pct = Math.max(0, Math.min(100, (primary.ratio || 0) * 100));
  const countdown = formatResetCountdown(primary.resetAtMs);

  const renderMetricText = (q: QuotaItemView) => {
    if (q.status === 'error') {
      return q.errorMessage || '查询失败（已静默退避）';
    }
    if (q.unit === 'percent') {
      return `${Math.round(q.used)}% / 100%`;
    }
    if (q.limit > 0) {
      return `${formatQuotaAmount(q.used, q.unit, currency, exchangeRate, hideCost)} / ${formatQuotaAmount(q.limit, q.unit, currency, exchangeRate, hideCost)}`;
    }
    return formatQuotaAmount(q.used, q.unit, currency, exchangeRate, hideCost);
  };

  return (
    <section
      aria-label="订阅额度与预算"
      data-testid="quota-strip"
      className="sx-quota shrink-0 px-2.5 pt-2"
    >
      <div className="sx-glass-panel px-3 py-2">
        {/* 第 1 行：完整额度标题 + 翻页/展开/刷新控制 */}
        <div className="flex items-center justify-between gap-1.5">
          <div className="flex min-w-0 items-center gap-1.5">
            {primary.status === 'error' ? (
              <AlertCircle className="h-3.5 w-3.5 shrink-0 text-rose-400" />
            ) : (
              <Gauge className={`h-3.5 w-3.5 shrink-0 ${tone.text}`} />
            )}
            <span
              title={primary.name}
              className="truncate text-[12.5px] font-medium text-[#F8FAFC]"
            >
              {primary.name}
            </span>
          </div>

          <div className="sx-pager flex shrink-0 items-center gap-0.5">
            {quotas.length > 1 && (
              <>
                <button
                  type="button"
                  aria-label="上一条额度"
                  onClick={() => setActiveIdx((i) => (i - 1 + quotas.length) % quotas.length)}
                  className="rounded p-0.5 text-[#94A3B8] transition-colors hover:bg-white/[0.1] hover:text-[#F8FAFC]"
                >
                  <ChevronLeft className="h-3.5 w-3.5" />
                </button>
                <span className="tabular-nums font-data text-[11.5px] text-[#CBD5E1]">
                  {activeIdx + 1}/{quotas.length}
                </span>
                <button
                  type="button"
                  aria-label="下一条额度"
                  onClick={() => setActiveIdx((i) => (i + 1) % quotas.length)}
                  className="rounded p-0.5 text-[#94A3B8] transition-colors hover:bg-white/[0.1] hover:text-[#F8FAFC]"
                >
                  <ChevronRight className="h-3.5 w-3.5" />
                </button>
                <button
                  type="button"
                  aria-label={expanded ? '收起全部额度' : '展开全部额度'}
                  aria-expanded={expanded}
                  onClick={() => setExpanded((v) => !v)}
                  className="rounded p-0.5 text-[#94A3B8] transition-colors hover:bg-white/[0.1] hover:text-[#F8FAFC]"
                >
                  {expanded ? (
                    <ChevronUp className="h-3.5 w-3.5" />
                  ) : (
                    <ChevronDown className="h-3.5 w-3.5" />
                  )}
                </button>
              </>
            )}

            <button
              type="button"
              title="手动刷新额度与预算"
              aria-label="刷新额度"
              onClick={handleRefresh}
              className="rounded p-0.5 text-[#94A3B8] transition-colors hover:bg-white/[0.1] hover:text-[#F8FAFC]"
            >
              <RefreshCw className={`h-3.5 w-3.5 ${refreshing ? 'animate-spin text-sky-300' : ''}`} />
            </button>
          </div>
        </div>

        {/* 第 2 行：舒展进度条 + 清晰数值 + 重置倒计时 */}
        <div className="mt-1.5 flex items-center gap-2">
          {primary.status === 'error' ? (
            <span
              title={primary.errorMessage}
              className="min-w-0 flex-1 truncate text-[12px] text-rose-300"
            >
              {primary.errorMessage || '接口暂不可达'}
            </span>
          ) : (
            <>
              <div className="h-[5px] min-w-[36px] flex-1 overflow-hidden rounded-full bg-white/[0.12]">
                <div
                  className={`h-full rounded-full transition-[width] duration-300 ${tone.bar}`}
                  style={{ width: `${pct}%` }}
                />
              </div>
              <span title={renderMetricText(primary)} className={`tabular-nums truncate text-[13px] font-semibold ${tone.text}`}>
                {primary.unit === 'percent' ? formatPercent(primary.ratio) : renderMetricText(primary)}
              </span>
              {countdown && (
                <span
                  title={countdown}
                  className="inline-flex shrink-0 items-center gap-1 text-[12px] text-[#94A3B8]"
                >
                  <History size={13} />
                  {countdown.replace(' 后重置', '')}
                </span>
              )}
            </>
          )}
        </div>

        {/* 展开查看全部多条额度 / 预算规则 */}
        {expanded && quotas.length > 1 && (
          <div className="sx-reveal mt-2 max-h-[28vh] space-y-3 overflow-y-auto border-t border-white/[0.1] pt-2">
            {quotas.map((q) => {
              const qTone = quotaTone(q.status, q.ratio, q.warnThreshold, q.redThreshold);
              const qPct = Math.max(0, Math.min(100, (q.ratio || 0) * 100));
              const qCd = formatResetCountdown(q.resetAtMs);
              return (
                <div key={q.id} className="space-y-1 text-[12px]">
                  <div className="flex flex-wrap items-center justify-between gap-x-2 gap-y-1">
                    <div className="flex min-w-0 items-center gap-1.5">
                      <span className="truncate font-medium text-[#E2E8F0]">{q.name}</span>
                      <span className="max-w-24 truncate rounded bg-white/[0.08] px-1.5 py-0.5 text-[11px] text-[#CBD5E1]">
                        {q.scope === 'global' ? '全局' : q.scope}
                      </span>
                    </div>
                    <div className="flex min-w-0 flex-wrap items-center gap-1.5 [overflow-wrap:anywhere]">
                      <span className={`font-medium ${qTone.text}`}>{renderMetricText(q)}</span>
                      {qCd && <span className="text-[11px] text-[#94A3B8]">{qCd}</span>}
                    </div>
                  </div>
                  {q.status !== 'error' && (
                    <div className="h-1.5 w-full overflow-hidden rounded-full bg-white/[0.1]">
                      <div
                        className={`h-full rounded-full ${qTone.bar}`}
                        style={{ width: `${qPct}%` }}
                      />
                    </div>
                  )}
                </div>
              );
            })}
          </div>
        )}
      </div>
    </section>
  );
}
