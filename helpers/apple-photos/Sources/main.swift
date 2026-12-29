import Foundation
import Photos
import CoreLocation
import AVFoundation
import ImageIO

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
    let burstIdentifier: String?
    let latitude: Double?
    let longitude: Double?
    let altitude: Double?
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
// Read metadata from exported local resources without fetching PhotoKit assets.
if command == "verify-live" {
    let pairs = try JSONDecoder().decode([[String]].self, from: FileHandle.standardInput.readDataToEndOfFile())
    var verified: [Int] = []
    for (i, paths) in pairs.enumerated() where paths.count == 2 {
        guard let image = CGImageSourceCreateWithURL(URL(fileURLWithPath: paths[0]) as CFURL, nil),
              let props = CGImageSourceCopyPropertiesAtIndex(image, 0, nil) as? [String: Any],
              let maker = props[kCGImagePropertyMakerAppleDictionary as String] as? [String: Any],
              let id = maker["17"] as? String, let stillID = UUID(uuidString: id) else { continue }
        let movie = AVURLAsset(url: URL(fileURLWithPath: paths[1]))
        guard let metadata = try? await movie.loadMetadata(for: .quickTimeMetadata),
              let identifier = metadata.first(where: { $0.identifier == .quickTimeMetadataContentIdentifier }),
              let value = try? await identifier.load(.stringValue),
              UUID(uuidString: value) == stillID else { continue }
        verified.append(i)
    }
    emitJSON(verified)
    exit(0)
}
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
        let location = asset.location.flatMap {
            $0.horizontalAccuracy >= 0 && CLLocationCoordinate2DIsValid($0.coordinate) ? $0 : nil
        }
        records.append(PhotoAssetRecord(
            localIdentifier: asset.localIdentifier,
            mediaType: mediaTypeName(asset.mediaType),
            creationDate: asset.creationDate.map { iso.string(from: $0) },
            pixelWidth: asset.pixelWidth,
            pixelHeight: asset.pixelHeight,
            isFavorite: asset.isFavorite,
            originalFilename: origName,
            burstIdentifier: asset.burstIdentifier,
            latitude: location?.coordinate.latitude,
            longitude: location?.coordinate.longitude,
            altitude: location.flatMap { $0.verticalAccuracy >= 0 && $0.altitude.isFinite ? $0.altitude : nil }
        ))
    }
    emitJSON(records)
default:
    fputs("usage: homeroll-apple-photos <status|list [limit]>\n", stderr)
    exit(2)
}
