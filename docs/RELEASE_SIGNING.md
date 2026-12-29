# HomeRoll 独立发布与 macOS 签名公证指南

本指南用于把 HomeRoll 从本地研发版推进为**独立公开发布的桌面应用**（Apple 签名公证 + 跨平台 GitHub Releases + 自建 Homebrew Tap + 应用内加密更新）。

---

## 一、macOS Developer ID 签名与 Apple 公证（一次性配置）

由于 Tauri 2 在 `pnpm tauri build` 阶段原生读取标准 Apple 签名与公证环境变量，只需完成以下 4 步并填入 GitHub Repository Secrets，以后每次合入 `main` 发版都会自动签名、公证、装订（staple）并生成可信 DMG：

1. **申请证书**：在 [Apple Developer Portal](https://developer.apple.com/account/resources/certificates/list) 创建一张 **`Developer ID Application`** 证书，双击导入本机「钥匙串访问」。
2. **导出 `.p12` 并转 Base64**：
   - 在钥匙串中选中该证书连同私钥右键导出为 `homeroll-dev-id.p12`（设置导出密码）。
   - 执行 `base64 -i homeroll-dev-id.p12 | pbcopy` 复制 Base64 内容。
3. **生成公证专用密码**：登录 [account.apple.com](https://account.apple.com/) → 登录与安全性 → App 专用密码，创建一条专用于 `notarytool` 的密码。
4. **在 GitHub 仓库 `Settings → Secrets and variables → Actions` 配置以下 6 个密钥**：

| Secret 名称 | 说明 |
| --- | --- |
| `APPLE_CERTIFICATE` | `homeroll-dev-id.p12` 的 Base64 字符串 |
| `APPLE_CERTIFICATE_PASSWORD` | 导出 `.p12` 时设置的密码 |
| `APPLE_SIGNING_IDENTITY` | 证书全名，例如 `Developer ID Application: Your Name (895A6BPW8H)` |
| `APPLE_ID` | Apple Developer 登录邮箱 |
| `APPLE_PASSWORD` | 第 3 步生成的 App 专用密码 |
| `APPLE_TEAM_ID` | 10 位团队 ID（例如 `895A6BPW8H`） |

> 注：未配置上述 Secret 前，`release.yml` 仍可正常构建未签名安装包；配置齐全后，macOS 构建步骤会自动启用签名与公证，无需修改工作流逻辑。

---

## 二、应用内更新 Ed25519 签名密钥

`release.yml` 已支持自动生成并签名 `latest.json`：
- 配置 GitHub Secret `HOMEROLL_UPDATE_SIGNING_KEY`（Ed25519 私钥）即可在发版时自动签发加密更新清单，桌面端默认检查 `https://github.com/zhoushoujianwork/homeroll/releases/latest/download/latest.json`。

---

## 三、自建 Homebrew Tap（`zhoushoujianwork/homebrew-homeroll`）

新建公开仓库 `zhoushoujianwork/homebrew-homeroll`，添加 `Casks/homeroll.rb`（首个正式 Release 发布后替换 `<VERSION>` 与实际 `sha256`）：

```ruby
cask "homeroll" do
  version "<VERSION>"
  sha256 "<DMG_SHA256>"

  url "https://github.com/zhoushoujianwork/homeroll/releases/download/v#{version}/HomeRoll_#{version}_aarch64.dmg"
  name "HomeRoll"
  desc "Open-source local-first BYOS family photo hub"
  homepage "https://homeroll-e9s.pages.dev/"

  depends_on macos: ">= :ventura"

  app "HomeRoll.app"

  zap trash: [
    "~/Library/Application Support/com.homeroll.app",
    "~/Library/Caches/com.homeroll.app",
    "~/Library/Preferences/com.homeroll.app.plist",
  ]
end
```

用户即可一行安装：
```bash
brew install --cask zhoushoujianwork/homeroll/homeroll
```
