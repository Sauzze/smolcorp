package desktop

import (
	"bufio"
	"bytes"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/Sauzze/smolcorp/internal/gm"
)

// RTGMHANDR3 O-I's words are the General Manager's: "log in again with smolcorp gm login" is its next step alone. When
// the core's check of a connection (coreHolds) or a key's ask finds Smolcorp answering on its port but not on its
// desk-start socket, or the core ended while its connection was looked for, each caller is told its own next step: the
// GM logs in again, a hire's next start gets a new key, a desk's hook drops its event (send-failed, as before), and
// the API key's helper says to try again, then to fire its hire and hire it again (RT1266R1 O-C, RT1266R3 O2). No
// message holds a key.

// gmLogIn is the GM's next step, which no desk is told.
const gmLogIn = "smolcorp gm login"

// answeringPort is a port something answers on (the test's own listener, which takes and closes each connection), and
// a connection made to it: the core's check of that connection finds nothing on a desk-start socket that isn't there.
func answeringPort(t *testing.T) (int, net.Conn) {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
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
			conn.Close()
		}
	}()
	conn, err := net.Dial("tcp", listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	return listener.Addr().(*net.TCPAddr).Port, conn
}

// noSocket is a desk-start socket's path with nothing there.
func noSocket(t *testing.T) string { return filepath.Join(shortTempDir(t), "none") }

// coreEndedFor is coreHolds' refusal for kind when the core ends once found holding the connection (RTGMHANDR3 O-H's
// shape: the core is this test program re-run, on a desk-start stand-in that holds what it accepts and on 127.0.0.1,
// killed and reaped between its two checks). false where this test program's signature can't be read: then no program
// passes for Smolcorp's.
func coreEndedFor(t *testing.T, kind string) (error, bool) {
	t.Helper()
	if own := gmOwnSigning(); !own.read || own.team == "" && own.cdhash == "" {
		return nil, false
	}
	socket := filepath.Join(shortTempDir(t), "s")
	address := net.JoinHostPort("127.0.0.1", strconv.Itoa(freePort(t)))
	program, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(program, "-test.run=^$")
	cmd.Env = append(os.Environ(), loopbackTakerVariable+"=holding "+socket+" "+address)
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
	swap(t, &coreHoldsFound, end)
	return coreHolds(conn, socket, kind), true
}

// saysNoLogIn fails the row if a desk's words tell it to log in as the GM, or say Smolcorp may not be running when its
// port answers.
func saysNoLogIn(t *testing.T, what, said string) {
	t.Helper()
	if strings.Contains(said, "log in") || strings.Contains(said, gmLogIn) || strings.Contains(said, "is it running?") {
		t.Errorf("%s: %q", what, said)
	}
}

// saysNoKey fails the row if any of said holds one of keys.
func saysNoKey(t *testing.T, said string, keys ...string) {
	t.Helper()
	for _, key := range keys {
		if strings.Contains(said, key) {
			t.Errorf("a key was said: %q", strings.ReplaceAll(said, key, "<key>"))
		}
	}
}

func TestOnAMacTheGMsChecksAndAskKeepTheirLogInWords(t *testing.T) {
	port, conn := answeringPort(t)
	if err := coreHolds(conn, noSocket(t), gm.KindGM); err != errCoreSocketSilent {
		t.Errorf("the GM's check, the socket silent while the port answers: %v", err)
	}
	if _, err := gm.AskCore(noSocket(t), gm.KindGM, port, ""); err == nil || !strings.Contains(err.Error(), "log in again with "+gmLogIn) {
		t.Errorf("the GM's ask, the socket silent while the port answers: %v", err)
	}
	if err, ok := coreEndedFor(t, gm.KindGM); ok && (err == nil || err.Error() != "the program on Smolcorp's own socket ended while its connection was looked for") {
		t.Errorf("the GM's check, the core ended once found holding the connection: %v", err)
	}
}

func TestOnAMacAHiresChecksAndAskSayItsNextStartGetsANewKey(t *testing.T) {
	const next = "the hire's next start gets a new key"
	const key = "fake-send-key-for-the-words-0123456789"
	_, conn := answeringPort(t)
	if err := coreHolds(conn, noSocket(t), gm.KindHire); err == nil || !strings.Contains(err.Error(), next) {
		t.Errorf("a hire's check, the socket silent while the port answers: %v", err)
	} else {
		saysNoLogIn(t, "a hire's check, the socket silent", err.Error())
	}
	if err, ok := coreEndedFor(t, gm.KindHire); ok {
		if err == nil || !strings.Contains(err.Error(), "ended while its connection was looked for") || !strings.Contains(err.Error(), next) {
			t.Errorf("a hire's check, the core ended once found holding the connection: %v", err)
		} else {
			saysNoLogIn(t, "a hire's check, the core ended", err.Error())
		}
	}

	// The real `smolcorp gm send` of a hire: handed its key, it sends nothing where the core's socket is silent, and
	// says its own next step. Then, its ask itself finding the socket silent, the same.
	for _, name := range []string{"SMOLCORP_GM_TOKEN", "SMOLCORP_GM_START", hireKeyEnvironment, hookKeyEnvironment,
		hookRelayEnvironment, hookStartEnvironment} {
		t.Setenv(name, "")
	}
	t.Setenv(hireStartEnvironment, fakeDeskStartID)
	address := net.JoinHostPort("127.0.0.1", strconv.Itoa(freePort(t)))
	bound, said, heard := loopbackTake(t, address)
	if !bound {
		t.Fatalf("the other program couldn't listen on %s: %s", address, said)
	}
	_, taker, _ := net.SplitHostPort(address)
	t.Setenv("SMOLCORP_PORT", taker)
	var kinds []string
	missing := noSocket(t)
	swap(t, &gm.CoreHolds, func(conn net.Conn, kind string) error {
		kinds = append(kinds, kind)
		return coreHolds(conn, missing, kind)
	})
	send := func() (int, string) {
		var out, errs bytes.Buffer
		code := gm.Run([]string{"send", "gm", "--text", "Review done.", "--id", "h-001"}, &out, &errs)
		return code, out.String() + errs.String()
	}
	swap(t, &gm.KeyFromCore, func(int, string, string) (string, error) { return key, nil })
	if code, said := send(); code == 0 || !strings.Contains(said, next) || len(heard()) != 0 || !slices.Equal(slices.Compact(kinds), []string{gm.KindHire}) {
		t.Errorf("smolcorp gm send, the core's socket silent: exit %d %q; checked for %q; it heard %q", code, strings.ReplaceAll(said, key, "<key>"), kinds, heard())
	} else {
		saysNoLogIn(t, "smolcorp gm send, the core's socket silent", said)
		saysNoKey(t, said, key)
	}
	swap(t, &gm.KeyFromCore, func(port int, kind, startID string) (string, error) { return gm.AskCore(missing, kind, port, startID) })
	if code, said := send(); code == 0 || !strings.Contains(said, "can't hand over this hire's send key") || !strings.Contains(said, next) || len(heard()) != 0 {
		t.Errorf("smolcorp gm send, its ask finding the socket silent: exit %d %q; it heard %q", code, said, heard())
	} else {
		saysNoLogIn(t, "smolcorp gm send, its ask finding the socket silent", said)
	}
}

func TestOnAMacADesksHookChecksDropItsEventAsSendFailed(t *testing.T) {
	const next = "its events are dropped"
	const key = "fake-hook-key-for-the-words-0123456789"
	_, conn := answeringPort(t)
	if err := coreHolds(conn, noSocket(t), gm.KindHook); err == nil || !strings.Contains(err.Error(), next) {
		t.Errorf("a hook's check, the socket silent while the port answers: %v", err)
	} else {
		saysNoLogIn(t, "a hook's check, the socket silent", err.Error())
	}
	if err, ok := coreEndedFor(t, gm.KindHook); ok {
		if err == nil || !strings.Contains(err.Error(), "ended while its connection was looked for") || !strings.Contains(err.Error(), next) {
			t.Errorf("a hook's check, the core ended once found holding the connection: %v", err)
		} else {
			saysNoLogIn(t, "a hook's check, the core ended", err.Error())
		}
	}

	// The real hook of a desk: handed its key, it sends nothing, not its event and not its note, where the core's socket
	// is silent, and drops the event as no answer (send-failed). Then, its ask itself finding the socket silent, it has
	// no key (no-key). Neither says the key.
	for _, name := range []string{"SMOLCORP_GM_TOKEN", "SMOLCORP_GM_START", hireKeyEnvironment, hookKeyEnvironment,
		hookRelayEnvironment, hireStartEnvironment} {
		t.Setenv(name, "")
	}
	t.Setenv(hookStartEnvironment, fakeDeskStartID)
	address := net.JoinHostPort("127.0.0.1", strconv.Itoa(freePort(t)))
	bound, said, heard := loopbackTake(t, address)
	if !bound {
		t.Fatalf("the other program couldn't listen on %s: %s", address, said)
	}
	_, at, _ := net.SplitHostPort(address)
	taker, _ := strconv.Atoi(at)
	var kinds []string
	missing := noSocket(t)
	swap(t, &gm.CoreHolds, func(conn net.Conn, kind string) error {
		kinds = append(kinds, kind)
		return coreHolds(conn, missing, kind)
	})
	tab := func(Agent, []byte) (string, string, bool) { return "tmux:%1@/tmp/fake-socket", "", true }
	event := []byte(`{"hook_event_name":"Stop"}`)
	var errs bytes.Buffer
	swap(t, &gm.KeyFromCore, func(int, string, string) (string, error) { return key, nil })
	if reason := runHook("claude", taker, event, tab, &errs); reason != dropSendFailed || len(heard()) != 0 || len(kinds) == 0 || slices.ContainsFunc(kinds, func(k string) bool { return k != gm.KindHook }) {
		t.Errorf("the hook, the core's socket silent: dropped %q; checked for %q; it heard %q", reason, kinds, heard())
	}
	swap(t, &gm.KeyFromCore, func(port int, kind, startID string) (string, error) { return gm.AskCore(missing, kind, port, startID) })
	if reason := runHook("claude", taker, event, tab, &errs); reason != dropNoKey || len(heard()) != 0 {
		t.Errorf("the hook, its ask finding the socket silent: dropped %q; it heard %q", reason, heard())
	}
	if _, err := gm.AskCore(missing, gm.KindHook, taker, fakeDeskStartID); err == nil || !strings.Contains(err.Error(), "can't hand over this desk's hook key") || !strings.Contains(err.Error(), next) {
		t.Errorf("a hook's ask, the socket silent while the port answers: %v", err)
	} else {
		saysNoLogIn(t, "a hook's ask, the socket silent", err.Error())
	}
	saysNoKey(t, errs.String(), key)
}

func TestOnAMacTheAPIKeyHelperSaysItsDesksNextStartReachesSmolcorp(t *testing.T) {
	const next = "try again; if it still can't reach Smolcorp, fire this hire and hire it again." // RT1266R1 O-C
	port, _ := answeringPort(t)
	missing := noSocket(t)
	swap(t, &gm.KeyFromCore, func(port int, kind, startID string) (string, error) { return gm.AskCore(missing, kind, port, startID) })
	getenv := func(name string) string {
		if name == hookStartEnvironment {
			return fakeDeskStartID
		}
		return ""
	}
	var out, errs bytes.Buffer
	if code := runAPIKeyHelper(nil, getenv, port, &out, &errs); code != 1 || out.Len() != 0 ||
		!strings.Contains(errs.String(), "can't hand over this desk's API key") || !strings.Contains(errs.String(), next) {
		t.Errorf("smolcorp api-key-helper, the socket silent while the port answers: exit %d, said %q on its standard output, %q", code, out.String(), errs.String())
	} else {
		saysNoLogIn(t, "smolcorp api-key-helper, the socket silent", errs.String())
	}
	// Nothing on the port either: Smolcorp may not be running, as before.
	closed, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	closed.Close()
	out.Reset()
	errs.Reset()
	if code := runAPIKeyHelper(nil, getenv, closed.Addr().(*net.TCPAddr).Port, &out, &errs); code != 1 || out.Len() != 0 || !strings.Contains(errs.String(), "is it running?") {
		t.Errorf("smolcorp api-key-helper, nothing on the socket or the port: exit %d, %q", code, errs.String())
	}
}
