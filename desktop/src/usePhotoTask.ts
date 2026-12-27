import { useEffect, useRef, useState } from "react";
import { api, type PhotoTaskKind, type PhotoTaskSnapshot } from "./api";

// A network subscription can end when the app closes. Only an explicit
// cancellation request ends the job in Core.
export function usePhotoTask<Event>(kind: PhotoTaskKind, online: boolean) {
  const [snapshot, setSnapshot] = useState<PhotoTaskSnapshot<Event> | null>(null);
  const [pending, setPending] = useState(false);
  const [error, setError] = useState("");
  const [revision, setRevision] = useState(0);
  const mutation = useRef<AbortController | null>(null);
  const generation = useRef(0);
  useEffect(() => () => mutation.current?.abort(), []);

  useEffect(() => {
    if (!online) return;
    const connection = new AbortController();
    let timer: number | undefined;
    async function read() {
      const version = generation.current;
      let pollAgain = true;
      try {
        const result = await api.getPhotoTask<Event>(kind, connection.signal);
        if (connection.signal.aborted || version !== generation.current || mutation.current) return;
        setSnapshot(result);
        pollAgain = result?.status === "running";
      } catch {
        // Keep the last known status while a running task is unreachable.
      } finally {
        if (!connection.signal.aborted && pollAgain) timer = window.setTimeout(read, 1000);
      }
    }
    void read();
    return () => {
      connection.abort();
      window.clearTimeout(timer);
    };
  }, [kind, online, revision]);

  async function run(operation: (signal: AbortSignal) => Promise<PhotoTaskSnapshot<Event>>) {
    if (!online || mutation.current) return;
    const controller = new AbortController();
    mutation.current = controller;
    generation.current++;
    setPending(true);
    setError("");
    try {
      const result = await operation(controller.signal);
      if (!controller.signal.aborted) setSnapshot(result);
    } catch (err) {
      if (!controller.signal.aborted) setError(err instanceof Error ? err.message : String(err));
    } finally {
      mutation.current = null;
      generation.current++;
      if (!controller.signal.aborted) {
        setPending(false);
        setRevision(value => value + 1);
      }
    }
  }

  return {
    snapshot,
    pending,
    error,
    start: run,
    canCancel: online && !pending && snapshot?.status === "running",
    cancel() {
      if (snapshot?.status === "running") {
        return run(signal => api.cancelPhotoTask<Event>(kind, snapshot.id, signal));
      }
    },
    clearError() { setError(""); },
    reload() { setRevision(value => value + 1); },
  };
}
