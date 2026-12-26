import React, { useEffect, useState } from "react";
import {
  api,
  Asset,
  ConnectorSpec,
  DedupeCluster,
  LedgerSummary,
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
  const [plan, setPlan] = useState<SyncPlan | null>(null);
  const [statusMsg, setStatusMsg] = useState<string>("");
  const [mcpBanner, setMcpBanner] = useState<string>("");

  const [scanName, setScanName] = useState("外接硬盘归档");
  const [scanKind, setScanKind] = useState("local");
  const [scanPath, setScanPath] = useState("");
  const [busy, setBusy] = useState(false);

  const [targetKind, setTargetKind] = useState("google-photos");
  const [targetLoc, setTargetLoc] = useState("GooglePhotos/FamilyArchive");

  async function refreshAll() {
    try {
      await api.health();
      setCoreOnline(true);
      const [sum, conn, assetRes, dupRes] = await Promise.all([
        api.summary(),
        api.connectors(),
        api.assets(120),
        api.duplicates(),
      ]);
      setSummary(sum);
      setConnectors(conn.connectors);
      setAssets(assetRes.assets ?? []);
      setClusters(dupRes.clusters ?? []);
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
    void refreshAll();
    const es = new EventSource(api.eventsURL());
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
    for (const evName of ["scan_completed", "plan_generated", "asset_categorized"]) {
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
    return () => es.close();
  }, []);

  async function handleScan(e: React.FormEvent) {
    e.preventDefault();
    if (!scanPath.trim()) return;
    setBusy(true);
    setStatusMsg("");
    try {
      const res = await api.scanLocal({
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

  async function handlePreviewPlan() {
    setBusy(true);
    setStatusMsg("");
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
            去重审阅 ({summary?.duplicate_groups ?? 0})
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
                <div className="kpi-label">已接入数据源</div>
                <div className="kpi-val">{summary?.sources_count ?? 0}</div>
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
              <h2>只读扫描本地目录 / 一刻导出包</h2>
              <form className="scan-form" onSubmit={handleScan}>
                <input
                  value={scanName}
                  onChange={(e) => setScanName(e.target.value)}
                  placeholder="数据源名称（如：妈妈的一刻导出）"
                />
                <select value={scanKind} onChange={(e) => setScanKind(e.target.value)}>
                  <option value="local">本地目录 / 外接盘</option>
                  <option value="yike-import">一刻相册导出包</option>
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
          <section className="card">
            <h2>跨源重复簇审阅（自动择优保留主原件）</h2>
            {clusters.length === 0 ? (
              <p className="muted">暂未发现跨源重复照片。</p>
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
                <p>
                  计划 <code>{plan.id}</code> · 归档主原件 <strong>{plan.copy_count}</strong> ·
                  跳过重复 <strong>{plan.skip_count}</strong> · 隔离杂图/截图{" "}
                  <strong>{plan.quarantine_count}</strong> · 预计传输{" "}
                  <strong>{formatBytes(plan.total_copy_bytes)}</strong>
                </p>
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
