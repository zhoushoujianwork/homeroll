#import <AppKit/AppKit.h>
#import <WebKit/WebKit.h>

void homeroll_disable_restoration(void) {
    @autoreleasepool {
        [NSUserDefaults.standardUserDefaults registerDefaults:@{
            @"ApplePersistenceIgnoreState": @YES,
            @"NSQuitAlwaysKeepsWindows": @NO
        }];
    }
}

// Called during Tauri setup on the AppKit main thread. Keep the resizable
// style so the green button uses standard desktop zoom and restore.
void homeroll_configure_window(void *window_ptr) {
    NSWindow *window = (__bridge NSWindow *)window_ptr;
    if (NSApp.activationPolicy == NSApplicationActivationPolicyProhibited) {
        window.restorable = NO;
    }
    NSWindowCollectionBehavior behavior = window.collectionBehavior;
    behavior &= ~(NSWindowCollectionBehaviorFullScreenPrimary |
                  NSWindowCollectionBehaviorFullScreenAuxiliary |
                  NSWindowCollectionBehaviorFullScreenAllowsTiling);
    window.collectionBehavior = behavior | NSWindowCollectionBehaviorFullScreenNone |
                                NSWindowCollectionBehaviorFullScreenDisallowsTiling;
}

typedef void (*HomeRollCaptureCallback)(void *ctx, int ok, int width, int height, const char *err_msg);

void homeroll_capture_wkwebview(void *wkwebview_ptr, const char *out_path, void *ctx, HomeRollCaptureCallback cb) {
    if (wkwebview_ptr == NULL || out_path == NULL) {
        cb(ctx, 0, 0, 0, "null webview or output path");
        return;
    }
    WKWebView *webView = (__bridge WKWebView *)wkwebview_ptr;
    NSString *path = [NSString stringWithUTF8String:out_path];
    dispatch_async(dispatch_get_main_queue(), ^{
        [webView layoutSubtreeIfNeeded];
        [webView takeSnapshotWithConfiguration:nil completionHandler:^(NSImage * _Nullable image, NSError * _Nullable error) {
            if (error != nil || image == nil) {
                const char *msg = error ? [[error localizedDescription] UTF8String] : "snapshot returned nil image";
                cb(ctx, 0, 0, 0, msg ? msg : "snapshot error");
                return;
            }
            NSData *tiff = [image TIFFRepresentation];
            NSBitmapImageRep *rep = tiff ? [NSBitmapImageRep imageRepWithData:tiff] : nil;
            NSData *png = rep ? [rep representationUsingType:NSBitmapImageFileTypePNG properties:@{}] : nil;
            if (png == nil) {
                cb(ctx, 0, 0, 0, "failed to encode snapshot as PNG");
                return;
            }
            NSError *writeErr = nil;
            if (![png writeToFile:path options:NSDataWritingAtomic error:&writeErr]) {
                const char *msg = writeErr ? [[writeErr localizedDescription] UTF8String] : "failed to write PNG";
                cb(ctx, 0, 0, 0, msg ? msg : "write error");
                return;
            }
            cb(ctx, 1, (int)rep.pixelsWide, (int)rep.pixelsHigh, "");
        }];
    });
}
