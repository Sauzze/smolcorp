package desktop

import (
	"bytes"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Sauzze/smolcorp/internal/gm"
)

// RTGMHANDR2 B3, for a desk's kinds: until the core holds its port, a desk's send, hook and API keys are no more handed
// over than the GM's token is. The core restarted with its desks rooted and its desk-start socket open, while another
// program holds 127.0.0.1 at its port: its start is refused, so it isn't serving. A desk's real `smolcorp` asks for its
// key through that socket and is refused in words, before the kind's own checks; the other program hears nothing. Once
// the core holds a port of its own, the same ask is handed the key. (The every-interface socket is a stand-in here:
// listenloopback_test.go, so these rows are a Mac's.)

// unservedCore is that core: its deck and desks, its desk-start socket, the port the other program holds, what that
// program heard, how often each desk kind's own checks ran, and the core's log.
type unservedCore struct {
	k          *keyDesks
	socket     string
	takerHeard func() []string
	mu         sync.Mutex
	asked      map[string]int
	pid        int
	logged     *bytes.Buffer
}

func unservedDeskCore(t *testing.T) *unservedCore {
	t.Helper()
	servingNow(t, false)
	u := &unservedCore{k: deskKeysDeck(t), asked: map[string]int{}, logged: &bytes.Buffer{}}
	// A socket's path can't be much over 100 bytes, and a test's own folder is named after the test.
	dir, err := os.MkdirTemp("", "ks")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	u.socket = filepath.Join(dir, "s")
	listener, err := net.Listen("unix", u.socket)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	s := &deskStarter{}
	s.handOverTo(u.k.d.answerGM, nil)
	s.handKeysTo(func(conn net.Conn, kind, startID string) string {
		u.mu.Lock()
		u.asked[kind]++
		u.mu.Unlock()
		return u.k.d.answerDeskKey(conn, kind, startID)
	})
	go s.serve(listener)
	was := gmLookOf
	gmLookOf = func(net.Conn) gmHandOverLook {
		u.mu.Lock()
		defer u.mu.Unlock()
		return asker(u.pid, true, keyTree)
	}
	t.Cleanup(func() { gmLookOf = was })
	log.SetOutput(u.logged)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	keyRefusedLogged.Lock()
	keyRefusedLogged.at = map[string]time.Time{}
	keyRefusedLogged.Unlock()

	var made []*everyStandIn
	withEveryStandIn(t, &made)
	port := freePort(t)
	address := net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
	bound, said, takerHeard := loopbackTake(t, address)
	if !bound {
		t.Fatalf("the other program couldn't listen on %s first: %s", address, said)
	}
	u.takerHeard = takerHeard
	swap(t, &Port, port)
	if listener, err := listenServing(listenAll, port); err == nil {
		listener.Close()
		t.Fatalf("the core started with another program on %s", address)
	}
	if serving.Load() {
		t.Fatal("a start that couldn't listen says the core is serving")
	}
	swap(t, &gm.KeyFromCore, func(port int, kind, startID string) (string, error) {
		return gm.AskCore(u.socket, kind, port, startID)
	})
	for _, name := range []string{"SMOLCORP_GM_TOKEN", "SMOLCORP_GM_START", hireKeyEnvironment, hookKeyEnvironment,
		hookRelayEnvironment, hireStartEnvironment, hookStartEnvironment} {
		t.Setenv(name, "")
	}
	t.Setenv("SMOLCORP_PORT", fmt.Sprint(port))
	return u
}

// asking has desk pid ask from now on.
func (u *unservedCore) asking(pid int) {
	u.mu.Lock()
	u.pid = pid
	u.mu.Unlock()
}

// checked is how often kind's own checks ran.
func (u *unservedCore) checked(kind string) int {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.asked[kind]
}

// refusedBeforeServing is what is wrong after a desk's ask of kind while the core isn't serving, given what its
// `smolcorp` said: nothing, when it was refused in the gate's words, its kind's checks never ran, the other program
// heard nothing, and the core's log says so with the gate's fixed words.
func (u *unservedCore) refusedBeforeServing(kind, said string) string {
	words := strings.TrimPrefix(handoverNotServing, gmRefusalStart)
	var wrong []string
	if !strings.Contains(said, words) {
		wrong = append(wrong, fmt.Sprintf("it said %q", hidden(said, u.k.keys())))
	}
	if n := u.checked(kind); n != 0 {
		wrong = append(wrong, fmt.Sprintf("the kind's own checks ran %d times", n))
	}
	if heard := u.takerHeard(); len(heard) != 0 {
		wrong = append(wrong, fmt.Sprintf("the other program heard %q", heard))
	}
	if !strings.Contains(u.logged.String(), "a key wasn't handed over: "+words) {
		wrong = append(wrong, fmt.Sprintf("the core's log: %q", u.logged.String()))
	}
	return strings.Join(wrong, "; ")
}

// serve has the core hold a port of its own, as Serve does once it listens (listenServing), and serve there: what it
// heard, each request's path and its key's header.
func (u *unservedCore) serve(t *testing.T, header string) func() []string {
	t.Helper()
	port := freePort(t)
	core, err := listenServing(listenAll, port)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { core.Close() })
	if !serving.Load() {
		t.Fatal("the core listens and doesn't say it's serving")
	}
	swap(t, &Port, port)
	t.Setenv("SMOLCORP_PORT", fmt.Sprint(port))
	var mu sync.Mutex
	var heard []string
	go func() {
		_ = http.Serve(core, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			mu.Lock()
			heard = append(heard, r.URL.Path+" "+r.Header.Get(header))
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte("{}"))
		}))
	}()
	return func() []string {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(heard)
	}
}

func TestOnAMacAHiresSendKeyIsntHandedOverBeforeTheCoreHoldsItsPort(t *testing.T) {
	u := unservedDeskCore(t)
	u.asking(630)
	t.Setenv(hireStartEnvironment, u.k.a.startID)
	send := []string{"send", "gm", "--text", "Review done.", "--id", "h-001"}
	var out, errs bytes.Buffer
	if code := gm.Run(send, &out, &errs); code == 0 {
		t.Errorf("smolcorp gm send before the core serves: exit 0 %q", hidden(out.String(), u.k.keys()))
	}
	if wrong := u.refusedBeforeServing(handKindHire, errs.String()); wrong != "" {
		t.Errorf("smolcorp gm send before the core serves: %s", wrong)
	}
	heard := u.serve(t, hireKeyHeader)
	errs.Reset()
	_ = gm.Run(send, &out, &errs)
	if got := heard(); len(got) == 0 || !strings.HasSuffix(got[0], " "+u.k.a.send) {
		t.Errorf("once the core serves: it heard %q; the command said %q", hiddenAll(got, u.k.keys()), hidden(errs.String(), u.k.keys()))
	}
}

func TestOnAMacADesksHookKeyIsntHandedOverBeforeTheCoreHoldsItsPort(t *testing.T) {
	u := unservedDeskCore(t)
	u.asking(630)
	t.Setenv(hookStartEnvironment, u.k.a.startID)
	tab := func(Agent, []byte) (string, string, bool) { return "tmux:%1@/tmp/fake-socket", "", true }
	event := []byte(`{"hook_event_name":"Stop"}`)
	var errs bytes.Buffer
	if reason := runHook("claude", Port, event, tab, &errs); reason != dropNoKey {
		t.Errorf("the hook before the core serves: dropped %q, want %q", reason, dropNoKey)
	}
	// The hook says only its drop: the core's words are in its log.
	if wrong := u.refusedBeforeServing(handKindHook, handoverNotServing); wrong != "" {
		t.Errorf("the hook before the core serves: %s", wrong)
	}
	heard := u.serve(t, hookKeyHeader)
	if reason := runHook("claude", Port, event, tab, &errs); reason != "" || !slices.Equal(heard(), []string{"/hook " + u.k.a.hook}) {
		t.Errorf("once the core serves: dropped %q, it heard %q", reason, hiddenAll(heard(), u.k.keys()))
	}
}

func TestOnAMacTheAPIKeyIsntHandedOverBeforeTheCoreHoldsItsPort(t *testing.T) {
	u := unservedDeskCore(t)
	u.asking(830)
	t.Setenv(hookStartEnvironment, u.k.api.startID)
	var out, errs bytes.Buffer
	if code := runAPIKeyHelper(nil, os.Getenv, Port, &out, &errs); code != 1 || out.Len() != 0 {
		t.Errorf("smolcorp api-key-helper before the core serves: exit %d, said %q on its standard output", code, hidden(out.String(), u.k.keys()))
	}
	if wrong := u.refusedBeforeServing(handKindAPI, errs.String()); wrong != "" {
		t.Errorf("smolcorp api-key-helper before the core serves: %s", wrong)
	}
	u.serve(t, hookKeyHeader)
	out.Reset()
	errs.Reset()
	if code := runAPIKeyHelper(nil, os.Getenv, Port, &out, &errs); code != 0 || out.String() != fakeHireKey+"\n" {
		t.Errorf("once the core serves: exit %d %q %q", code, hidden(out.String(), u.k.keys()), errs.String())
	}
}

// hiddenAll is hidden for each of lines.
func hiddenAll(lines, keys []string) []string {
	out := make([]string, len(lines))
	for i, line := range lines {
		out[i] = hidden(line, keys)
	}
	return out
}
