#import <AppKit/AppKit.h>
#import <Photos/Photos.h>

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

                [items addObject:@{
                    @"localIdentifier": asset.localIdentifier ?: @"",
                    @"mediaType": mt,
                    @"creationDate": created,
                    @"pixelWidth": @(asset.pixelWidth),
                    @"pixelHeight": @(asset.pixelHeight),
                    @"isFavorite": @(asset.isFavorite),
                    @"originalFilename": origName
                }];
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
    opts.deliveryMode = PHImageRequestOptionsDeliveryModeFastFormat;
    opts.resizeMode = PHImageRequestOptionsResizeModeFast;
    opts.networkAccessAllowed = NO;
    opts.synchronous = NO;

    CGFloat side = max_px > 0 ? (CGFloat)max_px : 360.0;
    __block BOOL done = NO;
    [[PHImageManager defaultManager] requestImageForAsset:asset
                                               targetSize:CGSizeMake(side, side)
                                              contentMode:PHImageContentModeAspectFill
                                                  options:opts
                                            resultHandler:^(NSImage * _Nullable image, NSDictionary * _Nullable info) {
        if (done) return;
        done = YES;
        if (image == nil) {
            cb(ctx, 0, "no local thumbnail available");
            return;
        }
        NSData *tiff = [image TIFFRepresentation];
        NSBitmapImageRep *rep = tiff ? [NSBitmapImageRep imageRepWithData:tiff] : nil;
        NSData *jpeg = rep ? [rep representationUsingType:NSBitmapImageFileTypeJPEG properties:@{NSImageCompressionFactor: @(0.78)}] : nil;
        if (jpeg == nil) {
            cb(ctx, 0, "failed to encode jpeg");
            return;
        }
        NSString *b64 = [jpeg base64EncodedStringWithOptions:0];
        cb(ctx, 1, [b64 UTF8String]);
    }];
}
