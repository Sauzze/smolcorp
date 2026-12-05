package desktop

import (
	"os"
	"strings"
	"testing"
)

// Images with a message in the office's own window (1.26.2, talk/photo.js): its plain functions, the canvas it draws
// every image on again, and the live bubble and Pixel Terminal on a stand-in page, against stand-in answers for the
// routes the core gives it (POST /talk/photo's id, &drop=, /talk/say's photos). In node; skipped without it.

func talkPhotoSources(t *testing.T) string {
	t.Helper()
	src, err := os.ReadFile("../Resources/web/office/talk/photo.js")
	if err != nil {
		t.Fatal(err)
	}
	return talkBubbleSources(t) + string(src) + "\n"
}

// A stand-in for what the page draws with (after talkDOM): images as { type, w, h, alpha, sizes }. An <img> loads its
// size from the header (w × h, before any EXIF turn: `turned` says the picture turns) and decode opens it whole
// (`opened`); createImageBitmap reads it turned, at resizeWidth where the engine takes it (win.resizes), its shape kept,
// or throws where it can't read it (`heic` only an <img> reads, `bad` nothing does), after drawHold if one is set. It's
// drawn on a canvas whose toBlob gives { type, q, width, height, from, size }, size from `sizes` by type (else 1000);
// blob: addresses for them, and which went.
const talkPhotoDraw = `
const doc = dressDoc({}), body = doc.body, plain = doc.createElement;
const urls = new Map(), revoked = [], bitmaps = [], opened = [];
let made = 0, drawHold = null;
const blobOf = (url) => urls.get(url);
doc.createElement = (tag) => {
  const el = plain(tag);
  if (tag === 'img') {
    let src = '';
    Object.defineProperty(el, 'src', { get: () => src, set: (v) => {
      src = v;
      Promise.resolve().then(() => {
        const f = blobOf(v);
        if (!f || f.bad) return el.onerror && el.onerror(new Error('not an image'));
        Object.assign(el, { naturalWidth: f.w, naturalHeight: f.h, file: f });
        if (el.onload) el.onload();
      });
    } });
    el.decode = async () => { opened.push(el.file.name); };
  }
  if (tag === 'canvas') {
    let drawnFrom = null;
    el.getContext = () => ({ drawImage(pic) { drawnFrom = pic.file; }, clearRect() {}, save() {}, restore() {}, scale() {},
      getImageData: () => ({ data: new Uint8ClampedArray([0, 0, 0, 255, 0, 0, 0, drawnFrom && drawnFrom.alpha ? 128 : 255]) }) });
    el.toBlob = (done, type, q) => Promise.resolve().then(() => done({ type, q, width: el.width, height: el.height, from: drawnFrom && drawnFrom.name,
      size: (drawnFrom && drawnFrom.sizes && drawnFrom.sizes[type]) || 1000 }));
  }
  return el;
};
const image = (name, type, w, h, more = {}) => ({ name, type, w, h, ...more });
const timers = [], waits = [];
const win = { document: doc, innerHeight: 800, setTimeout: (f, ms) => { timers.push(f); waits.push(ms); }, clearTimeout() {}, console: { error() {} },
  resizes: true,
  URL: { createObjectURL: (b) => { const u = 'blob:' + (++made); urls.set(u, b); return u; }, revokeObjectURL: (u) => revoked.push(u) },
  createImageBitmap: async (file, how) => {
    bitmaps.push([file.name, how]);
    if (drawHold) await drawHold;
    if (file.bad || file.heic) throw new Error('can\'t read it');
    const [w, h] = file.turned ? [file.h, file.w] : [file.w, file.h], width = win.resizes && how && how.resizeWidth ? how.resizeWidth : w;
    return { width, height: Math.round((h * width) / w), file, close() {} };
  } };
// The waits the page asked for (a busy computer's), not the bubble's own looks and fades, nor a red line's QUIET
const busyWaits = (from) => waits.slice(from).filter((ms) => ms >= 1000 && ms !== B.EVERY && ms !== P.QUIET);
const settle = () => new Promise((r) => setTimeout(r, 5));
const tick = async () => { timers.splice(0).forEach((f) => f()); await settle(); };
const P = TALK_PHOTO;
// The script must reach its end: an await nothing answers would otherwise end node early, and quietly
let finished = false;
process.on('exit', () => { if (!finished) { console.error('the script never finished'); process.exitCode = 1; } });
`

// What the card says (off, ok, or why), the files a paste or drop carries, the size and type an image goes as, a
// picture that shows through; every image drawn again, upright, at most 2,000 pixels a side, its size read before it's
// opened (refused past 120 million pixels) and opened at the width it's sent, never stretched; at most 8 MB, an opaque
// PNG over it going as a JPEG; the inputs' seam keeping a broken input from breaking the rest, and a send's extra fields.
func TestTheOfficesImagesPlainFunctions(t *testing.T) {
	runNode(t, talkPhotoSources(t)+talkSame+talkDOM+talkPhotoDraw+`
same([P.takes(null), P.takes({}), P.takes({ photo: { ok: false, why: '' } }), P.takes({ photo: { ok: true, why: '' } }),
  P.takes({ photo: { ok: false, why: 'Images go only to Claude Code desks for now.' } })],
  ['off', 'off', 'off', 'ok', 'Images go only to Claude Code desks for now.'], 'what a card says of images');
same([P.dragging({ dataTransfer: { types: ['Files'] } }), P.dragging({ dataTransfer: { types: ['text/plain'] } }), P.dragging({})], [true, false, false], 'a drag of files');
const png = image('a.png', 'image/png', 10, 10), pdf = image('b.pdf', 'application/pdf', 0, 0);
const fileItem = (f) => ({ kind: 'file', type: f.type, getAsFile: () => f }), words = { kind: 'string', type: 'text/plain', getAsFile: () => null };
same(P.filesOf({ items: [words, fileItem(png), fileItem(pdf)] }), { files: [png], others: 1 }, 'a paste: its images, its other files, not its words');
same(P.filesOf({ items: [words] }), { files: [], others: 0 }, 'a paste of words');
same(P.filesOf({ files: [pdf, png] }), { files: [png], others: 1 }, 'a drop');
same(P.filesOf(null), { files: [], others: 0 }, 'nothing');
same([P.fitOf(4000, 3000), P.fitOf(1000, 3000), P.fitOf(800, 600), P.fitOf(2000, 2000), P.fitOf(9000, 1)],
  [{ width: 2000, height: 1500 }, { width: 667, height: 2000 }, { width: 800, height: 600 }, { width: 2000, height: 2000 }, { width: 2000, height: 1 }], 'at most 2,000 a side');
same([P.typeOf('image/jpeg', true), P.typeOf('image/png', false), P.typeOf('image/gif', false), P.typeOf('image/webp', true), P.typeOf('image/heic', false)],
  ['image/jpeg', 'image/png', 'image/jpeg', 'image/png', 'image/jpeg'], 'the type it goes as');
same([P.seeThrough(new Uint8ClampedArray([1, 2, 3, 255, 4, 5, 6, 255])), P.seeThrough(new Uint8ClampedArray([1, 2, 3, 255, 4, 5, 6, 0]))], [false, true], 'shows through');

(async () => {
  // Every image drawn again, JPEG and PNG too, read upright from its EXIF
  const cases = [
    [image('photo.jpg', 'image/jpeg', 4032, 3024), { type: 'image/jpeg', q: 0.85, width: 2000, height: 1500, from: 'photo.jpg', size: 1000 }],
    [image('shot.png', 'image/png', 1440, 900), { type: 'image/png', q: 0.85, width: 1440, height: 900, from: 'shot.png', size: 1000 }],
    [image('anim.gif', 'image/gif', 300, 200), { type: 'image/jpeg', q: 0.85, width: 300, height: 200, from: 'anim.gif', size: 1000 }],
    [image('logo.webp', 'image/webp', 3000, 3000, { alpha: true }), { type: 'image/png', q: 0.85, width: 2000, height: 2000, from: 'logo.webp', size: 1000 }],
    [image('phone.heic', 'image/heic', 4032, 3024, { heic: true }), { type: 'image/jpeg', q: 0.85, width: 2000, height: 1500, from: 'phone.heic', size: 1000 }],
  ];
  for (const [file, want] of cases) {
    const got = await P.redraw(win, file);
    same([got.blob, got.type, got.width, got.height], [want, want.type, want.width, want.height], 'drawn again: ' + file.name);
  }
  same(bitmaps.map((b) => b[1]), [2000, 1440, 300, 2000, 2000].map((resizeWidth) => ({ imageOrientation: 'from-image', resizeWidth, resizeQuality: 'high' })),
    'each read upright from its EXIF, at the width it goes as');
  same([revoked, opened], [['blob:1', 'blob:2', 'blob:3', 'blob:4', 'blob:5'], ['phone.heic']], 'each size read by an <img>, its address let go; only the HEIC opened whole, by it');
  let failed = false;
  await P.redraw(win, image('broken.png', 'image/png', 10, 10, { bad: true })).catch(() => { failed = true; });
  same([failed, bitmaps.length, revoked.length], [true, 5, 6], 'an image nothing reads');

  // Its size read before it's opened: past 120 million pixels, refused unopened; 120 million exactly, drawn
  const words = (file) => P.redraw(win, file).then((got) => [got.type, got.width, got.height, got.blob.size], (err) => err.words);
  same(await words(image('bomb.png', 'image/png', 30000, 30000)), P.WORDS.huge, 'a picture too large to open');
  same(await words(image('panorama.png', 'image/png', 12000, 10000)), ['image/png', 2000, 1667, 1000], '120 million pixels: drawn');
  same([bitmaps.map((b) => b[0]).includes('bomb.png'), opened, revoked.length, made], [false, ['phone.heic'], 8, 8], 'never opened, its address let go');
  // A header read before its EXIF turn: the height follows the width, so it isn't stretched; an engine that opens it whole
  same(await words(image('portrait.jpg', 'image/jpeg', 4032, 3024, { turned: true })), ['image/jpeg', 1500, 2000, 1000], 'turned after its size was read');
  win.resizes = false;
  same(await words(image('whole.jpg', 'image/jpeg', 4032, 3024)), ['image/jpeg', 2000, 1500, 1000], 'opened whole by an engine without resizeWidth');
  win.resizes = true;

  // At most 8 MB as sent: an opaque PNG over it goes as a JPEG; one that shows through, or a JPEG, is refused here
  const mb8 = 8 * 1024 * 1024;
  same(await words(image('flat.png', 'image/png', 2000, 1500, { sizes: { 'image/png': mb8 + 1, 'image/jpeg': 2 * 1024 * 1024 } })),
    ['image/jpeg', 2000, 1500, 2 * 1024 * 1024], 'an opaque PNG over 8 MB: as a JPEG');
  same(await words(image('edge.png', 'image/png', 2000, 1500, { sizes: { 'image/png': mb8 } })), ['image/png', 2000, 1500, mb8], '8 MB exactly: as it is');
  same(await words(image('glass.png', 'image/png', 2000, 1500, { alpha: true, sizes: { 'image/png': mb8 + 1, 'image/jpeg': 1000 } })), P.WORDS.big,
    'a see-through PNG over 8 MB: refused');
  same(await words(image('noise.jpg', 'image/jpeg', 2000, 1500, { sizes: { 'image/jpeg': mb8 + 1 } })), P.WORDS.big, 'a JPEG over 8 MB: refused');
  same(await words(image('flat2.png', 'image/png', 2000, 1500, { sizes: { 'image/png': mb8 + 1, 'image/jpeg': mb8 + 1 } })), P.WORDS.big,
    'over 8 MB as a JPEG too: refused');
  same(revoked.length, made, 'every address let go');

  // The seam: an input that throws as it's made, shows or takes leaves the bubble's send alone
  const saved = new Map(B.inputs);
  B.inputs.clear();
  B.addInput('broken', () => { throw new Error('broken input'); });
  B.addInput('odd', () => ({ show() { throw new Error('broken show'); }, take() { throw new Error('broken take'); } }));
  B.addInput('more', () => ({ show() {}, take: () => ({ has: true, fields: { extra: 1 }, done(ok) { doneWith.push(ok); } }) }));
  const doneWith = [], strip = doc.createElement('div');
  const parts = B.inputsOf({ win, page: {}, zone: strip, strip, input: doc.createElement('input') });
  same(parts.length, 2, 'the one that broke as it was made is left out');
  parts.forEach((p) => p.show({ id: 's1' }));
  const extra = B.extraOf(parts);
  same([extra.has, extra.fields, extra.why], [true, { extra: 1 }, undefined], 'the fields the others add');
  extra.done(true);
  same(doneWith, [true], 'told how it went');
  B.inputs.clear();
  B.addInput('first', () => ({ show() {}, take: () => ({ has: true, fields: { a: 1 }, done(ok) { doneWith.push('first ' + ok); } }) }));
  B.addInput('waits', () => ({ show() {}, take: () => ({ why: 'not yet' }) }));
  const stopped = B.extraOf(B.inputsOf({ win, page: {}, zone: strip, strip, input: doc.createElement('input') }));
  same([stopped.why, stopped.has, stopped.fields, doneWith.slice(1)], ['not yet', false, {}, ['first false']], 'one not ready: nothing taken, the rest let go');
  B.inputs.clear();
  for (const [k, v] of saved) B.inputs.set(k, v);
  same([...B.inputs.keys()], ['photo'], 'photo.js registered as its const was made');
  finished = true;
})().catch((e) => { console.error(e); process.exit(1); });
`)
}

// The live bubble and terminal on a stand-in page (after talkPhotoDraw), with four desks: Rex takes images, with a
// note; Bo says why he doesn't; Al has them off; Cy's card has no `photo` at all. The page's answers: stageAnswers,
// or a new id; stageHold holds the stage; sayAnswers for /talk/say, or 204. What went is in `sent`.
const talkPhotoLive = `
const res = (status, body) => ({ status, ok: status >= 200 && status < 300, json: async () => body, text: async () => String(body || '') });
const note = 'Images go with your message. Smolcorp deletes its own copy once the desk has the image.';
const names = { s1: 'Rex', s2: 'Bo', s3: 'Al', s4: 'Cy' };
const cards = {
  s1: { state: 'idle', asking: null, size: 40, typing: typingOK, photo: { ok: true, why: '', note } },
  s2: { state: 'idle', asking: null, size: 40, typing: typingOK, photo: { ok: false, why: 'Images go only to Claude Code desks for now.' } },
  s3: { state: 'idle', asking: null, size: 40, typing: typingOK, photo: { ok: false, why: '' } },
  s4: { state: 'idle', asking: null, size: 40, typing: typingOK },
};
const sent = [];
let staged = 0, stageAnswers = [], stageHold = null, sayAnswers = [];
const hex = (n) => n.toString(16).padStart(32, '0');
const page = {
  get: async (path, params) => {
    if (path === '/talk') return res(200, cards[params.session]);
    if (path === '/conversation') return res(200, { items: [], before: null, size: 40 });
    return res(200, { asking: [] });
  },
  post: async (path, params, signal, json) => {
    sent.push(['post', path, params, json]);
    if (path === '/talk/say' && sayAnswers.length) return sayAnswers.shift();
    return res(204);
  },
  postBytes: async (path, params, blob, type) => {
    sent.push(['bytes', path, params, type, blob.from, blob.width, blob.height]);
    if (stageHold) await stageHold;
    if (stageAnswers.length) return stageAnswers.shift();
    return res(200, { photo: hex(++staged), width: blob.width, height: blob.height });
  },
  flash() {}, tick() {},
};
const canvas = new El('canvas');
canvas.getBoundingClientRect = () => ({ left: 0, top: 0, right: 640, bottom: 360, width: 640, height: 360 });
Object.assign(canvas, { width: 640, height: 360 });
canvas.getContext = () => ({ drawImage() {}, clearRect() {}, save() {}, restore() {}, scale() {} });
body.append(canvas);
const anchorOf = (id) => ({ id, state: 'idle', since: 1, art: {}, css: { box: { left: 290, right: 314, top: 100, bottom: 124 }, tip: { x: 300, y: 122 } } });
const room = { canvas, anchor: (id) => (names[id] ? anchorOf(id) : null), view: () => ({ scale: 2, ox: 0, oy: 0, k: 1, left: 0, top: 0 }), cog: () => null,
  shape: () => ({ width: 320, height: 180 }), session: (id) => (names[id] ? { id, state: 'idle', conversation: true, project: 'shop' } : null),
  name: (id) => names[id] || 'Agent' };
const bubble = B.create(win, page, room);
const panel = () => body.find('talk-bubble')[0];
const term = () => body.children.find((c) => c.className.split(' ')[0] === 'pt');
const input = () => panel().find('talk-input')[0].children[0];
const chips = (el = panel()) => el.find('talk-photo');
const line = (el = panel()) => (el.find('talk-photo-line')[0] || { textContent: '' }).textContent;
const problem = (el = panel()) => (el.find('talk-problem')[0] || { textContent: '' }).textContent;
const posts = (path) => sent.filter((s) => s[0] === 'post' && s[1] === path);
const fileItem = (f) => ({ kind: 'file', type: f.type, getAsFile: () => f });
const paste = (files, el = input()) => el.dispatch('paste', { clipboardData: { items: files.map(fileItem) } });
const submit = async (el = panel()) => { el.find('talk-input')[0].dispatch('submit'); await settle(); };
const out = (n, el = panel()) => chips(el)[n].all().find((c) => c.tagName === 'BUTTON');
// Until no chip is drawing or staging (a stage a real timer holds), a second at most
const ready = async (el = panel()) => { for (let i = 0; i < 200 && chips(el).some((c) => /drawing|staging/.test(c.className)); i++) await settle(); };
const bytesOf = (name) => sent.filter((s) => s[0] === 'bytes' && s[4] === name);
`

// The live bubble and terminal on a stand-in page. A paste of words is the input's; a paste of an image is kept
// (POST /talk/photo, its type, drawn again) and shown as a chip, with the card's note; Send takes its id with the
// words, or alone, and the chips go only on a 2xx, staying with the computer's words otherwise; Send waits for an image
// still being added, and for one refused; ✕ drops it (&drop=), even one still on its way, and ✕ is greyed and does
// nothing on a chip whose message is being sent; one taken out while it's drawn or waits its turn is never sent; an
// id that isn't 32 lower-hex is not taken; a busy computer is asked again after 1, 2 and 4 seconds, then not; at most 4; an SVG and other files refused; a desk that takes no images says why as soon as you drop, and
// one with images off (or a core without them) leaves the paste and the drop alone; each desk keeps its own chips,
// from the bubble to the terminal, which keeps them on a refusal as the bubble does.
func TestTheOfficeSendsImagesWithItsWords(t *testing.T) {
	runNode(t, talkPhotoSources(t)+talkSame+talkDOM+talkPhotoDraw+talkPhotoLive+`
(async () => {
  bubble.open('s1');
  await settle();
  // A paste of words is the input's own
  let e = input().dispatch('paste', { clipboardData: { items: [{ kind: 'string', type: 'text/plain', getAsFile: () => null }] } });
  same([e.defaultPrevented, sent.length, panel().find('talk-extra').length], [undefined, 0, 0], 'words pasted: untouched, nothing kept, nothing shown');

  // An image pasted: drawn again, kept, its chip and the card's note
  e = paste([image('photo.jpg', 'image/jpeg', 4032, 3024)]);
  same(e.defaultPrevented, true, 'an image pasted is taken');
  same(chips().map((c) => c.className), ['talk-photo drawing'], 'a chip at once, drawing');
  await settle();
  same(posts('/talk/photo').length + posts('/talk/say').length, 0, 'nothing posted but the bytes');
  same(sent.filter((s) => s[0] === 'bytes'), [['bytes', '/talk/photo', { session: 's1' }, 'image/jpeg', 'photo.jpg', 2000, 1500]], 'kept: the window\'s bytes, drawn again');
  // blob:1 was its size read, let go at once; blob:2 the thumbnail, kept while the chip is
  same([chips().map((c) => c.className), line(), chips()[0].all().find((c) => c.tagName === 'IMG').src, revoked], [['talk-photo staged'], note, 'blob:2', ['blob:1']],
    'its chip, its thumbnail, the note');
  same(out(0).attrs['aria-label'], 'Take out image 1', 'its ✕ said for a screen reader');

  // Send with words: the id goes with them; a refusal keeps the chip and the words, and says why
  sayAnswers.push(res(409, 'The image didn\'t attach, so nothing was sent. What went in is still in its input box: open its terminal and clear it.'));
  input().value = 'fix this';
  await submit();
  same(posts('/talk/say').pop(), ['post', '/talk/say', { session: 's1' }, { text: 'fix this', send: true, photos: [hex(1)] }], 'the words and the image');
  same([chips().length, input().value, problem()], [1, 'fix this',
    'The image didn\'t attach, so nothing was sent. What went in is still in its input box: open its terminal and clear it.'], 'refused: kept, with why');
  // Again: the same id; a 2xx and the chips go
  await submit();
  same(posts('/talk/say').pop()[3], { text: 'fix this', send: true, photos: [hex(1)] }, 'sent again with the same image');
  same([chips().length, input().value, problem(), panel().find('talk-extra').length, revoked.includes('blob:2')], [0, '', '', 0, true], 'sent: the chip gone');

  // An image alone
  paste([image('shot.png', 'image/png', 800, 600)]);
  await settle();
  await submit();
  same(posts('/talk/say').pop()[3], { text: '', send: true, photos: [hex(2)] }, 'an image with no words');
  same(chips().length, 0, 'gone once sent');

  // ✕ while its message is on its way: greyed, and a click does nothing (no drop racing the send)
  paste([image('sending.png', 'image/png', 10, 10)]);
  await settle();
  let answer;
  sayAnswers.push(new Promise((r) => { answer = r; }));
  const dropsBefore = posts('/talk/photo').length;
  await submit();
  same(out(0).disabled, true, '✕ greyed while it\'s sent');
  out(0).dispatch('click');
  same([chips().length, posts('/talk/photo').length - dropsBefore], [1, 0], '✕ while it\'s sent: kept, nothing dropped');
  answer(res(204));
  await settle();
  same([chips().length, posts('/talk/photo').length - dropsBefore, posts('/talk/say').pop()[3].photos], [0, 0, [hex(3)]], 'sent, then gone');

  // Send while an image is still on its way: nothing goes, why said
  let release;
  stageHold = new Promise((r) => { release = r; });
  paste([image('slow.jpg', 'image/jpeg', 100, 100)]);
  await settle();
  input().value = 'go';
  const before = posts('/talk/say').length;
  await submit();
  same([posts('/talk/say').length - before, problem(), chips().map((c) => c.className)], [0, P.WORDS.wait, ['talk-photo staging']], 'Send waits for the chip');
  stageHold = null;
  release();
  await settle();
  same(chips().map((c) => c.className), ['talk-photo staged'], 'ready');

  // ✕: the computer forgets it
  out(0).dispatch('click');
  same([chips().length, posts('/talk/photo').pop()], [0, ['post', '/talk/photo', { session: 's1', drop: hex(4) }, undefined]], '✕ drops it');
  // ✕ while it's on its way: dropped as soon as its id comes
  stageHold = new Promise((r) => { release = r; });
  paste([image('slower.jpg', 'image/jpeg', 100, 100)]);
  await settle();
  out(0).dispatch('click');
  same(chips().length, 0, 'taken out at once');
  stageHold = null;
  release();
  await settle();
  same([chips().length, posts('/talk/photo').pop()], [0, ['post', '/talk/photo', { session: 's1', drop: hex(5) }, undefined]], 'dropped as it arrived');

  // ✕ while it's drawn: never sent; ✕ on one waiting its turn behind another: never drawn nor sent
  let drawn;
  drawHold = new Promise((r) => { drawn = r; });
  paste([image('drawing.jpg', 'image/jpeg', 100, 100)]);
  await settle();
  same(chips().map((c) => c.className), ['talk-photo drawing'], 'being drawn');
  out(0).dispatch('click');
  drawHold = null;
  drawn();
  await settle();
  same([chips().length, bytesOf('drawing.jpg').length], [0, 0], 'taken out while drawn: never sent');
  stageHold = new Promise((r) => { release = r; });
  paste([image('first.jpg', 'image/jpeg', 100, 100), image('behind.jpg', 'image/jpeg', 100, 100)]);
  await settle();
  same(chips().map((c) => c.className), ['talk-photo staging', 'talk-photo drawing'], 'the second waits its turn');
  out(1).dispatch('click');
  stageHold = null;
  release();
  await settle();
  same([chips().map((c) => c.className), bitmaps.some((b) => b[0] === 'behind.jpg'), bytesOf('behind.jpg').length], [['talk-photo staged'], false, 0],
    'taken out while it waited: never drawn nor sent');
  out(0).dispatch('click');

  // An id that isn't 32 lower-hex characters isn't taken
  stageAnswers.push(res(200, { photo: '../../photos/x', width: 100, height: 100 }), res(200, { photo: 'A'.repeat(32), width: 100, height: 100 }));
  paste([image('odd.jpg', 'image/jpeg', 100, 100), image('upper.jpg', 'image/jpeg', 100, 100)]);
  await settle();
  same([chips().map((c) => c.className), chips().map((c) => c.title)], [['talk-photo refused', 'talk-photo refused'], [P.WORDS.unread, P.WORDS.unread]], 'an odd id: not taken');
  out(1).dispatch('click');
  out(0).dispatch('click');

  // A computer busy with an image from elsewhere is asked again a second later
  stageAnswers.push(res(429, 'Busy with another photo: try again in a moment.'));
  let w = waits.length;
  paste([image('busy.jpg', 'image/jpeg', 100, 100)]);
  await settle();
  same(bytesOf('busy.jpg').length, 1, 'once, busy');
  await tick();
  same([bytesOf('busy.jpg').length, chips().map((c) => c.className), busyWaits(w)], [2, ['talk-photo staged'], [1000]], 'again after a second');
  out(0).dispatch('click');

  // Refused by the computer: red with its words, Send waits until it's taken out (no drop: it kept nothing)
  stageAnswers.push(res(409, 'Images go only to desks in their sandbox, and this one isn\'t.'), ...[1, 2, 3, 4].map(() => res(429, 'busy')));
  paste([image('no.jpg', 'image/jpeg', 100, 100)]);
  await settle();
  same([chips().map((c) => c.className), line()], [['talk-photo refused'], 'Images go only to desks in their sandbox, and this one isn\'t.'], 'refused: red, why');
  w = waits.length;
  paste([image('busy4.jpg', 'image/jpeg', 100, 100)]);
  await settle();
  for (let i = 0; i < 4; i++) await tick();
  same([chips().map((c) => c.className), bytesOf('busy4.jpg').length, busyWaits(w)], [['talk-photo refused', 'talk-photo refused'], 4, [1000, 2000, 4000]],
    'busy four times, after 1, 2 and 4 seconds (8 at most in all): refused');
  same(chips()[1].title, 'busy', 'with the computer\'s words');
  const drops = posts('/talk/photo').length, says = posts('/talk/say').length;
  input().value = 'go';
  await submit();
  same([posts('/talk/say').length - says, problem()], [0, P.WORDS.red], 'nothing goes with a red chip');
  out(1).dispatch('click');
  out(0).dispatch('click');
  same([chips().length, posts('/talk/photo').length - drops], [0, 0], 'taken out, nothing to drop');

  // At most 4 with a message; an SVG and other files refused
  paste([1, 2, 3, 4, 5].map((n) => image(n + '.png', 'image/png', 10, 10)));
  await settle();
  same([chips().length, line()], [4, P.WORDS.most], 'at most 4');
  for (let i = 3; i >= 0; i--) out(i).dispatch('click');
  const bytes = sent.filter((s) => s[0] === 'bytes').length;
  paste([image('draw.svg', 'image/svg+xml', 10, 10)]);
  await settle();
  same([chips().map((c) => c.className), line(), sent.filter((s) => s[0] === 'bytes').length - bytes], [['talk-photo refused'], P.WORDS.svg, 0], 'an SVG refused, nothing sent');
  out(0).dispatch('click');
  e = panel().dispatch('drop', { dataTransfer: { types: ['Files'], files: [image('doc.pdf', 'application/pdf', 0, 0)] } });
  same([e.defaultPrevented, chips().length, line()], [true, 0, P.WORDS.notImage], 'a PDF dropped: only images');

  // A drop on the bubble: its edge lit while over it, then the chip
  e = panel().dispatch('dragover', { dataTransfer: { types: ['Files'] } });
  same([e.defaultPrevented, panel().className.includes('talk-dropping')], [true, true], 'lit while a file is over it');
  panel().dispatch('dragleave', { relatedTarget: null });
  same(panel().className.includes('talk-dropping'), false, 'not once it left');
  e = panel().dispatch('drop', { dataTransfer: { types: ['Files'], files: [image('drop.png', 'image/png', 10, 10)] } });
  await settle();
  same([e.defaultPrevented, chips().map((c) => c.className), line()], [true, ['talk-photo staged'], note], 'dropped: kept');

  // Its own chips: Expand shows them in the terminal, which sends them with its words
  const expandKey = panel().all().find((c) => c.tagName === 'BUTTON' && c.textContent === 'Expand');
  expandKey.dispatch('click');
  await settle();
  await tick();
  same([chips(term()).length, line(term())], [1, note], 'the same chip in the terminal');
  term().find('pt-input')[0].children[0].value = 'look';
  sayAnswers.push(res(504, 'The desk didn\'t take the message in time.'));
  term().find('pt-input')[0].dispatch('submit');
  await settle();
  same([chips(term()).length, problem(term())], [1, 'The desk didn\'t take the message in time.'],
    'refused in the terminal: kept, with why');
  term().find('pt-input')[0].dispatch('submit');
  await settle();
  same(posts('/talk/say').pop(), ['post', '/talk/say', { session: 's1' }, { text: 'look', send: true, photos: [hex(staged)] }], 'sent from the terminal');
  same(chips(term()).length, 0, 'gone from the terminal');
  term().all().find((c) => c.tagName === 'BUTTON' && c.textContent === 'Back to office').dispatch('click');

  // Another desk: none of Rex's chips; its card says no, at once, nothing kept
  bubble.open('s1');
  await settle();
  paste([image('rex.png', 'image/png', 10, 10)]);
  await settle();
  bubble.open('s2');
  await settle();
  await tick();
  same(chips().length, 0, 'Bo has none of Rex\'s chips');
  const kept = sent.filter((s) => s[0] === 'bytes').length;
  e = panel().dispatch('dragover', { dataTransfer: { types: ['Files'] } });
  same(e.defaultPrevented, true, 'a drop is offered, to say why');
  e = panel().dispatch('drop', { dataTransfer: { types: ['Files'], files: [image('bo.png', 'image/png', 10, 10)] } });
  same([e.defaultPrevented, line(), chips().length], [true, 'Images go only to Claude Code desks for now.', 0], 'the card\'s why, as soon as it\'s dropped');
  e = paste([image('bo.png', 'image/png', 10, 10)]);
  await settle();
  same([e.defaultPrevented, line(), sent.filter((s) => s[0] === 'bytes').length - kept], [true, 'Images go only to Claude Code desks for now.', 0], 'pasted: the same, nothing kept');
  bubble.open('s1');
  await settle();
  await tick();
  same(chips().length, 1, 'Rex\'s chip still his');

  // Images off (or a core without them): the paste and the drop are left alone, nothing shown, words alone go
  for (const id of ['s3', 's4']) {
    bubble.open(id);
    await settle();
    await tick();
    const n = sent.length;
    e = paste([image('x.png', 'image/png', 10, 10)]);
    const over = panel().dispatch('dragover', { dataTransfer: { types: ['Files'] } });
    const drop = panel().dispatch('drop', { dataTransfer: { types: ['Files'], files: [image('x.png', 'image/png', 10, 10)] } });
    await settle();
    same([e.defaultPrevented, over.defaultPrevented, drop.defaultPrevented, panel().find('talk-extra').length, sent.length - n], [undefined, undefined, undefined, 0, 0],
      names[id] + ': nothing taken');
    input().value = 'words';
    await submit();
    same(posts('/talk/say').pop(), ['post', '/talk/say', { session: id }, { text: 'words', send: true }], names[id] + ': words alone, as before');
  }
  finished = true;
})().catch((e) => { console.error(e); process.exit(1); });
`)
}

// Images dropped together against a computer that opens one image at a time and answers « busy » (429) to any other
// meanwhile (photoDecoding): the page sends them one after another, so all four are kept, none ever answered busy, and
// Send takes them in the order they came. A computer busy with an image from elsewhere holds the line, a bounded while.
func TestTheOfficeStagesImagesDroppedTogetherOneAtATime(t *testing.T) {
	runNode(t, talkPhotoSources(t)+talkSame+talkDOM+talkPhotoDraw+talkPhotoLive+`
let decoding = false, inFlight = 0, most = 0;
const answers = [], plainBytes = page.postBytes;
page.postBytes = async (path, params, blob, type) => {
  sent.push(['bytes', path, params, type, blob.from, blob.width, blob.height]);
  inFlight++;
  most = Math.max(most, inFlight);
  try {
    if (decoding) {
      answers.push(429);
      return res(429, 'Busy with another photo: try again in a moment.');
    }
    decoding = true;
    await new Promise((r) => setTimeout(r, 20));
    decoding = false;
    answers.push(200);
    return res(200, { photo: hex(++staged), width: blob.width, height: blob.height });
  } finally {
    inFlight--;
  }
};

(async () => {
  bubble.open('s1');
  await settle();
  const four = [1, 2, 3, 4].map((n) => image('shot' + n + '.png', 'image/png', 3024, 1964));
  paste(four);
  await ready();
  same([chips().map((c) => c.className), answers, most], [four.map(() => 'talk-photo staged'), [200, 200, 200, 200], 1], 'four at once: one after another, none busy');
  same(sent.filter((s) => s[0] === 'bytes').map((s) => s[4]), four.map((f) => f.name), 'in the order they came');
  input().value = 'these';
  await submit();
  same(posts('/talk/say').pop()[3], { text: 'these', send: true, photos: [hex(1), hex(2), hex(3), hex(4)] }, 'all four with the words');
  same(chips().length, 0, 'gone once sent');

  // Busy with a phone's image: this one asked again after 1 and 2 seconds; the next waits its turn behind it
  page.postBytes = plainBytes;
  stageAnswers.push(res(429, 'busy'), res(429, 'busy'));
  const w = waits.length;
  paste([image('a.jpg', 'image/jpeg', 100, 100), image('b.jpg', 'image/jpeg', 100, 100)]);
  await settle();
  same([bytesOf('a.jpg').length, bytesOf('b.jpg').length, chips().map((c) => c.className)], [1, 0, ['talk-photo staging', 'talk-photo drawing']], 'the next waits');
  await tick();
  same([bytesOf('a.jpg').length, bytesOf('b.jpg').length], [2, 0], 'still busy: it still waits');
  await tick();
  same([bytesOf('a.jpg').length, bytesOf('b.jpg').length, chips().map((c) => c.className), busyWaits(w)], [3, 1, ['talk-photo staged', 'talk-photo staged'], [1000, 2000]],
    'kept, then the next');
  finished = true;
})().catch((e) => { console.error(e); process.exit(1); });
`)
}

// An image over 8 MB even drawn again at 2,000 pixels a side: a PNG that shows through nowhere goes as a JPEG; one that
// shows through is refused on its chip in the page's words, and nothing is sent (the computer still refuses over 8 MB).
func TestTheOfficeKeepsAnImageUnder8MBBeforeSendingIt(t *testing.T) {
	runNode(t, talkPhotoSources(t)+talkSame+talkDOM+talkPhotoDraw+talkPhotoLive+`
const mb8 = 8 * 1024 * 1024;
(async () => {
  bubble.open('s1');
  await settle();
  paste([image('glass.png', 'image/png', 2400, 1800, { alpha: true, sizes: { 'image/png': mb8 + 1 } })]);
  await ready();
  same([chips().map((c) => c.className), line(), chips()[0].title, sent.filter((s) => s[0] === 'bytes').length],
    [['talk-photo refused'], P.WORDS.big, P.WORDS.big, 0], 'see-through, over 8 MB: refused here, nothing sent');
  out(0).dispatch('click');
  paste([image('flat.png', 'image/png', 2400, 1800, { sizes: { 'image/png': mb8 + 1, 'image/jpeg': 3 * 1024 * 1024 } })]);
  await ready();
  same([chips().map((c) => c.className), sent.filter((s) => s[0] === 'bytes')], [['talk-photo staged'], [['bytes', '/talk/photo', { session: 's1' }, 'image/jpeg', 'flat.png', 2000, 1500]]],
    'opaque, over 8 MB as a PNG: sent as a JPEG');
  await submit();
  same(posts('/talk/say').pop()[3], { text: '', send: true, photos: [hex(1)] }, 'and sent');
  finished = true;
})().catch((e) => { console.error(e); process.exit(1); });
`)
}

// deck.html's postBytes, which the office's own window is handed for an image: the window's bytes go as they are,
// unsigned with its key as post's are; a paired phone's (its 📷) as a Uint8Array of the same bytes, which signedFetch
// signs over (sign.js); the setup page's preview sends nothing; a request that fails says so as post's does.
func TestTheDeckPostsAnImagesBytesAsTheyAreOrSignedOverThem(t *testing.T) {
	data, err := os.ReadFile("../Resources/web/deck.html")
	if err != nil {
		t.Fatal(err)
	}
	page := string(data)
	start := strings.Index(page, "  async function postBytes(")
	end := strings.Index(page[start+1:], "\n  }\n")
	if start < 0 || end < 0 || !strings.Contains(page, "openInTerminal: { shown: () => windowKey, open: (id) => openHireWindow(id) }, postBytes } } : {}),") {
		t.Fatal("deck.html no longer gives the talk postBytes as this test expects: update it")
	}
	runNode(t, `
const text = process.argv[1];
const make = (signed, preview, fails) => {
  const asked = [];
  const signedFetch = async (method, pathname, params, init) => {
    asked.push([method, pathname, params, init.headers, init.body instanceof Uint8Array ? [...init.body] : init.body, init.signal]);
    if (fails) throw new Error('no network');
    return { ok: true };
  };
  const postBytes = new Function('signed', 'preview', 'signedFetch', text + '; return postBytes;')(signed, preview, signedFetch);
  return { asked, postBytes };
};
(async () => {
  const bytes = { size: 3, arrayBuffer: async () => new Uint8Array([0xff, 0xd8, 0x80]).buffer };
  const own = make(null, false);
  await own.postBytes('/talk/photo', { session: 's1' }, bytes, 'image/png', 'signal');
  const want = JSON.stringify([['POST', '/talk/photo', { session: 's1' }, { 'Content-Type': 'image/png' }, bytes, 'signal']]);
  if (JSON.stringify(own.asked) !== want) throw new Error('the window: ' + JSON.stringify(own.asked));
  const phone = make(() => 'sig', false);
  await phone.postBytes('/photo', { session: 's1' }, bytes, 'image/jpeg');
  if (JSON.stringify(phone.asked) !== JSON.stringify([['POST', '/photo', { session: 's1' }, { 'Content-Type': 'image/jpeg' }, [0xff, 0xd8, 0x80], null]]))
    throw new Error('a phone: ' + JSON.stringify(phone.asked));
  const preview = make(null, true);
  if (await preview.postBytes('/talk/photo', { session: 's1' }, bytes, 'image/png') !== undefined || preview.asked.length) throw new Error('the preview sent bytes');
  const lost = make(() => 'sig', false, true);
  const gone = await lost.postBytes('/photo', { session: 's1' }, bytes, 'image/jpeg');
  const late = await lost.postBytes('/photo', { session: 's1' }, bytes, 'image/jpeg', { aborted: true });
  if (gone !== undefined || JSON.stringify(late) !== '{"timedOut":true}') throw new Error('a failed request: ' + JSON.stringify([gone, late]));
})().catch((e) => { console.error(e); process.exit(1); });
`, page[start:start+1+end+len("\n  }\n")])
}

// RT126IMG5 O2: a desk's images on their way from the bubble are held from a second Send in its terminal, with why,
// so they never go twice; once answered, they're gone from both.
func TestTheOfficeHoldsImagesOnTheirWayFromAnotherSend(t *testing.T) {
	runNode(t, talkPhotoSources(t)+talkSame+talkDOM+talkPhotoDraw+talkPhotoLive+`
(async () => {
  bubble.open('s1');
  await settle();
  paste([image('photo.jpg', 'image/jpeg', 100, 100)]);
  await ready();
  let answer;
  sayAnswers.push(new Promise((r) => { answer = r; }));
  input().value = 'first';
  await submit();
  same(posts('/talk/say').length, 1, 'on its way');
  panel().all().find((c) => c.tagName === 'BUTTON' && c.textContent === 'Expand').dispatch('click');
  await settle();
  await tick();
  same(chips(term()).length, 1, 'the same chip in the terminal');
  term().find('pt-input')[0].children[0].value = 'again';
  term().find('pt-input')[0].dispatch('submit');
  await settle();
  same([posts('/talk/say').length, problem(term())], [1, P.WORDS.sending], 'held in the terminal while on its way');
  answer(res(204));
  await settle();
  await tick();
  same(chips(term()).length, 0, 'sent once: gone');
  finished = true;
})().catch((e) => { console.error(e); process.exit(1); });
`)
}

// FXPHOTOHAND: what's said in red over the input about images never stays for good. A desk whose card says no (a
// session started by hand), a red chip's words: each goes at the next key pressed in the input, at Send, at the next
// image added, or after P.QUIET (8 s, on the page's clock), whichever comes first; a timer set for an older line leaves a
// newer one alone, and a red chip stays red, its words on it.
func TestTheOfficesRedImageLineGoes(t *testing.T) {
	runNode(t, talkPhotoSources(t)+talkSame+talkDOM+talkPhotoDraw+talkPhotoLive+`
const quiet = [], plainSet = win.setTimeout;
win.setTimeout = (f, ms) => (ms === P.QUIET ? quiet.push(f) : plainSet(f, ms));
const red = () => (panel().find('talk-photo-line')[0] || { className: '' }).className.includes('refused');
const drop = (files) => panel().dispatch('drop', { dataTransfer: { types: ['Files'], files } });
const key = () => input().dispatch('keydown', { key: 'a' });
const no = 'Images go only to Claude Code desks for now.';
(async () => {
  same(P.QUIET, 8000, 'the notes say 8 seconds');
  bubble.open('s2');
  await settle();
  // A key pressed in the box
  drop([image('bo.png', 'image/png', 10, 10)]);
  same([line(), red(), quiet.length], [no, true, 1], 'the card\'s why, in red, a timer set');
  key();
  same([line(), red()], ['', false], 'gone at a key');

  // The page's clock: 8 seconds, and a timer for an older line leaves a newer one alone
  drop([image('bo.png', 'image/png', 10, 10)]);
  same([line(), quiet.length], [no, 2], 'said again, a timer of its own');
  const [older, newer] = quiet.splice(0);
  older();
  same([line(), red()], [no, true], 'the older line\'s timer: the newer line stays');
  newer();
  same([line(), red()], ['', false], 'its own timer: gone after 8 seconds');

  // Send, even with no image on its way: the line goes, the words go
  drop([image('bo.png', 'image/png', 10, 10)]);
  input().value = 'look at the screenshot on your desktop';
  await submit();
  same([line(), posts('/talk/say').pop()], ['', ['post', '/talk/say', { session: 's2' }, { text: 'look at the screenshot on your desktop', send: true }]], 'gone at Send');

  // A red chip: its words go from the line (a key), the chip stays red with them; the next image added says no more of it
  bubble.open('s1');
  await settle();
  await tick();
  quiet.length = 0;
  stageAnswers.push(res(409, 'Images go only to desks in their sandbox, and this one isn\'t.'));
  paste([image('no.jpg', 'image/jpeg', 100, 100)]);
  await ready();
  same([line(), red(), quiet.length], ['Images go only to desks in their sandbox, and this one isn\'t.', true, 1], 'refused by the computer: red, a timer set');
  key();
  same([line(), red(), chips().map((c) => c.className), chips()[0].title], [note, false, ['talk-photo refused'], 'Images go only to desks in their sandbox, and this one isn\'t.'],
    'gone at a key: the note in grey; the chip still red, its words on it');
  out(0).dispatch('click');
  paste([image('draw.svg', 'image/svg+xml', 10, 10)]);
  same([line(), red()], [P.WORDS.svg, true], 'an SVG refused at once');
  paste([image('fine.png', 'image/png', 10, 10)]);
  await ready();
  same([line(), red(), chips().map((c) => c.className)], [note, false, ['talk-photo refused', 'talk-photo staged']], 'the next image added: the note, no red');
  // Refused as it's drawn (over 8 MB): red, a timer set
  quiet.length = 0;
  paste([image('glass.png', 'image/png', 2400, 1800, { alpha: true, sizes: { 'image/png': 8 * 1024 * 1024 + 1 } })]);
  await ready();
  same([line(), red(), quiet.length], [P.WORDS.big, true, 1], 'refused as it\'s drawn: red, a timer set');
  quiet.shift()();
  same([line(), red()], [note, false], 'gone after 8 seconds');
  finished = true;
})().catch((e) => { console.error(e); process.exit(1); });
`)
}
