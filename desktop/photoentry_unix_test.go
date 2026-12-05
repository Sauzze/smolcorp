//go:build !windows

package desktop

import (
	"bytes"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"log"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The phone's `photo` on each desk's entry (IMGPHONE, RT126IMG5 N1): stand-in desks, settings files and Claude
// folders in the test's own folders, no agent or terminal.

// phonePhotoOf is session id's `photo` on its entry in the snapshot every phone reads, made as changed makes it, with
// the deck's lock held; and whether the entry has one.
func phonePhotoOf(t *testing.T, d *Deck, id string) (deskPhoto, bool) {
	t.Helper()
	made := make(chan []byte, 1)
	go func() {
		d.mu.Lock()
		defer d.mu.Unlock()
		made <- d.snapshot()
	}()
	var data []byte
	select {
	case data = <-made:
	case <-time.After(10 * time.Second):
		deckStuck("the snapshot hasn't been made in 10 s with photos on: it waits on the deck's own lock")
	}
	var state struct {
		Keys []struct {
			Session map[string]json.RawMessage `json:"session"`
		} `json:"keys"`
	}
	if err := json.Unmarshal(data, &state); err != nil {
		t.Fatal(err)
	}
	for _, key := range state.Keys {
		if string(key.Session["id"]) != `"`+id+`"` {
			continue
		}
		raw, has := key.Session["photo"]
		var photo deskPhoto
		if has && json.Unmarshal(raw, &photo) != nil {
			t.Fatalf("%s's photo: %s", id, raw)
		}
		return photo, has
	}
	t.Fatalf("%s has no key: %s", id, data)
	return deskPhoto{}, false
}

// deckStuck ends the test binary at once, saying why: the deck's lock stays held, so no cleanup could stop the deck,
// and a panic would wait on them until the run's own timeout.
func deckStuck(why string) {
	fmt.Fprintln(os.Stderr, "--- FAIL: "+why)
	os.Exit(1)
}

// waitForPhonePhotoOf waits up to 3 seconds, well short of a round's photoEntriesEvery, for session id's entry to say
// want.
func waitForPhonePhotoOf(t *testing.T, d *Deck, id string, want deskPhoto, what string) {
	t.Helper()
	var photo deskPhoto
	for end := time.Now().Add(3 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		if photo, _ = phonePhotoOf(t, d, id); photo == want {
			return
		}
	}
	t.Errorf("%s: the entry says %+v, want %+v", what, photo, want)
}

// A phone's entry carries its desk's own `photo` once photos are on, worked out off the lock, and the phones are sent
// it; while they are off (turned off here: on since 1.26.2), the entry has no `photo` at all.
func TestAPhonesEntryCarriesItsDesksPhotoOnlyWhilePhotosAreOn(t *testing.T) {
	d, _ := windowDeck(t)
	turnOff(t, &photoOn)
	turnOn(t, &imagesHere)
	runSessionTakes(t, d, "L1")
	d.refreshPhotoEntries()
	if photo, has := phonePhotoOf(t, d, "s1"); has {
		t.Errorf("photos off: the entry has %+v", photo)
	}
	imagesOn(t)
	if photo, has := phonePhotoOf(t, d, "s1"); !has || photo != (deskPhoto{OK: true, Note: photoNoteRun}) {
		t.Errorf("photos on: %+v %v", photo, has)
	}
	// A desk new since the last round has no 📷 until the next one works it out.
	changes := make(chan struct{}, 8)
	d.mu.Lock()
	d.photoEntries = nil
	d.OnChange = func() { changes <- struct{}{} }
	d.mu.Unlock()
	if photo, has := phonePhotoOf(t, d, "s1"); !has || photo != (deskPhoto{}) {
		t.Errorf("not worked out yet: %+v %v", photo, has)
	}
	d.refreshPhotoEntries()
	if photo, _ := phonePhotoOf(t, d, "s1"); photo != (deskPhoto{OK: true, Note: photoNoteRun}) {
		t.Errorf("worked out: %+v", photo)
	}
	select {
	case <-changes:
	case <-time.After(5 * time.Second):
		t.Error("the phones weren't sent the desk's photo")
	}
	// A round that finds nothing changed sends nothing.
	d.refreshPhotoEntries()
	select {
	case <-changes:
		t.Error("the phones were sent the same photo again")
	case <-time.After(300 * time.Millisecond):
	}
}

// While photos are off (turned off here: on since 1.26.2), a deck starts no round for the phone's entries, even one
// that would follow them.
func TestNoRoundWorksOutPhotosWhilePhotosAreOff(t *testing.T) {
	turnOff(t, &photoOn)
	saved := host
	t.Cleanup(func() { host = saved })
	d := newTestDeckAfter(t, func() { host, photoEntriesFollowed = nil, true })
	newFakeLauncherAs(t, d, "L1", "/work/api", "", "", "idle-empty", true)
	d.Ingest(map[string]any{"hook_event_name": "Stop", "session_id": "s1", "cwd": "/work/api"}, "claude", "launcher:L1", "", 20)
	d.kickPhotoEntries()
	time.Sleep(300 * time.Millisecond)
	d.mu.Lock()
	entries := d.photoEntries
	d.mu.Unlock()
	if entries != nil {
		t.Errorf("worked out while photos are off: %v", entries)
	}
}

// With photos on, the deck's round follows the desk without being asked by the test: a desk that comes, a launcher's
// words at its connect, and the elsewhere mark each show on the phone's entry within moments, never only at the next
// round's tick.
func TestThePhonesEntryFollowsItsDeskOffTheLock(t *testing.T) {
	imagesOn(t)
	saved := host
	t.Cleanup(func() { host = saved })
	d := newTestDeckAfter(t, func() { host, photoEntriesFollowed = nil, true })
	newFakeLauncherAs(t, d, "L1", "/work/api", "", "", "idle-empty", true)
	d.Ingest(map[string]any{"hook_event_name": "Stop", "session_id": "s1", "cwd": "/work/api"}, "claude", "launcher:L1", "", 20)
	waitForPhonePhotoOf(t, d, "s1", deskPhoto{Why: photoNoRunTemp}, "a desk that came")
	must0(t, os.MkdirAll(runTempOf(supportDir, "L1"), 0o700))
	must0(t, os.Chmod(runTempOf(supportDir, "L1"), 0o700))
	d.mu.Lock()
	tab := d.launchers["L1"]
	d.mu.Unlock()
	d.noteLauncherWords("L1", tab, url.Values{"temp": {"own"}, "takes": {"images"}, "cc": {imageFloor}, "config": {""}})
	waitForPhonePhotoOf(t, d, "s1", deskPhoto{OK: true, Note: photoNoteRun}, "its launcher's words")
	// An image Claude Code kept nowhere in the desk's own folder: the mark.
	d.lookAfterAttach(sendOn(t, d).look)
	waitForPhonePhotoOf(t, d, "s1", deskPhoto{Why: photoElsewhere}, "the elsewhere mark")
}

// changed() makes the snapshot with the deck's lock held, at every change: with photos on and a desk at a key, it
// returns, as do a hook's event and a round's own change.
func TestChangedWithPhotosOnNeverWaitsOnItself(t *testing.T) {
	// From the deck's start: a hook's event at its making already makes the snapshot.
	stuck := time.AfterFunc(20*time.Second, func() {
		deckStuck("changed() hasn't returned in 20 s with photos on: the snapshot waits on the deck's own lock")
	})
	defer stuck.Stop()
	d, _ := stageDeck(t)
	d.refreshPhotoEntries()
	d.Refresh()
	d.Ingest(map[string]any{"hook_event_name": "UserPromptSubmit", "session_id": "s1", "cwd": "/work/api"}, "claude", "launcher:L1", "", 30)
	d.mu.Lock()
	d.photoEntries = nil
	d.mu.Unlock()
	d.refreshPhotoEntries()
	if photo, _ := phonePhotoOf(t, d, "s1"); !photo.OK {
		t.Errorf("after: %+v", photo)
	}
}

// deckMethods are the package's methods of *Deck, by name, from its files other than tests (each platform's).
func deckMethods(t *testing.T) map[string][]*ast.FuncDecl {
	t.Helper()
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	methods := map[string][]*ast.FuncDecl{}
	fset := token.NewFileSet()
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, name, nil, parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Recv == nil || fn.Body == nil || len(fn.Recv.List) != 1 || len(fn.Recv.List[0].Names) != 1 {
				continue
			}
			if star, ok := fn.Recv.List[0].Type.(*ast.StarExpr); ok {
				if id, ok := star.X.(*ast.Ident); ok && id.Name == "Deck" {
					methods[fn.Name.Name] = append(methods[fn.Name.Name], fn)
				}
			}
		}
	}
	return methods
}

// underTheLock walks the deck's own methods from start, as they call each other on the same deck, and gives each one
// reached, with the way to it, and the ways that take the deck's lock. What a method hands to a goroutine or a round
// (a go statement, a func literal) runs later, outside the caller's lock, and isn't walked.
func underTheLock(methods map[string][]*ast.FuncDecl, start string) (map[string]string, []string) {
	reached, locks := map[string]string{}, []string{}
	var walk func(name, way string)
	walk = func(name, way string) {
		if _, done := reached[name]; done {
			return
		}
		reached[name] = way
		for _, fn := range methods[name] {
			self := fn.Recv.List[0].Names[0].Name
			var calls []string
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				switch n := n.(type) {
				case *ast.GoStmt, *ast.FuncLit:
					return false
				case *ast.CallExpr:
					sel, ok := n.Fun.(*ast.SelectorExpr)
					if !ok {
						return true
					}
					if mu, ok := sel.X.(*ast.SelectorExpr); ok && mu.Sel.Name == "mu" && (sel.Sel.Name == "Lock" || sel.Sel.Name == "RLock") {
						if id, ok := mu.X.(*ast.Ident); ok && id.Name == self {
							locks = append(locks, way)
						}
					}
					if id, ok := sel.X.(*ast.Ident); ok && id.Name == self && len(methods[sel.Sel.Name]) > 0 {
						calls = append(calls, sel.Sel.Name)
					}
				}
				return true
			})
			for _, call := range calls {
				walk(call, way+" → "+call)
			}
		}
	}
	walk(start, start)
	return reached, locks
}

// RT126IMG5 N1: snapshot runs with the deck's lock held, so neither it nor sessionEntry ever asks whether a desk takes
// images (photoTaking and the checks behind it take that lock and read files), nor reaches anything that takes the
// lock. The walk itself is shown to see such a call where there is one: from the card's talk.
func TestTheSnapshotNeverAsksWhetherADeskTakesImages(t *testing.T) {
	methods := deckMethods(t)
	asks := []string{"photoTaking", "deskPhotoOf", "photoPlaceOf", "imageTargetOf", "imageRefusal", "refreshPhotoEntries",
		"staleWords", "otherAccountWords"}
	for _, start := range []string{"snapshot", "sessionEntry"} {
		reached, locks := underTheLock(methods, start)
		if _, ok := reached["addPhotoEntry"]; !ok {
			t.Errorf("%s no longer reaches addPhotoEntry: the walk can't see the entry's photo", start)
		}
		for _, name := range asks {
			if way, ok := reached[name]; ok {
				t.Errorf("%s asks whether a desk takes images: %s", start, way)
			}
		}
		for _, way := range locks {
			t.Errorf("%s takes the deck's lock it holds: %s", start, way)
		}
	}
	reached, locks := underTheLock(methods, "talk")
	if _, ok := reached["photoTaking"]; !ok || len(locks) == 0 {
		t.Errorf("the walk from talk sees no photoTaking or no lock: %v", locks)
	}
}

// §6, for each class: the window's card (GET /talk, its typing fine) and the phone's entry say the same ok, why and
// note, the entry worked out by the round.
func TestTheCardAndThePhonesEntryAgreeForEachClass(t *testing.T) {
	// A Mac's whole: its desks start in their sandbox too, so a hire started before the update is told the Mac's restart
	// words. Off a Mac they are never asked: images are refused first (FXCIPORT).
	playSandboxedHere(t, true)
	d, _ := stageDeck(t)
	agree := func(class, why, note string) {
		t.Helper()
		d.refreshPhotoEntries()
		entry, has := phonePhotoOf(t, d, "s1")
		card, _ := talkCardOf(t, d, "s1")["photo"].(map[string]any)
		cardNote, _ := card["note"].(string)
		if !has || card["ok"] != entry.OK || card["why"] != entry.Why || cardNote != entry.Note {
			t.Errorf("%s: the card says %v, the entry %+v", class, card, entry)
		}
		if entry != (deskPhoto{OK: why == "", Why: why, Note: note}) {
			t.Errorf("%s: %+v, want %q %q", class, entry, why, note)
		}
	}
	said := func(change func(*launcherWords)) {
		onTab(d, func(tab *launcherTab) {
			tab.said = launcherWords{tempOwn: true, takesImages: true, claudeVersion: imageFloor, configSaid: true}
			change(&tab.said)
		})
	}
	agree("a session started with smolcorp run", "", photoNoteRun)
	said(func(w *launcherWords) { w.tempOwn = false })
	agree("no temp folder of its own", photoNoRunTemp, "")
	said(func(w *launcherWords) { w.flagSettings = true })
	agree("--settings", photoFlagSettings, "")
	said(func(w *launcherWords) { w.claudeConfig = ".claude" })
	agree("a relative Claude folder", photoRelativeConfig, "")
	work := filepath.Join(homeDir, ".claude-work")
	must0(t, os.MkdirAll(work, 0o700))
	d.mu.Lock()
	d.config.ClaudeProfiles = []claudeProfile{{Name: "work", Dir: work}}
	d.mu.Unlock()
	said(func(w *launcherWords) { w.claudeConfig = work })
	agree("another account", "Images go to Claude Code on your main account for now, and this session uses the account work.", "")
	said(func(w *launcherWords) { w.configSaid = false })
	agree("no Claude folder said", photoStartAgain, "")
	said(func(w *launcherWords) { w.claudeVersion = "2.1.300" })
	agree("below the floor", photoBelowFloor, "")
	said(func(w *launcherWords) { w.takesImages = false })
	agree("no takes=images", photoStartAgain, "")
	said(func(*launcherWords) {})
	settings := filepath.Join(homeDir, ".claude", "settings.json")
	writeJSONFile(t, settings, `{"env":{"CLAUDE_CODE_TMPDIR":"/elsewhere"}}`)
	agree("settings that move the temp folder", "Your user settings move Claude Code's temporary folder, so Smolcorp can't keep images sent to this session to itself.", "")
	writeJSONFile(t, settings, `{"env":{}}`)
	if listsAsYou() {
		must0(t, os.Chmod(settings, 0))
		agree("settings that can't be read", "Smolcorp can't read your user settings, so it can't tell where Claude Code keeps images.", "")
		must0(t, os.Chmod(settings, 0o600))
	}
	d.mu.Lock()
	d.photoElsewhere = map[string]bool{"s1": true}
	d.mu.Unlock()
	agree("the elsewhere mark", photoElsewhere, "")
	d.mu.Lock()
	d.photoElsewhere = nil
	d.mu.Unlock()
	imagesHere = false
	agree("off a Mac", photoOffAMac, "")
	imagesHere = true
	// An engine hire in its sandbox, at the profile line that lets it take images, then below it; the hired GM.
	sandboxedHireDesk(t, d, "hire01", true)
	agree("a hire in its sandbox", "", photoNoteOwn)
	deskProfileAt(t, "hire01", oldProfile)
	// Tagged for the images, in its sandbox: the tags' one ending, not "to have it in its sandbox" (RTRMBFINALR3 O3).
	agree("a hire started before the update", "ada wasn't started in a tmux of Smolcorp's own, so it can't be restarted here. "+taggedFireAndHire, "")
	stagingRegistry(t, Hire{ID: "hire01", Name: "Boss", Role: gmRole, Folder: keptPath("/work/api"), State: "working", Sandboxed: true})
	agree("the hired GM before the update", photoGMHireAgain, "")
	stagingRegistry(t, Hire{ID: "hire01", Name: "ada", Folder: keptPath("/work/api"), State: "working", Sandboxed: false})
	deskProfileAt(t, "hire01", "; smolcorp-profile 2\n")
	agree("a hire not in its sandbox", photoNotSandboxed, "")
	// A plain hire: at the line, below it, with its sandbox off, and back with its token spent.
	onTab(d, func(tab *launcherTab) {
		tab.hireID, tab.ownDesk, tab.said = "", "plain-0123456789ab", launcherWords{takesImages: true, claudeVersion: imageFloor}
	})
	deskProfileAt(t, "plain-0123456789ab", "; smolcorp-profile 2\n")
	agree("a plain hire", "", photoNotePlain)
	deskProfileAt(t, "plain-0123456789ab", oldProfile)
	agree("a plain hire started before the update", photoPlainAgain, "")
	onTab(d, func(tab *launcherTab) { tab.sandboxOff = true })
	agree("a plain hire with its sandbox off", photoNotSandboxed, "")
	onTab(d, func(tab *launcherTab) { tab.ownDesk, tab.sandboxOff = "", false })
	agree("a plain hire, its token spent", photoPlainAgain, "")
	// Not a Claude Code desk: the same tab, its session another agent's.
	d.mu.Lock()
	d.sessions.Get("s1").Agent = Codex
	d.mu.Unlock()
	agree("not Claude Code", photoClaudeOnly, "")
}

// The GM started by hand and a desk on your own tmux: classes only a session outside Smolcorp's launchers has. The
// card and the entry agree there too.
func TestTheCardAndThePhonesEntryAgreeOutsideSmolcorpsLaunchers(t *testing.T) {
	imagesOn(t)
	saved := host
	t.Cleanup(func() { host = saved })
	d := newTestDeckAfter(t, func() { host = noBridge{} })
	d.Ingest(map[string]any{"hook_event_name": "Stop", "session_id": "g1", "cwd": "/work/api"}, "claude", "tmux:%1@/tmp/tmux-501/default", "", 20)
	agree := func(class, why string) {
		t.Helper()
		d.refreshPhotoEntries()
		entry, has := phonePhotoOf(t, d, "g1")
		if !has || entry != (deskPhoto{Why: why}) || entry != d.photoTaking("g1", deskTyping{OK: true}, Claude) {
			t.Errorf("%s: the entry says %+v %v, want %q", class, entry, has, why)
		}
		card := talkCardOf(t, d, "g1")
		typing, _ := card["typing"].(map[string]any)
		photo, _ := card["photo"].(map[string]any)
		if typing["ok"] != true || photo["ok"] != false || photo["why"] != why {
			t.Errorf("%s: the card says %v, its typing %v", class, photo, typing)
		}
	}
	agree("your own tmux", photoByHand)
	d.mu.Lock()
	d.config.GMByHand, d.gmHand.seen, d.gmHand.session = true, true, "g1"
	d.mu.Unlock()
	agree("the GM by hand", photoGMByHand)
}

// A settings file that can't be read is logged once, not at each round of the phone's entries, with its words each time.
func TestASettingsFileThatCantBeReadIsLoggedOnce(t *testing.T) {
	settingsLogged.Lock()
	clear(settingsLogged.lines)
	settingsLogged.Unlock()
	var logged bytes.Buffer
	log.SetOutput(&logged)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	unread := []settingsFile{{path: "", kind: kindProject}}
	for range 3 {
		if why := scanSettings(unread); why != "Smolcorp can't read this project's settings, so it can't tell where Claude Code keeps images." {
			t.Errorf("its words: %q", why)
		}
	}
	if n := strings.Count(logged.String(), "this project's settings couldn't be read for images"); n != 1 {
		t.Errorf("logged %d times: %s", n, logged.String())
	}
}
