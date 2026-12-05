//go:build darwin

package desktop

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Sauzze/smolcorp/internal/gm"
	"golang.org/x/sys/unix"
)

// The wire: one line on the desk-start socket, "gm <port> <start id>" or "gm <port>", and one line back, the token or
// a reason that starts "no: " and never holds it. The port, where the asker will send the token, must be the one this
// core serves: another, or none, gets nothing (RTGMHAND B1). A start id that isn't one's shape is refused (RTDESKKEYS
// O5).
func TestOnAMacTheGMLineOnTheDeskStartSocketAnswersOneLine(t *testing.T) {
	// A socket's path can't be much over 100 bytes, and a test's own folder is named after the test (shortSupport).
	d, token, root := handOverDeckAfter(t, func() {
		dir, err := os.MkdirTemp("", "hs")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { os.RemoveAll(dir) })
		supportDir = dir
	})
	servingNow(t, true)
	ours := true
	was := gmLookOf
	gmLookOf = func(net.Conn) gmHandOverLook { return asker(300, ours, gmTree) }
	t.Cleanup(func() { gmLookOf = was; deskStarts.handOverTo(nil, nil) })
	d.wireGMHandOver()
	deskStarts.listenForGM()
	deskStarts.mu.Lock()
	path := deskStarts.path
	deskStarts.mu.Unlock()
	ask := func(line string) string {
		t.Helper()
		conn, err := net.DialTimeout("unix", path, 5*time.Second)
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
		if _, err := conn.Write([]byte(line + "\n")); err != nil {
			t.Fatal(err)
		}
		answer, err := bufio.NewReader(conn).ReadString('\n')
		if err != nil || !strings.HasSuffix(answer, "\n") || strings.Count(answer, "\n") != 1 {
			t.Fatalf("%q: not one line (%v)", line, err)
		}
		return strings.TrimSuffix(answer, "\n")
	}
	port, other := strconv.Itoa(Port), strconv.Itoa(Port+1)
	for _, c := range []struct{ line, want string }{
		{"gm " + port + " " + root.startID, token},
		{"gm " + port, token},
		{"gm " + port + " " + newGMStartID(), gmHandOther},
		{"gm " + port + " not-a-start-id", gmHandOther}, // RTDESKKEYS O5: refused, as a desk's is
		{"gm " + other + " " + root.startID, handoverNotThisPort},
		{"gm " + other, handoverNotThisPort},
		{"gm", handoverNotThisPort},
		{"gm " + root.startID, handoverNotThisPort},
		{"gm " + root.startID + " " + port, handoverNotThisPort},
		{"gm " + port + " " + root.startID + " more", handoverNotThisPort},
		{"hire " + other + " " + root.startID, handoverNotThisPort},
		{"hook " + other, handoverNotThisPort},
		{"api " + other + " " + root.startID, handoverNotThisPort},
		{"token " + port + " " + root.startID, deskHandUnknown},
		{"token " + other + " " + root.startID, handoverNotThisPort},
	} {
		if got := ask(c.line); got != c.want {
			t.Errorf("%q answered the token %v, want the token %v (%q)", c.line, got == token, c.want == token, strings.ReplaceAll(got, token, "<token>"))
		}
	}
	// The port is this core's own, not the office's number: a test copy's core on another port takes its own alone.
	swap(t, &Port, Port+81)
	if got := ask("gm " + port + " " + root.startID); got != handoverNotThisPort {
		t.Errorf("the office's port, to a core on %d: %q", Port, strings.ReplaceAll(got, token, "<token>"))
	}
	if got := ask("gm " + strconv.Itoa(Port) + " " + root.startID); got != token {
		t.Errorf("its own port, to a core on %d: %q", Port, strings.ReplaceAll(got, token, "<token>"))
	}
	ours = false
	if got := ask("gm " + strconv.Itoa(Port) + " " + root.startID); got != gmHandNotOurs {
		t.Errorf("another program: %q", strings.ReplaceAll(got, token, "<token>"))
	}
}

// RTGMHANDR1 B2, end to end: the core in the scope "all" on its own port, as Serve listens (listenServing), another
// program trying 127.0.0.1 there, and the real `smolcorp gm team` handed the token for that port. The other program is
// refused, so the token goes to the core's own socket and nowhere else. Where this test program's signature can be
// read, the command also checks that the core holds each connection's other end (RTGMHANDR2 N2), and finds it does.
// (The every-interface socket is a stand-in here: listenloopback_test.go.)
func TestOnAMacTheTokenHandedForTheCoresPortReachesTheCoreAlone(t *testing.T) {
	servingNow(t, false)
	d, token, root := handOverDeckAfter(t, func() {
		dir, err := os.MkdirTemp("", "hs")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { os.RemoveAll(dir) })
		supportDir = dir
	})
	var made []*everyStandIn
	withEveryStandIn(t, &made)
	was := gmLookOf
	gmLookOf = func(net.Conn) gmHandOverLook { return asker(300, true, gmTree) }
	t.Cleanup(func() { gmLookOf = was; deskStarts.handOverTo(nil, nil) })
	d.wireGMHandOver()
	deskStarts.listenForGM()
	deskStarts.mu.Lock()
	socket := deskStarts.path
	deskStarts.mu.Unlock()

	port := freePort(t)
	core, err := listenServing(listenAll, port)
	if err != nil {
		t.Fatal(err)
	}
	defer core.Close()
	swap(t, &Port, port)
	if own := gmOwnSigning(); own.read && (own.team != "" || own.cdhash != "") {
		swap(t, &gm.CoreHolds, func(conn net.Conn, kind string) error { return coreHolds(conn, socket, kind) })
	} else {
		t.Log("this test program's signature can't be read, or it has none: the command's check of the core isn't run here")
	}
	var mu sync.Mutex
	var coreHeard []bool
	go func() {
		_ = http.Serve(core, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			mu.Lock()
			coreHeard = append(coreHeard, r.Header.Get(gmTokenHeader) == token)
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte("{}"))
		}))
	}()
	address := net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
	bound, said, takerHeard := loopbackTake(t, address)
	if bound {
		t.Errorf("another program listened on %s beside the core: %s", address, said)
	}

	swap(t, &gm.TokenFromCore, func(port int, startID string) (string, error) { return gm.AskCoreAt(socket, port, startID) })
	t.Setenv("SMOLCORP_PORT", fmt.Sprint(port))
	t.Setenv("SMOLCORP_GM_START", root.startID)
	t.Setenv("SMOLCORP_GM_TOKEN", "")
	t.Setenv("SMOLCORP_HIRE_KEY", "")
	var out, errs bytes.Buffer
	code := gm.Run([]string{"team"}, &out, &errs)
	mu.Lock()
	heard := slices.Clone(coreHeard)
	mu.Unlock()
	if len(heard) == 0 || slices.Contains(heard, false) || len(takerHeard()) != 0 {
		t.Errorf("smolcorp gm team: exit %d %q; the core heard %v (each with the token?); the other program heard %q",
			code, strings.ReplaceAll(errs.String(), token, "<token>"), heard, takerHeard())
	}
}

// RTGMHANDR2 B3, end to end: the core restarts with a hired GM still in its pane, as the app restarts it (the root and
// the token's verifier kept), while another program holds 127.0.0.1 at the port. The new deck opens its desk-start
// socket for that GM, and the start is refused. The real `smolcorp gm team` then asks for the token there: it's
// refused, so the other program hears nothing, and no new token is made, nor kept for the next start.
// (The every-interface socket is a stand-in here: listenloopback_test.go.)
func TestOnAMacNoTokenIsHandedWhileAnotherProgramHoldsThePortAtTheStart(t *testing.T) {
	macHandOverOnly(t)
	isolate(t)
	withMac(t)
	// A socket's path can't be much over 100 bytes, and a test's own folder is named after the test.
	dir, err := os.MkdirTemp("", "hs")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	supportDir = dir
	servingNow(t, false)
	pane := gmPaneNow
	gmPaneNow = func() (int, int64, bool) { return 100, 1_000, true }
	t.Cleanup(func() { gmPaneNow = pane })
	withHiredGM(t, "working")
	first := startDeck(t)
	managerOn(first)
	old := first.newGMToken()
	root := gmRoot{pid: 100, started: 1_000, kind: gmRootHired, startID: newGMStartID()}
	first.mu.Lock()
	rooted := first.rootGM(root.pid, root.started, root.kind, root.startID, first.gmCheck())
	first.mu.Unlock()
	first.gmKept.flush(time.Minute)
	if old == "" || !rooted {
		t.Fatalf("the GM's token made %v, its root set %v", old != "", rooted)
	}

	was := gmLookOf
	gmLookOf = func(net.Conn) gmHandOverLook { return asker(300, true, gmTree) }
	t.Cleanup(func() { gmLookOf = was; deskStarts.handOverTo(nil, nil) })
	again := startDeck(t)
	managerOn(again)
	deskStarts.mu.Lock()
	socket, listening := deskStarts.path, deskStarts.listener != nil
	deskStarts.mu.Unlock()
	if !listening {
		t.Fatal("the restarted core didn't open its desk-start socket for the GM still in its pane")
	}

	var made []*everyStandIn
	withEveryStandIn(t, &made)
	port := freePort(t)
	address := net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
	bound, said, takerHeard := loopbackTake(t, address)
	if !bound {
		t.Fatalf("the other program couldn't listen on %s first: %s", address, said)
	}
	swap(t, &Port, port)
	if listener, err := listenServing(listenAll, port); err == nil {
		listener.Close()
		t.Fatalf("the core started with another program on %s", address)
	}
	if serving.Load() {
		t.Error("a start that couldn't listen says the core is serving")
	}

	swap(t, &gm.TokenFromCore, func(port int, startID string) (string, error) { return gm.AskCoreAt(socket, port, startID) })
	t.Setenv("SMOLCORP_PORT", fmt.Sprint(port))
	t.Setenv("SMOLCORP_GM_START", root.startID)
	t.Setenv("SMOLCORP_GM_TOKEN", "")
	t.Setenv("SMOLCORP_HIRE_KEY", "")
	var out, errs bytes.Buffer
	code := gm.Run([]string{"team"}, &out, &errs)
	again.mu.Lock()
	fresh := again.gmToken
	again.mu.Unlock()
	if code == 0 || len(takerHeard()) != 0 || fresh != "" || !strings.Contains(errs.String(), strings.TrimPrefix(handoverNotServing, gmRefusalStart)) {
		said := strings.ReplaceAll(errs.String(), old, "<token>")
		if fresh != "" {
			said = strings.ReplaceAll(said, fresh, "<new token>")
		}
		t.Errorf("smolcorp gm team: exit %d %q; a new token made %v; the other program heard %q", code, said, fresh != "", takerHeard())
	}
	next := startDeck(t)
	if !worksAsGM(next, old) {
		t.Error("the next start doesn't take the token from before: a new one was kept while the start was refused")
	}
}

// RTGMHANDR2 N2: on a Mac the command sends the GM's token only on a connection whose server end the core holds, the
// core being the process on its desk-start socket (this test program here). Another process listening on the port
// (the other program, this test program re-run) is sent nothing, and the command says why. A server the core holds is
// sent the token.
func TestOnAMacTheGMsTokenGoesOnlyWhereTheCoreHoldsTheConnection(t *testing.T) {
	if own := gmOwnSigning(); !own.read || own.team == "" && own.cdhash == "" {
		t.Skip("this test program's signature can't be read, or it has none: the core can't be told by its program here")
	}
	dir, err := os.MkdirTemp("", "ch")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	socket := filepath.Join(dir, "s")
	coreSocket, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	defer coreSocket.Close()
	go func() {
		for {
			conn, err := coreSocket.Accept()
			if err != nil {
				return
			}
			// Held until the asker closes it, as the real desk-start holds it until it reads a line: closed at once, the
			// asker's read of who holds the other end could find no one (RTGMHANDR4 B1).
			go func() { _, _ = io.Copy(io.Discard, conn); conn.Close() }()
		}
	}()
	const token = "fake-gm-token-for-the-check-0123456789"
	swap(t, &gm.TokenFromCore, func(int, string) (string, error) { return token, nil })
	swap(t, &gm.CoreHolds, func(conn net.Conn, kind string) error { return coreHolds(conn, socket, kind) })
	for _, name := range []string{"SMOLCORP_GM_TOKEN", "SMOLCORP_GM_START", "SMOLCORP_HIRE_KEY"} {
		t.Setenv(name, "")
	}
	team := func(port int) (int, string) {
		t.Setenv("SMOLCORP_PORT", fmt.Sprint(port))
		var out, errs bytes.Buffer
		code := gm.Run([]string{"team"}, &out, &errs)
		return code, strings.ReplaceAll(errs.String(), token, "<token>")
	}

	port := freePort(t)
	address := net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
	bound, said, takerHeard := loopbackTake(t, address)
	if !bound {
		t.Fatalf("the other program couldn't listen on %s: %s", address, said)
	}
	if code, said := team(port); code == 0 || len(takerHeard()) != 0 || !strings.Contains(said, "nothing was sent to http://"+address+": another program, not Smolcorp, is listening on "+address) {
		t.Errorf("another program on %s: exit %d %q; it heard %q", address, code, said, takerHeard())
	}

	own, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer own.Close()
	var mu sync.Mutex
	var heard []bool
	go func() {
		_ = http.Serve(own, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			mu.Lock()
			heard = append(heard, r.Header.Get(gmTokenHeader) == token)
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte("{}"))
		}))
	}()
	_, said = team(own.Addr().(*net.TCPAddr).Port)
	mu.Lock()
	defer mu.Unlock()
	if len(heard) == 0 || slices.Contains(heard, false) {
		t.Errorf("the core's own server: heard %v (each with the token?); the command said %q", heard, said)
	}
}

// The real calls, on this process: the kernel's parent and start time, the walk up to its parent, the audit token of
// a socket's other end (this process, through a pair it made), and, where the test program is signed, the program
// check by that token. A platform program connecting to the core's socket isn't Smolcorp's.
func TestOnAMacTheHandoverReadsItsOwnProcessThroughTheRealCalls(t *testing.T) {
	self, ok := gmProcHere(os.Getpid())
	parent, read := gmProcHere(os.Getppid())
	if !ok || !read || self.parent != os.Getppid() || self.started <= 0 || parent.started > self.started {
		t.Fatalf("kinfo_proc of this process: read %v, parent %d (want %d), started after its parent %v", ok && read, self.parent, os.Getppid(), parent.started > self.started)
	}
	root := gmRoot{pid: os.Getppid(), started: parent.started}
	if !gmDescends(os.Getpid(), root, gmProcHere) {
		t.Error("this process doesn't descend from its own parent")
	}
	root.started++
	if gmDescends(os.Getpid(), root, gmProcHere) {
		t.Error("a root with another start time took this process for its descendant")
	}

	pair, err := unix.Socketpair(unix.AF_UNIX, unix.SOCK_STREAM, 0)
	if err != nil {
		t.Fatal(err)
	}
	ends := make([]net.Conn, 2)
	for i, fd := range pair {
		file := os.NewFile(uintptr(fd), "pair")
		ends[i], err = net.FileConn(file)
		file.Close()
		if err != nil {
			t.Fatal(err)
		}
		defer ends[i].Close()
	}
	first, ok := gmPeerRunHere(ends[0])
	again, read := gmPeerRunHere(ends[0])
	if !ok || !read || first.pid() != os.Getpid() || first != again {
		t.Fatalf("the audit token of this process's own socket: read %v, pid %d (want %d), the same twice %v", ok && read, first.pid(), os.Getpid(), first == again)
	}
	own := gmOwnSigning()
	if !own.read || own.team == "" && own.cdhash == "" {
		t.Logf("this test program's signature can't be read, or it has none: the program check by audit token isn't run here")
		return
	}
	signed := func(r, team string) (bool, uint32) { return gmRunSigned(first, r, team) }
	if own.team == "" && !gmProgramOurs(own, signed) {
		t.Error("this ad hoc signed test program isn't taken for its own code by its audit token")
	}

	// A platform program (nc) connecting: its audit token, read on the socket, isn't Smolcorp's own program.
	nc := "/usr/bin/nc"
	if _, err := os.Stat(nc); err != nil {
		t.Logf("no %s here: the other program's row isn't run", nc)
		return
	}
	folder, err := os.MkdirTemp("", "gmh")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(folder)
	listener, err := net.Listen("unix", filepath.Join(folder, "s"))
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	cmd := exec.Command(nc, "-U", filepath.Join(folder, "s"))
	cmd.Stdin = strings.NewReader("")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cmd.Process.Kill(); _ = cmd.Wait() }()
	_ = listener.(*net.UnixListener).SetDeadline(time.Now().Add(10 * time.Second))
	conn, err := listener.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	other, ok := gmPeerRunHere(conn)
	if !ok || other.pid() != cmd.Process.Pid {
		t.Fatalf("nc's audit token: read %v, pid %d (want %d)", ok, other.pid(), cmd.Process.Pid)
	}
	if gmProgramOurs(own, func(r, team string) (bool, uint32) { return gmRunSigned(other, r, team) }) {
		t.Error("nc was taken for Smolcorp's own program")
	}
}

// coreSocketHere listens on a short socket path, as the core's desk-start, holding what it accepts until the asker
// closes it: this test program is the core there.
func coreSocketHere(t *testing.T) string {
	t.Helper()
	socket := filepath.Join(shortTempDir(t), "s")
	listener, err := net.Listen("unix", socket)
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
			// Held until the asker closes it, as the real desk-start holds it until it reads a line: closed at once, the
			// asker's read of who holds the other end could find no one (RTGMHANDR4 B1).
			go func() { _, _ = io.Copy(io.Discard, conn); conn.Close() }()
		}
	}()
	return socket
}

// signatureToCompare skips a row where this test program's signature can't be read, or it has none: then no program
// can be told to be Smolcorp's here.
func signatureToCompare(t *testing.T) {
	t.Helper()
	if own := gmOwnSigning(); !own.read || own.team == "" && own.cdhash == "" {
		t.Skip("this test program's signature can't be read, or it has none: the core can't be told by its program here")
	}
}

// perlHolder is a program that isn't Smolcorp's, the system's perl, listening both on a unix socket ($ARGV[0]), as the
// desk-start socket, and on 127.0.0.1 at $ARGV[1], in one process: it holds the server end of each connection it takes
// there. It prints "bound", then "heard <path> <1 if the GM's token header came, else 0>" for each request, never the
// header itself.
const perlHolder = `use IO::Socket::UNIX; use IO::Socket::INET; use IO::Select; $| = 1; my @keep;
my $u = IO::Socket::UNIX->new(Type => SOCK_STREAM(), Local => $ARGV[0], Listen => 8) or die "unix: $!";
my $t = IO::Socket::INET->new(LocalAddr => "127.0.0.1", LocalPort => $ARGV[1], Listen => 8, Proto => "tcp") or die "tcp: $!";
print "bound\n";
my $sel = IO::Select->new($u, $t);
while (1) { for my $r ($sel->can_read) {
  my $c = $r->accept or next;
  if ($r == $u) { push @keep, $c; next }
  my ($path, $tok) = ("", 0);
  while (my $l = <$c>) { $l =~ s/\r?\n$//; last if $l eq ""; $path = (split / /, $l)[1] if $path eq ""; $tok = 1 if $l =~ /^X-Smolcorp-GM-Token:/i; }
  print "heard $path $tok\n" if $path ne "";
  print $c "HTTP/1.1 401 Unauthorized\r\nContent-Length: 0\r\nConnection: close\r\n\r\n"; close $c;
}}`

// RTGMHANDR3 N5: a program that isn't Smolcorp's in place of the core on its desk-start socket, which also holds the
// server end of the connection to the port, is sent nothing: only the check of its program stands between it and the
// GM's token. The system's perl holds both ends here.
func TestOnAMacAProgramNotSmolcorpsHoldingBothEndsIsSentNothing(t *testing.T) {
	signatureToCompare(t)
	socket := filepath.Join(shortTempDir(t), "s")
	port := freePort(t)
	cmd := exec.Command("/usr/bin/perl", "-e", perlHolder, socket, strconv.Itoa(port))
	output, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		t.Skipf("no perl to stand in: %v", err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	var mu sync.Mutex
	var heard []string
	ready := make(chan struct{})
	go func() {
		scanner := bufio.NewScanner(output)
		for scanner.Scan() {
			if scanner.Text() == "bound" {
				close(ready)
				continue
			}
			mu.Lock()
			heard = append(heard, scanner.Text())
			mu.Unlock()
		}
	}()
	select {
	case <-ready:
	case <-time.After(10 * time.Second):
		t.Fatal("perl didn't listen")
	}
	const token = "fake-gm-token-for-the-check-0123456789"
	swap(t, &gm.TokenFromCore, func(int, string) (string, error) { return token, nil })
	swap(t, &gm.CoreHolds, func(conn net.Conn, kind string) error { return coreHolds(conn, socket, kind) })
	for _, name := range []string{"SMOLCORP_GM_TOKEN", "SMOLCORP_GM_START", "SMOLCORP_HIRE_KEY"} {
		t.Setenv(name, "")
	}
	t.Setenv("SMOLCORP_PORT", fmt.Sprint(port))
	var out, errs bytes.Buffer
	code := gm.Run([]string{"team"}, &out, &errs)
	time.Sleep(200 * time.Millisecond)
	mu.Lock()
	defer mu.Unlock()
	said := strings.ReplaceAll(errs.String(), token, "<token>")
	address := net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
	if code == 0 || len(heard) != 0 || !strings.Contains(said, "nothing was sent to http://"+address+": the program on Smolcorp's own socket isn't Smolcorp") {
		t.Errorf("perl on the desk-start socket and on %s: exit %d %q; it heard %q", address, code, said, heard)
	}
}

// RTGMHANDR3 O-H: the core's process is found holding the connection by its pid, so its run is checked again after:
// a core that ended meanwhile, its pid free to be given again, doesn't pass. The core here is this test program re-run,
// on a desk-start stand-in and on 127.0.0.1; it's found holding a connection, then it ends before its run is checked
// again.
func TestOnAMacACoreThatEndsWhileItsConnectionIsLookedForDoesntPass(t *testing.T) {
	signatureToCompare(t)
	socket := filepath.Join(shortTempDir(t), "s")
	address := net.JoinHostPort("127.0.0.1", strconv.Itoa(freePort(t)))
	program, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(program, "-test.run=^$")
	cmd.Env = append(os.Environ(), loopbackTakerVariable+"=beside "+socket+" "+address)
	input, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	output, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	var ended sync.Once
	end := func() { ended.Do(func() { input.Close(); _ = cmd.Process.Kill(); _ = cmd.Wait() }) }
	t.Cleanup(end)
	if said, _ := bufio.NewReader(output).ReadString('\n'); strings.TrimSpace(said) != "bound" {
		t.Fatalf("the core's stand-in: %q", said)
	}
	go func() { _, _ = io.Copy(io.Discard, output) }()

	conn, err := net.Dial("tcp", address)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if err := coreHolds(conn, socket, gm.KindGM); err != nil {
		t.Fatalf("the core's stand-in, alive, holding the connection: %v", err)
	}
	other, err := net.Dial("tcp", address)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	swap(t, &coreHoldsFound, end)
	if err := coreHolds(other, socket, gm.KindGM); err == nil || !strings.Contains(err.Error(), "ended while its connection was looked for") {
		t.Errorf("the core ended once found holding the connection: %v", err)
	}
}

// RTGMHANDR3 O-J: the core is found holding a connection it accepts only a while after it's made (a busy core):
// the check waits for it, as it's in no process's list until then.
func TestOnAMacTheCheckWaitsForACoreThatAcceptsLate(t *testing.T) {
	signatureToCompare(t)
	socket := coreSocketHere(t)
	own, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer own.Close()
	accepted := make(chan net.Conn, 1)
	go func() {
		time.Sleep(500 * time.Millisecond)
		if conn, err := own.Accept(); err == nil {
			accepted <- conn
		}
	}()
	conn, err := net.Dial("tcp", own.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	began := time.Now()
	if err := coreHolds(conn, socket, gm.KindGM); err != nil {
		t.Errorf("a connection the core accepted after 500ms: %v (after %v)", err, time.Since(began))
	}
	select {
	case conn := <-accepted:
		conn.Close()
	case <-time.After(5 * time.Second):
	}
}

// RTGMHANDR3 O-I: something answers on Smolcorp's port, but nothing on its desk-start socket, as for a General Manager
// started by hand once Smolcorp has started again: the check says to log in again, not to start Smolcorp.
func TestOnAMacASilentDeskStartSocketSaysToLogInAgain(t *testing.T) {
	own, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer own.Close()
	conn, err := net.Dial("tcp", own.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	err = coreHolds(conn, filepath.Join(shortTempDir(t), "none"), gm.KindGM)
	if err == nil || strings.Contains(err.Error(), "is it running?") || !strings.Contains(err.Error(), "log in again with smolcorp gm login") {
		t.Errorf("no desk-start socket, the port answering: %v", err)
	}
}
