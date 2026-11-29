package desktop

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"testing"
)

// Photos from a paired phone (1.26.2): the confirm box's 📷, its chips and the photos sent with its words, run from
// deck.html's own code in node, with the office's talk/photo.js drawing each image again on the canvas stand-in IMG4's
// rows use, and stand-in answers for POST /photo and /dictate; and a photo's bytes signed by the page and sign.js as
// the computer reads them. Skipped without node.

// cutOf is page from the line that starts with from up to, not including, the line that starts with to.
func cutOf(t *testing.T, page, from, to string) string {
	t.Helper()
	start := strings.Index(page, from)
	end := strings.Index(page[start+1:], to)
	if start < 0 || end < 0 {
		t.Fatalf("deck.html no longer has %q … %q as this test expects: update it", from, to)
	}
	return page[start : start+1+end]
}

// phoneBoxOf is deck.html's dictation, its confirm box and the box's photos, as one piece of the page's script.
func phoneBoxOf(t *testing.T) string {
	t.Helper()
	return cutOf(t, readWeb(t, "deck.html"), "  async function dictate(session, text, send) {", "  /** What the agent's tab shows now")
}

// The phone's page around its box, after talkPhotoDraw: the box's elements, four desks (photos ok with a note; a why;
// none said; off), stand-ins for post (/dictate's answers from `said`, else 204) and postBytes (/photo's from `kept`,
// else a new id), the page at a Tailscale address, and the office's TALK_PHOTO as AgentOffice.photo. `box` is the page's
// own code, from deck.html.
const phoneBoxLive = `
const els = {};
for (const id of ['confirm', 'confirm-name', 'confirm-text', 'confirm-why', 'confirm-photos', 'confirm-photo-line', 'confirm-photo-file',
  'confirm-send', 'confirm-photo', 'confirm-type', 'confirm-cancel']) {
  els[id] = doc.createElement(id === 'confirm-text' ? 'textarea' : 'div');
  els[id].id = id;
  body.append(els[id]);
}
els['confirm-text'].blur = () => {};
const picker = els['confirm-photo-file'];
picker.opened = 0;
picker.click = () => { picker.opened++; };
const $ = (id) => els[id];
const NOTE = 'Images go with your message. Smolcorp deletes its own copy once the desk has the image.';
const sessions = [
  { id: 's1', name: 'web', project: 'web', state: 'idle', photo: { ok: true, why: '', note: NOTE } },
  { id: 's2', name: 'api', project: 'api', state: 'idle', photo: { ok: false, why: 'Images go only to Claude Code desks for now.' } },
  { id: 's3', name: 'cli', project: 'cli', state: 'idle' },
  { id: 's4', name: 'ops', project: 'ops', state: 'idle', photo: { ok: false, why: '' } },
];
const answer = (status, said) => ({ ok: status >= 200 && status < 300, status, json: async () => said, text: async () => (typeof said === 'string' ? said : JSON.stringify(said)) });
const hex = (n) => n.toString(16).padStart(32, '0');
const posted = [], sent = [], flashed = [], said = [], kept = [];
let ids = 0;
const post = async (path, params, signal, json) => {
  posted.push(json === undefined ? [path, params] : [path, params, json]);
  return path === '/dictate' && said.length ? said.shift() : answer(204, '');
};
const postBytes = async (path, params, blob, type, signal) => {
  sent.push([path, params, blob.width, blob.height, type, signal]);
  return kept.length ? kept.shift() : answer(200, { photo: hex(++ids), width: blob.width, height: blob.height });
};
const location = { protocol: 'https:', hostname: 'mac.tail1234.ts.net' };
const window = Object.assign(win, { AgentOffice: { photo: P } });
const flash = (text) => flashed.push(text);
const box = process.argv[1];
const phone = new Function('$', 'sessions', 'post', 'postBytes', 'timeLimit', 'INPUT_WAIT', 'NO_ANSWER', 'flash', 'tick', 'unpaired', 'peek',
  'PEEK_AFTER', 'phoneMic', 'location', 'window', 'URL', 'document',
  box + '; return { confirmDictation, confirmable, dictate, overTailnet, photosWaiting, forgetEndedPhotos, confirming: () => confirming };')(
  $, sessions, post, postBytes, (ms) => 'gives up after ' + ms, 20000, 'NO ANSWER', flash, () => {}, () => flashed.push('unpaired'), () => {}, 1,
  { on: true, autoSend: false }, location, window, win.URL, doc);
const open = (id, text = '') => { phone.confirmDictation(id, text); };
const chips = () => els['confirm-photos'].children.map((c) => c.className.replace('confirm-chip ', ''));
const line = () => (els['confirm-photo-line'].hidden ? '' : els['confirm-photo-line'].textContent);
const pick = async (...files) => { picker.files = files; picker.dispatch('change'); for (let i = 0; i < 6; i++) await settle(); };
const tap = async (id) => { els[id].dispatch('click'); await settle(); await settle(); };
const out = (n) => els['confirm-photos'].children[n].children.find((c) => c.tagName === 'BUTTON');
const dictated = () => posted.filter((p) => p[0] === '/dictate').map((p) => p[2]);
const dropped = () => posted.filter((p) => p[0] === '/photo').map((p) => p[1]);
`

// The box's 📷 on a desk that takes photos: each picked photo drawn again and kept (signed bytes, through postBytes),
// a chip with its thumbnail and ✕, the desk's note; Send ⏎ sends their ids with the words, or alone, and the chips go
// only on a 2xx: a refusal (409, 504) opens the box again on them with the computer's words. Type only is greyed while
// there are chips. Send waits for every chip; a refused chip stops it; ✕ drops; at most 4; a busy computer is asked
// again; Cancel drops them all.
func TestThePhoneSendsPhotosWithItsWords(t *testing.T) {
	runNode(t, talkPhotoSources(t)+talkSame+talkDOM+talkPhotoDraw+phoneBoxLive+`
(async () => {
  open('s1', 'look at this');
  same([els['confirm-photo'].hidden, els['confirm-photo'].getAttribute('aria-disabled'), els['confirm-type'].disabled, chips(), line()],
    [false, 'false', false, [], ''], 'a desk that takes photos: 📷, Type only');
  await tap('confirm-photo');
  same(picker.opened, 1, '📷 opens the picker');
  await pick(image('photo.jpg', 'image/jpeg', 4032, 3024));
  same(sent, [['/photo', { session: 's1' }, 2000, 1500, 'image/jpeg', 'gives up after 45000']], 'drawn again, then kept by the computer');
  const thumb = els['confirm-photos'].children[0].children.find((c) => c.tagName === 'IMG');
  same([chips(), thumb.alt, thumb.src, out(0).getAttribute('aria-label'), line(), els['confirm-type'].disabled],
    [['staged'], 'Image 1', 'blob:2', 'Take out image 1', NOTE, true], 'a chip, its thumbnail, ✕, the note; Type only greyed');

  // Send ⏎ with the words: refused, the box opens again with the words, the chip and the computer's words
  const gone = 'An image in this message isn\'t waiting to be sent any more: take it out, then drop it in again.';
  said.push(answer(409, gone));
  await tap('confirm-send');
  same(dictated(), [{ text: 'look at this', send: true, photos: [hex(1)] }], 'the words and the photo');
  same([phone.confirming(), els['confirm-text'].value, chips(), line(), els['confirm-photo-line'].className, flashed.at(-1)],
    ['s1', 'look at this', ['staged'], gone, 'confirm-photo-line refused', gone], 'refused: kept, with the computer\'s words');
  // Again, answered: the chip goes, its address let go
  await tap('confirm-send');
  same([dictated().at(-1), phone.photosWaiting('s1'), revoked.includes('blob:2'), flashed.at(-1)],
    [{ text: 'look at this', send: true, photos: [hex(1)] }, 0, true, 'sent: look at this + 1 image'], 'sent: the chip goes');

  // A photo alone; a 504 opens the box again on its chip too
  open('s1');
  await pick(image('shot.png', 'image/png', 1440, 900));
  said.push(answer(504, 'The desk took too long to open the image. Nothing was sent.'));
  await tap('confirm-send');
  same([dictated().at(-1), els['confirm'].hidden, chips(), line()],
    [{ text: '', send: true, photos: [hex(2)] }, false, ['staged'], 'The desk took too long to open the image. Nothing was sent.'], 'a photo alone; late: kept');
  // Type only, while there are chips: greyed, and nothing goes
  await tap('confirm-type');
  same([els['confirm-type'].disabled, dictated().length], [true, 3], 'Type only greyed with photos');
  // ✕ while its message goes: greyed, nothing dropped
  let answerIt;
  said.push(new Promise((r) => { answerIt = r; }));
  open('s1');
  await tap('confirm-send');
  open('s1');
  same([out(0).disabled, (out(0).dispatch('click'), chips())], [true, ['staged']], '✕ while it\'s sent: kept');
  answerIt(answer(409, 'Its input box has something in it.'));
  await settle(); await settle();
  // ✕: the computer deletes it, and Type only is back
  out(0).dispatch('click');
  same([dropped(), chips(), els['confirm-type'].disabled, line()], [[{ session: 's1', drop: hex(2) }], [], false, ''], '✕: dropped');

  // Send ⏎ while a photo is still being added: nothing goes, the box says why
  let keepIt;
  kept.push(new Promise((r) => { keepIt = r; }));
  await pick(image('slow.jpg', 'image/jpeg', 800, 600));
  same(chips(), ['staging'], 'on its way');
  await tap('confirm-send');
  same([dictated().length, line(), els['confirm'].hidden], [4, P.WORDS.wait, false], 'Send waits for the chip');
  // ✕ while on its way: dropped as soon as its id comes
  out(0).dispatch('click');
  keepIt(answer(200, { photo: hex(90), width: 800, height: 600 }));
  for (let i = 0; i < 4; i++) await settle();
  same([dropped().at(-1), chips()], [{ session: 's1', drop: hex(90) }, []], 'taken out on its way: dropped as it arrived');

  // Refused by the computer: red with its words; Send says to take it out; ✕ drops nothing kept
  kept.push(answer(403, 'Photos are sent only over Tailscale.'));
  await pick(image('far.jpg', 'image/jpeg', 800, 600));
  same([chips(), line()], [['refused'], 'Photos are sent only over Tailscale.'], 'the computer\'s refusal, on its chip');
  await tap('confirm-send');
  same([dictated().length, line()], [4, P.WORDS.red], 'Send refused while a chip is red');
  const before = dropped().length;
  out(0).dispatch('click');
  same([dropped().length, chips()], [before, []], '✕ on a refused chip: nothing to drop');

  // Busy with another image: asked again after a second
  const from = waits.length;
  kept.push(answer(429, 'Busy with another image: try again in a moment.'));
  await pick(image('busy.jpg', 'image/jpeg', 800, 600));
  same([chips(), busyWaits(from)], [['staging'], [1000]], 'busy: waits');
  await tick();
  for (let i = 0; i < 4; i++) await settle();
  same([chips(), sent.length], [['staged'], 6], 'again after a second, kept');

  // At most 4 with one message; an SVG and a file that isn't an image refused here
  await pick(...['a', 'b', 'c', 'd'].map((n) => image(n + '.jpg', 'image/jpeg', 100, 100)));
  same([chips(), line()], [['staged', 'staged', 'staged', 'staged'], P.WORDS.most], 'at most 4');
  for (let n = 3; n >= 0; n--) out(n).dispatch('click');
  await pick(image('logo.svg', 'image/svg+xml', 10, 10));
  same([chips(), line(), sent.length], [['refused'], P.WORDS.svg, 9], 'an SVG refused, nothing sent');
  out(0).dispatch('click');
  await pick({ name: 'notes.pdf', type: 'application/pdf' });
  same([chips(), line()], [[], P.WORDS.notImage], 'a PDF: only images');

  // Cancel: the box closes, and the computer deletes what it kept
  await pick(image('e.jpg', 'image/jpeg', 100, 100), image('f.jpg', 'image/jpeg', 100, 100));
  const kept2 = [hex(ids - 1), hex(ids)];
  await tap('confirm-cancel');
  same([els['confirm'].hidden, dropped().slice(-2).map((d) => d.drop), phone.photosWaiting('s1'), flashed.at(-1)],
    [true, kept2, 0, 'Cancelled: nothing typed'], 'Cancel drops them all');
  finished = true;
})().catch((e) => { console.error(e); process.exit(1); });
`, phoneBoxOf(t))
}

// Where 📷 shows and when it's greyed: nowhere on a desk whose `photo` says nothing (images off, or an older computer),
// whose words go as before, exactly; greyed with the desk's why, or over the Wi-Fi with how to reach it over Tailscale,
// or while it asks, a tap saying why and opening no picker. A dictation with autoSend opens the box where photos wait.
func TestThePhonesPhotoButtonIsGreyedOverTheWiFiAndWithTheDesksWhy(t *testing.T) {
	page := readWeb(t, "deck.html")
	if !strings.Contains(page, `<input type="file" id="confirm-photo-file" accept="image/*" multiple hidden>`) || regexp.MustCompile(`<input[^>]*capture`).MatchString(page) {
		t.Error("the picker isn't an image picker for several, with no capture")
	}
	if !strings.Contains(page, "if (phoneMic.autoSend && !photosWaiting(h.session)) return dictate(h.session, text);") {
		t.Error("a dictation with autoSend leaves the photos waiting in its box behind")
	}
	runNode(t, talkPhotoSources(t)+talkSame+talkDOM+talkPhotoDraw+phoneBoxLive+`
(async () => {
  // Over Tailscale only: its HTTPS, a ts.net name or a tailnet address; the Wi-Fi's addresses, and this computer, not
  const where = [['https:', '192.168.1.10'], ['http:', '100.64.1.2'], ['http:', '100.127.255.1'], ['http:', 'mac.tail1234.ts.net'],
    ['http:', '192.168.1.10'], ['http:', '100.63.1.2'], ['http:', '100.128.0.1'], ['http:', 'localhost'], ['http:', 'ts.net.example.com']];
  same(where.map(([protocol, hostname]) => (Object.assign(location, { protocol, hostname }), phone.overTailnet())),
    [true, true, true, true, false, false, false, false, false], 'over Tailscale');
  Object.assign(location, { protocol: 'https:', hostname: 'mac.tail1234.ts.net' });

  // A desk that says nothing of photos, or no with no why: no 📷, and its words go exactly as before
  for (const id of ['s3', 's4']) {
    open(id, 'hi');
    same([els['confirm-photo'].hidden, els['confirm-type'].disabled], [true, false], id + ': no 📷');
    await tap('confirm-send');
    open(id, 'hi');
    await tap('confirm-type');
  }
  same(dictated(), [{ text: 'hi', send: true }, { text: 'hi', send: false }, { text: 'hi', send: true }, { text: 'hi', send: false }], 'off: as before');

  // The desk's why: greyed; a tap says it, and opens nothing
  open('s2');
  same([els['confirm-photo'].hidden, els['confirm-photo'].getAttribute('aria-disabled'), line()], [false, 'true', ''], 'greyed with its why');
  await tap('confirm-photo');
  same([picker.opened, line(), sent.length], [0, 'Images go only to Claude Code desks for now.', 0], 'its why, on a tap');

  // Over the Wi-Fi: greyed, with how to send them
  Object.assign(location, { protocol: 'http:', hostname: '192.168.1.10' });
  open('s1');
  same([els['confirm-photo'].hidden, els['confirm-photo'].getAttribute('aria-disabled')], [false, 'true'], 'greyed over the Wi-Fi');
  await tap('confirm-photo');
  same([picker.opened, line()], [0, 'Photos go only over Tailscale: open the deck with its Tailscale link.'], 'the Wi-Fi\'s words');
  Object.assign(location, { protocol: 'https:', hostname: 'mac.tail1234.ts.net' });
  phone.confirmable();
  same([els['confirm-photo'].getAttribute('aria-disabled'), line()], ['false', ''], 'over Tailscale again: 📷, the words gone');

  // While it asks you something: greyed, Send and Type only too
  sessions[0].state = 'asking';
  open('s1');
  same([els['confirm-photo'].getAttribute('aria-disabled'), els['confirm-type'].disabled], ['true', true], 'asking: greyed');
  await tap('confirm-photo');
  same(picker.opened, 0, 'asking: no picker');
  sessions[0].state = 'idle';
  open('s1');
  same(els['confirm-photo'].getAttribute('aria-disabled'), 'false', 'answered: 📷 again');
  finished = true;
})().catch((e) => { console.error(e); process.exit(1); });
`, phoneBoxOf(t))
}

// A phone's photo, signed by the page itself (deck.html's address, signedFetch and postBytes, with sign.js) over its
// bytes, is taken by the computer as it reads them (readSigned): kept over Tailscale, its id answered. The same
// signature over other bytes, the bytes signed as text (as every body was before), and the Wi-Fi are refused, and
// nothing is typed.
func TestAPhonesPhotoIsSignedOverItsBytesAsTheComputerReadsThem(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed: sign.js can't be run")
	}
	saved := tailscaleAddresses
	tailscaleAddresses = func() []string { return []string{"100.64.1.2"} }
	t.Cleanup(func() { tailscaleAddresses = saved })
	d, f := stageDeck(t)
	d.mu.Lock()
	d.config.PhoneMicEnabled = true
	d.mu.Unlock()
	key := pair(t, d)
	picture := testPNG(t)

	page := readWeb(t, "deck.html")
	signing := cutOf(t, page, "  const phoneKey = new URLSearchParams", "  // On the setup page, the deck is a preview")
	posting := cutOf(t, page, "  async function postBytes(", "\n  /*\n   * The pull request badges")
	script := readWeb(t, "sign.js") + `
const location = { hash: '#k=' + encodeURIComponent(process.argv[2]), search: '' }, window = {}, preview = false, sent = [];
const fetch = async (target, init) => { sent.push([target, init.headers['Content-Type'], init.body instanceof Uint8Array]); return { status: 200 }; };
` + signing + posting + `
(async () => {
  const picture = Buffer.from(process.argv[3], 'base64');
  const blob = { arrayBuffer: async () => picture.buffer.slice(picture.byteOffset, picture.byteOffset + picture.length) };
  for (let i = 0; i < 3; i++) await postBytes('/photo', { session: 's1' }, blob, 'image/png');
  let text = '';
  for (const b of picture) text += String.fromCharCode(b);
  console.log(JSON.stringify({ sent, asText: signed('POST', '/photo', { session: 's1' }, text) }));
})().catch((e) => { console.error(e); process.exit(1); });
`
	file := t.TempDir() + "/phone.js"
	if err := os.WriteFile(file, []byte(script), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(node, file, key, base64.StdEncoding.EncodeToString(picture)).CombinedOutput()
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	var got struct {
		Sent   [][]any
		AsText string
	}
	if err := json.Unmarshal(out, &got); err != nil || len(got.Sent) != 3 {
		t.Fatalf("the page sent %s", out)
	}
	for _, s := range got.Sent {
		if s[1] != "image/png" || s[2] != true || strings.Contains(s[0].(string), key) {
			t.Fatalf("the page's request: %v", s)
		}
	}
	ask := func(target string, body []byte, host, from string) (int, string) {
		r := httptest.NewRequest(http.MethodPost, target, bytes.NewReader(body))
		r.Host, r.RemoteAddr = host, from
		r.Header.Set("Content-Type", "image/png")
		if host != deckOnWiFi {
			r = r.WithContext(context.WithValue(r.Context(), http.LocalAddrContextKey, &net.TCPAddr{IP: net.ParseIP("100.64.1.2"), Port: 7710}))
		}
		w := httptest.NewRecorder()
		(&router{deck: d}).ServeHTTP(w, r)
		return w.Code, strings.TrimSpace(w.Body.String())
	}
	overTailscale := func(target string, body []byte) (int, string) {
		return ask(target, body, "100.64.1.2:7710", "100.101.102.103:50000")
	}
	status, said := overTailscale(got.Sent[0][0].(string), picture)
	var kept struct{ Photo string }
	if status != http.StatusOK || json.Unmarshal([]byte(said), &kept) != nil || !regexp.MustCompile(`^[0-9a-f]{32}$`).MatchString(kept.Photo) {
		t.Fatalf("the page's photo over Tailscale: %d %q, want it kept", status, said)
	}
	if strings.Contains(said, "photos") || strings.Contains(said, "smolcorp-photo") {
		t.Errorf("the answer names a path: %s", said)
	}
	other := append([]byte{}, picture...)
	other[len(other)/2] ^= 1
	if status, said := overTailscale(got.Sent[1][0].(string), other); status != http.StatusUnauthorized {
		t.Errorf("its signature over other bytes: %d %q, want 401", status, said)
	}
	if status, said := overTailscale(got.AsText, picture); status != http.StatusUnauthorized {
		t.Errorf("the bytes signed as text: %d %q, want 401", status, said)
	}
	if status, said := ask(got.Sent[2][0].(string), picture, deckOnWiFi, aPhone); status != http.StatusForbidden || said != photoTailnetOnly {
		t.Errorf("over the Wi-Fi: %d %q", status, said)
	}
	if n := d.stagedFor("s1"); n != 1 {
		t.Errorf("%d staged, want the one", n)
	}
	if typed := offBy(f); len(typed) != 0 {
		t.Errorf("typed %q", typed)
	}
}

// Every answer to a Send ⏎ with photos that isn't a 2xx keeps the chips and opens the box again on them, with the
// computer's own words, whatever its status: an id used up (photoSendGone), the Wi-Fi (photoTailnetOnly), Type only
// (400), a box held or not attached (IMG3b), a stop or a late mark (IMG3d), too late (504), the launcher gone (502). A
// computer that doesn't answer keeps them too, with words for when the box opens; a 401 is the unpaired page's.
func TestThePhoneKeepsItsPhotosWithTheComputersWordsOnEveryRefusal(t *testing.T) {
	refusals, err := json.Marshal([][]any{{409, photoSendGone}, {403, photoTailnetOnly}, {400, photoWithSend}, {409, photoBoxHeld},
		{409, photoNotAttached}, {409, photoStopped}, {409, photoLateHeld}, {409, textFromPhone.imagesNotSent()},
		{409, photoStillSending}, {504, photoLate}, {502, pasteUnsaid}, {500, photoPathUnsafe}})
	if err != nil {
		t.Fatal(err)
	}
	runNode(t, talkPhotoSources(t)+talkSame+talkDOM+talkPhotoDraw+phoneBoxLive+`
(async () => {
  open('s1');
  await pick(image('photo.jpg', 'image/jpeg', 800, 600));
  for (const [status, words] of JSON.parse(process.argv[2])) {
    open('s1', 'look');
    said.push(answer(status, words));
    await tap('confirm-send');
    same([els['confirm'].hidden, els['confirm-text'].value, chips(), line(), flashed.at(-1), dictated().at(-1)],
      [false, 'look', ['staged'], words, words, { text: 'look', send: true, photos: [hex(1)] }], status + ' ' + words);
  }
  // No answer in time, or none at all: the box stays shut, the chips stay with the words, said when it opens
  open('s1', 'look');
  said.push({ timedOut: true });
  await tap('confirm-send');
  same([els['confirm'].hidden, phone.photosWaiting('s1'), flashed.at(-1)], [true, 1, 'NO ANSWER'], 'no answer in time');
  open('s1');
  same([chips(), line()], [['staged'], 'NO ANSWER'], 'said when it opens');
  said.push(undefined);
  await tap('confirm-send');
  open('s1');
  same([chips(), line()], [['staged'], 'Can\'t reach your computer'], 'not reached');
  said.push(answer(401, '{"why":"signature"}'));
  await tap('confirm-send');
  same([flashed.at(-1), phone.photosWaiting('s1')], ['unpaired', 1], 'unpaired');
  // RT126IMG5 O1: that send is over, so its chip's ✕ takes it out, and the computer drops it
  open('s1');
  out(0).dispatch('click');
  same([chips(), dropped().at(-1)], [[], { session: 's1', drop: hex(1) }], '✕ after a 401');
  // Sent: they go
  open('s1', 'look');
  await pick(image('photo.jpg', 'image/jpeg', 800, 600));
  await tap('confirm-send');
  same([phone.photosWaiting('s1'), flashed.at(-1)], [0, 'sent: look + 1 image'], 'sent');
  finished = true;
})().catch((e) => { console.error(e); process.exit(1); });
`, phoneBoxOf(t), string(refusals))
}

// RT126IMG5 O2, O5, O6: Send is held while the same photos are on their way (the box opened again meanwhile, by the
// mic or Type…), with why, and the line goes once they're sent; a 401 while a photo is kept says so in words, never the
// computer's JSON; an ended desk's tray goes with its thumbnails, though not while its box is open.
func TestThePhoneHoldsPhotosOnTheirWayAndForgetsAnEndedDesks(t *testing.T) {
	if !strings.Contains(readWeb(t, "deck.html"), "    sessions = [...keyed, ...upstairs];\n    forgetEndedPhotos();\n") {
		t.Error("the page no longer forgets an ended desk's photos as the computer's sessions come")
	}
	runNode(t, talkPhotoSources(t)+talkSame+talkDOM+talkPhotoDraw+phoneBoxLive+`
(async () => {
  open('s1', 'look');
  await pick(image('photo.jpg', 'image/jpeg', 800, 600));
  let answerNow;
  said.push(new Promise((r) => { answerNow = r; }));
  await tap('confirm-send');
  same([els['confirm'].hidden, dictated().length], [true, 1], 'on its way, the box shut');
  open('s1', 'again');
  await tap('confirm-send');
  same([dictated().length, els['confirm'].hidden, chips(), line()], [1, false, ['staged'], P.WORDS.sending], 'held while on its way');
  answerNow(answer(204, ''));
  for (let i = 0; i < 4; i++) await settle();
  same([phone.photosWaiting('s1'), line()], [0, ''], 'sent: gone, and the held line with them');

  kept.push(answer(401, '{"why":"signature"}'));
  await pick(image('shot.jpg', 'image/jpeg', 10, 10));
  same([chips(), line(), flashed.at(-1)], [['refused'], 'Your computer no longer knows this phone: pair it again to send photos.', 'unpaired'],
    'a 401 while kept: words, not JSON');

  await pick(image('kept.jpg', 'image/jpeg', 10, 10));
  same(chips(), ['refused', 'staged'], 'one more kept');
  const before = revoked.length;
  sessions.splice(sessions.findIndex((s) => s.id === 's1'), 1);
  phone.forgetEndedPhotos();
  same(phone.photosWaiting('s1'), 2, 'ended, but its box is open: kept');
  open('s3');
  phone.forgetEndedPhotos();
  same([phone.photosWaiting('s1'), revoked.length - before], [0, 2], 'ended: its tray gone, its thumbnails let go');
  finished = true;
})().catch((e) => { console.error(e); process.exit(1); });
`, phoneBoxOf(t))
}
