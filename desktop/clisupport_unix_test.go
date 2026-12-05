//go:build !windows

package desktop

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/Sauzze/smolcorp/internal/appdirs"
	"github.com/Sauzze/smolcorp/internal/gm"
	"github.com/Sauzze/smolcorp/internal/guard"
	"github.com/Sauzze/smolcorp/internal/sandbox"
)

func init() { cliWalk = cliWalkStandIn }

// cliWalkStandIn is a run of smolcorp for the walk: the office's folder as found, the decision as main makes it
// (UseSupportFolder), the folder decided said on stderr, then the command as main's switch runs it.
func cliWalkStandIn(encoded string) int {
	var walk struct {
		Office string
		Args   []string
	}
	if json.Unmarshal([]byte(encoded), &walk) != nil || !filepath.IsAbs(walk.Office) {
		return 3
	}
	_ = os.RemoveAll(supportDir) // the test program's own, unused here
	pointSupportAt(walk.Office)
	homeDir = os.Getenv("HOME")
	if err := UseSupportFolder(walk.Args); err != nil {
		fmt.Fprintln(os.Stderr, "smolcorp:", err)
		return 2
	}
	fmt.Fprintln(os.Stderr, "walk: support "+supportDir)
	return cliWalkCommand(walk.Args)
}

// cliWalkCommand is cmd/smolcorp's switch, for the commands the walk runs. The app and the server aren't started (no
// copy of Smolcorp runs on this computer for a test): their folder is the decision above. Nor the Mac app's engine,
// which only its app starts (its folder is given, RunCore), nor a Linux desk's ssh connection.
func cliWalkCommand(args []string) int {
	switch commandOf(args) {
	case "", "serve", "core", "version", "--version", "help", "--help", "-h":
		return 0
	case "run":
		return RunLauncher(args[1:])
	case "hook":
		return RunHook(args[1:])
	case "api-key-helper":
		return RunAPIKeyHelper(args[1:])
	case "desk-start":
		return RunDeskStart(args[1:])
	case "tmux":
		return RunTmux(args[1:])
	case "attach":
		return RunAttach(args[1:])
	case "sandbox connect":
		if runtime.GOOS == "linux" {
			return 0
		}
		return sandbox.RunConnect(args[2:], os.Stdin, os.Stdout, os.Stderr)
	case "sandbox":
		return RunSandboxUsed()
	case "setup":
		return RunSetup(args[1:])
	case "demo":
		return RunDemo(args[1:])
	case "gm":
		return gm.Run(args[1:], os.Stdout, os.Stderr)
	case "status", "desks", "say", "hire", "open":
		return gm.RunPeople(args[0], args[1:], os.Stdout, os.Stderr)
	case "guard":
		return guard.Run(args[1:], os.Stdin, os.Stdout, os.Stderr)
	case "mcp":
		return gm.RunMCP(args[1:], os.Stdin, os.Stdout, os.Stderr)
	case "quit":
		return RunQuit()
	case "hold":
		return RunHold(args[1:])
	}
	return 3
}

// keyWatch says which of its FIFOs a process opened to read: a FIFO's write end opens without blocking only while a
// reader has it open, so a read of one is seen as it happens (and then given nothing, so the reader goes on).
type keyWatch struct {
	mu     sync.Mutex
	opened []string
	stop   chan struct{}
	done   chan struct{}
}

func watchKeyFiles(t *testing.T, paths []string) *keyWatch {
	t.Helper()
	for _, path := range paths {
		if err := syscall.Mkfifo(path, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	w := &keyWatch{stop: make(chan struct{}), done: make(chan struct{})}
	go func() {
		defer close(w.done)
		for {
			for _, path := range paths {
				if fd, err := syscall.Open(path, syscall.O_WRONLY|syscall.O_NONBLOCK|syscall.O_CLOEXEC, 0); err == nil {
					syscall.Close(fd)
					w.mu.Lock()
					w.opened = append(w.opened, path)
					w.mu.Unlock()
				}
			}
			select {
			case <-w.stop:
				return
			case <-time.After(time.Millisecond):
			}
		}
	}()
	t.Cleanup(func() { w.end() })
	return w
}

// take ends nothing: it gives what was opened since the last take.
func (w *keyWatch) take() []string {
	w.mu.Lock()
	defer w.mu.Unlock()
	opened := w.opened
	w.opened = nil
	return opened
}

func (w *keyWatch) end() {
	select {
	case <-w.stop:
	default:
		close(w.stop)
	}
	<-w.done
}

// newOfficeStandIn is a Smolcorp stand-in on a port of its own that answers 404 to everything, the challenge
// included, and keeps every key it was sent (officeStandIn, officeproof_test.go).
func newOfficeStandIn(t *testing.T) *officeStandIn { return newOfficeStandInFor(t, nil) }

// walkArgs are the words the walk runs each command with: ones that reach the command's reads of the support folder
// and its keys, if it has any, and never start an app, a server, an agent or tmux.
func walkArgs(port int) map[string][]string {
	return map[string][]string{
		"":                nil,
		"serve":           {"serve"},
		"run":             {"run", "--hire", strings.Repeat("AB", 16), "--hire-id", "walk-1", "--role", "tester"},
		"hook":            {"hook", "--port", strconv.Itoa(port), "claude"},
		"api-key-helper":  {"api-key-helper"},
		"desk-start":      {"desk-start"},
		"tmux":            {"tmux", "ls"},
		"attach":          {"attach"},
		"sandbox connect": {"sandbox", "connect"},
		"sandbox":         {"sandbox", "used"},
		"setup":           {"setup", "--check"},
		"demo":            {"demo", "no-such-word"},
		"gm":              {"gm", "help"},
		"status":          {"status"},
		"desks":           {"desks"},
		"say":             {"say"},
		"hire":            {"hire"},
		"open":            {"open"},
		"guard":           {"guard"},
		"mcp":             {"mcp"},
		"quit":            {"quit"},
		"hold":            {"hold"},
		"core":            {"core"},
		"version":         {"version"},
		"--version":       {"--version"},
		"help":            {"help"},
		"--help":          {"--help"},
		"-h":              {"-h"},
	}
}

// The walk the owner asked for (FXCLISUPPORT, FXCLISUPPORTR1): every command of smolcorp's, in a process of its own, as
// main runs it, under a home of its own whose office folder (and the one internal/gm and the guard find under that
// home) holds its keys as FIFOs, every key the sandbox denies and the office's record among them, so any open of one is
// seen.
//   - A test copy's port and folder: no command opens the office's keys or record, each decided command uses the
//     copy's folder, and only the copy's keys reach the copy.
//   - The port alone, with a record naming it, a live but unrelated pid recorded, and a stand-in there that can't
//     answer the challenge: no command opens a key, nothing is sent, the hook drops its event, and run, setup and quit
//     refuse in words (quit leaves the recorded process alone).
//   - The port alone, with the office there that proves it (TestTheOfficeOnItsOwnPortTakesItsCommands).
func TestEverySubcommandKeepsToItsOwnSupportFolder(t *testing.T) {
	root := t.TempDir()
	temp := filepath.Join(root, "tmp")
	copyFolder := filepath.Join(root, "copy")
	for _, dir := range []string{copyFolder, temp} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	writeFile(t, filepath.Join(copyFolder, "hook-key"), "test-key-fake\n")
	writeFile(t, filepath.Join(copyFolder, "selftest-key"), "selftest-key-fake\n")
	copyOffice := newOfficeStandIn(t)
	words := walkArgs(copyOffice.port)
	var commands []string
	for command := range supportWays {
		if _, ok := words[command]; !ok {
			t.Errorf("the walk has no words for %q", command)
		}
		commands = append(commands, command)
	}
	sort.Strings(commands)

	// A home of its own, with its office's folder and the one its home gives (gm's and the guard's), each holding the
	// keys named as FIFOs.
	type home struct {
		home, configBase, office string
		watch                    *keyWatch
	}
	newHome := func(name string, fifos []string) home {
		h := home{home: filepath.Join(root, name, "home"), office: filepath.Join(root, name, "office")}
		h.configBase = filepath.Join(h.home, ".config")
		if runtime.GOOS == "darwin" {
			h.configBase = filepath.Join(h.home, "Library", "Application Support")
		}
		homeOffice := appdirs.ResolveIn(h.configBase, runtime.GOOS)
		var paths []string
		for _, dir := range []string{h.home, h.office, homeOffice} {
			if err := os.MkdirAll(dir, 0o700); err != nil {
				t.Fatal(err)
			}
		}
		for _, dir := range []string{h.office, homeOffice} {
			for _, name := range fifos {
				paths = append(paths, filepath.Join(dir, name))
			}
		}
		h.watch = watchKeyFiles(t, paths)
		return h
	}
	run := func(h home, command string, named bool) (int, string) {
		args := words[command]
		encoded, _ := json.Marshal(map[string]any{"Office": h.office, "Args": args})
		cmd := exec.Command(os.Args[0], "-test.run=^$")
		cmd.Env = []string{cliWalkVariable + "=" + string(encoded), "HOME=" + h.home, "XDG_CONFIG_HOME=" + h.configBase,
			"TMPDIR=" + temp, "PATH=/usr/bin:/bin", "LANG=en_US.UTF-8", "SMOLCORP_PORT=" + strconv.Itoa(copyOffice.port),
			"SMOLCORP_SESSION=walk"}
		if named {
			cmd.Env = append(cmd.Env, testSupportVariable+"="+copyFolder)
		}
		if command == "tmux" {
			cmd.Env = append(cmd.Env, hireKeyEnvironment+"=walk-fake") // refused as a desk's, once its folder is decided
		}
		if command == "hook" {
			cmd.Stdin = strings.NewReader(`{"hook_event_name":"SessionStart","session_id":"walk","cwd":"/"}`)
		}
		timer := time.AfterFunc(60*time.Second, func() {
			if cmd.Process != nil {
				_ = cmd.Process.Kill()
			}
		})
		defer timer.Stop()
		output, _ := cmd.CombinedOutput()
		return cmd.ProcessState.ExitCode(), string(output)
	}

	// A test copy's port and its own folder: every key and the record are FIFOs.
	named := newHome("named", supportKeyNames)
	for _, command := range commands {
		way := supportWays[command]
		code, said := run(named, command, true)
		if opened := named.watch.take(); len(opened) > 0 {
			t.Errorf("%q (%s), a test copy's folder named: opened the office's %q", command, way, opened)
		}
		sent := copyOffice.take()
		for _, s := range sent {
			if !strings.HasSuffix(s, "="+"test-key-fake") && !strings.HasSuffix(s, "="+"selftest-key-fake") {
				t.Errorf("%q sent %q to the copy", command, s)
			}
		}
		if way == supportDecidedFirst && !strings.Contains(said, "walk: support "+copyFolder+"\n") {
			t.Errorf("%q (%s) didn't use the copy's folder: exit %d, %q", command, way, code, said)
		}
		if way != supportDecidedFirst && strings.Contains(said, "walk: support "+copyFolder+"\n") {
			t.Errorf("%q (%s) moved to the copy's folder: %q", command, way, said)
		}
		want := map[string]string{"run": hireStartPath + " " + hookKeyHeader + "=test-key-fake", "hook": "/hook " + hookKeyHeader + "=test-key-fake",
			"setup": "/setup/selftest " + selftestKeyHeader + "=selftest-key-fake"}[command]
		if want != "" && !slices.Contains(sent, want) {
			t.Errorf("%q didn't send the copy its own key: sent %q (exit %d, %q)", command, sent, code, said)
		}
	}

	// The port alone: the office on a port of its own, its record naming the port, a live process recorded as its pid,
	// and a stand-in there that can't answer. Every key but the record (read, by design) is a FIFO.
	alone := newHome("alone", slices.DeleteFunc(slices.Clone(supportKeyNames), func(name string) bool { return name == officeProofName }))
	secret := make([]byte, 32)
	writeRecord(t, alone.office, copyOffice.port, secret)
	unrelated := exec.Command("/bin/sleep", "60")
	if err := unrelated.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = unrelated.Process.Kill(); _ = unrelated.Wait() })
	pid := strconv.Itoa(unrelated.Process.Pid) + "\n"
	writeFile(t, filepath.Join(alone.office, "smolcorp.pid"), pid)
	for _, command := range commands {
		way := supportWays[command]
		code, said := run(alone, command, false)
		// `smolcorp hold` (a Mac's) reads its folder's hold key: the office's own folder, a seal on this computer only,
		// never sent (holdcli.go); the folder is the office's as found, whichever port is named.
		opened := alone.watch.take()
		if command == "hold" {
			opened = slices.DeleteFunc(opened, func(path string) bool { return path == filepath.Join(alone.office, "hold-key") })
		}
		if len(opened) > 0 {
			t.Errorf("%q (%s), the port alone: opened the office's %q", command, way, opened)
		}
		if sent := copyOffice.take(); len(sent) > 0 {
			t.Errorf("%q (%s), the port alone: sent %q", command, way, sent)
		}
		if way == supportDecidedFirst && !strings.Contains(said, "walk: support "+alone.office+"\n") {
			t.Errorf("%q (%s), the port alone: not the office's folder: exit %d, %q", command, way, code, said)
		}
		switch command {
		case "run", "setup", "quit":
			if code == 0 || !strings.Contains(said, "didn't prove it is that office") || !strings.Contains(said, "so nothing was read or sent") {
				t.Errorf("%q, the port alone, unproved: exit %d, %q, want the refusal", command, code, said)
			}
		case "hook":
			if !strings.Contains(said, "event dropped ("+dropNoKey+")") {
				t.Errorf("the hook, the port alone, unproved: %q", said)
			}
		}
	}
	if data, _ := os.ReadFile(filepath.Join(alone.office, "smolcorp.pid")); string(data) != pid || unrelated.ProcessState != nil || unrelated.Process.Signal(syscall.Signal(0)) != nil {
		t.Errorf("quit touched the recorded process or its record: %q", data)
	}
}

// The real office on a port of its own (FXCLISUPPORTR1's row, 7790 standing for any port): with the port alone and its
// home, run, the hook, setup and quit, each in a process of its own as main runs it, pass the challenge of the office
// that wrote the folder's record and use that folder: the office gets its own hook and check keys, and quit goes on
// to the record of its pid.
func TestTheOfficeOnItsOwnPortTakesItsCommands(t *testing.T) {
	root := t.TempDir()
	home, temp := filepath.Join(root, "home"), filepath.Join(root, "tmp")
	configBase := filepath.Join(home, ".config")
	if runtime.GOOS == "darwin" {
		configBase = filepath.Join(home, "Library", "Application Support")
	}
	office := appdirs.ResolveIn(configBase, runtime.GOOS)
	for _, dir := range []string{office, temp} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	writeFile(t, filepath.Join(office, "hook-key"), "office-key-fake\n")
	writeFile(t, filepath.Join(office, "selftest-key"), "office-check-fake\n")
	secret := make([]byte, 32)
	secret[0] = 7
	stand := newOfficeStandInFor(t, secret)
	writeRecord(t, office, stand.port, secret)
	words := walkArgs(stand.port)
	for _, command := range []string{"run", "hook", "setup", "quit"} {
		encoded, _ := json.Marshal(map[string]any{"Office": office, "Args": words[command]})
		cmd := exec.Command(os.Args[0], "-test.run=^$")
		cmd.Env = []string{cliWalkVariable + "=" + string(encoded), "HOME=" + home, "XDG_CONFIG_HOME=" + configBase,
			"TMPDIR=" + temp, "PATH=/usr/bin:/bin", "LANG=en_US.UTF-8", "SMOLCORP_PORT=" + strconv.Itoa(stand.port), "SMOLCORP_SESSION=walk"}
		if command == "hook" {
			cmd.Stdin = strings.NewReader(`{"hook_event_name":"SessionStart","session_id":"walk","cwd":"/"}`)
		}
		output, _ := cmd.CombinedOutput()
		said := string(output)
		sent := stand.take()
		if !strings.Contains(said, "walk: support "+office+"\n") || strings.Contains(said, "didn't prove") || strings.Contains(said, "nothing was read or sent") {
			t.Errorf("%q: %q", command, said)
		}
		want := map[string]string{"run": hireStartPath + " " + hookKeyHeader + "=office-key-fake", "hook": "/hook " + hookKeyHeader + "=office-key-fake",
			"setup": "/setup/selftest " + selftestKeyHeader + "=office-check-fake"}[command]
		if want != "" && !slices.Contains(sent, want) {
			t.Errorf("%q didn't send the office its own key: sent %q (%q)", command, sent, said)
		}
		if command == "quit" && (len(sent) > 0 || !strings.Contains(said, "Smolcorp isn't running (no record of it for this user)")) {
			t.Errorf("quit, past the challenge: sent %q, %q", sent, said)
		}
	}
}

// N1 (RT126CLISUPPORT): a test copy's key that is a link, soft or hard, to the office's own key is never read, by the
// launcher's gate, setup's or the hook's; the office's own key, aimed at its own port elsewhere, never through a link.
func TestAKeyThatIsALinkIsNeverRead(t *testing.T) {
	isolate(t)
	keepOfficeProof(t)
	reads := seeKeyReads(t)
	writeFile(t, hookKeyFile, "office-key-fake\n")
	office := supportDir
	selftest := filepath.Join(office, "selftest-key")
	writeFile(t, selftest, "office-check-fake\n")
	for _, how := range []string{"soft", "hard"} {
		copyFolder := t.TempDir()
		link := os.Symlink
		if how == "hard" {
			link = os.Link
		}
		for _, name := range []string{"hook-key", "selftest-key"} {
			if err := link(filepath.Join(office, name), filepath.Join(copyFolder, name)); err != nil {
				t.Fatal(err)
			}
		}
		supportDecided.Store(&supportDecision{port: 7799, test: true, found: office})
		*reads = nil
		if key, err := officeKey(filepath.Join(copyFolder, "hook-key"), 7799); err == nil || key != "" || len(*reads) != 0 {
			t.Errorf("%s link, the launcher's gate: %q %v, read %q", how, key, err, *reads)
		}
		if key, err := officeKey(filepath.Join(copyFolder, "selftest-key"), 7799); err == nil || key != "" || len(*reads) != 0 {
			t.Errorf("%s link, setup's key: %q %v, read %q", how, key, err, *reads)
		}
		supportDecided.Store(nil)
		if key, err := hookKeyFor(7799, envOf(copyFolder), func(p string) ([]byte, error) {
			t.Errorf("%s link, the hook read %s", how, p)
			return nil, nil
		}); err == nil || key != "" {
			t.Errorf("%s link, the hook: %q %v", how, key, err)
		}
	}
	// A copy's own key, a file of its own, is read.
	copyFolder := t.TempDir()
	writeFile(t, filepath.Join(copyFolder, "hook-key"), "copy-key-fake\n")
	supportDecided.Store(&supportDecision{port: 7799, test: true, found: office})
	if key, err := officeKey(filepath.Join(copyFolder, "hook-key"), 7799); err != nil || key != "copy-key-fake" {
		t.Errorf("the copy's own key: %q %v", key, err)
	}
	// The office on a port of its own, proved, whose hook-key is a link: refused.
	secret := make([]byte, 32)
	stand := newOfficeStandInFor(t, secret)
	writeRecord(t, office, stand.port, secret)
	elsewhere := filepath.Join(t.TempDir(), "key")
	writeFile(t, elsewhere, "elsewhere-key-fake\n")
	linked := filepath.Join(office, "linked-hook-key")
	if err := os.Symlink(elsewhere, linked); err != nil {
		t.Fatal(err)
	}
	supportDecided.Store(&supportDecision{port: stand.port, found: office})
	*reads = nil
	if key, err := officeKey(linked, stand.port); err == nil || key != "" || len(*reads) != 0 {
		t.Errorf("the office's key through a link, for its own port: %q %v, read %q", key, err, *reads)
	}
	if key, err := officeKey(hookKeyFile, stand.port); err != nil || key != "office-key-fake" {
		t.Errorf("the office's own key, for its own port: %q %v", key, err)
	}
}

// The launcher (FXCLISUPPORT's blocker B): a stand-in Smolcorp on a test copy's port gets the copy's key from the
// launcher, never the one in the launcher's own folder as found; with the port alone the launcher refuses in words and
// sends nothing unless what listens there proves it is that folder's office. (On the office's own port it reads the office's key: TestTheLauncherReadsNoKeyForAPortItsFolderIsntFor.)
func TestTheLauncherSendsATestCopyOnlyItsOwnKey(t *testing.T) {
	copyOffice := newOfficeStandIn(t)
	copyFolder := t.TempDir()
	writeFile(t, filepath.Join(copyFolder, "hook-key"), "test-key-fake\n")
	launcher := func(named string) (int, string) {
		args, _ := json.Marshal([]string{"--hire", strings.Repeat("AB", 16), "--hire-id", "walk-1", "--role", "tester"})
		cmd := exec.Command(os.Args[0], "-test.run=^$")
		cmd.Env = append(os.Environ(), launcherStandInVariable+"="+string(args), launcherStandInAsMainVariable+"="+named,
			launcherStandInKeyVariable+"=default-key-fake", "SMOLCORP_PORT="+strconv.Itoa(copyOffice.port))
		output, _ := cmd.CombinedOutput()
		return cmd.ProcessState.ExitCode(), string(output)
	}
	code, said := launcher(copyFolder)
	if sent := copyOffice.take(); !slices.Equal(sent, []string{hireStartPath + " " + hookKeyHeader + "=test-key-fake"}) {
		t.Errorf("the copy got %q (exit %d, %q)", sent, code, said)
	}
	// The port alone, and what listens there can't prove it is the office of the launcher's folder: refused, nothing sent.
	code, said = launcher("-")
	if sent := copyOffice.take(); len(sent) > 0 || code != 2 || !strings.Contains(said, "so nothing was read or sent") ||
		!strings.Contains(said, "the office's keys go to another port only once the Smolcorp there proves it") {
		t.Errorf("the port alone: sent %q, exit %d, %q", sent, code, said)
	}
}

// RT126CLISUPPORTR2 O4′ (M3): a named folder whose record can't be looked at is an office's, never a test copy's: a
// named path that is a file, a folder that can't be read, a record that is a dangling link. Only a folder with no
// record in it, or none at all, is a test copy's.
func TestANamedFolderWhoseRecordCantBeLookedAtIsAnOffices(t *testing.T) {
	isolate(t)
	if os.Geteuid() == 0 {
		t.Skip("root looks into any folder")
	}
	home, root := t.TempDir(), t.TempDir()
	file := filepath.Join(root, "a-file")
	writeFile(t, file, "not a folder\n")
	locked, dangling, empty := filepath.Join(root, "locked"), filepath.Join(root, "dangling"), filepath.Join(root, "empty")
	for _, dir := range []string{locked, dangling, empty} {
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(filepath.Join(root, "nowhere"), filepath.Join(dangling, officeProofName)); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(locked, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(locked, 0o700) })
	onPort(t, 7796)
	for _, c := range []struct {
		what, folder string
		test         bool
	}{
		{"a file", file, false}, {"a folder that can't be read", locked, false}, {"a dangling link", dangling, false},
		{"an empty folder", empty, true}, {"no folder", filepath.Join(root, "missing"), true},
	} {
		if dir, test, err := supportForFound(7796, envOf(c.folder), home); err != nil || test != c.test || dir != c.folder {
			t.Errorf("%s: decided %q, test copy %v, %v; want test copy %v", c.what, dir, test, err, c.test)
		}
	}
}
