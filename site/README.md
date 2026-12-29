# HomeRoll 官网维护与部署（Cloudflare Pages）

双语静态官网源码位于 `site/`，执行构建后输出到已被 `.gitignore` 忽略的 `site/dist/`。

- **视频素材绝不进源项目仓库**：Web 压缩版 MP4 / VTT / 封面统一存放在本机 `~/Movies/HomeRoll-Media/tour-01/`，构建 `site/dist/` 时由 `--video-dir` 仅注入到部署目录（若在 CI 中无本地视频目录，官网自动优雅降级为纯实机界面展示）。
- **页面清单（共 10 页，中英双语全覆盖）**：
  - `/` & `/zh/`（双语首页，含 6 页签实机框架展示 + 点击放大灯箱 + 对比表 + 下载与 FAQ）
  - `/guides/byos-backup.html` & `/zh/guides/byos-backup.html`（本地盘 + 对象存储双备份实战指南）
  - `/guides/safe-dedupe.html` & `/zh/guides/safe-dedupe.html`（先唯一去重再 AI 审图指南）
  - `/changelog.html` & `/zh/changelog.html`（自动读取 `version.json`）
  - `/privacy.html` & `/zh/privacy.html`（零埋点隐私说明）

## 构建与本地预览

```bash
# 默认自动读取 ~/Movies/HomeRoll-Media/tour-01 注入视频到 site/dist/
python3 site/build.py --site-url https://homeroll-e9s.pages.dev

# 本地预览
python3 -m http.server 8787 -d site/dist
```

## 一键部署到 Cloudflare Pages（免费）

```bash
# 首次或令牌过期时先登录
npx wrangler login

# 一键部署（自动获得免费 https://homeroll.pages.dev，也可在控制台免费绑定自定义子域）
npx wrangler pages deploy site/dist --project-name homeroll
```
