// From desktop/src-tauri: clang -fobjc-arc tests/yike_picker_test.m -framework AppKit -framework WebKit -framework Foundation -o /tmp/yike_test && /tmp/yike_test
#import "../src/yike_picker.m"
#include <assert.h>

// Exercise target/action and enabled state without creating a visible window.
@interface TestControls : NSObject
@property BOOL enabled, closed;
@end
@implementation TestControls
- (void)performClose:(id)sender { self.closed = YES; }
@end

static void assertProgress(BOOL open, uint64_t saved, uint64_t pending, uint64_t failed) {
    RMYikeProgress value = homeroll_yike_picker_progress();
    assert(value.open == open && value.saved == saved && value.pending == pending && value.failed == failed);
}

static void recordResult(void *ctx, int ok, const char *message) {
    assert(message);
    *(int *)ctx = ok;
}

static void testSessions(void) {
    NSUUID *dev = yikeIdentifier(@"com.homeroll.app.dev");
    NSUUID *release = yikeIdentifier(@"com.homeroll.app");
    assert(dev && release && ![dev isEqual:release]);
    assert([dev isEqual:yikeIdentifier(@"com.homeroll.app.dev")]);
    assert(!yikeIdentifier(@"com.homeroll.app.dev.verify.fixture"));
    assert(!yikeStore(YES, nil));
    int result = -1;
    homeroll_yike_forget_session(0, &result, recordResult);
    assert(result == 0 && !forgettingYike);

    // Never instantiate a real profile or write to either application suite.
    NSUUID *isolated = NSUUID.UUID;
    NSUserDefaults *prefs = yikePreferences(isolated);
    [prefs setBool:YES forKey:rememberKey];
    if (@available(macOS 14.0, *)) {
        activePicker = [RMYikePicker new];
        result = -1;
        forgetYikeStore(isolated, &result, recordResult);
        assert(result == 0 && [prefs boolForKey:rememberKey]);
        activePicker = nil;
        forgettingYike = YES;
        result = -1;
        forgetYikeStore(isolated, &result, recordResult);
        assert(result == 0 && forgettingYike);
    }
    NSError *error = [NSError errorWithDomain:@"test" code:1 userInfo:nil];
    finishYikeRemoval(isolated, error, &result, recordResult);
    assert(!forgettingYike && result == 0 && [prefs boolForKey:rememberKey]);
    finishYikeRemoval(isolated, nil, &result, recordResult);
    assert(result == 1 && ![prefs boolForKey:rememberKey]);
}

// Optional real WebKit round trip with a random ID. No window or network.
API_AVAILABLE(macos(14.0))
static void testWebKit(void) {
    [NSApplication sharedApplication];
    [NSApp setActivationPolicy:NSApplicationActivationPolicyProhibited];
    NSUUID *isolated = NSUUID.UUID;
    @autoreleasepool {
        WKWebsiteDataStore *persistent = yikeStore(YES, isolated);
        assert(persistent.persistent && [persistent.identifier isEqual:isolated]);
        WKWebsiteDataStore *temporary = yikeStore(NO, isolated);
        assert(temporary && !temporary.persistent && !temporary.identifier);
        assert([yikePreferences(isolated) boolForKey:rememberKey]);
    }
    int result = -1;
    forgetYikeStore(isolated, &result, recordResult);
    NSDate *limit = [NSDate dateWithTimeIntervalSinceNow:10];
    while (result < 0 && limit.timeIntervalSinceNow > 0)
        [NSRunLoop.mainRunLoop runUntilDate:[NSDate dateWithTimeIntervalSinceNow:0.05]];
    assert(result == 1 && !forgettingYike && ![yikePreferences(isolated) boolForKey:rememberKey]);
}

// Headless: exercise policy and delegate completion without loading a web page.
int main(void) {
    @autoreleasepool {
        testSessions();
        if (@available(macOS 14.0, *)) {
            if (getenv("ROLLMORI_TEST_YIKE_WEBKIT")) testWebKit();
        }
        assert(trustedDownload([NSURL URLWithString:@"https://photo.baidu.com/"]));
        assert(trustedDownload([NSURL URLWithString:@"blob:https://photo.baidu.com/uuid"]));
        assert(trustedDownload([NSURL URLWithString:@"https://d.pcs.baidu.com/download"]));
        for (NSString *bad in @[@"https://notbaidu.com/", @"blob:https://evil.example/foo",
            @"http://photo.baidu.com/", @"https://photo.baidu.com.evil.example/",
            @"https://baidu.com@evil.example/", @"file:///tmp/test", @"https://baidu.com:3000/"])
            assert(!trustedDownload([NSURL URLWithString:bad]));
        for (NSString *bad in @[@"../abc.jpg", @"foo.zip", @"script.command", @"a\\b.png", @".hidden.mov"])
            assert(!safeMediaName(bad));
        assert(safeMediaName(@"夏天.MOV"));
        assert(!safeParent([NSURL fileURLWithPath:@"/tmp/Private.photoslibrary/Photos"]));
        NSFileManager *fm = NSFileManager.defaultManager;
        NSURL *folder = [fm.temporaryDirectory URLByAppendingPathComponent:NSUUID.UUID.UUIDString];
        assert([fm createDirectoryAtURL:folder withIntermediateDirectories:NO attributes:nil error:nil]);
        RMYikePicker *picker = [RMYikePicker new];
        assertProgress(NO, 0, 0, 0);
        TestControls *controls = [TestControls new];
        picker.done = (NSButton *)controls;
        picker.window = (NSWindow *)controls;
        __block NSString *returnedPath;
        picker.finish = ^(NSString *path) { returnedPath = path; };
        [picker report:@"start"];
        assertProgress(YES, 0, 0, 0);
        [picker finishSelection:nil];
        assert(!controls.enabled && !controls.closed);
        picker.folder = folder;
        picker.transfers = NSMapTable.strongToStrongObjectsMapTable;
        NSURL *original = [folder URLByAppendingPathComponent:@"test.jpg"];
        assert([@"<html>Sign in</html>" writeToURL:original atomically:YES encoding:NSUTF8StringEncoding error:nil]);
        assert(!mediaHeader(original));
        WKDownload *key = (WKDownload *)[NSObject new];
        [picker.transfers setObject:[RMYikeTransfer new] forKey:key];
        NSURLResponse *response = [[NSURLResponse alloc] initWithURL:[NSURL URLWithString:@"blob:https://photo.baidu.com/uuid"]
            MIMEType:@"image/jpeg" expectedContentLength:16 textEncodingName:nil];
        __block NSURL *partial;
        [picker download:key decideDestinationUsingResponse:response suggestedFilename:@"test.jpg"
            completionHandler:^(NSURL *url) { partial = url; }];
        assert([partial.pathExtension isEqualToString:@"part"]);
        assert([[NSData dataWithBytes:"\xff\xd8\xff............." length:16] writeToURL:partial atomically:YES]);
        [picker downloadDidFinish:key];
        assert(picker.saved == 1 && picker.transfers.count == 0 && !mediaHeader(original));
        assertProgress(YES, 1, 0, 0);
        assert(controls.enabled);
        [picker.transfers setObject:[RMYikeTransfer new] forKey:key];
        [picker report:@"next"];
        assertProgress(YES, 1, 1, 0);
        [picker finishSelection:nil];
        assert(!controls.enabled && !controls.closed);
        [picker download:key decideDestinationUsingResponse:response suggestedFilename:@"album.zip"
            completionHandler:^(NSURL *url) { assert(!url); }];
        assertProgress(YES, 1, 0, 1);
        assert(controls.enabled);
        [picker finishSelection:nil];
        assert(controls.closed);
        [picker windowWillClose:[NSNotification notificationWithName:NSWindowWillCloseNotification object:nil]];
        assert([returnedPath isEqualToString:folder.path]);
        [picker report:@"late event"];
        assertProgress(NO, 1, 0, 1);
        RMYikePicker *next = [RMYikePicker new];
        next.finish = ^(NSString *path) { returnedPath = path; };
        [next report:@"start"];
        assertProgress(YES, 0, 0, 0);
        [next windowWillClose:[NSNotification notificationWithName:NSWindowWillCloseNotification object:nil]];
        assert([returnedPath isEqualToString:@""]);
        assertProgress(NO, 0, 0, 0);
        assert([fm contentsOfDirectoryAtPath:folder.path error:nil].count == 2);
        assert([fm removeItemAtURL:folder error:nil]);
    }
}
