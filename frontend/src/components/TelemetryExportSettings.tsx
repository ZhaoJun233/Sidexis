import { useLayoutEffect, useRef, useState } from 'react';
import type { MetricsExportRequest, MetricsExportResult, MetricsFormat, QueryRange } from '../types/sidexis';

export interface TelemetryExportProps {
  privacyMode: boolean;
  onExportMetricsSummary?: (req: MetricsExportRequest) => Promise<MetricsExportResult | null>;
}

function download(result: MetricsExportResult) {
  const type = result.format === 'csv' ? 'text/csv' : 'application/json';
  const url = URL.createObjectURL(new Blob([result.content], { type: `${type};charset=utf-8` }));
  try {
    const link = document.createElement('a');
    link.href = url;
    link.download = `sidexis-metrics-${Date.now()}.${result.format}`;
    link.click();
  } finally {
    window.setTimeout(URL.revokeObjectURL.bind(URL, url), 1000);
  }
}

export function SummaryExport({ privacyMode, onExportMetricsSummary, request }: TelemetryExportProps & {
  request: Omit<MetricsExportRequest, 'format'>;
}) {
  const [format, setFormat] = useState<MetricsFormat>('json');
  const [busy, setBusy] = useState(false);
  const [message, setMessage] = useState('');
  const generation = useRef(0);
  const signature = JSON.stringify(request);
  useLayoutEffect(() => {
    setMessage('');
    setBusy(false);
    return () => { generation.current++; };
  }, [signature, privacyMode, format]);

  const reason = privacyMode ? '隐私模式下已禁用导出' : !onExportMetricsSummary ? '指标摘要导出尚未就绪'
    : request.mode === 'filtered' && request.snapshotGeneration == null ? '请刷新查询以获取快照' : '';
  async function handleExport() {
    if (reason || busy || !onExportMetricsSummary) return;
    const version = ++generation.current;
    setBusy(true);
    setMessage('');
    try {
      const result = await onExportMetricsSummary({ ...request, format });
      if (generation.current !== version || !result) return;
      if (request.mode === 'filtered' && result.snapshotGeneration !== request.snapshotGeneration) {
        setMessage('查询快照已变化，请刷新后重试');
        return;
      }
      if (!result.content || result.format !== format) throw new Error('无效摘要');
      download(result);
      setMessage(result.truncated ? '已请求下载，统计为截断估算' : '已请求下载');
    } catch {
      if (generation.current === version) setMessage('摘要导出失败，请确认桌面服务已就绪并刷新重试');
    } finally {
      if (generation.current === version) setBusy(false);
    }
  }
  return (
    <div className="sx-summary-export">
      <select aria-label="摘要格式" value={format} disabled={privacyMode || busy}
        onChange={event => setFormat(event.target.value as MetricsFormat)}>
        <option value="json">JSON</option><option value="csv">CSV</option>
      </select>
      <button type="button" disabled={!!reason || busy} title={reason || undefined} onClick={handleExport}>
        {busy ? '正在导出…' : '导出指标摘要'}
      </button>
      {(reason || message) && <span role="status">{reason || message}</span>}
    </div>
  );
}

export function TelemetryExportSettings(props: TelemetryExportProps) {
  const [range, setRange] = useState<QueryRange>('current');
  return (
    <section aria-label="全范围离线指标摘要导出" className="sx-telemetry grid gap-2 text-[12px]">
      <h3 className="font-semibold">全范围摘要（不含界面筛选）</h3>
      <p>离线导出不含 Prompt、正文、路径、密钥或会话别名。统计数字与时间范围仍会反映使用活跃度。已导出的文件与已复制的内容无法撤回。</p>
      <select aria-label="摘要范围" disabled={props.privacyMode} value={range}
        onChange={event => setRange(event.target.value as QueryRange)}>
        <option value="current">当前会话（最近 500 条请求）</option>
        <option value="today">今日</option><option value="7d">近 7 天</option>
      </select>
      <SummaryExport {...props} request={{ mode: 'full', range }} />
    </section>
  );
}
