import { useRef, useState } from "react";
import { api, type ArchiveCloud, type ArchiveConfig, type ArchiveKeys, type ArchivePreview, type ScanJob, type StorageVolume } from "./api";
import { archiveDraft, archiveError, archiveMessage, archiveRequest, cloudKey, configKey, emptyKeys, keysFor, settings, settingsKey, type ArchiveDraft } from "./archive";
import { tr } from "./i18n";

interface Options {
  defaultFolder: string;
  onFolder: (path: string) => void;
  onJob: (job: ScanJob) => void;
  onSaved: () => void;
  notify: (message: string) => void;
}

// Owned by App so switching between Family and Archive doesn't discard a draft
// or copy a credential into preferences, a preview or a ledger snapshot.
export function useArchive({ defaultFolder, onFolder, onJob, onSaved, notify }: Options) {
  const [saved, setSaved] = useState<ArchiveConfig | null>(null);
  const [draft, setDraft] = useState(() => archiveDraft(null, defaultFolder));
  const [credentials, setCredentials] = useState({ destination: "", keys: emptyKeys });
  const [showCloud, setShowCloud] = useState(false);
  const [phase, setPhase] = useState<"idle" | "saving" | "preview" | "trial" | "starting">("idle");
  const [error, setError] = useState("");
  const [preview, setPreview] = useState<(ArchivePreview & { key: string }) | null>(null);
  const savedRef = useRef<ArchiveConfig | null>(null);
  const revision = useRef(0);
  const readId = useRef(0);
  const keys = keysFor(draft.cloud, credentials);
  const draftKey = settingsKey(draft);
  const savedKey = configKey(saved);
  const current = savedKey === draftKey;
  const localCleanup = !!saved?.configured && draft.target_kind === "local" && current;
  const localCleanupRef = useRef(false);
  localCleanupRef.current = localCleanup;

  function edit(changes: Partial<ArchiveDraft>) {
    ++revision.current;
    setPreview(null);
    setError("");
    if (changes.cloud && cloudKey(changes.cloud) !== cloudKey(draft.cloud)) {
      setCredentials({ destination: "", keys: emptyKeys });
    }
    setDraft(previous => ({ ...previous, ...changes }));
  }

  function enterKeys(changes: Partial<ArchiveKeys>) {
    setCredentials({ destination: cloudKey(draft.cloud), keys: { ...keys, ...changes } });
    setError("");
  }

  function receive(cfg: ArchiveConfig, volumes: StorageVolume[], ownSave = false) {
    const before = savedRef.current;
    const changed = configKey(cfg) !== configKey(before);
    savedRef.current = cfg;
    setSaved(cfg);
    if (!before || changed || ownSave) {
      setError("");
      const next = archiveDraft(cfg, "", !before ? volumes : []);
      if (!before && !cfg.configured && !next.target_location && !cfg.cloud?.bucket) {
        next.target_location = defaultFolder;
      }
      setDraft(next);
      setCredentials(prev => prev.destination === cloudKey(next.cloud) ? prev : { destination: "", keys: emptyKeys });
      if (changed) {
        setPreview(null);
        if (before && !ownSave) ++revision.current;
      }
    }
  }

  // Older background GETs cannot replace a freshly saved destination.
  async function reload() {
    const id = ++readId.current;
    const [cfg, detected] = await Promise.all([
      api.getArchiveConfig().catch(() => null),
      api.storageVolumes().catch(() => null),
    ]);
    if (id !== readId.current) return null;
    if (cfg) receive(cfg, detected?.volumes ?? []);
    if (!cfg && !savedRef.current) setError(tr("未能读取归档设置，请刷新后重试"));
    return detected?.volumes;
  }

  async function save(withPreview: boolean, changes = draft, trial = false) {
    if (trial && (changes.target_kind !== "local" || !current || !saved?.configured)) return;
    const invalid = archiveError(changes, withPreview);
    setError(invalid);
    setPreview(null);
    if (invalid || phase !== "idle") return;
    setPhase(trial ? "trial" : withPreview ? "preview" : "saving");
    try {
      let cfg = saved;
      if (!cfg || !withPreview || settingsKey(changes) !== savedKey) {
        ++readId.current;
        cfg = await api.saveArchiveConfig(settings(changes));
        ++readId.current;
        receive(cfg, [], true);
        onSaved();
        if (cfg.target_location && cfg.target_kind !== "s3-oss") onFolder(cfg.target_location);
      }
      if (!withPreview) {
        notify(tr("归档设置已保存"));
        return;
      }
      const id = revision.current;
      const response = await api.previewArchive(cfg, trial);
      if (Boolean(response.trial) !== trial) {
        throw new Error(tr("预览范围不一致，请重新预览。"));
      }
      if (revision.current === id && configKey(savedRef.current) === configKey(cfg)) {
        setPreview({ ...response, key: configKey(cfg) });
      }
    } catch (err) {
      setError(archiveMessage(err));
    } finally {
      setPhase("idle");
    }
  }

  async function confirm() {
    if (phase !== "idle" || !preview?.preview_id || !current || preview.key !== savedKey) return;
    const request = archiveRequest(preview.preview_id, draft.target_kind, keys, preview.trial);
    if (!request) {
      setError(tr("请先填写本次会话的云端密钥"));
      return;
    }
    setPhase("starting");
    setError("");
    try {
      const job = await api.startArchiveJob(request);
      onJob(job);
    } catch (err) {
      setError(archiveMessage(err));
    } finally {
      setPreview(null);
      setPhase("idle");
    }
  }

  return {
    saved, draft, current, localCleanup, localCleanupRef, edit, reload, save, confirm,
    keys, enterKeys, showCloud, setShowCloud, phase, error,
    previewTrial: () => save(true, draft, true),
    closePreview: () => { setPreview(null); setError(""); },
    preview: current && preview?.key === savedKey ? preview : null,
    familyKeys: keysFor(saved?.cloud, credentials),
    changeCloud: (change: Partial<ArchiveCloud>) => edit({ cloud: { ...draft.cloud, ...change } }),
  };
}

export type ArchiveState = ReturnType<typeof useArchive>;
