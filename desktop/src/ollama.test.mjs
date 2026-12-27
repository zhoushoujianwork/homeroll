import assert from "node:assert/strict";
import {
  confirmedRun, LOCAL_OLLAMA_URL, localConfig, preferredModel, readOllamaRun, sameModel,
} from "./ollama.ts";

const saved = {
  provider_id: "ollama", base_url: LOCAL_OLLAMA_URL, configured: true, model: "gemma3:4b",
  send_thumbnails: true, verified_at: "2026-12-27T00:00:00Z",
};
const text = { id: "chat:latest", installed: true, running: true, vision: false };
const visual = { id: saved.model, installed: true, running: false, vision: true };
const running = { id: "llava:latest", installed: true, running: true, vision: true };
const recommended = { id: "qwen2.5vl:7b", installed: false, running: false, vision: true };
const models = [text, visual, running, recommended];

assert(sameModel("library/LLAVA", "llava:latest"));
assert(!sameModel("gemma3:4b", "gemma3:12b"));
assert(!sameModel("a/llava", "llava:latest"));
assert.equal(preferredModel(models, saved), visual);
assert.equal(preferredModel(models, null), running);
assert.equal(preferredModel(models, { ...saved, model: "external:cloud" }), running);
assert.equal(preferredModel([text, recommended], null), text);
assert.equal(preferredModel([recommended], null), recommended);
assert.equal(preferredModel([], null), undefined);
assert.equal(localConfig({ ...saved, base_url: "https://example.test/v1" }), null);
assert.equal(localConfig({ ...saved, provider_id: "custom" }), null);

assert.deepEqual(confirmedRun({ model: saved.model, needs_pull: false }, false), {
  model: saved.model, send_thumbnails: false, confirm: true, allow_pull: false,
});
assert.equal(confirmedRun({ model: recommended.id, needs_pull: true }, true).allow_pull, true);
assert.equal(confirmedRun({ model: text.id }, false).allow_pull, false);

// Split both multibyte text and JSON delimiters, with no newline on the last record.
const events = [
  { stage: "pulling", message: "下载中", completed: 19, total: 40 },
  { stage: "testing", message: "正在测试模型" },
  { stage: "done", message: "已保存", config: saved },
];
const stream = new ReadableStream({
  start(controller) {
    const bytes = new TextEncoder().encode(events.map(e => JSON.stringify(e)).join("\r\n"));
    for (const byte of bytes) controller.enqueue(Uint8Array.of(byte));
    controller.close();
  },
});
const progress = [];
assert.deepEqual(await readOllamaRun(new Response(stream), saved.model, event => progress.push(event)), saved);
assert.deepEqual(progress, events.slice(0, -1));
const read = (event, status = 200) =>
  readOllamaRun(Response.json(event, { status }), saved.model, () => {});
await assert.rejects(read({ error: "不可用" }, 503), /不可用/);
await assert.rejects(read({ stage: "error", message: "下载失败" }), /下载失败/);
await assert.rejects(read(events[0]), /断开/);
await assert.rejects(read({ stage: "done" }), /未能确认/);
await assert.rejects(read({ stage: "done", config: { ...saved, model: "other" } }), /未能确认/);
await assert.rejects(read({ stage: "done", config: { ...saved, verified_at: "" } }), /未能确认/);
await assert.rejects(read({ stage: "done", config: { ...saved, base_url: "https://example.test" } }), /未能确认/);
console.log("Ollama model selection, confirmed pull permissions and streaming tests passed");
