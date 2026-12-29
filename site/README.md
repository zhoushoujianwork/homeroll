# 影森 RollMori 官网维护与部署（Firebase Hosting 与 Cloudflare Pages）

双语静态官网源码位于 `site/`，执行构建后输出到已被 `.gitignore` 忽略的 `site/dist/`。

- **视频素材绝不进源项目仓库**：Web 压缩版 MP4 / VTT / 封面统一存放在本机 `~/Movies/RollMori-Media/tour-01/`，构建 `site/dist/` 时由 `--video-dir` 仅注入到部署目录（若在 CI 中无本地视频目录，官网自动优雅降级为静态界面展示）。
- **页面清单（共 11 页，中英双语全覆盖）**：
  - `/ios-support/`（iPhone、iPad 隐私政策和支持，来自移动端已确认的公开页面 `site/ios-support.html`）
  - `/` & `/zh/`（双语首页，含 6 个界面导览页签 + 点击放大灯箱 + 对比表 + 下载与 FAQ）
  - `/guides/byos-backup.html` & `/zh/guides/byos-backup.html`（本地盘 + 对象存储双备份实战指南）
  - `/guides/safe-dedupe.html` & `/zh/guides/safe-dedupe.html`（先唯一去重再 AI 审图指南）
  - `/changelog.html` & `/zh/changelog.html`（自动读取 `version.json`）
  - `/privacy.html` & `/zh/privacy.html`（零埋点隐私说明）

## 构建与本地预览

使用演示数据生成的双语截图放在 `site/assets/screens/`。可用 `python3 site/prep_media.py --screens <截图目录> --videos <视频母版目录>` 转换素材。省略相应参数时保留现有素材。构建时需要每种语言的 MP4、VTT 和 WebP 封面，缺少任一文件时仅显示截图。

```bash
# 默认自动读取 ~/Movies/RollMori-Media/tour-01 注入视频到 site/dist/
python3 -m pip install qrcode
python3 site/build.py --site-url https://rollmori.app

# 本地预览
python3 -m http.server 8787 -d site/dist
```

## 发布到 Firebase Hosting

中文主站为 https://rollmori.app/zh/ ，Firebase 默认入口 https://homeroll-app.web.app/zh/ 继续保留。在仓库根目录执行以下命令。构建地址控制规范网址、站点地图及二维码。

```bash
python3 site/build.py --site-url https://rollmori.app
(cd site && npx firebase-tools deploy --only hosting --project homeroll-app)
```

检查 `/testflight` 和 `/download` 返回 302，分别指向 RollMori Public Beta 与 GitHub Releases。苹果审核和名额状态以 TestFlight 为准。更新公测链接时同时修改 `build.py` 和 `firebase.json`。安装包发布后同步调整两种语言的下载说明。

## Cloudflare Pages 备用站

保留原站 https://homeroll-e9s.pages.dev/zh/ 和已发出的二维码。更新备用站时使用以下命令，不要覆盖手机端独立的 `ios-support` 分支。

```bash
python3 site/build.py --site-url https://rollmori.app
npx wrangler pages deploy site/dist --project-name homeroll --branch main
```
