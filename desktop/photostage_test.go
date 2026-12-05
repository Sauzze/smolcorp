package desktop

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/Sauzze/smolcorp/internal/sandbox"
)

// Staging an image (IMG2a, the image drop's design §3, §5.1–5.2 and §8's rows 2, 4, 5, 7, 11 and 16): generated
// pictures only, stand-in desks, no agent or terminal.

// stagingRegistry puts hires in the registry, as the only ones, as the engine keeps it.
func stagingRegistry(t *testing.T, hires ...Hire) {
	t.Helper()
	if err := updateRegistry(func(f *registryFile) { f.hires = hires }); err != nil {
		t.Fatal(err)
	}
}

// sandboxedHireDesk makes stageDeck's s1 the window of engine hire id, in its sandbox (or not), with its own folder
// and a profile that lets it take images, whose launcher says it takes them.
func sandboxedHireDesk(t *testing.T, d *Deck, id string, sandboxed bool) {
	t.Helper()
	stagingRegistry(t, Hire{ID: id, Name: "ada", Folder: keptPath("/work/api"), State: "working", Sandboxed: sandboxed})
	deskProfileAt(t, id, "; smolcorp-profile 2\n")
	d.mu.Lock()
	tab := d.launchers["L1"]
	tab.hireID, tab.office, tab.said = id, true, launcherWords{takesImages: true}
	d.mu.Unlock()
}

// deskProfileAt makes desk id's own folder, its profile beginning with head ("" for none).
func deskProfileAt(t *testing.T, id, head string) {
	t.Helper()
	own := hireFolder(supportDir, id)
	if err := os.MkdirAll(own, 0o700); err != nil {
		t.Fatal(err)
	}
	_ = os.Remove(filepath.Join(own, "sandbox.sb"))
	if head != "" {
		if err := os.WriteFile(filepath.Join(own, "sandbox.sb"), []byte(head+"(version 1)\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

// stageThrough stages body for s1 through the router, as the window on this computer, with query after the session,
// and gives the recorder.
func stageThrough(t *testing.T, d *Deck, query string, body []byte) *httptest.ResponseRecorder {
	t.Helper()
	d.mu.Lock()
	window := d.access.WindowKey
	d.mu.Unlock()
	return serve(t, d, call{method: "POST", target: "/talk/photo?session=s1" + query, host: "localhost:7710", from: thisComputer,
		body: string(body), headers: map[string]string{hookKeyHeader: window, "Content-Type": "image/png"}})
}

// stagedIDOf is the id a stage's answer gives.
func stagedIDOf(t *testing.T, got *httptest.ResponseRecorder) string {
	t.Helper()
	var answer map[string]any
	if got.Code != http.StatusOK || json.Unmarshal(got.Body.Bytes(), &answer) != nil {
		t.Fatalf("staging: %d %s", got.Code, got.Body)
	}
	id, _ := answer["photo"].(string)
	return id
}

// §8.5: the inbox is reached one name at a time from the support folder: a link at hires/<id>, at inbox, or at the
// staged file's name is refused, never followed, and a file where the inbox goes is refused; nothing is written
// outside.
func TestAnInboxIsReachedThroughNoLink(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no links made without rights on Windows, and images go to a Mac's desks only")
	}
	d, _ := stageDeck(t)
	sandboxedHireDesk(t, d, "hire01", true)
	outside := t.TempDir()
	own := hireFolder(supportDir, "hire01")
	try := func(what string) {
		t.Helper()
		id := stagedIDOf(t, stageThrough(t, d, "", testPNG(t)))
		if _, status, why := d.putStaged(officeWindowID, "s1", Claude, []string{id}); status != http.StatusInternalServerError || why != photoNotKept {
			t.Errorf("%s: %d %q", what, status, why)
		}
		if names, _ := os.ReadDir(outside); len(names) != 0 {
			t.Errorf("%s: written outside: %v", what, names)
		}
		d.holdPhotos(photoSending{session: "s1", ids: []string{id}}, false)
	}
	// A link at the inbox.
	if err := os.Symlink(outside, filepath.Join(own, sandbox.InboxName)); err != nil {
		t.Fatal(err)
	}
	try("a link at inbox")
	os.Remove(filepath.Join(own, sandbox.InboxName))
	// A file at the inbox.
	writeFile(t, filepath.Join(own, sandbox.InboxName), "x")
	try("a file at inbox")
	os.Remove(filepath.Join(own, sandbox.InboxName))
	// A link at hires/<id>: its profile isn't read through it either (IMG2c), so Send refuses before any copy; the copy
	// itself refuses it too.
	id := stagedIDOf(t, stageThrough(t, d, "", testPNG(t)))
	if err := os.Rename(own, own+".real"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, own); err != nil {
		t.Fatal(err)
	}
	if _, status, why := d.putStaged(officeWindowID, "s1", Claude, []string{id}); status != http.StatusConflict || why == "" {
		t.Errorf("a link at hires/<id>: %d %q", status, why)
	}
	if _, err := copyToInbox(supportDir, "hire01", filepath.Base(filepath.Dir(stagedPath(t, d, id))), filepath.Base(stagedPath(t, d, id))); err == nil {
		t.Error("a link at hires/<id>: copied through it")
	}
	if names, _ := os.ReadDir(outside); len(names) != 0 {
		t.Errorf("a link at hires/<id>: written outside: %v", names)
	}
	d.holdPhotos(photoSending{session: "s1", ids: []string{id}}, false)
	os.Remove(own)
	if err := os.Rename(own+".real", own); err != nil {
		t.Fatal(err)
	}
	// A link, or a second name, at the staged file's own name: the source is opened without following one.
	id = stagedIDOf(t, stageThrough(t, d, "", testPNG(t)))
	staged := stagedPath(t, d, id)
	secret := filepath.Join(outside, "secret")
	writeFile(t, secret, "a key")
	os.Remove(staged)
	if err := os.Symlink(secret, staged); err != nil {
		t.Fatal(err)
	}
	if _, status, _ := d.putStaged(officeWindowID, "s1", Claude, []string{id}); status != http.StatusInternalServerError {
		t.Errorf("a link at the staged name: %d", status)
	}
	os.Remove(staged)
	if err := os.Link(secret, staged); err != nil {
		t.Fatal(err)
	}
	if _, status, _ := d.putStaged(officeWindowID, "s1", Claude, []string{id}); status != http.StatusInternalServerError {
		t.Errorf("a second name at the staged name: %d", status)
	}
	if names, _ := os.ReadDir(filepath.Join(own, sandbox.InboxName)); len(names) != 0 {
		t.Errorf("the inbox got: %v", names)
	}
	// Two copies of one picture never share a name, and none is written over (O_EXCL): each name is new.
	photos := filepath.Join(supportDir, photosFolder)
	fresh := stagedOK(t, d, "image/png", testPNG(t))
	folder, name := filepath.Base(filepath.Dir(fresh)), filepath.Base(fresh)
	a, err := copyToInbox(supportDir, "hire01", folder, name)
	b, err2 := copyToInbox(supportDir, "hire01", folder, name)
	if err != nil || err2 != nil || a == b || filepath.Dir(a) != filepath.Join(own, sandbox.InboxName) {
		t.Errorf("%s %s %v %v", a, b, err, err2)
	}
	if _, err := os.ReadDir(photos); err == nil && listsAsYou() {
		t.Error("the photos folder lists")
	}
}

// §3 and RT126IMGDR4 O2: only a desk in its sandbox, from the core's records, or a session that said temp=own has a
// place. A launcher with no hire that said nothing, one connected again without its token in a plain hire's
// worktree, a plain hire made with the sandbox off, and the owner's own tmux have none.
func TestOnlyADeskInItsSandboxOrASmolcorpRunSessionHasAPlace(t *testing.T) {
	d, _ := stageDeck(t)
	place := func() (photoPlace, string) {
		p, _, why := d.imageTargetOf("s1", Claude)
		return p.photoPlace, why
	}
	set := func(change func(*launcherTab)) {
		d.mu.Lock()
		tab := d.launchers["L1"]
		tab.hireID, tab.office, tab.sandboxOff, tab.plainDesk, tab.ownDesk, tab.said = "", false, false, "", "", launcherWords{}
		change(tab)
		d.mu.Unlock()
	}
	if p, why := place(); why != "" || !p.fresh {
		t.Errorf("temp=own: %+v %q", p, why)
	}
	// A launcher with no hire that said nothing: a `smolcorp run` session without its own temp folder (IMG2c's words).
	set(func(*launcherTab) {})
	if _, why := place(); why != photoNoRunTemp {
		t.Errorf("a launcher that said nothing: %q", why)
	}
	// Connected again without its token, in a plain hire's worktree: its plain desk from the folder never counts.
	set(func(tab *launcherTab) { tab.plainDesk = "plain-0123456789ab" })
	if _, why := place(); why != photoNoRunTemp {
		t.Errorf("a plain desk by folder: %q", why)
	}
	// The same, having said temp=own, is a session of yours: a fresh folder, never the plain hire's inbox.
	set(func(tab *launcherTab) { tab.plainDesk, tab.said.tempOwn = "plain-0123456789ab", true })
	if p, why := place(); why != "" || p != (photoPlace{fresh: true}) {
		t.Errorf("a plain desk by folder, temp=own: %+v %q", p, why)
	}
	// A plain hire by its token: its own desk's inbox; made with the sandbox off: none.
	set(func(tab *launcherTab) { tab.office, tab.ownDesk = true, "plain-0123456789ab" })
	if p, why := place(); why != "" || p != (photoPlace{own: "plain-0123456789ab"}) {
		t.Errorf("a plain hire: %+v %q", p, why)
	}
	set(func(tab *launcherTab) { tab.office, tab.ownDesk, tab.sandboxOff = true, "plain-0123456789ab", true })
	if _, why := place(); why != photoNotSandboxed {
		t.Errorf("a plain hire without its sandbox: %q", why)
	}
	// A desk of its own on a tab that isn't a hire's (RT126IMG2A O2, m17): none.
	set(func(tab *launcherTab) { tab.ownDesk = "plain-0123456789ab" })
	if _, why := place(); why != photoNoRunTemp {
		t.Errorf("a desk of its own, not hired: %q", why)
	}
	// An office launcher with no desk of its own: its token spent (RT126IMG2A O4), it is told to hire it again.
	set(func(tab *launcherTab) { tab.office, tab.said.tempOwn = true, true })
	if _, why := place(); why != photoPlainAgain {
		t.Errorf("an office launcher with no desk of its own, temp=own: %q", why)
	}
	// The token's own desk reaches the tab from the hire alone.
	token := newID()
	d.mu.Lock()
	if d.hires == nil {
		d.hires = map[string]*pendingHire{}
	}
	d.hires[token] = &pendingHire{desk: -1, at: time.Now(), ownDesk: "plain-ba9876543210"}
	d.mu.Unlock()
	tab := d.launcherConnected("L3", Claude, "/work/api", "", token)
	if tab == nil || tab.ownDesk != "plain-ba9876543210" || !tab.office {
		t.Errorf("the token's desk: %+v", tab)
	}
	if tab := d.launcherConnected("L4", Claude, "/work/api", "", ""); tab == nil || tab.ownDesk != "" || tab.office {
		t.Errorf("no token: %+v", tab)
	}
	// The owner's own tmux: no hire socket folder, no place.
	d.Ingest(map[string]any{"hook_event_name": "Stop", "session_id": "s9", "cwd": "/work/api"}, "claude", "tmux:%1@/tmp/tmux-501/default", "", 20)
	if _, _, why := d.imageTargetOf("s9", Claude); why != photoByHand {
		t.Errorf("the owner's tmux: %q", why)
	}
	// Any agent but Claude Code.
	if _, _, why := d.imageTargetOf("s1", Grok); why != photoClaudeOnly {
		t.Errorf("Grok: %q", why)
	}
}

// RT1266R5 O1: a session on a launcher's tab whose launcher isn't connected (a `smolcorp run` session after a restart of
// Smolcorp, before its launcher connects again) may be one Smolcorp started: it isn't told Smolcorp didn't.
func TestASessionWaitingForItsLauncherIsntToldSmolcorpDidntStartIt(t *testing.T) {
	d, _ := stageDeck(t)
	d.Ingest(map[string]any{"hook_event_name": "Stop", "session_id": "s7", "cwd": "/work/api"}, "claude", "launcher:L9", "", 20)
	d.mu.Lock()
	s, connected := d.sessions.Get("s7"), d.launchers["L9"] != nil
	d.mu.Unlock()
	if s == nil || s.Tab != "launcher:L9" || connected {
		t.Fatalf("the rig: session %+v, launcher connected %v", s, connected)
	}
	if _, status, why := d.imageTargetOf("s7", Claude); status != http.StatusConflict || why != photoNotOurs {
		t.Errorf("a launcher's session, its launcher gone: %d %q, want %q", status, why, photoNotOurs)
	}
}

// §3 « Off a Mac » and §8.7: off a Mac no desk is sent an image. Both stage routes answer 409 with the sandbox's
// words, before the body is read, and the card says so.
func TestOffAMacNoDeskIsSentAnImage(t *testing.T) {
	d, f := stageDeck(t)
	imagesHere = false
	d.mu.Lock()
	d.config.PhoneMicEnabled = true
	d.mu.Unlock()
	got := stageThrough(t, d, "", testPNG(t))
	if got.Code != http.StatusConflict || strings.TrimSpace(got.Body.String()) != photoOffAMac {
		t.Errorf("the window: %d %s", got.Code, got.Body)
	}
	read := false
	body := readerFunc(func(p []byte) (int, error) { read = true; return 0, io.EOF })
	if status, why := stageTestPhoto(d, textFromPhone, "/photo?session=s1", "image/png", body); status != http.StatusConflict || why != photoOffAMac {
		t.Errorf("a phone: %d %q", status, why)
	}
	if photo, _ := talkCardOf(t, d, "s1")["photo"].(map[string]any); photo["ok"] != false || photo["why"] != photoOffAMac {
		t.Errorf("the card: %v", photo)
	}
	if read || len(photosOf(t, d, "s1")) != 0 || len(offBy(f)) != 0 {
		t.Error("read, kept or typed")
	}
	if _, _, why := d.putStaged(officeWindowID, "s1", Claude, nil); why != photoOffAMac {
		t.Errorf("Send: %q", why)
	}
}

// §3 « Cleaned »: every way a desk's own temp folder goes at its fire takes its inbox with it: an engine's fire, a
// start that failed, a launcher hire's fire. (FXCLAUDETMP R1's start sweep, sweepDeskTemps, has landed: its own row is
// TestTheCoreStartTakesAwayTheTempFoldersOfDesksThatAreGone.)
func TestEveryFireTakesTheInboxWithTheTempFolder(t *testing.T) {
	for _, file := range []string{"hirefire.go", "hireengine.go", "hirelauncher.go"} {
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		lines := strings.Split(string(data), "\n")
		found := 0
		for i, line := range lines {
			call, ok := strings.CutPrefix(strings.TrimSpace(line), "removeDeskTemp(supportDir, ")
			if !ok {
				continue
			}
			found++
			if i+1 >= len(lines) || strings.TrimSpace(lines[i+1]) != "removeDeskInbox(supportDir, "+call {
				t.Errorf("%s:%d: removeDeskTemp without removeDeskInbox after it", file, i+1)
			}
		}
		if found == 0 {
			t.Errorf("%s: no removeDeskTemp", file)
		}
	}
	if !deskTempsSwept {
		t.Error("the start's sweep of the desks' temp folders is off")
	}
}

// §8.16: an inbox's path is said as "a photo" wherever hidePhotos is used, written with either slash, in quotes or
// not, from a support folder whose name holds a space; a desk's other files, and the word, are left alone.
func TestAnInboxPathIsHiddenLikeAPhotos(t *testing.T) {
	isolate(t)
	saved := supportDir
	supportDir = filepath.Join(t.TempDir(), "Application Support", "Smolcorp")
	t.Cleanup(func() { supportDir = saved })
	path := filepath.Join(supportDir, "hires", "hire01", sandbox.InboxName, photoPrefix+strings.Repeat("ab", 16)+".png")
	for _, text := range []string{path, `"` + path + `"`, filepath.ToSlash(path), "Read " + path + " now",
		filepath.Join(supportDir, "hires", "hire01", sandbox.InboxName)} {
		got := hidePhotos(text)
		if strings.Contains(got, "hire01") || strings.Contains(got, photoPrefix) || strings.Contains(got, "Smolcorp") || !strings.Contains(got, photoInTheText) {
			t.Errorf("%q became %q", text, got)
		}
	}
	for _, text := range []string{"my inbox", filepath.Join(supportDir, "hires", "hire01", "STATUS.md"), "/work/api/inbox/a.png"} {
		if got := hidePhotos(text); got != text {
			t.Errorf("%q became %q", text, got)
		}
	}
}

// RT126IMG2A O1 and O2 (m10): for a `smolcorp run` session, anything but a plain file at the staged name is refused
// at Send, and its desk is told nothing; once the image's folder moved, its record follows it, so ✕ still takes it.
func TestAFreshRenameRefusedHalfWayKeepsItsFolderOnRecord(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no links made without rights on Windows, and images go to a Mac's desks only")
	}
	d, _ := stageDeck(t)
	secret := filepath.Join(t.TempDir(), "secret")
	writeFile(t, secret, "a key")
	for what, plant := range map[string]func(string) error{
		"a link":   func(at string) error { return os.Symlink(secret, at) },
		"a folder": func(at string) error { return os.Mkdir(at, 0o700) },
	} {
		id := stagedIDOf(t, stageThrough(t, d, "", testPNG(t)))
		staged := stagedPath(t, d, id)
		if err := os.Remove(staged); err != nil {
			t.Fatal(err)
		}
		if err := plant(staged); err != nil {
			t.Fatal(err)
		}
		if _, status, why := d.putStaged(officeWindowID, "s1", Claude, []string{id}); status != http.StatusInternalServerError || why != photoNotKept {
			t.Errorf("%s at the staged name: %d %q", what, status, why)
		}
		moved := stagedPath(t, d, id)
		if filepath.Dir(moved) == filepath.Dir(staged) || exists(filepath.Dir(staged)) || !exists(moved) {
			t.Errorf("%s: its record says %s, its folder was moved from %s", what, moved, staged)
		}
		if status, _ := d.dropStaged(officeWindowID, "s1", id); status != http.StatusNoContent || exists(filepath.Dir(moved)) {
			t.Errorf("%s: ✕ left its moved folder: %d", what, status)
		}
	}
	if data, err := os.ReadFile(secret); err != nil || string(data) != "a key" {
		t.Errorf("followed a link: %v", err)
	}
}

// RT126IMG2A O5: hidePhotos makes the inbox pattern once for a support folder, not at each event.
func TestTheInboxPatternIsMadeOncePerSupportFolder(t *testing.T) {
	isolate(t)
	saved := supportDir
	supportDir = filepath.Join(t.TempDir(), "Application Support", "Smolcorp")
	t.Cleanup(func() {
		supportDir = saved
		inboxPathsMade.Lock()
		inboxPathsMade.support, inboxPathsMade.paths = "", nil
		inboxPathsMade.Unlock()
	})
	first := inboxPathsOf(supportDir)
	if inboxPathsOf(supportDir) != first {
		t.Error("made again for the same support folder")
	}
	// hidePhotos reads the one made: a stand-in put in its place is the one it uses.
	inboxPathsMade.Lock()
	inboxPathsMade.paths = regexp.MustCompile(`stand-in ` + sandbox.InboxName)
	inboxPathsMade.Unlock()
	if got := hidePhotos("a stand-in " + sandbox.InboxName + " here"); got != "a "+photoInTheText+" here" {
		t.Errorf("hidePhotos made its own: %q", got)
	}
	// Another support folder: made for it.
	other := t.TempDir()
	if got := inboxPathsOf(other); got == first || !got.MatchString(filepath.Join(other, "hires", "hire01", sandbox.InboxName)) {
		t.Errorf("another support folder: %v", got)
	}
}
