import { useState, type ReactNode } from "react";
import type { ArchiveCloud } from "./api";
import { cloudKey } from "./archive";
import { tr } from "./i18n";
import "./sourceConnection.css";

export const providers = [
  {
    name: "OSS · 上海",
    region: "oss-cn-shanghai",
    endpoint: "https://oss-cn-shanghai.aliyuncs.com",
  },
  {
    name: "OSS · 杭州",
    region: "oss-cn-hangzhou",
    endpoint: "https://oss-cn-hangzhou.aliyuncs.com",
  },
  {
    name: "COS · 广州",
    region: "ap-guangzhou",
    endpoint: "https://cos.ap-guangzhou.myqcloud.com",
  },
];
export function SourceConnection({
  cloud,
  sources,
  change,
  ready,
  forget,
  native,
  remember,
  setRemember,
  ak,
  sk,
  setAK,
  setSK,
  vaultBar,
}: {
  cloud: ArchiveCloud;
  sources: ArchiveCloud[];
  change: (c: ArchiveCloud) => void;
  ready: boolean;
  forget: () => void;
  native: boolean;
  remember: boolean;
  setRemember: (v: boolean) => void;
  ak: string;
  sk: string;
  setAK: (v: string) => void;
  setSK: (v: string) => void;
  vaultBar?: ReactNode;
}) {
  const [removing, setRemoving] = useState("");
  const preset = providers.find(
    (p) =>
      p.endpoint === cloud.endpoint &&
      p.region === cloud.region &&
      !cloud.path_style,
  );
  const update = (patch: Partial<ArchiveCloud>) =>
    change({ ...cloud, ...patch });
  return (
    <div className="source-connect">
      {!!sources.length && (
        <div className="source-choices">
          {sources.map((c) => (
            <button
              key={cloudKey(c)}
              type="button"
              aria-pressed={cloudKey(c) === cloudKey(cloud)}
              onClick={() => change(c)}
            >
              <strong>
                {c.bucket}
                {c.prefix && "/" + c.prefix}
              </strong>
              <small>
                {c.region} · {c.endpoint.replace(/^https?:\/\//, "")}
              </small>
            </button>
          ))}
          <button
            type="button"
            onClick={() =>
              change({
                ...providers[0],
                prefix: "",
                bucket: "",
                path_style: false,
              })
            }
          >
            ＋ {tr("添加输入源")}
          </button>
        </div>
      )}
      {!sources.some((c) => cloudKey(c) === cloudKey(cloud)) && (
        <div className="source-choices">
          {providers.map((p) => (
            <button
              type="button"
              key={p.region}
              aria-pressed={preset === p}
              onClick={() =>
                update({
                  region: p.region,
                  endpoint: p.endpoint,
                  path_style: false,
                })
              }
            >
              {tr(p.name)}
            </button>
          ))}
          <button
            type="button"
            aria-pressed={!preset}
            onClick={() =>
              update({ region: "us-east-1", endpoint: "", path_style: true })
            }
          >
            {tr("自定义 S3")}
          </button>
        </div>
      )}
      <details key={preset ? "preset" : "custom"} open={!preset}>
        <summary>
          {tr("连接设置")} · {cloud.region}
        </summary>
        <label className="field">
          <span>Endpoint</span>
          <input
            className="apple-input"
            value={cloud.endpoint}
            onChange={(e) => update({ endpoint: e.target.value })}
          />
        </label>
        <div className="field-pair">
          <label className="field">
            <span>Region</span>
            <input
              className="apple-input"
              value={cloud.region}
              onChange={(e) => update({ region: e.target.value })}
            />
          </label>
          <label className="field">
            <span>{tr("前缀（可选）")}</span>
            <input
              className="apple-input"
              value={cloud.prefix}
              onChange={(e) => update({ prefix: e.target.value })}
            />
          </label>
        </div>
        <label className="archive-check">
          <input
            type="checkbox"
            checked={cloud.path_style}
            onChange={(e) => update({ path_style: e.target.checked })}
          />
          {tr("路径式寻址（MinIO）")}
        </label>
      </details>
      <label className="field">
        <span>Bucket</span>
        <input
          className="apple-input"
          required
          placeholder="family-photos"
          value={cloud.bucket}
          onChange={(e) => update({ bucket: e.target.value })}
        />
      </label>
      {ready && (
        <div className="source-ready">
          {removing === cloudKey(cloud) ? (
            <>
              <span>{tr("移除本机密钥？不会删除云端文件。")}</span>
              <button
                type="button"
                className="mini-btn"
                onClick={() => setRemoving("")}
              >
                {tr("取消")}
              </button>
              <button
                type="button"
                className="mini-btn"
                onClick={() => {
                  setRemoving("");
                  forget();
                }}
              >
                {tr("移除本机密钥")}
              </button>
            </>
          ) : (
            <>
              {tr("凭据已就绪")}
              <button
                type="button"
                className="mini-btn"
                onClick={() => setRemoving(cloudKey(cloud))}
              >
                {tr("移除本机密钥")}
              </button>
            </>
          )}
        </div>
      )}
      <div className="field-pair">
        <label className="field">
          <span>AccessKey ID</span>
          <input
            className="apple-input"
            type="password"
            autoComplete="off"
            placeholder={ready ? "••••••••" : ""}
            value={ak}
            onChange={(e) => setAK(e.target.value)}
          />
        </label>
        <label className="field">
          <span>AccessKey Secret</span>
          <input
            className="apple-input"
            type="password"
            autoComplete="off"
            placeholder={ready ? "••••••••" : ""}
            value={sk}
            onChange={(e) => setSK(e.target.value)}
          />
        </label>
      </div>
      {native && (!ready || ak || sk) && (
        <label className="archive-check">
          <input
            type="checkbox"
            checked={remember}
            onChange={(e) => setRemember(e.target.checked)}
          />
          {tr("扫描成功后保存到本机钥匙串，供归档复用")}
        </label>
      )}
      {vaultBar}
      <div className="sheet-note">
        {tr("扫描只读取对象清单。归档写入需另行预览和确认。")}
      </div>
    </div>
  );
}
