package desktop

import (
	"bytes"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/Sauzze/smolcorp/internal/gm"
)

// RTGMHANDR2 N2, for a desk's keys: on a Mac a hire's send key and a desk's hook key, handed over by the core, go only
// on a connection whose server end the core holds, the core being the process on its desk-start socket (this test
// program here, through the real check). Another process listening on the port (the other program, this test program
// re-run) is sent nothing: not the hire's call, not the hook's event, not its note. A server the core holds is sent
// the key. The API key goes to Claude Code, not to a port: nothing of it to check (apikeyhelper.go).

// heldCore is that core: the port the other program holds and what it heard, and a server of the core's own and what
// it heard (each request's path and header).
type heldCore struct {
	taker, own int
	takerHeard func() []string
	ownHeard   func() []string
}

func coreHoldingDeskKey(t *testing.T, kind, key, header string) *heldCore {
	t.Helper()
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
	t.Cleanup(func() { coreSocket.Close() })
	// It holds each connection until the other end lets go, as the desk-start socket does (it waits for a line): a
	// connection closed at once can be gone before the asker reads who holds it.
	go func() {
		for {
			conn, err := coreSocket.Accept()
			if err != nil {
				return
			}
			go func() {
				_, _ = io.Copy(io.Discard, conn)
				conn.Close()
			}()
		}
	}()
	swap(t, &gm.KeyFromCore, func(_ int, asked, _ string) (string, error) {
		if asked != kind {
			return "", fmt.Errorf("asked for %q", asked)
		}
		return key, nil
	})
	swap(t, &gm.CoreHolds, func(conn net.Conn, kind string) error { return coreHolds(conn, socket, kind) })
	for _, name := range []string{"SMOLCORP_GM_TOKEN", "SMOLCORP_GM_START", hireKeyEnvironment, hookKeyEnvironment,
		hookRelayEnvironment, hireStartEnvironment, hookStartEnvironment} {
		t.Setenv(name, "")
	}

	h := &heldCore{taker: freePort(t)}
	address := net.JoinHostPort("127.0.0.1", strconv.Itoa(h.taker))
	bound, said, takerHeard := loopbackTake(t, address)
	if !bound {
		t.Fatalf("the other program couldn't listen on %s: %s", address, said)
	}
	h.takerHeard = takerHeard

	own, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { own.Close() })
	h.own = own.Addr().(*net.TCPAddr).Port
	var mu sync.Mutex
	var heard []string
	go func() {
		_ = http.Serve(own, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			mu.Lock()
			heard = append(heard, r.URL.Path+" "+r.Header.Get(header))
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte("{}"))
		}))
	}()
	h.ownHeard = func() []string {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(heard)
	}
	return h
}

func TestOnAMacAHiresSendKeyGoesOnlyWhereTheCoreHoldsTheConnection(t *testing.T) {
	const key = "fake-send-key-for-the-check-0123456789"
	h := coreHoldingDeskKey(t, gm.KindHire, key, hireKeyHeader)
	t.Setenv(hireStartEnvironment, fakeDeskStartID)
	send := func(port int) (int, string) {
		t.Setenv("SMOLCORP_PORT", fmt.Sprint(port))
		var out, errs bytes.Buffer
		code := gm.Run([]string{"send", "gm", "--text", "Review done.", "--id", "h-001"}, &out, &errs)
		return code, strings.ReplaceAll(out.String()+errs.String(), key, "<key>")
	}

	address := net.JoinHostPort("127.0.0.1", strconv.Itoa(h.taker))
	if code, said := send(h.taker); code == 0 || len(h.takerHeard()) != 0 ||
		!strings.Contains(said, "nothing was sent to http://"+address+": another program, not Smolcorp, is listening on "+address) {
		t.Errorf("another program on %s: exit %d %q; it heard %q", address, code, said, h.takerHeard())
	}
	if _, said := send(h.own); !slices.Equal(h.ownHeard(), []string{"/setup/gm/send " + key}) {
		t.Errorf("the core's own server: heard %q; the command said %q", hiddenAll(h.ownHeard(), []string{key}), said)
	}
}

func TestOnAMacADesksHookKeyGoesOnlyWhereTheCoreHoldsTheConnection(t *testing.T) {
	const key = "fake-hook-key-for-the-check-0123456789"
	h := coreHoldingDeskKey(t, gm.KindHook, key, hookKeyHeader)
	t.Setenv(hookStartEnvironment, fakeDeskStartID)
	tab := func(Agent, []byte) (string, string, bool) { return "tmux:%1@/tmp/fake-socket", "", true }
	event := []byte(`{"hook_event_name":"Stop"}`)

	// Its send isn't made, so it's said as no answer, and its note about that isn't sent either.
	var errs bytes.Buffer
	if reason := runHook("claude", h.taker, event, tab, &errs); reason != dropSendFailed || len(h.takerHeard()) != 0 {
		t.Errorf("another program on 127.0.0.1:%d: dropped %q; it heard %q", h.taker, reason, h.takerHeard())
	}
	if reason := runHook("claude", h.own, event, tab, &errs); reason != "" || !slices.Equal(h.ownHeard(), []string{"/hook " + key}) {
		t.Errorf("the core's own server: dropped %q, heard %q", reason, hiddenAll(h.ownHeard(), []string{key}))
	}
	if strings.Contains(errs.String(), key) {
		t.Error("the hook said its key")
	}
}
