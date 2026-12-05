package desktop

import (
	"errors"
	"fmt"
	"log"
	"net"
	"os"
	"runtime"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"
)

// Where the server listens.
//
//   - "all": every interface, as the Mac app does and as this server always did.
//     Anything that can reach the computer's address can reach the port. On a Mac, also 127.0.0.1 and ::1 exactly,
//     and on Windows every interface held exclusively, so no other program can listen there in front of it
//     (loopbackBesideEverywhere, listenEveryHere).
//   - "tailscale": this computer itself (127.0.0.1 and ::1: the setup page, the
//     hooks, the launcher and the office window are all local) and the address
//     Tailscale gave this computer. The home network, the Wi-Fi of a cafe, the
//     other side of the box: none of them can open the port at all. On Windows each address is held exclusively,
//     as every interface is in "all" (listenAddressHere).
//
// The default is "tailscale" on Windows and Linux, and "all" elsewhere. The
// setting is "listen" in config.json ("all" or "tailscale"), read at start:
// setup's Also on my home Wi-Fi sets "all".
//
// A test copy (see testCopyScope) listens on this computer only, 127.0.0.1 and
// ::1, whatever its file says, unless SMOLCORP_TEST_LISTEN=lan asks for "all".
const (
	listenAll          = "all"
	listenTailscale    = "tailscale"
	listenThisComputer = "this-computer" // a test copy's, never a config value
)

// testListenVariable is how a test copy is let onto the local network, for the
// phone matrix only: "lan".
const testListenVariable = "SMOLCORP_TEST_LISTEN"

// testCopyScope is where a test copy listens (testPort is testCopyPort's):
// this computer only, so nothing on the network reaches it and the computer's
// firewall never asks about it, or every interface when lan says "lan". The
// office's own (testPort 0) keeps scope.
func testCopyScope(scope string, testPort int, lan string) string {
	if testPort == 0 {
		return scope
	}
	if strings.EqualFold(strings.TrimSpace(lan), "lan") {
		return listenAll
	}
	return listenThisComputer
}

// listenScope is the scope in force, set when the server starts, and read by
// phoneHost to give the phone an address that works.
var listenScope = defaultListenScope()

func defaultListenScope() string { return defaultScopeOn(runtime.GOOS) }

// defaultScopeOn is the default on a system, by Go's name for it.
func defaultScopeOn(system string) string {
	if system == "windows" || system == "linux" {
		return listenTailscale
	}
	return listenAll
}

// settleSystem is the system NewDeck settles the scope for, by Go's name for it: this one. A variable so a test on
// a Mac can play NewDeck's Linux start.
var settleSystem = runtime.GOOS

// settleListenScope writes the scope down on Linux, the first time a version
// with Tailscale's scope as its default starts, so the change of default
// can't lock you out: before it, Linux listened on every interface, and a
// phone already paired most likely reaches this computer on the home Wi-Fi,
// so it stays "all". With no phone yet, it's the default, "tailscale". A
// value that's neither, as "lan", counted as unset before, and does here. It
// says whether it changed c.
func settleListenScope(c *Config, phones int, system string) bool {
	if listen := strings.ToLower(strings.TrimSpace(c.Listen)); system != "linux" || listen == listenAll || listen == listenTailscale {
		return false
	}
	c.Listen = listenTailscale
	if phones > 0 {
		c.Listen = listenAll
	}
	return true
}

// effectiveScope is where the server listens, as Serve works it out: the config's scope, or for a test copy this
// computer only (or every interface for SMOLCORP_TEST_LISTEN=lan). The self-test and the firewall read this one,
// not the config's, so a test copy's lines describe what it does (RTCH N2).
func effectiveScope(c *Config) string {
	return testCopyScope(scopeOf(c), testCopyPort(), os.Getenv(testListenVariable))
}

// scopeOf is the scope a config asks for: its own if valid, else the default.
func scopeOf(c *Config) string {
	switch strings.ToLower(strings.TrimSpace(c.Listen)) {
	case listenAll:
		return listenAll
	case listenTailscale:
		return listenTailscale
	}
	return defaultListenScope()
}

// How often the server looks again for Tailscale's address, so one that starts
// after Smolcorp is joined without a restart, and one that goes is let go.
var tailscaleRecheck = 15 * time.Second

// tailscaleAddresses is the IPv4 addresses Tailscale gave this computer. A
// variable so a test can put an address of its own in its place.
var tailscaleAddresses = func() []string {
	adapters, _ := net.Interfaces()
	var found []string
	for _, adapter := range adapters {
		addresses, _ := adapter.Addrs()
		var ips []net.IP
		for _, address := range addresses {
			if network, ok := address.(*net.IPNet); ok {
				ips = append(ips, network.IP)
			}
		}
		found = append(found, tailscaleFrom(adapter.Name, adapter.Flags&net.FlagUp != 0, ips)...)
	}
	return found
}

// tailnet is Tailscale's range, 100.64.0.0/10 (the carrier-grade NAT block).
var tailnet = &net.IPNet{IP: net.IPv4(100, 64, 0, 0), Mask: net.CIDRMask(10, 32)}

// tailnet6 is Tailscale's own IPv6 range, fd7a:115c:a1e0::/48: unlike 100.64/10, nobody else's.
var tailnet6 = &net.IPNet{IP: net.ParseIP("fd7a:115c:a1e0::"), Mask: net.CIDRMask(48, 128)}

// macTailscale: on a Mac, Tailscale's adapter is a utunN like any VPN's, so it's
// told by its addresses, and `tailscale serve`'s ts.net names are let in as the
// Mac app lets them in (serveHandOnHere: on a Mac, Linux and Windows, and since SN1
// only from Tailscale's own process, see router.ServeHTTP and peerowner.go). A
// variable so a test can say either.
var macTailscale = runtime.GOOS == "darwin"

// linuxTailscale: on Linux, `tailscale serve`'s hand-on through serve.sock is
// let in too, the other end told by the kernel (OLD-SERVE1,
// peerowner_linux.go). A variable so a test can say either.
var linuxTailscale = runtime.GOOS == "linux"

// windowsTailscale: on Windows, `tailscale serve`'s hand-on is let in too,
// through the serve port, the other end told by Windows' own tables
// (OLD-SERVE2, peerowner_windows.go). A variable so a test can say either.
var windowsTailscale = runtime.GOOS == "windows"

// servePort is where `tailscale serve` hands the deck on on Windows, which
// has no unix: target: the port after the deck's own, on this computer only
// (127.0.0.1 and ::1), where every connection is identified as it's accepted
// and anything not the Tailscale service's is closed unanswered. The deck's
// own port never counts as `tailscale serve`.
func servePort() int { return Port + 1 }

// acceptedConn is a connection with when it was accepted (Unix nanoseconds):
// what a stamping listenerSet gives, so the process at its other end can be
// checked to have started before it (peerowner_windows.go).
type acceptedConn struct {
	net.Conn
	at int64
}

// tailscaleFrom picks the Tailscale addresses out of one adapter: it must be
// up, Tailscale's, and the address IPv4 in the tailnet range. Tailscale's is one
// named so (tailscale0 on Linux), or on a Mac, whatever its name, one that also
// has an address in Tailscale's own IPv6 range. An address in the IPv4 range on
// another adapter is not Tailscale's: some providers use it for their own customers.
func tailscaleFrom(name string, up bool, ips []net.IP) []string {
	named := strings.HasPrefix(strings.ToLower(name), "tailscale")
	if !up || !named && !(macTailscale && slices.ContainsFunc(ips, func(ip net.IP) bool { return ip.To4() == nil && tailnet6.Contains(ip) })) {
		return nil
	}
	var found []string
	for _, ip := range ips {
		if v4 := ip.To4(); v4 != nil && tailnet.Contains(v4) {
			found = append(found, v4.String())
		}
	}
	return found
}

// phoneHost is the host a phone opens to reach this computer. With the server
// on Tailscale only, that is the Tailscale address, since nothing else answers,
// or "" with no Tailscale here: no phone could open any other; otherwise the
// address on the local network, as before, and Tailscale's only if there is no
// other.
func phoneHost() string {
	// A test copy on this computer only: no phone can open it at all.
	if listenScope == listenThisComputer {
		return ""
	}
	tailscale := tailscaleAddresses()
	if listenScope == listenTailscale {
		if len(tailscale) > 0 {
			return tailscale[0]
		}
		return ""
	}
	if lan := localAddress(); lan != "localhost" || len(tailscale) == 0 {
		return lan
	}
	return tailscale[0]
}

// phoneTailnet is where a phone signed in to Tailscale opens Smolcorp from
// anywhere, for Pair a phone to say beside the Wi-Fi address: "" with no
// Tailscale here, or when the phone's address is Tailscale's already.
func phoneTailnet() string {
	tailscale := tailscaleAddresses()
	if len(tailscale) == 0 || phoneHost() == tailscale[0] {
		return ""
	}
	return fmt.Sprintf("http://%s:%d", tailscale[0], Port)
}

// listenerFor opens what the scope asks for on port. A port in use is tried again every listenInUseRetry for
// listenInUseWait (Windows' alone) before the start says so.
func listenerFor(scope string, port int) (net.Listener, error) {
	end := time.Now().Add(listenInUseWait)
	for {
		listener, err := listenerForOnce(scope, port)
		if err == nil || !portInUseHere(err) || !time.Now().Before(end) {
			return listener, err
		}
		time.Sleep(listenInUseRetry)
	}
}

// listenInUseWait is how long a start tries a port in use again (listenInUseWaitHere): 0 but on Windows. A variable,
// for the rows.
var listenInUseWait = listenInUseWaitHere

const listenInUseRetry = 250 * time.Millisecond

// listenAddress opens each address of a scope that names its addresses: held exclusively on Windows
// (listenAddressHere). A variable, for the rows.
var listenAddress = listenAddressHere

func listenerForOnce(scope string, port int) (net.Listener, error) {
	if scope != listenTailscale && scope != listenThisComputer {
		return listenEverywhere(port)
	}
	set := newListenerSet(port)
	set.listen = listenAddress
	if err := set.add("127.0.0.1"); err != nil {
		return nil, err
	}
	// Another program on ::1 at the port first stops the start, as in the scope "all": a browser opening localhost may
	// try ::1 first, and reach it instead (RTGMHANDR4 O-M). Any other failure is said in the log: where there's no IPv6
	// on loopback, 127.0.0.1 is all there is.
	if err := set.add("::1"); portInUseHere(err) {
		set.Close()
		return nil, loopbackTaken("::1", port, err)
	} else if err != nil {
		log.Printf("smolcorp: no listening on ::1: %v", err)
	}
	if scope == listenThisComputer {
		return set, nil
	}
	// Tailscale's address only once the firewall's rules are set: opening it
	// first would have Windows ask, and make rules that let anyone in.
	set.follow(func() []string {
		if !firewallReady() {
			return nil
		}
		return tailscaleAddresses()
	}, tailscaleRecheck)
	return set, nil
}

// loopbackBesideEverywhere: with the scope "all", a Mac's server also listens on this computer's own addresses,
// 127.0.0.1 and ::1, exactly. Another program of the same user may otherwise listen on 127.0.0.1 at the same port,
// beside the server's every-interface socket, and take every connection made to 127.0.0.1 there: what `smolcorp gm`, a
// hook or a hire sends to Smolcorp, a key in its header (RTGMHANDR1 B2). The server's own exact sockets shut it out,
// whatever options it sets, and one taken earlier stops the start. Linux refuses such a program itself, beside a
// listening every-interface socket, and would refuse the server's own exact sockets too. Windows would let one in
// that sets SO_REUSEADDR, beside exact sockets as beside the every-interface one, so there the every-interface socket
// is held exclusively instead (listenEveryHere), which shuts out any later socket on the port, on any address, and
// the server's own exact ones too (RTGMHANDR2 N1). On both it's off. A variable, for the tests.
var loopbackBesideEverywhere = runtime.GOOS == "darwin"

// listenOnEvery opens port on every interface: held exclusively on Windows (listenEveryHere). A variable so a row on a
// Mac can stand in for it: there a test program listening on every interface can have the firewall ask the owner.
var listenOnEvery = listenEveryHere

// listenExact opens one of this computer's own addresses exactly, beside the every-interface socket. A variable, for
// the tests.
var listenExact = func(address string) (net.Listener, error) { return net.Listen("tcp", address) }

// loopbackTakenError is why the server won't start: it can't listen on host, one of this computer's own addresses, on
// its port, most likely because another program listens there already (127.0.0.1 or ::1 in the scope "all", ::1 in the
// others). Said in the start's error, which keeps err (a port in use, as for the port itself), and the Mac app says it
// in its menu (coreFailedStatus), then tries again.
type loopbackTakenError struct {
	host string
	port int
	err  error
}

func (e *loopbackTakenError) Error() string {
	return fmt.Sprintf("can't also listen on %s, this computer's own address on Smolcorp's port: another program "+
		"may be listening there, and what's sent to Smolcorp on this computer would reach it instead, so Smolcorp "+
		"won't start until it's gone (%v)", net.JoinHostPort(e.host, fmt.Sprint(e.port)), e.err)
}

func (e *loopbackTakenError) Unwrap() error { return e.err }

func loopbackTaken(host string, port int, err error) error {
	return &loopbackTakenError{host: host, port: port, err: err}
}

// listenEverywhere is the scope "all": every interface, and, where loopbackBesideEverywhere says, 127.0.0.1 and ::1
// exactly, all in one listenerSet. 127.0.0.1 not listened on stops the start. ::1 only where the every-interface
// socket is IPv6's too (without IPv6 there's no ::1 for anyone to listen on), and only another's socket there stops the
// start: any other failure (no ::1 on this Mac's loopback) is said in the log, as the other scopes do (RTGMHANDR2 O-E).
func listenEverywhere(port int) (net.Listener, error) {
	every, err := listenOnEvery(port)
	if err != nil || !loopbackBesideEverywhere {
		return every, err
	}
	address, _ := every.Addr().(*net.TCPAddr)
	if address == nil {
		every.Close()
		return nil, fmt.Errorf("listening on every interface gave no port: %v", every.Addr())
	}
	set := newListenerSet(address.Port)
	set.listen = listenExact
	set.keep("", every)
	if err := set.add("127.0.0.1"); err != nil {
		set.Close()
		return nil, loopbackTaken("127.0.0.1", address.Port, err)
	}
	if address.IP.To4() == nil {
		if err := set.add("::1"); errors.Is(err, syscall.EADDRINUSE) {
			set.Close()
			return nil, loopbackTaken("::1", address.Port, err)
		} else if err != nil {
			log.Printf("smolcorp: no listening on ::1: %v", err)
		}
	}
	return set, nil
}

// listenerSet is several listeners on one port, one per address, that serve as
// one: Accept gives the connections of all. Addresses can be added and taken
// away while it runs.
type listenerSet struct {
	port int
	// listen opens one address (net.Listen's by default), and stamp has each
	// connection given as an acceptedConn: the serve port's (peerowner_windows.go).
	listen func(address string) (net.Listener, error)
	stamp  bool

	mu      sync.Mutex
	open    map[string]net.Listener
	managed map[string]bool // the ones follow added, which it also removes
	closed  bool

	conns chan net.Conn
	done  chan struct{}
}

func newListenerSet(port int) *listenerSet {
	return &listenerSet{port: port, open: map[string]net.Listener{}, managed: map[string]bool{},
		conns: make(chan net.Conn), done: make(chan struct{})}
}

func (s *listenerSet) hosts() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var hosts []string
	for host := range s.open {
		hosts = append(hosts, host)
	}
	return hosts
}

func (s *listenerSet) add(host string) error {
	return s.addListener(host, false)
}

func (s *listenerSet) addListener(host string, managed bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return net.ErrClosed
	}
	if _, ok := s.open[host]; ok {
		return nil
	}
	address := net.JoinHostPort(host, fmt.Sprint(s.port))
	listen := s.listen
	if listen == nil {
		listen = func(address string) (net.Listener, error) { return net.Listen("tcp", address) }
	}
	listener, err := listen(address)
	if err != nil {
		return err
	}
	s.open[host] = listener
	s.managed[host] = managed
	go s.pump(host, listener)
	return nil
}

// keep adds listener, already open, as host's: the scope "all"'s every-interface socket (host "").
func (s *listenerSet) keep(host string, listener net.Listener) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.open[host] = listener
	s.managed[host] = false
	go s.pump(host, listener)
}

// pump hands a listener's connections to Accept until it is closed.
func (s *listenerSet) pump(host string, listener net.Listener) {
	for {
		conn, err := listener.Accept()
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				return
			}
			// Anything else is worth a pause, not a spin; and the end of it if the
			// listener has been let go meanwhile.
			s.mu.Lock()
			current := s.open[host] == listener
			s.mu.Unlock()
			if !current {
				return
			}
			time.Sleep(50 * time.Millisecond)
			continue
		}
		if s.stamp {
			conn = acceptedConn{Conn: conn, at: time.Now().UnixNano()}
		}
		select {
		case s.conns <- conn:
		case <-s.done:
			conn.Close()
			return
		}
	}
}

// follow keeps the managed addresses equal to what wanted() says, now and
// every interval after, until the set is closed.
func (s *listenerSet) follow(wanted func() []string, interval time.Duration) {
	s.sync(wanted())
	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				s.sync(wanted())
			case <-s.done:
				return
			}
		}
	}()
}

// sync listens on the wanted addresses it doesn't yet, and stops listening on
// the managed ones that are no longer wanted. An address that can't be opened
// yet (the adapter is still coming up) is tried again next time.
func (s *listenerSet) sync(wanted []string) {
	want := map[string]bool{}
	for _, host := range wanted {
		want[host] = true
		s.mu.Lock()
		_, there := s.open[host]
		s.mu.Unlock()
		if there {
			continue
		}
		if err := s.addListener(host, true); err != nil {
			log.Printf("smolcorp: not yet listening on %s: %v", host, err)
		} else {
			log.Printf("smolcorp: listening on %s", host)
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for host, listener := range s.open {
		if s.managed[host] && !want[host] {
			delete(s.open, host)
			delete(s.managed, host)
			listener.Close()
			log.Printf("smolcorp: no longer listening on %s", host)
		}
	}
}

func (s *listenerSet) Accept() (net.Conn, error) {
	select {
	case conn := <-s.conns:
		return conn, nil
	case <-s.done:
		return nil, net.ErrClosed
	}
}

func (s *listenerSet) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil
	}
	s.closed = true
	close(s.done)
	for host, listener := range s.open {
		listener.Close()
		delete(s.open, host)
	}
	return nil
}

func (s *listenerSet) Addr() net.Addr {
	return &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: s.port}
}
