#import <Foundation/Foundation.h>
#import <Security/Security.h>
#import <CommonCrypto/CommonDigest.h>

// Keep bucket names and endpoint details out of the keychain's visible attributes.
static NSDictionary *sourceQuery(const char *service, const char *destination) {
    unsigned char digest[CC_SHA256_DIGEST_LENGTH];
    CC_SHA256(destination, (CC_LONG)strlen(destination), digest);
    NSData *account = [NSData dataWithBytes:digest length:sizeof(digest)];
    return @{(__bridge id)kSecClass: (__bridge id)kSecClassGenericPassword,
             (__bridge id)kSecAttrService: [NSString stringWithUTF8String:service],
             (__bridge id)kSecAttrAccount: [account base64EncodedStringWithOptions:0],
             (__bridge id)kSecAttrSynchronizable: @NO};
}

OSStatus hr_s3_save(const char *service, const char *destination, const char *json) {
    @autoreleasepool {
        NSDictionary *query = sourceQuery(service, destination);
        NSDictionary *values = @{(__bridge id)kSecValueData: [NSData dataWithBytes:json length:strlen(json)]};
        OSStatus status = SecItemUpdate((__bridge CFDictionaryRef)query, (__bridge CFDictionaryRef)values);
        if (status != errSecItemNotFound) return status;
        NSMutableDictionary *item = [query mutableCopy];
        [item addEntriesFromDictionary:values];
        item[(__bridge id)kSecAttrAccessible] = (__bridge id)kSecAttrAccessibleWhenUnlockedThisDeviceOnly;
        return SecItemAdd((__bridge CFDictionaryRef)item, NULL);
    }
}

OSStatus hr_s3_load(const char *service, const char *destination, char **out) {
    @autoreleasepool {
        NSMutableDictionary *query = [sourceQuery(service, destination) mutableCopy];
        query[(__bridge id)kSecReturnData] = @YES;
        query[(__bridge id)kSecMatchLimit] = (__bridge id)kSecMatchLimitOne;
        CFTypeRef result = NULL;
        OSStatus status = SecItemCopyMatching((__bridge CFDictionaryRef)query, &result);
        if (status == errSecItemNotFound) return errSecSuccess;
        if (status != errSecSuccess) return status;
        NSData *data = CFBridgingRelease(result);
        if (!data.length || memchr(data.bytes, 0, data.length)) return errSecDecode;
        *out = strndup(data.bytes, data.length);
        return *out ? errSecSuccess : errSecAllocate;
    }
}

OSStatus hr_s3_delete(const char *service, const char *destination) {
    @autoreleasepool {
        OSStatus status = SecItemDelete((__bridge CFDictionaryRef)sourceQuery(service, destination));
        return status == errSecItemNotFound ? errSecSuccess : status;
    }
}
