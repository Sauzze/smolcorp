package desktop

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// RTGMHANDR1 B2: in the scope "all", another program of the owner's that listens on 127.0.0.1 at Smolcorp's port, beside
// its every-interface socket, would get every connection made to 127.0.0.1 there, and the key each one carries. The
// other program is this test program again, in a process of its own (TestMain).

// loopbackTakerVariable makes this test program that other program (TestMain): it listens on the address it names,
// says "bound" or "refused: <why>", then answers every request 401, saying "heard <path> <key>" for each, key being
// whether it carried the GM's token, until its input closes. An address after "reuse " is listened on with
// SO_REUSEADDR set (reuseListen), as a program that means to share the port would. "beside <socket> <address>" also
// listens on the unix socket socket, as the core's desk-start, holding what it accepts there until the asker closes it.
// "holding <socket> <address>" is the same form under another name, for the rows that ask for it by that name.
const loopbackTakerVariable = "SMOLCORP_TEST_LOOPBACK_TAKER"

func loopbackTaker(address string) int {
	rest, beside := strings.CutPrefix(address, "beside ")
	held, holding := strings.CutPrefix(address, "holding ")
	if beside || holding {
		if holding {
			rest = held
		}
		socket, at, _ := strings.Cut(rest, " ")
		listener, err := net.Listen("unix", socket)
		if err != nil {
			fmt.Println("refused:", err)
			return 0
		}
		defer listener.Close()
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
		address = at
	}
	listen := func(address string) (net.Listener, error) { return net.Listen("tcp", address) }
	if reused, ok := strings.CutPrefix(address, "reuse "); ok {
		address, listen = reused, reuseListen
	}
	listener, err := listen(address)
	if err != nil {
		fmt.Println("refused:", err)
		return 0
	}
	var mu sync.Mutex
	fmt.Println("bound")
	go func() {
		_ = http.Serve(listener, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			mu.Lock()
			fmt.Printf("heard %s %v\n", r.URL.Path, r.Header.Get(gmTokenHeader) != "")
			mu.Unlock()
			w.WriteHeader(http.StatusUnauthorized)
		}))
	}()
	_, _ = io.Copy(io.Discard, os.Stdin)
	return 0
}

// loopbackTake starts that other program on address: whether it could listen there (and why not), and what it heard
// so far. It ends with the test.
func loopbackTake(t *testing.T, address string) (bound bool, said string, heard func() []string) {
	t.Helper()
	program, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(program, "-test.run=^$")
	cmd.Env = append(os.Environ(), loopbackTakerVariable+"="+address)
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
	t.Cleanup(func() {
		input.Close()
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	})
	lines := make(chan string, 64)
	go func() {
		scanner := bufio.NewScanner(output)
		for scanner.Scan() {
			lines <- scanner.Text()
		}
		close(lines)
	}()
	select {
	case said = <-lines:
	case <-time.After(30 * time.Second):
		t.Fatalf("the other program on %s said nothing", address)
	}
	var mu sync.Mutex
	var kept []string
	go func() {
		for line := range lines {
			mu.Lock()
			kept = append(kept, line)
			mu.Unlock()
		}
	}()
	return said == "bound", said, func() []string {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(kept)
	}
}

// everyStandIn stands in for the every-interface socket on a Mac's rows (listenOnEvery): it holds no address, so the
// firewall has nothing to ask about, and says it's IPv6's as Go's is, so ::1 is listened on too.
type everyStandIn struct {
	port   int
	closed chan struct{}
	once   sync.Once
}

func (l *everyStandIn) Accept() (net.Conn, error) { <-l.closed; return nil, net.ErrClosed }
func (l *everyStandIn) Close() error              { l.once.Do(func() { close(l.closed) }); return nil }
func (l *everyStandIn) Addr() net.Addr            { return &net.TCPAddr{IP: net.IPv6zero, Port: l.port} }

// withEveryStandIn has listenOnEvery give everyStandIns for the test, each one kept in *made. A Mac's alone: Linux
// refuses another program beside the every-interface socket itself, and Windows holds that socket exclusively
// (TestOnEveryInterfaceNoOtherProgramListensOnThisComputersOwnAddress and the Windows rows show them).
func withEveryStandIn(t *testing.T, made *[]*everyStandIn) {
	t.Helper()
	if runtime.GOOS != "darwin" {
		t.Skip("the exact sockets beside every interface are a Mac's: " + runtime.GOOS + " shuts other programs out otherwise")
	}
	swap(t, &listenOnEvery, func(port int) (net.Listener, error) {
		l := &everyStandIn{port: port, closed: make(chan struct{})}
		*made = append(*made, l)
		return l, nil
	})
}

// Smolcorp in the scope "all" listens on 127.0.0.1 and ::1 at its port itself, so another program can't listen there
// in front of it.
func TestScopeAllShutsOutAnotherProgramOnThisComputersOwnAddress(t *testing.T) {
	var made []*everyStandIn
	withEveryStandIn(t, &made)
	port := freePort(t)
	listener, err := listenerFor(listenAll, port)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	if len(made) != 1 {
		t.Fatalf("every interface was listened on %d times", len(made))
	}
	for _, host := range []string{"127.0.0.1", "::1"} {
		address := net.JoinHostPort(host, strconv.Itoa(port))
		if bound, said, _ := loopbackTake(t, address); bound {
			t.Errorf("another program listened on %s beside Smolcorp: %s", address, said)
		}
		if bound, said, _ := loopbackTake(t, "reuse "+address); bound {
			t.Errorf("another program setting SO_REUSEADDR listened on %s beside Smolcorp: %s", address, said)
		}
		if !reaches(host, port) {
			t.Errorf("Smolcorp isn't reached on %s", address)
		}
	}
	listener.Close()
	select {
	case <-made[0].closed:
	case <-time.After(5 * time.Second):
		t.Error("closing the set left every interface listened on")
	}
}

// When another program listens on 127.0.0.1 at the port first, Smolcorp doesn't start, and says why: a port in use, as
// the Mac app reads it (coreFailedStatus), and in words naming the address.
func TestAStartWithThisComputersOwnAddressTakenFailsInWords(t *testing.T) {
	var made []*everyStandIn
	withEveryStandIn(t, &made)
	port := freePort(t)
	address := net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
	if bound, said, _ := loopbackTake(t, address); !bound {
		t.Fatalf("the other program couldn't listen on %s first: %s", address, said)
	}
	listener, err := listenerFor(listenAll, port)
	if err == nil {
		listener.Close()
		t.Fatalf("Smolcorp started with another program on %s", address)
	}
	if !strings.Contains(err.Error(), "can't also listen on "+address+", this computer's own address on Smolcorp's port: another program may be listening there") {
		t.Errorf("the start said %q", err)
	}
	if runtime.GOOS != "windows" && !errors.Is(err, syscall.EADDRINUSE) {
		t.Errorf("the start's error isn't a port in use, so the Mac app wouldn't say so: %v", err)
	}
	if len(made) != 1 {
		t.Fatalf("every interface was listened on %d times", len(made))
	}
	select {
	case <-made[0].closed:
	default:
		t.Error("the failed start left every interface listened on")
	}
}

// The same with the real every-interface socket: another program is refused 127.0.0.1 beside it, by Smolcorp's own
// exact socket on a Mac, by the every-interface socket held exclusively on Windows, by the system itself on Linux; and
// one there first stops the start. On a Mac only with SMOLCORP_TEST_LISTEN=lan, as TestAllInterfacesRemainsAvailable:
// the firewall may ask about it.
func TestOnEveryInterfaceNoOtherProgramListensOnThisComputersOwnAddress(t *testing.T) {
	if runtime.GOOS == "darwin" && os.Getenv(testListenVariable) != "lan" {
		t.Skip("every interface on a Mac only with " + testListenVariable + "=lan")
	}
	listener, err := listenerFor(listenAll, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	port := listener.Addr().(*net.TCPAddr).Port
	address := net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
	if bound, said, _ := loopbackTake(t, address); bound {
		t.Errorf("another program listened on %s beside Smolcorp: %s", address, said)
	}
	listener.Close()

	first := freePort(t)
	address = net.JoinHostPort("127.0.0.1", strconv.Itoa(first))
	if bound, said, _ := loopbackTake(t, address); !bound {
		t.Fatalf("the other program couldn't listen on %s first: %s", address, said)
	}
	if listener, err := listenerFor(listenAll, first); err == nil {
		listener.Close()
		t.Errorf("Smolcorp started with another program on %s", address)
	}
}

// RTGMHANDR2 O-E: a Mac with no ::1 on its loopback still starts in the scope "all", saying so in its log, as the other
// scopes do. Only another program's socket on ::1, as on 127.0.0.1, stops the start; 127.0.0.1 not listened on, for any
// reason, stops it too.
func TestScopeAllStopsOverThisComputersOwnIPv6AddressOnlyWhenItsTaken(t *testing.T) {
	var made []*everyStandIn
	withEveryStandIn(t, &made)
	var logged bytes.Buffer
	log.SetOutput(&logged)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	failing := map[string]error{}
	swap(t, &listenExact, func(address string) (net.Listener, error) {
		host, _, _ := net.SplitHostPort(address)
		if err := failing[host]; err != nil {
			return nil, &net.OpError{Op: "listen", Net: "tcp", Err: os.NewSyscallError("bind", err)}
		}
		return net.Listen("tcp", address)
	})
	for _, c := range []struct {
		host    string
		err     error
		started bool
	}{
		{"::1", syscall.EADDRNOTAVAIL, true},
		{"::1", syscall.EADDRINUSE, false},
		{"127.0.0.1", syscall.EADDRNOTAVAIL, false},
		{"127.0.0.1", syscall.EADDRINUSE, false},
	} {
		logged.Reset()
		clear(failing)
		failing[c.host] = c.err
		port := freePort(t)
		listener, err := listenerFor(listenAll, port)
		if started := err == nil; started != c.started {
			t.Errorf("%s refused (%v): started %v, want %v (%v)", c.host, c.err, started, c.started, err)
		}
		if err == nil {
			if !reaches("127.0.0.1", port) {
				t.Errorf("%s refused (%v): Smolcorp isn't reached on 127.0.0.1", c.host, c.err)
			}
			if !strings.Contains(logged.String(), "no listening on ::1") {
				t.Errorf("%s refused (%v): the log said %q", c.host, c.err, logged.String())
			}
			listener.Close()
		} else if !strings.Contains(err.Error(), "can't also listen on "+net.JoinHostPort(c.host, strconv.Itoa(port))) {
			t.Errorf("%s refused (%v): the start said %q", c.host, c.err, err)
		}
	}
}

// RTGMHANDR4 O-M: in the default scope ("tailscale") and a test copy's ("this-computer"), another program listening on
// ::1 at the port first stops the start, as in the scope "all", in the same words, and lets 127.0.0.1 go again: a
// browser opening localhost may try ::1 first, and reach it instead. ::1 failing any other way (no IPv6 on loopback)
// is said in the log, and the start goes on with 127.0.0.1. The other program listens on ::1 exactly, never on every
// interface.
func TestTheDefaultScopesStopOverThisComputersOwnIPv6AddressOnlyWhenItsTaken(t *testing.T) {
	var none []string
	withTailscale(t, &none)
	swap(t, &listenInUseWait, 0)
	for _, scope := range []string{listenTailscale, listenThisComputer} {
		port := freePort(t)
		address := net.JoinHostPort("::1", strconv.Itoa(port))
		if bound, said, _ := loopbackTake(t, address); !bound {
			t.Skipf("the other program couldn't listen on %s first (no IPv6 on loopback here?): %s", address, said)
		}
		listener, err := listenerFor(scope, port)
		if err == nil {
			listener.Close()
			t.Errorf("%s: Smolcorp started with another program on %s", scope, address)
			continue
		}
		var taken *loopbackTakenError
		if !errors.As(err, &taken) || !portInUseHere(err) {
			t.Errorf("%s: the start's error isn't ::1 taken, a port in use, so the Mac app wouldn't say so: %v", scope, err)
		}
		if !strings.Contains(err.Error(), "can't also listen on "+address+", this computer's own address on Smolcorp's port: another program may be listening there") {
			t.Errorf("%s: the start said %q", scope, err)
		}
		again, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
		if err != nil {
			t.Errorf("%s: the failed start kept 127.0.0.1: %v", scope, err)
		} else {
			again.Close()
		}
	}

	var logged bytes.Buffer
	log.SetOutput(&logged)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	swap(t, &listenAddress, func(address string) (net.Listener, error) {
		if host, _, _ := net.SplitHostPort(address); host == "::1" {
			return nil, &net.OpError{Op: "listen", Net: "tcp", Err: os.NewSyscallError("bind", syscall.EADDRNOTAVAIL)}
		}
		return listenAddressHere(address)
	})
	for _, scope := range []string{listenTailscale, listenThisComputer} {
		logged.Reset()
		port := freePort(t)
		listener, err := listenerFor(scope, port)
		if err != nil {
			t.Errorf("%s: no ::1 on loopback stopped the start: %v", scope, err)
			continue
		}
		if !reaches("127.0.0.1", port) {
			t.Errorf("%s: with no ::1, Smolcorp isn't reached on 127.0.0.1", scope)
		}
		if !strings.Contains(logged.String(), "no listening on ::1") {
			t.Errorf("%s: with no ::1, the log said %q", scope, logged.String())
		}
		listener.Close()
	}
}
