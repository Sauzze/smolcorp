package desktop

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Sauzze/smolcorp/internal/sandbox"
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

// §5.3 and §8.3: the body is decoded once. A field named twice, in any case or escape, and a key that is photos only by
// case or folding, alone or not, are refused 400 before staging is touched; photos is a list of at most 4 texts. The
// one decode is what the send reads.
func TestASendWithImagesReadsItsBodyOnce(t *testing.T) {
	d, f := stageDeck(t)
	id := stagedIDOf(t, stageThrough(t, d, "", testPNG(t)))
	q := `"` + id + `"`
	for body, want := range map[string]string{
		`{"text":"look","photos":[` + q + `],"Photos":[` + q + `]}`:       sendFieldsOnce,
		`{"photos":[` + q + `],"\u0070hotos":[` + q + `]}`:                sendFieldsOnce,
		`{"text":"a","text":"b","photos":[` + q + `]}`:                    sendFieldsOnce,
		`{"text":"a","TEXT":"b"}`:                                         sendFieldsOnce,
		`{"text":"look","Photos":[` + q + `]}`:                            photoFieldNamed,
		`{"PHOTOS":[` + q + `]}`:                                          photoFieldNamed,
		`{"photoſ":[` + q + `]}`:                                          photoFieldNamed,
		`{"\u0050hotos":[` + q + `]}`:                                     photoFieldNamed,
		`{"text":"look","photos":` + q + `}`:                              photosNotAList,
		`{"text":"look","photos":[1]}`:                                    photosNotAList,
		`{"text":"look","photos":null}`:                                   photosNotAList,
		`{"text":"look","photos":[` + strings.Repeat(q+",", 4) + q + `]}`: photoTooMany,
		// Anything after the object, which the decode would leave unread (RT126IMG3A O6).
		`{"text":"a","text":"b"} x`:                    sendOneObject,
		`{"photos":[` + q + `]}{"Photos":[` + q + `]}`: sendOneObject,
		`{"text":"look"} {"send":false}`:               sendOneObject,
		`{"text":"look","photos":[` + q + `]}]`:        sendOneObject,
	} {
		if status, says := sayThrough(t, d, body); status != http.StatusBadRequest || says != want {
			t.Errorf("%s: %d %q, not %q", body, status, says, want)
		}
	}
	if typed := offBy(f); len(typed) != 0 {
		t.Fatalf("typed %q", typed)
	}
	stillStaged(t, d, id)
	// What the one decode read is what's sent: to the launcher's read of its box past every check, its id given back;
	// white space after the object is nothing after it.
	draftIn(t, f)
	if status, says := sayThrough(t, d, withPhotos("look", id)+" \n"); status != http.StatusConflict || says != photoBoxHeld {
		t.Errorf("sent: %d %q", status, says)
	}
	stillStaged(t, d, id)
	// Four images go with one message (RT126IMG3A O3).
	four := []string{id}
	for range 3 {
		four = append(four, stagedIDOf(t, stageThrough(t, d, "", testPNG(t))))
	}
	if status, says := sayThrough(t, d, withPhotos("look", four...)); status != http.StatusConflict || says != photoBoxHeld {
		t.Errorf("four: %d %q", status, says)
	}
	stillStaged(t, d, four...)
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

// RT126IMG3A O1 (RT126IMG2A O6): the images are put where the desk the words go to reads them, read from the tab the
// words are aimed at. A session that moved to another tab between the aim and that read is refused, its images given
// back.
func TestImagesReadFromAnotherTabThanTheAimAreGivenBack(t *testing.T) {
	d, f := stageDeck(t)
	newFakeLauncherAs(t, d, "L2", "/work/api", "", "", "idle-empty", true)
	runSessionTakes(t, d, "L2")
	id := stagedIDOf(t, stageThrough(t, d, "", testPNG(t)))
	aim, _, why := d.typeTarget(textFromWindow, "s1")
	if why != "" || aim.name != "launcher:L1" {
		t.Fatalf("the aim: %q %q", aim.name, why)
	}
	onTabOf(d, "launcher:L2")
	if _, status, says := d.putStagedFor(officeWindowID, "s1", aim, []string{id}); status != http.StatusConflict || says != photoDeskChanged {
		t.Errorf("moved: %d %q", status, says)
	}
	stillStaged(t, d, id)
	onTabOf(d, "launcher:L1")
	sending, status, says := d.putStagedFor(officeWindowID, "s1", aim, []string{id})
	if says != "" || sending.tab != aim.name {
		t.Fatalf("its own tab: %d %q, read from %q", status, says, sending.tab)
	}
	d.photosBack(sending)
	stillStaged(t, d, id)
	if typed := offBy(f); len(typed) != 0 {
		t.Errorf("typed %q", typed)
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

// §5.3 and §8.2: an id goes only with the caller that staged it, to the desk it was staged for, within its wait; a
// phone sends images over Tailscale only, Typing over Wi-Fi or not. Each refusal types nothing and keeps the id
// staged, and an id that isn't there any more says to take it out and drop it in again (RT126IMG4).
func TestAnImageGoesOnlyFromItsCallerToItsDeskAndOverTailscale(t *testing.T) {
	saved := tailscaleAddresses
	tailscaleAddresses = func() []string { return []string{"100.64.1.2"} }
	t.Cleanup(func() { tailscaleAddresses = saved })
	d, f := stageDeck(t)
	d.mu.Lock()
	d.config.PhoneMicEnabled, d.config.PhoneTextWiFi = true, true
	d.mu.Unlock()
	phone := pair(t, d)
	ask := func(path, host, from, local string, body []byte, kind string) (int, string) {
		r := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(body))
		if host == deckOnWiFi {
			r = httptest.NewRequest(http.MethodPost, signedTarget(http.MethodPost, path+"&t="+url.QueryEscape(phone), string(body), time.Now()), bytes.NewReader(body))
		} else {
			r.Header.Set(hookKeyHeader, phone)
		}
		r.Host, r.RemoteAddr = host, from
		r.Header.Set("Content-Type", kind)
		if local != "" {
			ip, _, _ := net.SplitHostPort(local)
			r = r.WithContext(context.WithValue(r.Context(), http.LocalAddrContextKey, &net.TCPAddr{IP: net.ParseIP(ip), Port: 7710}))
		}
		w := httptest.NewRecorder()
		(&router{deck: d}).ServeHTTP(w, r)
		return w.Code, strings.TrimSpace(w.Body.String())
	}
	overTailscale := func(path string, body []byte, kind string) (int, string) {
		return ask(path, "100.64.1.2:7710", "100.101.102.103:50000", "100.64.1.2:7710", body, kind)
	}
	status, staged := overTailscale("/photo?session=s1", testPNG(t), "image/png")
	var answer struct{ Photo string }
	if status != http.StatusOK || json.Unmarshal([]byte(staged), &answer) != nil {
		t.Fatalf("the phone's: %d %q", status, staged)
	}
	byPhone := answer.Photo
	byWindow := stagedIDOf(t, stageThrough(t, d, "", testPNG(t)))
	// A second desk, s2, which takes images too.
	newFakeLauncherAs(t, d, "L2", "/work/web", "", "", "idle-empty", true)
	d.Ingest(map[string]any{"hook_event_name": "Stop", "session_id": "s2", "cwd": "/work/web"}, "claude", "launcher:L2", "", 20)
	runSessionTakes(t, d, "L2")
	for what, got := range map[string]func() (int, string){
		"the phone's, by the window": func() (int, string) { return sayThrough(t, d, withPhotos("look", byPhone)) },
		"the window's, by the phone": func() (int, string) {
			return overTailscale("/dictate?session=s1", []byte(withPhotos("look", byWindow)), "application/json")
		},
		"the window's, by Windows' window device": func() (int, string) {
			return d.typeMessage(textFromWindow, "a-window-device", sayBody{text: "look", photos: []string{byWindow}, named: true}, "s1")
		},
		"the phone's, by phone B": func() (int, string) {
			return d.typeMessage(textFromPhone, "phone-b", sayBody{text: "look", photos: []string{byPhone}, named: true}, "s1")
		},
		"the window's, to another desk": func() (int, string) {
			return d.typeMessage(textFromWindow, officeWindowID, sayBody{text: "look", photos: []string{byWindow}, named: true}, "s2")
		},
	} {
		if status, says := got(); status != http.StatusConflict || says != photoSendGone {
			t.Errorf("%s: %d %q", what, status, says)
		}
	}
	// The phone over the Wi-Fi, Typing over Wi-Fi on: its words go, its images don't.
	if status, says := ask("/dictate?session=s1", deckOnWiFi, aPhone, "", []byte(withPhotos("look", byPhone)), "application/json"); status != http.StatusForbidden || says != photoTailnetOnly {
		t.Errorf("over the Wi-Fi: %d %q", status, says)
	}
	if typed := offBy(f); len(typed) != 0 {
		t.Fatalf("typed %q", typed)
	}
	stillStaged(t, d, byPhone, byWindow)
	// Each from its own caller, to its own desk: past every gate.
	draftIn(t, f)
	if status, says := overTailscale("/dictate?session=s1", []byte(withPhotos("look", byPhone)), "application/json"); status != http.StatusConflict || says != photoBoxHeld {
		t.Errorf("the phone's own: %d %q", status, says)
	}
	if status, says := sayThrough(t, d, withPhotos("", byWindow)); status != http.StatusConflict || says != photoBoxHeld {
		t.Errorf("the window's own, images alone: %d %q", status, says)
	}
	stillStaged(t, d, byPhone, byWindow)
	// Ten minutes old: gone.
	d.mu.Lock()
	d.staged[byWindow].at = time.Now().Add(-stagedPhotoWait)
	d.mu.Unlock()
	if status, says := sayThrough(t, d, withPhotos("look", byWindow)); status != http.StatusConflict || says != photoSendGone {
		t.Errorf("ten minutes old: %d %q", status, says)
	}
	if typed := offBy(f); len(typed) != 0 {
		t.Fatalf("typed %q", typed)
	}
}

// A send that passes every gate to a launcher whose box holds a draft types nothing, gives its images back as they were
// (the inbox copy gone, the id staged and free, ✕ still takes it), lets the desk go, and says so. The words' rules come
// first, as typeText's; Type only with images is refused.
func TestASendThatPassesEveryGateStopsAtAHeldBoxAndGivesItsImagesBack(t *testing.T) {
	d, f := stageDeck(t)
	draftIn(t, f)
	sandboxedHireDesk(t, d, "hire01", true)
	id := stagedIDOf(t, stageThrough(t, d, "", testPNG(t)))
	no := false
	for what, c := range map[string]struct {
		body   sayBody
		status int
		says   string
	}{
		"words and an image":  {sayBody{text: "what's wrong here?", photos: []string{id}, named: true}, http.StatusConflict, photoBoxHeld},
		"an image alone":      {sayBody{photos: []string{id}, named: true}, http.StatusConflict, photoBoxHeld},
		"Type only":           {sayBody{text: "look", send: &no, photos: []string{id}, named: true}, http.StatusBadRequest, photoWithSend},
		"a shell command":     {sayBody{text: "!ls", photos: []string{id}, named: true}, http.StatusBadRequest, noBangPrompt},
		"too long":            {sayBody{text: strings.Repeat("a", phoneTextLongest+1), photos: []string{id}, named: true}, http.StatusBadRequest, tooLong},
		"an empty list sends": {sayBody{text: "words", photos: []string{}, named: true}, http.StatusNoContent, ""},
	} {
		d.mu.Lock()
		delete(d.lastReturn, "s1")
		d.mu.Unlock()
		if status, says := d.typeMessage(textFromWindow, officeWindowID, c.body, "s1"); status != c.status || says != c.says {
			t.Errorf("%s: %d %q", what, status, says)
		}
		stillStaged(t, d, id)
		noSending(t, d)
	}
	if typed := offBy(f); len(typed) != 2 || !strings.Contains(typed[0], "words") {
		t.Errorf("typed %q: only the words sent with no image", typed)
	}
	inbox := filepath.Join(hireFolder(supportDir, "hire01"), sandbox.InboxName)
	if names, _ := os.ReadDir(inbox); len(names) != 0 {
		t.Errorf("its inbox: %v", names)
	}
	if got := stageThrough(t, d, "&drop="+id, nil); got.Code != http.StatusNoContent {
		t.Errorf("✕ after: %d %s", got.Code, got.Body)
	}
}

// §5.3 and §8.17's Send: every check of the card's is made again at Send (putStaged), and a desk that stopped taking
// images since its image was staged is refused with the card's own words, nothing typed, the id still staged.
func TestASendIsRefusedBeforeTypingWithTheCardsWords(t *testing.T) {
	d, f := stageDeck(t)
	id := stagedIDOf(t, stageThrough(t, d, "", testPNG(t)))
	change := func(c func(*launcherTab)) {
		d.mu.Lock()
		c(d.launchers["L1"])
		d.mu.Unlock()
	}
	for _, c := range []struct {
		what   string
		change func()
		back   func()
		want   string
	}{
		{"--settings", func() { change(func(l *launcherTab) { l.said.flagSettings = true }) },
			func() { change(func(l *launcherTab) { l.said.flagSettings = false }) }, photoFlagSettings},
		{"an older Claude Code", func() { change(func(l *launcherTab) { l.said.claudeVersion = "2.1.300" }) },
			func() { change(func(l *launcherTab) { l.said.claudeVersion = imageFloor }) }, photoBelowFloor},
		{"no temp=own", func() { change(func(l *launcherTab) { l.said.tempOwn = false }) },
			func() { change(func(l *launcherTab) { l.said.tempOwn = true }) }, photoNoRunTemp},
		{"its launcher doesn't take images", func() { change(func(l *launcherTab) { l.said.takesImages = false }) },
			func() { change(func(l *launcherTab) { l.said.takesImages = true }) }, photoStartAgain},
		{"an image went elsewhere", func() {
			d.mu.Lock()
			d.photoElsewhere = map[string]bool{"s1": true}
			d.mu.Unlock()
		}, func() {
			d.mu.Lock()
			d.photoElsewhere = nil
			d.mu.Unlock()
		}, photoElsewhere},
		{"off a Mac", func() { imagesHere = false }, func() { imagesHere = true }, photoOffAMac},
	} {
		c.change()
		card := d.photoTaking("s1", deskTyping{OK: true}, Claude)
		status, says := sayThrough(t, d, withPhotos("look", id))
		if card.OK || card.Why != c.want || status != http.StatusConflict || says != card.Why {
			t.Errorf("%s: the card %+v, the send %d %q", c.what, card, status, says)
		}
		c.back()
		stillStaged(t, d, id)
		noSending(t, d)
	}
	// Asking you something: the typing's own refusal, first.
	asksAt(d, "launcher:L1", 30)
	if status, says := sayThrough(t, d, withPhotos("look", id)); status != http.StatusConflict || says != windowAnswerFirst {
		t.Errorf("asking: %d %q", status, says)
	}
	stillStaged(t, d, id)
	if typed := offBy(f); len(typed) != 0 {
		t.Errorf("typed %q", typed)
	}
}

// §5.3 and §8.15: each path the desk would be told is one Claude Code reads whole as one image's: absolute, with no
// quote, backslash or control character, and no space before "/", a quote or a drive. A support folder whose name
// would be split refuses the send (500), nothing typed, the id still staged.
func TestAnImagePathClaudeCodeWouldSplitIsNeverTyped(t *testing.T) {
	good := "/Users/ada/Library/Application Support/Smolcorp/hires/h1/inbox/smolcorp-photo-0123abcd.png"
	if why := unpastablePath(good); why != "" {
		t.Errorf("the Mac's support path: %s", why)
	}
	for _, bad := range []string{
		"Library/Smolcorp/photos/a/smolcorp-photo-0a.png", `/Users/a"b/x.png`, `/Users/a\b/x.png`, "/Users/a\x1bb/x.png",
		"/Users/a\nb/x.png", "/Users/a\u0085b/x.png", "/Users/a\u2028b/x.png", "/Users/ada /x.png", "/Users/ada 'x.png",
		`/Users/ada "x.png`, `/Users/ada C:\x.png`, "/Users/a\x7fb/x.png",
	} {
		if unpastablePath(bad) == "" {
			t.Errorf("%q passed", bad)
		}
	}
	// A support folder whose name ends with a space: its photos would follow " /".
	imagesOn(t)
	saved, settle := host, phoneTextSettle
	host, phoneTextSettle = nil, time.Millisecond
	t.Cleanup(func() { host, phoneTextSettle = saved, settle })
	d := newTestDeckAfter(t, func() {
		spaced := filepath.Join(supportDir, "Smolcorp ")
		if err := os.MkdirAll(spaced, 0o700); err != nil {
			t.Fatal(err)
		}
		supportDir = spaced
		t.Cleanup(func() { _ = unlistPhotos(filepath.Join(spaced, photosFolder), false) })
	})
	f := newFakeLauncherAs(t, d, "L1", "/work/api", "", "", "idle-empty", true)
	d.Ingest(map[string]any{"hook_event_name": "Stop", "session_id": "s1", "cwd": "/work/api"}, "claude", "launcher:L1", "", 20)
	runSessionTakes(t, d, "L1")
	id := stagedIDOf(t, stageThrough(t, d, "", testPNG(t)))
	if status, says := sayThrough(t, d, withPhotos("look", id)); status != http.StatusInternalServerError || says != photoPathUnsafe {
		t.Errorf("%d %q", status, says)
	}
	stillStaged(t, d, id)
	noSending(t, d)
	if typed := offBy(f); len(typed) != 0 {
		t.Errorf("typed %q", typed)
	}
}

// §5.4 step 1 and §8.8: while a message with images is being sent to a desk, nothing else goes into it: a key, the
// window's or phone's words, a second send with images (409, its images given back); mail waits, without a try
// counted, whether its hire is the desk's or works where it does. The send's own jobs go. Once the desk is given back,
// everything goes as ever.
func TestTheSendingMarkKeepsEveryOtherWayIntoItsDeskOut(t *testing.T) {
	d, f := stageDeck(t)
	mark, ok := d.markSending("launcher:L1", photoSending{session: "s1", hire: "h9"})
	if !ok {
		t.Fatal("not taken")
	}
	if _, again := d.markSending("launcher:L1", photoSending{session: "s1"}); again {
		t.Fatal("taken twice")
	}
	d.mu.Lock()
	d.config.PhoneMicEnabled = true
	d.mu.Unlock()
	if status, says := d.TypeWindowText("fix the login", "s1", nil); status != http.StatusConflict || says != photoStillSending {
		t.Errorf("the window's words: %d %q", status, says)
	}
	if status, says := d.TypePhoneText("fix the login", "s1", nil); status != http.StatusConflict || says != photoStillSending {
		t.Errorf("the phone's words: %d %q", status, says)
	}
	if status, says := d.pressTo("launcher:L1", Claude, press(Enter)); status != http.StatusConflict || says != photoStillSending {
		t.Errorf("a key: %d %q", status, says)
	}
	id := stagedIDOf(t, stageThrough(t, d, "", testPNG(t)))
	if status, says := sayThrough(t, d, withPhotos("look", id)); status != http.StatusConflict || says != photoStillSending {
		t.Errorf("a second send with images: %d %q", status, says)
	}
	stillStaged(t, d, id)
	if typed := offBy(f); len(typed) != 0 {
		t.Fatalf("typed %q", typed)
	}
	// Its own jobs go.
	ran := false
	if status, _ := d.inTabAs(mark, "launcher:L1", func(Tab) error { ran = true; return nil }); status != http.StatusNoContent || !ran {
		t.Errorf("the send's own job: %d, ran %v", status, ran)
	}
	// Mail waits: for the hire the mark names, and for one working where its session does; not for another.
	pump := d.mailPumpOf()
	for _, h := range []Hire{{ID: "h9", Name: "ada", Folder: keptPath("/work/elsewhere")}, {ID: "h2", Name: "bob", Folder: keptPath("/work/api")}} {
		tries := 0
		if got := pump.typeIn(h, "hi", func() bool { tries++; return true }); got.Outcome != mailWaiting || got.Note != mailWaitsASending || tries != 0 {
			t.Errorf("mail for %s: %+v, %d tries", h.Name, got, tries)
		}
	}
	if d.sendingTo(Hire{ID: "h3", Name: "cy", Folder: keptPath("/work/web")}) {
		t.Error("mail for a desk not being sent to waits")
	}
	d.clearSending("launcher:L1", mark)
	noSending(t, d)
	if status, says := d.TypeWindowText("fix the login", "s1", nil); status != http.StatusNoContent {
		t.Errorf("given back: %d %q", status, says)
	}
	if d.sendingTo(Hire{ID: "h9", Name: "ada", Folder: keptPath("/work/api")}) {
		t.Error("given back, and mail still waits")
	}
}

// §3 « Cleaned » and RT126IMG2A's O6: a send the paste hold holds owns its images (✕ can't take them) until it settles,
// by the hold's own mark even with the send's own let go (RT126IMG3A O2); once the hold ends it is checked again from
// the same desk and tab, and a send that doesn't paste its images lets them go. A desk whose tab changed meanwhile is
// refused, and so is one whose place changed on the same tab (RT126IMG3A O4), and Setup is told.
func TestAHeldSendOwnsItsImagesUntilTheHoldSettlesThem(t *testing.T) {
	d, f := stageDeck(t)
	draftIn(t, f)
	newFakeLauncherAs(t, d, "L2", "/work/api", "", "", "idle-empty", true)
	runSessionTakes(t, d, "L2")
	for _, c := range []struct {
		what, hold string
		change     func()
		want       string
	}{
		{"as it was", "run-img-a", func() {}, photoBoxHeld},
		// The desk's session now on another tab.
		{"moved", "run-img-b", func() { onTabOf(d, "launcher:L2") }, photoDeskChanged},
		// Its launcher now a hire's, given images in its own inbox, not in the photos folder.
		{"its place changed", "run-img-c", func() { sandboxedHireDesk(t, d, "hire01", true) }, photoDeskChanged},
	} {
		moved := c.what
		id := stagedIDOf(t, stageThrough(t, d, "", testPNG(t)))
		folder := filepath.Dir(stagedPath(t, d, id))
		holdOn(t, d, c.hold, time.Now().Add(10*time.Minute))
		if status, says := sayThrough(t, d, withPhotos("look", id)); status != http.StatusAccepted || says != heldWords {
			t.Fatalf("held: %d %q", status, says)
		}
		if got := stageThrough(t, d, "&drop="+id, nil); got.Code != http.StatusNotFound {
			t.Errorf("✕ during the hold: %d", got.Code)
		}
		// The hold's own mark keeps them, whatever becomes of the send's.
		d.mu.Lock()
		d.staged[id].sending = false
		d.mu.Unlock()
		if got := stageThrough(t, d, "&drop="+id, nil); got.Code != http.StatusNotFound {
			t.Fatalf("%s: ✕ during the hold, held alone: %d", c.what, got.Code)
		}
		d.mu.Lock()
		d.staged[id].sending = true
		d.mu.Unlock()
		c.change()
		holdOff(t, d)
		deadline := time.Now().Add(5 * time.Second)
		for {
			d.mu.Lock()
			_, kept := d.staged[id]
			d.mu.Unlock()
			if !kept || time.Now().After(deadline) {
				if kept {
					t.Fatalf("%s: still staged after the hold", moved)
				}
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		if _, err := os.Lstat(folder); err == nil {
			t.Errorf("%s: its folder stayed", moved)
		}
		_, _, _, _, notes := d.hold.state(time.Now())
		if !slices.ContainsFunc(notes, func(n holdNote) bool { return n.at.After(time.Now().Add(-time.Second)) && n.why == c.want }) {
			t.Errorf("%s: Setup's notes %+v, not %q", moved, notes, c.want)
		}
		d.hold.mu.Lock()
		d.hold.notes = nil
		d.hold.mu.Unlock()
		noSending(t, d)
		// The hold rests between two holds.
		d.hold.mu.Lock()
		d.hold.ended = time.Now().Add(-time.Hour)
		d.hold.mu.Unlock()
		onTabOf(d, "launcher:L1")
	}
	if typed := offBy(f); len(typed) != 0 {
		t.Errorf("typed %q", typed)
	}
}

// onTabOf puts s1 on tab.
func onTabOf(d *Deck, tab string) {
	d.mu.Lock()
	d.sessions.Get("s1").Tab = tab
	d.mu.Unlock()
}

// RT126IMG3A O5: a held send whose desk another send has taken once the hold ends stays held, its images still its own,
// as for a desk asking you something; it goes once the desk is given back.
func TestAHeldSendWhoseDeskIsTakenStaysHeld(t *testing.T) {
	d, f := stageDeck(t)
	draftIn(t, f)
	id := stagedIDOf(t, stageThrough(t, d, "", testPNG(t)))
	holdOn(t, d, "run-img-o5", time.Now().Add(10*time.Minute))
	if status, says := sayThrough(t, d, withPhotos("look", id)); status != http.StatusAccepted || says != heldWords {
		t.Fatalf("held: %d %q", status, says)
	}
	mark, ok := d.markSending("launcher:L1", photoSending{session: "s1"})
	if !ok {
		t.Fatal("not taken")
	}
	holdOff(t, d)
	d.mu.Lock()
	photo := d.staged[id]
	owned := photo != nil && photo.owned()
	d.mu.Unlock()
	_, _, _, waiting, notes := d.hold.state(time.Now())
	if !owned || waiting != 1 || len(notes) != 0 {
		t.Fatalf("the desk taken: owned %v, %d waiting, notes %+v", owned, waiting, notes)
	}
	d.clearSending("launcher:L1", mark)
	d.hold.look(time.Now())
	d.mu.Lock()
	_, kept := d.staged[id]
	d.mu.Unlock()
	_, _, _, waiting, notes = d.hold.state(time.Now())
	if kept || waiting != 0 || !slices.ContainsFunc(notes, func(n holdNote) bool { return n.why == photoBoxHeld }) {
		t.Errorf("given back: kept %v, %d waiting, notes %+v", kept, waiting, notes)
	}
	noSending(t, d)
	if typed := offBy(f); len(typed) != 0 {
		t.Errorf("typed %q", typed)
	}
}

// RT126IMG3A N3: a phone's send held by the paste hold, phone text switched off before the hold ends, is not sent:
// its images are let go and Setup says the switch is why, as for the phone's words.
func TestAHeldPhoneSendIsNotSentOnceItsSwitchIsOff(t *testing.T) {
	d, f := stageDeck(t)
	d.mu.Lock()
	d.config.PhoneMicEnabled = true
	d.mu.Unlock()
	status, id := sendTestPhoto(d, textFromPhone, "image/png", bytes.NewReader(testPNG(t)))
	if status != http.StatusOK {
		t.Fatalf("the phone's: %d %q", status, id)
	}
	holdOn(t, d, "run-img-n3", time.Now().Add(10*time.Minute))
	if status, says := d.typeMessage(textFromPhone, "a-phone", sayBody{text: "look", photos: []string{id}, named: true}, "s1"); status != http.StatusAccepted || says != heldWords {
		t.Fatalf("held: %d %q", status, says)
	}
	d.mu.Lock()
	d.config.PhoneMicEnabled = false
	d.mu.Unlock()
	holdOff(t, d)
	d.mu.Lock()
	_, kept := d.staged[id]
	d.mu.Unlock()
	_, _, _, waiting, notes := d.hold.state(time.Now())
	if kept || waiting != 0 || !slices.ContainsFunc(notes, func(n holdNote) bool { return n.why == phoneTextOff }) {
		t.Errorf("kept %v, %d waiting, notes %+v", kept, waiting, notes)
	}
	noSending(t, d)
	if typed := offBy(f); len(typed) != 0 {
		t.Errorf("typed %q", typed)
	}
}

// RT126IMG3A N2: mail being typed into a hire claims its desk while it types: a send with images to that desk is
// refused as for another send (its images given back), whether the hire is the desk's own or works where it does; a
// hire elsewhere claims nothing here. Once mail is done, the send goes.
func TestMailBeingTypedKeepsASendWithImagesOut(t *testing.T) {
	d, f := stageDeck(t)
	draftIn(t, f)
	id := stagedIDOf(t, stageThrough(t, d, "", testPNG(t)))
	for _, c := range []struct {
		hire         Hire
		claim, place bool
	}{
		{Hire{ID: "h2", Name: "bob", Folder: keptPath("/work/api")}, true, true},
		{Hire{ID: "h9", Name: "ada", Folder: keptPath("/work/elsewhere")}, true, false},
		{Hire{ID: "h3", Name: "cy", Folder: keptPath("/work/web")}, false, false},
	} {
		typed := false
		typeIn := d.mailTypeIn(func(h Hire, text string, commit func() bool) mailResult {
			typed = true
			// The desk's own hire's id, as an engine hire's send names it.
			mark, ok := d.markSending("launcher:L1", photoSending{session: "s1", hire: "h9"})
			if ok {
				d.clearSending("launcher:L1", mark)
			}
			if ok == c.claim {
				t.Errorf("%s: mail typing, a send's mark taken %v", h.Name, ok)
			}
			// The window's send to s1, a session with no hire of its own: refused where its hire works.
			if c.place {
				if status, says := sayThrough(t, d, withPhotos("look", id)); status != http.StatusConflict || says != photoMailTyping {
					t.Errorf("%s: a send with images while mail types: %d %q", h.Name, status, says)
				}
				stillStaged(t, d, id)
			}
			return mailResult{Outcome: mailSent, Typed: true}
		})
		if got := typeIn(c.hire, "hi", func() bool { return true }); !typed || got.Outcome != mailSent {
			t.Errorf("%s: mail %+v, typed %v", c.hire.Name, got, typed)
		}
		noSending(t, d)
	}
	d.mu.Lock()
	claims := len(d.deskClaims)
	d.mu.Unlock()
	if claims != 0 {
		t.Errorf("%d claims left once mail is done", claims)
	}
	if status, says := sayThrough(t, d, withPhotos("look", id)); status != http.StatusConflict || says != photoBoxHeld {
		t.Errorf("mail done: %d %q", status, says)
	}
	stillStaged(t, d, id)
	if typed := offBy(f); len(typed) != 0 {
		t.Errorf("typed %q", typed)
	}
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
