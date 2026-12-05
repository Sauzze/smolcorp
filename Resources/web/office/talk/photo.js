/**
 * Images with a message (1.26.2), in the office's own window: an image pasted into the bubble's input or the Pixel
 * Terminal's, or dropped on either, goes with the words you send, up to IMAGES at once, and a message may be images
 * alone. Each is drawn again on a canvas first, whatever it is, JPEG and PNG included: upright from its EXIF, at most
 * SIDE pixels on its longer side, in sRGB, a GIF as its first frame; PNG where it came as one or shows through
 * somewhere, otherwise JPEG; never more than the computer takes (8 MB). Its size is read first, so a picture too large
 * to open is refused before it's opened, and a big one is opened at the size it's sent where the engine can. Then the
 * computer keeps it (POST /talk/photo?session=, the bytes alone, with their type) and answers only its id; nothing is
 * typed yet. Images dropped together go one after another, as the computer opens one at a time. A chip shows it, with ✕ to take it out (POST /talk/photo?session=
 * &drop=<id>: the computer deletes it, and no desk could ever have read it). Send sends the ids as `photos` with the
 * words (/talk/say). The chips go only once that answers 2xx, which says the desk took the message; otherwise they
 * stay, with the computer's words, so Send can go again.
 *
 * Whether a desk takes images is its card's (GET /talk's `photo`): `ok`, or `why` it doesn't, said as soon as an
 * image is dropped or pasted, before anything is kept; and `note`, what sending one means, said under the chips. A card
 * with no `photo`, or with `ok` false and no `why` (images switched off), and nothing here acts: a paste and a drop
 * go as they did. Each desk keeps its own chips, from the bubble to the terminal and back. It plugs into both inputs
 * by TALK_BUBBLE.addInput (F-O). A phone's 📷 (deck.html) draws and keeps its photos with these same functions, given
 * to the page as AgentOffice.photo.
 *
 * A refusal said in red over the input (the card's why, or a red chip's words) goes at the next key pressed in it, at
 * Send, at the next image added, or after QUIET, whichever comes first; a red chip stays red, its words on it.
 */
const TALK_PHOTO = {
  /** Images with one message, at most (the computer keeps at most 8 waiting per desk). */
  IMAGES: 4,
  /** The longer side of an image as sent, in pixels: Claude Code's own limit. */
  SIDE: 2000,
  /** A JPEG's quality, as the canvas writes it. */
  QUALITY: 0.85,
  /** The most an image may be as sent, in bytes: what the computer takes (photoBodyMost). */
  MOST: 8 << 20,
  /** The most pixels an image may have to be opened here at all (about 480 MB once open): a 102 MP camera's fits. */
  PIXELS: 120_000_000,
  /**
   * A computer busy with an image from elsewhere (429: a phone's, say) is asked again after this many ms, then after
   * twice as long each time, as long as all the waits come to at most BUSY_MOST.
   */
  BUSY_AGAIN: 1000,
  BUSY_MOST: 8000,
  /** How long a refusal stays said in red over the input, in ms, if nothing clears it first. */
  QUIET: 8000,
  WORDS: {
    svg: 'An SVG drawing can\'t be sent: send it as a PNG or JPEG.',
    notImage: 'Only images go with a message.',
    most: 'At most 4 images go with one message.',
    unread: 'This image couldn\'t be opened here.',
    big: 'Too big to send: over 8 MB even at 2,000 pixels a side.',
    huge: 'Too large a picture to open here: at most 120 million pixels.',
    gone: 'Can\'t reach your computer.',
    wait: 'An image is still being added: send once its chip is ready.',
    sending: 'These images are still being sent: wait for the answer.',
    red: 'Take out the image marked in red (✕) first.',
    gif: 'A GIF goes as its first frame.',
  },
  ID: 'talk-photo-style',
  CSS: `
.talk-photo-box { padding: 6px 9px 0; }
.pt .talk-photo-box { padding: 6px 8px 0; }
.talk-photos { display: flex; flex-wrap: wrap; gap: 10px; padding: 6px 6px 2px 2px; }
.talk-photo { position: relative; flex: none; width: 40px; height: 40px; background: #252c3d; box-shadow: 0 0 0 2px #1b1e2a; }
.talk-photo img { display: block; width: 40px; height: 40px; object-fit: cover; }
.talk-photo.refused { box-shadow: 0 0 0 2px #a12d2d; }
.talk-photo.drawing::after, .talk-photo.staging::after { content: ""; position: absolute; left: 12px; top: 12px; width: 16px; height: 16px;
  box-sizing: border-box; border: 3px solid #ff8a1f; border-right-color: transparent; animation: talk-photo-spin 600ms steps(4, end) infinite; }
@keyframes talk-photo-spin { to { transform: rotate(360deg); } }
@media (prefers-reduced-motion: reduce) { .talk-photo::after { animation: none; } }
.talk-photo .talk-key { position: absolute; right: -9px; top: -9px; min-width: 18px; min-height: 18px; margin: 0; padding: 1px 4px; font-size: 10px; }
.talk-photo-line { margin: 3px 0 0; font-size: 12px; color: #4b5263; }
.talk-photo-line.refused { color: #a12d2d; }
.pt .talk-photo-line { color: var(--dim); }
.pt .talk-photo-line.refused { color: #f2a19b; }
.talk-dropping { outline: 3px dashed #ff8a1f; outline-offset: -3px; }
`,
  /**
   * Each page's chips, by desk: page → Map(id → { chips, why, sending, red }), red counting what was said in red, so a
   * QUIET timer for an older line does nothing; the inputs showing them; its images' line.
   */
  pages: new WeakMap(),
  /** Chips made so far, for each one's key. */
  made: 0,

  /** What a desk's card says of images: 'off' (nothing here acts), 'ok', or the sentence why it takes none. */
  takes(card) {
    const photo = card && card.photo;
    if (!photo || (!photo.ok && !photo.why)) return 'off';
    return photo.ok ? 'ok' : String(photo.why);
  },

  /** Whether a drag carries files (not words or a link). */
  dragging(e) {
    const types = e.dataTransfer && e.dataTransfer.types;
    return !!types && [...types].includes('Files');
  },

  /** The files a paste or a drop carries ({ items } or { files }): the images, and how many others there were. */
  filesOf(transfer) {
    const all = [];
    if (transfer && transfer.items && transfer.items.length !== undefined) {
      for (const item of [...transfer.items]) if (item.kind === 'file') all.push(item.getAsFile());
    } else all.push(...((transfer && transfer.files) || []));
    const files = all.filter((f) => f && /^image\//i.test(f.type || ''));
    return { files, others: all.filter(Boolean).length - files.length };
  },

  /** An image's size as sent: its longer side at most `side`, its shape kept, never 0. */
  fitOf(width, height, side = TALK_PHOTO.SIDE) {
    const k = Math.min(1, side / Math.max(width, height, 1));
    return { width: Math.max(1, Math.round(width * k)), height: Math.max(1, Math.round(height * k)) };
  },

  /** The type an image is sent as: a JPEG stays one; a PNG, or anything that shows through somewhere, a PNG; the rest JPEG. */
  typeOf(type, seeThrough) {
    if (type === 'image/jpeg') return 'image/jpeg';
    return type === 'image/png' || seeThrough ? 'image/png' : 'image/jpeg';
  },

  /** Whether any pixel of an RGBA picture shows through. */
  seeThrough(data) {
    for (let i = 3; i < data.length; i += 4) if (data[i] < 255) return true;
    return false;
  },

  /**
   * The computer's answer to `send()`, which asks it to keep one image: asked again while it's busy with an image from
   * elsewhere (429), after BUSY_AGAIN ms, then twice as long each time, while the waits come to at most BUSY_MOST.
   */
  async busy(win, send) {
    let res = await send();
    for (let wait = TALK_PHOTO.BUSY_AGAIN, waited = 0; res && res.status === 429 && waited + wait <= TALK_PHOTO.BUSY_MOST; waited += wait, wait *= 2) {
      await new Promise((done) => win.setTimeout(done, wait));
      res = await send();
    }
    return res;
  },

  /** The id the computer kept an image under, from its answer (32 lower-case hex), or ''. */
  async idOf(res) {
    const got = res && res.ok ? await res.json().catch(() => null) : null;
    return got && /^[0-9a-f]{32}$/.test(got.photo) ? got.photo : '';
  },

  /** A refusal said on the image's chip in these words. */
  refusal(words) {
    return Object.assign(new Error(words), { words });
  },

  /**
   * `file`'s size, upright, as an <img> reads it from the file's header once it has loaded, before any picture is
   * decoded: { img, width, height, done() }, done letting its address go.
   */
  async sizeOf(win, file) {
    const url = win.URL.createObjectURL(file), img = win.document.createElement('img');
    try {
      await new Promise((loaded, failed) => {
        img.onload = loaded;
        img.onerror = () => failed(new Error('not an image'));
        img.src = url;
      });
      if (!img.naturalWidth || !img.naturalHeight) throw new Error('no size');
    } catch (err) {
      win.URL.revokeObjectURL(url);
      throw err;
    }
    return { img, width: img.naturalWidth, height: img.naturalHeight, done: () => win.URL.revokeObjectURL(url) };
  },

  /**
   * `file` as a picture to draw, its size read first (refused past PIXELS, unopened): an ImageBitmap, upright, opened
   * at the width it's sent where the engine takes resizeWidth (its height follows, so a header read before turning
   * can't stretch it); or, where that can't read it, the <img>, which turns it too.
   */
  async pictureOf(win, file) {
    const P = TALK_PHOTO, read = await P.sizeOf(win, file);
    if (read.width * read.height > P.PIXELS) {
      read.done();
      throw P.refusal(P.WORDS.huge);
    }
    try {
      const how = { imageOrientation: 'from-image', resizeWidth: P.fitOf(read.width, read.height).width, resizeQuality: 'high' };
      const bitmap = await win.createImageBitmap(file, how);
      read.done();
      return { picture: bitmap, width: bitmap.width, height: bitmap.height, done: () => bitmap.close && bitmap.close() };
    } catch {
      try {
        await read.img.decode();
      } catch (err) {
        read.done();
        throw err;
      }
      return { picture: read.img, width: read.width, height: read.height, done: read.done };
    }
  },

  /**
   * `file` drawn again as it's sent: { blob, type, width, height }. Over MOST, a PNG that shows through nowhere goes as
   * a JPEG; otherwise it's refused here (its words on the chip), before anything is sent.
   */
  async redraw(win, file) {
    const P = TALK_PHOTO, got = await P.pictureOf(win, file);
    try {
      const { width, height } = P.fitOf(got.width, got.height);
      const canvas = win.document.createElement('canvas');
      Object.assign(canvas, { width, height });
      const ctx = canvas.getContext('2d', { colorSpace: 'srgb' });
      ctx.drawImage(got.picture, 0, 0, width, height);
      let shows = null;
      const showsThrough = () => (shows === null ? (shows = P.seeThrough(ctx.getImageData(0, 0, width, height).data)) : shows);
      const opaque = file.type === 'image/jpeg' || file.type === 'image/png';
      const blobOf = (as) => new Promise((done) => canvas.toBlob(done, as, P.QUALITY));
      let type = P.typeOf(file.type, !opaque && showsThrough()), blob = await blobOf(type);
      if (blob && blob.size > P.MOST && type === 'image/png' && !showsThrough()) blob = await blobOf((type = 'image/jpeg'));
      if (!blob) throw new Error('not drawn');
      if (blob.size > P.MOST) throw P.refusal(P.WORDS.big);
      return { blob, type, width, height };
    } finally {
      got.done();
    }
  },

  /** A page's chips and inputs, made on first use. */
  pageOf(page) {
    if (!TALK_PHOTO.pages.has(page)) TALK_PHOTO.pages.set(page, { trays: new Map(), inputs: new Set(), line: Promise.resolve() });
    return TALK_PHOTO.pages.get(page);
  },

  /** A desk's chips on a page, made on first use: { chips, why, sending, red }. */
  trayOf(page, id) {
    const trays = TALK_PHOTO.pageOf(page).trays;
    if (!trays.has(id)) trays.set(id, { chips: [], why: '', sending: 0, red: 0 });
    return trays.get(id);
  },

  /**
   * Images on one input (TALK_BUBBLE.addInput's `where`: { win, page, zone, strip, input, changed }): a paste into
   * `input`, a drop on `zone`, the chips in `strip`. Gives { show(desk), take(), gone() }.
   */
  attach(where) {
    const P = TALK_PHOTO, B = TALK_BUBBLE, { win, page, zone, strip, input } = where, doc = win.document;
    const mine = P.pageOf(page);
    let desk = null, drawn = '';
    const make = (tag, cls, text) => {
      const el = doc.createElement(tag);
      if (cls) el.className = cls;
      if (text !== undefined) el.textContent = text;
      return el;
    };
    if (!doc.getElementById(P.ID)) {
      const style = make('style');
      style.id = P.ID;
      style.textContent = P.CSS;
      doc.head.append(style);
    }
    strip.className = 'talk-photo-box';

    /** Every input showing desk `id` drawn again. */
    const refresh = (id) => {
      for (const part of mine.inputs) if (part.id() === id) part.draw();
    };

    /** A red chip whose words are still said over the input. */
    const loudChip = (c) => c.state === 'refused' && !c.hushed;

    /** Desk `id`'s red line gone: its why, and its red chips' words (each chip stays red, its words on it). */
    function hush(id) {
      const tray = P.trayOf(page, id);
      if (!tray.why && !tray.chips.some(loudChip)) return;
      tray.why = '';
      for (const c of tray.chips) if (loudChip(c)) c.hushed = true;
      tray.red += 1;
      refresh(id);
    }

    /** Something said in red for desk `id`: gone after QUIET, unless it went sooner or something newer was said. */
    function loud(id) {
      const tray = P.trayOf(page, id), at = ++tray.red;
      win.setTimeout(() => tray.red === at && hush(id), P.QUIET);
    }

    function draw() {
      const tray = desk ? P.trayOf(page, desk.id) : null, takes = desk ? P.takes(desk.card) : 'off';
      const chips = tray ? tray.chips : [], note = (desk && desk.card && desk.card.photo && desk.card.photo.note) || '';
      const refused = chips.find(loudChip);
      const line = (tray && tray.why) || (refused && refused.words) || (chips.length ? note : '');
      const id = desk && desk.id, at = JSON.stringify([id, chips.map((c) => [c.key, c.state, c.url]), line, tray && tray.sending]);
      if (at === drawn) return;
      drawn = at;
      strip.hidden = !chips.length && !line;
      strip.title = chips.length && takes !== 'off' ? note : '';
      const row = make('div', 'talk-photos');
      chips.forEach((chip, i) => {
        const box = make('div', `talk-photo ${chip.state}`), n = i + 1;
        box.setAttribute('aria-busy', String(chip.state === 'drawing' || chip.state === 'staging'));
        box.title = chip.words || (chip.gif ? P.WORDS.gif : `Image ${n}`);
        if (chip.url) {
          const img = make('img');
          img.alt = `Image ${n}`;
          img.src = chip.url;
          box.append(img);
        }
        const out = make('button', 'talk-key dark', '✕');
        out.type = 'button';
        out.disabled = !!tray.sending && chip.state === 'staged';
        out.setAttribute('aria-label', `Take out image ${n}`);
        out.addEventListener('click', (e) => {
          e.stopPropagation();
          remove(id, chip);
        });
        box.append(out);
        row.append(box);
      });
      const said = make('p', `talk-photo-line${(tray && tray.why) || refused ? ' refused' : ''}`, line);
      said.hidden = !line;
      strip.replaceChildren(...(chips.length ? [row] : []), said);
      where.changed?.();
    }

    /** Images pasted or dropped on desk `id`: refused with the card's words, or each drawn again and kept. */
    function add(id, card, transfer) {
      const tray = P.trayOf(page, id), takes = P.takes(card), { files, others } = P.filesOf(transfer);
      hush(id);
      if (takes !== 'ok') tray.why = takes;
      else {
        tray.why = others && !files.length ? P.WORDS.notImage : '';
        for (const file of files) {
          if (tray.chips.length >= P.IMAGES) {
            tray.why = P.WORDS.most;
            break;
          }
          const chip = { key: ++P.made, state: 'drawing', id: '', url: '', words: '', gif: file.type === 'image/gif' };
          tray.chips.push(chip);
          if (/^image\/svg/i.test(file.type)) Object.assign(chip, { state: 'refused', words: P.WORDS.svg });
          // In line: the computer opens one image at a time, and answers « busy » to the rest
          else mine.line = mine.line.then(() => keep(id, chip, file)).catch((err) => win.console.error(err));
        }
      }
      if (tray.why || tray.chips.some(loudChip)) loud(id);
      refresh(id);
    }

    /**
     * One image, its turn come: drawn again, then kept by the computer (asked again while it's busy with an image from
     * elsewhere, BUSY_MOST at most): its id, or its words. One taken out while it waited goes no further.
     */
    async function keep(id, chip, file) {
      if (chip.out) return;
      let image = null;
      try {
        image = await P.redraw(win, file);
      } catch (err) {
        Object.assign(chip, { state: 'refused', words: (err && err.words) || P.WORDS.unread });
        loud(id);
        return refresh(id);
      }
      if (chip.out) return;
      Object.assign(chip, { state: 'staging', url: win.URL.createObjectURL(image.blob) });
      refresh(id);
      const res = await P.busy(win, () => page.postBytes('/talk/photo', { session: id }, image.blob, image.type, B.limit(win)));
      const kept = await P.idOf(res);
      if (kept) {
        // Taken out while it was on its way: the computer forgets it at once
        if (chip.out) return page.post('/talk/photo', { session: id, drop: kept });
        Object.assign(chip, { state: 'staged', id: kept });
      } else {
        Object.assign(chip, { state: 'refused', words: !res ? P.WORDS.gone : res.ok ? P.WORDS.unread : await B.said(res) });
        loud(id);
      }
      refresh(id);
    }

    /** ✕: the chip goes, and the computer deletes what it kept. */
    function remove(id, chip) {
      const tray = P.trayOf(page, id);
      if (tray.sending && chip.state === 'staged') return;
      chip.out = true;
      tray.chips = tray.chips.filter((c) => c !== chip);
      tray.why = '';
      if (chip.url) win.URL.revokeObjectURL(chip.url);
      if (chip.id) page.post('/talk/photo', { session: id, drop: chip.id });
      refresh(id);
    }

    // A key pressed in the input: what was said in red goes.
    input.addEventListener('keydown', () => desk && hush(desk.id));
    // A paste of an image is ours; a paste of words is the input's, untouched.
    input.addEventListener('paste', (e) => {
      if (!desk || P.takes(desk.card) === 'off' || input.readOnly) return;
      const { files } = P.filesOf(e.clipboardData);
      if (!files.length) return;
      e.preventDefault();
      add(desk.id, desk.card, e.clipboardData);
    });
    // A drop of files on the bubble or the terminal, its edge lit while one is over it: refused at once where the card says no.
    const over = (e) => {
      if (!desk || P.takes(desk.card) === 'off' || !P.dragging(e)) return;
      e.preventDefault();
      if (e.dataTransfer) e.dataTransfer.dropEffect = 'copy';
      zone.classList.add('talk-dropping');
    };
    zone.addEventListener('dragenter', over);
    zone.addEventListener('dragover', over);
    zone.addEventListener('dragleave', (e) => {
      if (!B.within(zone, e.relatedTarget)) zone.classList.remove('talk-dropping');
    });
    zone.addEventListener('drop', (e) => {
      zone.classList.remove('talk-dropping');
      if (!desk || P.takes(desk.card) === 'off' || !P.dragging(e)) return;
      e.preventDefault();
      e.stopPropagation();
      add(desk.id, desk.card, e.dataTransfer);
    });

    const part = {
      id: () => desk && desk.id,
      draw,
      /** The desk shown now (TALK_BUBBLE.deskOf's), with its card. */
      show(shown) {
        if (desk && shown && desk.id !== shown.id) P.trayOf(page, desk.id).why = '';
        desk = shown;
        draw();
      },
      /**
       * What a send takes: the staged ids as `photos`, with `done(ok)` once it's answered (2xx: those chips go);
       * nothing, where there are no chips; or `why` it can't go yet (the same ones still being sent, one still being
       * added, or one refused).
       */
      take() {
        const id = desk && desk.id, tray = id ? P.trayOf(page, id) : null;
        // Send: what was said in red goes, whether or not there are images
        if (id) hush(id);
        if (!tray || !tray.chips.length) return { has: false, fields: {}, done() {} };
        // Not while the same images are on their way from another input of this desk: they'd go again (RT126IMG5 O2)
        if (tray.sending) return { why: P.WORDS.sending };
        if (tray.chips.some((c) => c.state === 'drawing' || c.state === 'staging')) return { why: P.WORDS.wait };
        if (tray.chips.some((c) => c.state === 'refused')) return { why: P.WORDS.red };
        const sent = tray.chips.slice();
        tray.sending += 1;
        tray.why = '';
        refresh(id);
        let once = false;
        return {
          has: true,
          fields: { photos: sent.map((c) => c.id) },
          done(ok) {
            if (once) return;
            once = true;
            tray.sending -= 1;
            if (ok) {
              tray.chips = tray.chips.filter((c) => !sent.includes(c));
              for (const c of sent) if (c.url) win.URL.revokeObjectURL(c.url);
            }
            refresh(id);
          },
        };
      },
      /** The input is gone (its bubble closed): it shows nothing more. The chips stay with their desk. */
      gone() {
        mine.inputs.delete(part);
      },
    };
    mine.inputs.add(part);
    return part;
  },

  added: TALK_BUBBLE.addInput('photo', (where) => TALK_PHOTO.attach(where)),
};
