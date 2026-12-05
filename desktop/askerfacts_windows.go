//go:build windows

package desktop

import (
	"errors"
	"net"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"unicode/utf16"
	"unsafe"

	"github.com/zalando/go-keyring"
	"golang.org/x/sys/windows"
)

// askerFactsHere is what Windows says of the program that asked (gmrememberwin.go has the rules).
func askerFactsHere(r *http.Request, _ askAsker) askerFacts {
	facts := askerFacts{}
	askerLookOf(r, func(look askerWinLook) { facts = askerFactsFrom(look, claimsOf(r.URL.Query())) })
	return facts
}

// askerLookOf calls read with what Windows says of the program that asked r, as askerOnWindows finds it: the
// client's established row in the TCP table names its process, which is opened for a limited query (any program of
// the owner's allows it) and held through every read, so its number can't pass to another meanwhile; the row is read
// again once the handle is held, and again once everything is read (look.same). Not called when there's none.
func askerLookOf(r *http.Request, read func(askerWinLook)) {
	if r == nil {
		return
	}
	local, _ := r.Context().Value(http.LocalAddrContextKey).(net.Addr)
	if local == nil {
		return
	}
	from, fromErr := net.ResolveTCPAddr("tcp", r.RemoteAddr)
	to, toErr := net.ResolveTCPAddr("tcp", local.String())
	if fromErr != nil || toErr != nil || !from.IP.IsLoopback() || !to.IP.IsLoopback() {
		return
	}
	row := clientRow(from, to)
	if !row.found || row.state != tcpEstablished || row.pid == 0 {
		return
	}
	process, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, row.pid)
	if err != nil {
		return
	}
	defer windows.CloseHandle(process)
	if clientRow(from, to) != row {
		return
	}
	read(askerWinLook{
		pid:         row.pid,
		started:     func() int64 { return handleStarted(process) },
		commandLine: func() (string, bool) { return processCommandLine(process) },
		image:       func() string { return processPath(process) },
		processes:   processesListed,
		same:        func() bool { return clientRow(from, to) == row },
		own:         ownProgram(),
		sameFile:    sameFileAt,
		hash:        hashFileBounded,
		build:       ownBuild,
	})
}

// ownProgram is Smolcorp's own program, links resolved, "" if it can't be said.
func ownProgram() string {
	program, err := executable()
	if err != nil {
		return ""
	}
	if resolved, err := filepath.EvalSymlinks(program); err == nil {
		program = resolved
	}
	return program
}

// cliBuilds is smolcorp-cli.exe's SHA-256 as this run first read it, by path.
var cliBuilds sync.Map

// ownBuild is the SHA-256 this run counts as its own build of program. Smolcorp's own program: as it is now, read at
// each ask. smolcorp-cli.exe beside it, which the downloads build apart (no window of its own, so not the same bytes):
// as this run first read it, so a program put in its place while Smolcorp runs isn't taken for it. An update puts both
// in place and starts Smolcorp again.
func ownBuild(program string) (string, bool) {
	if own := ownProgram(); own != "" && strings.EqualFold(program, own) {
		return hashFileBounded(own)
	}
	if kept, ok := cliBuilds.Load(strings.ToLower(program)); ok {
		return kept.(string), true
	}
	sum, ok := hashFileBounded(program)
	if !ok {
		return "", false
	}
	kept, _ := cliBuilds.LoadOrStore(strings.ToLower(program), sum)
	return kept.(string), true
}

// handleStarted is when the process held started (GetProcessTimes), in Unix nanoseconds as the process list says
// it: 0 if it can't be read.
func handleStarted(process windows.Handle) int64 {
	var created, exited, kernel, user windows.Filetime
	if windows.GetProcessTimes(process, &created, &exited, &kernel, &user) != nil {
		return 0
	}
	return created.Nanoseconds()
}

// launcherStartedAt is when process pid started (a desk's launcher: preview.go's stamp), opened for a limited
// query: 0 if it can't be.
func launcherStartedAt(pid int) int64 {
	if pid <= 0 {
		return 0
	}
	process, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return 0
	}
	defer windows.CloseHandle(process)
	return handleStarted(process)
}

// commandLineMost is the longest command line read: Windows' own limit is 32767 characters.
const commandLineMost = 128 << 10

// processCommandLine is the held process's whole command line, as Windows keeps it for the process
// (NtQueryInformationProcess, ProcessCommandLineInformation: a limited query is enough). False if it can't be read,
// or holds a NUL or half of a UTF-16 pair: not text the client could have read as its own.
func processCommandLine(process windows.Handle) (string, bool) {
	for size := uint32(4 << 10); size <= commandLineMost; size *= 2 {
		buffer := make([]uint64, size/8)
		var needed uint32
		err := windows.NtQueryInformationProcess(process, windows.ProcessCommandLineInformation, unsafe.Pointer(&buffer[0]), size, &needed)
		if errors.Is(err, windows.STATUS_INFO_LENGTH_MISMATCH) || errors.Is(err, windows.STATUS_BUFFER_TOO_SMALL) || errors.Is(err, windows.STATUS_BUFFER_OVERFLOW) {
			continue
		}
		if err != nil {
			return "", false
		}
		text := (*windows.NTUnicodeString)(unsafe.Pointer(&buffer[0]))
		start := uintptr(unsafe.Pointer(text.Buffer)) - uintptr(unsafe.Pointer(&buffer[0]))
		if text.Length%2 != 0 || text.Buffer == nil || start < unsafe.Sizeof(*text) || start+uintptr(text.Length) > uintptr(size) {
			return "", false
		}
		return utf16Text(unsafe.Slice(text.Buffer, text.Length/2))
	}
	return "", false
}

// utf16Text is words as text, false if they hold a NUL or a lone half of a pair.
func utf16Text(words []uint16) (string, bool) {
	for i := 0; i < len(words); i++ {
		switch w := rune(words[i]); {
		case w == 0:
			return "", false
		case utf16.IsSurrogate(w):
			if i+1 == len(words) || utf16.DecodeRune(w, rune(words[i+1])) == '�' {
				return "", false
			}
			i++
		}
	}
	return string(utf16.Decode(words)), true
}

// rememberLive turns Windows' store for a remembered General Manager on. On since piece 4 (RMB-UI), which shows a
// grant and forgets it: the Allow's Remember box, Setup's row with its Forget, and the office's line with its Forget.
// Off, none is kept or read, nothing counts, and Remember is refused as on a computer with no store. A variable for
// the rows (turnOn); one pins it on as it ships, with that UI.
var rememberLive = true

// rememberStoreHere is Windows' Credential Manager, as the GM's token's store is (gmtoken_store_other.go), once
// rememberLive: a test binary never reaches it.
func rememberStoreHere(hostBridge) rememberStore {
	if !rememberLive || testing.Testing() {
		return noRememberStore{}
	}
	return credentialRememberStore(rememberService, rememberAccount)
}

// credentialRememberStore is the grant as the generic credential service:account in Credential Manager.
func credentialRememberStore(service, account string) *keyringRememberStore {
	return newKeyringRememberStore(
		func() (string, error) { return keyring.Get(service, account) },
		func(value string) error { return keyring.Set(service, account, value) },
		func() error { return keyring.Delete(service, account) })
}
