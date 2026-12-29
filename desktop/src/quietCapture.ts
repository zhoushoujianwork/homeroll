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
  throw new Error("Timed out waiting for a fresh HomeRoll view at the requested size");
}
