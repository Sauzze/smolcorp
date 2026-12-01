//go:build !windows

package desktop

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/Sauzze/smolcorp/internal/sandbox"
)

// Rows of photostage_test.go that play a Mac's image drop where its checks are Unix's (photo_unix_test.go says which, and
// why Windows runs none of them): FXCIPORT moved them here.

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
