package desktop

import (
	"bytes"
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
)

// The owner's board's list file (1.26.4, OB3; OB-CONTRACT §1, §3): Setup › Office and look's "Also show the list in this
// file", a .json list someone else keeps (its "by"), whose items the board shows beside its own cards, read-only.
//
// What holds here:
//   - the setting is the page's alone (goOnlyRoutes): no GM, hire, tool, MCP key or night job reads or sets it. It's an
//     absolute path in the home folder, a plain .json file once its links are resolved (ownerListChecked), "" for off;
//   - the file is looked at every 5 s at most (ownerListEvery, the deck's rounds), read again only when it or its done
//     file changed (which file, size or time), 256 KB at most, through the same open as a card's file
//     (openOwnerChecked), and never written. No lock the deck's waits on is held while a file is read or written;
//   - each item passes §1's checks (ownerAsk.checked, an RFC 3339 since, an id of 1 to 64 of a-z 0-9 - _ .) or is
//     left out, a log line naming its id. Its card's id is file:<its id>, which never meets an ob- one. A file that
//     can't be read shows no cards, said in the log once until it changes. The GM's own read never holds them;
//   - the owner's Done (the page, the office's window, a phone: never the GM) appends one line to <name>.done.jsonl
//     beside the file, for its keeper. A card is hidden while that file holds a line with its id and a done_at at or
//     after its since, so a restart keeps it hidden and the keeper's new since shows it again. The GM's inbox hears
//     nothing of it: the card isn't the GM's.

const (
	ownerListPrefix = "file:"
	ownerListEvery  = 5 * time.Second
	ownerListMost   = 256 << 10

	ownerListRefusal  = "Only the owner sets the list file the owner's board shows, in Setup."
	ownerListNotTheGM = "This card is from a list the GM doesn't keep: only the owner marks it done, from the office or Setup."
)

var (
	// ownerListID is a list item's own id, and ownerListCardID its card's.
	ownerListID     = regexp.MustCompile(`^[a-z0-9._-]{1,64}$`)
	ownerListCardID = regexp.MustCompile(`^file:[a-z0-9._-]{1,64}$`)
)

// ownerListChecked is path as the setting takes it, looked at now: absolute and clean, in the home folder, and a plain
// .json file once its links are resolved, still in the home folder. It answers the resolved path and what it is, or why
// not, in the page's words.
func ownerListChecked(path string) (string, os.FileInfo, string) {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return "", nil, "Write the list's file as a full path, starting with /."
	}
	if !within(homeDir, path) || path == homeDir {
		return "", nil, "The list's file must be in your home folder."
	}
	if !strings.EqualFold(filepath.Ext(path), ".json") {
		return "", nil, "The list's file must be a .json file."
	}
	real, err := filepath.EvalSymlinks(path)
	home, homeErr := filepath.EvalSymlinks(homeDir)
	var info os.FileInfo
	if err == nil {
		info, err = os.Stat(real)
	}
	switch {
	case err != nil || homeErr != nil:
		return "", nil, "There's no file there."
	case !within(home, real):
		return "", nil, "That file's links lead out of your home folder."
	case info.IsDir():
		return "", nil, "The list's file must be a plain file, not a folder."
	case !info.Mode().IsRegular():
		return "", nil, "The list's file must be a plain file."
	case !strings.EqualFold(filepath.Ext(real), ".json"):
		return "", nil, "The list's file must be a .json file."
	}
	return real, info, ""
}

// ownerFileList is the list file's cards as last read, and its done file's lines: its own locks, never the deck's.
// mu guards the fields alone and is never held across a file's I/O, so the snapshot (under the deck's lock) never
// waits on a read (RTOB3 N1); io lets one look or Done at a time read or write the files.
type ownerFileList struct {
	io      sync.Mutex
	mu      sync.Mutex
	file    string    // the setting: "" for none
	looked  time.Time // when it was last looked at
	seen    string    // the list and its done file as last read: each one's path, inode, size and time
	said    string    // the last trouble logged, so it's logged once until it changes
	problem string    // that trouble in the page's words, or ""
	by      string
	cards   []ownerCard
	// done is what the done file says (as last read, with the lines appended since): each id's latest done_at. A card
	// is hidden while it holds a done_at at or after the card's since (RTOB3 O5): nothing of the core's own.
	done map[string]time.Time
}

func newOwnerFileList(file string) *ownerFileList {
	return &ownerFileList{file: file, done: map[string]time.Time{}}
}

// set is a new setting, looked at at once; it answers whether the cards shown changed.
func (l *ownerFileList) set(file string, now time.Time) bool {
	l.mu.Lock()
	if file != l.file {
		l.file, l.by, l.cards, l.done = file, "", nil, map[string]time.Time{}
	}
	l.looked, l.seen, l.said = time.Time{}, "", ""
	l.mu.Unlock()
	return l.look(now)
}

// ownerListRead is what a look found: unchanged, or the list's cards and its done file's lines, or why not.
type ownerListRead struct {
	unchanged bool
	seen, why string
	by        string
	cards     []ownerCard
	done      map[string]time.Time
}

// look reads the file again if 5 s went by since the last look and it changed since its last read; it answers
// whether the cards shown changed. The files are read with l.mu let go, and what's read is dropped if the setting
// changed meanwhile.
func (l *ownerFileList) look(now time.Time) bool {
	if l == nil {
		return false
	}
	l.io.Lock()
	defer l.io.Unlock()
	l.mu.Lock()
	if since := now.Sub(l.looked); !l.looked.IsZero() && since >= 0 && since < ownerListEvery {
		l.mu.Unlock()
		return false
	}
	l.looked = now
	file, seen := l.file, l.seen
	l.mu.Unlock()
	read := readOwnerFile(file, seen)
	l.mu.Lock()
	defer l.mu.Unlock()
	if read.unchanged || l.file != file {
		return false
	}
	before := l.shownLocked()
	switch {
	case file == "":
		l.cards, l.seen, l.said, l.problem = nil, "", "", ""
	case read.why != "":
		l.cards, l.seen, l.problem = nil, read.seen, read.why
		if said := read.why + " " + read.seen; said != l.said {
			l.said = said
			log.Printf("owner board: the list in %s shows no cards. %s", file, read.why)
		}
	default:
		l.by, l.cards, l.done, l.seen, l.said, l.problem = read.by, read.cards, read.done, read.seen, "", ""
	}
	return !slices.Equal(before, l.shownLocked())
}

// readOwnerFile reads the list file and its done file, unless neither changed since seen; with no lock held.
func readOwnerFile(file, seen string) ownerListRead {
	if file == "" {
		return ownerListRead{}
	}
	real, info, why := ownerListChecked(file)
	if why != "" {
		return ownerListRead{why: why}
	}
	donePath := ownerDonePath(real)
	doneInfo, doneErr := os.Lstat(donePath)
	now := fmt.Sprintf("%s %s %d %d", real, fileKey(info), info.Size(), info.ModTime().UnixNano())
	if doneErr == nil {
		now += fmt.Sprintf(" done %s %d %d", fileKey(doneInfo), doneInfo.Size(), doneInfo.ModTime().UnixNano())
	}
	if now == seen {
		return ownerListRead{unchanged: true}
	}
	var list struct {
		By    string            `json:"by"`
		Items []json.RawMessage `json:"items"`
	}
	data, err := readOwnerList(real, info)
	if err == nil {
		err = json.Unmarshal(data, &list)
	}
	by, byWhy := ownerText("The list's by", list.By, 1, 40, false)
	if err == nil && byWhy != "" {
		err = errors.New(byWhy)
	}
	if err != nil {
		return ownerListRead{seen: now, why: "It couldn't be read: " + err.Error()}
	}
	if doneErr != nil {
		doneInfo = nil
	}
	done, err := readOwnerDone(donePath, doneInfo)
	if err != nil {
		log.Printf("owner board: the done lines beside the list in %s can't be read, so none is hidden: %v", file, err)
	}
	return ownerListRead{seen: now, by: by, cards: ownerListItems(file, list.Items, by), done: done}
}

// ownerDonePath is the done file beside the list real: <name without .json>.done.jsonl.
func ownerDonePath(real string) string {
	return strings.TrimSuffix(real, filepath.Ext(real)) + ".done.jsonl"
}

// readOwnerList is the file real, as checked, whole: 256 KB at most, however it grows while it's read.
func readOwnerList(real string, checked os.FileInfo) ([]byte, error) {
	ownerBeforeOpen(real)
	file, _, err := openOwnerChecked(real, checked)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, ownerListMost+1))
	if err == nil && len(data) > ownerListMost {
		err = errors.New("it's over 256 KB")
	}
	return data, err
}

// readOwnerDone is the done file path's lines, as checked (checked: its Lstat, nil if it isn't there), each id's
// latest done_at: read through the same checked open as the list, its last 256 KB alone, past any line that isn't one.
func readOwnerDone(path string, checked os.FileInfo) (map[string]time.Time, error) {
	done := map[string]time.Time{}
	if checked == nil {
		return done, nil
	}
	if !checked.Mode().IsRegular() {
		return done, errors.New(path + " isn't a plain file")
	}
	ownerBeforeOpen(path)
	file, held, err := openOwnerChecked(path, checked)
	if err != nil {
		return done, err
	}
	defer file.Close()
	// From the byte before the last 256 KB, so the line cut in two there is known and passed.
	from := held.Size() - ownerListMost - 1
	if from > 0 {
		_, err = file.Seek(from, io.SeekStart)
	}
	data, readErr := io.ReadAll(io.LimitReader(file, ownerListMost+1))
	if err = cmp.Or(err, readErr); err != nil {
		return done, err
	}
	if from > 0 {
		data = data[bytes.IndexByte(data, '\n')+1:]
	}
	for line := range bytes.SplitSeq(data, []byte("\n")) {
		var entry struct {
			ID     string `json:"id"`
			DoneAt string `json:"done_at"`
		}
		at, timeErr := time.Time{}, json.Unmarshal(line, &entry)
		if timeErr == nil {
			at, timeErr = time.Parse(time.RFC3339, entry.DoneAt)
		}
		if timeErr == nil && ownerListID.MatchString(entry.ID) && at.After(done[entry.ID]) {
			done[entry.ID] = at
		}
	}
	return done, nil
}

// ownerListItems are the items that pass §1's checks, as cards by by; each left out is logged by its id (its first 64
// characters). The snapshot carries the board's 50 oldest, the store's and these together (ownerBoardShown).
func ownerListItems(file string, items []json.RawMessage, by string) []ownerCard {
	cards, ids := []ownerCard{}, map[string]bool{}
	for i, raw := range items {
		var item struct {
			ID string `json:"id"`
			ownerAsk
			Since string `json:"since"`
		}
		err := json.Unmarshal(raw, &item)
		ask, why := item.ownerAsk.checked()
		since, timeErr := time.Parse(time.RFC3339, item.Since)
		switch {
		case err != nil:
			why = "it isn't an item of the list's shape"
		case !ownerListID.MatchString(item.ID):
			why = "its id isn't 1 to 64 of a-z, 0-9, -, _ and ."
		case ids[item.ID]:
			why = "an item before it has its id"
		case why != "":
		case timeErr != nil:
			why = "its since isn't an RFC 3339 time"
		}
		ids[item.ID] = true
		if why != "" {
			id := item.ID
			if runes := []rune(id); len(runes) > 64 {
				id = string(runes[:64]) + "…"
			}
			log.Printf("owner board: the list in %s leaves out item %d (id %q): %s", file, i+1, id, why)
			continue
		}
		cards = append(cards, ownerCard{ID: ownerListPrefix + item.ID, ownerAsk: ask, Since: since.UTC().Format(time.RFC3339), By: by, Source: "file"})
	}
	return cards
}

// shownLocked is the file's cards but those its done file holds done at or after their since, with l.mu held.
func (l *ownerFileList) shownLocked() []ownerCard {
	return slices.DeleteFunc(slices.Clone(l.cards), func(c ownerCard) bool {
		since, _ := time.Parse(time.RFC3339, c.Since)
		at, done := l.done[strings.TrimPrefix(c.ID, ownerListPrefix)]
		return done && !at.Before(since)
	})
}

// shown is the file's cards the board shows.
func (l *ownerFileList) shown() []ownerCard {
	if l == nil {
		return nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.shownLocked()
}

// takeDown is the owner's Done on card id: one line for its keeper in <name>.done.jsonl beside the file, then the
// card hidden. The card is chosen with l.mu held, the line appended with it let go, and the card marked with it held
// again. Nothing is hidden if the line couldn't be written.
func (l *ownerFileList) takeDown(id string, now time.Time) (ownerCard, error) {
	l.io.Lock()
	defer l.io.Unlock()
	l.mu.Lock()
	shown, file := l.shownLocked(), l.file
	l.mu.Unlock()
	i := slices.IndexFunc(shown, func(c ownerCard) bool { return c.ID == id })
	if i < 0 {
		return ownerCard{}, errOwnerNotFound
	}
	card := shown[i]
	real, _, why := ownerListChecked(file)
	if why != "" {
		return card, errors.New(why)
	}
	// A since ahead of this clock (the keeper's own) is the line's done_at, so the line hides what it was written for.
	since, _ := time.Parse(time.RFC3339, card.Since)
	at := now.UTC().Truncate(time.Second)
	if at.Before(since) {
		at = since
	}
	key := strings.TrimPrefix(card.ID, ownerListPrefix)
	line, err := json.Marshal(struct {
		ID     string `json:"id"`
		DoneAt string `json:"done_at"`
		By     string `json:"by"`
	}{key, at.Format(time.RFC3339), "owner"})
	if err == nil {
		err = appendOwnerDone(ownerDonePath(real), append(line, '\n'))
	}
	if err != nil {
		return card, err
	}
	l.mu.Lock()
	if l.file == file && at.After(l.done[key]) {
		l.done[key] = at
	}
	l.mu.Unlock()
	return card, nil
}

// appendOwnerDone adds line to the file path in one write, making it 0600 if it isn't there: never through a link
// (noFollow), never waiting on a pipe (noWait), and only to a plain file with no other name (oneLink: a hard link
// could be any file of the volume), the one looked at if one was there. After a line break if the last line has none,
// so the keeper's last line stays whole.
func appendOwnerDone(path string, line []byte) error {
	before, err := os.Lstat(path)
	switch {
	case err == nil && !before.Mode().IsRegular():
		return errors.New(path + " isn't a plain file")
	case err != nil && !errors.Is(err, os.ErrNotExist):
		return err
	}
	ownerBeforeOpen(path)
	file, err := os.OpenFile(path, os.O_RDWR|os.O_APPEND|os.O_CREATE|noFollow|noWait, 0o600)
	if err != nil {
		return err
	}
	held, err := file.Stat()
	switch {
	case err != nil:
	case !held.Mode().IsRegular() || before != nil && !os.SameFile(before, held):
		err = errors.New(path + " changed while it was opened")
	case !oneLink(held):
		err = errors.New(path + " has another name (a hard link)")
	case held.Size() > 0:
		last := []byte{0}
		if _, err = file.ReadAt(last, held.Size()-1); err == nil && last[0] != '\n' {
			line = append([]byte{'\n'}, line...)
		}
	}
	if err == nil {
		_, err = file.Write(line)
	}
	if closed := file.Close(); err == nil {
		err = closed
	}
	return err
}

// ownerListDone is Done on a file card: the owner's alone, never the GM's, and its inbox hears nothing of it.
func (d *Deck) ownerListDone(id string, byOwner bool) (int, any) {
	if !byOwner {
		return http.StatusForbidden, ownerListNotTheGM
	}
	card, err := d.ownerList.takeDown(id, time.Now())
	switch {
	case errors.Is(err, errOwnerNotFound):
		return http.StatusNotFound, ownerNoCard
	case err != nil:
		log.Printf("owner board: couldn't tell %s's list that %s is done: %v", card.By, card.ID, err)
		return http.StatusInternalServerError, "Smolcorp couldn't tell " + card.By + "'s list it's done, so the card stays. Its log says why."
	}
	d.Refresh()
	return http.StatusOK, card
}

// ownerCopyName is the name a card's file is copied under to be opened (openOwnerFile): a board card's own id, which
// the app made, or for a file card, whose id its keeper wrote, of- and 16 hex digits of the id's SHA-256, never the id.
func ownerCopyName(id string) (string, bool) {
	switch {
	case ownerCardID.MatchString(id):
		return id, true
	case ownerListCardID.MatchString(id):
		sum := sha256.Sum256([]byte(id))
		return "of-" + hex.EncodeToString(sum[:8]), true
	}
	return "", false
}

// ownerListRoute serves GET and POST /setup/owner-list, the setting: the page's alone (goOnlyRoutes), and under the Mac
// app its own Settings window's alone for a change. GET answers {file, by, cards, problem}; POST ?file= keeps a file
// that checks, or "" for none, and answers 204 (the page's post() reads a JSON answer as the setup state).
func (d *Deck) ownerListRoute(w http.ResponseWriter, r *request) bool {
	if r.URL.Path != "/setup/owner-list" {
		return false
	}
	switch {
	case r.caller != callerPage:
		writeStatus(w)(http.StatusForbidden, ownerListRefusal)
	case r.Method == http.MethodGet:
		l := d.ownerList
		l.mu.Lock()
		answer := map[string]any{"file": l.file, "by": l.by, "cards": len(l.shownLocked()), "problem": l.problem}
		l.mu.Unlock()
		writeJSON(w, http.StatusOK, answer)
	case r.Method == http.MethodPost:
		file := strings.TrimSpace(r.URL.Query().Get("file"))
		if _, _, why := ownerListChecked(file); file != "" && why != "" {
			writeStatus(w)(http.StatusBadRequest, why)
			return true
		}
		if d.refusedConfigWhileHeld(w, func(c *Config) { c.OwnerListFile = file }) {
			return true
		}
		d.mu.Lock()
		d.config.OwnerListFile = file
		d.config.save()
		d.mu.Unlock()
		d.ownerList.set(file, time.Now())
		d.Refresh()
		w.WriteHeader(http.StatusNoContent)
	default:
		w.WriteHeader(http.StatusNotFound)
	}
	return true
}
