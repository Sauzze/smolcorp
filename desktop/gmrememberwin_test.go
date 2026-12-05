package desktop

import (
	"encoding/json"
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/zalando/go-keyring"
)

// "Remember this General Manager" on Windows (gmrememberwin.go, RMB-WIN), on every computer: what Windows says of
// the asker is stood in (a fake process table, command line, image path, disk and file hasher), and so is Credential
// Manager (a fake keyring). gmrememberwin_windows_test.go runs the real calls on the Windows CI.

// The made-up install the rows read: Smolcorp's own program, and smolcorp-cli.exe beside it.
const (
	winOwn     = `C:\Users\ada\AppData\Local\Smolcorp\Smolcorp.exe`
	winCLI     = `C:\Users\ada\AppData\Local\Smolcorp\smolcorp-cli.exe`
	winCLISum  = "1111111111111111111111111111111111111111111111111111111111111111"
	winOwnSum  = "2222222222222222222222222222222222222222222222222222222222222222"
	winNextSum = "3333333333333333333333333333333333333333333333333333333333333333"
)

// winAsker is what a stand-in Windows says of the asking process: pid 4242, started from pwsh (4000) in Windows
// Terminal (3000), running smolcorp-cli.exe with line.
type winAsker struct {
	mu      sync.Mutex
	line    string
	lineOK  bool
	image   string
	own     string
	started int64
	list    map[uint32]listedProc
	same    bool
	hashes  map[string]string // the file hasher's answers, by path
	builds  map[string]string // the build this run counts as its own, by path
	files   map[string]string // which file each spelling names on the stand-in disk (its volume and index), by path
}

func newWinAsker() *winAsker {
	return &winAsker{line: `"` + winCLI + `" gm login -- claude --resume ` + rmbID + ` --model opus`, lineOK: true, image: winCLI, own: winOwn, started: 5000,
		list: map[uint32]listedProc{4242: {name: "smolcorp-cli.exe", created: 5000, parent: 4000},
			4000: {name: "pwsh.exe", created: 4000, parent: 3000}, 3000: {name: "WindowsTerminal.exe", created: 3000, parent: 2000}},
		same: true, hashes: map[string]string{winCLI: winCLISum, winOwn: winOwnSum}, builds: map[string]string{winCLI: winCLISum, winOwn: winOwnSum},
		files: map[string]string{winCLI: "the CLI", winOwn: "Smolcorp"}}
}

func (w *winAsker) set(change func(*winAsker)) {
	w.mu.Lock()
	defer w.mu.Unlock()
	change(w)
}

func (w *winAsker) look() askerWinLook {
	w.mu.Lock()
	defer w.mu.Unlock()
	line, lineOK, image, own, started, same := w.line, w.lineOK, w.image, w.own, w.started, w.same
	list, hashes, builds, files := w.list, w.hashes, w.builds, w.files
	answer := func(m map[string]string) func(string) (string, bool) {
		return func(path string) (string, bool) { sum, ok := m[path]; return sum, ok }
	}
	// A spelling the disk holds no file for can't be read: never the same file as another.
	sameFile := func(a, b string) bool {
		first, ok := files[a]
		second, read := files[b]
		return ok && read && first == second
	}
	return askerWinLook{pid: 4242, started: func() int64 { return started }, commandLine: func() (string, bool) { return line, lineOK },
		image: func() string { return image }, processes: func() map[uint32]listedProc { return list }, same: func() bool { return same },
		own: own, sameFile: sameFile, hash: answer(hashes), build: answer(builds)}
}

// winClaims is what the real client says of itself for that login.
func winClaims() askClaims {
	return askClaims{given: true, argv: []string{"claude", "--resume", rmbID, "--model", "opus"}, folder: `C:\work\wonder`,
		resume: rmbID, configDir: `C:\Users\ada\.claude-ada`}
}

// winCommandLines are command lines, and the command each `gm login` starts, as Go's runtime splits the line into the
// smolcorp program's os.Args and the login's own gm.LoginCommand parses them; nil where nothing is read. The Windows CI
// checks goArgs against the os.Args Go gives a program started with each line (gmrememberwin_windows_test.go).
var winCommandLines = []struct {
	name, line string
	want       []string
}{
	{"plain", `smolcorp gm login -- claude --resume ` + rmbID + ` --model opus`, []string{"claude", "--resume", rmbID, "--model", "opus"}},
	{"its program's path in quotes, with spaces", `"C:\Program Files\Smolcorp\smolcorp-cli.exe" gm login -- claude --resume ` + rmbID,
		[]string{"claude", "--resume", rmbID}},
	{"a word with spaces in quotes", `smolcorp gm login -- claude --resume ` + rmbID + ` --append-system-prompt "be brief, please"`,
		[]string{"claude", "--resume", rmbID, "--append-system-prompt", "be brief, please"}},
	{"backslashes before no quote", `smolcorp gm login -- claude --resume ` + rmbID + ` --add-dir C:\work\a\b\`,
		[]string{"claude", "--resume", rmbID, "--add-dir", `C:\work\a\b\`}},
	{"a quote behind a backslash", `smolcorp gm login -- claude --resume ` + rmbID + ` --name "a \"quoted\" word"`,
		[]string{"claude", "--resume", rmbID, "--name", `a "quoted" word`}},
	{"two backslashes before a closing quote", `smolcorp gm login -- claude --resume ` + rmbID + ` --add-dir "C:\work\dir\\"`,
		[]string{"claude", "--resume", rmbID, "--add-dir", `C:\work\dir\`}},
	{"three backslashes and a quote", `smolcorp gm login -- claude --resume ` + rmbID + ` --name a\\\"b`,
		[]string{"claude", "--resume", rmbID, "--name", `a\"b`}},
	{"runs of quotes", `smolcorp gm login -- claude --resume ` + rmbID + ` --name "say ""hi"""`,
		[]string{"claude", "--resume", rmbID, "--name", `say "hi"`}},
	{"--tmux and its session", `smolcorp gm login --tmux gm -- claude --resume ` + rmbID, []string{"claude", "--resume", rmbID}},
	{"tabs and runs of spaces", "smolcorp\tgm  login --  claude\t--resume " + rmbID + "   ", []string{"claude", "--resume", rmbID}},
	// The login's own rule (gm.LoginCommand, RTRMBCLI N2): -- may be left out, and a second -- is the command's.
	{"no --", `smolcorp gm login claude --resume ` + rmbID, []string{"claude", "--resume", rmbID}},
	{"--tmux and no --", `smolcorp gm login --tmux gm claude -r ` + rmbID, []string{"claude", "-r", rmbID}},
	{"a second -- is the command's", `smolcorp gm login claude --x -- claude --resume ` + rmbID,
		[]string{"claude", "--x", "--", "claude", "--resume", rmbID}},
	{"nothing after --: claude", `smolcorp gm login --`, []string{"claude"}},
	{"nothing at all: claude", `smolcorp gm login`, []string{"claude"}},
	{"--tmux with no session", `smolcorp gm login --tmux -- claude --resume ` + rmbID, nil},
	{"an option first after --", `smolcorp gm login -- --resume ` + rmbID, nil},
	{"an option first", `smolcorp gm login --resume ` + rmbID, nil},
	{"two --", `smolcorp gm login -- -- claude --resume ` + rmbID, nil},
	{"another command", `smolcorp gm team -- claude --resume ` + rmbID, nil},
	{"too few words", `smolcorp gm`, nil},
	// Go reads the program's quoted name and the word after it as one, so its subcommand is "login", not gm's.
	{"the program's quoted name runs into a word", `"C:\Smolcorp\smolcorp-cli.exe"gm login -- claude --resume ` + rmbID, nil},
	// Where CommandLineToArgvW would split otherwise, the words are still Go's, which the client runs with (O5).
	{"a run of quotes Go and Windows count apart", `smolcorp gm login -- claude --resume ` + rmbID + ` --name "a""b c"`,
		[]string{"claude", "--resume", rmbID, "--name", `a"b`, "c"}},
	{"an empty line", ``, nil},
}

// The reader: the command `gm login` starts, byte for byte as the client's own argv (quotes, backslashes, --tmux,
// spaces, no --), or nothing: read false for any other shape, or a line that can't be read. What it reads beside: no sandbox, said; the folder and Claude folder as the asker's own word.
func TestTheWindowsReaderReadsTheLoginsCommandByteForByte(t *testing.T) {
	for _, row := range winCommandLines {
		asker := newWinAsker()
		asker.line = row.line
		f := askerFactsFrom(asker.look(), winClaims())
		if row.want == nil {
			if f.read || f.argv != nil {
				t.Errorf("%s: read %v, argv %q", row.name, f.read, f.argv)
			}
			continue
		}
		if !f.read || !slices.Equal(f.argv, row.want) {
			t.Errorf("%s: read %v, argv %q, want %q", row.name, f.read, f.argv, row.want)
		}
	}
	asker := newWinAsker()
	asker.lineOK = false
	if f := askerFactsFrom(asker.look(), winClaims()); f.read {
		t.Errorf("a command line Windows wouldn't give: read %+v", f)
	}
	f := askerFactsFrom(newWinAsker().look(), winClaims())
	if !f.read || f.sandbox != sandboxOutside || f.folder != `C:\work\wonder` || f.configDir != `C:\Users\ada\.claude-ada` ||
		f.cli != winCLI+cliMark+winCLISum || f.parents != parentsNoDesk {
		t.Errorf("the owner's login read %+v", f)
	}
	if why := rememberWhyNot(askGM, f, winClaims()); why != "" {
		t.Errorf("the owner's own login can't be remembered: %s", why)
	}
	if f := askerFactsFrom(newWinAsker().look(), askClaims{}); f.folder != "" || rememberWhyNot(askGM, f, askClaims{}) == "" {
		t.Errorf("with no claims, the folder is %q", f.folder)
	}
}

// Which smolcorp program asked: smolcorp-cli.exe beside Smolcorp's own program, or that one itself (a copy built by
// hand), the very file however Windows spells it (an 8.3 short name, a junction, capitals), named in Smolcorp's
// spelling, whose SHA-256 is the build this run counts as its own. Another program, another file named the same (a
// copy, another folder's, another file but for its capitals), another build or a file that can't be read is none: a
// click, and Remember not offered.
func TestTheWindowsReaderKnowsOnlySmolcorpsOwnProgram(t *testing.T) {
	const (
		short    = `C:\Users\ADALOV~1\AppData\Local\Smolcorp\SMOLCO~1.EXE`
		junction = `C:\Users\ada\linked\smolcorp-cli.exe`
		copied   = `C:\Users\ada\copy\smolcorp-cli-copy.exe`
	)
	rows := []struct {
		name   string
		change func(*winAsker)
		want   string
	}{
		{"smolcorp-cli.exe beside Smolcorp", func(*winAsker) {}, winCLI + cliMark + winCLISum},
		{"the same, spelled in capitals", func(w *winAsker) { w.image = strings.ToUpper(winCLI); w.files[w.image] = "the CLI" },
			winCLI + cliMark + winCLISum},
		{"the same, by its 8.3 short name", func(w *winAsker) { w.image = short; w.files[short] = "the CLI" }, winCLI + cliMark + winCLISum},
		{"the same, through a junction to its folder", func(w *winAsker) { w.image = junction; w.files[junction] = "the CLI" },
			winCLI + cliMark + winCLISum},
		{"Smolcorp's own program", func(w *winAsker) { w.image = winOwn }, winOwn + cliMark + winOwnSum},
		{"Smolcorp's own program, by its 8.3 short name", func(w *winAsker) {
			w.image = `C:\Users\ADALOV~1\AppData\Local\Smolcorp\SMOLCO~2.EXE`
			w.files[w.image] = "Smolcorp"
		}, winOwn + cliMark + winOwnSum},
		{"another program (a script's)", func(w *winAsker) {
			w.image = `C:\Program Files\PowerShell\7\pwsh.exe`
			w.files[w.image] = "pwsh"
		}, ""},
		{"smolcorp-cli.exe in another folder", func(w *winAsker) {
			w.image = `C:\Users\ada\Downloads\smolcorp-cli.exe`
			w.files[w.image], w.hashes[w.image] = "a download", winCLISum
		}, ""},
		{"a copy of smolcorp-cli.exe, byte for byte, at another path", func(w *winAsker) {
			w.image = copied
			w.files[copied], w.hashes[copied], w.builds[copied] = "a copy", winCLISum, winCLISum
		}, ""},
		// In a folder that tells capitals apart, another file can be named as Smolcorp's but for them.
		{"another file beside it, named the same but for its capitals", func(w *winAsker) {
			w.image = strings.ToUpper(winCLI)
			w.files[w.image], w.hashes[w.image] = "another file", winCLISum
		}, ""},
		{"a program put in place of smolcorp-cli.exe", func(w *winAsker) { w.hashes[winCLI] = winNextSum }, ""},
		{"a file that can't be hashed", func(w *winAsker) { delete(w.hashes, winCLI) }, ""},
		{"a build that can't be told", func(w *winAsker) { delete(w.builds, winCLI) }, ""},
		{"an image Windows couldn't read", func(w *winAsker) { w.image = "" }, ""},
		// Deleted since it started, or a path this program may not open: the disk can't say which file it is.
		{"an image the disk can't read now", func(w *winAsker) { w.image = short }, ""},
		{"Smolcorp's own program unsaid", func(w *winAsker) { w.own = "" }, ""},
	}
	for _, row := range rows {
		asker := newWinAsker()
		row.change(asker)
		f := askerFactsFrom(asker.look(), winClaims())
		if f.cli != row.want {
			t.Errorf("%s: identity %q, want %q", row.name, f.cli, row.want)
		}
		if why := rememberWhyNot(askGM, f, winClaims()); (why == "") != (row.want != "") {
			t.Errorf("%s: why not %q", row.name, why)
		}
	}

	// Nothing is taken on a word it couldn't check: even a disk that called any two paths one file, and a hasher that
	// read anything as the build, give no identity to an image or a program of Smolcorp's that can't be said.
	anyFile := func(string, string) bool { return true }
	anyBuild := func(string) (string, bool) { return winCLISum, true }
	for _, pair := range [][2]string{{"", winOwn}, {winCLI, ""}, {"", ""}} {
		if got := cliIdentity(pair[0], pair[1], anyFile, anyBuild, anyBuild); got != "" {
			t.Errorf("image %q, Smolcorp's own %q: identity %q", pair[0], pair[1], got)
		}
	}
}

// What the disk says (sameFileAt), on this computer's own disk: the CLI by any way to it (a link to its folder, a
// hard link, its path spelt through a link Smolcorp's own spelling resolves) is the CLI; a copy of it byte for byte,
// one named the same in another folder, one named the same but for its capitals (where the folder tells them apart),
// a file deleted since, and a path this program may not open are not, even beside themselves. On Windows, the 8.3
// short name and a junction are checked on the disk itself (gmrememberwin_windows_test.go).
func TestTheWindowsReaderTellsFilesApartOnTheDisk(t *testing.T) {
	in := stageRememberInstall(t, t.TempDir())
	if got, want := in.identity(in.cli), in.cli+cliMark+in.cliSum; got != want {
		t.Fatalf("the CLI as Smolcorp spells it: identity %q, want %q", got, want)
	}
	if got, want := in.identity(in.own), in.own+cliMark+in.ownSum; got != want {
		t.Errorf("Smolcorp's own program: identity %q, want %q", got, want)
	}
	if spelt := filepath.Join(in.given, filepath.Base(in.cli)); spelt != in.cli {
		// The temp folder is spelt through a link here (on a Mac, /var is /private/var): the same file all the same.
		if got := in.identity(spelt); got != in.cli+cliMark+in.cliSum {
			t.Errorf("the CLI by the path it was made at, %s: identity %q", spelt, got)
		}
	}
	elsewhere := t.TempDir()
	write := func(path string, from string) {
		t.Helper()
		data, err := os.ReadFile(from)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, data, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	hardLink := filepath.Join(elsewhere, "hard-link.exe")
	if err := os.Link(in.cli, hardLink); err != nil {
		t.Fatal(err)
	}
	if got := in.identity(hardLink); got != in.cli+cliMark+in.cliSum {
		t.Errorf("a hard link to the CLI (the same file, the real program): identity %q", got)
	}
	linked := filepath.Join(elsewhere, "linked")
	if err := os.Symlink(in.folder, linked); err != nil {
		t.Logf("this computer won't make a link here (%v): on Windows the junction row stands for it", err)
	} else if got := in.identity(filepath.Join(linked, "smolcorp-cli.exe")); got != in.cli+cliMark+in.cliSum {
		t.Errorf("the CLI through a link to its folder: identity %q", got)
	}

	copied := filepath.Join(elsewhere, "smolcorp-cli-copy.exe")
	write(copied, in.cli)
	otherFolder := filepath.Join(elsewhere, "smolcorp-cli.exe")
	write(otherFolder, in.cli)
	for name, image := range map[string]string{"a copy byte for byte": copied, "a copy named the same in another folder": otherFolder} {
		if got := in.identity(image); got != "" {
			t.Errorf("%s, %s: identity %q", name, image, got)
		}
		if sameFileAt(image, in.cli) {
			t.Errorf("%s is the CLI to the disk", name)
		}
	}

	// Named the same but for its capitals, beside it: where the folder folds capitals (as Windows' and a Mac's do), it
	// is the CLI itself; where it tells them apart, it's another file.
	capitals := filepath.Join(in.folder, "SMOLCORP-CLI.EXE")
	if _, err := os.Stat(capitals); err == nil {
		t.Logf("this folder folds capitals: %s is the CLI itself", capitals)
		if got := in.identity(capitals); got != in.cli+cliMark+in.cliSum {
			t.Errorf("the CLI spelt in capitals: identity %q", got)
		}
	} else {
		write(capitals, in.cli)
		if got := in.identity(capitals); got != "" {
			t.Errorf("another file named the same but for its capitals: identity %q", got)
		}
	}

	// A file the disk can't read now is no file at all, not even the same as itself by name.
	gone := filepath.Join(elsewhere, "gone.exe")
	write(gone, in.cli)
	if err := os.Remove(gone); err != nil {
		t.Fatal(err)
	}
	if sameFileAt(gone, gone) || sameFileAt("", "") || in.identity(gone) != "" {
		t.Errorf("a file deleted since: the same as itself %v, identity %q", sameFileAt(gone, gone), in.identity(gone))
	}
	if denied, ok := unreadablePath(t, in.cli); ok {
		if sameFileAt(denied, denied) || in.identity(denied) != "" {
			t.Errorf("a path this program may not open, %s: the same as itself %v, identity %q", denied, sameFileAt(denied, denied), in.identity(denied))
		}
	}
	missing := stagedInstall{own: "", cli: in.cli}
	if got := missing.identity(in.cli); got != "" {
		t.Errorf("Smolcorp's own program unsaid: identity %q", got)
	}
}

// stagedInstall is a made-up install on this computer's disk: Smolcorp's own program and smolcorp-cli.exe beside it,
// in a folder with a long name, spelt as ownProgram spells its own (links resolved: on Windows, long names too), with
// the build this run counts as its own for each.
type stagedInstall struct {
	given, folder, own, cli, ownSum, cliSum string
}

// stageRememberInstall makes it in dir.
func stageRememberInstall(t *testing.T, dir string) stagedInstall {
	t.Helper()
	given := filepath.Join(dir, "Smolcorp install folder")
	if err := os.MkdirAll(given, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, text := range map[string]string{"Smolcorp.exe": "a stand-in for Smolcorp's own program\n",
		"smolcorp-cli.exe": "a stand-in for smolcorp-cli.exe\n"} {
		if err := os.WriteFile(filepath.Join(given, name), []byte(text), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	folder, err := filepath.EvalSymlinks(given)
	if err != nil {
		t.Fatal(err)
	}
	in := stagedInstall{given: given, folder: folder, own: filepath.Join(folder, "Smolcorp.exe"), cli: filepath.Join(folder, "smolcorp-cli.exe")}
	var ownRead, cliRead bool
	in.ownSum, ownRead = hashFileBounded(in.own)
	in.cliSum, cliRead = hashFileBounded(in.cli)
	if !ownRead || !cliRead {
		t.Fatal("the stand-in programs can't be hashed")
	}
	return in
}

// build is the build this run counts as its own, by Smolcorp's own spelling only, as ownBuild keeps it.
func (in stagedInstall) build(path string) (string, bool) {
	switch path {
	case in.own:
		return in.ownSum, in.own != ""
	case in.cli:
		return in.cliSum, true
	}
	return "", false
}

// identity is cliIdentity of image against the install, with the disk's own word on which file is which.
func (in stagedInstall) identity(image string) string {
	return cliIdentity(image, in.own, sameFileAt, hashFileBounded, in.build)
}

// The programs above the asker, by number and start time: read from one list, the asker's own entry being the
// process held, each started before the one it started. A list that can't be read, or doesn't hold the process held
// (its number given to another since), or a handle whose start can't be read, is unread: a click. Then the TCP row
// read again once all is read must still name it: the handle gone mid-read reads nothing.
func TestTheWindowsReaderWalksTheParentsOfTheProcessItHolds(t *testing.T) {
	f := askerFactsFrom(newWinAsker().look(), winClaims())
	if !slices.Equal(f.ancestors, []procStamp{{4000, 4000}, {3000, 3000}}) || f.parents != parentsNoDesk {
		t.Errorf("the owner's terminal: %v, %v", f.ancestors, f.parents)
	}
	rows := []struct {
		name   string
		change func(*winAsker)
	}{
		{"the list can't be read", func(w *winAsker) { w.list = map[uint32]listedProc{} }},
		{"the list doesn't hold the asker", func(w *winAsker) { delete(w.list, 4242) }},
		{"its number is another process's in the list", func(w *winAsker) { w.list[4242] = listedProc{created: 6000, parent: 4000} }},
		{"its start can't be read", func(w *winAsker) { w.started = 0 }},
	}
	for _, row := range rows {
		asker := newWinAsker()
		row.change(asker)
		if f := askerFactsFrom(asker.look(), winClaims()); f.parents != parentsUnread || rememberWhyNot(askGM, f, winClaims()) != rememberUnread {
			t.Errorf("%s: parents %v", row.name, f.parents)
		}
	}
	// A parent whose number was given again to a later program ends the line there.
	asker := newWinAsker()
	asker.list[3000] = listedProc{name: "later.exe", created: 4500, parent: 1}
	if f := askerFactsFrom(asker.look(), winClaims()); !slices.Equal(f.ancestors, []procStamp{{4000, 4000}}) {
		t.Errorf("a parent started after its child: %v", f.ancestors)
	}
	asker = newWinAsker()
	asker.same = false
	if f := askerFactsFrom(asker.look(), winClaims()); f.read || f.argv != nil || f.cli != "" {
		t.Errorf("the asker's connection held by another once read: %+v", f)
	}
}

// standInDeskAt is a desk's launcher, started by the office, whose own process is pid, started at started.
func standInDeskAt(d *Deck, id string, pid int, started int64) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.launchers[id] = &launcherTab{agent: Claude, office: true, pid: pid, started: started}
}

// A desk's process among the asker's parents, by number and start time, never by name: a click. A later process given
// that desk's number is not the desk; a desk whose process can't be named makes the line unread; a launcher the
// office didn't start (the owner's own `smolcorp run`) is no desk.
func TestOnWindowsADeskAmongTheParentsIsFoundByNumberAndStartTime(t *testing.T) {
	d := newTestDeck(t)
	read := askerFactsFrom(newWinAsker().look(), winClaims())
	if f := d.withDeskParents(read); f.parents != parentsNoDesk {
		t.Errorf("no desk: %v", f.parents)
	}
	d.mu.Lock()
	d.launchers["own"] = &launcherTab{agent: Claude, pid: 3000, started: 3000}
	d.mu.Unlock()
	if f := d.withDeskParents(read); f.parents != parentsNoDesk {
		t.Errorf("the owner's own launcher above it: %v", f.parents)
	}
	standInDeskAt(d, "desk", 3000, 2500)
	if f := d.withDeskParents(read); f.parents != parentsNoDesk {
		t.Errorf("a desk that had number 3000 before Windows Terminal took it: %v", f.parents)
	}
	standInDeskAt(d, "desk", 3000, 3000)
	if f := d.withDeskParents(read); f.parents != parentsDesk || rememberWhyNot(askGM, f, winClaims()) != rememberFromADesk {
		t.Errorf("a desk's process above it: %v", f.parents)
	}
	standInDeskAt(d, "desk", 0, 0)
	if f := d.withDeskParents(read); f.parents != parentsUnread {
		t.Errorf("a desk whose process can't be named: %v", f.parents)
	}
}

// fakeKeyring stands in for Credential Manager: one value, in memory; calls wait on hold while it's set.
type fakeKeyring struct {
	mu                     sync.Mutex
	value                  *string
	getErr, setErr, delErr error
	gets, sets, dels       int
	hold                   chan struct{}
}

func (k *fakeKeyring) wait() {
	k.mu.Lock()
	hold := k.hold
	k.mu.Unlock()
	if hold != nil {
		<-hold
	}
}

func (k *fakeKeyring) store() *keyringRememberStore {
	return newKeyringRememberStore(
		func() (string, error) {
			k.wait()
			k.mu.Lock()
			defer k.mu.Unlock()
			k.gets++
			switch {
			case k.getErr != nil:
				return "", k.getErr
			case k.value == nil:
				return "", keyring.ErrNotFound
			}
			return *k.value, nil
		},
		func(value string) error {
			k.wait()
			k.mu.Lock()
			defer k.mu.Unlock()
			k.sets++
			if k.setErr != nil {
				return k.setErr
			}
			k.value = &value
			return nil
		},
		func() error {
			k.wait()
			k.mu.Lock()
			defer k.mu.Unlock()
			k.dels++
			switch {
			case k.delErr != nil:
				return k.delErr
			case k.value == nil:
				return keyring.ErrNotFound
			}
			k.value = nil
			return nil
		})
}

func (k *fakeKeyring) set(change func(*fakeKeyring)) {
	k.mu.Lock()
	defer k.mu.Unlock()
	change(k)
}

// deletes is how many deletes the keyring was asked.
func (k *fakeKeyring) deletes() int {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.dels
}

// held is the grant the keyring holds, nil for none.
func (k *fakeKeyring) held() *rememberGrant {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.value == nil {
		return nil
	}
	var g rememberGrant
	_ = json.Unmarshal([]byte(*k.value), &g)
	return &g
}

// The store: the grant written, read back whole, removed; a remove of none is done (O7); a store that doesn't answer
// in time is a failure (O5), and the next call waits its turn behind it; no file is written for any of it.
func TestCredentialManagerKeepsTheGrantAndNothingElseDoes(t *testing.T) {
	isolate(t)
	k := &fakeKeyring{}
	s := k.store()
	g := rememberGrant{V: 1, ID: "kept", Nonce: "n", Argv: []string{"claude", "--resume", rmbID, "--model", "opus"}, Resume: rmbID,
		Folder: `C:\work\wonder`, CLI: winCLI + cliMark + winCLISum, Created: 1, Expires: 2, Generation: 3}
	if got, err := s.read(); got != nil || err != nil {
		t.Errorf("nothing kept reads %v %v", got, err)
	}
	if err := s.write(g); err != nil {
		t.Fatal(err)
	}
	if got, err := s.read(); err != nil || got == nil || !slices.Equal(got.Argv, g.Argv) || got.ID != g.ID || got.CLI != g.CLI || got.Generation != 3 {
		t.Errorf("read back %+v %v", got, err)
	}
	noFileHolds(t, "with the grant in Credential Manager")
	if err := s.remove(); err != nil || k.held() != nil {
		t.Errorf("remove: %v, holds %v", err, k.held())
	}
	if err := s.remove(); err != nil {
		t.Errorf("a remove of none: %v", err)
	}
	k.set(func(k *fakeKeyring) { garbled := "{not json"; k.value = &garbled })
	if got, err := s.read(); got != nil || err == nil {
		t.Errorf("a garbled value reads %v %v", got, err)
	}
	k.set(func(k *fakeKeyring) { k.value, k.delErr = nil, errors.New("access denied") })
	if err := s.remove(); err == nil {
		t.Error("a refused remove is done")
	}

	k.set(func(k *fakeKeyring) { k.delErr, k.hold = nil, make(chan struct{}) })
	s.within = 50 * time.Millisecond
	answered := make(chan [3]error, 1)
	go func() {
		_, read := s.read()
		answered <- [3]error{read, s.write(g), s.remove()}
	}()
	var errs [3]error
	select {
	case errs = <-answered:
	case <-time.After(2 * time.Second):
		t.Error("a store that doesn't answer held its callers 2 s")
		k.set(func(k *fakeKeyring) { close(k.hold); k.hold = nil })
		errs = <-answered
	}
	for i, what := range []string{"a store that doesn't answer", "a write behind it", "a remove behind it"} {
		if !errors.Is(errs[i], errRememberTimeout) {
			t.Errorf("%s: %v", what, errs[i])
		}
	}
	k.set(func(k *fakeKeyring) {
		if k.hold != nil {
			close(k.hold)
			k.hold = nil
		}
	})
	s.within = rememberStoreWithin
	if err := s.write(g); err != nil {
		t.Errorf("once it answers again: %v", err)
	}
	k.mu.Lock()
	gets, sets := k.gets, k.sets
	k.mu.Unlock()
	if gets != 4 || sets != 2 {
		t.Errorf("the store was called %d gets and %d sets: a call that timed out ran on, none ran twice", gets, sets)
	}
}

// winRememberRig is the core on a Windows with WebView2, its window and no Mac app, with "by hand" on; the asker is read by
// the Windows reader's rules from a stand-in Windows, and the grant kept in a stand-in Credential Manager.
type winRememberRig struct {
	*rmbRig
	keyring *fakeKeyring
	asker   *winAsker
	claims  func() askClaims
}

func newWinRememberRig(t *testing.T) *winRememberRig {
	t.Helper()
	isolate(t)
	onWindowsWithWebView2(t)
	r := &winRememberRig{rmbRig: &rmbRig{t: t, login: gmRoot{pid: 100, started: 1_000}}, keyring: &fakeKeyring{}, asker: newWinAsker(), claims: winClaims}
	// Run on a Mac, this core hands the GM's token over (gmhandover.go): the login's process is stood in, as the Mac
	// rig's is (newRememberRig), and its GM's token read through it (loginsToken). Off a Mac it changes nothing.
	loginOnAMac(t, &r.rmbRig.login)
	store := r.keyring.store()
	savedStore, savedFacts, savedClock := rememberStoreFor, askerFactsOf, rememberClock
	t.Cleanup(func() { rememberStoreFor, askerFactsOf, rememberClock = savedStore, savedFacts, savedClock })
	rememberStoreFor = func(hostBridge) rememberStore { return store }
	askerFactsOf = func(req *http.Request, asker askAsker) askerFacts {
		f := askerFactsFrom(r.asker.look(), claimsOf(req.URL.Query()))
		// Run on a Mac, read of the login's own process, as a Mac's reader reads it: a grant fits only that run there
		// (letInRemembered, RT1266COMB O1). Off a Mac nothing is bound to it.
		if gmHandOverHere {
			f.pid, f.run = asker.login.pid, asker.login.run
		}
		return f
	}
	shortAskWait(t)
	r.start()
	if code, _, body := fromPage(t, r.d, http.MethodPost, "/setup/gm/by-hand?enabled=1", nil); code != http.StatusOK {
		t.Fatalf("by hand on: %d %s", code, body)
	}
	return r
}

// query is the login's ask, as the real client says it of itself.
func (r *winRememberRig) query() map[string][]string {
	c := r.claims()
	return map[string][]string{"kind": {askGM}, "folder": {c.folder}, "argv": c.argv, "configDir": {c.configDir}, "resume": {c.resume}}
}

func (r *winRememberRig) login() (bool, map[string]any) {
	r.t.Helper()
	in, _, said := r.letIn(r.query())
	return in, said
}

// rememberNow is the owner's Allow with Remember ticked, for 30 days.
func (r *winRememberRig) rememberNow() {
	r.t.Helper()
	_, said := r.ask(r.query())
	if w := r.answer(said, "allow&remember=30"); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"remembered":true`) {
		r.t.Fatalf("Allow with Remember: %d %s", w.Code, w.Body)
	}
}

// tomb is the forget config.json holds, nil for none.
func tombInConfig(t *testing.T) *rememberTomb {
	t.Helper()
	data, err := os.ReadFile(configFile)
	if err != nil {
		t.Fatal(err)
	}
	var config struct {
		Tomb *rememberTomb `json:"rememberForgotten"`
	}
	_ = json.Unmarshal(data, &config)
	return config.Tomb
}

// End to end on the Windows path: Remember, then a restart, then the same login is let in without a click, the grant
// in Credential Manager and no file. A different command line gets a click, and so does the same one started under
// one of the office's desks.
func TestOnWindowsARememberedGMComesBackWithoutAClick(t *testing.T) {
	r := newWinRememberRig(t)
	r.rememberNow()
	if g := r.keyring.held(); g == nil || !slices.Equal(g.Argv, winClaims().argv) || g.CLI != winCLI+cliMark+winCLISum || g.Folder != `C:\work\wonder` {
		t.Fatalf("Credential Manager holds %+v", g)
	}
	noFileHolds(t, "after Remember")
	r.restart()
	if in, said := r.login(); !in {
		t.Fatalf("after a restart, not let in: %v", r.shown(said))
	}
	noFileHolds(t, "after the let-in")

	r.fresh()
	r.asker.set(func(w *winAsker) { w.line += " --verbose" })
	r.claims = func() askClaims {
		c := winClaims()
		c.argv = append(c.argv, "--verbose")
		return c
	}
	if in, _ := r.login(); in {
		t.Error("another command line was let in")
	}
	r.claims = winClaims
	r.asker.set(func(w *winAsker) { w.line = strings.TrimSuffix(w.line, " --verbose") })

	r.fresh()
	standInDeskAt(r.d, "desk", 3000, 3000)
	if in, said := r.login(); in || r.shown(said)["rememberable"] != false {
		t.Errorf("under a desk: let in %v, the window shows %v", in, r.shown(said))
	}
	r.d.mu.Lock()
	delete(r.d.launchers, "desk")
	r.d.mu.Unlock()
	r.fresh()
	if in, _ := r.login(); !in {
		t.Error("the same login, no desk above it, isn't let in")
	}
}

// A store that refuses refuses Remember, in words, and nothing is written in its place; one that doesn't answer in
// time is refused too, and as its write may still land, what it held counts for nothing and is taken out once it
// can be, even after a restart (its tomb).
func TestOnWindowsAStoreThatFailsRefusesRememberAndWritesNoFile(t *testing.T) {
	r := newWinRememberRig(t)
	r.keyring.set(func(k *fakeKeyring) { k.setErr = errors.New("Credential Manager is off") })
	_, said := r.ask(r.query())
	if w := r.answer(said, "allow&remember=30"); w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "couldn't keep it") {
		t.Errorf("Remember with a store that refuses: %d %s", w.Code, w.Body)
	}
	if r.shown(said) == nil {
		t.Error("the login doesn't wait any more")
	}
	noFileHolds(t, "after a store refused")

	r.keyring.set(func(k *fakeKeyring) { k.setErr = nil })
	r.d.remember.store.(*keyringRememberStore).within = 50 * time.Millisecond
	hold := make(chan struct{})
	r.keyring.set(func(k *fakeKeyring) { k.hold = hold })
	if w := r.answer(said, "allow&remember=30"); w.Code != http.StatusConflict {
		t.Errorf("Remember with a store that doesn't answer: %d %s", w.Code, w.Body)
	}
	if tomb := tombInConfig(t); tomb == nil || tomb.Generation != 1 {
		t.Errorf("config.json's tomb: %+v", tomb)
	}
	// The late write lands; the restart's read waits its turn behind it.
	r.keyring.set(func(k *fakeKeyring) { close(hold); k.hold = nil })
	r.d.remember.store.(*keyringRememberStore).within = rememberStoreWithin
	r.restart()
	if r.keyring.held() != nil || tombInConfig(t) != nil {
		t.Errorf("after a restart the store holds %+v, config.json %+v", r.keyring.held(), tombInConfig(t))
	}
	noFileHolds(t, "after a store that didn't answer")
}

// O1: a Forget whose delete Credential Manager refuses, then a restart: the grant still there doesn't count (a
// click, Setup says it can't be read), its delete is tried again, and once it goes through the tomb is taken out of
// config.json. A grant remembered after that counts again.
func TestOnWindowsAForgetTheStoreRefusedOutlivesARestart(t *testing.T) {
	r := newWinRememberRig(t)
	r.rememberNow()
	kept := r.keyring.held()
	r.keyring.set(func(k *fakeKeyring) { k.delErr = errors.New("access denied") })
	if said := r.forgetFromWindow(); said["pending"] != true {
		t.Errorf("Forget said %v", said)
	}
	if tomb := tombInConfig(t); tomb == nil || tomb.ID != kept.ID || tomb.Generation != kept.Generation {
		t.Fatalf("config.json's tomb: %+v, the grant %+v", tomb, kept)
	}
	deletes := r.keyring.deletes()
	r.restart()
	if in, said := r.login(); in || r.keyring.held() == nil {
		t.Errorf("after a restart: let in %v, the window shows %v", in, r.shown(said))
	}
	if shown := r.remembered(); shown == nil || shown["remembered"] != false || shown["unreadable"] != true || shown["pendingForget"] != true {
		t.Errorf("Setup shows %v", shown)
	}
	if tried := r.keyring.deletes() - deletes; tried < 2 {
		t.Errorf("the delete was tried %d times since the restart (at the start, and at the login)", tried)
	}
	r.keyring.set(func(k *fakeKeyring) { k.delErr = nil })
	r.fresh()
	if in, _ := r.login(); in || r.keyring.held() != nil || tombInConfig(t) != nil {
		t.Errorf("once Credential Manager takes the delete: let in %v, it holds %+v, config.json %+v", in, r.keyring.held(), tombInConfig(t))
	}
	r.fresh()
	r.rememberNow()
	r.restart()
	if in, _ := r.login(); !in {
		t.Error("a grant remembered after the forget doesn't count")
	}
}

// The load rule alone, at the book: a tomb names the grant by its ID, by a generation at or under its own, or by a
// making at or before it; a later grant counts, and its next one is numbered past the tomb.
func TestATombNamesItsGrantByIDGenerationOrTime(t *testing.T) {
	tomb := &rememberTomb{ID: "old", Generation: 4, At: 1000}
	for _, row := range []struct {
		name   string
		grant  rememberGrant
		buried bool
	}{
		{"its ID", rememberGrant{ID: "old", Generation: 9, Created: 2000}, true},
		{"a generation under it", rememberGrant{ID: "other", Generation: 3, Created: 2000}, true},
		{"its generation", rememberGrant{ID: "other", Generation: 4, Created: 2000}, true},
		{"made before it", rememberGrant{ID: "other", Generation: 9, Created: 999}, true},
		{"made after it, a generation past it", rememberGrant{ID: "other", Generation: 5, Created: 1001}, false},
	} {
		if got := tomb.buries(&row.grant); got != row.buried {
			t.Errorf("%s: buried %v", row.name, got)
		}
	}
	for _, row := range []struct {
		name  string
		grant rememberGrant
	}{{"none", rememberGrant{}}, {"later", rememberGrant{V: 1, ID: "later", Generation: 6, Created: 2000, Expires: 2000 + rememberSpans[0]}}} {
		store := &fakeRememberStore{}
		if row.grant.ID != "" {
			store.kept = &row.grant
		}
		book := newRememberBook(store, rememberTombs{read: func() *rememberTomb { t := *tomb; return &t }})
		if row.grant.ID == "" && (!book.pending || book.unreadable || book.generation != 4) {
			t.Errorf("%s: pending %v unreadable %v generation %d", row.name, book.pending, book.unreadable, book.generation)
		}
		if row.grant.ID != "" && (book.pending || book.unreadable || book.grant == nil || book.generation != 6) {
			t.Errorf("%s: pending %v unreadable %v grant %v", row.name, book.pending, book.unreadable, book.grant)
		}
	}
}

// memTombs is config.json's tomb, for the book's own rows: what the file holds (tomb), how often it was written, and
// writes that fail while broken is set. As the deck's config does (Deck.rememberTombs), a write sets the tomb in memory
// before the file's write is tried, so one that failed leaves memory ahead of the file, and reads give memory.
type memTombs struct {
	mu     sync.Mutex
	tomb   *rememberTomb
	writes int
	broken bool
	// memory is the deck's config in memory, when a failed write left it ahead of the file (ahead).
	memory *rememberTomb
	ahead  bool
}

func copyTomb(t *rememberTomb) *rememberTomb {
	if t == nil {
		return nil
	}
	kept := *t
	return &kept
}

func (m *memTombs) tombs() rememberTombs {
	return rememberTombs{
		read: func() *rememberTomb {
			m.mu.Lock()
			defer m.mu.Unlock()
			if m.ahead {
				return copyTomb(m.memory)
			}
			return copyTomb(m.tomb)
		},
		write: func(t *rememberTomb) error {
			m.mu.Lock()
			defer m.mu.Unlock()
			m.writes++
			m.memory, m.ahead = copyTomb(t), true
			if m.broken {
				return errors.New("the disk is full")
			}
			m.tomb, m.ahead = copyTomb(t), false
			return nil
		},
	}
}

// held is the tomb the file holds, nil for none, and how many writes were asked.
func (m *memTombs) held() (*rememberTomb, int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return copyTomb(m.tomb), m.writes
}

// inMemory is the tomb the deck's config holds in memory, nil for none.
func (m *memTombs) inMemory() *rememberTomb {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.ahead {
		return copyTomb(m.memory)
	}
	return copyTomb(m.tomb)
}

// restarted is config.json as the next start reads it: the file alone, whatever memory held.
func (m *memTombs) restarted() *memTombs {
	m.mu.Lock()
	defer m.mu.Unlock()
	return &memTombs{tomb: copyTomb(m.tomb)}
}

// RTRMBWIN N1: a Remember and a Forget at once, with a store that refuses every delete, and the clock stepped (not at
// all, then back 10 s) between the Allow and the Forget. The pending forget takes in the grant just written, so the
// tomb left names it by its ID and generation whatever the clock did, and after a restart that grant never counts.
func TestRTTombAfterARememberForgetRaceAndAClockStep(t *testing.T) {
	saved := rememberClock
	t.Cleanup(func() { rememberClock = saved })
	base := time.UnixMilli(1796299200000)
	for _, step := range []time.Duration{0, -10 * time.Second} {
		rememberClock = func() time.Time { return base }
		started, release := make(chan struct{}), make(chan struct{})
		store := &fakeRememberStore{removeErr: errors.New("access denied"), beforeWrite: func() { close(started); <-release }}
		m := &memTombs{}
		book := newRememberBook(store, m.tombs())
		g := rememberGrant{V: rememberVersion, ID: "written", Argv: []string{"claude", "--resume", rmbID}, Resume: rmbID,
			Created: base.UnixMilli(), Expires: base.UnixMilli() + rememberSpans[1]}
		kept := make(chan error, 1)
		go func() { kept <- book.keep(g) }()
		<-started
		rememberClock = func() time.Time { return base.Add(step) }
		book.drop()
		flushed := make(chan bool, 1)
		go func() { flushed <- book.flush() }()
		close(release)
		if err := <-kept; !errors.Is(err, errRememberForgotten) {
			t.Errorf("clock step %v: keep said %v", step, err)
		}
		if <-flushed {
			t.Errorf("clock step %v: the forget said done, with every delete refused", step)
		}
		book.mu.Lock()
		forgot := book.forgot
		book.mu.Unlock()
		tomb, _ := m.held()
		switch {
		case store.grant() == nil:
			t.Fatalf("clock step %v: the store holds no grant, so the row shows nothing", step)
		case forgot.ID != "written" || forgot.Generation != 1:
			t.Errorf("clock step %v: the pending forget %+v doesn't name the grant written", step, forgot)
		case tomb == nil || tomb.ID != "written" || tomb.Generation != 1:
			t.Errorf("clock step %v: the tomb %+v doesn't name the grant written", step, tomb)
		}
		after := newRememberBook(store, m.restarted().tombs())
		if _, _, counts := after.counting(); counts || !after.pending {
			t.Errorf("clock step %v: after a restart it counts %v, pending %v", step, counts, after.pending)
		}
	}
}

// A tomb written over one kept is never weaker (RTRMBWIN N1): the highest generation, the latest time, the newer ID.
// One that would change nothing isn't written again.
func TestATombWrittenNeverWeakensTheOneKept(t *testing.T) {
	m := &memTombs{tomb: &rememberTomb{ID: "old", Generation: 5, At: 2000}}
	book := newRememberBook(&fakeRememberStore{}, m.tombs())
	for _, row := range []struct {
		name       string
		written    rememberTomb
		want       rememberTomb
		wantWrites int
	}{
		{"weaker in every way", rememberTomb{Generation: 3, At: 1000}, rememberTomb{ID: "old", Generation: 5, At: 2000}, 0},
		{"an older ID", rememberTomb{ID: "older", Generation: 4, At: 1000}, rememberTomb{ID: "old", Generation: 5, At: 2000}, 0},
		{"a later time alone", rememberTomb{Generation: 2, At: 3000}, rememberTomb{ID: "old", Generation: 5, At: 3000}, 1},
		{"a newer grant", rememberTomb{ID: "new", Generation: 6, At: 1500}, rememberTomb{ID: "new", Generation: 6, At: 3000}, 2},
		{"a newer generation with no ID", rememberTomb{Generation: 7, At: 10}, rememberTomb{ID: "new", Generation: 7, At: 3000}, 3},
	} {
		written := row.written
		book.bury(&written)
		if tomb, writes := m.held(); tomb == nil || *tomb != row.want || writes != row.wantWrites {
			t.Errorf("%s: kept %+v after %d writes, want %+v after %d", row.name, tomb, writes, row.want, row.wantWrites)
		}
	}
}

// stoppingStore is a store whose delete never comes back on its own: Smolcorp stopped there (a crash, a power cut).
type stoppingStore struct {
	*fakeRememberStore
	reached, resume chan struct{}
}

func (s stoppingStore) remove() error {
	close(s.reached)
	<-s.resume
	return errors.New("Smolcorp stopped")
}

// RTRMBWIN O1: with a grant to forget, its tomb is written before the store's delete, so Smolcorp stopping between
// the two leaves the forget for the next start, where the grant doesn't count. A start with nothing kept and "by hand"
// off, and a Forget with nothing remembered, write no config.json; a Forget the store takes writes the tomb, then
// takes it out again.
func TestATombIsWrittenBeforeTheStoresDelete(t *testing.T) {
	now := time.Now().UnixMilli()
	g := rememberGrant{V: rememberVersion, ID: "kept", Argv: []string{"claude", "--resume", rmbID}, Resume: rmbID,
		Generation: 1, Created: now, Expires: now + rememberSpans[1]}
	stopping := stoppingStore{fakeRememberStore: &fakeRememberStore{kept: &g}, reached: make(chan struct{}), resume: make(chan struct{})}
	m := &memTombs{}
	book := newRememberBook(stopping, m.tombs())
	done := make(chan bool, 1)
	go func() {
		book.drop()
		done <- book.flush()
	}()
	<-stopping.reached
	// Smolcorp stops here: the next start reads the store and config.json as they are now.
	tomb, _ := m.held()
	if tomb == nil || tomb.ID != "kept" || tomb.Generation != 1 {
		t.Errorf("at the delete, config.json's tomb is %+v", tomb)
	}
	after := newRememberBook(stopping.fakeRememberStore, m.restarted().tombs())
	if _, _, counts := after.counting(); counts || stopping.grant() == nil {
		t.Errorf("after a stop before the delete: the grant counts %v (the store holds %+v)", counts, stopping.grant())
	}
	close(stopping.resume)
	<-done

	// RTRMBCOMBINE O1: a store that couldn't be read at the start may hold a grant, so a forget there is written down
	// before the delete too; after a stop between the two, the grant read at the next start doesn't count.
	unread := stoppingStore{fakeRememberStore: &fakeRememberStore{kept: &g, readErr: errors.New("Credential Manager is busy")},
		reached: make(chan struct{}), resume: make(chan struct{})}
	u := &memTombs{}
	unreadBook := newRememberBook(unread, u.tombs())
	go func() {
		unreadBook.drop()
		done <- unreadBook.flush()
	}()
	<-unread.reached
	if tomb, _ := u.held(); tomb == nil {
		t.Errorf("a store unread at the start: at the delete, config.json's tomb is %+v", tomb)
	}
	unread.set(func(f *fakeRememberStore) { f.readErr = nil })
	if after := newRememberBook(unread.fakeRememberStore, u.restarted().tombs()); after.grant != nil || !after.pending {
		t.Errorf("a store unread at the start, then a stop before the delete: the grant read next is %+v, pending %v", after.grant, after.pending)
	}
	close(unread.resume)
	<-done

	nothing := &memTombs{}
	start := newRememberBook(&fakeRememberStore{}, nothing.tombs())
	start.drop() // "by hand" off at a start
	start.flush()
	start.drop() // Forget, with nothing remembered
	start.flush()
	if _, writes := nothing.held(); writes != 0 {
		t.Errorf("with nothing to forget, config.json was written %d times", writes)
	}
	// A store that refuses the delete still leaves a tomb, once: what it holds isn't known.
	refusing := &memTombs{}
	refused := newRememberBook(&fakeRememberStore{removeErr: errors.New("access denied")}, refusing.tombs())
	refused.drop()
	refused.flush()
	refused.flush()
	if tomb, writes := refusing.held(); tomb == nil || writes != 1 {
		t.Errorf("a store that refused the delete: config.json holds %+v after %d writes, want a tomb after 1", tomb, writes)
	}

	taken := &memTombs{}
	store := &fakeRememberStore{kept: &g}
	forget := newRememberBook(store, taken.tombs())
	forget.drop()
	if !forget.flush() || store.grant() != nil {
		t.Fatal("a Forget the store takes isn't done")
	}
	if tomb, writes := taken.held(); tomb != nil || writes != 2 {
		t.Errorf("a Forget the store took: config.json holds %+v after %d writes, want none after 2 (the tomb, then none)", tomb, writes)
	}
}

// RTRMBWIN O8: a Forget the store refuses, with config.json refusing its tomb too, says so (the answer's unrecorded,
// its words, Setup's pendingUnrecorded); once the tomb can be written, it no longer does.
func TestAForgetThatCantBeNotedForTheNextStartSaysSo(t *testing.T) {
	r := newWinRememberRig(t)
	r.rememberNow()
	m := &memTombs{broken: true}
	r.d.remember.tombs = m.tombs()
	r.keyring.set(func(k *fakeKeyring) { k.delErr = errors.New("access denied") })
	said := r.forgetFromWindow()
	if said["pending"] != true || said["unrecorded"] != true || !strings.Contains(said["said"].(string), "if Smolcorp restarts first, press Forget again") {
		t.Errorf("Forget said %v", said)
	}
	if shown := r.remembered(); shown == nil || shown["pendingForget"] != true || shown["pendingUnrecorded"] != true {
		t.Errorf("Setup shows %v", shown)
	}
	m.mu.Lock()
	m.broken = false
	m.mu.Unlock()
	if r.d.remember.flush() {
		t.Error("the store took the delete it refuses")
	}
	if shown := r.remembered(); shown == nil || shown["pendingForget"] != true || shown["pendingUnrecorded"] != false {
		t.Errorf("with the tomb kept, Setup shows %v", shown)
	}
	if tomb, _ := m.held(); tomb == nil || tomb.Generation != 1 {
		t.Errorf("the tomb kept: %+v", tomb)
	}
}

// RTRMBCOMBINE N1: once a tomb is in config.json, a later one whose write failed is written again at each flush,
// never skipped because the deck's config holds it in memory. Credential Manager refuses every delete: a Forget leaves
// the first grant's tomb; a Remember then races a Forget, so keep folds the second grant into the pending forget, and
// config.json can't take that tomb just then (the deck's memory has it, the file doesn't). Once the file can be written
// the next flush writes it, the Forget is no longer unrecorded, and after a restart the second grant never counts.
func TestRTCombineAKeptTombSkipsTheRetryOfAFailedWrite(t *testing.T) {
	saved := rememberClock
	t.Cleanup(func() { rememberClock = saved })
	base := time.UnixMilli(1796299200000)
	rememberClock = func() time.Time { return base }
	first := rememberGrant{V: rememberVersion, ID: "first", Argv: []string{"claude", "--resume", rmbID}, Resume: rmbID,
		Generation: 1, Created: base.UnixMilli() - 1000, Expires: base.UnixMilli() - 1000 + rememberSpans[1]}
	store := &fakeRememberStore{kept: &first, removeErr: errors.New("access denied")}
	m := &memTombs{}
	book := newRememberBook(store, m.tombs())
	book.drop()
	if book.flush() {
		t.Fatal("the Forget said done, with every delete refused")
	}
	if tomb, _ := m.held(); tomb == nil || tomb.ID != "first" || book.unrecorded() {
		t.Fatalf("Forget 1: config.json holds %+v, unrecorded %v", tomb, book.unrecorded())
	}

	later := base.Add(time.Minute)
	rememberClock = func() time.Time { return later }
	second := rememberGrant{V: rememberVersion, ID: "second", Argv: first.Argv, Resume: rmbID,
		Created: later.UnixMilli(), Expires: later.UnixMilli() + rememberSpans[1]}
	store.set(func(f *fakeRememberStore) {
		f.beforeWrite = func() {
			book.drop() // a Forget, a fire or "by hand" off while the grant is written
			m.mu.Lock()
			m.broken = true // and config.json can't be written just then
			m.mu.Unlock()
		}
	})
	if err := book.keep(second); !errors.Is(err, errRememberForgotten) {
		t.Fatalf("keep said %v", err)
	}
	if book.flush() || !book.unrecorded() {
		t.Errorf("with config.json refusing the tomb: unrecorded %v", book.unrecorded())
	}
	memory := m.inMemory()
	file, _ := m.held()
	if memory == nil || memory.ID != "second" || file == nil || file.ID != "first" {
		t.Fatalf("the deck's memory holds %+v and the file %+v: not the race this row is for", memory, file)
	}

	m.mu.Lock()
	m.broken = false
	m.mu.Unlock()
	_, before := m.held()
	for range 3 {
		book.flush()
	}
	tomb, writes := m.held()
	if writes == before || tomb == nil || tomb.ID != "second" || tomb.Generation != 2 || book.unrecorded() {
		t.Errorf("with config.json writable again, 3 flushes tried %d tomb writes: it holds %+v, unrecorded %v",
			writes-before, tomb, book.unrecorded())
	}
	after := newRememberBook(store, m.restarted().tombs())
	if g := store.grant(); g == nil || g.ID != "second" {
		t.Fatalf("the store holds %+v, so the row shows nothing", g)
	}
	if _, _, counts := after.counting(); counts || !after.pending {
		t.Errorf("after a restart with no other save meanwhile: the second grant counts %v, pending %v", counts, after.pending)
	}
}

// The owner's ruling 4: after an update, the same login with a new smolcorp-cli.exe fits the grant in everything but
// the build: a click, the box still offered unticked, and the window told the program changed since it was remembered,
// never that it was an update, as a program put in its place looks the same (RTRMBWIN O3); ticked, the new build is
// kept and counts. Another program's path gets no such word.
func TestOnWindowsAnUpdateAsksOnceAndSaysWhy(t *testing.T) {
	r := newWinRememberRig(t)
	r.rememberNow()
	update := func(w *winAsker) { w.hashes[winCLI], w.builds[winCLI] = winNextSum, winNextSum }
	r.asker.set(update)
	r.restart()
	in, said := r.login()
	shown := r.shown(said)
	if in || shown["rememberedBeforeUpdate"] != true || shown["rememberable"] != true || shown["rememberedChangedSaid"] !=
		"This program changed since it was remembered (after an update, or because it was replaced): tick Remember again only if you updated Smolcorp." {
		t.Errorf("after an update: let in %v, the window shows %v", in, shown)
	}
	if w := r.answer(said, "allow&remember=30"); w.Code != http.StatusOK {
		t.Fatalf("Remember again: %d %s", w.Code, w.Body)
	}
	r.restart()
	if in, _ := r.login(); !in {
		t.Error("remembered again after the update, not let in")
	}

	r.fresh()
	r.asker.set(func(w *winAsker) { w.image, w.hashes[winOwn], w.builds[winOwn] = winOwn, winNextSum, winNextSum })
	if in, said := r.login(); in || r.shown(said)["rememberedBeforeUpdate"] != false || r.shown(said)["rememberedChangedSaid"] != nil {
		t.Errorf("another smolcorp program: let in %v, the window shows %v", in, r.shown(said))
	}
	// A browser's Setup beside the window isn't told a grant is there (routes.go's forABrowserBesideTheWindow).
	state := forABrowserBesideTheWindow(map[string]any{"terminalAsks": []map[string]any{{"rememberedBeforeUpdate": true,
		"rememberedChangedSaid": rememberProgramChanged}}}, false)
	for _, key := range []string{"rememberedBeforeUpdate", "rememberedChangedSaid"} {
		if _, told := state["terminalAsks"].([]map[string]any)[0][key]; told {
			t.Errorf("a browser's Setup reads %s", key)
		}
	}
}

// RTRMBCOMBINE N2, then RMB-UI: Windows' store for a remembered General Manager is on as this version ships, read
// from askerfacts_windows.go itself, no switch turned: rememberLive is declared true and set nowhere else, and
// rememberStoreHere still starts by giving no store while it's off or in a test binary. On, because the UI that shows
// a grant and forgets it is there: the Allow's Remember box with its 7, 30 or 90 days (30 picked) and remember= on
// the answer, Setup's row with its Forget, and the office's line with its Forget (each drawn by the rows of
// gmrememberui_test.go).
func TestOnWindowsTheRememberStoreIsOnWithItsUI(t *testing.T) {
	file, err := parser.ParseFile(token.NewFileSet(), "askerfacts_windows.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	declared, gated := "", false
	for _, decl := range file.Decls {
		switch decl := decl.(type) {
		case *ast.GenDecl:
			for _, spec := range decl.Specs {
				if v, ok := spec.(*ast.ValueSpec); ok && len(v.Names) == 1 && v.Names[0].Name == "rememberLive" && len(v.Values) == 1 {
					declared = decl.Tok.String() + " " + types.ExprString(v.Values[0])
				}
			}
		case *ast.FuncDecl:
			if decl.Name.Name != "rememberStoreHere" || decl.Body == nil || len(decl.Body.List) == 0 {
				continue
			}
			first, ok := decl.Body.List[0].(*ast.IfStmt)
			if !ok || first.Init != nil || len(first.Body.List) != 1 {
				continue
			}
			none, returns := first.Body.List[0].(*ast.ReturnStmt)
			gated = types.ExprString(first.Cond) == "!rememberLive || testing.Testing()" && returns &&
				len(none.Results) == 1 && types.ExprString(none.Results[0]) == "noRememberStore{}"
		}
	}
	if declared != "var true" {
		t.Errorf("askerfacts_windows.go declares rememberLive as %q: Windows' store is on since RMB-UI", declared)
	}
	if !gated {
		t.Error("askerfacts_windows.go's rememberStoreHere doesn't start by giving no store while rememberLive is off or in a test binary")
	}
	sources, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range sources {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		src, err := parser.ParseFile(token.NewFileSet(), name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(src, func(n ast.Node) bool {
			if assign, ok := n.(*ast.AssignStmt); ok {
				for _, lhs := range assign.Lhs {
					if id, ok := lhs.(*ast.Ident); ok && id.Name == "rememberLive" {
						t.Errorf("%s sets rememberLive: only its declaration may turn it off", name)
					}
				}
			}
			return true
		})
	}
	rememberUIShips(t)
}

// rememberUIShips fails the row unless the UI a remember store is on for is in the pages as they ship: the Allow
// step's box and its days, Setup's row with its Forget, and the office's line with its Forget.
func rememberUIShips(t *testing.T) {
	t.Helper()
	page := func(name string) string {
		data, err := os.ReadFile(filepath.Join("..", "Resources", "web", name))
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	setup, office := page("setup.html"), page("deck.html")
	for _, want := range []string{
		`<input type="checkbox" class="remember-tick"> Remember this General Manager</label>`,
		`<option value="7">7 days</option><option value="30" selected>30 days</option>`, `<option value="90">90 days</option>`,
		"&answer=${yes ? 'allow' : 'deny'}${kept}`", "`&remember=${['7', '30', '90'].includes(days.value) ? days.value : '30'}`",
		`<div class="field pad" id="gm-remembered" hidden>`, `<button class="btn" id="gm-remembered-forget">Forget</button>`,
		"fetch('/setup/gm/remembered/forget', { method: 'POST', headers: setupHeaders() })", "renderRemembered(m.remembered);",
	} {
		if !strings.Contains(setup, want) {
			t.Errorf("setup.html lacks %s", want)
		}
	}
	for _, want := range []string{`<button id="remembered-forget">Forget</button>`, "showRemembered(data.rememberedLetIn);",
		"await post('/remembered/forget');"} {
		if !strings.Contains(office, want) {
			t.Errorf("deck.html lacks %s", want)
		}
	}
}

// O9: a grant taken as unreadable mid-run isn't written again when it's used.
func TestAnUnreadableGrantIsntWrittenOnUse(t *testing.T) {
	store := &fakeRememberStore{kept: &rememberGrant{V: 1, ID: "kept", Created: 1, Expires: 1 + rememberSpans[1]}}
	book := newRememberBook(store, rememberTombs{})
	book.distrust("kept")
	book.used("kept", time.Now())
	if writes, _ := store.counts(); writes != 0 {
		t.Errorf("a distrusted grant written %d times", writes)
	}
}
