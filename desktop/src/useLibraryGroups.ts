import { startTransition, useEffect, useRef, useState } from "react";
import { api } from "./api";

const readExact = async (signal: AbortSignal) => (await api.duplicates(signal)).clusters ?? [];
const readSimilar = async (signal: AbortSignal) => (await api.similar(8, signal)).clusters ?? [];
const readBursts = async (signal: AbortSignal) => (await api.bursts(8, 14, signal)).stacks ?? [];

// Keep the last good result across tab switches. Navigating to a waiting pane
// promotes its pending read without starting a second request. A new ledger
// revision supersedes in-flight reads, including pending JSON decoding.
function useGroups<T>(
  read: (signal: AbortSignal) => Promise<T[]>,
  revision: number,
  foreground: boolean,
  delay: number
) {
  const [result, setResult] = useState<{ revision: number; items: T[]; error?: string }>({
    revision: -1, items: [],
  });
  const [retry, setRetry] = useState(0);
  const promote = useRef<(() => void) | null>(null);
  const cancelRead = useRef<(() => void) | null>(null);

  useEffect(() => {
    if (!revision) return;
    const controller = new AbortController();
    const { signal } = controller;
    const begin = () => {
      window.clearTimeout(timer);
      promote.current = null;
      read(signal).then(items => {
        if (!signal.aborted) startTransition(() => setResult({ revision, items }));
      }).catch(error => {
        if (!signal.aborted) setResult(prev => ({
          revision, items: prev.items, error: String(error?.message || error),
        }));
      });
    };
    const timer = window.setTimeout(begin, delay);
    promote.current = begin;
    cancelRead.current = () => {
      window.clearTimeout(timer);
      promote.current = null;
      controller.abort();
    };
    return cancelRead.current;
  }, [read, revision, delay, retry]);

  useEffect(() => {
    if (foreground) promote.current?.();
  }, [foreground, revision, retry]);

  const pending = result.revision !== revision;
  return {
    items: result.items,
    pending,
    error: pending ? undefined : result.error,
    ready: !pending && !result.error,
    // An SSE delta must win even if an older response finishes decoding
    // before the next revision starts its read.
    patchItems(update: (items: T[]) => T[]) {
      cancelRead.current?.();
      setResult(prev => ({ ...prev, items: update(prev.items) }));
    },
    retry() {
      setResult(prev => ({ ...prev, revision: -1, error: undefined }));
      setRetry(n => n + 1);
    },
  };
}

export function useLibraryGroups(revision: number, tab: string, mode: string, filter: string) {
  const duplicates = tab === "dedupe";
  const bursts = useGroups(readBursts, revision, tab === "timeline" && filter === "bursts", 40);
  const exact = useGroups(readExact, revision, duplicates && mode === "exact", 320);
  const similar = useGroups(readSimilar, revision, (duplicates && mode === "similar") || tab === "ai", 900);
  return { bursts, exact, similar };
}
