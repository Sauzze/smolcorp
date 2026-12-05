package desktop

import (
	"errors"
	"io"
	"io/fs"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/Sauzze/smolcorp/internal/sandbox"
)

// Staging an image (IMG2a, the image drop's design §3, §5.1–5.2). An image is kept by the core until you press
// Send, then given to its desk with your words (IMG3a):
//   - staged, each in a random folder of its own in the photos folder, which every desk's sandbox denies whole, old
//     profiles included, and which can't be listed. The page gets an opaque id, never a path, so ✕ (&drop=) truly
//     takes back what no sandboxed desk could see;
//   - sent to a desk in its sandbox: copied into its own inbox, hires/<id>/inbox, under a new name (only that desk
//     reads it, none writes it), and the staged copy goes;
//   - sent to a session started with `smolcorp run`: its folder and file renamed new in the photos folder.
//
// An id is one desk's and one caller's (r.phoneID), for stagedPhotoWait. Unsent, it goes on ✕, after that wait, at its
// desk's end and at the app's start; sent, once its desk has it (IMG3b), after photoWait, at its desk's end, at its
// fire and at the app's start. A send owns its ids from putStaged until it settles: pasted (photosUsed), refused
// before typing (photosBack), or, waiting with its words, let go (holdPhotos). Off a Mac
// no desk has a sandbox yet, so neither place would hold: images are refused there.

const (
	// stagedPhotoWait is how long a staged image waits for its Send, and stagedPerDesk how many wait for one desk.
	stagedPhotoWait = 10 * time.Minute
	stagedPerDesk   = 8
	// photosPerMessage is how many images go with one message, at most.
	photosPerMessage = 4
)

const (
	photoOffAMac      = "Images need this desk's sandbox, which isn't on this computer yet."
	photoNotSandboxed = "Images go only to desks in their sandbox, and this one isn't."
	photoNotOurs      = "Images go to desks Smolcorp started, and to Claude Code sessions you start with `smolcorp run claude`."
	photoByHand       = "Smolcorp didn't start this session, so it can't hand it images: start it with `smolcorp run claude` next time."
	photoStagedMost   = "At most 8 images can wait for a desk at once: send or take one out first."
	photoNotStaged    = "That image isn't waiting to be sent any more: add it again."
	photoTooMany      = "At most 4 images go with one message."
	photoFieldNamed   = "Send each field as it's named."
)

// imagesHere is whether this system's desks can be sent images: a Mac, whose desks start in their sandbox. A test
// plays another system with it.
var imagesHere = runtime.GOOS == "darwin"

// stagedID is a staged image's id, as the page holds it: 32 lower-case hex digits, 128 random bits.
var stagedID = regexp.MustCompile(`^[0-9a-f]{32}$`)

// stagedPhoto is an image staged for a desk: its desk, who staged it, its own folder in the photos folder and its
// file's name there, when, whether a send has it (from putStaged until photosUsed or photosBack), and whether a send
// that waits holds it.
type stagedPhoto struct {
	session, caller string
	folder, name    string
	at              time.Time
	sending, held   bool
}

// owned is whether a send has the image: no sweep, desk's end, ✕ or other send takes it then.
func (photo *stagedPhoto) owned() bool { return photo.sending || photo.held }

// sentPhoto is an image given to a desk, kept on record until it goes: in the inbox of desk own, or (own "") in its
// own folder in the photos folder.
type sentPhoto struct {
	session      string
	own          string
	folder, name string
	at           time.Time
}

// photoPlace is where a desk is given its images: the inbox in its own folder hires/<own>, or for a session started
// with `smolcorp run` (fresh) a new folder in the photos folder.
type photoPlace struct {
	own   string
	fresh bool
}

// photoSending is a send's images as they were put where its desk is told: their ids, their paths, and where; and
// what the look once they attached compares with (lookAfterAttach). tab is the desk's tab as the place was read from
// its session, which the send compares with its typing aim's (RT126IMG2A O6), and hire its engine hire's id, if any.
type photoSending struct {
	session string
	tab     string
	hire    string
	ids     []string
	paths   []string
	place   photoPlace
	look    attachLook
}

// imageTargetOf is the class of session id's desk, of agent's, and where it is given images, or the status and
// sentence that refuse it, from the core's own records alone: an engine's hire in the registry (by its tmux socket, or
// its launcher's token) in its sandbox now; a plain hire by its launcher's token, in its sandbox, at its own desk from
// its hire, never from its folder (RT126IMGDR4 O2); or a session with no hire whose launcher said temp=own
// (FXRUNTEMP). Off a Mac, and for any agent but Claude Code, none; each other class is told, in its own words, what
// would let it take images. photoPlaceOf runs the other checks on top.
func (d *Deck) imageTargetOf(id string, agent Agent) (imageTarget, int, string) {
	if !imagesHere {
		return imageTarget{}, http.StatusConflict, photoOffAMac
	}
	if agent != Claude {
		return imageTarget{}, http.StatusConflict, photoClaudeOnly
	}
	d.mu.Lock()
	s := d.sessions.Get(id)
	if s == nil {
		d.mu.Unlock()
		return imageTarget{}, http.StatusNotFound, "Session not found"
	}
	kind, name, socket := splitTab(s.Tab)
	var tab *launcherTab
	if kind == "launcher" {
		tab = d.launchers[name]
	}
	target := imageTarget{tab: s.Tab}
	var hireID, ownDesk, ownConfig string
	office, sandboxOff := false, false
	if tab != nil {
		hireID, ownDesk, ownConfig, office, sandboxOff = tab.hireID, tab.ownDesk, tab.ownConfig, tab.office, tab.sandboxOff
		target.launcher, target.said, target.folder = name, tab.said, tab.folder
	}
	byHand := d.byHandGMSession() == id
	d.mu.Unlock()
	hire := func(match func(Hire) bool) (imageTarget, int, string) {
		for _, h := range readRegistry(registryPath(), false).hires {
			if !match(h) || !isOpen(h) {
				continue
			}
			if !inSandbox(h) {
				return imageTarget{}, http.StatusConflict, photoNotSandboxed
			}
			// On a Mac, a desk's own folder is hires/<its id> (deskOwnID).
			if oneName(h.ID) {
				target.photoPlace, target.hire = photoPlace{own: h.ID}, &h
				return target, 0, ""
			}
			break
		}
		return imageTarget{}, http.StatusConflict, photoNotOurs
	}
	switch {
	case tab != nil && hireID != "":
		return hire(func(h Hire) bool { return h.ID == hireID })
	case kind == "tmux" && socket != "" && inHireSocketFolder(socket):
		return hire(func(h Hire) bool { return h.TmuxSocket != "" && filepath.Clean(h.TmuxSocket) == filepath.Clean(socket) })
	case tab != nil && office && sandboxOff:
		return imageTarget{}, http.StatusConflict, photoNotSandboxed
	case tab != nil && office && oneName(ownDesk):
		target.photoPlace, target.plain, target.config, target.configKnown = photoPlace{own: ownDesk}, true, ownConfig, true
		return target, 0, ""
	case tab != nil && office:
		// A plain hire's window connected again with its token spent (a restart of the core): Smolcorp started it,
		// but its desk is no longer on record (RT126IMG2A O4).
		return imageTarget{}, http.StatusConflict, photoPlainAgain
	case tab != nil && target.said.tempOwn:
		target.fresh, target.config, target.configKnown = true, target.said.claudeConfig, target.said.configSaid
		return target, 0, ""
	case tab != nil:
		// A launcher with no hire is always a session started with `smolcorp run` (RT126IMGDR4 O2): one that said no
		// temp=own started before this update, or while Smolcorp wasn't running.
		return imageTarget{}, http.StatusConflict, photoNoRunTemp
	case byHand:
		return imageTarget{}, http.StatusConflict, photoGMByHand
	case kind == "launcher":
		// A launcher's session whose launcher isn't connected (yet): a `smolcorp run` session between a restart of
		// Smolcorp and its launcher's reconnect, say. Smolcorp may have started it, so it isn't told it didn't
		// (RT1266R5 O1); its launcher, connected again, gives it its class.
		return imageTarget{}, http.StatusConflict, photoNotOurs
	}
	// No launcher, no hire's socket: a session started by hand.
	return imageTarget{}, http.StatusConflict, photoByHand
}

// stagePhoto is POST /photo and POST /talk/photo: the picture in r's body staged for session id's desk, typing
// nothing, answered with its id and size; or, with &drop=<id>, that staged image taken back. The query is read once
// here: a key that differs from drop only by case is refused, as is drop given twice. The desk is checked before the
// body is read, then its session and count once the image is kept (stage), and its place again at Send.
func (d *Deck) stagePhoto(from textFrom, w http.ResponseWriter, r *request, id string) {
	query := r.URL.Query()
	for key := range query {
		if key != "drop" && strings.EqualFold(key, "drop") {
			writeStatus(w)(http.StatusBadRequest, photoFieldNamed)
			return
		}
	}
	if _, dropping := query["drop"]; dropping {
		staged, ok := oneQueryWord(query, "drop")
		if !ok {
			writeStatus(w)(http.StatusBadRequest, photoFieldNamed)
			return
		}
		writeStatus(w)(d.dropStaged(r.phoneID, id, staged))
		return
	}
	answer := map[string]any{}
	if status, why := d.stage(from, r, id, answer); why != "" {
		writeStatus(w)(status, why)
		return
	}
	writeJSON(w, http.StatusOK, answer)
}

// stagedFor is how many images wait for session id's desk; stagedForLocked with the lock held.
func (d *Deck) stagedFor(id string) int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.stagedForLocked(id)
}

func (d *Deck) stagedForLocked(id string) int {
	n := 0
	for _, staged := range d.staged {
		if staged.session == id {
			n++
		}
	}
	return n
}

// dropStaged is &drop=: the image staged as staged for session id by caller taken back, its file deleted. Another
// desk's or another caller's id is answered as one that isn't there.
func (d *Deck) dropStaged(caller, id, staged string) (int, string) {
	d.mu.Lock()
	photo := d.staged[staged]
	if !stagedID.MatchString(staged) || photo == nil || photo.session != id || photo.caller != caller || photo.owned() {
		d.mu.Unlock()
		return http.StatusNotFound, photoNotStaged
	}
	delete(d.staged, staged)
	d.mu.Unlock()
	removePhotoFolder(supportDir, photo.folder)
	return http.StatusNoContent, ""
}

// putStaged puts the images staged as ids for session id by caller where its desk reads them (photoPlaceOf: every
// check of the card's, asked again): copied into its inbox under new names, or each one's folder and file renamed new
// for a `smolcorp run` session, and notes what the look after the attach compares with. The ids stay staged, marked
// as this send's (sending), until photosUsed: a send refused before anything is typed calls photosBack, and the page
// can try again. Each id must be staged for this desk, by this caller, within stagedPhotoWait, named once, and not
// another send's.
func (d *Deck) putStaged(caller, id string, agent Agent, ids []string) (photoSending, int, string) {
	if len(ids) > photosPerMessage {
		return photoSending{}, http.StatusBadRequest, photoTooMany
	}
	target, status, why := d.photoPlaceOf(id, agent)
	if why != "" {
		return photoSending{}, status, why
	}
	place := target.photoPlace
	sending := photoSending{session: id, tab: target.tab, place: place, look: target.lookBefore(id)}
	if target.hire != nil {
		sending.hire = target.hire.ID
	}
	var staged []stagedPhoto
	d.mu.Lock()
	for i, key := range ids {
		photo := d.staged[key]
		if !stagedID.MatchString(key) || slices.Contains(ids[:i], key) || photo == nil || photo.session != id ||
			photo.caller != caller || photo.owned() || time.Since(photo.at) >= stagedPhotoWait {
			d.mu.Unlock()
			return photoSending{}, http.StatusConflict, photoNotStaged
		}
		staged = append(staged, *photo)
	}
	for _, key := range ids {
		d.staged[key].sending = true
	}
	d.mu.Unlock()
	for i, photo := range staged {
		var path string
		var err error
		if place.fresh {
			// Once its folder moved, the record follows it, even if the file's rename then failed.
			var folder, name string
			if folder, name, path, err = renameFresh(supportDir, photo.folder, photo.name); folder != "" {
				d.mu.Lock()
				if kept := d.staged[ids[i]]; kept != nil {
					kept.folder, kept.name = folder, name
				}
				d.mu.Unlock()
			}
		} else {
			path, err = copyToInbox(supportDir, place.own, photo.folder, photo.name)
		}
		if err != nil {
			log.Printf("photo: an image for %s wasn't put where its desk reads it: %v", id, err)
			sending.ids = ids
			d.photosBack(sending)
			return photoSending{}, http.StatusInternalServerError, photoNotKept
		}
		sending.ids, sending.paths = append(sending.ids, ids[i]), append(sending.paths, path)
	}
	return sending, 0, ""
}

// photosUsed is a send's images once they were pasted: their ids forgotten, the staged copies of those copied into an
// inbox deleted, and what the desk was given kept on record until it goes (photosGone, the sweep, its end). What it
// was given is recorded from the send's own paths, whatever became of the ids meanwhile.
func (d *Deck) photosUsed(sending photoSending) {
	now := time.Now()
	var folders []string
	d.mu.Lock()
	for i, path := range sending.paths {
		sent := sentPhoto{session: sending.session, folder: filepath.Base(filepath.Dir(path)), name: filepath.Base(path), at: now}
		if !sending.place.fresh {
			sent = sentPhoto{session: sending.session, own: sending.place.own, name: filepath.Base(path), at: now}
		}
		d.photoSent = append(d.photoSent, sent)
		photo := d.staged[sending.ids[i]]
		if photo == nil {
			continue
		}
		delete(d.staged, sending.ids[i])
		if !sending.place.fresh {
			folders = append(folders, photo.folder)
		}
	}
	d.mu.Unlock()
	for _, folder := range folders {
		removePhotoFolder(supportDir, folder)
	}
}

// photosBack is a send refused before anything was typed: the copies in an inbox deleted, the ids still staged and
// no longer this send's (a renamed one at its new name, which its desk was never told).
func (d *Deck) photosBack(sending photoSending) {
	d.mu.Lock()
	for _, key := range sending.ids {
		if photo := d.staged[key]; photo != nil {
			photo.sending = false
		}
	}
	d.mu.Unlock()
	if sending.place.fresh {
		return
	}
	for _, path := range sending.paths {
		removeInboxFile(supportDir, sending.place.own, filepath.Base(path))
	}
}

// photosGone deletes what a send gave its desk, once the desk has the images (IMG3b), or their read is over.
func (d *Deck) photosGone(sending photoSending) {
	names := map[string]bool{}
	for _, path := range sending.paths {
		names[filepath.Base(path)] = true
	}
	d.mu.Lock()
	var gone []sentPhoto
	d.photoSent = slices.DeleteFunc(d.photoSent, func(sent sentPhoto) bool {
		if sent.session == sending.session && names[sent.name] {
			gone = append(gone, sent)
			return true
		}
		return false
	})
	d.mu.Unlock()
	removeSent(supportDir, gone)
}

// holdPhotos is a send that waits with its words (the paste hold's 202): held, its staged ids are skipped by every
// sweep and can't be taken back with ✕; let go (held false, the hold settled without sending them), they go, and so
// does everything putStaged made for them: its inbox copies, or its renamed folders.
func (d *Deck) holdPhotos(sending photoSending, held bool) {
	var folders []string
	d.mu.Lock()
	for _, key := range sending.ids {
		photo := d.staged[key]
		switch {
		case photo == nil:
		case held:
			photo.held = true
		default:
			delete(d.staged, key)
			folders = append(folders, photo.folder)
		}
	}
	d.mu.Unlock()
	if held {
		return
	}
	for _, path := range sending.paths {
		if sending.place.fresh {
			folders = append(folders, filepath.Base(filepath.Dir(path)))
		} else {
			removeInboxFile(supportDir, sending.place.own, filepath.Base(path))
		}
	}
	for _, folder := range folders {
		removePhotoFolder(supportDir, folder)
	}
}

// copyToInbox copies the staged image name, in folder in the photos folder, into desk own's inbox under a new name,
// and gives its path. The source is a plain file of one name, opened without following a link; the inbox is reached
// one name at a time, never through a link (openHireFolder), made 0700 if missing, refused if not the owner's folder
// at 0700; the file is new there (O_EXCL), 0600.
func copyToInbox(support, own, folder, name string) (string, error) {
	if !oneName(own) || !photoFile.MatchString(name) {
		return "", errHireFile
	}
	source := openDeskFolder(filepath.Join(support, photosFolder), folder)
	if source == nil {
		return "", errHireFile
	}
	defer source.Close()
	in, err := openWatched(source, name)
	if err != nil {
		return "", err
	}
	defer in.Close()
	info, err := in.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > photoBodyMost || fileLinks(in, info) != 1 {
		return "", errHireFile
	}
	hire, err := openHireFolder(support, []string{"hires", own})
	if err != nil {
		return "", err
	}
	defer hire.Close()
	if err := hire.Mkdir(sandbox.InboxName, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
		return "", err
	}
	inbox, err := hireFolderStep(hire, sandbox.InboxName)
	if err != nil {
		return "", err
	}
	defer inbox.Close()
	// The owner's, and 0700 as made: one a desk left otherwise while outside its sandbox is refused (RT126IMG2A O4).
	if here, err := inbox.Stat("."); err != nil || ownedByAnother(here) || runtime.GOOS != "windows" && here.Mode().Perm() != 0o700 {
		return "", errHireFile
	}
	copied := photoPrefix + randomHex(16) + filepath.Ext(name)
	out, err := inbox.OpenFile(copied, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return "", err
	}
	n, err := io.Copy(out, io.LimitReader(in, photoBodyMost+1))
	if closeErr := out.Close(); err == nil {
		err = closeErr
	}
	if err == nil && n > photoBodyMost {
		err = errHireFile
	}
	if err != nil {
		_ = inbox.Remove(copied)
		return "", err
	}
	return filepath.Join(hireFolder(support, own), sandbox.InboxName, copied), nil
}

// renameFresh renames the staged image name's folder in support's photos folder to a new random name (by its path:
// the unlisted photos folder can't be opened as a root), then the file in it, inside that folder, and gives the new
// folder, name and path. A link renamed there is refused (openDeskFolder), as is anything but a plain file at name.
// Once the folder moved, its new name is given even with an error, so its record follows it.
func renameFresh(support, folder, name string) (string, string, string, error) {
	photos := filepath.Join(support, photosFolder)
	if !photoFile.MatchString(name) {
		return "", "", "", errHireFile
	}
	fresh := randomHex(16)
	if err := os.Rename(filepath.Join(photos, folder), filepath.Join(photos, fresh)); err != nil {
		return "", "", "", err
	}
	root := openDeskFolder(photos, fresh)
	if root == nil {
		return fresh, name, "", errHireFile
	}
	defer root.Close()
	renamed := photoPrefix + randomHex(16) + filepath.Ext(name)
	if info, err := root.Lstat(name); err != nil || !info.Mode().IsRegular() {
		return fresh, name, "", errHireFile
	}
	if err := root.Rename(name, renamed); err != nil {
		return fresh, name, "", err
	}
	return fresh, renamed, filepath.Join(photos, fresh, renamed), nil
}

// removeInboxFile deletes name from desk own's inbox, reached as copyToInbox reaches it.
func removeInboxFile(support, own, name string) {
	if !oneName(own) || !oneName(name) {
		return
	}
	if inbox, err := openHireFolder(support, []string{"hires", own, sandbox.InboxName}); err == nil {
		_ = inbox.Remove(name)
		inbox.Close()
	}
}

// removeSent deletes what was given to desks: an inbox's file, or a folder in the photos folder.
func removeSent(support string, sent []sentPhoto) {
	for _, photo := range sent {
		if photo.own != "" {
			removeInboxFile(support, photo.own, photo.name)
		} else {
			removePhotoFolder(support, photo.folder)
		}
	}
}

// removeDeskInbox takes desk id's inbox away, at its fire: reached one name at a time, its links removed as links.
func removeDeskInbox(support, id string) {
	if !oneName(id) {
		return
	}
	if root, err := openHireFolder(support, []string{"hires", id}); err == nil {
		if err := root.RemoveAll(sandbox.InboxName); err != nil {
			log.Printf("hire: %s's inbox wasn't taken away: %v", id, err)
		}
		root.Close()
	}
}

// clearInboxes takes away every desk's inbox in support, as the app starts: what was sent in its last run went with
// its records. Each is reached as removeDeskInbox reaches it, never through a link.
func clearInboxes(support string) {
	entries, _ := os.ReadDir(filepath.Join(support, "hires"))
	for _, entry := range entries {
		if entry.IsDir() && oneName(entry.Name()) {
			removeDeskInbox(support, entry.Name())
		}
	}
}
