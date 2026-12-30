export type YikeSession = { supported: boolean; remember: boolean };
const temporary: YikeSession = { supported: false, remember: false };

export async function sessionStatus(invoke: (command: string) => Promise<unknown>) {
  try {
    const status = await invoke("yike_session_status") as Partial<YikeSession> | null;
    if (status?.supported === true) return { supported: true, remember: status.remember === true };
  } catch { /* Older builds and hidden fixtures have no persistent store. */ }
  return temporary;
}

export type YikeProgress = { open: boolean; saved: number; pending: number; failed: number };

// Serialize reports so a slow heartbeat cannot overwrite the final closed state.
export async function pickYike(
  pick: () => Promise<string>,
  read: () => Promise<YikeProgress>,
  update: (value: YikeProgress) => void,
  report: (value: YikeProgress) => Promise<unknown>,
) {
  let closed = false;
  async function sample() {
    try {
      const { open, saved, pending, failed } = await read();
      if (!closed && !open) return;
      const value = { open, saved, pending, failed };
      update(value);
      await report(value);
    } catch { /* Diagnostics must never prevent returning the download directory. */ }
  }
  let running: Promise<void> | undefined;
  const timer = setInterval(() => {
    running ??= sample().finally(() => { running = undefined; });
  }, 1200);
  try {
    return await pick();
  } finally {
    clearInterval(timer);
    await running;
    closed = true;
    await sample();
  }
}
