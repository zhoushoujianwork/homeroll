import CoreGraphics
import Foundation
import ImageIO
import UniformTypeIdentifiers
import Vision

struct CheckResponse: Encodable {
    let available: Bool
    let platform: String
    let framework: String
}

struct TagInputItem: Decodable {
    let asset_id: String
    let path: String
    let review: Bool?
}

struct TagOutputItem: Encodable {
    let asset_id: String
    let tags: [String]
    let ocr_snippet: String
    let vision_labels: [String]
    var error: String
    var face_count = 0
    var human_count = 0
    var has_camera = false
    var brightness = 0.0
    var detail = 0.0
    var aesthetic_score: Double?
    var is_utility = false
    var thumbnail: String?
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

func loadThumbnailCGImage(at path: String) throws -> (image: CGImage, hasCamera: Bool) {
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

    guard let thumbnail = CGImageSourceCreateThumbnailAtIndex(source, 0, options as CFDictionary) else {
        throw NSError(
            domain: "HomeRollVisionTagger",
            code: 422,
            userInfo: [NSLocalizedDescriptionKey: "failed to decode image: \(path)"]
        )
    }

    let properties = CGImageSourceCopyPropertiesAtIndex(source, 0, nil) as? [CFString: Any]
    let tiff = properties?[kCGImagePropertyTIFFDictionary] as? [CFString: Any]
    let hasCamera = [kCGImagePropertyTIFFMake, kCGImagePropertyTIFFModel].contains { key in
        guard let value = tiff?[key] as? String else { return false }
        return !value.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
    }
    return (thumbnail, hasCamera)
}

// Draw oriented pixels into a clean sRGB buffer shared by quality analysis and review.
// Never pass the source, metadata or embedded preview to the JPEG encoder.
func reviewBitmap(_ image: CGImage) -> CGContext? {
    let scale = min(1, 560.0 / Double(max(image.width, image.height)))
    let width = max(1, Int((Double(image.width) * scale).rounded()))
    let height = max(1, Int((Double(image.height) * scale).rounded()))
    guard let rgb = CGColorSpace(name: CGColorSpace.sRGB),
          let context = CGContext(
              data: nil, width: width, height: height, bitsPerComponent: 8, bytesPerRow: width * 4,
              space: rgb, bitmapInfo: CGBitmapInfo.byteOrder32Big.rawValue | CGImageAlphaInfo.noneSkipLast.rawValue
          ) else { return nil }
    let bounds = CGRect(x: 0, y: 0, width: width, height: height)
    context.setFillColor(red: 1, green: 1, blue: 1, alpha: 1)
    context.fill(bounds)
    context.interpolationQuality = .high
    context.draw(image, in: bounds)
    return context
}

func encodeReviewJPEG(_ bitmap: CGContext) -> String? {
    let data = NSMutableData()
    guard let image = bitmap.makeImage(),
          let destination = CGImageDestinationCreateWithData(data, UTType.jpeg.identifier as CFString, 1, nil)
    else { return nil }
    let options = [kCGImageDestinationLossyCompressionQuality: 0.88] as CFDictionary
    CGImageDestinationAddImage(destination, image, options)
    guard CGImageDestinationFinalize(destination) else { return nil }
    return data.base64EncodedString()
}

// Mean luma (0...255) and population variance of the four-neighbour Laplacian.
// Skip the outermost pixels so an artificial black border cannot inflate sharpness.
func measurePixels(_ bitmap: CGContext) -> (brightness: Double, detail: Double)? {
    let width = bitmap.width, height = bitmap.height
    let count = width * height
    guard let rgb = bitmap.data?.assumingMemoryBound(to: UInt8.self) else { return nil }
    var gray = [Int](repeating: 0, count: count)
    var total = 0
    for i in 0..<count {
        let r = Int(rgb[i * 4]), g = Int(rgb[i * 4 + 1]), b = Int(rgb[i * 4 + 2])
        gray[i] = (299 * r + 587 * g + 114 * b + 500) / 1000
        total += gray[i]
    }
    let mean = Double(total) / Double(count)
    guard width > 2, height > 2 else { return (mean, 0) }
    var sum = 0, squares = 0
    for y in 1..<(height - 1) {
        for x in 1..<(width - 1) {
            let i = y * width + x
            let lap = gray[i - 1] + gray[i + 1] + gray[i - width] + gray[i + width] - 4 * gray[i]
            sum += lap
            squares += lap * lap
        }
    }
    let n = Double((width - 2) * (height - 2))
    let avg = Double(sum) / n
    return (mean, max(0, Double(squares) / n - avg * avg))
}

func detectPeopleAndAesthetics(_ handler: VNImageRequestHandler, result: inout TagOutputItem) {
    let faces = VNDetectFaceRectanglesRequest()
    let humans = VNDetectHumanRectanglesRequest()
    // These extra measurements must not discard useful classification or OCR results
    // when a supplemental request is unavailable on this OS or hardware.
    try? handler.perform([faces, humans])
    result.face_count = (faces.results ?? []).filter {
        $0.confidence >= 0.7 && min($0.boundingBox.width, $0.boundingBox.height) >= 0.035
    }.count
    result.human_count = (humans.results ?? []).filter {
        $0.confidence >= 0.65 && min($0.boundingBox.width, $0.boundingBox.height) >= 0.05
    }.count
    if #available(macOS 15.0, *) {
        let aesthetics = VNCalculateImageAestheticsScoresRequest()
        try? handler.perform([aesthetics])
        if let score = aesthetics.results?.first, score.overallScore.isFinite {
            result.aesthetic_score = Double(score.overallScore)
            result.is_utility = score.isUtility
        }
    }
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
        let hasCamera: Bool
        do {
            (cgImage, hasCamera) = try loadThumbnailCGImage(at: item.path)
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

        var output = TagOutputItem(
            asset_id: item.asset_id,
            tags: tags.sorted(),
            ocr_snippet: ocrSnippet,
            vision_labels: visionLabels,
            error: errors.joined(separator: "; "),
            has_camera: hasCamera
        )
        detectPeopleAndAesthetics(handler, result: &output)
        guard let bitmap = reviewBitmap(cgImage), let metrics = measurePixels(bitmap) else {
            output.error = "failed to prepare analysis bitmap"
            return output
        }
        (output.brightness, output.detail) = metrics
        if item.review == true {
            output.thumbnail = encodeReviewJPEG(bitmap)
        }
        return output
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
