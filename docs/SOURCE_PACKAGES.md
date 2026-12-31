# 用 Go 接入 RollMori 数据源

外部项目可以直接引用 `github.com/zhoushoujianwork/rollmori/core/pkg/source` 及其子包。使用 Go 1.25 或更新版本。扫描在调用进程内执行，无需运行 DeskApp、HTTP 服务或 MCP，也不需要家庭配对密钥。

## 先运行一次本地扫描

在仓库根目录进入 `core`，传入用户明确选择的目录。

```sh
cd core
go run ./examples/source /path/to/photos
```

[完整示例](../core/examples/source/main.go)使用内存台账，输出索引数量和最多十条资产 ID。退出后台账消失。需要保留增量扫描记录时，给 `source.Open` 传入自己应用的 SQLite 文件路径，放在扫描目录之外。打开文件会初始化或迁移表结构。不要复用正在运行的 DeskApp 台账。

在已有 Go 模块里使用本地检出的版本，先把下面的绝对路径改为你的 `core` 目录。这里的 `v0.0.0` 只是本地替换占位符。加入 import 后再运行 `go mod tidy`。

```sh
go mod edit -require=github.com/zhoushoujianwork/rollmori/core@v0.0.0
go mod edit -replace=github.com/zhoushoujianwork/rollmori/core=/absolute/path/to/rollmori/core
```

```go
import (
    "context"

    "github.com/zhoushoujianwork/rollmori/core/pkg/source"
    "github.com/zhoushoujianwork/rollmori/core/pkg/source/local"
    "github.com/zhoushoujianwork/rollmori/core/pkg/source/yike"
)

func scan(ctx context.Context, disk, export string) error {
    c, err := source.Open(":memory:")
    if err != nil {
        return err
    }
    defer c.Close()

    inputs := []source.Scanner{
        local.Directory{Name: "移动硬盘", Path: disk},
        yike.Directory{Name: "一刻下载", Path: export},
    }
    for _, input := range inputs {
        if _, err := input.Scan(ctx, c, nil); err != nil {
            return err
        }
    }
    return nil
}
```

## 如何选包

| 包名（相对 `core/pkg/source/`） | 构造示例 | 输入和边界 |
| --- | --- | --- |
| `local` | `local.Directory{Name: "照片", Path: dir}` | 本地文件夹、已挂载硬盘或网络盘。由宿主获取目录访问权限 |
| `yike` | `yike.Directory{Name: "一刻", Path: dir}` | 已下载的文件夹。网页登录和下载由宿主处理，不接管账号 |
| `googlephotos` | `googlephotos.Takeout{Path: dir}` | 已解压的 Takeout，读取配套 JSON 时间信息。在线选片见下文 |
| `applephotos` | `applephotos.Library{Helper: bin, Limit: 2000}` | macOS 上使用可信的 [PhotoKit helper](../helpers/apple-photos) 和系统授权。其他平台可用 `applephotos.Records{Items: records}` 导入已获得的元数据，不解析图库私有数据库 |
| `s3oss` | `s3oss.Bucket{Endpoint: endpoint, Region: region, Bucket: bucket, Prefix: prefix, AccessKeyID: ak, SecretAccessKey: sk}` | 通过 ListObjectsV2 列举 OSS、COS、S3、R2、MinIO 等兼容存储。使用可信 HTTPS 端点和最小列举权限。扫描不上传、不删除、不解冻 |
| `builtin` | `builtin.ScanDirectory(ctx, c, name, kind, path, nil)` | 按已知类型选择目录扫描器。空类型按本地处理。需要交互授权的原生图库和对象存储不能作为普通目录传入 |

共用一个 Catalog 可以跨来源识别重复内容。不同家庭应分开台账。Apple 元数据标识和对象 ETag 不一定代表原片内容相同，不能用扫描结果直接决定删除。

- `source.BuiltinSpecs()` 返回应用支持的来源和能力。归档、同步等能力由宿主另行授权。调用 `Scan` 只写本地台账，保持来源只读。
- `Scan(ctx, c, onProgress)` 返回 `source.Stats`。本地、一刻和对象存储支持进度回调，其他扫描器以返回值为准。回调可能包含路径，避免原样上传日志。取消后已入账的记录可能保留。
- `c.Sources()` 提供来源 ID，`c.Assets(limit)` 查询聚合结果。用户主动发起时可用 `builtin.Discover(ctx, c, extraRoots)` 查找候选目录。`builtin.RescanLocalSources(ctx, c, id)` 按来源重扫，空 ID 表示全部已连接的文件系统来源。检查返回值中的 `Errors` 获取单个来源失败原因。

## 来源状态与重试

在桌面端打开「输入源」，查看已接入的目录和最近一次扫描结果。硬盘断开时，先连接原磁盘或重新挂载网络盘，再刷新连接状态。没有读取权限时，请先在系统设置中恢复目录访问权限。确认目录可读后，可只重扫这一项。重扫完成可能唤醒此前已授权的自动归档，检查连接本身不会启动扫描或复制。

手机来源显示的是电脑上的接收目录。手机是否已配对、能否连接，请到手机管理页查看。系统相册和云端账号通过各自的授权入口管理。下载到本机的一刻相册和 Takeout 按普通目录检查。

桌面 Core 的 `GET /api/sources/health` 只返回 `sources` 数组。每一项包括 `source_id`、`state`、`archived_assets` 和 `archived_bytes`，不含路径、文件名或访问凭据。

| 状态 | 含义 |
| --- | --- |
| `online` | 根目录可读取。目录中的单个文件仍可能受权限限制 |
| `offline` | 目录不存在或已不是可扫描的目录 |
| `denied` | 系统拒绝读取目录 |
| `unknown` | 暂时无法判断，例如挂载点响应超时 |
| `managed` | 通过原生图库或云端服务管理，不用目录检查推断是否在线 |

已归档数量和容量按归档台账统计。每个来源内，同一资产的活动副本只计一次，容量按源文件大小计算。双目标需要两边都有记录。不同来源可能含有同一张照片，不能直接相加。离线时仍保留历史统计。实际释放空间前请查看清理预览，重新核验保留副本并单独确认。

## 增量扫描与同名替换

本地目录和一刻下载目录重扫时，仅在活动副本已记录哈希、大小和文件版本均匹配时复用索引。旧台账首次重扫会重新读取没有版本记录的文件，大图库可能耗时较长。文件版本包含修改时间，macOS 和 Linux 还检查设备、文件编号和状态变更时间。其他平台或部分网络盘若无法区分保留时间和大小的替换，仍可能漏掉变化。增量索引只用于加快扫描，执行清理前仍须单独验证原件和保留副本。

## 目录掉线与重试

本地目录、已挂载网络盘、一刻下载和 Google Takeout 都需要可读取的实际目录。根目录本身是符号链接时，请直接选择目标目录。父路径可以有别名。扫描期间遇到目录无法遍历、媒体文件状态或哈希读取失败、读取期间检测到文件变化、根目录消失或被替换，当前来源会停止扫描。取消在文件处理之间生效。已写入的索引可以保留，失败来源的上次成功时间不更新。请重新连接原磁盘或恢复权限，再对该来源重扫。

- 两个 HTTP 重扫入口都接受 JSON 对象。传 `{"source_id":"来源 ID"}` 只重扫该来源，传 `{}` 或 `{"source_id":""}` 重扫所有文件系统来源。未知字段、重复字段、空白 ID 或格式错误返回 HTTP 400。
- `POST /api/sources/rescan` 和 MCP `homeroll_rescan_sources` 返回分来源报告。即使 HTTP 为 200，也要检查 `errors`。统计值只汇总成功来源。MCP 同样只接受可选的字符串参数 `source_id`。
- `POST /api/jobs/rescan` 返回 202 表示已受理。任一来源失败时，后台任务状态为 `failed`，保留成功来源计数。取消为 `cancelled`。失败或取消不会发送 `scan_completed` 或通过此次扫描唤醒自动归档。已在运行的独立任务不受影响。

## Google Picker 在线选片

宿主完成 OAuth 后构造 `googlephotos.Picker{AccessToken: token}`。用 `Create(ctx)` 创建会话，向用户展示 `PickerURI`，按返回的轮询配置调用 `Session(ctx, id)`。选片结束后用 `Items(ctx, id)` 预览列表，展示下载目录和可能的流量开销。用户明确确认后才调用 `googlephotos.Selection{Picker: picker, SessionID: id, DownloadDir: dir}.Import(ctx, c, confirmed, nil)`。此操作会写入下载目录。令牌、会话和媒体下载链接不得写入公开日志。

## 家庭密钥与开源分发

扫描包不会主动读取 DeskApp 的家庭密钥。不要把个人 AK/SK 编译进分发包，也不要让终端提交任意签名目标、Helper 路径或 HTTP 客户端。JSON 序列化排除了 Bucket 的密钥和 Picker 的令牌，直接打印整个配置仍可能泄密。仅做对象索引的集成者应单独配置只读凭据。

家庭共享模式允许可信家人持有同一套密钥。成员目录用于整理来源，客户端权限无法阻止持钥者在其他工具中使用全部授权。启用前阅读[家庭共享与撤权流程](FAMILY_CLOUD.md)和[对象存储权限](OBJECT_STORAGE.md)。

## 验证与扩展

从仓库根目录运行以下命令。第二条在临时目录建立外部 Go 模块，关闭 Go workspace、网络模块下载和 CGO，使用本地已缓存的依赖测试五种来源。模拟桶只接收本地 HTTPS 请求。

```sh
(cd core && go test ./pkg/source/...)
python3 -B tests/test_source_module.py
```

新增来源时参照[贡献指南](../CONTRIBUTING.md)。每个来源提供一个可单独 import 的编译期包。应用内的注册、授权、台账写入和界面入口由项目维护，外部 Go 模块不会因被下载而自动加载。
