//go:build !windows

package desktop

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
)

// FXDEADHIRES (deaddesk.go): at the start, an open desk on a tmux server of its own whose session is provably gone
// is marked failed, its row alone; anything in doubt is kept. The sockets are the test's own: a stand-in server that
// listens, and files left by a listener closed without taking its file away. No tmux runs.

// deadDeskLines are the start's lines about desks it marked failed, in d's event log.
func deadDeskLines(d *Deck) []string {
	var lines []string
	found, _, _ := d.events.entries(0, eventsLimitMost)
	for _, e := range found {
		if e.Kind == eventKindDeadDesk {
			lines = append(lines, e.Detail)
		}
	}
	return lines
}

// deadSocketFolder is a short folder for a test's sockets (a socket's path is at most 104 bytes on a Mac).
func deadSocketFolder(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "dd")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	return physical(dir)
}

// liveSocket is a stand-in tmux server at path: it holds each connection until the asker closes it.
func liveSocket(t *testing.T, path string) {
	t.Helper()
	listener, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go func() { _, _ = io.Copy(io.Discard, conn); conn.Close() }()
		}
	}()
}

// deadSocket is a socket file at path that no server listens on any more, as an ended tmux server leaves it.
func deadSocket(t *testing.T, path string) {
	t.Helper()
	listener, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	listener.(*net.UnixListener).SetUnlinkOnClose(false)
	listener.Close()
	if info, err := os.Lstat(path); err != nil || info.Mode().Type() != fs.ModeSocket {
		t.Fatalf("no dead socket at %s: %v", path, err)
	}
}

// deskFilesOf is every entry under each root, by path: its kind and permissions, a file's size and sum, a link's target,
// a socket's inode. A walk that can't read something says so.
func deskFilesOf(t *testing.T, roots ...string) map[string]string {
	t.Helper()
	tree := map[string]string{}
	for _, root := range roots {
		err := filepath.WalkDir(root, func(path string, e fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			info, err := os.Lstat(path)
			if err != nil {
				return err
			}
			what := info.Mode().String()
			switch {
			case info.Mode().IsRegular():
				data, err := os.ReadFile(path)
				if err != nil {
					return err
				}
				sum := sha256.Sum256(data)
				what += fmt.Sprintf(" %d %s", len(data), hex.EncodeToString(sum[:]))
			case info.Mode().Type() == fs.ModeSymlink:
				to, _ := os.Readlink(path)
				what += " -> " + to
			case info.Mode().Type() == fs.ModeSocket:
				what += fmt.Sprintf(" inode %d", info.Sys().(*syscall.Stat_t).Ino)
			}
			tree[path] = what
			return nil
		})
		if err != nil {
			t.Fatalf("walk %s: %v", root, err)
		}
	}
	return tree
}

// putRows writes hires as the registry, through its own writer, each with a hook key of its own, as every desk 1.26
// starts is given one (hookkeys.go): a row without one is a hire from before the update, which the sweep leaves alone
// (FXDEADHIRESUPG).
func putRows(t *testing.T, hires ...Hire) {
	t.Helper()
	frontDeskMu.Lock()
	file := readRegistry(registryPath(), true)
	file.hires = append(file.hires, hires...)
	if file.hookKeys == nil {
		file.hookKeys = map[string]string{}
	}
	for _, h := range hires {
		file.hookKeys[h.ID] = hashKey("fake-hook-key-" + h.ID)
	}
	err := file.save(registryPath())
	frontDeskMu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
}

// deadDeskRow is an open desk's row, id, working in its own worktree under trees, its server at socket.
func deadDeskRow(t *testing.T, id, repo, trees, socket string) Hire {
	t.Helper()
	tree := filepath.Join(trees, id)
	if _, err := os.Stat(tree); err != nil { // a real worktree is left clean, as one git would take away
		writeRepoFile(t, tree, "work.txt", "half done by "+id+"\n")
		writeRepoFile(t, tree, ".claude/settings.json", "{}\n")
	}
	if err := os.MkdirAll(hireFolder(supportDir, id), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := makeDeskTemp(supportDir, id); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(deskTempFolder(supportDir, id), "scratch.txt"), []byte(id), 0o600); err != nil {
		t.Fatal(err)
	}
	return Hire{ID: id, Name: "Desk " + id, Role: "janitor", Folder: keptPath(repo), Worktree: keptPath(tree), Repo: repo,
		Branch: "desk-" + id, TmuxSocket: socket, State: "working", Started: 1794000000000}
}

// rowsByID are the registry's rows by id.
func rowsByID(t *testing.T) map[string]Hire {
	t.Helper()
	rows := map[string]Hire{}
	for _, h := range registered(t) {
		rows[h.ID] = h
	}
	return rows
}

// As in a real office: 18 working desks, 1 with its server up, 14 whose socket file is left with no server, 2 whose
// file is gone, and 1 with no socket on its row (a desk in a window of its own). The 16 provably ended are marked
// failed, a line each and one on Setup; the live one and the one with no socket stay working. Every folder, worktree,
// branch, file, desk temp folder and socket file is as it was, and the fired desks' sweep of temp folders keeps theirs.
// A second start marks nothing more and says nothing again.
func TestTheStartMarksFailedTheDesksWhoseSessionHadEndedAndRemovesNothing(t *testing.T) {
	d := newTestDeck(t)
	repo := aGitRepo(t)
	trees := physical(t.TempDir())
	sockets := deadSocketFolder(t)
	// The first dead desk's worktree is a real one, on its own branch: its branch and git's record of it stay too.
	gitRepoCmd(t, repo, "worktree", "add", "-q", "-b", "desk-dd01", filepath.Join(trees, "dd01"))
	var rows []Hire
	for i := 0; i < 18; i++ {
		id := fmt.Sprintf("dd%02d", i)
		socket := filepath.Join(sockets, id)
		switch {
		case i == 0:
			liveSocket(t, socket)
		case i <= 14:
			deadSocket(t, socket)
		case i <= 16: // its file is gone
		default:
			socket = ""
		}
		row := deadDeskRow(t, id, repo, trees, socket)
		if i == 3 {
			row.Notes = "on the README"
		}
		rows = append(rows, row)
	}
	putRows(t, rows...)
	before := deskFilesOf(t, repo, trees, sockets, filepath.Join(supportDir, "hires"))
	branches := gitRepoCmd(t, repo, "branch", "--list")
	worktrees := gitRepoCmd(t, repo, "worktree", "list", "--porcelain")

	d.sweepDeadDesks()
	claudeWorkers.Wait()

	now := rowsByID(t)
	var failed []string
	for _, row := range rows {
		h := now[row.ID]
		if h.State == "failed" {
			failed = append(failed, h.ID)
			want := deadDeskNote
			if row.Notes != "" {
				want += "\n" + row.Notes
			}
			if h.Notes != want {
				t.Errorf("%s's notes: %q", h.ID, h.Notes)
			}
		} else if h.State != "working" || h.Notes != row.Notes {
			t.Errorf("%s: %+v", h.ID, h)
		}
		// Only its state and notes change.
		h.State, h.Notes = row.State, row.Notes
		if !reflect.DeepEqual(h, row) {
			t.Errorf("%s's row changed past its state:\n%+v\n%+v", row.ID, h, row)
		}
	}
	var want []string
	for i := 1; i <= 16; i++ {
		want = append(want, fmt.Sprintf("dd%02d", i))
	}
	if !reflect.DeepEqual(failed, want) {
		t.Fatalf("marked failed: %q", failed)
	}
	if lines := deadDeskLines(d); len(lines) != 16 || lines[0] != "Desk dd01's session had ended when Smolcorp started, so it's marked failed now. Nothing of it was removed." {
		t.Errorf("the event log: %d %q", len(lines), lines)
	}
	if lines := setupGoneDesks(t, d); !reflect.DeepEqual(lines, []string{"16 desks' sessions had ended when Smolcorp started, so they're marked failed now. Nothing of them was removed."}) {
		t.Errorf("Setup: %q", lines)
	}
	if after := deskFilesOf(t, repo, trees, sockets, filepath.Join(supportDir, "hires")); !reflect.DeepEqual(after, before) {
		t.Errorf("something changed on disk:\nbefore %d entries, after %d", len(before), len(after))
		for path, what := range before {
			if after[path] != what {
				t.Errorf("  %s: %q -> %q", path, what, after[path])
			}
		}
	}
	if gitRepoCmd(t, repo, "branch", "--list") != branches || gitRepoCmd(t, repo, "worktree", "list", "--porcelain") != worktrees {
		t.Error("a branch or a worktree went")
	}

	// The next start's sweep of gone desks' own temp folders keeps a failed desk's (desktemp.go); the sweep of desks
	// marked gone while their session runs lists none of them (no server answers, nothing is ended).
	sweepDeskTemps(supportDir)
	d.sweepGoneDesks()
	if after := deskFilesOf(t, repo, trees, sockets, filepath.Join(supportDir, "hires")); !reflect.DeepEqual(after, before) {
		t.Error("the start's other sweeps took something away")
	}
	if lines := goneDeskLines(d); len(lines) != 0 {
		t.Errorf("listed as still running: %q", lines)
	}

	// A second start finds nothing more: no write, no line.
	registry, _ := os.ReadFile(registryPath())
	d.sweepDeadDesks()
	again, _ := os.ReadFile(registryPath())
	if string(again) != string(registry) || len(deadDeskLines(d)) != 16 {
		t.Errorf("the second start changed something: %d lines", len(deadDeskLines(d)))
	}
}

// Anything in doubt keeps its row open: a start under way or still watched, a Take over, a T3 Code desk, one taken over, a launcher's
// window, a socket behind a folder that can't be read, one whose connect is refused for another reason (no
// permission), a file there that isn't a socket, and a process its row records still running (its pane's, its
// server's). Each has no server behind its socket; a control beside them, the same with nothing in doubt, is marked.
func TestTheStartNeverMarksADeskWhoseEndIsInDoubt(t *testing.T) {
	d := newTestDeck(t)
	repo := physical(t.TempDir())
	trees := physical(t.TempDir())
	sockets := deadSocketFolder(t)
	dead := func(id string) string {
		path := filepath.Join(sockets, id)
		deadSocket(t, path)
		return path
	}
	starting := deadDeskRow(t, "ds01", repo, trees, dead("ds01"))
	takingOver := deadDeskRow(t, "ds02", repo, trees, dead("ds02"))
	t3 := deadDeskRow(t, "ds03", repo, trees, dead("ds03"))
	t3.Engine = t3Engine
	takenOver := deadDeskRow(t, "ds04", repo, trees, dead("ds04"))
	takenOver.T3Session = "c0ffee"
	launcher := deadDeskRow(t, "ds05", repo, trees, dead("ds05"))
	launcher.ViaLauncher = true
	// Behind a folder that can't be read: whether its file is there can't be told.
	shut := filepath.Join(sockets, "shut")
	if err := os.Mkdir(shut, 0o700); err != nil {
		t.Fatal(err)
	}
	deadSocket(t, filepath.Join(shut, "ds06"))
	unreadable := deadDeskRow(t, "ds06", repo, trees, filepath.Join(shut, "ds06"))
	// A socket the core may not write to: its connect is refused for that, not for want of a server.
	denied := deadDeskRow(t, "ds07", repo, trees, dead("ds07"))
	if err := os.Chmod(denied.TmuxSocket, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := net.Dial("unix", denied.TmuxSocket); err == nil || errors.Is(err, syscall.ECONNREFUSED) {
		t.Fatalf("the denied socket's connect: %v", err)
	}
	notSocket := deadDeskRow(t, "ds08", repo, trees, filepath.Join(sockets, "ds08"))
	if err := os.WriteFile(notSocket.TmuxSocket, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	pane := deadDeskRow(t, "ds09", repo, trees, dead("ds09"))
	pane.TmuxPane = os.Getpid() // this test's own process: still running
	server := deadDeskRow(t, "ds10", repo, trees, dead("ds10"))
	server.TmuxServer = os.Getpid()
	control := deadDeskRow(t, "ds11", repo, trees, dead("ds11"))
	// A pane's pid that runs again, but started at another time since: not the desk's, so it doesn't keep it.
	reused := deadDeskRow(t, "ds12", repo, trees, dead("ds12"))
	reused.TmuxPane, reused.TmuxPaneStarted = os.Getpid(), 1
	watched := deadDeskRow(t, "ds13", repo, trees, dead("ds13"))
	watched.State = "starting"
	putRows(t, starting, takingOver, t3, takenOver, launcher, unreadable, denied, notSocket, pane, server, control, reused, watched)

	done := deskStarting(starting.ID)
	watchHire(watched.ID) // its start is over, and this core still watches it: the watch ends it if it must
	defer unwatchHire(watched.ID)
	firing.Lock()
	firing.takingOver[takingOver.ID] = true
	firing.Unlock()
	if err := os.Chmod(shut, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(shut, 0o700); os.Chmod(denied.TmuxSocket, 0o600) })
	d.sweepDeadDesks()
	claudeWorkers.Wait()
	done()
	firing.Lock()
	delete(firing.takingOver, takingOver.ID)
	firing.Unlock()

	var failed []string
	for _, h := range registered(t) {
		if !isOpen(h) {
			failed = append(failed, h.ID)
		}
	}
	if want := []string{"ds11", "ds12"}; !reflect.DeepEqual(failed, want) {
		t.Errorf("marked failed: %q, want only the controls %q", failed, want)
	}
	if lines := deadDeskLines(d); len(lines) != 2 {
		t.Errorf("the event log: %q", lines)
	}
}

// While the records' key can't be read, nothing is marked: the mark would be lost at the restart, as the edit's would.
// Once it can, the next start marks it.
func TestTheStartMarksNoDeskWhileTheRecordsAreHeld(t *testing.T) {
	d := newTestDeck(t)
	sockets := deadSocketFolder(t)
	deadSocket(t, filepath.Join(sockets, "dh01"))
	putRows(t, deadDeskRow(t, "dh01", physical(t.TempDir()), physical(t.TempDir()), filepath.Join(sockets, "dh01")))
	records.mu.Lock()
	was := records.state
	records.state = recordsUnreadable
	records.mu.Unlock()
	d.sweepDeadDesks()
	records.mu.Lock()
	records.state = was
	records.mu.Unlock()
	if h := registered(t)[0]; !isOpen(h) || len(deadDeskLines(d)) != 0 || len(setupGoneDesks(t, d)) != 0 {
		t.Fatalf("marked while held: %+v", h)
	}
	d.sweepDeadDesks()
	claudeWorkers.Wait()
	if h := registered(t)[0]; h.State != "failed" {
		t.Errorf("not marked once readable: %+v", h)
	}
}

// On a Mac, with the records sealed: the mark is written under the registry's seal, which still fits, and the next
// start goes by it with nothing dropped.
func TestOnAMacTheStartsMarkKeepsTheRegistrySealed(t *testing.T) {
	d, _, _, _ := macDeck(t)
	sockets := deadSocketFolder(t)
	liveSocket(t, filepath.Join(sockets, "dm01"))
	deadSocket(t, filepath.Join(sockets, "dm02"))
	repo, trees := physical(t.TempDir()), physical(t.TempDir())
	putRows(t, deadDeskRow(t, "dm01", repo, trees, filepath.Join(sockets, "dm01")), deadDeskRow(t, "dm02", repo, trees, filepath.Join(sockets, "dm02")))
	d.sweepDeadDesks()
	claudeWorkers.Wait()
	data, err := os.ReadFile(registryPath())
	if err != nil || !partSealFits(registryName, data) {
		t.Fatalf("the registry's seal doesn't fit after the mark: %v", err)
	}
	said := recordWords(t)
	restart(t)
	rows := rowsByID(t)
	if len(*said) != 0 || rows["dm01"].State != "working" || rows["dm02"].State != "failed" || rows["dm02"].Notes != deadDeskNote {
		t.Errorf("at the next start: said %q, %+v", *said, rows)
	}
	if slices.ContainsFunc(registered(t), func(h Hire) bool { return h.ID == "dm02" && isOpen(h) }) {
		t.Error("the mark was lost")
	}
}

// A fire, a Restart in its sandbox and a bring back each hold a desk (firing.ids) from before they end its session
// until its row is written: meanwhile its socket is refused. The start never marks such a desk; once let go, the same
// desk is marked (RTDEADHIRES B1).
func TestTheStartNeverMarksADeskAFireARestartOrABringBackHolds(t *testing.T) {
	for _, how := range []string{"fire", "restart", "bring back"} {
		t.Run(how, func(t *testing.T) {
			d := newTestDeck(t)
			sockets := deadSocketFolder(t)
			deadSocket(t, filepath.Join(sockets, "df01"))
			putRows(t, deadDeskRow(t, "df01", physical(t.TempDir()), physical(t.TempDir()), filepath.Join(sockets, "df01")))
			// As hirefire.go, sandboxrestart.go and gmbringback.go hold it.
			firing.Lock()
			firing.ids["df01"] = true
			switch how {
			case "restart":
				firing.restarting["df01"] = true
			case "bring back":
				firing.bringingBack["df01"] = true
			}
			firing.Unlock()
			letGo := func() {
				firing.Lock()
				delete(firing.ids, "df01")
				delete(firing.restarting, "df01")
				delete(firing.bringingBack, "df01")
				firing.Unlock()
			}
			t.Cleanup(letGo)
			d.sweepDeadDesks()
			claudeWorkers.Wait()
			if h := registered(t)[0]; !isOpen(h) || len(deadDeskLines(d)) != 0 {
				t.Fatalf("marked while a %s holds it: %q %q", how, h.State, h.Notes)
			}
			letGo()
			d.sweepDeadDesks()
			claudeWorkers.Wait()
			if h := registered(t)[0]; h.State != "failed" {
				t.Errorf("not marked once the %s let it go: %+v", how, h)
			}
		})
	}
}

// busySocket is a stand-in tmux server at path, bound there by net.Listen, whose queue is full and which accepts
// nothing until accept is called: on a Mac its connects are refused, as a dead socket's are.
func busySocket(t *testing.T, path string) (accept func()) {
	t.Helper()
	listener, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	for queued := 0; ; queued++ {
		if queued == 4096 {
			t.Skip("this system never refuses a connect to a full queue")
		}
		fd, err := syscall.Socket(syscall.AF_UNIX, syscall.SOCK_STREAM, 0)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { syscall.Close(fd) })
		if err := syscall.SetNonblock(fd, true); err != nil {
			t.Fatal(err)
		}
		if err := syscall.Connect(fd, &syscall.SockaddrUnix{Name: path}); err != nil {
			if errors.Is(err, syscall.ECONNREFUSED) {
				break
			}
			if errors.Is(err, syscall.EAGAIN) {
				t.Skip("this system says EAGAIN to a full queue, which keeps the desk anyway")
			}
			t.Fatal(err)
		}
	}
	if _, err := net.DialTimeout("unix", path, time.Second); !errors.Is(err, syscall.ECONNREFUSED) {
		t.Fatalf("the busy stand-in's connect: %v, want refused", err)
	}
	return func() {
		go func() {
			for {
				conn, err := listener.Accept()
				if err != nil {
					return
				}
				go func() { _, _ = io.Copy(io.Discard, conn); conn.Close() }()
			}
		}()
	}
}

// On a Mac a live server whose queue is full refuses a connect, as a dead one does, and a desk hired before its row
// recorded any pid is told by its socket alone. Such a desk is never marked: a datagram's connect finds the server
// bound there. Once it accepts again, it's still not marked (RTDEADHIRES N1).
func TestTheStartNeverMarksADeskWhoseLiveServerIsBusy(t *testing.T) {
	d := newTestDeck(t)
	path := filepath.Join(deadSocketFolder(t), "db01")
	accept := busySocket(t, path)
	putRows(t, deadDeskRow(t, "db01", physical(t.TempDir()), physical(t.TempDir()), path))
	if deskSocketGone(path) {
		t.Error("a busy live server's socket was taken as gone")
	}
	d.sweepDeadDesks()
	claudeWorkers.Wait()
	if h := registered(t)[0]; !isOpen(h) || len(deadDeskLines(d)) != 0 {
		t.Fatalf("a busy live server's desk was marked: %q", h.State)
	}
	accept()
	for until := time.Now().Add(5 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		conn, err := net.DialTimeout("unix", path, time.Second)
		if err == nil {
			conn.Close()
			break
		}
		if time.Now().After(until) {
			t.Fatalf("the stand-in never accepted: %v", err)
		}
	}
	d.sweepDeadDesks()
	claudeWorkers.Wait()
	if h := registered(t)[0]; !isOpen(h) || len(deadDeskLines(d)) != 0 {
		t.Errorf("marked once its server accepted: %q", h.State)
	}
}

// A socket is gone only when its refusal repeats: a server that comes up on a desk's socket after the first try (as
// tmux takes over a stale socket file when it starts) keeps the desk.
func TestTheStartKeepsADeskWhoseServerComesUpWhileItLooks(t *testing.T) {
	d := newTestDeck(t)
	path := filepath.Join(deadSocketFolder(t), "da01")
	deadSocket(t, path)
	putRows(t, deadDeskRow(t, "da01", physical(t.TempDir()), physical(t.TempDir()), path))
	waited := 0
	was := deadDeskTryWait
	deadDeskTryWait = func() {
		if waited++; waited == 1 { // the test's own stand-in file, made above
			if err := os.Remove(path); err != nil {
				t.Error(err)
			}
			liveSocket(t, path)
		}
	}
	t.Cleanup(func() { deadDeskTryWait = was })
	d.sweepDeadDesks()
	claudeWorkers.Wait()
	if waited == 0 {
		t.Fatal("the socket was tried only once")
	}
	if h := registered(t)[0]; !isOpen(h) || len(deadDeskLines(d)) != 0 {
		t.Errorf("marked though its server came up while it looked: %q", h.State)
	}
}

// A desk's socket path that isn't whole (relative, or with "..") is never taken as gone, even where it names a dead
// socket: it isn't the path the desk's server was started on (RTDEADHIRES O1).
func TestADeskSocketPathThatIsntWholeIsNeverGone(t *testing.T) {
	dir := deadSocketFolder(t)
	for _, sub := range []string{"rel", "a"} {
		if err := os.Mkdir(filepath.Join(dir, sub), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	deadSocket(t, filepath.Join(dir, "rel", "s"))
	deadSocket(t, filepath.Join(dir, "s"))
	if !deskSocketGone(filepath.Join(dir, "s")) || !deskSocketGone(filepath.Join(dir, "rel", "s")) {
		t.Fatal("the dead sockets' own whole paths aren't gone")
	}
	t.Chdir(dir)
	for _, path := range []string{"rel/s", dir + "/a/../s"} {
		if deskSocketGone(path) {
			t.Errorf("%q taken as gone", path)
		}
	}
}

// waitSweepAtRegistryLock waits until a goroutine running sweepDeadDesks is inside updateRegistry, waiting for
// frontDeskMu, which the caller holds: its look without a lock is over.
func waitSweepAtRegistryLock(t *testing.T) {
	t.Helper()
	buf := make([]byte, 1<<20)
	for until := time.Now().Add(10 * time.Second); time.Now().Before(until); time.Sleep(5 * time.Millisecond) {
		n := runtime.Stack(buf, true)
		for _, g := range strings.Split(string(buf[:n]), "\n\n") {
			if strings.Contains(g, "sweepDeadDesks") && strings.Contains(g, "desktop.updateRegistry") {
				return
			}
		}
	}
	t.Fatal("the sweep never reached the registry's lock")
}

// What begins between the sweep's look and its write keeps the desk: a start under way, its row written again with a
// new start, a fire, or a server come up on its socket. Only the look again under the registry's lock can tell
// (RTDEADHIRES O8); frontDeskMu is held meanwhile, so no seam is needed.
func TestRTDeadReLookUnderTheLock(t *testing.T) {
	for _, how := range []string{"under way", "row started again", "fire", "server up"} {
		t.Run(how, func(t *testing.T) {
			d := newTestDeck(t)
			path := filepath.Join(deadSocketFolder(t), "dr01")
			deadSocket(t, path)
			putRows(t, deadDeskRow(t, "dr01", physical(t.TempDir()), physical(t.TempDir()), path))
			frontDeskMu.Lock()
			ended := make(chan struct{})
			go func() { d.sweepDeadDesks(); close(ended) }()
			waitSweepAtRegistryLock(t)
			done := func() {}
			switch how {
			case "under way":
				done = deskStarting("dr01")
			case "row started again":
				file := readRegistry(registryPath(), true)
				file.hires[0].Started++
				if err := file.save(registryPath()); err != nil {
					frontDeskMu.Unlock()
					t.Fatal(err)
				}
			case "fire":
				firing.Lock()
				firing.ids["dr01"] = true
				firing.Unlock()
				done = func() { firing.Lock(); delete(firing.ids, "dr01"); firing.Unlock() }
			case "server up": // the test's own stand-in file, made above
				if err := os.Remove(path); err != nil {
					frontDeskMu.Unlock()
					t.Fatal(err)
				}
				liveSocket(t, path)
			}
			frontDeskMu.Unlock()
			<-ended
			done()
			claudeWorkers.Wait()
			if h := registered(t)[0]; !isOpen(h) || len(deadDeskLines(d)) != 0 {
				t.Errorf("marked though, after the look, %s: %+v", how, h)
			}
		})
	}
}
