package desktop

import (
	"cmp"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Sauzze/smolcorp/internal/claudeenv"
	"github.com/Sauzze/smolcorp/internal/disclaim"
)

// Hiring from the office, as the Mac app's Deck.hire: a new terminal window
// with the agent set up for new hires at work in it, or a role's agent,
// started on the role. Hired at a desk whose key is pinned to a project, it
// starts in that project's folder, so it sits down at that desk; otherwise in
// the folder set up for new hires.
//
// The window runs the launcher, `smolcorp run --hire <token> <agent>`, or
// `--role <id>` for a role, so the deck can press its keys as for any agent
// started through Smolcorp. The token is the deck's own, made for this hire:
// the launcher hands it back as it connects, and the desk it was hired at
// goes to the first session in it. Only ids and folders are on its command
// line, never a role's instructions, which the launcher reads from setup.
//
// Where the window opens is a terminal installed here (see hireOpeners), or
// a tmux session of its own, with a window showing it; with no desktop to
// open a window on, as over SSH, the tmux session alone.
//
// On Windows, with the beta switch on, a Claude role's hire goes through the
// launcher engine instead (hirelauncher.go): the window runs the launcher, which
// asks the app for the hire's start environment once, so no secret is on a command line.

const (
	// How long after a hire the next is refused. A second tap, or a second
	// phone, would otherwise open a second window before the first new hire
	// has reached the deck.
	hireCooldown = 5 * time.Second
	// How long a hire's launcher has to connect and its agent to report, to
	// take its desk: long enough for a trust prompt left waiting a while.
	hiredTabWait = 15 * time.Minute
)

// pendingHire is a hire whose launcher hasn't connected yet.
type pendingHire struct {
	// The desk it was hired at, with a set number of desks, or -1; and its
	// floor, 0 for the ground floor, whose desks are the keys.
	desk  int
	floor int
	at    time.Time
	// For an engine hire (hirelauncher.go): its id in the registry, which its launcher
	// then carries; and what its launcher may ask for once, before the agent starts.
	hireID string
	env    *hireStartEnv
	// A General Manager hired the plain way: env is its token alone, for its launcher, asked for with no id.
	plainGM bool
	// A plain hire made on a Mac while the owner had the sandbox off: its launcher starts it outside one, and its desk
	// is tagged No sandbox (FXSWITCHPLAIN).
	sandboxOff bool
	// A plain hire's desk, with a worktree of its own (plainhireend.go): its launcher carries it, so the hire is ended
	// once that launcher is gone.
	plainDesk string
	// The desk its launcher's sandbox is told (--desk), worktree or not: its own folder hires/<ownDesk>; and the Claude
	// folder it's hired on (--claude-config), "" for ~/.claude.
	ownDesk, ownConfig string
}

// hireToken is the only shape of token a launcher may hand back: newID's.
var hireToken = regexp.MustCompile(`^[0-9A-F]{32}$`)

// placeIdentity is the only shape of a folder's identity a launcher takes (`--place-id`): folderIdentity's.
var placeIdentity = regexp.MustCompile(`^[0-9]{1,20}:[0-9]{1,20}$`)

// hireOpener is a terminal a hire's window can open in.
type hireOpener struct {
	id, name string
	// program is what's looked for on PATH to know it's installed.
	program string
	// args are the terminal's arguments to run command in folder.
	args func(folder string, command []string) []string
	// open, where set, opens the window itself, in place of args: the Mac
	// app's Terminal, iTerm2 and Ghostty under its engine (hire_darwin.go).
	// It gives the window's record, or "" for none.
	open func(folder string, command []string) (window string, err error)
}

// installedOpeners are the terminals here that can open a hire's window, in
// the order they're offered. A variable, for the tests.
var installedOpeners = func() []hireOpener {
	var found []hireOpener
	for _, opener := range hireOpeners {
		if opener.program == "" {
			found = append(found, opener)
		} else if _, err := exec.LookPath(opener.program); err == nil {
			found = append(found, opener)
		}
	}
	return found
}

// tmuxPath is tmux, where it's installed and this system has it; a variable,
// for the tests.
var tmuxPath = func() string {
	if !hasTmuxHires {
		return ""
	}
	return findTmux()
}

// macShell is the shell a Mac with no SHELL starts, as Terminal and the Mac's
// engine do (TerminalDrivers.swift): zsh, so your ~/.zprofile and ~/.zshrc
// still give the PATH your agents are on.
const macShell = "/bin/zsh"

// tmuxPlaces are where tmux may be besides this program's PATH, as the Mac's
// engine looks (Tmux.path in TerminalDrivers.swift): a program opened from
// the Finder or the Dock has only launchd's PATH, which has no Homebrew.
// A variable, for the tests.
var tmuxPlaces = []string{"/opt/homebrew/bin", "/usr/local/bin", "/opt/local/bin", "/usr/bin"}

// tmuxLoginPath is the PATH your login shell sets, for a tmux somewhere
// stranger (a home folder's own bin, Nix, Linuxbrew): never waited for, as
// the deck's lock may be held. Until the shell has said, it's nothing, and
// the shell is asked in the background (Serve asks at start). A variable,
// for the tests.
var tmuxLoginPath = func() []string {
	if loginPathKnown.Load() {
		return loginPath
	}
	if loginPathAsking.CompareAndSwap(false, true) {
		go askLoginPath()
	}
	return nil
}

// bundledTmux is the tmux that came with Smolcorp, or "": beside this program in the Mac app
// (Contents/Resources/bin, where its tmux is put next to the core), or in ~/.local/lib/smolcorp on Linux.
// A variable, for the tests. Looked up each time, not kept: an app that was replaced while this runs
// must not leave a path that's gone.
var bundledTmux = bundledTmuxBesideThisProgram

func bundledTmuxBesideThisProgram() string {
	program, err := executable()
	if err != nil {
		return ""
	}
	return bundledTmuxFor(program, homeDir, runtime.GOOS)
}

// bundledTmuxFor is the bundled tmux of a Smolcorp running as program, on goos with home as the home folder:
// next to the program (with its links resolved: Setup links smolcorp into Terminal's PATH, and the bundle is
// still beside the real file), then in Linux's library folder. "" when neither has a tmux you can run.
func bundledTmuxFor(program, home, goos string) string {
	if resolved, err := filepath.EvalSymlinks(program); err == nil {
		program = resolved
	}
	if path := trustedExecutableIn(filepath.Dir(program), "tmux"); path != "" {
		return path
	}
	if goos == "linux" && home != "" {
		return trustedExecutableIn(filepath.Join(home, ".local", "lib", "smolcorp"), "tmux")
	}
	return ""
}

// findTmux is the tmux program, or "": the one that came with Smolcorp, then on this program's PATH,
// then in the usual places, then on the PATH your login shell sets. The shell is asked only when the
// first three have nothing.
func findTmux() string {
	if path := bundledTmux(); path != "" {
		return path
	}
	if path, err := exec.LookPath("tmux"); err == nil {
		return path
	}
	for _, folder := range tmuxPlaces {
		if path := executableIn(folder, "tmux"); path != "" {
			return path
		}
	}
	for _, folder := range tmuxLoginPath() {
		if path := executableIn(folder, "tmux"); path != "" {
			return path
		}
	}
	return ""
}

// recordedTmux is the tmux that started the hire server on socket, as its registry row says (TmuxProgram), when
// that file is still a program you can run; "" for a hire with no path recorded (made before 1.26), one that
// isn't on socket, or a tmux that's gone or refused. The tmux that started a server drives it while it can: a
// later tmux may not speak the same protocol.
func recordedTmux(socket string) string {
	path, _, _ := recordedTmuxChecked(socket)
	return path
}

// recordedTmuxChecked is recordedTmux that also says what it skipped: when the row names a tmux that isn't used,
// path is "", recorded is that name and why says why (see untrustedWhy). With no tmux recorded all three are "".
func recordedTmuxChecked(socket string) (path, recorded, why string) {
	// Only a hire's own socket has a row: any other tab's tmux (a tab polls) costs no registry read.
	if !hasTmuxHires || !strings.HasPrefix(filepath.Base(socket), hireSocketPrefix) && deskSocketID(socket, testCopyPort()) == "" {
		return "", "", ""
	}
	for _, h := range readRegistry(registryPath(), false).hires {
		if h.TmuxProgram == "" || h.TmuxSocket == "" || !sameSocket(h.TmuxSocket, socket) {
			continue
		}
		if !filepath.IsAbs(h.TmuxProgram) {
			return "", h.TmuxProgram, "it isn't a full path"
		}
		if why := untrustedWhy(filepath.Dir(h.TmuxProgram), filepath.Base(h.TmuxProgram)); why != "" {
			return "", h.TmuxProgram, why
		}
		return h.TmuxProgram, h.TmuxProgram, ""
	}
	return "", "", ""
}

// skippedTmuxLogged holds the hires (socket and recorded path) whose skipped tmux has been said, so it is one
// line per hire, not one per poll.
var (
	skippedTmuxMu     sync.Mutex
	skippedTmuxLogged = map[string]bool{}
)

// sayTmuxSkipped logs, once per socket and recorded path, that the tmux a hire's row names isn't used, why, and
// the tmux that drives its server instead: a different tmux never takes over a running server unsaid.
func sayTmuxSkipped(socket, recorded, why, instead string) {
	if recorded == "" {
		return
	}
	key := filepath.Clean(socket) + "\x00" + recorded
	skippedTmuxMu.Lock()
	seen := skippedTmuxLogged[key]
	skippedTmuxLogged[key] = true
	skippedTmuxMu.Unlock()
	if !seen {
		log.Printf("tmux: the hire on %s was started by %s, which isn't used: %s. %s drives it instead.", filepath.Base(socket), recorded, why, instead)
	}
}

// recordableTmux is program as a hire's row keeps it: with its links resolved, so a tmux that is a link by design
// (Homebrew's /opt/homebrew/bin/tmux) is recorded as the file it points to, which trustedExecutableIn accepts, while
// a link put there later is refused.
func recordableTmux(program string) string {
	if resolved, err := filepath.EvalSymlinks(program); err == nil {
		return resolved
	}
	return program
}

// sameSocket says whether a and b are one socket file, however spelt (tmux says /private/tmp for /tmp).
func sameSocket(a, b string) bool {
	return filepath.Clean(a) == filepath.Clean(b) || physical(filepath.Dir(a)) == physical(filepath.Dir(b)) && filepath.Base(a) == filepath.Base(b)
}

// tmuxDriving is the tmux to run for the hire server on socket: its recorded one, else tmuxPath (today's
// order, bundled first).
func tmuxDriving(socket string) string {
	path, recorded, why := recordedTmuxChecked(socket)
	if path != "" {
		return path
	}
	instead := tmuxPath()
	if deskSocketID(socket, testCopyPort()) != "" {
		instead = bundledTmux() // a sandboxed desk's (SA-M6): never another tmux
	}
	sayTmuxSkipped(socket, recorded, why, instead)
	return instead
}

// tmuxProgram is what a tab's tmux command runs: tmux where it was found, or
// the bare name, left to the PATH (a system with no tmux then fails to start
// it, as before). It looks for itself, not through tmuxPath, which the tests
// stand in for.
func tmuxProgram() string {
	if hasTmuxHires {
		if path := findTmux(); path != "" {
			return path
		}
	}
	return "tmux"
}

// tmuxProgramFor is tmuxProgram for a tab on socket: the tmux that started that hire's server when its row says
// so (recordedTmux).
func tmuxProgramFor(socket string) string {
	path, recorded, why := recordedTmuxChecked(socket)
	if path != "" {
		return path
	}
	instead := tmuxProgram()
	if deskShapedSocket(socket) {
		instead = bundledTmux() // a sandboxed desk's place, however spelt (SA-M6, FXDESKCASE): never another tmux
	}
	sayTmuxSkipped(socket, recorded, why, instead)
	return instead
}

// executableIn is folder/name when that is a program you can run, or "".
func executableIn(folder, name string) string {
	if folder == "" {
		return ""
	}
	path := filepath.Join(folder, name)
	if info, err := os.Stat(path); err == nil && !info.IsDir() && info.Mode().Perm()&0o111 != 0 {
		return path
	}
	return ""
}

// trustedExecutableIn is folder/name when that is a program you can run and nobody else could have swapped: a
// regular file, not a link, with an execute bit, that isn't group- or world-writable, in a folder that isn't
// world-writable; else "". For the paths Smolcorp runs without the user having chosen them (the bundled tmux, the
// one a hire's row records), never for the usual places, where a link is how Homebrew puts tmux.
func trustedExecutableIn(folder, name string) string {
	if untrustedWhy(folder, name) != "" {
		return ""
	}
	return filepath.Join(folder, name)
}

// untrustedWhy is why trustedExecutableIn refuses folder/name, in words for a log line, or "" when it accepts it.
// A Windows computer has no execute bits on a regular file, so it always lands on "can't be run" there: tmux isn't
// run on Windows.
func untrustedWhy(folder, name string) string {
	if folder == "" {
		return "it has no folder"
	}
	info, err := os.Lstat(filepath.Join(folder, name))
	switch {
	case err != nil:
		return "it's gone"
	case !info.Mode().IsRegular():
		return "it isn't a regular file (a link, or a folder)"
	case info.Mode().Perm()&0o111 == 0:
		return "it can't be run"
	case info.Mode().Perm()&0o022 != 0:
		return "it's writable by others"
	}
	if dir, err := os.Stat(folder); err != nil {
		return "its folder is gone"
	} else if dir.Mode().Perm()&0o002 != 0 {
		return "its folder is writable by others"
	}
	return ""
}

// canOpenWindows is whether there's a desktop to open a hire's window on: a
// variable, for the tests.
var canOpenWindows = hasDesktop

// startHire starts a hire's terminal, and lets it run: a variable, for the
// tests.
var startHire = startAndWait

// hireWays is where hires can open: the terminals installed, and whether
// tmux is there. With no desktop, no terminal can open a window.
func hireWays() (terminals []hireOpener, tmux bool) {
	if canOpenWindows() {
		terminals = installedOpeners()
	}
	return terminals, tmuxPath() != ""
}

// hireTerminal is the terminal hires open in: the one chosen in setup while
// it's installed, else the first that is, or none.
func hireTerminal(chosen string, terminals []hireOpener) (hireOpener, bool) {
	if i := slices.IndexFunc(terminals, func(o hireOpener) bool { return o.id == chosen }); i >= 0 {
		return terminals[i], true
	}
	if len(terminals) == 0 {
		return hireOpener{}, false
	}
	return terminals[0], true
}

// canHireHere is whether a hire could open anywhere at all.
func canHireHere() bool {
	terminals, tmux := hireWays()
	return len(terminals) > 0 || tmux
}

// unfencedNote is the office's line for a hire that won't get Smolcorp's
// fence (Claude Code's deny rules and the guard, hiresettings.go), or "" for
// one that will. It follows hireAs: the fence is written only for a role's
// Claude Code hire made by the engine, in tmux (hireengine.go), or on Windows
// in the launcher's window behind the beta switch (hirelauncher.go). A hire at
// a pinned desk, or on a floor with a folder of its own, takes the old way too;
// the snapshot can't tell which desk will be held, so those get no line.
// worktreesFolder is where hires' worktrees are made: config.json's hireWorktrees,
// as the Mac's Deck.hire places them (HireDesk.place), else given ("" for beside
// the repo). Their fire and clean-up look there too. With the lock held.
func (d *Deck) worktreesFolder(given string) string {
	if d.config.HireWorktrees != "" {
		return d.config.HireWorktrees
	}
	return given
}

func (d *Deck) unfencedNote(roleID, program string, terminals []hireOpener, tmux bool) string {
	agent := Agent(program)
	// On a Mac, a Codex, Gemini CLI, OpenCode or Grok hire doesn't start at all yet: the office says why when it's
	// tapped.
	if why := notOnAMacYet(agent, d.deskSandboxInForce()); why != "" {
		return why
	}
	if agent != Claude {
		if name := agent.Name(); name != "" {
			return name + " hires don't get Smolcorp's fence: they run with their own settings."
		}
		return "This hire doesn't get Smolcorp's fence: it runs with its own settings."
	}
	terminal, hasTerminal := hireTerminal(d.config.HireTerminal, terminals)
	if roleID == "" {
		// Under the Mac app, with the manager on, it isn't started at all (hireAsWith).
		if d.config.ManagerEnabled && underMacApp(terminal, hasTerminal) {
			return macHireNoRoleUnfenced
		}
		return "A hire with no role doesn't get Smolcorp's fence: it runs with its own settings."
	}
	inTmux := tmux && (d.config.HireInTmux || !hasTerminal || underMacApp(terminal, hasTerminal))
	if hasTmuxHires && inTmux || !inTmux && launcherHires && d.config.HireManagedWindows && hasTerminal {
		return ""
	}
	if !hasTmuxHires {
		return "On Windows, only managed hires (a beta, off by default) get Smolcorp's fence: this one runs with its own settings."
	}
	return "Outside tmux, this hire doesn't get Smolcorp's fence: it runs with its own settings. Start inside tmux, in setup, gives it the fence."
}

// hire opens a new hire's terminal, as the Mac app's: see the top of this
// file. desk and roleID are as the phone sent them, either empty.
func (d *Deck) hire(desk, roleID string) (int, string) {
	return d.hireAs(desk, roleID, 0, false)
}

// hireUpstairs is a hire at an empty desk on floor, 1 for 2F up to 5 for 6F,
// from the office: it sits there. It starts in the floor's folder when the
// floor has one rule (see FloorRule), else in the folder for new hires.
func (d *Deck) hireUpstairs(floor, desk, roleID string) (int, string) {
	return d.hireUpstairsIn(floor, desk, roleID, "")
}

// hireUpstairsIn is hireUpstairs into project, the one picked in the folder for hires ("" for none: projectFirst).
func (d *Deck) hireUpstairsIn(floor, desk, roleID, project string) (int, string) {
	n, err := strconv.Atoi(floor)
	if err != nil || n < 0 || n >= floorCount {
		return http.StatusBadRequest, "Unknown floor"
	}
	return d.hireWith(hireSpec{desk: desk, roleID: roleID, floor: n, project: project})
}

// hireFromSetup is a hire of roleID asked for on the setup page, on this
// computer: hiring needn't be on for the phones. With no folder for new hires
// it's refused (setupHireNeedsFolder), never started in your home folder.
func (d *Deck) hireFromSetup(roleID string) (int, string) {
	return d.hireAs("", roleID, 0, true)
}

// hooksNotConnected is why a hire of agent can't go ahead, or "" when that
// agent reports to this Smolcorp, as the setup checklist says. A session only
// exists once a hook posts, so a hire made without hooks would never show up
// at a desk. Other agents' hooks don't matter to this hire, and an agent with
// no settings folder yet, which Connect can't reach, is left to its terminal.
// Only Connect in setup is named: smolcorp setup leaves agents you disconnected.
var hooksNotConnected = hooksRefusal

func hooksRefusal(agent Agent) string {
	if !slices.Contains(foundAgents(), agent) {
		return ""
	}
	if c := hooksCheck([]Agent{agent}, isConnected, hooksPointHere); c.Status == checkFix {
		return "Connect your agents first: " + c.Detail + " Press Connect in setup."
	}
	return ""
}

// setupHireNeedsFolder is a hire from the setup page with no folder for your
// hires, or one that's gone: the page points at Start here's folder step. The
// same words as the GM route's refusal (POST /setup/hire/gm) on both apps.
const setupHireNeedsFolder = "Choose the folder for your hires first: it's the first step of Start here."

// Refusals of a hire that would otherwise start without its fence, or on the wrong Claude account.
const (
	// Since 1.25.0 the Mac has no other engine to go back to (M7): each says only what to do here.
	macHireNeedsTmux      = "Hires need tmux on your Mac to start fenced: install it, then hire again."
	macHirePinnedUnfenced = "A hire at a desk or floor pinned to a folder can't start fenced yet: hire at another desk."
	// The GM's route names a floor, never a desk: only a floor's own folder pins it, and another floor is its way out.
	macGMHirePinnedUnfenced = "A hire on a floor with a folder of its own can't start fenced yet: hire on another floor."
	// Setup's sheet picks the desk pinned to the folder itself, so another desk isn't its way out.
	macSetupHirePinnedUnfenced = "A hire in a folder a desk or floor is pinned to can't start fenced yet: unpin that folder."
	// A role whose agent isn't one Smolcorp knows: the Swift engine started it as Claude Code, fenced.
	macHireUnknownAgent = "A role whose agent Smolcorp doesn't know can't start fenced yet: set its agent to Claude Code in setup."
	// The GM on another agent: only the engine starts a GM on a Mac, and it starts Claude Code alone.
	macGMNeedsClaude = "On a Mac the General Manager runs Claude Code: set its role's agent to Claude Code in setup, then hire it again."
	// Anyone's hire (no role) with the manager on: the Swift engine fenced it, the engine only hires a role.
	macHireNoRoleUnfenced = "A hire with no role can't start fenced yet: pick a role."
	// A test copy's Claude hire that only the plain way could start (PLAINENV1: it would report to your own Smolcorp).
	plainHireInTestCopy = "A test copy starts a hire only in tmux, at a desk that isn't pinned, so this one wasn't started."
	// Setup's hire that went the plain way, said with its answer (setuphire.go).
	setupHireNotPassedOn = "It starts the old way: your task and answers weren't passed on, and it asks its role's questions itself."
)

// underMacApp is whether hires open through the Mac app (`smolcorp core`,
// hire_darwin.go): there, a role's Claude hire is always the engine's.
func underMacApp(terminal hireOpener, hasTerminal bool) bool {
	return host != nil || hasTerminal && terminal.open != nil
}

func (d *Deck) hireAs(desk, roleID string, floor int, fromSetup bool) (int, string) {
	return d.hireAsWith(desk, roleID, floor, fromSetup, nil)
}

// hireAsWith is hireAs, with what setup's own hire says besides (setuphire.go),
// or nil: its folder, answers, task, account, model and nickname.
func (d *Deck) hireAsWith(desk, roleID string, floor int, fromSetup bool, extra *setupHire) (int, string) {
	return d.hireWith(hireSpec{desk: desk, roleID: roleID, floor: floor, fromSetup: fromSetup, extra: extra})
}

// hireSpec is a hire's request, as hireAs, setup's hire and POST /setup/gm/hire make it: the one hire path.
type hireSpec struct {
	desk, roleID string
	floor        int
	fromSetup    bool
	extra        *setupHire // setup's own hire (setuphire.go), or nil
	folder       string     // asked for and checked by the caller; "" is the folder for new hires
	fenced       bool       // only a fenced way (the tmux engine, or the launcher's): 409 where a plain terminal would open
	seat         *int       // when set, is given the desk the hire takes
	// The Claude account Start here's GM hire (POST /setup/hire/gm, as the Mac's DeckRouter) or the GM route
	// names ("" for none), and whether Start here's GM gets a worktree of its own (worktree=1); nil for the
	// path's own way. Setup's sheet says both in extra.
	account  string
	worktree *bool
	// The GM route's task, into the hire's brief as the Mac's BriefContext.task ("" for none); setup's sheet
	// says its own in extra.
	task string
	// The GM route's model and nickname, checked by it (gmHire), into the engine's request as setup's sheet's are
	// ("" for the role's own model, and no nickname).
	model, nickname string
	// The scope of a GM held to one project, which the GM route checked folder against: its place is made only in
	// that folder, still held where it is made (prepareHire). nil for none.
	held *gmScope
	// The project the office's hire picked in the folder for hires, by name, on a Mac with the sandbox on
	// (FXHIREPROJECTSR4, projectFirst); "" for none yet.
	project string
	// A start of your Claude Code held while Smolcorp was still checking its folder, made again once that's done
	// (Deck.startOnceChecked): its gate waits as long as a listing may take, and it isn't held again.
	checked bool
	// placed, when set, is given where this hire works (d.lastPlace as hiredInto set it), read under the lock as the
	// hire ends: the GM route's answer, which another hire made meanwhile can't change (FXCOREWORKTREES126).
	placed *hiredPlace
	// resume: Start here's conversation to keep (DSGMRESUME §1.5), or the GM route's (gmHireResume), checked and held
	// open by its route before anything is made; the engine copies it, and hireWith lets it go whatever happens. nil
	// for none.
	resume *resumeSource
	// grant: for the GM route's, the owner's yes it needs, asked of the grant record as asker (decideResume) once every
	// refusal that needs no ask has passed, before the cooldown is spent or anything is made; what that came to is
	// given to asked. nil for a conversation the owner picked, or none.
	grant *resumeGrant
	asker actor
	asked *verdict
	// answered, for the GM route's, is told the hire's row once the engine's start of it is under way (its checks, its
	// worktree and its start ticket done): the route answers then (gmhire.go, FXGMHIRETIMEOUT). nil for none.
	answered func(Hire)
}

// claudeStartsHeld are the starts of your Claude Code waiting for the listings around their folder (Deck.startOnceChecked).
// Tests wait for them.
var claudeStartsHeld sync.WaitGroup

// startOnceChecked makes the start s again, by itself, once the listings asked for in or around folder are done: a
// start held only because Smolcorp was still checking needs no second request (SIERRA's first condition on
// FXCLAUDESUMOPENR3 B). It goes through every check of a hire again, the gate too; one only a hire at that moment
// holds back is tried again after the cooldown, three times at most. What it came to is logged.
func (d *Deck) startOnceChecked(s hireSpec, folder string) {
	s.seat, s.checked = nil, true
	claudeStartsHeld.Add(1)
	go func() {
		defer claudeStartsHeld.Done()
		waitClaudeListings(func(p claudePending) bool { return claudeNear(folder, p.Place) }, claudeListingWaitMost)
		status, message := d.hireWith(s)
		for try := 0; status == http.StatusTooManyRequests && try < 3; try++ {
			time.Sleep(hireCooldown)
			status, message = d.hireWith(s)
		}
		if status == http.StatusNoContent {
			log.Printf("hire: your Claude Code in %s started, once Smolcorp had checked what hires left there.", folder)
		} else {
			log.Printf("hire: your Claude Code in %s didn't start once Smolcorp had checked what hires left there: %s", folder, message)
		}
	}()
}

// fenceRefusal is why a fenced hire of program can't be made, or "": a plain terminal has no guard.
// Under the Mac app, a missing tmux (M4's words) and a pinned folder are said in the engine's own words.
func fenceRefusal(program, pinned string, tmux, launcher, macApp bool) string {
	switch {
	// An ACP agent that runs its tools inside itself is said by name: the fence only reaches what goes through
	// Smolcorp, and it doesn't. One the list doesn't have, or one that doesn't (none yet; hiring is A5's), falls to
	// the line below.
	case acpUnfenced(Agent(program)):
		return Agent(program).Name() + " runs its tools itself, so Smolcorp can't fence it: the General Manager doesn't hire it."
	case Agent(program) != Claude:
		return "The General Manager hires only Claude roles: Smolcorp can't fence another agent."
	case pinned != "" && macApp:
		return macGMHirePinnedUnfenced
	case pinned != "":
		return "The General Manager doesn't hire into a pinned desk's or a floor's own folder."
	case tmux, launcherHires && launcher:
		return ""
	case macApp:
		return macHireNeedsTmux
	case launcherHires:
		return `Turn on managed windows ("hireManagedWindows": true in config.json, then restart Smolcorp): the General Manager hires only into a hire Smolcorp can fence.`
	}
	return "Install tmux: the General Manager hires only into a hire Smolcorp can fence."
}

// hireWith is hireAs for a hireSpec.
func (d *Deck) hireWith(s hireSpec) (int, string) {
	defer s.resume.Close() // the engine has copied it by then, or nobody will
	desk, roleID, floor, fromSetup, extra := s.desk, s.roleID, s.floor, s.fromSetup, s.extra
	// The Claude accounts a hire may name: their folders are looked in without the lock, as setup's own list is.
	d.mu.Lock()
	accounts := slices.Clone(d.config.ClaudeProfiles)
	d.mu.Unlock()
	if extra == nil {
		accounts = claudeAccountList(accounts)
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	defer func() { // with the lock held, before it's let go
		if s.placed != nil {
			*s.placed = d.lastPlace
		}
	}()
	if !d.config.HiringEnabled && (!fromSetup || s.fenced) {
		return http.StatusForbidden, hiringOff
	}
	pinned := ""
	// Any free desk can be hired at, and the hire sits there; with no desk
	// chosen, it takes the first free one.
	held := -1
	if floor > 0 {
		// Upstairs, at a desk nobody sits at: its floor's folder, if the floor has one.
		_, overflow := d.layout()
		seated, _ := d.seatedBuilding(overflow)
		seatedAt := func(i int) bool {
			return slices.ContainsFunc(seated[floor], func(p seatedPerson[*Session]) bool { return p.desk == i })
		}
		index, err := strconv.Atoi(desk)
		if desk == "" && (extra != nil || s.fenced) {
			// From setup or the GM route, which name a floor and no desk: its first free one.
			index, err = 0, nil
			for index < desksPerFloor && seatedAt(index) {
				index++
			}
			if index == desksPerFloor && s.fenced {
				return http.StatusConflict, checkedFloors(d.config.Floors)[floor].Name + " is full."
			}
		}
		if err != nil || index < 0 || index >= desksPerFloor {
			return http.StatusBadRequest, "Unknown desk"
		}
		if seatedAt(index) {
			return http.StatusConflict, "Someone's at that desk already."
		}
		if !d.hasRoom(floor, "") {
			return http.StatusConflict, checkedFloors(d.config.Floors)[floor].Name + " is full."
		}
		held = index
		if s.seat != nil {
			*s.seat = index
		}
		pinned, _ = existingFolder(floorFolder(d.config.FloorRules, floor))
	} else if desk != "" {
		keys, _ := d.layout()
		// With Auto, the office also offers the desks after the last: a hire adds them.
		index, err := strconv.Atoi(desk)
		if err != nil || index < 0 || index >= mostKeys {
			return http.StatusBadRequest, "Unknown desk"
		}
		if index < len(keys) && keys[index].pin != nil {
			pinned, _ = existingFolder(*keys[index].pin)
		}
		if index >= len(keys) || keys[index].pin == nil {
			if index < len(keys) && keys[index].session != nil {
				return http.StatusConflict, "Someone's at that desk already."
			}
			// Any free desk can be hired at, and the hire sits there. The first free one (or the
			// one after the last) is where a hire with no desk goes anyway, so it isn't held.
			first := slices.IndexFunc(keys, func(k deckKey) bool { return k.pin == nil && k.session == nil })
			if first < 0 {
				first = len(keys)
			}
			if index != first {
				held = index
			}
		}
	} else if s.seat != nil {
		if !d.hasFreeKey() {
			return http.StatusConflict, "Every desk on the ground floor is taken. Fire someone there, or free a desk, to make room."
		}
		keys, _ := d.layout()
		if *s.seat = slices.IndexFunc(keys, func(k deckKey) bool { return k.pin == nil && k.session == nil }); *s.seat < 0 {
			*s.seat = len(keys)
		}
	}
	folder := pinned
	if extra != nil && extra.Folder != "" {
		// The folder setup chose, checked already, before a desk's or a floor's.
		folder = extra.Folder
	} else if folder == "" && s.folder != "" {
		// The GM route's folder, checked already; a pinned one is refused (fenceRefusal).
		folder = s.folder
	}
	general := folder == "" // the folder for hires, rather than one asked for or pinned
	if folder == "" {
		var ok bool
		if folder, ok = existingFolder(d.config.HireFolder); !ok && fromSetup {
			return http.StatusConflict, setupHireNeedsFolder
		}
		if !ok {
			return http.StatusConflict, hireFolderFirst
		}
	}
	program := d.config.HireAgent
	if roleID != "" {
		i := slices.IndexFunc(d.config.Roles, func(r Role) bool { return r.ID == roleID })
		if i < 0 {
			return http.StatusNotFound, "That role isn't there any more. Pick another."
		}
		program = d.config.Roles[i].Agent
	}
	// An ACP agent isn't hired yet (A5's): refused on every path, before its program is looked for anywhere and
	// before any account is asked about, so nothing can run its "acp:<id>" name as a program. The GM route, and the
	// GM's token on setup's hire, get the fence's sentence; the owner, a line that says it's coming.
	if Agent(program).IsACP() {
		return http.StatusConflict, acpHireRefusal(program, s.fenced || extra != nil && extra.byGM)
	}
	// One GM per office, by whichever route it is hired, claimed until this hire is done: no bring back starts an
	// old GM while this one is between its check and its row (claimGMHire).
	if roleID == "gm" {
		release, err := d.claimGMHire()
		if err != nil {
			return refusalStatus(err), err.Error()
		}
		defer release()
	}
	// With more than one Claude account, every way in names one (the Mac's Deck.hire, C05): the office's
	// hires, Anyone's, the GM route's and Start here's. Setup's sheet has asked already, in the same words,
	// and found the account's folder (setupHireRequest), where a hire on the API-key account names none.
	account, configDir := s.account, ""
	if extra != nil {
		account, configDir = extra.Account, extra.configDir
	} else if agentOrClaude(program) == Claude {
		// The office's own hire (its /act, on the ground floor or upstairs) can't name one: it goes on the one chosen
		// under Settings › Hires and roles › Hire on, or is refused in words that say where to choose it (FXHIREACCOUNT).
		// One chosen that has gone is refused whatever the count, never swapped for the only one left. Start here's
		// (fromSetup) and the GM route's (fenced) keep naming their own.
		if strings.TrimSpace(account) == "" && !fromSetup && !s.fenced && (d.config.HireAccount != "" || len(accounts) > 1) {
			var status int
			var why string
			if account, status, why = hireOnAccount(d.config.HireAccount, accounts); status != 0 {
				return status, why
			}
		}
		if status, why := claudeAccountRefusal(account, accounts); status != 0 {
			return status, why
		}
		if named, ok := claudeAccountNamed(account, accounts); ok && named.Name != claudeDefaultName {
			configDir = named.Dir
		}
	}
	// A conversation kept is the account's the hire is made on: one checked on another (the list of accounts changed
	// since) isn't carried.
	if s.resume != nil {
		if agentOrClaude(program) != Claude {
			return http.StatusConflict, "Only a Claude Code hire can keep a conversation."
		}
		if s.resume.projects != filepath.Join(cmp.Or(configDir, filepath.Join(homeDir, ".claude")), "projects") {
			return http.StatusConflict, "Your Claude accounts changed while Smolcorp checked that conversation: try again."
		}
	}
	// What the engine is told of an account, a worktree, a task, a model or a nickname that setup's sheet didn't send
	// (Start here's, the GM route's).
	engineExtra := extra
	if extra == nil && (account != "" || s.worktree != nil || s.task != "" || s.model != "" || s.nickname != "" || s.held != nil || s.resume != nil) {
		engineExtra = &setupHire{Account: account, configDir: configDir, Worktree: s.worktree == nil || *s.worktree, Task: s.task,
			Model: s.model, Nickname: s.nickname, held: s.held, resume: s.resume}
	} else if s.held != nil {
		// Only the GM route holds a hire to a scope, and it sends no setup sheet: one that did would drop the scope.
		return http.StatusConflict, gmScopeNeedsEngine
	}
	// T721, on every hire route, before anything is made or the cooldown is spent (a test copy never hires
	// on the default account).
	if err := testCopyRefusal(testCopyPort(), program, configDir); err != nil {
		return refusalStatus(err), err.Error()
	}
	// A hire the General Manager asked for (its route, or its token on Setup's hire) has its own lock and its own
	// cooldown, never the deck's (FXCOREWORKTREES126, item 5): its git may wait on a FIFO in a repo it can write, and
	// that holds only its own request, for one deadline at most (gmHireDeadline), never the owner's or Setup's hires.
	gmAsked := s.fenced || extra != nil && extra.byGM
	hiring, lastHire := &d.hiring, &d.lastHire
	if gmAsked {
		hiring, lastHire = &d.gmAskedHiring, &d.gmLastHire
	}
	if *hiring || time.Since(*lastHire) < hireCooldown {
		return http.StatusTooManyRequests, "Hired a moment ago. Try again in a few seconds."
	}
	terminals, tmux := hireWays()
	terminal, hasTerminal := hireTerminal(d.config.HireTerminal, terminals)
	if !hasTerminal && !tmux {
		return http.StatusConflict, "There's no terminal here to open a hire in."
	}
	macApp, claudeRole := underMacApp(terminal, hasTerminal), roleID != "" && agentOrClaude(program) == Claude
	// A fenced hire (the GM route's, decided as the GM's whoever calls it) that no fenced way could take is
	// refused here, before anything is made (gates.go).
	if s.fenced {
		ask := fenceAsk{program: program, pinned: pinned, tmux: tmux, launcher: d.config.HireManagedWindows && hasTerminal, macApp: macApp}
		if v := d.decide(actorGM, action{hire: &ask}); !v.allowed() {
			return v.status, v.why
		}
	}
	// On a Mac, a Codex, Gemini CLI, OpenCode or Grok hire can't start in its sandbox yet (notonamac.go): refused on
	// every hire route while the sandbox is in force, before the cooldown is spent or anything is looked for or made.
	// With the owner's switch off it starts without one, tagged, as any hire then does. The GM route has said its own
	// sentence above: it hires only Claude roles anywhere.
	if why := notOnAMacYet(agentNamed(program), d.deskSandboxInForce()); why != "" {
		return http.StatusConflict, why
	}
	// A conversation of the owner's the GM asks to carry into this hire: the owner's yes, asked last of what needs no
	// ask, so a retry while they haven't answered spends neither the cooldown nor a yes (RT126GMRESUMEDR1 N6). The
	// grant record has a lock of its own, never the deck's.
	if s.grant != nil {
		// The agent and its hooks, which the hire checks below once the cooldown is spent, are checked first too, so a
		// yes is never spent on a hire refused for them (RT126GMRES-R6A O3). Without the lock, as below; then the
		// cooldown again, as another hire may have started meanwhile.
		d.mu.Unlock()
		why := agentMissing(program)
		if why == "" && (testCopyPort() == 0 || agentOrClaude(program) != Claude) {
			why = hooksNotConnected(Agent(program))
		}
		d.mu.Lock()
		if why != "" {
			return http.StatusConflict, why
		}
		if *hiring || time.Since(*lastHire) < hireCooldown {
			return http.StatusTooManyRequests, "Hired a moment ago. Try again in a few seconds."
		}
		v := d.decide(s.asker, action{resume: s.grant})
		if s.asked != nil {
			*s.asked = v
		}
		if !v.allowed() {
			return v.status, v.why
		}
	}
	*lastHire = time.Now()
	// A GM's hire's one deadline (gmHireDeadline): no git of it starts after. Any other's for its place's check and
	// making (hirePlaceDeadline, RT126SWEEP4 part 3's B1), the GM's then being its own.
	var gitBy time.Time
	placeBy := lastHire.Add(hirePlaceDeadline)
	if gmAsked {
		gitBy = lastHire.Add(gmHireDeadline)
		placeBy = gitBy
	}
	// Until it's done, however long the lock is let go, which may be longer
	// than the cooldown: no second hire takes the same desk meanwhile.
	*hiring = true
	defer func() { *hiring = false }() // with the lock held again
	// Its agent must be there where the hire runs, or setup says why here,
	// rather than the hire's window in a line of its own.
	d.mu.Unlock()
	missing := agentMissing(program)
	d.mu.Lock()
	if missing != "" {
		*lastHire = time.Time{}
		return http.StatusConflict, missing
	}
	// After the agent is known to be there: not installed is the clearer thing
	// to say. Without the lock: it reads the agents' settings files.
	// A test copy's Claude hire reports through its own settings file, not the account's hooks (as the Mac's).
	d.mu.Unlock()
	why := ""
	if testCopyPort() == 0 || agentOrClaude(program) != Claude {
		why = hooksNotConnected(Agent(program))
	}
	d.mu.Lock()
	if why != "" {
		*lastHire = time.Time{}
		return http.StatusConflict, why
	}

	// In tmux when chosen, or when there's no window to open. Agent windows in
	// the background (T796): in tmux, with no window, as without a terminal.
	// Under the Mac app, a role's Claude hire is the engine's whatever the tmux
	// choice: it runs in its own tmux server and its window is attached through
	// the app, so it is fenced as the Swift engine's are. A fenced hire (the GM
	// route's) is in tmux whenever there is tmux.
	background := backgroundHires(d.config, tmux)
	inTmux := tmux && (d.config.HireInTmux || !hasTerminal || background || macApp && claudeRole || s.fenced)
	showWindow := hasTerminal && !background
	// A role's Claude hire goes through the engine, at the desk chosen too (it
	// is seated there when its session appears); the rest open as they did.
	// A pinned desk stays on the old path: the engine's hire sits in a
	// worktree, whose session is a project of its own, so it wouldn't be seated
	// at its pinned desk.
	if roleID != "" && pinned == "" && Agent(program) == Claude {
		if inTmux {
			// The office's own hire into the folder for hires, on a Mac with the sandbox on: the project it works in is
			// picked first, and it is hired into that (FXHIREPROJECTSR4). Every other route's folder is checked once the
			// hire's place is known (runManagedHire), and again at each start (makeDeskSandbox).
			// It is told the project picked, rather than asked which (FXPICKEDPROJECT).
			project := ""
			if general && extra == nil && !fromSetup && !s.fenced && roleID != gmRole && d.hiresSandboxed() {
				picked, status, answer := d.projectFirst(folder, s.project)
				if status != 0 {
					*lastHire = time.Time{} // nobody was hired, so the pick needn't wait
					return status, answer
				}
				folder, project = picked, s.project
			}
			if s.answered != nil {
				// Only the GM route's hire says when its start is under way; it sends no setup sheet (engineExtra is
				// its own, or nil for a hire that names nothing more: the same request, a worktree of its own).
				if engineExtra == nil {
					engineExtra = &setupHire{Worktree: true}
				}
				engineExtra.answered = s.answered
			}
			if status, message, handled := d.managedHireWith(roleID, folder, project, terminal, showWindow, held, floor, engineExtra, gitBy); handled {
				return status, message
			}
		} else if launcherHires && d.config.HireManagedWindows && hasTerminal && !onAPIKey(extra) && (extra == nil || extra.Scope == "") {
			// Beta: in a window run by the launcher, only where that is made and the switch is on. The GM route's
			// task and account go with it whole (setup's sheet keeps its way through the launcher: its account alone).
			var routeExtra *setupHire
			if s.fenced {
				routeExtra = engineExtra
			}
			if status, message, handled := d.managedLauncherHire(roleID, folder, terminal, hasTerminal, held, floor, engineExtra, routeExtra, gitBy); handled {
				return status, message
			}
		}
	}
	// A conversation kept is copied by the engine alone: any other way would start the hire fresh while the owner asked
	// to keep it. Start here's General Manager's (s.resume), then setup's sheet's (extra.resume), each in its own words.
	if s.resume != nil {
		*lastHire = time.Time{}
		return http.StatusConflict, "Only a hire Smolcorp starts in its own tmux can keep a conversation: start fresh."
	}
	if extra != nil && extra.resume != nil {
		*lastHire = time.Time{}
		return http.StatusConflict, resumeNeedsEngine
	}
	// A General Manager held to one project (gmscope.go) keeps its scope only in the engine's registry row:
	// any other way would drop it, so it is refused rather than hired unscoped.
	if extra != nil && extra.Scope != "" {
		*lastHire = time.Time{}
		return http.StatusConflict, gmScopeNeedsEngine
	}
	// The plain path, through the launcher: it writes no fence and starts on the default account.
	// Under the Mac app, a hire the Mac would manage (the manager on, a worktree asked for, or the
	// GM) starts fenced or not at all, as the Swift engine's Deck.open does.
	if macApp && claudeRole && (d.config.ManagerEnabled || extra != nil && extra.Worktree || roleID == gmRole) {
		*lastHire = time.Time{}
		switch {
		case !tmux:
			return http.StatusConflict, macHireNeedsTmux
		case Agent(program) != Claude:
			// Not pinned: the engine only took it as Claude Code if its agent says so.
			return http.StatusConflict, macHireUnknownAgent
		case extra != nil:
			return http.StatusConflict, macSetupHirePinnedUnfenced
		}
		return http.StatusConflict, macHirePinnedUnfenced
	}
	// The General Manager on an agent that isn't Claude Code (the switch off, or notOnAMacYet said so above) would go
	// the plain way, whose launcher sets the GM's token on the agent: on a Mac no environment may hold it, as any
	// program of the owner's can read one (gmhandover.go). Only the engine starts a GM there, with its marker.
	if gmHandOverHere && macApp && roleID == gmRole {
		*lastHire = time.Time{}
		return http.StatusConflict, macGMNeedsClaude
	}
	// A hire with no role isn't the engine's: under the Mac app, with the manager on, it would start
	// unfenced. Agent(program): the hire agent always loads as a known one (loadConfig, as the
	// Mac's Config), so this is the Mac's hiredAgent(role: nil).
	if macApp && roleID == "" && Agent(program) == Claude && d.config.ManagerEnabled {
		*lastHire = time.Time{}
		return http.StatusConflict, macHireNoRoleUnfenced
	}
	// A hire on the API-key account is the engine's or nobody's: the launcher can't give it the key,
	// and a plain terminal would start it on the subscription.
	if onAPIKey(extra) {
		*lastHire = time.Time{}
		return http.StatusConflict, apiKeyNeedsEngine
	}
	// The backstop of a fenced hire (the GM route's) that no fenced way took: never a plain terminal.
	// fenceRefusal has already refused every such hire before anything was made, so this isn't reached
	// while the two agree: it is there in depth, so a change to one can't open a plain terminal unseen.
	if s.fenced {
		*lastHire = time.Time{}
		return http.StatusConflict, "The General Manager hires only into a hire Smolcorp can fence, and this one couldn't be."
	}
	// A test copy's plain hire: no settings of the copy's own, so it would report to your own Smolcorp.
	if agentOrClaude(program) == Claude && testCopyPort() != 0 {
		*lastHire = time.Time{}
		return http.StatusConflict, plainHireInTestCopy
	}
	// A plain hire's launcher starts its agent in a sandbox on a Mac (plainHireSandboxed): the office's own plain hire
	// into the folder for hires picks its project first, as the engine's does (FXHIREPROJECTSR5, N1). The GM's place
	// is never one project: it isn't asked.
	plainDesk, plain, project := "", Hire{}, ""
	var pickedArgs []string // what its launcher is told of the project picked, after --desk
	var placedArgs []string // for a desk with no worktree: its folder as the rule judged it (--place), after those
	placedNote := ""        // gmFolderLine, for a hire placed in a General Manager's own folder (hiregmfolder.go)
	if plainHireSandboxed(*d.config) {
		if general && extra == nil && !fromSetup && roleID != gmRole {
			picked, status, answer := d.projectFirst(folder, s.project)
			if status != 0 {
				*lastHire = time.Time{} // nobody was hired, so the pick needn't wait
				return status, answer
			}
			folder, project = picked, s.project
		}
		// Its place is refused here as its launcher's start would refuse it (makeDeskSandbox), by any route: the
		// projects folder or home, or a folder holding one, or a folder in no repo that holds one (FXHIREPROJECTSR5).
		d.mu.Unlock()
		why := hirePlaceWords(folder, gitUntil(runGit, placeBy))
		d.mu.Lock()
		if why != "" {
			*lastHire = time.Time{}
			return http.StatusConflict, why
		}
		// Ruling (W) (FXHIREPROJECTSR7): by any route, it works in a worktree of its own, on its own branch,
		// hire/<desk>/…, made as the engine's hire's is (prepareHire), and its launcher's sandbox is that desk's
		// (--desk): no plain hire works in the owner's checkout, so a repo there is never one a desk changed. A
		// folder in no repo it works in itself, as before. The GM aside: its place is its own.
		if roleID != gmRole {
			plainDesk = plainDeskIDNew()
			name := roleID
			if name == "" {
				name = string(agentOrClaude(program))
			}
			worktrees := d.config.HireWorktrees
			d.mu.Unlock()
			place, err := prepareHire(hireRequest{HireID: plainDesk, Name: name, Folder: folder, Worktree: true},
				hirePlaceOptions{Worktrees: worktrees, PortFree: func(int) bool { return true }, Hold: true,
					Git: gitUntil(runGit, placeBy)})
			releaseHirePorts(place.Ports) // a plain hire's row keeps no ports
			d.mu.Lock()
			if err != nil {
				*lastHire = time.Time{}
				var refused *hireRefusal
				if errors.As(err, &refused) {
					return refused.Status, refused.Message
				}
				return http.StatusInternalServerError, err.Error()
			}
			folder = place.Folder
			if placedInGMFolder(place.Note) {
				placedNote = place.Note
			}
			// A role's hire is told the project picked, rather than asked which, by its launcher (FXPICKEDPROJECT): the
			// project's name and its own worktree's branch go with it.
			if project != "" && roleID != "" && plainProjectName(project) {
				pickedArgs = []string{"--project", project}
				if place.Branch != "" {
					pickedArgs = append(pickedArgs, "--branch", place.Branch)
				}
			}
			// A folder it works in itself: its launcher's start checks it still leads where the rule judged it
			// (FXGMHIRENOGIT126R4, R10), and is still the folder that was there (FXRC3FIXR1, RT126RC3FIX's F-c), as an
			// engine desk's start does. One whose links couldn't be resolved is said with none, and its start refused.
			if place.Worktree == "" && place.Resolved != "" {
				placedArgs = []string{"--place", place.Resolved}
				if place.ResolvedID != "" {
					placedArgs = append(placedArgs, "--place-id", place.ResolvedID)
				}
			}
			// On record until its end, as the engine's row is, so its worktree and branch get the fire's clean-up and its
			// recap once its launcher is gone (plainhireend.go). A folder in no repo has none: nothing to end.
			if place.Worktree != "" {
				plain = Hire{ID: plainDesk, Name: name, Role: roleID, Folder: keptPath(folder), Branch: place.Branch, Worktree: keptPath(place.Worktree),
					Repo: place.Repo, Started: float64(time.Now().UnixMilli()), State: "working"}
				if err := keepPlainHire(plain); err != nil {
					log.Printf("hire: plain hire %s's record: %v", plainDesk, err)
				}
			}
			// Its own worktree is new to Claude Code: trusted for the account it starts on, as the engine's hire's is
			// (prepareHire), so it doesn't stop at "trust this folder?". Best done: if it can't be, Claude Code asks. Its
			// worktree as prepareHire gave it, resolved and checked, never its path resolved again (FXGMHIRENOGIT126R5).
			if place.Worktree != "" && agentOrClaude(program) == Claude {
				if err := preTrust(trustedSpelling(place), claudeJSON(configDir), nil); err != nil {
					log.Printf("hire: a plain hire's worktree wasn't trusted beforehand: %v", err)
				}
			}
		}
	}
	token := newID()
	command := []string{commandLineProgram(), "run", "--hire", token}
	if plainDesk != "" {
		command = append(command, "--desk", plainDesk)
		command = append(command, pickedArgs...)
		command = append(command, placedArgs...)
	}
	// Claude Code starts on the account it's hired on, whatever the terminal's shell sets (PLAINENV1): a named one's
	// folder, from setup's confirmed list (configDir), goes with it; without one, the launcher takes CLAUDE_CONFIG_DIR
	// out, so it runs on ~/.claude (plainHireEnv).
	if agentOrClaude(program) == Claude && configDir != "" {
		command = append(command, "--claude-config", configDir)
	}
	if pinned != "" && floor == 0 {
		command = append(command, "--pinned")
	}
	// The sandbox's switch covers a plain hire too (FXSWITCHPLAIN): off, a Mac's plain hire starts outside its sandbox,
	// tagged No sandbox (plainHireTag), as the engine's desks started now do. The switch as the core holds it, sealed;
	// its launcher reads it again as it starts (launcherRun.sandboxed). Elsewhere nothing changes: no plain hire has one.
	// The switch itself, not plainHireSandboxed: a test whose launchers are stand-ins (plainHiresSandboxed false) still
	// tags only a hire made with the switch off.
	sandboxOff := launcherSandboxes && d.config.SandboxOff
	if sandboxOff {
		command = append(command, "--sandbox-off")
	}
	if roleID != "" {
		// The launcher reads the role again: it must still have the agent looked for.
		command = append(command, "--agent", program, "--role", roleID)
	} else {
		// The agent looked for, whatever setup changed meanwhile.
		command = append(command, program)
	}
	// Your own Claude Code isn't started where a hire left a .claude or an .mcp.json, listed now and held for you
	// (CLAUDEPLANT1): a desk not fired yet, or the GM, may have made one since its last listing. The listings are the
	// worker's, waited for without the lock (d.hiring holds the desk meanwhile) for a few seconds: one not done by then
	// is said, and this start goes ahead by itself once it's done (FXCLAUDESUMOPENR3 B).
	if agentOrClaude(program) == Claude {
		hires, wait := officeHires(), claudeCheckWait
		if s.checked {
			wait = claudeListingWaitMost
		}
		d.mu.Unlock()
		why, checking := claudeGateWithin(folder, hires, wait)
		d.mu.Lock()
		if why != "" {
			*lastHire = time.Time{}
			if checking && !s.checked {
				d.startOnceChecked(s, folder)
				why += " Your Claude Code then starts there by itself: there's nothing to do."
			}
			return http.StatusConflict, why
		}
	}
	// A plain hire (not the engine's: a pinned desk, another agent, no role)
	// isn't on a tmux server of its own, so in the background nothing but
	// `tmux attach` would show it, and it has no "Open a window": it opens in
	// its window as before (T796).
	plainInTmux := tmux && (d.config.HireInTmux || !hasTerminal)
	// A General Manager hired this way (Windows without managed windows, a computer without tmux) gets its token as
	// the engine's GM does (hirelauncher.go): made new at its hire, and handed to its launcher alone, over loopback,
	// before the agent starts (hirestartenv.go). Never on its command line, in a file, or through its window's
	// environment, which never carries it (hireEnvironment) and which a terminal may start afresh (GMTOKENWIN1).
	gmToken := ""
	var start *hireStartEnv
	if roleID == gmRole {
		d.mu.Unlock()
		gmToken = d.newGMToken() // without the lock: it writes to the secret store
		d.mu.Lock()
		if gmToken == "" {
			*lastHire = time.Time{}
			if recordsHeldOnly() {
				// Its token can't be kept while the records' key can't be read (gmTokenKeeper.writeNow).
				return http.StatusConflict, recordsHeldAnswer
			}
			return http.StatusInternalServerError, "Couldn't make the General Manager's token."
		}
		start = &hireStartEnv{Set: map[string]string{gmTokenEnvironment: gmToken}}
	}
	for kept, pending := range d.hires {
		if time.Since(pending.at) > hiredTabWait {
			delete(d.hires, kept)
		}
	}
	// Kept before its window opens, so a launcher quick to ask for its start finds it.
	d.hires[token] = &pendingHire{desk: held, floor: floor, at: time.Now(), env: start, plainGM: start != nil, sandboxOff: sandboxOff, plainDesk: plain.ID, ownDesk: plainDesk, ownConfig: configDir}
	// Opened outside the lock: the terminal may take a moment to start.
	d.mu.Unlock()
	err := openHire(command, folder, terminal, hasTerminal, plainInTmux)
	d.mu.Lock()
	if err != nil {
		// Nobody was hired, so the next try needn't wait, and its token goes, the GM's with it if it's still the GM's.
		// A plain hire's worktree goes too, as no launcher ever opened in it.
		*lastHire = time.Time{}
		delete(d.hires, token)
		if plain.ID != "" {
			go d.endPlainHire(plain)
		}
		if gmToken != "" && constantTimeEqual(d.gmToken, gmToken) {
			d.gmToken = "" // d.mu is held: clearGMToken would take it again
			d.gmTokenChanged()
		}
		name := terminal.name
		if plainInTmux {
			name = "tmux"
		}
		return http.StatusInternalServerError, name + " didn't open"
	}
	// The folder it starts in, first among setup's recent ones (the Mac's Deck.open, Config.noteHire).
	d.config.noteHireFolder(folder)
	d.config.save()
	if extra != nil {
		// Setup's sheet is told: only the engine's hires get its task and answers, in a BRIEF. And, placed in a General
		// Manager's own folder, that no git runs there.
		return http.StatusNoContent, strings.TrimSpace(setupHireNotPassedOn + " " + placedNote)
	}
	return http.StatusNoContent, ""
}

// agentMissing is why a hire of an agent's program can't start, or "": a
// variable, for the tests.
var agentMissing = hireAgentMissing

// agentNotFoundMessage says that the login shell hires open in doesn't find
// program, and how to put that right: with the folder Smolcorp itself finds
// it in, foundAt, when there's one.
func agentNotFoundMessage(program, shell, foundAt string) string {
	name := Agent(program).Name()
	if name == "" {
		name = program
	}
	shell = filepath.Base(shell)
	file := loginFile(shell)
	if foundAt == "" {
		return fmt.Sprintf("Can't hire: %s isn't installed, or your login shell (%s), where hires start, doesn't find %s. "+
			"Install %s, or add the folder it's in to your PATH in %s, then hire again.", name, shell, program, name, file)
	}
	folder := filepath.Dir(foundAt)
	line := fmt.Sprintf(`export PATH="%s:$PATH"`, strings.Replace(folder, homeDir, "$HOME", 1))
	if shell == "fish" {
		line = "fish_add_path " + strings.Replace(folder, homeDir, "~", 1)
	}
	return fmt.Sprintf("Can't hire: your login shell (%s), where hires start, doesn't find %s, which is in %s. "+
		"Add this line at the end of %s, then hire again: %s", shell, program, trimmed(folder), file, line)
}

// loginFile is the file a login shell reads that's yours to change, as the
// home folder has it.
func loginFile(shell string) string {
	switch shell {
	case "zsh":
		return "~/.zprofile"
	case "fish":
		return "~/.config/fish/config.fish"
	case "bash":
		// Bash reads the first of these it finds, and ~/.profile only without either.
		for _, name := range []string{".bash_profile", ".bash_login"} {
			if fileExists(filepath.Join(homeDir, name)) {
				return "~/" + name
			}
		}
	}
	return "~/.profile"
}

// whereAppFinds is where program is, as Smolcorp sees it: on its own PATH,
// or in a folder agents' installers put them in. "" when it's in neither.
func whereAppFinds(program string) string {
	if found, err := exec.LookPath(program); err == nil {
		return found
	}
	for _, folder := range []string{".local/bin", ".npm-global/bin", ".bun/bin", ".claude/local"} {
		if candidate := filepath.Join(homeDir, folder, program); fileExists(candidate) {
			return candidate
		}
	}
	return ""
}

// openHire opens command in folder: in a window of terminal, or in a tmux
// session on a server of its own (plainHireTmux), shown in a window of terminal when there is one.
// command is the launcher (`smolcorp launch`), started as it is, never
// through a login shell of Smolcorp's: the launcher finds the agent and
// checks it (RT126SG2 B3, SANDBOX-PLAN §4 g6, g7).
func openHire(command []string, folder string, terminal hireOpener, hasTerminal, inTmux bool) error {
	if !inTmux {
		return openWindow(terminal, folder, command)
	}
	return openHireInTmux(command, folder, terminal, hasTerminal)
}

// openWindow starts terminal, showing command in folder.
func openWindow(terminal hireOpener, folder string, command []string) error {
	_, err := showWindow(terminal, folder, command)
	return err
}

// showWindow is openWindow, and the record of the window it opened, "" for
// none: only a terminal the Mac app opens gives one (hirewindows.go).
func showWindow(terminal hireOpener, folder string, command []string) (string, error) {
	// A test copy opens no window of the owner's terminal app, whichever way it's asked (RTCH N1): a hire that
	// would open one fails, saying so; one in tmux (the switch for it, or no terminal) never gets here.
	if why := testCopyKeepsAway(testCopyKeepsTerminal); why != "" {
		return "", errors.New(why)
	}
	if terminal.open != nil {
		return terminal.open(folder, command)
	}
	args := terminal.args(folder, command)
	cmd := disclaim.Cmd(exec.Command(args[0], args[1:]...))
	cmd.Dir = folder
	cmd.Env = hireEnvironment()
	prepareHireWindow(cmd, terminal.id)
	return "", startHire(cmd)
}

// hireEnvironment is this app's environment, less what says where it was
// started: a hire is in a terminal of its own, not the one Smolcorp was
// started from, nor a headless run. It never carries the GM's token.
// Nor another hire's send key or hook key (each desk's start gives its own).
// The office's own hires never get the port and support folder the Mac app
// names its engine by: a Mac-engine hire doesn't have them either, and
// `smolcorp` finds the office without them. A test copy's keep them, as a
// Mac test copy's do, so its hires never reach the real office. Nor the bundled tmux's guard variable,
// SMOLCORP_TMUX_SERVER: the core gives it to each tmux call itself, never one it inherited (RT126SAL5, RT126SAM6 G1).
// Nor SMOLCORP_TEST_SETUP, a test copy's core's flag alone (testsetup.go).
// Nor a Claude Code session's markers, from a Smolcorp opened inside one (claudeenv, ENVSCRUB1): only those, never
// a SMOLCORP_* variable.
func hireEnvironment() []string { return hireEnvironmentOf(os.Environ()) }

// hireEnvironmentOf is env without what hireEnvironment leaves out.
func hireEnvironmentOf(env []string) []string {
	dropped := []string{"SMOLCORP_SESSION", "SAUZZEDECK_SESSION", "SMOLCORP_HEADLESS", "SMOLCORP_PARENT_FOLDER",
		"SMOLCORP_GM_TOKEN", gmStartEnvironment, "SMOLCORP_TMUX_SERVER", testSetupVariable, hireKeyEnvironment, hookKeyEnvironment,
		hireStartEnvironment, hookStartEnvironment, "TMUX", "TMUX_PANE", "WEZTERM_PANE", "WEZTERM_UNIX_SOCKET", "KITTY_WINDOW_ID", "KITTY_LISTEN_ON"}
	if testCopyPort() == 0 {
		dropped = append(dropped, "SMOLCORP_PORT", testSupportVariable)
	}
	return slices.DeleteFunc(claudeenv.Scrub(env), func(variable string) bool {
		name, _, _ := strings.Cut(variable, "=")
		return slices.Contains(dropped, strings.ToUpper(name))
	})
}

// hiredDesk takes the desk a hire was made at, or -1, and its floor, for the
// launcher that hands its token back, and whether it was a hire: each token
// once, while it's fresh. With the lock held.
func (d *Deck) hiredDesk(token string) (int, int, bool) {
	desk, floor, _, ok := d.hiredPending(token)
	return desk, floor, ok
}

// hiredPending is hiredDesk and the id of the engine hire the token was made
// for, or "": that id is the launcher's, for good, from here on.
func (d *Deck) hiredPending(token string) (desk, floor int, hireID string, ok bool) {
	pending, found := d.hires[token]
	if !found || !hireToken.MatchString(token) {
		return -1, 0, "", false
	}
	delete(d.hires, token)
	if time.Since(pending.at) > hiredTabWait {
		return -1, 0, "", false
	}
	// Its row read again as its window connects: one marked gone meanwhile is never tied to it (gonedesk.go).
	if pending.hireID != "" && !hireRowOpen(pending.hireID) {
		return -1, 0, "", false
	}
	return pending.desk, pending.floor, pending.hireID, true
}

// hireState is what the setup page shows of hiring: the switch, the folder
// and agent, where hires open, and the API-key account as offered now (asked
// without the lock). With the lock held.
func (d *Deck) hireState(apiKey apiKeyOffer) map[string]any {
	terminals, tmux := hireWays()
	choices := []map[string]any{}
	for _, terminal := range terminals {
		choices = append(choices, map[string]any{"id": terminal.id, "name": terminal.name})
	}
	chosen, _ := hireTerminal(d.config.HireTerminal, terminals)
	state := map[string]any{
		"enabled": d.config.HiringEnabled, "folder": d.config.HireFolder, "agent": d.config.HireAgent,
		"canHire": len(terminals) > 0 || tmux, "canChoose": d.canChooseFolder(),
		"terminal": chosen.id, "terminals": choices,
		"tmux": d.config.HireInTmux && tmux, "hasTmux": tmux,
		// Beta: a role's Claude hire through the launcher, where that is made (Windows). Field only.
		"managedWindows": d.config.HireManagedWindows && launcherHires, "managedBeta": launcherHires,
		// The API-key account for a hire, as the Mac's: offered only with a key where Summaries keep it.
		"apiKey": apiKey.state(),
		// Whether agents' programs are checked here (a Mac checks Claude Code's signature), and an unsigned Claude
		// Code refused since a signed one ran, for the owner to confirm (agentcheck.go), or "".
		"agentsChecked": claudeSignaturesChecked, "claudeUnsigned": claudeInstalls.waiting(),
		// Desks whose row says gone while their session still ran at the start, a line each, until fired again
		// (gonedesk.go); then one line about the desks the start marked failed, their session ended (deaddesk.go).
		"goneDesks": goneDesksStanding(),
	}
	// Smolcorp started inside a Claude Code session, whose markers no desk gets (claudesession.go). Written only then:
	// the Mac's state has no such key, so outside a session this one answers as the Mac does (the contract).
	if line := claudeSessionState(); line != nil {
		state["claudeSession"] = line
	}
	return state
}

// hiredRoleAt is the role of the engine's hire whose tmux server is socket, or
// "" for any other: a session in its pane has no launcher to say which. Only a
// socket in a hire socket folder is looked up: where new hires go (tmux's own
// folder), or the support folder, where the Go core put them before 1.25.
func (d *Deck) hiredRoleAt(socket string) string {
	if socket == "" || !inHireSocketFolder(socket) {
		return ""
	}
	for _, h := range readRegistry(registryPath(), false).hires {
		if h.TmuxSocket != "" && filepath.Clean(h.TmuxSocket) == filepath.Clean(socket) {
			return h.Role
		}
	}
	return ""
}

// inHireSocketFolder says whether socket is right inside a hire socket folder, with the folders on the way
// resolved, as recordedOwnSocket compares them: a hire the Mac's engine made says /private/tmp for /tmp.
func inHireSocketFolder(socket string) bool {
	if deskSocketID(socket, testCopyPort()) != "" {
		return true // a sandboxed desk's, in its own folder (SA-M6)
	}
	folder := physical(filepath.Dir(filepath.Clean(socket)))
	return slices.ContainsFunc(hireSocketFolders(), func(own string) bool { return physical(own) == folder })
}

// refusalStatus is the status a refusal carries, or 409 for an error that isn't one.
func refusalStatus(err error) int {
	if refusal, ok := err.(*hireRefusal); ok {
		return refusal.Status
	}
	return http.StatusConflict
}
