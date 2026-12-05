//go:build !windows

package desktop

import (
	"bytes"
	"encoding/json"
	"log"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Sauzze/smolcorp/internal/gm"
)

// A desk's keys by handover on a Mac (deskroots.go): the rows read the process table and the signatures through
// stand-ins, as the GM's rows do (gmhandover_test.go); deskroots_darwin_test.go records a root through the real calls.

// keyTree is gmTree with three desks' trees beside the GM's: each desk's root (its pane's process, then its agent in
// place), a shell the agent started, and the `smolcorp` that shell runs.
var keyTree = gmProcs{
	100: gmTree[100], 200: gmTree[200], 300: gmTree[300], 150: gmTree[150], 400: gmTree[400],
	610: {parent: 1, started: 6_100}, 620: {parent: 610, started: 6_200}, 630: {parent: 620, started: 6_300},
	710: {parent: 1, started: 7_100}, 720: {parent: 710, started: 7_200}, 730: {parent: 720, started: 7_300},
	810: {parent: 1, started: 8_100}, 820: {parent: 810, started: 8_200}, 830: {parent: 820, started: 8_300},
}

// keyDesk is a desk the rows root: its id, its root's pid and start time, its start's id and its keys, and whether
// its start's plan put it on the API key (deskPlan.APIKeyHelper).
type keyDesk struct {
	id         string
	pid        int
	started    int64
	startID    string
	send, hook string
	apiKey     bool
}

// keyDesks is a deck with the hired GM (its root 100, in keyTree), hires A (610) and B (710), and a hire on the
// API-key account (810), each open and rooted with its start's keys; the stand-in Mac app offers the API key.
type keyDesks struct {
	d                *Deck
	token            string
	a, b, api, gm    keyDesk
	mac              *keyMac
	extraKeys        []string // keys a row made, for the scans
	extraKeysGuarded sync.Mutex
}

func deskKeysDeck(t *testing.T) *keyDesks {
	t.Helper()
	d, token, root := handOverDeck(t)
	mac := &keyMac{offered: true}
	d.mu.Lock()
	d.mac.host = mac
	d.mu.Unlock()
	k := &keyDesks{d: d, token: token, mac: mac,
		a:   keyDesk{id: "deska1", pid: 610, started: 6_100, startID: newGMStartID()},
		b:   keyDesk{id: "deskb1", pid: 710, started: 7_100, startID: newGMStartID()},
		api: keyDesk{id: "deskap", pid: 810, started: 8_100, startID: newGMStartID(), apiKey: true},
		gm:  keyDesk{id: "gm0001", pid: root.pid, started: root.started, startID: root.startID}}
	for _, desk := range []*keyDesk{&k.a, &k.b, &k.api} {
		desk.send = fakeDeskKey("send", desk.id)
	}
	for _, desk := range []*keyDesk{&k.a, &k.b, &k.api, &k.gm} {
		desk.hook = fakeDeskKey("hook", desk.id)
	}
	folder := keptPath(homeDir)
	hires := []Hire{
		{ID: k.a.id, Name: "Ann", Role: "janitor", Folder: folder, State: "working"},
		{ID: k.b.id, Name: "Bea", Role: "janitor", Folder: folder, State: "working"},
		{ID: k.api.id, Name: "Ada", Role: "janitor", Folder: folder, State: "working", Account: apiKeyAccountName},
		{ID: k.gm.id, Name: "GM", Role: gmRole, Folder: folder, State: "working"},
	}
	if err := updateRegistry(func(f *registryFile) {
		f.hires = hires
		f.keys, f.hookKeys = map[string]string{}, map[string]string{}
		for _, desk := range k.desks() {
			if desk.send != "" {
				f.keys[desk.id] = hashKey(desk.send)
			}
			f.hookKeys[desk.id] = hashKey(desk.hook)
		}
	}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { forgetDeskKeys(k.a.id, k.b.id, k.api.id, k.gm.id) })
	for _, desk := range k.desks() {
		k.root(t, desk)
	}
	return k
}

func (k *keyDesks) desks() []keyDesk { return []keyDesk{k.a, k.b, k.api, k.gm} }

// root records desk's root and keys as its start's redeem does.
func (k *keyDesks) root(t *testing.T, desk keyDesk) {
	t.Helper()
	if !rootDesk(desk.id, desk.pid, desk.started, deskPlan{StartID: desk.startID, SendKey: desk.send, HookKey: desk.hook, APIKeyHelper: desk.apiKey}) {
		t.Fatalf("%s's root wasn't recorded", desk.id)
	}
	want := deskRoot{PID: desk.pid, Started: desk.started, StartID: desk.startID, APIKey: desk.apiKey}
	if got := readRegistry(registryPath(), false).roots[desk.id]; got != want {
		t.Fatalf("%s's root is %+v, want %+v", desk.id, got, want)
	}
}

// keys are every fake key the rows know: the desks', the GM's token, the API key, and any a row made.
func (k *keyDesks) keys() []string {
	keys := []string{k.token, fakeHireKey}
	for _, desk := range k.desks() {
		keys = append(keys, desk.send, desk.hook)
	}
	k.extraKeysGuarded.Lock()
	defer k.extraKeysGuarded.Unlock()
	return slices.DeleteFunc(append(keys, k.extraKeys...), func(key string) bool { return key == "" })
}

// made keeps key, one a row was handed, for the scans.
func (k *keyDesks) made(key string) {
	k.extraKeysGuarded.Lock()
	k.extraKeys = append(k.extraKeys, key)
	k.extraKeysGuarded.Unlock()
}

// handOut says what pid in keyTree was handed for kind and startID, in words.
func (k *keyDesks) handOut(t *testing.T, pid int, kind, startID string) string {
	t.Helper()
	return k.handOutIn(t, keyTree, pid, kind, startID)
}

// handOutIn says what pid in procs was handed: "<desk>'s send key", "<desk>'s hook key", "the API key", "another
// key", or the refusal, which must be a fixed reason with a space, holding no key.
func (k *keyDesks) handOutIn(t *testing.T, procs gmProcs, pid int, kind, startID string) string {
	t.Helper()
	key, why := k.d.handOverDeskKey(asker(pid, true, procs), kind, startID)
	if key == "" {
		k.fixed(t, why)
		return why
	}
	if why != "" {
		t.Errorf("a key and a reason both: %q", why)
	}
	for _, desk := range k.desks() {
		switch key {
		case desk.send:
			return desk.id + "'s send key"
		case desk.hook:
			return desk.id + "'s hook key"
		}
	}
	if key == fakeHireKey {
		return "the API key"
	}
	k.made(key)
	return "another key"
}

// fixed fails unless why is one of the fixed reasons: "no: " and words with a space, on one line, holding no key.
func (k *keyDesks) fixed(t *testing.T, why string) {
	t.Helper()
	words, ok := strings.CutPrefix(why, gmRefusalStart)
	if !ok || !strings.Contains(strings.TrimSpace(words), " ") || strings.ContainsAny(why, "\r\n") {
		t.Errorf("a refusal isn't a fixed reason with a space: %q", why)
	}
	for _, key := range k.keys() {
		if strings.Contains(why, key) {
			t.Errorf("a refusal holds a key: %q", why)
		}
	}
}

// K2: a stand-in under hire A's root gets A's keys, under B's B's, and under neither nothing.
func TestOnAMacEachDeskIsHandedItsOwnKeysAlone(t *testing.T) {
	k := deskKeysDeck(t)
	for _, c := range []struct {
		row  string
		pid  int
		kind string
		want string
	}{
		{"A's `smolcorp`, a grandchild of its root", 630, handKindHire, "deska1's send key"},
		{"A's root itself", 610, handKindHook, "deska1's hook key"},
		{"B's `smolcorp`", 730, handKindHire, "deskb1's send key"},
		{"B's shell", 720, handKindHook, "deskb1's hook key"},
		{"a program in a tree of the owner's", 400, handKindHire, deskHandNoDesk},
		{"a program in a tree of the owner's", 400, handKindHook, deskHandNoDesk},
		{"a process the table doesn't have", 999, handKindHook, deskHandNoDesk},
	} {
		if got := k.handOut(t, c.pid, c.kind, ""); got != c.want {
			t.Errorf("%s asks %q: %s, want %s", c.row, c.kind, got, c.want)
		}
	}
	// With the start's id its marker holds: the same.
	if got := k.handOut(t, 630, handKindHook, k.a.startID); got != "deska1's hook key" {
		t.Errorf("A with its start id: %s", got)
	}
	// An orphan: its shell ended, so launchd took it. Its line no longer reaches A's root.
	orphan := gmProcs{610: keyTree[610], 630: {parent: 1, started: 6_300}}
	if got := k.handOutIn(t, orphan, 630, handKindHire, ""); got != deskHandNoDesk {
		t.Errorf("a re-parented orphan: %s", got)
	}
	// A pid given again: its parent started after it.
	reused := gmProcs{610: {parent: 1, started: 6_400}, 630: {parent: 610, started: 6_300}}
	if got := k.handOutIn(t, reused, 630, handKindHire, ""); got != deskHandNoDesk {
		t.Errorf("a parent that started after its child: %s", got)
	}
	// Not Smolcorp's own program: nothing, whatever its tree.
	if key, why := k.d.handOverDeskKey(asker(630, false, keyTree), handKindHire, ""); key != "" || why != deskHandNotOurs {
		t.Errorf("a program that isn't Smolcorp's: a key %v, %s", key != "", why)
	}
}

// K3: the kind must be the desk's: a send key for a hire, never the GM; the GM's token for the GM alone; the API
// key for a desk on it alone; and a GM started by hand, with no desk, has no desk's key.
func TestOnAMacAKeyIsHandedOnlyToTheKindOfDeskItsFor(t *testing.T) {
	k := deskKeysDeck(t)
	for _, c := range []struct {
		row  string
		pid  int
		kind string
		want string
	}{
		{"the GM asks for a send key", 300, handKindHire, deskHandNotHire},
		{"the hired GM asks for its hook key", 300, handKindHook, "gm0001's hook key"},
		{"a hire on its subscription asks for the API key", 630, handKindAPI, deskHandNotAPI},
		{"the GM asks for the API key", 300, handKindAPI, deskHandNotAPI},
		{"the hire on the API key asks for it", 830, handKindAPI, "the API key"},
		{"the hire on the API key asks for its send key", 830, handKindHire, "deskap's send key"},
		{"a kind that isn't one", 630, "token", deskHandUnknown},
		{"the GM's kind through a desk's entry", 300, handKindGM, deskHandUnknown},
	} {
		if got := k.handOut(t, c.pid, c.kind, ""); got != c.want {
			t.Errorf("%s: %s, want %s", c.row, got, c.want)
		}
	}
	// The GM's token: never to a hire's tree.
	if token, why := k.d.handOverGM(asker(630, true, keyTree), ""); token != "" || why != gmHandNotGM {
		t.Errorf("a hire asks for the GM's token: a token %v, %s", token != "", why)
	}
	if token, _ := k.d.handOverGM(asker(300, true, keyTree), ""); token != k.token {
		t.Error("the GM itself isn't handed its token")
	}
	// A GM started by hand: its root alone, no desk's, so no hook key and no send key under it.
	k.d.mu.Lock()
	byHand := k.d.rootGM(150, 900, gmRootByHand, newGMStartID(), k.d.gmCheck())
	k.d.mu.Unlock()
	if !byHand {
		t.Fatal("the by-hand GM's root wasn't set")
	}
	for _, kind := range []string{handKindHook, handKindHire, handKindAPI} {
		if got := k.handOut(t, 400, kind, ""); got != deskHandNoDesk {
			t.Errorf("under a GM started by hand, %q: %s", kind, got)
		}
	}
}

// RTDESKKEYS B1: the API key goes only to a desk whose sealed root its start's plan put on the API key
// (deskPlan.APIKeyHelper), never by the account its registry row names, which the seal leaves out. Another program of
// the owner's (a No sandbox hire, say) that sets a subscription desk's account to the API key's, then has the core
// start again, finds the seal still fits and the desk still rooted, and its desk is still refused the API key.
func TestOnAMacADesksAccountEditedByAnotherProgramIsntHandedTheAPIKey(t *testing.T) {
	withMac(t) // the records are sealed, as under the Mac app
	k := deskKeysDeck(t)
	sealed := func() (bool, bool) {
		data, err := os.ReadFile(registryPath())
		seal, ok := sealOfFile(registryName, data)
		return err == nil && recordsState() == recordsOK && ok, ok && seal.fits(recordKey())
	}
	if sealed, fits := sealed(); !sealed || !fits {
		t.Fatalf("the records at the start: sealed %v, the seal fits %v (%q)", sealed, fits, recordsState())
	}
	restartCore := func() { forgetHeldRegistries() } // the file is read again, as by a core started again
	restartCore()
	if got := k.handOut(t, 830, handKindAPI, ""); got != "the API key" {
		t.Fatalf("the desk its plan put on the API key, after a restart: %s", got)
	}
	rewrite(t, registryName, func(f map[string]any) {
		for _, row := range f["hires"].([]any) {
			if row := row.(map[string]any); row["id"] == k.a.id {
				row["account"] = apiKeyAccountName
			}
		}
	})
	restartCore()
	file := readRegistry(registryPath(), false)
	account := ""
	for _, h := range file.hires {
		if h.ID == k.a.id {
			account = h.Account
		}
	}
	_, fits := sealed()
	if !fits || account != apiKeyAccountName || file.roots[k.a.id] != (deskRoot{PID: k.a.pid, Started: k.a.started, StartID: k.a.startID}) {
		t.Fatalf("A's edited row: the seal fits %v, its account %q, its root %+v", fits, account, file.roots[k.a.id])
	}
	for _, pid := range []int{630, 610} {
		if got := k.handOut(t, pid, handKindAPI, ""); got != deskHandNotAPI {
			t.Errorf("A's %d asks for the API key after its account was edited and the core restarted: %s, want %s", pid, got, deskHandNotAPI)
		}
	}
	if got := k.handOut(t, 630, handKindAPI, k.a.startID); got != deskHandNotAPI {
		t.Errorf("A with its start id: %s", got)
	}
	// A's root still counts for its own keys, and the desk its plan put on the API key still gets it.
	if got := k.handOut(t, 630, handKindHook, ""); got != "deska1's hook key" {
		t.Errorf("A's hook key after the edit: %s", got)
	}
	if got := k.handOut(t, 830, handKindAPI, ""); got != "the API key" {
		t.Errorf("the desk its plan put on the API key, after the edit: %s", got)
	}
}

// RTDESKKEYSR1 N2: a desk's flag on the API key is inside the seal. Another program that sets a subscription desk's
// root on the API key (any spelling) and its account to the API key's, then has the core start again, breaks the
// seal: no root counts then, and that desk's tree is refused the key.
func TestOnAMacADesksRootSetOnTheAPIKeyByAnotherProgramBreaksTheSeal(t *testing.T) {
	for _, spelling := range []string{"apiKey", "APIKEY"} {
		t.Run(spelling, func(t *testing.T) {
			withMac(t)
			k := deskKeysDeck(t)
			rewrite(t, registryName, func(f map[string]any) {
				for _, row := range f["hires"].([]any) {
					if row := row.(map[string]any); row["id"] == k.a.id {
						row["account"] = apiKeyAccountName
					}
				}
				f["roots"].(map[string]any)[k.a.id].(map[string]any)[spelling] = true
			})
			forgetHeldRegistries() // the core started again
			data, err := os.ReadFile(registryPath())
			seal, sealed := sealOfFile(registryName, data)
			if err != nil || !sealed || seal.fits(recordKey()) {
				t.Errorf("A's root set on the API key as %q: sealed %v, the seal fits %v (%v)", spelling, sealed, sealed && seal.fits(recordKey()), err)
			}
			if root, rooted := readRegistry(registryPath(), false).roots[k.a.id]; rooted {
				t.Errorf("A's edited root still counts: %+v", root)
			}
			for _, pid := range []int{630, 610} {
				if got := k.handOut(t, pid, handKindAPI, ""); got != deskHandNoDesk {
					t.Errorf("A's %d asks for the API key with its root set on it as %q: %s, want %s", pid, spelling, got, deskHandNoDesk)
				}
			}
		})
	}
}

// firstStart has the records act as at their first start, the update to 1.26 (startRecords): what the files hold
// counts as found, once.
func firstStart(t *testing.T) {
	t.Helper()
	records.mu.Lock()
	was := records.first
	records.first = true
	records.mu.Unlock()
	t.Cleanup(func() {
		records.mu.Lock()
		records.first = was
		records.mu.Unlock()
	})
	if !recordsFirst() || recordsState() != recordsOK {
		t.Fatalf("the records at their first start: first %v, %q", recordsFirst(), recordsState())
	}
}

// RTDESKKEYSR1 N1: at the records' first start (the update to 1.26) the registry counts as found, but no version
// before 1.26.6 wrote roots: a root another program planted for a process of its own, on an open row on the API key,
// counts for nothing, with no seal (a file as 1.25 left it) or one that doesn't fit. Its tree gets no key, and the
// cut-over then roots the desks' real panes, none on the API key.
func TestOnAMacARootPlantedBeforeTheRecordsFirstStartCountsForNothing(t *testing.T) {
	planted := gmProcs{910: {parent: 1, started: 9_100}, 920: {parent: 910, started: 9_200}}
	maps.Copy(planted, keyTree)
	for _, c := range []struct {
		row    string
		sealed bool
	}{{"with no seal, as 1.25 left the file", false}, {"with a seal that doesn't fit", true}} {
		t.Run(c.row, func(t *testing.T) {
			withMac(t)
			k := deskKeysDeck(t)
			plantID := newGMStartID()
			rewrite(t, registryName, func(f map[string]any) {
				hires := f["hires"].([]any)
				var plant map[string]any
				for _, row := range hires {
					if row := row.(map[string]any); row["id"] == k.a.id {
						plant = maps.Clone(row)
					}
				}
				plant["id"], plant["name"], plant["account"] = "plant1", "Pat", apiKeyAccountName
				f["hires"] = append(hires, plant)
				root := map[string]any{"pid": 910, "started": 9_100, "startID": plantID, "apiKey": true}
				if c.sealed {
					f["roots"].(map[string]any)["plant1"] = root
				} else {
					f["roots"] = map[string]any{"plant1": root}
					delete(f, sealedPartField)
				}
				f["handedOver"] = true
			})
			firstStart(t)
			forgetHeldRegistries() // the update's start reads the file
			t.Cleanup(func() { forgetDeskKeys("plant1") })
			file := readRegistry(registryPath(), false)
			if !hireListed(file.hires, "plant1") || len(file.roots) != 0 || file.handedOver {
				t.Errorf("the planted file at the first start: the row listed %v, roots %+v, handed over %v", hireListed(file.hires, "plant1"), file.roots, file.handedOver)
			}
			for _, kind := range []string{handKindAPI, handKindHook, handKindHire} {
				for _, startID := range []string{"", plantID} {
					if got := k.handOutIn(t, planted, 920, kind, startID); got != deskHandNoDesk {
						t.Errorf("the planted tree asks %q (start id %q): %s, want %s", kind, startID, got, deskHandNoDesk)
					}
				}
			}
			// The cut-over runs (the file isn't marked handed over), and roots the real panes, none on the API key.
			deskCutOver(func() []deskPane { return []deskPane{{k.a.id, 610, 6_100}, {k.api.id, 810, 8_100}} })
			after := readRegistry(registryPath(), false)
			if root := after.roots[k.api.id]; !after.handedOver || !root.CutOver || root.APIKey || root.PID != 810 {
				t.Errorf("after the cut-over: handed over %v, the API desk's root %+v", after.handedOver, root)
			}
			if _, rooted := after.roots["plant1"]; rooted {
				t.Error("the planted row got a root at the cut-over")
			}
			if got := k.handOutIn(t, planted, 920, handKindAPI, ""); got != deskHandNoDesk {
				t.Errorf("the planted tree after the cut-over: %s", got)
			}
			if got := k.handOut(t, 830, handKindAPI, ""); got != deskHandNotAPI {
				t.Errorf("the API desk rooted by the cut-over: %s", got)
			}
		})
	}
}

// RTDESKKEYSR1 N1's control: the update's start stopped before it was over is finished at the next one, also a first
// start (startRecords); the roots that start wrote, sealed under the key, still count.
func TestOnAMacRootsSealedByAnUpdatesStoppedStartStillCount(t *testing.T) {
	withMac(t)
	k := deskKeysDeck(t)
	firstStart(t)
	forgetHeldRegistries()
	file := readRegistry(registryPath(), false)
	if want := (deskRoot{PID: 810, Started: 8_100, StartID: k.api.startID, APIKey: true}); file.roots[k.api.id] != want || !file.handedOver {
		t.Errorf("the API desk's sealed root at the first start: %+v, handed over %v", file.roots[k.api.id], file.handedOver)
	}
	if got := k.handOut(t, 830, handKindAPI, ""); got != "the API key" {
		t.Errorf("the desk its plan put on the API key: %s", got)
	}
	if got := k.handOut(t, 630, handKindHook, k.a.startID); got != "deska1's hook key" {
		t.Errorf("A's hook key: %s", got)
	}
}

// RTDESKKEYSR1 N2: the cut-over roots a desk on the API key from its pane with no flag on it: it started with the key
// in its environment, so the helper's ask is refused, and Setup marks it.
func TestOnAMacTheCutOverRootsADeskOnTheAPIKeyWithoutTheFlag(t *testing.T) {
	macHandOverOnly(t)
	k := deskKeysDeck(t)
	writeOlderRegistry(t, readRegistry(registryPath(), false))
	forgetDeskKeys(k.a.id, k.b.id, k.api.id, k.gm.id)
	deskCutOver(func() []deskPane { return []deskPane{{k.api.id, 810, 8_100}} })
	after := readRegistry(registryPath(), false)
	root := after.roots[k.api.id]
	if !root.CutOver || root.APIKey || root.PID != 810 || root.Started != 8_100 || !gmStartIDShaped(root.StartID) {
		t.Errorf("the API desk's cut-over root: %+v", root)
	}
	if got := k.handOut(t, 830, handKindAPI, ""); got != deskHandNotAPI {
		t.Errorf("its api ask: %s, want %s", got, deskHandNotAPI)
	}
	if got := k.handOut(t, 830, handKindAPI, root.StartID); got != deskHandNotAPI {
		t.Errorf("its api ask with its start id: %s", got)
	}
	for _, h := range after.hires {
		if h.ID == k.api.id && cutOverKeyMark(h, after.roots) != cutOverKeyWords {
			t.Errorf("its mark: %q", cutOverKeyMark(h, after.roots))
		}
	}
}

// RTDESKKEYS N1 (M8): an ask that walked to a desk's root just before the desk's next start replaced it makes no key.
// deskKeyFor reads the root again under the desk's lock, so the earlier start's tree never mints a key for the desk,
// and the next start's key keeps working.
func TestOnAMacAnAskThatWalkedToAReplacedRootMakesNoKey(t *testing.T) {
	k := deskKeysDeck(t)
	earlier := deskRoot{PID: k.a.pid, Started: k.a.started, StartID: k.a.startID}
	next := keyDesk{id: k.a.id, pid: 640, started: 6_400, startID: newGMStartID(),
		send: fakeDeskKey("send", "deska2"), hook: fakeDeskKey("hook", "deska2")}
	if err := updateRegistry(func(f *registryFile) {
		f.keys[next.id], f.hookKeys[next.id] = hashKey(next.send), hashKey(next.hook)
	}); err != nil {
		t.Fatal(err)
	}
	k.root(t, next)
	hashes := func() [2]string {
		file := readRegistry(registryPath(), false)
		return [2]string{file.keys[next.id], file.hookKeys[next.id]}
	}
	before := hashes()
	for _, kind := range []string{handKindHire, handKindHook} {
		if key, why := deskKeyFor(next.id, earlier, kind); key != "" || why != deskHandOther {
			k.made(key)
			t.Errorf("%q for A's root before its next start: a key %v, %q, want %q", kind, key != "", why, deskHandOther)
		}
	}
	if after := hashes(); after != before {
		t.Error("an ask for A's earlier root changed A's keys in the registry")
	}
	now := deskRoot{PID: next.pid, Started: next.started, StartID: next.startID}
	if key, _ := deskKeyFor(next.id, now, handKindHire); key != next.send {
		t.Errorf("A's next start's own send key stopped working: handed it %v", key == next.send)
	}
}

// RTDESKKEYS N1 (M21): a start that didn't go ahead keeps none of its keys: forgetting its ticket, as the engine does
// then, drops the keys the core kept for that desk, and no other desk's.
func TestOnAMacAStartThatDidntGoAheadKeepsNoKey(t *testing.T) {
	k := deskKeysDeck(t)
	kept := func(id string) bool {
		deskKeys.Lock()
		defer deskKeys.Unlock()
		_, has := deskKeys.of[id]
		return has
	}
	if !kept(k.a.id) || !kept(k.b.id) {
		t.Fatal("the desks' starts' keys aren't kept")
	}
	deskStarts.forget(k.a.id)
	if kept(k.a.id) {
		t.Error("A's start's keys are still kept after its ticket was forgotten")
	}
	if !kept(k.b.id) {
		t.Error("B's keys went with A's ticket")
	}
}

// RTDESKKEYS O1, the core's side: a saved API key shorter than any key `smolcorp` takes (gm.KeyShortest) isn't handed
// over, so it is never taken for a reason and said; the refusal says so in words.
func TestOnAMacAnAPIKeyShorterThanTheCLITakesIsntHandedOver(t *testing.T) {
	k := deskKeysDeck(t)
	for _, n := range []int{20, gm.KeyShortest - 1, gm.KeyShortest} {
		saved := ("fake-api-key-" + strings.Repeat("Q", n))[:n]
		k.mac.mu.Lock()
		k.mac.value = saved
		k.mac.mu.Unlock()
		key, why := k.d.handOverDeskKey(asker(830, true, keyTree), handKindAPI, "")
		switch {
		case n < gm.KeyShortest && (key != "" || why != deskHandShortAPIKey):
			t.Errorf("a %d-character saved key: handed %v, %q", n, key != "", why)
		case n == gm.KeyShortest && (key != saved || why != ""):
			t.Errorf("a %d-character saved key: handed %v, %q", n, key == saved, why)
		}
	}
}

// K4: roots inside roots: the nearest one up the asker's line is the desk whose key it's handed.
func TestOnAMacTheNearestRootIsTheDeskWhoseKeyIsHanded(t *testing.T) {
	k := deskKeysDeck(t)
	// B started again inside A's tree: its root is A's shell, 620.
	k.b.pid, k.b.started, k.b.startID = 620, 6_200, newGMStartID()
	k.root(t, k.b)
	for _, c := range []struct {
		pid  int
		want string
	}{{630, "deskb1's send key"}, {620, "deskb1's send key"}, {610, "deska1's send key"}} {
		if got := k.handOut(t, c.pid, handKindHire, ""); got != c.want {
			t.Errorf("%d: %s, want %s", c.pid, got, c.want)
		}
	}
	// A desk inside the GM's tree: below it the desk's root is the nearest, so it's the desk's key, never the GM's
	// token or the GM's refusal.
	k.b.pid, k.b.started, k.b.startID = 200, 1_100, newGMStartID()
	k.root(t, k.b)
	if got := k.handOut(t, 300, handKindHire, ""); got != "deskb1's send key" {
		t.Errorf("under a desk inside the GM's tree: %s", got)
	}
	if token, why := k.d.handOverGM(asker(300, true, keyTree), ""); token != "" || why != gmHandNotGM {
		t.Errorf("the GM's token under a desk inside its tree: a token %v, %s", token != "", why)
	}
	if token, _ := k.d.handOverGM(asker(100, true, keyTree), ""); token != k.token {
		t.Error("the GM's root itself isn't handed its token")
	}
}

// K5: after a restart nothing is kept: the first ask makes the desk's key, its hash replacing the old one, once,
// however many ask at once; then every ask gets that key.
func TestOnAMacAfterARestartTheFirstAskMakesTheDesksKeyOnce(t *testing.T) {
	k := deskKeysDeck(t)
	for _, c := range []struct {
		kind string
		old  string
		hash func(registryFile) string
	}{
		{handKindHook, k.a.hook, func(f registryFile) string { return f.hookKeys[k.a.id] }},
		{handKindHire, k.a.send, func(f registryFile) string { return f.keys[k.a.id] }},
	} {
		forgetDeskKeys(k.a.id) // the core restarted: the registry's hashes and roots alone
		const asks = 16
		got := make([]string, asks)
		var ready, done sync.WaitGroup
		ready.Add(1)
		for i := range asks {
			done.Add(1)
			go func() {
				defer done.Done()
				ready.Wait()
				got[i], _ = k.d.handOverDeskKey(asker(630, true, keyTree), c.kind, k.a.startID)
			}()
		}
		ready.Done()
		done.Wait()
		fresh := got[0]
		k.made(fresh)
		if fresh == "" || fresh == c.old {
			t.Fatalf("%s after a restart: a key %v, the old one %v", c.kind, fresh != "", fresh == c.old)
		}
		for i, key := range got {
			if key != fresh {
				t.Errorf("%s after a restart: ask %d got another key than the first", c.kind, i)
				k.made(key)
			}
		}
		hash := c.hash(readRegistry(registryPath(), false))
		if hash != hashKey(fresh) || hash == hashKey(c.old) {
			t.Errorf("%s after a restart: the registry's hash isn't the new key's, or is still the old one's", c.kind)
		}
		if again := k.handOut(t, 630, c.kind, ""); again != "another key" || k.lastMade() != fresh {
			t.Errorf("%s: the next ask made yet another key", c.kind)
		}
		if c.hash(readRegistry(registryPath(), false)) != hash {
			t.Errorf("%s: the registry's hash changed again", c.kind)
		}
	}
	// B, never asked, keeps its keys.
	if got := k.handOut(t, 730, handKindHook, ""); got != "deskb1's hook key" {
		t.Errorf("B after A's asks: %s", got)
	}
}

func (k *keyDesks) lastMade() string {
	k.extraKeysGuarded.Lock()
	defer k.extraKeysGuarded.Unlock()
	return k.extraKeys[len(k.extraKeys)-1]
}

// writeOlderRegistry writes f as an older version wrote it: never marked as handed over, nor with roots.
func writeOlderRegistry(t *testing.T, f registryFile) {
	t.Helper()
	f.handedOver, f.roots = false, nil
	if err := keepRecord(registryName, f.writer(registryPath()), false); err != nil {
		t.Fatal(err)
	}
	forgetHeldRegistries()
	if file := readRegistry(registryPath(), false); file.handedOver || len(file.roots) != 0 || len(file.hires) != len(f.hires) {
		t.Fatalf("the older registry reads back as %+v", file)
	}
}

// K6: the update: on a registry an older version wrote, every open desk's keys are made new and each one whose
// pane still runs is rooted from it, with its new keys kept; a closed desk is left as it was; and it runs once.
func TestOnAMacTheUpdateMakesOpenDesksKeysNewOnceAndRootsThemFromTheirPanes(t *testing.T) {
	macHandOverOnly(t)
	k := deskKeysDeck(t)
	file := readRegistry(registryPath(), false)
	file.hires = append(file.hires, Hire{ID: "fired1", Name: "Fay", Role: "janitor", Folder: keptPath(homeDir), State: "fired"},
		Hire{ID: "nopane", Name: "Ned", Role: "janitor", Folder: keptPath(homeDir), State: "working"})
	file.keys["fired1"], file.hookKeys["fired1"] = hashKey("fake-send-key-fired1"), hashKey("fake-hook-key-fired1")
	file.hookKeys["nopane"] = hashKey("fake-hook-key-nopane")
	writeOlderRegistry(t, file)
	forgetDeskKeys(k.a.id, k.b.id, k.api.id, k.gm.id)
	t.Cleanup(func() { forgetDeskKeys("fired1", "nopane") })
	before := readRegistry(registryPath(), false)

	asked := 0
	panes := func() []deskPane {
		asked++
		return []deskPane{{k.a.id, 610, 6_100}, {k.b.id, 710, 7_100}, {k.gm.id, 100, 1_000}, {"fired1", 910, 9_100}}
	}
	deskCutOver(panes)
	after := readRegistry(registryPath(), false)
	if asked != 1 || !after.handedOver {
		t.Fatalf("the panes were asked %d times, the registry marked %v", asked, after.handedOver)
	}
	for _, id := range []string{k.a.id, k.b.id, k.gm.id} {
		root, ok := after.roots[id]
		if !ok || !root.CutOver || !gmStartIDShaped(root.StartID) {
			t.Errorf("%s, open with a pane, isn't rooted from it: %+v", id, root)
		}
		if after.hookKeys[id] == before.hookKeys[id] || id != k.gm.id && after.keys[id] == before.keys[id] {
			t.Errorf("%s's keys weren't made new", id)
		}
	}
	if after.roots[k.a.id].PID != 610 || after.roots[k.a.id].Started != 6_100 || after.roots[k.gm.id].PID != 100 {
		t.Errorf("the roots aren't the panes': %+v", after.roots)
	}
	if _, ok := after.roots["nopane"]; ok || after.hookKeys["nopane"] == before.hookKeys["nopane"] {
		t.Error("an open desk with no pane got a root, or kept its old hook key")
	}
	if _, ok := after.roots["fired1"]; ok || after.hookKeys["fired1"] != before.hookKeys["fired1"] || after.keys["fired1"] != before.keys["fired1"] {
		t.Error("a fired desk got a root, or its keys changed")
	}
	if _, ok := after.roots[k.api.id]; ok {
		t.Error("the desk whose pane is gone got a root")
	}
	// A running desk carries on: its new keys are handed to it, and the old ones' hashes are gone.
	key, why := k.d.handOverDeskKey(asker(630, true, keyTree), handKindHire, after.roots[k.a.id].StartID)
	k.made(key)
	if key == "" || key == k.a.send || hashKey(key) != after.keys[k.a.id] {
		t.Errorf("A after the update: a key %v, the old one %v (%s)", key != "", key == k.a.send, why)
	}
	// The desk on the API key whose pane couldn't be read has no root, and is marked all the same (RTDESKKEYS O4).
	if mark := cutOverKeyMark(after.hires[2], after.roots); after.hires[2].ID != k.api.id || mark != cutOverKeyWords {
		t.Errorf("%s, a desk on the API key with no root, is marked %q", after.hires[2].ID, mark)
	}

	// Once: the next start leaves every key and root as they are, and doesn't ask the panes.
	forgetHeldRegistries()
	deskCutOver(panes)
	again := readRegistry(registryPath(), false)
	if asked != 1 || !maps.Equal(again.keys, after.keys) || !maps.Equal(again.hookKeys, after.hookKeys) || !maps.Equal(again.roots, after.roots) {
		t.Errorf("the update ran again: the panes asked %d times", asked)
	}
}

// Setup's mark: a desk on the API key that the update rooted, or that has no root past its start (RTDESKKEYS O4), in
// the words given; any other desk, none.
func TestOnAMacSetupMarksADeskOnTheAPIKeyTheUpdateRooted(t *testing.T) {
	macHandOverOnly(t)
	open := Hire{ID: "deskap", State: "working", Account: apiKeyAccountName}
	cut := map[string]deskRoot{"deskap": {PID: 810, Started: 8_100, StartID: newGMStartID(), CutOver: true}}
	if got := cutOverKeyMark(open, cut); got != "Started before 1.26.6: make a new key in the Anthropic Console, delete the old one, save the new one in Smolcorp, then fire this hire and hire it again." {
		t.Errorf("the mark: %q", got)
	}
	started := map[string]deskRoot{"deskap": {PID: 810, Started: 8_100, StartID: newGMStartID()}}
	subscription, fired := open, open
	subscription.Account, fired.State = "", "fired"
	if cutOverKeyMark(open, started) != "" || cutOverKeyMark(subscription, cut) != "" || cutOverKeyMark(fired, cut) != "" {
		t.Error("a desk its start rooted, one on a subscription, or a fired one is marked")
	}
	// No root: its pane couldn't be read at the update (RTDESKKEYS O4). Marked while open past its start; not while
	// its ticket may still be taken, nor on a subscription, nor fired.
	starting, idle := open, open
	starting.State, idle.State = "starting", "idle"
	for _, h := range []Hire{open, idle} {
		if got := cutOverKeyMark(h, nil); got != cutOverKeyWords {
			t.Errorf("a %s desk on the API key with no root: %q", h.State, got)
		}
	}
	if cutOverKeyMark(starting, nil) != "" || cutOverKeyMark(subscription, nil) != "" || cutOverKeyMark(fired, nil) != "" {
		t.Error("with no root, a desk still starting, one on a subscription, or a fired one is marked")
	}

	// Setup's sandbox row carries it beside the desk.
	playSandboxedHere(t, true)
	freshChecks(t)
	deskSockets(t)
	d := newTestDeck(t)
	desk := Hire{ID: "ap0000000001", Name: "Ada", Role: "janitor", Sandboxed: true, State: "working",
		TmuxSocket: deskSocketPath("ap0000000001", 0), Account: apiKeyAccountName}
	writeRegistryRows(t, desk)
	writeProfile(t, desk.ID, "; smolcorp-profile 2\n"+oldProfile)
	shown := func() any {
		t.Helper()
		desks, _ := sandboxAnswer(t, d)["desks"].([]any)
		if len(desks) != 1 {
			t.Fatalf("the row's desks: %v", desks)
		}
		return desks[0].(map[string]any)["keyMark"]
	}
	if mark := shown(); mark != cutOverKeyWords {
		t.Errorf("a desk with no root (its pane unread at the update): %v", mark)
	}
	if err := updateRegistry(func(f *registryFile) {
		f.roots = map[string]deskRoot{desk.ID: {PID: 810, Started: 8_100, StartID: newGMStartID(), CutOver: true}}
	}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { forgetDeskKeys(desk.ID) })
	if mark := shown(); mark != cutOverKeyWords {
		t.Errorf("the row's mark: %v", mark)
	}
}

// K9: the API key is read through the Mac app at each ask, while it's offered: nothing is kept between asks.
func TestOnAMacTheAPIKeyIsReadThroughTheAppAtEachAsk(t *testing.T) {
	k := deskKeysDeck(t)
	reads := func() int {
		k.mac.mu.Lock()
		defer k.mac.mu.Unlock()
		n := 0
		for _, action := range k.mac.asked {
			if action == "api-key-read" {
				n++
			}
		}
		return n
	}
	offered := func(on bool) {
		k.mac.mu.Lock()
		k.mac.offered = on
		k.mac.mu.Unlock()
	}
	for i := 1; i <= 2; i++ {
		if got := k.handOut(t, 830, handKindAPI, k.api.startID); got != "the API key" || reads() != i {
			t.Fatalf("ask %d: %s, the app read %d times", i, got, reads())
		}
	}
	offered(false)
	if got := k.handOut(t, 830, handKindAPI, ""); got != deskHandNoAPIKey {
		t.Errorf("no longer offered: %s", got)
	}
	offered(true)
	if got := k.handOut(t, 830, handKindAPI, ""); got != "the API key" || reads() != 3 {
		t.Errorf("offered again: %s, read %d times", got, reads())
	}
	// No Mac app: nothing.
	k.d.mu.Lock()
	k.d.mac.host = nil
	k.d.mu.Unlock()
	if got := k.handOut(t, 830, handKindAPI, ""); got != deskHandNoAPIKey {
		t.Errorf("no Mac app: %s", got)
	}
	deskKeys.Lock()
	kept := deskKeys.of[k.api.id]
	deskKeys.Unlock()
	if strings.Contains(kept.send+kept.hook, fakeHireKey) {
		t.Error("the API key is kept with the desk's keys")
	}
}

// K11: fire, end and the next start replace or clear a desk's root and keys: an old start's processes and its
// start id are refused.
func TestOnAMacFireEndAndTheNextStartClearTheDesksRoot(t *testing.T) {
	k := deskKeysDeck(t)
	// The next start: a new root (611), new keys, a new start id.
	old := k.a
	k.a = keyDesk{id: old.id, pid: 611, started: 6_150, startID: newGMStartID(), send: fakeDeskKey("send2", old.id), hook: fakeDeskKey("hook2", old.id)}
	k.made(old.send)
	k.made(old.hook)
	if err := updateRegistry(func(f *registryFile) {
		f.keys[k.a.id], f.hookKeys[k.a.id] = hashKey(k.a.send), hashKey(k.a.hook)
	}); err != nil {
		t.Fatal(err)
	}
	k.root(t, k.a)
	procs := maps.Clone(keyTree)
	procs[611], procs[631] = gmProc{parent: 1, started: 6_150}, gmProc{parent: 611, started: 6_350}
	for _, c := range []struct {
		row     string
		pid     int
		startID string
		want    string
	}{
		{"a process of the old start", 630, "", deskHandNoDesk},
		{"the new start with the old start's id", 631, old.startID, deskHandOther},
		{"the new start", 631, k.a.startID, "deska1's send key"},
	} {
		if got := k.handOutIn(t, procs, c.pid, handKindHire, c.startID); got != c.want {
			t.Errorf("%s: %s, want %s", c.row, got, c.want)
		}
	}
	// Fired: its root and its keys go with its row, and its start's processes are refused.
	ended := func(id, state string) {
		t.Helper()
		if err := updateRegistry(func(f *registryFile) {
			for i := range f.hires {
				if f.hires[i].ID == id {
					f.hires[i].State = state
				}
			}
		}); err != nil {
			t.Fatal(err)
		}
		deskKeys.Lock()
		_, kept := deskKeys.of[id]
		deskKeys.Unlock()
		if _, rooted := readRegistry(registryPath(), false).roots[id]; rooted || kept {
			t.Errorf("%s %s: its root kept %v, its keys kept %v", id, state, rooted, kept)
		}
	}
	ended(k.a.id, "fired")
	if got := k.handOutIn(t, procs, 631, handKindHire, ""); got != deskHandNoDesk {
		t.Errorf("after the fire: %s", got)
	}
	// Ended (it couldn't go on): the same.
	ended(k.b.id, "failed")
	if got := k.handOut(t, 730, handKindHook, ""); got != deskHandNoDesk {
		t.Errorf("after the end: %s", got)
	}
	// Gone from the registry: the same.
	if err := updateRegistry(func(f *registryFile) {
		f.hires = slices.DeleteFunc(f.hires, func(h Hire) bool { return h.ID == k.api.id })
	}); err != nil {
		t.Fatal(err)
	}
	if got := k.handOut(t, 830, handKindHook, ""); got != deskHandNoDesk {
		t.Errorf("after its row went: %s", got)
	}
	// A root the registry still lists for a row no longer open (a file written by hand, say): gone, keys too.
	held := heldRegistry(registryPath())
	held.roots = map[string]deskRoot{k.gm.id: {PID: 100, Started: 1_000, StartID: k.gm.startID}}
	for i := range held.hires {
		if held.hires[i].ID == k.gm.id {
			held.hires[i].State = "fired"
		}
	}
	holdRegistry(registryPath(), held)
	if got := k.handOut(t, 300, handKindHook, ""); got != deskHandGone {
		t.Errorf("a root left for a closed row: %s", got)
	}
}

// K12: every refusal is "no: " and words with a space, on one line, never a key; the log says the kind and the
// reason alone, whatever it's given, once a minute for each (keyRefusedLog): a reason that isn't one is the unknown
// kind's, said once.
func TestOnAMacEveryDeskRefusalHasASpaceAndNoKey(t *testing.T) {
	k := deskKeysDeck(t)
	for _, why := range deskHandReasons {
		k.fixed(t, why)
	}
	if len(deskHandReasons) != 12 {
		t.Errorf("the reasons scanned: %d", len(deskHandReasons))
	}
	var logged bytes.Buffer
	log.SetOutput(&logged)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	keyRefusedLogged.Lock()
	keyRefusedLogged.at = map[string]time.Time{}
	keyRefusedLogged.Unlock()
	for _, why := range []string{deskHandNoDesk, deskHandNotAPI, k.a.send, fakeHireKey, "no: " + k.a.hook, "no:" + k.token} {
		deskHandOverRefused(handKindHire, why)
	}
	text := logged.String()
	for _, key := range k.keys() {
		if strings.Contains(text, key) {
			t.Errorf("the log holds a key:\n%s", text)
		}
	}
	lines := strings.Split(strings.TrimSpace(text), "\n")
	unknown := strings.TrimPrefix(deskHandUnknown, gmRefusalStart)
	if len(lines) != 3 || !strings.HasSuffix(lines[0], `a desk's "hire" key wasn't handed over: `+strings.TrimPrefix(deskHandNoDesk, gmRefusalStart)) ||
		!strings.HasSuffix(lines[1], strings.TrimPrefix(deskHandNotAPI, gmRefusalStart)) || !strings.HasSuffix(lines[2], unknown) {
		t.Errorf("the log:\n%s", text)
	}
}

// K14: while the records' key can't be read, no desk's key is handed over, of any kind.
func TestOnAMacNoDeskKeyIsHandedWhileTheRecordsAreHeld(t *testing.T) {
	k := deskKeysDeck(t)
	records.mu.Lock()
	was := records.state
	records.state = recordsUnreadable
	records.mu.Unlock()
	t.Cleanup(func() {
		records.mu.Lock()
		records.state = was
		records.mu.Unlock()
	})
	for _, c := range []struct {
		pid  int
		kind string
	}{{630, handKindHire}, {630, handKindHook}, {830, handKindAPI}, {300, handKindHook}} {
		if got := k.handOut(t, c.pid, c.kind, ""); got != deskHandHeld {
			t.Errorf("%q with the records held: %s", c.kind, got)
		}
	}
}

// K13: the desks' markers are never passed on to what a hire starts, and `smolcorp tmux` refuses to run where
// either is set.
func TestEveryDeskMarkerIsDroppedFromAHiresStartAndRefusedByTmux(t *testing.T) {
	env := []string{"PATH=/usr/bin", "SMOLCORP_HIRE_START=" + testStartID, "SMOLCORP_HOOK_START=" + testStartID, "smolcorp_hook_start=x"}
	if got := hireEnvironmentOf(env); !slices.Equal(got, []string{"PATH=/usr/bin"}) {
		t.Errorf("a hire's start is passed %q", got)
	}
	for _, name := range []string{"SMOLCORP_HIRE_START", "SMOLCORP_HOOK_START"} {
		why := insideADesk(func(variable string) string {
			if variable == name {
				return testStartID
			}
			return ""
		})
		if why != "$"+name+" is set: this is a desk's environment, and a desk doesn't run tmux of its own. Run it in your own terminal." {
			t.Errorf("%s set: `smolcorp tmux` says %q", name, why)
		}
	}
}

// RTDESKKEYS O3: a desk on the API key has Claude Code send the key its helper hands to Anthropic alone: its sealed
// settings pin ANTHROPIC_BASE_URL there, above any project's or local settings. A desk on its subscription pins
// nothing.
func TestADeskOnTheAPIKeyPinsWhereItsKeyGoes(t *testing.T) {
	r := newEngineRig(t)
	baseURL := func(settings map[string]any) any {
		env, _ := settings["env"].(map[string]any)
		return env["ANTHROPIC_BASE_URL"]
	}
	options := hireSettingsOptions{HireID: "o3api", CLI: r.o.CLI, Support: supportDir, Run: r.o.Guard, IsExec: r.o.IsExec, APIKeyHelper: true}
	if settings, err := hireSettingsObject(options); err != nil || baseURL(settings) != "https://api.anthropic.com" {
		t.Errorf("a desk on the API key: %v (%v)", baseURL(settings), err)
	}
	options.HireID, options.APIKeyHelper = "o3sub", false
	if settings, err := hireSettingsObject(options); err != nil || baseURL(settings) != nil {
		t.Errorf("a desk on its subscription: %v (%v)", baseURL(settings), err)
	}
	pinnedIn := func(h Hire) any {
		t.Helper()
		var settings map[string]any
		if err := json.Unmarshal([]byte(scriptSettings(r.script(h))), &settings); err != nil {
			t.Fatalf("%s's settings: %v", h.ID, err)
		}
		return baseURL(settings)
	}
	subscription, err := runManagedHire(r.request("janitor"), r.o)
	if err != nil {
		t.Fatal(err)
	}
	request := r.request("janitor")
	request.APIKey, request.APIKeyText = true, fakeHireKey
	onKey, err := runManagedHire(request, r.o)
	if err != nil {
		t.Fatal(err)
	}
	var want any
	if gmHandOverHere {
		want = "https://api.anthropic.com"
	}
	if got := pinnedIn(onKey); got != want {
		t.Errorf("a desk on the API key pins %v, want %v", got, want)
	}
	if got := pinnedIn(subscription); got != nil {
		t.Errorf("a desk on its subscription pins %v", got)
	}
}

// K8: a desk on the API key names its helper on a Mac, `'<cli>' api-key-helper`, its path quoted whatever it holds;
// a desk on its subscription, the GM and a T3 fence name none, nor does any desk off a Mac.
func TestOnlyAMacDeskOnTheAPIKeyNamesTheKeyHelper(t *testing.T) {
	r := newEngineRig(t)
	cli := filepath.Join(r.home, "Smol corp's", "smolcorp")
	settings, err := hireSettingsObject(hireSettingsOptions{HireID: "k8api", CLI: cli, Support: supportDir, Run: r.o.Guard,
		IsExec: r.o.IsExec, APIKeyHelper: true})
	if want := "'" + strings.ReplaceAll(cli, "'", `'\''`) + "' api-key-helper"; err != nil || settings["apiKeyHelper"] != want {
		t.Errorf("the helper is %q (%v), want %q", settings["apiKeyHelper"], err, want)
	}
	if settings, _ := hireSettingsObject(hireSettingsOptions{HireID: "k8sub", CLI: cli, Support: supportDir, Run: r.o.Guard,
		IsExec: r.o.IsExec}); settings["apiKeyHelper"] != nil {
		t.Errorf("without the option: %v", settings["apiKeyHelper"])
	}
	helperIn := func(h Hire) string {
		t.Helper()
		var settings map[string]any
		if err := json.Unmarshal([]byte(scriptSettings(r.script(h))), &settings); err != nil {
			t.Fatalf("%s's settings: %v", h.ID, err)
		}
		helper, _ := settings["apiKeyHelper"].(string)
		return helper
	}
	subscription, err := runManagedHire(r.request("janitor"), r.o)
	if err != nil {
		t.Fatal(err)
	}
	gm, err := runManagedHire(r.request("gm"), r.o)
	if err != nil {
		t.Fatal(err)
	}
	request := r.request("janitor")
	request.APIKey, request.APIKeyText = true, fakeHireKey
	onKey, err := runManagedHire(request, r.o)
	if err != nil {
		t.Fatal(err)
	}
	if got := helperIn(subscription); got != "" {
		t.Errorf("a desk on its subscription names a helper: %q", got)
	}
	if got := helperIn(gm); got != "" {
		t.Errorf("the GM names a helper: %q", got)
	}
	want := ""
	if gmHandOverHere {
		want = shellQuoted(r.o.CLI) + " api-key-helper"
	}
	if got := helperIn(onKey); got != want {
		t.Errorf("a desk on the API key names %q, want %q", got, want)
	}
	kept := t3Stand
	t.Cleanup(func() { t3Stand = kept })
	t3Stand.CLI, t3Stand.IsExec, t3Stand.Guard = r.o.CLI, r.o.IsExec, r.o.Guard
	if fence, err := t3FenceSettings("k8t3", nil); err != nil || fence["apiKeyHelper"] != nil {
		t.Errorf("a T3 fence: %v %v", fence["apiKeyHelper"], err)
	}
}
