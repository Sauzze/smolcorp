package desktop

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// The front desk: the registry of hires, kept in registry.json in the support
// folder, joined with the sessions the deck follows into the team that
// GET /setup/gm/team answers. Mirrors Sources/AgentDeck/FrontDesk.swift; the
// wire formats are Tests/fixtures/frontdesk/team.json, registry.json and
// registry-edit.json. Nothing here writes a new hire: that is the hire engine's.

const (
	registryVersion = 1
	longestNickname = 40
	longestNotes    = 2000
)

var hireStates = []string{"starting", "working", "idle", "fired", "failed"}

// frontDeskMu serializes edits of the registry file.
var frontDeskMu sync.Mutex

// Hire is what the app knows of one hire. Only nickname, state and notes are
// ever edited from outside.
type Hire struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Nickname string `json:"nickname"`
	Role     string `json:"role"`
	// Folder is the folder it was hired into, Worktree its own worktree, "" for none: read only through Hire's checked
	// accessors to act there, and through storedOnly to compare (hirepath.go, FXCOREWORKTREES126).
	Folder     hirePath `json:"folder"`
	Branch     string   `json:"branch"`
	Worktree   hirePath `json:"worktree"`
	Repo       string   `json:"repo"`
	TmuxSocket string   `json:"tmuxSocket"`
	// TmuxProgram is the tmux that started that server (1.26): it keeps driving it while the file is there.
	// Written only when known, so a 1.25 row is as it was, and read as "today's order" (findTmux).
	TmuxProgram string `json:"tmuxProgram,omitempty"`
	// TmuxServer is the pid of a sandboxed desk's tmux server, as the core checked it at its start (SA-M6, SANDBOX-PLAN
	// §A5.2 step 9): the only server its guarded tmux may talk to. Written only then.
	TmuxServer int `json:"tmuxServer,omitempty"`
	// TmuxPane is the pid of the process its tmux started for the desk's start (its helper, which becomes its agent), as
	// that start said it, and TmuxPaneStarted when that process started (processStartedAt). Unguarded says why the desk
	// no longer counts as guarded: its pane was found running another process (SA-M7, RT126SG2R2 N1, N2). Each written
	// only when known.
	TmuxPane        int    `json:"tmuxPane,omitempty"`
	TmuxPaneStarted int64  `json:"tmuxPaneStarted,omitempty"`
	Unguarded       string `json:"unguarded,omitempty"`
	// TmuxPaneID is the pane the start TmuxPane records made, as its tmux named it (%0): the one tab the prune asks that
	// process about (deskPaneRuns, FXDESKPRUNER1). Written with TmuxPane.
	TmuxPaneID string `json:"tmuxPaneID,omitempty"`
	// BringBack is a GM's bring back whose start hasn't passed its check (gmbringback.go, FXBRINGBACKWAIT R1 N2):
	// "unchecked <the session it went on from>" while its watch runs, "stopped" once a quit took it back. The next start
	// takes back one a crash left unchecked, and Setup's row says either.
	BringBack string `json:"bringBack,omitempty"`
	// Sandboxed: its last start was in its sandbox, its server checked as TmuxServer says (SA-X13). A desk started
	// before this version, while the sandbox was off, or anywhere else has it false, and keeps that tag until it starts
	// again (inSandbox, sandboxswitch.go). Written only when true.
	Sandboxed bool `json:"sandboxed,omitempty"`
	// StartDatabase is what its last start in its sandbox did with the local databases, written with Sandboxed
	// (startDatabaseOf): startDatabaseOpen when that start opened them to it (AQ21's opt-in on), startDatabaseShut when
	// it didn't. "" for a row no such start wrote, one from before 1.26.6 among them: the database rule then goes by when
	// its process started (gmremember.go's databaseRowOpen).
	StartDatabase string `json:"startDatabase,omitempty"`
	// ViaLauncher: the hire engine made it in a window run by the launcher, which is known by this hire's id.
	ViaLauncher bool    `json:"viaLauncher,omitempty"`
	Account     string  `json:"account"`
	Model       string  `json:"model"`
	Ports       string  `json:"ports"`
	Brief       string  `json:"brief"`
	Started     float64 `json:"started"`
	State       string  `json:"state"`
	Notes       string  `json:"notes"`
	// Where its agent runs: "" in a terminal of Smolcorp's, t3Engine ("t3") in T3 Code (t3desk.go), with its
	// thread's id and link there. Written only when set, so every other hire's row is as it always was.
	Engine   string `json:"engine,omitempty"`
	T3Thread string `json:"t3Thread,omitempty"`
	T3Link   string `json:"t3Link,omitempty"`
	// Where a hire in T3 Code's desk is in the office (t3desks.go): its floor (0 for the ground floor, 1 for 2F up
	// to 5 for 6F) and its desk there, so it sits there again after a restart; nil for where there's room. Written
	// only for a hire in T3 Code, as the Mac writes them.
	T3Floor *int `json:"t3Floor,omitempty"`
	T3Desk  *int `json:"t3Desk,omitempty"`
	// A hire taken over in T3 Code from its own tmux session (t3takeover.go, the Go core's only): its Claude Code
	// session and that session's transcript, kept until Hand back resumes it there. Written only then.
	T3Session    string `json:"t3Session,omitempty"`
	T3Transcript string `json:"t3Transcript,omitempty"`
	// T3Copied: T3Transcript is the copy Take over made in ~/.claude of a transcript from the desk's own Claude folder
	// (SA-X8), the one Hand back brings back there and then takes away. Set only by Take over, in the same save as
	// the copy's place, and cleared with it: never told from where a transcript is (RT126SAX9R2 F2).
	T3Copied bool `json:"t3Copied,omitempty"`
	// T3LetGo: a Hand back let it go from T3 Code but couldn't resume it, as it has no Claude folder of its own
	// (t3LetGoUnresumed). Set only by that Hand back, and cleared by a Take over and by a Hand back that resumes it:
	// no state a Take over leaves on record, stopped anywhere, is ever taken for it (RT126GMRES-AGENTMODER3 N1).
	T3LetGo bool `json:"t3LetGo,omitempty"`
	// The core's records of its desk's conversations (DSGMRESUME §3.3, hiresessions.go), each written by the core alone
	// and never by editHire. Session is its last session, from a SessionStart its own key sent whose transcript is in
	// its own Claude folder, never the one it was resumed from. ResumedFrom is the conversation its first start carried
	// on, saved before that start. Sessions is every id its key ever named, wherever its transcript was, never one taken
	// out again (RT126GMRESUMEDR1 N4): what keeps a desk's conversation from being offered as the owner's. By id with a
	// comma between: text, so a row stays comparable.
	Session     string `json:"session,omitempty"`
	ResumedFrom string `json:"resumedFrom,omitempty"`
	Sessions    string `json:"sessions,omitempty"`
	// Scope: a General Manager the owner hired held to one project (gmscope.go), as the full path of that
	// project; written only when set. Go only: the Mac's Swift engine has no scope (M7).
	Scope string `json:"scope,omitempty"`
	// ScopeRoles: for a GM held to a demo's project, the roles the demo offers, the only ones it may hire
	// (gmscope.go), by id with a comma between; written only then. Text, so a row stays comparable.
	ScopeRoles string `json:"scopeRoles,omitempty"`
	// FolderResolved is, for a hire with no worktree of its own, the folder it was hired into as the rule judged it at
	// its hire, its links resolved (on a Mac): every start checks the folder still resolves there (deskPlacedWords).
	// Written only then; a row from before 1.26.0 has none, and its first start keeps one (FXGMHIRENOGIT126R4, R10).
	FolderResolved string `json:"folderResolved,omitempty"`
	// FolderID is that folder's identity at its hire, its device and inode (folderIdentity, on a Mac): every check of
	// the folder compares it too, so a real folder renamed into its place since is told apart (FXRC3FIX, RT126RC3's
	// F1). Written only then; a row kept without one gets it at its first start, as FolderResolved (D21).
	FolderID string `json:"folderID,omitempty"`
}

// liveSession is a session as the deck follows it, with where it sits.
type liveSession struct {
	ID, Agent, Folder, Project, State, Model string
	Floor, Desk                              *int
	LastEventAt                              float64
	// KeyedDesk is the desk with a hook key of its own whose tab the session is on (hookkeys.go), or "".
	KeyedDesk string
}

// Contact is one pair who may write to each other: from may write to to
// (FrontDesk.swift Contact). A two-way pair is two of these.
type Contact struct {
	From string `json:"from"`
	To   string `json:"to"`
}

// registryFile holds the hires, the pairs who may write to each other, the
// hash of each hire's send key (hire id to SHA-256 hex, never the key), the
// hash of each desk's hook key alike (hookkeys.go), and, kept untouched,
// whatever else the file has.
type registryFile struct {
	hires    []Hire
	contacts []Contact
	keys     map[string]string
	hookKeys map[string]string
	// roots are the desks' roots on a Mac, and handedOver whether their keys were made new for it (deskroots.go).
	roots      map[string]deskRoot
	handedOver bool
	rest       map[string]json.RawMessage
}

// readRegistry is the registry the core holds (§3.2, RT126SK1 B4): the file is read once, the first time it's
// asked for (as the core starts), and from then on only written, on every system. What another program writes into
// it while the core runs counts for nothing, now or, on a Mac, at the next start (records_registry.go).
//
// A file that is there but can't be read gives an empty registry; with aside set (the edit path only) it is also
// moved to registry.broken.json, so a later save can't wipe what might be mended. A read route passes false and
// leaves the file where it is, until an edit.
func readRegistry(path string, aside bool) registryFile {
	if held, ok := heldRegistryFor(path); ok {
		if aside && takeBrokenRegistry(path) {
			setAside(path)
		}
		return held
	}
	file, broken := readRegistryFile(path, aside)
	holdRegistry(path, file)
	if broken && !aside {
		markBrokenRegistry(path)
	}
	return file
}

// readRegistryFile is the registry the file at path holds, as the core first reads it, and whether it was there but
// couldn't be read.
func readRegistryFile(path string, aside bool) (registryFile, bool) {
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return registryFile{}, false
		}
		registryDropped()
		return unreadable(path, aside), true
	}
	file, ok := parseRegistry(data)
	if !ok {
		registryDropped()
		return unreadable(path, aside), true
	}
	// Its permissions are a sealed record (records_registry.go): one another program changed doesn't count.
	return vouchRegistry(data, file), false
}

// readRegistryData is the registry data holds, or an empty one if it can't be read.
func readRegistryData(data []byte) registryFile {
	file, _ := parseRegistry(data)
	return file
}

// parseRegistry reads a registry file's bytes: false if they aren't one.
func parseRegistry(data []byte) (registryFile, bool) {
	var raw map[string]json.RawMessage
	var version int
	var hires []Hire
	var contacts []Contact
	var keys, hookKeys map[string]string
	var roots map[string]deskRoot
	var handedOver bool
	// Contacts and keys that can't be read make the file unreadable, as on the Mac (FrontDesk.swift load).
	if json.Unmarshal(data, &raw) != nil || json.Unmarshal(raw["version"], &version) != nil || version > registryVersion ||
		(raw["hires"] != nil && json.Unmarshal(raw["hires"], &hires) != nil) ||
		(raw["contacts"] != nil && json.Unmarshal(raw["contacts"], &contacts) != nil) ||
		(raw["keys"] != nil && json.Unmarshal(raw["keys"], &keys) != nil) ||
		(raw["hookKeys"] != nil && json.Unmarshal(raw["hookKeys"], &hookKeys) != nil) ||
		(raw["roots"] != nil && json.Unmarshal(raw["roots"], &roots) != nil) ||
		(raw["handedOver"] != nil && json.Unmarshal(raw["handedOver"], &handedOver) != nil) {
		return registryFile{}, false
	}
	for i, h := range hires {
		if h.ID == "" || h.Name == "" || h.Folder.none() {
			return registryFile{}, false
		}
		hires[i].Folder = keptPath(projectFolder(h))
	}
	delete(raw, "version")
	delete(raw, "hires")
	delete(raw, "contacts")
	delete(raw, "keys")
	delete(raw, "hookKeys")
	delete(raw, "roots")
	delete(raw, "handedOver")
	delete(raw, sealedPartField)
	return registryFile{hires: hires, contacts: contacts, keys: keys, hookKeys: hookKeys, roots: roots, handedOver: handedOver, rest: raw}, true
}

// projectFolder is a hire's folder as the contract's registry.json has it: the project it was hired into.
// A row the Go core wrote before 1.25 has the worktree there (or a folder in it): it is read as the same
// place in the repo, and written so at the registry's next save. Only the row's spellings are compared (storedOnly).
func projectFolder(h Hire) string {
	if h.Worktree.none() || h.Repo == "" {
		return h.Folder.storedOnly()
	}
	worktree, folder := filepath.Clean(h.Worktree.storedOnly()), filepath.Clean(h.Folder.storedOnly())
	if folder == worktree {
		return h.Repo
	}
	if rest, inside := strings.CutPrefix(folder, worktree+string(filepath.Separator)); inside {
		return filepath.Join(h.Repo, rest)
	}
	return h.Folder.storedOnly()
}

func unreadable(path string, aside bool) registryFile {
	if !aside {
		return registryFile{}
	}
	return setAside(path)
}

func setAside(path string) registryFile {
	aside := filepath.Join(filepath.Dir(path), "registry.broken.json")
	_ = os.Remove(aside)
	_ = os.Rename(path, aside)
	return registryFile{}
}

func (f registryFile) save(path string) error {
	_, err := f.saveAsking(path)
	return err
}

// saveAsking is save, and the hires whose listing it asked for. A hire gone by any way (a fire, a failed start, the
// GM's edit, T3 Code's) has what it left named .claude or .mcp.json in its place listed and held for you
// (CLAUDEPLANT1): one listing for every path to a gone state. It's asked for here, on record, and listed by the
// worker once frontDeskMu is let go (FXCLAUDESUMOPENR3 B, claudePending): its mark is written before the registry,
// so the record key the registry's write moves to (a hire made gone takes authority away, registryTightens) seals
// it, and a copy of the record from before it no longer fits.
func (f registryFile) saveAsking(path string) ([]string, error) {
	before, _ := heldRegistryFor(path)
	var gone []Hire
	for _, h := range f.hires {
		if !isOpen(h) && slices.ContainsFunc(before.hires, func(was Hire) bool { return was.ID == h.ID && isOpen(was) }) {
			gone = append(gone, h)
		}
	}
	asked := askClaudeListings(gone, false, true)
	return asked, f.write(path)
}

// write writes f as the registry at path, and holds it. A desk no longer open keeps no root, nor any key in memory;
// on a Mac the registry is marked as one whose desks' keys are handed over (deskroots.go: deskCutOver runs only on a
// registry an older version wrote).
func (f registryFile) write(path string) error {
	var dropped []string
	f.roots, dropped = openRoots(f)
	forgetDeskKeys(dropped...)
	f.handedOver = f.handedOver || gmHandOverHere
	if filepath.Base(path) != registryName {
		fields, err := f.fields()
		if err != nil {
			return err
		}
		data, err := json.MarshalIndent(fields, "", "  ")
		if err == nil {
			err = writePrivate(path, data)
		}
		if err == nil {
			holdRegistry(path, f)
		}
		return err
	}
	// A sealed record (records.go): what takes authority away is written under a new record key (registryTightens).
	old, held := heldRegistryFor(path)
	if err := keepRecord(registryName, f.writer(path), held && registryTightens(old, f)); err != nil {
		return err
	}
	holdRegistry(path, f)
	return nil
}

// fields are the registry file's fields as f holds them, its seal aside.
func (f registryFile) fields() (map[string]json.RawMessage, error) {
	hires := []Hire{}
	for _, h := range f.hires {
		// Where a desk sits is a hire in T3 Code's alone, as the Mac writes it.
		if h.Engine == "" {
			h.T3Floor, h.T3Desk = nil, nil
		}
		hires = append(hires, h)
	}
	out := map[string]any{"version": registryVersion, "hires": hires}
	for k, v := range f.rest {
		out[k] = v
	}
	// Left out while empty, so a registry without them is written as it was.
	if len(f.contacts) > 0 {
		out["contacts"] = f.contacts
	}
	if len(f.keys) > 0 {
		out["keys"] = f.keys
	}
	if len(f.hookKeys) > 0 {
		out["hookKeys"] = f.hookKeys
	}
	if len(f.roots) > 0 {
		out["roots"] = f.roots
	}
	if f.handedOver {
		out["handedOver"] = true
	}
	data, err := json.Marshal(out)
	if err != nil {
		return nil, err
	}
	var fields map[string]json.RawMessage
	err = json.Unmarshal(data, &fields)
	return fields, err
}

// writer writes the registry at path as f holds it now, sealed under the key given (records.go's recordWriter).
func (f registryFile) writer(path string) recordWriter {
	fields, err := f.fields()
	part := registrySecurityPart(f)
	return func(key []byte, prev string) error {
		if err != nil {
			return err
		}
		data, err := withPartSeal(fields, key, prev, registryName, part)
		if err != nil {
			return err
		}
		return writePrivate(path, data)
	}
}

// contactsJSON is the pairs as gm team and POST /setup/gm/contacts answer them:
// a list, never null.
func (f registryFile) contactsJSON() []Contact {
	if f.contacts == nil {
		return []Contact{}
	}
	return f.contacts
}

// isNull says whether a raw JSON value is null, which would otherwise decode
// into a string as "" and wipe the field.
func isNull(v json.RawMessage) bool { return string(bytes.TrimSpace(v)) == "null" }

type refusal struct {
	status  int
	message string
}

// editHire changes the nickname, state or notes of the hire `id`, and nothing
// else; anything more is refused whole, with nothing changed. session is how its
// session is looked at (Deck.deskSession): a hire is never marked fired or failed
// here while it still runs, or while its start is under way (goneWhileRunning).
func editHire(path string, body []byte, session func(Hire) deskLook) (Hire, *refusal) {
	var given map[string]json.RawMessage
	if json.Unmarshal(body, &given) != nil {
		return Hire{}, &refusal{http.StatusBadRequest, "Send {id, nickname, state, notes}."}
	}
	var others []string
	for k := range given {
		if k != "id" && k != "nickname" && k != "state" && k != "notes" {
			others = append(others, k)
		}
	}
	slices.Sort(others)
	if len(others) > 0 {
		return Hire{}, &refusal{http.StatusBadRequest, "Only a hire's nickname, state and notes can be changed here, not " + strings.Join(others, ", ") + "."}
	}
	var id string
	if json.Unmarshal(given["id"], &id) != nil || id == "" {
		return Hire{}, &refusal{http.StatusBadRequest, "Say which hire, by its id."}
	}
	if len(given) < 2 {
		return Hire{}, &refusal{http.StatusBadRequest, "Give a nickname, a state or notes to change."}
	}
	refused, looked := goneWhileRunning(path, given["state"], id, session)
	if refused != nil {
		return Hire{}, refused
	}
	frontDeskMu.Lock()
	defer frontDeskMu.Unlock()
	file := readRegistry(path, true)
	i := slices.IndexFunc(file.hires, func(h Hire) bool { return h.ID == id })
	if i < 0 {
		return Hire{}, &refusal{http.StatusNotFound, "There's no hire with that id."}
	}
	hire := file.hires[i]
	if v, ok := given["nickname"]; ok {
		var text string
		if isNull(v) || json.Unmarshal(v, &text) != nil {
			return Hire{}, &refusal{http.StatusBadRequest, "A nickname is text."}
		}
		text = strings.TrimSpace(text)
		if utf8.RuneCountInString(text) > longestNickname || strings.ContainsAny(text, "\r\n") {
			return Hire{}, &refusal{http.StatusBadRequest, "A nickname is one line of at most 40 characters."}
		}
		hire.Nickname = text
	}
	if v, ok := given["state"]; ok {
		var text string
		if json.Unmarshal(v, &text) != nil || !slices.Contains(hireStates, text) {
			return Hire{}, &refusal{http.StatusBadRequest, "State is one of " + strings.Join(hireStates, ", ") + "."}
		}
		// Never while a Take over holds it, whatever its row says yet, as Setup's fire refuses (fireEngineHireSaid): a
		// row a Take over is still writing isn't one to mark gone (RT126GMRES-AGENTMODER3 N1).
		if (text == "fired" || text == "failed") && isOpen(file.hires[i]) && t3TakingOver(id) {
			return Hire{}, &refusal{http.StatusConflict, t3BeingTakenOver(file.hires[i])}
		}
		// A hire taken over (in T3 Code, or waiting for Hand back) is handed back first, as a fire is refused: marked
		// gone, Hand back would never be offered again and T3 Code's project would stay (RM5c2 N2). One Hand back let go
		// from T3 Code but couldn't resume (t3LetGoUnresumed) has nothing of T3 Code's left: Hand back says to fire it.
		if (text == "fired" || text == "failed") && isOpen(file.hires[i]) && file.hires[i].T3Session != "" && !t3LetGoUnresumed(file.hires[i]) {
			return Hire{}, &refusal{http.StatusConflict, calledHire(file.hires[i]) + " was taken over in T3 Code: hand it back first, then mark it " + text + "."}
		}
		// Again under the lock: a start under way now, or a row the look didn't find open and ended, is never marked
		// gone (gonedesk.go, RT126GMEDIT1 B1).
		if (text == "fired" || text == "failed") && isOpen(file.hires[i]) && (!looked || startUnderWay(id)) {
			return Hire{}, stillStarting(file.hires[i], text)
		}
		// Letting a hire go while the records' key can't be read would last only until the restart (records.go's
		// refusedWhileHeld, RT126SK1R4 follow-up 2).
		if (text == "fired" || text == "failed") && recordsHeldOnly() {
			return Hire{}, &refusal{http.StatusConflict, recordsHeldAnswer}
		}
		hire.State = text
	}
	if v, ok := given["notes"]; ok {
		var text string
		if isNull(v) || json.Unmarshal(v, &text) != nil || utf8.RuneCountInString(text) > longestNotes {
			return Hire{}, &refusal{http.StatusBadRequest, "Notes are text of at most 2000 characters."}
		}
		hire.Notes = text
	}
	file.hires[i] = hire
	if file.save(path) != nil {
		return Hire{}, &refusal{http.StatusInternalServerError, "Couldn't save the change."}
	}
	return hire, nil
}

// physical is a path, absolute and with its links resolved, as a session's
// folder may be written one way and a worktree kept the other. "" stays "", and
// a path that isn't there yet comes back absolute and cleaned, unresolved.
func physical(path string) string {
	if path == "" {
		return ""
	}
	if abs, err := filepath.Abs(path); err == nil {
		path = abs
	}
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		return resolved
	}
	return path
}

// works says whether a live session works where hire does: in its worktree if
// it has one, else in its folder, or the project it was started in.
// The row's paths are compared as stored (storedOnly), and as they resolve: nothing is done there.
func works(s liveSession, h Hire) bool {
	places := map[string]bool{}
	for _, p := range []string{h.Worktree.storedOnly(), h.Folder.storedOnly()} {
		if p != "" {
			places[p], places[physical(p)] = true, true
		}
	}
	for _, p := range []string{s.Folder, s.Project} {
		if p != "" && (places[p] || places[physical(p)]) {
			return true
		}
	}
	return false
}

func seatOrNull(n *int) any {
	if n == nil {
		return nil
	}
	return *n
}

// buildTeam is one row for every hire in the registry, then one for every live
// session no hire matches. A hire that is fired or failed claims no session;
// each session is claimed by at most one hire and a hire by at most one session,
// the first listed. now is in milliseconds; status gives a folder's last STATUS line.
func buildTeam(hires []Hire, live []liveSession, now float64, status func(string) string) []map[string]any {
	return teamRows(hires, readRegistry(registryPath(), false).hookKeys, live, now, status)
}

// teamRows is buildTeam with the registry's hook keys, keyed, read with hires: a desk with a hook key of its own
// claims only the sessions on its own tab, and only it claims them (hookkeys.go).
func teamRows(hires []Hire, keyed map[string]string, live []liveSession, now float64, status func(string) string) []map[string]any {
	claimed := map[string]bool{}
	rows := []map[string]any{}
	for _, h := range hires {
		var session *liveSession
		if h.State != "fired" && h.State != "failed" {
			for i := range live {
				// A hire in T3 Code claims only its own desk, never a session in the folder it was hired from; and
				// no other hire claims a T3 desk (FXT3Da B1, RT3Da2 n1).
				mine := deskWorks(live[i], h, keyed) && !strings.HasPrefix(live[i].ID, t3DeskPrefix)
				if h.Engine == t3Engine {
					mine = live[i].ID == t3DeskID(h.ID)
				}
				if !claimed[live[i].ID] && mine {
					session = &live[i]
					claimed[session.ID] = true
					break
				}
			}
		}
		rows = append(rows, teamRow(&h, session, now, status))
	}
	for i := range live {
		if !claimed[live[i].ID] {
			rows = append(rows, teamRow(nil, &live[i], now, status))
		}
	}
	return rows
}

func teamRow(h *Hire, s *liveSession, now float64, status func(string) string) map[string]any {
	var folder, place, movedNote string
	row := map[string]any{"registered": h != nil, "live": s != nil}
	if h != nil {
		// Its folder and worktree as its row keeps them, for the GM's and Setup's words (storedOnly); its status is read
		// only where it works while that still resolves to itself (checkedPlace), else the row says it isn't read.
		folder = h.Folder.storedOnly()
		var moved error
		if place, moved = h.checkedPlace(); moved != nil {
			place, movedNote = "", placeMovedNote
		}
		row["id"], row["name"], row["nickname"], row["role"] = h.ID, h.Name, h.Nickname, h.Role
		row["branch"], row["worktree"], row["tmuxSocket"], row["account"] = h.Branch, h.Worktree.storedOnly(), h.TmuxSocket, h.Account
		row["started"], row["state"], row["notes"] = h.Started, h.State, h.Notes
		row["model"] = h.Model
		// A hire in T3 Code says so, with its thread; nobody else's row changes.
		if h.Engine != "" {
			row["engine"], row["t3Thread"] = h.Engine, h.T3Thread
		}
		// A desk in its sandbox says so (SA-X13): mail goes only between desks both in theirs, or neither.
		if inSandbox(*h) {
			row["sandboxed"] = true
		}
		// A hire in a launcher's window says so, for Setup's words on what force does to it (FXGMFIREGONE).
		if h.ViaLauncher {
			row["viaLauncher"] = true
		}
	} else {
		folder, place = s.Project, s.Folder
		row["id"], row["name"], row["nickname"], row["role"] = "live:"+s.ID, lastPart(folder), "", ""
		row["branch"], row["worktree"], row["tmuxSocket"], row["account"] = "", "", "", ""
		row["started"], row["state"], row["notes"] = nil, "", ""
		row["model"] = ""
	}
	if s != nil && row["model"] == "" {
		row["model"] = s.Model
	}
	row["folder"] = folder
	// A hire's own folder in the support folder first, where an engine or launcher hire's brief has it write its
	// status, then its place, as the recap reads them (writeRecap, FXSWEEP3P3R1 B2).
	row["status"] = ""
	if h != nil && plainHireID(h.ID) && supportDir != "" {
		row["status"] = status(hireFolder(supportDir, h.ID))
	}
	if row["status"] == "" && place != "" {
		row["status"] = status(place)
	}
	if row["status"] == "" && movedNote != "" {
		row["status"] = movedNote
	}
	row["sessionId"], row["agent"], row["liveState"] = "", "", "gone"
	row["floor"], row["desk"], row["lastEventAt"], row["idleFor"] = nil, nil, nil, nil
	if s != nil {
		row["sessionId"], row["agent"], row["liveState"] = s.ID, s.Agent, s.State
		row["floor"], row["desk"] = seatOrNull(s.Floor), seatOrNull(s.Desk)
		if s.LastEventAt > 0 {
			row["lastEventAt"] = int64(s.LastEventAt)
			row["idleFor"] = int64(max(0, now-s.LastEventAt) / 1000)
		}
	}
	return row
}

// placeMovedNote is a team row's status for a hire whose worktree or folder was moved or replaced since its hire
// (Hire.checkedPlace): its STATUS.md there isn't read, as nothing else of it is (FXCOREWORKTREES126).
const placeMovedNote = "Its worktree or folder was moved or replaced since it was hired, so its status there isn't read."

func cmpOr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// statusLine is the last line with words in it of the STATUS.md a hire keeps,
// in its folder or its .team folder, cut to 200 characters; "" without one.
// Only a plain file's last few kilobytes are read, through the core's reader
// (hirefile.go): a link, a hard link, a pipe or any other kind of file is
// passed over.
func statusLine(folder string) string {
	if !filepath.IsAbs(folder) && !strings.HasPrefix(folder, "/") {
		return ""
	}
	for _, name := range []string{"STATUS.md", filepath.Join(".team", "STATUS.md")} {
		file, info, err := openHireFile(folder, filepath.Join(folder, name))
		if err != nil {
			continue
		}
		offset := max(0, info.Size()-4096)
		data, _ := io.ReadAll(io.NewSectionReader(file, offset, 4096))
		file.Close()
		lines := bytes.FieldsFunc(data, func(r rune) bool { return r == '\n' || r == '\r' })
		for i := len(lines) - 1; i >= 0; i-- {
			line := strings.TrimSpace(string(lines[i]))
			if line == "" {
				continue
			}
			if r := []rune(line); len(r) > 200 {
				return string(r[:199]) + "…"
			}
			return line
		}
	}
	return ""
}

// frontDeskLive is the sessions the deck follows with the floor and desk each
// sits at: the ground floor's by its key, the others' by the building. A hire
// in T3 Code's desk is its live session here, so the team pairs it by its id.
func (d *Deck) frontDeskLive() []liveSession {
	desks := currentHookDesks()
	d.mu.Lock()
	defer d.mu.Unlock()
	desks.launchers = d.launcherHires()
	keys, overflow := d.layout()
	type seat struct{ floor, desk int }
	seats := map[string]seat{}
	for i, key := range keys {
		if key.session != nil {
			seats[key.session.ID] = seat{0, i}
		}
	}
	above, _ := d.seatedBuilding(overflow)
	for floor, people := range above {
		if floor == 0 {
			continue
		}
		for _, p := range people {
			seats[p.person.ID] = seat{floor, p.desk}
		}
	}
	var out []liveSession
	all := d.sessions.All()
	for _, one := range d.t3Seated() {
		all = append(all, one.session)
	}
	for _, s := range all {
		l := liveSession{ID: s.ID, Agent: string(s.Agent), Folder: s.Folder, Project: s.Project,
			State: string(s.State), Model: s.Model, LastEventAt: s.LastEventAt, KeyedDesk: desks.deskOfTab(s.Tab)}
		if at, ok := seats[s.ID]; ok {
			floor, desk := at.floor, at.desk
			l.Floor = &floor
			if desk >= 0 {
				l.Desk = &desk
			}
		}
		out = append(out, l)
	}
	return out
}

// team answers GET /setup/gm/team. A GM started by hand has the GM's role on its session's row, unless a GM is
// hired, which wins (FrontDesk.team's byHandGM).
func (rt *router) team(w http.ResponseWriter) {
	live := rt.deck.frontDeskLive()
	rt.deck.mu.Lock()
	byHand := rt.deck.byHandGMSession()
	names := maps.Clone(rt.deck.config.Layout.Room.Team)
	rt.deck.mu.Unlock()
	file := readRegistry(registryPath(), false)
	now := float64(time.Now().UnixMilli())
	rows := teamRows(file.hires, file.hookKeys, live, now, statusLine)
	// A "starting" row not heard from yet isn't gone while its start is still this core's: under way, watched, or its
	// window running (FXGMHIRETIMEOUT). One whose watch ended with the app that ran it is gone, as before.
	still := rt.deck.startStillOurs()
	for i, row := range rows {
		if i < len(file.hires) && row["live"] == false && file.hires[i].State == "starting" && still(file.hires[i]) {
			row["liveState"] = "starting"
		}
	}
	nameRows(rows, file.hires, live, names)
	// A desk whose hook dropped events says so, and why (hookdrop.go).
	for _, row := range rows {
		if id, _ := row["id"].(string); id != "" && row["registered"] != false {
			if text := rt.deck.hookDropText(id); text != "" {
				row["hookDropped"] = text
			}
		}
	}
	if byHand != "" && !file.gmIsHired() {
		for _, row := range rows {
			if row["registered"] == false && row["sessionId"] == byHand {
				row["role"] = gmRole
			}
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"at": int64(now), "team": t3Decorate(rows, file.hires, rt.deck.t3), "contacts": file.contactsJSON(),
	})
}

// registryPath is where the registry is kept; a var-free function so a test's
// temporary support folder applies.
func registryPath() string { return filepath.Join(supportDir, "registry.json") }
