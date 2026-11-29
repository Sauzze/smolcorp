package desktop

import (
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/Sauzze/smolcorp/internal/sandbox"
)

// FXCLAUDETMP's rows that run on every system, Windows's included (RT126CLAUDETMP O7): the folder's make and removal,
// the start's link check over it, and the core's start sweep. Stand-ins only: the tests' own support folder.

// The folder is made 0700 in the desk's own folder, kept with its files at a later start of the desk (made 0700
// again), and refused, left as it is, when it is a link, a file, or not in a folder of the desk's. Windows has no
// modes to check, and makes a link only with a privilege the test may not have.
func TestADesksTempFolderIsMadeItsOwnAndNeverALink(t *testing.T) {
	isolate(t)
	const id = "d1abc"
	modes := runtime.GOOS != "windows"
	if err := os.MkdirAll(hireFolder(supportDir, id), 0o700); err != nil {
		t.Fatal(err)
	}
	folder, err := makeDeskTemp(supportDir, id)
	if err != nil || folder != filepath.Join(supportDir, "hires", id, "tmp") {
		t.Fatalf("made %q (%v)", folder, err)
	}
	if info, err := os.Lstat(folder); err != nil || !info.IsDir() || modes && info.Mode().Perm() != 0o700 {
		t.Fatalf("its temp folder: %v %v", info, err)
	}
	writeFile(t, filepath.Join(folder, "claude-"+strconv.Itoa(os.Getuid()), "p", "s", "tasks", "b1.output"), "kept")
	if modes {
		if err := os.Chmod(folder, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if again, err := makeDeskTemp(supportDir, id); err != nil || again != folder {
		t.Fatalf("again: %q (%v)", again, err)
	}
	if info, _ := os.Lstat(folder); modes && info.Mode().Perm() != 0o700 {
		t.Errorf("not made 0700 again: %v", info.Mode())
	}
	if _, err := os.Stat(filepath.Join(folder, "claude-"+strconv.Itoa(os.Getuid()), "p", "s", "tasks", "b1.output")); err != nil {
		t.Errorf("what it kept there went: %v", err)
	}

	// A link planted at its name (to another desk's folder, or the shared one) refuses the start, and nothing is done
	// through it: the folder it leads to keeps its mode.
	elsewhere := filepath.Join(t.TempDir(), "elsewhere")
	if err := os.Mkdir(elsewhere, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(folder); err != nil {
		t.Fatal(err)
	}
	links := true
	if err := os.Symlink(elsewhere, folder); err != nil {
		if modes {
			t.Fatal(err)
		}
		links = false
		t.Logf("no link made here (%v): the link steps are left out", err)
	}
	if links {
		if got, err := makeDeskTemp(supportDir, id); err != errDeskTemp || got != "" {
			t.Errorf("a planted link: %q (%v)", got, err)
		}
		if info, err := os.Lstat(folder); err != nil || info.Mode().Type() != os.ModeSymlink {
			t.Errorf("the link isn't as it was: %v %v", info, err)
		}
		if info, _ := os.Stat(elsewhere); modes && info.Mode().Perm() != 0o755 {
			t.Errorf("the folder the link leads to was changed: %v", info.Mode())
		}
		// Taken away, the link goes as a link, never what it leads to.
		writeFile(t, filepath.Join(elsewhere, "kept"), "x")
		removeDeskTemp(supportDir, id)
		if _, err := os.Lstat(folder); !os.IsNotExist(err) {
			t.Errorf("the link stayed: %v", err)
		}
		if _, err := os.Stat(filepath.Join(elsewhere, "kept")); err != nil {
			t.Errorf("removing it followed the link: %v", err)
		}
	}
	// A file at its name, an id that isn't one name, and a desk with no folder of its own.
	writeFile(t, folder, "not a folder")
	if _, err := makeDeskTemp(supportDir, id); err != errDeskTemp {
		t.Errorf("a file at its name: %v", err)
	}
	for _, bad := range []string{"", "..", "a/b", "nofolder"} {
		if _, err := makeDeskTemp(supportDir, bad); err != errDeskTemp {
			t.Errorf("%q: %v", bad, err)
		}
	}
	if _, err := os.Lstat(filepath.Join(supportDir, "hires", "nofolder")); !os.IsNotExist(err) {
		t.Errorf("a desk's own folder was made for it: %v", err)
	}

	// RT126CLAUDETMP O4: a link at hires/<id> itself, as a desk that ran unsandboxed could make one to another desk's
	// folder, is never followed: the make is refused, and the removal leaves the other desk's temp folder as it is.
	if !links {
		return
	}
	other := filepath.Join(supportDir, "hires", "other")
	writeFile(t, filepath.Join(other, sandbox.OwnTempName, "claude-0", "p", "s", "scratchpad", "notes"), "another desk's")
	const linked = "d1linked"
	if err := os.Symlink(other, hireFolder(supportDir, linked)); err != nil {
		t.Fatal(err)
	}
	if got, err := makeDeskTemp(supportDir, linked); err != errDeskTemp || got != "" {
		t.Errorf("through a link at its own folder: %q (%v)", got, err)
	}
	removeDeskTemp(supportDir, linked)
	if _, err := os.Stat(filepath.Join(other, sandbox.OwnTempName, "claude-0", "p", "s", "scratchpad", "notes")); err != nil {
		t.Errorf("the removal went through a link at its own folder: %v", err)
	}
}

// RT126CLAUDETMP B1: the start's link check passes over every desk's own temp folder, another desk's and its own, as
// it passes over a GM's workspace: a desk starts beside scratch trees bigger than the check looks through. Without the
// pass-over, another desk's scratchpad refuses every start, in words naming a file in it. A second name of the setup
// key planted there by a process outside any sandbox is still found where the key's own name is walked.
func TestTheLinkCheckPassesOverEveryDesksOwnTempFolder(t *testing.T) {
	tr := newLinkTree(t)
	pl, pol := tr.places(), tr.policy(t)
	another := filepath.Join(tr.support, "hires", "h2", sandbox.OwnTempName)
	tree := filepath.Join(another, "claude-501", "-p", "s", "scratchpad", "tree")
	for i := range 1200 {
		writeFile(t, filepath.Join(tree, strconv.Itoa(i)), "standin")
	}
	was := linkCheckMost
	linkCheckMost = 1000
	t.Cleanup(func() { linkCheckMost = was })
	if _, err := checkLinks(pol, pl); err != nil {
		t.Fatalf("another desk's temp folder refused the start: %v", err)
	}
	// Its own, the same tree moved there.
	own := filepath.Join(tr.own, sandbox.OwnTempName)
	if err := os.Rename(another, own); err != nil {
		t.Fatal(err)
	}
	if _, err := checkLinks(pol, pl); err != nil {
		t.Fatalf("its own temp folder refused the start: %v", err)
	}
	if err := os.Rename(own, another); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" { // Windows tells a file's links only of an open file: checkLinks' own rows
		key := filepath.Join(another, "claude-501", "-p", "s", "scratchpad", "key")
		if err := os.Link(filepath.Join(tr.support, "setup-key"), key); err != nil {
			t.Fatal(err)
		}
		if _, err := checkLinks(pol, pl); err == nil || strings.Contains(err.Error(), "more than") {
			t.Errorf("the key's second name in a desk's temp folder: %v", err)
		}
		if err := os.Remove(key); err != nil {
			t.Fatal(err)
		}
	}
	// The pass-over is the reason: the same tree one name off, which the walk doesn't pass over, refuses the start.
	if err := os.Rename(another, filepath.Join(tr.support, "hires", "h2", "tmpx")); err != nil {
		t.Fatal(err)
	}
	if _, err := checkLinks(pol, pl); err == nil || !strings.Contains(err.Error(), "more than 1000") || !strings.Contains(err.Error(), "scratchpad") {
		t.Errorf("one name off: %v", err)
	}
}

// The pass-over is a desk's own temp folder in a support folder, the core's or another, and nothing else: not the
// desk's own folder, a folder inside the temp folder walked from elsewhere, a folder named tmp one level off or beside
// the hires, nor one whose desk's name isn't one name.
func TestTheLinkCheckPassesOverADesksTempFolderAlone(t *testing.T) {
	base := t.TempDir()
	support, other := filepath.Join(base, "support"), filepath.Join(base, "test-copy")
	for _, c := range []struct {
		folder string
		want   bool
	}{
		{deskTempFolder(support, "h2"), true}, {deskTempFolder(other, "h2"), true}, {deskTempFolder(support, "gm1"), true},
		{filepath.Join(support, "hires", "h2"), false}, {filepath.Join(deskTempFolder(support, "h2"), "claude-501"), false},
		{filepath.Join(support, "hires", "h2", "x", "tmp"), false}, {filepath.Join(support, "tmp"), false},
		{filepath.Join(support, "hires", "tmp"), false}, {filepath.Join(support, "hires", "..", "tmp"), false},
		{filepath.Join(support, "hires", "h2", "tmp2"), false}, {filepath.Join(base, "elsewhere", "hires", "h2", "tmp"), false},
	} {
		if got := deskTempSkipped([]string{support, other, ""}, c.folder); got != c.want {
			t.Errorf("%s: %v, want %v", c.folder, got, c.want)
		}
	}
}

// RT126CLAUDETMP O2: the core's start takes away the own temp folder of every desk that is gone (fired, or not on the
// registry at all), and keeps a working desk's, a failed one's and a plain hire's (its launcher's to take away). A
// registry that can't be read sweeps nothing, and neither does a link where a desk's folder should be. A new deck
// sweeps as it starts.
func TestTheCoreStartTakesAwayTheTempFoldersOfDesksThatAreGone(t *testing.T) {
	isolate(t)
	plant := func(id string) {
		writeFile(t, filepath.Join(deskTempFolder(supportDir, id), "claude-501", "p", "s", "tasks", "b1.output"), "standin")
	}
	ids := map[string]bool{"live1": true, "fired2": false, "failed3": true, "unknown4": false, "plain-0123456789ab": true}
	for id := range ids {
		plant(id)
	}
	elsewhere := filepath.Join(t.TempDir(), "elsewhere")
	writeFile(t, filepath.Join(elsewhere, sandbox.OwnTempName, "kept"), "x")
	linkMade := os.Symlink(elsewhere, hireFolder(supportDir, "linked5")) == nil
	registry := `{"version":1,"hires":[` +
		`{"id":"live1","name":"A","folder":"/w","role":"janitor","state":"working"},` +
		`{"id":"fired2","name":"B","folder":"/w","role":"janitor","state":"fired"},` +
		`{"id":"failed3","name":"C","folder":"/w","role":"janitor","state":"failed"}]}`
	if err := writeRegistryFile(registryPath(), []byte(registry), 0o600); err != nil {
		t.Fatal(err)
	}
	sweepDeskTemps(supportDir)
	for id, kept := range ids {
		if _, err := os.Lstat(deskTempFolder(supportDir, id)); (err == nil) != kept {
			t.Errorf("%s: kept %v, want %v", id, err == nil, kept)
		}
		if _, err := os.Stat(hireFolder(supportDir, id)); err != nil {
			t.Errorf("%s: its own folder went: %v", id, err)
		}
	}
	if _, err := os.Stat(filepath.Join(elsewhere, sandbox.OwnTempName, "kept")); linkMade && err != nil {
		t.Errorf("the sweep went through a link: %v", err)
	}

	// A registry that can't be read names no desk: nothing is swept.
	plant("unknown4")
	if err := writeRegistryFile(registryPath(), []byte("{not a registry"), 0o600); err != nil {
		t.Fatal(err)
	}
	sweepDeskTemps(supportDir)
	if _, err := os.Lstat(deskTempFolder(supportDir, "unknown4")); err != nil {
		t.Errorf("a broken registry swept: %v", err)
	}

	// A new deck sweeps as it starts.
	if err := writeRegistryFile(registryPath(), []byte(registry), 0o600); err != nil {
		t.Fatal(err)
	}
	deskTempsSwept = true
	startDeck(t)
	if _, err := os.Lstat(deskTempFolder(supportDir, "unknown4")); !os.IsNotExist(err) {
		t.Errorf("a new deck kept a gone desk's temp folder: %v", err)
	}
	if _, err := os.Lstat(deskTempFolder(supportDir, "live1")); err != nil {
		t.Errorf("a new deck took a working desk's temp folder: %v", err)
	}
}
