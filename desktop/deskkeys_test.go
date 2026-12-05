package desktop

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Sauzze/smolcorp/internal/gm"
)

// A desk's keys by handover, the CLI's side in desktop (DSGMKEYSENV §2.2, §3.3, §3.4): `smolcorp api-key-helper`, the
// hook and the "you're a hire" checks, with gm.KeyFromCore a stand-in. Fake keys only, and nothing is started.

const (
	fakeHandedHookKey = "fake-handed-hook-key-0123456789-abcdefgh"
	fakeHandedAPIKey  = "fake-handed-api-key-0123456789-abcdefghijklmnop"
	fakeFileHookKey   = "fake-owner-file-hook-key-0123456789-abcd"
	fakeEnvHookKey    = "fake-env-hook-key-0123456789-abcdefghijk"
	fakeDeskStartID   = "fake-desk-start-3"
)

// keyAsks is a stand-in for the core's handover: what it was asked, and what it answers.
type keyAsks struct {
	mu     sync.Mutex
	asked  []string // "<kind> <startID>"
	answer func(kind string) (string, error)
}

// useKeyAsks puts a stand-in where cmd/smolcorp puts the core's handover on a Mac.
func useKeyAsks(t *testing.T, answer func(kind string) (string, error)) *keyAsks {
	t.Helper()
	k := &keyAsks{answer: answer}
	saved := gm.KeyFromCore
	gm.KeyFromCore = func(port int, kind, startID string) (string, error) {
		k.mu.Lock()
		k.asked = append(k.asked, kind+" "+startID)
		k.mu.Unlock()
		return k.answer(kind)
	}
	t.Cleanup(func() { gm.KeyFromCore = saved })
	return k
}

func (k *keyAsks) take() []string {
	k.mu.Lock()
	defer k.mu.Unlock()
	asked := k.asked
	k.asked = nil
	return asked
}

func varsEnv(vars map[string]string) func(string) string {
	return func(name string) string { return vars[name] }
}

// L1: the helper's stdout is the handed key and a line end, and nothing else, ever; a refusal prints nothing there,
// one line on stderr, and exits 1; with no handover (Linux, Windows) it asks nothing.
func TestTheAPIKeyHelperPrintsTheKeyAloneOrNothing(t *testing.T) {
	asks := useKeyAsks(t, func(string) (string, error) { return fakeHandedAPIKey, nil })
	run := func(args []string, vars map[string]string) (int, string, string) {
		var out, errOut bytes.Buffer
		code := runAPIKeyHelper(args, varsEnv(vars), 7799, &out, &errOut)
		return code, out.String(), errOut.String()
	}
	if code, out, errOut := run(nil, map[string]string{hookStartEnvironment: fakeDeskStartID}); code != 0 || out != fakeHandedAPIKey+"\n" || errOut != "" {
		t.Errorf("handed: exit %d, stdout %q, stderr %q", code, out, errOut)
	}
	if asked := asks.take(); !slices.Equal(asked, []string{"api " + fakeDeskStartID}) {
		t.Errorf("asked %q", asked)
	}
	if code, out, _ := run(nil, nil); code != 0 || out != fakeHandedAPIKey+"\n" || !slices.Equal(asks.take(), []string{"api "}) {
		t.Errorf("no marker: exit %d %q", code, out)
	}
	for name, answer := range map[string]func(string) (string, error){
		"a refusal": func(string) (string, error) {
			return "", errors.New("Smolcorp didn't give this smolcorp this desk's API key: Refused: not on the API key.")
		},
		"no core": func(string) (string, error) {
			return "", errors.New("can't reach Smolcorp to get this desk's API key: is it running?\nsecond line")
		},
		"not a key":       func(string) (string, error) { return "a reason with spaces", nil },
		"an empty answer": func(string) (string, error) { return "", nil },
	} {
		asks.answer = answer
		code, out, errOut := run(nil, map[string]string{hookStartEnvironment: fakeDeskStartID})
		if code != 1 || out != "" || strings.Count(errOut, "\n") != 1 || !strings.HasPrefix(errOut, "smolcorp api-key-helper: ") {
			t.Errorf("%s: exit %d, stdout %q, stderr %q", name, code, out, errOut)
		}
		if strings.Contains(errOut, fakeHandedAPIKey) {
			t.Errorf("%s: the key on stderr: %q", name, errOut)
		}
	}
	asks.answer = func(string) (string, error) { return fakeHandedAPIKey, nil }
	asks.take()
	if code, out, errOut := run([]string{"--print"}, nil); code != 1 || out != "" || errOut == "" || len(asks.take()) != 0 {
		t.Errorf("an argument: exit %d %q %q", code, out, errOut)
	}
	gm.KeyFromCore = nil
	if code, out, errOut := run(nil, map[string]string{hookStartEnvironment: fakeDeskStartID}); code != 1 || out != "" || errOut != apiKeyHelperNotHere+"\n" {
		t.Errorf("no handover: exit %d %q %q", code, out, errOut)
	}
}

// L4: on a Mac a desk's hook, by its marker or a hook key left in its environment, asks the core for its key and never
// reads the owner's file; refused, its event is dropped, unsent, with no note. The owner's own sessions read the file,
// as before.
func TestOnAMacADesksHookAsksTheCoreForItsKeyAndNeverReadsTheFile(t *testing.T) {
	asks := useKeyAsks(t, func(string) (string, error) { return fakeHandedHookKey, nil })
	reads := 0
	read := func(string) ([]byte, error) { reads++; return []byte(fakeFileHookKey), nil }
	port := portFromEnvironment("")
	for _, vars := range []map[string]string{
		{hookStartEnvironment: fakeDeskStartID},
		{hireStartEnvironment: fakeDeskStartID},
		{hookKeyEnvironment: fakeEnvHookKey},
		{hookKeyEnvironment: fakeEnvHookKey, hookStartEnvironment: fakeDeskStartID, hireStartEnvironment: fakeDeskStartID},
	} {
		key, err := hookKeyFor(port, varsEnv(vars), read)
		want := "hook " + fakeDeskStartID
		if vars[hookStartEnvironment]+vars[hireStartEnvironment] == "" {
			want = "hook "
		}
		if key != fakeHandedHookKey || err != nil || !slices.Equal(asks.take(), []string{want}) {
			t.Errorf("%v: key %q %v", vars, key, err)
		}
	}
	asks.answer = func(string) (string, error) { return "", errors.New("refused") }
	if key, err := hookKeyFor(port, varsEnv(map[string]string{hookStartEnvironment: fakeDeskStartID}), read); key != "" || err == nil {
		t.Errorf("refused: %q %v", key, err)
	}
	if reads != 0 {
		t.Errorf("a desk's hook read the owner's file %d times", reads)
	}
	asks.take()
	if key, err := hookKeyFor(port, varsEnv(nil), read); key != fakeFileHookKey || err != nil || reads != 1 || len(asks.take()) != 0 {
		t.Errorf("the owner's session: %q %v, read %d", key, err, reads)
	}

	// The whole hook: the handed key is sent; refused, nothing is sent, and the drop is said here alone.
	var mu sync.Mutex
	var sent []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		sent = append(sent, r.URL.Path+" "+r.Header.Get(hookKeyHeader))
		mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()
	t.Setenv(hookRelayEnvironment, "")
	t.Setenv(hookKeyEnvironment, "")
	t.Setenv(hireStartEnvironment, "")
	t.Setenv(hookStartEnvironment, fakeDeskStartID)
	tab := func(Agent, []byte) (string, string, bool) { return "tmux:%1@/tmp/fake-socket", "", true }
	asks.answer = func(string) (string, error) { return fakeHandedHookKey, nil }
	var stderr bytes.Buffer
	if reason := runHook("claude", mustPort(t, server.URL), []byte(`{"hook_event_name":"Stop"}`), tab, &stderr); reason != "" {
		t.Errorf("handed: dropped %q", reason)
	}
	asks.answer = func(string) (string, error) { return "", errors.New("refused") }
	if reason := runHook("claude", mustPort(t, server.URL), []byte(`{"hook_event_name":"Stop"}`), tab, &stderr); reason != dropNoKey || !strings.Contains(stderr.String(), dropNoKey) {
		t.Errorf("refused: dropped %q, said %q", reason, stderr.String())
	}
	mu.Lock()
	defer mu.Unlock()
	if !slices.Equal(sent, []string{"/hook " + fakeHandedHookKey}) {
		t.Errorf("sent %q", sent)
	}
}

// L6 (desktop's sites) and L7: the marker alone makes a hire for the hold and the demo's fence, and a desk for its
// hook's tmux tab, as the keys did.
func TestOnAMacADesksMarkersAloneMakeItADesk(t *testing.T) {
	useKeyAsks(t, func(string) (string, error) { return fakeHandedHookKey, nil })
	for _, name := range []string{hireKeyEnvironment, hookKeyEnvironment, hookStartEnvironment} {
		t.Setenv(name, "")
	}
	t.Setenv(hireStartEnvironment, fakeDeskStartID)
	var out bytes.Buffer
	if code := runHold([]string{"on"}, &out, time.Now); code != 2 || !strings.Contains(out.String(), "not for a hire") {
		t.Errorf("hold: %d %q", code, out.String())
	}
	if !demoFenceHere().hireSession {
		t.Error("the demo's fence doesn't see a hire")
	}
	t.Setenv(hireStartEnvironment, "")
	if demoFenceHere().hireSession {
		t.Error("the demo's fence sees a hire with no marker and no key")
	}

	const deskTab = "tmux:%1@/tmp/smolcorp-tmux/hire-h1"
	in := map[string]string{"TMUX": "/tmp/smolcorp-tmux/hire-h1,123,0", "TMUX_PANE": "%1"}
	for _, marker := range []string{hookStartEnvironment, hireStartEnvironment} {
		vars := map[string]string{marker: fakeDeskStartID}
		for name, value := range in {
			vars[name] = value
		}
		if tab := deskTmuxTab(Claude, varsEnv(vars)); tab != deskTab {
			t.Errorf("%s alone: tab %q", marker, tab)
		}
	}
	if tab := deskTmuxTab(Claude, varsEnv(in)); tab != "" {
		t.Errorf("no marker: tab %q", tab)
	}
}

// L8 (desktop's part): with no handover (Linux and Windows), a desk's hook key is its environment's as before, and a
// marker changes nothing: no desk, no tab, the owner's file.
func TestOnLinuxAndWindowsADesksHookKeyIsStillTheEnvironments(t *testing.T) {
	saved := gm.KeyFromCore
	gm.KeyFromCore = nil
	t.Cleanup(func() { gm.KeyFromCore = saved })
	reads := 0
	read := func(string) ([]byte, error) { reads++; return []byte(fakeFileHookKey), nil }
	port := portFromEnvironment("")
	if key, err := hookKeyFor(port, varsEnv(map[string]string{hookKeyEnvironment: fakeEnvHookKey}), read); key != fakeEnvHookKey || err != nil || reads != 0 {
		t.Errorf("the environment's key: %q %v, read %d", key, err, reads)
	}
	marker := map[string]string{hookStartEnvironment: fakeDeskStartID, "TMUX": "/tmp/s,1,0", "TMUX_PANE": "%1"}
	if key, err := hookKeyFor(port, varsEnv(marker), read); key != fakeFileHookKey || err != nil || reads != 1 {
		t.Errorf("a marker alone: %q %v, read %d", key, err, reads)
	}
	if deskHook(varsEnv(marker)) || deskTmuxTab(Claude, varsEnv(marker)) != "" {
		t.Error("a marker alone made a desk with no handover")
	}
	var out bytes.Buffer
	if code := runAPIKeyHelper(nil, varsEnv(marker), port, &out, io.Discard); code != 1 || out.Len() != 0 {
		t.Errorf("api-key-helper: %d %q", code, out.String())
	}
	if !isHireEnvironment(varsEnv(map[string]string{hireKeyEnvironment: "fake-hire-key"})) {
		t.Error("a hire's key isn't a hire's")
	}
}
