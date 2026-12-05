package desktop

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"strings"
	"time"

	"github.com/zalando/go-keyring"

	"github.com/Sauzze/smolcorp/internal/gm"
)

// "Remember this General Manager" on Windows (RMB-WIN, design DSGMREMEMBER §2 and §5): what Windows says of the
// program that asked, and Credential Manager, where the grant is kept. The rules are here, on every computer, with
// what Windows says as seams; askerfacts_windows.go makes the real calls, with a handle on the asking process held
// through them all.
//
// What this proves, and what it doesn't: any program of the owner's can run the real smolcorp-cli.exe with the
// remembered command line, so on Windows a remembered General Manager is "this command, run by Smolcorp's own
// program", never "run by the owner". Its folder and Claude folder are the asker's own word. Its parents are a hint
// that catches a hire that doesn't hide them. Any program of the owner's can read and write the grant in Credential
// Manager, and the tomb in config.json.

// askerWinLook is what Windows says of the asking process, read through a handle on it held meanwhile, and what
// Smolcorp knows of its own programs.
type askerWinLook struct {
	pid         uint32
	started     func() int64                 // when the held process started (GetProcessTimes), 0 if unread
	commandLine func() (string, bool)        // its whole command line (NtQueryInformationProcess, ProcessCommandLineInformation)
	image       func() string                // its program's full path (QueryFullProcessImageName), "" if unread
	processes   func() map[uint32]listedProc // the process list (NtQuerySystemInformation), empty if unread
	same        func() bool                  // the TCP row, read again once the rest is, still names this process
	own         string                       // Smolcorp's own program, links resolved
	sameFile    func(a, b string) bool       // whether two paths name one file (sameFileAt)
	// hash is a file's SHA-256 (hashFileBounded); build is the SHA-256 this run counts as Smolcorp's own build of
	// one of its programs (askerfacts_windows.go's ownBuild).
	hash, build func(path string) (string, bool)
}

// askerFactsFrom is what Windows read of the asker: its command, byte for byte the client's own (loginCommandOf), or
// nothing; which smolcorp program it is (cliIdentity); the programs above it. Anything that can't be read or parsed,
// or a TCP row that names another process once all is read, is read false.
func askerFactsFrom(look askerWinLook, claims askClaims) askerFacts {
	line, ok := look.commandLine()
	if !ok {
		return askerFacts{}
	}
	argv, ok := loginCommandOf(goArgs(line))
	if !ok {
		return askerFacts{}
	}
	ancestors, walked := ancestorsOf(look.pid, look.started(), look.processes())
	cli := cliIdentity(look.image(), look.own, look.sameFile, look.hash, look.build)
	if !look.same() {
		return askerFacts{}
	}
	// No sandbox on Windows: said plainly, as the core takes an unknown one for a click (FXRMBCORE Decision 7).
	f := askerFacts{read: true, argv: argv, cli: cli, sandbox: sandboxOutside, parents: parentsUnread, ancestors: ancestors}
	if walked {
		f.parents = parentsNoDesk // until the deck finds one of its desks among them (withDeskParents)
	}
	// Windows can't say a process's folder or its CLAUDE_CONFIG_DIR without reading its memory, which proves nothing
	// more (design §2): they're the asker's own word, as its claims say them.
	if claims.given && !claims.tooLong {
		f.folder, f.configDir = claims.folder, claims.configDir
	}
	return f
}

// goArgs splits line as Go's runtime does for os.Args on Windows (os/exec_windows.go): every word, the program's
// too, by the same backslash rules, a doubled quote inside quotes being a quote that ends them. The smolcorp program
// is always Go, so these are the words it runs with, whatever another splitter (CommandLineToArgvW) would make of
// the line (RTRMBWIN O5); the Windows CI holds this to Go's own os.Args (gmrememberwin_windows_test.go).
func goArgs(line string) []string {
	var args []string
	for i := 0; i < len(line); {
		if line[i] == ' ' || line[i] == '\t' {
			i++
			continue
		}
		var word []byte
		quoted, slashes := false, 0
	word:
		for ; i < len(line); i++ {
			switch c := line[i]; c {
			case ' ', '\t':
				if !quoted {
					i++
					break word
				}
			case '"':
				word = append(word, strings.Repeat(`\`, slashes/2)...)
				if slashes%2 == 1 {
					word = append(word, c)
				} else {
					if quoted && i+1 < len(line) && line[i+1] == '"' {
						word, i = append(word, c), i+1
					}
					quoted = !quoted
				}
				slashes = 0
				continue
			case '\\':
				slashes++
				continue
			}
			word, slashes = append(append(word, strings.Repeat(`\`, slashes)...), line[i]), 0
		}
		args = append(args, string(append(word, strings.Repeat(`\`, slashes)...)))
	}
	return args
}

// loginCommandOf is the command a smolcorp program run with args (its own name first) starts as `gm login`, parsed
// by the login's own code (gm.LoginCommand, RTRMBCLI N2), so it is the command the login starts and says it starts;
// false for any other subcommand, or words the login refuses before it asks.
func loginCommandOf(args []string) ([]string, bool) {
	if len(args) < 3 || args[1] != "gm" || args[2] != "login" {
		return nil, false
	}
	return gm.LoginCommand(args[3:])
}

// ancestorsMost is how many programs above the asker are walked: more is no line a terminal makes, so it's unread.
const ancestorsMost = 64

// ancestorsOf is what started pid, nearest first, by number and start time, from list: pid's own entry must be the
// process held (started), and each one above started before the one it started (a number given again, to a later
// program, ends the line, as does a loop). False when the list doesn't hold the process held.
func ancestorsOf(pid uint32, started int64, list map[uint32]listedProc) ([]procStamp, bool) {
	child, listed := list[pid]
	if !listed || started <= 0 || child.created != started {
		return nil, false
	}
	stamps, seen := []procStamp{}, map[uint32]bool{pid: true}
	for {
		parent, listed := list[child.parent]
		if !listed || seen[child.parent] || parent.created <= 0 || parent.created >= child.created {
			return stamps, true
		}
		if len(stamps) == ancestorsMost {
			return nil, false
		}
		seen[child.parent] = true
		stamps = append(stamps, procStamp{pid: child.parent, started: parent.created})
		child = parent
	}
}

// cliMark is what parts the smolcorp program's path from its SHA-256 in cliIdentity's words.
const cliMark = " sha256:"

// cliIdentity is which smolcorp program image is, "" when it's none of Smolcorp's own or its build can't be told:
// Smolcorp's own program (a copy built by hand runs as both), or smolcorp-cli.exe beside it, as the downloads have
// it; and the SHA-256 of that file now, which must be the build this run counts as its own (askerWinLook.build). Its
// words: the path in Smolcorp's own spelling, then cliMark and the SHA-256. A script that speaks the protocol (curl,
// PowerShell) isn't smolcorp-cli.exe; a program of the owner's that runs the real one is (design §2).
//
// Which file image is, is told by same (sameFileAt): the file itself, never its spelling. Windows gives image as the
// program was started, an 8.3 short name or a junction on the way kept, and own is spelt with long names and links
// resolved, so one file can be spelt two ways (FXASKERSAMEFILE); and another file can be spelt as Smolcorp's but for
// its capitals, in a folder that tells them apart. What is hashed is Smolcorp's own spelling, never image's: a path
// the asker chose could be pointed elsewhere between the two looks.
func cliIdentity(image, own string, same func(a, b string) bool, hash, build func(string) (string, bool)) string {
	if image == "" || own == "" {
		return ""
	}
	program := own[:strings.LastIndexAny(own, `\/`)+1] + "smolcorp-cli.exe"
	if !same(image, program) {
		if !same(image, own) {
			return ""
		}
		program = own
	}
	sum, read := hash(program)
	want, known := build(program)
	if !read || !known || sum != want {
		return ""
	}
	return program + cliMark + sum
}

// sameFileAt is whether paths a and b name one file, as the system tells files apart (os.SameFile: on Windows the
// volume's serial number and the file's index on it), whatever their spelling. False when either can't be read or
// opened: never a guess from the names.
func sameFileAt(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	first, err := os.Stat(a)
	if err != nil {
		return false
	}
	second, err := os.Stat(b)
	if err != nil {
		return false
	}
	return os.SameFile(first, second)
}

// cliProgram is the path in cliIdentity's words, "" for any other.
func cliProgram(identity string) string {
	at := strings.LastIndex(identity, cliMark)
	if at <= 0 || len(identity)-at != len(cliMark)+2*sha256.Size {
		return ""
	}
	return identity[:at]
}

// hashMost is the largest program file hashFileBounded reads: the smolcorp programs are a few tens of MB.
const hashMost = 256 << 20

// hashFileBounded is the SHA-256 of the file at path, in hex, read to its end once; false if it can't be read or
// holds more than hashMost.
func hashFileBounded(path string) (string, bool) {
	file, err := os.Open(path)
	if err != nil {
		return "", false
	}
	defer file.Close()
	sum := sha256.New()
	if n, err := io.Copy(sum, io.LimitReader(file, hashMost+1)); err != nil || n > hashMost {
		return "", false
	}
	return hex.EncodeToString(sum.Sum(nil)), true
}

// withDeskParents is f with parentsDesk when one of the programs above the asker is a process Smolcorp started for a
// desk, by number and start time, never by name (deskAmong): unread when a desk's process can't be named.
func (d *Deck) withDeskParents(f askerFacts) askerFacts {
	if f.parents != parentsNoDesk || len(f.ancestors) == 0 {
		return f
	}
	desks, known := d.deskStamps()
	switch {
	case !known:
		f.parents = parentsUnread
	case deskAmong(f.ancestors, desks):
		f.parents = parentsDesk
	}
	return f
}

// deskStamps is every process Smolcorp started for a desk that runs now: on Windows, each desk's launcher (`smolcorp
// run --hire`, started by the office with its hire's token), the process holding its connection to this app, with
// its start time read when it was found (launcherTab.stamp). False if one of them can't be named.
func (d *Deck) deskStamps() ([]procStamp, bool) {
	d.mu.Lock()
	var tabs []*launcherTab
	for _, tab := range d.launchers {
		if tab.office {
			tabs = append(tabs, tab)
		}
	}
	d.mu.Unlock()
	stamps := []procStamp{}
	for _, tab := range tabs {
		pid, started := tab.stamp()
		if pid <= 0 || started <= 0 {
			return nil, false
		}
		stamps = append(stamps, procStamp{pid: uint32(pid), started: started})
	}
	return stamps, true
}

// rememberTombs is the deck's config.json, where a forget the store hadn't taken is kept (rememberTomb), and on a Mac
// the grants' generation, in its sealed part (rememberBook.generations). Never called with d.mu held.
func (d *Deck) rememberTombs() rememberTombs {
	return rememberTombs{
		read: func() *rememberTomb {
			d.mu.Lock()
			defer d.mu.Unlock()
			if t := d.config.RememberForgotten; t != nil {
				kept := *t
				return &kept
			}
			return nil
		},
		write: func(t *rememberTomb) error {
			// Never "kept" while the records' key can't be read, as setGeneration: keepRecord would write nothing and
			// say nil (RTRMBMACSTORE O2).
			if recordsHeldOnly() {
				return errRecordsHeld
			}
			d.mu.Lock()
			defer d.mu.Unlock()
			d.config.RememberForgotten = t
			return d.config.saveChecked()
		},
		generation: func() int {
			d.mu.Lock()
			defer d.mu.Unlock()
			return d.config.RememberGeneration
		},
		setGeneration: func(n int) error {
			// Never "done" while the records' key can't be read: config.json would keep what it held (keepRecord).
			if recordsHeldOnly() {
				return errRecordsHeld
			}
			d.mu.Lock()
			defer d.mu.Unlock()
			d.config.RememberGeneration = n
			return d.config.saveChecked()
		},
	}
}

// MARK: The store

// The grant's names in the system's store, as the GM's token's are (gmTokenService): a generic credential
// smolcorp-gm:remembered-gm in Windows' Credential Manager.
const (
	rememberService = "smolcorp-gm"
	rememberAccount = "remembered-gm"
)

// rememberStoreWithin is how long a call to the system's store may take: a timeout counts as a failure (RTRMBCORE
// O5), so the start's flush and the phone's Forget can't hang on it.
const rememberStoreWithin = 3 * time.Second

var errRememberTimeout = errors.New("the system's store didn't answer in time")

// keyringRememberStore keeps the grant as JSON in the system's store through go-keyring, as the GM's token is: get,
// set and remove are its calls (keyring.Get, Set and Delete under rememberService and rememberAccount). Never a file
// in its place: a store that refuses refuses Remember. One call at a time, each bounded by within: one that ran over
// still holds the turn till it ends, so the next can't overtake it.
type keyringRememberStore struct {
	get    func() (string, error)
	set    func(string) error
	del    func() error
	within time.Duration
	turn   chan struct{}
}

func newKeyringRememberStore(get func() (string, error), set func(string) error, del func() error) *keyringRememberStore {
	return &keyringRememberStore{get: get, set: set, del: del, within: rememberStoreWithin, turn: make(chan struct{}, 1)}
}

// boundedCall is call, made once the store's turn is free, or errRememberTimeout once within is up.
func boundedCall[T any](s *keyringRememberStore, call func() (T, error)) (T, error) {
	var none T
	deadline := time.NewTimer(s.within)
	defer deadline.Stop()
	select {
	case s.turn <- struct{}{}:
	case <-deadline.C:
		return none, errRememberTimeout
	}
	type answer struct {
		value T
		err   error
	}
	done := make(chan answer, 1)
	go func() {
		defer func() { <-s.turn }()
		value, err := call()
		done <- answer{value, err}
	}()
	select {
	case got := <-done:
		return got.value, got.err
	case <-deadline.C:
		return none, errRememberTimeout
	}
}

func (s *keyringRememberStore) read() (*rememberGrant, error) {
	value, err := boundedCall(s, s.get)
	switch {
	case errors.Is(err, keyring.ErrNotFound):
		return nil, nil
	case err != nil:
		return nil, err
	}
	var g rememberGrant
	if err := json.Unmarshal([]byte(value), &g); err != nil {
		return nil, err
	}
	return &g, nil
}

func (s *keyringRememberStore) write(g rememberGrant) error {
	value, err := json.Marshal(g)
	if err != nil {
		return err
	}
	_, err = boundedCall(s, func() (struct{}, error) { return struct{}{}, s.set(string(value)) })
	return err
}

// remove deletes the grant: none there is done too (RTRMBCORE O7).
func (s *keyringRememberStore) remove() error {
	_, err := boundedCall(s, func() (struct{}, error) { return struct{}{}, s.del() })
	if errors.Is(err, keyring.ErrNotFound) {
		return nil
	}
	return err
}
