package desktop

import (
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// "Remember this General Manager", piece 4 (RMB-UI): the Allow's Remember box and what it shows, Setup's row with its
// Forget, the office's line with its Forget on a paired phone too, and the tray's notice, through the core's words.
// Every row has a fake store and a fake reader of the asker (gmremember_test.go); the pages' own functions run in
// node with a stand-in for the DOM, and are skipped without it.

// rememberKeysOf is the keys of an ask the window shows that Remember adds, with what each holds.
func rememberKeysOf(shown map[string]any) map[string]any {
	keys := map[string]any{}
	for _, key := range []string{"rememberable", "argv", "programScripts", "conversation", "rememberSaid"} {
		if value, ok := shown[key]; ok {
			keys[key] = value
		}
	}
	return keys
}

// The Allow step's state: the command word by word, as the system read it (a space inside a word and an empty word
// kept), and its conversation, only for an ask that can be remembered. None while a GM is hired (RTRMBCORER1 O8);
// claims that differ get the core's words and no words; a command or folder the window can't show whole (cut at 300
// runes, or with a character it leaves out) gets the core's words, no box, and a 409 on remember= (RTRMBCORE O3),
// while one of exactly 300 runes is offered.
func TestTheAllowStepOffersRememberOnlyWhereItCanBeKept(t *testing.T) {
	r := newRememberRig(t)
	look := func(q url.Values) (map[string]any, map[string]any) {
		t.Helper()
		r.fresh()
		_, said := r.ask(q)
		shown := r.shown(said)
		if shown == nil {
			t.Fatalf("the login isn't shown: %v", said)
		}
		return said, shown
	}
	r.facts.argv = []string{"claude", "--resume", rmbID, "--append-system-prompt", " be  brief ", ""}
	_, shown := look(nil)
	words, _ := shown["argv"].([]any)
	got := []string{}
	for _, word := range words {
		got = append(got, word.(string))
	}
	if shown["rememberable"] != true || !slices.Equal(got, r.facts.argv) || shown["conversation"] != rmbID || shown["rememberSaid"] != nil {
		t.Errorf("an ask that can be remembered shows %v", rememberKeysOf(shown))
	}

	// Claims that aren't the read: the core's words, nothing to tick, and not its words.
	q := claimsQuery(r.facts)
	q.Set("configDir", "/work/claude-other")
	if _, shown := look(q); shown["rememberable"] != false || shown["claimsDiffer"] != true || shown["rememberSaid"] != rememberClaimsDiffer ||
		shown["argv"] != nil || shown["conversation"] != nil {
		t.Errorf("claims that differ show %v", rememberKeysOf(shown))
	}

	// Shown whole or not offered: exactly 300 runes is, one more isn't; nor a word with a tab, nor a folder of 301.
	head := "claude --resume " + rmbID + " --name "
	fits := []string{"claude", "--resume", rmbID, "--name", strings.Repeat("é", askFolderMost-len([]rune(head)))}
	r.facts.argv = fits
	if _, shown := look(nil); shown["rememberable"] != true || len([]rune(strings.Join(fits, " "))) != askFolderMost {
		t.Errorf("a command of %d runes shows %v", len([]rune(strings.Join(fits, " "))), rememberKeysOf(shown))
	}
	// A mark on its letter draws, as does any letter, digit and ASCII punctuation: offered.
	r.facts = rmbFacts()
	r.facts.argv = []string{"claude", "--resume", rmbID, "--name", "Rene\u0301 ~/a_b-2,c@d+e=f!", "日本語", "١٢٣"}
	if _, shown := look(nil); shown["rememberable"] != true {
		t.Errorf("a mark on its letter, other scripts and ASCII punctuation show %v", rememberKeysOf(shown))
	}
	// One script per run of letters is offered, whatever the script (RTRMBFINAL N1): a Cyrillic folder name in the
	// program's path, Japanese's kanji and kana in one word; and a folder keeps its own rule, a Latin word with a
	// Cyrillic letter in it included.
	r.facts = rmbFacts()
	r.facts.argv = []string{"/Users/\u0420\u043e\u043c\u0430/bin/claude", "--resume", rmbID, "--name", "\u65e5\u672c\u306e\u30e1\u30e2"}
	r.facts.folder = "/work/\u0441lient"
	if _, shown := look(nil); shown["rememberable"] != true {
		t.Errorf("one script per word, and a folder of mixed scripts, show %v", rememberKeysOf(shown))
	}
	// RTRMBFINALR3 O1, display only: each part of the program's path outside ASCII is shown with its scripts, on a line
	// of its own, and offered all the same; a folder that reads as ~/.local (a Cyrillic palochka for l) is seen for what
	// it is. A path in ASCII has no such line.
	scriptsOf := func(shown map[string]any) []string {
		parts, _ := shown["programScripts"].([]any)
		got := []string{}
		for _, part := range parts {
			got = append(got, part.(string))
		}
		return got
	}
	for path, want := range map[string][]string{
		"/Users/Рома/.ӏосаӏ/bin/claude": {"Рома: Cyrillic", ".ӏосаӏ: Cyrillic"},
		"/opt/日本語ツール/bin/claude":        {"日本語ツール: Han, Katakana"},
		"/usr/local/bin/claude":         {},
		"claude":                        {},
	} {
		r.facts = rmbFacts()
		r.facts.argv = []string{path, "--resume", rmbID}
		_, shown := look(nil)
		if _, has := shown["programScripts"]; shown["rememberable"] != true || !slices.Equal(scriptsOf(shown), want) || has != (len(want) > 0) {
			t.Errorf("%s: offered %v, its path's scripts %q, want %q", path, shown["rememberable"], scriptsOf(shown), want)
		}
	}
	// Only where Remember is offered (RTRMBFINALR4 O4): a refused ask, here with no --resume, carries none, whatever
	// its path.
	r.facts = rmbFacts()
	r.facts.argv = []string{"/Users/Рома/bin/claude"}
	_, shown = look(nil)
	if _, has := shown["programScripts"]; shown["rememberable"] != false || has {
		t.Errorf("a refused ask with a Cyrillic folder: offered %v, its path's scripts %v", shown["rememberable"], shown["programScripts"])
	}
	// A part mixing scripts names each, in the order they come; Common alone is named so.
	for path, want := range map[string][]string{
		"/w/сlient/日本x/claude": {"сlient: Cyrillic, Latin", "日本x: Han, Latin"},
		"/w/a🯱b/René":          {"a🯱b: Latin", "René: Latin"},
		"/w/★/claude":          {"★: Common"},
		"/w/Canadianᐁ/x":       {"Canadianᐁ: Latin, Canadian Aboriginal"},
	} {
		if got := askPathScripts(path); !slices.Equal(got, want) {
			t.Errorf("%s: %q, want %q", path, got, want)
		}
	}
	// Ordinary words: Latin beside Han, kana or Hangul in one word, the scripts it shares a word with (RTRMBFINALR1 O3,
	// RTRMBFINALR2 N1); the accented Latin letters beside ASCII ones (N2), whether made of one character or of a letter
	// and its mark, as an argument (only the program's own name is held to ASCII, O1); and a whole word in one script
	// that passes for Latin (сосо), with no ASCII letter in it.
	for _, name := range []string{"AI\u30a8\u30fc\u30b8\u30a7\u30f3\u30c8", "v2\u7248\u672c", "PR\ub9ac\ubdf0",
		"\u65e5\u672c\u8a9eREADME", "Ren\u00e9", "\u00c5ngstr\u00f6m", "na\u00efve", "Nguy\u1ec5n", "Rene\u0301",
		"\u0441\u043e\u0441\u043e"} {
		r.facts = rmbFacts()
		r.facts.argv = []string{"claude", "--resume", rmbID, "--name", name}
		if _, shown := look(nil); shown["rememberable"] != true {
			t.Errorf("%+q in the command shows %v", name, rememberKeysOf(shown))
		}
	}
	word := func(name string) func() {
		return func() { r.facts.argv = []string{"claude", "--resume", rmbID, "--name", name} }
	}
	for name, change := range map[string]func(){
		"a command of 301 runes": func() { r.facts.argv = append(slices.Clone(fits[:4]), fits[4]+"é") },
		"a word with a tab":      word("a\tb"),
		"a folder of 301 runes": func() {
			r.facts.argv, r.facts.folder = rmbFacts().argv, "/"+strings.Repeat("f", askFolderMost)
		},
		// RTRMBUI N2: printable, yet drawing nothing, so the window would show what isn't kept. One row per class.
		"the combining grapheme joiner on claude": func() { r.facts.argv = []string{"claude\u034f", "--resume", rmbID} },
		"a Hangul filler (U+3164) after a word":   word("opus\u3164"),
		"a Hangul choseong filler (U+115F)":       word("a\u115f"),
		"a Hangul jungseong filler (U+1160)":      word("a\u1160"),
		"a halfwidth Hangul filler (U+FFA0)":      word("a\uffa0"),
		"a Khmer inherent vowel (U+17B4)":         word("a\u17b4"),
		"a Khmer inherent vowel (U+17B5)":         word("a\u17b5"),
		"a variation selector (U+FE0F)":           word("a\ufe0f"),
		"a variation selector (U+FE00)":           word("a\ufe00"),
		"a supplementary variation selector":      word("a\U000e0100"),
		"a Mongolian variation selector (U+180B)": word("a\u180b"),
		"a blank Braille pattern as a word":       func() { r.facts.argv = []string{"claude", "--resume", rmbID, "\u2800"} },
		"a mark on nothing":                       word("\u0301a"),
		"a mark on a space":                       word("a \u0301"),
		"a symbol that looks like a slash":        word("a\u2215b"),
		// RTRMBFINAL N1: letters that pass for others in the command's words. One row per class.
		"a Cyrillic \u0441 in claude": func() { r.facts.argv = []string{"\u0441laude", "--resume", rmbID} },
		"Cyrillic \u0441, \u0430 and \u0435 in claude": func() {
			r.facts.argv = []string{"\u0441l\u0430ud\u0435", "--resume", rmbID}
		},
		"a Cyrillic palochka for l (U+04CF)": func() { r.facts.argv = []string{"c\u04cfaude", "--resume", rmbID} },
		"a Hebrew final nun for l (U+05DF)":  func() { r.facts.argv = []string{"c\u05dfaude", "--resume", rmbID} },
		"a Greek omicron in --model": func() {
			r.facts.argv = []string{"claude", "--resume", rmbID, "--m\u03bfdel", "opus"}
		},
		"an Armenian letter in a word (U+0585)":                          word("\u0585pus"),
		"a Cherokee letter in a word (U+13A0)":                           word("\u13a0da"),
		"a Lisu letter for C (U+A4DA)":                                   func() { r.facts.argv = []string{"\ua4dalaude", "--resume", rmbID} },
		"a Hebrew letter and a Cyrillic one, after Han (U+05DF, U+0441)": word("\u7248\u05df\u0441"),
		// RTRMBFINALR2 N1: beside an ASCII letter, any script but Latin, Han, kana and Hangul, listed as confusable or
		// not, and the letterlike symbols. One row per script the review found offered, each a letter that passes for
		// an ASCII one, in an argument (the program's own name is held to ASCII anyway, O1).
		"a Myanmar letter for c (U+1004)":               word("\u1004laude"),
		"a Lycian letter for l (U+1028A)":               word("c\U0001028aaude"),
		"a Miao letter for l (U+16F28)":                 word("c\U00016f28aude"),
		"letterlike d and e in claude (U+2146, U+212F)": word("clau\u2146\u212f"),
		"a Carian letter for C (U+102A2)":               word("\U000102a2laude"),
		"an Elbasan letter for C (U+1051C)":             word("\U0001051claude"),
		"an Ethiopic letter for U (U+1200)":             word("CLA\u1200DE"),
		"a Malayalam letter for s in resume (U+0D1F)":   word("re\u0d1fume"),
		"an Oriya letter for O in OPUS (U+0B20)":        word("\u0b20PUS"),
		"a Bamum letter for V in VERSION (U+A6DF)":      word("\ua6dfERSION"),
		"an Ahom letter for v in version (U+11706)":     word("\U00011706ersion"),
		"a Myanmar digit for o beside ASCII (U+1040)":   word("opus\u1040"),
		// RTRMBFINALR3 O2: a decimal digit outside ASCII beside an ASCII letter, whatever its script: the segmented
		// digits are Common.
		"a segmented digit for l in claude (U+1FBF1)":  word("c\U0001fbf1aude"),
		"a segmented digit for O after opus (U+1FBF0)": word("opus\U0001fbf0"),
		// RTRMBFINALR2 O1: the program's own name holds only ASCII letters, digits and -_.+, so no accented letter
		// passes for an ASCII one there.
		"dots below in the program's name": func() {
			r.facts.argv = []string{"c\u1e37\u1ea1\u1ee5\u1e0d\u1eb9", "--resume", rmbID}
		},
		"a dotless i in the program's name, after its folder": func() {
			r.facts.argv = []string{"/usr/local/bin/c\u0131aude", "--resume", rmbID}
		},
		"a program's path that ends in its folder": func() { r.facts.argv = []string{"/usr/local/bin/", "--resume", rmbID} },
		// RTRMBFINALR3's MO1d: a name starting with a letter the words' rule allows beside ASCII ones.
		"a dotless i starting the program's name": func() { r.facts.argv = []string{"/usr/bin/\u0131aude", "--resume", rmbID} },
		// RTRMBFINALR1 N2: Latin letters beside ASCII ones that pass for ASCII letters. One row per class.
		"a small capital C in claude (U+1D04)":    func() { r.facts.argv = []string{"\u1d04laude", "--resume", rmbID} },
		"a dental click for l in claude (U+01C0)": func() { r.facts.argv = []string{"c\u01c0aude", "--resume", rmbID} },
		"a Latin alpha in claude (U+0251)":        func() { r.facts.argv = []string{"cl\u0251ude", "--resume", rmbID} },
		"a Latin iota in claude (U+0269)":         func() { r.facts.argv = []string{"c\u0269aude", "--resume", rmbID} },
		"a small capital S in --resume (U+A731)":  func() { r.facts.argv = []string{"claude", "--re\ua731ume", rmbID} },
		"full-width claude": func() {
			r.facts.argv = []string{"\uff43\uff4c\uff41\uff55\uff44\uff45", "--resume", rmbID}
		},
		"full-width hyphens in --resume": func() { r.facts.argv = []string{"claude", "\uff0d\uff0dresume", rmbID} },
		"a half-width form (U+FF9E)":     word("a\uff9e"),
		"math bold claude": func() {
			r.facts.argv = []string{"\U0001d41c\U0001d425\U0001d41a\U0001d42e\U0001d41d\U0001d41e", "--resume", rmbID}
		},
		"a math digit in a word": word("3f2a\U0001d7ce"),
		// RTRMBFINAL O1: a mark of another script than its letter's, which may draw nothing on it.
		"a Khitan filler after a letter (U+16FE4)":  word("opus\U00016fe4"),
		"a Tifinagh joiner after a letter (U+2D7F)": word("opus\u2d7f"),
		"a filler in the folder": func() {
			r.facts.argv, r.facts.folder = rmbFacts().argv, rmbFacts().folder+"\u3164"
		},
	} {
		r.facts = rmbFacts()
		change()
		said, shown := look(nil)
		if shown["rememberable"] != false || shown["rememberSaid"] != rememberNotWhole || shown["argv"] != nil {
			t.Errorf("%s shows %v", name, rememberKeysOf(shown))
		}
		if w := r.answer(said, "allow&remember=30"); w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), rememberNotWhole) {
			t.Errorf("%s: Remember answered %d %s", name, w.Code, w.Body)
		}
		if writes, _ := r.store.counts(); writes != 0 || r.shown(said) == nil {
			t.Errorf("%s: %d writes; the login still waits %v", name, writes, r.shown(said) != nil)
		}
	}

	// A GM hired: not offered (Allow would refuse it), with no words of Remember's.
	r.facts = rmbFacts()
	withHiredGM(t, "working")
	if _, shown := look(nil); shown["rememberable"] != false || shown["rememberSaid"] != nil {
		t.Errorf("with a GM hired the ask shows %v", rememberKeysOf(shown))
	}
}

// Setup in a browser beside Smolcorp's own window is told none of it: not whether an ask can be remembered, nor its
// words, its conversation or the core's words, nor the General Manager remembered.
func TestABrowsersSetupIsToldNoneOfRemember(t *testing.T) {
	r := newRememberRig(t)
	r.remember("30") // the GM just let in runs, so the next logins wait for a click
	// Its path's scripts are shown too (programScripts).
	r.facts.argv = append([]string{"/Users/\u0420\u043e\u043c\u0430/bin/claude"}, r.facts.argv[1:]...)
	_, said := r.ask(nil)
	q := claimsQuery(r.facts)
	q.Set("folder", "/work/elsewhere")
	r.ask(q)
	if shown := r.shown(said); shown["rememberable"] != true || shown["argv"] == nil || shown["programScripts"] == nil || r.remembered() == nil {
		t.Fatalf("the window itself reads %v and %v", rememberKeysOf(shown), r.remembered())
	}
	r.d.mu.Lock()
	browser := r.d.access.NewSetupSessionFrom("fake-link-token")
	r.d.mu.Unlock()
	w := withSession(t, r.d, browser, http.MethodGet, "/setup/state", "")
	var state struct {
		Manager map[string]any   `json:"manager"`
		Asks    []map[string]any `json:"terminalAsks"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &state); err != nil || w.Code != http.StatusOK || len(state.Asks) != 2 {
		t.Fatalf("a browser's Setup: %d %v, %d asks", w.Code, err, len(state.Asks))
	}
	if _, shown := state.Manager["remembered"]; shown || strings.Contains(w.Body.String(), rmbID) {
		t.Errorf("a browser's Setup reads the General Manager remembered, or a conversation: %s", w.Body)
	}
	for _, ask := range state.Asks {
		if keys := rememberKeysOf(ask); len(keys) != 0 {
			t.Errorf("a browser's Setup reads %v", keys)
		}
	}
}

// rememberUIPageRow runs script after the Setup page's terminal asks and manager rows (gmLoginPageScript), and decodes
// what it printed into out.
func rememberUIPageRow(t *testing.T, script string, out any) {
	t.Helper()
	got := memoryNode(t, gmLoginPageScript(t)+script)
	if err := json.Unmarshal([]byte(got), out); err != nil {
		t.Fatalf("node printed %s: %v", got, err)
	}
}

// The Allow step, drawn by the page: the box is shown only for an ask the core says can be remembered, and never
// beside claims that differ, nor where the core sent no words (a browser's Setup); off by default. The command shows
// word by word, each in a box of its own (an empty one titled so), with its conversation. Where it isn't offered, the
// core's words; after the smolcorp program changed, its words, the box unticked. Allow sends remember=7, 30 or 90 with
// the box ticked, and nothing without it, on Deny, or where the box isn't offered.
func TestTheAllowStepShowsTheCommandWordByWordAndSendsItsDays(t *testing.T) {
	var out struct {
		Views map[string]struct {
			Box     bool       `json:"box"`
			Words   [][]string `json:"words"`
			Conv    string     `json:"conv"`
			Changed []any      `json:"changed"`
			Said    []any      `json:"said"`
			Ticked  bool       `json:"ticked"`
			Scripts []any      `json:"scripts"`
		} `json:"views"`
		Sent []string `json:"sent"`
	}
	rememberUIPageRow(t, `
(async () => {
const views = {};
state = { manager: { enabled: true }, hiring: { enabled: true }, terminalAsks: [] };
const draw = (ask) => { state.terminalAsks = [ask]; renderTerminalAsks(); return $('terminal-asks').children[0]; };
const view = (c) => ({ box: !c.q['.remember'].hidden, words: c.q['.words'].children.map((w) => [w.textContent, w.title || '']),
  conv: c.q['.conversation'].textContent, changed: [c.q['.changed'].hidden, c.q['.changed'].textContent],
  said: [c.q['.remember-said'].hidden, c.q['.remember-said'].textContent], ticked: c.q['.remember-tick'].checked,
  scripts: [c.q['.scripts'].hidden, ...c.q['.parts'].children.map((p) => p.textContent)] });
const base = { kind: 'gm', folder: '/w', code: '1-2-3-4', rememberable: true, argv: ['claude', '--resume', 'r1', ' be  brief ', ''], conversation: 'r1' };
const asks = {
  offered: base,
  notRememberable: { ...base, rememberable: false, argv: undefined, conversation: undefined },
  hired: { ...base, rememberable: false },
  differ: { ...base, rememberable: false, claimsDiffer: true, argv: undefined, conversation: undefined, rememberSaid: 'DIFFER' },
  differAndMarked: { ...base, claimsDiffer: true, rememberSaid: 'DIFFER' },
  notWhole: { ...base, rememberable: false, argv: undefined, conversation: undefined, rememberSaid: 'NOTWHOLE' },
  changed: { ...base, rememberedBeforeUpdate: true, rememberedChangedSaid: 'CHANGED' },
  scripts: { ...base, argv: ['/Users/\u0420\u043e\u043c\u0430/.\u04cf\u043e\u0441\u0430\u04cf/bin/claude', '--resume', 'r1'],
    programScripts: ['\u0420\u043e\u043c\u0430: Cyrillic', '.\u04cf\u043e\u0441\u0430\u04cf: Cyrillic'] },
  scriptsNotOffered: { ...base, rememberable: false, programScripts: ['X: Cyrillic'] },
  browser: { kind: 'gm', folder: '/w', code: '1-2-3-4' },
  browserMarked: { kind: 'gm', folder: '/w', code: '1-2-3-4', rememberable: true },
  tool: { ...base, kind: 'tool' },
};
for (const [name, ask] of Object.entries(asks)) views[name] = view(draw({ ...ask, id: name }));
const sent = [];
const send = async (ask, ticked, days, yes = true) => {
  const c = draw({ ...ask, id: 'send' + sent.length });
  c.q['input'].checked = true; c.q['input'].onchange();
  c.q['.remember-tick'].checked = ticked; c.q['.remember-days'].value = days;
  await (yes ? c.q['.allow'].onclick() : c.q['.deny'].onclick());
  sent.push(fetched.at(-1)[0]);
};
await send(base, true, '7'); await send(base, true, '30'); await send(base, true, '90');
await send(base, false, '90'); await send(base, true, '30', false); await send(asks.hired, true, '30');
await send(asks.differAndMarked, true, '30'); await send(base, true, 'never');
console.log(JSON.stringify({ views, sent }));
})();`, &out)
	words := [][]string{{"claude", ""}, {"--resume", ""}, {"r1", ""}, {" be  brief ", ""}, {"", "An empty word"}}
	offered := out.Views["offered"]
	if !offered.Box || !slices.EqualFunc(offered.Words, words, slices.Equal) || offered.Conv != "Its conversation: r1" || offered.Ticked ||
		offered.Said[0] != true || offered.Changed[0] != true {
		t.Errorf("an ask that can be remembered: %+v", offered)
	}
	// The program's path's parts outside ASCII, each with its scripts, on a line of their own; none for a path in ASCII,
	// nor where the box isn't offered (RTRMBFINALR3 O1).
	// Its own line, in the window's words, with a box for each part (the stand-in DOM above doesn't read markup).
	if part := memoryPagePart(t, "setup.html", "  function renderTerminalAsks() {", "\n  }\n"); !strings.Contains(part,
		`<div class="scripts" hidden><p class="hint">Its program\'s path has parts outside plain a to z:</p><span class="parts"></span></div>`) {
		t.Error("the window's markup has no line of its own for the path's scripts")
	}
	if v := out.Views["scripts"]; !v.Box || !slices.Equal(v.Scripts, []any{false, "\u0420\u043e\u043c\u0430: Cyrillic", ".\u04cf\u043e\u0441\u0430\u04cf: Cyrillic"}) {
		t.Errorf("a program's path with Cyrillic parts: %+v", v)
	}
	for _, name := range []string{"offered", "scriptsNotOffered", "notWhole"} {
		if v := out.Views[name]; !slices.Equal(v.Scripts, []any{true}) {
			t.Errorf("%s: the path's scripts %v", name, v.Scripts)
		}
	}
	for _, name := range []string{"notRememberable", "hired", "differ", "differAndMarked", "notWhole", "browser", "browserMarked", "tool"} {
		if v := out.Views[name]; v.Box || len(v.Words) != 0 || v.Conv != "" {
			t.Errorf("%s: the box is offered %v, with words %v %q", name, v.Box, v.Words, v.Conv)
		}
	}
	for name, said := range map[string]string{"differ": "DIFFER", "differAndMarked": "DIFFER", "notWhole": "NOTWHOLE"} {
		if v := out.Views[name]; v.Said[0] != false || v.Said[1] != said {
			t.Errorf("%s says %v", name, v.Said)
		}
	}
	if v := out.Views["changed"]; !v.Box || v.Ticked || v.Changed[0] != false || v.Changed[1] != "CHANGED" {
		t.Errorf("after the program changed: %+v", v)
	}
	allow := "/setup/terminal/answer?id=send%d&code=1-2-3-4&answer=allow"
	want := []string{allow + "&remember=7", allow + "&remember=30", allow + "&remember=90", allow,
		"/setup/terminal/answer?id=send%d&code=1-2-3-4&answer=deny", allow, allow, allow + "&remember=30"}
	for i := range want {
		want[i] = strings.Replace(want[i], "%d", string(rune('0'+i)), 1)
	}
	if !slices.Equal(out.Sent, want) {
		t.Errorf("sent %q\nwant %q", out.Sent, want)
	}
}

// Setup's row, drawn by the page under Allow a General Manager started by hand: what's remembered, in which folder,
// until when and when it last let one in; on Windows what started that one; where nothing counts, the core's words;
// none at all when there's nothing to say. Its Forget posts the window's route and says the core's answer, or why not.
func TestSetupsRowShowsTheRememberedGMAndForgetsIt(t *testing.T) {
	var out struct {
		Rows   map[string][]any `json:"rows"`
		Forget struct {
			Fetched [][]string `json:"fetched"`
			Told    [][]string `json:"told"`
			Loads   int        `json:"loads"`
		} `json:"forget"`
	}
	rememberUIPageRow(t, `
(async () => {
const NOW = Date.UTC(2026, 11, 3, 12), UNTIL = Date.UTC(2027, 0, 2, 12);
Date.now = () => NOW;
const row = (r) => { renderRemembered(r); return [$('gm-remembered').hidden, $('gm-remembered-line').children.map((c) => c.textContent).filter(Boolean)]; };
const kept = { remembered: true, command: 'claude --resume r1', folder: 'C:\\work\\wonder', until: UNTIL, lastLetIn: NOW - 5 * 60000,
  pendingForget: false, pendingUnrecorded: false, unreadable: false };
const rows = {
  none: row(undefined),
  kept: row(kept),
  never: row({ ...kept, lastLetIn: 0 }),
  windows: row({ ...kept, startedFrom: ['smolcorp-cli.exe', 'pwsh.exe', 'WindowsTerminal.exe'] }),
  pending: row({ remembered: false, command: '', folder: '', until: 0, lastLetIn: 0, pendingForget: true, said: 'PENDING' }),
  unreadable: row({ remembered: false, command: '', folder: '', until: 0, lastLetIn: 0, unreadable: true, said: 'UNREADABLE' }),
};
row(kept);
answer = { ok: true, json: async () => ({ said: 'FORGOT' }) };
await $('gm-remembered-forget').onclick();
answer = { ok: false, text: async () => 'Stand-in refusal.' };
await $('gm-remembered-forget').onclick();
console.log(JSON.stringify({ rows, forget: { fetched, told, loads } }));
})();`, &out)
	line := "Remembered: claude --resume r1 in C:\\work\\wonder. Until 2 Jan."
	want := map[string][]any{
		"none":       {true, []any{}},
		"kept":       {false, []any{line + " Last let in 5 min ago."}},
		"never":      {false, []any{line}},
		"windows":    {false, []any{line + " Last let in 5 min ago.", "Started from: smolcorp-cli.exe ← pwsh.exe ← WindowsTerminal.exe"}},
		"pending":    {false, []any{"PENDING"}},
		"unreadable": {false, []any{"UNREADABLE"}},
	}
	for name, w := range want {
		got, _ := json.Marshal(out.Rows[name])
		wanted, _ := json.Marshal(w)
		if string(got) != string(wanted) {
			t.Errorf("%s: %s, want %s", name, got, wanted)
		}
	}
	f := out.Forget
	if !slices.EqualFunc(f.Fetched, [][]string{{"/setup/gm/remembered/forget", "POST"}, {"/setup/gm/remembered/forget", "POST"}}, slices.Equal) ||
		!slices.EqualFunc(f.Told, [][]string{{"gm-problem", "FORGOT"}, {"gm-problem", "Stand-in refusal."}}, slices.Equal) || f.Loads != 1 {
		t.Errorf("Forget: %+v", f)
	}
}

// The office: each login let in without a click puts the core's line (the GM's inbox's words) on the office's own
// window and every paired phone, never the screen saver's, and the tray's notice shows the same words in a balloon
// titled Smolcorp (trayBalloon, Windows' own), but for its end, "Forget it in Setup or the office."; a click puts none. Setup's row says what started it (Windows). A paired
// phone's Forget takes the grant and the line away; a phone never makes a grant (remember= from it is refused, and the
// office page has no way to send one).
func TestTheOfficeShowsALetInAndThePhoneForgetsIt(t *testing.T) {
	r := newRememberRig(t)
	saved := askingProgram
	askingProgram = func(*http.Request) askAsker {
		return askAsker{tried: true, program: `C:\Program Files\Smolcorp\smolcorp-cli.exe`, from: []string{"pwsh.exe", "WindowsTerminal.exe"}, sandbox: sandboxOutside, login: r.login}
	}
	t.Cleanup(func() { askingProgram = saved })
	noticed := balloonsShown(t, nil)

	r.d.mu.Lock()
	phone, saver := r.d.access.Phones.Pair("iPhone", true), r.d.access.Phones.Pair(phoneName("Mozilla/5.0 SauzzeDeckScreenSaver/1.0"), true)
	phoneID, saverID := r.d.access.Phones.WithKey(phone).ID, r.d.access.Phones.WithKey(saver).ID
	r.d.mu.Unlock()
	streams := map[string]*eventStream{"the office's window": r.d.attachAs(officeWindowID, "Mozilla/5.0"),
		"a paired phone": r.d.attachAs(phoneID, "Mozilla/5.0"), "the screen saver": r.d.attachAs(saverID, "Mozilla/5.0 SauzzeDeckScreenSaver/1.0")}
	t.Cleanup(func() {
		for _, s := range streams {
			r.d.detach(s)
		}
	})
	lines := func() map[string]any {
		got := map[string]any{}
		for name, s := range streams {
			var state struct {
				Line map[string]any `json:"rememberedLetIn"`
			}
			_ = json.Unmarshal([]byte(latestSnapshot(t, s)), &state)
			if state.Line != nil {
				got[name] = state.Line["said"]
			}
		}
		return got
	}

	r.remember("30")
	if got, said := lines(), noticed(); len(got) != 0 || len(said) != 0 {
		t.Errorf("after a click the office shows %v and the tray %q", got, said)
	}
	r.fresh()
	if in, _, _ := r.letIn(nil); !in {
		t.Fatal("the remembered login wasn't let in")
	}
	var detail string
	for _, e := range r.d.events.snapshot() {
		if e.Kind == eventKindGMRemembered {
			detail = e.Detail
		}
	}
	if !strings.HasPrefix(detail, "Your General Manager came back in without a click: Smolcorp remembered claude --resume 3f2a… in /work/wonder.") {
		t.Fatalf("the GM's inbox's line: %q", detail)
	}
	if got := lines(); len(got) != 2 || got["the office's window"] != detail || got["a paired phone"] != detail {
		t.Errorf("the office's lines: %v, want %q on the window and the phone alone", got, detail)
	}
	// The balloon has no Forget, so it says where to find one; the office's line keeps its own words beside its button.
	balloon := strings.TrimSuffix(detail, "Forget it.") + "Forget it in Setup or the office."
	if said := noticed(); !strings.HasSuffix(detail, ". Not you? Forget it.") || !slices.Equal(said, []string{"Smolcorp: " + balloon}) {
		t.Errorf("the tray's balloons: %q, want %q", said, "Smolcorp: "+balloon)
	}
	if shown := r.remembered(); shown == nil || !slices.Equal(anyStrings(shown["startedFrom"]), []string{"smolcorp-cli.exe", "pwsh.exe", "WindowsTerminal.exe"}) {
		t.Errorf("Setup's row: %v", shown)
	}

	// The phone can't make one: remember= from it is refused, and nothing is written. (The GM just let in runs, so this
	// login waits for a click.)
	_, said := r.ask(nil)
	writes, _ := r.store.counts()
	answer := "/setup/terminal/answer?id=" + url.QueryEscape(r.shown(said)["id"].(string)) + "&code=" + url.QueryEscape(said["code"].(string)) + "&answer=allow&remember=90"
	if w := askOffice(t, r.d, answer, phone, "", nil); w.Code == http.StatusOK {
		t.Errorf("a paired phone's Allow with Remember: %d %s", w.Code, w.Body)
	}
	if again, _ := r.store.counts(); again != writes || r.shown(said) == nil {
		t.Errorf("after the phone's try: %d writes more; the login waits %v", again-writes, r.shown(said) != nil)
	}
	if said := noticed(); len(said) != 1 {
		t.Errorf("the balloons after a login waiting for a click: %q, want the let-in's alone", said)
	}
	office, err := os.ReadFile(filepath.Join("..", "Resources", "web", "deck.html"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(office), "/setup/terminal/answer") || strings.Contains(string(office), "remember=") {
		t.Error("the office's page has a way to answer a login or send remember=")
	}

	// The phone's Forget: the grant goes, and the line with it.
	if w := askOffice(t, r.d, "/remembered/forget", phone, "", nil); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"forgotten":true`) {
		t.Fatalf("the phone's Forget: %d %s", w.Code, w.Body)
	}
	if got := lines(); len(got) != 0 || r.store.grant() != nil || r.remembered() != nil {
		t.Errorf("after the phone's Forget the office shows %v, the store holds %v, Setup %v", got, r.store.grant(), r.remembered())
	}
}

// The office's line, drawn by the page: the core's words with Forget, hidden with none; Forget posts the office's
// route (signed on a phone, as every post is) and says the core's answer, or why not.
func TestTheOfficesLineShowsTheCoresWordsAndForgets(t *testing.T) {
	script := `
const els = {};
const $ = (id) => els[id] ||= { hidden: false, textContent: '', listeners: {}, addEventListener(type, f) { this.listeners[type] = f; } };
const posted = [], flashed = [];
let answer = { ok: true, json: async () => ({ said: 'FORGOT' }) };
const tick = () => {}, flash = (text) => flashed.push(text);
const post = async (path, params) => { posted.push([path, params === undefined]); return answer; };
const problemText = async (res) => 'Refused: ' + res.status;
` + memoryPagePart(t, "deck.html", "  function showRemembered(line) {", "\n  });\n") + `
(async () => {
const shown = (line) => { showRemembered(line); return [$('remembered').hidden, $('remembered-said').textContent]; };
const out = { lines: [shown({ at: 1, said: 'CAME BACK' }), shown(undefined), shown({ at: 1, said: '' }), shown({ at: 1, said: 'CAME BACK' })] };
await $('remembered-forget').listeners.click();
answer = { ok: false, status: 403 };
await $('remembered-forget').listeners.click();
answer = undefined;
await $('remembered-forget').listeners.click();
out.posted = posted; out.flashed = flashed;
console.log(JSON.stringify(out));
})();`
	want := `{"lines":[[false,"CAME BACK"],[true,""],[true,""],[false,"CAME BACK"]],` +
		`"posted":[["/remembered/forget",true],["/remembered/forget",true],["/remembered/forget",true]],` +
		`"flashed":["FORGOT","Refused: 403","Can't reach your computer. Is Smolcorp running?"]}`
	if got := memoryNode(t, script); got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}
