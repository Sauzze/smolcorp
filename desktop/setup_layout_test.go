package desktop

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// FXSETUPCSS: Setup's Hires and roles, laid out in a headless Chrome with a stand-in team (a hired General Manager
// and one hire in a worktree, running a project the outfit maker shows). At a phone's width (375 px), nothing on the
// page is wider than the window, with the menus closed, the GM's Fire… open and the hire's Fire… open. The roles'
// list once took its column's width from its rows' « smolcorp run --role … », whole, and the page scrolled sideways
// by 7 px (the outfit maker's « Now: As their desk, role or dress code says » also reaches past the edge, but inside
// its own box, cut with an ellipsis). At a laptop's width (1280 px), with the GM's Fire… open and a fire refused,
// « Your General Manager is hired. » keeps its width beside the menu: two lines at most (it was squeezed into a
// column of four).

// setupLayoutTeam is the stand-in /setup/gm/team: a hired GM in tmux, and a hire in a worktree with a long path.
const setupLayoutTeam = `{"team":[
 {"id":"g1","name":"General Manager","role":"gm","registered":true,"state":"working","tmuxSocket":"/stand-in/smolcorp-hire-g1"},
 {"id":"h1","name":"proj-a","role":"therapist","registered":true,"state":"working","tmuxSocket":"/stand-in/smolcorp-hire-h1",
  "branch":"smolcorp/therapist-4583795aa948","worktree":"/Users/ada/.smolcorp/worktrees/proj-a-678e20d4/therapist-4583795aa948",
  "folder":"/Users/ada/Projects/proj-a"}]}`

// setupLayoutReader runs before the page's own script. Scrollbars take room, 15 px as a desktop Chrome's do with a
// mouse (a headless one's lie over the page, and a 375 px window then lays the page out 375 px wide, not 360). Once
// the team is shown, it opens Hires and roles and reads, in each case, the page's widths, what sticks out past the
// window, and how many lines the GM's status takes.
const setupLayoutReader = `<style>::-webkit-scrollbar { width: 15px; height: 15px; } ::-webkit-scrollbar-thumb { background: #bbb; }</style><script>
window.smolcorpSetupRefresh = 300;
(() => {
  const report = (r) => fetch('/test-readings', { method: 'POST', body: JSON.stringify(r) });
  const started = performance.now();
  const wait = (ok, then, why) => (function again() {
    if (ok()) return then();
    if (performance.now() - started > 30000) return report({ error: why() });
    setTimeout(again, 50);
  })();
  const teamMenu = () => document.querySelector('#team-list details.menu');
  const lines = (el) => {
    const range = document.createRange();
    range.selectNodeContents(el);
    return new Set([...range.getClientRects()].map((r) => Math.round(r.top))).size;
  };
  // What reaches past the window's right edge, the deepest first: where the sideways scroll comes from. Not what a
  // box of its own clips (overflow other than visible), nor what a closed menu holds.
  const clipped = (el, right) => {
    for (let up = el.parentElement; up && up !== document.body; up = up.parentElement)
      if (getComputedStyle(up).overflowX !== 'visible' && up.getBoundingClientRect().right < right) return true;
    return false;
  };
  const past = () => {
    const edge = document.documentElement.clientWidth, out = [];
    const sticks = (el) => el.getBoundingClientRect().right > edge + 0.5 && !clipped(el, el.getBoundingClientRect().right);
    for (const el of document.querySelectorAll('body *')) {
      if (el.closest('[hidden]') || !el.getClientRects().length) continue;
      const shut = el.closest('details:not([open])');
      if (shut && !el.closest('summary')) continue;
      const r = el.getBoundingClientRect();
      if (r.width && sticks(el) && ![...el.children].some(sticks))
        out.push((el.id ? '#' + el.id : el.tagName.toLowerCase() + (el.className ? '.' + String(el.className).split(' ').join('.') : '')) +
          ' right ' + Math.round(r.right) + ': ' + (el.textContent || '').trim().slice(0, 60));
    }
    return out.slice(0, 8);
  };
  // Which menus are open as it reads: a refresh that rebuilt the team row closed would leave a case untested.
  const read = (name) => ({ name, gmOpen: document.getElementById('gm-fire-menu').open, teamOpen: !!(teamMenu() && teamMenu().open),
    scrollWidth: document.documentElement.scrollWidth, clientWidth: document.documentElement.clientWidth,
    past: past(), statusLines: lines(document.getElementById('gm-status')), said: document.getElementById('gm-fire-said').hidden ? '' : document.getElementById('gm-fire-said').textContent });
  const frames = (then) => requestAnimationFrame(() => requestAnimationFrame(then));
  wait(() => { const t = document.getElementById('manager-tools'); return t && !t.hidden && teamMenu() && !document.getElementById('gm-fire-menu').hidden; }, () => {
    document.querySelector('#nav [data-go="team"]').click();
    wait(() => !document.getElementById('maker').hidden && document.querySelector('#maker-outfit .catalog-top .now b'), () => frames(() => {
      const cases = [read('closed')];
      document.getElementById('gm-fire-menu').open = true;
      frames(() => {
        cases.push(read('gm-open'));
        document.getElementById('gm-fire-menu').open = false;
        // Opened as a person's click opens it: its summary keeps the focus, and a refresh then leaves the team's rows
        // as they are (renderManagerTools), rather than rebuilding this one closed before it's read.
        const summary = teamMenu().querySelector('summary');
        summary.focus();
        summary.click();
        frames(() => {
          cases.push(read('team-open'));
          summary.click();
          summary.blur();
          document.getElementById('gm-fire-menu').open = true;
          document.getElementById('gm-fire').click();
          wait(() => !document.getElementById('gm-fire-said').hidden, () => frames(() => {
            cases.push(read('gm-open-refused'));
            report({ cases, now: document.querySelector('#maker-outfit .catalog-top .now').textContent });
          }), () => 'the refusal was never said');
        });
      });
    }), () => 'the outfit maker never showed whom it dresses');
  }, () => document.body.dataset.locked ? 'the page is locked' : 'the team never showed with both Fire… menus');
})();
</script>`

type setupLayoutCase struct {
	Name                     string
	GMOpen, TeamOpen         bool
	ScrollWidth, ClientWidth int
	Past                     []string
	StatusLines              int
	Said                     string
}

// setupLayoutAt opens Setup in a headless Chrome width px wide, with the stand-in team, and gives what the reader read,
// each case with the menus it names open and the others closed. It skips without a chrome-headless-shell; the browser's
// path goes nowhere but startHeadlessChrome (TestEveryBrowserATestStartsGoesThroughTheHelper).
func setupLayoutAt(t *testing.T, width int) (cases []setupLayoutCase, now string) {
	t.Helper()
	chrome := headlessChrome()
	if chrome == "" {
		t.Skip("SMOLCORP_TEST_CHROME doesn't name a chrome-headless-shell: this test runs only on one named there")
	}
	d := newTestDeck(t)
	d.config.GuideDone = true
	if on := serve(t, d, call{method: "POST", target: "/setup/gm/manager?enabled=1", host: "localhost:7710", from: thisComputer,
		headers: map[string]string{setupHeader: "1"}}); on.Code != http.StatusOK {
		t.Fatalf("turning the manager on: %d %s", on.Code, on.Body)
	}
	readings := make(chan []byte, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/test-readings":
			body, _ := io.ReadAll(r.Body)
			select {
			case readings <- body:
			default:
			}
			return
		case "/setup/gm/team":
			w.Header().Set("Content-Type", "application/json")
			io.WriteString(w, setupLayoutTeam)
			return
		case "/setup/gm/fire":
			// A refusal as the core words one: something to say under the GM's row.
			http.Error(w, "Couldn't tell what General Manager's window holds, so nothing was sent. Look at it first.", http.StatusConflict)
			return
		case "/setup/state":
			// The hire's project as a running session, for the outfit maker to show.
			got := httptest.NewRecorder()
			(&router{deck: d}).ServeHTTP(got, r)
			var state map[string]any
			if err := json.Unmarshal(got.Body.Bytes(), &state); err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			state["sessions"] = []map[string]any{{"name": "proj-a", "state": "working", "key": 0, "agent": "claude", "model": "haiku", "role": "therapist"}}
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(state)
			return
		case "/setup":
			got := httptest.NewRecorder()
			(&router{deck: d}).ServeHTTP(got, r)
			for name, values := range got.Header() {
				w.Header()[name] = values
			}
			w.WriteHeader(got.Code)
			w.Write(bytes.Replace(got.Body.Bytes(), []byte("<head>"), []byte("<head>"+setupLayoutReader), 1))
			return
		}
		(&router{deck: d}).ServeHTTP(w, r)
	}))
	t.Cleanup(server.Close) // after the browser is killed: cleanups run last first

	d.mu.Lock()
	token := d.access.NewSetupToken()
	d.mu.Unlock()
	// Through the helper (T126CHROMEKILL1): never a window or a system dialog, and killed with all it started.
	browser := startHeadlessChrome(t, chrome, fmt.Sprintf("--window-size=%d,812", width), server.URL+"/setup#o="+token)
	var got struct {
		Error string
		Cases []setupLayoutCase
		Now   string
	}
	select {
	case body := <-readings:
		if err := json.Unmarshal(body, &got); err != nil {
			t.Fatalf("the page's readings: %v %s", err, body)
		}
	case <-browser.ended:
		t.Fatalf("Chrome ended first (%s): %s", browser.why, browser.said())
	case <-time.After(60 * time.Second):
		t.Fatalf("no readings from the page in a minute: %s", browser.said())
	}
	if got.Error != "" {
		t.Fatalf("at %d px: %s", width, got.Error)
	}
	for _, c := range got.Cases {
		t.Logf("at %d px, %s (GM's Fire… open %v, the hire's %v): scrollWidth %d, clientWidth %d, GM status %d lines, past the edge %q, said %q",
			width, c.Name, c.GMOpen, c.TeamOpen, c.ScrollWidth, c.ClientWidth, c.StatusLines, c.Past, c.Said)
	}
	if len(got.Cases) != 4 {
		t.Fatalf("at %d px, read %d cases, want 4", width, len(got.Cases))
	}
	open := map[string][2]bool{"closed": {false, false}, "gm-open": {true, false}, "team-open": {false, true}, "gm-open-refused": {true, false}}
	for _, c := range got.Cases {
		if want, ok := open[c.Name]; !ok || [2]bool{c.GMOpen, c.TeamOpen} != want {
			t.Fatalf("at %d px, %s was read with the GM's Fire… open %v and the hire's %v, want %v: that case wasn't tested",
				width, c.Name, c.GMOpen, c.TeamOpen, want)
		}
	}
	return got.Cases, got.Now
}

func TestSetupFitsAPhoneWithEitherFireMenuOpen(t *testing.T) {
	cases, now := setupLayoutAt(t, 375)
	if !strings.Contains(now, "As their desk, role or dress code says") {
		t.Fatalf("the outfit maker says %q: it doesn't show the person's own scope, the longest words in its box", now)
	}
	for _, c := range cases {
		if c.ScrollWidth > c.ClientWidth {
			t.Errorf("at 375 px, %s: the page scrolls sideways (scrollWidth %d, clientWidth %d); past the edge: %q",
				c.Name, c.ScrollWidth, c.ClientWidth, c.Past)
		}
	}
}

func TestSetupKeepsTheGMLineWideBesideItsOpenFireMenu(t *testing.T) {
	cases, _ := setupLayoutAt(t, 1280)
	for _, c := range cases {
		if c.ScrollWidth > c.ClientWidth {
			t.Errorf("at 1280 px, %s: the page scrolls sideways (scrollWidth %d, clientWidth %d); past the edge: %q",
				c.Name, c.ScrollWidth, c.ClientWidth, c.Past)
		}
		if c.StatusLines < 1 || c.StatusLines > 2 {
			t.Errorf("at 1280 px, %s: « Your General Manager is hired. » takes %d lines, want 1 or 2", c.Name, c.StatusLines)
		}
	}
	if refused := cases[3]; refused.Said == "" {
		t.Errorf("at 1280 px, the refused fire said nothing under the GM's row")
	}
}
