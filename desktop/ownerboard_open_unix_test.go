//go:build !windows

package desktop

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
)

// A card's file opens as a private copy (RTOB1 N1): its checks, then the very file checked, copied to the support
// folder under the core's own name, and that copy is what the opener gets. Rows with pipes and links, so not on Windows,
// where a card's file never opens anyway.

// openRig is a deck under a Mac-app stand-in with a stand-in opener, and a card put up for page.
func openRig(t *testing.T) (d *Deck, opened *[]string, add func(page string) ownerCard) {
	t.Helper()
	d, gm, hire := ownerDeck(t)
	opened = &[]string{}
	saved := openURL
	t.Cleanup(func() { openURL = saved })
	openURL = func(target string) error { *opened = append(*opened, target); return nil }
	hostedByTheMacApp(d)
	add = func(page string) ownerCard {
		t.Helper()
		w := askBoard(t, d, callerGM, gm, hire, "POST", "/setup/gm/owner/add", mustJSON(t, map[string]string{"kind": "look", "project": "P", "title": "T", "page": page}))
		var c ownerCard
		if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &c) != nil {
			t.Fatalf("add %s: %d %s", page, w.Code, w.Body)
		}
		return c
	}
	return d, opened, add
}

// The opener gets the copy's path, never the card's: in <support>/owner-board-open, named <card id><ext>, the file's
// bytes, read-only (0400, RTOB1R1 O3) in a 0700 folder. A copy older than an hour is taken away at the next open; a newer one stays. No answer
// names the support folder.
func TestTheOpenerGetsAPrivateCopyNeverTheCardsFile(t *testing.T) {
	d, opened, add := openRig(t)
	notes := filepath.Join(homeDir, "Notes", "Plan.MD")
	if err := os.MkdirAll(filepath.Dir(notes), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(notes, []byte("the plan\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	folder := filepath.Join(supportDir, ownerOpenFolder)
	if err := os.MkdirAll(folder, 0o755); err != nil {
		t.Fatal(err)
	}
	old, recent := filepath.Join(folder, "ob-00000001.md"), filepath.Join(folder, "ob-00000002.md")
	for _, path := range []string{old, recent} {
		if err := os.WriteFile(path, []byte("before"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Chtimes(old, time.Now().Add(-2*time.Hour), time.Now().Add(-2*time.Hour)); err != nil {
		t.Fatal(err)
	}
	card := add(notes)
	w := askOffice(t, d, "/owner/open?id="+card.ID, d.access.WindowKey, "", nil)
	copied := filepath.Join(folder, card.ID+".md")
	if w.Code != http.StatusOK || !slices.Equal(*opened, []string{copied}) {
		t.Fatalf("open: %d %q, opened %v, want the copy %s", w.Code, w.Body, *opened, copied)
	}
	if strings.Contains(w.Body.String(), supportDir) || slices.Contains(*opened, notes) || slices.Contains(*opened, mustResolve(t, notes)) {
		t.Errorf("an answer or the opener named the support folder or the card's file: %q, %v", w.Body, *opened)
	}
	data, err := os.ReadFile(copied)
	info, _ := os.Stat(copied)
	folderInfo, _ := os.Stat(folder)
	if err != nil || string(data) != "the plan\n" || info.Mode().Perm() != 0o400 || folderInfo.Mode().Perm() != 0o700 {
		t.Errorf("the copy: %q %v, mode %v, the folder's %v", data, err, info.Mode(), folderInfo.Mode())
	}
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Errorf("the copy from two hours ago: %v", err)
	}
	if _, err := os.Stat(recent); err != nil {
		t.Errorf("the recent copy: %v", err)
	}
	// Setup's own open (the same function) makes the same copy again: the opener never gets the card's path.
	if status, _ := d.openOwnerPage(card, true); status != http.StatusOK || !slices.Equal(*opened, []string{copied, copied}) {
		t.Errorf("Setup's open: %d, opened %v", status, *opened)
	}
}

// A file swapped between the checks and the open is refused, and the answer says it changed (a seam swaps it, not a
// race): for a link to another file that checks, a pipe, a copy or a folder, or nothing at all. Nothing is opened,
// and no copy is made. The copy is another size than the file checked: Linux may give it the inode just freed, which
// os.SameFile can't tell from the file checked, and its size still can.
func TestAFileSwappedAfterItsChecksIsRefused(t *testing.T) {
	d, opened, add := openRig(t)
	other := filepath.Join(homeDir, "other.md")
	if err := os.WriteFile(other, []byte("another file"), 0o600); err != nil {
		t.Fatal(err)
	}
	saved := ownerBeforeOpen
	t.Cleanup(func() { ownerBeforeOpen = saved })
	for name, swap := range map[string]func(string) error{
		"a link":   func(path string) error { return os.Symlink(other, path) },
		"a pipe":   func(path string) error { return syscall.Mkfifo(path, 0o600) },
		"a copy":   func(path string) error { return os.WriteFile(path, []byte("another file"), 0o600) },
		"a folder": func(path string) error { return os.Mkdir(path, 0o700) },
		"nothing":  func(string) error { return nil },
	} {
		page := filepath.Join(homeDir, "swap-"+strings.ReplaceAll(name, " ", "-")+".md")
		if err := os.WriteFile(page, []byte("the file checked"), 0o600); err != nil {
			t.Fatal(err)
		}
		card := add(page)
		ownerBeforeOpen = func(real string) {
			if err := os.Remove(real); err != nil {
				t.Error(err)
			}
			if err := swap(real); err != nil {
				t.Error(err)
			}
		}
		if w := askOffice(t, d, "/owner/open?id="+card.ID, d.access.WindowKey, "", nil); w.Code != http.StatusConflict || w.Body.String() != ownerChangedWords {
			t.Errorf("swapped for %s: %d %q", name, w.Code, w.Body)
		}
		ownerBeforeOpen = saved
	}
	if copies, _ := filepath.Glob(filepath.Join(supportDir, ownerOpenFolder, "*")); len(*opened) != 0 || len(copies) != 0 {
		t.Errorf("opened %v, copies %v", *opened, copies)
	}
}

// The very file checked, changed in place between the checks and the open (the same inode, as a reused one would be),
// is refused, and the answer says it changed: another size at the time checked, or the size checked at another time.
// Left as it was, it opens.
func TestTheFileCheckedChangedInPlaceIsRefused(t *testing.T) {
	d, opened, add := openRig(t)
	saved := ownerBeforeOpen
	t.Cleanup(func() { ownerBeforeOpen = saved })
	for _, row := range []struct {
		name, changed string
		change        func(path string, was os.FileInfo) error
		status        int
	}{
		{"another size", "size", func(path string, was os.FileInfo) error {
			if err := os.WriteFile(path, []byte("the file checked, and more"), 0o600); err != nil {
				return err
			}
			return os.Chtimes(path, was.ModTime(), was.ModTime())
		}, http.StatusConflict},
		{"another time", "time", func(path string, was os.FileInfo) error {
			return os.Chtimes(path, was.ModTime().Add(time.Hour), was.ModTime().Add(time.Hour))
		}, http.StatusConflict},
		{"left as it was", "", func(string, os.FileInfo) error { return nil }, http.StatusOK},
	} {
		page := filepath.Join(homeDir, "in-place-"+strings.ReplaceAll(row.name, " ", "-")+".md")
		if err := os.WriteFile(page, []byte("the file checked"), 0o600); err != nil {
			t.Fatal(err)
		}
		card := add(page)
		ownerBeforeOpen = func(real string) {
			was, err := os.Stat(real)
			if err == nil {
				err = row.change(real, was)
			}
			now, nowErr := os.Stat(real)
			changed := ""
			if err == nil && nowErr == nil && now.Size() != was.Size() {
				changed += "size"
			}
			if err == nil && nowErr == nil && !now.ModTime().Equal(was.ModTime()) {
				changed += "time"
			}
			if err != nil || nowErr != nil || !os.SameFile(was, now) || changed != row.changed {
				t.Errorf("%s: not the same file with its %q alone changed: %v %v, changed %q", row.name, row.changed, err, nowErr, changed)
			}
		}
		w := askOffice(t, d, "/owner/open?id="+card.ID, d.access.WindowKey, "", nil)
		ownerBeforeOpen = saved
		if w.Code != row.status || row.status != http.StatusOK && w.Body.String() != ownerChangedWords {
			t.Errorf("%s: %d %q", row.name, w.Code, w.Body)
		}
	}
	if copies, _ := filepath.Glob(filepath.Join(supportDir, ownerOpenFolder, "*")); len(*opened) != 1 || len(copies) != 1 {
		t.Errorf("opened %v, copies %v: only the file left as it was", *opened, copies)
	}
}

// A file that checks but can't be read, left as it was, isn't said to have changed: tapping again wouldn't open it.
func TestAnUnreadableFileIsNotSaidToHaveChanged(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads a file whatever its mode")
	}
	d, opened, add := openRig(t)
	page := filepath.Join(homeDir, "unreadable.md")
	if err := os.WriteFile(page, []byte("the file checked"), 0o000); err != nil {
		t.Fatal(err)
	}
	card := add(page)
	if w := askOffice(t, d, "/owner/open?id="+card.ID, d.access.WindowKey, "", nil); w.Code != http.StatusConflict || w.Body.String() != ownerFileWords {
		t.Errorf("an unreadable file: %d %q", w.Code, w.Body)
	}
	if len(*opened) != 0 {
		t.Errorf("opened %v", *opened)
	}
}

// A pipe is put up (a card's page is looked at as text and as a folder only), but never opened, nor waited on
// (RTOB1 O1).
func TestACardsPipeIsNeverOpened(t *testing.T) {
	d, opened, add := openRig(t)
	pipe := filepath.Join(homeDir, "pipe.md")
	if err := syscall.Mkfifo(pipe, 0o600); err != nil {
		t.Fatal(err)
	}
	card := add(pipe)
	if w := askOffice(t, d, "/owner/open?id="+card.ID, d.access.WindowKey, "", nil); w.Code != http.StatusConflict || w.Body.String() != ownerFileWords {
		t.Errorf("a pipe: %d %q", w.Code, w.Body)
	}
	if status, said := d.openOwnerPage(fileCard(pipe), true); status != http.StatusConflict || said != ownerFileWords {
		t.Errorf("a pipe, asked directly: %d %v", status, said)
	}
	if len(*opened) != 0 {
		t.Errorf("opened %v", *opened)
	}
}

// A card's file over 64 MB is refused before anything is copied (RTOB1R1 O2): a sparse file of 64 MB and a byte.
func TestACardsFileOver64MBIsNeverCopied(t *testing.T) {
	d, opened, add := openRig(t)
	big := filepath.Join(homeDir, "big.pdf")
	if err := os.WriteFile(big, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(big, ownerOpenMost+1); err != nil {
		t.Fatal(err)
	}
	card := add(big)
	w := askOffice(t, d, "/owner/open?id="+card.ID, d.access.WindowKey, "", nil)
	if w.Code != http.StatusConflict || w.Body.String() != "This card's file is over 64 MB, more than Smolcorp copies to open it." {
		t.Errorf("64 MB and a byte: %d %q", w.Code, w.Body)
	}
	if copies, _ := filepath.Glob(filepath.Join(supportDir, ownerOpenFolder, "*")); len(*opened) != 0 || len(copies) != 0 {
		t.Errorf("opened %v, copies %v", *opened, copies)
	}
}

// A list file's card opens as a copy too, named from a hash of its id (of- and 16 hex digits), never the id, which
// its keeper wrote (OB3): "..", a name of dots, makes no path. Only an ob- id or a file: one names a copy.
func TestAListCardsFileOpensAsACopyNamedByAHash(t *testing.T) {
	d, opened, _ := openRig(t)
	notes := filepath.Join(homeDir, "Notes", "keeper.md")
	if err := os.MkdirAll(filepath.Dir(notes), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(notes, []byte("the keeper's notes"), 0o600); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(homeDir, "list.json")
	since := time.Now().UTC().Add(-time.Hour)
	writeOwnerList(t, path, map[string]any{"by": "ada", "items": []any{listItem("..", since, withField("page", notes)), listItem("plan", since, withField("page", notes))}})
	d.ownerList.set(path, time.Now())
	hashed := regexp.MustCompile(`^of-[0-9a-f]{16}$`)
	for _, id := range []string{"file:..", "file:plan"} {
		name, named := ownerCopyName(id)
		copied := filepath.Join(supportDir, ownerOpenFolder, name+".md")
		w := askOffice(t, d, "/owner/open?id="+id, d.access.WindowKey, "", nil)
		data, _ := os.ReadFile(copied)
		if !named || !hashed.MatchString(name) || w.Code != http.StatusOK || len(*opened) == 0 || (*opened)[len(*opened)-1] != copied || string(data) != "the keeper's notes" {
			t.Errorf("%s: %d %q, named %q, opened %v", id, w.Code, w.Body, name, *opened)
		}
	}
	if a, _ := ownerCopyName("file:.."); a == func() string { b, _ := ownerCopyName("file:plan"); return b }() {
		t.Error("two ids, one copy name")
	}
	for _, id := range []string{"file:../x", "file:", "file:Plan", "file:" + strings.Repeat("a", 65), "ob-1234567", "op-12345678", "..", "plan"} {
		if name, named := ownerCopyName(id); named {
			t.Errorf("%q names a copy: %q", id, name)
		}
	}
	copies, _ := filepath.Glob(filepath.Join(supportDir, ownerOpenFolder, "*"))
	for _, copy := range copies {
		if !hashed.MatchString(strings.TrimSuffix(filepath.Base(copy), ".md")) {
			t.Errorf("a copy named %s", copy)
		}
	}
}

// A list's files are known by what they are, not their names: a list renamed over by another of the same size and
// time is read again (its inode, RTOB3 O3); a Done never goes into a done file with a second name, a hard link to
// another of the owner's files (RTOB3 O2); and a pipe at the setting's path is refused in words that fit it (RTOB3 O6).
func TestAListsFilesAreKnownByWhatTheyAreNotTheirNames(t *testing.T) {
	since := time.Now().UTC().Add(-time.Hour)
	d, gm, hire, path, look := listRig(t, map[string]any{"by": "ada", "items": []any{listItem("one", since, nil)}})
	before, err := os.Stat(path)
	if err != nil || !slices.Equal(shownIDs(d), []string{"file:one"}) {
		t.Fatalf("at the start: %v %v", err, shownIDs(d))
	}
	next := filepath.Join(filepath.Dir(path), "next.json")
	if err := os.WriteFile(next, []byte(mustJSON(t, map[string]any{"by": "ada", "items": []any{listItem("two", since, nil)}})), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(next, before.ModTime(), before.ModTime()); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(next, path); err != nil {
		t.Fatal(err)
	}
	if after, err := os.Stat(path); err != nil || after.Size() != before.Size() || !after.ModTime().Equal(before.ModTime()) {
		t.Fatalf("the list put in its place isn't the same size and time: %v %v", after, err)
	}
	if !look(ownerListEvery) || !slices.Equal(shownIDs(d), []string{"file:two"}) {
		t.Errorf("renamed over, the same size and time: %v", shownIDs(d))
	}
	mine := filepath.Join(homeDir, "mine.txt")
	if err := os.WriteFile(mine, []byte("mine\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(mine, filepath.Join(filepath.Dir(path), "OWNER-TODO.done.jsonl")); err != nil {
		t.Fatal(err)
	}
	w := askOffice(t, d, "/owner/done?id=file:two", d.access.WindowKey, "", nil)
	if data, _ := os.ReadFile(mine); w.Code != http.StatusInternalServerError || string(data) != "mine\n" || !slices.Equal(shownIDs(d), []string{"file:two"}) {
		t.Errorf("a done file with a second name: %d %q, the other file %q, shown %v", w.Code, w.Body, data, shownIDs(d))
	}
	pipe := filepath.Join(homeDir, "pipe.json")
	if err := syscall.Mkfifo(pipe, 0o600); err != nil {
		t.Fatal(err)
	}
	if w := setOwnerList(t, d, callerPage, gm, hire, pipe); w.Code != http.StatusBadRequest || w.Body.String() != "The list's file must be a plain file." {
		t.Errorf("a pipe: %d %q", w.Code, w.Body)
	}
}
