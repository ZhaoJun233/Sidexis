import { useLayoutEffect, useState } from 'react';
import type { RequestMetricView } from '../types/sidexis';

// 旧版桥接无行键时按对象区分，不从显示名、路径或账号派生。
const legacyKeys = new WeakMap<RequestMetricView, string>();
let sequence = 0;
export function requestRowKey(row: RequestMetricView): string {
  if (row.rowKey) return row.rowKey;
  let key = legacyKeys.get(row);
  if (!key) {
    key = `legacy-${++sequence}`;
    legacyKeys.set(row, key);
  }
  return key;
}

export function useExpandedRequest(rows: RequestMetricView[]) {
  const [expanded, setExpanded] = useState<string | null>(null);
  useLayoutEffect(() => {
    if (expanded && !rows.some(row => requestRowKey(row) === expanded)) setExpanded(null);
  }, [rows, expanded]);
  return [expanded, setExpanded] as const;
}
