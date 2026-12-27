import { tr, statusText } from "./i18n.ts";
import { useEffect, useRef, useState } from "react";
import { invoke } from "@tauri-apps/api/core";
import { api, type SavedAIConfig } from "./api";
import { IconExternalLink, IconRefresh } from "./icons";
import {
  localConfig, preferredModel, sameModel, type OllamaPlan, type OllamaProgress,
  type OllamaRuntime, type OllamaStatus,
} from "./ollama";

const errorMessage = (err: unknown) => err instanceof Error ? err.message : String(err);
const sizeLabel = (bytes: number) => bytes >= 1e9
  ? `${(bytes / 1e9).toFixed(1)} GB`
  : `${Math.round(bytes / 1e6)} MB`;

// Keep an explicit user-initiated download alive when switching sidebar tabs.
export function useOllama(
  active: boolean, coreOnline: boolean, saved: SavedAIConfig | null,
  onSaved: (cfg: SavedAIConfig) => void
) {
  const [runtime, setRuntime] = useState<OllamaRuntime | null>(null);
  const [status, setStatus] = useState<OllamaStatus | null>(null);
  const [refreshId, setRefreshId] = useState(0);
  const [checking, setChecking] = useState(false);
  const [checkError, setCheckError] = useState("");
  const [choice, setChoice] = useState<string | null>(null);
  const [manual, setManual] = useState(false);
  const [vision, setVision] = useState<boolean | null>(null);
  const [preview, setPreview] = useState<(OllamaPlan & { vision: boolean }) | null>(null);
  const [previewError, setPreviewError] = useState("");
  const [progress, setProgress] = useState<OllamaProgress | { stage: "runtime"; message: string } | null>(null);
  const [failure, setFailure] = useState("");
  const [notice, setNotice] = useState("");
  const operation = useRef<AbortController | null>(null);
  const busy = Boolean(progress);
  const online = coreOnline && !!status?.online;
  const models = status?.models ?? [];
  const local = localConfig(saved);
  const id = choice?.trim() ?? preferredModel(models, saved)?.id ?? "";
  const model = models.find(m => sameModel(m.id, id));
  const matches = !!local && sameModel(id, local.model);
  const sendThumbnails = model?.vision !== false && (vision ?? (matches ? local.send_thumbnails : true));
  const plan = preview && sameModel(preview.model, id) && preview.vision === sendThumbnails ? preview : null;
  const ready = online && !checking && !busy && plan?.needs_pull === false && model?.installed && matches &&
    !!local.verified_at && local.send_thumbnails === sendThumbnails;

  useEffect(() => () => operation.current?.abort(), []);

  useEffect(() => {
    if (!active || !coreOnline || busy) return;
    const controller = new AbortController();
    const { signal } = controller;
    setChecking(true);
    setCheckError("");
    void Promise.all([
      api.ollamaStatus(signal),
      "__TAURI_INTERNALS__" in window ? invoke<OllamaRuntime>("ollama_runtime").catch(() => null) : null,
    ]).then(([res, native]) => {
      if (signal.aborted) return;
      setStatus({ ...res, models: res.models ?? [] });
      setRuntime(native);
    }).catch(err => {
      if (signal.aborted) return;
      setStatus(null);
      setCheckError(errorMessage(err));
    }).finally(() => {
      if (!signal.aborted) setChecking(false);
    });
    const onFocus = () => setRefreshId(i => i + 1);
    window.addEventListener("focus", onFocus);
    return () => {
      controller.abort();
      window.removeEventListener("focus", onFocus);
    };
  }, [active, coreOnline, busy, refreshId]);

  useEffect(() => {
    setPreview(null);
    setPreviewError("");
    if (!active || !online || !id || busy || checking) return;
    const controller = new AbortController();
    const { signal } = controller;
    const timer = window.setTimeout(() => {
      void api.previewOllama(id, sendThumbnails, signal).then(plan => {
        if (signal.aborted) return;
        if (!sameModel(plan.model, id)) throw new Error(tr("模型名称已变化，请重新检测"));
        setPreview({ ...plan, vision: sendThumbnails });
      }).catch(err => {
        if (!signal.aborted) setPreviewError(errorMessage(err));
      });
    }, manual ? 350 : 0);
    return () => {
      controller.abort();
      window.clearTimeout(timer);
    };
  }, [active, online, id, sendThumbnails, busy, checking, manual, status]);

  function resetMessages() {
    setFailure("");
    setNotice("");
  }

  function choose(value: string, custom = false) {
    setChoice(value);
    setManual(custom);
    setVision(null);
    resetMessages();
  }

  const install = runtime && !runtime.installed;
  const canStart = install ? runtime.can_install : runtime?.can_start;

  async function execute() {
    if (operation.current || checking || !coreOnline || (online ? !plan : !canStart)) return;
    const controller = new AbortController();
    const { signal } = controller;
    operation.current = controller;
    resetMessages();
    try {
      if (!online) {
        setProgress({ stage: "runtime", message: install ? tr("正在下载并安装 Ollama…") : tr("正在启动 Ollama…") });
        const native = await invoke<OllamaRuntime>("ensure_ollama_runtime", { install, confirm: true });
        setRuntime(native);
        setProgress({ stage: "runtime", message: tr("正在等待本机服务就绪…") });
        for (let i = 0; i < 24; i++) {
          if (signal.aborted) return;
          const result = await api.ollamaStatus(signal);
          if (result.online) {
            setStatus({ ...result, models: result.models ?? [] });
            return;
          }
          await new Promise(resolve => setTimeout(resolve, 750));
        }
        throw new Error(tr("Ollama 尚未响应，请确认已完成首次启动，再重新检测"));
      }
      if (!plan) return;
      setProgress(plan.needs_pull
        ? { stage: "pulling", message: tr("正在连接模型库…") }
        : { stage: "testing", message: tr("正在加载并测试模型…") });
      const config = await api.runOllama(plan, sendThumbnails, signal, setProgress);
      if (signal.aborted) return;
      onSaved(config);
      choose(config.model);
      setNotice(tr("{0} 已运行并保存", config.model));
    } catch (err) {
      if (signal.aborted) setNotice(tr("已取消本次运行"));
      else setFailure(errorMessage(err));
    } finally {
      setChecking(true);
      operation.current = null;
      setProgress(null);
    }
  }

  return {
    status: coreOnline ? status : null, checking, online, busy, canStart, install, model, manual, id, sendThumbnails,
    plan, progress, notice, ready, choose, execute,
    error: !coreOnline ? tr("请先连接 HomeRoll 核心服务") : checkError || failure || previewError,
    refresh() { resetMessages(); setRefreshId(i => i + 1); },
    cancel() { operation.current?.abort(); },
    toggleVision() { resetMessages(); setVision(!sendThumbnails); },
  };
}

export function OllamaPanel({ state, advising, showDuplicateAdvisor, openDownload, advise }: {
  state: ReturnType<typeof useOllama>;
  advising: boolean;
  showDuplicateAdvisor: boolean;
  openDownload: () => void;
  advise: (scope: "all" | "bursts") => void;
}) {
  const { status, checking, online, model, manual, id, plan, progress, error, ready } = state;
  const locked = state.busy || advising || checking;
  const installed = status?.models.filter(m => m.installed) ?? [];
  const suggested = status?.models.filter(m => !m.installed) ?? [];
  const title = online ? tr("Ollama 运行中") : !status ? tr("本机 Ollama")
    : state.install ? tr("尚未安装 Ollama") : state.canStart ? tr("Ollama 未启动") : tr("未连接 Ollama");
  const summary = online
    ? [installed.length ? tr("已安装 {0} 个本地模型", installed.length) : tr("暂无本地模型"),
        status?.cloud_count ? tr("已排除 {0} 个云模型", status.cloud_count) : ""].filter(Boolean).join(" · ")
    : !status ? "" : state.canStart
      ? state.install ? tr("将从官网下载、验证并安装到本机，随后启动服务") : tr("启动后自动识别本机模型")
      : tr("请在本机安装并启动服务，然后重新检测");
  const download = plan?.needs_pull ?? !model?.installed;
  const estimate = model?.size_bytes ? tr("约 {0}", sizeLabel(model.size_bytes)) : tr("可能需要数 GB");
  const hint = error && !plan ? tr("请检查模型名称或重新检测本机服务")
    : !id ? tr("请输入本地模型名，例如 qwen2.5vl:3b")
    : ready ? state.notice || tr("已验证并保存 · 审图在本机进行")
    : tr("{0}验证成功后将替换当前 AI 配置", download ? tr("联网下载{0}，", manual || !model?.size_bytes ? tr("（{0}）", estimate) : "") : "");
  const fraction = progress?.stage === "pulling" && progress.total
    ? Math.min(1, (progress.completed ?? 0) / progress.total) : null;

  return (
    <div className="inset-panel provider-config-panel ollama-panel">
      <div className="provider-key-guide">
        <div className="provider-key-guide-hint">
          <strong className={online ? "ollama-online" : ""}>{title}</strong>
          {summary && <span>{summary}</span>}
        </div>
        {!online && status && state.canStart && (
          <button type="button" className="apple-btn primary" disabled={locked} onClick={state.execute}>
            {state.install ? tr("一键安装并启动") : tr("启动 Ollama")}
          </button>
        )}
        {!online && status && (!state.canStart || error) && (
          <button type="button" className="apple-btn secondary" disabled={locked} onClick={openDownload}>
            {tr("官网下载")} <IconExternalLink />
          </button>
        )}
        <button type="button" className="mini-btn ollama-refresh" disabled={locked} onClick={state.refresh}>
          <IconRefresh />{checking ? tr("检测中") : tr("重新检测")}
        </button>
      </div>

      {online && (
        <>
          <div className="provider-model-row">
            <select className="apple-input provider-model-select" aria-label={tr("选择本机模型")}
              disabled={locked} value={manual ? "__manual__" : model?.id ?? id}
              onChange={e => e.target.value === "__manual__" ? state.choose("", true) : state.choose(e.target.value)}>
              {[installed, suggested].map((group, i) => group.length > 0 && (
                <optgroup key={i} label={i ? tr("可下载") : tr("已安装")}>
                  {group.map(m => (
                    <option key={m.id} value={m.id}>
                      {m.label || m.id} · {m.vision ? tr("视觉") : tr("文本")}
                      {m.running ? tr(" · 运行中") : m.installed ? tr(" · 已安装") : m.size_bytes ? tr(" · 约 {0}", sizeLabel(m.size_bytes)) : ""}
                    </option>
                  ))}
                </optgroup>
              ))}
              {!manual && !model && id && <option value={id}>{id}</option>}
              <option value="__manual__">{tr("手动输入模型名…")}</option>
            </select>
            <button type="button" className={`mini-btn ${state.sendThumbnails ? "active-toggle" : ""}`}
              disabled={locked || model?.vision === false} aria-pressed={state.sendThumbnails}
              title={tr("启用后，审图时向本地模型提供照片缩略图")} onClick={state.toggleVision}>
              {tr("视觉看图：")}{state.sendThumbnails ? tr("开") : tr("关")}
            </button>
            {progress ? progress.stage !== "runtime" && (
              <button type="button" className="apple-btn secondary" onClick={state.cancel}>{tr("取消")}</button>
            ) : (
              <button type="button" className="apple-btn primary" disabled={locked || !plan} onClick={state.execute}>
                {download ? tr("下载并运行") : ready && model?.running ? tr("重新运行") : tr("运行模型")}
              </button>
            )}
          </div>
          {manual && (
            <input autoFocus className="apple-input" aria-label={tr("本地模型名")} placeholder={tr("例如 qwen2.5vl:3b")}
              value={id} disabled={locked} onChange={e => state.choose(e.target.value, true)} spellCheck={false} />
          )}
        </>
      )}

      {progress ? (
        <div className="ollama-feedback" role="status">
          {statusText(progress.message)}{fraction != null && tr(" · 当前文件 {0}%", Math.round(fraction * 100))}
          {!online && progress.stage !== "runtime" && (
            <button type="button" className="mini-btn" onClick={state.cancel}>{tr("取消")}</button>
          )}
          <progress value={fraction ?? undefined} max={1} aria-label={tr("Ollama 任务进度")} />
        </div>
      ) : (
        <>
          {error && <div className="ollama-feedback ollama-error" role="alert">{statusText(error)}</div>}
          {online && (
            <div className="provider-action-row">
              <span className="ollama-feedback" role="status">{!ready && state.notice ? `${state.notice} · ` : ""}{hint}</span>
              {showDuplicateAdvisor && (
                <button type="button" className="apple-btn secondary" disabled={!ready || advising} onClick={() => advise("all")}>
                  {tr("AI 审重复与相似")}
                </button>
              )}
              <button type="button" className="apple-btn secondary" disabled={!ready || advising} onClick={() => advise("bursts")}>
                {tr("AI 选连拍最佳")}
              </button>
            </div>
          )}
        </>
      )}
    </div>
  );
}
