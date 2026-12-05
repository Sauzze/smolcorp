package desktop

import (
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// FXOWNERLISTVIS: Setup's search, and the owner's board's list file in sight. Since 1.26.0 the page's searchable()
// read every shown row's .detail, and T3 Code's and Agent windows' rows (Hires and roles, always shown) have none:
// it threw, so the search box found nothing, whatever was typed. And the list file sat folded, last, at the foot
// of Office and look. These rows build the page's own markup into a small DOM in node and run its own functions on it.

// setupMarkupDOM builds setup.html's markup (its <body>, up to its first script) into a small DOM, as document and $:
// elements with their text, ids, classes, data- and hidden, and the selectors the page's search and groups use
// (tags, #id, .class, [attr], [attr="v"], :first-child, :scope, descendant and > ). The page's path is in pagePath.
const setupMarkupDOM = `
const fs = require('fs');
const src = fs.readFileSync(pagePath, 'utf8');
const bodyAt = src.indexOf('<body');
const markup = src.slice(src.indexOf('>', bodyAt) + 1, src.indexOf('<script', bodyAt));
const VOID = new Set(['input', 'img', 'br', 'hr', 'meta', 'link', 'source', 'col', 'area', 'base', 'wbr', 'track', 'embed', 'param']);
const decode = (s) => s.replace(/&(#x?[0-9a-f]+|amp|lt|gt|quot|apos|nbsp);/gi, (_, e) => ({ amp: '&', lt: '<', gt: '>', quot: '"', apos: "'", nbsp: ' ' })[e.toLowerCase()]
  ?? String.fromCodePoint(e[1] === 'x' || e[1] === 'X' ? parseInt(e.slice(2), 16) : parseInt(e.slice(1), 10)));
class Text { constructor(t) { this.nodeType = 3; this.data = t; this.parentElement = null; } get textContent() { return this.data; } }
class El {
  constructor(tag, attrs) {
    this.nodeType = 1; this.tag = tag; this.attrs = attrs; this.childNodes = []; this.parentElement = null;
    this.dataset = {};
    for (const [k, v] of Object.entries(attrs)) if (k.startsWith('data-')) this.dataset[k.slice(5).replace(/-([a-z])/g, (_, c) => c.toUpperCase())] = v;
    this.hidden = 'hidden' in attrs;
    this.id = attrs.id || '';
  }
  get children() { return this.childNodes.filter((n) => n.nodeType === 1); }
  get firstChild() { return this.childNodes[0] || null; }
  get classes() { return (this.attrs.class || '').split(/\s+/).filter(Boolean); }
  get textContent() { return this.childNodes.map((n) => n.textContent).join(''); }
  all() { return this.children.flatMap((c) => [c, ...c.all()]); }
  matches(sel, scope) { return splitList(sel).some((one) => matchChain(this, chain(one), scope)); }
  closest(sel) { for (let el = this; el; el = el.parentElement) if (el.matches(sel)) return el; return null; }
  contains(other) { for (let el = other; el; el = el.parentElement) if (el === this) return true; return false; }
  querySelectorAll(sel) { return this.all().filter((el) => el.matches(sel, this)); }
  querySelector(sel) { return this.querySelectorAll(sel)[0] || null; }
}
const splitList = (sel) => sel.split(',').map((s) => s.trim()).filter(Boolean);
// A selector as its compounds, right to left, each with the combinator to its left.
const chain = (one) => {
  const parts = one.replace(/\s*>\s*/g, ' > ').split(/\s+/), out = [];
  let comb = ' ';
  for (let i = parts.length - 1; i >= 0; i--) {
    if (parts[i] === '>') { out[out.length - 1].comb = '>'; continue; }
    out.push({ sel: parts[i], comb: ' ' });
  }
  return out;
};
const one = (el, sel, scope) => {
  if (!el || el.nodeType !== 1) return false;
  let rest = sel;
  if (rest.startsWith(':scope')) { if (el !== scope) return false; rest = rest.slice(6); }
  if (rest.endsWith(':first-child')) { if (!el.parentElement || el.parentElement.children[0] !== el) return false; rest = rest.slice(0, -12); }
  const attrs = [];
  rest = rest.replace(/\[([\w-]+)(?:="([^"]*)")?\]/g, (_, n, v) => { attrs.push([n, v]); return ''; });
  const ids = [], classes = [];
  rest = rest.replace(/#([\w-]+)/g, (_, i) => { ids.push(i); return ''; }).replace(/\.([\w-]+)/g, (_, c) => { classes.push(c); return ''; });
  if (rest && rest !== '*' && rest !== el.tag) return false;
  return ids.every((i) => el.id === i) && classes.every((c) => el.classes.includes(c))
    && attrs.every(([n, v]) => n === 'hidden' ? el.hidden : n in el.attrs && (v === undefined || el.attrs[n] === v));
};
const matchChain = (el, parts, scope, at = 0) => {
  if (!one(el, parts[at].sel, scope)) return false;
  if (at === parts.length - 1) return true;
  if (parts[at].comb === '>') return matchChain(el.parentElement, parts, scope, at + 1);
  for (let up = el.parentElement; up; up = up.parentElement) if (matchChain(up, parts, scope, at + 1)) return true;
  return false;
};
const root = new El('body', {});
{
  let cur = root;
  const re = /<!--[\s\S]*?-->|<(\/?)([a-zA-Z][a-zA-Z0-9]*)((?:[^>"']|"[^"]*"|'[^']*')*)>|[^<]+|</g;
  for (let m; (m = re.exec(markup));) {
    if (m[0].startsWith('<!--')) continue;
    if (!m[2]) { const t = new Text(decode(m[0])); t.parentElement = cur; cur.childNodes.push(t); continue; }
    const tag = m[2].toLowerCase();
    if (m[1]) {
      let n = cur;
      while (n && n.tag !== tag) n = n.parentElement;
      if (!n) throw new Error('setup.html: a stray </' + tag + '>');
      cur = n.parentElement;
      continue;
    }
    const attrs = {};
    for (const a of m[3].matchAll(/([^\s=\/]+)(?:="([^"]*)"|='([^']*)')?/g)) attrs[a[1].toLowerCase()] = decode(a[2] ?? a[3] ?? '');
    const el = new El(tag, attrs);
    el.parentElement = cur;
    cur.childNodes.push(el);
    if (!VOID.has(tag) && !/\/\s*$/.test(m[3])) cur = el;
  }
  if (cur !== root) throw new Error('setup.html: <' + cur.tag + ' id="' + cur.id + '"> never closed');
}
const document = { querySelectorAll: (s) => root.querySelectorAll(s), querySelector: (s) => root.querySelector(s), getElementById: (id) => root.all().find((el) => el.id === id) || null };
const $ = (id) => document.getElementById(id);
// What a person sees of an element: no ancestor hidden, none folded to its heading.
const hiddenBy = (el) => { for (let up = el; up; up = up.parentElement) if (up.hidden) return up.tag + (up.id ? '#' + up.id : ''); return ''; };
`

// setupSearchFunctions are the page's own: searchable() and hideEmptyGroups(), whole, and the search box's lines that
// pick and order what it shows for the words typed (show(), in the .search boxes' loop).
func setupSearchFunctions(t *testing.T) string {
	t.Helper()
	page := pageSource(t, "setup.html")
	named := pageLine(t, page, "    const named = (s) => ")
	at := strings.Index(page, "\n      hits = searchable()")
	if at < 0 {
		t.Fatal("setup.html's search box no longer picks its hits with searchable(): update this test")
	}
	hits := page[at+1:]
	hits = hits[:strings.Index(hits, ";\n")+2]
	return pageFunction(t, page, "searchable") + pageFunction(t, page, "hideEmptyGroups") +
		"function searchFor(typed) {\n  const words = typed.trim().toLowerCase().split(/\\s+/).filter(Boolean);\n  let hits;\n" + named + hits + "  return hits;\n}\n"
}

// setupSearchRun runs body after the page's markup DOM and its search functions, and decodes what it printed as JSON.
func setupSearchRun(t *testing.T, body string, into any) {
	t.Helper()
	page, err := filepath.Abs(filepath.Join("..", "Resources", "web", "setup.html"))
	if err != nil {
		t.Fatal(err)
	}
	quoted, _ := json.Marshal(page)
	out := memoryNode(t, "const pagePath = "+string(quoted)+";\n"+setupMarkupDOM+setupSearchFunctions(t)+body)
	if err := json.Unmarshal([]byte(out), into); err != nil {
		t.Fatalf("node said: %s", out)
	}
}

// Search reads every row the page shows: none of them stops it. The page as it's served shows T3 Code's and Agent
// windows' rows (renderChoices shows them again once the state comes), and they have no .detail: searchable() threw on
// them, so the search box listed nothing for any word. Every row is shown here, as the page can show each, so a row
// added without a .detail or a .title is caught too, and a row without a .detail is found by its choice line.
// (Mutants: put back "el.querySelector('.detail').textContent"; drop the choice line.)
func TestSetupsSearchReadsEveryRowItShows(t *testing.T) {
	var got struct {
		Threw string
		Found int
		Said  []string
	}
	setupSearchRun(t, `
const out = { threw: '', found: 0, said: [] };
const each = () => {
  try {
    out.found = searchable().length;
    // A row without a .detail says what it does in its choice line, and is found by it: T3 Code's says what off does.
    out.said = searchFor('never looks for').map((h) => h.el.id);
  } catch (e) { out.threw = String(e && e.message || e); }
};
each();
// Every row shown, as the page can show each (the copies kept out of sight stay so: they're never found).
if (!out.threw) for (const el of root.all()) if (!el.closest('#also-elsewhere')) el.hidden = false;
if (!out.threw) each();
console.log(JSON.stringify(out));
`, &got)
	if got.Threw != "" {
		t.Fatalf("Setup's search throws on a row it shows, so it lists nothing for any word: %s", got.Threw)
	}
	if got.Found < 50 {
		t.Errorf("search found only %d settings", got.Found)
	}
	if !slices.Contains(got.Said, "step-t3code") {
		t.Errorf(`"never looks for" found %v, want T3 Code's row: a row without a .detail is found by its choice line`, got.Said)
	}
}

// The owner's board's list file has a group of its own near the top of General, by its plain name, never folded and
// never hidden: not in a [data-folds] group, no ancestor hidden, and kept by hideEmptyGroups (its one row is shown).
// (Mutants: put the group back in Office and look, last and folded; give it data-folds; put its row in General's
// "In the office", hidden with the GM off; hide its row.)
func TestTheOwnersListFileHasAGroupOfItsOwnAtTheTopOfGeneral(t *testing.T) {
	var got struct {
		Pane, Heading, HiddenBy, Folds string
		GroupAt                        int
		Title                          string
	}
	setupSearchRun(t, `
hideEmptyGroups();
const row = $('step-owner-list'), group = row && row.closest('.group, .card'), pane = row && row.closest('.pane');
const groups = pane ? pane.children.filter((el) => el.matches('.group, .card')) : [];
console.log(JSON.stringify(row ? {
  pane: pane.dataset.pane,
  heading: group.querySelector(':scope > h2, :scope > .card-head > h2')?.textContent.trim() || '',
  hiddenBy: hiddenBy(row),
  folds: row.closest('[data-folds]') ? row.closest('[data-folds]').id || row.closest('[data-folds]').tag : '',
  groupAt: groups.indexOf(group),
  title: row.querySelector('.title').textContent.trim(),
} : {}));
`, &got)
	if got.Pane != "general" {
		t.Fatalf("the list file's row is in %q, want General", got.Pane)
	}
	if got.Heading != "Owner's board: also show a list from a file" {
		t.Errorf("its group is headed %q", got.Heading)
	}
	if got.HiddenBy != "" {
		t.Errorf("it's hidden by %s", got.HiddenBy)
	}
	if got.Folds != "" {
		t.Errorf("it's in a group folded to its heading (%s)", got.Folds)
	}
	if got.GroupAt < 0 || got.GroupAt > 1 {
		t.Errorf("its group is General's group %d, want the first or the second", got.GroupAt)
	}
	if got.Title == "" {
		t.Error("its row has no title")
	}
}

// Search finds the list file by each word someone would type for it, as the search box lists it: its row, in its
// first twelve, shown where it is (no ancestor hidden) and in General. (Mutants: drop todo from its keywords; the
// search throwing, as above; the row hidden.)
func TestSetupsSearchFindsTheOwnersListFile(t *testing.T) {
	var got map[string]struct {
		Threw, Pane, HiddenBy, Where string
		At                           int
	}
	setupSearchRun(t, `
hideEmptyGroups();
const out = {};
for (const typed of ['board', 'list', 'todo', 'owner', 'Also show', 'file', "owner's board"]) {
  try {
    const hits = searchFor(typed), at = hits.findIndex((h) => h.el.id === 'step-owner-list');
    out[typed] = { at, pane: at < 0 ? '' : hits[at].pane, where: at < 0 ? '' : hits[at].where, hiddenBy: at < 0 ? '' : hiddenBy(hits[at].el) };
  } catch (e) { out[typed] = { threw: String(e && e.message || e), at: -1 }; }
}
console.log(JSON.stringify(out));
`, &got)
	for _, typed := range []string{"board", "list", "todo", "owner", "Also show", "file", "owner's board"} {
		hit, ok := got[typed]
		switch {
		case !ok:
			t.Errorf("%q: not searched", typed)
		case hit.Threw != "":
			t.Errorf("%q: the search threw: %s", typed, hit.Threw)
		case hit.At < 0:
			t.Errorf("%q: the list file's row isn't in what the search box lists", typed)
		case hit.Pane != "general" || hit.HiddenBy != "":
			t.Errorf("%q: found in %q (%s), hidden by %q", typed, hit.Pane, hit.Where, hit.HiddenBy)
		default:
			t.Logf("%q: #%d, %s", typed, hit.At+1, hit.Where)
		}
	}
}
