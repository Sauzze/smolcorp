//go:build !windows

package desktop

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// The pages' half of the General Manager's ask to carry one of the owner's conversations into a hire (DSGMRESUME §2.3,
// piece R6b; R6a made the ask in the core). Setup shows it in a box of its own with Yes and No; the phone's page and
// the Mac app's own office window show it on the sheet that asks to open Setup, with Allow and Deny. Each answers
// through the answer route its channel has, and the owner's words are drawn as text. These rows run the pages' own
// functions in node on what this package's server answered; without node they're skipped.

// resumeAskWords is what the owner reads of the rows' ask: a title in Russian, and markup that must stay text.
const resumeAskWords = `Your General Manager asks to carry on your conversation "Исправить <img src=x onerror=alert(1)> оплату" (its title; ` +
	`last written 26 Nov 2026 14:02, 3.1 MB, id 8c1f2a3b-4c5d-4e6f-8a9b-0c1d2e3f4a5b) in a new hire in ~/notes, on your account work. ` +
	`Everything in that conversation, including anything you pasted or it read, goes to that hire, who reads all of it. ` +
	`Named by your General Manager: the role "Janitor".`

// resumeAskOn puts a GM's resume ask about conversation about into d's grant record, as gmHireResume's would be: its
// id, and its words for the owner.
func resumeAskOn(t *testing.T, d *Deck, about string) (string, string) {
	t.Helper()
	what := strings.Replace(resumeAskWords, "8c1f2a3b-4c5d-4e6f-8a9b-0c1d2e3f4a5b", about, 1)
	v := d.grants.settle(actorGM, decideResume(actorGM, resumeGrant{what: what, checked: "carry on", about: about, bound: about,
		brief: "Hire Janitor in ~/notes from the owner's conversation " + about + "."}))
	if v.kind != verdictAskOwner || !grantIDForm.MatchString(v.ask) {
		t.Fatalf("the ask: %+v", v)
	}
	return v.ask, what
}

// askState is the state of ask id in d's grant record.
func askState(t *testing.T, d *Deck, id string) string {
	t.Helper()
	for _, r := range d.grants.records(t) {
		if r.ID == id {
			return r.State
		}
	}
	return ""
}

// The phone's sheet, and the Mac app's office window's, show the General Manager's ask: the computer's own words, as
// text, with no code, and Allow and Deny. Each answers it with POST /grants/answer, its id and yes or no, and the grant
// record holds that answer. On a Mac, where no setup page asks, the phone and the window keep looking for these. An ask
// to open Setup goes first; a second GM ask is said; an ask of another kind isn't shown. The office's own window on a
// Mac looks from its start. Fail-first: R6a's pages had no sheet for these asks, and a Mac's phone stopped looking.
func TestThePhonesSheetShowsTheGMsAskAsTextAndAnswersItYesOrNo(t *testing.T) {
	node := nodeOrSkip(t)
	for _, c := range []struct {
		button, answer, state, flashed string
		mac                            bool
	}{
		{"allow", "yes", grantGranted, "Your General Manager can make that hire now.", true},
		{"deny", "no", grantRefused, "Your conversation stays yours.", false},
	} {
		t.Run(c.button, func(t *testing.T) {
			d, phoneKey := tapDeck(t)
			if c.mac {
				hostedByTheMacApp(d)
			} else {
				withoutWebView2(t)
			}
			ask, what := resumeAskOn(t, d, "c1")
			askFromSystemOf(callerNamed(t, "phone-wireguard"))
			tapped := tapOnThePhonesSheet(t, node, d, phoneKey, c.button)
			t.Logf("the phone drew %+v, sent %+v, flashed %q", tapped.Before, tapped.Sent, tapped.Flashed)
			if b := tapped.Before; !b.Shown || b.Head != "Your General Manager asks" || b.Why != what || b.CodeShown || !b.Allow || !b.Deny {
				t.Errorf("the phone's sheet: %+v", b)
			}
			var answers []phoneRequest
			for _, sent := range tapped.Sent {
				if sent.Method == "POST" {
					answers = append(answers, sent)
				}
			}
			if want := map[string]string{"id": ask, "answer": c.answer}; len(answers) != 1 || answers[0].Path != "/grants/answer" ||
				!maps.Equal(answers[0].Params, want) || answers[0].Status != http.StatusNoContent {
				t.Fatalf("the phone's %s sent %+v, want one POST /grants/answer with %v, answered 204", c.button, answers, want)
			}
			if got := askState(t, d, ask); got != c.state {
				t.Errorf("the ask is %q after the phone's %s, want %q", got, c.button, c.state)
			}
			if tapped.After.Shown || !slices.Equal(tapped.Flashed, []string{c.flashed}) || tapped.Ticks != 1 {
				t.Errorf("after the %s the phone shows the sheet %v, flashed %q, ticked %d times", c.button, tapped.After.Shown, tapped.Flashed, tapped.Ticks)
			}
		})
	}

	t.Run("which ask the sheet shows", func(t *testing.T) {
		d, phoneKey := tapDeck(t)
		withoutWebView2(t)
		saved := setupComputerName
		setupComputerName = func() string { return "studio-pc" }
		t.Cleanup(func() { setupComputerName = saved })
		sheet := func() *phoneSheet {
			w := probeAnswerWith(t, d, "GET", "/grants", "", phoneKey, callerNamed(t, "phone-wireguard"))
			return phoneSheetFor(t, node, w.Code, w.Body.String())
		}
		if v := d.grants.settle(actorGM, askOwner("run the deploy script")); v.kind != verdictAskOwner {
			t.Fatalf("a spend's ask: %+v", v)
		}
		if got := sheet(); got != nil {
			t.Errorf("an ask of another kind is shown: %+v", got)
		}
		first, what := resumeAskOn(t, d, "c1")
		if got := sheet(); got == nil || got.Ask == nil || got.Ask.ID != first || got.Why != what || got.More != "" {
			t.Errorf("one GM ask: %+v", got)
		}
		resumeAskOn(t, d, "c2")
		if got := sheet(); got == nil || got.Ask == nil || got.Ask.ID != first || got.More != "It asks about another conversation too, next." {
			t.Errorf("two GM asks: %+v", got)
		}
		if code, said := askToOpenSetup(t, d); code != http.StatusOK {
			t.Fatalf("an ask to open Setup: %d %v", code, said)
		}
		if got := sheet(); got == nil || got.Head != "Open Setup on studio-pc?" {
			t.Errorf("an ask to open Setup beside the GM's: %+v", got)
		}
	})

	// The Mac app's own office window (?window, not the screen saver) looks for them from its start too.
	page := pageSource(t, "deck.html")
	at := strings.Index(page, "\n    if (bare && !saver) {\n")
	if at < 0 {
		t.Fatal("deck.html's start never looks for asks in the Mac app's own office window")
	}
	var lines []string
	for _, line := range strings.Split(page[at:at+strings.Index(page[at:], "\n    }\n")], "\n") {
		lines = append(lines, strings.TrimSpace(line))
	}
	for _, want := range []string{"checkSetupAsks();", "setupAskTimer = setInterval(checkSetupAsks, SETUP_ASK_EVERY);",
		"document.addEventListener('visibilitychange', () => { if (!document.hidden) checkSetupAsks(); });"} {
		if !slices.Contains(lines, want) {
			t.Errorf("the office window's start lacks %q", want)
		}
	}
}

// setupGMAsksScript is setup.html's box for the General Manager's asks, in node: renderGMAsks on the state given (a
// file), with a stand-in DOM, fetch and load. It clicks the first card's button named by its argument, if any, and
// prints the box as drawn (each card's template, its words, and which of its parts show) and the requests it sent.
func setupGMAsksScript(t *testing.T) string {
	t.Helper()
	page := pageSource(t, "setup.html")
	return `
const say = (line) => console.log(JSON.stringify(line));
const state = JSON.parse(require('fs').readFileSync(process.argv[2], 'utf8'));
function stub(name) {
  return { name, textContent: '', hidden: false, onclick: null, dataset: {}, children: [], childElementCount: 0, innerHTML: '',
    replaceChildren(...kids) { this.children = kids; this.childElementCount = kids.length; } };
}
const elements = {};
const $ = (id) => elements[id] || (elements[id] = stub(id));
const document = { createElement() {
  const el = stub('div'), parts = {};
  el.querySelector = (selector) => parts[selector] || (parts[selector] = stub(selector));
  el.parts = parts;
  return el;
} };
let clock = 60_000;
const performance = { now: () => clock };
const wording = (text) => text;
let loads = 0;
function load() { loads++; }
const sent = [];
async function fetch(path, init) { sent.push({ path, method: init.method, headers: init.headers }); return { ok: true, status: 204, text: async () => '' }; }
` + pageFunction(t, page, "setupHeaders") + pageFunction(t, page, "refusal") + pageFunction(t, page, "changed") +
		pageLine(t, page, "const GM_ASK_SETTLE = ") + pageLine(t, page, "let gmAsksDrawnAt = ") + pageLine(t, page, "const GM_ASK_ELSEWHERE = ") +
		pageFunction(t, page, "renderGMAsks") + `
(async () => {
  renderGMAsks();
  const host = $('gm-asks');
  // Drawn again over another state (a file), and clicked at once, then once the box has settled.
  let early = -1;
  if (process.argv[4]) {
    state.gmAsks = JSON.parse(require('fs').readFileSync(process.argv[4], 'utf8')).gmAsks;
    renderGMAsks();
    await host.children[0].parts['.' + process.argv[3]].onclick();
    early = sent.length;
    clock += GM_ASK_SETTLE;
  }
  const cards = host.children.map((el) => ({ template: el.innerHTML, what: el.parts['.what'].textContent,
    where: el.parts['.where'].hidden ? '' : el.parts['.where'].textContent, yes: !el.parts['.yes'].hidden, no: !el.parts['.no'].hidden }));
  const button = process.argv[3];
  if (button && host.children.length) await host.children[0].parts['.' + button].onclick();
  say({ shown: !host.hidden, cards, sent, loads, early });
})().catch((e) => { console.error(e); process.exit(1); });
`
}

// setupGMAsksDrawn is setup.html's box as renderGMAsks drew it, and what a click sent.
type setupGMAsksDrawn struct {
	Shown bool
	Cards []struct {
		Template, What, Where string
		Yes, No               bool
	}
	Sent []struct {
		Path, Method string
		Headers      map[string]string
	}
	Loads int
	// Early is what was sent by a click right after the box was drawn over another state (-1 for none drawn).
	Early int
}

// drawSetupsGMAsks runs setupGMAsksScript on state, clicking button ("" for none); with over, it draws the box again
// over that state and clicks at once, then once it has settled.
func drawSetupsGMAsks(t *testing.T, node, state, button string, over ...string) setupGMAsksDrawn {
	t.Helper()
	dir := t.TempDir()
	script, stateFile := filepath.Join(dir, "box.js"), filepath.Join(dir, "state.json")
	if os.WriteFile(script, []byte(setupGMAsksScript(t)), 0o600) != nil || os.WriteFile(stateFile, []byte(state), 0o600) != nil {
		t.Fatal("can't write the page's script")
	}
	args := []string{script, stateFile, button}
	for i, next := range over {
		file := filepath.Join(dir, fmt.Sprintf("over%d.json", i))
		if os.WriteFile(file, []byte(next), 0o600) != nil {
			t.Fatal("can't write the page's state")
		}
		args = append(args, file)
	}
	out, err := exec.Command(node, args...).CombinedOutput()
	var drawn setupGMAsksDrawn
	if err != nil || json.Unmarshal(out, &drawn) != nil {
		t.Fatalf("setup's box: %v %q", err, out)
	}
	return drawn
}

// Setup's box shows the General Manager's ask in Smolcorp's own words, as text (a title with markup stays text: the
// card's template holds none of it), with "Yes, hire it" and "No", which send POST /setup/grants/answer with its id
// and yes or no; Smolcorp's own Settings window's answer is taken, and the record holds it. A browser's Setup beside
// that window is given no words: its card says where to answer, with no button, and a click sends nothing. render
// draws the box. Fail-first: R6a's Setup had no such box, and its state no gmAsks.
func TestSetupsBoxShowsTheGMsAskAsTextAndSendsTheOwnersAnswer(t *testing.T) {
	node := nodeOrSkip(t)
	if !strings.Contains(pageFunction(t, pageSource(t, "setup.html"), "render"), "renderGMAsks();") {
		t.Error("setup.html's render never draws the General Manager's asks")
	}
	for _, c := range []struct{ button, answer, state string }{{"yes", "yes", grantGranted}, {"no", "no", grantRefused}} {
		t.Run(c.button, func(t *testing.T) {
			d := newTestDeck(t)
			hostedByTheMacApp(d)
			ask, what := resumeAskOn(t, d, "c1")
			browser, window := browserSession(d), windowSession(d)

			state := withSession(t, d, window, http.MethodGet, "/setup/state", "")
			drawn := drawSetupsGMAsks(t, node, state.Body.String(), c.button)
			t.Logf("the window's Setup drew %+v", drawn)
			if !drawn.Shown || len(drawn.Cards) != 1 || drawn.Cards[0].What != what || drawn.Cards[0].Where != "" || !drawn.Cards[0].Yes || !drawn.Cards[0].No ||
				strings.Contains(drawn.Cards[0].Template, "Исправить") || strings.Contains(drawn.Cards[0].Template, "<img") {
				t.Errorf("the window's box: %+v", drawn)
			}
			target := "/setup/grants/answer?id=" + ask + "&answer=" + c.answer
			if len(drawn.Sent) != 1 || drawn.Sent[0].Path != target || drawn.Sent[0].Method != "POST" || drawn.Sent[0].Headers[setupHeader] != "1" || drawn.Loads != 1 {
				t.Fatalf("the window's %s sent %+v, want one POST %s", c.button, drawn.Sent, target)
			}
			if w := withSession(t, d, window, http.MethodPost, target, ""); w.Code != http.StatusNoContent {
				t.Fatalf("the window's answer: %d %s", w.Code, w.Body)
			}
			if got := askState(t, d, ask); got != c.state {
				t.Errorf("the ask is %q after the window's %s, want %q", got, c.button, c.state)
			}

			second, _ := resumeAskOn(t, d, "c2")
			state = withSession(t, d, browser, http.MethodGet, "/setup/state", "")
			drawn = drawSetupsGMAsks(t, node, state.Body.String(), c.button)
			t.Logf("the browser's Setup drew %+v", drawn)
			if !drawn.Shown || len(drawn.Cards) != 1 || strings.Contains(drawn.Cards[0].What, "Исправить") || drawn.Cards[0].Yes || drawn.Cards[0].No ||
				!strings.Contains(drawn.Cards[0].Where, "Smolcorp's own Settings window") || len(drawn.Sent) != 0 {
				t.Errorf("the browser's box: %+v", drawn)
			}
			if w := withSession(t, d, browser, http.MethodPost, "/setup/grants/answer?id="+second+"&answer=yes", ""); w.Code != http.StatusForbidden {
				t.Errorf("the browser's answer: %d %s", w.Code, w.Body)
			}
		})
	}
}

// A click on Setup's box right after it was drawn again over another ask sends nothing: the card under the pointer may
// be another ask than the one the owner read (GM_ASK_SETTLE). Once the box has settled, the same click answers the
// ask it now shows (RT126GMRES-R6B O3). Fail-first: without the guard, the early click says yes to the second ask.
func TestSetupsBoxLetsGoOfAClickRightAfterAnotherAskTookTheCardsPlace(t *testing.T) {
	node := nodeOrSkip(t)
	d := newTestDeck(t)
	hostedByTheMacApp(d)
	first, _ := resumeAskOn(t, d, "c1")
	window := windowSession(d)
	before := withSession(t, d, window, http.MethodGet, "/setup/state", "").Body.String()
	if _, err := d.grants.answer(actorPhone, first, false); err != nil {
		t.Fatalf("the phone's no: %v", err)
	}
	second, what := resumeAskOn(t, d, "c2")
	after := withSession(t, d, window, http.MethodGet, "/setup/state", "").Body.String()
	drawn := drawSetupsGMAsks(t, node, before, "yes", after)
	t.Logf("Setup's box drew %+v", drawn)
	if len(drawn.Cards) != 1 || drawn.Cards[0].What != what {
		t.Fatalf("the box drawn again: %+v", drawn.Cards)
	}
	if drawn.Early != 0 {
		t.Errorf("a click right after the box was drawn again sent %+v", drawn.Sent)
	}
	if target := "/setup/grants/answer?id=" + second + "&answer=yes"; len(drawn.Sent) != 1 || drawn.Sent[0].Path != target {
		t.Errorf("once settled, the click sent %+v, want one POST %s", drawn.Sent, target)
	}
}
