import React, { useEffect, useState } from "react";
import {
  api,
  ApplyResult,
  Asset,
  ConnectorSpec,
  DedupeCluster,
  LedgerSummary,
  SimilarCluster,
  SyncPlan,
} from "./api";

type Tab = "overview" | "timeline" | "dedupe" | "plan";

function formatBytes(bytes: number): string {
  if (!bytes) return "0 B";
  const units = ["B", "KB", "MB", "GB", "TB"];
  let idx = 0;
  let val = bytes;
  while (val >= 1024 && idx < units.length - 1) {
    val /= 1024;
    idx++;
  }
  return `${val.toFixed(idx === 0 ? 0 : 1)} ${units[idx]}`;
}

export function App() {
  const [tab, setTab] = useState<Tab>("overview");
  const [coreOnline, setCoreOnline] = useState(false);
  const [summary, setSummary] = useState<LedgerSummary | null>(null);
  const [connectors, setConnectors] = useState<ConnectorSpec[]>([]);
  const [assets, setAssets] = useState<Asset[]>([]);
  const [clusters, setClusters] = useState<DedupeCluster[]>([]);
  const [similarClusters, setSimilarClusters] = useState<SimilarCluster[]>([]);
  const [plan, setPlan] = useState<SyncPlan | null>(null);
  const [applyRes, setApplyRes] = useState<ApplyResult | null>(null);
  const [statusMsg, setStatusMsg] = useState<string>("");
  const [mcpBanner, setMcpBanner] = useState<string>("");

  const [scanName, setScanName] = useState("外接硬盘归档");
  const [scanKind, setScanKind] = useState("local");
  const [scanPath, setScanPath] = useState("");
  const [s3Endpoint, setS3Endpoint] = useState("https://oss-cn-hangzhou.aliyuncs.com");
  const [s3Region, setS3Region] = useState("oss-cn-hangzhou");
  const [s3Bucket, setS3Bucket] = useState("");
  const [s3Prefix, setS3Prefix] = useState("");
  const [s3AK, setS3AK] = useState("");
  const [s3SK, setS3SK] = useState("");
  const [busy, setBusy] = useState(false);

  const [targetKind, setTargetKind] = useState("local");
  const [targetLoc, setTargetLoc] = useState("/Volumes/1TB/HomeRoll-Archive");
  const [newMemberName, setNewMemberName] = useState("");
  const [newMemberRole, setNewMemberRole] = useState("member");
  const [snapshotPath, setSnapshotPath] = useState("/tmp/homeroll-family-snapshot.json");

  async function refreshAll() {
    try {
      await api.health();
      setCoreOnline(true);
      const [sum, conn, assetRes, dupRes, simRes] = await Promise.all([
        api.summary(),
        api.connectors(),
        api.assets(120),
        api.duplicates(),
        api.similar(8),
      ]);
      setSummary(sum);
      setConnectors(conn.connectors);
      setAssets(assetRes.assets ?? []);
      setClusters(dupRes.clusters ?? []);
      setSimilarClusters(simRes.clusters ?? []);
    } catch {
      setCoreOnline(false);
    }
  }

  function switchTab(next: Tab) {
    setTab(next);
    if (coreOnline) {
      void api.syncUIState({ active_tab: next }).catch(() => {});
    }
  }

  useEffect(() => {
    let active = true;
    let retryTimer: number | undefined;
    let es: EventSource | null = null;

    const connect = async () => {
      try {
        await api.health();
        if (!active) return;
        await refreshAll();
        es = new EventSource(api.eventsURL());
        es.addEventListener("app_action", (e) => {
          try {
            const ev = JSON.parse((e as MessageEvent).data) as {
              actor: string;
              payload?: { action?: string; active_tab?: Tab };
            };
            const nextTab = ev.payload?.active_tab;
            if (nextTab === "overview" || nextTab === "timeline" || nextTab === "dedupe" || nextTab === "plan") {
              setTab(nextTab);
            }
            setMcpBanner(`AI (${ev.actor}) 触发桌面动作：${ev.payload?.action ?? "sync"}`);
            void refreshAll();
          } catch {
            // ignore malformed SSE event
          }
        });
        for (const evName of [
          "scan_completed",
          "plan_generated",
          "plan_applied",
          "asset_categorized",
          "member_added",
          "snapshot_merged",
        ]) {
          es.addEventListener(evName, (e) => {
            try {
              const ev = JSON.parse((e as MessageEvent).data) as { actor: string };
              setMcpBanner(`收到 ${ev.actor} 实时事件：${evName}，台账已自动刷新`);
              void refreshAll();
            } catch {
              // ignore
            }
          });
        }
      } catch {
        if (active) {
          setCoreOnline(false);
          retryTimer = window.setTimeout(() => void connect(), 800);
        }
      }
    };

    void connect();
    return () => {
      active = false;
      if (retryTimer !== undefined) window.clearTimeout(retryTimer);
      es?.close();
    };
  }, []);

  async function handleScan(e: React.FormEvent) {
    e.preventDefault();
    if (!scanPath.trim()) return;
    setBusy(true);
    setStatusMsg("");
    try {
      const res =
        scanKind === "google-takeout"
          ? await api.scanTakeout({
              source_name: scanName.trim() || "Google Takeout",
              path: scanPath.trim(),
            })
          : await api.scanLocal({
              source_name: scanName.trim() || scanPath.trim(),
              kind: scanKind,
              path: scanPath.trim(),
            });
      setStatusMsg(
        `扫描完成：索引 ${res.media_indexed} 个媒体文件（新增 ${res.new_assets}，命中重复 ${res.duplicate_hits}）`
      );
      await refreshAll();
    } catch (err) {
      setStatusMsg(`扫描失败：${err instanceof Error ? err.message : String(err)}`);
    } finally {
      setBusy(false);
    }
  }

  async function handleApplePhotosScan() {
    setBusy(true);
    setStatusMsg("");
    try {
      const st = await api.applePhotosStatus();
      if (st.authorizationStatus !== "authorized" && st.authorizationStatus !== "limited") {
        setStatusMsg(
          `Apple Photos 权限状态：${st.authorizationStatus}。请在 macOS「系统设置 → 隐私与安全性 → 照片」授权后再扫描。`
        );
        return;
      }
      const res = await api.scanApplePhotos({ source_name: "Mac Apple Photos", limit: 2000 });
      setStatusMsg(
        `Apple Photos 扫描完成：索引 ${res.media_indexed} 项（新增 ${res.new_assets}，命中重复 ${res.duplicate_hits}）`
      );
      await refreshAll();
    } catch (err) {
      setStatusMsg(`Apple Photos 扫描失败：${err instanceof Error ? err.message : String(err)}`);
    } finally {
      setBusy(false);
    }
  }

  async function handleScanS3(e: React.FormEvent) {
    e.preventDefault();
    if (!s3Endpoint.trim() || !s3Bucket.trim()) return;
    setBusy(true);
    setStatusMsg("");
    try {
      const res = await api.scanS3({
        source_name: `OSS/S3: ${s3Bucket.trim()}`,
        endpoint: s3Endpoint.trim(),
        region: s3Region.trim() || "oss-cn-hangzhou",
        bucket: s3Bucket.trim(),
        prefix: s3Prefix.trim(),
        access_key_id: s3AK.trim(),
        secret_access_key: s3SK.trim(),
      });
      setStatusMsg(
        `对象存储只读扫描完成：索引 ${res.media_indexed} 个媒体对象（新增 ${res.new_assets}，命中重复 ${res.duplicate_hits}）`
      );
      await refreshAll();
    } catch (err) {
      setStatusMsg(`对象存储扫描失败：${err instanceof Error ? err.message : String(err)}`);
    } finally {
      setBusy(false);
    }
  }

  async function handleAddMember(e: React.FormEvent) {
    e.preventDefault();
    if (!newMemberName.trim()) return;
    setBusy(true);
    try {
      const m = await api.addMember({ name: newMemberName.trim(), role: newMemberRole });
      setNewMemberName("");
      setStatusMsg(`已添加家庭成员：${m.name} (${m.role})`);
      await refreshAll();
    } catch (err) {
      setStatusMsg(`添加成员失败：${err instanceof Error ? err.message : String(err)}`);
    } finally {
      setBusy(false);
    }
  }

  async function handleSnapshot(mode: "export" | "import") {
    if (!snapshotPath.trim()) return;
    setBusy(true);
    try {
      const res = await api.syncSnapshot({ mode, file_path: snapshotPath.trim() });
      setStatusMsg(
        mode === "export"
          ? `已导出 BYOS 家庭台账快照 → ${snapshotPath.trim()}`
          : `已合并跨设备台账快照：${JSON.stringify(res)}`
      );
      await refreshAll();
    } catch (err) {
      setStatusMsg(`台账快照操作失败：${err instanceof Error ? err.message : String(err)}`);
    } finally {
      setBusy(false);
    }
  }

  async function handlePreviewPlan() {
    setBusy(true);
    setStatusMsg("");
    setApplyRes(null);
    try {
      const p = await api.previewPlan({
        target_kind: targetKind,
        target_location: targetLoc,
        persist: true,
      });
      setPlan(p);
      setStatusMsg(`已生成 Dry-Run 计划 ${p.id}（未写入任何源文件）`);
    } catch (err) {
      setStatusMsg(`生成计划失败：${err instanceof Error ? err.message : String(err)}`);
    } finally {
      setBusy(false);
    }
  }

  async function handleApplyPlan() {
    if (!plan) return;
    setBusy(true);
    setStatusMsg("");
    try {
      const res = await api.applyPlan({ plan_id: plan.id, confirm: true });
      setApplyRes(res);
      setStatusMsg(
        `归档执行完成（${res.status}）：拷贝 ${res.copied_count} · 隔离 ${res.quarantined_count} · 幂等跳过 ${res.skipped_existing}`
      );
      await refreshAll();
    } catch (err) {
      setStatusMsg(`执行归档失败：${err instanceof Error ? err.message : String(err)}`);
    } finally {
      setBusy(false);
    }
  }

  return (
    <div className="shell">
      <aside className="sidebar">
        <div className="brand">
          <div className="brand-mark">HR</div>
          <div>
            <div className="brand-title">HomeRoll</div>
            <div className="brand-sub">家庭照片归巢中枢</div>
          </div>
        </div>

        <nav className="nav">
          <button className={tab === "overview" ? "active" : ""} onClick={() => switchTab("overview")}>
            家庭总览 & 源管理
          </button>
          <button className={tab === "timeline" ? "active" : ""} onClick={() => switchTab("timeline")}>
            统一时间线 ({summary?.assets_count ?? 0})
          </button>
          <button className={tab === "dedupe" ? "active" : ""} onClick={() => switchTab("dedupe")}>
            去重审阅 ({(summary?.duplicate_groups ?? 0) + similarClusters.length})
          </button>
          <button className={tab === "plan" ? "active" : ""} onClick={() => switchTab("plan")}>
            Plan / 归档同步
          </button>
        </nav>

        <div className="core-pill">
          <span className={`dot ${coreOnline ? "ok" : "err"}`} />
          <span>{coreOnline ? "Go Core + MCP 就绪" : "Go Core 未启动"}</span>
        </div>
      </aside>

      <main className="content">
        <header className="topbar">
          <div>
            <h1>{summary?.family_name || "我的家庭"}</h1>
            <p className="muted">本地优先 · BYOS 多源聚合 · AI-Native MCP 协同控制台</p>
          </div>
          <button className="btn-secondary" onClick={() => void refreshAll()}>
            刷新台账
          </button>
        </header>

        {!coreOnline && (
          <div className="banner warn">
            未检测到本地 <code>homeroll-core</code> 服务（127.0.0.1:47891）。请先运行{" "}
            <code>make serve-core</code> 或通过 Tauri 启动。
          </div>
        )}
        {mcpBanner && <div className="banner info">🤖 {mcpBanner}</div>}
        {statusMsg && <div className="banner info">{statusMsg}</div>}

        {tab === "overview" && (
          <>
            <section className="kpi-grid">
              <div className="card kpi">
                <div className="kpi-label">家庭成员 / 数据源</div>
                <div className="kpi-val">
                  {summary?.members_count ?? 1} / {summary?.sources_count ?? 0}
                </div>
              </div>
              <div className="card kpi">
                <div className="kpi-label">去重后逻辑资产</div>
                <div className="kpi-val">{summary?.assets_count ?? 0}</div>
              </div>
              <div className="card kpi">
                <div className="kpi-label">跨源物理副本</div>
                <div className="kpi-val">{summary?.replicas_count ?? 0}</div>
              </div>
              <div className="card kpi">
                <div className="kpi-label">重复簇 / 可省空间</div>
                <div className="kpi-val">
                  {summary?.duplicate_groups ?? 0} / {formatBytes(summary?.reclaimable_bytes ?? 0)}
                </div>
              </div>
            </section>

            <section className="card">
              <div className="topbar">
                <h2>只读扫描本地目录 / 一刻导出 / Google Takeout / Apple Photos</h2>
                <button
                  className="btn-secondary"
                  type="button"
                  onClick={() => void handleApplePhotosScan()}
                  disabled={busy || !coreOnline}
                >
                  扫描 Mac 苹果相册 (PhotoKit)
                </button>
              </div>
              <form className="scan-form" onSubmit={handleScan}>
                <input
                  value={scanName}
                  onChange={(e) => setScanName(e.target.value)}
                  placeholder="数据源名称（如：妈妈的一刻导出）"
                />
                <select value={scanKind} onChange={(e) => setScanKind(e.target.value)}>
                  <option value="local">本地目录 / 外接盘</option>
                  <option value="yike-import">一刻相册导出包</option>
                  <option value="google-takeout">Google Photos Takeout 导出包</option>
                </select>
                <input
                  className="grow"
                  value={scanPath}
                  onChange={(e) => setScanPath(e.target.value)}
                  placeholder="/Volumes/1TB/媒体库"
                />
                <button className="btn-primary" type="submit" disabled={busy || !coreOnline}>
                  {busy ? "扫描中..." : "只读扫描"}
                </button>
              </form>
            </section>

            <section className="card">
              <h2>只读扫描阿里云 OSS / 腾讯云 COS / S3 兼容桶</h2>
              <form className="scan-form" onSubmit={handleScanS3}>
                <input
                  className="grow"
                  value={s3Endpoint}
                  onChange={(e) => setS3Endpoint(e.target.value)}
                  placeholder="https://oss-cn-hangzhou.aliyuncs.com"
                />
                <input
                  value={s3Region}
                  onChange={(e) => setS3Region(e.target.value)}
                  placeholder="Region (oss-cn-hangzhou)"
                />
                <input
                  value={s3Bucket}
                  onChange={(e) => setS3Bucket(e.target.value)}
                  placeholder="Bucket 名称"
                />
                <input
                  value={s3Prefix}
                  onChange={(e) => setS3Prefix(e.target.value)}
                  placeholder="可选前缀（如 photos/）"
                />
                <input
                  value={s3AK}
                  onChange={(e) => setS3AK(e.target.value)}
                  placeholder="AccessKey ID"
                />
                <input
                  type="password"
                  value={s3SK}
                  onChange={(e) => setS3SK(e.target.value)}
                  placeholder="SecretAccessKey"
                />
                <button className="btn-primary" type="submit" disabled={busy || !coreOnline}>
                  {busy ? "扫描中..." : "只读扫描桶"}
                </button>
              </form>
            </section>

            <section className="card">
              <h2>家庭成员 & BYOS 跨端台账同步（Mac / Windows 零服务器协同）</h2>
              <div className="tags" style={{ marginBottom: 10 }}>
                {(summary?.members ?? []).map((m) => (
                  <span className="badge ready" key={m.id}>
                    {m.name} ({m.role})
                  </span>
                ))}
              </div>
              <form className="scan-form" onSubmit={handleAddMember} style={{ marginBottom: 10 }}>
                <input
                  value={newMemberName}
                  onChange={(e) => setNewMemberName(e.target.value)}
                  placeholder="新成员名称（如：妈妈 / 爷爷）"
                />
                <select value={newMemberRole} onChange={(e) => setNewMemberRole(e.target.value)}>
                  <option value="member">家庭成员</option>
                  <option value="owner">管理员</option>
                  <option value="viewer">只读查看</option>
                </select>
                <button className="btn-secondary" type="submit" disabled={busy || !coreOnline}>
                  添加成员
                </button>
              </form>
              <div className="scan-form">
                <input
                  className="grow"
                  value={snapshotPath}
                  onChange={(e) => setSnapshotPath(e.target.value)}
                  placeholder="BYOS 快照文件路径（可放在 OSS/iCloud/共享盘）"
                />
                <button
                  className="btn-secondary"
                  type="button"
                  onClick={() => void handleSnapshot("export")}
                  disabled={busy || !coreOnline}
                >
                  导出本机快照
                </button>
                <button
                  className="btn-primary"
                  type="button"
                  onClick={() => void handleSnapshot("import")}
                  disabled={busy || !coreOnline}
                >
                  合并他机快照
                </button>
              </div>
            </section>

            <section className="card">
              <h2>多源连接器架构（5 大首批源）</h2>
              <div className="connector-grid">
                {connectors.map((c) => (
                  <div className="connector-item" key={c.kind}>
                    <div className="connector-head">
                      <strong>{c.display_name}</strong>
                      <span className={`badge ${c.status}`}>{c.status}</span>
                    </div>
                    <p className="muted small">{c.description}</p>
                    <div className="tags">
                      {c.platforms.map((p) => (
                        <span className="tag" key={p}>
                          {p}
                        </span>
                      ))}
                    </div>
                  </div>
                ))}
              </div>
            </section>
          </>
        )}

        {tab === "timeline" && (
          <section className="card">
            <h2>统一逻辑资产（按拍摄时间排序）</h2>
            {assets.length === 0 ? (
              <p className="muted">尚无索引资产，请先在「家庭总览」中只读扫描任意照片目录。</p>
            ) : (
              <table className="table">
                <thead>
                  <tr>
                    <th>类型</th>
                    <th>拍摄时间</th>
                    <th>日期来源</th>
                    <th>分类</th>
                    <th>SHA-256（前 12 位）</th>
                  </tr>
                </thead>
                <tbody>
                  {assets.map((a) => (
                    <tr key={a.id}>
                      <td>{a.media_type}</td>
                      <td>{a.capture_time ? a.capture_time.slice(0, 10) : "未知"}</td>
                      <td>
                        {a.date_source} {a.date_reliable ? "✓" : "⚠"}
                      </td>
                      <td>{a.category}</td>
                      <td>
                        <code>{a.primary_sha256.slice(0, 12)}</code>
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            )}
          </section>
        )}

        {tab === "dedupe" && (
          <>
            <section className="card">
              <h2>精确重复簇（SHA-256 完全一致 · {clusters.length} 组）</h2>
              {clusters.length === 0 ? (
                <p className="muted">暂未发现字节完全一致的跨源重复照片。</p>
              ) : (
                clusters.map((c) => (
                  <div className="cluster" key={c.asset_id}>
                    <div className="cluster-head">
                      <span>
                        SHA-256 <code>{c.sha256.slice(0, 12)}</code> · {c.replica_count} 份副本
                      </span>
                      <span>可节省 {formatBytes(c.reclaimable_bytes)}</span>
                    </div>
                    {c.replicas.map((r) => {
                      const isMaster = r.id === c.canonical_replica_id;
                      return (
                        <div className={`replica-row ${isMaster ? "master" : ""}`} key={r.id}>
                          <span className={`badge ${isMaster ? "ready" : "planned"}`}>
                            {isMaster ? "主原件（保留）" : "冗余副本"}
                          </span>
                          <span className="mono">{r.uri}</span>
                          <span>
                            {formatBytes(r.size_bytes)} · 评分 {r.quality_score}
                          </span>
                        </div>
                      );
                    })}
                  </div>
                ))
              )}
            </section>

            <section className="card">
              <h2>视觉相似簇（dHash 跨画质匹配：原图 vs 压缩版 · {similarClusters.length} 组）</h2>
              {similarClusters.length === 0 ? (
                <p className="muted">暂未发现跨画质视觉相似照片（支持 JPEG/PNG/GIF 压缩图对比）。</p>
              ) : (
                similarClusters.map((sc) => (
                  <div className="cluster" key={sc.cluster_id}>
                    <div className="cluster-head">
                      <span>
                        视觉簇 <code>{sc.cluster_id}</code> · {sc.members.length} 张相似图 · 最大汉明距离{" "}
                        <strong>{sc.max_distance}</strong>
                      </span>
                      <span>预计可省 {formatBytes(sc.reclaimable_bytes)}</span>
                    </div>
                    {sc.members.map((m) => (
                      <div
                        className={`replica-row ${m.is_recommended_master ? "master" : ""}`}
                        key={m.replica.id}
                      >
                        <span className={`badge ${m.is_recommended_master ? "ready" : "planned"}`}>
                          {m.is_recommended_master ? "推荐保留原图" : `相似距离 ${m.hamming_distance}`}
                        </span>
                        <span className="mono">{m.replica.uri}</span>
                        <span>
                          {m.replica.width && m.replica.height
                            ? `${m.replica.width}×${m.replica.height} · `
                            : ""}
                          {formatBytes(m.replica.size_bytes)} · 评分 {m.replica.quality_score}
                        </span>
                      </div>
                    ))}
                  </div>
                ))
              )}
            </section>
          </>
        )}

        {tab === "plan" && (
          <section className="card">
            <h2>Plan → Review → Apply 安全归档</h2>
            <div className="scan-form">
              <select value={targetKind} onChange={(e) => setTargetKind(e.target.value)}>
                <option value="google-photos">Google Photos（官方 appendonly 归档）</option>
                <option value="local">本地 / 外接硬盘冷备目录</option>
                <option value="s3-oss">阿里云 OSS / S3 冷备桶</option>
              </select>
              <input
                className="grow"
                value={targetLoc}
                onChange={(e) => setTargetLoc(e.target.value)}
              />
              <button
                className="btn-primary"
                onClick={() => void handlePreviewPlan()}
                disabled={busy || !coreOnline}
              >
                生成 Dry-Run 计划
              </button>
            </div>

            {plan && (
              <div className="plan-box">
                <div className="topbar">
                  <p>
                    计划 <code>{plan.id}</code> · 归档主原件 <strong>{plan.copy_count}</strong> ·
                    跳过重复 <strong>{plan.skip_count}</strong> · 隔离杂图/截图{" "}
                    <strong>{plan.quarantine_count}</strong> · 预计传输{" "}
                    <strong>{formatBytes(plan.total_copy_bytes)}</strong>
                  </p>
                  {(plan.target_kind === "local" || plan.target_kind === "google-photos") && (
                    <button
                      className="btn-primary"
                      onClick={() => void handleApplyPlan()}
                      disabled={busy || !coreOnline}
                    >
                      确认执行幂等归档（不删源文件）
                    </button>
                  )}
                </div>
                {applyRes && (
                  <div className="banner info">
                    ✅ 已执行计划 <code>{applyRes.plan_id}</code> →{" "}
                    <code>{applyRes.target_location}</code>：新写入 {applyRes.copied_count}、隔离{" "}
                    {applyRes.quarantined_count}、已存在跳过 {applyRes.skipped_existing}、写入{" "}
                    {formatBytes(applyRes.bytes_written)}
                  </div>
                )}
                <table className="table">
                  <thead>
                    <tr>
                      <th>动作</th>
                      <th>源文件</th>
                      <th>目标路径</th>
                      <th>原因</th>
                    </tr>
                  </thead>
                  <tbody>
                    {plan.items.slice(0, 50).map((it, i) => (
                      <tr key={`${it.replica_id}-${i}`}>
                        <td>{it.action}</td>
                        <td className="mono">{it.source_uri}</td>
                        <td className="mono">{it.target_rel_path || "—"}</td>
                        <td>{it.reason}</td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            )}
          </section>
        )}
      </main>
    </div>
  );
}
