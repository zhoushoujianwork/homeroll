# 家庭云网关部署与验收

手机通过家庭自管的 HTTPS 网关查看归档、预览和上传自己的原片。网关独立运行时，电脑关机不影响已授权手机的云端访问。新邀请、策略调整和桌面归档需要电脑在线。没有部署网关时，成员邀请仍可走局域网。

使用一套独立的网关、域名、状态目录和存储前缀服务一个家庭。不同电脑可能都有名为 `fam_default` 的家庭，因此还要隔离管理员令牌、域名和存储路径。网关会接触照片明文和对象存储密钥，需部署在自己控制的主机上。外网传输经过这台主机，会消耗带宽、临时磁盘和云端请求额度。

## 1. 存储权限

为网关新建专用云凭证，和电脑上的管理凭证分开。以桌面归档设置里的 Prefix 为根目录，给网关以下最小范围的权限。Prefix 为空时，从存储桶根开始拼接，不加前导斜杠。

| 相对路径 | 对象权限 | 列举权限 |
| --- | --- | --- |
| `homeroll-archive/` | GET、HEAD | 允许 |
| `homeroll-thumbs/` | GET、HEAD | 允许 |
| `mobile-inbox/` | GET、HEAD、PUT | 允许 |
| `.homeroll/sync-v1/<家庭ID的SHA256>/desktop.json` | GET、HEAD | 无 |
| `.homeroll/sync-v1/<家庭ID的SHA256>/receipts/` | GET、HEAD、PUT | 无 |

禁止删除对象、修改 ACL、配置生命周期和管理存储桶。为 ListObjectsV2 配置前缀限制。确认对自己可写的未创建对象执行 GET 会返回 404。某些服务在缺少列举权限时会给出 403，网关会拒绝写入，避免误覆盖。依据云服务商权限模型，必要时仅为回执前缀补充列举权限。

存储服务必须支持条件创建。S3 请求发送 `If-None-Match: *`，阿里云 OSS 原生虚拟主机模式还会签署 `x-oss-forbid-overwrite: true`。在测试前缀验证已有对象不会被覆盖。阿里云 OSS 开启或暂停版本控制时可能忽略禁止覆盖请求头，请使用支持该条件的独立存储桶。网关也会预先读取并比较已有内容，对同一对象串行处理，不能代替存储方对其他写入者的并发保护。

## 2. 单独部署服务

在仓库中构建纯 Go 命令，使用专用非特权账号启动。建议部署到 Linux 服务主机。密钥通过服务管理器的私密环境文件提供，文件权限为 0600，避免写进仓库、命令参数、日志或邀请。

```sh
cd core
go build -o /tmp/rollmori-gateway ./cmd/rollmori-gateway
```

| 网关进程环境变量 | 值 |
| --- | --- |
| ROLLMORI_GATEWAY_LISTEN | 默认 `127.0.0.1:8943`，仅支持回环地址 |
| ROLLMORI_GATEWAY_STATE | 持久化的专用绝对路径，例如 `/var/lib/rollmori-gateway`，Unix 权限 0700，Windows 仅授权服务账号 |
| ROLLMORI_GATEWAY_FAMILY | 电脑本机 `GET http://127.0.0.1:47891/api/members` 返回的 `members[].family_id` |
| ROLLMORI_GATEWAY_ENDPOINT | 与电脑一致的 HTTPS 云服务地址，不包含存储桶、路径或查询参数 |
| ROLLMORI_GATEWAY_BUCKET | 与电脑一致的私有存储桶 |
| ROLLMORI_GATEWAY_PREFIX | 与电脑一致的归档前缀 |
| ROLLMORI_GATEWAY_REGION | 与电脑一致的区域 |
| ROLLMORI_GATEWAY_PATH_STYLE | 与电脑一致的 true 或 false，阿里云 OSS 原生模式使用 false |
| ROLLMORI_GATEWAY_ACCESS_KEY_ID | 网关专用云凭证 ID |
| ROLLMORI_GATEWAY_SECRET_ACCESS_KEY | 网关专用云凭证 Secret |
| ROLLMORI_GATEWAY_ADMIN | 通过 `openssl rand -hex 32` 独立生成的随机管理令牌，仅和这台电脑共享 |

状态目录中的 SQLite 保存授权摘要及成员和设备 ID，绑定家庭、归档位置和区域。更换目标前应在原网关撤权，再启用新状态目录并重新邀请。恢复旧数据库会恢复当时仍有效的令牌，需重新核对撤权情况。

上传最多并发 4 个，每个原片上限 4 GiB 且扩展名需被桌面媒体库识别，回执上限 16 KiB。网关先在私有目录保存临时数据、校验摘要，再执行云写入。超额并发会收到 429。为暂存预留足够空间，建议加密磁盘，异常退出后检查已停止服务留下的 `.upload-*` 临时文件。

## 3. HTTPS 反向代理及电脑设置

在同一主机用独立域名终止 TLS。以下 Caddyfile 示例使用自动证书，替换域名并保证手机和电脑均能访问。禁止明文公网直连后端，不允许重定向或缓存授权响应。关闭包含查询串、授权头或消息体的日志，按需对外部 IP 限流。若管理电脑有固定网络，可在反代额外限制 `/v1/grant` 和 `/v1/revoke` 的来源。

```caddyfile
family.example.org {
    @family path /v1/grant /v1/revoke /v1/object /v1/list
    handle @family {
        reverse_proxy 127.0.0.1:8943
    }
    handle {
        respond 404
    }
}
```

在电脑上将同一管理令牌保存为仅自己可读的普通文件，Unix 权限 0600。只给桌面 Core 进程配置以下环境变量，并在业务空闲时重启 Core。

- `ROLLMORI_GATEWAY_URL` 使用 HTTPS 源地址，例如 `https://family.example.org`，不加路径。
- `ROLLMORI_GATEWAY_ADMIN_FILE` 指向管理令牌文件的绝对路径。

邀请二维码不携带管理令牌。电脑批准成员配对后，网关按设备保存独立随机令牌的摘要，手机通过加密配对结果获得设备令牌。手机不会获得网关或电脑的云密钥。曾经给旧版设备分发过的云服务密钥需要另行在云服务商处停用或轮换。

## 4. 用测试家庭验收

1. 确认未授权的 HTTPS 请求返回 401。邀请两台同名手机和一台只读手机，在公网分别浏览已发布的归档与预览。
2. 两台手机上传同一测试原片。检查 `mobile-inbox/<成员ID>/<设备ID>/YYYY/MM/<完整SHA256>_<文件名>` 互相独立。手机只能列举归档、预览和本机的完整目录前缀。只读手机不能上传。
3. 复传相同内容应返回 200，已有同名对象内容冲突时返回 409，禁止覆盖。检查目录隔离、回执冲突、撤权和拒绝重定向可运行 `cd core && go test -race ./internal/connector -run '^TestFamilyGateway'`。
4. 重启网关后确认授权延续。在电脑端解除一台测试设备配对，确认网关收到撤权后，该令牌再请求返回 401，其他手机仍能访问。离线期间撤权需要等待电脑和网关恢复通信，已开始的传输可能完成。紧急时可先停用网关。
