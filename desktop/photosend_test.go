package desktop

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
)

// Sending a message with images (IMG3a, the image drop's design §5.3, §5.4 step 1, and §8's rows 2, 3, 15 and 17's
// Send): generated pictures, stand-in desks, the fake launcher; no agent or terminal. A send to a launcher's window
// that passes every gate reaches the launcher's own read of its box, here a draft, and so types nothing and gives its
// images back (draftIn); its paste is photolauncher_test.go's, a tmux pane's photoattach_test.go's.

// sayThrough sends body to POST /talk/say for s1 through the router, as the window on this computer.
func sayThrough(t *testing.T, d *Deck, body string) (int, string) {
	t.Helper()
	d.mu.Lock()
	window := d.access.WindowKey
	d.mu.Unlock()
	got := serve(t, d, call{method: "POST", target: "/talk/say?session=s1", host: "localhost:7710", from: thisComputer,
		body: body, headers: map[string]string{hookKeyHeader: window}})
	return got.Code, strings.TrimSpace(got.Body.String())
}

// draftIn puts a draft in f's box, bracketed paste on: a send with images past every gate then stops at the launcher's
// own read of its box (IMG3c), nothing typed and its images given back.
func draftIn(t *testing.T, f *fakeLauncher) {
	t.Helper()
	f.show("\x1b[?2004h", pane(t, "draft"))
}

// withPhotos is a /talk/say body of text and ids.
func withPhotos(text string, ids ...string) string {
	data, _ := json.Marshal(map[string]any{"text": text, "photos": append([]string{}, ids...)})
	return string(data)
}

// stillStaged fails unless each id is staged, owned by no send, with its file there.
func stillStaged(t *testing.T, d *Deck, ids ...string) {
	t.Helper()
	for _, id := range ids {
		d.mu.Lock()
		photo := d.staged[id]
		owned := photo != nil && photo.owned()
		d.mu.Unlock()
		if photo == nil || owned {
			t.Errorf("%s: staged %v, owned %v", id, photo != nil, owned)
			continue
		}
		if _, err := os.Stat(stagedPath(t, d, id)); err != nil {
			t.Errorf("%s: its file: %v", id, err)
		}
	}
}

// noSending fails if a desk is still taken for a send.
func noSending(t *testing.T, d *Deck) {
	t.Helper()
	d.mu.Lock()
	defer d.mu.Unlock()
	if len(d.sending) != 0 {
		t.Errorf("a desk is still taken for a send: %v", d.sending)
	}
}

// RT126IMG3A O6 on /dictate: the phone's body, too, is one object with nothing after it, words alone or not.
func TestADictateBodyWithAnythingAfterItsObjectIsRefused(t *testing.T) {
	saved := tailscaleAddresses
	tailscaleAddresses = func() []string { return []string{"100.64.1.2"} }
	t.Cleanup(func() { tailscaleAddresses = saved })
	d, f := stageDeck(t)
	d.mu.Lock()
	d.config.PhoneMicEnabled = true
	d.mu.Unlock()
	phone := pair(t, d)
	dictate := func(body string) (int, string) {
		r := httptest.NewRequest(http.MethodPost, "/dictate?session=s1", strings.NewReader(body))
		r.Header.Set(hookKeyHeader, phone)
		r.Header.Set("Content-Type", "application/json")
		r.Host, r.RemoteAddr = "100.64.1.2:7710", "100.101.102.103:50000"
		r = r.WithContext(context.WithValue(r.Context(), http.LocalAddrContextKey, &net.TCPAddr{IP: net.ParseIP("100.64.1.2"), Port: 7710}))
		w := httptest.NewRecorder()
		(&router{deck: d}).ServeHTTP(w, r)
		return w.Code, strings.TrimSpace(w.Body.String())
	}
	for _, body := range []string{`{"text":"fix the login","send":true} x`, `{"text":"fix the login"}{"text":"rm"}`,
		withPhotos("look", strings.Repeat("0a", 16)) + `{}`} {
		if status, says := dictate(body); status != http.StatusBadRequest || says != sendOneObject {
			t.Errorf("%s: %d %q", body, status, says)
		}
	}
	if typed := offBy(f); len(typed) != 0 {
		t.Fatalf("typed %q", typed)
	}
	if status, says := dictate(`{"text":"fix the login","send":true}` + "\n"); status != http.StatusNoContent {
		t.Errorf("one object: %d %q", status, says)
	}
}

// On, as in this version (IMG6): a body naming photos is no feature that isn't here. An id this desk can't be sent is
// refused in words of its own, and nothing is typed; an empty list is words alone. Off, either is unknown, answered as
// the routes are. Words alone go as ever, either way.
func TestASendWithImagesIsInThisVersion(t *testing.T) {
	d, f := windowDeck(t)
	unsent, none := withPhotos("look", strings.Repeat("0a", 16)), withPhotos("look")
	if status, says := sayThrough(t, d, unsent); status/100 == 2 || status == http.StatusNotFound || says == notInThisVersion {
		t.Errorf("on: %s: %d %q", unsent, status, says)
	}
	if typed := offBy(f); len(typed) != 0 {
		t.Fatalf("on: typed %q", typed)
	}
	if status, says := sayThrough(t, d, none); status != http.StatusNoContent {
		t.Errorf("on: %s: %d %q", none, status, says)
	}
	if typed := strings.Join(offBy(f), ""); !strings.Contains(typed, "look") {
		t.Errorf("on: an empty list typed %q", typed)
	}
	before := len(offBy(f))
	turnOff(t, &photoOn)
	for _, body := range []string{unsent, none} {
		if status, says := sayThrough(t, d, body); status != http.StatusNotFound || says != notInThisVersion {
			t.Errorf("off: %s: %d %q", body, status, says)
		}
	}
	if typed := offBy(f); len(typed) != before {
		t.Fatalf("off: typed %q", typed[before:])
	}
	returnsForgotten(d) // the empty list's Return, a moment ago
	if status, says := sayThrough(t, d, `{"text":"fix the login"}`); status != http.StatusNoContent {
		t.Errorf("words alone: %d %q", status, says)
	}
}

// The phone's /dictate as the window's /talk/say above (RT126IMG6 O1). On: images from the Wi-Fi are refused in words of
// their own, and an empty list over Tailscale is words alone. Off, a body naming photos is unknown from anywhere,
// answered as the routes are, before any other word about images, and nothing is typed. Words alone go either way.
func TestADictateWithImagesIsInThisVersion(t *testing.T) {
	saved := tailscaleAddresses
	tailscaleAddresses = func() []string { return []string{"100.64.1.2"} }
	t.Cleanup(func() { tailscaleAddresses = saved })
	d, f := windowDeck(t)
	d.mu.Lock()
	d.config.PhoneMicEnabled, d.config.PhoneTextWiFi = true, true
	d.mu.Unlock()
	phone := pair(t, d)
	dictate := func(overWiFi bool, body string) (int, string) {
		target := "/dictate?session=s1"
		r := httptest.NewRequest(http.MethodPost, target, strings.NewReader(body))
		if overWiFi {
			r = httptest.NewRequest(http.MethodPost, signedTarget(http.MethodPost, target+"&t="+url.QueryEscape(phone), body, time.Now()), strings.NewReader(body))
			r.Host, r.RemoteAddr = deckOnWiFi, aPhone
		} else {
			r.Header.Set(hookKeyHeader, phone)
			r.Host, r.RemoteAddr = "100.64.1.2:7710", "100.101.102.103:50000"
			r = r.WithContext(context.WithValue(r.Context(), http.LocalAddrContextKey, &net.TCPAddr{IP: net.ParseIP("100.64.1.2"), Port: 7710}))
		}
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		(&router{deck: d}).ServeHTTP(w, r)
		return w.Code, strings.TrimSpace(w.Body.String())
	}
	unsent, none := withPhotos("look", strings.Repeat("0a", 16)), withPhotos("look")
	if status, says := dictate(true, unsent); status != http.StatusForbidden || says != photoTailnetOnly {
		t.Errorf("on, over the Wi-Fi: %s: %d %q", unsent, status, says)
	}
	if typed := offBy(f); len(typed) != 0 {
		t.Fatalf("on: typed %q", typed)
	}
	if status, says := dictate(false, none); status != http.StatusNoContent {
		t.Errorf("on, over Tailscale: %s: %d %q", none, status, says)
	}
	if typed := strings.Join(offBy(f), ""); !strings.Contains(typed, "look") {
		t.Errorf("on: an empty list typed %q", typed)
	}
	before := len(offBy(f))
	turnOff(t, &photoOn)
	for _, overWiFi := range []bool{true, false} {
		for _, body := range []string{unsent, none} {
			if status, says := dictate(overWiFi, body); status != http.StatusNotFound || says != notInThisVersion {
				t.Errorf("off, over the Wi-Fi %v: %s: %d %q", overWiFi, body, status, says)
			}
		}
	}
	if typed := offBy(f); len(typed) != before {
		t.Fatalf("off: typed %q", typed[before:])
	}
	returnsForgotten(d) // the empty list's Return, a moment ago
	if status, says := dictate(false, `{"text":"fix the login"}`); status != http.StatusNoContent {
		t.Errorf("words alone: %d %q", status, says)
	}
}

// onTabOf puts s1 on tab.
func onTabOf(d *Deck, tab string) {
	d.mu.Lock()
	d.sessions.Get("s1").Tab = tab
	d.mu.Unlock()
}

// RT126IMG3A N1: a new effort level that waits for its desk to be free waits, still pending, while a message with
// images is being sent there: asked as it would be typed, and again on the key worker for a send that took the desk
// meanwhile. Once the desk is given back, /effort goes.
func TestAQueuedEffortWaitsWhileItsDeskIsSending(t *testing.T) {
	d, f := windowDeck(t)
	pending := func() string {
		d.mu.Lock()
		defer d.mu.Unlock()
		return d.sessions.Get("s1").PendingEffort
	}
	queue := func(level string) {
		d.mu.Lock()
		d.sessions.Get("s1").PendingEffort = level
		d.changed()
		d.mu.Unlock()
	}
	// Taken before: never queued.
	mark, ok := d.markSending("launcher:L1", photoSending{session: "s1"})
	if !ok {
		t.Fatal("not taken")
	}
	queue("high")
	if got := pending(); got != "high" {
		t.Errorf("taken before: pending %q", got)
	}
	d.clearSending("launcher:L1", mark)
	waitTyped := func(level string) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for !slices.Contains(f.written(), "/effort "+level) {
			if time.Now().After(deadline) {
				t.Fatalf("/effort %s not typed once given back: %q", level, f.written())
			}
			time.Sleep(10 * time.Millisecond)
		}
		if got := pending(); got != "" {
			t.Errorf("typed, and still pending %q", got)
		}
	}
	waitTyped("high")
	// Taken while its job waited for the key worker: put back, then typed once given back.
	busy, release := make(chan struct{}), make(chan struct{})
	d.work <- func() { close(busy); <-release }
	<-busy
	queue("low")
	mark, ok = d.markSending("launcher:L1", photoSending{session: "s1"})
	if !ok {
		t.Fatal("not taken")
	}
	close(release)
	deadline := time.Now().Add(5 * time.Second)
	for pending() != "low" {
		if time.Now().After(deadline) {
			t.Fatalf("not put back: pending %q, typed %q", pending(), f.written())
		}
		time.Sleep(10 * time.Millisecond)
	}
	if slices.Contains(f.written(), "/effort low") {
		t.Fatalf("typed into a desk being sent to: %q", f.written())
	}
	d.clearSending("launcher:L1", mark)
	waitTyped("low")
}
