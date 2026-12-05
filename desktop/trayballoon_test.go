package desktop

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"log"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"fyne.io/systray"
)

// balloonsShown puts a stand-in in trayBalloon's place for the test, failing each balloon with fail when it isn't
// nil, and gives what it was asked to show so far, as "title: text", once every balloon trayNotice started returned.
func balloonsShown(t *testing.T, fail error) func() []string {
	t.Helper()
	var mu sync.Mutex
	var shown []string
	saved := trayBalloon
	trayBalloon = func(title, text string) error {
		mu.Lock()
		defer mu.Unlock()
		shown = append(shown, title+": "+text)
		return fail
	}
	trayNoticesShowing.Wait() // a balloon an earlier row started can't take this row's one log line (RTTRAYBALLOON O1)
	trayBalloonLogged.Store(false)
	t.Cleanup(func() {
		trayNoticesShowing.Wait()
		trayBalloon = saved
		trayBalloonLogged.Store(false)
	})
	return func() []string {
		trayNoticesShowing.Wait()
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(shown)
	}
}

// A balloon that fails is logged once, not once per let-in, and never tried again: each let-in asks for one balloon,
// and each still lets the GM in and puts its line in the GM's inbox.
func TestATrayBalloonThatFailsIsLoggedOnceAndTheLetInStands(t *testing.T) {
	r := newRememberRig(t)
	var logged bytes.Buffer
	log.SetOutput(&logged)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	shown := balloonsShown(t, errors.New("STAND-IN BALLOON REFUSAL"))

	r.remember("30")
	for i := range 2 {
		r.fresh()
		if in, _, _ := r.letIn(nil); !in {
			t.Fatalf("let-in %d: not let in", i+1)
		}
	}
	if got := shown(); len(got) != 2 {
		t.Errorf("balloons asked for: %q, want one per let-in", got)
	}
	if n := strings.Count(logged.String(), "STAND-IN BALLOON REFUSAL"); n != 1 ||
		!strings.Contains(logged.String(), "the tray's notice of a General Manager let in without a click didn't show") {
		t.Errorf("the failure is logged %d times, want once:\n%s", n, logged.String())
	}
	lines := 0
	for _, e := range r.d.events.snapshot() {
		if e.Kind == eventKindGMRemembered {
			lines++
		}
	}
	if lines != 2 {
		t.Errorf("the GM's inbox has %d let-in lines, want 2", lines)
	}
}

// A balloon an earlier row started, still showing as the next row puts its stand-in in, can't take that row's one log
// line: balloonsShown waits for it before it starts the count again (RTTRAYBALLOON O1).
func TestABalloonStillShowingCantTakeTheNextRowsLogLine(t *testing.T) {
	var logged bytes.Buffer
	log.SetOutput(&logged)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	saved := trayBalloon
	t.Cleanup(func() { trayBalloon = saved })
	release := make(chan struct{})
	trayBalloon = func(title, text string) error {
		<-release
		return errors.New("AN EARLIER ROW'S BALLOON")
	}
	trayNotice("an earlier row's let-in")
	time.AfterFunc(50*time.Millisecond, func() { close(release) })

	shown := balloonsShown(t, errors.New("THIS ROW'S BALLOON"))
	time.Sleep(200 * time.Millisecond) // the earlier balloon has failed by now, however the row began
	trayNotice("this row's let-in")
	if got := shown(); len(got) != 1 {
		t.Errorf("balloons asked for: %q, want this row's one", got)
	}
	if !strings.Contains(logged.String(), "THIS ROW'S BALLOON") {
		t.Errorf("this row's failing balloon wasn't logged: an earlier one took the line:\n%s", logged.String())
	}
}

// systrayLicenseSHA256 is the SHA-256 of fyne.io/systray v1.12.2's LICENSE as published (the module whose go.sum hash
// is h1:Y8DZxgLHsVQt6rY9Zrkkg+j67S7vv/1F2viOWKPpVeA=).
const systrayLicenseSHA256 = "a106bc9f4d5d7d91d5173e86d0864fcf061c33a30cc237710b8f4a05cf127021"

// systrayFolderSHA256 is the vendored folder as reviewed (RTTRAYBALLOON N2), as systrayFolderSum takes it: v1.12.2's
// files without example/, the balloon patch and SMOLCORP.md. Changing any vendored file, the patch included, needs a
// new cold review, and then a new sum here.
const systrayFolderSHA256 = "40ac5a24553c5d475ae2f61ddb1b718e89c44e9d63c386fdff469ea1d98ddaa8"

// systrayFolderSum is one SHA-256 over every file in folder, as Go's dirhash takes a module's: the sorted lines
// "<sha256 of the file>  <its slash path in folder>", each file read with LF line ends (Git checks this repo out so).
func systrayFolderSum(t *testing.T, folder string) string {
	t.Helper()
	var lines []string
	err := filepath.WalkDir(folder, func(path string, entry os.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(folder, path)
		if err != nil {
			return err
		}
		sum := sha256.Sum256(bytes.ReplaceAll(data, []byte("\r\n"), []byte("\n")))
		lines = append(lines, hex.EncodeToString(sum[:])+"  "+filepath.ToSlash(rel)+"\n")
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	slices.SortFunc(lines, func(a, b string) int { return strings.Compare(a[66:], b[66:]) })
	sum := sha256.Sum256([]byte(strings.Join(lines, "")))
	return hex.EncodeToString(sum[:])
}

// The tray is our vendored systray: go.mod points fyne.io/systray at third_party/systray, which is that module, with
// its license as published and a README naming the version it came from. On Windows the tray's notice goes to its
// ShowBalloon; elsewhere there's none.
func TestTheTrayIsOurVendoredSystray(t *testing.T) {
	read := func(name string) string {
		t.Helper()
		data, err := os.ReadFile(filepath.Join("..", filepath.FromSlash(name)))
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	var replaces []string
	required := false
	for _, line := range strings.Split(read("go.mod"), "\n") {
		line = strings.TrimSpace(line)
		if strings.Contains(line, "fyne.io/systray") && (strings.HasPrefix(line, "replace") || strings.Contains(line, "=>")) {
			replaces = append(replaces, line)
		}
		required = required || line == "fyne.io/systray v1.12.2"
	}
	if !slices.Equal(replaces, []string{"replace fyne.io/systray => ./third_party/systray"}) || !required {
		t.Errorf("go.mod's replace of fyne.io/systray: %q, want only replace fyne.io/systray => ./third_party/systray; "+
			"v1.12.2 required: %v", replaces, required)
	}
	if first, _, _ := strings.Cut(read("third_party/systray/go.mod"), "\n"); first != "module fyne.io/systray" {
		t.Errorf("third_party/systray/go.mod starts %q", first)
	}
	if sum := sha256.Sum256([]byte(read("third_party/systray/LICENSE"))); hex.EncodeToString(sum[:]) != systrayLicenseSHA256 {
		t.Errorf("third_party/systray/LICENSE isn't v1.12.2's as published")
	}
	if sum := systrayFolderSum(t, filepath.Join("..", "third_party", "systray")); sum != systrayFolderSHA256 {
		t.Errorf("third_party/systray's files sum to %s, not the reviewed %s: changing a vendored file, the patch "+
			"included, needs a new cold review", sum, systrayFolderSHA256)
	}
	readme := read("third_party/systray/SMOLCORP.md")
	for _, want := range []string{"`fyne.io/systray`, version `v1.12.2`", "h1:Y8DZxgLHsVQt6rY9Zrkkg+j67S7vv/1F2viOWKPpVeA=",
		"LICENSE included", "`replace fyne.io/systray => ./third_party/systray`", "systray_balloon_windows.go"} {
		if !strings.Contains(readme, want) {
			t.Errorf("third_party/systray/SMOLCORP.md has no %q", want)
		}
	}
	if runtime.GOOS == "windows" {
		if trayBalloon == nil || reflect.ValueOf(trayBalloon).Pointer() != reflect.ValueOf(systray.ShowBalloon).Pointer() {
			t.Error("on Windows the tray's notice doesn't go to systray.ShowBalloon")
		}
	} else if trayBalloon != nil {
		t.Errorf("on %s the tray's notice shows a balloon", runtime.GOOS)
	}
}
