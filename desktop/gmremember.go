package desktop

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"log"
	"math"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"

	"github.com/Sauzze/smolcorp/internal/gm"
)

// "Remember this General Manager" (FXGMREMEMBER, design DSGMREMEMBER; this is its core, RMB-CORE). Ticked at the
// owner's Allow of `smolcorp gm login`, Smolcorp keeps a grant, never a token: this exact command, folder, Claude
// folder and smolcorp program may be let in without a click until then. A matching ask is settled at once through
// the Allow's own path (gmKeyHeld, under gmHiring), so the GM gets a new token and the office says so. What matches is
// what the system read of the asker (askerFacts), byte for byte; its own claims only stop it. Never while "by hand" is
// off, the records' key held, a GM hired, or a GM started by hand still runs (byHandLive), and at most
// rememberAutosMost a run. Kept only in the system's store, never a file: Windows' Credential Manager (RMB-WIN,
// gmrememberwin.go), where the asker is read too (askerfacts_windows.go), on since RMB-UI (rememberLive) gave it
// Setup's row, the office's line and their Forget; and the Mac app's own Keychain item, sealed (RMB-MAC-STORE,
// gmremembermacstore.go), where macOS reads the asker (RMB-MAC-ASK, gmremembermac.go), off until the final combine
// (its own rememberLive); none on Linux, so every ask there is still a click.
// Forget, "by hand" off and any GM hire or fire drop it.

// rememberGrant is the grant, as the store keeps it.
type rememberGrant struct {
	V         int      `json:"v"`
	ID        string   `json:"id"`
	Nonce     string   `json:"nonce"` // random: the Mac's store seals it (RMB-MAC-STORE)
	Argv      []string `json:"argv"`  // the command `smolcorp gm login` starts (gm.LoginCommand), as the system read it
	Resume    string   `json:"resume"`
	Folder    string   `json:"folder"`
	ConfigDir string   `json:"configDir"` // CLAUDE_CONFIG_DIR, "" when unset
	CLI       string   `json:"cli"`       // the smolcorp program's identity, as the system's reader says it
	Created   int64    `json:"created"`   // milliseconds since 1970, as the rest
	Expires   int64    `json:"expires"`
	// Generation goes up with each grant made; LastUsed is the last time it let a GM in.
	Generation int   `json:"generation"`
	LastUsed   int64 `json:"lastUsed"`
}

// rememberVersion is the record's v.
const rememberVersion = 1

// rememberStore is where the grant is kept between runs: read gives nil and no error with none kept.
type rememberStore interface {
	read() (*rememberGrant, error)
	write(rememberGrant) error
	remove() error
}

// errRememberUnavailable: this computer has no store for it, so nothing is remembered.
var errRememberUnavailable = errors.New("no store here keeps a remembered General Manager")

// noRememberStore is a computer with none: Linux, a Mac without its app (rememberStoreOf), and a test binary on
// Windows (rememberStoreHere). There is no file in its place, ever.
type noRememberStore struct{}

func (noRememberStore) read() (*rememberGrant, error) { return nil, errRememberUnavailable }
func (noRememberStore) write(rememberGrant) error     { return errRememberUnavailable }
func (noRememberStore) remove() error                 { return errRememberUnavailable }

// rememberStoreFor is the store under the Mac app h (rememberStoreOf: its Keychain item, RMB-MAC-STORE), or this
// system's own (rememberStoreHere: Windows' Credential Manager, RMB-WIN; none on Linux). A variable, for the tests'
// fake. A forget outlives a restart: a delete the store couldn't take leaves a tombstone in config.json
// (rememberTomb), and a grant it names never counts after a restart; on a Mac each forget also moves on the
// generation config.json's sealed part holds (rememberBook.advance).
var rememberStoreFor = rememberStoreOf

// rememberTomb is a forget the store hadn't taken yet (RTRMBCORE O1), kept in config.json until a delete goes through:
// the forgotten grant's ID ("" when none was read), its generation and when. A grant read at a start with that ID, a
// generation at or below it, or made at or before then never counts: it's unreadable, and its delete is tried again.
// On Windows config.json can be written by any program of the owner's, as the Credential Manager can (design §3.5):
// this fails closed on the owner's own forget, and protects nothing from a program that means harm.
type rememberTomb struct {
	ID         string `json:"id,omitempty"`
	Generation int    `json:"generation"`
	At         int64  `json:"at"`
}

// with is t never weaker than kept, a tomb kept already (RTRMBWIN N1): the highest generation, the latest time, and
// the ID of the newer of the two (the higher generation's, t's on a tie), or the other's where that one has none. An
// ID dropped so names a grant of a generation at or below its own tomb's, which the merged generation still names.
func (t rememberTomb) with(kept *rememberTomb) rememberTomb {
	if kept == nil {
		return t
	}
	merged := rememberTomb{ID: t.ID, Generation: max(t.Generation, kept.Generation), At: max(t.At, kept.At)}
	if kept.ID != "" && (kept.Generation > t.Generation || t.ID == "") {
		merged.ID = kept.ID
	}
	return merged
}

// buries is whether t names g, so g was forgotten.
func (t *rememberTomb) buries(g *rememberGrant) bool {
	return t != nil && g != nil && (t.ID != "" && g.ID == t.ID || g.Generation <= t.Generation || g.Created <= t.At)
}

// rememberTombs is where a tomb is kept: the deck's config.json (Deck.rememberTombs). Unset, none is. generation and
// setGeneration are the grants' generation in its sealed part, which only a store that seals reads (the Mac's): unset,
// it's 0 and can't be moved on, so no grant counts there.
type rememberTombs struct {
	read          func() *rememberTomb
	write         func(*rememberTomb) error
	generation    func() int
	setGeneration func(int) error
}

// At most rememberAutosMost logins a run come in without a click; a GM started by hand still runs while its token was
// given less than rememberGivenLately ago, or signed a request less than rememberSignedLately ago.
const (
	rememberAutosMost    = 3
	rememberGivenLately  = 2 * time.Minute
	rememberSignedLately = 10 * time.Minute
)

// rememberClock is the time those rules and a grant's expiry are read by: a variable, for the tests.
var rememberClock = time.Now

// rememberBook is the grant in memory, read once as the core starts, and its store's writes. Its own lock, taken
// after d.mu, never before it; the store is called with neither held, under writing alone.
type rememberBook struct {
	store   rememberStore
	writing sync.Mutex // held through each call to the store
	mu      sync.Mutex
	grant   *rememberGrant // the grant, nil for none
	// none: no store here. unreadable: the read at the start failed, so no grant counts this run and nothing is
	// written over it. pending: a forget the store hasn't taken yet, so none counts either.
	none, unreadable, pending bool
	generation, autos         int
	epoch                     int // up at each forget, so a let-in started before it gives nothing
	// tombs keeps a pending forget across a restart; forgot is its tomb. Under writing: wrote is the book's own copy
	// of the tomb config.json last took (a write that went through, or the one read at the start), nil for none; and
	// tombKept whether config.json may hold one, on disk or in the deck's memory (a write tried and not yet taken back).
	// forgetting: the pending forget has something to take out (a grant, one unreadable, or a keep under way), so its
	// tomb is written before the store's delete (RTRMBWIN O1); keeping: a keep is under way. tombLost: the last tomb
	// couldn't be written, so a restart before the delete loses the forget (RTRMBWIN O8).
	tombs               rememberTombs
	forgot              rememberTomb
	wrote               *rememberTomb
	tombKept            bool
	forgetting, keeping bool
	tombLost            bool
	// generations: the store seals what it keeps (a Mac's), so a grant counts only at the generation config.json's
	// sealed part holds, current (design §3.5): a grant is made at it, and each forget moves it past the grant
	// forgotten before the store's delete, so that grant, still there after a delete that failed or put back since,
	// never counts after a restart, whatever the tomb's plain field says (RTRMBCORE O1). current is under writing.
	generations bool
	current     int
	// lastLetIn is this run's last login let in without a click, for the office's line and Setup's row (rememberLetIn).
	lastLetIn *rememberLetIn
}

// rememberLetIn is a login let in without a click: the grant's ID, when, the office's words for it, and, where the
// system said them (Windows), the programs it was started from, the smolcorp program first. In memory alone.
type rememberLetIn struct {
	id   string
	at   int64
	said string
	from []string
}

func newRememberBook(store rememberStore, tombs rememberTombs) *rememberBook {
	b := &rememberBook{store: store, tombs: tombs}
	_, b.generations = store.(sealedRememberStore)
	grant, err := store.read()
	switch {
	case errors.Is(err, errRememberUnavailable):
		b.none = true
	case err != nil:
		b.unreadable = true
	case grant != nil && grant.V == rememberVersion:
		b.grant, b.generation = grant, grant.Generation
		// One whose span isn't one the window gives counts for nothing, and isn't written over: anything may have
		// written it (on Windows, any program of the owner's can).
		b.unreadable = !grant.spanKept()
	}
	sealedGeneration := b.generation // the store's own, sealed where it seals: not the tomb's plain field
	if tomb := tombs.load(); tomb != nil && !b.none {
		// A forget the store hadn't taken by the last run's end: what it named never counts, and goes now.
		b.tombKept, b.wrote, b.forgot, b.generation = true, tomb, *tomb, max(b.generation, tomb.Generation)
		if b.grant == nil || tomb.buries(b.grant) {
			b.unreadable = b.unreadable || b.grant != nil
			b.grant, b.pending, b.forgetting = nil, true, true
		}
	}
	if b.generations && !b.none {
		b.current = max(tombs.generationNow(), 1)
		// The generation a forget moves past is the sealed one alone, config.json's (or a sealed grant's ahead of it):
		// the tomb is in config.json's plain part, so its generation may bury a grant (that only forgets more), never
		// push the generation (RTRMBFINAL N2). One at math.MaxInt would stop every later forget's advance (bury) with
		// no seal broken.
		b.generation = max(b.current, sealedGeneration)
		b.forgot.Generation = min(b.forgot.Generation, b.current)
		if b.grant != nil && b.grant.Generation != b.current {
			// Not at the generation that counts: made before a forget whose delete didn't go through, or put back since.
			// It's forgotten, and goes now (the generation moves on past it only if it was ahead).
			b.forgot = rememberTomb{ID: b.grant.ID, Generation: b.grant.Generation, At: b.grant.Created}.with(&b.forgot)
			b.grant, b.pending, b.forgetting = nil, true, true
		}
	}
	return b
}

func (t rememberTombs) generationNow() int {
	if t.generation == nil {
		return 0
	}
	return t.generation()
}

// advance moves the generation config.json's sealed part holds on to n where the store seals (generations), never
// back. Under writing. A write that failed is tried again at the next forget's. bury never asks past math.MaxInt.
func (b *rememberBook) advance(n int) {
	if !b.generations || n <= b.current || b.tombs.setGeneration == nil {
		return
	}
	if b.tombs.setGeneration(n) == nil {
		b.current = n
	}
}

// reseal writes the grant again, sealed under the record key of the moment: a step of each rotation (records.go), so
// it still fits at the next start, as the GM's verifier does (gmTokenKeeper.reseal). Nothing over one unreadable or
// forgotten. A rotation can start under a write of the book's own (a forget's generation, in config.json's sealed
// part), so while writing is held the reseal runs once it's let go, never waited for here.
func (b *rememberBook) reseal() error {
	if b == nil || !b.generations {
		return nil
	}
	if !b.writing.TryLock() {
		go func() {
			b.writing.Lock()
			defer b.writing.Unlock()
			_ = b.resealHeld()
		}()
		return nil
	}
	defer b.writing.Unlock()
	return b.resealHeld()
}

// resealHeld is reseal's write. Under writing.
func (b *rememberBook) resealHeld() error {
	b.mu.Lock()
	if b.grant == nil || b.unreadable || b.pending {
		b.mu.Unlock()
		return nil
	}
	g := *b.grant
	b.mu.Unlock()
	return b.store.write(g)
}

func (t rememberTombs) load() *rememberTomb {
	if t.read == nil {
		return nil
	}
	return t.read()
}

// bury keeps t in config.json, merged with the tomb kept there so it never weakens it (rememberTomb.with), or takes
// that tomb away for nil. It isn't written again only when the merge is the very tomb this book last wrote and saw
// taken (wrote): never by what the deck's config holds in memory, which a write sets before it fails, so a write that
// failed is tried again at each flush (RTRMBCOMBINE N1). Under writing. False when the forget can't be recorded at all:
// a generation already at the largest there is, which no forget can move past (RTRMBMACSTORE N2), so nothing is
// written, and the forget stays pending and unrecorded, as when config.json refuses it.
func (b *rememberBook) bury(t *rememberTomb) bool {
	if t != nil {
		if b.generations && t.Generation >= math.MaxInt {
			b.mu.Lock()
			b.tombLost = true
			b.mu.Unlock()
			return false
		}
		// On a Mac the forget is sealed first: no grant up to the one forgotten counts after a restart.
		b.advance(t.Generation + 1)
	}
	if b.tombs.write == nil || t == nil && !b.tombKept {
		return true
	}
	if t != nil {
		merged := t.with(b.tombs.load())
		if b.wrote != nil && *b.wrote == merged {
			return true
		}
		t = &merged
	}
	err := b.tombs.write(t)
	b.tombKept = t != nil || err != nil
	if err == nil {
		b.wrote = t
	}
	b.mu.Lock()
	b.tombLost = t != nil && err != nil
	b.mu.Unlock()
	return true
}

// takeOut deletes what the store holds, under writing. With something to forget (ahead), forgot's tomb is kept in
// config.json first, so a stop between the two still leaves the forget for the next start (RTRMBWIN O1); with
// nothing, no config.json is written unless the store refuses. Done, the tomb goes; refused or timed out, it stays.
// One that can't be recorded at all (bury false) is still asked of the store, a revocation that lasts, and stays
// pending all the same.
func (b *rememberBook) takeOut(forgot rememberTomb, ahead bool) bool {
	recorded := !ahead || b.bury(&forgot)
	if b.store.remove() != nil {
		b.bury(&forgot)
		return false
	}
	if !recorded {
		return false
	}
	b.bury(nil)
	return true
}

// rememberSpans are the only spans a grant may have, from its making to its expiry: the window's 7, 30 or 90 days.
var rememberSpans = []int64{7 * 24 * time.Hour.Milliseconds(), 30 * 24 * time.Hour.Milliseconds(), 90 * 24 * time.Hour.Milliseconds()}

// spanKept is whether g runs exactly 7, 30 or 90 days from its making.
func (g rememberGrant) spanKept() bool { return slices.Contains(rememberSpans, g.Expires-g.Created) }

// counting is the grant that counts now, with the epoch it was read at.
func (b *rememberBook) counting() (rememberGrant, int, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.grant == nil || b.unreadable || b.pending || recordsHeldOnly() {
		return rememberGrant{}, 0, false
	}
	return *b.grant, b.epoch, true
}

// reserve takes one of the run's rememberAutosMost let-ins for grant id read at epoch, before anything changes: past
// the cap, or with the grant forgotten since, it says no, and the login is a plain click with the token untouched.
// A let-in that doesn't happen after all gives its place back (giveBack).
func (b *rememberBook) reserve(id string, epoch int) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.still(id, epoch) || b.autos >= rememberAutosMost {
		return false
	}
	b.autos++
	return true
}

func (b *rememberBook) giveBack() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.autos--
}

// letIn is whether grant id read at epoch still lets its GM in once the new token is made: none forgot it meanwhile.
// Called under d.mu.
func (b *rememberBook) letIn(id string, epoch int) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.still(id, epoch)
}

// still is whether grant id read at epoch is still the one that counts. The caller holds b.mu.
func (b *rememberBook) still(id string, epoch int) bool {
	return b.epoch == epoch && b.grant != nil && b.grant.ID == id && !b.pending && !b.unreadable
}

// distrust takes grant id as unreadable for the rest of the run: it counts for nothing and isn't written over.
func (b *rememberBook) distrust(id string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.grant != nil && b.grant.ID == id {
		b.unreadable = true
	}
}

// cantKeep is why a new grant can't be kept now, "" if it can.
func (b *rememberBook) cantKeep() string {
	if b == nil {
		return rememberNoStore
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	switch {
	case b.none:
		return rememberNoStore
	case b.unreadable:
		return rememberUnreadable
	case recordsHeldOnly():
		return recordsHeldAnswer
	}
	return ""
}

// errRememberForgotten: a forget came while the grant was being written, and won.
var errRememberForgotten = errors.New("forgotten while it was kept")

// keep writes g to the store, in place of any grant, one generation up; it counts once the store has it. A forget
// meanwhile (Forget, a GM hired or fired, "by hand" off) wins: g is taken out of the store again here, before the
// writing lock goes, whether or not that forget's own delete ever runs; one the store refuses stays pending.
func (b *rememberBook) keep(g rememberGrant) error {
	b.writing.Lock()
	defer b.writing.Unlock()
	b.mu.Lock()
	epoch := b.epoch
	g.Generation = b.generation + 1
	if b.generations {
		g.Generation = b.current // the one that counts, which only a forget moves on
	}
	b.keeping = true
	b.mu.Unlock()
	defer func() {
		b.mu.Lock()
		b.keeping = false
		b.mu.Unlock()
	}()
	gone := rememberTomb{ID: g.ID, Generation: g.Generation, At: rememberClock().UnixMilli()}
	if err := b.store.write(g); err != nil {
		if errors.Is(err, errRememberTimeout) {
			// The write may still land: what the store holds isn't known, so nothing counts, and it's taken out once it
			// can be (O5), even after a restart. A forget pending already is folded in, never written over.
			b.mu.Lock()
			if b.pending {
				gone = gone.with(&b.forgot)
			}
			b.epoch, b.generation = b.epoch+1, max(b.generation, g.Generation)
			b.grant, b.pending, b.forgetting, b.forgot = nil, true, true, gone
			b.mu.Unlock()
			b.bury(&gone)
		}
		return err
	}
	b.mu.Lock()
	b.generation = max(b.generation, g.Generation)
	if b.epoch == epoch {
		b.grant, b.pending, b.forgetting = &g, false, false
		b.mu.Unlock()
		b.bury(nil) // the write replaced whatever a tomb named
		return nil
	}
	// A forget came meanwhile: the grant just written is folded into it (RTRMBWIN N1), so the tomb that forget leaves
	// names this grant by its ID and generation, whatever the clock did since.
	b.forgot = gone.with(&b.forgot)
	forgot := b.forgot
	b.forgetting = true
	b.mu.Unlock()
	removed := b.takeOut(forgot, true)
	b.mu.Lock()
	defer b.mu.Unlock()
	if removed {
		// the store holds none now, whatever the forget's own delete finds
		b.pending, b.unreadable, b.forgetting = false, false, false
	} else {
		b.pending = true
	}
	return errRememberForgotten
}

// used notes that grant id let a GM in at: its lastUsed, never its expiry.
func (b *rememberBook) used(id string, at time.Time) {
	b.writing.Lock()
	defer b.writing.Unlock()
	b.mu.Lock()
	if b.grant == nil || b.grant.ID != id || b.pending || b.unreadable {
		b.mu.Unlock()
		return
	}
	b.grant.LastUsed = at.UnixMilli()
	g := *b.grant
	b.mu.Unlock()
	_ = b.store.write(g) // only what Setup shows: a failure changes nothing that counts
}

// drop forgets the grant in memory at once: none counts from now, and the store's delete is pending until flush.
// It says whether there was anything to forget. It never waits on the store: the caller may hold d.mu.
func (b *rememberBook) drop() bool {
	if b == nil {
		return false
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.epoch++
	had := b.grant != nil || b.pending || b.unreadable
	// Something to take out, so the forget is written down before the store's delete (RTRMBWIN O1): a grant, one
	// unreadable (a store that couldn't be read may hold one), or a keep under way. Else none is: a start with
	// "by hand" off, or a Forget with nothing remembered, writes no config.json.
	b.forgetting = b.forgetting || b.grant != nil || b.unreadable || b.keeping
	// What a tomb names if the store refuses the delete: this grant, every one up to its generation, and any made by
	// now.
	if b.grant != nil {
		b.forgot.ID = b.grant.ID
	}
	b.forgot.Generation, b.forgot.At = b.generation, rememberClock().UnixMilli()
	// The store's delete is always pending where there is a store: one unread may be there, or one being written now.
	b.grant, b.pending = nil, !b.none
	return had
}

// flush takes a pending forget to the store, and says whether none is left. Never with d.mu held. While the records'
// key can't be read nothing is written to config.json, as for the GM's token (gmTokenKeeper.keep), neither the tomb
// nor the generation (keepRecord), RTRMBWIN O9. The store's delete needs no record key, though, so it's asked all the
// same (bounded): once it went through there's nothing a restart could bring back, and the forget is done
// (RTRMBMACSTORE N1). Refused, the forget stays pending in memory, unrecorded, and is asked again at each flush, at the
// next unlock the Mac app reports (retryForgetAtUnlocks), and once the key can be read (a reset of the records).
func (b *rememberBook) flush() bool {
	if b == nil {
		return true
	}
	b.writing.Lock()
	defer b.writing.Unlock()
	b.mu.Lock()
	pending, forgot, ahead := b.pending, b.forgot, b.forgetting
	b.mu.Unlock()
	if !pending {
		return true
	}
	if recordsHeldOnly() {
		if b.store.remove() != nil {
			b.mu.Lock()
			b.tombLost = true
			b.mu.Unlock()
			return false
		}
		b.mu.Lock()
		defer b.mu.Unlock()
		b.pending, b.unreadable, b.forgetting, b.tombLost = false, false, false, false
		return true
	}
	if !b.takeOut(forgot, ahead) {
		return false
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.pending, b.unreadable, b.forgetting = false, false, false
	return true
}

// shown is what Setup's manager row shows, nil when there's nothing to: never the nonce.
func (b *rememberBook) shown() map[string]any {
	if b == nil {
		return nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.grant == nil && !b.pending && !b.unreadable {
		return nil
	}
	shown := map[string]any{"remembered": false, "command": "", "folder": "", "until": int64(0), "lastLetIn": int64(0),
		"pendingForget": b.pending, "pendingUnrecorded": b.pending && b.tombLost, "unreadable": b.unreadable}
	if g := b.grant; g != nil && !b.unreadable && !b.pending {
		shown["remembered"], shown["command"], shown["folder"] = true, askFolder(strings.Join(g.Argv, " ")), askFolder(g.Folder)
		shown["until"], shown["lastLetIn"] = g.Expires, g.LastUsed
		if l := b.lastLetIn; l != nil && l.id == g.ID && l.from != nil {
			shown["startedFrom"] = l.from
		}
	}
	// The row's words where nothing counts, the core's own (RMB-UI shows them as they are).
	switch {
	case b.pending && b.tombLost && recordsHeldOnly():
		shown["said"] = rememberForgetHeld
	case b.pending && b.tombLost:
		shown["said"] = rememberForgetUnrecorded
	case b.pending:
		shown["said"] = rememberForgetPending
	case b.unreadable:
		shown["said"] = rememberUnreadable
	}
	return shown
}

// noteLetIn keeps l as this run's last login let in without a click.
func (b *rememberBook) noteLetIn(l rememberLetIn) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.lastLetIn = &l
}

// letInLine is the office's line for this run's last login let in without a click, while the grant that let it in
// still counts; nil otherwise. A Forget takes it away.
func (b *rememberBook) letInLine() map[string]any {
	if b == nil {
		return nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	l := b.lastLetIn
	if l == nil || b.grant == nil || b.grant.ID != l.id || b.pending || b.unreadable {
		return nil
	}
	return map[string]any{"at": l.at, "said": l.said}
}

// withRememberedLine is the page's column's state (the office's own window and every paired phone, never the screen
// saver: readsOwnerBoard) with the line of a General Manager let in without a click, when there is one, under
// rememberedLetIn: the office shows it with a Forget (POST /remembered/forget). With d.mu held.
func (d *Deck) withRememberedLine(state []byte) []byte {
	line := d.remember.letInLine()
	if line == nil || len(state) < 2 || state[len(state)-1] != '}' {
		return state
	}
	data, err := json.Marshal(line)
	if err != nil {
		return state
	}
	out := append(append([]byte{}, state[:len(state)-1]...), `,"rememberedLetIn":`...)
	return append(append(out, data...), '}')
}

// unrecorded is whether a forget the store hasn't taken couldn't be written down for the next start either (O8).
func (b *rememberBook) unrecorded() bool {
	if b == nil {
		return false
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.pending && b.tombLost
}

// rememberUnlockPoll is how often, while a forget the store refused waits on the held records (a Mac's keychain
// locked), the Mac app is asked how many unlocks it has seen: at one more, the store's delete is asked again. Nothing
// is asked while none waits. A variable, for the rows.
var rememberUnlockPoll = 5 * time.Second

// waitsOnTheKeychain is whether a forget the store refused waits while the records are held.
func (b *rememberBook) waitsOnTheKeychain() bool {
	if b == nil {
		return false
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.pending && b.tombLost && recordsHeldOnly()
}

// retryForgetAtUnlocks is one of the deck's loops (startWatchers), until ctx ends: while a forget of book's waits on
// the held records, every rememberUnlockPoll it asks the Mac app how many unlocks it has seen, and flushes when it first
// sees one waiting (an unlock may have come since the Forget) and at each unlock after, so unlocking the keychain
// finishes the Forget before any restart (RTRMBMACSTORE N1). Every store call is bounded, and never prompts.
func (d *Deck) retryForgetAtUnlocks(ctx context.Context, book *rememberBook) {
	ticker := time.NewTicker(rememberUnlockPoll)
	defer ticker.Stop()
	seen := -1
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		h := d.macHost()
		if h == nil || !book.waitsOnTheKeychain() {
			seen = -1
			continue
		}
		now, err := hostPresence(h)
		if err != nil {
			continue
		}
		if (seen < 0 || now.unlocks > seen) && book.flush() {
			d.Refresh()
		}
		seen = now.unlocks
	}
}

// dropRemembered is every revocation's: "by hand" off, a GM hired, adopted or fired. The store's delete is written
// on its own goroutine, so the caller may hold d.mu; until it is, nothing counts anyway.
func (d *Deck) dropRemembered() {
	d.remember.drop()
	go d.remember.flush()
}

// MARK: What the system read of the asker

// askerFacts is what the system read of the program that asked, never its own word. read false: it couldn't, and
// nothing else here counts. Each system's reader fills it (askerfacts_*.go): none does yet.
type askerFacts struct {
	read      bool
	argv      []string // the command `gm login` starts (gm.LoginCommand)
	folder    string
	configDir string // CLAUDE_CONFIG_DIR in its environment, "" when unset
	cli       string // the smolcorp program's identity: "" when it couldn't be checked
	sandbox   askSandbox
	parents   askParents
	ancestors []procStamp // the programs above it, nearest first, where the system lists them (Windows): the deck checks them against its desks (withDeskParents)
	// databaseOpen: on a Mac, a hire could reach the local databases when it asked (withDatabaseOpen): nothing is
	// remembered, and these are the window's words for it (databaseOpenSaid); "" when none could.
	databaseOpen string
	// pid and run: on a Mac, the holder this was read of, by its pid and its audit token's pidversion, so a grant fits
	// only the run the login's root is (letInRemembered); 0 elsewhere.
	pid int
	run uint32
}

// rememberMindsTheDatabase is whether the local database opt-in stops Remember here: on a Mac, where the sandbox is
// what keeps a hire's login out, and the opt-in opens a way around it (RTRMBMACASK ruling (a)). On Windows a hire has
// no sandbox to get around (the docs say so), and Linux has no General Manager by hand. A variable, for the rows; one
// pins it on a Mac as it ships.
var rememberMindsTheDatabase = runtime.GOOS == "darwin"

// The opt-in is applied at each desk's start (deskStartChecks), and switching it off doesn't close a running desk's
// way to the databases: it keeps it until it starts again (RTRMBFINAL B1). So the databases count as open to the hires
// while any of these holds, and the same rule is checked where the ask is read (withDatabaseOpen), under d.mu as a
// login is let in (letInRemembered), and as the Allow keeps a grant (allowAndRemember):
//   - the opt-in is on;
//   - a desk this core started opened them at its start, and still runs (checked.desks: a start under way writes
//     it before its row);
//   - an open desk's row in its sandbox, not known stopped by the reaper's look (deskStoppedNow), counts by
//     databaseRowOpen: its last start opened them (Hire.StartDatabase, written at each start, so a restart's core
//     knows it too), or, for a row with no such word (a desk started before 1.26.6), its process started before the
//     opt-in last went off, within databaseOffSlack after it, or at a time its row doesn't say. A row saying its start
//     didn't counts too unless that start's process still runs (startProcessRuns): its word is written after the
//     start, so a row whose save failed still says an earlier start's (RTRMBFINALR2 O2). When the opt-in last went
//     off is kept in config.json's sealed part (Config.DatabaseOptInOffAt), so a restart still knows it.
//
// Setup tags each row the rule counts "Restart to apply" and offers its restart where it can (restartToApplyKnown,
// restartRefusal), and the window says the same of each (databaseAdvice), so what it says to do can always be done
// (RTRMBFINALR1 N1, FXRMBFINALR4). Whatever can't be told counts
// as open: a registry that couldn't be read, a row from before 1.26.6 without its process's start, a config.json
// whose seal didn't fit (vouchConfig), or one from before the time was kept (readConfig).

// databaseOffSlack is how long after the opt-in went off a desk's process may still have started with the databases
// open: its start read the opt-in before it went off, then made its worktree, its checks, its sandbox and its tmux.
// Only rows without StartDatabase are judged by the time.
const databaseOffSlack = 10 * time.Minute

// databaseRowOpen is whether registry row h may still reach the local databases by what its row says, the opt-in
// having last gone off at offAt (microseconds since 1970, as a process's start is kept; 0 for never), checkedHere
// whether this core checked its start (checked.desks then says it exactly): "" if not, else the words of Setup's tag
// for it. The reaper's look isn't asked here (desksCarriedOpen asks it).
//
// A row saying "shut" is trusted only while it's the running start's: this core checked that start, or the process
// the row says its start made still runs, started when the row says (startProcessRuns). A start writes its word after
// it, with its pane, so a row whose save failed (the owner was told the registry couldn't be written) still says an
// earlier start's word and pane; that pane's process is gone, and the desk counts as open (RTRMBFINALR2 O2).
func databaseRowOpen(h Hire, offAt int64, checkedHere bool) string {
	switch {
	case !isOpen(h) || !h.Sandboxed:
		return ""
	case h.StartDatabase == startDatabaseShut:
		if checkedHere || startProcessRuns(h) {
			return ""
		}
		return databaseRestartUnsure
	case h.StartDatabase == startDatabaseOpen:
		return databaseRestartWords
	case h.StartDatabase != "":
		return databaseRestartBefore // a word this version doesn't know: open
	case checkedHere || offAt == 0 || h.TmuxPaneStarted > offAt+databaseOffSlack.Microseconds():
		return ""
	}
	return databaseRestartBefore
}

// Setup's "Restart to apply" for a desk that may reach the local databases: one whose start opened them, one started
// before the update that keeps that word (a row without StartDatabase), which may have, and one whose row says its
// start didn't but isn't the running start's (databaseRowOpen).
const (
	databaseRestartWords  = "Restart to apply: this desk started while your local databases were allowed, so it can still reach them."
	databaseRestartBefore = "Restart to apply: this desk started before Smolcorp's update, so it may still reach your local databases."
	databaseRestartUnsure = "Restart to apply: Smolcorp can't tell whether this desk started while your local databases were allowed, so it may still reach them."
)

// databaseTagBeside is a desk's tag with the databases' words, one of the three above, after tag: SSH's, or "" for
// none. A desk with both says both, the databases' words then in their "also" form (RTRMBFINALR3 O4).
func databaseTagBeside(tag, words string) string {
	if tag == "" {
		return words
	}
	also := map[string]string{
		databaseRestartWords:  "It also started while your local databases were allowed, so it can still reach them.",
		databaseRestartBefore: "It also started before Smolcorp's update, so it may still reach your local databases.",
		databaseRestartUnsure: "Smolcorp also can't tell whether it started while your local databases were allowed, so it may still reach them.",
	}[words]
	return tag + " " + cmp.Or(also, words)
}

// databaseLook is what the rule found outside d.mu (databaseLookNow): when the opt-in last went off as it read it, and
// whether a desk's row says it may still reach the databases. said is the window's words for the desks whose rows
// say so (databaseAdvice), judged their ids: "" and none when no row does, or the registry couldn't be read.
type databaseLook struct {
	offAt  int64
	rows   bool
	said   string
	judged []string
}

// databaseLookNow is the part of the rule that reads the registry and asks the reaper, so it's never done under d.mu.
// The caller doesn't hold d.mu.
func (d *Deck) databaseLookNow() databaseLook {
	if !rememberMindsTheDatabase {
		return databaseLook{}
	}
	d.mu.Lock()
	look := databaseLook{offAt: d.config.DatabaseOptInOffAt}
	roles, saved := slices.Clone(d.config.Roles), slices.Clone(d.config.ClaudeProfiles)
	d.mu.Unlock()
	open, broken := desksCarriedOpen(look.offAt)
	look.rows = broken || len(open) > 0
	if !broken {
		look.said, look.judged = databaseAdvice(open, roles, saved)
	}
	return look
}

// carriedOpen is a desk's row the database rule counts, with Setup's tag words for it (databaseRowOpen).
type carriedOpen struct {
	h     Hire
	words string
}

// desksCarriedOpen is the desks whose rows say they may still reach the databases (databaseRowOpen), and the reaper's
// look doesn't find stopped, the opt-in having last gone off at offAt; broken when the registry couldn't be read, so
// its desks can't be told.
func desksCarriedOpen(offAt int64) (open []carriedOpen, broken bool) {
	path := registryPath()
	if brokenRegistry(path) {
		return nil, true
	}
	for _, h := range readRegistry(path, false).hires {
		if words := databaseRowOpen(h, offAt, startCheckedHere(h.ID)); words != "" && !rememberDeskStopped(h) {
			open = append(open, carriedOpen{h, words})
		}
	}
	return open, false
}

// databaseAdvice is the window's words for the desks in open, with their ids: what Setup says for each, from
// restartRefusal with its tag, as Setup's row reads it (FXRMBFINALR4): restart it in Setup where Setup offers its
// Restart (rememberDatabaseRestart), fire it and hire it again where it doesn't (rememberDatabaseFire), and the
// sentence with both when some are each (rememberDatabaseOpen). "" for none. roles and saved are Setup's: the roles
// and the saved Claude accounts. It judges as Setup does with its sandbox switch on, whatever the switch: with it off,
// Setup refuses every Restart for that alone and says to turn the sandbox on first, and a desk fired and hired again
// then would start with no sandbox at all, so the window doesn't say these then, but to turn the sandbox on first
// (databaseOpenSaid, rememberDatabaseSandboxOff). Read outside d.mu: it looks at the accounts' folders.
func databaseAdvice(open []carriedOpen, roles []Role, saved []claudeProfile) (string, []string) {
	restart, fire, ids := false, false, []string{}
	for _, c := range open {
		_, _, why := restartRefusal(c.h, roles, saved, false, c.words)
		restart, fire, ids = restart || why == "", fire || why != "", append(ids, c.h.ID)
	}
	switch {
	case len(open) == 0:
		return "", ids
	case !fire:
		return rememberDatabaseRestart, ids
	case !restart:
		return rememberDatabaseFire, ids
	}
	return rememberDatabaseOpen, ids
}

// startCheckedHere is whether this core checked desk id's start (deskStartChecks), so checked.desks says what it
// opened.
func startCheckedHere(id string) bool {
	checked.Lock()
	defer checked.Unlock()
	_, ok := checked.desks[id]
	return ok
}

// databaseOpenAtAStart is whether a desk this core started opened the databases at its start, and hasn't stopped.
// checked's mutex is a leaf (nothing is taken under it), so it may be taken under d.mu.
func databaseOpenAtAStart() bool {
	return len(databaseOpenedAtStarts()) > 0
}

// databaseOpenedAtStarts is the ids of the desks databaseOpenAtAStart counts. It may be taken under d.mu too.
func databaseOpenedAtStarts() []string {
	checked.Lock()
	defer checked.Unlock()
	ids := []string{}
	for id, c := range checked.desks {
		if c.Database {
			ids = append(ids, id)
		}
	}
	return ids
}

// databaseOpenHeld is whether a hire may reach the local databases now, so nothing is remembered or let in: look is
// databaseLookNow's, taken before; an opt-in that went off since counts as open. The caller holds d.mu.
func (d *Deck) databaseOpenHeld(look databaseLook) bool {
	return rememberMindsTheDatabase && (d.config.LocalDatabaseAsksPassword || look.rows ||
		d.config.DatabaseOptInOffAt != look.offAt || databaseOpenAtAStart())
}

// databaseOpenSaid is the window's words while a hire may reach the local databases (databaseOpenHeld), "" if none
// may. With the opt-in on and no desk counted (no row, as look found it, and no start of this core's that opened
// them), the opt-in alone holds it, and they say to turn it off (rememberDatabaseOptIn; RTRMBFINALR4 O2). Else, with
// Setup's sandbox switch off, they say to turn it on first, whatever Setup offers each desk once it's on
// (rememberDatabaseSandboxOff; RTRMBFINALR5 O1). Else they name what Setup says for the desks look judged
// (databaseAdvice), but only when those are all: the opt-in off since look was taken, and no desk this core started
// opened them that look didn't judge. Else they can't tell, and say both (rememberDatabaseOpen). The caller holds d.mu.
func (d *Deck) databaseOpenSaid(look databaseLook) string {
	switch {
	case !d.databaseOpenHeld(look):
		return ""
	case d.config.LocalDatabaseAsksPassword && !look.rows && d.config.DatabaseOptInOffAt == look.offAt &&
		len(databaseOpenedAtStarts()) == 0:
		return rememberDatabaseOptIn
	case d.config.SandboxOff:
		return rememberDatabaseSandboxOff
	// The offAt compare is nearly covered by the judged check after it: an opt-in turned on and off since the look
	// adds reach only through a start of this core's, which look didn't judge (RTRMBFINALR4's nit 3). It stays, as
	// the cheaper and plainer of the two.
	case look.said == "" || d.config.LocalDatabaseAsksPassword || d.config.DatabaseOptInOffAt != look.offAt ||
		slices.ContainsFunc(databaseOpenedAtStarts(), func(id string) bool { return !slices.Contains(look.judged, id) }):
		return rememberDatabaseOpen
	}
	return look.said
}

// withDatabaseOpen is f with whether a hire may reach the local databases as it asks, in the window's words, so that
// no Remember is offered then; letInRemembered and the Allow look again, as a desk may open them after the ask.
func (d *Deck) withDatabaseOpen(f askerFacts) askerFacts {
	look := d.databaseLookNow()
	d.mu.Lock()
	defer d.mu.Unlock()
	f.databaseOpen = d.databaseOpenSaid(look)
	return f
}

// askParents is what the system said of the programs above the asker: unread, none a desk's, or one a desk's.
type askParents int

const (
	parentsUnread askParents = iota
	parentsNoDesk
	parentsDesk
)

// procStamp names a process as it can't be named again: its number and when it started.
type procStamp struct {
	pid     uint32
	started int64
}

// deskAmong is whether any of parents is a process Smolcorp started for a desk, by number and start time, never by
// name: the readers' rule (RMB-WIN).
func deskAmong(parents, desks []procStamp) bool {
	return slices.ContainsFunc(parents, func(p procStamp) bool { return slices.Contains(desks, p) })
}

// askerFactsOf is the reader: a variable, for the tests' fakes.
var askerFactsOf = askerFactsHere

// askClaims is what the terminal said of itself on POST /terminal/ask: shown, and checked against the read.
type askClaims struct {
	given, tooLong            bool
	argv                      []string
	folder, resume, configDir string
}

// The most a claim may hold: more makes the ask a click.
const (
	claimArgsMost  = 64
	claimArgMost   = 4096
	claimAllMost   = 16 << 10
	claimShortMost = 64
)

func claimsOf(query url.Values) askClaims {
	c := askClaims{argv: query["argv"], folder: query.Get("folder"), resume: query.Get("resume"), configDir: query.Get("configDir")}
	c.given = query.Has("argv") || query.Has("resume") || query.Has("configDir")
	all := len(c.resume) + len(c.configDir)
	for _, arg := range c.argv {
		all += len(arg)
		c.tooLong = c.tooLong || len(arg) > claimArgMost
	}
	c.tooLong = c.tooLong || len(c.argv) > claimArgsMost || all > claimAllMost || len(c.resume) > claimShortMost ||
		len(c.configDir) > claimArgMost || len(query["resume"]) > 1 || len(query["configDir"]) > 1
	if c.tooLong {
		c.argv, c.resume, c.configDir = nil, "", ""
	}
	return c
}

// resumeOf is the conversation argv goes on with, when it names exactly one, and never by --continue, a fork or a set
// id (the owner's ruling 5). Else "", false. The rule is internal/gm's ResumeOf, the one `smolcorp gm login` claims its
// conversation with, so the core and the login read the same command alike.
func resumeOf(argv []string) (string, bool) {
	return gm.ResumeOf(argv)
}

// What the window is told when a login can't be remembered.
const (
	rememberGMOnly       = "Only a General Manager's login can be remembered."
	rememberUnread       = "Smolcorp couldn't read this program's command, folder and identity from the system, so it can't remember it: you'll click Allow at each start."
	rememberFromADesk    = "A program above this one is one of your hires', so Smolcorp won't remember it."
	rememberClaimsDiffer = "What this program says of itself isn't what the system read of it, so Smolcorp won't remember it."
	rememberNoResume     = "Smolcorp remembers only a General Manager going on with one named conversation: smolcorp gm login -- claude --resume <id>, with no --continue, --fork-session or --session-id."
	rememberNoStore      = "Smolcorp has nowhere on this computer to keep it but a file, which any program could change, so it doesn't remember your General Manager here: you'll click Allow at each start."
	rememberUnreadable   = "Smolcorp couldn't read what it remembered, so it remembers nothing this run and won't write over it."
	// rememberNotWhole: the window couldn't show the command or its folder whole, cut at askFolderMost or with
	// characters it leaves out, so the owner couldn't see what they'd remember (RTRMBCORE O3).
	rememberNotWhole     = "Smolcorp can't show this command or its folder whole here (too long, or with characters it can't show), so it won't remember it: you'll click Allow at each start."
	rememberNotKept      = "Smolcorp couldn't keep it in this computer's store, so nothing changed: click Allow without Remember, or try again."
	rememberForgottenNow = "It was forgotten while Smolcorp kept it (a Forget, a General Manager hired or fired, or Allow a General Manager started by hand switched off), so nothing is remembered and the login still waits: click Allow again."
	rememberGMHired      = "A General Manager is hired, so Smolcorp won't remember one started by hand: click Allow without Remember, or fire the hired one first."
	// rememberDatabaseOpen: on a Mac, the local database opt-in (AQ21) lets a hire in its sandbox reach a database that
	// can start a program as the owner, outside every sandbox, which could run the remembered login (RTRMBMACASK (a)),
	// and a desk started with it on keeps that until it starts again (RTRMBFINAL B1). What to do never says otherwise
	// than Setup (FXRMBFINALR4): rememberDatabaseRestart where Setup offers each such desk its Restart,
	// rememberDatabaseFire where it offers none of them one, and this, with both, where the window can't tell.
	rememberDatabaseOpen    = rememberDatabaseWhy + ". Restart it in Setup, or fire it and hire it again if Setup has no Restart for it."
	rememberDatabaseRestart = rememberDatabaseWhy + ": restart it in Setup."
	rememberDatabaseFire    = rememberDatabaseWhy + ": fire it and hire it again."
	// rememberDatabaseOptIn: the opt-in on and no desk counted, so turning it off ends it; the switch named as Setup
	// labels it (RTRMBFINALR4 O2).
	rememberDatabaseOptIn = rememberDatabaseWhy + `: turn off "My local database asks for a password" in Setup.`
	rememberDatabaseWhy   = "Your hires can reach your local database, which can run programs as you, so Smolcorp won't remember a General Manager on this Mac while that's on, or while a desk that started with it on still runs"
	// rememberDatabaseSandboxOff: Setup's sandbox switch off and a desk counted. Setup refuses every Restart until it's
	// on, and a desk fired and hired again would start with no sandbox, so it's never fire and hire alone: the switch
	// first, then what Setup offers that desk, for every such desk (RTRMBFINALR5 O1, option (b)). The switch, its tab
	// and its section are named as Setup labels them.
	rememberDatabaseSandboxOff = rememberDatabaseWhy + `: first turn on "Start desks in their sandbox" in Setup, ` +
		`under Hires and roles, then Sandbox; after that, restart that desk there, or fire it and hire it again if ` +
		`Setup has no Restart for it.`
	// rememberForgetUnrecorded: the store refused the delete and config.json couldn't take the forget either (O8).
	rememberForgetUnrecorded = "It couldn't take it out of this computer's store yet, nor note the Forget for its next start: it remembers nothing this run and will try again, but if Smolcorp restarts first, press Forget again."
	// rememberForgetHeld: the records are held (a Mac's keychain locked), so config.json can't take the Forget, and the
	// app refused the delete too; it's asked again at each unlock (RTRMBMACSTORE N1).
	rememberForgetHeld = "It couldn't take it out of your keychain yet. It will remove it once it can: at the next unlock of your Mac, or the next smolcorp gm login. If Smolcorp restarts before that, press Forget again."
	// rememberForgetStale: on a Mac, the Forget's new record key couldn't be made (recordsStale).
	rememberForgetStale = "Smolcorp couldn't make a new key for its records in your login keychain, so a copy of its settings from before this Forget would still count at the next start: reset the records in Setup to be sure."
	// rememberForgetPending: the store refused the delete, and config.json holds the Forget for the next start.
	rememberForgetPending = "It couldn't take it out of this computer's store yet, so it remembers nothing this run and will try again."
	// rememberProgramChanged is ruling 4's words, beside rememberedBeforeUpdate: the program's path is the same and
	// its build isn't, which an update does, and so does a program put in its place (RTRMBWIN O3).
	rememberProgramChanged = "This program changed since it was remembered (after an update, or because it was replaced): tick Remember again only if you updated Smolcorp."
)

// rememberDatabaseSaid is whether why is one of the window's words for the local databases (rememberDatabaseOpen and
// the four beside it).
func rememberDatabaseSaid(why string) bool {
	return why == rememberDatabaseOpen || why == rememberDatabaseRestart || why == rememberDatabaseFire ||
		why == rememberDatabaseOptIn || why == rememberDatabaseSandboxOff
}

// rememberWhyNot is why an ask can't be remembered, "" when it can: a GM's login whose read is whole, outside any
// sandbox, started from no desk, whose claims are the read, going on with one named conversation.
func rememberWhyNot(kind string, f askerFacts, c askClaims) string {
	switch {
	case kind != askGM:
		return rememberGMOnly
	case f.databaseOpen != "":
		return f.databaseOpen
	case !f.read || len(f.argv) == 0 || f.folder == "" || f.cli == "" || f.sandbox != sandboxOutside || f.parents == parentsUnread:
		return rememberUnread
	case f.parents != parentsNoDesk:
		return rememberFromADesk
	case !c.given || c.tooLong || !slices.Equal(c.argv, f.argv) || c.folder != f.folder || c.configDir != f.configDir:
		return rememberClaimsDiffer
	case !askCommandShownWhole(strings.Join(f.argv, " ")) || !askProgramNamePlain(f.argv[0]) || !askShownWhole(f.folder):
		return rememberNotWhole
	}
	id, ok := resumeOf(f.argv)
	switch {
	case !ok:
		return rememberNoResume
	case c.resume != id:
		return rememberClaimsDiffer
	}
	return ""
}

// askShownWhole is whether the window shows s as it is: askFolder neither cuts it nor leaves a character out, and
// every character in it visibly draws (RTRMBUI N2). printable isn't enough: a letter, a mark or a symbol can draw
// nothing (a Hangul filler, the combining grapheme joiner, a variation selector, a blank Braille pattern), and a
// command could look like `claude --resume <id>` while the grant kept something else. So only what's on this list
// counts: letters, digits, ASCII punctuation, the plain space, and a mark only on a letter or digit before it (or on
// such a mark); never one of Unicode's ignorables nor a variation selector, whatever its class.
func askShownWhole(s string) bool {
	if askFolder(s) != s {
		return false
	}
	based := false // the character before draws, and a mark may sit on it
	for _, r := range s {
		switch {
		case unicode.Is(unicode.Other_Default_Ignorable_Code_Point, r) || unicode.Is(unicode.Variation_Selector, r):
			return false
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			based = true
		case unicode.IsMark(r):
			if !based {
				return false
			}
		case r == ' ' || r > ' ' && r < 0x7f:
			based = false // the plain space, or ASCII punctuation: drawn, but no base for a mark
		default:
			return false
		}
	}
	return true
}

// askCommandShownWhole is askShownWhole for the command's words, which must also read as what they are
// (RTRMBFINAL N1, O1; RTRMBFINALR1 N2, O3; RTRMBFINALR2 N1): a word that looks like `claude` must be `claude`. So,
// besides askShownWhole's list, none of these:
//   - a run of letters holding an ASCII letter and a letter or digit of any script but Latin, Han, Hiragana, Katakana
//     and Hangul (latinSharesWith): a Myanmar င for c, a Lycian 𐊊 or a Miao 𖼨 for l, an Ethiopic ሀ for U. Common
//     and Inherited don't count as a script. So Latin beside Han, kana or Hangul in one word (AIエージェント, v2版本,
//     PR리뷰) is offered, and any other script beside an ASCII letter isn't, listed or not;
//   - a run holding an ASCII letter and a letterlike symbol (U+2100-214F: ℯ for e, ⅆ for d, ℓ for l);
//   - a run of letters holding letters of two scripts that pass for one another (confusableScripts), with no ASCII
//     letter in it: a Hebrew ן and a Cyrillic с after Han;
//   - a run holding an ASCII letter and a Latin letter outside the accented ones (U+00C0-017F, U+1E00-1EFF): a small
//     capital ᴄ, a click letter ǀ, an IPA ɑ, which pass for ASCII letters of their own script. René, naïve and
//     Ångström are offered;
//   - a run holding an ASCII letter and a decimal digit outside ASCII, whatever its script (RTRMBFINALR3 O2): the
//     segmented 🯱 for l and outlined digits are Common, which the script rule doesn't see. v2版本's 2 is ASCII;
//   - the full-width and half-width forms (U+FF00-FFEF), and the mathematical letters and digits (U+1D400-1D7FF);
//   - a mark whose script isn't its base's (one that may draw nothing on it).
//
// A word in one script is offered (сосо, Рома): what passes for claude is a word with ASCII letters in it, or the
// program's own name, which askProgramNamePlain holds to ASCII. A folder keeps askShownWhole's rule alone: a folder
// named in Cyrillic is ordinary, and /Users/Рома/bin/claude is offered, as each part of it is in one script.
func askCommandShownWhole(s string) bool {
	if !askShownWhole(s) {
		return false
	}
	run := "" // the confusable script the run of letters holds, "" for none yet
	// Whether the run holds an ASCII letter; a Latin letter outside the accented ones; a letter or digit of a script
	// Latin doesn't share a word with, a letterlike symbol, or a decimal digit outside ASCII.
	ascii, odd, other := false, false, false
	base := "" // the script of the letter or digit a mark sits on
	for _, r := range s {
		script := scriptOf(r)
		switch {
		case r >= 0xff00 && r <= 0xffef || r >= 0x1d400 && r <= 0x1d7ff:
			return false
		case unicode.IsMark(r):
			if script != "" && script != base {
				return false
			}
			continue // a mark goes on with its letter's run
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			base = script
		default:
			run, ascii, odd, other, base = "", false, false, false, ""
			continue
		}
		if unicode.IsLetter(r) {
			ascii = ascii || r < 0x80
			odd = odd || r >= 0x80 && unicode.Is(unicode.Latin, r) && !accentedLatin(r)
		}
		other = other || script != "" && !slices.Contains(latinSharesWith, script) || r >= 0x2100 && r <= 0x214f ||
			unicode.IsDigit(r) && r >= 0x80
		if ascii && (odd || other) {
			return false
		}
		if script == "" || !slices.ContainsFunc(confusableScripts, func(t *unicode.RangeTable) bool { return unicode.Is(t, r) }) {
			continue // Common (a digit, say), or a script that passes for none of these: it goes with any
		}
		if run != "" && run != script {
			return false
		}
		run = script
	}
	return true
}

// latinSharesWith are the scripts, by their names in unicode.Scripts, that may share a run of letters with an ASCII
// letter (RTRMBFINALR2 N1): Latin's own, and those of the languages that write English words inside their own (Chinese,
// Japanese, Korean), whose letters pass for no Latin one.
var latinSharesWith = []string{"Latin", "Han", "Hiragana", "Katakana", "Hangul"}

// askProgramNamePlain is whether the program's own name, the last part of argv[0]'s path, holds only ASCII letters,
// digits and -_.+ (RTRMBFINALR2 O1). It's the word that must read as `claude`, and an accented letter that passes for
// an ASCII one (ı, ſ, ĸ, þ, a dot below) can't pass there, with no list to keep. Its folders and the other words keep
// askCommandShownWhole's rule (René is offered).
func askProgramNamePlain(argv0 string) bool {
	name := argv0[strings.LastIndexFunc(argv0, func(r rune) bool { return r < 0x80 && os.IsPathSeparator(uint8(r)) })+1:]
	for _, r := range name {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("-_.+", r)) {
			return false
		}
	}
	return name != ""
}

// askPathScripts is what the Allow window says of the program's path, argv0, beside its words (RTRMBFINALR3 O1, the
// ruling's display only): each part of it, folder or name, with a character outside ASCII, and the scripts of its
// letters and digits, each named once, in the order they come (unicode.Scripts' names, "Common" for a part with none
// but Common and Inherited): "Рома: Cyrillic", "сlaude: Cyrillic, Latin". None for a path in ASCII. No folder is
// refused for it: an owner's folder named in Cyrillic is ordinary, and a part that looks like an ASCII one is then
// seen for what it is.
func askPathScripts(argv0 string) []string {
	parts := strings.FieldsFunc(argv0, func(r rune) bool { return r < 0x80 && os.IsPathSeparator(uint8(r)) })
	said := []string{}
	for _, part := range parts {
		if !strings.ContainsFunc(part, func(r rune) bool { return r >= 0x80 }) {
			continue
		}
		names := []string{}
		for _, r := range part {
			if name := scriptOf(r); name != "" && (unicode.IsLetter(r) || unicode.IsDigit(r)) && !slices.Contains(names, name) {
				names = append(names, name)
			}
		}
		if len(names) == 0 {
			names = []string{"Common"}
		}
		said = append(said, part+": "+strings.ReplaceAll(strings.Join(names, ", "), "_", " "))
	}
	return said
}

// accentedLatin is whether r is in Latin-1 Supplement and Latin Extended-A (U+00C0-017F) or Latin Extended Additional
// (U+1E00-1EFF): the accented letters of ordinary words, each a letter with its marks, beside ASCII.
func accentedLatin(r rune) bool {
	return r >= 0xc0 && r <= 0x17f || r >= 0x1e00 && r <= 0x1eff
}

// confusableScripts are the scripts with letters that pass for Latin ones, and so for one another's: Latin, Greek
// and Cyrillic (о, ο, o), Coptic (ⲟ), Armenian (օ), Hebrew (ן for l), Arabic (ا for l), NKo (߀ for 0), Cherokee
// (Ꮯ), Georgian (ყ for y), Canadian Aboriginal (ᑕ for C), Lisu (ꓚ for C), Tifinagh (ⵔ for O), Old Italic (𐌏),
// Runic (ᛁ for I), Osage (𐓂 for O), Deseret and Warang Citi. A run of letters holding two of them isn't shown whole.
// Beside an ASCII letter, latinSharesWith decides instead, which refuses these and any other.
var confusableScripts = []*unicode.RangeTable{unicode.Latin, unicode.Greek, unicode.Cyrillic, unicode.Coptic,
	unicode.Armenian, unicode.Hebrew, unicode.Arabic, unicode.Nko, unicode.Cherokee, unicode.Georgian,
	unicode.Canadian_Aboriginal, unicode.Lisu, unicode.Tifinagh, unicode.Old_Italic, unicode.Runic, unicode.Deseret,
	unicode.Osage, unicode.Warang_Citi}

// scriptOf is the script r is in, by its name in unicode.Scripts: "" for Common and Inherited, which go with any.
func scriptOf(r rune) string {
	if unicode.Is(unicode.Common, r) || unicode.Is(unicode.Inherited, r) {
		return ""
	}
	for name, table := range unicode.Scripts {
		if unicode.Is(table, r) {
			return name
		}
	}
	return "?" // in none Go knows: its own, never another's
}

// claimsDiffer is whether the terminal's word differs from the system's read, for the window's flag.
func claimsDiffer(f askerFacts, c askClaims) bool {
	if !f.read || !c.given {
		return false
	}
	id, _ := resumeOf(f.argv)
	return c.tooLong || !slices.Equal(c.argv, f.argv) || c.folder != f.folder || c.configDir != f.configDir || c.resume != id
}

// fits is whether the grant is the asker's, every field byte for byte.
func (g rememberGrant) fits(f askerFacts) bool {
	id, ok := resumeOf(f.argv)
	return ok && g.V == rememberVersion && slices.Equal(g.Argv, f.argv) && g.Resume == id && g.Folder == f.folder &&
		g.ConfigDir == f.configDir && g.CLI == f.cli
}

// fitsButTheBuild is whether the grant is the asker's in every field but the build of the same smolcorp program: its
// path the same, its SHA-256 another (cliIdentity's form), as after an update or with another file put in its place.
func (g rememberGrant) fitsButTheBuild(f askerFacts) bool {
	program := cliProgram(g.CLI)
	same := f
	same.cli = g.CLI
	return g.CLI != f.cli && program != "" && program == cliProgram(f.cli) && g.fits(same)
}

// byHandLive is whether a GM started by hand still runs: its session live, its token given or used lately, or, in a
// run's first rememberSignedLately, a token kept from the last run that hasn't signed a request yet (the GM holding
// it may just be idle). The caller holds d.mu.
func (d *Deck) byHandLive(now time.Time) bool {
	h := d.gmHand
	return d.byHandGMSession() != "" || !h.given.IsZero() && now.Sub(h.given) < rememberGivenLately ||
		!h.signed.IsZero() && now.Sub(h.signed) < rememberSignedLately ||
		!h.kept.IsZero() && h.signed.IsZero() && now.Sub(h.kept) < rememberSignedLately
}

// letInRemembered settles ask at once when the grant is its own and nothing stops it, and says whether it did.
// Under gmHiring, so two logins at once let one in: the other finds the token just given, and waits for a click.
func (d *Deck) letInRemembered(ask *terminalAsk) bool {
	if ask.kind != askGM || ask.whyNot != "" {
		return false
	}
	d.remember.flush() // a forget the store couldn't take before, tried again
	gmUp := readRegistry(registryPath(), false).gmIsHired()
	if !d.gmHiring.TryLock() {
		return false
	}
	defer d.gmHiring.Unlock()
	g, epoch, ok := d.remember.counting()
	now := rememberClock()
	switch {
	case !ok || gmUp:
		return false
	case !g.fits(ask.facts):
		// All of it but the smolcorp program's build: changed since it was remembered, by an update or a file put in
		// its place (Windows, the owner's ruling 4). Still a click, with the box unticked, and the window says which
		// (rememberProgramChanged), never that it was an update.
		if g.fitsButTheBuild(ask.facts) && g.Created <= now.UnixMilli() && now.UnixMilli() < g.Expires {
			d.asks.markUpdated(ask)
		}
		return false
	case now.UnixMilli() < g.Created:
		// A clock set back before the grant was made: it can't be told when it runs out, so it counts for nothing.
		d.remember.distrust(g.ID)
		return false
	case now.UnixMilli() >= g.Expires:
		return false
	}
	// On a Mac the grant fits what was read of one holder (askerFactsOf), while the login's process, read apart, is
	// what becomes the GM's root (askingProgram): both must be the same run of the same process, or a program that
	// handed the connection on between the two reads would be the root of a GM the grant fits another (RT1266COMB O1).
	// It's a click then.
	if gmHandOverHere && (ask.facts.pid != ask.asker.login.pid || ask.facts.run != ask.asker.login.run) {
		return false
	}
	look := d.databaseLookNow()
	d.mu.Lock()
	allowed, live, open := d.byHandAllowed(), d.byHandLive(now), d.databaseOpenHeld(look)
	d.mu.Unlock()
	if !allowed || live || open { // open: the databases, opened to a hire since the ask (rememberDatabaseOpen)
		if live {
			d.asks.markRunning(ask)
		}
		return false
	}
	// On a Mac, a login whose process couldn't be told is never let in through the grant: no token is made for a GM
	// that could never be handed it, so the GM working now keeps its own. It's a plain click, whose Allow says why
	// (loginUntold).
	if d.loginUntold(ask) {
		return false
	}
	// The run's cap is taken before the token changes: past it, nothing is rotated, and it's a plain click.
	if !d.remember.reserve(g.ID, epoch) {
		return false
	}
	if d.asks.claim(ask.id, ask.code) == nil {
		d.remember.giveBack()
		return false
	}
	key, _ := d.gmKeyHeld(func() bool { return d.remember.letIn(g.ID, epoch) }, true)
	if key == "" {
		d.remember.giveBack()
		d.asks.release(ask)
		return false
	}
	// Settled as the owner's Allow is: on a Mac the login becomes the GM's root and is told its start id, never the
	// token, which its GM is handed by the core like any GM's (settleAllowed). Where it couldn't become the root (the
	// token changed, or "by hand" went off, meanwhile), the login is told why, and nothing says it came back in: no
	// office line, inbox event or tray notice, and the grant's last use stays (RT1266COMB O4). It was still let in
	// through the grant, so its terminal is told so, then why its GM gets no token.
	if d.settleAllowed(ask, key) != "" {
		d.Refresh()
		return true
	}
	d.remember.used(g.ID, now)
	// The same words in the GM's inbox, on the office's line with its Forget and in Setup's row. The tray's notice ends
	// on where to forget it instead, since a balloon has no Forget of its own and clicking it does nothing (the owner's choice).
	short := filepath.Base(g.Argv[0]) + " --resume " + g.Resume[:4] + "…"
	head := "Your General Manager came back in without a click: Smolcorp remembered " + short + " in " +
		askFolder(g.Folder) + ". Not you? "
	said := cutEventDetail(head + "Forget it.")
	d.events.append(eventEntry{At: now.UnixMilli(), Kind: eventKindGMRemembered, Folder: g.Folder, Detail: said})
	d.remember.noteLetIn(rememberLetIn{id: g.ID, at: now.UnixMilli(), said: said, from: ask.asker.chain()})
	trayNotice(cutEventDetail(head + rememberBalloonEnd))
	d.Refresh()
	return true
}

// rememberBalloonEnd is how the tray's notice ends, in place of the office line's "Forget it." beside its button.
const rememberBalloonEnd = "Forget it in Setup or the office."

// trayNotice is the tray's notice of a login let in without a click, in the office line's words but for its end
// (rememberBalloonEnd; design §4): on Windows a balloon titled Smolcorp on Smolcorp's own tray icon (trayBalloon), with
// Windows' default info sound (NIIF_INFO, kept: it's the notice the owner relies on), on the Mac and Linux none. The let-in
// doesn't wait for it. A balloon that fails is logged once a run and never tried again; the let-in stands. A variable,
// for the rows.
var trayNotice = func(said string) {
	show := trayBalloon
	if show == nil {
		return
	}
	trayNoticesShowing.Add(1)
	go func() {
		defer trayNoticesShowing.Done()
		if err := show("Smolcorp", said); err != nil && trayBalloonLogged.CompareAndSwap(false, true) {
			log.Printf("smolcorp: the tray's notice of a General Manager let in without a click didn't show: %v", err)
		}
	}()
}

// trayNoticesShowing are the balloons trayNotice started that haven't returned yet: the rows wait for them.
var trayNoticesShowing sync.WaitGroup

// trayBalloonLogged is whether a balloon that failed was logged this run: one line, not one per let-in.
var trayBalloonLogged atomic.Bool

// eventKindGMRemembered is the office's line at each login let in without a click.
const eventKindGMRemembered = "gmremembered"

// rememberDays is remember=<days> on the Allow: 7, 30 or 90, and 30 for the box ticked with no value. Never "never".
func rememberDays(value string) (int, bool) {
	switch value {
	case "":
		return 30, true
	case "7", "30", "90":
		days, _ := strconv.Atoi(value)
		return days, true
	}
	return 0, false
}

// allowAndRemember is the window's Allow with Remember ticked: the grant is kept first, then the token given, as at
// any Allow (a click, so not viaGrant). Nothing changes on a refusal: the key, with the status and why not. The caller
// settles the ask with the key as any Allow (settleAllowed), and on a Mac never calls it for a login whose process
// couldn't be told (loginUntold).
func (d *Deck) allowAndRemember(ask *terminalAsk, days int) (string, int, string) {
	if ask.kind != askGM {
		return "", http.StatusBadRequest, rememberGMOnly
	}
	if ask.whyNot != "" {
		return "", http.StatusConflict, ask.whyNot
	}
	if why := d.remember.cantKeep(); why != "" {
		return "", http.StatusConflict, why
	}
	look := d.databaseLookNow()
	d.mu.Lock()
	open := d.databaseOpenSaid(look)
	d.mu.Unlock()
	if open != "" { // opened to a hire since the ask
		return "", http.StatusConflict, open
	}
	// A grant and a hired GM never stand together: the hire's fire would only forget it again.
	if readRegistry(registryPath(), false).gmIsHired() {
		return "", http.StatusConflict, rememberGMHired
	}
	if !d.gmHiring.TryLock() {
		return "", http.StatusConflict, gmBeingHired
	}
	defer d.gmHiring.Unlock()
	f, now := ask.facts, rememberClock()
	id, _ := resumeOf(f.argv)
	g := rememberGrant{V: rememberVersion, ID: newID(), Nonce: randomKey(), Argv: slices.Clone(f.argv), Resume: id,
		Folder: f.folder, ConfigDir: f.configDir, CLI: f.cli, Created: now.UnixMilli(),
		Expires: now.Add(time.Duration(days) * 24 * time.Hour).UnixMilli()}
	if err := d.remember.keep(g); errors.Is(err, errRememberForgotten) {
		return "", http.StatusConflict, rememberForgottenNow
	} else if err != nil {
		return "", http.StatusConflict, rememberNotKept
	}
	key, why := d.gmKeyHeld(nil, true)
	if key == "" {
		d.forgetRemembered()
		return "", http.StatusConflict, why
	}
	return key, 0, ""
}

// forgetRemembered is Forget, from Setup in Smolcorp's own window or the office: the grant goes, and a GM let in
// through it is signed out at once with a new token; one let in by a click is left alone.
func (d *Deck) forgetRemembered() map[string]any {
	had := d.remember.drop()
	written := d.remember.flush()
	d.mu.Lock()
	via := d.gmHand.viaGrant
	d.mu.Unlock()
	signedOut := via && d.rotateGMToken()
	said := "Smolcorp doesn't remember a General Manager."
	switch {
	case via && !signedOut:
		said = "Smolcorp forgot your General Manager, but couldn't sign out the one it let in: " + recordsHeldAnswer
	case signedOut:
		said = "Smolcorp forgot your General Manager, and signed out the one it let in without a click: start it again with smolcorp gm login."
	case had:
		said = "Smolcorp forgot your General Manager: its next login asks you again."
	}
	unrecorded := !written && d.remember.unrecorded()
	switch {
	case unrecorded && recordsHeldOnly():
		said += " " + rememberForgetHeld
	case unrecorded:
		said += " " + rememberForgetUnrecorded
	case !written:
		said += " " + rememberForgetPending
	}
	// On a Mac the Forget moves the generation in config.json's sealed part, which takes a new record key. If that key
	// couldn't be made, a whole copy of config.json from before the Forget would still fit (RTRMBMACSTORE O1): say so.
	if had && d.remember != nil && d.remember.generations && recordsStale() {
		said += " " + rememberForgetStale
	}
	d.Refresh()
	return map[string]any{"forgotten": had, "pending": !written, "unrecorded": unrecorded, "signedOut": signedOut, "said": said}
}

// forgetRoute is POST /setup/gm/remembered/forget, Smolcorp's own window's alone (a browser's Setup gets 403: the
// window-only class, and here where there's no window), with the manager off too.
func (rt *router) forgetRoute(w http.ResponseWriter, r *request) {
	if !rt.deck.ownSettingsWindow() || !rt.deck.isWindowPage(r.Request) {
		writeStatus(w)(http.StatusForbidden, "Forget it in Smolcorp's own Settings window, or in the office.")
		return
	}
	writeJSON(w, http.StatusOK, rt.deck.forgetRemembered())
}

// The office's Forget, POST /remembered/forget: the office's own window and every paired device, never the screen
// saver (accessOffice), as the owner's board's Done is. It reads nothing from the phone.
const rememberedForgetRefusal = "The screen saver only shows the office: it doesn't forget your General Manager."

func init() {
	registerPhoneRoute(phoneRoute{method: http.MethodPost, path: "/remembered/forget", access: accessOffice, refusal: says(rememberedForgetRefusal),
		serve: func(d *Deck, w http.ResponseWriter, _ *request, _ string) {
			writeJSON(w, http.StatusOK, d.forgetRemembered())
		}})
}

// chain is what the system said started the asker (Windows), for Setup's row: the program's own name, then the
// programs that started it, nearest first, as the window's ask shows them. nil where the system wasn't asked or
// couldn't name the program.
func (a askAsker) chain() []string {
	if !a.tried || a.program == "" {
		return nil
	}
	chain := []string{askFolder(a.program[strings.LastIndexAny(a.program, `\/`)+1:])}
	for _, name := range a.from {
		chain = append(chain, askFolder(name))
	}
	return chain
}
