package desktop

import (
	"encoding/json"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// FXGMRES-OLDER N2 and (b), on the page: Start here's « Keep a conversation » box and the hire sheet's row, run in node
// on the page's own functions with a small stand-in for the DOM and the core's answer. Without node the row is skipped.

// olderPageDOM stands in for the elements, options and option groups the two boxes are built with, and for the
// core's answer to GET /setup/conversations (answer, with its two headers).
const olderPageDOM = `
class El {
  constructor(tag) { this.tag = tag; this.children = []; this.dataset = {}; this.hidden = false; this.textContent = ''; this.label = ''; this.checked = false; this._value = ''; this.listeners = {}; }
  append(...c) { this.children.push(...c); }
  replaceChildren(...c) { this.children = c; }
  addEventListener(kind, f) { this.listeners[kind] = f; }
  focus() {}
  get options() { return this.children.flatMap((c) => c.tag === 'optgroup' ? c.children : [c]); }
  get value() { return this.tag === 'select' ? (this.options.some((o) => o.value === this._value) ? this._value : '') : this._value; }
  set value(v) { this._value = v; }
  get selectedOptions() { const o = this.options.find((o) => o.value === this.value); return o ? [o] : []; }
}
class Option { constructor(text, value) { this.tag = 'option'; this.textContent = text; this.value = value; this.dataset = {}; } }
const document = { createElement: (tag) => new El(tag) };
const els = {};
const selects = ['start-gm-keep', 'start-gm-account', 'hs-resume', 'hs-account'];
const $ = (id) => els[id] || (els[id] = new El(selects.includes(id) ? 'select' : 'p'));
let gmHired = false, hireFolderShown = '/Users/ada/hires', hiring = { id: 'janitor', name: 'Janitor', agent: 'claude' };
const onMac = () => true, hireIntoT3 = () => false, hireFolder = () => '/Users/ada/notes', setupHeaders = () => ({});
let answer = null, asked = [];
const fetch = async (url) => { asked.push(url); return answer; };
const reply = (list, older, since, ahead) => ({ ok: true, status: 200, json: async () => list, text: async () => '',
  headers: { get: (name) => ({ 'Smolcorp-Older': older, 'Smolcorp-Records-Since': since, 'Smolcorp-Records-Ahead': ahead })[name] ?? null } });
$('start-gm-account').hidden = true;
$('hs-account-row').hidden = true;
$('hs-apikey-row').hidden = true;
`

// Both boxes say in one line how many conversations from before the records are under Older or left out, and the
// moment the records began (RT126GMRES-OLDER O3: every form), even with only Start fresh left (the box shows instead of
// hiding); the older ones are under their heading, each with its warning first, and the one picked says it again under
// the list. What goes with a conversation is said only once one is picked (O5). The core is asked for them (older=1).
// RT126GMRES-OLDERR1: the moment in British English alone, every common form at most 110 characters (O4); while the
// core says it is ahead of now, no moment named as the records' start (O1, "clock") or none at all (O5, "unreadable"),
// in both boxes.
func TestBothBoxesSayHowManyOlderConversationsThereAreAndShowThemApart(t *testing.T) {
	script := olderPageDOM +
		memoryPagePart(t, "setup.html", "  let conversationsAsked = 0;\n", "  $('hs-resume').onchange = paintConversation;\n") +
		memoryPagePart(t, "setup.html", "  let gmKeepFor = null, gmKeepAt = 0;\n", "  $('start-gm-keep').addEventListener('change', paintGmKeepWarning);\n") + `
(async () => {
  const since = String(new Date(new Date().getFullYear(), 10, 26, 20, 7).getTime());
  const recent = { id: 'a', title: 'Recent', modified: '2026-11-27T10:00:00Z', size: 2000, mark: '' };
  const older = { id: 'b', title: 'Invoice totals', prompt: 'Fix the totals', modified: '2026-10-01T10:00:00Z', size: 3000, mark: '', older: true, folder: '/x' };
  const out = {};
  const lastYear = String(new Date(new Date().getFullYear() - 1, 10, 26, 8, 4).getTime());
  const ahead = String(new Date(new Date().getFullYear(), 11, 28, 20, 54).getTime());
  out.year = String(new Date().getFullYear() - 1);
  out.lines = [olderConversationsLine('3', 3, since), olderConversationsLine('1', 1, since), olderConversationsLine('5', 3, since),
    olderConversationsLine('2', 1, since), olderConversationsLine('2', 0, since), olderConversationsLine('1', 0, since),
    olderConversationsLine('2', 0, lastYear), olderConversationsLine('0', 0, since), olderConversationsLine('x', 0, since),
    olderConversationsLine('2', 0, '0'),
    olderConversationsLine('3', 3, ahead, 'clock'), olderConversationsLine('12', 10, ahead, 'clock'), olderConversationsLine('1', 0, ahead, 'clock'),
    olderConversationsLine('3', 3, '253402300799999', 'unreadable'), olderConversationsLine('12', 10, null, 'unreadable'),
    olderConversationsLine('1', 0, '0', 'unreadable'), olderConversationsLine('0', 0, '0', 'unreadable')];
  const look = (box, row, pick, line, goes) => {
    const select = $(pick), group = select.children.find((c) => c.tag === 'optgroup');
    return { hidden: $(box).hidden, line: $(line).textContent, lineHidden: $(line).hidden, goesHidden: $(goes).hidden,
      top: select.children.filter((c) => c.tag !== 'optgroup').map((o) => o.value),
      label: group ? group.label : null, older: group ? group.children.map((o) => [o.value, o.dataset.older, o.textContent.split(' · ').slice(0, 3)]) : [] };
  };
  // Start here.
  answer = reply([], '3', since);
  await loadGmKeep(true);
  out.startFresh = look('start-gm-keep-box', null, 'start-gm-keep', 'start-gm-keep-older', 'start-gm-keep-line');
  answer = reply([recent, older], '1', since);
  await loadGmKeep(true);
  out.startGrouped = look('start-gm-keep-box', null, 'start-gm-keep', 'start-gm-keep-older', 'start-gm-keep-line');
  $('start-gm-keep').value = 'b';
  $('start-gm-keep').listeners.change();
  out.startWarn = [$('start-gm-keep-warn').hidden, $('start-gm-keep-warn').textContent === OLDER_WARNING, $('start-gm-keep-line').hidden];
  $('start-gm-keep').value = 'a';
  $('start-gm-keep').listeners.change();
  out.startWarnRecent = $('start-gm-keep-warn').hidden;
  answer = reply([], '0', since);
  await loadGmKeep(true);
  out.startNone = $('start-gm-keep-box').hidden;
  answer = reply([], '3', ahead, 'clock');
  await loadGmKeep(true);
  out.startAhead = $('start-gm-keep-older').textContent;
  // The hire sheet's row.
  answer = reply([], '2', since);
  await listConversations();
  out.sheetFresh = look('hs-resume-row', null, 'hs-resume', 'hs-resume-older', 'hs-resume-note');
  answer = reply([recent, older], '1', since);
  await listConversations();
  out.sheetGrouped = look('hs-resume-row', null, 'hs-resume', 'hs-resume-older', 'hs-resume-note');
  $('hs-resume').value = 'b';
  paintConversation();
  out.sheetWarn = [$('hs-resume-note').hidden, $('hs-resume-note').textContent.startsWith('Everything in that conversation'),
    $('hs-resume-note').textContent.endsWith(OLDER_WARNING)];
  answer = reply([], '0', since);
  await listConversations();
  out.sheetNone = $('hs-resume-row').hidden;
  answer = reply([], '2', '253402300799999', 'unreadable');
  await listConversations();
  out.sheetAhead = $('hs-resume-older').textContent;
  out.asked = asked.every((url) => /[?&]older=1(&|$)/.test(url));
  console.log(JSON.stringify(out));
})();`
	out := memoryNode(t, script)
	var shape struct {
		Year string
	}
	if err := json.Unmarshal([]byte(out), &shape); err != nil || !regexp.MustCompile(`^\d{4}$`).MatchString(shape.Year) {
		t.Fatalf("node's answer: %s (%v)", out, err)
	}
	// The moment the records began, day and time in British English, with the year only when it isn't this one.
	const (
		mark    = "May be a desk's from before Smolcorp kept track: read it first"
		from    = "from before Smolcorp kept track (26 Nov, 20:07)"
		clock   = "last written before 28 Dec, 20:54"
		ahead   = ": your Mac's clock was ahead when Smolcorp first looked."
		undated = ": Smolcorp can't read when it began keeping track."
	)
	lines := []string{
		"3 conversations " + from + " are under Older.",
		"1 conversation " + from + " is under Older.",
		"Of 5 conversations " + from + ", 3 are under Older and 2 are left out.",
		"Of 2 conversations " + from + ", 1 is under Older and 1 is left out.",
		"2 conversations " + from + " are left out.",
		"1 conversation " + from + " is left out.",
		"2 conversations from before Smolcorp kept track (26 Nov " + shape.Year + ", 08:04) are left out.",
		"", "", "",
		"3 conversations " + clock + " are under Older" + ahead,
		"Of 12 conversations " + clock + ", 10 are under Older and 2 are left out" + ahead,
		"1 conversation " + clock + " is left out" + ahead,
		"3 conversations are under Older" + undated,
		"Of 12 conversations, 10 are under Older and 2 are left out" + undated,
		"1 conversation is left out" + undated,
		"",
	}
	for i, line := range append(lines[:6:6], "Of 12 conversations "+from+", 10 are under Older and 2 are left out.") {
		if len(line) > 110 {
			t.Errorf("form %d is %d characters, more than 110: %q", i, len(line), line)
		}
	}
	quoted, _ := json.Marshal(lines)
	grouped := func(line string, goesHidden bool) string {
		return `{"hidden":false,"line":` + jsonText(line) + `,"lineHidden":false,"goesHidden":` + strconv.FormatBool(goesHidden) + `,"top":["","a"],` +
			`"label":"Older: Smolcorp can't tell who wrote these","older":[["b","1",["` + mark + `","Invoice totals","Fix the totals"]]]}`
	}
	fresh := func(line string) string {
		return `{"hidden":false,"line":` + jsonText(line) + `,"lineHidden":false,"goesHidden":true,"top":[""],"label":null,"older":[]}`
	}
	want := `{"year":` + jsonText(shape.Year) + `,"lines":` + string(quoted) + `,` +
		`"startFresh":` + fresh("3 conversations "+from+" are left out.") + `,` +
		`"startGrouped":` + grouped(lines[1], true) + `,"startWarn":[false,true,false],"startWarnRecent":true,"startNone":true,` +
		`"startAhead":` + jsonText("3 conversations "+clock+" are left out"+ahead) + `,` +
		`"sheetFresh":` + fresh(lines[4]) + `,` +
		`"sheetGrouped":` + grouped(lines[1], true) + `,"sheetWarn":[false,true,true],"sheetNone":true,` +
		`"sheetAhead":` + jsonText("2 conversations are left out"+undated) + `,"asked":true}`
	if got := out; got != want {
		t.Errorf("got  %s\nwant %s", got, want)
		for i := range min(len(got), len(want)) {
			if got[i] != want[i] {
				t.Logf("first difference at %d: %q", i, got[i:min(len(got), i+80)])
				break
			}
		}
	}
	if strings.Contains(memoryPagePart(t, "setup.html", "  function olderGroup(older, line) {", "    return group;\n  }\n"), "innerHTML") {
		t.Error("an older conversation is put in the page as markup")
	}
}
