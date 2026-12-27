import CoreGraphics
import Foundation
import ImageIO
import Vision

struct CheckResponse: Encodable {
    let available: Bool
    let platform: String
    let framework: String
}

struct TagInputItem: Decodable {
    let asset_id: String
    let path: String
}

struct TagOutputItem: Encodable {
    let asset_id: String
    let tags: [String]
    let ocr_snippet: String
    let vision_labels: [String]
    let error: String
}

struct Config {
    var checkOnly: Bool = false
    var enableOCR: Bool = true
    var maxOCRChars: Int = 360
}

private let visionTagRules: [(tag: String, keywords: Set<String>)] = [
    ("人像", [
        "person", "people", "portrait", "face", "child", "baby", "selfie", "crowd", "human",
    ]),
    ("美食", [
        "food", "meal", "dish", "restaurant", "coffee", "drink", "cake", "fruit", "dessert",
        "cuisine", "beverage", "bread", "noodle", "sushi", "meat", "vegetable",
    ]),
    ("风景", [
        "landscape", "mountain", "sky", "beach", "ocean", "sea", "sunset", "sunrise", "forest",
        "lake", "river", "waterfall", "park", "cloud", "nature", "outdoor", "scenery", "hill",
    ]),
    ("建筑城市", [
        "architecture", "building", "cityscape", "urban", "street", "bridge", "house", "tower",
        "downtown", "interior", "room",
    ]),
    ("宠物动物", [
        "dog", "cat", "pet", "animal", "bird", "puppy", "kitten", "wildlife", "fish", "horse",
    ]),
    ("交通出行", [
        "car", "vehicle", "automobile", "airplane", "aircraft", "train", "bicycle", "motorcycle",
        "boat", "ship", "bus", "traffic",
    ]),
    ("花草自然", [
        "flower", "plant", "tree", "leaf", "garden", "blossom", "botany",
    ]),
    ("运动休闲", [
        "sport", "fitness", "swimming", "hiking", "running", "cycling", "skiing", "basketball",
        "football", "gym",
    ]),
    ("文档白板", [
        "document", "text", "handwriting", "diagram", "chart", "whiteboard", "presentation",
        "book", "paper", "newspaper",
    ]),
    ("截图", [
        "screenshot", "webpage", "computer_monitor", "display", "screen",
    ]),
]

private let ocrIDKeywords: [String] = [
    "居民身份证", "公民身份号码", "中华人民共和国", "护照", "passport", "机动车驾驶证",
    "驾驶证", "行驶证", "社会保障卡", "医保电子凭证", "营业执照", "签证", "户口簿",
    "出生医学证明", "毕业证书", "学位证书", "不动产权证", "结婚证", "资格证", "身份证",
]

private let ocrReceiptKeywords: [String] = [
    "发票", "增值税", "实付款", "交易单号", "订单号", "收据", "账单", "合计",
    "登机牌", "火车票", "12306", "电子客票", "停车费", "水电费", "电表", "invoice", "receipt",
]

private let ocrChatStrongKeywords: [String] = [
    "微信", "群聊", "按住说话", "撤回了一条消息", "朋友圈", "消息免打扰",
    "语音通话", "视频通话", "对方正在输入",
]

private let ocrChatCueKeywords: [String] = [
    "发送", "转发", "已读", "语音",
]

private let ocrLogisticsKeywords: [String] = [
    "运单号", "取件码", "菜鸟", "顺丰", "丰巢", "快递", "已签收",
]

private let ocrDocumentKeywords: [String] = [
    "合同", "协议", "流程图", "架构", "方案", "清单", "汇报", "目录",
]

func parseBool(_ raw: String) -> Bool? {
    switch raw.lowercased() {
    case "true", "1", "yes", "on":
        return true
    case "false", "0", "no", "off":
        return false
    default:
        return nil
    }
}

func parseArgs(_ args: [String]) -> Config {
    var config = Config()
    var i = 1
    while i < args.count {
        let arg = args[i]
        if arg == "--check" {
            config.checkOnly = true
        } else if arg.hasPrefix("--ocr=") {
            let value = String(arg.dropFirst("--ocr=".count))
            guard let parsed = parseBool(value) else {
                fputs("Invalid --ocr value: \(value) (expected true or false)\n", stderr)
                exit(2)
            }
            config.enableOCR = parsed
        } else if arg == "--ocr" {
            guard i + 1 < args.count, let parsed = parseBool(args[i + 1]) else {
                fputs("Missing or invalid value for --ocr (expected true or false)\n", stderr)
                exit(2)
            }
            config.enableOCR = parsed
            i += 1
        } else if arg.hasPrefix("--max-ocr-chars=") {
            let value = String(arg.dropFirst("--max-ocr-chars=".count))
            guard let parsed = Int(value), parsed >= 0 else {
                fputs("Invalid --max-ocr-chars value: \(value)\n", stderr)
                exit(2)
            }
            config.maxOCRChars = parsed
        } else if arg == "--max-ocr-chars" {
            guard i + 1 < args.count, let parsed = Int(args[i + 1]), parsed >= 0 else {
                fputs("Missing or invalid value for --max-ocr-chars\n", stderr)
                exit(2)
            }
            config.maxOCRChars = parsed
            i += 1
        } else {
            fputs("Usage: homeroll-vision-tagger [--check] [--ocr=true|false] [--max-ocr-chars=360]\n", stderr)
            exit(2)
        }
        i += 1
    }
    return config
}

func emitJSON<T: Encodable>(_ value: T) {
    let encoder = JSONEncoder()
    encoder.outputFormatting = [.sortedKeys, .withoutEscapingSlashes]
    do {
        let data = try encoder.encode(value)
        if let text = String(data: data, encoding: .utf8) {
            print(text)
        }
    } catch {
        fputs("Failed to encode JSON output: \(error.localizedDescription)\n", stderr)
        exit(1)
    }
}

func loadThumbnailCGImage(at path: String) throws -> CGImage {
    let fileManager = FileManager.default
    guard fileManager.fileExists(atPath: path) else {
        throw NSError(
            domain: "HomeRollVisionTagger",
            code: 404,
            userInfo: [NSLocalizedDescriptionKey: "file not found: \(path)"]
        )
    }

    let url = URL(fileURLWithPath: path)
    guard let source = CGImageSourceCreateWithURL(url as CFURL, nil) else {
        throw NSError(
            domain: "HomeRollVisionTagger",
            code: 415,
            userInfo: [NSLocalizedDescriptionKey: "failed to open image source: \(path)"]
        )
    }

    let options: [CFString: Any] = [
        kCGImageSourceCreateThumbnailFromImageAlways: true,
        kCGImageSourceThumbnailMaxPixelSize: 1024,
        kCGImageSourceCreateThumbnailWithTransform: true,
    ]

    if let thumbnail = CGImageSourceCreateThumbnailAtIndex(source, 0, options as CFDictionary) {
        return thumbnail
    }

    if let fallback = CGImageSourceCreateImageAtIndex(source, 0, nil) {
        return fallback
    }

    throw NSError(
        domain: "HomeRollVisionTagger",
        code: 422,
        userInfo: [NSLocalizedDescriptionKey: "failed to decode image: \(path)"]
    )
}

func mapVisionIdentifierToTags(_ identifier: String, into tags: inout Set<String>) {
    let normalized = identifier.lowercased()
    let tokens = Set(
        normalized
            .split { $0 == "_" || $0 == "-" || $0 == " " }
            .map(String.init)
    )

    for rule in visionTagRules {
        if rule.keywords.contains(normalized) || !rule.keywords.isDisjoint(with: tokens) {
            tags.insert(rule.tag)
        }
    }
}

func collapseWhitespace(_ input: String) -> String {
    input
        .components(separatedBy: .whitespacesAndNewlines)
        .filter { !$0.isEmpty }
        .joined(separator: " ")
}

func applyOCRRules(_ normalizedOCR: String, into tags: inout Set<String>) {
    guard !normalizedOCR.isEmpty else { return }
    let lower = normalizedOCR.lowercased()

    if ocrIDKeywords.contains(where: { lower.contains($0) }) {
        tags.insert("证件")
    }

    if ocrReceiptKeywords.contains(where: { lower.contains($0) }) {
        tags.insert("票据账单")
    }

    let hasStrongChat = ocrChatStrongKeywords.contains(where: { lower.contains($0) })
    let chatCueCount = ocrChatCueKeywords.reduce(0) { count, cue in
        count + (lower.contains(cue) ? 1 : 0)
    }
    if hasStrongChat || chatCueCount >= 2 {
        tags.insert("聊天截图")
    }

    if ocrLogisticsKeywords.contains(where: { lower.contains($0) }) {
        tags.insert("快递物流")
    }

    if ocrDocumentKeywords.contains(where: { lower.contains($0) }) {
        tags.insert("文档白板")
    } else if normalizedOCR.count >= 120
        && !tags.contains("证件")
        && !tags.contains("票据账单")
        && !tags.contains("聊天截图")
    {
        tags.insert("文档白板")
    }
}

func processItem(_ item: TagInputItem, config: Config) -> TagOutputItem {
    return autoreleasepool {
        let cgImage: CGImage
        do {
            cgImage = try loadThumbnailCGImage(at: item.path)
        } catch {
            return TagOutputItem(
                asset_id: item.asset_id,
                tags: [],
                ocr_snippet: "",
                vision_labels: [],
                error: error.localizedDescription
            )
        }

        var tags = Set<String>()
        var visionLabels: [String] = []
        var ocrSnippet = ""
        var errors: [String] = []

        let handler = VNImageRequestHandler(cgImage: cgImage, options: [:])

        let classifyRequest = VNClassifyImageRequest()
        do {
            try handler.perform([classifyRequest])
            let observations = (classifyRequest.results ?? [])
                .filter { $0.confidence >= 0.35 }
                .sorted { $0.confidence > $1.confidence }

            for obs in observations {
                if visionLabels.count < 6 {
                    visionLabels.append(obs.identifier)
                }
                mapVisionIdentifierToTags(obs.identifier, into: &tags)
            }
        } catch {
            errors.append("classify failed: \(error.localizedDescription)")
        }

        if config.enableOCR {
            let ocrRequest = VNRecognizeTextRequest()
            // Apple Vision only supports zh-Hans on .accurate (.fast only supports Latin languages).
            ocrRequest.recognitionLevel = .accurate
            ocrRequest.recognitionLanguages = ["zh-Hans", "en-US"]
            ocrRequest.usesLanguageCorrection = false

            do {
                try handler.perform([ocrRequest])
                let lines = (ocrRequest.results ?? []).compactMap { obs in
                    obs.topCandidates(1).first?.string
                }
                let normalizedOCR = collapseWhitespace(lines.joined(separator: " "))
                applyOCRRules(normalizedOCR, into: &tags)
                if config.maxOCRChars > 0 {
                    ocrSnippet = String(normalizedOCR.prefix(config.maxOCRChars))
                } else {
                    ocrSnippet = ""
                }
            } catch {
                errors.append("ocr failed: \(error.localizedDescription)")
            }
        }

        let sortedTags = tags.sorted()
        return TagOutputItem(
            asset_id: item.asset_id,
            tags: sortedTags,
            ocr_snippet: ocrSnippet,
            vision_labels: visionLabels,
            error: errors.joined(separator: "; ")
        )
    }
}

let config = parseArgs(CommandLine.arguments)

if config.checkOnly {
    emitJSON(
        CheckResponse(
            available: true,
            platform: "macos",
            framework: "Apple Vision (VNClassifyImage + VNRecognizeText zh-Hans/en-US)"
        )
    )
    exit(0)
}

let stdinData = FileHandle.standardInput.readDataToEndOfFile()
let trimmedStdin = String(data: stdinData, encoding: .utf8)?
    .trimmingCharacters(in: .whitespacesAndNewlines) ?? ""

if trimmedStdin.isEmpty {
    emitJSON([TagOutputItem]())
    exit(0)
}

let items: [TagInputItem]
do {
    items = try JSONDecoder().decode([TagInputItem].self, from: stdinData)
} catch {
    fputs("Failed to decode stdin JSON array: \(error.localizedDescription)\n", stderr)
    exit(1)
}

let results = items.map { processItem($0, config: config) }
emitJSON(results)
