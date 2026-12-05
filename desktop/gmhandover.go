package desktop

import (
	"crypto/rand"
	"encoding/hex"
	"log"
	"strconv"
	"strings"
	"sync"
	"time"
)

// The GM's token by handover, never in an environment (a Mac; Linux and Windows still hand it through the GM's
// environment). On a Mac any program of the owner's, and any desk in its sandbox, can read another process's
// environment (kern.procargs2), and no sandbox rule stops it. So a GM's start puts only a marker there,
// SMOLCORP_GM_START, which opens nothing, and each `smolcorp gm` or `smolcorp mcp` the GM runs asks the core for the
// token on its desk-start socket, with one line: "gm <port> <start id>" (no id when it has none), port being where it
// will send the token, refused unless it's this core's own (deskstart.go's handOver). The core answers one line: the
// token, or a reason that is never a token.
//
// The core keeps the GM's root: the one process the GM is (its pid and its start time), how it started (hired, or
// by hand) and a start id, random and not secret. A hired GM's root is its pane's helper, as it takes its start
// ticket (deskstart.go's redeem), which then runs claude in place: the same pid and start time. One started by hand
// is its `smolcorp gm login`, the single holder of the ask's connection (askprogram_darwin.go), at the owner's Allow.
// A new token (a hire, a login, a fire) and a rotate from Setup clear it: a rotate still cuts off the GM.
//
// The token is answered only when every check holds:
//  1. the asker runs Smolcorp's own program, by its audit token (gmProgramOurs): team-signed, the CLI's identifier
//     and the same team, valid, with the hardened runtime, no debugger let in or attached; not team-signed, the
//     same code as the core's own; with no signature at all, never;
//  2. it descends from the root: its parents, one by one, each started no later than the one below it, up to the
//     root's pid with the root's start time (a pid given again to a later process breaks the line);
//  3. its audit token is the same after the walk (the same pid, the same run);
//  4. the GM may act now: the records' key readable, the manager on, and the start id, when given, the root's.
//
// The root is kept beside the token's verifier, sealed with it (gmtokenstore.go): after a restart the core has only
// the verifier, so the first handover makes a new token, keeping the root. A hired GM's root counts after a restart
// only while its desk's pane still runs that process (gmPaneNow); one started by hand logs in again, as before.
// At the first start of this version the token is made new once (gmCutOver): an older start's copy, in a running
// GM's environment, stops working, and a hired GM still running is registered as the root from its pane.

// gmStartEnvironment is the GM's marker on a Mac, in place of its token: its root's start id.
const gmStartEnvironment = "SMOLCORP_GM_START"

// The kinds of root.
const (
	gmRootHired  = "hired"
	gmRootByHand = "hand"
)

// gmRoot is the GM's process, as the core registered it: none while pid is 0.
type gmRoot struct {
	pid     int
	started int64 // microseconds since 1970, as the kernel keeps it (p_starttime)
	kind    string
	startID string
	// run is an asker's login's audit token's pidversion, the run askLogin read (askprogram_darwin.go): Remember binds
	// what it read of the asker to it (letInRemembered). A root doesn't keep it.
	run uint32
}

// gmWalkMost is how many parents the walk climbs before it gives up.
const gmWalkMost = 32

// newGMStartID is a start id: 16 random bytes in hex.
func newGMStartID() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return ""
	}
	return hex.EncodeToString(b)
}

// gmStartIDShaped is whether text is a start id's shape.
func gmStartIDShaped(text string) bool {
	_, err := hex.DecodeString(text)
	return len(text) == 32 && err == nil && strings.ToLower(text) == text
}

// keptForm is the root as it's kept beside the verifier: "-" for none.
func (r gmRoot) keptForm() string {
	if r.pid <= 1 {
		return "-"
	}
	return strconv.Itoa(r.pid) + "," + strconv.FormatInt(r.started, 10) + "," + r.kind + "," + r.startID
}

// gmRootFrom is a kept root, or none for what isn't one.
func gmRootFrom(text string) gmRoot {
	parts := strings.Split(text, ",")
	if len(parts) != 4 {
		return gmRoot{}
	}
	pid, err := strconv.Atoi(parts[0])
	started, err2 := strconv.ParseInt(parts[1], 10, 64)
	if err != nil || err2 != nil || pid <= 1 || started <= 0 || parts[2] != gmRootHired && parts[2] != gmRootByHand || !gmStartIDShaped(parts[3]) {
		return gmRoot{}
	}
	return gmRoot{pid: pid, started: started, kind: parts[2], startID: parts[3]}
}

// gmKeptForm is what's kept for verifier and root: on a Mac the root follows the verifier after ";" ("-" for none),
// which also says the verifier is this version's (gmCutOver). Elsewhere the verifier alone, as before.
func gmKeptForm(verifier string, root gmRoot) string {
	if verifier == "" || !gmHandOverHere {
		return gmVerifierForm(verifier)
	}
	return gmVerifierForm(verifier) + ";" + root.keptForm()
}

// gmProc is what the kernel says of a process: its parent, and when it started.
type gmProc struct {
	parent  int
	started int64
}

// gmRun is a process's audit token: its pid, and the run of the program it is (pidversion).
type gmRun [8]uint32

func (r gmRun) pid() int { return int(r[5]) }

// gmHandOverLook is how a handover reads the system: the asker's audit token now (LOCAL_PEERTOKEN), a process by
// its pid (kinfo_proc), and whether a run is Smolcorp's own program. Stand-ins in the rows.
type gmHandOverLook struct {
	run  func() (gmRun, bool)
	proc func(pid int) (gmProc, bool)
	ours func(run gmRun) bool
}

// Why a handover answers no token: fixed words, never the token.
const (
	gmHandNotOurs  = "no: this program isn't Smolcorp's own, so it isn't given the General Manager's token."
	gmHandNoRoot   = "no: there's no General Manager to give the token to. Hire it from Setup, or start it with smolcorp gm login."
	gmHandNotGM    = "no: this program wasn't started by the General Manager, so it isn't given its token."
	gmHandMoved    = "no: this program changed while it asked. Ask again."
	gmHandOther    = "no: this start isn't the General Manager's now. Hire it again, or start it again with smolcorp gm login."
	gmHandHeld     = "no: Smolcorp can't read the key that seals its records, so it can't give the token now."
	gmHandOff      = "no: the manager is off, so the General Manager can't act. Turn it on in Setup."
	gmHandUnsaved  = "no: the General Manager's new token couldn't be saved. Ask again."
	gmHandNotHere  = "no: the General Manager gets its token from its environment here."
	gmRefusalStart = "no: "
)

// Why a login the owner allowed, or Smolcorp let in through what it remembered, gets no handover, said in the answer to
// its `smolcorp gm login`, which shows these words as they are (the answer carries no token on a Mac). Nobody answered
// a remembered login, so gmLoginReplaced says "meanwhile", not "while you answered" (RT1266R1 O-A).
const (
	gmLoginUntold   = "Smolcorp couldn't tell which program asked, so it won't hand that General Manager its token. Run smolcorp gm login again, straight from a terminal of your own."
	gmLoginReplaced = "The General Manager's token changed meanwhile (another hire or login, or a new one made in Setup), so this General Manager gets no token. Run smolcorp gm login again."
)

// gmDescends is whether process pid descends from root, or is it (walkToRoot, with root the only root).
func gmDescends(pid int, root gmRoot, proc func(int) (gmProc, bool)) bool {
	if root.pid <= 1 {
		return false
	}
	_, ok := walkToRoot(pid, rootsAt(root, nil), proc)
	return ok
}

// walkToRoot is the nearest root process pid descends from, or is, as isRoot tells a root by its pid and start time:
// up its parents, each started no later than the one below it, in at most gmWalkMost steps. A parent gone (launchd
// took the child) or one started later (its pid given again) ends the line: none.
func walkToRoot(pid int, isRoot func(pid int, started int64) (rootHit, bool), proc func(int) (gmProc, bool)) (rootHit, bool) {
	child, ok := proc(pid)
	for step := 0; ok && step <= gmWalkMost; step++ {
		if hit, found := isRoot(pid, child.started); found {
			return hit, true
		}
		if child.parent <= 1 {
			return rootHit{}, false
		}
		parent, read := proc(child.parent)
		if !read || parent.started <= 0 || parent.started > child.started {
			return rootHit{}, false
		}
		pid, child = child.parent, parent
	}
	return rootHit{}, false
}

// gmSigning is the core's own program's signature: its team ("" for none) and its code's digest ("" with no
// signature at all).
type gmSigning struct {
	team, cdhash string
	read         bool
}

// gmCLIIdentifier is the code signing identifier of Smolcorp's own command line program (scripts/build-app.sh).
const gmCLIIdentifier = "io.github.sauzze.smolcorp-cli"

// The dynamic code signing status bits a handover reads (<kern/cs_blobs.h>).
const (
	gmCSValid        = 0x00000001
	gmCSGetTaskAllow = 0x00000004
	gmCSRuntime      = 0x00010000
	gmCSDebugged     = 0x10000000
)

// gmProgramOurs is whether a run is Smolcorp's own program, by what macOS says of it (signed: whether it meets a
// requirement and is of a team, and its status word). Team-signed: the CLI's identifier and the core's own team,
// valid, the hardened runtime, no debugger let in or attached. Not team-signed: the core's own code (its cdhash),
// valid, no debugger attached. A core with no signature at all: no.
func gmProgramOurs(own gmSigning, signed func(requirement, team string) (bool, uint32)) bool {
	if !own.read {
		return false
	}
	if own.team != "" {
		if !macTeamLike(own.team) {
			return false
		}
		meets, status := signed(`anchor apple generic and identifier "`+gmCLIIdentifier+`" and certificate leaf[subject.OU] = "`+own.team+`"`, own.team)
		return meets && status&gmCSValid != 0 && status&gmCSRuntime != 0 && status&(gmCSGetTaskAllow|gmCSDebugged) == 0
	}
	if len(own.cdhash) != 40 || strings.Trim(own.cdhash, "0123456789abcdef") != "" {
		return false
	}
	meets, status := signed(`cdhash H"`+own.cdhash+`"`, "")
	return meets && status&gmCSValid != 0 && status&gmCSDebugged == 0
}

// macTeamLike is whether team is an Apple team identifier: ten capital letters or digits.
func macTeamLike(team string) bool {
	return len(team) == 10 && strings.Trim(team, "ABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789") == ""
}

// handOverGM is the GM's token for the asker look reads, or why not (a fixed reason, never the token), as the
// checks above say.
func (d *Deck) handOverGM(look gmHandOverLook, startID string) (token, refusal string) {
	if !gmHandOverHere {
		return "", gmHandNotHere
	}
	// Checks 1-3, every kind's (deskroots.go): the nearest root, the desks' included, must be the GM's.
	var root gmRoot
	hit, fault := handOverAsker(look, func() (func(int, int64) (rootHit, bool), bool) {
		d.mu.Lock()
		root = d.gmRoot
		d.mu.Unlock()
		return rootsAt(root, readRegistry(registryPath(), false).roots), root.pid > 1
	})
	switch {
	case fault == askNotOurs:
		return "", gmHandNotOurs
	case fault == askNoRoot:
		return "", gmHandNoRoot
	case fault == askMoved:
		return "", gmHandMoved
	case fault != askedFine || !hit.gm:
		return "", gmHandNotGM
	}
	// Check 4, the GM's own.
	if recordsHeldOnly() {
		return "", gmHandHeld
	}
	d.mu.Lock()
	on, now, token := d.config.ManagerEnabled, d.gmRoot, d.gmToken
	d.mu.Unlock()
	switch {
	case now != root || startID != "" && startID != root.startID:
		return "", gmHandOther
	case !on:
		return "", gmHandOff
	case token != "":
		return token, ""
	}
	return d.renewGMToken(root)
}

// renewGMToken makes a new token for root, the core having only the verifier since its restart, as rotateGMToken
// makes one but keeping the root: kept first, and given only if root is still the GM's. Never with d.mu held.
func (d *Deck) renewGMToken(root gmRoot) (string, string) {
	fresh := randomKey()
	if d.gmKept.writeNow(gmKeptForm(hashKey(fresh), root)) != nil {
		return "", gmHandUnsaved
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.gmRoot != root || d.gmToken != "" {
		// Another handover made one first, or the GM changed: the store follows what's in memory.
		d.keepGMToken()
		if d.gmRoot == root && d.gmToken != "" {
			return d.gmToken, ""
		}
		return "", gmHandOther
	}
	d.gmToken, d.gmVerifier, d.gmTokenHired = fresh, "", root.kind == gmRootHired
	return fresh, ""
}

// gmHandOverRefused is said in the core's log: the reason alone, never a token.
func gmHandOverRefused(why string) {
	keyRefusedLog("smolcorp: the General Manager's token wasn't handed over: " + strings.TrimPrefix(why, gmRefusalStart))
}

// keyRefusedLogEvery is how often the same refused key's ask is said in the core's log: any desk can connect to the
// desk-start socket as often as it likes, and mustn't grow the log at will (RTGMHANDR1 O-D).
const keyRefusedLogEvery = time.Minute

// keyRefusedLogged is when each line was last said. Its lines are made of the fixed reasons alone, so it stays small.
var keyRefusedLogged = struct {
	sync.Mutex
	at map[string]time.Time
}{at: map[string]time.Time{}}

// keyRefusedNow is the time, for the tests.
var keyRefusedNow = time.Now

// keyRefusedLog says line in the core's log, unless it was said less than keyRefusedLogEvery ago.
func keyRefusedLog(line string) {
	now := keyRefusedNow()
	keyRefusedLogged.Lock()
	last, said := keyRefusedLogged.at[line]
	if said && now.Sub(last) < keyRefusedLogEvery {
		keyRefusedLogged.Unlock()
		return
	}
	keyRefusedLogged.at[line] = now
	keyRefusedLogged.Unlock()
	log.Print(line)
}

// rootGM makes process pid, which started at started, the GM's root, of kind with startID, while check is still
// what the GM's token is checked against (a hire, a login or a rotate since makes it another's). The caller holds
// d.mu.
func (d *Deck) rootGM(pid int, started int64, kind, startID, check string) bool {
	if pid <= 1 || started <= 0 || !gmStartIDShaped(startID) || check == "" || d.gmCheck() != check {
		return false
	}
	d.gmRoot = gmRoot{pid: pid, started: started, kind: kind, startID: startID}
	d.keepGMToken()
	return true
}

// restoreGMRoot is the core's start, once the verifier is read (gmtokenstore.go's restore): the root kept beside
// it counts while it's a hired GM's still in its pane (one started by hand logs in again); a verifier an older
// version kept is replaced once by a new token (gmCutOver). The caller holds d.mu, or nothing is served yet.
func (d *Deck) restoreGMRoot() {
	if !gmHandOverHere || d.gmVerifier == "" {
		return
	}
	text, thisVersion := d.gmKept.rootKept()
	if !thisVersion {
		d.gmCutOver()
		return
	}
	if root := gmRootFrom(text); root.kind == gmRootHired {
		if pid, started, ok := gmPaneNow(); ok && pid == root.pid && started == root.started {
			d.gmRoot, d.gmTokenHired = root, true
		}
	}
}

// gmCutOver is the update's one rotate: the token an older version made, still in a running GM's environment,
// stops working, and a hired GM still running in its pane becomes the root, given a new token at its first
// handover. With none running, nobody is the GM until the next hire or login.
func (d *Deck) gmCutOver() {
	d.gmVerifier, d.gmRoot, d.gmTokenHired = "", gmRoot{}, false
	pid, started, ok := gmPaneNow()
	if id := newGMStartID(); ok && id != "" {
		d.gmToken = randomKey()
		d.gmRoot = gmRoot{pid: pid, started: started, kind: gmRootHired, startID: id}
		d.gmTokenHired = true
	}
	d.keepGMToken()
}
