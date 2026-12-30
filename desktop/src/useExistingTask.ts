import { useEffect, useRef, useState } from "react";
import { api, type ExistingCommand, type ExistingTask } from "./api";
import { existingTaskMatches } from "./existingBackup";

// The task lives in Core. Closing the dialog detaches only the status reader.
// Serialize polls and invalidate any outstanding read before a control request.
export function useExistingTask(source: string) {
  const [snapshot, setSnapshot] = useState<ExistingTask>();
  const [unavailable, setUnavailable] = useState(false);
  const [pending, setPending] = useState(false);
  const [generation, refresh] = useState(0);
  const reader = useRef<AbortController | null>(null);
  const sending = useRef(false);
  const task = snapshot?.state === "idle" ? undefined : snapshot;

  useEffect(() => {
    if (pending || snapshot?.state === "idle" || task?.state === "completed" || task?.state === "failed") return;
    const controller = new AbortController();
    reader.current = controller;
    let timer: number;
    async function read() {
      try {
        const data = await api.existingTask(source, controller.signal);
        if (controller.signal.aborted) return;
        if (!existingTaskMatches(data, source, task?.task_id)) throw new Error();
        setSnapshot(data);
        setUnavailable(false);
        if (data.state !== "running" && data.state !== "paused") return;
      } catch {
        if (controller.signal.aborted) return;
        setUnavailable(true);
      }
      timer = window.setTimeout(read, 1000);
    }
    if (task) timer = window.setTimeout(read, 1000);
    else void read();
    return () => {
      controller.abort();
      window.clearTimeout(timer);
    };
  }, [source, snapshot?.state, task?.task_id, pending, generation]);

  function reload() {
    setSnapshot(undefined);
    refresh(n => n + 1);
  }
  async function control(command: ExistingCommand) {
    if (sending.current) return;
    sending.current = true;
    reader.current?.abort();
    setPending(true);
    try {
      const data = await api.controlExistingTask(command);
      if (!existingTaskMatches(data, source, task?.task_id)) throw new Error();
      setSnapshot(data);
      setUnavailable(false);
    } catch (error) {
      // A lost acknowledgement must never result in a replayed command.
      reload();
      throw error;
    } finally {
      setPending(false);
      sending.current = false;
    }
  }
  return { task, pending, loading: !snapshot, unavailable, control, reload };
}
