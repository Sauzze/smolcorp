package desktop

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// A signed body is read before its signature is checked, so before anyone knows whose it is (FXSIGNEDBODY): it is
// sized by its row's class before it's read, a time outside the clock's window reads nothing, at most
// mostBigSignedBodies big ones are read at once from off this computer, and a signed request to a route only the
// office's window may use is refused unread.

// limitsOf is requestLimits for a request with nothing known of where it came from.
func limitsOf(method, path string) (int64, time.Duration) {
	return requestLimits(&request{Request: httptest.NewRequest(method, path, nil)})
}

// windowRequest is a POST as the office's own window sends it: from this computer, to localhost, unsigned.
func windowRequest(target string) *request {
	r := httptest.NewRequest(http.MethodPost, target, nil)
	r.Host, r.RemoteAddr = "localhost:7710", thisComputer
	return &request{Request: r, isLocal: true}
}

// tailnetRequest is a POST from another device of the tailnet to this computer's Tailscale address, 100.64.1.2
// (tailscaleAddresses set so by the test), over WireGuard.
func tailnetRequest(path, query string) *request {
	target := path
	if query != "" {
		target += "?" + query
	}
	r := httptest.NewRequest(http.MethodPost, target, nil)
	r.Host, r.RemoteAddr = "100.64.1.2:7710", "100.101.102.103:50000"
	r = r.WithContext(context.WithValue(r.Context(), http.LocalAddrContextKey, addrOf("100.64.1.2:7710")))
	return &request{Request: r}
}

// onTheTailnet makes 100.64.1.2 this computer's Tailscale address for one test.
func onTheTailnet(t *testing.T) {
	t.Helper()
	saved := tailscaleAddresses
	tailscaleAddresses = func() []string { return []string{"100.64.1.2"} }
	t.Cleanup(func() { tailscaleAddresses = saved })
}

// countedBody is a body that counts what is read of it, and can stop until let go.
type countedBody struct {
	r    io.Reader
	read *atomic.Int64
}

func (b countedBody) Read(p []byte) (int, error) {
	n, err := b.r.Read(p)
	b.read.Add(int64(n))
	return n, err
}

// askCounting sends r through the router with body as its body, its length said (or -1: chunked), and says the
// answer and how much of the body was read.
func askCounting(d *Deck, r *http.Request, body io.Reader, length int64) (*httptest.ResponseRecorder, int64) {
	var read atomic.Int64
	r.Body, r.ContentLength = io.NopCloser(countedBody{r: body, read: &read}), length
	w := httptest.NewRecorder()
	(&router{deck: d}).ServeHTTP(w, r)
	return w, read.Load()
}

// A row's own size is given only where its class is met before the body: the window's from this computer and
// unsigned, a phone's over Tailscale over Tailscale. A feature that's off, the Wi-Fi, a signature to the window's
// route, or a proxy on this computer gets the server's 1 MB and its time.
func TestABodyIsSizedByItsRowsClassBeforeItIsRead(t *testing.T) {
	turnOff(t, &photoOn) // each case sets its own; the shipped value comes back when the row ends
	onTheTailnet(t)
	signedLoopback := windowRequest("/talk/photo?session=s1&ts=1&n=aaaaaaaaaaaaaaaa&sig=ab")
	proxied := windowRequest("/talk/photo?session=s1")
	proxied.isLocal = false
	wifi := func(path string) *request {
		r := httptest.NewRequest(http.MethodPost, path+"?session=s1&ts=1&n=aaaaaaaaaaaaaaaa&sig=ab", nil)
		r.Host, r.RemoteAddr = deckOnWiFi, aPhone
		return &request{Request: r}
	}
	cases := []struct {
		name string
		r    *request
		on   bool
		most int64
	}{
		{"/photo over Tailscale, photos off", tailnetRequest("/photo", "session=s1"), false, maxRequestSize},
		{"/talk/photo from the window, photos off", windowRequest("/talk/photo?session=s1"), false, maxRequestSize},
		{"/photo over Tailscale", tailnetRequest("/photo", "session=s1"), true, photoBodyMost},
		{"/photo from the Wi-Fi, signed", wifi("/photo"), true, maxRequestSize},
		{"/photo from this computer", windowRequest("/photo?session=s1"), true, maxRequestSize},
		{"/talk/photo from the window", windowRequest("/talk/photo?session=s1"), true, photoBodyMost},
		{"/talk/photo from this computer, signed", signedLoopback, true, maxRequestSize},
		{"/talk/photo through a proxy here", proxied, true, maxRequestSize},
		{"/talk/photo from the Wi-Fi, signed", wifi("/talk/photo"), true, maxRequestSize},
		{"/talk/photo over Tailscale", tailnetRequest("/talk/photo", "session=s1"), true, maxRequestSize},
	}
	for _, c := range cases {
		photoOn = c.on
		most, wait := requestLimits(c.r)
		photoOn = false
		if want := map[bool]time.Duration{true: photoArrival, false: requestTimeout}[c.most == photoBodyMost]; most != c.most || wait != want {
			t.Errorf("%s: %d bytes in %s, want %d in %s", c.name, most, wait, c.most, want)
		}
	}
}

// A row bigger than the server's, of a class not known before its body, stops the program at its start.
func TestABigRowOfAClassNotKnownBeforeItsBodyIsNotTaken(t *testing.T) {
	for _, class := range []access{accessPhone, accessOwnerTap} {
		func() {
			defer func() {
				delete(phoneRouteTable, "POST /test-big")
				if recover() == nil {
					t.Errorf("class %d: a row of %d bytes was taken", class, photoBodyMost)
				}
			}()
			registerPhoneRoute(phoneRoute{method: http.MethodPost, path: "/test-big", access: class, refusal: says("no"),
				maxBody: photoBodyMost, serve: func(*Deck, http.ResponseWriter, *request, string) {}})
		}()
	}
}

// A signed POST to /photo from the Wi-Fi reads at most the server's 1 MB, photos on or off; a time outside the
// clock's window, or from before this start, reads nothing and says "clock".
func TestASignedBodyFromTheWiFiIsReadOnlyAsFarAsItsClassLets(t *testing.T) {
	turnOff(t, &photoOn) // each case sets its own; the shipped value comes back when the row ends
	d := newTestDeck(t)
	key := pair(t, d)
	big := strings.Repeat("x", 3<<20)
	for _, on := range []bool{false, true} {
		photoOn = on
		target := signedTarget("POST", "/photo?session=s1&t="+key, big, time.Now())
		r := httptest.NewRequest(http.MethodPost, target, nil)
		r.Host, r.RemoteAddr = deckOnWiFi, aPhone
		_, read := askCounting(d, r, strings.NewReader(big), int64(len(big)))
		photoOn = false
		if read > maxRequestSize+1 {
			t.Errorf("photos on %v: %d bytes read of a signed body from the Wi-Fi", on, read)
		}
	}
	for name, at := range map[string]time.Time{"two minutes ago": time.Now().Add(-2 * time.Minute),
		"two minutes ahead": time.Now().Add(2 * time.Minute)} {
		target := signedTarget("POST", "/dictate?session=s1&t="+key, `{"text":"hello"}`, at)
		r := httptest.NewRequest(http.MethodPost, target, nil)
		r.Host, r.RemoteAddr = deckOnWiFi, aPhone
		w, read := askCounting(d, r, strings.NewReader(`{"text":"hello"}`), 16)
		if why, _ := signedRefusalOf(t, w.Body); w.Code != http.StatusUnauthorized || why != signedClock || read != 0 {
			t.Errorf("signed %s: %d %q, %d bytes read; want 401 %q, nothing read", name, w.Code, why, read, signedClock)
		}
	}
	d.mu.Lock()
	d.access.started = time.Now()
	d.mu.Unlock()
	target := signedTarget("POST", "/dictate?session=s1&t="+key, `{"text":"hello"}`, time.Now().Add(-10*time.Second))
	r := httptest.NewRequest(http.MethodPost, target, nil)
	r.Host, r.RemoteAddr = deckOnWiFi, aPhone
	if w, read := askCounting(d, r, strings.NewReader(`{"text":"hello"}`), 16); w.Code != http.StatusUnauthorized || read != 0 {
		t.Errorf("signed before this start: %d, %d bytes read; want 401, nothing read", w.Code, read)
	}
}

// A stale claim of the QR code's key reads nothing, says "clock", and is no wrong try.
func TestAStaleClaimReadsNothingAndIsNoWrongTry(t *testing.T) {
	d := newTestDeck(t)
	serve(t, d, call{method: "POST", target: "/setup/pair", host: "localhost:7710", from: thisComputer, headers: map[string]string{setupHeader: "1"}})
	d.mu.Lock()
	code := d.access.PairingKey()
	d.mu.Unlock()
	if code == "" {
		t.Fatal("no QR code to claim")
	}
	query := "p=" + strings.Repeat("a", 43) + "&ts=" + strconv.FormatInt(time.Now().Add(-2*time.Minute).UnixMilli(), 10) + "&n=" + randomKey()[:22]
	for range maxAttemptsPerAddress + 1 {
		r := httptest.NewRequest(http.MethodPost, signWith("not-the-codes-key", "POST", "/pair", query, ""), nil)
		r.Host, r.RemoteAddr = deckOnWiFi, aPhone
		w, read := askCounting(d, r, strings.NewReader("hello"), 5)
		if why, _ := signedRefusalOf(t, w.Body); why != signedClock || read != 0 {
			t.Fatalf("a stale claim: %d %q, %d bytes read", w.Code, why, read)
		}
	}
	d.mu.Lock()
	misses := d.access.misses[aPhone]
	d.mu.Unlock()
	if misses != 0 {
		t.Errorf("stale claims counted as %d wrong tries", misses)
	}
}

// The office's window never signs: a signed request to any of its routes, from the Wi-Fi or this computer, rightly
// signed by a paired phone or not, is refused before its body is read, with the row's own refusal (or, for a feature
// that's off, as off). Unsigned, the window's own POST /talk/photo to a desk that takes images is still read up to
// its row's 8 MB.
func TestASignedRequestToAWindowRouteIsRefusedUnread(t *testing.T) {
	turnOff(t, &photoOn) // each case sets its own; the shipped value comes back when the row ends
	d, _ := windowDeck(t)
	key := pair(t, d)
	d.mu.Lock()
	window := d.access.WindowKey
	d.mu.Unlock()
	body := strings.Repeat("x", 2<<20)
	rows := 0
	for _, on := range []bool{false, true} {
		for _, row := range phoneRouteTable {
			if row.access != accessWindow {
				continue
			}
			rows++
			photoOn = on
			want, words := http.StatusForbidden, row.refusal(d)
			if dormantRoute(row.path) {
				want, words = http.StatusNotFound, notInThisVersion
			}
			for _, from := range []string{aPhone, thisComputer} {
				r := httptest.NewRequest(row.method, signedTarget(row.method, row.path+"?session=s1&t="+key, body, time.Now()), nil)
				r.Host, r.RemoteAddr = deckOnWiFi, from
				if from == thisComputer {
					r.Host = "localhost:7710"
				}
				w, read := askCounting(d, r, strings.NewReader(body), int64(len(body)))
				if w.Code != want || strings.TrimSpace(w.Body.String()) != words || read != 0 {
					t.Errorf("signed %s %s from %s, photos on %v: %d %q, %d bytes read; want %d %q, nothing read",
						row.method, row.path, from, on, w.Code, w.Body, read, want, words)
				}
			}
			photoOn = false
		}
	}
	if rows < 2 {
		t.Fatalf("only %d window rows", rows)
	}
	// To a desk that takes images, as the desk is asked before the body (stage, photo.go).
	imagesOn(t)
	runSessionTakes(t, d, "L1")
	big := append(testPNG(t), make([]byte, 2<<20)...)
	r := httptest.NewRequest(http.MethodPost, "/talk/photo?session=s1", nil)
	r.Host, r.RemoteAddr = "localhost:7710", thisComputer
	r.Header.Set(hookKeyHeader, window)
	r.Header.Set("Content-Type", "image/png")
	if _, read := askCounting(d, r, strings.NewReader(string(big)), int64(len(big))); read != int64(len(big)) {
		t.Errorf("the window's own photo: %d of %d bytes read", read, len(big))
	}
}

// bigSignedBody counts a body over 1 MB, or of a length not said, where more than 1 MB may come, from anyone but
// this computer itself (isLocal): `tailscale serve`'s hand-on of another device's counts, on Windows from the
// loopback through the serve port, and on a Mac or Linux through serve.sock, with no address (RT126SIGNEDBODY N1).
func TestWhichSignedBodiesAreBig(t *testing.T) {
	saved := servedUnrecorded
	t.Cleanup(func() { servedUnrecorded = saved })
	for _, c := range []struct {
		name          string
		length        int64
		most          int64
		local, served bool
		big           bool
	}{
		{"2 MB over Tailscale", 2 << 20, photoBodyMost, false, false, true},
		{"chunked over Tailscale", -1, photoBodyMost, false, false, true},
		{"1 MB over Tailscale", maxRequestSize, photoBodyMost, false, false, false},
		{"chunked where 1 MB is the most", -1, maxRequestSize, false, false, false},
		{"2 MB said where 1 MB is the most", 2 << 20, maxRequestSize, false, false, false},
		{"2 MB handed on by tailscale serve", 2 << 20, photoBodyMost, false, true, true},
		{"chunked handed on by tailscale serve", -1, photoBodyMost, false, true, true},
		{"2 MB handed on by tailscale serve, taken for this computer's", 2 << 20, photoBodyMost, true, true, true},
		{"2 MB from this computer", 2 << 20, photoBodyMost, true, false, false},
		{"chunked from this computer", -1, photoBodyMost, true, false, false},
	} {
		servedUnrecorded = func(*http.Request) bool { return c.served }
		r := &request{Request: httptest.NewRequest(http.MethodPost, "/photo", nil), isLocal: c.local, bodyMost: c.most}
		r.ContentLength = c.length
		if got := bigSignedBody(r); got != c.big {
			t.Errorf("%s: big %v, want %v", c.name, got, c.big)
		}
	}
}

// Two big signed bodies on their way from off this computer hold both slots (§5.6: 2, not mostBigSignedBodies, so
// the row pins it): a third, its length said or chunked, is told "busy" (503) unread, and so is one `tailscale serve`
// hands on, on Windows from the loopback (the serve port) or on a Mac through serve.sock with no address
// (RT126SIGNEDBODY N1), while a small one still goes. Once one ends, the next big one goes.
func TestAThirdBigSignedBodyAtOnceIsBusy(t *testing.T) {
	const slots = 2
	onTheTailnet(t)
	turnOn(t, &photoOn)
	d := newTestDeck(t)
	key := pair(t, d)
	const length = 2 << 20
	viaTailnet := func(body string) *http.Request {
		r := tailnetRequest("/photo", "").Request
		r.URL, _ = r.URL.Parse(signedTarget("POST", "/photo?session=s1&t="+key, body, time.Now()))
		r.RequestURI = r.URL.RequestURI()
		return r
	}
	var held sync.WaitGroup
	var writers []*io.PipeWriter
	for range slots {
		reader, writer := io.Pipe()
		writers = append(writers, writer)
		held.Add(1)
		go func() {
			defer held.Done()
			askCounting(d, viaTailnet(""), reader, length)
		}()
	}
	deadline := time.Now().Add(5 * time.Second)
	for len(bigSignedBodies) < slots && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if len(bigSignedBodies) != slots {
		t.Fatalf("%d of %d slots taken", len(bigSignedBodies), slots)
	}
	busy := func(name string, r *http.Request, size int64) {
		t.Helper()
		w, read := askCounting(d, r, strings.NewReader(strings.Repeat("x", length)), size)
		if why, _ := signedRefusalOf(t, w.Body); w.Code != http.StatusServiceUnavailable || why != signedBusy || read != 0 {
			t.Errorf("%s: %d %q, %d bytes read; want 503 %q, nothing read", name, w.Code, why, read, signedBusy)
		}
	}
	for name, size := range map[string]int64{"said": length, "chunked": -1} {
		busy("a third big body, its length "+name, viaTailnet(""), size)
	}
	if _, read := askCounting(d, viaTailnet("small"), strings.NewReader("small"), 5); read != 5 {
		t.Errorf("a small body while both slots are held: %d bytes read", read)
	}
	savedMac, savedLinux, savedWindows, savedServed := macTailscale, linuxTailscale, windowsTailscale, servedUnrecorded
	putBack := func() {
		macTailscale, linuxTailscale, windowsTailscale, servedUnrecorded = savedMac, savedLinux, savedWindows, savedServed
	}
	t.Cleanup(putBack)
	for _, served := range []routeCaller{
		{name: "handed on by tailscale serve on Windows, from the loopback", host: "my-mac.tail1234.ts.net", from: thisComputer, tailscale: true},
		{name: "handed on by tailscale serve on a Mac, through serve.sock", host: "my-mac.tail1234.ts.net", mac: true, tailscale: true},
		{name: "handed on by tailscale serve on Linux, through serve.sock", host: "my-mac.tail1234.ts.net", linux: true, tailscale: true},
	} {
		askFromSystemOf(served)
		r := httptest.NewRequest(http.MethodPost, signedTarget("POST", "/photo?session=s1&t="+key, "", time.Now()), nil)
		r.Host, r.RemoteAddr = served.host, served.from
		r.Header.Set("X-Forwarded-For", "100.101.102.103")
		if !fromTailnet(r) {
			t.Fatalf("%s: not taken for Tailscale", served.name)
		}
		busy("a big body "+served.name, r, length)
		putBack()
	}
	for _, writer := range writers {
		writer.CloseWithError(io.ErrUnexpectedEOF)
	}
	held.Wait()
	if _, read := askCounting(d, viaTailnet(""), strings.NewReader(strings.Repeat("x", length)), length); read != length {
		t.Errorf("a big body once the slots are free: %d of %d bytes read", read, length)
	}
}

// firstRead is a body that says when it is first read from.
type firstRead struct {
	io.Reader
	once    *sync.Once
	reading chan struct{}
}

func (b firstRead) Read(p []byte) (int, error) {
	b.once.Do(func() { close(b.reading) })
	return b.Reader.Read(p)
}

// A nonce works once, however slowly its body comes: a request sent again as it was, its body held back until its
// time has run out and the nonce memory has let the first send go, is checked as its nonce is looked up, once its
// body has come, never only as it arrived: it says "clock" (RT126SIGNEDBODY B1).
func TestASlowSignedReplayIsRefusedOnceItsNonceIsForgotten(t *testing.T) {
	d := newTestDeck(t)
	key := pair(t, d)
	d.mu.Lock()
	d.access.started = time.Now().Add(-time.Hour)
	d.mu.Unlock()
	at := time.Now().Add(-signedWindow + 2*time.Second)
	target := signedTarget("POST", "/focus?session=nobody&t="+key, "hello", at)
	send := func(target string, body io.Reader) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPost, target, nil)
		r.Host, r.RemoteAddr = deckOnWiFi, aPhone
		w, _ := askCounting(d, r, body, 5)
		return w
	}
	if w := send(target, strings.NewReader("hello")); w.Code != http.StatusNotFound {
		t.Fatalf("the first send: %d %s, want it to reach the deck (404 for no session)", w.Code, w.Body)
	}
	reader, writer := io.Pipe()
	reading := make(chan struct{})
	answered := make(chan *httptest.ResponseRecorder, 1)
	go func() { answered <- send(target, firstRead{Reader: reader, once: &sync.Once{}, reading: reading}) }()
	select {
	case <-reading:
	case <-time.After(5 * time.Second):
		t.Fatal("the replay's body was never read")
	}
	if !time.Now().Before(at.Add(signedWindow)) {
		t.Fatal("the replay's time ran out before its body was read: too slow to tell")
	}
	for time.Now().Before(at.Add(signedWindow + 50*time.Millisecond)) {
		time.Sleep(10 * time.Millisecond)
	}
	// The nonce memory full, as ordinary use fills it, of nonces whose time has run out: the next good request prunes.
	d.mu.Lock()
	for i := 0; len(d.access.nonces) < mostNonces; i++ {
		d.access.nonces["stand-in-"+strconv.Itoa(i)] = time.Now().Add(-time.Second)
	}
	d.mu.Unlock()
	if w := send(signedTarget("POST", "/focus?session=nobody&t="+key, "hello", time.Now()), strings.NewReader("hello")); w.Code != http.StatusNotFound {
		t.Fatalf("a good request: %d %s, want 404", w.Code, w.Body)
	}
	first, _ := url.Parse(target)
	d.mu.Lock()
	_, kept := d.access.nonces[first.Query().Get("n")]
	left := len(d.access.nonces)
	d.mu.Unlock()
	if kept || left >= mostNonces {
		t.Fatalf("after the prune: the first send's nonce kept %v, %d nonces left; want it forgotten", kept, left)
	}
	_, _ = writer.Write([]byte("hello"))
	_ = writer.Close()
	select {
	case w := <-answered:
		if why, _ := signedRefusalOf(t, w.Body); w.Code != http.StatusUnauthorized || why != signedClock {
			t.Errorf("the slow replay: %d %q, want 401 %q", w.Code, why, signedClock)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the slow replay was never answered")
	}
}
