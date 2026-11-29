package desktop

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Sauzze/smolcorp/internal/sandbox"
)

// Send a photo (1.26 PH1): a photo from the phone (POST /photo) or an image pasted in the office window (POST
// /talk/photo) goes to one desk's agent, and nowhere else: staged first, then sent with your words (photostage.go).
// The phone's comes over Tailscale only, never the Wi-Fi's plain http (answer 6); the window's from this computer only.
//
// Only a JPEG or a PNG is taken, decoded and encoded again with the standard library, so its EXIF, GPS and every
// other kind of metadata are gone: what's kept is the pixels. A picture bigger than photoSideMost a side or
// photoPixelsMost in all is refused from its header, before it is decoded, so a small file can't unpack into
// gigabytes. One is decoded at a time.
//
// It is kept, 0600, in <support>/photos/<folder>/, outside every repo (the folder says to git that nothing in it is
// to be added), deleted as photostage.go says, whichever comes first: its path opens nothing for long. Answer 6's 24
// hours is only the most a photo may be kept, so no copy is kept for them.
// <folder> is a random name the app gives each image and keeps to itself, never its session id, and the photos folder
// can't be listed (photo_unlisted_*.go): another desk's agent can neither find a photo nor guess its path. The path,
// and so the photo, never goes into the events log, the viewer, webhooks, push, summaries or the conversation:
// hidePhotos takes it out of everything those are made from, an inbox's path included.

const (
	// photoBodyMost is the most a photo's request may hold, and photoArrival how long it may take to arrive.
	photoBodyMost = 8 << 20
	photoArrival  = 30 * time.Second
	// A picture's size, at most: a side, and all its pixels (a 6K screen's screenshot fits).
	photoSideMost   = 8192
	photoPixelsMost = 25_000_000
	// photoMemoryMost is the most a picture may take once unpacked, as photoMemory reckons it from its header: a
	// 25 MP picture of 16 bits a channel fits; a progressive CMYK JPEG that size doesn't.
	photoMemoryMost = 200 << 20
	// How long a photo given to a desk is kept, at most (well inside answer 6's 24 hours: photoNote says it).
	photoWait = 30 * time.Minute
	// photoJPEGQuality is the quality a JPEG is encoded again at.
	photoJPEGQuality = 90
	// photosFolder is the photos' folder in the support folder, and photoPrefix how each photo's name starts.
	photosFolder = "photos"
	photoPrefix  = "smolcorp-photo-"
)

// photoSweepEvery is how often the photos are looked through. A variable for the tests.
var photoSweepEvery = 10 * time.Minute

const (
	photoTooBig    = "Too big: a photo can be at most 8 MB."
	photoTooSlow   = "The photo took too long to arrive: at most 30 seconds."
	photoNotImage  = "Only a JPEG or PNG photo can be sent."
	photoTooLarge  = "Too large a picture: at most 8,192 pixels a side, 25 million in all."
	photoTooHeavy  = "That picture would take too much memory to open: send a smaller one."
	photoUnread    = "That photo couldn't be read."
	photoBusy      = "Busy with another photo: try again in a moment."
	photoNotKept   = "The photo couldn't be kept on this computer."
	photoInTheText = "a photo"
	// photoTailnetOnly: a phone stages a photo, and sends one with its words, over Tailscale only.
	photoTailnetOnly = "Photos are sent only over Tailscale."
)

// photoDecoding lets one photo be decoded at a time: a decoded picture can take a few hundred MB (photoMemoryMost,
// and the decoder's own work besides).
var photoDecoding = make(chan struct{}, 1)

// POST /photo?session=: a paired phone's photo, over Tailscale only. POST /talk/photo?session=: the office window's,
// from this computer only. Both 8 MB and 30 seconds at most, a photo's body being the picture itself, with its type;
// each stages it, or takes a staged one back with &drop= (stagePhoto).
func init() {
	registerPhoneRoute(phoneRoute{method: http.MethodPost, path: "/photo", access: accessPhoneSecure,
		refusal: says(photoTailnetOnly), maxBody: photoBodyMost, timeout: photoArrival,
		serve: func(d *Deck, w http.ResponseWriter, r *request, session string) {
			d.stagePhoto(textFromPhone, w, r, session)
		}})
	registerPhoneRoute(phoneRoute{method: http.MethodPost, path: "/talk/photo", access: accessWindow,
		refusal: func(d *Deck) string { return d.shownOnlyInTheWindow("Pasting a picture") }, maxBody: photoBodyMost,
		timeout: photoArrival, serve: func(d *Deck, w http.ResponseWriter, r *request, session string) {
			d.stagePhoto(textFromWindow, w, r, session)
		}})
}

// deskPhoto is whether the window can send a picture to a desk now, for the card GET /talk gives (`photo`): its
// typing's words first, then who takes images (phototakers.go).
type deskPhoto struct {
	OK  bool   `json:"ok"`
	Why string `json:"why"`
	// Note is what sending it an image means, by its class, for a desk that takes them.
	Note string `json:"note,omitempty"`
}

// stage is POST /photo and POST /talk/photo's picture (stagePhoto, photostage.go): the picture in r's body staged
// for session id's desk, typing nothing, its id and size put in answer. The desk is checked before the body is read;
// once the image is kept, only that its session is still here and the count are checked again. Its place is checked
// again at Send (putStaged).
func (d *Deck) stage(from textFrom, r *request, id string, answer map[string]any) (int, string) {
	d.mu.Lock()
	on := d.config.PhoneMicEnabled
	d.mu.Unlock()
	if from == textFromPhone && !on {
		return http.StatusForbidden, phoneTextOff
	}
	aim, status, why := d.typeTarget(from, id)
	if why != "" {
		return status, why
	}
	if _, status, why := d.photoPlaceOf(id, aim.agent); why != "" {
		return status, why
	}
	if d.stagedFor(id) >= stagedPerDesk {
		return http.StatusConflict, photoStagedMost
	}
	data, err := io.ReadAll(r.Body)
	var tooBig *http.MaxBytesError
	switch {
	case errors.As(err, &tooBig):
		return http.StatusRequestEntityTooLarge, photoTooBig
	case err != nil:
		return http.StatusRequestTimeout, photoTooSlow
	}
	clean, extension, status, why, busy := cleanPhotoAlone(r.Header.Get("Content-Type"), data)
	if busy {
		return http.StatusTooManyRequests, photoBusy
	}
	if why != "" {
		return status, why
	}
	size, _, err := image.DecodeConfig(bytes.NewReader(clean))
	if err != nil {
		return http.StatusBadRequest, photoUnread
	}
	// Its own folder, a new random name.
	folder := randomHex(16)
	path, err := keepPhoto(supportDir, folder, extension, clean)
	if err != nil {
		return http.StatusInternalServerError, photoNotKept
	}
	d.mu.Lock()
	// Ended, or filled by another image, while this one was made: it goes at once.
	if gone := d.sessions.Get(id) == nil; gone || d.stagedForLocked(id) >= stagedPerDesk {
		d.mu.Unlock()
		removePhotoFolder(supportDir, folder)
		if gone {
			return http.StatusNotFound, "Session not found"
		}
		return http.StatusConflict, photoStagedMost
	}
	staged := randomHex(16)
	if d.staged == nil {
		d.staged = map[string]*stagedPhoto{}
	}
	d.staged[staged] = &stagedPhoto{session: id, caller: r.phoneID, folder: folder, name: filepath.Base(path), at: time.Now()}
	d.mu.Unlock()
	d.rounds.after(stagedPhotoWait+time.Second, d.sweepPhotos)
	answer["photo"], answer["width"], answer["height"] = staged, size.Width, size.Height
	return http.StatusOK, ""
}

// cleanPhotoAlone is cleanPhoto in photoDecoding's one place, or busy when another photo has it. The place is given
// back however cleanPhoto ends, a panic too: net/http recovers a handler's panic, and a place kept would answer every
// later photo busy until the app restarts (RT126IMG2B O1).
func cleanPhotoAlone(contentType string, data []byte) (clean []byte, extension string, status int, why string, busy bool) {
	select {
	case photoDecoding <- struct{}{}:
	default:
		return nil, "", 0, "", true
	}
	defer func() { <-photoDecoding }()
	clean, extension, status, why = photoCleaner(contentType, data)
	return clean, extension, status, why, false
}

// photoCleaner is cleanPhoto; a row puts one that panics in its place.
var photoCleaner = cleanPhoto

// cleanPhoto is the picture in data as a new file of the same type, with nothing but its pixels, and its extension;
// or the status and sentence that refuse it. contentType must say the type the bytes are.
func cleanPhoto(contentType string, data []byte) ([]byte, string, int, string) {
	kind, _, _ := mime.ParseMediaType(contentType)
	var config func(io.Reader) (image.Config, error)
	var decode func(io.Reader) (image.Image, error)
	var extension string
	switch {
	case kind == "image/jpeg" && bytes.HasPrefix(data, []byte{0xFF, 0xD8, 0xFF}):
		config, decode, extension = jpeg.DecodeConfig, jpeg.Decode, ".jpg"
	case kind == "image/png" && bytes.HasPrefix(data, []byte("\x89PNG\r\n\x1a\n")):
		config, decode, extension = png.DecodeConfig, png.Decode, ".png"
	default:
		return nil, "", http.StatusUnsupportedMediaType, photoNotImage
	}
	// A JPEG's EXIF orientation, read before its EXIF goes: the picture is turned upright once decoded (photo_orient.go).
	orientation := 1
	if extension == ".jpg" {
		orientation = photoOrientation(data)
	}
	// The size its header gives, before anything is unpacked.
	size, err := config(bytes.NewReader(data))
	switch {
	case err != nil:
		return nil, "", http.StatusBadRequest, photoUnread
	case size.Width <= 0 || size.Height <= 0:
		return nil, "", http.StatusBadRequest, photoUnread
	case size.Width > photoSideMost || size.Height > photoSideMost || size.Width*size.Height > photoPixelsMost:
		return nil, "", http.StatusRequestEntityTooLarge, photoTooLarge
	case photoMemory(size, extension == ".jpg" && progressiveJPEG(data))+turnedMemory(size, orientation) > photoMemoryMost:
		return nil, "", http.StatusRequestEntityTooLarge, photoTooHeavy
	}
	picture, err := decode(bytes.NewReader(data))
	if err != nil {
		return nil, "", http.StatusBadRequest, photoUnread
	}
	if bounds := picture.Bounds(); bounds.Dx() != size.Width || bounds.Dy() != size.Height {
		return nil, "", http.StatusBadRequest, photoUnread
	}
	if picture = upright(picture, orientation); picture == nil {
		return nil, "", http.StatusBadRequest, photoUnread
	}
	var out bytes.Buffer
	if extension == ".jpg" {
		err = jpeg.Encode(&out, picture, &jpeg.Options{Quality: photoJPEGQuality})
	} else {
		err = (&png.Encoder{CompressionLevel: png.DefaultCompression}).Encode(&out, picture)
	}
	if err != nil {
		return nil, "", http.StatusBadRequest, photoUnread
	}
	return out.Bytes(), extension, 0, ""
}

// photoMemory is about how many bytes a picture of size takes once decoded: its pixels, at the bytes a pixel of its
// colours takes, and for a progressive JPEG the 4-byte coefficients the decoder keeps for each of its channels too.
func photoMemory(size image.Config, progressive bool) int {
	perPixel, channels := 4, 3
	switch size.ColorModel {
	case color.GrayModel:
		perPixel, channels = 1, 1
	case color.Gray16Model:
		perPixel, channels = 2, 1
	case color.YCbCrModel:
		perPixel = 3
	case color.CMYKModel:
		channels = 4
	case color.RGBA64Model, color.NRGBA64Model:
		perPixel = 8
	}
	if _, paletted := size.ColorModel.(color.Palette); paletted {
		perPixel = 1
	}
	if progressive {
		perPixel += 4 * channels
	}
	return size.Width * size.Height * perPixel
}

// progressiveJPEG says whether the JPEG in data has a progressive frame header: its segments are walked up to the
// first scan.
func progressiveJPEG(data []byte) bool {
	for at := 2; at+4 <= len(data) && data[at] == 0xFF; {
		switch marker := data[at+1]; {
		case marker == 0xC2 || marker == 0xC6 || marker == 0xCA || marker == 0xCE:
			return true
		case marker == 0xDA:
			return false
		case marker == 0xFF:
			at++
			continue
		}
		at += 2 + (int(data[at+2])<<8 | int(data[at+3]))
	}
	return false
}

// photosFolderReady makes support's photos folder if it isn't there, refuses one that isn't a folder (a link put in
// its place, say), and has it unlisted again, as it must always be: a sweep that stopped half way leaves it listed.
func photosFolderReady(support string) (string, error) {
	photos := filepath.Join(support, photosFolder)
	if err := os.MkdirAll(support, 0o700); err != nil {
		return "", err
	}
	if err := os.Mkdir(photos, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
		return "", err
	}
	if info, err := os.Lstat(photos); err != nil || !info.IsDir() {
		return "", errors.New("the photos folder isn't a folder")
	}
	return photos, unlistPhotos(photos, true)
}

// openDeskFolder is the desk's photo folder folder in photos, opened as a root so nothing in it is followed out;
// nil when it isn't a folder of its own there (a link, a file, nothing).
func openDeskFolder(photos, folder string) *os.Root {
	desk := filepath.Join(photos, folder)
	before, err := os.Lstat(desk)
	if err != nil || !before.IsDir() {
		return nil
	}
	root, err := os.OpenRoot(desk)
	if err != nil {
		return nil
	}
	if now, err := root.Stat("."); err != nil || !os.SameFile(before, now) {
		root.Close()
		return nil
	}
	return root
}

// keepPhoto writes data as a new photo in folder, a desk's folder in support's photos folder, private to you, and
// gives its path. Each name is new and random, and opened only if it doesn't exist; nothing is followed out of the
// desk's folder (os.Root), so a link put there can't send a photo anywhere else.
func keepPhoto(support, folder, extension string, data []byte) (string, error) {
	photos, err := photosFolderReady(support)
	if err != nil {
		return "", err
	}
	// git, in a repo that holds the support folder (a home folder kept in git), is told to add nothing here.
	if ignore, err := os.OpenFile(filepath.Join(photos, ".gitignore"), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600); err == nil {
		_, _ = ignore.WriteString("*\n")
		ignore.Close()
	}
	if err := os.Mkdir(filepath.Join(photos, folder), 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
		return "", err
	}
	root := openDeskFolder(photos, folder)
	if root == nil {
		return "", errors.New("the desk's photo folder isn't a folder")
	}
	defer root.Close()
	name := photoPrefix + randomHex(16) + extension
	f, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return "", err
	}
	_, err = f.Write(data)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		_ = root.Remove(name)
		return "", err
	}
	return filepath.Join(photos, folder, name), nil
}

// forgetEndedPhotos deletes the images staged for, or given to, the desks that have ended since the deck last
// changed, but those a send has. With the lock held; the files go on the deck's rounds.
func (d *Deck) forgetEndedPhotos() {
	// An elsewhere mark lasts until its session ends (phototakers.go).
	for session := range d.photoElsewhere {
		if d.sessions.Get(session) == nil {
			delete(d.photoElsewhere, session)
		}
	}
	staged, sent := d.photosTakenAway(func(session string, at time.Time) bool { return d.sessions.Get(session) == nil })
	if len(staged)+len(sent) == 0 {
		return
	}
	support := supportDir
	d.rounds.run(func() {
		for _, folder := range staged {
			removePhotoFolder(support, folder)
		}
		removeSent(support, sent)
	})
}

// photosTakenAway takes off the deck's records the staged images (but those a send has) and the images given to
// desks for which gone says so, and gives what to delete: the staged ones' folders, and the ones given. With the lock held.
func (d *Deck) photosTakenAway(gone func(session string, at time.Time) bool) ([]string, []sentPhoto) {
	var staged []string
	for id, photo := range d.staged {
		if !photo.owned() && gone(photo.session, photo.at.Add(stagedPhotoWait)) {
			staged = append(staged, photo.folder)
			delete(d.staged, id)
		}
	}
	var sent []sentPhoto
	d.photoSent = slices.DeleteFunc(d.photoSent, func(photo sentPhoto) bool {
		if gone(photo.session, photo.at.Add(photoWait)) {
			sent = append(sent, photo)
			return true
		}
		return false
	})
	return staged, sent
}

// removePhotoFolder deletes folder, a desk's photo folder or anything else in the photos folder, never anything
// outside it: a link is removed itself, not followed. The photos folder can't be listed, so its RemoveAll can't be
// used; a desk's folder holds files only, each removed inside its root.
func removePhotoFolder(support, folder string) {
	if folder == "" || folder == "." || folder == ".." || strings.ContainsAny(folder, `/\`) {
		return
	}
	photos := filepath.Join(support, photosFolder)
	if root := openDeskFolder(photos, folder); root != nil {
		if dir, err := root.Open("."); err == nil {
			names, _ := dir.Readdirnames(-1)
			dir.Close()
			for _, name := range names {
				_ = root.RemoveAll(name)
			}
		}
		root.Close()
	}
	_ = os.Remove(filepath.Join(photos, folder))
}

// sweepPhotos deletes the staged images older than stagedPhotoWait and the images given to desks older than
// photoWait, and those of desks no longer here, but the ones a send has; the photos folder is unlisted
// again. Without the lock. The deck knows every image's folder: the photos folder is never listed here.
func (d *Deck) sweepPhotos() { d.sweepPhotosAt(time.Now()) }

// sweepPhotosAt is sweepPhotos as at now.
func (d *Deck) sweepPhotosAt(now time.Time) {
	d.mu.Lock()
	staged, sent := d.photosTakenAway(func(session string, until time.Time) bool {
		return d.sessions.Get(session) == nil || !now.Before(until)
	})
	d.mu.Unlock()
	photos := filepath.Join(supportDir, photosFolder)
	if info, err := os.Lstat(photos); err == nil && info.IsDir() {
		_ = unlistPhotos(photos, true)
	}
	for _, folder := range staged {
		removePhotoFolder(supportDir, folder)
	}
	removeSent(supportDir, sent)
}

// clearPhotos deletes every photo in support's photos folder, and every desk's inbox (clearInboxes), as the app
// starts: the folders' names went with the last run. The photos folder is listed only here, and only for that one
// read; it is unlisted again before anything is deleted, and at once if the app stops half way (photosFolderReady,
// sweepPhotosAt and the next start).
func clearPhotos(support string) {
	clearInboxes(support)
	photos := filepath.Join(support, photosFolder)
	info, err := os.Lstat(photos)
	if err != nil {
		return
	}
	if !info.IsDir() {
		_ = os.Remove(photos)
		return
	}
	var names []string
	if unlistPhotos(photos, false) == nil {
		if dir, err := os.Open(photos); err == nil {
			names, _ = dir.Readdirnames(-1)
			dir.Close()
		}
	}
	_ = unlistPhotos(photos, true)
	for _, name := range names {
		if name != ".gitignore" {
			removePhotoFolder(support, name)
		}
	}
}

// photoFenceRules are the deny rules a hire's settings get for the photos (hiresettings.go), beside deny's, for a hire
// whose Claude accounts are profiles: nothing in the photos folder can be changed, and no prompt store, where another
// desk's photo's path is written, can be read or changed (promptStoreRules). Reading the photos isn't denied by name: a
// desk's own photo must open, and no rule can say "all but its own"; the others' are kept by the folder that can't be
// listed, their random names, and their going once read.
func photoFenceRules(support string, profiles []claudeProfile, deny []string) []string {
	have := map[string]bool{}
	for _, rule := range deny {
		have[rule] = true
	}
	var rules []string
	for _, rule := range append([]string{"Edit(" + absoluteRulePath(support) + "/" + photosFolder + "/**)"}, promptStoreRules(profiles)...) {
		if !have[rule] {
			have[rule] = true
			rules = append(rules, rule)
		}
	}
	return rules
}

// claudePromptStores are where Claude Code writes what is typed into a desk, a photo's path with it, or words its
// agent wrote from it, in its config folder (~/.claude, or a profile's CLAUDE_CONFIG_DIR): its own list of a project's
// data (the prompt history and its staging copies, the transcripts, the tasks, debug logs and file history of a
// session, and the config whose project entries keep a history, with its backups), and the other stores of its own
// beside them that can hold a prompt or a tool's input. Claude Code reads and writes them itself, never through a
// tool, so denying them to a hire's tools takes nothing from it. Left readable: plans (the desk's own plan, which it
// writes with Write), image-cache and uploads (pictures pasted or attached in its own pane, which it opens with Read),
// and stores that hold no prompt (shell-snapshots, session-env, ide, statsig, cache, plugins, skills…). An image sent
// through the office does become a pasted image (photoattach.go): Claude Code 2.1.332 keeps its copy in its temp
// folder, the desk's own in the support folder, and none in image-cache; an older one that writes image-cache in a
// Claude folder desks read is never sent images (imageFloor), and the look after each attach checks (lookAfterAttach).
var claudePromptStores = []string{
	"*history.jsonl*", "paste-cache/**", "projects/**", "todos/**", "tasks/**", "file-history/**", "sessions/**",
	"jobs/**", "teams/**", "debug/**", "logs/**", "traces/**", "telemetry/**", "dump-prompts/**", "api-dumps/**",
	"feedback-bundles/**", "usage-data/**", "backups/**", ".claude*.json*",
}

// otherPromptStores are the other agents' prompt histories and sessions, where a photo sent to one of their desks has
// its path: Codex's, Gemini CLI's and OpenCode's, in their own folders.
var otherPromptStores = []string{
	"~/.codex/history.jsonl", "~/.codex/sessions/**", "~/.codex/archived_sessions/**", "~/.codex/log/**",
	"~/.gemini/tmp/**", "~/.local/share/opencode/**", "~/.local/state/opencode/**",
}

// promptStoreRules deny a hire's tools every prompt store (claudePromptStores, otherPromptStores), reading and
// changing alike. A desk's settings ride in its command line, which holds at most 32767 characters on Windows, so
// they are few whatever the number of accounts: one per store for ~/.claude and every ~/.claude-<name> at once
// (~/.claude*/), with its .claude.json beside them, and more only for an account whose folder is elsewhere
// (claudeStoreFolder). A Read rule keeps Grep and Glob out too: Claude Code leaves what it denies out of their search.
func promptStoreRules(profiles []claudeProfile) []string {
	patterns := []string{"~/.claude*.json*"}
	folders := []string{"~/.claude*"}
	for _, profile := range profiles {
		if folder, ok := claudeStoreFolder(profile.Dir); ok && !slices.Contains(folders, folder) {
			folders = append(folders, folder)
		}
	}
	for _, folder := range folders {
		for _, store := range claudePromptStores {
			patterns = append(patterns, folder+"/"+store)
		}
	}
	patterns = append(patterns, otherPromptStores...)
	var rules []string
	for _, pattern := range patterns {
		rules = append(rules, "Read("+pattern+")", "Edit("+pattern+")")
	}
	return rules
}

// claudeStoreFolder is how a hire's rules name the folder of an account (a CLAUDE_CONFIG_DIR, which can be any
// folder) beside ~/.claude*/: none for ~/.claude or a ~/.claude-<name>, which that covers; from ~ for one elsewhere in
// the home folder (~/accounts/work); and for one outside it, whose full path can be of any length, by its last two
// folders anywhere on its drive (//**/claude/work, //d/**/claude/work on Windows), which takes in that folder and
// any other of the same two names. ok is false for a folder that isn't a full path. Claude Code roots ~ at the hire's
// HOME, which no launch sets, so it is homeDir: a launcher that set another would have to name these folders in full.
func claudeStoreFolder(dir string) (folder string, ok bool) {
	dir = filepath.Clean(dir)
	if !filepath.IsAbs(dir) || strings.ContainsRune(dir, 0) {
		return "", false
	}
	if home := filepath.Clean(homeDir); filepath.IsAbs(home) {
		if rel, err := filepath.Rel(home, dir); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel) {
			rel = filepath.ToSlash(rel)
			switch {
			case rel == ".":
				return "~", true
			case !strings.Contains(rel, "/") && strings.HasPrefix(rel, ".claude"):
				return "", false
			}
			return "~/" + rel, true
		}
	}
	path := strings.TrimPrefix(absoluteRulePath(dir), "//")
	drive := ""
	if len(dir) >= 2 && dir[1] == ':' {
		drive, path, _ = strings.Cut(path, "/")
		drive += "/"
	}
	names := strings.Split(path, "/")
	if len(names) <= 2 {
		// A drive's or the disk's root (D:\, /) without its last slash: the store is written after one.
		return strings.TrimSuffix(absoluteRulePath(dir), "/"), true
	}
	return "//" + drive + "**/" + strings.Join(names[len(names)-2:], "/"), true
}

// photoFile is a photo's file name, whole.
var photoFile = regexp.MustCompile(`^` + photoPrefix + `[0-9a-f]{32}\.(?:jpg|png)$`)

// photoName is a photo's file name, wherever its path is written.
var photoName = regexp.MustCompile(`[^\s"'` + "`" + `]*` + photoPrefix + `[0-9a-f]{32}\.(?:jpg|png)`)

// hidePhotos is text with every photo's path, and every path into the photos folder or a desk's inbox, said as "a
// photo": for what leaves the agent's own conversation, the events log, a desk's activity, a prompt's label and the
// summaries. An inbox's path is matched from the support folder, which can hold a space ("Application Support").
func hidePhotos(text string) string {
	photos := filepath.Join(supportDir, photosFolder)
	written := []string{photos, filepath.ToSlash(photos), strings.ReplaceAll(photos, `\`, `\\`)}
	if !filepath.IsAbs(supportDir) {
		written = nil
	}
	if strings.Contains(text, sandbox.InboxName) && filepath.IsAbs(supportDir) {
		text = inboxPathsOf(supportDir).ReplaceAllString(text, photoInTheText)
	}
	for _, written := range written {
		for start := strings.Index(text, written); start >= 0; start = strings.Index(text, written) {
			end := start + len(written)
			for end < len(text) && !strings.ContainsRune(" \t\r\n\"'`", rune(text[end])) {
				end++
			}
			text = text[:start] + photoInTheText + text[end:]
		}
	}
	if strings.Contains(text, photoPrefix) {
		text = photoName.ReplaceAllString(text, photoInTheText)
	}
	return text
}

// inboxPathsMade is inboxPaths last made, and for which support folder: hidePhotos runs on every event.
var inboxPathsMade struct {
	sync.Mutex
	support string
	paths   *regexp.Regexp
}

// inboxPathsOf is inboxPaths(support), made once for each support folder in a row.
func inboxPathsOf(support string) *regexp.Regexp {
	inboxPathsMade.Lock()
	defer inboxPathsMade.Unlock()
	if inboxPathsMade.paths == nil || inboxPathsMade.support != support {
		inboxPathsMade.support, inboxPathsMade.paths = support, inboxPaths(support)
	}
	return inboxPathsMade.paths
}

// inboxPaths matches a path into any desk's inbox in support, as written with either slash or a doubled backslash,
// up to the end of its name.
func inboxPaths(support string) *regexp.Regexp {
	hires := filepath.Join(support, "hires")
	forms := []string{regexp.QuoteMeta(hires), regexp.QuoteMeta(filepath.ToSlash(hires)), regexp.QuoteMeta(strings.ReplaceAll(hires, `\`, `\\`))}
	slash, end := `(?:/|\\\\|\\)`, `[^\s"'`+"`"+`]`
	return regexp.MustCompile(`(?:` + strings.Join(forms, "|") + `)` + slash + `[^/\\\s"'` + "`" + `]+` + slash +
		regexp.QuoteMeta(sandbox.InboxName) + `(?:` + slash + end + `*)?`)
}
