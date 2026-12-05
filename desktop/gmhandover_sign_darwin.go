//go:build darwin && cgo

package desktop

/*
#cgo LDFLAGS: -framework Security -framework CoreFoundation
#include <stdint.h>
#include <stdlib.h>
#include <Security/Security.h>

// The run the audit token names, checked by that token (kSecGuestAttributeAudit), as the remembered login's check
// reads one: 1 when it's valid, meets the requirement and, when team isn't empty, is of that team. Its dynamic status
// word (kSecCodeInfoStatus) goes in *status when it's valid, 0 otherwise. A token names one run of one program: once
// its process has run another (exec), or ended, it names nothing and the check fails. Never a prompt.
static int smolcorpGMRunMeets(const audit_token_t *token, const char *text, const char *team, uint32_t *status) {
	int meets = 0;
	*status = 0;
	CFDataRef data = CFDataCreate(NULL, (const UInt8 *)token, sizeof(*token));
	CFStringRef string = CFStringCreateWithCString(NULL, text, kCFStringEncodingUTF8);
	if (data == NULL || string == NULL) {
		if (data != NULL) CFRelease(data);
		if (string != NULL) CFRelease(string);
		return 0;
	}
	const void *keys[] = {kSecGuestAttributeAudit};
	const void *values[] = {data};
	CFDictionaryRef attributes = CFDictionaryCreate(NULL, keys, values, 1, &kCFTypeDictionaryKeyCallBacks, &kCFTypeDictionaryValueCallBacks);
	SecRequirementRef requirement = NULL;
	SecCodeRef code = NULL;
	CFDictionaryRef information = NULL;
	if (attributes != NULL && SecRequirementCreateWithString(string, kSecCSDefaultFlags, &requirement) == errSecSuccess
		&& SecCodeCopyGuestWithAttributes(NULL, attributes, kSecCSDefaultFlags, &code) == errSecSuccess
		&& SecCodeCheckValidity(code, kSecCSDefaultFlags, requirement) == errSecSuccess
		&& SecCodeCopySigningInformation((SecStaticCodeRef)code, kSecCSSigningInformation | kSecCSDynamicInformation, &information) == errSecSuccess) {
		CFTypeRef word = CFDictionaryGetValue(information, kSecCodeInfoStatus);
		SInt64 value = 0;
		if (word != NULL && CFGetTypeID(word) == CFNumberGetTypeID() && CFNumberGetValue((CFNumberRef)word, kCFNumberSInt64Type, &value)) {
			*status = (uint32_t)value;
		}
		if (team[0] == 0) {
			meets = 1;
		} else {
			CFStringRef wanted = CFStringCreateWithCString(NULL, team, kCFStringEncodingUTF8);
			CFTypeRef found = CFDictionaryGetValue(information, kSecCodeInfoTeamIdentifier);
			meets = wanted != NULL && found != NULL && CFGetTypeID(found) == CFStringGetTypeID()
				&& CFStringCompare((CFStringRef)found, wanted, 0) == kCFCompareEqualTo;
			if (wanted != NULL) CFRelease(wanted);
		}
	}
	if (information != NULL) CFRelease(information);
	if (code != NULL) CFRelease(code);
	if (requirement != NULL) CFRelease(requirement);
	if (attributes != NULL) CFRelease(attributes);
	CFRelease(string);
	CFRelease(data);
	return meets;
}

// This process's own signature, as macOS has it for the running code: its team (empty for an ad hoc or locally
// signed one) and its code's digest (cdhash, 20 bytes, into digest: *digestSize bytes, 0 with no signature at all).
// 1 read, 0 not.
static int smolcorpGMSelf(char *team, int teamRoom, unsigned char *digest, int *digestSize) {
	int read = 0;
	team[0] = 0;
	int room = *digestSize;
	*digestSize = 0;
	SecCodeRef code = NULL;
	CFDictionaryRef information = NULL;
	if (SecCodeCopySelf(kSecCSDefaultFlags, &code) == errSecSuccess
		&& SecCodeCopySigningInformation((SecStaticCodeRef)code, kSecCSSigningInformation, &information) == errSecSuccess) {
		read = 1;
		CFTypeRef found = CFDictionaryGetValue(information, kSecCodeInfoTeamIdentifier);
		if (found != NULL) {
			read = CFGetTypeID(found) == CFStringGetTypeID() && CFStringGetCString((CFStringRef)found, team, teamRoom, kCFStringEncodingUTF8);
		}
		CFTypeRef unique = CFDictionaryGetValue(information, kSecCodeInfoUnique);
		if (read && unique != NULL && CFGetTypeID(unique) == CFDataGetTypeID() && CFDataGetLength((CFDataRef)unique) <= room) {
			*digestSize = (int)CFDataGetLength((CFDataRef)unique);
			CFDataGetBytes((CFDataRef)unique, CFRangeMake(0, *digestSize), digest);
		}
	}
	if (information != NULL) CFRelease(information);
	if (code != NULL) CFRelease(code);
	return read;
}
*/
import "C"

import (
	"encoding/hex"
	"sync"
	"unsafe"
)

// gmRunSigned is whether the run is valid, meets requirement and is of team ("" for any), and its dynamic status.
func gmRunSigned(run gmRun, requirement, team string) (bool, uint32) {
	text, wanted := C.CString(requirement), C.CString(team)
	defer C.free(unsafe.Pointer(text))
	defer C.free(unsafe.Pointer(wanted))
	var status C.uint32_t
	meets := C.smolcorpGMRunMeets((*C.audit_token_t)(unsafe.Pointer(&run)), text, wanted, &status) == 1
	return meets, uint32(status)
}

// gmOwnSigning is the core's own program's signature, read once a run, at the first handover.
var gmOwnSigning = sync.OnceValue(func() gmSigning {
	team, digest := make([]C.char, 64), make([]C.uchar, 64)
	size := C.int(len(digest))
	if C.smolcorpGMSelf(&team[0], C.int(len(team)), &digest[0], &size) != 1 {
		return gmSigning{}
	}
	return gmSigning{team: C.GoString(&team[0]), cdhash: hex.EncodeToString(C.GoBytes(unsafe.Pointer(&digest[0]), size)), read: true}
})
