//go:build !darwin

package desktop

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// Off a Mac, as this system ships (FXCIPORT): images are a Mac's alone in 1.26 (imagesHere), so with photos on and a
// desk whose launcher says it takes them, every photo is refused with the sandbox's words, nothing is kept or typed,
// Send refuses them too, and the card says why. The window's own photo is refused before its body is read. A phone's
// signed /photo through the router has its body read with its signature (readSigned, FXSIGNEDBODY), then staging
// refuses it; staging alone, asked straight, reads nothing (FXCIPORTR1). This row holds what Linux and Windows do with
// an image; the rows that play a Mac's drop are in photo_unix_test.go and beside it.
func TestOffAMacImagesAreRefusedUnreadAsThisSystemShips(t *testing.T) {
	if imagesHere {
		t.Fatal("this system takes images: they are a Mac's alone in 1.26")
	}
	onTheTailnet(t)
	turnOn(t, &photoOn)
	d, f := windowDeck(t)
	runSessionTakes(t, d, "L1")
	d.mu.Lock()
	d.config.PhoneMicEnabled = true
	window := d.access.WindowKey
	d.mu.Unlock()
	big := append(testPNG(t), make([]byte, 2<<20)...)
	r := httptest.NewRequest(http.MethodPost, "/talk/photo?session=s1", nil)
	r.Host, r.RemoteAddr = "localhost:7710", thisComputer
	r.Header.Set(hookKeyHeader, window)
	r.Header.Set("Content-Type", "image/png")
	if w, read := askCounting(d, r, bytes.NewReader(big), int64(len(big))); w.Code != http.StatusConflict ||
		strings.TrimSpace(w.Body.String()) != photoOffAMac || read != 0 {
		t.Errorf("the window's own photo: %d %q, %d bytes read; want 409 %q, nothing read", w.Code, w.Body, read, photoOffAMac)
	}
	// A paired phone's signed /photo over Tailscale, through the router: its body read with its signature, then
	// refused by staging, nothing staged.
	key := pair(t, d)
	picture := string(testPNG(t))
	phone := tailnetRequest("/photo", "").Request
	phone.URL, _ = phone.URL.Parse(signedTarget("POST", "/photo?session=s1&t="+key, picture, time.Now()))
	phone.RequestURI = phone.URL.RequestURI()
	phone.Header.Set("Content-Type", "image/png")
	if w, _ := askCounting(d, phone, strings.NewReader(picture), int64(len(picture))); w.Code != http.StatusConflict ||
		strings.TrimSpace(w.Body.String()) != photoOffAMac {
		t.Errorf("a phone's signed photo: %d %q; want 409 %q", w.Code, w.Body, photoOffAMac)
	}
	// Staging alone, asked straight as a phone: refused before it reads a byte.
	read := false
	body := readerFunc(func(p []byte) (int, error) { read = true; return 0, io.EOF })
	if status, why := stageTestPhoto(d, textFromPhone, "/photo?session=s1", "image/png", body); status != http.StatusConflict || why != photoOffAMac {
		t.Errorf("a phone's, at staging: %d %q", status, why)
	}
	if photo, _ := talkCardOf(t, d, "s1")["photo"].(map[string]any); photo["ok"] != false || photo["why"] != photoOffAMac {
		t.Errorf("the card: %v", photo)
	}
	if _, _, why := d.putStaged(officeWindowID, "s1", Claude, nil); why != photoOffAMac {
		t.Errorf("Send: %q", why)
	}
	if read || len(photosOf(t, d, "s1")) != 0 || len(offBy(f)) != 0 {
		t.Error("read, kept or typed")
	}
}
