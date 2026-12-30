// Deliberately separate from the Tauri webview: no app bridge, scripts,
// shared website data, or access to the authenticated user's credentials.
#import <AppKit/AppKit.h>
#import <WebKit/WebKit.h>

static BOOL trustedHTTPS(NSURL *url) {
    if (![url.scheme.lowercaseString isEqualToString:@"https"] || url.user || url.password ||
        (url.port && url.port.integerValue != 443)) return NO;
    NSString *host = url.host.lowercaseString;
    return [host isEqualToString:@"baidu.com"] || [host hasSuffix:@".baidu.com"] ||
           [host hasSuffix:@".baidupcs.com"] || [host hasSuffix:@".bdstatic.com"];
}

static BOOL trustedDownload(NSURL *url) {
    if ([url.scheme.lowercaseString isEqualToString:@"blob"])
        return trustedHTTPS([NSURL URLWithString:[url.absoluteString substringFromIndex:5]]);
    return trustedHTTPS(url);
}

static BOOL safeMediaName(NSString *name) {
    if (!name.length || [name hasPrefix:@"."] || [name lengthOfBytesUsingEncoding:NSUTF8StringEncoding] > 240 ||
        [name rangeOfCharacterFromSet:[NSCharacterSet characterSetWithCharactersInString:@"/\\:"]].location != NSNotFound ||
        [name rangeOfCharacterFromSet:NSCharacterSet.controlCharacterSet].location != NSNotFound) return NO;
    return [@[@"jpg",@"jpeg",@"png",@"heic",@"heif",@"avif",@"gif",@"webp",@"bmp",@"tiff",@"tif",
              @"mov",@"mp4",@"m4v",@"avi",@"mkv"] containsObject:name.pathExtension.lowercaseString];
}

// Never publish an HTML login/error page, archive or executable renamed by
// a download attribute. This checks signatures, not full decoder support.
API_AVAILABLE(macos(10.15))
static BOOL mediaHeader(NSURL *file) {
    NSFileHandle *handle = [NSFileHandle fileHandleForReadingFromURL:file error:nil];
    NSData *prefix = [handle readDataUpToLength:16 error:nil];
    [handle closeAndReturnError:nil];
    if (prefix.length < 12) return NO;
    const unsigned char *b = prefix.bytes;
    return !memcmp(b,"\xff\xd8\xff",3) || !memcmp(b,"\x89PNG\r\n\x1a\n",8) ||
           !memcmp(b,"GIF87a",6) || !memcmp(b,"GIF89a",6) || !memcmp(b,"BM",2) ||
           !memcmp(b,"II*\0",4) || !memcmp(b,"MM\0*",4) || !memcmp(b,"\x1a\x45\xdf\xa3",4) ||
           (!memcmp(b,"RIFF",4) && (!memcmp(b+8,"WEBP",4) || !memcmp(b+8,"AVI ",4))) ||
           !memcmp(b+4,"ftyp",4) || !memcmp(b+4,"moov",4) || !memcmp(b+4,"mdat",4);
}

static BOOL safeParent(NSURL *parent) {
    if (!parent.isFileURL) return NO;
    for (NSString *part in parent.URLByResolvingSymlinksInPath.pathComponents) {
        if ([@[@"photoslibrary",@"photolibrary",@"aplibrary",@"migratedphotolibrary"]
                containsObject:part.pathExtension.lowercaseString]) return NO;
    }
    return YES;
}

static void discardPartial(NSURL *partial) {
    if (partial && [NSFileManager.defaultManager fileExistsAtPath:partial.path])
        [NSFileManager.defaultManager trashItemAtURL:partial resultingItemURL:nil error:nil];
}

typedef void (*PickerCallback)(void *, int, const char *);

// WebKit owns the entire session. RollMori stores only a preference, never
// cookie contents or an inferred account identity. Each build has its own ID.
static NSUUID *yikeIdentifier(NSString *bundle) {
    if ([bundle isEqualToString:@"com.homeroll.app.dev"])
        return [[NSUUID alloc] initWithUUIDString:@"2CD0F2A3-CF25-41D3-BDBA-59067FAE421A"];
    if ([bundle isEqualToString:@"com.homeroll.app"])
        return [[NSUUID alloc] initWithUUIDString:@"6D49204F-BA84-471B-B697-092EEFC4508D"];
    return nil;
}

static NSUUID *currentYikeIdentifier(void) {
    if (@available(macOS 14.0, *)) {
        if (!getenv("HOMEROLL_VERIFY_HIDDEN"))
            return yikeIdentifier(NSBundle.mainBundle.bundleIdentifier);
    }
    return nil;
}

static NSString *const rememberKey = @"RememberYiKeWebSession";

static NSUserDefaults *yikePreferences(NSUUID *identifier) {
    return [[NSUserDefaults alloc] initWithSuiteName:
        [@"com.homeroll.yike." stringByAppendingString:identifier.UUIDString]];
}

// 0 unsupported, 1 available, 2 opted in. Reading this does not create a
// WebKit store, which must be completely released before it can be removed.
int homeroll_yike_session_status(void) {
    NSUUID *identifier = currentYikeIdentifier();
    if (!identifier) return 0;
    return [yikePreferences(identifier) boolForKey:rememberKey] ? 2 : 1;
}

static WKWebsiteDataStore *yikeStore(BOOL remember, NSUUID *identifier) {
    // Temporary sign-in must not forget a previously saved session.
    if (!remember) return WKWebsiteDataStore.nonPersistentDataStore;
    if (@available(macOS 14.0, *)) {
        if (identifier) {
            WKWebsiteDataStore *store = [WKWebsiteDataStore dataStoreForIdentifier:identifier];
            if (store) [yikePreferences(identifier) setBool:YES forKey:rememberKey];
            return store;
        }
    }
    return nil;
}

@interface RMYikeTransfer : NSObject
@property(copy) NSString *name;
@property(strong) NSURL *partial;
@property(copy) void (^decision)(NSURL *);
@end
@implementation RMYikeTransfer
@end

// Only publish counters. No access to the website, account or destination.
// Native delegates run on the main thread, but Tauri may read from any thread.
typedef struct {
    _Bool open;
    uint64_t saved, pending, failed;
} RMYikeProgress;
static RMYikeProgress lastProgress;

RMYikeProgress homeroll_yike_picker_progress(void) {
    @synchronized (RMYikeTransfer.class) { return lastProgress; }
}

API_AVAILABLE(macos(11.3))
@interface RMYikePicker : NSObject <NSWindowDelegate, WKNavigationDelegate, WKDownloadDelegate>
@property(strong) NSWindow *window;
@property(strong) WKWebView *web;
@property(strong) NSTextField *status;
@property(strong) NSButton *done;
@property(strong) NSURL *folder;
@property(strong) NSMapTable<WKDownload *, RMYikeTransfer *> *transfers;
@property NSInteger saved, failed;
@property BOOL choosing;
@property(copy) void (^finish)(NSString *);
@end

static RMYikePicker *activePicker API_AVAILABLE(macos(11.3));

@implementation RMYikePicker
- (void)publishProgress:(BOOL)open {
    RMYikeProgress progress = { open, self.saved, self.transfers.count, self.failed };
    @synchronized (RMYikeTransfer.class) { lastProgress = progress; }
}

- (BOOL)canFinish {
    return self.saved > 0 && !self.transfers.count && !self.choosing;
}

- (void)finishSelection:(id)sender {
    if ([self canFinish]) [self.window performClose:sender];
}

- (void)showWithStore:(WKWebsiteDataStore *)store {
    self.transfers = NSMapTable.strongToStrongObjectsMapTable;
    self.window = [[NSWindow alloc] initWithContentRect:NSMakeRect(0,0,1060,740)
        styleMask:NSWindowStyleMaskTitled | NSWindowStyleMaskClosable | NSWindowStyleMaskResizable
        backing:NSBackingStoreBuffered defer:NO];
    self.window.releasedWhenClosed = NO;
    self.window.delegate = self;
    self.window.title = store.persistent ? @"一刻相册 · 记住登录" : @"一刻相册 · 临时登录";
    self.window.contentMinSize = NSMakeSize(720,500);
    NSView *view = self.window.contentView;
    self.done = [NSButton buttonWithTitle:@"完成并返回" target:self action:@selector(finishSelection:)];
    self.done.frame = NSMakeRect(916,13,132,32);
    self.done.autoresizingMask = NSViewMinXMargin;
    self.done.keyEquivalent = @"\r";
    self.done.keyEquivalentModifierMask = NSEventModifierFlagCommand;
    self.done.toolTip = @"返回 RollMori 确认入库（⌘↩）";
    [view addSubview:self.done];

    self.status = [NSTextField wrappingLabelWithString:@""];
    self.status.frame = NSMakeRect(16,9,888,40);
    self.status.autoresizingMask = NSViewWidthSizable;
    [view addSubview:self.status];
    [self report:@"登录后选一张照片或一个视频，点「下载」并选择保存位置。不支持压缩包。"];

    WKWebViewConfiguration *config = [WKWebViewConfiguration new];
    config.websiteDataStore = store;
    self.web = [[WKWebView alloc] initWithFrame:NSMakeRect(0,58,1060,682) configuration:config];
    self.web.autoresizingMask = NSViewWidthSizable | NSViewHeightSizable;
    self.web.navigationDelegate = self;
    self.web.allowsBackForwardNavigationGestures = YES;
    [view addSubview:self.web];
    [self.window center];
    [self.window makeKeyAndOrderFront:nil];
    [self.web loadRequest:[NSURLRequest requestWithURL:[NSURL URLWithString:@"https://photo.baidu.com/"]]];
}

- (void)report:(NSString *)message {
    if (!self.finish) return;
    [self publishProgress:YES];
    self.done.enabled = [self canFinish];
    self.status.stringValue = [NSString stringWithFormat:@"已保存 %ld · 下载中 %ld · 失败 %ld\n%@",
        (long)self.saved, (long)self.transfers.count, (long)self.failed, message];
}

- (void)webView:(WKWebView *)web decidePolicyForNavigationAction:(WKNavigationAction *)action
 decisionHandler:(void (^)(WKNavigationActionPolicy))decide {
    NSURL *url = action.request.URL;
    if (trustedDownload(url) && (action.shouldPerformDownload || [url.scheme isEqualToString:@"blob"])) {
        decide(WKNavigationActionPolicyDownload);
    } else if (trustedHTTPS(url)) {
        if (!action.targetFrame) {
            decide(WKNavigationActionPolicyCancel);
            [web loadRequest:action.request];
        } else {
            decide(WKNavigationActionPolicyAllow);
        }
    } else if ([url.absoluteString isEqualToString:@"about:blank"] && action.targetFrame && !action.targetFrame.mainFrame) {
        decide(WKNavigationActionPolicyAllow);
    } else {
        decide(WKNavigationActionPolicyCancel);
    }
}

- (void)webView:(WKWebView *)web decidePolicyForNavigationResponse:(WKNavigationResponse *)nav
 decisionHandler:(void (^)(WKNavigationResponsePolicy))decide {
    NSURLResponse *response = nav.response;
    if (!trustedDownload(response.URL)) {
        decide(WKNavigationResponsePolicyCancel);
        return;
    }
    NSString *disposition = nil;
    if ([response isKindOfClass:NSHTTPURLResponse.class])
        disposition = [(NSHTTPURLResponse *)response valueForHTTPHeaderField:@"Content-Disposition"];
    BOOL download = [disposition.lowercaseString hasPrefix:@"attachment"] || !nav.canShowMIMEType ||
        (nav.forMainFrame && [response.URL.host.lowercaseString hasSuffix:@".baidupcs.com"] &&
         safeMediaName(response.suggestedFilename));
    decide(download ? WKNavigationResponsePolicyDownload : WKNavigationResponsePolicyAllow);
}

- (void)webView:(WKWebView *)web didFailProvisionalNavigation:(WKNavigation *)navigation withError:(NSError *)error {
    if (error.code != NSURLErrorCancelled && error.code != 102)
        [self report:@"一刻官网加载失败，请检查网络后关闭重试。"];
}

- (void)track:(WKDownload *)download {
    [self.transfers setObject:[RMYikeTransfer new] forKey:download];
    download.delegate = self;
    [self report:@"请等待下载完成，再点「完成并返回」。"];
}

- (void)webView:(WKWebView *)web navigationAction:(WKNavigationAction *)action didBecomeDownload:(WKDownload *)download {
    [self track:download];
}
- (void)webView:(WKWebView *)web navigationResponse:(WKNavigationResponse *)response didBecomeDownload:(WKDownload *)download {
    [self track:download];
}

- (void)download:(WKDownload *)download willPerformHTTPRedirection:(NSHTTPURLResponse *)response
      newRequest:(NSURLRequest *)request decisionHandler:(void (^)(WKDownloadRedirectPolicy))decide {
    decide(trustedHTTPS(request.URL) ? WKDownloadRedirectPolicyAllow : WKDownloadRedirectPolicyCancel);
}

- (void)resolve:(WKDownload *)download {
    RMYikeTransfer *transfer = [self.transfers objectForKey:download];
    if (!transfer.decision) return;
    void (^decision)(NSURL *) = transfer.decision;
    transfer.decision = nil;
    if (self.folder) {
        NSString *part = [NSString stringWithFormat:@".%@.part", NSUUID.UUID.UUIDString];
        transfer.partial = [self.folder URLByAppendingPathComponent:part];
    } else {
        [self.transfers removeObjectForKey:download];
    }
    decision(transfer.partial);
}

- (void)download:(WKDownload *)download decideDestinationUsingResponse:(NSURLResponse *)response
 suggestedFilename:(NSString *)name completionHandler:(void (^)(NSURL *))decide {
    RMYikeTransfer *transfer = [self.transfers objectForKey:download];
    if (!transfer || !trustedDownload(response.URL) || !safeMediaName(name)) {
        [self.transfers removeObjectForKey:download];
        self.failed++;
        [self report:@"仅支持照片和视频。若网站打包为 ZIP，请改为单项下载。"];
        decide(nil);
        return;
    }
    transfer.name = name;
    transfer.decision = decide;
    if (self.folder) { [self resolve:download]; return; }
    if (self.choosing) return;
    self.choosing = YES;
    NSOpenPanel *panel = NSOpenPanel.openPanel;
    panel.canChooseDirectories = YES;
    panel.canChooseFiles = NO;
    panel.canCreateDirectories = YES;
    panel.prompt = @"确认下载";
    panel.message = @"将在所选位置新建独立文件夹，保存本次一刻相册窗口下载的照片和视频。";
    [panel beginSheetModalForWindow:self.window completionHandler:^(NSModalResponse result) {
        if (!self.finish) return;
        self.choosing = NO;
        NSString *message = @"已取消下载。";
        if (result == NSModalResponseOK) {
            NSString *leaf = [@"一刻相册-" stringByAppendingString:NSUUID.UUID.UUIDString];
            NSURL *folder = [panel.URL URLByAppendingPathComponent:leaf isDirectory:YES];
            if (safeParent(panel.URL) && [NSFileManager.defaultManager createDirectoryAtURL:folder withIntermediateDirectories:NO
                    attributes:@{NSFilePosixPermissions:@0700} error:nil]) {
                self.folder = folder;
                message = @"请等待下载完成，再点「完成并返回」。";
            } else {
                self.failed++;
                message = @"无法创建下载文件夹，请重试并选择其他位置。";
            }
        }
        for (WKDownload *item in self.transfers.keyEnumerator.allObjects) [self resolve:item];
        [self report:message];
    }];
}

- (void)downloadDidFinish:(WKDownload *)download {
    RMYikeTransfer *transfer = [self.transfers objectForKey:download];
    [self.transfers removeObjectForKey:download];
    if (!transfer.partial) return;
    NSFileManager *fm = NSFileManager.defaultManager;
    NSURL *target = [self.folder URLByAppendingPathComponent:transfer.name];
    if ([fm fileExistsAtPath:target.path])
        target = [self.folder URLByAppendingPathComponent:[NSString stringWithFormat:@"%@-%@.%@",
            transfer.name.stringByDeletingPathExtension,[NSUUID.UUID.UUIDString substringToIndex:8],transfer.name.pathExtension]];
    if (mediaHeader(transfer.partial) && [fm moveItemAtURL:transfer.partial toURL:target error:nil]) {
        self.saved++;
        [self report:@"可继续选图，或点「完成并返回」到 RollMori 确认入库。"];
    } else {
        self.failed++;
        discardPartial(transfer.partial);
        [self report:@"文件格式不支持或保存失败，请重试。"];
    }
}

- (void)download:(WKDownload *)download didFailWithError:(NSError *)error resumeData:(NSData *)resumeData {
    RMYikeTransfer *transfer = [self.transfers objectForKey:download];
    if (!transfer) return;
    if (transfer.decision) transfer.decision(nil);
    discardPartial(transfer.partial);
    [self.transfers removeObjectForKey:download];
    self.failed++;
    [self report:@"下载失败，请重试。"];
}

- (BOOL)windowShouldClose:(NSWindow *)sender {
    if (!self.transfers.count) return YES;
    NSAlert *alert = [NSAlert new];
    alert.messageText = @"还有下载未完成";
    alert.informativeText = @"停止后仅返回已经下载完成的照片和视频。";
    [alert addButtonWithTitle:@"继续下载"];
    [alert addButtonWithTitle:@"停止并关闭"];
    [alert beginSheetModalForWindow:sender completionHandler:^(NSModalResponse result) {
        if (result == NSAlertSecondButtonReturn) [sender close];
    }];
    return NO;
}

- (void)windowWillClose:(NSNotification *)note {
    self.web.navigationDelegate = nil;
    [self.web stopLoading];
    [self.web removeFromSuperview];
    self.web = nil;
    for (WKDownload *item in self.transfers.keyEnumerator.allObjects) {
        item.delegate = nil;
        RMYikeTransfer *transfer = [self.transfers objectForKey:item];
        if (transfer.decision) transfer.decision(nil);
        else [item cancel:^(NSData * __unused data) { discardPartial(transfer.partial); }];
    }
    [self.transfers removeAllObjects];
    [self publishProgress:NO];
    self.finish(self.saved ? self.folder.path : @"");
    self.finish = nil;
    activePicker = nil;
}
@end

// Picker and erase requests are serialized on the main queue. Do not open
// another store until WebKit confirms that the previous one has been removed.
static BOOL forgettingYike;

static void finishYikeRemoval(NSUUID *identifier, NSError *error, void *ctx, PickerCallback cb) {
    forgettingYike = NO;
    if (error) {
        cb(ctx, 0, "无法清除一刻相册登录资料，请关闭窗口后重试。");
        return;
    }
    [yikePreferences(identifier) removeObjectForKey:rememberKey];
    cb(ctx, 1, "");
}

API_AVAILABLE(macos(14.0))
static void forgetYikeStore(NSUUID *identifier, void *ctx, PickerCallback cb) {
    if (!identifier) {
        cb(ctx, 0, "当前版本不支持记住登录。");
        return;
    }
    if (activePicker || forgettingYike) {
        cb(ctx, 0, "请先关闭一刻相册窗口，等待当前操作结束。");
        return;
    }
    forgettingYike = YES;
    [WKWebsiteDataStore removeDataStoreForIdentifier:identifier completionHandler:^(NSError *error) {
        finishYikeRemoval(identifier, error, ctx, cb);
    }];
}

void homeroll_yike_forget_session(int confirm, void *ctx, PickerCallback cb) {
    if (!confirm) {
        cb(ctx, 0, "请先确认清除一刻相册登录资料。");
        return;
    }
    if (@available(macOS 14.0, *)) {
        dispatch_async(dispatch_get_main_queue(), ^{
            forgetYikeStore(currentYikeIdentifier(), ctx, cb);
        });
    } else {
        cb(ctx, 0, "记住登录需要 macOS 14 或更高版本。");
    }
}

void homeroll_yike_picker(int remember, void *ctx, PickerCallback cb) {
    if (@available(macOS 11.3, *)) {
        dispatch_async(dispatch_get_main_queue(), ^{
            if (getenv("HOMEROLL_VERIFY_HIDDEN") || forgettingYike) {
                cb(ctx, 0, "当前无法打开一刻相册窗口，请稍后再试。");
                return;
            }
            if (activePicker) {
                [activePicker.window makeKeyAndOrderFront:nil];
                cb(ctx, 0, "一刻相册窗口已打开");
                return;
            }
            WKWebsiteDataStore *store = yikeStore(remember != 0, currentYikeIdentifier());
            if (!store) {
                cb(ctx, 0, "当前版本不支持记住登录，请使用临时登录。");
                return;
            }
            activePicker = [RMYikePicker new];
            activePicker.finish = ^(NSString *path) { cb(ctx, 1, path.UTF8String); };
            [activePicker showWithStore:store];
        });
    } else {
        cb(ctx, 0, "当前系统不支持一刻相册在线下载，请升级 macOS。");
    }
}
