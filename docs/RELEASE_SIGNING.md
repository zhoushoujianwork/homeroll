# RollMori 独立发布与 macOS 签名公证指南

本指南用于把 RollMori 从本地研发版推进为**独立公开发布的桌面应用**（Apple 签名公证 + 跨平台 GitHub Releases + 自建 Homebrew Tap + 应用内签名更新）。

---

## 一、macOS Developer ID 签名与 Apple 公证（一次性配置）

仅维护者在明确发布时使用。普通开发和文档贡献无需证书。先核对[发布工作流](../.github/workflows/release.yml)、已推送的 `main` 提交和 [version.json](../version.json)。工作流由推送到 `main` 或手动触发，已有同版本 Release 时跳过发布。手动触发仅允许使用 main。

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
