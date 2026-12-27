import { readJSONLines } from "./jsonLines.ts";
import { tr } from "./i18n.ts";
import type { SavedAIConfig } from "./api";

export const LOCAL_OLLAMA_URL = "http://127.0.0.1:11434/v1";

export interface OllamaRuntime {
  installed: boolean;
  can_install: boolean;
  can_start: boolean;
}

export interface OllamaModel {
  id: string;
  label: string;
  installed: boolean;
  running: boolean;
  vision: boolean;
  size_bytes?: number;
}

export interface OllamaStatus {
  online: boolean;
  models: OllamaModel[];
  cloud_count: number;
}

export interface OllamaPlan {
  model: string;
  needs_pull: boolean;
}

export function confirmedRun(plan: OllamaPlan, sendThumbnails: boolean) {
  return {
    model: plan.model,
    send_thumbnails: sendThumbnails,
    confirm: true,
    allow_pull: plan.needs_pull === true,
  };
}

export interface OllamaProgress {
  stage: "pulling" | "testing" | "done" | "error";
  message: string;
  completed?: number;
  total?: number;
  config?: SavedAIConfig;
}

export function sameModel(a: string, b: string) {
  const key = (id: string) => id.toLowerCase().replace(/^library\//, "").replace(/:latest$/, "");
  return key(a) === key(b);
}

export function localConfig(cfg: SavedAIConfig | null) {
  return cfg?.configured && cfg.provider_id === "ollama" && cfg.base_url === LOCAL_OLLAMA_URL
    ? cfg : null;
}

export function preferredModel(models: OllamaModel[], saved: SavedAIConfig | null) {
  const installed = models.filter(m => m.installed);
  const local = localConfig(saved);
  return (local && installed.find(m => sameModel(m.id, local.model))) ||
    installed.find(m => m.vision && m.running) ||
    installed.find(m => m.vision) ||
    installed.find(m => m.running) ||
    installed[0] || models[0];
}

// Only a verified local terminal record confirms a successful model switch.
export async function readOllamaRun(
  response: Response, model: string, onProgress: (progress: OllamaProgress) => void
): Promise<SavedAIConfig> {
  for await (const event of readJSONLines<OllamaProgress>(response)) {
    if (event.stage === "error") throw new Error(event.message || tr("模型运行失败"));
    if (event.stage === "done") {
      const config = localConfig(event.config ?? null);
      if (!config?.verified_at || !sameModel(model, config.model)) {
        throw new Error(tr("未能确认本机模型配置，请刷新后重试"));
      }
      return config;
    }
    onProgress(event);
  }
  throw new Error(tr("模型运行连接已断开，请刷新后重试"));
}
