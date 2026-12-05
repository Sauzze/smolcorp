//go:build darwin && cgo

package desktop

/*
#cgo LDFLAGS: -framework Security -framework CoreFoundation
#include <libproc.h>
#include <stdint.h>
#include <stdlib.h>
#include <sys/proc_info.h>
#include <sys/sysctl.h>
#include <Security/Security.h>

// The most bytes a process's words and environment take (kern.argmax): -1 when it can't be read.
static int smolcorpAskerArgMax(void) {
	int most = 0;
	size_t size = sizeof(most);
	int name[2] = {CTL_KERN, KERN_ARGMAX};
	return sysctl(name, 2, &most, &size, NULL, 0) == 0 && size == sizeof(most) ? most : -1;
}

// KERN_PROCARGS2 of process pid into buffer, which holds *size bytes, and *size the bytes read: 0, or -1 when it
// can't be read (the process has ended, or isn't the owner's).
static int smolcorpAskerArgs(int pid, char *buffer, size_t *size) {
	int name[3] = {CTL_KERN, KERN_PROCARGS2, pid};
	return sysctl(name, 3, buffer, size, NULL, 0) == 0 ? 0 : -1;
}

static SecRequirementRef smolcorpAskerRequirement(const char *text) {
	CFStringRef string = CFStringCreateWithCString(NULL, text, kCFStringEncodingUTF8);
	if (string == NULL) {
		return NULL;
	}
	SecRequirementRef requirement = NULL;
	OSStatus status = SecRequirementCreateWithString(string, kSecCSDefaultFlags, &requirement);
	CFRelease(string);
	return status == errSecSuccess ? requirement : NULL;
}

// The run the audit token names, checked by that token (kSecGuestAttributeAudit), as peerowner_sign_darwin.go's
// smolcorpTokenMeets checks one: 1 when it's valid, meets the requirement and, when team isn't empty, is of that team.
// Its dynamic status word (kSecCodeInfoStatus: valid, hardened runtime, debugged…) goes in *status when it's valid,
// 0 otherwise. A token names one run of one program: once its process has run another (exec), or ended, the token
// names nothing and the check fails. Never a prompt.
static int smolcorpAskerRunMeets(const audit_token_t *token, const char *text, const char *team, uint32_t *status) {
	int meets = 0;
	*status = 0;
	CFDataRef data = CFDataCreate(NULL, (const UInt8 *)token, sizeof(*token));
	if (data == NULL) {
		return 0;
	}
	const void *keys[] = {kSecGuestAttributeAudit};
	const void *values[] = {data};
	CFDictionaryRef attributes = CFDictionaryCreate(NULL, keys, values, 1, &kCFTypeDictionaryKeyCallBacks, &kCFTypeDictionaryValueCallBacks);
	SecCodeRef code = NULL;
	SecRequirementRef requirement = smolcorpAskerRequirement(text);
	CFDictionaryRef information = NULL;
	if (attributes != NULL && requirement != NULL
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
	CFRelease(data);
	return meets;
}

// This process's own signature, as macOS has it for the running code: its identifier, and its team, empty for an
// ad hoc or locally signed one. 1 read, 0 not.
static int smolcorpAskerSelf(char *team, int teamRoom, char *identifier, int identifierRoom) {
	int read = 0;
	team[0] = 0;
	identifier[0] = 0;
	SecCodeRef code = NULL;
	CFDictionaryRef information = NULL;
	if (SecCodeCopySelf(kSecCSDefaultFlags, &code) == errSecSuccess
		&& SecCodeCopySigningInformation((SecStaticCodeRef)code, kSecCSSigningInformation, &information) == errSecSuccess) {
		CFTypeRef named = CFDictionaryGetValue(information, kSecCodeInfoIdentifier);
		CFTypeRef found = CFDictionaryGetValue(information, kSecCodeInfoTeamIdentifier);
		read = named != NULL && CFGetTypeID(named) == CFStringGetTypeID()
			&& CFStringGetCString((CFStringRef)named, identifier, identifierRoom, kCFStringEncodingUTF8);
		if (read && found != NULL) {
			read = CFGetTypeID(found) == CFStringGetTypeID() && CFStringGetCString((CFStringRef)found, team, teamRoom, kCFStringEncodingUTF8);
		}
	}
	if (information != NULL) CFRelease(information);
	if (code != NULL) CFRelease(code);
	return read;
}
*/
import "C"

import (
	"bytes"
	"net"
	"net/http"
	"sync"
	"unsafe"
)

// askerMacLookHere is how macOS is asked about the program holding r's connection, from the asker's end (r's remote
// address) to Smolcorp's, both on this Mac's loopback: false for a request with no connection behind it.
func askerMacLookHere(r *http.Request) (askerMacLook, bool) {
	local, _ := r.Context().Value(http.LocalAddrContextKey).(net.Addr)
	if local == nil {
		return askerMacLook{}, false
	}
	from, fromErr := net.ResolveTCPAddr("tcp", r.RemoteAddr)
	to, toErr := net.ResolveTCPAddr("tcp", local.String())
	if fromErr != nil || toErr != nil || !from.IP.IsLoopback() || !to.IP.IsLoopback() {
		return askerMacLook{}, false
	}
	holds := func(pid int) int { return askHolds(pid, from, to) }
	return askerMacLook{
		holder: func() (int, bool) { return askHolderOf(reapList, holds) },
		run: func(pid int) (macRun, bool) {
			token, ok := askToken(pid)
			return macRun(token), ok
		},
		args:      procArgsRead,
		cwd:       procFolderRead,
		holds:     holds,
		sandboxed: func(run macRun) int { return askSandboxed(auditToken(run)) },
		signed:    runSigned,
		own: func() (string, string, bool) {
			own := ownSigning()
			return own.team, own.identifier, own.read
		},
	}, true
}

// procArgsRead is KERN_PROCARGS2 of process pid, read whole in one call: false when it can't be.
func procArgsRead(pid int) ([]byte, bool) {
	most := int(C.smolcorpAskerArgMax())
	if most <= 0 || most > 16<<20 {
		return nil, false
	}
	buffer := make([]byte, most)
	size := C.size_t(len(buffer))
	if C.smolcorpAskerArgs(C.int(pid), (*C.char)(unsafe.Pointer(&buffer[0])), &size) != 0 || int(size) > len(buffer) {
		return nil, false
	}
	return buffer[:size], true
}

// procFolderRead is process pid's folder, as the kernel names its vnode (PROC_PIDVNODEPATHINFO): false when it can't
// be read, or may be cut short.
func procFolderRead(pid int) (string, bool) {
	var info C.struct_proc_vnodepathinfo
	size := C.int(C.sizeof_struct_proc_vnodepathinfo)
	if C.proc_pidinfo(C.int(pid), C.PROC_PIDVNODEPATHINFO, 0, unsafe.Pointer(&info), size) != size {
		return "", false
	}
	raw := C.GoBytes(unsafe.Pointer(&info.pvi_cdir.vip_path[0]), C.int(len(info.pvi_cdir.vip_path)))
	end := bytes.IndexByte(raw, 0)
	if end <= 0 || end == len(raw)-1 {
		return "", false
	}
	return string(raw[:end]), true
}

// runSigned is whether the run is valid, meets requirement and is of team ("" for any), and its dynamic status.
func runSigned(run macRun, requirement, team string) (bool, uint32) {
	text, wanted := C.CString(requirement), C.CString(team)
	defer C.free(unsafe.Pointer(text))
	defer C.free(unsafe.Pointer(wanted))
	var status C.uint32_t
	meets := C.smolcorpAskerRunMeets((*C.audit_token_t)(unsafe.Pointer(&run)), text, wanted, &status) == 1
	return meets, uint32(status)
}

// selfSigning is the running program's own signature: its team ("" for none) and identifier.
type selfSigning struct {
	team, identifier string
	read             bool
}

// ownSigning is Smolcorp's own program's signature, read once a run, the first time a login is read: the
// requirement a smolcorp program must meet is made of it (macCLIRequirement).
var ownSigning = sync.OnceValue(func() selfSigning {
	team, identifier := make([]C.char, 64), make([]C.char, 512)
	if C.smolcorpAskerSelf(&team[0], C.int(len(team)), &identifier[0], C.int(len(identifier))) != 1 {
		return selfSigning{}
	}
	return selfSigning{team: C.GoString(&team[0]), identifier: C.GoString(&identifier[0]), read: true}
})
