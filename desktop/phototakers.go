package desktop

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/Sauzze/smolcorp/internal/sandbox"
)

// Who takes images (IMG2c, the image drop's design §6 and §3.4). An image goes only to a Claude Code session whose
// every copy of it sits where every desk profile ever shipped denies it: its temp copy in the support folder (its own
// hires/<id>/tmp, or run-temp/<id> for a session started with `smolcorp run`), its transcript in its own Claude
// folder or in ~/.claude, and no image-cache write in a Claude folder desks read. Each target is judged from the
// core's own records and its own files alone, never another desk's: the card says yes, or the first check that fails
// in one sentence, and staging and Send ask the same (photoPlaceOf).
//
// The checks, in order: the desk can be typed into (the card's typing); a Mac; Claude Code; the class (a desk in its
// sandbox, or a `smolcorp run` session); a sandboxed desk's own profile at sandbox.ProfileGenStartBelow or later; a
// session's own temp folder there; no --settings; no settings file that moves Claude Code's temp folder (scanned for
// every target, RT126IMGDR4 N2); its Claude folder its own or ~/.claude; on ~/.claude, a Claude Code at imageFloor or
// later; no elsewhere mark from an earlier image's look; and a launcher that said it takes images.

const (
	photoClaudeOnly     = "Images go only to Claude Code desks for now."
	photoGMByHand       = "Start your General Manager with `smolcorp gm login -- smolcorp run claude` to send it images."
	photoRestartInSetup = "Restart it in Setup to send it images: it started before the update that lets it take them. A restart ends its conversation."
	photoGMHireAgain    = "Fire your General Manager and hire it again on Easy setup to send it images."
	photoPlainAgain     = "Close its window and hire it again to send it images."
	photoNoRunTemp      = "This session has no temporary folder of its own (it started before this update, or while Smolcorp wasn't running): start it again to send it images."
	photoFlagSettings   = "This session was started with --settings, so Smolcorp can't tell where Claude Code keeps images: start it without to send it images."
	photoBelowFloor     = "This Claude Code may keep images in your Claude folder, where desks can read them: update it with Anthropic's installer to send it images."
	photoElsewhere      = "Claude Code didn't keep the last image in this desk's own folder, so Smolcorp sends it no more until it starts again."
	photoStartAgain     = "Start this session again to send it images."
	photoRelativeConfig = "This session names its Claude folder by a relative path, so Smolcorp can't tell which it is: start it with a full path, or on your main account, to send it images."
)

// What sending an image means, by the class of desk (`photo.note`): Smolcorp's own copy goes once the desk has it;
// what the desk keeps is said, with no time promised for it.
const (
	photoNoteOwn = "Images go with your message. Smolcorp deletes its own copy once the desk has the image. The desk " +
		"keeps it in its conversation, in its own folder, until you fire or restart it."
	photoNotePlain = "Images go with your message. Smolcorp deletes its own copy once the desk has the image. Claude Code " +
		"keeps it in this conversation, in your Claude folder, and a copy in the desk's own folder that goes when it " +
		"stops. Other desks in their sandbox can't open either; desks with the sandbox off can, as they can read your " +
		"conversations."
	photoNoteRun = "Images go with your message. Smolcorp deletes its own copy once the desk has the image. Claude Code " +
		"keeps it in this conversation, in your Claude folder, and a copy in a folder of Smolcorp's that goes when the " +
		"session ends. Desks in their sandbox can't open either; desks with the sandbox off can, as they can read your " +
		"conversations."
)

// imageFloor is the oldest Claude Code sent images on ~/.claude: the only version read, which keeps no image in
// <Claude folder>/image-cache. The Studio's row may lower it to the oldest one shown not to.
const imageFloor = "2.1.332"

// claudeManagedFolder is where a Mac keeps Claude Code's managed settings, which apply to every Claude Code on it. A
// variable for the tests.
var claudeManagedFolder = "/Library/Application Support/ClaudeCode"

// imageTarget is a desk images may go to, as the core's records say it (imageTargetOf): its place, and what its
// checks read.
type imageTarget struct {
	photoPlace
	// tab is the desk's tab, read with the rest from its session.
	tab string
	// hire is an engine hire's record, whose Claude folder is its own; plain is a plain hire, by its token.
	hire  *Hire
	plain bool
	// launcher is its launcher's id, "" on a tmux pane, and said what that launcher said at its last connect.
	launcher string
	said     launcherWords
	// folder is its launcher's folder: a `smolcorp run` session's project, or a plain hire's.
	folder string
	// config is the Claude folder it runs on, "" for ~/.claude, when configKnown (not for an engine hire).
	config      string
	configKnown bool
}

// note is what sending this desk an image means.
func (t imageTarget) note() string {
	switch {
	case t.fresh:
		return photoNoteRun
	case t.plain:
		return photoNotePlain
	}
	return photoNoteOwn
}

// claudeFolder is the Claude folder the target's Claude Code runs on.
func (t imageTarget) claudeFolder() string {
	switch {
	case t.hire != nil:
		return filepath.Join(hireFolder(supportDir, t.own), deskClaudeName)
	case t.config != "":
		return t.config
	}
	return filepath.Join(homeDir, ".claude")
}

// tempFolder is where the target's Claude Code keeps its temp files: its own folder's, or its session's.
func (t imageTarget) tempFolder() string {
	if t.fresh {
		return runTempOf(supportDir, t.launcher)
	}
	return deskTempFolder(supportDir, t.own)
}

// photoPlaceOf is where session id's desk, of agent's, is given images, with what its checks read, or the status and
// sentence that refuse it: its class from the core's records (imageTargetOf), then every other check (imageRefusal).
// The card, staging and Send ask it alike.
func (d *Deck) photoPlaceOf(id string, agent Agent) (imageTarget, int, string) {
	target, status, why := d.imageTargetOf(id, agent)
	if why != "" {
		return imageTarget{}, status, why
	}
	if why := d.imageRefusal(id, target); why != "" {
		return imageTarget{}, http.StatusConflict, why
	}
	return target, 0, ""
}

// photoTaking is the card's `photo` for session id, whose typing is typing: its typing's words first, then the first
// image check that fails; the note says what an image to it means, when it takes them.
// The desk's own answer is the phone's entry's too (deskPhotoOf, photoentry.go).
func (d *Deck) photoTaking(id string, typing deskTyping, agent Agent) deskPhoto {
	photo := d.deskPhotoOf(id, agent)
	if !typing.OK {
		return deskPhoto{Why: typing.Why, Note: photo.Note}
	}
	return photo
}

// imageRefusal is the first of §6's checks after the class that target, session id's desk, fails, or "".
func (d *Deck) imageRefusal(id string, t imageTarget) string {
	if t.own != "" {
		if gen, ok := deskProfileGeneration(supportDir, t.own); !ok || gen < sandbox.ProfileGenStartBelow {
			return d.staleWords(t)
		}
	}
	if t.fresh && !runTempHeld(supportDir, t.launcher) {
		return photoNoRunTemp
	}
	if t.said.flagSettings {
		return photoFlagSettings
	}
	if t.hire == nil && t.config != "" && !filepath.IsAbs(t.config) { // never read from the core's folder (RT126IMG2C O1)
		return photoRelativeConfig
	}
	if why := scanSettings(t.settingsFiles()); why != "" {
		return why
	}
	if t.hire == nil {
		if !t.configKnown {
			return photoStartAgain
		}
		if !onMainAccount(t.config) {
			return d.otherAccountWords(t.config)
		}
		if !versionAtLeast(t.said.claudeVersion, imageFloor) {
			return photoBelowFloor
		}
	}
	d.mu.Lock()
	elsewhere := d.photoElsewhere[id]
	d.mu.Unlock()
	switch {
	case elsewhere:
		return photoElsewhere
	case t.launcher != "" && !t.said.takesImages && t.fresh:
		return photoStartAgain
	case t.launcher != "" && !t.said.takesImages:
		return photoPlainAgain
	}
	return ""
}

// staleWords is what a desk in its sandbox started before the update that lets it take images is told: a plain hire,
// to hire it again; the hired General Manager, to fire it and hire it again; a hire Setup can restart, to restart it
// there (its "Restart to apply" tag, imageRestartTags); one it can't, why not, in restartRefusal's own words.
func (d *Deck) staleWords(t imageTarget) string {
	if t.hire == nil {
		return photoPlainAgain
	}
	if t.hire.Role == gmRole {
		return photoGMHireAgain
	}
	d.mu.Lock()
	roles, saved, off := slices.Clone(d.config.Roles), slices.Clone(d.config.ClaudeProfiles), d.config.SandboxOff
	d.mu.Unlock()
	if _, _, why := restartRefusal(*t.hire, roles, saved, off, imageRestartWords); why != "" {
		return why
	}
	return photoRestartInSetup
}

// otherAccountWords refuses a session on a Claude folder other than ~/.claude, named as Setup lists it, never by path.
func (d *Deck) otherAccountWords(config string) string {
	d.mu.Lock()
	saved := slices.Clone(d.config.ClaudeProfiles)
	d.mu.Unlock()
	which := "another Claude folder"
	if i := slices.IndexFunc(saved, func(p claudeProfile) bool { return p.Dir != "" && filepath.Clean(p.Dir) == filepath.Clean(config) }); i >= 0 {
		which = "the account " + saved[i].Name
	}
	return "Images go to Claude Code on your main account for now, and this session uses " + which + "."
}

// onMainAccount is whether config, a CLAUDE_CONFIG_DIR, is ~/.claude: "" or that folder, compared cleaned and resolved
// (RT126IMGDR4 O5), so a trailing slash or a link to it counts, and a link elsewhere doesn't.
func onMainAccount(config string) bool {
	main := filepath.Join(homeDir, ".claude")
	if config == "" || filepath.Clean(config) == main {
		return true
	}
	a, errA := filepath.EvalSymlinks(config)
	b, errB := filepath.EvalSymlinks(main)
	return errA == nil && errB == nil && a == b
}

// versionAtLeast is whether version, as Anthropic's installer names it, is floor or later; an unknown one never is.
func versionAtLeast(version, floor string) bool {
	if !claudeVersionWord.MatchString(version) {
		return false
	}
	have, want := strings.Split(version, "."), strings.Split(floor, ".")
	for i := range want {
		a, _ := strconv.Atoi(have[i])
		b, _ := strconv.Atoi(want[i])
		if a != b {
			return a > b
		}
	}
	return true
}

// runTempHeld is whether session id's own temp folder is there as the core made it: run-temp and its folder, each a
// folder of the owner's, never a link, its own 0700, reached from the support folder one name at a time.
func runTempHeld(support, id string) bool {
	if !oneName(id) {
		return false
	}
	top, err := openHireFolder(support, []string{runTempFolder})
	if err != nil {
		return false
	}
	defer top.Close()
	if here, err := top.Stat("."); err != nil || ownedByAnother(here) {
		return false
	}
	own, err := hireFolderStep(top, id)
	if err != nil {
		return false
	}
	defer own.Close()
	here, err := own.Stat(".")
	return err == nil && !ownedByAnother(here) && here.Mode().Perm() == 0o700
}

// MARK: The settings scan

// settingsFile is a file whose env Claude Code applies, and how it is named in words (never by its path): inSupport,
// read through the support folder by openHireFile's rules (a desk's own Claude folder); folder, a folder of *.json.
type settingsFile struct {
	path, kind        string
	inSupport, folder bool
}

const (
	kindUser    = "your user settings"
	kindOwn     = "this desk's own settings"
	kindProject = "this project's settings"
	kindManaged = "your Mac's managed settings"
	kindRemote  = "your organization's managed settings"
)

// envSettingsMost is the most of a settings file read: ~/.claude.json holds every project's history and can be large.
const envSettingsMost = 32 << 20

// settingsFiles are every file whose env the target's Claude Code applies (§3.4 item 1, RT126IMGDR4 N2), for every
// target: the Mac's managed settings, its Claude folder's settings.json, remote-settings.json and .claude.json, and
// its project's and local settings in the folder it works in and each parent up to the home folder (to the top,
// outside it). No desk in its sandbox can write a .claude/settings*.json anywhere, so one by a hire is yours or your
// repo's, and Claude Code applies it to the hire as to you (RT126IMG2C N1).
func (t imageTarget) settingsFiles() []settingsFile {
	managed := filepath.Join(claudeManagedFolder, "managed-settings.json")
	files := []settingsFile{{path: managed, kind: kindManaged},
		{path: filepath.Join(claudeManagedFolder, "managed-settings.d"), kind: kindManaged, folder: true}}
	claude, inSupport := t.claudeFolder(), t.hire != nil
	global, globalKind := claudeJSON(t.config), kindUser
	if inSupport {
		global, globalKind = filepath.Join(claude, ".claude.json"), kindOwn
	}
	files = append(files, settingsFile{path: filepath.Join(claude, "settings.json"), kind: kindUser, inSupport: inSupport},
		settingsFile{path: global, kind: globalKind, inSupport: inSupport},
		settingsFile{path: filepath.Join(claude, "remote-settings.json"), kind: kindRemote, inSupport: inSupport})
	folder := t.folder
	if t.hire != nil {
		// An engine hire works where its row says, checked (checkedStart): "", which can't be read, once that moved; and
		// below its tree, only in the very folder its start kept (startFolderHeld, FXSTARTBELOW): another there can't be read.
		if folder, _ = t.hire.checkedStart(); !startFolderHeld(*t.hire, folder) {
			folder = ""
		}
	}
	if !filepath.IsAbs(folder) || filepath.Clean(folder) != folder {
		// A folder that can't be read: its settings can't either.
		return append(files, settingsFile{path: "", kind: kindProject})
	}
	for {
		for _, name := range []string{"settings.json", "settings.local.json"} {
			files = append(files, settingsFile{path: filepath.Join(folder, ".claude", name), kind: kindProject})
		}
		parent := filepath.Dir(folder)
		if folder == homeDir || parent == folder {
			return files
		}
		folder = parent
	}
}

// scanSettings is the words that refuse a target for files: the first that moves Claude Code's temp folder, or that
// can't be read (fail closed); "" when none does. A missing file moves nothing.
func scanSettings(files []settingsFile) string {
	for _, f := range files {
		moves, err := settingsMovesTemp(f)
		switch {
		case errors.Is(err, errSettingsTooBig):
			return capitalised(f.kind) + " are over 32 MB, more than Smolcorp reads, so it can't tell where Claude Code " +
				"keeps images."
		case err != nil:
			logSettingsOnce(f.kind + " couldn't be read for images: " + err.Error())
			return "Smolcorp can't read " + f.kind + ", so it can't tell where Claude Code keeps images."
		case moves:
			return capitalised(f.kind) + " move Claude Code's temporary folder, so Smolcorp can't " +
				"keep images sent to this session to itself."
		}
	}
	return ""
}

// settingsLogged are the lines logged for settings files that couldn't be read: each is logged once, not at every
// round of the phone's entries (photoentry.go). Past 256, they start over.
var settingsLogged = struct {
	sync.Mutex
	lines map[string]bool
}{lines: map[string]bool{}}

// logSettingsOnce logs line, unless it was logged already.
func logSettingsOnce(line string) {
	settingsLogged.Lock()
	defer settingsLogged.Unlock()
	if settingsLogged.lines[line] {
		return
	}
	if len(settingsLogged.lines) >= 256 {
		settingsLogged.lines = map[string]bool{}
	}
	settingsLogged.lines[line] = true
	log.Print("photo: " + line)
}

// errSettingsTooBig is a settings file over envSettingsMost: read as one that can't be read, with its own words.
var errSettingsTooBig = errors.New("over 32 MB")

// capitalised is kind, a kind of settings file, at the start of a sentence.
func capitalised(kind string) string { return strings.ToUpper(kind[:1]) + kind[1:] }

// settingsSeen is each settings file's answer, by its path and identity (fileStamp's: device, inode, size, change and
// modification time), so a file is read again only once it changed, and a change is seen without a restart.
var settingsSeen = struct {
	sync.Mutex
	of map[string]settingsLook
}{of: map[string]settingsLook{}}

type settingsLook struct {
	stamp string
	moves bool
}

// settingsMovesTemp is whether f's env names CLAUDE_CODE_TMPDIR; for a folder, any *.json file in it.
func settingsMovesTemp(f settingsFile) (bool, error) {
	if f.path == "" {
		return false, errHireFile
	}
	if f.folder {
		entries, err := os.ReadDir(f.path)
		if missing(err) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		for _, entry := range entries {
			if strings.HasSuffix(entry.Name(), ".json") {
				if moves, err := settingsMovesTemp(settingsFile{path: filepath.Join(f.path, entry.Name()), kind: f.kind}); moves || err != nil {
					return moves, err
				}
			}
		}
		return false, nil
	}
	var file *os.File
	var info fs.FileInfo
	var err error
	if f.inSupport {
		file, info, err = openHireFile(supportDir, f.path)
	} else if file, err = os.OpenFile(f.path, os.O_RDONLY|syscall.O_NONBLOCK, 0); err == nil {
		// As openWatched, a pipe is opened without waiting, then refused; a link is followed, as Claude Code does.
		if info, err = file.Stat(); err == nil && !info.Mode().IsRegular() {
			err = errHireFile
		}
	}
	if missing(err) {
		return false, nil
	}
	if err != nil {
		if file != nil {
			file.Close()
		}
		return false, err
	}
	defer file.Close()
	stamp := info.ModTime().String() + "|" + stampIdentity(info)
	settingsSeen.Lock()
	seen, found := settingsSeen.of[f.path]
	settingsSeen.Unlock()
	if found && seen.stamp == stamp {
		return seen.moves, nil
	}
	if info.Size() > envSettingsMost {
		return false, errSettingsTooBig
	}
	data, err := io.ReadAll(io.LimitReader(file, envSettingsMost+1))
	if err != nil {
		return false, err
	}
	if len(data) > envSettingsMost {
		return false, errSettingsTooBig
	}
	moves, ok := envMovesTemp(data)
	if !ok {
		return false, errors.New("not a settings file Claude Code reads")
	}
	settingsSeen.Lock()
	if len(settingsSeen.of) >= 256 {
		settingsSeen.of = map[string]settingsLook{}
	}
	settingsSeen.of[f.path] = settingsLook{stamp, moves}
	settingsSeen.Unlock()
	return moves, nil
}

// missing is whether err says a file or a folder on its way isn't there.
func missing(err error) bool {
	return errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR)
}

// envMovesTemp is whether data, a settings file, sets CLAUDE_CODE_TMPDIR in its env, decoded once as Claude Code
// takes it, escapes read: a key naming env or the variable in another case counts too (neither holds an s or a k, so
// nothing else folds to them). ok false: not a JSON object, or an env that isn't one.
func envMovesTemp(data []byte) (moves, ok bool) {
	var top map[string]json.RawMessage
	if json.Unmarshal(data, &top) != nil || top == nil {
		return false, false
	}
	for key, value := range top {
		if !strings.EqualFold(key, "env") || bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
			continue
		}
		var env map[string]json.RawMessage
		if json.Unmarshal(value, &env) != nil {
			return false, false
		}
		for name := range env {
			if strings.EqualFold(name, deskTempEnvironment) {
				return true, true
			}
		}
	}
	return false, true
}

// MARK: The look after an attach

// lookMost is how many names a level of a temp folder, or image-cache, is looked through.
const lookMost = 256

// attachLook is what a send noted before its images were pasted, for the look once they attached (§3.4 item 5):
// the target's own temp folder, when, and for a target on ~/.claude its image-cache's names then.
type attachLook struct {
	session string
	temp    string
	since   time.Time
	cache   string
	before  map[string]bool
}

// lookBefore is the target's attachLook, noted now, before its images are pasted.
func (t imageTarget) lookBefore(session string) attachLook {
	look := attachLook{session: session, temp: t.tempFolder(), since: time.Now()}
	if t.hire == nil {
		look.cache = filepath.Join(t.claudeFolder(), "image-cache")
		look.before, _ = folderNames(look.cache)
	}
	return look
}

// again is the look noted anew, now, just before its images are pasted: a send held by the paste hold, or behind
// another send, compares with what was there then, not when it was staged (RT126IMG3A O7).
func (look attachLook) again() attachLook {
	look.since = time.Now()
	if look.cache != "" {
		look.before, _ = folderNames(look.cache)
	}
	return look
}

// lookAfterAttach is the look once a send's images attached (IMG3b, IMG3c): its Claude Code must have kept a new
// image in the target's own temp folder, and, on ~/.claude, added nothing to image-cache. Otherwise the desk gets the
// elsewhere mark, in memory until its session ends, and no more images go to it. A listing that can't be read is
// logged and marks nothing. A backstop, not the guard: it catches what the settings scan can't see, such as managed
// settings an admin's profile gives, and a later Claude Code that keeps its copies elsewhere.
func (d *Deck) lookAfterAttach(look attachLook) {
	if look.temp == "" {
		return
	}
	moved := false
	if kept, err := imageKeptIn(look.temp, look.since); err != nil {
		log.Printf("photo: session %s's own temp folder couldn't be looked at after an image: %v", look.session, err)
	} else {
		moved = !kept
	}
	if look.cache != "" {
		after, err := folderNames(look.cache)
		if err != nil {
			log.Printf("photo: image-cache couldn't be looked at after an image to session %s: %v", look.session, err)
		}
		for name := range after {
			moved = moved || !look.before[name]
		}
	}
	if !moved {
		return
	}
	log.Printf("photo: Claude Code didn't keep session %s's image in its own folder: no more images go to it", look.session)
	d.mu.Lock()
	if d.photoElsewhere == nil {
		d.photoElsewhere = map[string]bool{}
	}
	d.photoElsewhere[look.session] = true
	d.mu.Unlock()
	// The phone's 📷 for it greys at once (photoentry.go).
	d.kickPhotoEntries()
}

// imageKeptIn is whether temp, a target's own temp folder, holds an image Claude Code kept there since since: a file
// in claude-<uid>/<its folder>/<its session>/images/, two levels looked through, lookMost names each, never through a
// link. A folder that isn't there holds none.
func imageKeptIn(temp string, since time.Time) (bool, error) {
	root, err := os.OpenRoot(temp)
	if err != nil {
		return false, err
	}
	defer root.Close()
	top := "claude-" + strconv.Itoa(os.Getuid())
	folders, err := entriesIn(root, top)
	if err != nil {
		return false, err
	}
	for _, folder := range folders {
		if !folder.IsDir() {
			continue
		}
		sessions, err := entriesIn(root, filepath.Join(top, folder.Name()))
		if err != nil {
			return false, err
		}
		for _, session := range sessions {
			if !session.IsDir() {
				continue
			}
			images, err := entriesIn(root, filepath.Join(top, folder.Name(), session.Name(), "images"))
			if err != nil {
				return false, err
			}
			for _, image := range images {
				// A second's slack for a coarse clock.
				if info, err := image.Info(); err == nil && info.Mode().IsRegular() && !info.ModTime().Before(since.Add(-time.Second)) {
					return true, nil
				}
			}
		}
	}
	return false, nil
}

// entriesIn are the first lookMost entries of the folder name in root, none for one that isn't there.
func entriesIn(root *os.Root, name string) ([]fs.DirEntry, error) {
	dir, err := root.Open(name)
	if missing(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	entries, err := dir.ReadDir(lookMost)
	if errors.Is(err, io.EOF) {
		err = nil
	}
	return entries, err
}

// folderNames are the first lookMost names in folder, none for one that isn't there.
func folderNames(folder string) (map[string]bool, error) {
	names := map[string]bool{}
	dir, err := os.Open(folder)
	if missing(err) {
		return names, nil
	}
	if err != nil {
		return names, err
	}
	defer dir.Close()
	list, err := dir.Readdirnames(lookMost)
	for _, name := range list {
		names[name] = true
	}
	if errors.Is(err, io.EOF) {
		err = nil
	}
	return names, err
}
