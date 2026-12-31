import { useCallback, useRef, useState } from "react";
import { api, type ArchiveAuto, type ArchiveCloud, type ArchiveConfig, type ArchivePreview, type ArchiveReserve, type S3CredentialStatus, type ScanJob, type StorageVolume } from "./api";
import { archiveAutoRequest, archiveDraft, archiveError, archiveMessage, archiveRequest, archiveSelection, cloudKey, configKey, emptyKeys, settings, settingsKey, type ArchiveDraft } from "./archive";
import { hasSavedVaultForCloud } from "./s3Credentials";
import {useSourceKeys} from "./useSourceKeys";
import { tr } from "./i18n";

interface Options {
  jobs: ScanJob[];
  editing: string;
  defaultFolder: string;
  onFolder: (path: string) => void;
  onJob: (job: ScanJob) => void;
  onSaved: () => void;
  notify: (message: string) => void;
}

// Owned by App so switching between Family and Archive doesn't discard a draft
// or copy a credential into preferences, a preview or a ledger snapshot.
export function useArchive({ jobs, editing, defaultFolder, onFolder, onJob, onSaved, notify }: Options) {
  const [saved, setSaved] = useState<ArchiveConfig | null>(null);
  const [draft, setDraft] = useState(() => archiveDraft(null, defaultFolder));
  const vault = useSourceKeys(cloudKey(draft.cloud), editing, jobs, notify);
  const [s3Vault, setS3Vault] = useState<S3CredentialStatus | null>(null);
  const [showCloud, setShowCloud] = useState(false);
  const [phase, setPhase] = useState<"idle" | "saving" | "preview" | "trial" | "starting">("idle");
  const [error, setError] = useState("");
  const [preview, setPreview] = useState<(ArchivePreview & { key: string; downloadConfirmed: boolean }) | null>(null);
  const [auto, setAuto] = useState<ArchiveAuto | null>(null);
  const [autoBusy, setAutoBusy] = useState(false);
  const [autoStale, setAutoStale] = useState(false);
  const [reserve, setReserve] = useState<ArchiveReserve>(10_000_000_000);
  const autoRead = useRef(0);
  const autoWriting = useRef(false);
  const savedRef = useRef<ArchiveConfig | null>(null);
  const revision = useRef(0);
  const readId = useRef(0);
  const keys = vault.cache.get(cloudKey(draft.cloud)) ?? emptyKeys;
  const vaultMatchesDraft = hasSavedVaultForCloud(s3Vault, draft.cloud);
  const vaultMatchesSaved = hasSavedVaultForCloud(s3Vault, saved?.cloud);
  const draftKey = settingsKey(draft);
  const savedKey = configKey(saved);
  const current = savedKey === draftKey;
  const activePreview = current && preview?.key === savedKey ? preview : null;
  // Core cancels in memory first. If persistence failed, leave Stop available to retry.
  const canStopAuto = auto?.enabled || auto?.last_error === "could not save automatic archive authorization";
  const autoRequest = auto && !canStopAuto ? archiveAutoRequest(activePreview, draft.target_kind, reserve) : null;
  const localCleanup = !!saved?.configured && draft.target_kind === "local" && current;
  const localCleanupRef = useRef(false);
  localCleanupRef.current = localCleanup;

  // A transient read failure must not hide the control for stopping an active schedule.
  const refreshAuto = useCallback(async () => {
    if (autoWriting.current) return;
    const id = ++autoRead.current;
    try {
      const status = await api.getArchiveAuto();
      if (id !== autoRead.current) return;
      setAuto(status);
      setAutoStale(false);
    } catch {
      if (id === autoRead.current) setAutoStale(true);
    }
  }, []);

  async function setAutoEnabled(enabled: boolean) {
    const payload = enabled ? autoRequest : { enabled: false, confirm: true } as const;
    if (!payload || autoWriting.current || (enabled && (phase !== "idle" || autoStale))) return;
    autoWriting.current = true;
    ++autoRead.current;
    setAutoBusy(true);
    setError("");
    try {
      const status = await api.setArchiveAuto(payload);
      setAuto(status);
      setAutoStale(false);
      notify(status.enabled ? tr("自动归档已开启") : tr("自动归档已停用，已写入的文件会保留。"));
    } catch (err) {
      setError(archiveMessage(err));
    } finally {
      setPreview(null);
      autoWriting.current = false;
      setAutoBusy(false);
      void refreshAuto();
    }
  }

  function edit(changes: Partial<ArchiveDraft>) {
    ++revision.current;
    setPreview(null);
    setError("");
    setDraft(previous => ({ ...previous, ...changes }));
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
      if (changed) {
        setPreview(null);
        if (before && !ownSave) ++revision.current;
      }
    }
  }

  const refreshS3Vault = useCallback(async () => {
    try {
      const status = await api.getS3CredentialsStatus();
      setS3Vault(status);
      return status;
    } catch {
      return null;
    }
  }, []);

  // Older background GETs cannot replace a freshly saved destination.
  async function reload(mode: boolean | "fixture" = false) {
    if (mode === true && !savedRef.current) return;
    // A hidden fixture needs the initial config, but must not enumerate host
    // volumes or access credentials.
    const configOnly = mode === true || mode === "fixture";
    const id = ++readId.current;
    const [cfg, detected] = await Promise.all([
      api.getArchiveConfig().catch(() => null),
      configOnly ? null : api.storageVolumes().catch(() => null),
      configOnly ? null : refreshS3Vault(),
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
        void refreshAuto();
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
        setPreview({ ...response, key: configKey(cfg), downloadConfirmed: false });
      }
    } catch (err) {
      setError(archiveMessage(err));
    } finally {
      setPhase("idle");
    }
  }

  async function confirm() {
    if (phase !== "idle" || !preview?.preview_id || !current || preview.key !== savedKey) return;
    const { canSubmit, includeDownloads } = archiveSelection(preview, draft.target_kind);
    if (!canSubmit) return;
    const request = archiveRequest(preview.preview_id, draft.target_kind, keys, preview.trial, vaultMatchesDraft);
    if (!request) {
      setError(tr("请在输入源配置凭据"));
      return;
    }
    setPhase("starting");
    setError("");
    try {
      const job = await api.startArchiveJob(includeDownloads ? { ...request, confirm_downloads: true } : request);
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
    keys, vault, s3Vault, refreshS3Vault, vaultMatchesDraft, vaultMatchesSaved,
    showCloud, setShowCloud, phase, error,
    previewTrial: () => save(true, draft, true),
    closePreview: () => { setPreview(null); setError(""); },
    preview: activePreview,
    confirmDownloads: (checked: boolean) => {
      setPreview(previous => previous && previous === activePreview ? { ...previous, downloadConfirmed: checked } : previous);
    },
    auto, autoBusy, autoStale, refreshAuto, setAutoEnabled, canEnableAuto: !!autoRequest, canStopAuto,
    reserve, setReserve,
    familyKeys: vault.cache.get(cloudKey(saved?.cloud)) ?? emptyKeys,
    changeCloud: (change: Partial<ArchiveCloud>) => edit({ cloud: { ...draft.cloud, ...change } }),
  };
}

export type ArchiveState = ReturnType<typeof useArchive>;
