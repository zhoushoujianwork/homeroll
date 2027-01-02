# 照片打印与设备插件

桌面用户可在「照片打印」中搜索已联网的打印机，选一张图库照片并提交一份。首个实验性插件支持 Canon SELPHY CP1500。社区开发者可通过 Go 包贡献其他打印机。打印插件独立于只读照片来源，不需要数据库迁移。

## 首次连接与打印

1. 在 CP1500 上进入「Wi-Fi 设置 → 连接设置 → 其他 → 通过无线路由器」，按提示让打印机与电脑接入同一局域网。参考[佳能的计算机打印说明](https://cam.start.canon/zh/P001/manual/html/UG-04_Print_PC_0010.html)。请只在可信网络中使用。
2. 在桌面端打开「照片打印」，发起搜索。插件用系统的 `ippfind` 发现 Bonjour 服务，再用 `ipptool` 查询 IPP 属性。搜索不发送照片，不改系统默认打印机。缺少工具时需安装 CUPS 的 IPP 工具。访客网络隔离、组播限制或未允许本地网络访问可能导致找不到设备。
3. 核对目标和已装入的相纸，选取有本地原件的 JPEG（最大 64 MiB、6400 万像素）。云端占位、视频和 HEIC 暂不支持。确认前可以放弃。同名文件请核对缩略图、尺寸、大小和编号。
4. 创作打印发送已排版的 JPEG，原件直印发送原始 JPEG（可能含位置等 EXIF 信息）。普通 IPP 可能以明文传输。打印会消耗相纸和色带。返回任务号说明设备已接单，出纸情况请查看打印机。响应丢失时先检查设备，避免重复打印。提交后无法从 RollMori 撤销。

## 确认打印结果

搜索后可回读设备是否接单、队列和相纸。未报告相纸时请在机器上确认。提交取得任务号后可跟踪任务状态。关闭预览不会撤销已确认的传输。

CP1500 每次发送一份 JPEG，使用完整适配（`print-scaling=fit`）保留成片边缘，可能留白。创作模式中的铺满和裁切在生成成片时已完成。IPPS 提交使用 30 秒通信超时，实际打印可能更久。若没有收到编号，插件只读查询活动和已结束的任务，逐一核对候选编号和本次生成的随机任务名。无法核实时提示检查设备，不重发照片。

以任务状态为准。即使计数为 1 或队列为空，也可能没有出纸。取消原因 `job-canceled-by-user` 是设备返回的代码，无法据此确定谁取消了任务。若任务过期、连接中断或状态未知，请先检查打印机提示、纸盒和色带，再手动刷新。应用不会自动重印。

Core 仅在内存保留最近一笔任务及已读到的最终结果。新提交开始传输或 Core 重启后清除。最终结果中的设备信息是当时的快照，查询当前设备请使用设备 ID。

## 让四周的文字一起印出来

默认「创作打印」可离线选择相纸并生成纸面预览。CP1500 支持 100 × 148、89 × 119 和 54 × 86 mm，按 300 dpi 排版，依照片方向选择横竖。最终预览会合并文字、边框和调色。确认后发送这份成片，保留图库原件。

- 精修版已经带字时，用「完整适配」和空白标题。建议留 3–5 mm 白边，防止无边距打印裁掉靠边的字。居中铺满会裁去部分画面。若选的是无字原片，软件无法自动找回摄影师的图层。Apple 照片中的编辑版需先导出为 JPEG 并加入图库。
- 给无字原片加字时，选择「海报」并修改右上标题、两行副标题、底部大字和署名。也可以选择生日模板，填写日期。切换模板会替换文案。文字在边框内另留 4 mm 安全距离。本机缺少所需字体时请换字或安装支持的字体。
- 点「生成纸面预览」并与原图对比，检查字号与边缘。连接设备后再核验照片和相纸，确认前检查最终效果图。实际走纸和裁切会有误差。选择「原件直印」会跳过排版、调色和 ICC 转换，直接使用打印机的处理方式。

## 偏暖偏红时怎么调

先试「减暖减红」，色温 −8、红色 −6，亮度、对比度、饱和度归零。先预览，再根据同一光源下的实物微调。此预设未经测色仪校准。选定设备和相纸后可手动保存、恢复调色。桌面端仅在本机保存颜色参数和 ICC 标识，按物理设备及相纸区分，不保存照片和文案。调色归零后可重新保存。

默认按 sRGB 处理无 ICC 的照片。macOS 通过 ColorSync 转换嵌入配置的原件。其他平台遇到带 ICC 的原片时，创作模式需事先转换为无嵌入配置的 sRGB JPEG。输出配置可选 macOS 的 `~/Library/ColorSync/Profiles` 或 `/Library/ColorSync/Profiles` 目录下的 RGB 打印机 ICC/ICM 文件，仅扫描目录第一层。安装后重新进入创作模式。

只选与设备和耗材匹配的配置。选择 ICC 后会转换为设备 RGB，预览再将成片转换回 sRGB，模拟可显示的颜色。打印机可能再次自动校色，出现二次校色时改回默认 sRGB。屏幕不能准确预测纸白、环境光或打印机内部处理。没有随应用提供厂商配置。

## 贡献设备与 `photoprint/v1` 插件格式

采用随应用编译的 Go 插件。社区通过面向 `dev` 的 PR 提交驱动和测试，维护者审查后随 Core 分发。没有运行时加载第三方二进制或从网络安装插件的入口。桌面端完全按统一的 **`photoprint/v1`** 插件格式动态渲染兼容打印机目录、能力徽章、纸张列表、连接指引和已发现设备卡片，未来无论接入多少品牌和型号都无需手写前端专用分支。

### 插件接口与清单约定（`photoprint/v1`）

- 在 [photoprint](../core/pkg/photoprint/) 下新建独立包，参考 [SELPHY 实现](../core/pkg/photoprint/selphy/)。实现 `photoprint.DescribedPlugin`（包含 `photoprint.Plugin` 与 `Spec() photoprint.Spec`），并在 [printRoutes](../core/internal/server/printing.go) 的插件列表注册构造器。
- `Spec()` 必须通过 `photoprint.ValidateSpec` 校验（定义见 [spec.go](../core/pkg/photoprint/spec.go)）：
  - **标识与元数据**：`schema_version` 固定为 `"photoprint/v1"`；`id` 为全局唯一 kebab-case（`^[a-z0-9][a-z0-9-]{1,62}$`）且与 `ID()` 一致；声明 `name`、`vendor`、`models`、`version`、`status`（`ready` | `experimental` | `community`）、`transport`（`ipp-bonjour` | `usb` | `spooler` | `bluetooth` | `other`）、`platforms`（`macos`/`linux`/`windows` 子集）及可选的本机依赖 `requirements` 与 `https://` 文档链接 `doc_url`。
  - **双语展示文案**：`summary` 与 `setup_hint` 使用 `{zh, en}` 双语对象。桌面端直接按当前界面语言展示连接指引，不在前端硬编码任何单一机型说明。
  - **能力矩阵（`capabilities`）**：声明 `creative_print`、`direct_print`、`status_readback`、`color_profiles`、`borderless`。桌面端自动按能力开关对应模式、ICC 选项、无边距范围与设备自检面板；服务端在 `preview` 阶段同样校验 `creative_print` / `direct_print`。
  - **输入限制（`limits`）**：声明 `formats`（如 `["image/jpeg"]`）、`max_bytes` 和 `max_pixels`。
  - **相纸规格（`media`）**：声明 `MediaSpec` 数组（`id`、双语 `name`、`width_mm` ∈ `[25, 320]`、`height_mm` ∈ `[25, 460]`、`dpi` ∈ `[72, 600]`、可选 `default`）。离线预览和实时排版会自动读取插件声明的毫米尺寸与 DPI，无需修改 `printstudio` 核心代码。
- `Discover(ctx)` 只做只读探测，返回已核验的 `Device`（可附带脱敏的 `transport` 与 `address_hint` 显示标签）和可选介质。设备 ID 必须绑定插件、物理设备和地址。可选的 `calibration_id` 用于按设备保存颜色，不能用于提交授权。限制探测范围和时间，响应取消。不得接受前端传入的文件路径、任意打印地址或命令。
- `Print(ctx, device, media, jpeg)` 重新核验设备身份和介质，提交一次并返回任务号。不得回退到默认队列、自动重试或记录照片内容。错误信息不得包含凭据、本机路径或原始设备响应。
- 在仓库根目录运行 `(cd core && go test -race ./pkg/photoprint/... ./internal/printstudio/... ./internal/server)`。用合成图像和模拟设备测试 `photoprint.ValidateSpec`、取消、设备替换、介质失效、拒绝和重复提交。PR 注明平台依赖、传输协议和实机验收范围，避免附上私人照片或网络信息。

### 桌面端统一展示约定

- 打开「照片打印」时，桌面端并发请求只读清单 `POST /api/printing/plugins`（不触发网络探测，不占用打印锁）。
- 插件列表按统一卡片样式展示品牌、名称、状态、传输方式、型号、能力徽章、纸张与连接步骤；当已注册插件超过 3 个时，自动显示搜索框与按品牌筛选胶囊，支持快速定位任意插件。
- 点击插件卡片可将其切换为离线预览上下文，立即使用该插件声明的纸张列表进行离线排版预览；发现多台物理打印机时，以统一单选设备卡片展示并按插件能力动态渲染控件。

## 本机接口

仅限桌面本机回环，使用 POST 和 `application/json`。不向手机、MCP 或 SSE 开放打印能力。

| 路径 | 请求 | 结果 |
| --- | --- | --- |
| `/api/printing/plugins` | `{}` | 返回 `schema_version`（`photoprint/v1`）与全部已注册插件的 `Spec` 清单，不占用打印锁、不触发探测 |
| `/api/printing/discover` | `{}` | 返回 `schema_version`、包含完整 `Spec` + `device_count` + `error` 的 `plugins` 数组，以及已核验的 `devices` 列表 |
| `/api/printing/profiles` | `{}` | 返回本机配置的 ID 和名称，不接受文件路径 |
| `/api/printing/render` | `asset_id`、`media` 和 `design` | 仅返回 JPEG 预览数据 URL `image`，按插件或 PWG 相纸规格排版，无需设备，不签发打印凭据 |
| `/api/printing/preview` | `{"asset_id":"…","device_id":"…","media":"…"}` | 校验本地副本、插件能力与相纸，返回 `token` 和有效秒数 `expires_in` |
| `/api/printing/submit` | `{"token":"…","confirm":true}` | 重新校验原件摘要和设备，成功时返回 `job_id` |
| `/api/printing/status` | `{"device_id":"…"}` 或 `{}` | 指定已发现设备时回读当前状态，空对象查询最近任务，无记录返回 404 |

没有最近任务时，打印页隐藏最近任务面板。打开页面时，读取色彩配置不会占用打印事务锁。仅查询最近任务遇到服务忙时，页面会在 250 毫秒后重查一次。持续失败或指定设备不可用时仍显示刷新入口，不会自动重发照片。

设备插件可在 `Device.ReadStatus` 中绑定已验证的连接地址，回读时核实设备身份。返回 [Status](../core/pkg/photoprint/print.go)，包含设备状态、相纸、队列、任务状态、原因代码、计数和 UTC 采样时间。未实现回读的插件返回 501。接口不接受外部地址、文件或任意任务号。

预览请求可选传入 [Design](../core/internal/printstudio/render.go) 对应的 `design` 对象。传入后额外返回纸面效果图 `image`，提交时使用内存中同一份已合成的 JPEG，避免字体或配置改变导致重排。省略时沿用原件直印。

每个 Core 同时保留一个待确认预览。重新搜索、重新预览、重启或两分钟超时后需重新确认。提交先消耗凭据，即使失败也不会复用。确认凭据仅在内存中保留。ColorSync 转换和 IPP 提交使用私有临时目录，调用结束后删除。若 Core 异常终止，系统临时目录可能残留 rollmori-source-、rollmori-proof- 或 rollmori-ipp- 前缀的文件夹。
