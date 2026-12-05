package desktop

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

// reuseListen listens on address with SO_REUSEADDR set: the taker of listenloopback_test.go, as a program that means to
// share the port would. Without SO_EXCLUSIVEADDRUSE on the port's first socket, Windows lets it in beside that one.
// 0.0.0.0 is IPv4's own every-interface socket (Go would open IPv6's, for both families, under "tcp"), and an IPv4
// address written as IPv6's (::ffff:127.0.0.1) is listened on as such (mappedReuseListen).
func reuseListen(address string) (net.Listener, error) {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return nil, err
	}
	network := "tcp"
	if ip := net.ParseIP(host); host == "0.0.0.0" {
		network = "tcp4"
	} else if ip != nil && ip.To4() != nil && strings.Contains(host, ":") {
		return mappedReuseListen(address)
	}
	config := net.ListenConfig{Control: func(_, _ string, raw syscall.RawConn) error {
		var err error
		if controlErr := raw.Control(func(fd uintptr) {
			err = syscall.SetsockoptInt(syscall.Handle(fd), syscall.SOL_SOCKET, syscall.SO_REUSEADDR, 1)
		}); controlErr != nil {
			return controlErr
		}
		return err
	}}
	return config.Listen(context.Background(), network, address)
}

// mappedReuseListen listens with SO_REUSEADDR set on an IPv4 address written as IPv6's, on an IPv6 socket open to both
// families (IPV6_V6ONLY off), as a program may: Go's own listen would open that address as IPv4's. It takes no
// connection: whether it could listen there is all a row asks of it.
func mappedReuseListen(address string) (net.Listener, error) {
	host, portText, err := net.SplitHostPort(address)
	if err != nil {
		return nil, err
	}
	port, err := strconv.Atoi(portText)
	if err != nil {
		return nil, err
	}
	s, err := windows.Socket(windows.AF_INET6, windows.SOCK_STREAM, windows.IPPROTO_TCP)
	if err != nil {
		return nil, os.NewSyscallError("socket", err)
	}
	failed := func(op string, err error) (net.Listener, error) {
		windows.Closesocket(s)
		return nil, os.NewSyscallError(op, err)
	}
	if err := windows.SetsockoptInt(s, windows.IPPROTO_IPV6, windows.IPV6_V6ONLY, 0); err != nil {
		return failed("setsockopt", err)
	}
	if err := windows.SetsockoptInt(s, windows.SOL_SOCKET, windows.SO_REUSEADDR, 1); err != nil {
		return failed("setsockopt", err)
	}
	to := &windows.SockaddrInet6{Port: port}
	copy(to.Addr[:], net.ParseIP(host).To16())
	if err := windows.Bind(s, to); err != nil {
		return failed("bind", err)
	}
	if err := windows.Listen(s, 8); err != nil {
		return failed("listen", err)
	}
	return &rawListener{socket: s, address: &net.TCPAddr{IP: net.ParseIP(host), Port: port}, closed: make(chan struct{})}, nil
}

// rawListener holds a socket Go didn't open, and accepts nothing.
type rawListener struct {
	socket  windows.Handle
	address net.Addr
	closed  chan struct{}
	once    sync.Once
}

func (l *rawListener) Accept() (net.Conn, error) { <-l.closed; return nil, net.ErrClosed }
func (l *rawListener) Addr() net.Addr            { return l.address }
func (l *rawListener) Close() error {
	l.once.Do(func() { close(l.closed); windows.Closesocket(l.socket) })
	return nil
}

// exactTakers are the ways another program may listen on this computer's own addresses at port: 127.0.0.1 and ::1,
// plain and setting SO_REUSEADDR, and 127.0.0.1 written as IPv6's, setting it.
func exactTakers(port int) []string {
	p := strconv.Itoa(port)
	return []string{"127.0.0.1:" + p, "reuse 127.0.0.1:" + p, "[::1]:" + p, "reuse [::1]:" + p, "reuse [::ffff:127.0.0.1]:" + p}
}

// everyTakers are the ways another program may listen on every interface at port, setting SO_REUSEADDR: IPv4's own,
// and IPv6's open to both families.
func everyTakers(port int) []string {
	p := strconv.Itoa(port)
	return []string{"reuse 0.0.0.0:" + p, "reuse :" + p}
}

// RTGMHANDR2 N1 and RTGMHANDR3 N1, for 1.26.6's Windows read: in the scope "all" Windows holds every interface
// exclusively, IPv4's and IPv6's each, so another program of the owner's is refused the port on 127.0.0.1, ::1, 127.0.0.1
// written as IPv6's and every interface, even when it sets SO_REUSEADDR, and one there first, setting it, stops the
// start. The real sockets: Windows CI runs it.
func TestOnWindowsScopeAllShutsOutAProgramThatReusesTheAddress(t *testing.T) {
	listener, err := listenerFor(listenAll, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	port := listener.Addr().(*net.TCPAddr).Port
	for _, address := range append(exactTakers(port), everyTakers(port)...) {
		if bound, said, _ := loopbackTake(t, address); bound {
			t.Errorf("another program (%s) listened beside Smolcorp: %s", address, said)
		}
	}
	for _, host := range []string{"127.0.0.1", "::1"} {
		if !reaches(host, port) {
			t.Errorf("Smolcorp isn't reached on %s at %d", host, port)
		}
	}
	listener.Close()

	for _, host := range []string{"127.0.0.1", "::1"} {
		first := freePort(t)
		address := net.JoinHostPort(host, strconv.Itoa(first))
		if bound, said, _ := loopbackTake(t, "reuse "+address); !bound {
			t.Fatalf("the other program couldn't listen on %s first: %s", address, said)
		}
		began := time.Now()
		if listener, err := listenerFor(listenAll, first); err == nil {
			listener.Close()
			t.Errorf("Smolcorp started with another program on %s, SO_REUSEADDR set", address)
		} else {
			t.Logf("with another program on %s first: %v (after %v)", address, err, time.Since(began).Round(time.Millisecond))
		}
	}
}

// RTGMHANDR3 N3, for 1.26.6's Windows read: in Windows' default scope ("tailscale") and a test copy's
// ("this-computer"), each address is held exclusively too. Another program of the owner's is refused 127.0.0.1 and ::1
// at the port, whatever it sets; one listening on every interface beside them, if Windows lets it, is handed nothing
// sent to them, and whether it could is logged (RTGMHANDR4 O-N); and one on 127.0.0.1 or ::1 first, setting
// SO_REUSEADDR, stops the start (RTGMHANDR4 O-M).
func TestOnWindowsTheDefaultScopesShutOutAProgramThatReusesTheAddress(t *testing.T) {
	var none []string
	withTailscale(t, &none)
	client := &http.Client{Transport: &http.Transport{DisableKeepAlives: true}, Timeout: 5 * time.Second}
	for _, scope := range []string{listenTailscale, listenThisComputer} {
		port := freePort(t)
		listener, err := listenerFor(scope, port)
		if err != nil {
			t.Fatalf("%s: %v", scope, err)
		}
		go func() { _ = http.Serve(listener, http.HandlerFunc(func(http.ResponseWriter, *http.Request) {})) }()
		for _, address := range exactTakers(port) {
			if bound, said, _ := loopbackTake(t, address); bound {
				t.Errorf("%s: another program (%s) listened beside Smolcorp: %s", scope, address, said)
			}
		}
		for _, address := range everyTakers(port) {
			bound, said, heard := loopbackTake(t, address)
			t.Logf("%s: another program on %s beside Smolcorp: %s", scope, address, said)
			if !bound {
				continue
			}
			for range 8 {
				for _, host := range []string{"127.0.0.1", "::1"} {
					if answer, err := client.Get(fmt.Sprintf("http://%s/", net.JoinHostPort(host, strconv.Itoa(port)))); err == nil {
						answer.Body.Close()
					}
				}
			}
			time.Sleep(200 * time.Millisecond)
			if got := heard(); len(got) != 0 {
				t.Errorf("%s: another program (%s, %s) was handed what was sent to Smolcorp: %q", scope, address, said, got)
			}
		}
		listener.Close()

		for _, host := range []string{"127.0.0.1", "::1"} {
			first := freePort(t)
			address := net.JoinHostPort(host, strconv.Itoa(first))
			if bound, said, _ := loopbackTake(t, "reuse "+address); !bound {
				t.Fatalf("the other program couldn't listen on %s first: %s", address, said)
			}
			began := time.Now()
			if listener, err := listenerFor(scope, first); err == nil {
				listener.Close()
				t.Errorf("%s: Smolcorp started with another program on %s, SO_REUSEADDR set", scope, address)
			} else {
				t.Logf("%s: with another program on %s first: %v (after %v)", scope, address, err, time.Since(began).Round(time.Millisecond))
			}
		}
	}
}

// RTGMHANDR3 N4, for 1.26.6's Windows read: a Smolcorp that served a connection the server closed, then let its port
// go, listens there again at once, as a restart or an update making way does, in the scope "all" and in the default
// one, though their sockets are held exclusively. Such a socket may keep its port from another exclusive one until the
// connections it accepted are done: the start tries again for listenInUseWait before it says the port is in use. How
// long it took is logged.
func TestOnWindowsAStartTakesItsPortAgainAtOnceAfterServing(t *testing.T) {
	var none []string
	withTailscale(t, &none)
	for _, scope := range []string{listenAll, listenTailscale} {
		port := freePort(t)
		listener, err := listenerFor(scope, port)
		if err != nil {
			t.Fatalf("%s: %v", scope, err)
		}
		server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Connection", "close")
			_, _ = w.Write([]byte("ok"))
		})}
		go func() { _ = server.Serve(listener) }()
		conn, err := net.Dial("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
		if err != nil {
			t.Fatalf("%s: %v", scope, err)
		}
		_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
		_, _ = io.WriteString(conn, "GET / HTTP/1.1\r\nHost: smolcorp\r\n\r\n")
		// Read to the end: the server closes the connection first, as it does with "Connection: close".
		answer, err := io.ReadAll(conn)
		conn.Close()
		if err != nil || !strings.Contains(string(answer), "200 OK") {
			t.Fatalf("%s: the request: %v %q", scope, err, answer)
		}
		server.Close()

		began := time.Now()
		again, err := listenerFor(scope, port)
		took := time.Since(began).Round(time.Millisecond)
		t.Logf("%s: listened on %d again in %v (%v)", scope, port, took, err)
		if err != nil {
			t.Errorf("%s: Smolcorp couldn't listen on its port again after serving: %v (after %v)", scope, err, took)
			continue
		}
		again.Close()
	}
}
