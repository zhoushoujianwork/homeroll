# RollMori 独立发布与 macOS 签名公证指南

本指南用于把 RollMori 从本地研发版推进为**独立公开发布的桌面应用**（Apple 签名公证 + 跨平台 GitHub Releases + 自建 Homebrew Tap + 应用内签名更新）。

---

## 本地验证与正式发布

默认在 `dev` 集成和本地验收。“最新版”“安装试试”“看效果”都按开发版处理。展示或交付时写明 Dev、版本、Build 和短提交号。同一版本可以有多次开发构建，提交号用于区分它们。不要为预览递增版本或构建号。

每个克隆运行一次 `make install-release-hooks`。它把独立的提交和推送检查装入本仓库共用的 Git 钩子目录，适用于关联工作树。遇到已有不同钩子或自定义路径时会停止，请先检查并保留原有逻辑。其他克隆需要分别安装。钩子用于防止误操作，远端分支和标签权限仍由仓库维护者管理。

- [version.json](../version.json) 是唯一版本来源。`version` 使用无前导零的 `X.Y.Z`，`build` 为递增正整数，`min_macos` 使用 `X.Y` 或 `X.Y.Z`，`release_notes` 记录用户可见变化。只在明确指定发布版本后修改版本号和 Build，用 `make sync-version` 同步，再执行 `make check-version check-release-policy`。
- 本地交付前先同步 `origin/dev`。仅当用户要求安装时运行 `make install-dev-app`。它在构建前和替换应用前分别检查当前分支、工作区和远端提交，无法核对时停止。离线本地检查仍可运行 `make check-version`。
- 仅当用户明确要求发布具体版本时，才可在对应的版本提交、主分支推送和标签推送命令前单次设置 `ROLLMORI_RELEASE_VERSION=X.Y.Z`。必须用本次指定的数字替换占位符。禁止设置为全局默认值或从文件自动填入。
- 在 `dev` 验证并推送后，将干净的 `main` 快进到同一提交并推送。从已推送的干净 `main` 构建，随后单独创建并推送匹配的附注标签 `vX.Y.Z`。工作流只接受新建的版本标签，签名前和发布前均校验标签、版本文件和远端 `main`。仅推送 `main` 不会触发这份[发布工作流](../.github/workflows/release.yml)。
- 失败时保留标签，修复凭据后可在同一提交重跑失败任务。代码需要修改时重新走开发和版本审批流程。发布后校验下载地址、安装包和更新归档的大小、校验和及签名，再报告已发布。

## 一、macOS Developer ID 签名与 Apple 公证（一次性配置）

本次桌面安装包面向 Apple Silicon 和 macOS 13 及以上系统。分发前用 tauri.release-macos.conf.json 将同一提交构建的 Core、Apple Photos 和 Vision 助手放入应用。安装后无需另装命令行组件。Windows 安装包待单独验收。

Tauri 在 macOS 构建时读取以下签名与公证配置。导出的证书和私钥放在仓库外，Base64 编码不提供加密保护。禁止上传到工单、日志或公开构建产物。

1. **申请证书**：在 [Apple Developer Portal](https://developer.apple.com/account/resources/certificates/list) 创建一张 **`Developer ID Application`** 证书，双击导入本机「钥匙串访问」。
2. **导出 `.p12` 并转 Base64**：
   - 在钥匙串中选中该证书连同私钥右键导出为 `rollmori-dev-id.p12`（设置导出密码）。
   - 执行 `base64 -i rollmori-dev-id.p12 | pbcopy` 复制 Base64 内容。
3. **生成公证专用密码**：登录 [account.apple.com](https://account.apple.com/) → 登录与安全性 → App 专用密码，创建一条专用于 `notarytool` 的密码。
4. **在 GitHub 仓库 `Settings → Secrets and variables → Actions` 配置以下 6 个密钥**：

| Secret 名称 | 说明 |
| --- | --- |
| `APPLE_CERTIFICATE` | `rollmori-dev-id.p12` 的 Base64 字符串 |
| `APPLE_CERTIFICATE_PASSWORD` | 导出 `.p12` 时设置的密码 |
| `APPLE_SIGNING_IDENTITY` | 证书全名，例如 `Developer ID Application: Your Name (XXXXXXXXXX)` |
| `APPLE_ID` | Apple Developer 登录邮箱 |
| `APPLE_PASSWORD` | 第 3 步生成的 App 专用密码 |
| `APPLE_TEAM_ID` | 10 位团队 ID（例如 `XXXXXXXXXX`） |

工作流分别核对应用、三个内置组件和磁盘映像的 Developer ID 签名及团队。应用和 DMG 需要分别通过公证、装订和 Gatekeeper 检查。任一检查失败都会停止发布。

> 不能仅凭构建成功判断签名、公证或装订完成。发布前逐项核对签名身份、公证结果和对应产物的验证记录。未配置证书的构建不能作为已签名版本交付。

---

## 二、应用内更新 Ed25519 签名密钥

`release.yml` 已支持自动生成并签名 `latest.json`：
- 发布安装包后，工作流会验证更新归档的 URL、大小和 SHA-256。配置 GitHub Secret `HOMEROLL_UPDATE_SIGNING_KEY`（Ed25519 私钥）后才会签名并上传更新清单。缺少密钥时跳过清单发布。签名用于验证来源和完整性。桌面端默认检查 `https://github.com/zhoushoujianwork/rollmori/releases/latest/download/latest.json`。

---

## 三、自建 Homebrew Tap（`zhoushoujianwork/homebrew-rollmori`）

可选示例。先核对自己的组织名、下载地址、最低系统版本及校验和。新建公开仓库 `zhoushoujianwork/homebrew-rollmori`，添加 `Casks/rollmori.rb`（首个正式 Release 发布后替换 `<VERSION>` 与实际 `sha256`）：

```ruby
cask "rollmori" do
  version "<VERSION>"
  sha256 "<DMG_SHA256>"

  url "https://github.com/zhoushoujianwork/rollmori/releases/download/v#{version}/RollMori_#{version}_aarch64.dmg"
  name "RollMori"
  desc "Open-source local-first BYOS family photo hub"
  homepage "https://rollmori.app/"

  depends_on macos: ">= :ventura"

  app "RollMori.app"

  zap trash: [
    "~/Library/Application Support/com.homeroll.app",
    "~/Library/Caches/com.homeroll.app",
    "~/Library/Preferences/com.homeroll.app.plist",
  ]
end
```

以下命令仅适用于已自行创建并验证上述 Tap 和 Cask 的维护者。此示例不代表当前已有公开 Tap。
```bash
brew install --cask zhoushoujianwork/rollmori/rollmori
```
