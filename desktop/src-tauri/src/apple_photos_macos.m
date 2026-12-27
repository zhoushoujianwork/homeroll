#import <AppKit/AppKit.h>
#import <AVFoundation/AVFoundation.h>
#import <Photos/Photos.h>
#import <CoreLocation/CoreLocation.h>

typedef void (*HomeRollStringCallback)(void *ctx, int ok, const char *payload);

static const char *status_to_cstr(PHAuthorizationStatus st) {
    switch (st) {
        case PHAuthorizationStatusNotDetermined: return "not_determined";
        case PHAuthorizationStatusRestricted: return "restricted";
        case PHAuthorizationStatusDenied: return "denied";
        case PHAuthorizationStatusAuthorized: return "authorized";
        case PHAuthorizationStatusLimited: return "limited";
        default: return "unknown";
    }
}

const char *homeroll_photos_status_cstr(void) {
    PHAuthorizationStatus st = [PHPhotoLibrary authorizationStatusForAccessLevel:PHAccessLevelReadWrite];
    return status_to_cstr(st);
}

void homeroll_open_photos_privacy_settings(void) {
    dispatch_async(dispatch_get_main_queue(), ^{
        NSURL *url = [NSURL URLWithString:@"x-apple.systempreferences:com.apple.preference.security?Privacy_Photos"];
        if (url != nil) {
            [[NSWorkspace sharedWorkspace] openURL:url];
        }
    });
}

void homeroll_open_privacy_pane(const char *pane_cstr) {
    NSString *pane = (pane_cstr != NULL && pane_cstr[0] != '\0')
        ? [NSString stringWithUTF8String:pane_cstr]
        : @"Privacy_Photos";
    dispatch_async(dispatch_get_main_queue(), ^{
        NSString *urlStr = [NSString stringWithFormat:@"x-apple.systempreferences:com.apple.preference.security?%@", pane];
        NSURL *url = [NSURL URLWithString:urlStr];
        if (url != nil) {
            [[NSWorkspace sharedWorkspace] openURL:url];
        }
    });
}

void homeroll_photos_request_auth(void *ctx, HomeRollStringCallback cb) {
    PHAuthorizationStatus st = [PHPhotoLibrary authorizationStatusForAccessLevel:PHAccessLevelReadWrite];
    if (st != PHAuthorizationStatusNotDetermined) {
        cb(ctx, 1, status_to_cstr(st));
        return;
    }
    [PHPhotoLibrary requestAuthorizationForAccessLevel:PHAccessLevelReadWrite handler:^(PHAuthorizationStatus newStatus) {
        cb(ctx, 1, status_to_cstr(newStatus));
    }];
}

static void fetch_and_return_assets(int limit, void *ctx, HomeRollStringCallback cb) {
    dispatch_async(dispatch_get_global_queue(QOS_CLASS_USER_INITIATED, 0), ^{
        @autoreleasepool {
            PHFetchOptions *opts = [[PHFetchOptions alloc] init];
            opts.sortDescriptors = @[ [NSSortDescriptor sortDescriptorWithKey:@"creationDate" ascending:NO] ];
            PHFetchResult<PHAsset *> *res = [PHAsset fetchAssetsWithOptions:opts];

            NSISO8601DateFormatter *iso = [[NSISO8601DateFormatter alloc] init];
            NSMutableArray *items = [NSMutableArray array];
            NSUInteger cap = (limit > 0) ? (NSUInteger)limit : 2000;
            NSUInteger total = res.count;
            NSUInteger count = total < cap ? total : cap;

            for (NSUInteger i = 0; i < count; i++) {
                PHAsset *asset = [res objectAtIndex:i];
                NSString *mt = @"unknown";
                if (asset.mediaType == PHAssetMediaTypeImage) mt = @"photo";
                else if (asset.mediaType == PHAssetMediaTypeVideo) mt = @"video";
                else if (asset.mediaType == PHAssetMediaTypeAudio) mt = @"audio";

                NSArray<PHAssetResource *> *resources = [PHAssetResource assetResourcesForAsset:asset];
                NSString *origName = resources.firstObject.originalFilename ?: @"";
                NSString *created = asset.creationDate ? [iso stringFromDate:asset.creationDate] : @"";

                NSMutableDictionary *record = [@{
                    @"localIdentifier": asset.localIdentifier ?: @"",
                    @"mediaType": mt,
                    @"creationDate": created,
                    @"pixelWidth": @(asset.pixelWidth),
                    @"pixelHeight": @(asset.pixelHeight),
                    @"isFavorite": @(asset.isFavorite),
                    @"originalFilename": origName,
                    @"burstIdentifier": asset.burstIdentifier ?: @""
                } mutableCopy];
                CLLocation *location = asset.location;
                if (location && CLLocationCoordinate2DIsValid(location.coordinate) && location.horizontalAccuracy >= 0) {
                    record[@"latitude"] = @(location.coordinate.latitude);
                    record[@"longitude"] = @(location.coordinate.longitude);
                    if (location.verticalAccuracy >= 0 && isfinite(location.altitude)) {
                        record[@"altitude"] = @(location.altitude);
                    }
                }
                [items addObject:record];
            }

            NSError *jsonErr = nil;
            NSData *data = [NSJSONSerialization dataWithJSONObject:items options:0 error:&jsonErr];
            if (data == nil) {
                const char *msg = jsonErr ? [[jsonErr localizedDescription] UTF8String] : "json serialize failed";
                cb(ctx, 0, msg ? msg : "json error");
                return;
            }
            NSString *jsonStr = [[NSString alloc] initWithData:data encoding:NSUTF8StringEncoding];
            cb(ctx, 1, [jsonStr UTF8String]);
        }
    });
}

void homeroll_photos_authorize_and_list(int limit, void *ctx, HomeRollStringCallback cb) {
    PHAuthorizationStatus st = [PHPhotoLibrary authorizationStatusForAccessLevel:PHAccessLevelReadWrite];
    if (st == PHAuthorizationStatusAuthorized || st == PHAuthorizationStatusLimited) {
        fetch_and_return_assets(limit, ctx, cb);
        return;
    }
    if (st == PHAuthorizationStatusNotDetermined) {
        [PHPhotoLibrary requestAuthorizationForAccessLevel:PHAccessLevelReadWrite handler:^(PHAuthorizationStatus newStatus) {
            if (newStatus == PHAuthorizationStatusAuthorized || newStatus == PHAuthorizationStatusLimited) {
                fetch_and_return_assets(limit, ctx, cb);
            } else {
                NSString *msg = [NSString stringWithFormat:@"status:%s", status_to_cstr(newStatus)];
                cb(ctx, 0, [msg UTF8String]);
            }
        }];
        return;
    }
    NSString *msg = [NSString stringWithFormat:@"status:%s", status_to_cstr(st)];
    cb(ctx, 0, [msg UTF8String]);
}

void homeroll_photos_thumbnail_b64(const char *local_id_cstr, int max_px, void *ctx, HomeRollStringCallback cb) {
    if (local_id_cstr == NULL) {
        cb(ctx, 0, "empty localIdentifier");
        return;
    }
    NSString *localId = [NSString stringWithUTF8String:local_id_cstr];
    PHAuthorizationStatus st = [PHPhotoLibrary authorizationStatusForAccessLevel:PHAccessLevelReadWrite];
    if (st != PHAuthorizationStatusAuthorized && st != PHAuthorizationStatusLimited) {
        cb(ctx, 0, "photos permission not granted");
        return;
    }
    PHFetchResult<PHAsset *> *found = [PHAsset fetchAssetsWithLocalIdentifiers:@[localId] options:nil];
    PHAsset *asset = found.firstObject;
    if (asset == nil) {
        cb(ctx, 0, "asset not found");
        return;
    }
    PHImageRequestOptions *opts = [[PHImageRequestOptions alloc] init];
    opts.deliveryMode = PHImageRequestOptionsDeliveryModeHighQualityFormat;
    opts.resizeMode = PHImageRequestOptionsResizeModeExact;
    opts.networkAccessAllowed = YES;
    opts.synchronous = NO;

    CGFloat side = max_px > 0 ? (CGFloat)max_px : 480.0;
    PHImageContentMode mode = (side >= 1000.0) ? PHImageContentModeAspectFit : PHImageContentModeAspectFill;
    __block BOOL done = NO;
    [[PHImageManager defaultManager] requestImageForAsset:asset
                                               targetSize:CGSizeMake(side, side)
                                              contentMode:mode
                                                  options:opts
                                            resultHandler:^(NSImage * _Nullable image, NSDictionary * _Nullable info) {
        if ([info[PHImageResultIsDegradedKey] boolValue]) {
            return;
        }
        if (done) return;
        done = YES;
        if (image == nil) {
            cb(ctx, 0, "no local thumbnail available");
            return;
        }
        // Encode crisp JPEG on a background worker queue so WKWebView main thread never stalls.
        dispatch_async(dispatch_get_global_queue(QOS_CLASS_USER_INITIATED, 0), ^{
            @autoreleasepool {
                NSData *tiff = [image TIFFRepresentation];
                NSBitmapImageRep *rep = tiff ? [NSBitmapImageRep imageRepWithData:tiff] : nil;
                CGFloat quality = (side >= 1000.0) ? 0.88 : 0.84;
                NSData *jpeg = rep ? [rep representationUsingType:NSBitmapImageFileTypeJPEG properties:@{NSImageCompressionFactor: @(quality)}] : nil;
                if (jpeg == nil) {
                    cb(ctx, 0, "failed to encode jpeg");
                    return;
                }
                NSString *b64 = [jpeg base64EncodedStringWithOptions:0];
                cb(ctx, 1, [b64 UTF8String]);
            }
        });
    }];
}

static NSString *sanitize_video_cache_key(NSString *localId) {
    NSCharacterSet *allowed = [NSCharacterSet characterSetWithCharactersInString:@"ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_"];
    NSMutableString *sanitized = [NSMutableString stringWithCapacity:localId.length];
    for (NSUInteger i = 0; i < localId.length; i++) {
        unichar ch = [localId characterAtIndex:i];
        if ([allowed characterIsMember:ch]) {
            [sanitized appendFormat:@"%C", ch];
        } else {
            [sanitized appendString:@"_"];
        }
    }
    if (sanitized.length == 0) {
        [sanitized appendString:@"video"];
    }
    return sanitized;
}

static void export_avasset_to_cache(AVAsset *avAsset,
                                    NSString *outPath,
                                    NSString *presetName,
                                    BOOL allowFallback,
                                    void *ctx,
                                    HomeRollStringCallback cb) {
    AVAssetExportSession *exporter = [AVAssetExportSession exportSessionWithAsset:avAsset presetName:presetName];
    if (exporter == nil) {
        if (allowFallback) {
            export_avasset_to_cache(avAsset, outPath, AVAssetExportPresetHighestQuality, NO, ctx, cb);
            return;
        }
        cb(ctx, 0, "failed to create video export session");
        return;
    }

    NSString *tmpPath = [NSString stringWithFormat:@"%@.%@.tmp.mov", outPath, [[NSUUID UUID] UUIDString]];
    NSFileManager *fm = [NSFileManager defaultManager];
    [fm removeItemAtPath:tmpPath error:nil];

    exporter.outputURL = [NSURL fileURLWithPath:tmpPath];
    NSArray<AVFileType> *supported = exporter.supportedFileTypes;
    if ([supported containsObject:AVFileTypeQuickTimeMovie]) {
        exporter.outputFileType = AVFileTypeQuickTimeMovie;
    } else if ([supported containsObject:AVFileTypeMPEG4]) {
        exporter.outputFileType = AVFileTypeMPEG4;
    } else if (supported.count > 0) {
        exporter.outputFileType = supported.firstObject;
    } else {
        exporter.outputFileType = AVFileTypeQuickTimeMovie;
    }

    [exporter exportAsynchronouslyWithCompletionHandler:^{
        @autoreleasepool {
            if (exporter.status == AVAssetExportSessionStatusCompleted) {
                NSDictionary *tmpAttrs = [fm attributesOfItemAtPath:tmpPath error:nil];
                if (tmpAttrs != nil && [tmpAttrs fileSize] > 0) {
                    NSDictionary *existingAttrs = [fm attributesOfItemAtPath:outPath error:nil];
                    if (existingAttrs != nil && [existingAttrs fileSize] > 0) {
                        [fm removeItemAtPath:tmpPath error:nil];
                        cb(ctx, 1, [outPath UTF8String]);
                        return;
                    }
                    [fm removeItemAtPath:outPath error:nil];
                    NSError *moveErr = nil;
                    if ([fm moveItemAtPath:tmpPath toPath:outPath error:&moveErr]) {
                        cb(ctx, 1, [outPath UTF8String]);
                        return;
                    }
                    // Fallback to returning tmpPath if rename raced with another process
                    cb(ctx, 1, [tmpPath UTF8String]);
                    return;
                }
            }
            [fm removeItemAtPath:tmpPath error:nil];
            if (allowFallback) {
                export_avasset_to_cache(avAsset, outPath, AVAssetExportPresetHighestQuality, NO, ctx, cb);
                return;
            }
            NSError *expErr = exporter.error;
            const char *msg = expErr ? [[expErr localizedDescription] UTF8String] : "failed to export video asset";
            cb(ctx, 0, msg ? msg : "failed to export video asset");
        }
    }];
}

void homeroll_photos_video_path(const char *local_id_cstr, void *ctx, HomeRollStringCallback cb) {
    if (local_id_cstr == NULL || local_id_cstr[0] == '\0') {
        cb(ctx, 0, "empty localIdentifier");
        return;
    }
    PHAuthorizationStatus st = [PHPhotoLibrary authorizationStatusForAccessLevel:PHAccessLevelReadWrite];
    if (st != PHAuthorizationStatusAuthorized && st != PHAuthorizationStatusLimited) {
        cb(ctx, 0, "photos permission not granted");
        return;
    }
    NSString *localId = [NSString stringWithUTF8String:local_id_cstr];
    if (localId == nil || localId.length == 0) {
        cb(ctx, 0, "invalid localIdentifier");
        return;
    }
    PHFetchResult<PHAsset *> *found = [PHAsset fetchAssetsWithLocalIdentifiers:@[localId] options:nil];
    PHAsset *asset = found.firstObject;
    if (asset == nil) {
        cb(ctx, 0, "asset not found");
        return;
    }

    PHVideoRequestOptions *opts = [[PHVideoRequestOptions alloc] init];
    opts.networkAccessAllowed = YES;
    opts.deliveryMode = PHVideoRequestOptionsDeliveryModeAutomatic;
    opts.version = PHVideoRequestOptionsVersionCurrent;

    NSObject *lock = [[NSObject alloc] init];
    __block BOOL done = NO;
    [[PHImageManager defaultManager] requestAVAssetForVideo:asset
                                                    options:opts
                                              resultHandler:^(AVAsset * _Nullable avAsset, AVAudioMix * _Nullable audioMix, NSDictionary * _Nullable info) {
        (void)audioMix;
        @synchronized(lock) {
            if (done) return;
            done = YES;
        }
        @autoreleasepool {
            if ([avAsset isKindOfClass:[AVURLAsset class]]) {
                NSURL *url = ((AVURLAsset *)avAsset).URL;
                if (url.path != nil && url.path.length > 0) {
                    cb(ctx, 1, [url.path UTF8String]);
                    return;
                }
            }
            if (avAsset != nil) {
                NSString *cacheDir = [NSHomeDirectory() stringByAppendingPathComponent:@".homeroll/cache/videos"];
                NSFileManager *fm = [NSFileManager defaultManager];
                NSError *dirErr = nil;
                if (![fm createDirectoryAtPath:cacheDir withIntermediateDirectories:YES attributes:nil error:&dirErr]) {
                    const char *msg = dirErr ? [[dirErr localizedDescription] UTF8String] : "failed to create video cache directory";
                    cb(ctx, 0, msg ? msg : "failed to create video cache directory");
                    return;
                }
                NSString *sanitized = sanitize_video_cache_key(localId);
                NSString *outPath = [cacheDir stringByAppendingPathComponent:[NSString stringWithFormat:@"%@.mov", sanitized]];
                NSDictionary *attrs = [fm attributesOfItemAtPath:outPath error:nil];
                if (attrs != nil && [attrs fileSize] > 0) {
                    cb(ctx, 1, [outPath UTF8String]);
                    return;
                }
                export_avasset_to_cache(avAsset, outPath, AVAssetExportPresetPassthrough, YES, ctx, cb);
                return;
            }
            NSError *err = info[PHImageErrorKey];
            const char *msg = err ? [[err localizedDescription] UTF8String] : "video asset unavailable locally";
            cb(ctx, 0, msg ? msg : "video asset unavailable locally");
        }
    }];
}

void homeroll_pick_folders(int allow_multiple, int allow_create, const char *message_cstr, void *ctx, HomeRollStringCallback cb) {
    NSString *msg = (message_cstr != NULL && message_cstr[0] != '\0')
        ? [NSString stringWithUTF8String:message_cstr]
        : @"选择包含照片或导出的文件夹（HomeRoll 仅只读扫描）";
    dispatch_async(dispatch_get_main_queue(), ^{
        @autoreleasepool {
            NSOpenPanel *panel = [NSOpenPanel openPanel];
            panel.canChooseFiles = NO;
            panel.canChooseDirectories = YES;
            panel.allowsMultipleSelection = (allow_multiple != 0);
            panel.canCreateDirectories = (allow_create != 0);
            panel.resolvesAliases = YES;
            panel.prompt = @"选择目录";
            panel.message = msg;

            NSModalResponse resp = [panel runModal];
            NSMutableArray<NSString *> *paths = [NSMutableArray array];
            if (resp == NSModalResponseOK) {
                for (NSURL *url in panel.URLs) {
                    if (url.path != nil && url.path.length > 0) {
                        [paths addObject:url.path];
                    }
                }
            }
            NSError *jsonErr = nil;
            NSData *data = [NSJSONSerialization dataWithJSONObject:paths options:0 error:&jsonErr];
            if (data == nil) {
                const char *errText = jsonErr ? [[jsonErr localizedDescription] UTF8String] : "json serialize failed";
                cb(ctx, 0, errText ? errText : "json error");
                return;
            }
            NSString *jsonStr = [[NSString alloc] initWithData:data encoding:NSUTF8StringEncoding];
            cb(ctx, 1, [jsonStr UTF8String]);
        }
    });
}
