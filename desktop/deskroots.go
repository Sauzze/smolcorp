package desktop

import (
	"fmt"
	"log"
	"slices"
	"strings"
	"sync"

	"github.com/Sauzze/smolcorp/internal/gm"
)

// A desk's own keys by handover on a Mac, as the GM's token is (gmhandover.go): a hire's send key, a desk's hook key,
// and, for a desk on the API-key account, the API key itself. A desk's start puts only markers in its environment,
// SMOLCORP_HIRE_START and SMOLCORP_HOOK_START, each its start id, which open nothing. Each `smolcorp` it runs asks the
// core on its desk-start socket with one line, "<kind> <start id>": "hire" for its send key, "hook" for its hook key,
// "api" for the API key (Claude Code's apiKeyHelper, which the desk's sealed settings name: hiresettings.go). The core
// answers one line: the key, or a reason that starts "no: " and is never a key.
//
// The core keeps each desk's root: the process tmux started for its start, as it took its ticket (deskstart.go's
// redeem), which then runs the agent in place, so the same pid and start time. Roots are kept in the registry's sealed
// part, by desk, with the start's id, so they count after a restart; a registry write drops the root of a desk no
// longer open. A key is answered only when every check holds:
//  1. the asker runs Smolcorp's own program, by its audit token (gmProgramOurs, as for the GM);
//  2. it descends from a desk's root: the nearest root up its parents, the GM's included, is that desk's;
//  3. its audit token is the same after the walk;
//  4. the records' key is readable, the desk is open, the start id, when given, is the root's, and the kind is the
//     desk's: a send key for a hire alone (never the GM), the API key for a desk on the API-key account alone, read
//     through the Mac app at each ask and kept nowhere.
//
// A desk's send and hook keys are kept in memory alone, as its start made them; after a restart the first ask makes
// new ones (their hashes replace the old ones in the registry), and a desk's lock has two first asks get the same one.
// At the first start of this version every open desk's keys are made new once and its root is registered from its
// pane (deskCutOver): copies from before stop working, and a running desk carries on.

// The kinds of key a desk-start line asks for.
const (
	handKindGM   = "gm"
	handKindHire = "hire"
	handKindHook = "hook"
	handKindAPI  = "api"
)

// handKinds are the words a desk-start line may start with to ask for a key (deskstart.go's answer).
var handKinds = []string{handKindGM, handKindHire, handKindHook, handKindAPI}

// Why a desk's key isn't handed over: fixed words, never a key.
const (
	deskHandNotOurs  = "no: this program isn't Smolcorp's own, so it isn't given a desk's key."
	deskHandNoDesk   = "no: this program wasn't started by a desk of Smolcorp's, so it isn't given a desk's key."
	deskHandHeld     = "no: Smolcorp can't read the key that seals its records, so it can't give a desk's key now."
	deskHandGone     = "no: this desk isn't open any more, so it isn't given a key."
	deskHandOther    = "no: this start isn't the desk's now. Start the desk again."
	deskHandNotHire  = "no: this desk isn't a hire, so it has no send key."
	deskHandNotAPI   = "no: this desk doesn't work on the API key, so it isn't given it."
	deskHandNoAPIKey = "no: Smolcorp can't give the API key now: it isn't offered, or the Mac app couldn't read it."
	// deskHandShortAPIKey: shorter than any key `smolcorp` takes (gm.KeyShortest), so it would be said as a reason.
	deskHandShortAPIKey = "no: the API key saved in Smolcorp is too short to be a whole key, so it isn't handed over. Save the whole key again under Summaries."
	deskHandUnsaved     = "no: this desk's new key couldn't be saved. Ask again."
	deskHandUnknown     = "no: this kind of key isn't handed out."
)

// deskHandReasons are every reason a desk's ask is refused with: the log says one of them, or none.
var deskHandReasons = []string{deskHandNotOurs, deskHandNoDesk, deskHandHeld, deskHandGone, deskHandOther, deskHandNotHire,
	deskHandNotAPI, deskHandNoAPIKey, deskHandShortAPIKey, deskHandUnsaved, deskHandUnknown, gmHandMoved}

// deskRoot is the process tmux started for a desk's start, as it took its ticket: its pid and start time
// (microseconds, as the kernel keeps them), and the start's id. CutOver marks one registered from the desk's pane by
// this version's first start, for a desk started before it (deskCutOver). APIKey marks a start the owner's hire put on
// the API key, whose sealed settings name its apiKeyHelper (deskPlan.APIKeyHelper): the only desk the API key is
// handed to. It is sealed with the root, and a hire's account isn't (registrySecurityPart), so an edit of that row
// grants nothing (RTDESKKEYS B1). A cut-over root never has it: that desk started with the key in its environment.
type deskRoot struct {
	PID     int    `json:"pid"`
	Started int64  `json:"started"`
	StartID string `json:"startID"`
	CutOver bool   `json:"cutOver,omitempty"`
	APIKey  bool   `json:"apiKey,omitempty"`
}

// rootHit is the root a walk stopped at: the GM's (gm), a desk's in the registry (hireID, root), or both: the hired
// GM's pane process is both.
type rootHit struct {
	gm     bool
	hireID string
	root   deskRoot
}

// rootsAt is the root test for a walk: the GM's root, and each desk's root in roots, by pid and start time.
func rootsAt(gm gmRoot, roots map[string]deskRoot) func(pid int, started int64) (rootHit, bool) {
	return func(pid int, started int64) (rootHit, bool) {
		hit := rootHit{gm: gm.pid > 1 && pid == gm.pid && started == gm.started}
		for id, root := range roots {
			if root.PID > 1 && pid == root.PID && started == root.Started {
				hit.hireID, hit.root = id, root
			}
		}
		return hit, hit.gm || hit.hireID != ""
	}
}

// askFault is which of the checks every kind shares failed (handOverAsker), none for askedFine.
type askFault int

const (
	askedFine askFault = iota
	askNotOurs
	askNoRoot
	askNotUnder
	askMoved
)

// handOverAsker is the checks every kind shares (1-3 above, and gmhandover.go's): the asker runs Smolcorp's own
// program, it descends from the nearest root roots gives (none while there's no root at all), and its audit token is
// the same after the walk. roots is asked only once the program is known to be Smolcorp's.
func handOverAsker(look gmHandOverLook, roots func() (func(int, int64) (rootHit, bool), bool)) (rootHit, askFault) {
	first, ok := look.run()
	if !ok || !look.ours(first) {
		return rootHit{}, askNotOurs
	}
	isRoot, some := roots()
	if !some {
		return rootHit{}, askNoRoot
	}
	hit, under := walkToRoot(first.pid(), isRoot, look.proc)
	if !under {
		return rootHit{}, askNotUnder
	}
	if again, ok := look.run(); !ok || again != first {
		return rootHit{}, askMoved
	}
	return hit, askedFine
}

// deskKeySet is a desk start's send and hook keys, by its start id, in the core's memory alone.
type deskKeySet struct{ startID, send, hook string }

// deskKeys are the desks' keys, by desk id, and each desk's lock for a key it makes at an ask.
var deskKeys = struct {
	sync.Mutex
	of    map[string]deskKeySet
	locks map[string]*sync.Mutex
}{of: map[string]deskKeySet{}, locks: map[string]*sync.Mutex{}}

// deskLock is desk hireID's lock for a key made at an ask.
func deskLock(hireID string) *sync.Mutex {
	deskKeys.Lock()
	defer deskKeys.Unlock()
	if deskKeys.locks[hireID] == nil {
		deskKeys.locks[hireID] = &sync.Mutex{}
	}
	return deskKeys.locks[hireID]
}

// keepDeskKeys keeps set as desk hireID's keys.
func keepDeskKeys(hireID string, set deskKeySet) {
	deskKeys.Lock()
	deskKeys.of[hireID] = set
	deskKeys.Unlock()
}

// forgetDeskKeys drops the keys kept for each desk named.
func forgetDeskKeys(ids ...string) {
	deskKeys.Lock()
	for _, id := range ids {
		delete(deskKeys.of, id)
	}
	deskKeys.Unlock()
}

// handOverDeskKey is a desk's key of kind for the asker look reads, or why not (a fixed reason, never a key), as the
// checks above say. startID is what the asker's marker holds, "" for none. Never with d.mu held.
func (d *Deck) handOverDeskKey(look gmHandOverLook, kind, startID string) (key, refusal string) {
	if !gmHandOverHere || kind != handKindHire && kind != handKindHook && kind != handKindAPI {
		return "", deskHandUnknown
	}
	var file registryFile
	hit, fault := handOverAsker(look, func() (func(int, int64) (rootHit, bool), bool) {
		file = readRegistry(registryPath(), false)
		d.mu.Lock()
		gm := d.gmRoot
		d.mu.Unlock()
		return rootsAt(gm, file.roots), len(file.roots) > 0
	})
	switch {
	case fault == askNotOurs:
		return "", deskHandNotOurs
	case fault == askMoved:
		return "", gmHandMoved
	case fault != askedFine || hit.hireID == "": // a GM's root alone (one started by hand) has no desk's keys
		return "", deskHandNoDesk
	case recordsHeldOnly():
		return "", deskHandHeld
	}
	var row *Hire
	for i := range file.hires {
		if file.hires[i].ID == hit.hireID {
			row = &file.hires[i]
		}
	}
	switch {
	case row == nil || !isOpen(*row):
		forgetDeskKeys(hit.hireID)
		return "", deskHandGone
	case startID != "" && startID != hit.root.StartID:
		return "", deskHandOther
	case kind == handKindHire && row.Role == gmRole:
		return "", deskHandNotHire
	case kind == handKindAPI && !hit.root.APIKey: // its sealed root's, never the row's account alone (RTDESKKEYS B1)
		return "", deskHandNotAPI
	case kind == handKindAPI && row.Account != apiKeyAccountName:
		return "", deskHandNotAPI
	case kind == handKindAPI:
		return d.deskAPIKey()
	}
	return deskKeyFor(hit.hireID, hit.root, kind)
}

// deskKeyFor is desk hireID's send or hook key (kind) for its start root: the one kept, while its hash is still the
// registry's; otherwise a new one, its hash kept first (after a restart nothing is kept). The desk's lock has two
// asks at once make one key.
func deskKeyFor(hireID string, root deskRoot, kind string) (string, string) {
	lock := deskLock(hireID)
	lock.Lock()
	defer lock.Unlock()
	file := readRegistry(registryPath(), false)
	if file.roots[hireID] != root {
		return "", deskHandOther
	}
	deskKeys.Lock()
	set := deskKeys.of[hireID]
	deskKeys.Unlock()
	if set.startID != root.StartID {
		set = deskKeySet{startID: root.StartID}
	}
	kept, hash, mint := set.hook, file.hookKeys[hireID], newHookKey
	if kind == handKindHire {
		kept, hash, mint = set.send, file.keys[hireID], newSendKey
	}
	if kept != "" && hash != "" && constantTimeEqual(hash, hashKey(kept)) {
		return kept, ""
	}
	fresh, err := mint(registryPath(), hireID)
	if err != nil || fresh == "" {
		return "", deskHandUnsaved
	}
	if kind == handKindHire {
		set.send = fresh
	} else {
		set.hook = fresh
	}
	keepDeskKeys(hireID, set)
	return fresh, ""
}

// deskAPIKey is the API key, read through the Mac app now, while it offers it: kept nowhere. Without the lock.
func (d *Deck) deskAPIKey() (string, string) {
	h := d.macHost()
	if h == nil || !macAPIKeyOffer(h).Available {
		return "", deskHandNoAPIKey
	}
	key, err := hostAPIKeyRead(h)
	if err != nil || !isHireKeyText(key) {
		return "", deskHandNoAPIKey
	}
	if len(key) < gm.KeyShortest {
		return "", deskHandShortAPIKey // never handed where it would be taken for words (RTDESKKEYS O1)
	}
	return key, ""
}

// deskHandOverRefused is said in the core's log: the kind and the reason alone, never a key, once a minute for each
// (keyRefusedLog), as the GM's are: any desk can connect to the desk-start socket (RTGMHANDR1 O-D).
func deskHandOverRefused(kind, why string) {
	if !slices.Contains(deskHandReasons, why) {
		why = deskHandUnknown // never anything but a fixed reason
	}
	keyRefusedLog(fmt.Sprintf("smolcorp: a desk's %q key wasn't handed over: %s", kind, strings.TrimPrefix(why, gmRefusalStart)))
}

// rootDesk keeps pid, which started at started, as desk hireID's root for plan's start, and the keys that start was
// given, as its ticket is taken. The root is on the API key only when the plan named its apiKeyHelper. A desk the registry doesn't list gets no root (nothing it asks is answered then).
// False when the root couldn't be kept.
func rootDesk(hireID string, pid int, started int64, plan deskPlan) bool {
	if pid <= 1 || started <= 0 || !gmStartIDShaped(plan.StartID) {
		return false
	}
	listed := true
	err := updateRegistry(func(f *registryFile) {
		if !hireListed(f.hires, hireID) {
			listed = false
			return
		}
		if f.roots == nil {
			f.roots = map[string]deskRoot{}
		}
		f.roots[hireID] = deskRoot{PID: pid, Started: started, StartID: plan.StartID, APIKey: plan.APIKeyHelper}
	})
	if !listed {
		return true
	}
	if err != nil {
		return false
	}
	keepDeskKeys(hireID, deskKeySet{startID: plan.StartID, send: plan.SendKey, hook: plan.HookKey})
	return true
}

// hireListed is whether hires has an open row for hireID.
func hireListed(hires []Hire, hireID string) bool {
	for _, h := range hires {
		if h.ID == hireID && isOpen(h) {
			return true
		}
	}
	return false
}

// openRoots are f's roots of desks still open: a desk fired, failed or gone keeps none.
func openRoots(f registryFile) (map[string]deskRoot, []string) {
	var kept map[string]deskRoot
	var dropped []string
	for id, root := range f.roots {
		if hireListed(f.hires, id) {
			if kept == nil {
				kept = map[string]deskRoot{}
			}
			kept[id] = root
		} else {
			dropped = append(dropped, id)
		}
	}
	return kept, dropped
}

// deskPane is an open desk's pane process now, as its own tmux says, while it's still the one its start recorded.
type deskPane struct {
	hireID  string
	pid     int
	started int64
}

// deskCutOver is this version's first start (none had a root then): every open desk's send and hook keys are made
// new, so copies from before stop working, and each desk whose pane still runs (panesNow, the list of them) gets its
// root from it, with its new keys kept for its asks. It runs only on a registry an older version wrote (this
// version's writes mark it: handedOver), so once. The caller holds nothing; nothing is served yet.
func deskCutOver(panesNow func() []deskPane) {
	if !gmHandOverHere {
		return
	}
	file := readRegistry(registryPath(), false)
	if file.handedOver || !hasOpenKeyedDesk(file) {
		return
	}
	panes := panesNow()
	kept := map[string]deskKeySet{}
	err := updateRegistry(func(f *registryFile) {
		kept = map[string]deskKeySet{}
		for _, h := range f.hires {
			_, hasSend := f.keys[h.ID]
			_, hasHook := f.hookKeys[h.ID]
			if !isOpen(h) || !hasSend && !hasHook {
				continue
			}
			set := deskKeySet{}
			if hasSend {
				set.send = randomKey()
				f.keys[h.ID] = hashKey(set.send)
			}
			if hasHook {
				set.hook = randomKey()
				f.hookKeys[h.ID] = hashKey(set.hook)
			}
			for _, p := range panes {
				if id := newGMStartID(); p.hireID == h.ID && p.pid > 1 && p.started > 0 && id != "" {
					if f.roots == nil {
						f.roots = map[string]deskRoot{}
					}
					f.roots[h.ID] = deskRoot{PID: p.pid, Started: p.started, StartID: id, CutOver: true}
					set.startID = id
				}
			}
			if set.startID != "" {
				kept[h.ID] = set
			}
		}
	})
	if err != nil {
		log.Printf("smolcorp: the desks' keys couldn't be made new for this version: %v", err)
		return
	}
	for id, set := range kept {
		keepDeskKeys(id, set)
	}
}

// hasOpenKeyedDesk is whether f lists an open desk with a send or hook key.
func hasOpenKeyedDesk(f registryFile) bool {
	for _, h := range f.hires {
		if _, send := f.keys[h.ID]; isOpen(h) && (send || f.hookKeys[h.ID] != "") {
			return true
		}
	}
	return false
}

// cutOverKeyMark is Setup's mark on an open desk on the API key whose root its start didn't record: deskCutOver
// registered it, or, past its start, it has no root at all (its pane couldn't be read at the update: RTDESKKEYS O4).
// Its key was handed to it the old way, so the owner replaces the key, then fires it and hires it again: Setup has no
// Restart for a desk on the API key (restartRefusal, RT1266R2 O-C1). "" for any other desk, and for one still
// starting, whose ticket isn't taken yet.
func cutOverKeyMark(h Hire, roots map[string]deskRoot) string {
	root, rooted := roots[h.ID]
	if !gmHandOverHere || !isOpen(h) || h.Account != apiKeyAccountName || rooted && !root.CutOver || !rooted && h.State == "starting" {
		return ""
	}
	return cutOverKeyWords
}

// cutOverKeyWords is that mark, in the words it was given.
const cutOverKeyWords = "Started before 1.26.6: make a new key in the Anthropic Console, delete the old one, save the new one in Smolcorp, then fire this hire and hire it again."
