package desktop

import (
	"bytes"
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

// §8.1 and §8.2: a staged image is its id and size, nothing else, and nothing is typed; its id is 128 random bits, for
// one desk and one caller, used once, for ten minutes.
func TestAStagedIDCrossesNoDeskOrCaller(t *testing.T) {
	d, f := stageDeck(t)
	got := stageThrough(t, d, "", testPNG(t))
	var answer map[string]any
	if err := json.Unmarshal(got.Body.Bytes(), &answer); err != nil || got.Code != http.StatusOK || len(answer) != 3 ||
		answer["width"] != 24.0 || answer["height"] != 16.0 {
		t.Fatalf("%d %s", got.Code, got.Body)
	}
	id := stagedIDOf(t, got)
	if !regexp.MustCompile(`^[0-9a-f]{32}$`).MatchString(id) {
		t.Fatalf("the id: %q", id)
	}
	if strings.Contains(got.Body.String(), supportDir) || strings.Contains(got.Body.String(), photoPrefix) {
		t.Errorf("the answer names a path: %s", got.Body)
	}
	if typed := offBy(f); len(typed) != 0 {
		t.Errorf("staging typed %q", typed)
	}
	// A second desk, s2, a session of its own.
	newFakeLauncherAs(t, d, "L2", "/work/web", "", "", "idle-empty", true)
	d.Ingest(map[string]any{"hook_event_name": "Stop", "session_id": "s2", "cwd": "/work/web"}, "claude", "launcher:L2", "", 20)
	runSessionTakes(t, d, "L2")
	path := stagedPath(t, d, id)
	// Another caller, or another desk, can neither send nor take it back: a phone, Windows' window device, phone B.
	for _, caller := range []string{"a-phone", "a-window-device", "phone-b"} {
		if _, status, why := d.putStaged(caller, "s1", Claude, []string{id}); status != http.StatusConflict || why != photoNotStaged {
			t.Errorf("sent by %s: %d %q", caller, status, why)
		}
		if status, why := d.dropStaged(caller, "s1", id); status != http.StatusNotFound || why != photoNotStaged {
			t.Errorf("dropped by %s: %d %q", caller, status, why)
		}
	}
	if _, status, why := d.putStaged(officeWindowID, "s2", Claude, []string{id}); status != http.StatusConflict || why != photoNotStaged {
		t.Errorf("sent to another desk: %d %q", status, why)
	}
	if status, _ := d.dropStaged(officeWindowID, "s2", id); status != http.StatusNotFound {
		t.Errorf("dropped from another desk: %d", status)
	}
	// What isn't an id, or names one twice, or too many.
	for _, ids := range [][]string{{""}, {strings.ToUpper(id)}, {id[:31]}, {id + "0"}, {"../" + id[3:]}, {id, id}} {
		if _, status, why := d.putStaged(officeWindowID, "s1", Claude, ids); status != http.StatusConflict || why != photoNotStaged {
			t.Errorf("%q: %d %q", ids, status, why)
		}
	}
	if _, status, why := d.putStaged(officeWindowID, "s1", Claude, []string{id, id, id, id, id}); status != http.StatusBadRequest || why != photoTooMany {
		t.Errorf("five: %d %q", status, why)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("a refusal took the staged image: %v", err)
	}
	// Ten minutes old: no longer sent.
	d.mu.Lock()
	d.staged[id].at = time.Now().Add(-stagedPhotoWait)
	d.mu.Unlock()
	if _, status, why := d.putStaged(officeWindowID, "s1", Claude, []string{id}); status != http.StatusConflict || why != photoNotStaged {
		t.Errorf("ten minutes old: %d %q", status, why)
	}
	// Used once: a phone's own image goes to its desk, then is no longer staged.
	d.mu.Lock()
	d.config.PhoneMicEnabled = true
	d.mu.Unlock()
	status, own := stageTestPhoto(d, textFromPhone, "/photo?session=s1", "image/png", bytes.NewReader(testPNG(t)))
	if status != http.StatusOK {
		t.Fatalf("the phone's: %d %q", status, own)
	}
	sending, status, why := d.putStaged("a-phone", "s1", Claude, []string{own})
	if why != "" || len(sending.paths) != 1 {
		t.Fatalf("the phone's own: %d %q", status, why)
	}
	d.photosUsed(sending)
	if _, status, why := d.putStaged("a-phone", "s1", Claude, []string{own}); status != http.StatusConflict || why != photoNotStaged {
		t.Errorf("used twice: %d %q", status, why)
	}
	if status, _ := d.dropStaged("a-phone", "s1", own); status != http.StatusNotFound {
		t.Errorf("dropped once used: %d", status)
	}
}

// §5.2: &drop= takes a staged image back for real: its file and folder go and its id is forgotten. The query is read
// once: drop given twice, or a key that differs from drop by case alone, is refused and takes nothing.
func TestDropTakesAStagedImageBackForReal(t *testing.T) {
	d, f := stageDeck(t)
	id := stagedIDOf(t, stageThrough(t, d, "", testPNG(t)))
	path := stagedPath(t, d, id)
	for _, query := range []string{"&Drop=" + id, "&DROP=" + id, "&drop=" + id + "&drop=" + id, "&drop=" + id + "&dRop=x", "&drop%C5%BF=" + id} {
		got := stageThrough(t, d, query, nil)
		if query == "&drop%C5%BF="+id {
			// The long s isn't a case of "p": a key of its own, which stages (and finds no picture), dropping nothing.
			if got.Code == http.StatusNoContent {
				t.Errorf("%s dropped", query)
			}
			continue
		}
		if got.Code != http.StatusBadRequest || strings.TrimSpace(got.Body.String()) != photoFieldNamed {
			t.Errorf("%s: %d %s", query, got.Code, got.Body)
		}
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("a refused drop took it: %v", err)
	}
	if got := stageThrough(t, d, "&drop="+id, nil); got.Code != http.StatusNoContent {
		t.Fatalf("drop: %d %s", got.Code, got.Body)
	}
	if _, err := os.Lstat(filepath.Dir(path)); err == nil {
		t.Error("dropped, and its folder stayed")
	}
	if got := stageThrough(t, d, "&drop="+id, nil); got.Code != http.StatusNotFound || strings.TrimSpace(got.Body.String()) != photoNotStaged {
		t.Errorf("dropped twice: %d %s", got.Code, got.Body)
	}
	if len(photosOf(t, d, "s1")) != 0 || len(offBy(f)) != 0 {
		t.Error("kept or typed")
	}
}

// §3 item 2 and §8.5: at Send, an image for a desk in its sandbox is copied into its own inbox under a new name, 0600
// in a 0700 folder, and the staged copy goes once it was pasted; a send refused before typing leaves it staged and
// the inbox empty. A desk not in its sandbox is never given a path.
func TestAnImageForADeskInItsSandboxIsCopiedIntoItsInboxAtSend(t *testing.T) {
	d, _ := stageDeck(t)
	sandboxedHireDesk(t, d, "hire01", true)
	id := stagedIDOf(t, stageThrough(t, d, "", testPNG(t)))
	staged := stagedPath(t, d, id)
	inbox := filepath.Join(hireFolder(supportDir, "hire01"), sandbox.InboxName)
	if _, err := os.Lstat(inbox); err == nil {
		t.Fatal("the inbox holds something before Send")
	}
	sending, status, why := d.putStaged(officeWindowID, "s1", Claude, []string{id})
	if why != "" || len(sending.paths) != 1 || sending.place != (photoPlace{own: "hire01"}) {
		t.Fatalf("%d %q %+v", status, why, sending)
	}
	path := sending.paths[0]
	if filepath.Dir(path) != inbox || !photoFile.MatchString(filepath.Base(path)) || filepath.Base(path) == filepath.Base(staged) {
		t.Errorf("not a new name in its inbox: %s (staged %s)", path, staged)
	}
	if a, b := must(os.ReadFile(path)), must(os.ReadFile(staged)); !bytes.Equal(a, b) {
		t.Error("not the same picture")
	}
	if runtime.GOOS != "windows" {
		for file, mode := range map[string]os.FileMode{path: 0o600, inbox: 0o700 | os.ModeDir} {
			if info, err := os.Lstat(file); err != nil || info.Mode() != mode {
				t.Errorf("%s: %v %v", file, info, err)
			}
		}
	}
	// Refused before typing: the inbox's copy goes, and the id is still staged, sent again later.
	d.photosBack(sending)
	if _, err := os.Lstat(path); err == nil {
		t.Error("taken back, and its inbox copy stayed")
	}
	if _, err := os.Stat(staged); err != nil {
		t.Fatal("taken back, and its staged copy went")
	}
	sending, _, why = d.putStaged(officeWindowID, "s1", Claude, []string{id})
	if why != "" {
		t.Fatal(why)
	}
	d.photosUsed(sending)
	if _, err := os.Lstat(filepath.Dir(staged)); err == nil {
		t.Error("used, and its staged copy stayed")
	}
	if _, err := os.Stat(sending.paths[0]); err != nil {
		t.Error("used, and its inbox copy went before its desk had it")
	}
	d.photosGone(sending)
	if _, err := os.Lstat(sending.paths[0]); err == nil {
		t.Error("its desk had it, and it stayed")
	}
	// Not in its sandbox now: refused at staging and at Send, and no path is made.
	id = stagedIDOf(t, stageThrough(t, d, "", testPNG(t)))
	stagingRegistry(t, Hire{ID: "hire01", Name: "ada", Folder: keptPath("/work/api"), State: "working", Sandboxed: false})
	if _, status, why := d.putStaged(officeWindowID, "s1", Claude, []string{id}); status != http.StatusConflict || why != photoNotSandboxed {
		t.Errorf("unsandboxed: %d %q", status, why)
	}
	if got := stageThrough(t, d, "", testPNG(t)); got.Code != http.StatusConflict || strings.TrimSpace(got.Body.String()) != photoNotSandboxed {
		t.Errorf("staging for it: %d %s", got.Code, got.Body)
	}
	if names, _ := os.ReadDir(inbox); len(names) != 0 {
		t.Errorf("its inbox: %v", names)
	}
	// Taken over in T3 Code, or fired: no place either.
	stagingRegistry(t, Hire{ID: "hire01", Name: "ada", Folder: keptPath("/work/api"), State: "working", Sandboxed: true, T3Session: "t3"})
	if _, status, why := d.putStaged(officeWindowID, "s1", Claude, []string{id}); status != http.StatusConflict || why != photoNotSandboxed {
		t.Errorf("in T3 Code: %d %q", status, why)
	}
	stagingRegistry(t, Hire{ID: "hire01", Name: "ada", Folder: keptPath("/work/api"), State: "fired", Sandboxed: true})
	if _, status, why := d.putStaged(officeWindowID, "s1", Claude, []string{id}); status != http.StatusConflict || why != photoNotOurs {
		t.Errorf("fired: %d %q", status, why)
	}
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

// §3 item 3: for a session started with `smolcorp run`, the image's folder and file are renamed new at Send, in the
// photos folder: never an inbox. Refused before typing, it stays staged at its new name, which nobody was told.
func TestASmolcorpRunSessionsImageIsRenamedFreshAtSend(t *testing.T) {
	d, _ := stageDeck(t)
	id := stagedIDOf(t, stageThrough(t, d, "", testPNG(t)))
	staged := stagedPath(t, d, id)
	sending, status, why := d.putStaged(officeWindowID, "s1", Claude, []string{id})
	if why != "" || !sending.place.fresh {
		t.Fatalf("%d %q %+v", status, why, sending)
	}
	path := sending.paths[0]
	photos := filepath.Join(supportDir, photosFolder)
	if filepath.Dir(filepath.Dir(path)) != photos || filepath.Dir(path) == filepath.Dir(staged) || filepath.Base(path) == filepath.Base(staged) ||
		!photoFile.MatchString(filepath.Base(path)) || !stagedID.MatchString(filepath.Base(filepath.Dir(path))) {
		t.Errorf("not renamed new: %s from %s", path, staged)
	}
	if _, err := os.Lstat(filepath.Dir(staged)); err == nil {
		t.Error("its old folder is still there")
	}
	if strings.Contains(path, string(filepath.Separator)+"hires"+string(filepath.Separator)) {
		t.Errorf("told an inbox: %s", path)
	}
	d.photosBack(sending)
	if got := stagedPath(t, d, id); got != path {
		t.Errorf("taken back: staged at %s, not %s", got, path)
	}
	again, _, why := d.putStaged(officeWindowID, "s1", Claude, []string{id})
	if why != "" || again.paths[0] == path {
		t.Fatalf("sent again: %q %v", why, again.paths)
	}
	d.photosUsed(again)
	if _, err := os.Stat(again.paths[0]); err != nil {
		t.Error("used, and it went before its desk had it")
	}
	d.photosGone(again)
	if _, err := os.Lstat(filepath.Dir(again.paths[0])); err == nil {
		t.Error("its desk had it, and it stayed")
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
	if _, _, why := d.imageTargetOf("s9", Claude); why != photoNotOurs {
		t.Errorf("the owner's tmux: %q", why)
	}
	// Any agent but Claude Code.
	if _, _, why := d.imageTargetOf("s1", Grok); why != photoClaudeOnly {
		t.Errorf("Grok: %q", why)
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

// §4: at most 8 images wait for one desk; the ninth is refused before its body is read.
func TestAtMostEightImagesWaitForADesk(t *testing.T) {
	d, _ := stageDeck(t)
	for i := 0; i < stagedPerDesk; i++ {
		stagedOK(t, d, "image/png", testPNG(t))
	}
	read := false
	body := readerFunc(func(p []byte) (int, error) { read = true; return 0, io.EOF })
	if status, why := sendTestPhoto(d, textFromWindow, "image/png", body); status != http.StatusConflict || why != photoStagedMost || read {
		t.Errorf("the ninth: %d %q, read %v", status, why, read)
	}
	if n := len(photosOf(t, d, "s1")); n != stagedPerDesk {
		t.Errorf("%d staged", n)
	}
}

// §3 « Cleaned » and §8.11: what a desk was given goes once it has it (photosGone, above), after half an hour, at its
// end, at its fire (removeDeskInbox), and as the app starts (every desk's inbox); a link in a desk's folder is removed
// as a link, never followed.
func TestASentImageGoesAfterHalfAnHourAtItsDesksEndAtFireAndAtStart(t *testing.T) {
	d, _ := stageDeck(t)
	sandboxedHireDesk(t, d, "hire01", true)
	send := func() string {
		t.Helper()
		id := stagedIDOf(t, stageThrough(t, d, "", testPNG(t)))
		sending, _, why := d.putStaged(officeWindowID, "s1", Claude, []string{id})
		if why != "" {
			t.Fatal(why)
		}
		d.photosUsed(sending)
		return sending.paths[0]
	}
	path := send()
	d.sweepPhotosAt(time.Now().Add(photoWait - time.Minute))
	if _, err := os.Stat(path); err != nil {
		t.Fatal("gone before half an hour")
	}
	d.sweepPhotosAt(time.Now().Add(photoWait + time.Minute))
	if _, err := os.Lstat(path); err == nil {
		t.Error("kept past half an hour")
	}
	// Its fire, and the app's start: the whole inbox, every desk's, never through a link.
	path = send()
	removeDeskInbox(supportDir, "hire01")
	if _, err := os.Lstat(filepath.Dir(path)); err == nil {
		t.Error("fired, and its inbox stayed")
	}
	path = send()
	other := filepath.Join(hireFolder(supportDir, "hire02"), sandbox.InboxName, photoPrefix+strings.Repeat("e", 32)+".png")
	writeFile(t, other, "standin")
	keep := filepath.Join(t.TempDir(), "kept")
	writeFile(t, keep, "the owner's")
	if runtime.GOOS != "windows" {
		if err := os.MkdirAll(hireFolder(supportDir, "hire03"), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(filepath.Dir(keep), filepath.Join(hireFolder(supportDir, "hire03"), sandbox.InboxName)); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(filepath.Dir(keep), hireFolder(supportDir, "hire04")); err != nil {
			t.Fatal(err)
		}
	}
	clearPhotos(supportDir)
	for _, gone := range []string{filepath.Dir(path), filepath.Dir(other), filepath.Join(hireFolder(supportDir, "hire03"), sandbox.InboxName)} {
		if _, err := os.Lstat(gone); err == nil {
			t.Errorf("%s stayed at the start", gone)
		}
	}
	if data, err := os.ReadFile(keep); err != nil || string(data) != "the owner's" {
		t.Errorf("followed a link: %v", err)
	}
	// Its end: what it was given goes.
	path = send()
	d.Ingest(map[string]any{"hook_event_name": "SessionEnd", "session_id": "s1", "cwd": "/work/api", "reason": "logout"}, "claude", "launcher:L1", "", 60)
	for i := 0; i < 200; i++ {
		if _, err := os.Lstat(path); err != nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if _, err := os.Lstat(path); err == nil {
		t.Error("its desk ended, and what it was given stayed")
	}
	d.mu.Lock()
	left := len(d.photoSent)
	d.mu.Unlock()
	if left != 0 {
		t.Errorf("%d sent left on record", left)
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

// RT126IMG2A N1: from putStaged until the send settles, its ids are its own. The sweep, the desk's end, ✕ and a
// second send leave them be, so what the desk was given stays on record and goes once it has it. A send refused
// before typing gives them back, and a hold let go takes away what its send made too.
func TestWhatASendGivesItsDeskStaysOnRecordUntilItGoes(t *testing.T) {
	for _, place := range []string{"inbox", "smolcorp run"} {
		t.Run(place, func(t *testing.T) {
			d, _ := stageDeck(t)
			if place == "inbox" {
				sandboxedHireDesk(t, d, "hire01", true)
			}
			inbox := filepath.Join(hireFolder(supportDir, "hire01"), sandbox.InboxName)
			onRecord := func() int {
				d.mu.Lock()
				defer d.mu.Unlock()
				return len(d.photoSent)
			}
			put := func(age time.Duration) (string, photoSending) {
				t.Helper()
				id := stagedIDOf(t, stageThrough(t, d, "", testPNG(t)))
				d.mu.Lock()
				d.staged[id].at = time.Now().Add(-age)
				d.mu.Unlock()
				sending, status, why := d.putStaged(officeWindowID, "s1", Claude, []string{id})
				if why != "" || len(sending.paths) != 1 {
					t.Fatalf("%d %q", status, why)
				}
				return id, sending
			}
			// Sent at 9 m 58 s, and the sweep runs during the attach wait: the send keeps its id, and nothing else
			// takes it.
			id, sending := put(stagedPhotoWait - 2*time.Second)
			d.sweepPhotosAt(time.Now().Add(5 * time.Second))
			if !exists(sending.paths[0]) {
				t.Error("swept during its send: the desk was told a path that's gone")
			}
			if status, _ := d.dropStaged(officeWindowID, "s1", id); status != http.StatusNotFound {
				t.Errorf("✕ during its send: %d", status)
			}
			if _, status, why := d.putStaged(officeWindowID, "s1", Claude, []string{id}); status != http.StatusConflict || why != photoNotStaged {
				t.Errorf("sent twice at once: %d %q", status, why)
			}
			d.photosUsed(sending)
			if onRecord() != 1 || !exists(sending.paths[0]) {
				t.Fatalf("pasted: %d on record, there %v", onRecord(), exists(sending.paths[0]))
			}
			d.photosGone(sending)
			d.sweepPhotosAt(time.Now().Add(time.Hour))
			if exists(sending.paths[0]) || onRecord() != 0 || len(photosOf(t, d, "s1")) != 0 {
				t.Error("its desk had it, and it stayed")
			}
			if names, _ := os.ReadDir(inbox); len(names) != 0 {
				t.Errorf("its inbox: %v", names)
			}
			// Refused before typing: given back, so ✕ takes it.
			id, sending = put(time.Minute)
			d.photosBack(sending)
			if status, _ := d.dropStaged(officeWindowID, "s1", id); status != http.StatusNoContent {
				t.Errorf("✕ after a refused send: %d", status)
			}
			// Held by a send that waits: kept past every time; let go: the staged copy and what the send made go.
			id, sending = put(time.Minute)
			staged := stagedPath(t, d, id)
			d.holdPhotos(sending, true)
			d.sweepPhotosAt(time.Now().Add(time.Hour))
			if !exists(sending.paths[0]) || !exists(staged) {
				t.Error("held, and swept")
			}
			d.holdPhotos(sending, false)
			d.sweepPhotosAt(time.Now().Add(time.Hour))
			if exists(sending.paths[0]) || exists(filepath.Dir(staged)) || exists(filepath.Dir(sending.paths[0])) && place != "inbox" ||
				onRecord() != 0 || len(photosOf(t, d, "s1")) != 0 {
				t.Error("let go, and what its send made stayed")
			}
			if names, _ := os.ReadDir(inbox); len(names) != 0 {
				t.Errorf("let go, and its inbox holds %v", names)
			}
			// The desk ends during its send: the id stays the send's, what it gave is recorded, and goes with the
			// ended desk on the next sweep.
			id, sending = put(time.Minute)
			d.Ingest(map[string]any{"hook_event_name": "SessionEnd", "session_id": "s1", "cwd": "/work/api", "reason": "logout"}, "claude", "launcher:L1", "", 60)
			d.mu.Lock()
			ended, kept := d.sessions.Get("s1") == nil, d.staged[id] != nil
			d.mu.Unlock()
			if !ended || !kept {
				t.Fatalf("its end: ended %v, still the send's %v", ended, kept)
			}
			d.photosUsed(sending)
			if onRecord() != 1 {
				t.Errorf("its end, then pasted: %d on record", onRecord())
			}
			d.sweepPhotosAt(time.Now())
			if exists(sending.paths[0]) || onRecord() != 0 {
				t.Error("its desk ended, and what it was given stayed")
			}
		})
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
