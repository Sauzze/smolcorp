package desktop

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// The owner board in the office (1.26.4, OB2): the wall piece `ownerboard`, drawn only when the page's snapshot has an
// `ownerBoard`, hung on the ground floor alone, never one of the wall's choices; its warmth, words and icons; its list
// over the room, whose card text is only ever text; and deck.html's two calls, Done and Open the page. office.js is
// driven in node on tvRig's stand-in page (office_tv_test.go), which records each filled rectangle and throws on any
// HTML written. Skipped without node.

// mainSource is office/main.js, the office's source, where OWNER_BOARD is written.
func mainSource(t *testing.T) string {
	t.Helper()
	src, err := os.ReadFile("../Resources/web/office/main.js")
	if err != nil {
		t.Fatal(err)
	}
	return string(src)
}

// ownerBoardBlock is OWNER_BOARD as main.js writes it, from its `const` to its closing brace.
func ownerBoardBlock(t *testing.T) string {
	t.Helper()
	src := mainSource(t)
	at := strings.Index(src, "\n  const OWNER_BOARD = {\n")
	if at < 0 {
		t.Fatal("OWNER_BOARD is gone from main.js: update this test")
	}
	end := strings.Index(src[at:], "\n  };\n")
	if end < 0 {
		t.Fatal("OWNER_BOARD has no end: update this test")
	}
	return src[at : at+end+len("\n  };\n")]
}

// ownerBoardRig is tvRig with a board to show: cards made `hours` ago, a show() that gives the snapshot an ownerBoard
// (or none), and the board's slate and notes as the room fills them, in art pixels (the room's art is drawn one to one).
func ownerBoardRig(t *testing.T) string {
	t.Helper()
	return tvRig(t) + `
const card = (id, kind, hours, more = {}) => ({ id, kind, project: 'Tardi', title: 'Title ' + id, detail: '', page: '',
  since: new Date(Date.now() - hours * 3600000).toISOString(), by: 'gm', source: 'board', ...more });
const showWith = (r, board, room, floors) => {
  r.office.show({ now: Date.now(), keys: sessions().map((s) => ({ session: s })), layout: room ? { room } : {}, hiring: { fire: false, hire: false },
    ...(board ? { ownerBoard: board } : {}), ...(floors ? { floors } : {}) });
  r.step(2);
};
const SLATE = css(0x1b1e2a), EMPTY_SLOT = css(0x3a4256);
// The board's slate in a frame, [x, y] in art pixels
const slates = (f) => f.rects.filter((x) => x[0] === SLATE && x[3] === 38 && x[4] === 21).map((x) => [x[1], x[2]]);
// Its notes' bodies, by colour, in turn: an empty slot is no note
const noteColours = (f) => f.rects.filter((x) => x[3] === 6 && x[4] === 7 && x[0] !== EMPTY_SLOT).map((x) => x[0]);
const boardOf = (r) => r.office.hung().find((p) => p.kind === 'ownerboard' && !p.away) || null;
// Every element on the page with this class
const withClass = (cls) => body.all().filter((c) => c.className.split(' ').includes(cls));
// Promises settled: what the page answered has come back
const settle = () => new Promise((done) => setImmediate(done));
`
}

// The board is drawn only while the snapshot has an ownerBoard: none for an older app, the demo or the screen saver,
// gone again once a snapshot leaves it out, and none upstairs, where the hung list never has it.
func TestTheOwnerBoardIsDrawnOnlyWithTheSnapshotsOwnerBoard(t *testing.T) {
	runNode(t, ownerBoardRig(t)+`
const r = rig(false, sessions());
same(slates(frame(r)), [], 'a board drawn with no ownerBoard in the snapshot');
need(!boardOf(r), 'the board hung with no ownerBoard in the snapshot');
showWith(r, { cards: [card('ob-00000001', 'run', 2)], count: 1 });
const f = frame(r);
same(slates(f).length, 1, 'the board drawn with an ownerBoard');
need(boardOf(r), 'the board not hung with an ownerBoard');
showWith(r, null);
same(slates(frame(r)), [], 'the board still drawn once the snapshot left it out');
need(!boardOf(r), 'the board still hung once the snapshot left it out');
// A board in the snapshot, the room on floor 2: nothing of it is drawn there
const floors = [{ name: '1F', desks: [] }, { name: '2F', preset: '', desks: [] }];
showWith(r, { cards: [card('ob-00000001', 'run', 2)], count: 1 }, null, floors);
r.office.ride(2);
r.step(40);
same(slates(frame(r)), [], 'the board drawn on floor 2');
r.office.ride(1);
r.step(40);
same(slates(frame(r)).length, 1, 'the board not back on the ground floor');
`, officePath(t))
}

// No random wall gets it: 'ownerboard' is in none of the wall's lists (WALL_CHOICES, STANDARD_WALL, the styles' walls,
// layout.go's wallChoices, the editor's drawer) and is written once in main.js, as OWNER_BOARD.KIND. It can't be
// brought onto a wall by the editor, on the ground floor or any other.
func TestTheOwnerBoardIsInNoListOfTheWallsChoices(t *testing.T) {
	src := mainSource(t)
	if slices.Contains(wallChoices, "ownerboard") {
		t.Error("layout.go's wallChoices has the owner board")
	}
	for _, list := range []string{"const WALL_CHOICES = [", "const STANDARD_WALL = ["} {
		at := strings.Index(src, list)
		if at < 0 {
			t.Fatalf("%s is gone from main.js: update this test", list)
		}
		if strings.Contains(src[at:at+strings.Index(src[at:], "];")], "ownerboard") {
			t.Errorf("%s has the owner board", list)
		}
	}
	data, err := os.ReadDir("../Resources/web/office/data")
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range data {
		table, err := os.ReadFile("../Resources/web/office/data/" + file.Name())
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(table), "ownerboard") {
			t.Errorf("data/%s names the owner board", file.Name())
		}
	}
	if n := strings.Count(src, "'ownerboard'"); n != 1 || !strings.Contains(ownerBoardBlock(t), "KIND: 'ownerboard',") {
		t.Errorf("'ownerboard' is written %d times in main.js, want once, as OWNER_BOARD.KIND", n)
	}
	runNode(t, ownerBoardRig(t)+`
need(!Object.hasOwn(window.AgentOffice.wallPieces, 'ownerboard'), 'the editor\'s drawer offers the owner board');
const r = rig(false, sessions());
showWith(r, { cards: [], count: 0 });
r.office.setArranging(true);
same(r.office.bring({ wall: 'ownerboard' }), null, 'the owner board brought onto the ground floor\'s wall');
r.office.arrangeFloor(1, '');
same(r.office.bring({ wall: 'ownerboard' }), null, 'the owner board brought onto 2F\'s wall');
`, officePath(t))
}

// Where it hangs, on the ground floor alone, in each shape (OB-CONTRACT §4 as rewritten after RTOB2): a kept place on
// a stretch as it is; else the middle of the widest free stretch it fits (38 + 4); else an end of a stretch, by the
// elevator first, as the wall's five places fill it in every style. It's never over a fixture; what it comes over
// waits off the wall, and nothing is taken out of the list. Arrange moves it and can't take it off the wall.
func TestTheOwnerBoardHangsOnTheGroundFloorByItsRule(t *testing.T) {
	runNode(t, ownerBoardRig(t)+`
const r = rig(false, sessions());
const EMPTY = { cards: [], count: 0 };
const widths = window.AgentOffice.wallPieces;
// Clear of every piece still on the wall, and of the elevator: the back wall's first stretch ends at 169
const clearOfAll = (what) => {
  const board = boardOf(r);
  need(board, what + ': not hung');
  for (const p of r.office.hung()) {
    if (p.kind === 'ownerboard' || p.away || p.kind === 'bare') continue;
    need(Math.abs(p.x - board.x) >= 21 + widths[p.kind].w / 2, what + ': over ' + p.kind + '@' + p.x + ' at ' + board.x);
  }
  need(board.x - 21 >= 24 && (board.x + 21 <= 169 || board.x - 21 >= 225), what + ': over a fixture at ' + board.x);
  return board.x;
};
const away = () => r.office.hung().filter((p) => p.away).map((p) => p.kind + '@' + p.x);
const wallNow = () => r.office.hung().map((p) => p.kind + '@' + p.x);

// The room as it comes: its five places fill the back wall, so it hangs by the elevator, the two there off the wall
showWith(r, EMPTY);
same(clearOfAll('as the room comes'), 148, 'where it hangs as the room comes');
same(away(), ['pinboard@124', 'window@151'], 'what went off the wall for it');
// A wall with room: the middle of the widest free stretch, nothing off the wall
showWith(r, EMPTY, { plan: { hung: { wide: [{ kind: 'window', x: 42 }] } } });
same(clearOfAll('a wall with room'), 115, 'the middle of the widest stretch, 60 to 169');
same(away(), [], 'pieces off a wall with room');
// A full wall with a poster: by the elevator, and the poster is still there, every piece at its own x
showWith(r, EMPTY, { wall: ['window', 'whiteboard', 'poster', 'pinboard', 'window'] });
same(clearOfAll('a wall with a poster'), 148, 'a full wall with a poster');
same(wallNow(), ['window@42', 'whiteboard@69', 'poster@97', 'pinboard@124', 'window@151', 'ownerboard@148'], 'the wall with a poster');
// Where Arrange put it, as the layout keeps it, as it is: what it comes over waits off the wall
showWith(r, EMPTY, { plan: { hung: { wide: [{ kind: 'window', x: 42 }, { kind: 'ownerboard', x: 140 }] } } });
same(clearOfAll('where it was put'), 140, 'where it was put');
showWith(r, EMPTY, { plan: { hung: { wide: [{ kind: 'window', x: 42 }, { kind: 'whiteboard', x: 69 }, { kind: 'ownerboard', x: 60 }] } } });
same(clearOfAll('kept over two pieces'), 60, 'a kept place over two pieces');
same(away(), ['window@42', 'whiteboard@69'], 'what waits off the wall under a kept place');
// Put over the elevator, it hangs as near there as a stretch has room
showWith(r, EMPTY, { plan: { hung: { wide: [{ kind: 'ownerboard', x: 185 }] } } });
same(clearOfAll('put over the elevator'), 148, 'as near the elevator as a stretch has room');
// Upright, as on a phone: the same rule, the counter and the water cooler kept clear of
r.canvas.width = 448; r.canvas.height = 744;
r.step(3);
showWith(r, EMPTY);
same(clearOfAll('upright'), 148, 'where it hangs upright');

// Arrange moves it along the wall; taking it off the wall does nothing
r.canvas.width = 640; r.canvas.height = 360;
r.step(3);
r.office.setArranging(true);
showWith(r, EMPTY, { plan: { hung: { wide: [{ kind: 'window', x: 42 }] } } });
const part = () => 'hung:' + r.office.hung().findIndex((p) => p.kind === 'ownerboard');
r.office.arrange(part(), { x: 100 });
same(boardOf(r).x, 100, 'moved along the wall');
r.office.arrange(part(), { remove: true });
same(boardOf(r) && boardOf(r).x, 100, 'taken off the wall by Arrange');
r.office.arrange(part(), { off: true });
same(boardOf(r) && boardOf(r).x, 100, 'put away by Arrange');
`, officePath(t))
}

// The board never takes the owner's pieces off their wall (RTOB2 B2, N1): what Arrange writes is the owner's wall, each
// piece's own entry at its own x, the poster the board hangs over among them, and the board's own place. A place
// Arrange gave the board stays put when another piece moves, and after the layout is read again. Lo-fi as it comes
// keeps its fifth piece.
func TestTheOwnerBoardNeverTakesAPieceOffTheOwnersWall(t *testing.T) {
	runNode(t, ownerBoardRig(t)+`
const EMPTY = { cards: [], count: 0 };
const arrangedRig = () => rig(false, sessions(), false, null, false, (calls) => ({ arranged: (plan) => calls.push(['arranged', structuredClone(plan)]) }));
const written = (r) => r.calls.filter((c) => c[0] === 'arranged').pop()[1].hung.wide.map((p) => p.kind + '@' + p.x);
const index = (r, kind) => 'hung:' + r.office.hung().findIndex((p) => p.kind === kind);
const POSTER_WALL = { wall: ['window', 'whiteboard', 'poster', 'pinboard', 'window'] };

// A wall with a poster, one Arrange move of another piece: the poster is written at its x, and so is the board
let r = arrangedRig();
r.office.setArranging(true);
showWith(r, EMPTY, POSTER_WALL);
r.office.arrange(index(r, 'whiteboard'), { x: 237 });
const wall = written(r);
need(wall.includes('poster@97'), 'the poster left the written wall: ' + JSON.stringify(wall));
need(wall.includes('pinboard@124') && wall.includes('window@151'), 'a piece under the board left the written wall: ' + JSON.stringify(wall));
need(wall.includes('whiteboard@237') && wall.includes('ownerboard@148'), 'the move or the board\'s place: ' + JSON.stringify(wall));
// Read again, without the board (an older app, the screen saver): every piece is there
const plan = r.calls.filter((c) => c[0] === 'arranged').pop()[1];
showWith(r, null, { ...POSTER_WALL, plan });
same(r.office.hung().filter((p) => !p.away).map((p) => p.kind + '@' + p.x), ['window@42', 'whiteboard@237', 'poster@97', 'pinboard@124', 'window@151'], 'the wall without the board');

// The board moved in Arrange stays where it was put when another piece moves, and after the layout is read again
r = arrangedRig();
r.office.setArranging(true);
showWith(r, EMPTY);
r.office.arrange(index(r, 'ownerboard'), { x: 60 });
same(boardOf(r).x, 60, 'the board where it was put');
r.office.arrange(index(r, 'window'), { x: 237 });
same(boardOf(r).x, 60, 'the board after another piece moved');
const kept = r.calls.filter((c) => c[0] === 'arranged').pop()[1];
need(written(r).includes('ownerboard@60'), 'the board\'s place left the written wall: ' + JSON.stringify(written(r)));
const again = rig(false, sessions());
showWith(again, EMPTY, { plan: kept });
same(boardOf(again).x, 60, 'the board after the layout was read again');

// Lo-fi as it comes: its fifth piece waits under the board and is written back
r = arrangedRig();
r.office.setArranging(true);
showWith(r, EMPTY, { preset: 'lofi' });
need(r.office.hung().some((p) => p.kind === 'plant'), 'Lo-fi\'s plant is gone from its wall: ' + JSON.stringify(r.office.hung()));
r.office.arrange('hung:0', { x: r.office.hung()[0].x });
need(written(r).some((p) => p.startsWith('plant@')), 'Lo-fi\'s plant left the written wall: ' + JSON.stringify(written(r)));
`, officePath(t))
}

// Upright, the board hangs clear of the counter and the water cooler of the room being shown, not the room before it
// (RTOB2 N2): a room with the counter moved along the lounge's wall, then one with it where it comes.
func TestTheOwnerBoardHangsClearOfTheCounterOfTheRoomBeingShown(t *testing.T) {
	runNode(t, ownerBoardRig(t)+`
const EMPTY = { cards: [], count: 0 };
const r = rig(false, sessions());
r.canvas.width = 448; r.canvas.height = 744;
r.step(3);
// The counter 30 to the left frees the lounge's wall past it: the board goes there
showWith(r, EMPTY, { plan: { tall: { wall: { x: -30 } } } });
const first = boardOf(r).x;
need(first > 224, 'with the counter moved, the board isn\'t on the lounge\'s wall: ' + first);
// The counter where it comes (from 240 to 323 along the wall's line, upright): the board is clear of it
showWith(r, EMPTY, { plan: { tall: { window: { x: -50 } } } });
const x = boardOf(r).x;
need(x + 21 <= 239 || x - 21 >= 324, 'the board at ' + x + ' is over the counter where it comes');
const fresh = rig(false, sessions());
fresh.canvas.width = 448; fresh.canvas.height = 744;
fresh.step(3);
showWith(fresh, EMPTY, { plan: { tall: { window: { x: -50 } } } });
same(x, boardOf(fresh).x, 'the board, against where it hangs in that room shown first');
`, officePath(t))
}

// Setup's pictures of wall pieces and of people never show the owner board an office on the same page was shown
// (RTOB2 N3, RTOB2R1 O3): no slate and no amber strip in them, before or after.
func TestSetupsPicturesNeverShowTheOwnerBoard(t *testing.T) {
	runNode(t, ownerBoardRig(t)+`
// What of the board a picture has: its slate and its amber strip, as the room's art fills them
const STRIP = css(0xf2b84b);
const picture = (what) => {
  rects.length = 0;
  window.AgentOffice.preview(Object.assign(spare(), { ownerDocument: win.document }), what);
  need(rects.length > 50, 'no picture of ' + JSON.stringify(what));
  return rects.filter((x) => (x[0] === SLATE && x[3] === 38 && x[4] === 21) || (x[0] === STRIP && x[3] === 36 && x[4] === 1)).length;
};
// A person's picture, sitting and standing: what of the board its canvas was given, whatever its crop keeps
const person = (pose) => {
  rects.length = 0;
  window.AgentOffice.previewPerson(Object.assign(spare(), { ownerDocument: win.document }), { pose });
  need(rects.length > 50, 'no picture of a person ' + pose);
  return rects.filter((x) => (x[0] === SLATE && x[3] === 38 && x[4] === 21) || (x[0] === STRIP && x[3] === 36 && x[4] === 1)).length;
};
same([picture({ wall: 'poster' }), picture({ wall: 'window' })], [0, 0], 'the board in the pictures before any office was shown one');
same([person('sit'), person('stand')], [0, 0], 'the board in a person\'s pictures before any office was shown one');
const r = rig(false, sessions());
showWith(r, { cards: [card('ob-00000001', 'run', 2)], count: 1 });
same([picture({ wall: 'poster' }), picture({ wall: 'window' })], [0, 0], 'the board in the pictures after an office was shown one');
same([person('sit'), person('stand')], [0, 0], 'the board in a person\'s pictures after an office was shown one');
need(boardOf(r), 'the office lost its board to the pictures');
`, officePath(t))
}

// Warmer as it waits, by its age: under 1 h, from 1 h, from 6 h, from 12 h, in §4's colours and shades, on the wall as
// in the list; one whose time can't be read is new. Its age on its chip ("32 min", "13 h", "3 d" from 72 h), and the
// badge: none on an empty board, 1 to 9, then 9+.
func TestTheOwnerBoardsWarmthAndBadge(t *testing.T) {
	runNode(t, ownerBoardBlock(t)+`
const same = (got, want, what) => { if (JSON.stringify(got) !== JSON.stringify(want)) throw new Error(what + ': got ' + JSON.stringify(got) + ', want ' + JSON.stringify(want)); };
const H = 3600000, M = 60000;
const steps = [[0, [0xf2e9a0, 0xd2c77a]], [H - 1, [0xf2e9a0, 0xd2c77a]], [H, [0xf2c55b, 0xcfa23e]], [6 * H - 1, [0xf2c55b, 0xcfa23e]],
  [6 * H, [0xf2914a, 0xc97032]], [12 * H - 1, [0xf2914a, 0xc97032]], [12 * H, [0xe0574a, 0xb03c32]], [400 * H, [0xe0574a, 0xb03c32]],
  [NaN, [0xf2e9a0, 0xd2c77a]], [-H, [0xf2e9a0, 0xd2c77a]]];
for (const [ms, want] of steps) same(OWNER_BOARD.warmthOf(ms), want, 'the warmth at ' + ms + ' ms');
for (const [ms, want] of [[0, '1 min'], [32 * M + 5, '32 min'], [59 * M, '59 min'], [H, '1 h'], [13.6 * H, '13 h'], [72 * H - 1, '71 h'], [72 * H, '3 d'], [200 * H, '8 d']]) {
  same(OWNER_BOARD.ageOf(ms), want, 'the age at ' + ms + ' ms');
}
for (const [n, want] of [[0, ''], [1, '1'], [9, '9'], [10, '9+'], [12, '9+'], [50, '9+']]) same(OWNER_BOARD.badgeOf(n), want, 'the badge for ' + n);
`)
	runNode(t, ownerBoardRig(t)+`
const r = rig(false, sessions());
const board = { cards: [card('ob-00000001', 'run', 13), card('ob-00000002', 'look', 7), card('ob-00000003', 'sign', 2), card('ob-00000004', 'tidy', 0.5)], count: 4 };
showWith(r, board);
same(noteColours(frame(r)), [css(0xe0574a), css(0xf2914a), css(0xf2c55b), css(0xf2e9a0)], 'the notes\' colours, oldest first');
// Twelve cards: ten notes, the badge 9+
const twelve = Array.from({ length: 12 }, (_, k) => card('ob-1000000' + k.toString(16), 'other', 12 - k));
showWith(r, { cards: twelve, count: 12 });
same(noteColours(frame(r)).length, 10, 'notes on the wall for twelve cards');
// The badge, 11 wide for 9+, its digits white on red
const badge = frame(r).rects.filter((x) => x[0] === css(0xd4140b) && x[4] === 5);
same(badge.map((x) => x[3]), [11], 'the badge\'s width for 9+');
`, officePath(t))
}

// The board's words, as §4 and §5 give them, in English with straight quotes: no « », and "GM", never "General Manager".
func TestTheOwnerBoardsWords(t *testing.T) {
	block := ownerBoardBlock(t)
	for _, want := range []string{
		"TITLE: 'Waiting on you',",
		`FOOTER: "The GM adds a card when something waits on you, and takes it down when it's done. Employees ask the GM; only the GM pins a card.",`,
		"LABELS: { sign: 'signature', look: 'to look at', decide: 'decision', install: 'install', run: 'to run', write: 'to write',\n      'sign-in': 'sign-in', tidy: 'to tidy', other: 'other' },",
		"'Open the page'", "'Done'",
	} {
		if !strings.Contains(block, want) {
			t.Errorf("OWNER_BOARD doesn't say %q", want)
		}
	}
	deck, err := os.ReadFile("../Resources/web/deck.html")
	if err != nil {
		t.Fatal(err)
	}
	owner := regexp.MustCompile(`(?m)^.*(ownerDone|ownerOpen|ownerPaths|ownerSaid|OWNER_DONE|OWNER_OPEN|owner board).*$`).FindAllString(string(deck), -1)
	if len(owner) < 6 {
		t.Fatalf("deck.html's owner board lines are gone (%d): update this test", len(owner))
	}
	for _, text := range append(owner, block) {
		if strings.ContainsAny(text, "«»“”‘’") || strings.Contains(text, "General Manager") {
			t.Errorf("not in the house's words: %q", text)
		}
	}
	runNode(t, block+`
const same = (got, want, what) => { if (JSON.stringify(got) !== JSON.stringify(want)) throw new Error(what + ': got ' + JSON.stringify(got) + ', want ' + JSON.stringify(want)); };
same(OWNER_BOARD.wordsOf(1), '1 thing, oldest first. Your GM keeps this board.', 'one card');
same(OWNER_BOARD.wordsOf(9), '9 things, oldest first. Your GM keeps this board.', 'nine cards');
same(OWNER_BOARD.metaOf({ project: 'Tardi', kind: 'decide', source: 'board', by: 'gm' }), 'Tardi · decision', 'a card\'s line');
same(OWNER_BOARD.metaOf({ project: 'Tardi', kind: 'sign-in', source: 'file', by: 'ada' }), "Tardi · sign-in · from ada's list", 'a file card\'s line');
same(Object.keys(OWNER_BOARD.ICONS).sort(), Object.keys(OWNER_BOARD.LABELS).sort(), 'an icon for every kind');
same(OWNER_BOARD.ICONS.other, ['0000', '0000', '0110', '0110', '0000'], 'other\'s plain dot');
// A kind the board doesn't know is other; a card with no id is left out
const b = OWNER_BOARD.boardOf({ cards: [{ id: 'ob-1', kind: 'nonsense', title: 't', project: 'p', since: 'x' }, { kind: 'run' }], count: 9 });
same([b.cards.length, b.cards[0].kind, Number.isNaN(b.cards[0].since), b.count], [1, 'other', true, 9], 'a board read from the snapshot');
same(OWNER_BOARD.boardOf({}), null, 'a board without cards');
// The count: every card, past the snapshot's 50 too, never fewer than it carries, and none without cards
same(OWNER_BOARD.boardOf({ cards: [], count: 1e9 }).count, 0, 'the count of a board with no cards');
same(OWNER_BOARD.boardOf({ cards: [{ id: 'ob-1' }], count: 999 }).count, 999, 'a count past the snapshot\'s 50');
same(OWNER_BOARD.boardOf({ cards: [{ id: 'ob-1' }, { id: 'ob-2' }], count: 1 }).count, 2, 'a count under the cards\' number');
// The line names every card, and says when only the oldest are shown
same(OWNER_BOARD.wordsOf(110, 50), '110 things, oldest first (the 50 oldest are shown). Your GM keeps this board.', '110 cards, 50 shown');
same(OWNER_BOARD.wordsOf(2, 1), '2 things, oldest first (the oldest is shown). Your GM keeps this board.', 'two cards, one shown');
same(OWNER_BOARD.wordsOf(50, 50), '50 things, oldest first. Your GM keeps this board.', 'as many shown as there are');
// Off the Mac's window, a web page alone gets Open the page: https:// in lower case, and nothing else
for (const [page, web] of [['https://example.com/a', true], ['http://example.com/a', false], ['HTTPS://example.com', false], ['javascript:alert(1)', false],
  ['/Users/ada/notes.md', false], ['https://a b', false], ['file:///etc/hosts', false], [' https://x.y', false], ['https://x.y\njavascript:1', false]]) {
  same(OWNER_BOARD.isWeb(page), web, 'a web page: ' + JSON.stringify(page));
}
`)
}

// Card text is text: OWNER_BOARD writes no HTML (no innerHTML, outerHTML, insertAdjacentHTML, document.write or parser),
// and a card whose words look like HTML reaches the page as those words, its own elements never made. The list opens
// from a note with its card open, Done takes the card down at once and comes back only on a no, a file page's button
// shows only where the page opens files, and a tap on the room closes the list.
func TestTheOwnerBoardsCardTextIsNeverHTML(t *testing.T) {
	block := ownerBoardBlock(t)
	for _, never := range []string{"innerHTML", "outerHTML", "insertAdjacentHTML", "document.write", "DOMParser", "createContextualFragment", "srcdoc"} {
		if strings.Contains(block, never) {
			t.Errorf("OWNER_BOARD writes HTML: %s", never)
		}
	}
	runNode(t, ownerBoardRig(t)+`
(async () => {
  const HTML = '<img src=x onerror=alert(1)>';
  let doneSays = true;
  const r = rig(false, sessions(), false, null, false, (calls) => ({
    ownerDone: async (id) => { calls.push(['done', id]); return doneSays; },
    ownerOpen: (id, page) => calls.push(['openPage', id, page]),
  }));
  showWith(r, { cards: [card('ob-00000001', 'decide', 13, { title: HTML, detail: HTML + '\nsecond line', page: '/Users/ada/notes.md' }),
    card('ob-00000002', 'look', 2, { page: 'https://example.com/a' })], count: 2 });
  const board = boardOf(r);
  // A tap on the first note: the list, with its card open
  r.click((board.x - 20 + 2 + 3) * 2, (9 + 3 + 4) * 2);
  r.step(2);
  const panel = withClass('ob-panel')[0];
  need(panel, 'no list after a tap on a note');
  same(withClass('ob-name').map((el) => el.textContent), [HTML, 'Title ob-00000002'], 'the cards\' titles');
  same(withClass('ob-detail').map((el) => el.textContent), [HTML + '\nsecond line'], 'the open card\'s detail');
  need(!made.some((el) => el.tagName === 'IMG'), 'an element made from a card\'s words');
  same(withClass('ob-words')[0].textContent, '2 things, oldest first. Your GM keeps this board.', 'the line under the title');
  // A file page and no ownerPaths: no Open the page
  same(withClass('ob-key').map((el) => el.textContent), ['Done'], 'the open file card\'s buttons where files don\'t open');
  // The second card opened from its row: its web page opens
  withClass('ob-line')[1].dispatch('click');
  r.step(2);
  same(withClass('ob-key').map((el) => el.textContent), ['Open the page', 'Done'], 'the open web card\'s buttons');
  withClass('ob-key')[0].dispatch('click');
  same(r.calls.filter((c) => c[0] === 'openPage'), [['openPage', 'ob-00000002', 'https://example.com/a']], 'what Open the page asked');
  // Done: gone at once, from the list and the wall
  withClass('ob-done')[0].dispatch('click');
  r.step(2);
  same(r.calls.filter((c) => c[0] === 'done').map((c) => c[1]), ['ob-00000002'], 'what Done sent');
  same(withClass('ob-name').length, 1, 'cards in the list after Done');
  same(noteColours(frame(r)).length, 1, 'notes on the wall after Done');
  // A no from the computer brings it back
  doneSays = false;
  withClass('ob-line')[0].dispatch('click');
  r.step(2);
  withClass('ob-done')[0].dispatch('click');
  r.step(1);
  same(withClass('ob-name').length, 0, 'the card not gone at once');
  await settle();
  r.step(2);
  same(withClass('ob-name').length, 1, 'the card not back after a no');
  // A tap on the room, away from the board, closes the list
  r.click(600, 300);
  r.step(2);
  same(withClass('ob-panel').length, 0, 'the list still open after a tap on the room');
})().catch((e) => { console.error(e); process.exit(1); });
`, officePath(t))
}

// deck.html gives the office its two calls, run as deck.html has them against a stand-in fetch (RTOB2 B1): Done is
// POST /owner/done with the card's id in the signed address and no body; Open the page is POST /owner/open the same
// way in the computer's own window, a tab of its own for an https:// page elsewhere, and nothing for any other page;
// the screen saver gets neither. The office calls them, and nothing else.
func TestTheDeckWiresTheOwnerBoardsTwoCalls(t *testing.T) {
	deck, err := os.ReadFile("../Resources/web/deck.html")
	if err != nil {
		t.Fatal(err)
	}
	page := string(deck)
	piece := func(from, to string) string {
		at := strings.Index(page, from)
		if at < 0 {
			t.Fatalf("deck.html lost %q: update this test", from)
		}
		end := strings.Index(page[at:], to)
		if end < 0 {
			t.Fatalf("deck.html's %q has no end: update this test", from)
		}
		return page[at : at+end+len(to)]
	}
	// The calls from the line that gives them, whatever it says of the screen saver, to their end
	done := strings.Index(page, "\n      async ownerDone(id) {")
	if done < 0 {
		t.Fatal("deck.html lost ownerDone: update this test")
	}
	from := strings.LastIndex(page[:done], "\n") + 1
	calls := page[from : done+strings.Index(page[done:], "\n    }),\n")+len("\n    }),\n")]
	at := strings.Index(page, "AgentOffice.create($('office-canvas'), {")
	if at < 0 || !strings.Contains(page[at:at+strings.Index(page[at:], "\n  });\n")], calls) {
		t.Error("ownerDone and ownerOpen are not among the office's calls")
	}
	script := `
const same = (got, want, what) => { if (JSON.stringify(got) !== JSON.stringify(want)) throw new Error(what + ': got ' + JSON.stringify(got) + ', want ' + JSON.stringify(want)); };
const preview = false, signed = null, token = 'k', NO_ANSWER = 'no answer';
const sent = [], opened = [], flashed = [];
let answer = { ok: true, status: 200, text: async () => '' };
const fetch = async (url, init) => { sent.push([init.method, url, init.body === undefined ? null : init.body]); return answer; };
const tick = () => {}, flash = (text) => flashed.push(text), unpaired = () => {};
const window = { open: (...args) => opened.push(args) };
` + piece("  function address(method, pathname", "\n  }\n") + piece("  async function signedFetch(", "\n  }\n") +
		piece("  function post(pathname", "\n  }\n") + piece("  const OWNER_DONE = ", ";\n") + piece("  async function ownerSaid(", "\n  }\n") + `
const onFor = (saver, bare, ownWindow) => ({
` + calls + `
});
(async () => {
  // The Mac's own window: both through the computer, each id in the address, no body
  let on = onFor(false, true, true);
  same(await on.ownerDone('ob-0000abcd'), true, 'Done said');
  same(await on.ownerOpen('ob-0000abcd', '/Users/ada/notes.md'), true, 'Open said');
  same(sent, [['POST', '/owner/done?t=k&id=ob-0000abcd', null], ['POST', '/owner/open?t=k&id=ob-0000abcd', null]], 'what the Mac window sent');
  same(on.ownerPaths, true, 'files open in the Mac window');
  // Another computer's own window: a web page through the computer too, and no file
  sent.length = 0;
  on = onFor(false, false, true);
  await on.ownerOpen('ob-00000002', 'https://example.com/a');
  same([sent, opened, on.ownerPaths], [[['POST', '/owner/open?t=k&id=ob-00000002', null]], [], false], 'the computer\'s own window');
  // A phone: Done the same, a web page in a tab of its own, anything else nothing
  sent.length = 0;
  on = onFor(false, false, false);
  await on.ownerDone('ob-00000003');
  await on.ownerOpen('ob-00000003', 'https://example.com/a');
  await on.ownerOpen('ob-00000003', 'http://example.com/a');
  await on.ownerOpen('ob-00000003', '/Users/ada/notes.md');
  same(sent, [['POST', '/owner/done?t=k&id=ob-00000003', null]], 'what a phone sent');
  same(opened, [['https://example.com/a', '_blank', 'noopener,noreferrer']], 'what a phone opened');
  // A refusal is said on the status line, and Done says it didn't go
  answer = { ok: false, status: 404, text: async () => 'That card is gone.' };
  same(await on.ownerDone('ob-00000004'), false, 'Done refused');
  same(flashed, ['That card is gone.'], 'the refusal said');
  // The screen saver: neither
  on = onFor(true, false, false);
  same([typeof on.ownerDone, typeof on.ownerOpen, typeof on.ownerPaths], ['undefined', 'undefined', 'undefined'], 'the screen saver\'s calls');
})().catch((e) => { console.error(e); process.exit(1); });
`
	runNode(t, script)
	src := mainSource(t)
	for _, want := range []string{"on.ownerDone(id)", "on.ownerOpen?.(card.id, card.page)", "on.ownerPaths === true"} {
		if !strings.Contains(src, want) {
			t.Errorf("the office doesn't call %s", want)
		}
	}
}

// The list's keys and clicks: Done twice sends one Done (RTOB2 N4); a click on a line puts the keyboard back on it
// once the rows are drawn again; with the list open, a tap on the elevator closes the list first; Esc closes it, and
// the Mac's window is told Esc is the page's while it's open, and its own again once it's closed.
func TestTheOwnerBoardsListKeysAndClicks(t *testing.T) {
	runNode(t, ownerBoardRig(t)+`
win.document.addEventListener = (type, f) => (docListeners[type] = docListeners[type] || []).push(f);
const said = [];
win.webkit = { messageHandlers: { officeEscape: { postMessage: (open) => said.push(open) } } };
const r = rig(false, sessions(), false, null, false, (calls) => ({ ownerDone: async (id) => { calls.push(['done', id]); return true; } }));
showWith(r, { cards: [card('ob-00000001', 'run', 13), card('ob-00000002', 'look', 2), card('ob-00000003', 'sign', 1)], count: 3 });
const openList = () => {
  const board = boardOf(r);
  r.click((board.x - 20 + 2 + 3) * 2, (9 + 3 + 4) * 2);
  r.step(2);
  need(withClass('ob-panel').length === 1, 'no list after a tap on a note');
};
const key = (name) => {
  const ev = { key: name, target: r.canvas, altKey: false, ctrlKey: false, metaKey: false, preventDefault() { ev.handled = true; } };
  (docListeners.keydown || []).forEach((f) => f(ev));
  return ev;
};
openList();
same(said[said.length - 1], true, 'the Mac\'s window told the list is open');
// The keyboard back on the line clicked, once the rows are drawn again
withClass('ob-line')[1].dispatch('click');
need(focused === withClass('ob-line')[1], 'the keyboard isn\'t on the line clicked after the redraw');
// Done twice before a frame: one Done
const done = withClass('ob-done')[0];
done.dispatch('click');
done.dispatch('click');
r.step(2);
same(r.calls.filter((c) => c[0] === 'done').map((c) => c[1]), ['ob-00000002'], 'what two clicks on Done sent');
// Esc closes it, handled, and the window is told Esc is its own again
need(key('Escape').handled, 'the Esc that closed the list was left unhandled');
r.step(2);
same(withClass('ob-panel').length, 0, 'the list after Esc');
same(said[said.length - 1], false, 'the Mac\'s window told the list is closed');
// With the list open, a tap on the elevator closes the list first
openList();
r.click(192 * 2, 27 * 2);
r.step(1);
same(withClass('ob-panel').length, 0, 'the list after a tap on the elevator');
`, officePath(t))
}

// The open list is drawn again only when the board changed (RTOB2R1 N1): ten snapshots of the same board, news of the
// agents alone, leave its rows and the keyboard on a line as they are; a snapshot that adds a card draws it once, the
// keyboard still on that card's line. Done takes the card from the list at once, before any frame; Done again on it
// leaves the keyboard where it went (RTOB2R1 O4, O7).
func TestTheOwnerBoardsListIsDrawnAgainOnlyWhenTheBoardChanges(t *testing.T) {
	runNode(t, ownerBoardRig(t)+`
// The page's clock held mid-minute, so the ages on the chips don't turn over while the row runs
const HELD = Math.floor(Date.now() / 60000) * 60000 + 30000;
Date.now = () => HELD;
Object.defineProperty(win.document, 'activeElement', { get: () => focused, configurable: true });
const r = rig(false, sessions(), false, null, false, (calls) => ({ ownerDone: async (id) => { calls.push(['done', id]); return true; } }));
const cards = [card('ob-00000001', 'run', 13), card('ob-00000002', 'look', 2), card('ob-00000003', 'sign', 1)];
const board = { cards, count: 3 };
showWith(r, board);
const at = boardOf(r);
r.click((at.x - 20 + 2 + 3) * 2, (9 + 3 + 4) * 2);
r.step(2);
const rows = withClass('ob-rows')[0];
need(rows, 'no list after a tap on a note');
let drawn = 0;
const draw = rows.replaceChildren;
rows.replaceChildren = function (...kids) { drawn += 1; return draw.apply(this, kids); };
// The keyboard on the second card's line
withClass('ob-line')[1].dispatch('click');
drawn = 0;
const line = withClass('ob-line')[1];
need(focused === line, 'the keyboard isn\'t on the line clicked');
// Ten snapshots of the same board, each a new object as the page reads it: no redraw
for (let i = 0; i < 10; i++) showWith(r, structuredClone(board));
same(drawn, 0, 'the rows drawn again by snapshots of the same board');
need(focused === line && withClass('ob-line')[1] === line, 'the keyboard\'s line is gone after snapshots of the same board');
// A snapshot adding a card: drawn once, the keyboard on the same card's new line
showWith(r, { cards: [...cards, card('ob-00000004', 'tidy', 0.5)], count: 4 });
same(drawn, 1, 'the rows drawn for a snapshot adding a card');
same(withClass('ob-name').length, 4, 'the cards listed after one was added');
need(focused === withClass('ob-line')[1] && focused !== line, 'the keyboard isn\'t on the second card\'s line after the redraw');
// Done on the open card: gone from the list at once, before a frame
const done = withClass('ob-done')[0];
done.dispatch('click');
same(withClass('ob-name').length, 3, 'the cards listed right after Done, before a frame');
// Done again on it, the keyboard gone to the close button meanwhile: it stays there through the next redraw
withClass('ob-x')[0].focus();
done.dispatch('click');
showWith(r, { cards: [...cards, card('ob-00000005', 'write', 0.2)], count: 4 });
same(r.calls.filter((c) => c[0] === 'done').map((c) => c[1]), ['ob-00000002'], 'what Done sent');
need(focused === withClass('ob-x')[0], 'the keyboard taken from the close button by a Done asked already');
`, officePath(t))
}

// The pieces waiting under the board keep their room on the wall (RTOB2R1 N2): with the board over two pieces, one
// hung from the drawer, one carried next to the board and one moved there land clear of them, so with the board moved
// off, and with no board at all, no two pieces on the wall are closer than their half widths. So it stays after a
// save and a load through Go's layout.
func TestTheOwnerBoardLeavesRoomForThePiecesUnderIt(t *testing.T) {
	plans := filepath.Join(t.TempDir(), "plan.json")
	clear := ownerBoardWall + `
// Every two pieces on the wall closer than their half widths, but for two both where the wall's five places put them
// as it comes: there, the pinboard at 124 and the window at 151 are 27 apart, one under their half widths
const COMES = ['window@42', 'whiteboard@69', 'poster@97', 'pinboard@124', 'window@151'];
const clashes = (r) => {
  const on = shown(r), out = [], name = (p) => p.kind + '@' + p.x;
  on.forEach((a, i) => on.slice(i + 1).forEach((b) => {
    if (Math.abs(a.x - b.x) < (W(a.kind) + W(b.kind)) / 2 && !(COMES.includes(name(a)) && COMES.includes(name(b)))) out.push(name(a) + ' ' + name(b));
  }));
  return out;
};
`
	runNode(t, ownerBoardRig(t)+clear+`
const r = arrangedRig();
r.office.setArranging(true);
showWith(r, EMPTY, POSTER_WALL);
const under = () => r.office.hung().filter((p) => p.under).map((p) => p.kind + '@' + p.x);
same(under(), ['pinboard@124', 'window@151'], 'what waits under the board');
// One from the drawer, where it fits best
const plant = r.office.bring({ wall: 'plant' });
need(plant, 'no room for a plant');
// One carried along the wall to the board's left edge: the others make way round the board and what's under it
const from = r.office.hung()[Number(index(r, 'whiteboard').slice(5))].x;
r.send('pointerdown', from * 2, 20 * 2);
for (let x = from; x <= 128; x += 4) r.send('pointermove', x * 2, 20 * 2);
r.send('pointerup', 128 * 2, 20 * 2);
need(r.office.hung().find((p) => p.kind === 'whiteboard').x !== from, 'the whiteboard wasn\'t carried');
// One moved next to the board's right edge
r.office.arrange(index(r, 'poster'), { x: 175 });
same(under(), ['pinboard@124', 'window@151'], 'what waits under the board after the moves');
same(clashes(r), [], 'pieces on top of each other with the board up');
// The board moved off them, to the wall's left end: they come back, clear of what was hung, carried and moved
r.office.arrange(index(r, 'ownerboard'), { x: 60 });
same(boardOf(r).x, 60, 'the board moved off');
need(shown(r).some((p) => p.kind === 'pinboard') && shown(r).some((p) => p.kind === 'window' && p.x === 151), 'the pieces under the board not back: ' + JSON.stringify(shown(r)));
same(clashes(r), [], 'pieces on top of each other with the board moved off');
const plan = r.calls.filter((c) => c[0] === 'arranged').pop()[1];
showWith(r, null, { ...POSTER_WALL, plan });
same(clashes(r), [], 'pieces on top of each other with no board');
fs.writeFileSync(process.argv[2], JSON.stringify({ plan }));
`, officePath(t), plans)
	// Saved and read again through the layout, then shown with the board where it was put, and with none
	var room Room
	if err := json.Unmarshal(must(os.ReadFile(plans)), &room); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(plans, must(json.Marshal(room)), 0o600); err != nil {
		t.Fatal(err)
	}
	runNode(t, ownerBoardRig(t)+clear+`
const room = JSON.parse(fs.readFileSync(process.argv[2], 'utf8'));
const r = rig(false, sessions());
showWith(r, EMPTY, { ...POSTER_WALL, plan: room.plan });
same(boardOf(r).x, room.plan.hung.wide.find((p) => p.kind === 'ownerboard').x, 'the board after a save and a load');
same(clashes(r), [], 'pieces on top of each other after a save and a load, with the board');
showWith(r, null, { ...POSTER_WALL, plan: room.plan });
same(clashes(r), [], 'pieces on top of each other after a save and a load, with no board');
same(shown(r).length, 6, 'pieces on the wall after a save and a load');
`, officePath(t), plans)
}

// ownerBoardWall is what the rows about the wall round the board share: an empty board, Classic's wall with the poster,
// each piece's width, the pieces on the wall, a rig that keeps what Arrange writes, and a piece's part by its kind.
const ownerBoardWall = `
const EMPTY = { cards: [], count: 0 };
const POSTER_WALL = { wall: ['window', 'whiteboard', 'poster', 'pinboard', 'window'] };
const W = (kind) => (kind === 'ownerboard' ? 42 : window.AgentOffice.wallPieces[kind].w);
const shown = (r) => r.office.hung().filter((p) => !p.away && p.kind !== 'bare');
const arrangedRig = () => rig(false, sessions(), false, null, false, (calls) => ({ arranged: (plan) => calls.push(['arranged', structuredClone(plan)]) }));
const index = (r, kind) => 'hung:' + r.office.hung().findIndex((p) => p.kind === kind && !p.away);
`

// ownerBoardCarries is what the carry rows add: the owner's pieces, those on the wall or waiting under the board and
// those off it for now, every two closer than their half widths, and a piece carried by pointer straight to `x`. Each
// carry is worked out from where the pieces were as it was picked up, so the steps between don't change where it lands.
const ownerBoardCarries = ownerBoardWall + `
const name = (p) => p.kind + '@' + p.x;
const owners = (r) => r.office.hung().filter((p) => p.kind !== 'ownerboard' && p.kind !== 'bare');
const waiting = (r) => owners(r).filter((p) => !p.away || p.under);
const off = (r) => owners(r).filter((p) => p.away && !p.under).map(name);
const pairs = (pieces) => pieces.flatMap((a, i) => pieces.slice(i + 1)
  .filter((b) => Math.abs(a.x - b.x) < (W(a.kind) + W(b.kind)) / 2).map((b) => name(a) + ' ' + name(b)));
const carry = (r, part, x) => {
  need(part, 'nothing to carry to ' + x);
  const from = r.office.hung()[Number(part.slice(5))].x;
  r.send('pointerdown', from * 2, 40);
  r.send('pointermove', (from + (x < from ? -4 : 4)) * 2, 40);
  r.send('pointermove', x * 2, 40);
  r.send('pointerup', x * 2, 40);
};
// No pair closer than the wall as it came had them, and none of the owner's pieces newly off the wall
const keeps = (r, comes, what) => {
  same(pairs(waiting(r)).filter((p) => !comes.pairs.includes(p)), [], 'pieces closer than their half widths ' + what);
  same(off(r).filter((p) => !comes.off.includes(p)), [], 'the owner\'s pieces pushed off the wall ' + what);
};
`

// A stretch the board shortens takes a carried piece only with room for it (RTOB2R2 N1, O1): carried or pushed, no
// piece lands on those waiting under the board. With the board up, moved off, gone, and after a save and a load
// through Go's layout, no two of the owner's pieces are closer than the wall as it came had them, and none is pushed
// off it. Left of the board by the rule: a shelf from the drawer carried to 100 and a plant to 24, and on a wall of its
// own, a clock 13 wide to 113, which that stretch has room for to the half pixel. Right of the board moved to 100,
// with the pinboard under it out to 134 past its edge: the window at 151 carried left to 120. In the style whose
// stretch left of the board is too full as it comes, the whiteboard carried left in it goes on the nearest with room;
// in the one with room for a window on no stretch, the window carried past the board stays where it was picked up.
func TestACarriedPieceNeverLandsOnWhatWaitsUnderTheOwnerBoard(t *testing.T) {
	dir := t.TempDir()
	left, clock, right := filepath.Join(dir, "left.json"), filepath.Join(dir, "clock.json"), filepath.Join(dir, "right.json")
	comes := ownerBoardCarries + `
const first = rig(false, sessions());
showWith(first, null, POSTER_WALL);
const COMES = { pairs: pairs(waiting(first)), off: off(first) };
same(COMES, { pairs: ['window@42 whiteboard@69', 'pinboard@124 window@151'], off: [] }, 'the wall as it comes');
const under = (r) => r.office.hung().filter((p) => p.under).map(name);
const written = (r) => r.calls.filter((c) => c[0] === 'arranged').pop()[1];
`
	runNode(t, ownerBoardRig(t)+comes+`
same(W('bttfsaveclock'), 13, 'the clock\'s width');
// The drawer has room on the wall for the shelf and the plant, or for the clock: the clock has a wall of its own
for (const [file, carries] of [[process.argv[2], [['shelf', 100], ['plant', 24]]], [process.argv[3], [['bttfsaveclock', 113]]]]) {
  const r = arrangedRig(), what = carries.map(([piece, x]) => piece + ' carried to ' + x).join(', ');
  r.office.setArranging(true);
  showWith(r, EMPTY, POSTER_WALL);
  same(under(r), ['pinboard@124', 'window@151'], 'what waits under the board');
  for (const [piece, x] of carries) carry(r, r.office.bring({ wall: piece }), x);
  same(owners(r).length, 5 + carries.length, 'the owner\'s pieces, ' + what);
  keeps(r, COMES, what);
  fs.writeFileSync(file, JSON.stringify({ plan: written(r) }));
  r.office.arrange(index(r, 'ownerboard'), { x: 60 });
  same(boardOf(r).x, 60, 'the board moved off');
  keeps(r, COMES, what + ', the board moved off');
  showWith(r, null, { ...POSTER_WALL, plan: written(r) });
  keeps(r, COMES, what + ', with no board');
}

const s = arrangedRig();
s.office.setArranging(true);
showWith(s, EMPTY, POSTER_WALL);
s.office.arrange(index(s, 'ownerboard'), { x: 100 });
same(under(s), ['whiteboard@69', 'poster@97', 'pinboard@124'], 'what waits under the board at 100');
carry(s, 'hung:' + s.office.hung().findIndex((p) => p.kind === 'window' && p.x === 151), 120);
same(owners(s).filter((p) => p.kind === 'window').map(name), ['window@42', 'window@151'], 'the windows, one carried onto the pinboard past the board\'s edge');
keeps(s, COMES, 'right of the board');
fs.writeFileSync(process.argv[4], JSON.stringify({ plan: written(s) }));
s.office.arrange(index(s, 'ownerboard'), { x: 60 });
same(boardOf(s).x, 60, 'the board moved off the pinboard');
keeps(s, COMES, 'right of the board, the board moved off');
showWith(s, null, { ...POSTER_WALL, plan: written(s) });
keeps(s, COMES, 'right of the board, with no board');

const y = arrangedRig();
showWith(y, null, { preset: 'yours' });
const YOURS = { pairs: pairs(waiting(y)), off: off(y) };
y.office.setArranging(true);
showWith(y, EMPTY, { preset: 'yours' });
carry(y, index(y, 'whiteboard'), 60);
same(owners(y).map(name), ['window@42', 'whiteboard@237', 'window@97', 'pinboard@124', 'window@151'], 'the whiteboard carried left on a stretch too full for it');
keeps(y, YOURS, 'the whiteboard carried left');
showWith(y, null, { preset: 'yours', plan: written(y) });
keeps(y, YOURS, 'the whiteboard carried left, with no board');

const n = arrangedRig();
n.office.setArranging(true);
showWith(n, EMPTY, { preset: 'neoncity' });
same([boardOf(n).x, under(n)], [45, ['neonsign@69']], 'the board in the style with the neon sign');
const NEON = ['rainwindow@150', 'neonsign@69', 'rainwindow@97', 'neon@124', 'rainwindow@151'];
same(owners(n).map(name), NEON, 'the wall with the neon sign');
carry(n, index(n, 'rainwindow'), 12);
same(owners(n).map(name), NEON, 'the window carried past the board, with room for it on no stretch');
`, officePath(t), left, clock, right)
	// Each wall saved and read again through the layout, then shown with the board where it was, and with none
	for _, plans := range []string{left, clock, right} {
		var room Room
		if err := json.Unmarshal(must(os.ReadFile(plans)), &room); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(plans, must(json.Marshal(room)), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	runNode(t, ownerBoardRig(t)+comes+`
for (const file of process.argv.slice(2)) {
  const { plan } = JSON.parse(fs.readFileSync(file, 'utf8'));
  const r = rig(false, sessions());
  showWith(r, EMPTY, { ...POSTER_WALL, plan });
  same(boardOf(r).x, plan.hung.wide.find((p) => p.kind === 'ownerboard').x, 'the board after a save and a load');
  keeps(r, COMES, 'after a save and a load, with the board');
  showWith(r, null, { ...POSTER_WALL, plan });
  keeps(r, COMES, 'after a save and a load, with no board');
}
`, officePath(t), left, clock, right)
}

// RTOB2R2's sweep: on three walls, a piece from the drawer carried to every 4 px from 20 to 300, with the board where
// the rule hangs it. No two of the owner's pieces end closer than the wall as it came had them, with the board up or
// with none, and none is pushed off the wall. In a style, the piece the drawer brings takes the style's kind.
func TestNoCarryAlongTheWallLandsOnWhatWaitsUnderTheOwnerBoard(t *testing.T) {
	runNode(t, ownerBoardRig(t)+ownerBoardCarries+`
const r = arrangedRig();
for (const [room, piece] of [[POSTER_WALL, 'shelf'], [{ preset: 'heat' }, 'plant'], [{ preset: 'pokemon' }, 'plant']]) {
  r.office.setArranging(false);
  showWith(r, null, room);
  const comes = { pairs: pairs(waiting(r)), off: off(r) };
  showWith(r, EMPTY, room);
  const hung = r.office.hung().map(name);
  for (let x = 20; x <= 300; x += 4) {
    // The stand-in page keeps every rectangle drawn: let them go between carries
    rects.length = 0;
    texts.length = 0;
    r.office.setArranging(false);
    r.office.setArranging(true);
    showWith(r, EMPTY, room);
    same(r.office.hung().map(name), hung, 'the wall before the carry to ' + x);
    carry(r, r.office.bring({ wall: piece }), x);
    const what = (room.preset || 'Classic') + ', ' + piece + ' carried to ' + x;
    keeps(r, comes, what);
    showWith(r, null, { ...room, plan: r.calls.filter((c) => c[0] === 'arranged').pop()[1] });
    keeps(r, comes, what + ', with no board');
  }
}
`, officePath(t))
}

// The snapshot carries the board's oldest 50 cards and counts them all (OB-CONTRACT §3, after RTOB3): with more than it
// carries, the list's line names them all and says the oldest are shown, the badge stays 9+, and Done counts one less.
// With as many as it carries, the line says no more.
func TestTheOwnerBoardsListSaysWhenOnlyTheOldestAreShown(t *testing.T) {
	runNode(t, ownerBoardRig(t)+`
const r = rig(false, sessions(), false, null, false, (calls) => ({ ownerDone: async (id) => { calls.push(['done', id]); return true; } }));
const fifty = Array.from({ length: 50 }, (_, k) => card('ob-' + String(k).padStart(8, '0'), 'run', 60 - k));
showWith(r, { cards: fifty, count: 110 });
const board = boardOf(r);
r.click((board.x - 20 + 2 + 3) * 2, (9 + 3 + 4) * 2);
r.step(2);
need(withClass('ob-panel').length === 1, 'no list after a tap on a note');
const line = () => withClass('ob-words')[0].textContent;
same(line(), '110 things, oldest first (the 50 oldest are shown). Your GM keeps this board.', 'the line for 110 cards, 50 carried');
same(withClass('ob-name').length, 50, 'the cards listed');
same(frame(r).rects.filter((x) => x[0] === css(0xd4140b) && x[4] === 5).map((x) => x[3]), [11], 'the badge\'s width for 9+');
withClass('ob-done')[0].dispatch('click');
r.step(2);
same(line(), '109 things, oldest first (the 49 oldest are shown). Your GM keeps this board.', 'the line right after Done');
showWith(r, { cards: fifty.slice(10, 13), count: 3 });
r.step(2);
same(line(), '3 things, oldest first. Your GM keeps this board.', 'the line for as many cards as carried');
`, officePath(t))
}

// With the board up, a piece brought from the editor's drawer is the one picked, not the board (RTOB2R1 N3).
func TestTheDrawersPieceIsPickedWithTheOwnerBoardUp(t *testing.T) {
	runNode(t, ownerBoardRig(t)+`
const r = rig(false, sessions());
r.office.setArranging(true);
showWith(r, { cards: [], count: 0 });
need(boardOf(r), 'no board to bring a piece beside');
const part = r.office.bring({ wall: 'poster' });
need(part, 'no room for the poster');
const piece = r.office.hung()[Number(part.slice(5))];
same([piece.kind, !!piece.away], ['poster', false], 'the piece brought from the drawer');
`, officePath(t))
}

// Setup's editor: the owner board can't be taken out (no trash, no Take it out), and the drawer counts the owner's own
// pieces toward the wall's 12, never the board (RTOB2R1 O2, O7). Run as setup.html has them, on a stand-in arranger.
func TestSetupsEditorNeverTakesTheOwnerBoardOut(t *testing.T) {
	page := string(must(os.ReadFile("../Resources/web/setup.html")))
	piece := func(from, to string) string {
		at := strings.Index(page, from)
		if at < 0 {
			t.Fatalf("setup.html lost %q: update this test", from)
		}
		end := strings.Index(page[at:], to)
		if end < 0 {
			t.Fatalf("setup.html's %q has no end: update this test", from)
		}
		return page[at : at+end+len(to)]
	}
	full := piece("    const hungFull = ", ";\n")
	runNode(t, `
const same = (got, want, what) => { if (JSON.stringify(got) !== JSON.stringify(want)) throw new Error(what + ': got ' + JSON.stringify(got) + ', want ' + JSON.stringify(want)); };
const AgentOffice = { hungMost: 12, arrangeable: { couch: { hides: true }, button: { hides: false } } };
let wall = [];
const arranger = { hung: () => wall };
`+piece("  const OWNER_BOARD = ", ";\n")+piece("  const isOwnerBoard = ", ";\n")+piece("  const removable = ", ";\n")+`
const hungFull = () => {
`+full+`
  return hungFull;
};
wall = [{ kind: 'poster', x: 97 }, { kind: 'ownerboard', x: 148 }];
same(['hung:0', 'hung:1', 'added:0', 'couch', 'button'].map(removable), [true, false, true, true, false], 'what can leave the room');
// Eleven pieces and the board: one more can be hung; twelve: none
wall = [...Array.from({ length: 11 }, (_, i) => ({ kind: 'poster', x: 30 + i })), { kind: 'ownerboard', x: 148 }];
same(hungFull(), false, 'the drawer with eleven pieces and the board');
wall = [{ kind: 'poster', x: 29 }, ...wall];
same(hungFull(), true, 'the drawer with twelve pieces and the board');
`)
}
