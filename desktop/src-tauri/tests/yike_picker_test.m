// From desktop/src-tauri: clang -fobjc-arc tests/yike_picker_test.m -framework AppKit -framework WebKit -framework Foundation -o /tmp/yike_test && /tmp/yike_test
#import "../src/yike_picker.m"
#include <assert.h>

// Headless: exercise policy and delegate completion without loading a web page.
int main(void) {
    @autoreleasepool {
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
        assert([fm contentsOfDirectoryAtPath:folder.path error:nil].count == 2);
        assert([fm removeItemAtURL:folder error:nil]);
    }
}
