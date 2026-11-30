package desktop

import (
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"
)

// A temp folder of its own for each Claude Code session started with `smolcorp run` (FXRUNTEMP, DSIMAGEDROP §3.4).
// Without one, Claude Code keeps a session's scratchpad, background output and pasted images in the shared
// /tmp/claude-<uid>, which desks started before FXCLAUDETMP can still read. So on a Mac, before its agent starts, a
// launcher with no hire asks the core for <support>/run-temp/<its id>, sets CLAUDE_CODE_TMPDIR to it over any value
// it inherited, and says temp=own at each connect. The support folder's row denies the whole folder to every desk,
// in every profile ever shipped, so no desk can read what a session keeps there (an unsandboxed one, running as you,
// still can, as it can read your conversations). The folder goes when its launcher's connection ends and doesn't
// come back, and a folder no launcher claims goes after a while (sweepRunTempsAt).
//
// Claude Code makes claude-<uid> in it itself, 0700, and refuses one that is a link or another user's: the folder
// the core makes is a folder, 0700, the owner's, so its checks pass. Should a live session's folder be removed (its
// launcher stalled for longer than runTempGrace), Claude Code makes it again, mkdir -p, in its default mode: still in
// the support folder, so still out of every desk's reach, but no longer 0700, so a check of the folder before an
// image refuses that session until it starts again.

// runTempFolder is the folder at the top of the support folder that holds each session's own (supportFiles).
const runTempFolder = "run-temp"

// runTempPath is where a launcher asks for its session's temp folder.
const runTempPath = "/launcher/temp"

// runTempID is a launcher's id as newID makes it: 32 upper-case hex digits, one name, nothing else.
var runTempID = regexp.MustCompile(`^[0-9A-F]{32}$`)

// runTempMost is how many folders run-temp holds at most: a flood of asks, never connected, is refused past it until
// the sweep takes them away.
var runTempMost = 512

var (
	// runTempGrace is how long a launcher whose connection ended has to come back before its folder goes: it
	// reconnects within seconds while its agent runs (serveDeck).
	runTempGrace = 30 * time.Second
	// runTempUnclaimed is how long a folder no launcher has connected for is kept: one made and never claimed (its
	// agent didn't start), or one from before the core's start whose launcher hasn't come back. A folder younger
	// than this is never swept unless its launcher is seen gone.
	runTempUnclaimed = 10 * time.Minute
	// runTempSweepEvery is how often the core looks for folders to take away.
	runTempSweepEvery = time.Minute
	// runTempsSwept is whether a new deck sweeps run-temp: the app's always does; the tests' decks don't (isolate).
	runTempsSwept = true
	// runTempAsks is whether `smolcorp run` asks for a temp folder: on a Mac, where desks are sandboxed.
	runTempAsks = runtime.GOOS == "darwin"
)

var (
	errRunTempID    = errors.New("not a launcher's id")
	errRunTempTaken = errors.New("that id's folder is there already")
	errRunTempFull  = errors.New("too many sessions' temp folders")
	errRunTempPlace = errors.New("the sessions' temp folders aren't Smolcorp's own folder")
)

// runTempOf is session id's temp folder in support.
func runTempOf(support, id string) string { return filepath.Join(support, runTempFolder, id) }

// makeRunTemp makes session id's own temp folder in support, 0700, and returns its path. run-temp is made if it's
// missing, and must be a folder of the owner's, never a link (one that isn't is left as it is, and nothing is made).
// The id's folder must be new: one there already, a link planted there included, is never followed nor reused.
func makeRunTemp(support, id string) (string, error) {
	if !runTempID.MatchString(id) {
		return "", errRunTempID
	}
	root, err := os.OpenRoot(support)
	if err != nil {
		return "", errRunTempPlace
	}
	defer root.Close()
	if err := root.Mkdir(runTempFolder, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
		return "", errRunTempPlace
	}
	temps, err := hireFolderStep(root, runTempFolder) // a folder, never a link
	if err != nil {
		return "", errRunTempPlace
	}
	defer temps.Close()
	if info, err := temps.Stat("."); err != nil || ownedByAnother(info) {
		return "", errRunTempPlace
	} else if runtime.GOOS != "windows" && info.Mode().Perm() != 0o700 && temps.Chmod(".", 0o700) != nil {
		return "", errRunTempPlace
	}
	if dir, err := temps.Open("."); err != nil {
		return "", errRunTempPlace
	} else {
		names, _ := dir.Readdirnames(runTempMost)
		dir.Close()
		if len(names) >= runTempMost {
			return "", errRunTempFull
		}
	}
	if err := temps.Mkdir(id, 0o700); errors.Is(err, fs.ErrExist) {
		return "", errRunTempTaken
	} else if err != nil {
		return "", errRunTempPlace
	}
	info, err := temps.Lstat(id)
	if err != nil || !info.IsDir() || ownedByAnother(info) {
		return "", errRunTempPlace
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o700 && temps.Chmod(id, 0o700) != nil {
		return "", errRunTempPlace
	}
	return runTempOf(support, id), nil
}

// removeRunTemp takes session id's temp folder away, reached from the support folder one name after another, never
// through a link, and links in it removed as links. A folder in it you can't write in (a read-only tree, such as Go's
// module cache in a scratchpad) is made yours to empty first (RT126RUNTEMP O1). It says why one couldn't be removed.
func removeRunTemp(support, id string) error {
	if !runTempID.MatchString(id) {
		return nil
	}
	temps, err := openHireFolder(support, []string{runTempFolder})
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			log.Printf("run: the sessions' temp folders couldn't be opened (%v)", err)
		}
		return nil
	}
	defer temps.Close()
	if err := temps.RemoveAll(id); err == nil || runtime.GOOS == "windows" {
		return err
	}
	writableBelow(temps, id)
	return temps.RemoveAll(id)
}

// writableBelow gives you read, write and search on folder name in root and every folder below it, each met through
// root by its name, never through a link (Lstat, then a folder's own entries), so RemoveAll can empty them.
func writableBelow(root *os.Root, name string) {
	info, err := root.Lstat(name)
	if err != nil || !info.IsDir() {
		return
	}
	if perm := info.Mode().Perm(); perm&0o700 != 0o700 {
		_ = root.Chmod(name, perm|0o700)
	}
	dir, err := root.Open(name)
	if err != nil {
		return
	}
	entries, _ := dir.ReadDir(-1)
	dir.Close()
	for _, entry := range entries {
		if entry.IsDir() {
			writableBelow(root, filepath.Join(name, entry.Name()))
		}
	}
}

// runTempSkipped is whether folder is the sessions' temp folders in a support folder, <support>/run-temp, which the
// start's link check passes over whole, as it passes over each desk's own temp folder (deskTempSkipped; RT126CLAUDETMP
// B1, RT126IMGDR4 O1): a session's scratchpad there can hold whole trees, and a walk through it would refuse every
// desk's start. It is a place in the support folder's row, not a row of its own, so it is passed over by its path,
// as the desks' own temp folders are. What the walk no longer looks at is written only by your own sessions, outside
// any sandbox: no desk can read or write there (the support folder's row, in every profile ever shipped), so none can
// link into it; and a second name there of the setup key or a desk's file is one a process outside any sandbox made,
// whose other name the walk still meets, refusing the start, or counts as a name it didn't meet (X12LINK1). Nor does
// it meet a second name, in a place a desk reads, of a file in run-temp (a session's background output, an image's
// copy): only a process outside any sandbox could make one, as it could read run-temp itself, and before FXRUNTEMP
// those files were in the shared temp folder, which nothing walked (RT126RUNTEMP O3).
func runTempSkipped(supports []string, folder string) bool {
	return filepath.Base(folder) == runTempFolder &&
		slices.ContainsFunc(supports, func(s string) bool { return s != "" && filepath.Clean(folder) == filepath.Join(s, runTempFolder) })
}

// runTempBook is what the core knows of the sessions' temp folders, for taking them away: when it made each, and
// when each one's launcher's connection ended. In memory: after a start, a folder it doesn't know is judged by its age.
type runTempBook struct {
	mu      sync.Mutex
	started time.Time // the core's start
	made    map[string]time.Time
	ended   map[string]time.Time
	// stuck are the folders a sweep couldn't remove: tried again at each sweep, said once.
	stuck map[string]bool
}

func (b *runTempBook) noteMade(id string, at time.Time) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.made == nil {
		b.made = map[string]time.Time{}
	}
	b.made[id] = at
}

// noteConnected is a launcher that said temp=own connecting: its folder is claimed again.
func (b *runTempBook) noteConnected(id string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	delete(b.ended, id)
	if b.made == nil {
		b.made = map[string]time.Time{}
	}
	b.made[id] = time.Time{} // claimed: its age no longer counts
}

// noteEnded is id's launcher's connection ending; it says whether the book knows id.
func (b *runTempBook) noteEnded(id string, at time.Time) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if _, known := b.made[id]; !known {
		return false
	}
	if b.ended == nil {
		b.ended = map[string]time.Time{}
	}
	b.ended[id] = at
	return true
}

// due is whether id's folder, last changed at changed, goes now, its launcher not connected: it ended over
// runTempGrace ago; or no launcher claimed it, and it is at least runTempUnclaimed old, as is the core's start for a
// folder made before it (a launcher still running reconnects well within that).
func (b *runTempBook) due(id string, changed, now time.Time) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if end, ok := b.ended[id]; ok {
		return now.Sub(end) >= runTempGrace
	}
	made, known := b.made[id]
	switch {
	case known && made.IsZero():
		return false // claimed, and its launcher hasn't been seen to end
	case known:
		return now.Sub(made) >= runTempUnclaimed
	}
	return now.Sub(b.started) >= runTempUnclaimed && now.Sub(changed) >= runTempUnclaimed
}

func (b *runTempBook) forget(id string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	delete(b.made, id)
	delete(b.ended, id)
	delete(b.stuck, id)
}

// noteStuck is id's folder not removed by a sweep; it says whether that's the first time.
func (b *runTempBook) noteStuck(id string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.stuck[id] {
		return false
	}
	if b.stuck == nil {
		b.stuck = map[string]bool{}
	}
	b.stuck[id] = true
	return true
}

// sweepRunTempsAt takes away, at now, every session's temp folder in the support folder whose launcher isn't
// connected and that is due (runTempBook.due). Names that aren't a launcher's id are left alone.
func (d *Deck) sweepRunTempsAt(now time.Time) {
	temps, err := openHireFolder(supportDir, []string{runTempFolder})
	if err != nil {
		return
	}
	dir, err := temps.Open(".")
	if err != nil {
		temps.Close()
		return
	}
	entries, _ := dir.ReadDir(-1)
	dir.Close()
	temps.Close()
	for _, entry := range entries {
		id := entry.Name()
		if !runTempID.MatchString(id) {
			continue
		}
		d.mu.Lock()
		_, live := d.launchers[id]
		d.mu.Unlock()
		if live {
			continue
		}
		var changed time.Time
		if info, err := entry.Info(); err == nil {
			changed = info.ModTime()
		}
		if !d.runTemps.due(id, changed, now) {
			continue
		}
		// One that stays is kept in the book as it was, so the next sweep tries again; it is said only once.
		if err := removeRunTemp(supportDir, id); err == nil {
			d.runTemps.forget(id)
		} else if d.runTemps.noteStuck(id) {
			log.Printf("run: session %s's temp folder wasn't taken away (Smolcorp tries again each minute): %v", id, err)
		}
	}
}

// runTempRoute answers POST /launcher/temp?id=<launcher id> (the router has checked this computer and the hook key):
// the session's own temp folder, made new, as {"folder": path}. The query is read once and must hold id alone, once.
func (d *Deck) runTempRoute(w http.ResponseWriter, query url.Values) {
	if len(query) != 1 || len(query["id"]) != 1 {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	id := query["id"][0]
	folder, err := makeRunTemp(supportDir, id)
	switch {
	case errors.Is(err, errRunTempID):
		w.WriteHeader(http.StatusBadRequest)
		return
	case errors.Is(err, errRunTempTaken):
		w.WriteHeader(http.StatusConflict)
		return
	case errors.Is(err, errRunTempFull):
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	case err != nil:
		log.Printf("run: no temp folder for session %s: %v", id, err)
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	d.runTemps.noteMade(id, time.Now())
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]string{"folder": folder})
}

// launcherWords are what a launcher says of its session at each connect (DSIMAGEDROP §5.4.6), on its tab, for the
// office to read; none is taken from anything but the connection's own query, read once. A word given twice, or
// beside a spelling of its name in another case (`Temp`, `temſ`), counts as not said, but flagsettings, which
// counts as said in any spelling.
type launcherWords struct {
	// tempOwn: a session with no hire whose Claude Code keeps its temp files in run-temp/<its id> (FXRUNTEMP).
	tempOwn bool
	// claudeVersion is its Claude Code's version, from the name of the program it resolved and checked, "" unknown.
	claudeVersion string
	// claudeConfig is the CLAUDE_CONFIG_DIR it started Claude Code with, "" for ~/.claude, as it said it, when
	// configSaid.
	claudeConfig string
	configSaid   bool
	// flagSettings: Claude Code was started with --settings.
	flagSettings bool
	// takesImages: its launcher takes images (takes=images, IMG3c), pasting them on its own screen.
	takesImages bool
}

// claudeVersionWord is a version as Anthropic's installer names its files.
var claudeVersionWord = regexp.MustCompile(`^[0-9]{1,4}\.[0-9]{1,4}\.[0-9]{1,6}$`)

// launcherWordsOf reads a launcher's words from its connection's query. hired: it connected with a hire's token, so
// it is no session of yours and has no temp folder of its own to say.
func launcherWordsOf(query url.Values, hired bool) launcherWords {
	var words launcherWords
	temp, _ := oneQueryWord(query, "temp")
	words.tempOwn = !hired && temp == "own"
	if cc, _ := oneQueryWord(query, "cc"); claudeVersionWord.MatchString(cc) {
		words.claudeVersion = cc
	}
	words.claudeConfig, words.configSaid = oneQueryWord(query, "config")
	takes, _ := oneQueryWord(query, "takes")
	words.takesImages = takes == "images"
	for key := range query {
		if strings.EqualFold(key, "flagsettings") {
			words.flagSettings = true
		}
	}
	return words
}

// oneQueryWord is query's value for name, when it is given once, by that name exactly, and no other key folds to
// it.
func oneQueryWord(query url.Values, name string) (string, bool) {
	value, found := "", false
	for key, values := range query {
		if !strings.EqualFold(key, name) {
			continue
		}
		if key != name || len(values) != 1 {
			return "", false
		}
		value, found = values[0], true
	}
	return value, found
}

// noteLauncherWords keeps what the launcher of tab, id, said at this connect, and has its temp folder claimed.
func (d *Deck) noteLauncherWords(id string, tab *launcherTab, query url.Values) {
	words := launcherWordsOf(query, query.Get("hire") != "")
	d.mu.Lock()
	tab.said = words
	d.mu.Unlock()
	// What it said may change whether it takes images: the phone's 📷 follows (photoentry.go).
	d.kickPhotoEntries()
	if words.tempOwn {
		d.runTemps.noteConnected(id)
	}
}

// MARK: The launcher's side

// runSession is what the launcher of a session with no hire does for its Claude Code (FXRUNTEMP): on a Mac, it asks
// the app at base for the session's own temp folder, before the agent starts, and sets CLAUDE_CODE_TMPDIR to it over
// any value env holds, yours included; one it can't have leaves env as it was and says no temp=own. It gives the
// agent's environment and the words its connections say. A plain hire's launcher says its Claude Code's version and
// takes=images alone; an engine hire's, nothing.
func (run *launcherRun) runSession(env []string, id, program string, args []string, base, hookKey string) ([]string, url.Values) {
	words := url.Values{}
	if run.hireID != "" {
		return env, words
	}
	if version := claudeVersionOfProgram(program); version != "" {
		words.Set("cc", version)
	}
	// It pastes images on its own screen (IMG3c): a plain hire's and a session's, never an engine hire's.
	words.Set("takes", "images")
	if run.hire != "" {
		return env, words
	}
	if runTempAsks {
		if folder, err := askRunTemp(officeClient(Port, hireStartClient()), base, hookKey, id); err == nil {
			env = startEnvironment(env, hireStartEnv{Set: map[string]string{deskTempEnvironment: folder}}, runtime.GOOS == "windows")
			words.Set("temp", "own")
		}
	}
	config := ""
	for _, entry := range env {
		if name, value, _ := strings.Cut(entry, "="); name == "CLAUDE_CONFIG_DIR" {
			config = value // the last one, as the agent's process takes it
		}
	}
	words.Set("config", config)
	if slices.ContainsFunc(args, func(arg string) bool { return arg == "--settings" || strings.HasPrefix(arg, "--settings=") }) {
		words.Set("flagsettings", "1")
	}
	return env, words
}

// askRunTemp asks the app at base for session id's own temp folder, and gives it once it has looked at it: a folder
// named for id in a run-temp folder, never a link, 0700 and the owner's. Nothing is asked without the hook key.
func askRunTemp(client *http.Client, base, hookKey, id string) (string, error) {
	if strings.TrimSpace(hookKey) == "" {
		return "", errors.New("Smolcorp isn't running, or its key can't be read")
	}
	request, err := http.NewRequest(http.MethodPost, base+runTempPath+"?"+url.Values{"id": {id}}.Encode(), nil)
	if err != nil {
		return "", err
	}
	request.Header.Set(hookKeyHeader, strings.TrimSpace(hookKey))
	response, err := client.Do(request)
	if err != nil {
		return "", err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return "", errors.New(response.Status)
	}
	var answer struct{ Folder string }
	if json.NewDecoder(io.LimitReader(response.Body, 1<<12)).Decode(&answer) != nil {
		return "", errors.New("Smolcorp's answer couldn't be read")
	}
	folder := answer.Folder
	if !filepath.IsAbs(folder) || filepath.Clean(folder) != folder || filepath.Base(folder) != id || filepath.Base(filepath.Dir(folder)) != runTempFolder {
		return "", errors.New("Smolcorp named another folder")
	}
	info, err := os.Lstat(folder)
	if err != nil || !info.IsDir() || ownedByAnother(info) || runtime.GOOS != "windows" && info.Mode().Perm() != 0o700 {
		return "", errors.New("the folder isn't the session's own")
	}
	return folder, nil
}

// claudeVersionOfProgram is the version of the Claude Code program found (resolved as checkAgentProgram resolves it),
// when Anthropic's installer put it there, in claude/versions/<version>; "" for any other install, npm's included.
func claudeVersionOfProgram(program string) string {
	resolved, err := filepath.EvalSymlinks(program)
	if err != nil {
		return ""
	}
	version, versions := filepath.Base(resolved), filepath.Dir(resolved)
	if !claudeVersionWord.MatchString(version) || filepath.Base(versions) != "versions" || filepath.Base(filepath.Dir(versions)) != "claude" {
		return ""
	}
	return version
}
