// Only UI defaults live here. Confirmation, previews and credentials stay ephemeral.
const prefix = "homeroll.options.v1.";
type Alignment = { indexCloudOnly: boolean; includeMultipart?: boolean };
type OptionKey = "people" | "search" | "capacity" | `align.${string}`;
let generation = 0;

export function optionGeneration() { return generation; }

export async function alignmentKey(destination: string): Promise<`align.${string}` | null> {
  if (!destination) return null;
  try {
    const digest = await crypto.subtle.digest("SHA-256", new TextEncoder().encode(destination));
    return `align.${Array.from(new Uint8Array(digest), n => n.toString(16).padStart(2, "0")).join("")}`;
  } catch {
    return null;
  }
}

function read(key: OptionKey): unknown {
  try { return JSON.parse(localStorage.getItem(prefix + key) ?? "null"); }
  catch { return null; }
}

export function savedNumber(key: "people" | "search" | "capacity", choices: readonly number[]) {
  const value = read(key);
  return typeof value === "number" && choices.includes(value) ? value : undefined;
}

export function savedAlignment(key: `align.${string}` | null): Alignment | undefined {
  const value = key && read(key);
  if (!value || typeof value !== "object" || !("indexCloudOnly" in value) ||
      typeof value.indexCloudOnly !== "boolean") return;
  const result: Alignment = { indexCloudOnly: value.indexCloudOnly };
  if ("includeMultipart" in value && typeof value.includeMultipart === "boolean") {
    result.includeMultipart = value.includeMultipart;
  }
  return result;
}

export function saveOption(key: OptionKey, value: number | Alignment | undefined, revision = generation) {
  if (generation !== revision) return false;
  try {
    if (value === undefined) localStorage.removeItem(prefix + key);
    else localStorage.setItem(prefix + key, JSON.stringify(typeof value === "number" ? value : {
      indexCloudOnly: value.indexCloudOnly, includeMultipart: value.includeMultipart,
    }));
    return true;
  } catch { return false; }
}

export function onOptionsCleared(reset: () => void) {
  window.addEventListener("homeroll-options-cleared", reset);
  return () => window.removeEventListener("homeroll-options-cleared", reset);
}

export function clearOptions() {
  try {
    for (const key of Object.keys(localStorage)) {
      if (key.startsWith(prefix)) localStorage.removeItem(key);
    }
    generation++;
    window.dispatchEvent(new Event("homeroll-options-cleared"));
    return true;
  } catch { return false; }
}
