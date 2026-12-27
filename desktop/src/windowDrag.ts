// Tauri 2.13 handles the full gesture, including canceling a macOS double-click
// when the pointer moves. Adding React mouse handlers would run it twice.
// "deep" includes nested layout gaps and titles but skips interactive controls.
// Use "false" on control groups to also protect their padding and popovers.
export const windowDragProps = { "data-tauri-drag-region": "deep" } as const;
export const windowNoDragProps = { "data-tauri-drag-region": "false" } as const;
