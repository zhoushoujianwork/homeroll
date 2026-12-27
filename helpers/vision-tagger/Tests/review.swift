// From the repo root after make build-swift:
// swift helpers/vision-tagger/Tests/review.swift
import CoreGraphics
import Foundation
import ImageIO
import UniformTypeIdentifiers

let build = URL(fileURLWithPath: #filePath).deletingLastPathComponent()
    .deletingLastPathComponent().appendingPathComponent(".build")
let work = build.appendingPathComponent(UUID().uuidString)
try FileManager.default.createDirectory(at: work, withIntermediateDirectories: true)
defer { try? FileManager.default.removeItem(at: work) }

let camera = work.appendingPathComponent("camera.jpg")
let black = work.appendingPathComponent("black.png")
let bitmap = CGContext(data: nil, width: 1600, height: 1200, bitsPerComponent: 8,
                       bytesPerRow: 6400, space: CGColorSpaceCreateDeviceRGB(),
                       bitmapInfo: CGImageAlphaInfo.noneSkipLast.rawValue)!
func save(_ url: URL, as type: UTType, properties: [CFString: Any] = [:]) {
    let dst = CGImageDestinationCreateWithURL(url as CFURL, type.identifier as CFString, 1, nil)!
    CGImageDestinationAddImage(dst, bitmap.makeImage()!, properties as CFDictionary)
    precondition(CGImageDestinationFinalize(dst))
}
bitmap.setFillColor(gray: 0, alpha: 1)
bitmap.fill(CGRect(x: 0, y: 0, width: 1600, height: 1200))
save(black, as: .png)
bitmap.setFillColor(gray: 1, alpha: 1)
for x in stride(from: 0, to: 1600, by: 80) {
    bitmap.fill(CGRect(x: x, y: 0, width: 40, height: 1200))
}
save(camera, as: .jpeg, properties: [
    kCGImagePropertyOrientation: 6,
    kCGImagePropertyTIFFDictionary: [kCGImagePropertyTIFFModel: "SyntheticCamera123"],
    kCGImagePropertyGPSDictionary: [kCGImagePropertyGPSLatitude: 1.23, kCGImagePropertyGPSLatitudeRef: "N"]
])
let original = try Data(contentsOf: camera)
let source = CGImageSourceCreateWithData(original as CFData, nil)!
let sourceProps = CGImageSourceCopyPropertiesAtIndex(source, 0, nil) as! [CFString: Any]
precondition(sourceProps[kCGImagePropertyGPSDictionary] != nil)

let input: [[String: Any]] = [
    ["asset_id": "default", "path": camera.path],
    ["asset_id": "review", "path": camera.path, "review": true],
    ["asset_id": "black", "path": black.path, "review": false],
    ["asset_id": "missing", "path": work.appendingPathComponent("missing").path, "review": true]
]
let task = Process()
let stdin = Pipe(), stdout = Pipe()
task.executableURL = build.appendingPathComponent("homeroll-vision-tagger")
task.arguments = ["--ocr=false"]
task.standardInput = stdin
task.standardOutput = stdout
try task.run()
stdin.fileHandleForWriting.write(try JSONSerialization.data(withJSONObject: input))
stdin.fileHandleForWriting.closeFile()
let data = stdout.fileHandleForReading.readDataToEndOfFile()
task.waitUntilExit()
precondition(task.terminationStatus == 0)
let results = try JSONSerialization.jsonObject(with: data) as! [[String: Any]]
precondition(results.count == input.count)
for row in results.prefix(3) {
    precondition(row["error"] as? String == "" && row["ocr_snippet"] as? String == "")
    precondition(row["face_count"] as? Int == 0 && row["human_count"] as? Int == 0)
    precondition(row["is_utility"] is Bool)
    if let score = row["aesthetic_score"] as? Double { precondition((-1...1).contains(score)) }
}
precondition(results[0]["thumbnail"] == nil && results[2]["thumbnail"] == nil)
precondition(results[2]["has_camera"] as? Bool == false)
precondition(results[2]["brightness"] as? Double == 0 && results[2]["detail"] as? Double == 0)
precondition(results[3]["thumbnail"] == nil && results[3]["error"] as? String != "")
let row = results[1]
precondition(row["has_camera"] as? Bool == true && (row["detail"] as! Double) > 100)
precondition((120...135).contains(row["brightness"] as! Double))
let jpeg = Data(base64Encoded: row["thumbnail"] as! String)!
let thumb = CGImageSourceCreateWithData(jpeg as CFData, nil)!
let image = CGImageSourceCreateImageAtIndex(thumb, 0, nil)!
let props = CGImageSourceCopyPropertiesAtIndex(thumb, 0, nil) as! [CFString: Any]
precondition(CGImageSourceGetType(thumb) as String? == UTType.jpeg.identifier)
precondition(image.width == 420 && image.height == 560 && image.colorSpace?.model == .rgb)
precondition(props[kCGImagePropertyGPSDictionary] == nil)
precondition(jpeg.range(of: Data("SyntheticCamera123".utf8)) == nil)
let after = try Data(contentsOf: camera)
precondition(original == after)
print("Vision review smoke checks passed")
