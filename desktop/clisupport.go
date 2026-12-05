package desktop

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
)

// Which support folder a run of smolcorp uses, and so whose keys it reads and sends, is decided by one rule,
// supportFor (FXCLISUPPORT, FXCLISUPPORTR1). Before it, only attach and tmux looked for a test copy's folder: a tester's
// `SMOLCORP_PORT=7790 smolcorp run claude`, aimed at a test copy, kept the office's folder, and its launcher sent the
// office's hook key to port 7790. Now:
//
//   - the office's own port, with no test copy's folder named, is the office's own folder, as found (paths.go). So is
//     the office's port with its own folder named: the Mac app's engine names its folder to everything it starts, the
//     office's own included (Engine.swift's environment). A folder whose record says its office is on another port
//     (officeproof.go) sends nothing there: that office's keys never go to 7710;
//   - another port, with no folder named or the office's own named (as the office on that port names it to its
//     windows), is the office on a port of its own, with the folder this home gives it (Linux and Windows read
//     SMOLCORP_PORT; docs/windows-linux.md). Nothing of that folder is read for, sent to or done to that port until the
//     Smolcorp there proves it is the office that wrote the folder's record (officeProofRefusal): a live port, or a
//     live pid, is no proof;
//   - another port, with SMOLCORP_TEST_SUPPORT_DIR naming a whole path that holds an office's record (office-proof),
//     is that office's folder, whatever this run's home finds (RT126CLISUPPORTR1 N1): the office on that port names it
//     to its windows, which may run with another home. It is never taken as a test copy's: its keys go there only once
//     the Smolcorp there proves it is that office, as above;
//   - another port, with SMOLCORP_TEST_SUPPORT_DIR naming a whole path that isn't an office's folder, is that test
//     copy's folder;
//   - anything else is refused, in words, before a file is read: a folder that isn't a whole path, or a test copy's
//     folder with the office's port (a test copy's key never goes to the office).
//
// cmd/smolcorp's main calls UseSupportFolder before its command, and supportWays says how each command comes by its
// folder. A key a command sends is read through officeKey alone, which sends another port nothing unless the folder
// was decided for that port (and, the office's, proved there); the hook decides for the port its command names
// (hookKeyFor). A key read from a test copy's folder, or from the office's for another port, is never read through a
// link, nor, a copy's, as one of the office's own files by another name (keyFileRefusal).

// supportWay is how a command of smolcorp's comes by its support folder.
type supportWay string

const (
	// supportDecidedFirst: UseSupportFolder decides it before the command runs, or refuses the command.
	supportDecidedFirst supportWay = "decided first"
	// supportDecidedAtItsKey: the hook, whose port is its command's (--port) as much as SMOLCORP_PORT: supportFor
	// decides for that port at its one read, the key file (hookKeyFor); a desk's own key reads no file (on a Mac, the
	// core hands it over on its socket in the folder supportFor names for that port, HandoverSocket).
	supportDecidedAtItsKey supportWay = "decided at its key"
	// supportGiven: the Mac app's engine, given its folder and its port on its command line by the app (RunCore).
	supportGiven supportWay = "given by the app"
	// supportUnread: reads nothing in the support folder and sends none of its keys, so nothing is decided and nothing
	// refused.
	supportUnread supportWay = "reads nothing there"
)

// supportWays is every command cmd/smolcorp's main knows, by its first word ("sandbox connect" by its two), and how
// it comes by its support folder. A command that isn't here reads nothing there: main only says its usage.
//
// The "reads nothing there" ones, and what they read instead:
//   - gm, status, desks, say, hire, open and mcp (internal/gm): the GM's token or a hire's key from the environment,
//     or a tool's key asked for in the app's window; never a file (gm.Env's SupportDir is never called). On a Mac, gm
//     and mcp ask the core for the GM's token, and a hire's gm send for its send key, on its socket in the folder
//     supportFor names, for the office's own port or a test copy's decided for that port alone (HandoverSocket).
//     `gm login --tmux` runs through `smolcorp tmux`'s own entry, which decides (runOwnerTmuxCall);
//   - api-key-helper: on a Mac, the core's answer on that same socket, for the desk it runs under; it reads no file
//     and sends nothing;
//   - guard: its rules file only, named by --rules or else the office's as found (internal/guard's supportFile), never
//     by the environment, which a hire sets as it likes; it reads no key and sends nothing;
//   - desk-start: its socket, the core's pid and its ticket, all on its command line;
//   - sandbox (enter, check, command, used) and sandbox connect: internal/sandbox, which never reads the support folder;
//   - version and help.
var supportWays = map[string]supportWay{
	"":                supportDecidedFirst, // the app, with its icon in the tray
	"serve":           supportDecidedFirst,
	"run":             supportDecidedFirst,
	"hook":            supportDecidedAtItsKey,
	"api-key-helper":  supportUnread,
	"desk-start":      supportUnread,
	"tmux":            supportDecidedFirst,
	"attach":          supportDecidedFirst,
	"sandbox connect": supportUnread,
	"sandbox":         supportUnread,
	"setup":           supportDecidedFirst,
	"demo":            supportDecidedFirst,
	"gm":              supportUnread,
	"status":          supportUnread,
	"desks":           supportUnread,
	"say":             supportUnread,
	"hire":            supportUnread,
	"open":            supportUnread,
	"guard":           supportUnread,
	"mcp":             supportUnread,
	"quit":            supportDecidedFirst,
	"hold":            supportDecidedFirst,
	"core":            supportGiven,
	"version":         supportUnread,
	"--version":       supportUnread,
	"help":            supportUnread,
	"--help":          supportUnread,
	"-h":              supportUnread,
}

// commandOf is the command args name, as supportWays and main's switch spell it: "" for the app.
func commandOf(args []string) string {
	switch {
	case len(args) == 0:
		return ""
	case len(args) > 1 && args[0] == "sandbox" && args[1] == "connect":
		return "sandbox connect"
	}
	return args[0]
}

// UseSupportFolder decides the support folder of this run of smolcorp, for the command args name, before the
// command reads anything there: cmd/smolcorp's main calls it first. A refusal is said in its words, and the command
// doesn't run.
func UseSupportFolder(args []string) error { return useSupportFolderWith(args, os.Getenv) }

// useSupportFolderWith is UseSupportFolder with getenv as this process's environment.
func useSupportFolderWith(args []string, getenv func(string) string) error {
	if supportWays[commandOf(args)] != supportDecidedFirst {
		return nil
	}
	return useSupportFolderFor(Port, getenv)
}

// supportDecision is what useSupportFolderFor decided: for which port, whether the folder is a test copy's, the
// office's own folder as it was found before (paths.go), which a test copy's folder must never be, nor its keys be read
// from another office's folder named from this home, and the folder it pointed everything at.
type supportDecision struct {
	port  int
	test  bool
	found string
	dir   string
}

// supportDecided is this process's decision, nil until one is made.
var supportDecided atomic.Pointer[supportDecision]

// useSupportFolderFor decides the folder for a run aimed at port (supportFor) and points everything kept in the
// support folder at it, or says why it refused, having changed nothing. The office on a port of its own keeps the
// office's folder: what goes to that port is proved there first (officeKeyRefusal).
func useSupportFolderFor(port int, getenv func(string) string) error {
	found := foundFolder()
	dir, test, err := supportForFound(port, getenv, found)
	if err != nil {
		return err
	}
	// A test copy's folder moves every file there; the office's (on its port or another) is the one found, put back
	// should a decision before this one have moved them.
	if dir != supportDir {
		pointSupportAt(dir)
	}
	supportDecided.Store(&supportDecision{port: port, test: test, found: found, dir: supportDir})
	return nil
}

// foundFolder is the folder this run's home finds (paths.go): the support folder until a decision, then the one found
// at the decision, while the folder it chose is still the one used (nothing but a decision moves it in a command; the
// Mac app's core is given its own). A second decision in one process (attach and tmux decide again after main) keeps
// it, so a named office's keys are still compared with the home's (keyFoldersBeside, RT126CLISUPPORTR2 O2′).
func foundFolder() string {
	if d := supportDecided.Load(); d != nil && d.dir == supportDir {
		return d.found
	}
	return supportDir
}

// officeFolder is the office's folder this process uses: the support folder (the one its home finds, or another
// office's named, supportFor), unless a decision moved it to a test copy's: then the one found before.
func officeFolder() string {
	if d := supportDecided.Load(); d != nil && d.test {
		return d.found
	}
	return supportDir
}

// supportFor is the one rule (above): the folder a run aimed at port uses, by getenv, and whether it is a test copy's,
// or why there is none.
func supportFor(port int, getenv func(string) string) (dir string, test bool, err error) {
	return supportForFound(port, getenv, officeFolder())
}

func supportForFound(port int, getenv func(string) string, office string) (string, bool, error) {
	officePort := portFromEnvironment("")
	named := getenv(testSupportVariable)
	switch {
	case port == officePort && named == "":
		return office, false, nil
	case port == officePort && filepath.IsAbs(named) && isSupportFolder(named, office):
		return office, false, nil
	case port == officePort:
		return "", false, fmt.Errorf("%s names a test copy's folder, but the port is the office's own (%d), so nothing was read or sent: "+
			"a test copy's key never goes to the office. Set SMOLCORP_PORT to that copy's port, or unset %s.", testSupportVariable, officePort, testSupportVariable)
	case named == "":
		// The office on a port of its own: its folder, whose keys go there only once it proves it (officeProofRefusal).
		return office, false, nil
	case !filepath.IsAbs(named):
		return "", false, fmt.Errorf("%s (%q) isn't a whole path, so nothing was read or sent: name the copy's support folder from the root.", testSupportVariable, named)
	case isSupportFolder(named, office):
		// The office on a port of its own, its folder named, as it names it to its windows (windowScriptLines): the same.
		return office, false, nil
	case holdsOfficeProof(named):
		// Another office's folder, named from a home that finds another (a window of the office on this port, run by a
		// terminal with a home of its own): that office's, proved before any key of it goes anywhere (officeKeyRefusal).
		return filepath.Clean(named), false, nil
	}
	return filepath.Clean(named), true, nil
}

// isSupportFolder says whether a and b are one folder: the same path once cleaned, or the same folder on disk (a link to
// it, a path spelled another way). Only the folders are looked at, never a file in them.
func isSupportFolder(a, b string) bool {
	if filepath.Clean(a) == filepath.Clean(b) {
		return true
	}
	infoA, errA := os.Stat(a)
	infoB, errB := os.Stat(b)
	return errA == nil && errB == nil && os.SameFile(infoA, infoB)
}

// officeKey is the key in file (hookKeyFile, selftestKeyFile), read to be sent to the Smolcorp on port: only when
// this run's folder is that port's (officeKeyRefusal), and else nothing is read. From a test copy's folder, or the
// office's for another port, never through a link, nor a copy's as one of the office's files (keyFileRefusal).
func officeKey(file string, port int) (string, error) {
	if err := officeKeyRefusal(port); err != nil {
		if errors.As(err, new(nothingListens)) {
			return "", err // nothing answers there: no key to send, as no file is (FXRAISEPROOFR1 N1)
		}
		return "", sendRefusal{err}
	}
	if d := supportDecided.Load(); port != portFromEnvironment("") && d != nil {
		if err := keyFileRefusal(file, keyFoldersBeside(d.test, supportDir, d.found)...); errors.Is(err, os.ErrNotExist) {
			return "", err
		} else if err != nil {
			return "", sendRefusal{err}
		}
	}
	data, err := readKeyFile(file)
	return strings.TrimSpace(string(data)), err
}

// sendRefusal is why nothing was read or sent to a port because this run may not send there: the port isn't this
// folder's office's, the Smolcorp there didn't prove it is that office, or the key isn't a file of the folder's own
// (officeKeyRefusal, keyFileRefusal, provingClient). Its words are the refusal's. A key that simply isn't there is
// none, nor a port where nothing answers (nothingListens), so a caller can tell "refused" from "nothing to send"
// (FXRAISEPROOF, FXRAISEPROOFR1 N1).
type sendRefusal struct{ error }

func (r sendRefusal) Unwrap() error { return r.error }

// keyFoldersBeside is the folders whose keys a key read from dir for another port must never be (keyFileRefusal), when
// office is the folder this run's home finds: a test copy's folder (copy), that office's; an office's folder named from
// a home that finds another, both, its own other keys included; the office's own folder (dir is office), none, for it
// holds its keys already (RT126CLISUPPORTR1 O5).
func keyFoldersBeside(copy bool, dir, office string) []string {
	switch {
	case copy:
		return []string{office}
	case !isSupportFolder(dir, office):
		return []string{office, dir}
	}
	return nil
}

// readKeyFile reads a key officeKey sends: a variable, so the rows see every read.
var readKeyFile = os.ReadFile

// officeKeyRefusal is why nothing of this run's folder may go to port, nor be done to the Smolcorp there, or nil:
//   - the office's port takes the office's folder's key, never a test copy's, nor that of a folder whose record says
//     its office is on another port;
//   - another port takes the key of a test copy's folder decided for that very port, or the office's own once the
//     Smolcorp there proved it is the office of this folder (officeProofRefusal); never anything else, whatever
//     listens there.
func officeKeyRefusal(port int) error {
	d := supportDecided.Load()
	officePort := portFromEnvironment("")
	if port == officePort {
		if d != nil && d.test {
			return errors.New("this run's folder is a test copy's, and its key never goes to the office's port")
		}
		if other, ok := officeOnAnotherPort(officeFolder()); ok {
			return keptOnAnotherPort{fmt.Errorf("this folder is the office's on port %d (its record says so: %s), so nothing was read or sent to port %d: "+
				"set SMOLCORP_PORT=%d to reach it, or, if that office quit, start Smolcorp on port %d with this folder to make it this office's again. %s",
				other, officeFolder(), port, other, port, takeFolderBackByHand(officeFolder())), other}
		}
		return nil
	}
	switch {
	case d != nil && d.port == port && d.test:
		return nil
	case d != nil && d.port == port:
		return officeProofRefusal(port, officeFolder())
	}
	return fmt.Errorf("port %d isn't the office's (%d), and this run's folder wasn't decided for it, so no key was read or sent: "+
		"set %s to a test copy's support folder, or run the command with SMOLCORP_PORT=%d.", port, officePort, testSupportVariable, port)
}
