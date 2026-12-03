package desktop

import "testing"

// FXGMFIRE: Setup's Fire… on the GM's row, run in node on setup.html's own renderManagerTools, tell, refusal and
// firedSaid, on a stand-in DOM. Without force it posts {id} alone, and a refusal is said under the GM's row, not in the
// token box's line; ticked, it posts force too. A refresh while that fire waits for its answer leaves the menu open,
// the box ticked and the button waiting, and clears nothing it shouldn't; the answer then says it was fired (204) or
// what the fire said (200), and stays once the row says no GM is hired. Without node the test is skipped.
//
// FXGMFIRER1: force's words are the tmux ones only for a row with a tmuxSocket, else the words for a launcher's window
// or one of its own. A refused fire keeps the menu open and the box ticked (O4); a fire that went through is said in
// the ordinary hint, a refusal in the warning note (O3). Once its GM goes or another is hired, an open, ticked menu is
// closed and unticked, but not while a fire of its GM waits (N2); a new GM's row starts without the last answer.
//
// FXGMFIRER2: a refusal for g1 that lands once a refresh has shown g2 closes and unticks the menu before the button
// wakes, stays to be read through the next refresh, and the next click fires g2 without force (N1). Out of tmux, the
// words are a launcher's on Windows, a window of its own's elsewhere, and both when the computer isn't known (O2). A
// 200 that says something is in the warning note, a 204 or a 200 with nothing to say in the hint (O3).
//
// FXGMFIREGONE: on Windows, a launcher's row also says that force marks it fired when its window can't be reached,
// and a row in a window of its own (no viaLauncher) gets its own words instead of the launcher's.
func TestSetupFiresTheGMFromItsRowAndSaysTheAnswerThere(t *testing.T) {
	// Force's words for each way (FXGMFIRER2), each true in every case of that way: in tmux, the late mark and tmux's
	// view mode too (no /exit is promised), and a worktree's uncommitted changes, which force gets past.
	for id, words := range map[string]string{
		"gm-force-tmux": "Fire even while it's working, has something typed and not sent, or shows a screen Smolcorp doesn't recognise: " +
			"its session is then ended without typing anything, and that turn and anything typed are lost. Force also gets past changes " +
			"nobody committed in its worktree, or a worktree git can't check, and the worktree is kept. Otherwise an idle General Manager " +
			"is fired just as it would be without this. A question waiting for your answer, or a window that can't be looked at, still stops the fire.",
		"gm-force-launcher": "This General Manager is in a window Smolcorp runs for it, and nothing is ever typed into it. Force gets past a turn " +
			"under way or something typed and not sent, and both are lost when it's stopped. A question, or a window Smolcorp can't read or " +
			"doesn't recognise, still stops the fire.",
		"gm-force-own": "This General Manager is in a window of its own (one hired by 1.24). Force only marks it fired: nothing is looked at " +
			"or closed, so close its window there yourself.",
		"gm-force-launcher-gone": " If Smolcorp can't reach its window (it was closed, or hasn't connected again since Smolcorp restarted), force " +
			"takes it off the team instead: it's marked fired and nothing is closed, and its token stops working unless another General " +
			"Manager is still hired.",
		"gm-force-own-windows": "This General Manager is in a window of its own, which Smolcorp can't reach on this computer. Force takes it " +
			"off the team: it's marked fired and its token stops working, unless another General Manager is still hired. Nothing is " +
			"looked at or closed, so close its window there yourself.",
	} {
		open := `<span id="` + id + `" hidden>`
		if id == "gm-force-tmux" {
			open = `<span id="` + id + `">`
		}
		if got := memoryPagePart(t, "setup.html", open, "</span>"); got != open+words+"</span>" {
			t.Errorf("%s says %q\nwant %q", id, got, open+words+"</span>")
		}
	}
	script := `
class El {
  constructor() { this.hidden = false; this.textContent = ''; this.children = []; this.disabled = false; this.checked = false; this.open = false; this.dataset = {}; this.className = ''; }
  replaceChildren(...c) { this.children = c; }
  contains() { return false; }
}
const els = {};
const $ = (id) => els[id] ||= new El();
const document = { createElement: () => new El(), activeElement: null };
let state = { manager: {}, t3CodeEnabled: false };
const fetched = [];
let loads = 0, answer = null, release = null;
globalThis.fetch = (url, opts) => { fetched.push([url, opts.method, JSON.parse(opts.body)]); return answer ? Promise.resolve(answer) : new Promise((r) => { release = r; }); };
const setupHeaders = () => ({}), wording = (s) => s, load = () => { loads++; }, teamRow = () => new El();
// The adopt box's own read (gmadopt.go), which the GM row's render starts and these rows don't look at.
const readGmAdopt = () => {};
` + memoryPagePart(t, "setup.html", "  function tell(id, text) {", "\n  }\n") +
		memoryPagePart(t, "setup.html", "  async function refusal(res, fallback) {", "\n  }\n") +
		memoryPagePart(t, "setup.html", "  async function firedSaid(res) {", "\n  }\n") +
		memoryPagePart(t, "setup.html", "  function renderManagerTools(rows) {", "\n  }\n") + `
(async () => {
const gm = { id: 'g1', role: 'gm', registered: true, state: 'working', tmuxSocket: '/stand-in/smolcorp-hire-g1' };
const out = {};
const said = () => [$('gm-fire-said').hidden, $('gm-fire-said').textContent];
const menu = () => [$('gm-fire-menu').hidden, $('gm-fire-menu').open, $('gm-fire-force').checked, $('gm-fire').disabled];
const words = () => ['gm-force-tmux', 'gm-force-window', 'gm-force-launcher', 'gm-force-own', 'gm-force-launcher-gone', 'gm-force-own-windows'].map((id) => $(id).hidden);
const tick = () => { $('gm-fire-menu').open = true; $('gm-fire-force').checked = true; };
renderManagerTools([gm]);
out.shown = [menu(), words()];
// The owner opens Fire… and ticks force, and the fire is refused: the menu stays open and ticked, to try again.
tick();
answer = { ok: false, status: 409, text: async () => "Couldn't tell what General Manager's window holds, so nothing was sent. Look at it first." };
await $('gm-fire').onclick();
out.refused = [said(), menu(), loads, $('gm-fire-said').className];
renderManagerTools([gm]);
out.kept = [said(), menu()];
// The fire waits for its answer while the page refreshes, even once the row says its GM is gone.
answer = null;
const firing = $('gm-fire').onclick();
out.cleared = said();
renderManagerTools([gm]);
out.during = menu();
renderManagerTools([]);
out.duringGone = menu();
release({ ok: true, status: 204 });
await firing;
out.fired = [said(), menu(), loads, $('gm-fire-said').className];
renderManagerTools([]);
out.after = [said(), $('gm-status').textContent, $('gm-fire-menu').hidden];
// Another GM is hired, in no tmux: its row starts without the last answer, with the other words.
renderManagerTools([{ id: 'g2', role: 'gm', registered: true, state: 'working', tmuxSocket: '' }]);
out.newGM = [said(), menu(), words()];
tick();
renderManagerTools([{ id: 'g3', role: 'gm', registered: true, state: 'working' }]);
out.otherGM = menu();
tick();
renderManagerTools([]);
out.gone = menu();
renderManagerTools([gm]);
answer = { ok: true, status: 200, json: async () => ({ ok: true, note: 'Its window was left open.' }) };
await $('gm-fire').onclick();
out.note = [said(), $('gm-fire-said').className];
answer = { ok: true, status: 200, json: async () => ({ ok: true }) };
renderManagerTools([gm]);
await $('gm-fire').onclick();
out.plain = [said(), $('gm-fire-said').className];
// N1: g1's fire waits, a refresh shows g2, then g1's refusal lands.
renderManagerTools([gm]);
tick();
answer = null;
const raced = $('gm-fire').onclick();
const g2 = { id: 'g2', role: 'gm', registered: true, state: 'working', tmuxSocket: '/stand-in/smolcorp-hire-g2' };
renderManagerTools([g2]);
out.racing = menu();
release({ ok: false, status: 409, text: async () => 'g1 is already gone.' });
await raced;
out.raced = [said(), menu(), $('gm-fire-said').className];
renderManagerTools([g2]);
out.racedKept = [said(), menu()];
answer = { ok: false, status: 409, text: async () => 'g2 is working right now.' };
await $('gm-fire').onclick();
// O2: g2 out of tmux, by the computer.
const own = { id: 'g2', role: 'gm', registered: true, state: 'working', tmuxSocket: '' };
for (const [name, platform] of [['windows', 'windows'], ['mac', 'darwin'], ['linux', 'linux'], ['unknown', undefined]]) {
  state.platform = platform;
  renderManagerTools([own]);
  out[name] = words();
}
state.platform = 'windows';
renderManagerTools([g2]);
out.tmuxOnWindows = words();
renderManagerTools([{ ...own, viaLauncher: true }]);
out.launcherOnWindows = words();
state.platform = 'darwin';
renderManagerTools([{ ...own, viaLauncher: true }]);
out.launcherOnMac = words();
out.fetched = fetched;
out.problem = [$('gm-problem').hidden, $('gm-problem').textContent];
console.log(JSON.stringify(out));
})();`
	want := `{"shown":[[false,false,false,false],[false,true,true,true,true,true]],` +
		`"refused":[[false,"Couldn't tell what General Manager's window holds, so nothing was sent. Look at it first."],[false,true,true,false],0,"note"],` +
		`"kept":[[false,"Couldn't tell what General Manager's window holds, so nothing was sent. Look at it first."],[false,true,true,false]],` +
		`"cleared":[true,""],"during":[false,true,true,true],"duringGone":[true,true,true,true],` +
		`"fired":[[false,"Your General Manager was fired."],[true,false,false,false],1,"hint"],` +
		`"after":[[false,"Your General Manager was fired."],"No General Manager yet: use Hire your General Manager on Easy setup.",true],` +
		`"newGM":[[true,""],[false,false,false,false],[true,false,true,true,true,true]],` +
		`"otherGM":[false,false,false,false],"gone":[true,false,false,false],` +
		`"note":[[false,"Its window was left open."],"note"],` +
		`"plain":[[false,"Your General Manager was fired."],"hint"],` +
		`"racing":[false,true,true,true],` +
		`"raced":[[false,"g1 is already gone."],[false,false,false,false],"note"],` +
		`"racedKept":[[false,"g1 is already gone."],[false,false,false,false]],` +
		`"windows":[true,true,true,true,true,false],"mac":[true,true,true,false,true,true],"linux":[true,true,true,false,true,true],` +
		`"unknown":[true,false,true,true,true,true],` +
		`"tmuxOnWindows":[false,true,true,true,true,true],"launcherOnWindows":[true,true,false,true,false,true],` +
		`"launcherOnMac":[true,true,true,false,true,true],` +
		`"fetched":[["/setup/gm/fire","POST",{"id":"g1","force":true}],["/setup/gm/fire","POST",{"id":"g1","force":true}],["/setup/gm/fire","POST",{"id":"g1"}],` +
		`["/setup/gm/fire","POST",{"id":"g1"}],["/setup/gm/fire","POST",{"id":"g1","force":true}],["/setup/gm/fire","POST",{"id":"g2"}]],` +
		`"problem":[false,""]}`
	if got := memoryNode(t, script); got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}
