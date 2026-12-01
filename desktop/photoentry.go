package desktop

import (
	"maps"
	"time"
)

// The phone's `photo` on each desk's entry (IMGPHONE, RT126IMG5 N1). A phone has no card (GET /talk is the window's
// alone), so it reads whether a desk takes images from that desk's entry in the snapshot: the desk's own answer,
// {ok, why, note} as photoPlaceOf gives it, with no caller in it. The page adds the rest itself: the network it came
// over (Tailscale or the Wi-Fi) and whether the desk asks something.
//
// The snapshot is made with the deck's lock held, at every change, and photoPlaceOf takes that lock and reads files,
// so it is never asked there. A round of the deck's works every desk's answer out with the lock let go, keeps them
// (Deck.photoEntries), and sends the state again when one changed; sessionEntry only reads what is kept. The round
// runs when a desk comes or goes (changed sees a session that isn't kept, or one kept that has gone), at a launcher's
// connect (its words say whether it takes images), when a desk gets the elsewhere mark, and every photoEntriesEvery for
// what nothing tells the deck of: a settings file edited, a profile line written again, a hire's record or Setup's
// accounts changed. An answer a few seconds old only shows or greys 📷: staging and Send ask photoPlaceOf again, so it
// lets nothing through.
//
// `why` goes whole, as the card has it. The snapshot goes to every phone and peer, and over the Wi-Fi as plain http,
// so it is readable there; but the same entry already carries more than any of these sentences: the desk's name, its
// project and role, and what it is doing (the file it edits, the command it runs). Past the hire's name, already on
// the entry, the only word in them the owner chose is a saved Claude account's name, Setup's label for a folder,
// never its path. A class word for the page to put into words would copy every sentence into the page, where they
// would drift from the card's.

// photoEntriesEvery is how often every desk's `photo` is worked out again with nothing else asking.
const photoEntriesEvery = 10 * time.Second

// photoEntriesFollowed is whether a new deck works the phone's entries out by itself (followPhotoEntries) while photos
// are on: the app's always does. The tests' decks don't (isolate): a test works them out itself, or turns it on.
var photoEntriesFollowed = true

// deskPhotoOf is session id's desk's own `photo`, of agent's: ok with its note, or the first check that refuses it.
// No caller's typing or network is in it. It takes the deck's lock: never call it with the lock held.
func (d *Deck) deskPhotoOf(id string, agent Agent) deskPhoto {
	target, _, why := d.photoPlaceOf(id, agent)
	if why != "" {
		return deskPhoto{Why: why}
	}
	return deskPhoto{OK: true, Note: target.note()}
}

// followPhotoEntries works every desk's `photo` out now, then at each kick and every photoEntriesEvery, until the
// deck's rounds stop. Kicks while it works make one more round: they never queue up.
func (d *Deck) followPhotoEntries() {
	ticker := time.NewTicker(photoEntriesEvery)
	defer ticker.Stop()
	for {
		d.refreshPhotoEntries()
		select {
		case <-d.rounds.stopped:
			return
		case <-ticker.C:
		case <-d.photoKick:
		}
	}
}

// kickPhotoEntries asks followPhotoEntries for a round soon. It never waits.
func (d *Deck) kickPhotoEntries() {
	select {
	case d.photoKick <- struct{}{}:
	default:
	}
}

// refreshPhotoEntries works every desk's `photo` out with the deck's lock let go, keeps them, and sends the state
// again when one changed. A session that ended meanwhile is left out; one that began meanwhile kicks another round
// (photoDesksMoved).
func (d *Deck) refreshPhotoEntries() {
	d.mu.Lock()
	agents := map[string]Agent{}
	for _, s := range d.sessions.All() {
		agents[s.ID] = s.Agent
	}
	d.mu.Unlock()
	fresh := make(map[string]deskPhoto, len(agents))
	for id, agent := range agents {
		fresh[id] = d.deskPhotoOf(id, agent)
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	maps.DeleteFunc(fresh, func(id string, _ deskPhoto) bool { return d.sessions.Get(id) == nil })
	if maps.Equal(fresh, d.photoEntries) {
		return
	}
	d.photoEntries = fresh
	d.changed()
}

// photoDesksMoved kicks a round when a desk came or went since the last one. Changed's, with the lock held.
func (d *Deck) photoDesksMoved() {
	if !photoOn {
		return
	}
	all := d.sessions.All()
	moved := len(all) != len(d.photoEntries)
	for _, s := range all {
		if _, kept := d.photoEntries[s.ID]; !kept {
			moved = true
		}
	}
	if moved {
		d.kickPhotoEntries()
	}
}

// addPhotoEntry puts session id's `photo` on its entry, as last worked out (no 📷 until then), only while photos are
// on (dormant.go): off, the entry has no `photo` at all. It reads what is kept and nothing else. With the lock held.
func (d *Deck) addPhotoEntry(entry map[string]any, id string) {
	if photoOn {
		entry["photo"] = d.photoEntries[id]
	}
}
