export type YikeSession = { supported: boolean; remember: boolean };
const temporary: YikeSession = { supported: false, remember: false };

export async function sessionStatus(invoke: (command: string) => Promise<unknown>) {
  try {
    const status = await invoke("yike_session_status") as Partial<YikeSession> | null;
    if (status?.supported === true) return { supported: true, remember: status.remember === true };
  } catch { /* Older builds and hidden fixtures have no persistent store. */ }
  return temporary;
}
