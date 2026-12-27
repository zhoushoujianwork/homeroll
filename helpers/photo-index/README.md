# 离线人物相册和图文搜索

`homeroll-photo-index` 在同一个进程中按需加载模型，使用 CPU 推理。查询和图片都经标准输入传入。助手不联网，不写原图，也不保存向量或姓名。Go 核心负责筛选本地副本、核对内容、获取确认、保存索引及人物分组。

## 首次准备

打开「AI 助手」中的「人物相册」，选择最近 100 张、1000 张或全部，预览待处理的本地照片，确认后才会建立索引。可随时停止，下一次预览会跳过已完成的照片。通过 PhotoKit 或对象存储接入的云端资源不在此次索引范围，拍屏和截图可能仍需人工核对。已分类的截图可搜图，截图内的人脸不会加入相册。

点击头像查看该组、改名或合并。点开组内照片可将误归的人脸单独移出。相似度高的同框人脸会分别分组，禁止将同一张照片中的两个分组合并。人脸匹配只提供建议，双胞胎和儿童成长阶段尤其需要人工复核。仅浏览人物时无需加载文本模型。

## AI 搜图 Beta

该功能仅在 Dev 和 Beta 通道开放。展开侧栏「AI 助手」，选择「AI 搜图」。在「快速搜图」输入画面描述即可搜索单批照片，无需保存索引。「已索引照片」支持在本地索引中搜索，也可先限定人物。两种模式都不会写入标签，正式版仍可使用普通关键词搜索。

快速搜图和索引搜图使用同一组筛选规则。先扣除图片对通用描述的响应，海边、猫、狗等常见主题还会加入英文描述辅助判断。只有达到匹配条件才显示，整批都不符合时会显示空结果。单纯检索人像、多人照或截图也会用到专项检测。搜索“海边合影”既需要海景线索，也需要检出至少两张人脸。阈值针对当前模型设置，可能漏掉远景、背影和小主体，也可能误判相似场景。结果不代表置信概率。

默认索引在 `~/.homeroll/ledger.db.discovery/index-v1.db`，与主账本独立。仅使用本机账户的文件权限保护，不包含额外的数据库加密。姓名、人脸和图片向量不进入家庭快照，断开照片源后仍保存在本机。「清空索引」需再次确认，包含当前离线的条目。它不会删除照片或模型。

在仓库根目录运行 `helpers/photo-index/setup.sh`。需要 `uv`、`curl`、`shasum` 和 Python 3.12，`uv` 可按需下载解释器。当前固定版本的 ONNX Runtime 在 Apple Silicon 上需要 macOS 14 或更高版本。脚本会从 PyPI 安装隔离依赖，从 Hugging Face 下载约 401 MiB 模型文件到 `~/.homeroll/models/photo-index-v1/`，逐一验证 SHA-256，并使用合成样本检查离线推理。再次运行会复用校验通过的模型。模型文件和运行环境不打进应用。

本地开发可设置 `HOMEROLL_PHOTO_INDEX_HELPER` 为本目录下 `homeroll-photo-index` 的绝对路径。模型已安装时，以下检查可断网运行。

```sh
printf '%s\n' '{"op":"status"}' | helpers/photo-index/homeroll-photo-index
~/.homeroll/models/photo-index-v1/venv/bin/python -I -B helpers/photo-index/test_helper.py
```

设置 `HOMEROLL_TEST_ASTRONAUT` 指向 [scikit-image 收录的 NASA 公开样图](https://github.com/scikit-image/scikit-image/blob/v0.24.0/skimage/data/astronaut.png) 可额外验证旋转 JPEG 和双人 HEIC 的人脸定位、对齐与向量一致性。测试会校验图片哈希，不下载照片。

## 模型与边界

- [OpenCV YuNet](https://huggingface.co/opencv/face_detection_yunet) 使用 MIT 许可证。[OpenCV SFace](https://huggingface.co/opencv/face_recognition_sface) 使用 Apache-2.0。检测框和五点对齐用于提取 128 维人脸特征，每图最多 32 张脸。检测尺寸小于 24 像素的脸会被跳过。遮挡、远景和相似长相都可能造成漏检或误分，姓名及人物归属由用户核对。
- [SigLIP 2 Base Patch16 224](https://huggingface.co/google/siglip2-base-patch16-224) 使用 Apache-2.0，采用 [ONNX Community 的 INT8 转换](https://huggingface.co/onnx-community/siglip2-base-patch16-224-ONNX) 和对应的 SentencePiece 词表。图文各输出 768 维特征。文本最多取 63 个词元，追加 EOS 后右侧补齐至 64。换用不兼容的模型或预处理方式时需要切换索引版本。
- 支持 JPEG、HEIC、PNG、AVIF、WebP、GIF、TIFF、BMP，动图取首帧。拒绝超过 128 MiB 或 6400 万像素的图片、符号链接文件、云占位文件和 Photos 私有图库内的路径。

## 进程协议

每行一个 JSON 请求，依次返回一行 JSON，退出由调用方关闭输入或结束进程触发。所有向量均为 L2 单位向量。下表中的方括号内数字表示维度。

| 请求 | 响应字段 |
| --- | --- |
| `{"op":"status"}` | `ready` 轻量检查依赖和文件大小 |
| `{"op":"text","text":"海边的家庭合影"}` | `vector[768]` |
| `{"op":"visual","path":"/absolute/path.jpg"}` | 仅 `vector[768]`，用于单次搜图，不加载人脸模型 |
| `{"op":"image","path":"/absolute/path.jpg"}` | `vector[768]`、`faces`，每项含 `vector[128]` 和 `box`。框为按 EXIF 转正后图片左上角起算的相对 `[x,y,w,h]` |

出错时 `error` 为 `request`、`decode` 或 `model`，不回显路径和查询内容。
