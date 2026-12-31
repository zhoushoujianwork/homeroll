import { useEffect, useState } from "react";
import { api, type Source, type SourceHealth } from "./api";

// Recheck on explicit refresh, membership changes and completed work, not
// every progress event or background summary poll. No scan is started here.
export function useSourceHealth(sources: Source[], enabled: boolean, lastFinished: string) {
  const [revision, refresh] = useState(0);
  const key = JSON.stringify([revision, lastFinished, sources.map(s => [s.id, s.last_scan_at])]);
  const [result, setResult] = useState<{
    key: string;
    rows: Map<string, SourceHealth> | null;
  }>();
  const active = enabled && sources.length > 0;
  useEffect(() => {
    if (!active) {
      setResult(undefined);
      return;
    }
    const controller = new AbortController();
    api.sourceHealth(controller.signal).then(response => {
      if (!controller.signal.aborted) setResult({key, rows: new Map(response.sources.map(row => [row.source_id, row]))});
    }).catch(() => {
      if (!controller.signal.aborted) setResult({key, rows: null});
    });
    return () => controller.abort();
  }, [active, key]);
  return {
    rows: active ? result?.rows : undefined,
    pending: active && key !== result?.key,
    failed: active && key === result?.key && !result?.rows,
    refresh: () => refresh(previous => previous + 1),
  };
}
