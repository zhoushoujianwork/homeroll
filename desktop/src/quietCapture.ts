import type { AppInfo } from "./api";

// Never let a hidden test fall through to the installed Core while bootstrapping.
export function validateFixture(info: AppInfo) {
  if (!info.verify_hidden) return;
  const url = new URL(info.core_url);
  if (url.protocol !== "http:" || url.hostname !== "127.0.0.1" ||
      !url.port || url.port === "47891" || url.href !== url.origin + "/") {
    throw new Error("Hidden verification requires an isolated loopback Core");
  }
}

// Background WKWebView can suspend animation frames. Wait for a committed
// React view and stable, fully laid-out content without bringing it forward.
export async function waitForCapture(
  ready: () => boolean, deadline: number, width?: number, height?: number
) {
  let previous = "";
  while (performance.now() < deadline) {
    await new Promise(resolve => window.setTimeout(resolve, 60));
    const root = document.querySelector<HTMLElement>("dialog[open]") ?? document.getElementById("root");
    if (!root || !ready() || (width && window.innerWidth !== width) ||
        (height && window.innerHeight !== height) || document.fonts.status === "loading") {
      previous = "";
      continue;
    }
    const visible = Array.from(root.querySelectorAll("img")).filter(img => {
      const rect = img.getBoundingClientRect();
      return rect.bottom > 0 && rect.top < window.innerHeight && rect.width > 0;
    });
    // Native lazy loading may never wake for an occluded WebView.
    for (const img of visible) {
      if (!img.complete && img.loading === "lazy") img.loading = "eager";
    }
    if (visible.some(img => !img.complete)) {
      previous = "";
      continue;
    }
    const state = [root.offsetWidth, root.offsetHeight, root.scrollHeight,
      root.innerText.length, visible.length].join("/");
    if (state === previous && root.offsetWidth && root.offsetHeight) return;
    previous = state;
  }
  throw new Error("Timed out waiting for a fresh RollMori view at the requested size");
}

export type PreviewTarget = "plan_coverage" | "plan_repair" | "plan_existing" | "plan_workspace" | "plan_stage" | "plan_finish" | "timeline_pending" | "timeline_ready" | "timeline_review" | "timeline_batch" | "timeline_poster" | "timeline_recycle" | "dedupe_batch";

export function isAlbumCapture(target?: string): target is Extract<PreviewTarget, `timeline_${string}`> {
  return target === "timeline_pending" || target === "timeline_ready" || target === "timeline_review" ||
    target === "timeline_batch" || target === "timeline_poster" || target === "timeline_recycle";
}

export function fixturePreview(target: string | undefined, hidden: boolean): PreviewTarget | undefined {
  if (target !== "plan_coverage" && target !== "plan_repair" && target !== "plan_existing" &&
      target !== "plan_workspace" && target !== "plan_stage" && target !== "plan_finish" && target !== "dedupe_batch" &&
      !isAlbumCapture(target)) return;
  if (!hidden) throw new Error("Preview capture requires a hidden fixture");
  return target;
}

// Only the synthetic fixture may open these dialogs. Never use a generic
// primary or default action to dismiss them, even on a failed snapshot.
export function dismissFixturePreview() {
  document.querySelector<HTMLButtonElement>("dialog.archive-repair[open] [data-repair-cancel]")?.click();
  document.querySelector<HTMLButtonElement>("dialog.existing-backup[open] [data-existing-close]")?.click();
  document.querySelector<HTMLButtonElement>("dialog.batch-restore[open] [data-batch-cancel]")?.click();
  document.querySelector<HTMLButtonElement>("button[data-tier-back]")?.click();
  document.querySelector<HTMLButtonElement>("dialog[open] [data-workspace-close]")?.click();
}

export function existingFixtureDirectory(target: string) {
  if (!/^\/(?:private\/)?tmp\/hr-hidden-[a-zA-Z0-9_-]+\/Archive$/.test(target)) {
    throw new Error("Unexpected isolated archive directory");
  }
  return target.replace(/Archive$/, "Existing");
}

export async function prepareFixturePreview(
  target: PreviewTarget, ready: () => boolean, deadline: number, width?: number, height?: number, archive = "",
) {
  const wait = (selector: string) => waitForCapture(
    () => ready() && !!document.querySelector(selector), deadline, width, height,
  );
  if (isAlbumCapture(target)) {
    const click = async (selector: string) => {
      await wait(selector + ":enabled");
      document.querySelector<HTMLButtonElement>(selector)!.click();
    };
    await click("[data-workspace-open]");
    await wait("dialog[open] [data-workspace-item]");
    if (target === "timeline_batch") {
      await click('[data-workspace-pick="0"]');
      await click('[data-workspace-pick="1"]');
      await wait("[data-workspace-batch]:enabled");
      return;
    }
    if (target === "timeline_poster") {
      await click("[data-workspace-poster]");
      await waitForCapture(() => {
        const frame = document.querySelector<HTMLImageElement>("img[data-workspace-frame]");
        return ready() && !!frame && frame.complete && frame.naturalWidth > 0;
      }, deadline, width, height);
      return;
    }
    if (target === "timeline_recycle") {
      await click("[data-workspace-release]");
      await click('[data-workspace-select="0"]');
      await wait("[data-workspace-confirm]:enabled");
      return;
    }
    if (target !== "timeline_pending") {
      await click("[data-workspace-tab=ready]");
      await wait("[data-workspace-preview]:enabled");
    }
    if (target === "timeline_review") {
      await click("[data-workspace-preview]");
      await click('[data-workspace-select="0"]');
      await wait("[data-workspace-confirm]:enabled");
    } else {
      await waitForCapture(() => {
        const images = [...document.querySelectorAll<HTMLImageElement>("[data-workspace-item] img")];
        return ready() && images.length > 0 && images.every(image => image.complete && image.naturalWidth > 0);
      }, deadline, width, height);
    }
    return;
  }
  if (target === "dedupe_batch") {
    const first = ".dd-batches button[data-batch-preview]:enabled";
    await wait(first);
    document.querySelector<HTMLButtonElement>(first)!.click();
    await wait("dialog.batch-restore[open] [data-batch-item]");
    return;
  }
  if (target === "plan_workspace" || target === "plan_stage" || target === "plan_finish") {
    let focus = '[data-tier-index="1"][data-workspace-id]';
    await wait(focus);
    if (target !== "plan_workspace") {
      const button = target === "plan_stage" ? "[data-tier-preview=stage]:enabled" : "[data-tier-preview=finish]:enabled";
      await wait(button);
      document.querySelector<HTMLButtonElement>(button)!.click();
      focus = "input[data-tier-select]:enabled";
      await wait(focus);
      document.querySelector<HTMLInputElement>(focus)!.click();
      await wait("button[data-tier-confirm]:enabled");
    }
    document.querySelector(focus)!.scrollIntoView({ block: "center", behavior: "instant" });
    return;
  }
  await wait(".archive-coverage select option");
  const select = document.querySelector<HTMLSelectElement>(".archive-coverage select")!;
  const examples = [...select.options].filter(option => option.text === "Examples");
  if (examples.length !== 1) throw new Error("Expected a unique Examples source in the isolated fixture");
  if (select.value !== examples[0].value) {
    select.value = examples[0].value;
    select.dispatchEvent(new Event("change", { bubbles: true }));
  }
  const missing = '.archive-coverage:has(select[title="Examples"]) button[data-repair-group=missing]:enabled';
  await wait(missing);
  select.closest(".archive-coverage")!.scrollIntoView({ block: "center", behavior: "instant" });
  if (target === "plan_existing") {
    const root = existingFixtureDirectory(archive);
    const open = '.archive-coverage [data-existing-open]:enabled';
    await wait(open);
    document.querySelector<HTMLButtonElement>(open)!.click();
    const field = "dialog.existing-backup[open] [data-existing-root]:enabled";
    await wait(field);
    const input = document.querySelector<HTMLInputElement>(field)!;
    Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!.call(input, root);
    input.dispatchEvent(new Event("input", { bubbles: true }));
    const preview = "dialog.existing-backup[open] [data-existing-preview]:enabled";
    await wait(preview);
    document.querySelector<HTMLButtonElement>(preview)!.click();
    await wait("dialog.existing-backup[open] [data-existing-apply]:enabled");
  } else if (target === "plan_repair") {
    document.querySelector<HTMLButtonElement>(missing)!.click();
    await wait("dialog.archive-repair[open] .archive-actions button:enabled");
  } else {
    await wait(missing);
  }
}
