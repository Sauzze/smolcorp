package desktop

import (
	"bytes"
	"encoding/binary"
	"path"
	"strings"
)

// "Remember this General Manager" on a Mac (RMB-MAC-ASK, design DSGMREMEMBER §2, Mac column): what macOS says of the
// program that asked. The rules are here, on every computer, with what macOS says as seams; askerfacts_darwin.go and
// askerfacts_cgo_darwin.go make the real calls.
//
// The asker is the one process holding the asking connection (askprogram.go finds holders by it), bound to the run it
// is: its audit token, read before and after every other read, must name the same run (the same pid and pidversion,
// which an exec or a pid given again changes), and the process must still hold the connection then. Read of it by its
// pid: its words and the environment it started with (the kernel's KERN_PROCARGS2), its folder (PROC_PIDVNODEPATHINFO).
// Checked by its token: that it runs Smolcorp's own smolcorp program, signed by the team and with the identifier
// Smolcorp's own running program has, with the hardened runtime and no debugger (so nothing was slipped into it), and
// in no sandbox. An ad hoc or locally signed Smolcorp has no team, so nothing it runs is remembered. Its words are the
// kernel's, and the program is Smolcorp's own, which never changes them; that program's own claims (gm.LoginCommand of
// the same words) must still be the read, byte for byte, or the core lets nothing in (rememberWhyNot), so a read that
// parsed the kernel's words otherwise than the program did can only stop a let-in. Anything unread is read false.

// macRun is an audit token, as macOS gives one: it names one run of one process.
type macRun [8]uint32

func (r macRun) pid() int        { return int(r[5]) }
func (r macRun) version() uint32 { return r[7] }

// askerMacLook is what macOS says of the asker, and of Smolcorp's own program.
type askerMacLook struct {
	holder    func() (int, bool)           // the one process holding the asking connection (askHolderOf)
	run       func(pid int) (macRun, bool) // the audit token of what pid runs now
	args      func(pid int) ([]byte, bool) // KERN_PROCARGS2 of pid: its words and the environment it started with
	cwd       func(pid int) (string, bool) // its folder (PROC_PIDVNODEPATHINFO)
	holds     func(pid int) int            // whether pid still holds the asking connection: 1, 0, or -1 unread
	sandboxed func(run macRun) int         // whether the run is in a sandbox: 1, 0, or -1 not answered
	// signed is whether the run is valid and meets requirement, and is of team ("" for any), checked by its token;
	// and its dynamic code signing status, 0 when unread.
	signed func(run macRun, requirement, team string) (bool, uint32)
	// own is the team and identifier of Smolcorp's own running program, as macOS says them: team "" for an ad hoc or
	// locally signed one; false when unread.
	own func() (team, identifier string, ok bool)
}

// askerFactsFromMac is what macOS read of the asker, sandbox being what today's check said of every holder
// (askSandboxOf): its command, by the login's own parse of the kernel's words (loginCommandOf), its folder and
// CLAUDE_CONFIG_DIR, which smolcorp program it is (macCLIIdentity), and its sandbox, outside only when both today's
// check and its own token say so. One holder only; a run that changed meanwhile, or let the connection go, is read
// false, as is anything unread.
func askerFactsFromMac(look askerMacLook, sandbox askSandbox) askerFacts {
	pid, ok := look.holder()
	if !ok || pid <= 0 {
		return askerFacts{}
	}
	before, ok := look.run(pid)
	if !ok || before.pid() != pid {
		return askerFacts{}
	}
	raw, ok := look.args(pid)
	if !ok {
		return askerFacts{}
	}
	words, env, ok := procArgsOf(raw)
	if !ok {
		return askerFacts{}
	}
	argv, ok := loginCommandOf(words)
	if !ok {
		return askerFacts{}
	}
	configDir, ok := configDirOf(env)
	if !ok {
		return askerFacts{}
	}
	folder, ok := look.cwd(pid)
	if !ok || !path.IsAbs(folder) {
		return askerFacts{}
	}
	cli := macCLIIdentity(look, before)
	in := look.sandboxed(before)
	after, ok := look.run(pid)
	if !ok || after.pid() != pid || after.version() != before.version() || look.holds(pid) != 1 {
		return askerFacts{}
	}
	// A Mac's hires are told by their sandbox, not by the programs above them: parentsNoDesk says there's nothing more
	// to look for (withDeskParents). A desk Setup lists with no sandbox is the owner's own program (design §3.1).
	f := askerFacts{read: true, argv: argv, folder: folder, configDir: configDir, cli: cli, sandbox: sandboxUnknown, parents: parentsNoDesk,
		pid: pid, run: before.version()}
	switch {
	case in == 1:
		f.sandbox = sandboxInside
	case in == 0 && sandbox == sandboxOutside:
		f.sandbox = sandboxOutside
	}
	return f
}

// The dynamic code signing status bits macCLIIdentity reads (<kern/cs_blobs.h>).
const (
	csValid        = 0x00000001
	csGetTaskAllow = 0x00000004
	csRuntime      = 0x00010000
	csDebugged     = 0x10000000
)

// macCLIIdentity is which smolcorp program the run is, "" when it isn't Smolcorp's own or can't be told: valid,
// meeting a requirement made of Smolcorp's own running program's team and identifier (macCLIRequirement), of that
// team, with the hardened runtime, no debugger let in or attached. Its words: the team and the identifier, so a grant
// outlives an update the same team signs (the owner's ruling 4). An ad hoc or locally signed Smolcorp has no team,
// so it gives "".
func macCLIIdentity(look askerMacLook, run macRun) string {
	team, identifier, ok := look.own()
	if !ok {
		return ""
	}
	requirement, ok := macCLIRequirement(team, identifier)
	if !ok {
		return ""
	}
	meets, status := look.signed(run, requirement, team)
	if !meets || status&csValid == 0 || status&csRuntime == 0 || status&(csGetTaskAllow|csDebugged) != 0 {
		return ""
	}
	return team + " " + identifier
}

// macCLIRequirement is the code requirement a smolcorp program must meet: signed through Apple, with identifier, by
// team (the leaf certificate's OU), as peerowner_sign_darwin.go's requirement is made. False for no team (an ad hoc or
// locally signed build), or a team or identifier that isn't in Apple's shape, so nothing odd is written into it.
func macCLIRequirement(team, identifier string) (string, bool) {
	if !macTeamShaped(team) || !macIdentifierShaped(identifier) {
		return "", false
	}
	return `anchor apple generic and identifier "` + identifier + `" and certificate leaf[subject.OU] = "` + team + `"`, true
}

// macTeamShaped is whether team is an Apple team identifier: ten capital letters or digits.
func macTeamShaped(team string) bool {
	if len(team) != 10 {
		return false
	}
	for _, c := range team {
		if !('A' <= c && c <= 'Z' || '0' <= c && c <= '9') {
			return false
		}
	}
	return true
}

// macIdentifierShaped is whether identifier is a code signing identifier of letters, digits, dots, dashes and
// underscores, as a bundle identifier is.
func macIdentifierShaped(identifier string) bool {
	if identifier == "" || len(identifier) > 255 {
		return false
	}
	for _, c := range identifier {
		if !('a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || '0' <= c && c <= '9' || c == '.' || c == '-' || c == '_') {
			return false
		}
	}
	return true
}

// procArgsMost is the most words a read of KERN_PROCARGS2 is taken with: more is no login a terminal starts.
const procArgsMost = 4096

// procArgsOf is the words and the environment in a KERN_PROCARGS2 read: the word count, the path the program was
// started by, the NULs after it, that many words, each ending in a NUL, then the environment's entries until an empty
// one or the end. False when it's cut short, or holds no word or too many.
func procArgsOf(raw []byte) (words, env []string, ok bool) {
	if len(raw) < 4 {
		return nil, nil, false
	}
	count := int32(binary.LittleEndian.Uint32(raw)) // both of the Mac's processors keep words little-endian
	if count < 1 || count > procArgsMost {
		return nil, nil, false
	}
	rest := raw[4:]
	end := bytes.IndexByte(rest, 0)
	if end <= 0 {
		return nil, nil, false
	}
	rest = bytes.TrimLeft(rest[end:], "\x00")
	for range count {
		end := bytes.IndexByte(rest, 0)
		if end < 0 {
			return nil, nil, false
		}
		words, rest = append(words, string(rest[:end])), rest[end+1:]
	}
	for len(rest) > 0 && rest[0] != 0 {
		end := bytes.IndexByte(rest, 0)
		if end < 0 {
			end = len(rest)
		}
		env = append(env, string(rest[:end]))
		rest = rest[min(end+1, len(rest)):]
	}
	return words, env, true
}

// configDirOf is CLAUDE_CONFIG_DIR in env, "" when it isn't there; false when it's there more than once, as one
// program could read the first and another the last.
func configDirOf(env []string) (string, bool) {
	value, found := "", false
	for _, entry := range env {
		if rest, ok := strings.CutPrefix(entry, claudeConfigDirVariable+"="); ok {
			if found {
				return "", false
			}
			value, found = rest, true
		}
	}
	return value, true
}

// claudeConfigDirVariable is the Claude folder a login's GM uses: the login passes its own on (internal/gm's
// claudeConfigDirEnv).
const claudeConfigDirVariable = "CLAUDE_CONFIG_DIR"

// askHolderOf is the one process of list holding the asking connection (holds: 1 it does, 0 not, -1 unread), false
// when none or more than one does, or some process couldn't be read (it may be one more).
func askHolderOf(list func() ([]int, error), holds func(pid int) int) (int, bool) {
	pids, err := list()
	if err != nil {
		return 0, false
	}
	holder := 0
	for _, pid := range pids {
		switch holds(pid) {
		case 0:
		case 1:
			if holder != 0 {
				return 0, false
			}
			holder = pid
		default:
			return 0, false
		}
	}
	return holder, holder > 0
}
