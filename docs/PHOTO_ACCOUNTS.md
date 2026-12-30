# 一刻相册和 Google 相册

在桌面端打开「输入源 → 接入配置」。两个入口都只导入用户选中的内容。重新扫描下载目录不会主动读取云端新增的照片。

## 一刻相册

在 Mac 上点击「登录一刻相册并选图」，在一刻官网扫码登录，选中照片或视频并下载。首次下载需要确认保存位置。RollMori 会为这一次下载创建单独的目录。看到已保存数量后点击「完成并返回」，检查目录和失败数量，点击「确认入库（只读扫描）」。登录本身不会导入照片。MCP 的 `homeroll_get_ui_state` 可通过 `yike_picker` 查看窗口是否打开、已保存、下载中和失败数量，无法判断网站是否已登录。暂不支持网站生成的 ZIP 文件。

默认使用临时窗口。macOS 14 及以上可勾选「在此 Mac 上记住一刻登录」。登录资料由 WebKit 保存在 RollMori 专用的网站数据存储中，开发版与正式版相互独立。网站会话可能过期，勾选状态只表示保存偏好。

- 取消勾选后打开的是一次临时会话，原先的资料仍保留。
- 需要切换账号时，关闭一刻窗口，点击「清除登录资料…」并确认。该操作只清除本机当前版本的一刻网站数据，不删除照片，也不影响系统浏览器。

## Google 相册

已配置的版本直接点击「连接 Google 账号」。授权在系统浏览器完成，输入源默认只请求 Picker 选图和账号身份权限。完成选图后返回 RollMori，确认数量和下载目录再导入。Google 可能转码视频或移除部分位置信息。开启归档上传需要另行授权。

没有预配置时，可通过「配置 Google 登录」导入 Google Cloud 下载的桌面客户端 JSON。已有个人配置优先。要改用应用默认配置，请先断开账号，再在高级选项中选择恢复默认并确认。仅在当前构建提供默认配置时显示该选项。断开会清除本机令牌，已下载的照片不变。

### 为桌面应用提供默认配置

1. 为应用建立独立的 Google Cloud 项目，启用 [Google Photos Picker API](https://developers.google.com/photos/overview/configure-your-app)，设置 OAuth 同意屏幕和测试用户。公开使用前按 Google 要求完成应用验证。
2. 创建「桌面应用」OAuth 客户端，下载包含 `installed` 对象的 JSON，放在仓库外。禁止使用 Web 客户端、服务账号或个人令牌。
3. 仅在本机调试时，将 `ROLLMORI_GOOGLE_DESKTOP_CLIENT_FILE` 设为该文件的绝对路径，再启动 Core。修改后需重新启动 Core。此设置不改变构建产物。
4. 如果明确要分发这个桌面客户端，可用 `ROLLMORI_BUNDLE_GOOGLE_DESKTOP_FILE=/absolute/path/client.json make build-core`。GitHub 发布流水线从可选的 Actions Secret `ROLLMORI_GOOGLE_DESKTOP_JSON` 读取 JSON 正文。没有配置时保持用户自行导入的流程。

桌面 OAuth 客户端属于公开客户端。构建时只有 `installed.client_id` 和 `installed.client_secret` 进入程序，任何拿到二进制的人都有可能提取这两个值。请只使用允许随桌面应用分发的专用客户端。用户授权采用 PKCE，令牌按客户端区分。打包过程不会将配置写入 Git、命令行参数或公开 Go 包的源代码。

### 验证

运行 `python3 -B tests/test_google_client_build.py` 检查合成配置的打包、非法格式拒绝和无配置构建。运行 `make test-yike-picker` 检查下载策略。macOS 14 及以上可用 `ROLLMORI_TEST_YIKE_WEBKIT=1 make test-yike-picker` 额外验证随机隔离的 WebKit 存储创建与清除。真实授权、选图和会话续期需要相应的测试账号。
