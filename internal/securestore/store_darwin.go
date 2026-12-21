//go:build darwin && cgo

package securestore

/*
#cgo LDFLAGS: -framework Security -framework CoreFoundation
#include <Security/Security.h>
#include <CoreFoundation/CoreFoundation.h>
#include <stdlib.h>
#include <string.h>

static CFMutableDictionaryRef rbquery(const char *service, const char *account) {
    CFMutableDictionaryRef q = CFDictionaryCreateMutable(NULL, 0, &kCFTypeDictionaryKeyCallBacks, &kCFTypeDictionaryValueCallBacks);
    CFStringRef s = CFStringCreateWithCString(NULL, service, kCFStringEncodingUTF8);
    CFStringRef a = CFStringCreateWithCString(NULL, account, kCFStringEncodingUTF8);
    CFDictionarySetValue(q, kSecClass, kSecClassGenericPassword);
    CFDictionarySetValue(q, kSecAttrService, s);
    CFDictionarySetValue(q, kSecAttrAccount, a);
    CFDictionarySetValue(q, kSecAttrSynchronizable, kCFBooleanFalse);
    CFRelease(s); CFRelease(a);
    return q;
}
static int rbread(const char *s, const char *a, void **out, long *len) {
    CFMutableDictionaryRef q = rbquery(s, a);
    CFDictionarySetValue(q, kSecReturnData, kCFBooleanTrue);
    CFDataRef data = NULL;
    OSStatus status = SecItemCopyMatching(q, (CFTypeRef *)&data);
    CFRelease(q);
    if (status != errSecSuccess) return status;
    *len = CFDataGetLength(data);
    *out = malloc(*len ? *len : 1);
    if (!*out) { CFRelease(data); return errSecAllocate; }
    memcpy(*out, CFDataGetBytePtr(data), *len);
    CFRelease(data);
    return 0;
}
static int rbwrite(const char *s, const char *a, const void *bytes, long len) {
    CFMutableDictionaryRef q = rbquery(s, a);
    CFDataRef data = CFDataCreate(NULL, bytes, len);
    CFMutableDictionaryRef attrs = CFDictionaryCreateMutable(NULL, 0, &kCFTypeDictionaryKeyCallBacks, &kCFTypeDictionaryValueCallBacks);
    CFDictionarySetValue(attrs, kSecValueData, data);
    OSStatus status = SecItemUpdate(q, attrs);
    if (status == errSecItemNotFound) {
        CFDictionarySetValue(q, kSecValueData, data);
        CFDictionarySetValue(q, kSecAttrAccessible, kSecAttrAccessibleAfterFirstUnlockThisDeviceOnly);
        status = SecItemAdd(q, NULL);
    }
    CFRelease(attrs); CFRelease(data); CFRelease(q);
    return status;
}
static int rbdelete(const char *s, const char *a) {
    CFMutableDictionaryRef q = rbquery(s, a);
    OSStatus status = SecItemDelete(q);
    CFRelease(q); return status;
}
*/
import "C"

import (
	"fmt"
	"strings"
	"unsafe"
)

func names(service, account string) (*C.char, *C.char, error) {
	if service == "" || account == "" || strings.ContainsRune(service, 0) || strings.ContainsRune(account, 0) {
		return nil, nil, fmt.Errorf("invalid credential identifier")
	}
	return C.CString(service), C.CString(account), nil
}

func statusError(status C.int) error {
	if status == 0 {
		return nil
	}
	if status == -25300 {
		return ErrNotFound
	}
	return fmt.Errorf("system credential storage returned status %d", int(status))
}

func (System) Read(service, account string) ([]byte, error) {
	s, a, err := names(service, account)
	if err != nil {
		return nil, err
	}
	defer C.free(unsafe.Pointer(s))
	defer C.free(unsafe.Pointer(a))
	var data unsafe.Pointer
	var size C.long
	if err := statusError(C.rbread(s, a, &data, &size)); err != nil {
		return nil, err
	}
	defer C.free(data)
	if size > 1<<20 {
		return nil, fmt.Errorf("credential exceeds size limit")
	}
	return C.GoBytes(data, C.int(size)), nil
}

func (System) Write(service, account string, data []byte) error {
	if len(data) > 1<<20 {
		return fmt.Errorf("credential exceeds size limit")
	}
	s, a, err := names(service, account)
	if err != nil {
		return err
	}
	defer C.free(unsafe.Pointer(s))
	defer C.free(unsafe.Pointer(a))
	bytes := C.CBytes(data)
	defer C.free(bytes)
	return statusError(C.rbwrite(s, a, bytes, C.long(len(data))))
}

func (System) Delete(service, account string) error {
	s, a, err := names(service, account)
	if err != nil {
		return err
	}
	defer C.free(unsafe.Pointer(s))
	defer C.free(unsafe.Pointer(a))
	err = statusError(C.rbdelete(s, a))
	if err == ErrNotFound {
		return nil
	}
	return err
}
