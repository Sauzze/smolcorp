package desktop

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

// "Remember this General Manager" on a Mac (gmremembermacstore.go, RMB-MAC-STORE): the grant in the Mac app's own item,
// through the stand-in app (its items in memory, its record key) and the store the core makes of it; never the
// Keychain, never a real app. The Swift half (RememberedGM, the bridge's remembered-gm) has its rows in
// RememberedGMTests, which run on the Studio.

// macRmbRig is rmbRig with the Mac app's item as the store, each call bounded by a second.
type macRmbRig struct {
	*rmbRig
	mac *macStandIn
}

func newMacRememberRig(t *testing.T) *macRmbRig {
	t.Helper()
	r := newRememberRig(t)
	rememberStoreFor = func(h hostBridge) rememberStore {
		s := newMacRememberStore(h)
		s.within = time.Second
		return s
	}
	r.restart()
	if !r.d.remember.generations || r.d.remember.none || recordKey() == nil {
		t.Fatalf("the Mac's store: generations %v, none %v, a record key %v", r.d.remember.generations, r.d.remember.none, recordKey() != nil)
	}
	return &macRmbRig{rmbRig: r, mac: host.(*macStandIn)}
}

// item is what the app's item holds, "" for none.
func (r *macRmbRig) item() string {
	r.mac.mu.Lock()
	defer r.mac.mu.Unlock()
	return r.mac.secrets[rememberItem]
}

func (r *macRmbRig) setItem(value string) {
	r.mac.mu.Lock()
	defer r.mac.mu.Unlock()
	if r.mac.secrets == nil {
		r.mac.secrets = map[string]string{}
	}
	r.mac.secrets[rememberItem] = value
}

// deletes is how many times the app was asked to remove the item.
func (r *macRmbRig) deletes() int {
	r.mac.mu.Lock()
	defer r.mac.mu.Unlock()
	n := 0
	for _, request := range r.mac.asked {
		if request.Action == "secret-delete" && request.Item == rememberItem {
			n++
		}
	}
	return n
}

// generationNow is config.json's generation, as the deck holds it.
func (r *macRmbRig) generationNow() int {
	r.d.mu.Lock()
	defer r.d.mu.Unlock()
	return r.d.config.RememberGeneration
}

// tombNow is config.json's tomb, as the deck holds it.
func (r *macRmbRig) tombNow() *rememberTomb {
	r.d.mu.Lock()
	defer r.d.mu.Unlock()
	return r.d.config.RememberForgotten
}

// itemGrant is the grant the item holds, nil unless its seal fits under the record key now.
func itemGrant(value string) *rememberGrant {
	grant, err := openRemembered(value)
	if err != nil {
		return nil
	}
	var g rememberGrant
	if json.Unmarshal([]byte(grant), &g) != nil {
		return nil
	}
	return &g
}

// sealedAnyway is g sealed under the record key now, as a program with that key could, nonce or none.
func sealedAnyway(g rememberGrant) string {
	grant, _ := json.Marshal(g)
	value, _ := json.Marshal(rememberSealed{Grant: grant, MAC: recordMAC(recordKey(), rememberSealName, "", grant)})
	return string(value)
}

// stopped runs change with the deck stopped (its files at rest), then starts it again.
func (r *macRmbRig) stopped(change func()) {
	stopDecksOf(r.t)
	change()
	r.start()
}

// editConfig changes config.json on disk as another program would: the fields given set, nil ones taken out.
func editConfig(t *testing.T, fields map[string]any) {
	t.Helper()
	data, err := os.ReadFile(configFile)
	if err != nil {
		t.Fatal(err)
	}
	var file map[string]json.RawMessage
	if err := json.Unmarshal(data, &file); err != nil {
		t.Fatal(err)
	}
	for name, value := range fields {
		if value == nil {
			delete(file, name)
			continue
		}
		file[name], _ = json.Marshal(value)
	}
	out, _ := json.MarshalIndent(file, "", "  ")
	if err := os.WriteFile(configFile, out, 0o600); err != nil {
		t.Fatal(err)
	}
}

// The round trip: Allow with Remember keeps the grant in the app's item, sealed under the record key with its nonce,
// at the generation that counts, and in no file; after a restart the same login comes in without a click; Forget
// takes the item out and moves the generation on, and the next restart lets nothing in.
func TestOnAMacTheGrantIsTheAppsItemSealedAndComesBack(t *testing.T) {
	r := newMacRememberRig(t)
	r.remember("30")
	value := r.item()
	g := itemGrant(value)
	nonce, _ := base64.RawURLEncoding.DecodeString(func() string {
		if g == nil {
			return ""
		}
		return g.Nonce
	}())
	if g == nil || g.Generation != 1 || len(nonce) != 32 || !slices.Equal(g.Argv, rmbFacts().argv) || !strings.Contains(value, `"mac":`) {
		t.Fatalf("the app's item holds %s", value)
	}
	noFileHolds(t, "after Remember on a Mac")
	r.restart()
	if in, _, said := r.letIn(nil); !in {
		t.Fatalf("after a restart: let in without a click false (%v)", said)
	}
	if said := r.forgetFromWindow(); said["pending"] != false || said["forgotten"] != true {
		t.Errorf("Forget said %v", said)
	}
	if left, gen := r.item(), r.generationNow(); left != "" || gen != 2 {
		t.Errorf("after Forget the item holds %q, the generation %d", left, gen)
	}
	r.restart()
	if in, _, _ := r.letIn(nil); in {
		t.Error("after Forget and a restart: let in without a click")
	}
}

// RTRMBCORER1 O7: removing an item that isn't there is done, and a remove the app refuses is a failure. A start with
// "by hand" off and nothing kept asks the app once to remove the item all the same (drop: the store's delete is
// always pending where there is a store), which the app takes as done with no prompt (RememberedGM.remove,
// TestOnAMacTheRememberedItemNeverPrompts); nothing is written, and nothing is left pending.
func TestOnAMacRemovingNoGrantIsDone(t *testing.T) {
	r := newMacRememberRig(t)
	store := newMacRememberStore(r.mac)
	if err := store.remove(); err != nil {
		t.Errorf("removing none: %v", err)
	}
	r.mac.refusing(map[string]string{"secret-delete": "It wasn't removed."})
	if err := store.remove(); err == nil {
		t.Error("a remove the app refused said done")
	}
	r.mac.refusing(nil)
	if code, _, body := fromPage(t, r.d, http.MethodPost, "/setup/gm/by-hand?enabled=0", nil); code != http.StatusOK {
		t.Fatalf("by hand off: %d %s", code, body)
	}
	before := r.deletes()
	r.restart()
	if asked, left := r.deletes()-before, r.item(); asked != 1 || left != "" {
		t.Errorf("the start with by hand off asked %d removes, the item holds %q", asked, left)
	}
	if shown, done := r.remembered(), r.d.remember.flush(); shown != nil || !done {
		t.Errorf("Setup shows %v, a forget left pending %v", shown, !done)
	}
}

// hungApp is a Mac app whose Keychain answers nothing until it's let go.
type hungApp struct{ release chan struct{} }

func (h hungApp) call(bridgeRequest) (bridgeAnswer, error) {
	<-h.release
	return bridgeAnswer{OK: true}, nil
}

// O5: every call to the app's item is bounded. A Keychain that hangs makes the start's read a failure in time (no
// grant counts, nothing is written over), and a Forget gives up in time with the forget pending; a call that ran over
// still holds the turn, so the next one waits no longer than its own bound.
func TestOnAMacAHungKeychainHoldsNeitherTheStartNorAForget(t *testing.T) {
	isolate(t)
	app := hungApp{release: make(chan struct{})}
	t.Cleanup(func() { close(app.release) })
	store := newMacRememberStore(app)
	store.within = 200 * time.Millisecond
	began := time.Now()
	book := newRememberBook(store, rememberTombs{})
	if took := time.Since(began); took > 2*time.Second || !book.unreadable {
		t.Errorf("the start's read took %v, unreadable %v", took, book.unreadable)
	}
	book.drop()
	began = time.Now()
	if book.flush() {
		t.Error("a Forget the Keychain never answered said done")
	}
	if took := time.Since(began); took > 2*time.Second || !book.pending {
		t.Errorf("the Forget took %v, pending %v", took, book.pending)
	}
	began = time.Now()
	if err := store.remove(); err != errRememberTimeout || time.Since(began) > 2*time.Second {
		t.Errorf("a remove behind one that ran over: %v after %v", err, time.Since(began))
	}
}

// Replay (design §3.5): only a grant sealed under the record key, with its nonce, at the generation that counts,
// comes in. Each of these, put in the app's item, gets a click after a restart: one whose seal doesn't fit, a grant
// changed under its seal, one with no nonce or a short one (sealed by a program with the key), the grant alone as
// Windows keeps it, and one the app won't read (no ItemSeal of its own, or a locked keychain). None of them is
// written over. The grant forgotten before, put back, never counts: its own bytes are sealed under a record key the
// forget retired (unreadable), and sealed again under today's key (a program with the key, or a forget whose new key
// couldn't be made) it's of a generation past, so it goes.
func TestOnAMacOnlyAGrantSealedAtTheGenerationThatCountsComesBack(t *testing.T) {
	r := newMacRememberRig(t)
	r.remember("30")
	forgotten := r.item()
	fg := itemGrant(forgotten)
	r.forgetFromWindow()
	r.remember("30")
	good := r.item()
	g := itemGrant(good)
	if g == nil || fg == nil || g.Generation != 2 || fg.Generation != 1 || itemGrant(forgotten) != nil {
		t.Fatalf("the grants: now %v, forgotten %v, the forgotten one's bytes read %v", g, fg, itemGrant(forgotten) != nil)
	}
	var sealed rememberSealed
	_ = json.Unmarshal([]byte(good), &sealed)
	changedMAC := sealed
	changedMAC.MAC = strings.Repeat("0", len(sealed.MAC))
	changedGrant := sealed
	changedGrant.Grant = json.RawMessage(strings.Replace(string(sealed.Grant), "/work/wonder", "/work/other", 1))
	short := *g
	short.Nonce = base64.RawURLEncoding.EncodeToString(make([]byte, 16))
	none := *g
	none.Nonce = ""
	alone, _ := json.Marshal(g)
	asJSON := func(v any) string { data, _ := json.Marshal(v); return string(data) }
	for _, c := range []struct {
		name, value string
		failed      bool
	}{
		{"its seal changed", asJSON(changedMAC), false},
		{"the grant changed under its seal", asJSON(changedGrant), false},
		{"a 16-byte nonce", sealedAnyway(short), false},
		{"no nonce", sealedAnyway(none), false},
		{"the grant alone", string(alone), false},
		{"the forgotten grant's own bytes", forgotten, false},
		{"one the app won't read", good, true},
	} {
		r.stopped(func() {
			r.setItem(c.value)
			r.mac.mu.Lock()
			r.mac.lookFailed = map[string]bool{rememberItem: c.failed}
			r.mac.mu.Unlock()
		})
		if in, _, _ := r.letIn(nil); in {
			t.Errorf("%s: let in without a click", c.name)
		}
		if shown := r.remembered(); shown == nil || shown["unreadable"] != true {
			t.Errorf("%s: Setup shows %v", c.name, shown)
		}
		_, said := r.ask(nil)
		if w := r.answer(said, "allow&remember=30"); w.Code != http.StatusConflict || r.item() != c.value {
			t.Errorf("%s: Remember over it: %d; the item holds %s", c.name, w.Code, r.item())
		}
	}
	again := sealedAnyway(*fg)
	r.stopped(func() {
		r.setItem(again)
		r.mac.mu.Lock()
		r.mac.lookFailed = nil
		r.mac.mu.Unlock()
	})
	if in, _, _ := r.letIn(nil); in || r.item() != "" || r.generationNow() != 2 {
		t.Errorf("the forgotten grant sealed again: let in %v, the item holds %q, the generation %d", in, r.item(), r.generationNow())
	}
	r.stopped(func() { r.setItem(good) })
	if in, _, _ := r.letIn(nil); !in {
		t.Error("the grant that counts: let in false")
	}
}

// The grant is sealed again under each new record key, as the GM's verifier is, so it still comes in after the
// restart. A rotation that starts while the book holds its own write (a forget's generation, in config.json's sealed
// part) doesn't wait on it: the reseal follows once the write is done.
func TestOnAMacTheGrantIsSealedAgainAtEachNewRecordKey(t *testing.T) {
	r := newMacRememberRig(t)
	r.remember("30")
	before, key := r.item(), recordKey()
	rotateRecords()
	if after := r.item(); slices.Equal(key, recordKey()) || after == before || itemGrant(after) == nil {
		t.Fatalf("after a new record key: a new key %v, the item resealed %v", !slices.Equal(key, recordKey()), itemGrant(after) != nil)
	}
	r.d.remember.writing.Lock()
	rotated := make(chan struct{})
	go func() {
		rotateRecords()
		close(rotated)
	}()
	select {
	case <-rotated:
	case <-time.After(5 * time.Second):
		r.d.remember.writing.Unlock()
		t.Fatal("a rotation waited on the book's own write")
	}
	if itemGrant(r.item()) != nil {
		t.Error("resealed while the book's write was under way")
	}
	r.d.remember.writing.Unlock()
	eventually(t, "the grant resealed once the book's write was done", func() bool { return itemGrant(r.item()) != nil })
	r.restart()
	if in, _, _ := r.letIn(nil); !in {
		t.Error("after two new record keys and a restart: let in false")
	}
}

// RTRMBCORE O1: a Forget whose delete the app refused holds across a restart: the tomb has the delete tried again at
// the start. Taken out of config.json's plain part by another program, the forget still holds: the generation moved on
// in its sealed part and the grant's record key was retired, so the grant left in the item counts for nothing (and
// stays until Forget, as one unreadable). A generation put back makes the part's seal not fit, so "by hand" is off at
// the start and the grant goes.
func TestOnAMacAForgetTheAppCouldntTakeHoldsAcrossARestart(t *testing.T) {
	r := newMacRememberRig(t)
	r.remember("30")
	r.mac.refusing(map[string]string{"secret-delete": "It wasn't removed."})
	if said := r.forgetFromWindow(); said["pending"] != true {
		t.Fatalf("Forget said %v", said)
	}
	if gen := r.generationNow(); gen != 2 || r.item() == "" {
		t.Fatalf("the generation %d, the item %q", gen, r.item())
	}
	r.restart()
	if in, _, _ := r.letIn(nil); in {
		t.Error("with the tomb: let in without a click")
	}
	if shown := r.remembered(); shown == nil || shown["pendingForget"] != true || r.item() == "" || r.tombNow() == nil {
		t.Errorf("with the tomb: Setup shows %v, the item %q", shown, r.item())
	}
	r.stopped(func() { editConfig(t, map[string]any{"rememberForgotten": nil}) })
	if r.tombNow() != nil {
		t.Fatal("the tomb is still read")
	}
	if in, _, _ := r.letIn(nil); in {
		t.Error("with the tomb taken out: let in without a click")
	}
	if shown := r.remembered(); shown == nil || shown["unreadable"] != true || r.item() == "" {
		t.Errorf("with the tomb taken out: Setup shows %v, the item %q", shown, r.item())
	}
	r.mac.refusing(nil)
	if said := r.forgetFromWindow(); said["pending"] != false || r.item() != "" {
		t.Errorf("Forget of what's left: %v, the item %q", said, r.item())
	}

	r.remember("30")
	kept := r.item()
	keptAt := itemGrant(kept).Generation
	r.forgetFromWindow()
	r.stopped(func() {
		r.setItem(kept)
		editConfig(t, map[string]any{"rememberGeneration": keptAt})
	})
	r.d.mu.Lock()
	byHand := r.d.config.GMByHand
	r.d.mu.Unlock()
	if _, said := r.ask(nil); byHand || said["remembered"] == true || r.item() != "" {
		t.Errorf("with the generation put back: by hand %v, the login told %v, the item %q", byHand, said, r.item())
	}
}

// RTRMBWIN O9: a Forget while the records' key can't be read writes nothing to config.json (no tomb, no generation).
// The store's delete needs no key, so it's asked all the same (RTRMBMACSTORE N1): here the app refuses it (its
// keychain locked), so the Forget says it's unrecorded and waits for the unlock, and each flush asks the delete again;
// once Setup's reset makes a new key the item goes. A start in that state isn't taken for a forget ("by hand" is off
// only as the safe default). A restart before the reset or an unlock, with the keychain unlocked, finds the grant as it
// was: it counts again, as the Forget's answer said it might.
func TestOnAMacAForgetWhileTheRecordsAreHeldIsKeptUntilTheyCanBeWritten(t *testing.T) {
	r := newMacRememberRig(t)
	r.remember("30")
	value := r.item()
	held := func() {
		r.stopped(func() {
			r.mac.mu.Lock()
			r.mac.recordLook = "unreadable"
			r.mac.mu.Unlock()
		})
		if !recordsHeldOnly() {
			t.Fatalf("the records' state: %q", recordsState())
		}
	}
	held()
	if shown := r.remembered(); shown == nil || shown["unreadable"] != true || shown["pendingForget"] != false {
		t.Errorf("a held start: Setup shows %v", shown)
	}
	r.mac.refusing(map[string]string{"secret-delete": "The keychain is locked."})
	said := r.forgetFromWindow()
	if said["pending"] != true || said["unrecorded"] != true || !strings.Contains(said["said"].(string), rememberForgetHeld) {
		t.Errorf("Forget while held said %v", said)
	}
	if shown := r.remembered(); shown == nil || shown["said"] != rememberForgetHeld {
		t.Errorf("Forget while held: Setup's row %v", shown)
	}
	asked := r.deletes()
	if r.d.remember.flush() || asked == 0 || r.deletes() <= asked || r.item() != value || !r.d.remember.unrecorded() || r.tombNow() != nil {
		t.Errorf("a flush while held: deletes %d then %d, the item kept %v, unrecorded %v, the tomb %v", asked, r.deletes(),
			r.item() == value, r.d.remember.unrecorded(), r.tombNow())
	}
	r.mac.refusing(nil)
	r.d.mu.Lock()
	err := r.d.resetRecords()
	r.d.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	eventually(t, "the held Forget taken out after the reset", func() bool { return r.item() == "" && !r.d.remember.unrecorded() })

	r.mac.mu.Lock()
	r.mac.recordLook = ""
	r.mac.mu.Unlock()
	r.restart()
	if code, _, body := fromPage(t, r.d, http.MethodPost, "/setup/gm/by-hand?enabled=1", nil); code != http.StatusOK {
		t.Fatalf("by hand on after the reset: %d %s", code, body)
	}
	r.remember("30")
	held()
	r.mac.refusing(map[string]string{"secret-delete": "The keychain is locked."})
	if said := r.forgetFromWindow(); said["unrecorded"] != true {
		t.Fatalf("Forget while held said %v", said)
	}
	r.stopped(func() {
		r.mac.mu.Lock()
		r.mac.recordLook = ""
		r.mac.mu.Unlock()
	})
	r.mac.refusing(nil)
	if in, _, _ := r.letIn(nil); !in {
		t.Error("a restart with the keychain unlocked before any reset or unlock: the grant doesn't count (the unrecorded Forget's words say it may)")
	}
}

// RTRMBMACSTORE N1: a Forget made while the records are held is still taken to the Keychain, though nothing can be
// written to config.json: with the app taking the delete (the keychain unlocked since the start, say), the Forget is
// done at once, and the restart Setup advises ("unlock the keychain and restart") brings nothing back.
func TestOnAMacAForgetWhileHeldIsTakenToTheKeychainAtOnce(t *testing.T) {
	r := newMacRememberRig(t)
	r.remember("30")
	generation := r.generationNow()
	r.stopped(func() {
		r.mac.mu.Lock()
		r.mac.recordLook = "unreadable"
		r.mac.mu.Unlock()
	})
	if !recordsHeldOnly() {
		t.Fatalf("not held: %q", recordsState())
	}
	said := r.forgetFromWindow()
	if said["pending"] != false || said["unrecorded"] != false || r.deletes() == 0 || r.item() != "" {
		t.Errorf("Forget while held: said %v, deletes %d, the item left %v", said, r.deletes(), r.item() != "")
	}
	if shown := r.remembered(); shown != nil {
		t.Errorf("Forget while held: Setup's row %v", shown)
	}
	if r.generationNow() != generation || r.tombNow() != nil {
		t.Errorf("Forget while held wrote config.json: the generation %d (was %d), the tomb %v", r.generationNow(), generation, r.tombNow())
	}
	r.stopped(func() {
		r.mac.mu.Lock()
		r.mac.recordLook = ""
		r.mac.mu.Unlock()
	})
	if in, _, _ := r.letIn(nil); in {
		t.Error("the restart with the keychain unlocked: the forgotten grant let in without a click")
	}
}

// RTRMBMACSTORE N1: a Forget the app couldn't take while the records are held (its keychain locked) is asked again
// at the next unlock the app reports, before any restart: not before it, and the Setup row's words say so meanwhile.
func TestOnAMacAHeldForgetIsTakenOutAtTheNextUnlock(t *testing.T) {
	saved := rememberUnlockPoll
	rememberUnlockPoll = 10 * time.Millisecond
	t.Cleanup(func() { rememberUnlockPoll = saved })
	r := newMacRememberRig(t)
	r.remember("30")
	r.mac.refusing(map[string]string{"secret-delete": "The keychain is locked."})
	r.stopped(func() {
		r.mac.mu.Lock()
		r.mac.recordLook = "unreadable"
		r.mac.mu.Unlock()
	})
	presences := func() int {
		return len(slices.DeleteFunc(r.mac.actions(), func(action string) bool { return action != "presence" }))
	}
	if presences() != 0 {
		t.Error("the app was asked where you are with no Forget waiting")
	}
	said := r.forgetFromWindow()
	if said["pending"] != true || said["unrecorded"] != true || !strings.Contains(said["said"].(string), rememberForgetHeld) {
		t.Fatalf("Forget while held and locked said %v", said)
	}
	eventually(t, "the app asked how many unlocks it has seen", func() bool { return presences() >= 2 })

	// The keychain would take the delete now, but no unlock was seen: nothing is asked until one is.
	r.mac.refusing(nil)
	from := presences()
	eventually(t, "a few more looks", func() bool { return presences() >= from+5 })
	if r.item() == "" || !r.d.remember.unrecorded() {
		t.Errorf("taken out with no unlock seen: the item gone %v, unrecorded %v", r.item() == "", r.d.remember.unrecorded())
	}
	r.mac.mu.Lock()
	r.mac.presence.Unlocks++
	r.mac.mu.Unlock()
	eventually(t, "the Forget taken out at the unlock", func() bool { return r.item() == "" && !r.d.remember.unrecorded() })
	if shown := r.remembered(); shown != nil {
		t.Errorf("after the unlock: Setup's row %v", shown)
	}
	r.stopped(func() {
		r.mac.mu.Lock()
		r.mac.recordLook = ""
		r.mac.mu.Unlock()
	})
	if in, _, _ := r.letIn(nil); in {
		t.Error("the restart after the unlock: the forgotten grant let in without a click")
	}
}

// RTRMBMACSTORE N2: a generation another program wrote into config.json is dropped with the security settings' safe
// defaults, so it's never sealed at the next save; and a generation already at the largest there is (sealed by the
// core itself, the only way past that) is never moved on by overflowing: the Forget stays pending and unrecorded.
func TestOnAMacAPlantedGenerationNeverStopsAForgetsAdvance(t *testing.T) {
	r := newMacRememberRig(t)
	r.stopped(func() { editConfig(t, map[string]any{"rememberGeneration": int64(math.MaxInt)}) })
	if code, _, body := fromPage(t, r.d, http.MethodPost, "/setup/gm/by-hand?enabled=1", nil); code != http.StatusOK {
		t.Fatalf("by hand on again: %d %s", code, body)
	}
	if got := r.generationNow(); got != 0 {
		t.Errorf("a generation written by another program, kept through the safe defaults: %d", got)
	}
	r.restart()
	r.remember("30")
	key := recordKey()
	r.mac.refusing(map[string]string{"secret-delete": "It wasn't removed."})
	said := r.forgetFromWindow()
	r.mac.refusing(nil)
	if said["pending"] != true || r.generationNow() < 2 || slices.Equal(key, recordKey()) {
		t.Errorf("Forget after the planted generation: said %v, the generation %d, the record key rotated %v", said,
			r.generationNow(), !slices.Equal(key, recordKey()))
	}
	r.stopped(func() { editConfig(t, map[string]any{"rememberForgotten": nil}) })
	if in, _, _ := r.letIn(nil); in {
		t.Error("the tomb taken out by another program: the forgotten grant let in without a click")
	}
	r.forgetFromWindow() // the old item, unreadable under the key rotated since, goes

	// At the largest generation, sealed: no forget can move past it, so none is recorded, never one wrapped around.
	r.d.mu.Lock()
	r.d.config.RememberGeneration = math.MaxInt
	err := r.d.config.saveChecked()
	r.d.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	r.restart()
	r.remember("30")
	r.mac.refusing(map[string]string{"secret-delete": "It wasn't removed."})
	said = r.forgetFromWindow()
	r.mac.refusing(nil)
	if said["pending"] != true || said["unrecorded"] != true || r.generationNow() != math.MaxInt || r.tombNow() != nil {
		t.Errorf("Forget at the largest generation: said %v, the generation %d, the tomb %v", said, r.generationNow(), r.tombNow())
	}
	if r.d.remember.flush() || !r.d.remember.unrecorded() || r.item() != "" {
		t.Errorf("a flush at the largest generation: unrecorded %v, the item gone %v", r.d.remember.unrecorded(), r.item() == "")
	}
}

// RTRMBMACSTORE O2: config.json's tomb is never "kept" while the records' key can't be read, no more than its
// generation: each refuses, and config.json is as it was.
func TestOnAMacNeitherTheTombNorTheGenerationIsKeptWhileHeld(t *testing.T) {
	r := newMacRememberRig(t)
	r.stopped(func() {
		r.mac.mu.Lock()
		r.mac.recordLook = "unreadable"
		r.mac.mu.Unlock()
	})
	if !recordsHeldOnly() {
		t.Fatalf("not held: %q", recordsState())
	}
	before, err := os.ReadFile(configFile)
	if err != nil {
		t.Fatal(err)
	}
	tombs := r.d.rememberTombs()
	if err := tombs.write(&rememberTomb{ID: "held", Generation: 3, At: 1}); !errors.Is(err, errRecordsHeld) {
		t.Errorf("the tomb written while held: %v", err)
	}
	if err := tombs.setGeneration(5); !errors.Is(err, errRecordsHeld) {
		t.Errorf("the generation written while held: %v", err)
	}
	after, err := os.ReadFile(configFile)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) || r.tombNow() != nil || r.generationNow() == 5 {
		t.Errorf("config.json changed while held: the tomb %v, the generation %d", r.tombNow(), r.generationNow())
	}
}

// RTRMBMACSTORE O1: a Forget whose new record key couldn't be made (a keychain locked mid-run) says so, since a whole
// copy of config.json from before it would still fit at the next start.
func TestOnAMacAForgetWhoseNewKeyCouldntBeMadeSaysSo(t *testing.T) {
	r := newMacRememberRig(t)
	r.remember("30")
	r.mac.refusing(map[string]string{"secret-delete": "It wasn't removed.", "record-key-add": "No."})
	said := r.forgetFromWindow()
	r.mac.refusing(nil)
	if !recordsStale() || !strings.Contains(said["said"].(string), rememberForgetStale) {
		t.Errorf("a Forget whose rotation is stale (%v) said %v", recordsStale(), said)
	}
	r.restart()
	r.remember("30")
	if said := r.forgetFromWindow(); strings.Contains(said["said"].(string), rememberForgetStale) {
		t.Errorf("a Forget whose rotation went through said %v", said)
	}
}

// Nothing prompts, and the item is this Mac's alone: RememberedGM (GMIdentity.swift) reads and removes with
// kSecUseAuthenticationUIFail, adds with kSecAttrAccessibleAfterFirstUnlockThisDeviceOnly, and goes through
// Keychain's sealed calls only (RememberedGMTests checks the same on the Studio).
func TestOnAMacTheRememberedItemNeverPrompts(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "Sources", "AgentDeck", "GMIdentity.swift"))
	if err != nil {
		t.Fatal(err)
	}
	src := string(data)
	start := strings.Index(src, "struct RememberedGM {")
	end := strings.Index(src[max(start, 0):], "\n}\n")
	if start < 0 || end < 0 {
		t.Fatal("GMIdentity.swift has no RememberedGM")
	}
	body := src[start : start+end]
	for _, want := range []string{`static let account = "remembered-gm"`, "static let service = GMKeychain.service",
		"asked[kSecUseAuthenticationUI as String] = kSecUseAuthenticationUIFail", "var query = asked",
		"Keychain.delete(asked,", "kSecAttrAccessibleAfterFirstUnlockThisDeviceOnly", "Keychain.add(item,"} {
		if !strings.Contains(body, want) {
			t.Errorf("RememberedGM doesn't hold %q", want)
		}
	}
	if regexp.MustCompile(`\bSec(Item(CopyMatching|Add|Update|Delete)|Keychain\w*)\s*\(`).MatchString(body) || strings.Contains(body, "root: true") {
		t.Error("RememberedGM asks the Keychain past Keychain's sealed calls")
	}
}

// The Mac's store is on as this version ships, read from gmremembermacstore_darwin.go itself: rememberLive is declared
// true (TestOnWindowsTheRememberStoreIsOnWithItsUI checks no file sets it), and rememberStoreOf gives no store while
// it's off, or without the app; no other file makes the app's item a store; the local database rule is on with it,
// and no program file sets it; and the UI it's on for is in the pages.
func TestOnAMacTheRememberStoreIsOnWithItsUI(t *testing.T) {
	file, err := parser.ParseFile(token.NewFileSet(), "gmremembermacstore_darwin.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	declared, gated := "", false
	for _, decl := range file.Decls {
		switch decl := decl.(type) {
		case *ast.GenDecl:
			for _, spec := range decl.Specs {
				if v, ok := spec.(*ast.ValueSpec); ok && len(v.Names) == 1 && v.Names[0].Name == "rememberLive" && len(v.Values) == 1 {
					declared = decl.Tok.String() + " " + types.ExprString(v.Values[0])
				}
			}
		case *ast.FuncDecl:
			if decl.Name.Name != "rememberStoreOf" || decl.Body == nil || len(decl.Body.List) == 0 {
				continue
			}
			first, ok := decl.Body.List[0].(*ast.IfStmt)
			if !ok || first.Init != nil || len(first.Body.List) != 1 {
				continue
			}
			none, returns := first.Body.List[0].(*ast.ReturnStmt)
			gated = types.ExprString(first.Cond) == "!rememberLive || h == nil" && returns && len(none.Results) == 1 &&
				types.ExprString(none.Results[0]) == "noRememberStore{}"
		}
	}
	if declared != "var true" {
		t.Errorf("gmremembermacstore_darwin.go declares rememberLive as %q: the Mac's store is on since the final combine", declared)
	}
	if !gated {
		t.Error("gmremembermacstore_darwin.go's rememberStoreOf doesn't start by giving no store while rememberLive is off")
	}
	// Only rememberStoreOf, behind that gate, makes the app's item a store (RTRMBMACSTORE O5).
	sources, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	// And the local database rule with it (RTRMBMACASK ruling (a), RTRMBFINAL N3): declared as the Mac's, on here on a
	// Mac, and set by no program file (the rows alone turn it on elsewhere).
	minds := ""
	for name, src := range parsedSources(t, sources) {
		ast.Inspect(src, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.CallExpr:
				if types.ExprString(n.Fun) == "newMacRememberStore" && name != "gmremembermacstore_darwin.go" {
					t.Errorf("%s makes the Mac app's item a store outside rememberStoreOf's gate", name)
				}
			case *ast.ValueSpec:
				if len(n.Names) == 1 && n.Names[0].Name == "rememberMindsTheDatabase" && len(n.Values) == 1 {
					minds = name + ": " + types.ExprString(n.Values[0])
				}
			case *ast.AssignStmt:
				for _, lhs := range n.Lhs {
					if types.ExprString(lhs) == "rememberMindsTheDatabase" {
						t.Errorf("%s sets rememberMindsTheDatabase: the database rule is the Mac's as it ships", name)
					}
				}
			case *ast.UnaryExpr:
				if n.Op == token.AND && types.ExprString(n.X) == "rememberMindsTheDatabase" {
					t.Errorf("%s takes rememberMindsTheDatabase's address: the database rule is the Mac's as it ships", name)
				}
			}
			return true
		})
	}
	if minds != `gmremember.go: runtime.GOOS == "darwin"` {
		t.Errorf("rememberMindsTheDatabase is declared as %q: the local database rule is the Mac's", minds)
	}
	if runtime.GOOS == "darwin" && !rememberMindsTheDatabase {
		t.Error("on a Mac rememberMindsTheDatabase is off: Remember would let a login in while a hire can reach your local database")
	}
	rememberUIShips(t)
}

// parsedSources is each program file of sources (no test file), parsed, by its name.
func parsedSources(t *testing.T, sources []string) map[string]*ast.File {
	t.Helper()
	parsed := map[string]*ast.File{}
	for _, name := range sources {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		src, err := parser.ParseFile(token.NewFileSet(), name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		parsed[name] = src
	}
	return parsed
}

// A tomb another program wrote in config.json's plain part, at the largest generation, breaks no seal and moves no
// generation: a later Forget whose delete the app refused still moves the sealed generation past the grant, so after a
// restart its login gets a click (RTRMBFINAL N2).
func TestOnAMacAPlantedTombNeverStopsAForgetsAdvance(t *testing.T) {
	r := newMacRememberRig(t)
	r.stopped(func() {
		editConfig(t, map[string]any{"rememberForgotten": map[string]any{"generation": int64(math.MaxInt), "at": 1}})
	})
	// The start's own pending forget, the tomb's, can't name a generation past the sealed one either (MN2b).
	r.d.remember.mu.Lock()
	forgot, current := r.d.remember.forgot.Generation, r.d.remember.current
	r.d.remember.mu.Unlock()
	if forgot > current {
		t.Errorf("the start's pending forget is at the planted tomb's generation %d, past the sealed %d", forgot, current)
	}
	r.remember("30")
	r.d.remember.mu.Lock()
	generation := r.d.remember.generation
	r.d.remember.mu.Unlock()
	if generation == math.MaxInt {
		t.Error("the planted tomb's generation is the book's")
	}
	before := r.generationNow()
	r.mac.refusing(map[string]string{"secret-delete": "It wasn't removed."})
	said := r.forgetFromWindow()
	r.mac.refusing(nil)
	if r.generationNow() <= before || said["unrecorded"] != false || r.item() == "" {
		t.Errorf("Forget, the delete refused: the sealed generation %d (was %d), said %v, the item kept %v", r.generationNow(),
			before, said, r.item() != "")
	}
	r.restart()
	r.fresh()
	if in, _, _ := r.letIn(nil); in {
		t.Error("after a restart the forgotten grant was let in without a click")
	}
}
