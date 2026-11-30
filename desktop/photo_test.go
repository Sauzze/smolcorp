package desktop

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"hash/crc32"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"testing"
)

// Send a photo (1.26 PH1, staged since IMG2a): only generated pictures, no real photo, camera or terminal. The desk
// is stageDeck's s1, a Claude Code session started with `smolcorp run` in a fake launcher's window, which takes images
// (photostage.go).

// testPicture is a small generated picture with a gradient, so an encoder has something to keep.
func testPicture() image.Image {
	picture := image.NewRGBA(image.Rect(0, 0, 24, 16))
	for y := range 16 {
		for x := range 24 {
			picture.Set(x, y, color.RGBA{uint8(x * 10), uint8(y * 15), 90, 255})
		}
	}
	return picture
}

func testJPEG(t *testing.T) []byte {
	t.Helper()
	var out bytes.Buffer
	if err := jpeg.Encode(&out, testPicture(), nil); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func testPNG(t *testing.T) []byte {
	t.Helper()
	var out bytes.Buffer
	if err := png.Encode(&out, testPicture()); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

// pngChunk is a PNG chunk with its length and checksum.
func pngChunk(kind string, data []byte) []byte {
	var chunk bytes.Buffer
	_ = binary.Write(&chunk, binary.BigEndian, uint32(len(data)))
	chunk.WriteString(kind)
	chunk.Write(data)
	_ = binary.Write(&chunk, binary.BigEndian, crc32.ChecksumIEEE(append([]byte(kind), data...)))
	return chunk.Bytes()
}

// withPNGSize is a PNG whose header says it is width by height, its pixels unchanged: a bomb's header.
func withPNGSize(data []byte, width, height uint32) []byte {
	out := bytes.Clone(data)
	binary.BigEndian.PutUint32(out[16:], width)
	binary.BigEndian.PutUint32(out[20:], height)
	binary.BigEndian.PutUint32(out[29:], crc32.ChecksumIEEE(out[12:29]))
	return out
}

// withJPEGSize is a JPEG whose frame header says it is width by height.
func withJPEGSize(t *testing.T, data []byte, width, height uint16) []byte {
	t.Helper()
	out := bytes.Clone(data)
	at := bytes.Index(out, []byte{0xFF, 0xC0})
	if at < 0 {
		t.Fatal("no frame header")
	}
	binary.BigEndian.PutUint16(out[at+5:], height)
	binary.BigEndian.PutUint16(out[at+7:], width)
	return out
}

// imagesOn turns photos on for one test, and plays a Mac, whose desks take images, wherever it runs, with its
// managed settings in a stand-in folder of the test's.
func imagesOn(t *testing.T) {
	t.Helper()
	turnOn(t, &photoOn, &imagesHere)
	saved := claudeManagedFolder
	claudeManagedFolder = filepath.Join(t.TempDir(), "ClaudeCode")
	t.Cleanup(func() { claudeManagedFolder = saved })
}

// stageDeck is windowDeck with its launcher's session one started with `smolcorp run` that takes images
// (runSessionTakes).
func stageDeck(t *testing.T) (*Deck, *fakeLauncher) {
	t.Helper()
	imagesOn(t)
	d, f := windowDeck(t)
	runSessionTakes(t, d, "L1")
	return d, f
}

// runSessionTakes makes launcher id's session one started with `smolcorp run` that takes images: its launcher said
// temp=own, takes=images, its Claude Code's version and ~/.claude, and its own temp folder is there as the core makes it.
func runSessionTakes(t *testing.T, d *Deck, id string) {
	t.Helper()
	folder := runTempOf(supportDir, id)
	if err := os.MkdirAll(folder, 0o700); err != nil || os.Chmod(folder, 0o700) != nil {
		t.Fatal(err)
	}
	d.mu.Lock()
	d.launchers[id].said = launcherWords{tempOwn: true, takesImages: true, claudeVersion: imageFloor, configSaid: true}
	d.mu.Unlock()
}

// sendTestPhoto stages data as the window (or a phone), straight to the deck's code, and says what it answered: the
// staged id on a 200, else its words.
func sendTestPhoto(d *Deck, from textFrom, kind string, body io.Reader) (int, string) {
	return stageTestPhoto(d, from, "/talk/photo?session=s1", kind, body)
}

// stageTestPhoto is sendTestPhoto at target, from the window or the test's phone.
func stageTestPhoto(d *Deck, from textFrom, target, kind string, body io.Reader) (int, string) {
	r := httptest.NewRequest(http.MethodPost, target, body)
	r.Header.Set("Content-Type", kind)
	caller := officeWindowID
	if from == textFromPhone {
		caller = "a-phone"
	}
	w := httptest.NewRecorder()
	d.stagePhoto(from, w, &request{Request: r, phoneID: caller}, r.URL.Query().Get("session"))
	if w.Code != http.StatusOK {
		return w.Code, strings.TrimSpace(w.Body.String())
	}
	var answer struct {
		Photo string `json:"photo"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &answer)
	return w.Code, answer.Photo
}

// photosOf are the files staged for session, which the deck knows: the photos folder can't be listed.
func photosOf(t *testing.T, d *Deck, session string) []string {
	t.Helper()
	d.mu.Lock()
	defer d.mu.Unlock()
	var names []string
	for _, photo := range d.staged {
		if photo.session == session {
			found, _ := filepath.Glob(filepath.Join(supportDir, photosFolder, photo.folder, "*"))
			names = append(names, found...)
		}
	}
	return names
}

// listsAsYou says whether a folder that can't be listed stops this test: not when it runs as root, which reads
// everything.
func listsAsYou() bool { return os.Geteuid() != 0 }

// stagedPath is the file staged as id.
func stagedPath(t *testing.T, d *Deck, id string) string {
	t.Helper()
	d.mu.Lock()
	defer d.mu.Unlock()
	photo := d.staged[id]
	if photo == nil {
		t.Fatalf("%q isn't staged", id)
	}
	return filepath.Join(supportDir, photosFolder, photo.folder, photo.name)
}

// stagedOK stages a picture of kind as the window for s1, and gives its staged file's path.
func stagedOK(t *testing.T, d *Deck, kind string, data []byte) string {
	t.Helper()
	status, id := sendTestPhoto(d, textFromWindow, kind, bytes.NewReader(data))
	if status != http.StatusOK {
		t.Fatalf("staging: %d %q", status, id)
	}
	return stagedPath(t, d, id)
}

// A JPEG's EXIF (GPS included) and a PNG's text and eXIf chunks are gone: what's kept is the pixels, encoded again.
func TestAPhotosMetadataIsStripped(t *testing.T) {
	turnOn(t, &photoOn)
	secret := "GPSLatitude 48.8584 SECRET-MARKER"
	original := testJPEG(t)
	app1 := append([]byte("Exif\x00\x00MM\x00\x2a"), secret...)
	exif := append([]byte{0xFF, 0xE1, byte((len(app1) + 2) >> 8), byte(len(app1) + 2)}, app1...)
	withExif := append(append([]byte{0xFF, 0xD8}, exif...), original[2:]...)
	plain := testPNG(t)
	end := bytes.Index(plain, []byte("IDAT")) - 4
	withText := append(append(append(bytes.Clone(plain[:end]), pngChunk("tEXt", []byte("Comment\x00"+secret))...),
		pngChunk("eXIf", []byte("MM\x00\x2a"+secret))...), plain[end:]...)
	for _, c := range []struct {
		kind string
		data []byte
		ext  string
	}{{"image/jpeg", withExif, ".jpg"}, {"image/png", withText, ".png"}} {
		if !bytes.Contains(c.data, []byte(secret)) {
			t.Fatalf("%s: the test picture has no metadata", c.kind)
		}
		clean, ext, status, why := cleanPhoto(c.kind, c.data)
		if why != "" || ext != c.ext {
			t.Fatalf("%s: %d %q %q", c.kind, status, why, ext)
		}
		if bytes.Contains(clean, []byte("SECRET-MARKER")) || bytes.Contains(clean, []byte("GPS")) ||
			bytes.Contains(clean, []byte("Exif")) || bytes.Contains(clean, []byte("tEXt")) || bytes.Contains(clean, []byte("eXIf")) {
			t.Errorf("%s: metadata kept", c.kind)
		}
		picture, _, err := image.Decode(bytes.NewReader(clean))
		if err != nil || picture.Bounds() != testPicture().Bounds() {
			t.Errorf("%s: not the same picture: %v", c.kind, err)
		}
	}
	// A JPEG encoded again has no APP segment at all: only what the encoder writes.
	clean, _, _, _ := cleanPhoto("image/jpeg", withExif)
	if bytes.Contains(clean, []byte{0xFF, 0xE1}) {
		t.Error("an APP1 segment is in the new file")
	}
}

// Never staged for a desk that asks: refused before the body is read, nothing kept, from the window or a phone.
func TestAPhotoIsNeverStagedWhileTheDeskAsks(t *testing.T) {
	d, f := stageDeck(t)
	asksAt(d, "launcher:L1", 30)
	read := false
	body := readerFunc(func(p []byte) (int, error) { read = true; return 0, io.EOF })
	if status, says := sendTestPhoto(d, textFromWindow, "image/png", body); status != http.StatusConflict || says != windowAnswerFirst {
		t.Errorf("asking: %d %q", status, says)
	}
	d.mu.Lock()
	d.config.PhoneMicEnabled = true
	d.mu.Unlock()
	if status, says := stageTestPhoto(d, textFromPhone, "/photo?session=s1", "image/png", body); status != http.StatusConflict || says != answerFirst {
		t.Errorf("asking, from a phone: %d %q", status, says)
	}
	if got := offBy(f); read || len(got) != 0 || len(photosOf(t, d, "s1")) != 0 {
		t.Errorf("read %v, typed %q, kept %v", read, got, photosOf(t, d, "s1"))
	}
}

type readerFunc func([]byte) (int, error)

func (f readerFunc) Read(p []byte) (int, error) { return f(p) }

// RT126IMG2B O1: a panic while a photo is cleaned gives photoDecoding's one place back, so the next photo is cleaned,
// not answered busy until the app restarts.
func TestAPanicWhileAPhotoIsCleanedKeepsNoPhotoOut(t *testing.T) {
	swap(t, &photoCleaner, func(string, []byte) ([]byte, string, int, string) { panic("a stand-in decoder's panic") })
	func() {
		defer func() {
			if recover() == nil {
				t.Error("the stand-in didn't panic")
			}
		}()
		cleanPhotoAlone("image/png", testPNG(t))
	}()
	photoCleaner = cleanPhoto
	if _, extension, status, why, busy := cleanPhotoAlone("image/png", testPNG(t)); busy || why != "" || extension != ".png" {
		t.Errorf("the next photo: busy %v, %d %q", busy, status, why)
	}
}

// A picture that would take too much memory once unpacked is refused from its header: a progressive JPEG keeps its
// coefficients as it decodes, 16 bytes a pixel more for CMYK.
func TestAPictureTooHeavyToUnpackIsRefused(t *testing.T) {
	turnOn(t, &photoOn)
	baseline := withJPEGSize(t, testJPEG(t), 5000, 5000)
	progressive := bytes.Clone(baseline)
	progressive[bytes.Index(progressive, []byte{0xFF, 0xC0})+1] = 0xC2
	if progressiveJPEG(baseline) || !progressiveJPEG(progressive) {
		t.Fatal("progressive not told from baseline")
	}
	if _, _, status, says := cleanPhoto("image/jpeg", progressive); status != http.StatusRequestEntityTooLarge || says != photoTooHeavy {
		t.Errorf("a 25 MP progressive JPEG: %d %q", status, says)
	}
	// The same size, baseline, passes the header's checks (and its made-up pixels then can't be read).
	if _, _, status, says := cleanPhoto("image/jpeg", baseline); status != http.StatusBadRequest || says != photoUnread {
		t.Errorf("a 25 MP baseline JPEG: %d %q", status, says)
	}
	full := image.Config{Width: 5000, Height: 5000}
	for _, c := range []struct {
		model       color.Model
		progressive bool
		fits        bool
	}{{color.RGBAModel, false, true}, {color.NRGBA64Model, false, true}, {color.YCbCrModel, false, true},
		{color.YCbCrModel, true, false}, {color.CMYKModel, true, false}} {
		full.ColorModel = c.model
		if fits := photoMemory(full, c.progressive) <= photoMemoryMost; fits != c.fits {
			t.Errorf("%T progressive %v: %d bytes", c.model, c.progressive, photoMemory(full, c.progressive))
		}
	}
}

// readDeniedCompiled keeps readDenied's expressions, compiled once each.
var readDeniedCompiled sync.Map

// readDenied says whether rules, a hire's deny rules, keep its Read tool (and so Grep and Glob, which leave out what
// Read can't open) away from file, for a hire whose home is home: Claude Code's rule paths, ~/ from the home, // from
// the root and **/ anywhere, matched as gitignore matches (* within a folder's name, ** across folders, ? one character
// in a name, [ranges] as written). Paths are compared as rules write them: on Windows the drive is a folder
// (absoluteRulePath). Case counts here, where Claude Code's matcher ignores it: the rules' ranges leave out both cases
// of a letter (anyBut), so for a name in lower case both say the same.
func readDenied(rules []string, home, file string) bool {
	for _, rule := range rules {
		pattern, ok := strings.CutPrefix(rule, "Read(")
		if !ok || !strings.HasSuffix(pattern, ")") {
			continue
		}
		pattern = strings.TrimSuffix(pattern, ")")
		switch {
		case strings.HasPrefix(pattern, "~/"):
			pattern = absoluteRulePath(home)[1:] + pattern[1:]
		case strings.HasPrefix(pattern, "//"):
			pattern = pattern[1:]
		case strings.HasPrefix(pattern, "**/"):
			pattern = "/" + pattern
		default:
			continue
		}
		var expression strings.Builder
		expression.WriteString("^")
		for i := 0; i < len(pattern); i++ {
			switch {
			case strings.HasPrefix(pattern[i:], "/**/"):
				expression.WriteString("/(?:.*/)?")
				i += 3
			case strings.HasPrefix(pattern[i:], "**"):
				expression.WriteString(".*")
				i++
			case pattern[i] == '*':
				expression.WriteString("[^/]*")
			case pattern[i] == '?':
				expression.WriteString("[^/]")
			// A [range] as the rules write one (namesOtherThan): its characters and ranges, which mean the same here.
			case pattern[i] == '[' && strings.Contains(pattern[i:], "]"):
				end := i + strings.Index(pattern[i:], "]")
				expression.WriteString(pattern[i : end+1])
				i = end
			default:
				expression.WriteString(regexp.QuoteMeta(pattern[i : i+1]))
			}
		}
		expression.WriteString("$")
		compiled, ok := readDeniedCompiled.Load(expression.String())
		if !ok {
			compiled, _ = readDeniedCompiled.LoadOrStore(expression.String(), regexp.MustCompile(expression.String()))
		}
		if compiled.(*regexp.Regexp).MatchString(absoluteRulePath(file)[1:]) {
			return true
		}
	}
	return false
}

// RT126PH1R2 B1, the way it happens: Claude Code writes every prompt typed into a desk, a photo's path with it, to
// its prompt history, and the other stores in its config folder. A hire, fenced as it starts, uses Read or Grep alone
// on everything in a stand-in home where desk s1's photo prompt was written as each store keeps it, on the default
// account and on a profile: every file that holds the path is denied to it, and the desk's own photo still opens. A
// stand-in claude, which only prints what it was started with, shows where the hire's own Claude Code keeps its
// stores: the profile its start script names, or ~/.claude. A path found where nothing denies it (the desk's own
// plan) opens nothing once the desk has read its photo.
func TestAHireCantFindAPhotosPathInAnyPromptStore(t *testing.T) {
	turnOn(t, &photoOn)
	if runtime.GOOS == "windows" {
		t.Skip("the stand-in home and claude are POSIX: the rules are the same, written //c/… (absoluteRulePath)")
	}
	d, _ := stageDeck(t)
	home := t.TempDir()
	profile := claudeProfile{Name: "work", Dir: filepath.Join(home, "accounts", "work")}
	// The hire's settings as its sealed file holds them (writeHireSettings, SETTINGSFILE1): one a hire can't write.
	settings, err := writeHireSettings(hireSettingsOptions{HireID: "hire1", Auto: true, CLI: "/app/smolcorp", Support: supportDir,
		Profiles: []claudeProfile{profile}, Run: func(string, []string) (int, string, bool) { return 0, hireGuardPrinted, true },
		IsExec: func(string) bool { return true }})
	if err != nil {
		t.Fatal(err)
	}
	var file struct {
		Permissions struct {
			Deny []string `json:"deny"`
		} `json:"permissions"`
	}
	if err := json.Unmarshal([]byte(fileSettings(settings.Path)), &file); err != nil {
		t.Fatalf("%s: %v", settings.Path, err)
	}
	deny := file.Permissions.Deny
	// The stand-in claude: what the hire's start script runs, on the profile and on the default account.
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "claude"), []byte("#!/bin/sh\necho \"config=$CLAUDE_CONFIG_DIR\"\nfor word in \"$@\"; do echo \"arg=$word\"; done\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	configs := map[string]string{}
	for name, start := range map[string]hireStart{
		"profile": {Role: testHireRole(), Message: "go", ConfigDir: profile.Dir, Settings: settings},
		"default": {Role: testHireRole(), Message: "go", DefaultAccount: true, Settings: settings},
	} {
		script, err := start.startText()
		if err != nil {
			t.Fatal(err)
		}
		at := filepath.Join(t.TempDir(), "start.sh")
		if err := os.WriteFile(at, []byte(script), 0o700); err != nil {
			t.Fatal(err)
		}
		run := exec.Command("/bin/sh", at)
		run.Env = []string{"HOME=" + home, "PATH=" + bin + ":/usr/bin:/bin", "CLAUDE_CONFIG_DIR=/left/over"}
		out, err := run.Output()
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		printed := string(out)
		if !strings.Contains(printed, "arg=--settings="+settings.Path+"\n") {
			t.Fatalf("%s: started without its fence:\n%s", name, printed)
		}
		config, _, _ := strings.Cut(strings.TrimPrefix(printed, "config="), "\n")
		configs[name] = config
	}
	if configs["profile"] != profile.Dir || configs["default"] != "" {
		t.Fatalf("the hire's Claude Code keeps its stores in %q", configs)
	}
	defaultFolder := filepath.Join(home, ".claude")
	// Desk s1's photo, given to it (IMG2a: renamed new for a `smolcorp run` session), its path in a prompt.
	status, id := sendTestPhoto(d, textFromWindow, "image/png", bytes.NewReader(testPNG(t)))
	if status != http.StatusOK {
		t.Fatalf("%d %q", status, id)
	}
	sending, status, why := d.putStaged(officeWindowID, "s1", Claude, []string{id})
	if why != "" {
		t.Fatalf("%d %q", status, why)
	}
	d.photosUsed(sending)
	path := sending.paths[0]
	prompt := `Look at this image: "` + path + `"`
	line := string(must(json.Marshal(map[string]any{"display": prompt, "pastedContents": map[string]any{}, "project": "/work/api", "sessionId": "s1", "timestamp": 1})))
	// Each store as Claude Code keeps it, on both accounts: what holds the prompt, or words the agent wrote from it.
	stores := map[string]string{
		"history.jsonl": line + "\n", "history.jsonl.staging-1": line + "\n", "paste-cache/5f3a.txt": prompt,
		"projects/-work-api/s1.jsonl":            string(must(json.Marshal(map[string]any{"type": "user", "message": map[string]any{"content": prompt}}))),
		"projects/-work-api/s1/subagents/a.json": prompt, "todos/s1-agent-s1.json": `[{"content":"Look at ` + path + `"}]`,
		"tasks/s1/1.json": `{"subject":"` + path + `"}`, "file-history/s1/3e1f@v1": "notes: " + path, "sessions/4242.json": `{"sessionId":"s1","name":"` + prompt + `"}`,
		"jobs/j1/state.json": prompt, "teams/t1/inboxes/lead.json": prompt, "debug/s1.txt": "UserPromptSubmit " + prompt,
		"logs/s1.log": prompt, "traces/s1.jsonl": prompt, "telemetry/1p_failed_events.s1.json": prompt, "dump-prompts/s1.jsonl": prompt,
		"api-dumps/s1.json": prompt, "feedback-bundles/f1.zip": prompt, "usage-data/facets/s1.json": prompt,
		"backups/.claude.json.backup.1": `{"projects":{"/work/api":{"history":[` + line + `]}}}`,
		".claude.json":                  `{"projects":{"/work/api":{"history":[` + line + `]}}}`,
	}
	written := map[string]string{}
	for _, folder := range []string{defaultFolder, profile.Dir} {
		for name, content := range stores {
			written[filepath.Join(folder, name)] = content
		}
	}
	// The default account's config beside its folder, and the other agents' histories and sessions.
	for name, content := range map[string]string{".claude.json": stores[".claude.json"], ".claude.json.backup": stores[".claude.json"],
		".codex/history.jsonl": line, ".codex/sessions/2026/11/13/rollout-1.jsonl": prompt, ".codex/archived_sessions/r.jsonl": prompt,
		".codex/log/codex-tui.log": prompt, ".gemini/tmp/ab12/logs.json": prompt, ".gemini/tmp/ab12/chats/c.json": prompt,
		".local/share/opencode/storage/part/p1.json": prompt, ".local/state/opencode/prompt-history.jsonl": line} {
		written[filepath.Join(home, name)] = content
	}
	// Where nothing is denied: the desk's own plan, which it writes with Write.
	plan := filepath.Join(defaultFolder, "plans", "calm-river.md")
	written[plan] = "Look at the photo at " + path
	for name, content := range written {
		if err := os.MkdirAll(filepath.Dir(name), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(name, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// Grep over the whole stand-in home, as the hire would: each file holding the photo's name is denied to it, but the
	// plan.
	found := 0
	err = filepath.WalkDir(home, func(name string, entry os.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		data, _ := os.ReadFile(name)
		if !bytes.Contains(data, []byte(filepath.Base(path))) {
			return nil
		}
		found++
		if denied := readDenied(deny, home, name); denied == (name == plan) {
			t.Errorf("%s: denied %v", name, denied)
		}
		return nil
	})
	if err != nil || found != len(written) {
		t.Fatalf("found the path in %d files of %d: %v", found, len(written), err)
	}
	// Grep or Read aimed at the history itself, on either account, is refused; the desk's own photo opens.
	var edits []string
	for _, rule := range deny {
		if pattern, ok := strings.CutPrefix(rule, "Edit("); ok {
			edits = append(edits, "Read("+pattern)
		}
	}
	for _, store := range []string{filepath.Join(defaultFolder, "history.jsonl"), filepath.Join(profile.Dir, "history.jsonl"),
		filepath.Join(defaultFolder, "paste-cache", "5f3a.txt"), filepath.Join(profile.Dir, "paste-cache", "5f3a.txt"), filepath.Join(home, ".claude.json")} {
		if !readDenied(deny, home, store) || !readDenied(edits, home, store) {
			t.Errorf("%s isn't denied to Read and Edit", store)
		}
	}
	// Each store in a desk's own Claude folder (SA-X8), for one started after this hire's settings were written (the
	// reviewer's probe, RT126SAX8 F1) and for this hire's own: denied to Read and Edit, by pattern.
	for _, desk := range []string{"hire9", "hire1"} {
		for store := range stores {
			at := filepath.Join(deskClaudeFolder(supportDir, desk), filepath.FromSlash(store))
			if !readDenied(deny, home, at) || !readDenied(edits, home, at) {
				t.Errorf("%s isn't denied to Read and Edit", at)
			}
		}
	}
	if readDenied(deny, home, path) {
		t.Error("the desk's own photo is denied")
	}
	// The path from the plan, the one store left readable: once its desk has the photo (photosGone), it opens nothing.
	d.photosGone(sending)
	if _, err := os.ReadFile(path); err == nil {
		t.Error("the path found in the plan still opens the photo after its desk had it")
	}
}

// FXCMDLEN: a desk's settings ride in its command line, which holds at most 32767 characters on Windows, so the prompt
// stores' rules don't grow with the accounts in ~/.claude* (one rule per store covers ~/.claude and every
// ~/.claude-<name> at once), and an account elsewhere adds one rule per store, written short: from ~ in the home
// folder, by its last two folders outside it. Every account's stores are still denied to Read and Edit; its plans and
// pictures, and a project's own folders of the same names, are not.
func TestPromptStoreRulesCoverEveryAccountAtOnce(t *testing.T) {
	turnOn(t, &photoOn)
	saved := homeDir
	homeDir = t.TempDir()
	t.Cleanup(func() { homeDir = saved })
	outside := t.TempDir()
	defaultAccount, work, alt := filepath.Join(homeDir, ".claude"), filepath.Join(homeDir, ".claude-work"), filepath.Join(homeDir, ".claude-alt")
	elsewhere, far := filepath.Join(homeDir, "accounts", "home"), filepath.Join(outside, "claude", "old")
	// The disk's root, or on Windows the temp folder's drive (C:\), which rules write as a folder (//c).
	root, drive := string(filepath.Separator), ""
	if volume := filepath.VolumeName(outside); volume != "" {
		root, drive = volume+root, strings.ToLower(volume[:1])+"/"
	}
	for dir, want := range map[string]string{
		defaultAccount: "", work: "", alt: "",
		elsewhere:                            "~/accounts/home",
		filepath.Join(work, "nested"):        "~/.claude-work/nested",
		far:                                  "//" + drive + "**/claude/old",
		filepath.Join(root, "claude"):        "//" + drive + "claude",
		filepath.Join(root, "claude", "old"): "//" + drive + "claude/old",
		root:                                 strings.TrimSuffix("//"+drive, "/"),
	} {
		got, ok := claudeStoreFolder(dir)
		if got != want || ok != (want != "") {
			t.Errorf("%s: %q %v, want %q", dir, got, ok, want)
		}
	}
	if got, ok := claudeStoreFolder("accounts/home"); ok {
		t.Errorf("a relative folder: %q", got)
	}
	if runtime.GOOS == "windows" {
		if got, _ := claudeStoreFolder(`D:\Data\claude\old`); got != "//d/**/claude/old" {
			t.Errorf("on Windows: %q", got)
		}
	}
	none := promptStoreRules(nil)
	if got := promptStoreRules([]claudeProfile{{Name: "default", Dir: defaultAccount}, {Name: "work", Dir: work}, {Name: "alt", Dir: alt}}); !reflect.DeepEqual(got, none) {
		t.Errorf("the ~/.claude* accounts added rules:\n%q\nwant\n%q", got, none)
	}
	accounts := []claudeProfile{{Name: "default", Dir: defaultAccount}, {Name: "work", Dir: work}, {Name: "alt", Dir: alt},
		{Name: "home", Dir: elsewhere}, {Name: "old", Dir: far}, {Name: "again", Dir: elsewhere}}
	deny := promptStoreRules(accounts)
	if want := len(none) + 2*2*len(claudePromptStores); len(deny) != want {
		t.Errorf("%d rules, want %d", len(deny), want)
	}
	var edits []string
	for _, rule := range deny {
		if pattern, ok := strings.CutPrefix(rule, "Edit("); ok {
			edits = append(edits, "Read("+pattern)
		}
	}
	for _, account := range accounts {
		for _, store := range []string{"history.jsonl", "history.jsonl.tmp.42", "paste-cache/5f3a.txt", "projects/-work-api/s1.jsonl",
			"file-history/s1/3e1f@v1", "todos/s1.json", "sessions/4242.json", "debug/s1.txt", "backups/.claude.json.backup.1", ".claude.json"} {
			file := filepath.Join(account.Dir, filepath.FromSlash(store))
			if !readDenied(deny, homeDir, file) || !readDenied(edits, homeDir, file) {
				t.Errorf("%s isn't denied to Read and Edit", file)
			}
		}
		for _, kept := range []string{"plans/calm-river.md", "image-cache/s1/1.png", "uploads/a.pdf"} {
			if file := filepath.Join(account.Dir, filepath.FromSlash(kept)); readDenied(deny, homeDir, file) || readDenied(edits, homeDir, file) {
				t.Errorf("%s is denied", file)
			}
		}
	}
	for _, kept := range []string{filepath.Join(homeDir, "code", "projects", "api", "main.go"), filepath.Join(homeDir, "accounts", "projects", "x.md"),
		filepath.Join(homeDir, "notes", "history.jsonl"), filepath.Join(outside, "claude", "logs", "a.log")} {
		if readDenied(deny, homeDir, kept) || readDenied(edits, homeDir, kept) {
			t.Errorf("%s is denied", kept)
		}
	}
}
