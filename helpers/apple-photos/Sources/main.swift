import Foundation
import Photos

struct HelperStatus: Codable {
    let platform: String
    let authorizationStatus: String
}

struct PhotoAssetRecord: Codable {
    let localIdentifier: String
    let mediaType: String
    let creationDate: String?
    let pixelWidth: Int
    let pixelHeight: Int
    let isFavorite: Bool
    let originalFilename: String?
}

func statusName(_ status: PHAuthorizationStatus) -> String {
    switch status {
    case .notDetermined: return "not_determined"
    case .restricted: return "restricted"
    case .denied: return "denied"
    case .authorized: return "authorized"
    case .limited: return "limited"
    @unknown default: return "unknown"
    }
}

func mediaTypeName(_ type: PHAssetMediaType) -> String {
    switch type {
    case .image: return "photo"
    case .video: return "video"
    case .audio: return "audio"
    case .unknown: return "unknown"
    @unknown default: return "unknown"
    }
}

func emitJSON<T: Encodable>(_ value: T) {
    let encoder = JSONEncoder()
    encoder.outputFormatting = [.prettyPrinted, .sortedKeys]
    if let data = try? encoder.encode(value), let text = String(data: data, encoding: .utf8) {
        print(text)
    }
}

let args = CommandLine.arguments
let command = args.count > 1 ? args[1] : "status"
let currentStatus = PHPhotoLibrary.authorizationStatus(for: .readWrite)

switch command {
case "status":
    emitJSON(HelperStatus(platform: "macos", authorizationStatus: statusName(currentStatus)))
case "list":
    guard currentStatus == .authorized || currentStatus == .limited else {
        fputs("PhotoKit access not granted (status=\(statusName(currentStatus))). Grant Photos permission in macOS System Settings.\n", stderr)
        exit(2)
    }
    let fetchOptions = PHFetchOptions()
    fetchOptions.sortDescriptors = [NSSortDescriptor(key: "creationDate", ascending: false)]
    let fetched = PHAsset.fetchAssets(with: fetchOptions)
    let iso = ISO8601DateFormatter()
    var records: [PhotoAssetRecord] = []
    let limit = args.count > 2 ? (Int(args[2]) ?? 500) : 500

    fetched.enumerateObjects { asset, idx, stop in
        if idx >= limit {
            stop.pointee = true
            return
        }
        let resources = PHAssetResource.assetResources(for: asset)
        let origName = resources.first?.originalFilename
        records.append(PhotoAssetRecord(
            localIdentifier: asset.localIdentifier,
            mediaType: mediaTypeName(asset.mediaType),
            creationDate: asset.creationDate.map { iso.string(from: $0) },
            pixelWidth: asset.pixelWidth,
            pixelHeight: asset.pixelHeight,
            isFavorite: asset.isFavorite,
            originalFilename: origName
        ))
    }
    emitJSON(records)
default:
    fputs("usage: homeroll-apple-photos <status|list [limit]>\n", stderr)
    exit(2)
}
