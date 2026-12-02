package desktop

import (
	"encoding/json"
	"errors"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

// The core's records of each desk's conversations, and the check of a resumed desk's start (DSGMRESUME §3.3, piece
// R1b).
//
// A conversation in an account's folder is offered to a hire, or refused, by the core's records alone, never by its
// text (B2): so each hire's row keeps every session its desk's own hook key ever named (Sessions), its last one
// (Session) and the one its first start carried on (ResumedFrom). All three are written here and by the engine, never
// by a request (editHire takes a nickname, a state and notes alone). hireRecordsSession reads them for
// resumeRecordsRefusal (hireresume.go).
//
// The office's hires on a launcher's window (a plain hire, or an engine hire's window) report with their launcher's
// own key or, with the sandbox off, through your hooks: neither names a row, so each id heard on such a window is
// kept in its plain hire's row when it has one, or else in the registry's own list (heardSessions), which only the
// core writes. So is a hire in T3 Code's own Claude Code, in its row (RT126GMRES-R1B B1).
//
// And a desk started with a resume is checked at its first SessionStart (resumeStarts): it must name a session of its
// own, never the one it was resumed from, and work in the folder the core checked. Otherwise its watch stops it and
// the hire fails with words, whatever a newer Claude Code changes in its lookup or its fork.

const (
	// deskSessionsMost is how many ids a row keeps while each one's transcript was in the desk's own Claude folder: the
	// first ones, never the newest, so a desk can't push an id out by naming many more (RT126GMRESUMEDR1 N4). A refused
	// one only means a list hides less: such a transcript is never in an account's folder.
	deskSessionsMost = 256
	// deskSessionsUnplacedMost is how many a row keeps while each one's transcript wasn't a plain file in an account's
	// folder when it was named (none named, one the core doesn't take, or one not there yet: transcriptOnDisk). Such an
	// id is no conversation an account's folder holds yet, so ids made up by the many stop here; the desk's own later
	// ones are still kept at their first event once their transcript is on disk (RT126GMRES-R1B O1, RT126GMRES-R1BR1
	// O1′). A desk with the sandbox off can still write such files itself, and so fill the rest of its own share.
	deskSessionsUnplacedMost = 64
	// deskSessionsKeptMost is how many a row keeps in all: an id whose transcript was in an account's folder, or merged
	// from sessions.json, still goes in past the two above. Nothing is ever taken out.
	deskSessionsKeptMost = 1024
	// heardSessionsMost is how many the registry's list keeps of the windows', the first ones; each window keeps
	// deskSessionsMost there at most, or deskSessionsUnplacedMost while its transcripts weren't on disk. At the cap,
	// the ids whose transcript is gone from every account's folder are taken out first (RT126GMRES-R1BR1 N2).
	heardSessionsMost = 4096
	// heardSessionsBeforeMost is how many it keeps of the conversations found at the first start with the records
	// (heardBeforeRecords), beside the windows'.
	heardSessionsBeforeMost = 4096
	// heardSessionsField is the list's field in the registry; heardSessionsSinceField is when the records began, in
	// milliseconds (recordsBegan): when the list was first filled with the conversations from before the records
	// (seedHeardSessions), or else the start of the core that first needed to know. There once it was.
	heardSessionsField      = "heardSessions"
	heardSessionsSinceField = "heardSessionsSince"
	// recordsAheadField is a mark ahead of now that recordsBegan clamped, in milliseconds, kept as a second bound
	// (RT126GMRES-OLDER O2): the latest such mark, if more than one. One that is there but unreadable is
	// recordsUndated (recordsAheadMark).
	recordsAheadField = "heardSessionsAheadUntil"
	// recordsAheadClock and recordsAheadUnreadable are why the records' bound is ahead of now (recordsAheadWhy): a
	// clamped mark still ahead, or one that can't be read.
	recordsAheadClock      = "clock"
	recordsAheadUnreadable = "unreadable"
	// heardBeforeRecords is the list's "by" for a conversation in the folder for hires from before the records.
	heardBeforeRecords = "before-records"
)

// heardPruneEvery is how often, at most, the list's ids are checked against the accounts' folders while it is full.
// A variable, for the tests.
var heardPruneEvery = 10 * time.Minute

// sameSession is whether known names conversation id, whatever its case: Claude Code writes ids in lower case, and a
// Mac's folder finds <ID>.jsonl whatever case it is asked for.
func sameSession(id string) func(known string) bool {
	return func(known string) bool { return id != "" && strings.EqualFold(known, id) }
}

// recordsNameSession is whether the core's records in registry f name conversation id as a desk's: a row's
// (hireNamesSession, fired and failed ones too) or the list of those heard on the office's hires' windows.
func recordsNameSession(f registryFile, id string) bool {
	return slices.ContainsFunc(f.hires, func(h Hire) bool { return hireNamesSession(h, id) }) || heardListOf(f).has(id)
}

// hireRecordsSession is whether hire h's records of its desk's conversations name id: its last session, the one it
// was resumed from, or any its key named.
func hireRecordsSession(h Hire, id string) bool {
	same := sameSession(id)
	return same(h.Session) || same(h.ResumedFrom) || slices.ContainsFunc(deskSessions(h), same)
}

// deskSessions are the ids of h's Sessions, in the order kept.
func deskSessions(h Hire) []string {
	if h.Sessions == "" {
		return nil
	}
	return strings.Split(h.Sessions, ",")
}

// deskSessionNote is what one hook event sent with a desk's own key says of its conversations.
type deskSessionNote struct {
	Desk, ID string
	// Own: the event's transcript is in the desk's own Claude folder (transcriptKnown took it there). Account: it is
	// in an account's folder (transcriptKnown took it there, the desk having none of its own), or the id was merged from
	// sessions.json. Neither: it named none the core takes. Start: the event is a SessionStart.
	Own, Account, Start bool
	// Path is the transcript named, with Account: the id counts as an account's only while it is a plain file there
	// (transcriptOnDisk). "" for an id merged from sessions.json.
	Path string
}

// transcriptOnDisk is whether the transcript at path is a plain file the reader opens (openTranscript): never a
// link, and never one not written yet.
func transcriptOnDisk(path string) bool {
	info, ok := transcriptInfo(path)
	return ok && info.Mode().IsRegular()
}

// placed is n, its Account dropped when its transcript isn't on disk (deskSessionsUnplacedMost).
func (n deskSessionNote) placed() deskSessionNote {
	if n.Account && n.Path != "" && !transcriptOnDisk(n.Path) {
		n.Account = false
	}
	return n
}

// noted is h with what n says, and whether that changes it.
func (n deskSessionNote) noted(h Hire) (Hire, bool) {
	changed := false
	most := deskSessionsUnplacedMost
	switch {
	case n.Account:
		most = deskSessionsKeptMost
	case n.Own:
		most = deskSessionsMost
	}
	if kept := deskSessions(h); !slices.ContainsFunc(kept, sameSession(n.ID)) && len(kept) < most {
		h.Sessions, changed = strings.Join(append(kept, n.ID), ","), true
	}
	// Its last session, from its own folder's transcript alone, and never the one it was resumed from (N4): with a
	// fork, the new id is the desk's own.
	if n.Start && n.Own && h.Session != n.ID && !sameSession(n.ID)(h.ResumedFrom) && !resumeStarts.resumedFrom(n.Desk, n.ID) {
		h.Session, changed = n.ID, true
	}
	return h, changed
}

// noteDeskSession keeps what n says in its desk's row, fired or not, when it changes it: never with the deck's lock
// held (the registry is written). An id that isn't a conversation's (a UUID) is left out, and so is a key that names
// no row (a launcher's own, "launcher:<id>", never does). It says whether there is such a row.
func noteDeskSession(n deskSessionNote) bool {
	if n.Desk == "" || !t3SessionShape.MatchString(n.ID) {
		return false
	}
	find := func(hires []Hire) int { return slices.IndexFunc(hires, func(h Hire) bool { return h.ID == n.Desk }) }
	held := readRegistry(registryPath(), false).hires
	i := find(held)
	if i < 0 {
		return false
	}
	if !slices.ContainsFunc(deskSessions(held[i]), sameSession(n.ID)) {
		n = n.placed() // only for an id not kept yet: its transcript is looked at once or so
	}
	if _, changed := n.noted(held[i]); !changed {
		return true // most events: nothing new, and nothing written
	}
	_ = updateRegistry(func(f *registryFile) {
		if i := find(f.hires); i >= 0 {
			f.hires[i], _ = n.noted(f.hires[i])
		}
	})
	return true
}

// heardSession is one id of the registry's list: a conversation heard on an office hire's window, by that window
// ("launcher:<id>"), whose hire has no row to keep it in; or one in the folder for hires from before the records, by
// heardBeforeRecords (seedHeardSessions).
type heardSession struct {
	ID string `json:"id"`
	By string `json:"by"`
}

// heardList is a registry's list as read: its ids in the order kept, and each one in lower case, to look up.
type heardList struct {
	list []heardSession
	ids  map[string]bool
}

// has is whether the list names conversation id, whatever its case.
func (l heardList) has(id string) bool { return id != "" && l.ids[strings.ToLower(id)] }

// beforeRecords is whether the list names conversation id, whatever its case, as one found in the folder for your
// hires at the records' first start (heardBeforeRecords).
func (l heardList) beforeRecords(id string) bool {
	return l.has(id) && slices.ContainsFunc(l.list, func(s heardSession) bool { return s.By == heardBeforeRecords && strings.EqualFold(s.ID, id) })
}

// heardLists is the last list read, beside the bytes it was read from, so an event on a hire's window doesn't read
// the whole list again (RT126GMRES-R1BR1 O3′): the core writes a new list whole, never into the old one's bytes.
var heardLists struct {
	sync.Mutex
	raw  json.RawMessage
	read heardList
}

// heardListOf is registry f's list; none when it can't be read (only the core writes it). Its ids are shared: a
// change is made on a copy (setHeardSessions).
func heardListOf(f registryFile) heardList {
	raw := f.rest[heardSessionsField]
	heardLists.Lock()
	defer heardLists.Unlock()
	if len(raw) > 0 && len(raw) == len(heardLists.raw) && &raw[0] == &heardLists.raw[0] {
		return heardLists.read
	}
	var list []heardSession
	if len(raw) > 0 && json.Unmarshal(raw, &list) != nil {
		list = nil
	}
	read := heardList{list: slices.Clip(list), ids: make(map[string]bool, len(list))}
	for _, s := range list {
		read.ids[strings.ToLower(s.ID)] = true
	}
	heardLists.raw, heardLists.read = raw, read
	return read
}

// heardSessions is registry f's list, in the order kept.
func heardSessions(f registryFile) []heardSession { return heardListOf(f).list }

// setHeardSessions makes list registry f's.
func setHeardSessions(f *registryFile, list []heardSession) {
	data, err := json.Marshal(list)
	if err != nil {
		return
	}
	if f.rest == nil {
		f.rest = map[string]json.RawMessage{}
	}
	f.rest[heardSessionsField] = data
}

// heardNote is what an event heard on an office hire's window, or in a hire in T3 Code's own Claude Code, says of its
// conversation, whichever key sent it: Row is the hire's row to keep it in ("" for none), By the window, Path the
// transcript named with Account (deskSessionNote's).
type heardNote struct {
	Row, By, ID, Path string
	Account           bool
}

// heardTake is what the list does with a note.
type heardTake int

const (
	heardNamed      heardTake = iota // the list names it already
	heardTaken                       // it goes in
	heardWindowFull                  // its window's share is full
	heardFull                        // the list is full
)

// take is what list l does with n: an id it hasn't goes in while its window's share and the list have room, the first
// ones kept; the conversations from before the records have a share of their own.
func (n heardNote) take(l heardList) heardTake {
	if l.has(n.ID) {
		return heardNamed
	}
	most, by, windows, before := deskSessionsUnplacedMost, 0, 0, 0
	if n.Account {
		most = deskSessionsMost
	}
	for _, s := range l.list {
		if s.By == heardBeforeRecords {
			before++
		} else {
			windows++
		}
		if s.By == n.By {
			by++
		}
	}
	switch {
	case n.By == heardBeforeRecords && before >= heardSessionsBeforeMost, n.By != heardBeforeRecords && windows >= heardSessionsMost:
		return heardFull
	case n.By != heardBeforeRecords && by >= most:
		return heardWindowFull
	}
	return heardTaken
}

// heardOnHiresWindow is what an event of conversation id on tab, sent with desk's key, says for the records when tab
// is the window of a hire the office made (a launcher it started with a hire's token, or a plain hire's window come
// back without it): nil for any other tab, and for one whose row desk's own key keeps already. path is its transcript
// when it is in an account's folder (account). With the lock held.
func (d *Deck) heardOnHiresWindow(desk, tab, id string, account bool, path string) *heardNote {
	kind, launcher, _ := splitTab(tab)
	window := d.launchers[launcher]
	if kind != "launcher" || window == nil || !window.office && !window.hired && window.plainDesk == "" && window.hireID == "" {
		return nil
	}
	row := window.plainDesk
	if row == "" {
		row = window.hireID
	}
	if row != "" && row == desk {
		return nil
	}
	if !account {
		path = ""
	}
	return &heardNote{Row: row, By: launcherDesk(launcher), ID: id, Account: account, Path: path}
}

// noteHeardSession keeps what n says: in its hire's row when there is one, else in the registry's list, when that
// changes it. Never with the deck's lock held. An id that isn't a conversation's is left out. At the list's cap, the
// ids whose transcript is gone are taken out first (pruneHeardSessions); still full, it isn't kept, and the self-test
// says so (heardSessionsCheck).
func noteHeardSession(n heardNote) {
	if !t3SessionShape.MatchString(n.ID) ||
		n.Row != "" && noteDeskSession(deskSessionNote{Desk: n.Row, ID: n.ID, Account: n.Account, Path: n.Path}) {
		return
	}
	list := heardListOf(readRegistry(registryPath(), false))
	if list.has(n.ID) {
		return // most events: one look-up
	}
	if placed := (deskSessionNote{Account: n.Account, Path: n.Path}).placed(); !placed.Account {
		n.Account = false
	}
	switch n.take(list) {
	case heardNamed, heardWindowFull:
		return // a window's share keeps its first ids, whatever it names more
	case heardFull:
		if !pruneHeardSessions() {
			return
		}
	}
	_ = updateRegistry(func(f *registryFile) {
		list := heardListOf(*f)
		if n.take(list) == heardTaken {
			setHeardSessions(f, append(list.list, heardSession{ID: n.ID, By: n.By}))
		}
	})
}

// heardPrunes is when the list at each registry's path was last checked against the accounts' folders.
var heardPrunes = struct {
	sync.Mutex
	at map[string]time.Time
}{at: map[string]time.Time{}}

// pruneHeardSessions takes out of the list every id whose transcript is gone from every account's folder, which no
// list offers any more (RT126GMRES-R1BR1 N2), at most once each heardPruneEvery: whether it took any out. An id whose
// transcript isn't written yet goes too, and is kept again at its next event. Nothing goes when a folder can't be
// read. Never with the deck's lock held.
func pruneHeardSessions() bool {
	path := registryPath()
	heardPrunes.Lock()
	if last, ok := heardPrunes.at[path]; ok && time.Since(last) < heardPruneEvery {
		heardPrunes.Unlock()
		return false
	}
	heardPrunes.at[path] = time.Now()
	heardPrunes.Unlock()
	looked := heardListOf(readRegistry(path, false)).ids
	there, ok := transcriptsOnDisk(claudeDenyProfiles(savedConfig().ClaudeProfiles))
	if !ok {
		return false
	}
	gone := func(s heardSession) bool { id := strings.ToLower(s.ID); return looked[id] && !there[id] }
	pruned := false
	_ = updateRegistry(func(f *registryFile) {
		list := heardListOf(*f).list
		if kept := slices.DeleteFunc(slices.Clone(list), gone); len(kept) < len(list) {
			setHeardSessions(f, kept)
			pruned = true
		}
	})
	if pruned {
		log.Printf("hire: the list of hires' conversations let go of those whose transcript is gone")
	}
	return pruned
}

// transcriptsOnDisk is every conversation id with a transcript in one of accounts' projects folders, of any kind (a
// link too, so nothing a later look could find is taken out); false when a folder there can't be read. An account
// whose folder is gone has none.
func transcriptsOnDisk(accounts []claudeProfile) (map[string]bool, bool) {
	ids := map[string]bool{}
	for _, account := range accounts {
		projects := filepath.Join(account.Dir, "projects")
		folders, err := os.ReadDir(projects)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, false
		}
		for _, folder := range folders {
			link := folder.Type()&fs.ModeSymlink != 0
			if !folder.IsDir() && !link {
				continue
			}
			files, err := os.ReadDir(filepath.Join(projects, folder.Name()))
			if err != nil && !link {
				return nil, false
			}
			for _, file := range files {
				if id, ok := strings.CutSuffix(file.Name(), ".jsonl"); ok && t3SessionShape.MatchString(id) {
					ids[strings.ToLower(id)] = true
				}
			}
		}
	}
	return ids, true
}

// heardListFull is whether the list holds all the windows' ids it may.
func heardListFull() bool {
	windows := 0
	for _, s := range heardSessions(readRegistry(registryPath(), false)) {
		if s.By != heardBeforeRecords {
			windows++
		}
	}
	return windows >= heardSessionsMost
}

// heardSessionsCheck is the self-test's line once the list is full of conversations still on disk: a conversation
// heard on a hire's window from then on isn't kept, and could be offered as yours once it ends (RT126GMRES-R1BR1 N2).
// None while there's room.
func heardSessionsCheck() *check {
	if !heardListFull() || pruneHeardSessions() && !heardListFull() {
		return nil
	}
	return &check{ID: "hiresrecords", Status: checkInfo, Title: "Smolcorp stopped recording hires' conversations",
		Detail: "Its list of the conversations had on the office's hires' windows is full, and each one is still on disk. " +
			"A hire's conversation from now on isn't on it, so once it ends it could be offered to a new hire as one of yours. " +
			"The list makes room as Claude Code clears old conversations away."}
}

// seedHeardSessions puts in the list, once, every conversation in the folder for hires on each account, by
// heardBeforeRecords (RT126GMRES-R1BR1 N1): a plain hire's from before the records is kept in neither its row nor the
// list, and nothing is left to tell it from yours. It only hides: your own conversations in that very folder (not in
// a project in it) are hidden too. A start that finds none writes nothing, and a later one looks again; once some are
// kept, the list is marked (heardSessionsSinceField), and never filled so again. The mark is when the records began
// (recordsBegan), which leaves out a conversation from before them in any folder, this one's too.
func seedHeardSessions(hireFolder string, profiles []claudeProfile) {
	if _, done := readRegistry(registryPath(), false).rest[heardSessionsSinceField]; done {
		return
	}
	folder, ok := existingFolder(hireFolder)
	if !ok {
		return
	}
	var names []string
	for _, spelling := range []string{filepath.Clean(folder), physical(folder)} {
		if name := claudeProjectName(spelling); name != "" && !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	var found []string
	seen := map[string]bool{}
	for _, account := range claudeAccountList(profiles) {
		for _, name := range names {
			files, _ := os.ReadDir(filepath.Join(account.Dir, "projects", name))
			for _, file := range files {
				if id, ok := strings.CutSuffix(file.Name(), ".jsonl"); ok && t3SessionShape.MatchString(id) && !seen[strings.ToLower(id)] {
					seen[strings.ToLower(id)] = true
					found = append(found, strings.ToLower(id))
				}
			}
		}
	}
	if len(found) == 0 {
		return
	}
	_ = updateRegistry(func(f *registryFile) {
		if _, done := f.rest[heardSessionsSinceField]; done {
			return
		}
		// A Mac that never had a desk: these are the owner's own, and nothing before the records is refused
		// (neverHadADesk, FXGMRES-OLDER (a)).
		if neverHadADesk(*f) {
			if f.rest == nil {
				f.rest = map[string]json.RawMessage{}
			}
			f.rest[heardSessionsSinceField], _ = json.Marshal(recordsAlways)
			return
		}
		list := heardListOf(*f)
		kept := slices.Clone(list.list)
		for _, id := range found {
			if (heardNote{By: heardBeforeRecords, ID: id}).take(heardList{list: kept, ids: list.ids}) == heardTaken {
				kept = append(kept, heardSession{ID: id, By: heardBeforeRecords})
			}
		}
		since, _ := json.Marshal(nowMillis())
		setHeardSessions(f, kept)
		f.rest[heardSessionsSinceField] = since
	})
}

// coreStartedAt is when this core started: when the records began, for a Mac with no mark of it yet (recordsBegan).
var coreStartedAt = time.Now()

// recordsAlways is the mark of a Mac that never had a desk when the records began (neverHadADesk): 1 January 1970, so no
// conversation is from before it.
const recordsAlways int64 = 1

// recordsUndated is the records' bound when the old mark (recordsAheadField) is there but can't be read
// (RT126GMRES-OLDERR1 O5): the last millisecond of the year 9999, UTC, so every conversation is from before it.
var recordsUndated = time.UnixMilli(253402300799999)

// recordsBegan is when the core's records of its desks' conversations began on this Mac (heardSessionsSinceField). A
// conversation dated before it is offered by no list and taken by no hire, whatever folder it was had in
// (RT126GMRES-INT N2), but the owner's own pick from Setup's Older group (resumeAsk.Older): a desk's from before the
// records, a plain hire's or one with the sandbox off, could have worked in any folder, and nothing is left to tell it
// from yours. With no mark yet (the first start found nothing to seed), it is this core's start, marked so from now
// on; on a Mac that never had a desk, always (FXGMRES-OLDER (a)). A look at a list or a hire's check can write the
// registry, once. A mark that can't be written leaves this core's start for this run. Never with the deck's lock held.
//
// A mark ahead of now (the clock was ahead at the first look, and put right since) is clamped to now and kept so
// (RT126GMRES-INTR1 O3), the mark it replaced kept beside it (recordsAheadField). That old mark stays a bound: what was
// last written before it is from before the records all the same (RT126GMRES-OLDER O2). A desk of the time before the
// records, working while the clock was ahead, dated its files up to that mark, and once real time passes their dates
// nothing would tell them from the owner's. So the bound is the later of the two, and the owner's own conversations
// written between the clamp and the old mark are under Older too, the owner's click alone: never a GM's. A clamp
// that can't be written keeps the old mark for this run. An old mark that can't be read is recordsUndated: everything
// is older until it is put right (recordsAheadMark, RT126GMRES-OLDERR1 O5). While the bound is ahead of now, Setup and
// adopt say why (recordsAheadWhy), never that the records began then (RT126GMRES-OLDERR1 O1).
func recordsBegan() time.Time {
	now := time.Now()
	read := readRegistry(registryPath(), false)
	if at, ok := recordsMark(read); ok && !at.After(now) {
		return laterTime(at, recordsAheadMark(read))
	}
	bound, fallback := coreStartedAt, coreStartedAt
	err := updateRegistry(func(f *registryFile) {
		at, ok := recordsMark(*f)
		mark := coreStartedAt
		switch {
		case ok && !at.After(now):
			bound = laterTime(at, recordsAheadMark(*f))
			fallback = laterTime(fallback, bound)
			return
		case ok:
			ahead := laterTime(at, recordsAheadMark(*f))
			mark, bound, fallback = time.UnixMilli(now.UnixMilli()), ahead, ahead
			if f.rest == nil {
				f.rest = map[string]json.RawMessage{}
			}
			if !ahead.Equal(recordsUndated) {
				f.rest[recordsAheadField], _ = json.Marshal(ahead.UnixMilli())
			} // one that can't be read is left as it is: no date is written over it
		case neverHadADesk(*f):
			mark, bound = time.UnixMilli(recordsAlways), time.UnixMilli(recordsAlways)
		}
		if f.rest == nil {
			f.rest = map[string]json.RawMessage{}
		}
		f.rest[heardSessionsSinceField], _ = json.Marshal(mark.UnixMilli())
	})
	if err != nil {
		return fallback
	}
	return bound
}

// recordsAheadMark is registry f's clamped mark (recordsAheadField), the zero time for none. One that is there but
// isn't a positive number of milliseconds up to recordsUndated (not a number, 0, negative, null, past the year 9999)
// fails closed (RT126GMRES-OLDERR1 O5), as neverHadADesk takes a sign it can't read for a desk's: it is read as
// recordsUndated, so every conversation is from before the records (under Older, the owner's click alone, never a GM's;
// adopt refused). It stays so until that field is written over with a date or taken out: nothing in Smolcorp does
// either (a clamp leaves it as it is), so it lasts until the registry is put right by hand.
func recordsAheadMark(f registryFile) time.Time {
	raw := f.rest[recordsAheadField]
	if len(raw) == 0 {
		return time.Time{}
	}
	var millis int64
	if json.Unmarshal(raw, &millis) != nil || millis <= 0 || millis > recordsUndated.UnixMilli() {
		return recordsUndated
	}
	return time.UnixMilli(millis)
}

// recordsAheadWhy is why the records' bound since (recordsBegan) is ahead of now, "" when it isn't: a clamped mark
// still ahead (recordsAheadClock), or one that can't be read (recordsAheadUnreadable). Only the old mark can put the
// bound ahead: the mark itself is clamped, and the core's start is past.
func recordsAheadWhy(since, now time.Time) string {
	switch {
	case since.Equal(recordsUndated):
		return recordsAheadUnreadable
	case since.After(now):
		return recordsAheadClock
	}
	return ""
}

// shownMoment is when, as Setup's line of older conversations names a moment: the local day and time, in British
// English, with the year only when it isn't now's (« 28 Dec, 20:54 », « 31 Dec 2025, 00:30 »).
func shownMoment(when, now time.Time) string {
	when, now = when.Local(), now.Local()
	if when.Year() != now.Year() {
		return when.Format("2 Jan 2006, 15:04")
	}
	return when.Format("2 Jan, 15:04")
}

// laterTime is the later of a and b.
func laterTime(a, b time.Time) time.Time {
	if b.After(a) {
		return b
	}
	return a
}

// neverHadADesk is whether this Mac shows no sign of a desk ever, as the records begin with registry f (FXGMRES-OLDER
// (a), RT126GMRES-INTR1 N1): no hire in it, fired ones included, no hire's key, nothing in its list of conversations;
// no registry set aside as unreadable, or unread; no hires folder in the support folder; no session in sessions.json
// that a desk reported; and « Allow a General Manager started by hand » not on in the config (RT126GMRES-OLDER O4: the
// core never kept such a GM's sessions past its run, so one from an earlier run would be listed as the owner's). Any
// sign, or one that can't be read, is a desk's. What it can't see is a Mac
// whose support folder was deleted with a desk's transcripts still in an account's folder: the residual design §5.2
// accepts (« a 1.24/1.25 desk's, marked but offered »).
func neverHadADesk(f registryFile) bool {
	if len(f.hires) > 0 || len(f.keys) > 0 || len(f.hookKeys) > 0 || brokenRegistry(registryPath()) {
		return false
	}
	if raw := f.rest[heardSessionsField]; len(raw) > 0 && string(raw) != "[]" && string(raw) != "null" {
		return false
	}
	for _, sign := range []string{filepath.Join(supportDir, "hires"), filepath.Join(supportDir, "registry.broken.json")} {
		if _, err := os.Lstat(sign); !errors.Is(err, fs.ErrNotExist) {
			return false
		}
	}
	if config, err := os.ReadFile(configFile); !errors.Is(err, fs.ErrNotExist) {
		var fields struct {
			GMByHand bool `json:"gmByHand"`
		}
		if err != nil || json.Unmarshal(config, &fields) != nil || fields.GMByHand {
			return false
		}
	}
	data, err := os.ReadFile(sessionsFile)
	if errors.Is(err, fs.ErrNotExist) {
		return true
	}
	var saved savedDeck
	if err != nil || json.Unmarshal(data, &saved) != nil {
		return false
	}
	return !slices.ContainsFunc(saved.Sessions, func(s savedSession) bool { return s.Desk != "" })
}

// recordsMark is registry f's mark of when the records began, false for none, or one that isn't a date.
func recordsMark(f registryFile) (time.Time, bool) {
	var millis int64
	if raw := f.rest[heardSessionsSinceField]; len(raw) == 0 || json.Unmarshal(raw, &millis) != nil || millis <= 0 {
		return time.Time{}, false
	}
	return time.UnixMilli(millis), true
}

// mergeReportedSessions puts in each desk's row every session sessions.json kept as that desk's (its reportedBy),
// as kept ids (deskSessionsKeptMost): the ids desks reported before their rows kept them (DSGMRESUME §3.3). Run at
// each start, before the sessions are put back: an id already there is left, so in effect it is done once, and a
// session whose event was heard but whose row couldn't be written then is caught up.
func mergeReportedSessions(saved []savedSession) {
	byDesk := map[string][]string{}
	for _, s := range saved {
		if s.Desk != "" && t3SessionShape.MatchString(s.ID) {
			byDesk[s.Desk] = append(byDesk[s.Desk], s.ID)
		}
	}
	merge := func(hires []Hire) bool {
		changed := false
		for i := range hires {
			for _, id := range byDesk[hires[i].ID] {
				h, did := deskSessionNote{Desk: hires[i].ID, ID: id, Account: true}.noted(hires[i])
				hires[i], changed = h, changed || did
			}
		}
		return changed
	}
	if len(byDesk) == 0 || !merge(slices.Clone(readRegistry(registryPath(), false).hires)) {
		return
	}
	_ = updateRegistry(func(f *registryFile) { merge(f.hires) })
}

// resumeStartWords say why a resumed desk was stopped at its start, the Claude Code it ran on named.
func resumeStartWords(version string) string {
	if version == "" {
		version = "unknown"
	}
	return "Claude Code didn't start this conversation as Smolcorp expects (version " + version + "). Start fresh, or tell Smolcorp's makers"
}

// resumeStartCheck is one resumed start's check: what it was resumed from (a desk's own copy, and the session it was
// copied from), the folder it must work in (checked, links resolved), the Claude Code it started on, and how its first
// SessionStart went.
type resumeStartCheck struct {
	from            []string
	folder, version string
	passed          bool
	refused         string
}

// resumeStartChecks are the resumed starts not yet let go by their watch, by hire.
type resumeStartChecks struct {
	mu     sync.Mutex
	byDesk map[string]*resumeStartCheck
}

var resumeStarts = &resumeStartChecks{byDesk: map[string]*resumeStartCheck{}}

// arm says hire hireID's start about to be made resumes conversation from, in folder: its first SessionStart is
// checked (heard), and its watch counts it started only once that passed. A new start's check takes the place of an
// older one's. From is every session it goes on from: a desk's own copy, then the session it was copied from (Bring
// back, resumeOwnCopy); its first SessionStart names neither.
func (c *resumeStartChecks) arm(hireID, folder string, from ...string) {
	text, _ := claudeVersion()
	c.mu.Lock()
	defer c.mu.Unlock()
	c.byDesk[hireID] = &resumeStartCheck{from: from, folder: folder, version: versionNumbers.FindString(text)}
}

// forget lets hire hireID's check go: its watch has its answer, or its start was refused.
func (c *resumeStartChecks) forget(hireID string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.byDesk, hireID)
}

// placeFor is cwd with its links resolved, for desk's SessionStart while its check waits and cwd as written isn't the
// folder checked; "" otherwise. The deck asks before it takes its lock, so a slow path a desk names holds up only
// its own event (RT126GMRES-R1B O5).
func (c *resumeStartChecks) placeFor(desk, event, cwd string) string {
	c.mu.Lock()
	check := c.byDesk[desk]
	waiting := check != nil && !check.passed && check.refused == "" && event == "SessionStart" && filepath.IsAbs(cwd) &&
		filepath.Clean(cwd) != check.folder
	c.mu.Unlock()
	if !waiting {
		return ""
	}
	return physical(cwd)
}

// heard is heardAt, cwd's links resolved here.
func (c *resumeStartChecks) heard(desk, event, id, cwd string, own bool) {
	c.heardAt(desk, event, id, cwd, c.placeFor(desk, event, cwd), own)
}

// heardAt takes an event of desk's, sent with its own key, while its check waits, as the deck takes it in (with the
// deck's lock held, so the start's watch sees the session and the check's answer together), place being cwd with its
// links resolved (placeFor):
//   - any event naming the conversation it was resumed from refuses it: its session isn't its own (N4);
//   - its first SessionStart passes it only when its transcript is in its own Claude folder and it works in the
//     folder checked, as Claude Code reports its folder; any other refuses it.
//
// Other events before it change nothing. Once answered, the check hears nothing more.
func (c *resumeStartChecks) heardAt(desk, event, id, cwd, place string, own bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	check := c.byDesk[desk]
	if check == nil || check.passed || check.refused != "" {
		return
	}
	switch {
	case slices.ContainsFunc(check.from, sameSession(id)):
		check.refused = resumeStartWords(check.version)
	case event != "SessionStart":
	case own && id != "" && filepath.IsAbs(cwd) && (filepath.Clean(cwd) == check.folder || place != "" && place == check.folder):
		check.passed = true
	default:
		check.refused = resumeStartWords(check.version)
	}
}

// stop refuses hire hireID's check in words while it still waits, as if its start had: its watch takes it back at its
// next look (a GM's bring back at a clean stop, or its "Stop it now", FXBRINGBACKWAIT R1). False when none waits: one
// passed or refused stays as it went.
func (c *resumeStartChecks) stop(hireID, words string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	check := c.byDesk[hireID]
	if check == nil || check.passed || check.refused != "" {
		return false
	}
	check.refused = words
	return true
}

// verdict is how hire hireID's resumed start went: passed, or refused and why. A hire with no check waiting has
// passed: nothing of its start is checked here.
func (c *resumeStartChecks) verdict(hireID string) (passed bool, refused string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	check := c.byDesk[hireID]
	if check == nil {
		return true, ""
	}
	return check.passed, check.refused
}

// unanswered is the words for hire hireID's resumed start when its check still waits for a SessionStart that passes:
// a start heard from but never let go, at its watch's end (RT126GMRES-R1B O3).
func (c *resumeStartChecks) unanswered(hireID string) (words string, waiting bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	check := c.byDesk[hireID]
	if check == nil || check.passed || check.refused != "" {
		return "", false
	}
	return resumeStartWords(check.version), true
}

// resumedFrom is whether desk's start under check was resumed from conversation id.
func (c *resumeStartChecks) resumedFrom(desk, id string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	check := c.byDesk[desk]
	return check != nil && slices.ContainsFunc(check.from, sameSession(id))
}
