package desktop

import (
	"encoding/json"
	"strconv"
	"strings"
	"testing"
)

// FXGMFIRER3: force's words on a team row's Fire…, run in node on setup.html's own TEAM_FORCE, teamForce and teamRow,
// on a stand-in DOM. A hire on its own tmux server gets the tmux words on every computer, as the GM row does; one that
// isn't gets a launcher's window's words on Windows, a window of its own's on a Mac or Linux, and both ways' words
// when the page doesn't know the computer. Each is true for its way (gmfire.go): a question still stops a fire that
// looks at its window, so none says force gets past one. A row keeps the words it was drawn with. Without node the
// test is skipped.
//
// FXGMFIRER4: its worktree's line by the same way. Where a removal can be asked (tmux, a launcher), the box says what
// goes: git's status decides (removeWorkspace, deskTreeHolds), so files git ignores go with the tree. A hire in a
// window of its own always keeps its tree when fired from here (fireOwnWindowHire: keep = true), so it gets a line
// saying so and no box, and its fire sends no removeWorktree, as an unticked box does. A row with no worktree gets
// neither.
//
// FXGMFIREGONER1 N3: a second General Manager listed under Team, on Windows and not in tmux, is fired as the GM row is
// when its window can't be reached (fireUnreachedHire), so it says so in the GM row's words: a launcher's words and then
// gm-force-launcher-gone's, or gm-force-own-windows' for one in a window of its own. Anywhere else it's any row.
//
// FXHIREFIREGONE: a team hire in a launcher's window (viaLauncher) on Windows is fired that way too when its window
// can't be reached, so its words gain the same sentence, with no token. A team row on Windows that isn't a launcher's
// keeps the launcher's words alone, and every other computer's words are unchanged.
func TestSetupsTeamRowsSayWhatForceDoesForTheWayEachHireRuns(t *testing.T) {
	words := map[string]string{
		"tmux": "Fire even with unsaved work: changes nobody committed are kept, but a turn under way, or something typed and not " +
			"sent, is lost. Force also gets past a screen Smolcorp doesn't recognise. A question waiting for your answer, or a " +
			"window that can't be looked at, still stops the fire.",
		"launcher": "Fire even with unsaved work: changes nobody committed are kept, but a turn under way, or something typed and " +
			"not sent, is lost. A question waiting for your answer, or a window Smolcorp can't read or doesn't recognise, still " +
			"stops the fire.",
		"own": "It runs in a window of its own (one hired by 1.24), so force only marks it fired: nothing is looked at, closed " +
			"or removed. Close its window there yourself.",
		"unknown": "It doesn't run in tmux, so force does less. In a window Smolcorp runs for it (Windows), changes nobody " +
			"committed are kept, but a turn under way, or something typed and not sent, is lost; a question, or a window " +
			"Smolcorp can't read or doesn't recognise, still stops the fire. In a window of its own (one hired by 1.24), force " +
			"only marks it fired: nothing is looked at, closed or removed, so close its window there yourself.",
	}
	goes := "Remove its worktree too. It is kept if it holds changes git sees; files git ignores, like a local .env, notes " +
		"or build output, go with it."
	trees := map[string]string{
		"tmux":     goes,
		"launcher": goes,
		"own":      "Its worktree is kept: its window isn't closed from here, so it may still be at work in it.",
		"unknown": "Remove its worktree too. In a window Smolcorp runs for it (Windows), it is kept if it holds changes git " +
			"sees; files git ignores, like a local .env, notes or build output, go with it. In a window of its own (one hired " +
			"by 1.24), it is always kept.",
	}
	for way, said := range words {
		for _, gone := range []string{"a question open", "a question nobody answered", "not saved is lost"} {
			if strings.Contains(said, gone) {
				t.Errorf("%s's words still say %q", way, gone)
			}
		}
	}
	// The GM row's spans, as the page has them: teamForce reads them from there.
	gmSpan := func(id string) string {
		open := `<span id="` + id + `" hidden>`
		return strings.TrimSuffix(strings.TrimPrefix(memoryPagePart(t, "setup.html", open, "</span>"), open), "</span>")
	}
	spans := map[string]string{"gm-force-launcher-gone": gmSpan("gm-force-launcher-gone"), "gm-force-own-windows": gmSpan("gm-force-own-windows")}
	spanJSON, _ := json.Marshal(spans)
	script := `
const spans = ` + string(spanJSON) + `;
const $ = (id) => ({ textContent: spans[id] });
class El {
  constructor(tag) { this.tag = tag; this.children = []; this.style = {}; this.hidden = false; this.textContent = ''; this.dataset = {}; }
  append(...c) { this.children.push(...c); }
  addEventListener() {}
}
const document = { createElement: (tag) => new El(tag) };
let state = {}, t3 = null;
const setupHeaders = () => ({}), load = () => {}, tell = () => {}, refusal = async () => '', firedSaid = async () => '';
const sent = [];
const fetch = async (url, init) => { sent.push(JSON.parse(init.body)); return { ok: true, status: 204 }; };
const t3Desk = () => {}, t3Button = () => null, takeOverMenu = () => new El('span'), letGoMenu = () => new El('span');
` + memoryPagePart(t, "setup.html", "  const TEAM_FORCE = {", "it is always kept.',\n  };\n") +
		memoryPagePart(t, "setup.html", "  function teamRow(r) {", "\n  }\n") + `
// The force box's label: the first label whose first child is a checkbox (the worktree's comes after it).
const force = (row) => {
  const walk = (el) => {
    if (el.tag === 'label' && el.children[0] && el.children[0].type === 'checkbox') return el;
    for (const c of el.children || []) { const found = walk(c); if (found) return found; }
    return null;
  };
  const label = walk(row);
  return label ? label.children[1].textContent : null;
};
// The worktree's: the box after force's (its label's text), and a hint line in the menu.
const walk = (el, keep, all = []) => { if (keep(el)) all.push(el); for (const c of el.children || []) walk(c, keep, all); return all; };
const boxes = (row) => walk(row, (el) => el.tag === 'label' && el.children[0] && el.children[0].type === 'checkbox');
const tree = (row) => {
  const box = boxes(row)[1], line = walk(row, (el) => el.tag === 'p' && el.className === 'hint')[0];
  return { box: box ? box.children[1].textContent : null, line: line ? line.textContent : null };
};
// What a fire sends with every box there ticked.
const fire = async (row) => {
  for (const b of boxes(row)) b.children[0].checked = true;
  await walk(row, (el) => el.tag === 'button')[0].onclick();
  return sent.pop();
};
const inTmux = { id: 'h1', name: 'rex', role: 'coder', registered: true, state: 'working', tmuxSocket: '/stand-in/smolcorp-hire-h1', worktree: '/stand-in/wt/rex' };
const notInTmux = { id: 'h2', name: 'ada', role: 'coder', registered: true, state: 'working', tmuxSocket: '', worktree: '/stand-in/wt/ada' };
const gmLauncher = { ...notInTmux, id: 'g2', name: 'bea', role: 'gm', worktree: '', viaLauncher: true };
const gmOwn = { ...notInTmux, id: 'g3', name: 'cy', role: 'gm', worktree: '' };
const gmTmux = { ...inTmux, id: 'g4', name: 'dee', role: 'gm', worktree: '' };
const teamLauncher = { ...notInTmux, id: 'h3', name: 'eve', viaLauncher: true };
const out = { trees: {}, bare: {}, sent: {}, gm: {}, team: {} };
(async () => {
for (const [name, platform] of [['darwin', 'darwin'], ['linux', 'linux'], ['windows', 'windows'], ['missing', undefined], ['empty', '']]) {
  state = { platform };
  out[name] = [force(teamRow(inTmux)), force(teamRow(notInTmux))];
  out.gm[name] = [force(teamRow(gmLauncher)), force(teamRow(gmOwn)), force(teamRow(gmTmux))];
  out.team[name] = force(teamRow(teamLauncher));
  out.trees[name] = [tree(teamRow(inTmux)), tree(teamRow(notInTmux))];
  out.bare[name] = [tree(teamRow({ ...inTmux, worktree: '' })), tree(teamRow({ ...notInTmux, worktree: '' }))];
  out.sent[name] = [await fire(teamRow(inTmux)), await fire(teamRow(notInTmux))];
}
// A row drawn keeps its words: what the page learns later is only said by the next row drawn.
state = { platform: 'darwin' };
const drawn = teamRow(notInTmux);
state = { platform: 'windows' };
out.drawn = force(drawn);
out.drawnTree = tree(drawn);
console.log(JSON.stringify(out));
})();
`
	ran := []byte(memoryNode(t, script))
	var got map[string]any
	if err := json.Unmarshal(ran, &got); err != nil {
		t.Fatal(err)
	}
	want := map[string][]string{
		"darwin":  {words["tmux"], words["own"]},
		"linux":   {words["tmux"], words["own"]},
		"windows": {words["tmux"], words["launcher"]},
		"missing": {words["tmux"], words["unknown"]},
		"empty":   {words["tmux"], words["unknown"]},
	}
	for computer, rows := range want {
		shown, _ := got[computer].([]any)
		if len(shown) != 2 || shown[0] != rows[0] || shown[1] != rows[1] {
			t.Errorf("on %s the rows say %q\nwant %q", computer, shown, rows)
		}
	}
	// A second GM's row: the GM row's words on Windows out of tmux, a team row's anywhere else.
	gmWant := map[string][3]string{
		"darwin":  {words["own"], words["own"], words["tmux"]},
		"linux":   {words["own"], words["own"], words["tmux"]},
		"windows": {words["launcher"] + spans["gm-force-launcher-gone"], spans["gm-force-own-windows"], words["tmux"]},
		"missing": {words["unknown"], words["unknown"], words["tmux"]},
		"empty":   {words["unknown"], words["unknown"], words["tmux"]},
	}
	gmShown, _ := got["gm"].(map[string]any)
	for computer, rows := range gmWant {
		shown, _ := gmShown[computer].([]any)
		if len(shown) != 3 || shown[0] != rows[0] || shown[1] != rows[1] || shown[2] != rows[2] {
			t.Errorf("on %s a second GM's rows (launcher, own window, tmux) say %q\nwant %q", computer, shown, rows)
		}
	}
	// A team hire in a launcher's window: the gone-window sentence after the launcher's words on Windows alone.
	teamGone := " If Smolcorp can't reach its window (it was closed, or hasn't connected again since Smolcorp restarted), " +
		"force takes it off the team instead: it's marked fired, nothing is closed and its worktree stays."
	teamWant := map[string]string{"darwin": words["own"], "linux": words["own"], "windows": words["launcher"] + teamGone,
		"missing": words["unknown"], "empty": words["unknown"]}
	teamShown, _ := got["team"].(map[string]any)
	for computer, want := range teamWant {
		if teamShown[computer] != want {
			t.Errorf("on %s a team hire in a launcher's window says %q\nwant %q", computer, teamShown[computer], want)
		}
	}
	if gone := spans["gm-force-launcher-gone"]; !strings.HasPrefix(gone, " If Smolcorp can't reach its window") || !strings.Contains(spans["gm-force-own-windows"], "Force takes it off the team") {
		t.Errorf("the GM row's spans: %q", spans)
	}
	if got["drawn"] != words["own"] {
		t.Errorf("a row drawn on a Mac says %q once the page knows another computer, want %q", got["drawn"], words["own"])
	}

	// The worktree's line: a box with its words, or a line with no box.
	type line struct {
		Box  *string `json:"box"`
		Line *string `json:"line"`
	}
	var trace struct {
		Trees     map[string][2]line           `json:"trees"`
		Bare      map[string][2]line           `json:"bare"`
		Sent      map[string][2]map[string]any `json:"sent"`
		DrawnTree line                         `json:"drawnTree"`
	}
	if err := json.Unmarshal(ran, &trace); err != nil {
		t.Fatal(err)
	}
	box := func(s string) line { return line{Box: &s} }
	said := func(s string) line { return line{Line: &s} }
	show := func(l line) string {
		switch {
		case l.Box != nil && l.Line != nil:
			return "a box " + strconv.Quote(*l.Box) + " and a line " + strconv.Quote(*l.Line)
		case l.Box != nil:
			return "a box " + strconv.Quote(*l.Box)
		case l.Line != nil:
			return "a line " + strconv.Quote(*l.Line)
		}
		return "nothing"
	}
	treeWant := map[string][2]line{
		"darwin":  {box(trees["tmux"]), said(trees["own"])},
		"linux":   {box(trees["tmux"]), said(trees["own"])},
		"windows": {box(trees["tmux"]), box(trees["launcher"])},
		"missing": {box(trees["tmux"]), box(trees["unknown"])},
		"empty":   {box(trees["tmux"]), box(trees["unknown"])},
	}
	// What a fire sends with each box there ticked: force always, removeWorktree only where there is a box.
	sentWant := map[string][2]string{
		"darwin":  {`{"force":true,"id":"h1","removeWorktree":true}`, `{"force":true,"id":"h2"}`},
		"linux":   {`{"force":true,"id":"h1","removeWorktree":true}`, `{"force":true,"id":"h2"}`},
		"windows": {`{"force":true,"id":"h1","removeWorktree":true}`, `{"force":true,"id":"h2","removeWorktree":true}`},
		"missing": {`{"force":true,"id":"h1","removeWorktree":true}`, `{"force":true,"id":"h2","removeWorktree":true}`},
		"empty":   {`{"force":true,"id":"h1","removeWorktree":true}`, `{"force":true,"id":"h2","removeWorktree":true}`},
	}
	for computer, rows := range treeWant {
		for i, want := range rows {
			if shown := trace.Trees[computer][i]; show(shown) != show(want) {
				t.Errorf("on %s row %d's worktree shows %s\nwant %s", computer, i, show(shown), show(want))
			}
			if shown := trace.Bare[computer][i]; show(shown) != "nothing" {
				t.Errorf("on %s row %d with no worktree shows %s, want nothing", computer, i, show(shown))
			}
			body, _ := json.Marshal(trace.Sent[computer][i])
			if string(body) != sentWant[computer][i] {
				t.Errorf("on %s row %d's fire sends %s, want %s", computer, i, body, sentWant[computer][i])
			}
		}
	}
	if show(trace.DrawnTree) != show(said(trees["own"])) {
		t.Errorf("a row drawn on a Mac shows %s once the page knows another computer, want %s", show(trace.DrawnTree), show(said(trees["own"])))
	}
	for way, words := range trees {
		if strings.Contains(words, "It is kept if it holds changes.") {
			t.Errorf("%s's worktree line says any change keeps it, but only changes git sees do", way)
		}
	}
}
