import { useEffect, useRef, useState } from "react";
import { invoke } from "@tauri-apps/api/core";
import type { ArchiveKeys, ScanJob } from "./api";
import { tr } from "./i18n";

export function useSourceKeys(
  selected: string,
  editing: string,
  jobs: ScanJob[],
  notify: (message: string) => void,
) {
  const [cache, setCache] = useState(new Map<string, ArchiveKeys>());
  const [pending, setPending] = useState(
    new Map<
      string,
      { destination: string; keys: ArchiveKeys; remember: boolean }
    >(),
  );
  const versions = useRef(new Map<string, number>());
  const native =
    "__TAURI_INTERNALS__" in window && /Mac/.test(navigator.platform);
  const attempted = useRef(new Set<string>());
  function put(destination: string, keys?: ArchiveKeys) {
    versions.current.set(
      destination,
      (versions.current.get(destination) ?? 0) + 1,
    );
    setCache((prev) => {
      const next = new Map(prev);
      if (keys) next.set(destination, keys);
      else next.delete(destination);
      return next;
    });
  }
  useEffect(() => {
    if (!native) return;
    let cancelled = false;
    for (const destination of new Set([selected, editing])) {
      if (
        !destination ||
        attempted.current.has(destination) ||
        cache.has(destination)
      )
        continue;
      const before = versions.current.get(destination);
      void invoke<ArchiveKeys | null>("s3_source_keys_load", { destination })
        .then((keys) => {
          if (cancelled || before !== versions.current.get(destination)) return;
          attempted.current.add(destination);
          if (keys) put(destination, keys);
        })
        .catch(() => {
          if (!cancelled) notify(tr("未能读取钥匙串，请在输入源检查授权。"));
        });
    }
    return () => {
      cancelled = true;
    };
  }, [selected, editing, native]);

  const processed = useRef(new Set<string>());
  useEffect(() => {
    for (const job of jobs) {
      const request = pending.get(job.id);
      if (!request || job.status === "running" || processed.current.has(job.id))
        continue;
      processed.current.add(job.id);
      setPending((prev) => {
        const next = new Map(prev);
        next.delete(job.id);
        return next;
      });
      if (job.status !== "completed") continue;
      const { destination, keys, remember } = request;
      put(destination, keys);
      if (remember)
        void invoke("s3_source_keys_save", { destination, keys })
          .then(() => notify(tr("输入源已连接，密钥已存入本机钥匙串。")))
          .catch(() => notify(tr("钥匙串保存失败，密钥仅本次可用。")));
    }
  }, [jobs, pending]);

  return {
    cache,
    native,
    afterScan(
      job: string,
      destination: string,
      keys: ArchiveKeys,
      remember: boolean,
    ) {
      setPending((prev) =>
        new Map(prev).set(job, { destination, keys, remember }),
      );
    },
    async forget(destination: string) {
      if (native) await invoke("s3_source_keys_delete", { destination });
      put(destination);
      attempted.current.add(destination);
    },
  };
}
