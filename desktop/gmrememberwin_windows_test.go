//go:build windows

package desktop

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"io/fs"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

// The real Windows calls behind "Remember this General Manager" (askerfacts_windows.go), on the Windows CI: each
// one against what Windows, or Go's runtime, says by another way. The rules on top of them run on every computer
// (gmrememberwin_test.go).

// Over a real loopback connection, the asker is this test: its command line read through the held handle
// (NtQueryInformationProcess) is GetCommandLine's, and goArgs splits it into this test's own os.Args; its program
// (QueryFullProcessImageName) is this test's; its start (GetProcessTimes) is the process list's; its parents are
// walked; the TCP row read again still names it; and its own program, hashed, is the build it counts as its own.
// Its command line isn't a login's, so nothing of it is read as one.
func TestOnWindowsTheAskersOwnReadsAgreeWithWindows(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	type seen struct {
		looked               bool
		pid                  uint32
		line                 string
		lineOK, same, walked bool
		image, cli           string
		started, listed      int64
		ancestors            int
		facts                askerFacts
	}
	got := make(chan seen, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var s seen
		askerLookOf(r, func(look askerWinLook) {
			s.looked, s.pid = true, look.pid
			s.line, s.lineOK = look.commandLine()
			s.image, s.started = look.image(), look.started()
			list := look.processes()
			s.listed = list[look.pid].created
			stamps, walked := ancestorsOf(look.pid, s.started, list)
			s.ancestors, s.walked = len(stamps), walked
			s.cli = cliIdentity(s.image, look.own, look.sameFile, look.hash, look.build)
			s.same = look.same()
		})
		s.facts = askerFactsHere(r, askAsker{})
		got <- s
	}))
	defer server.Close()
	response, err := server.Client().Get(server.URL + "/terminal/ask")
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	s := <-got
	want := windows.UTF16PtrToString(windows.GetCommandLine())
	switch {
	case !s.looked:
		t.Fatal("Windows' tables named no process holding the connection")
	case s.pid != uint32(os.Getpid()):
		t.Errorf("the asker is %d, want this test, %d", s.pid, os.Getpid())
	case !s.lineOK || s.line != want:
		t.Errorf("its command line read %q (%v), GetCommandLine says %q", s.line, s.lineOK, want)
	}
	if args := goArgs(s.line); !slices.Equal(args, os.Args) {
		t.Errorf("its command line splits into %q, Go's runtime gave it %q", args, os.Args)
	}
	if !strings.EqualFold(s.image, self) {
		t.Errorf("its program read %q, want %q", s.image, self)
	}
	if s.started <= 0 || s.started != s.listed || !s.walked || s.ancestors == 0 || !s.same {
		t.Errorf("started %d, listed %d, walked %v over %d parents, the row the same %v", s.started, s.listed, s.walked, s.ancestors, s.same)
	}
	if sum, ok := hashFileBounded(ownProgram()); !ok || s.cli != ownProgram()+cliMark+sum {
		t.Errorf("its identity %q, its own program's SHA-256 %q", s.cli, sum)
	}
	if s.facts.read || s.facts.argv != nil {
		t.Errorf("a test's command line read as a login's: %+v", s.facts)
	}
}

// The CLI started by its 8.3 short name (FXASKERSAMEFILE: the runner's temp folder is C:\Users\RUNNER~1\..., as PR 61's
// log showed): Windows gives its image so spelt, and Smolcorp's own program is spelt with long names. It is the same
// file, so it's the CLI; so is Smolcorp's own program by its short name. A disk that gives no short names has nothing
// to tell apart, and the row says so; the CI runner's gives them, so there the row fails rather than skips.
func TestOnWindowsTheReaderKnowsTheCLIByItsShortName(t *testing.T) {
	in := stageRememberInstall(t, t.TempDir())
	short := shortPathOf(t, in.cli)
	if strings.EqualFold(short, in.cli) {
		if os.Getenv("GITHUB_ACTIONS") != "" {
			t.Fatalf("the CI runner's disk gives short names (RUNNER~1), yet %s has none: this row must run there", in.cli)
		}
		t.Skipf("this disk gives no 8.3 short names here: the short name of %s is its long one, so there are no two spellings to tell apart", in.cli)
	}
	if got, want := in.identity(short), in.cli+cliMark+in.cliSum; got != want {
		t.Errorf("the CLI by its short name %s: identity %q, want %q", short, got, want)
	}
	if got, want := in.identity(shortPathOf(t, in.own)), in.own+cliMark+in.ownSum; got != want {
		t.Errorf("Smolcorp's own program by its short name: identity %q, want %q", got, want)
	}
}

// The CLI reached through a junction to its folder, as `mklink /J` makes one: the same file, so it's the CLI.
func TestOnWindowsTheReaderKnowsTheCLIThroughAJunction(t *testing.T) {
	in := stageRememberInstall(t, t.TempDir())
	junction := filepath.Join(t.TempDir(), "linked")
	makeJunction(t, junction, in.folder)
	image := filepath.Join(junction, "smolcorp-cli.exe")
	if strings.EqualFold(image, in.cli) {
		t.Fatalf("the junction's path %s is spelt as the CLI's own", image)
	}
	if got, want := in.identity(image), in.cli+cliMark+in.cliSum; got != want {
		t.Errorf("the CLI through a junction, %s: identity %q, want %q", image, got, want)
	}
}

// In a folder that tells capitals apart (Windows can make one), a file beside the CLI named the same but for its
// capitals is another file: never the CLI. A computer that can't make such a folder says so; the stand-in row
// (TestTheWindowsReaderKnowsOnlySmolcorpsOwnProgram) holds the rule everywhere.
func TestOnWindowsTheReaderTellsAFileNamedTheSameButForItsCapitalsApart(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "capitals")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := makeCaseSensitive(dir); err != nil {
		t.Skipf("this computer can't make a folder tell capitals apart (%v): the stand-in row holds this", err)
	}
	in := stageRememberInstall(t, dir)
	capitals := filepath.Join(in.folder, "SMOLCORP-CLI.EXE")
	if _, err := os.Stat(capitals); err == nil {
		t.Skipf("the folder made to tell capitals apart, %s, folds them all the same", in.folder)
	}
	data, err := os.ReadFile(in.cli)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(capitals, data, 0o755); err != nil {
		t.Fatal(err)
	}
	if got := in.identity(capitals); got != "" {
		t.Errorf("another file named the same but for its capitals, %s: identity %q", capitals, got)
	}
	if got, want := in.identity(in.cli), in.cli+cliMark+in.cliSum; got != want {
		t.Errorf("the CLI beside it: identity %q, want %q", got, want)
	}
}

// unreadablePath is a path this program may not open: one in System Volume Information, which only the system may
// enter. False if this computer lets this program in all the same.
func unreadablePath(t *testing.T, _ string) (string, bool) {
	t.Helper()
	drive := os.Getenv("SystemDrive")
	if drive == "" {
		drive = "C:"
	}
	denied := drive + `\System Volume Information\smolcorp-cli.exe`
	if _, err := os.Stat(denied); !errors.Is(err, fs.ErrPermission) {
		t.Logf("%s isn't refused to this program here (%v)", denied, err)
		return "", false
	}
	return denied, true
}

// makeJunction makes link a junction to the folder target, as `mklink /J` does, without starting a program: an empty
// folder given a mount point's reparse data (FSCTL_SET_REPARSE_POINT). The junction goes at the end, before its folder.
func makeJunction(t *testing.T, link, target string) {
	t.Helper()
	if err := os.Mkdir(link, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Remove(link) })
	substitute, err := windows.UTF16FromString(`\??\` + target)
	if err != nil {
		t.Fatal(err)
	}
	shown, err := windows.UTF16FromString(target)
	if err != nil {
		t.Fatal(err)
	}
	// REPARSE_DATA_BUFFER for a mount point: the tag, the data's length, a reserved word; then the substitute name's
	// offset and length and the print name's, in bytes, without their NULs; then both names, each with its NUL.
	names := append(append([]uint16{}, substitute...), shown...)
	dataLength := 8 + 2*len(names)
	buffer := make([]byte, 8+dataLength)
	binary.LittleEndian.PutUint32(buffer[0:], windows.IO_REPARSE_TAG_MOUNT_POINT)
	binary.LittleEndian.PutUint16(buffer[4:], uint16(dataLength))
	binary.LittleEndian.PutUint16(buffer[8:], 0)
	binary.LittleEndian.PutUint16(buffer[10:], uint16(2*(len(substitute)-1)))
	binary.LittleEndian.PutUint16(buffer[12:], uint16(2*len(substitute)))
	binary.LittleEndian.PutUint16(buffer[14:], uint16(2*(len(shown)-1)))
	for i, word := range names {
		binary.LittleEndian.PutUint16(buffer[16+2*i:], word)
	}
	name, err := windows.UTF16PtrFromString(link)
	if err != nil {
		t.Fatal(err)
	}
	folder, err := windows.CreateFile(name, windows.GENERIC_WRITE, 0, nil, windows.OPEN_EXISTING,
		windows.FILE_FLAG_OPEN_REPARSE_POINT|windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(folder)
	var returned uint32
	if err := windows.DeviceIoControl(folder, windows.FSCTL_SET_REPARSE_POINT, &buffer[0], uint32(len(buffer)), nil, 0, &returned, nil); err != nil {
		t.Fatalf("making %s a junction to %s: %v", link, target, err)
	}
}

// makeCaseSensitive makes the empty folder dir tell capitals apart, for itself and the folders made in it
// (FileCaseSensitiveInformation), as `fsutil file setCaseSensitiveInfo` does.
func makeCaseSensitive(dir string) error {
	name, err := windows.UTF16PtrFromString(dir)
	if err != nil {
		return err
	}
	folder, err := windows.CreateFile(name, windows.FILE_WRITE_ATTRIBUTES,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil, windows.OPEN_EXISTING,
		windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(folder)
	flags := uint32(windows.FILE_CS_FLAG_CASE_SENSITIVE_DIR)
	var status windows.IO_STATUS_BLOCK
	return windows.NtSetInformationFile(folder, &status, (*byte)(unsafe.Pointer(&flags)), uint32(unsafe.Sizeof(flags)), windows.FileCaseSensitiveInformation)
}

// goArgsEchoVariable makes this test program print the os.Args Go's runtime gave it, as JSON, and end
// (TestEchoOwnArgsForGoArgs).
const goArgsEchoVariable = "SMOLCORP_ECHO_OWN_ARGS"

func TestEchoOwnArgsForGoArgs(t *testing.T) {
	if os.Getenv(goArgsEchoVariable) != "1" {
		return
	}
	_ = json.NewEncoder(os.Stdout).Encode(os.Args)
	os.Exit(0)
}

// goArgs splits a command line into the very words Go's runtime gives a program started with it (RTRMBWIN O5): this
// test program, started with each line as its whole command line (odd quoting, backslashes, runs of quotes, a quoted
// name running into a word), prints its os.Args, and goArgs of the line must be them. The reader rests on this: the
// smolcorp program is Go, so these are the words its login runs with. Each line starts its own run with
// -test.run and "--" straight after the program's word, so the program runs only the echo and reads no odd word as
// a flag: the odd words all come after the "--" (RTRMBCOMBINE O2).
func TestOnWindowsGoArgsIsWhatGoGivesAProgram(t *testing.T) {
	run := "-test.run=^TestEchoOwnArgsForGoArgs$"
	echo := " " + run + " --"
	// The program's word is one of these only, each with the name Go gives the program written out by hand. They're
	// checked first, on their own, before any child starts: a word that would run into the echo's would make the
	// program run every test, so the row stops there.
	programs := []struct{ word, name string }{
		{`smolcorp`, `smolcorp`},
		{`"smolcorp-cli.exe"`, `smolcorp-cli.exe`},
		{`"C:\Program Files\Smolcorp\smolcorp-cli.exe"`, `C:\Program Files\Smolcorp\smolcorp-cli.exe`},
		{`"C:\Smolcorp\smolcorp-cli.exe"gm`, `C:\Smolcorp\smolcorp-cli.exegm`},
		{`"a ""quoted"""`, `a "quoted"`},
		{`x\"y`, `x"y`},
	}
	for _, p := range programs {
		if words := goArgs(p.word + echo); !slices.Equal(words, []string{p.name, run, "--"}) {
			t.Fatalf("the program's word %s reads %q, not %q with the echo's words apart: no program is started", p.word, words, p.name)
		}
	}
	at := func(program int, odd string) string { return programs[program].word + echo + odd }
	lines := []string{at(2, " gm login -- claude")}
	for program := range programs {
		lines = append(lines, at(program, ""))
	}
	for _, row := range winCommandLines {
		lines = append(lines, at(1, " "+row.line))
	}
	for _, odd := range []string{`"a""b c"`, `"a"""b"`, `""""`, `a\\"b c"`, `a\\\"b`, `"\\"`, `" "`, `""`, "\t\"x y\"\t",
		`a"b"c`, `"a\b\"`, `\\server\share\`, `"say ""hi"""`, `"""a"""`} {
		lines = append(lines, at(0, " "+odd), at(0, " gm login -- claude --name "+odd+" --resume "+rmbID))
	}
	for _, line := range lines {
		cmd := exec.Command(os.Args[0])
		cmd.SysProcAttr = &syscall.SysProcAttr{CmdLine: line}
		cmd.Env = append(os.Environ(), goArgsEchoVariable+"=1")
		out, err := cmd.Output()
		if err != nil {
			t.Errorf("%q: the program started with it: %v\n%s", line, err, out)
			continue
		}
		var given []string
		if err := json.Unmarshal(out, &given); err != nil {
			t.Errorf("%q: the program printed %q: %v", line, out, err)
			continue
		}
		if got := goArgs(line); !slices.Equal(got, given) {
			t.Errorf("%q: goArgs %q, Go gave the program %q", line, got, given)
		}
	}
}

// A desk's launcher is stamped by the process holding its connection to this app, and that process's start as
// GetProcessTimes says it, which is the process list's.
func TestOnWindowsADesksLauncherIsStampedAsTheListSaysIt(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	conn, err := net.Dial("tcp", listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	accepted, err := listener.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer accepted.Close()
	tab := &launcherTab{office: true}
	tab.connected(conn.LocalAddr().String(), listener.Addr().String())
	pid, started := tab.stamp()
	listed := processesListed()[uint32(os.Getpid())].created
	if pid != os.Getpid() || started <= 0 || started != listed || launcherStartedAt(pid) != listed {
		t.Errorf("stamped %d at %d, this test is %d, listed at %d", pid, started, os.Getpid(), listed)
	}
}

// Credential Manager, for real, under a name of the test's own (never smolcorp-gm:remembered-gm): nothing kept reads
// none, a remove of none is done, the grant is kept and read back whole, and removed. As this version ships the store
// is on (rememberLive, since RMB-UI), and a test binary's own store is still none at all.
func TestOnWindowsCredentialManagerKeepsAndForgetsTheGrant(t *testing.T) {
	if !rememberLive {
		t.Error("Windows' store for a remembered General Manager is off as this version ships: RMB-UI turned it on")
	}
	if _, none := rememberStoreHere(nil).(noRememberStore); !none {
		t.Error("a test binary reaches the real store")
	}
	turnOn(t, &rememberLive)
	if _, none := rememberStoreHere(nil).(noRememberStore); !none {
		t.Error("with the store on, a test binary reaches the real store")
	}
	store := credentialRememberStore("smolcorp-gm-test-"+randomKey()[:12], rememberAccount)
	t.Cleanup(func() { _ = store.remove() })
	if g, err := store.read(); g != nil || err != nil {
		t.Errorf("nothing kept reads %v %v", g, err)
	}
	if err := store.remove(); err != nil {
		t.Errorf("a remove of none: %v", err)
	}
	g := rememberGrant{V: 1, ID: "kept", Argv: []string{"claude", "--resume", rmbID}, Resume: rmbID, Folder: `C:\work\wonder`, Generation: 2}
	if err := store.write(g); err != nil {
		t.Fatal(err)
	}
	if got, err := store.read(); err != nil || got == nil || got.ID != "kept" || !slices.Equal(got.Argv, g.Argv) || got.Generation != 2 {
		t.Errorf("read back %+v %v", got, err)
	}
	if err := store.remove(); err != nil {
		t.Errorf("remove: %v", err)
	}
	if got, err := store.read(); got != nil || err != nil {
		t.Errorf("after the remove: %v %v", got, err)
	}
}
