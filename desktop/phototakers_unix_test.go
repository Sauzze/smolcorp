//go:build !windows

package desktop

import (
	"bytes"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// Who takes images (IMG2c, the image drop's design §6, §3.4 and §8.17, §8.19): stand-in desks, settings files and
// Claude folders in the test's own folders, no agent or terminal.

// takerCard is the card's `photo` for s1, its typing fine.
func takerCard(d *Deck) deskPhoto { return d.photoTaking("s1", deskTyping{OK: true}, Claude) }

// onTab changes stageDeck's launcher L1 under the deck's lock.
func onTab(d *Deck, change func(*launcherTab)) {
	d.mu.Lock()
	change(d.launchers["L1"])
	d.mu.Unlock()
}

// writeJSONFile writes text at path, its folders made.
func writeJSONFile(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

// refusedOnStaging is whether staging for s1 is refused with why, nothing typed and nothing kept.
func refusedOnStaging(t *testing.T, d *Deck, f *fakeLauncher, why string) {
	t.Helper()
	if status, says := sendTestPhoto(d, textFromWindow, "image/png", bytes.NewReader(testPNG(t))); status != http.StatusConflict || says != why {
		t.Errorf("staging: %d %q, want 409 %q", status, says, why)
	}
	if got := offBy(f); len(got) != 0 || len(photosOf(t, d, "s1")) != 0 {
		t.Errorf("typed %q, kept %v", got, photosOf(t, d, "s1"))
	}
}

// §8.17: a desk in its sandbox takes images by its own profile's line alone: none, an old profile's header, a
// malformed first line, or IMG1's generation 1 (its start folder not held, FXSTARTBELOW) is refused, with its class's
// words; generation 2 takes them. Ten fired hires' old profiles change nothing (RT126IMGDR3 B1's case).
func TestADeskInItsSandboxTakesImagesByItsOwnProfileLine(t *testing.T) {
	// A Mac's whole: its desks start in their sandbox too, so Setup's restart is weighed, and its words said. Off a Mac
	// they are never asked: images are refused first (FXCIPORT).
	playSandboxedHere(t, true)
	d, f := stageDeck(t)
	sandboxedHireDesk(t, d, "hire01", true)
	for i := range 10 {
		deskProfileAt(t, "fired"+strconv.Itoa(i), oldProfile)
	}
	if photo := takerCard(d); photo != (deskPhoto{OK: true, Note: photoNoteOwn}) {
		t.Errorf("generation 2: %+v", photo)
	}
	// The hire isn't on a tmux of Smolcorp's own here, so Setup can't restart it: the card says why, in its words, with
	// the tags' one ending, as it's in its sandbox (RTRMBFINALR3 O3).
	notOwnTmux := "ada wasn't started in a tmux of Smolcorp's own, so it can't be restarted here. " + taggedFireAndHire
	for what, head := range map[string]string{"no profile": "", "an old profile": oldProfile, "FXCLAUDETMP alone": oldProfile,
		"malformed": "; smolcorp-profile one\n", "generation 0": "; smolcorp-profile 0\n",
		"generation 1, its start folder not held (FXSTARTBELOW)": "; smolcorp-profile 1\n"} {
		deskProfileAt(t, "hire01", head)
		if photo := takerCard(d); photo != (deskPhoto{Why: notOwnTmux}) {
			t.Errorf("%s: %+v", what, photo)
		}
	}
	refusedOnStaging(t, d, f, notOwnTmux)
	// The hired GM: fire it and hire it again, never "Restart".
	stagingRegistry(t, Hire{ID: "hire01", Name: "Boss", Role: gmRole, Folder: keptPath("/work/api"), State: "working", Sandboxed: true})
	if photo := takerCard(d); photo != (deskPhoto{Why: photoGMHireAgain}) || strings.Contains(photo.Why, "Restart") {
		t.Errorf("the hired GM: %+v", photo)
	}
	// A plain hire: close its window and hire it again.
	onTab(d, func(tab *launcherTab) {
		tab.hireID, tab.ownDesk, tab.said = "", "plain-0123456789ab", launcherWords{takesImages: true, claudeVersion: imageFloor}
	})
	deskProfileAt(t, "plain-0123456789ab", oldProfile)
	if photo := takerCard(d); photo != (deskPhoto{Why: photoPlainAgain}) {
		t.Errorf("a plain hire: %+v", photo)
	}
	deskProfileAt(t, "plain-0123456789ab", "; smolcorp-profile 2\n")
	if photo := takerCard(d); photo != (deskPhoto{OK: true, Note: photoNotePlain}) {
		t.Errorf("a plain hire at generation 2: %+v", photo)
	}
	// Not in its sandbox: refused, and never told an inbox path.
	stagingRegistry(t, Hire{ID: "hire01", Name: "ada", Folder: keptPath("/work/api"), State: "working", Sandboxed: false})
	onTab(d, func(tab *launcherTab) { tab.hireID, tab.ownDesk = "hire01", "" })
	deskProfileAt(t, "hire01", "; smolcorp-profile 2\n")
	if photo := takerCard(d); photo != (deskPhoto{Why: photoNotSandboxed}) {
		t.Errorf("not in its sandbox: %+v", photo)
	}
	onTab(d, func(tab *launcherTab) { tab.hireID, tab.ownDesk, tab.sandboxOff = "", "plain-0123456789ab", true })
	if photo := takerCard(d); photo != (deskPhoto{Why: photoNotSandboxed}) {
		t.Errorf("a plain hire with its sandbox off: %+v", photo)
	}
	// A plain hire's window back with its token spent (RT126IMG2A O4): Smolcorp's words for a desk it started.
	onTab(d, func(tab *launcherTab) { tab.ownDesk, tab.sandboxOff = "", false })
	if photo := takerCard(d); photo != (deskPhoto{Why: photoPlainAgain}) {
		t.Errorf("a plain hire, its token spent: %+v", photo)
	}
}

// §8.17: a session started with `smolcorp run` takes images only with its own temp folder, as the core made it, and
// with none of the words that say Smolcorp can't tell where its Claude Code keeps them; a launcher takes them only
// once it says so (takes=images).
func TestASmolcorpRunSessionTakesImagesOnlyWithItsOwnTempFolder(t *testing.T) {
	d, f := stageDeck(t)
	if photo := takerCard(d); photo != (deskPhoto{OK: true, Note: photoNoteRun}) {
		t.Fatalf("temp=own with its folder: %+v", photo)
	}
	folder := runTempOf(supportDir, "L1")
	again := func(what string, want string) {
		t.Helper()
		if photo := takerCard(d); photo.OK || photo.Why != want {
			t.Errorf("%s: %+v, want %q", what, photo, want)
		}
	}
	// The folder gone, a link, a file, or not 0700.
	must0(t, os.Remove(folder))
	again("no folder", photoNoRunTemp)
	elsewhere := t.TempDir()
	must0(t, os.Symlink(elsewhere, folder))
	again("a link", photoNoRunTemp)
	must0(t, os.Remove(folder))
	writeJSONFile(t, folder, "x")
	again("a file", photoNoRunTemp)
	must0(t, os.Remove(folder))
	must0(t, os.Mkdir(folder, 0o700))
	must0(t, os.Chmod(folder, 0o755))
	again("made again in Claude Code's own mode", photoNoRunTemp)
	refusedOnStaging(t, d, f, photoNoRunTemp)
	must0(t, os.Chmod(folder, 0o700))
	again2 := takerCard(d)
	if !again2.OK {
		t.Fatalf("its folder back: %+v", again2)
	}
	words := func(change func(*launcherWords)) {
		onTab(d, func(tab *launcherTab) {
			tab.said = launcherWords{tempOwn: true, takesImages: true, claudeVersion: imageFloor, configSaid: true}
			change(&tab.said)
		})
	}
	words(func(w *launcherWords) { w.tempOwn = false })
	again("no temp=own", photoNoRunTemp)
	words(func(w *launcherWords) { w.flagSettings = true })
	again("--settings", photoFlagSettings)
	words(func(w *launcherWords) { w.configSaid = false })
	again("no config said", photoStartAgain)
	words(func(w *launcherWords) { w.takesImages = false })
	again("no takes=images", photoStartAgain)
	words(func(*launcherWords) {})
	if photo := takerCard(d); !photo.OK {
		t.Errorf("all said: %+v", photo)
	}
}

// §3.4 item 1, §8.17 and RT126IMGDR4 N2: every file whose env Claude Code applies is scanned, for every target: one
// that names CLAUDE_CODE_TMPDIR, in any case or escape, refuses images, as does one that can't be read; none, fine. A
// file's change is seen without a restart. The words name the kind of file, never its path.
func TestTheSettingsScanRefusesEverySourceThatMovesTheTempFolder(t *testing.T) {
	d, f := stageDeck(t)
	project := filepath.Join(homeDir, "work", "api")
	onTab(d, func(tab *launcherTab) { tab.folder = project })
	moves := func(kind string) string {
		return strings.ToUpper(kind[:1]) + kind[1:] + " move Claude Code's temporary folder, so Smolcorp can't keep images sent to this session to itself."
	}
	sources := []struct{ what, path, kind string }{
		{"user settings", filepath.Join(homeDir, ".claude", "settings.json"), kindUser},
		{"~/.claude.json", filepath.Join(homeDir, ".claude.json"), kindUser},
		{"remote managed settings", filepath.Join(homeDir, ".claude", "remote-settings.json"), kindRemote},
		{"managed settings", filepath.Join(claudeManagedFolder, "managed-settings.json"), kindManaged},
		{"managed-settings.d", filepath.Join(claudeManagedFolder, "managed-settings.d", "10-org.json"), kindManaged},
		{"project, in its folder", filepath.Join(project, ".claude", "settings.json"), kindProject},
		{"local, in its folder", filepath.Join(project, ".claude", "settings.local.json"), kindProject},
		{"project, in a parent", filepath.Join(homeDir, "work", ".claude", "settings.json"), kindProject},
	}
	// The variable's T as a JSON escape, built here so no tool that writes this file can read the escape first
	// (RT126SETUPHIRECASE, RT126IMG2C O6).
	escaped := `{"env":{"CLAUDE_CODE_` + fmt.Sprintf("%cu%04x", 0x5c, 'T') + `MPDIR":"/tmp/x"}}`
	if !strings.Contains(escaped, string(rune(0x5c))+"u0054MPDIR") || strings.Contains(escaped, "TMPDIR") {
		t.Fatalf("the escaped key isn't escaped: %s", escaped)
	}
	for _, source := range sources {
		for _, text := range []string{`{"env":{"CLAUDE_CODE_TMPDIR":"/tmp/x"}}`, `{"env":{"claude_code_tmpdir":""}}`,
			`{"ENV":{"Claude_Code_TmpDir":"/tmp/x"}}`, escaped, `{"env":{"TMPDIR":"/a"},"env":{"CLAUDE_CODE_TMPDIR":"/b"}}`} {
			writeJSONFile(t, source.path, text)
			if photo := takerCard(d); photo.Why != moves(source.kind) || strings.Contains(photo.Why, homeDir) {
				t.Errorf("%s with %s: %+v", source.what, text, photo)
			}
		}
		refusedOnStaging(t, d, f, moves(source.kind))
		writeJSONFile(t, source.path, `{"env":{"CLAUDE_CODE_TMPDIR`)
		if photo := takerCard(d); photo.Why != "Smolcorp can't read "+source.kind+", so it can't tell where Claude Code keeps images." {
			t.Errorf("%s malformed: %+v", source.what, photo)
		}
		// Changed back without a restart: seen at once.
		writeJSONFile(t, source.path, `{"env":{"TMPDIR":"/tmp/elsewhere-and-longer"},"permissions":{}}`)
		if photo := takerCard(d); !photo.OK {
			t.Errorf("%s without the key: %+v", source.what, photo)
		}
		must0(t, os.Remove(source.path))
	}
	// Send asks again (§5.3): an image staged while nothing moved the folder, sent once something does, is refused
	// with the card's words, nothing put where the desk reads, and it stays staged.
	id := stagedIDOf(t, stageThrough(t, d, "", testPNG(t)))
	writeJSONFile(t, sources[0].path, `{"env":{"CLAUDE_CODE_TMPDIR":"/x"}}`)
	if sending, status, why := d.putStaged(officeWindowID, "s1", Claude, []string{id}); status != http.StatusConflict ||
		why != moves(kindUser) || len(sending.paths) != 0 {
		t.Errorf("sent after a settings change: %d %q %+v", status, why, sending)
	}
	stagedPath(t, d, id)
	must0(t, os.Remove(sources[0].path))
	// A file read, then changed: its identity changed, so it's read again.
	user := sources[0].path
	writeJSONFile(t, user, `{"env":{}}`)
	if photo := takerCard(d); !photo.OK {
		t.Fatalf("an empty env: %+v", photo)
	}
	writeJSONFile(t, user, `{"env":{"CLAUDE_CODE_TMPDIR":"/x"}}`)
	if photo := takerCard(d); photo.Why != moves(kindUser) {
		t.Errorf("changed: %+v", photo)
	}
	must0(t, os.Remove(user))

	// A plain hire on ~/.claude reads your user settings too (N2).
	deskProfileAt(t, "plain-0123456789ab", "; smolcorp-profile 2\n")
	onTab(d, func(tab *launcherTab) {
		tab.office, tab.ownDesk, tab.said = true, "plain-0123456789ab", launcherWords{takesImages: true, claudeVersion: imageFloor}
	})
	if photo := takerCard(d); photo != (deskPhoto{OK: true, Note: photoNotePlain}) {
		t.Fatalf("a plain hire: %+v", photo)
	}
	writeJSONFile(t, user, `{"env":{"CLAUDE_CODE_TMPDIR":"/x"}}`)
	if photo := takerCard(d); photo.Why != moves(kindUser) {
		t.Errorf("a plain hire, user settings: %+v", photo)
	}
	must0(t, os.Remove(user))
	// Its project's and local settings, in the folder it works in and in a parent, are read too: no desk in its
	// sandbox can write one, so they're yours or your repo's, and Claude Code applies them to the hire (RT126IMG2C N1).
	projectFiles := []string{filepath.Join(project, ".claude", "settings.json"), filepath.Join(project, ".claude", "settings.local.json"),
		filepath.Join(homeDir, "work", ".claude", "settings.json"), filepath.Join(homeDir, "work", ".claude", "settings.local.json")}
	for _, path := range projectFiles {
		writeJSONFile(t, path, `{"env":{"CLAUDE_CODE_TMPDIR":"/x"}}`)
		if photo := takerCard(d); photo.Why != moves(kindProject) {
			t.Errorf("a plain hire, %s: %+v", path, photo)
		}
		must0(t, os.Remove(path))
	}
	if photo := takerCard(d); !photo.OK {
		t.Fatalf("a plain hire, the files gone: %+v", photo)
	}

	// An engine hire: the managed settings, and its own Claude folder's files (its user settings' copy among them).
	sandboxedHireDesk(t, d, "hire01", true)
	stagingRegistry(t, Hire{ID: "hire01", Name: "ada", Folder: keptPath(project), State: "working", Sandboxed: true})
	if photo := takerCard(d); photo != (deskPhoto{OK: true, Note: photoNoteOwn}) {
		t.Fatalf("an engine hire: %+v", photo)
	}
	// Its project's and local settings, from the folder its row says it works in up, whatever its launcher's folder.
	elsewhere := filepath.Join(homeDir, "elsewhere")
	onTab(d, func(tab *launcherTab) { tab.folder = elsewhere })
	writeJSONFile(t, filepath.Join(elsewhere, ".claude", "settings.json"), `{"env":{"CLAUDE_CODE_TMPDIR":"/x"}}`)
	for _, path := range projectFiles {
		writeJSONFile(t, path, `{"env":{"CLAUDE_CODE_TMPDIR":"/x"}}`)
		if photo := takerCard(d); photo.Why != moves(kindProject) {
			t.Errorf("an engine hire, %s: %+v", path, photo)
		}
		must0(t, os.Remove(path))
	}
	if photo := takerCard(d); !photo.OK {
		t.Fatalf("an engine hire, the files gone: %+v", photo)
	}
	own := filepath.Join(hireFolder(supportDir, "hire01"), deskClaudeName)
	for path, kind := range map[string]string{filepath.Join(claudeManagedFolder, "managed-settings.json"): kindManaged,
		filepath.Join(own, "settings.json"): kindUser, filepath.Join(own, ".claude.json"): kindOwn,
		filepath.Join(own, "remote-settings.json"): kindRemote} {
		writeJSONFile(t, path, `{"env":{"CLAUDE_CODE_TMPDIR":"/x"}}`)
		if photo := takerCard(d); photo.Why != moves(kind) {
			t.Errorf("an engine hire, %s: %+v", path, photo)
		}
		must0(t, os.Remove(path))
	}
	// Its own Claude folder's files are read through no link.
	must0(t, os.MkdirAll(own, 0o700))
	writeJSONFile(t, filepath.Join(homeDir, "elsewhere.json"), `{}`)
	must0(t, os.Symlink(filepath.Join(homeDir, "elsewhere.json"), filepath.Join(own, "settings.json")))
	if photo := takerCard(d); photo.Why != "Smolcorp can't read your user settings, so it can't tell where Claude Code keeps images." {
		t.Errorf("an engine hire, a link at its settings: %+v", photo)
	}
	must0(t, os.Remove(filepath.Join(own, "settings.json")))
	// Its own .claude.json is this desk's own settings, not yours (RT126IMG2C O4).
	writeJSONFile(t, filepath.Join(own, ".claude.json"), `{"env":[]}`)
	if photo := takerCard(d); photo.Why != "Smolcorp can't read this desk's own settings, so it can't tell where Claude Code keeps images." {
		t.Errorf("an engine hire, its own .claude.json: %+v", photo)
	}
}

// RT126IMG2C O2 and O3: a pipe at a settings file's path is refused at once, never waited on; a ~/.claude.json over
// the most read is said so, not called unreadable.
func TestTheSettingsScanWaitsOnNoPipeAndSaysWhenAFileIsTooBig(t *testing.T) {
	d, _ := stageDeck(t)
	project := filepath.Join(homeDir, "work", "api")
	onTab(d, func(tab *launcherTab) { tab.folder = project })
	pipe := filepath.Join(project, ".claude", "settings.json")
	must0(t, os.MkdirAll(filepath.Dir(pipe), 0o700))
	must0(t, syscall.Mkfifo(pipe, 0o600))
	answered := make(chan deskPhoto, 1)
	go func() { answered <- takerCard(d) }()
	select {
	case photo := <-answered:
		if photo.Why != "Smolcorp can't read this project's settings, so it can't tell where Claude Code keeps images." {
			t.Errorf("a pipe: %+v", photo)
		}
	case <-time.After(10 * time.Second):
		// Open the pipe's other end so the card's read can end with the test.
		if w, err := os.OpenFile(pipe, os.O_WRONLY|syscall.O_NONBLOCK, 0); err == nil {
			w.Close()
		}
		t.Fatal("the card waited on a pipe")
	}
	must0(t, os.Remove(pipe))

	big := filepath.Join(homeDir, ".claude.json")
	writeJSONFile(t, big, `{}`)
	must0(t, os.Truncate(big, envSettingsMost+1))
	if photo := takerCard(d); photo.Why != "Your user settings are over 32 MB, more than Smolcorp reads, so it can't tell where Claude Code keeps images." {
		t.Errorf("over the most: %+v", photo)
	}
	must0(t, os.Truncate(big, 0))
	writeJSONFile(t, big, `{}`)
	if photo := takerCard(d); !photo.OK {
		t.Errorf("back to small: %+v", photo)
	}
}

// §3.4 item 4 and RT126IMGDR4 O5: images go to Claude Code on ~/.claude, said with a trailing slash or through a link to
// it, or a desk's own Claude folder; another account is refused by its name in Setup, never its path, as is a link
// that names ~/.claude but leads elsewhere.
func TestOnlyTheMainAccountTakesImages(t *testing.T) {
	d, _ := stageDeck(t)
	main := filepath.Join(homeDir, ".claude")
	must0(t, os.MkdirAll(main, 0o700))
	work := filepath.Join(homeDir, ".claude-work")
	must0(t, os.MkdirAll(work, 0o700))
	link := filepath.Join(homeDir, "claude-link")
	must0(t, os.Symlink(main, link))
	away := filepath.Join(homeDir, "away-link")
	must0(t, os.Symlink(work, away))
	d.mu.Lock()
	d.config.ClaudeProfiles = []claudeProfile{{Name: "work", Dir: work}}
	d.mu.Unlock()
	config := func(dir string) {
		onTab(d, func(tab *launcherTab) { tab.said.claudeConfig = dir })
	}
	for _, dir := range []string{"", main, main + "/", link} {
		config(dir)
		if photo := takerCard(d); !photo.OK {
			t.Errorf("%q: %+v", dir, photo)
		}
	}
	for dir, want := range map[string]string{work: "the account work", away: "another Claude folder",
		filepath.Join(homeDir, ".claude-other"): "another Claude folder"} {
		config(dir)
		photo := takerCard(d)
		if photo.Why != "Images go to Claude Code on your main account for now, and this session uses "+want+"." || strings.Contains(photo.Why, homeDir) {
			t.Errorf("%q: %+v", dir, photo)
		}
	}
	// A relative folder is refused whatever it names from the core's own working folder: Claude Code reads it from
	// the session's (RT126IMG2C O1).
	t.Chdir(homeDir)
	for _, dir := range []string{".claude", "./.claude", "../" + filepath.Base(homeDir) + "/.claude"} {
		config(dir)
		if photo := takerCard(d); photo.Why != photoRelativeConfig {
			t.Errorf("%q: %+v", dir, photo)
		}
	}
	// A plain hire hired on another account: the same.
	deskProfileAt(t, "plain-0123456789ab", "; smolcorp-profile 2\n")
	onTab(d, func(tab *launcherTab) {
		tab.office, tab.ownDesk, tab.ownConfig, tab.said = true, "plain-0123456789ab", work, launcherWords{takesImages: true, claudeVersion: imageFloor}
	})
	if photo := takerCard(d); photo.Why != "Images go to Claude Code on your main account for now, and this session uses the account work." {
		t.Errorf("a plain hire on work: %+v", photo)
	}
	// The token's account reaches its tab from the hire alone.
	token := newID()
	d.mu.Lock()
	if d.hires == nil {
		d.hires = map[string]*pendingHire{}
	}
	d.hires[token] = &pendingHire{desk: -1, at: time.Now(), ownDesk: "plain-ba9876543210", ownConfig: work}
	d.mu.Unlock()
	if tab := d.launcherConnected("L3", Claude, "/work/api", "", token); tab == nil || tab.ownConfig != work {
		t.Errorf("the token's account: %+v", tab)
	}
}

// §3.4 item 3: on ~/.claude, only a Claude Code at imageFloor or later, as its launcher says from its installed
// file's name: none said, or an older one, is refused; a desk with its own Claude folder needs none.
func TestOnTheMainAccountOnlyAClaudeCodeAtTheFloorTakesImages(t *testing.T) {
	d, _ := stageDeck(t)
	for version, ok := range map[string]bool{"": false, "2.1.331": false, "2.0.999": false, "1.9.400": false,
		imageFloor: true, "2.1.400": true, "2.2.0": true, "10.0.0": true} {
		onTab(d, func(tab *launcherTab) { tab.said.claudeVersion = version })
		if photo := takerCard(d); photo.OK != ok || !ok && photo.Why != photoBelowFloor {
			t.Errorf("%q: %+v", version, photo)
		}
	}
	// A plain hire on ~/.claude: the same.
	deskProfileAt(t, "plain-0123456789ab", "; smolcorp-profile 2\n")
	onTab(d, func(tab *launcherTab) {
		tab.office, tab.ownDesk, tab.said = true, "plain-0123456789ab", launcherWords{takesImages: true, claudeVersion: "2.1.300"}
	})
	if photo := takerCard(d); photo.Why != photoBelowFloor {
		t.Errorf("a plain hire below the floor: %+v", photo)
	}
	// An engine hire keeps its copies in its own Claude folder: no version asked.
	sandboxedHireDesk(t, d, "hire01", true)
	if photo := takerCard(d); !photo.OK {
		t.Errorf("an engine hire: %+v", photo)
	}
}

// standInImage plays Claude Code keeping a pasted image's copy in temp, as 2.1.332 does:
// claude-<uid>/<its folder>/<its session>/images/1.png.
func standInImage(t *testing.T, temp string) {
	t.Helper()
	writeJSONFile(t, filepath.Join(temp, "claude-"+strconv.Itoa(os.Getuid()), "-work-api", "s1", "images", "1.png"), "png")
}

// §3.4 item 5 and §8.17: once a send's images attached, the look finds the copy in the target's own temp folder, and
// nothing new in ~/.claude/image-cache; otherwise the desk gets the elsewhere mark, and is sent no more images until
// its session ends. A listing that can't be read marks nothing.
func TestTheLookAfterAnAttachMarksADeskWhoseImageWentElsewhere(t *testing.T) {
	d, f := stageDeck(t)
	send := func() photoSending {
		t.Helper()
		id := stagedIDOf(t, stageThrough(t, d, "", testPNG(t)))
		sending, _, why := d.putStaged(officeWindowID, "s1", Claude, []string{id})
		if why != "" {
			t.Fatalf("sent: %q", why)
		}
		return sending
	}
	temp := runTempOf(supportDir, "L1")
	// Kept in its own folder: no mark.
	sending := send()
	if sending.look.temp != temp || sending.look.cache != filepath.Join(homeDir, ".claude", "image-cache") {
		t.Errorf("the look: %+v", sending.look)
	}
	standInImage(t, temp)
	d.lookAfterAttach(sending.look)
	d.photosUsed(sending)
	if photo := takerCard(d); !photo.OK {
		t.Fatalf("kept in its own folder: %+v", photo)
	}
	// Nothing new there: marked.
	sending = send()
	old := time.Now().Add(-time.Hour)
	must0(t, os.Chtimes(filepath.Join(temp, "claude-"+strconv.Itoa(os.Getuid()), "-work-api", "s1", "images", "1.png"), old, old))
	d.lookAfterAttach(sending.look)
	d.photosUsed(sending)
	if photo := takerCard(d); photo.Why != photoElsewhere {
		t.Errorf("nothing new in its own folder: %+v", photo)
	}
	refusedOnStaging(t, d, f, photoElsewhere)
	// Its end takes the mark away.
	d.Ingest(map[string]any{"hook_event_name": "SessionEnd", "session_id": "s1", "cwd": "/work/api", "reason": "logout"}, "claude", "launcher:L1", "", 60)
	d.mu.Lock()
	d.forgetEndedPhotos()
	marked := len(d.photoElsewhere)
	d.mu.Unlock()
	if marked != 0 {
		t.Errorf("its end left %d marks", marked)
	}
}

// §3.4 item 5: a new entry in ~/.claude/image-cache marks the desk, its copy in its own folder notwithstanding.
func TestTheLookAfterAnAttachMarksANewImageCacheEntry(t *testing.T) {
	d2, _ := stageDeck(t)
	cache := filepath.Join(homeDir, ".claude", "image-cache")
	writeJSONFile(t, filepath.Join(cache, "old"), "x")
	sending := sendOn(t, d2)
	standInImage(t, runTempOf(supportDir, "L1"))
	writeJSONFile(t, filepath.Join(cache, "new"), "x")
	d2.lookAfterAttach(sending.look)
	if photo := takerCard(d2); photo.Why != photoElsewhere {
		t.Errorf("a new image-cache entry: %+v", photo)
	}

}

// §3.4 item 5: a listing that can't be read is logged and marks nothing; no folder at all holds no image, and marks.
func TestTheLookAfterAnAttachMarksNothingOnAnUnreadableListing(t *testing.T) {
	d3, _ := stageDeck(t)
	sending := sendOn(t, d3)
	top := filepath.Join(runTempOf(supportDir, "L1"), "claude-"+strconv.Itoa(os.Getuid()))
	must0(t, os.MkdirAll(top, 0o700))
	must0(t, os.Chmod(top, 0))
	t.Cleanup(func() { _ = os.Chmod(top, 0o700) })
	d3.lookAfterAttach(sending.look)
	if photo := takerCard(d3); !photo.OK {
		t.Errorf("an unreadable listing: %+v", photo)
	}
	// No folder at all: nothing kept there, so marked.
	must0(t, os.Chmod(top, 0o700))
	must0(t, os.RemoveAll(top))
	d3.lookAfterAttach(sending.look)
	if photo := takerCard(d3); photo.Why != photoElsewhere {
		t.Errorf("no folder: %+v", photo)
	}
}

// sendOn stages an image for d's s1 and puts it where its desk reads it.
func sendOn(t *testing.T, d *Deck) photoSending {
	t.Helper()
	id := stagedIDOf(t, stageThrough(t, d, "", testPNG(t)))
	sending, _, why := d.putStaged(officeWindowID, "s1", Claude, []string{id})
	if why != "" {
		t.Fatalf("sent: %q", why)
	}
	return sending
}

// noBridge plays the Mac app, saying nothing: a deck under it has its own Settings window, where a GM may start by
// hand.
type noBridge struct{}

func (noBridge) call(bridgeRequest) (bridgeAnswer, error) {
	return bridgeAnswer{}, errors.New("a stand-in")
}

// §6 and §7: the GM started by hand without `smolcorp run` is told how to start it so it takes images.
func TestTheGMByHandIsToldToStartThroughSmolcorpRun(t *testing.T) {
	imagesOn(t)
	saved := host
	t.Cleanup(func() { host = saved })
	d := newTestDeckAfter(t, func() { host = noBridge{} })
	d.Ingest(map[string]any{"hook_event_name": "Stop", "session_id": "g1", "cwd": "/work/api"}, "claude", "tmux:%1@/tmp/tmux-501/default", "", 20)
	if _, _, why := d.photoPlaceOf("g1", Claude); why != photoByHand {
		t.Errorf("your own tmux: %q", why)
	}
	d.mu.Lock()
	d.config.GMByHand, d.gmHand.seen, d.gmHand.session = true, true, "g1"
	d.mu.Unlock()
	if _, _, why := d.photoPlaceOf("g1", Claude); why != photoGMByHand {
		t.Errorf("the GM by hand: %q", why)
	}
}

// §6 and §8.19: each class has its own note, and none promises when what the desk keeps goes.
func TestEachClassHasItsOwnNoteAndNonePromisesATime(t *testing.T) {
	notes := map[string]string{"own": photoNoteOwn, "plain": photoNotePlain, "run": photoNoteRun}
	for class, note := range notes {
		for _, word := range []string{"minute", "hour", "30", "opened it"} {
			if strings.Contains(note, word) {
				t.Errorf("%s's note says %q: %s", class, word, note)
			}
		}
		if !strings.Contains(note, "Smolcorp deletes its own copy once the desk has the image.") {
			t.Errorf("%s's note: %s", class, note)
		}
	}
	if !strings.Contains(photoNoteRun, "goes when the session ends") || !strings.Contains(photoNotePlain, "in your Claude folder") ||
		!strings.Contains(photoNoteOwn, "in its own folder, until you fire or restart it") {
		t.Errorf("the notes: %v", notes)
	}
	for _, target := range []imageTarget{{photoPlace: photoPlace{fresh: true}}, {photoPlace: photoPlace{own: "p"}, plain: true}, {photoPlace: photoPlace{own: "h"}, hire: &Hire{}}} {
		if target.note() == "" {
			t.Errorf("%+v: no note", target)
		}
	}
}

// RT126IMG2A O4: an inbox a desk left as anything but the owner's 0700 folder, while outside its sandbox, is refused.
func TestAnInboxLeftNotAsMadeIsRefused(t *testing.T) {
	d, _ := stageDeck(t)
	sandboxedHireDesk(t, d, "hire01", true)
	inbox := filepath.Join(hireFolder(supportDir, "hire01"), "inbox")
	must0(t, os.Mkdir(inbox, 0o700))
	must0(t, os.Chmod(inbox, 0o755))
	id := stagedIDOf(t, stageThrough(t, d, "", testPNG(t)))
	if _, status, why := d.putStaged(officeWindowID, "s1", Claude, []string{id}); status != http.StatusInternalServerError || why != photoNotKept {
		t.Errorf("an inbox at 0755: %d %q", status, why)
	}
	must0(t, os.Chmod(inbox, 0o700))
	if _, _, why := d.putStaged(officeWindowID, "s1", Claude, []string{id}); why != "" {
		t.Errorf("at 0700 again: %q", why)
	}
}
