package desktop

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/Sauzze/smolcorp/internal/sandbox"
)

// FXSTARTBELOW (RT126IMG2CR1 N1, O1, O2), the scan's side, with stand-ins in the test's own folders: an engine hire
// into <repo>/sub with a worktree starts in <tree>/sub. Its profile holds that folder (the sandbox's rows); and the
// scan reads its project settings only while it is the very folder the hire's start kept: renamed, replaced by an
// empty folder or by a link, it can't be read, and images are refused (fail closed), never taken as "moves nothing".

const (
	startCantRead = "Smolcorp can't read this project's settings, so it can't tell where Claude Code keeps images."
	startMoves    = "This project's settings move Claude Code's temporary folder, so Smolcorp can't keep images sent to this session to itself."
)

func TestTheSettingsScanReadsOnlyTheFolderAHireStartedInBelowItsTree(t *testing.T) {
	d, f := stageDeck(t)
	base := physical(homeDir)
	repo, tree := filepath.Join(base, "work", "api"), filepath.Join(base, "work", "api-hires", "ada")
	sub, aside := filepath.Join(tree, "sub"), filepath.Join(tree, "sub2")
	must0(t, os.MkdirAll(filepath.Join(repo, "sub"), 0o700))
	must0(t, os.MkdirAll(sub, 0o700))
	sandboxedHireDesk(t, d, "hire01", true)
	ada := Hire{ID: "hire01", Name: "ada", Folder: keptPath(filepath.Join(repo, "sub")), Worktree: keptPath(tree), Repo: repo,
		State: "working", Sandboxed: true}
	stagingRegistry(t, ada)
	if start, err := ada.checkedStart(); err != nil || start != sub {
		t.Fatalf("ada starts in %q (%v), want %s", start, err, sub)
	}
	card := func(what, want string) {
		t.Helper()
		if photo := takerCard(d); photo.Why != want || photo.OK != (want == "") {
			t.Errorf("%s: %+v, want %q", what, photo, want)
		}
	}
	// A start that kept no folder (one from before, or a write that failed): its settings can't be told.
	card("no start kept", startCantRead)
	keepStartID(ada.ID, []string{sub})
	card("its start kept", "")
	settings := filepath.Join(sub, ".claude", "settings.json")
	writeJSONFile(t, settings, `{"env":{"CLAUDE_CODE_TMPDIR":"/x"}}`)
	card("its start folder moves the temp folder", startMoves)

	// RT126IMG2CR1 N1's three: renamed, replaced by an empty folder, replaced by a link. Each refused, at the card and
	// at staging.
	must0(t, os.Rename(sub, aside))
	card("renamed", startCantRead)
	refusedOnStaging(t, d, f, startCantRead)
	must0(t, os.Mkdir(sub, 0o700))
	card("replaced by an empty folder", startCantRead)
	must0(t, os.Remove(sub))
	must0(t, os.Symlink(aside, sub))
	card("replaced by a link to itself", startCantRead)
	must0(t, os.Remove(sub))
	// O1: a link that leads anywhere else is never followed to a folder there either.
	elsewhere := filepath.Join(base, "elsewhere")
	must0(t, os.MkdirAll(elsewhere, 0o700))
	must0(t, os.Symlink(elsewhere, sub))
	card("replaced by a link elsewhere", startCantRead)
	must0(t, os.Remove(sub))
	// The very folder back: read again, and its key seen.
	must0(t, os.Rename(aside, sub))
	card("the very folder back", startMoves)
	must0(t, os.Remove(settings))
	card("the key gone", "")

	// Two folders down, its folder put aside and a link to it made in its place: the very folder at the end, but a
	// link on its way, so not the folder it started in by its path.
	deep := filepath.Join(sub, "deep")
	must0(t, os.MkdirAll(deep, 0o700))
	must0(t, os.MkdirAll(filepath.Join(repo, "sub", "deep"), 0o700))
	inDeep := ada
	inDeep.Folder = keptPath(filepath.Join(repo, "sub", "deep"))
	stagingRegistry(t, inDeep)
	keepStartID(ada.ID, []string{deep})
	card("two folders down", "")
	must0(t, os.Rename(sub, aside))
	must0(t, os.Symlink("sub2", sub))
	card("a link on its way", startCantRead)
	must0(t, os.Remove(sub))
	must0(t, os.Rename(aside, sub))
	card("two folders down, back", "")
	stagingRegistry(t, ada)

	// A start that keeps none (it starts at its tree) takes the file away: this row's start below is unknown again.
	keepStartID(ada.ID, nil)
	card("a later start kept none", startCantRead)
	keepStartID(ada.ID, nil) // none there: fine

	// A hire that starts at its tree reads its tree up, with nothing kept.
	atTree := ada
	atTree.Folder = keptPath(repo)
	stagingRegistry(t, atTree)
	card("a hire at its tree", "")
	writeJSONFile(t, filepath.Join(tree, ".claude", "settings.local.json"), `{"env":{"CLAUDE_CODE_TMPDIR":"/x"}}`)
	card("a hire at its tree, its local settings", startMoves)
	must0(t, os.Remove(filepath.Join(tree, ".claude", "settings.local.json")))

	// O2 (mutant M7): a hire whose worktree no longer resolves to itself can't be read: fail closed, never skipped.
	link := filepath.Join(base, "work", "tree-link")
	must0(t, os.Symlink(tree, link))
	moved := atTree
	moved.Worktree = keptPath(link)
	stagingRegistry(t, moved)
	if _, err := moved.checkedStart(); err == nil {
		t.Fatal("a worktree reached through a link was taken")
	}
	card("its worktree no longer itself", startCantRead)
}

// The source rows: a desk hired into <repo>/sub with a worktree has its Places hold <tree>/sub, by name and, when a
// link in the repo leads elsewhere in its tree, as that resolves; one at its tree, or with no worktree, none. Its
// start keeps where it starts before its profile is written (prepareProfile), and a start with none takes it away.
func TestADeskHiredBelowItsRepoHoldsAndKeepsWhereItStarts(t *testing.T) {
	isolate(t)
	base := physical(t.TempDir())
	repo, tree := filepath.Join(base, "api"), filepath.Join(base, "api-hires", "ada")
	for _, dir := range []string{filepath.Join(tree, "sub"), filepath.Join(tree, "real", "deep"), filepath.Join(repo, "sub")} {
		must0(t, os.MkdirAll(dir, 0o700))
	}
	must0(t, os.Symlink(filepath.Join("real", "deep"), filepath.Join(tree, "linked")))
	for _, c := range []struct {
		folder, tree string
		want         []string
	}{
		{filepath.Join(repo, "sub"), tree, []string{filepath.Join(tree, "sub")}},
		{filepath.Join(repo, "linked"), tree, []string{filepath.Join(tree, "linked"), filepath.Join(tree, "real", "deep")}},
		{repo, tree, nil},
		{filepath.Join(repo, "sub"), "", nil},
		{filepath.Join(base, "other", "sub"), tree, nil},
	} {
		h := Hire{ID: "h1", Folder: keptPath(c.folder), Worktree: keptPath(c.tree), Repo: repo}
		if got := deskStartsBelow(deskAtOf(h, "", nil, engineOptions{}), tree); !slices.Equal(got, c.want) {
			t.Errorf("hired into %s, tree %q: %q, want %q", c.folder, c.tree, got, c.want)
		}
	}

	// …and as a start makes its Places, from a real worktree of a stand-in repo (deskPlaces).
	real, made := filepath.Join(base, "lib"), filepath.Join(base, "lib-hires", "ada")
	gitRepoCmd(t, base, "init", "-q", "-b", "main", real)
	must0(t, os.MkdirAll(filepath.Join(real, "sub"), 0o700))
	must0(t, os.WriteFile(filepath.Join(real, "sub", "a.md"), []byte("a"), 0o600))
	gitRepoCmd(t, real, "add", "-A")
	gitRepoCmd(t, real, "commit", "-q", "-m", "a")
	gitRepoCmd(t, real, "worktree", "add", "-q", "-b", "hire/ada", made)
	for folder, want := range map[string][]string{filepath.Join(real, "sub"): {filepath.Join(made, "sub")}, real: nil} {
		h := Hire{ID: "abcdef123456", Role: "janitor", Folder: keptPath(folder), Worktree: keptPath(made), Repo: real}
		pl, err := deskPlaces(deskAtOf(h, deskSocketPath(h.ID, testCopyPort()), nil, engineOptions{Git: runGit}))
		if err != nil || !slices.Equal(pl.Starts, want) {
			t.Errorf("hired into %s, its Places' Starts: %q (%v), want %q", folder, pl.Starts, err, want)
		}
	}

	sockets := filepath.Join(base, "k")
	must0(t, os.MkdirAll(filepath.Join(sockets, "h1"), 0o700))
	pl := sandbox.Places{GOOS: "darwin", Home: base, Support: physical(supportDir), OwnID: "h1", Root: tree,
		Starts: []string{filepath.Join(tree, "sub")}, DeskStart: filepath.Join(physical(supportDir), "desk-start"),
		SocketParent: sockets, OwnSockets: filepath.Join(sockets, "h1"), ClaudeTemps: []string{filepath.Join(base, "ptmp")}}
	policy, err := sandbox.New(pl)
	if err != nil {
		t.Fatal(err)
	}
	must0(t, os.MkdirAll(hireFolder(supportDir, "h1"), 0o700))
	s := &deskSandbox{at: deskAt{ID: "h1"}, places: pl, policy: policy}
	profile := filepath.Join(hireFolder(supportDir, "h1"), "sandbox.sb")
	must0(t, s.prepareProfile(profile, sandbox.Services{OwnSocket: filepath.Join(sockets, "h1", "s")}))
	kept, err := os.ReadFile(filepath.Join(hireFolder(supportDir, "h1"), startIDName))
	if want := folderIdentity(filepath.Join(tree, "sub")) + "\n"; err != nil || string(kept) != want || want == "\n" {
		t.Errorf("its start kept %q (%v), want %q", kept, err, want)
	}
	if gen, ok := deskProfileGeneration(supportDir, "h1"); !ok || gen != sandbox.ProfileGenStartBelow {
		t.Errorf("its profile's generation: %d %v", gen, ok)
	}
	s.places.Starts = nil
	must0(t, s.prepareProfile(profile, sandbox.Services{OwnSocket: filepath.Join(sockets, "h1", "s")}))
	if _, err := os.Lstat(filepath.Join(hireFolder(supportDir, "h1"), startIDName)); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("a start with none left its file: %v", err)
	}
}

// FXSTARTBELOWR1 (RT126STARTBELOW O1, O2): an image feature never stops a hire from starting. A start whose folder's
// identity can't be written goes on, with no identity left behind (not even an earlier start's), so the scan refuses
// images for that desk in its own words; and a temp file a crash left before is cleared, so the write still succeeds.
func TestADeskStartsWhenWhereItStartsCantBeKept(t *testing.T) {
	d, f := stageDeck(t)
	base := physical(homeDir)
	repo, tree := filepath.Join(base, "work", "api"), filepath.Join(base, "work", "api-hires", "ada")
	sub := filepath.Join(tree, "sub")
	must0(t, os.MkdirAll(filepath.Join(repo, "sub"), 0o700))
	must0(t, os.MkdirAll(sub, 0o700))
	sandboxedHireDesk(t, d, "hire01", true)
	ada := Hire{ID: "hire01", Name: "ada", Folder: keptPath(filepath.Join(repo, "sub")), Worktree: keptPath(tree), Repo: repo,
		State: "working", Sandboxed: true}
	stagingRegistry(t, ada)
	card := func(what, want string) {
		t.Helper()
		if photo := takerCard(d); photo.Why != want || photo.OK != (want == "") {
			t.Errorf("%s: %+v, want %q", what, photo, want)
		}
	}

	sockets := filepath.Join(base, "k")
	must0(t, os.MkdirAll(filepath.Join(sockets, ada.ID), 0o700))
	pl := sandbox.Places{GOOS: "darwin", Home: base, Support: physical(supportDir), OwnID: ada.ID, Root: tree,
		Starts: []string{sub}, DeskStart: filepath.Join(physical(supportDir), "desk-start"),
		SocketParent: sockets, OwnSockets: filepath.Join(sockets, ada.ID), ClaudeTemps: []string{filepath.Join(base, "ptmp")}}
	policy, err := sandbox.New(pl)
	if err != nil {
		t.Fatal(err)
	}
	own := hireFolder(supportDir, ada.ID)
	must0(t, os.MkdirAll(own, 0o700))
	s := &deskSandbox{at: deskAt{ID: ada.ID}, places: pl, policy: policy}
	profile, kept, temp := filepath.Join(own, "sandbox.sb"), filepath.Join(own, startIDName), filepath.Join(own, startIDName+".new")
	start := func(what string) {
		t.Helper()
		must0(t, os.Remove(profile)) // the profile is this start's
		if err := s.prepareProfile(profile, sandbox.Services{OwnSocket: filepath.Join(sockets, ada.ID, "s")}); err != nil {
			t.Fatalf("%s: the desk didn't start: %v", what, err)
		}
		if gen, ok := deskProfileGeneration(supportDir, ada.ID); !ok || gen != sandbox.ProfileGenStartBelow {
			t.Errorf("%s: its profile's generation: %d %v", what, gen, ok)
		}
	}
	must0(t, os.WriteFile(profile, nil, 0o600))

	// A temp file a crash left between its create and its rename: cleared, and the start keeps its folder.
	must0(t, os.WriteFile(temp, []byte("half"), 0o600))
	start("a crash's leftover")
	if got, err := os.ReadFile(kept); err != nil || string(got) != folderIdentity(sub)+"\n" {
		t.Errorf("after a crash's leftover, its start kept %q (%v)", got, err)
	}
	if _, err := os.Lstat(temp); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the leftover stays: %v", err)
	}
	card("a crash's leftover", "")

	// An identity it can't write (here a temp name the core can't clear, so its create fails): the desk starts all
	// the same, and the identity an earlier start kept, of this very folder, is gone with it: no images, in the scan's
	// words, never a "yes" from a file this start didn't write (unless that removal fails too, which is only logged).
	must0(t, os.MkdirAll(filepath.Join(temp, "x"), 0o700))
	start("an identity it can't write")
	if _, err := os.Lstat(kept); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("a start that kept nothing left %s: %v", startIDName, err)
	}
	card("an identity it can't write", startCantRead)
	refusedOnStaging(t, d, f, startCantRead)

	// Once it can be written again, the next start keeps it.
	must0(t, os.RemoveAll(temp))
	start("written again")
	card("written again", "")
}
