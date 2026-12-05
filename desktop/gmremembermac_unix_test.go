//go:build !windows

package desktop

import (
	"cmp"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

// ownSocket is desk id's socket on a tmux of Smolcorp's own (onOwnTmux), so Setup could restart it.
func ownSocket(id string) string {
	return filepath.Join(supportDir, hireSocketName(id, testCopyPort()))
}

// RTRMBFINALR1 N1: each desk the database rule counts after a restart, one whose row says its start opened the
// databases and one from before 1.26.6, is tagged "Restart to apply" in Setup and offered its restart, so the window's
// "restart it in Setup" can be done; Start here counts them. Once each started again with the opt-in off,
// the tags go and the login is let in.
func TestOnAMacSetupOffersTheRestartTheDatabaseWordsAskFor(t *testing.T) {
	turnOn(t, &rememberMindsTheDatabase)
	playSandboxedHere(t, true) // Start here reads a Mac's sandbox, on Linux too (startHereSandbox)
	saved := rememberDeskStopped
	rememberDeskStopped = func(Hire) bool { return false }
	t.Cleanup(func() { rememberDeskStopped = saved })
	photo := photoOn
	photoOn = false // desks whose profiles are current: no image tag beside
	t.Cleanup(func() { photoOn = photo })
	r := newRememberRig(t)
	r.remember("30")
	r.d.mu.Lock()
	r.d.config.LocalDatabaseAsksPassword = true
	r.d.config.save()
	r.d.mu.Unlock()
	carriedDeskSaying(t, "db0000000003", time.Now().UnixMicro(), "", "Ada", ownSocket("db0000000003"))
	carriedDeskSaying(t, "db0000000004", 0, startDatabaseOpen, "Bo", ownSocket("db0000000004"))
	if status, why := r.d.setDatabaseOptIn("0"); status != http.StatusNoContent {
		t.Fatalf("the opt-in off: %d %s", status, why)
	}
	r.restart()
	r.fresh()
	if in, _, said := r.letIn(nil); in || r.shown(said)["rememberSaid"] != rememberDatabaseRestart {
		t.Fatalf("after the restart: let in %v, the window shows %v", in, rememberKeysOf(r.shown(said)))
	}
	r.d.mu.Lock()
	offAt := r.d.config.DatabaseOptInOffAt
	r.d.mu.Unlock()
	hires := readRegistry(registryPath(), false).hires
	tags := toApply(false, true, hires, nil, offAt)
	known := restartToApplyKnown(false, hires, offAt)
	for id, want := range map[string]string{"db0000000003": databaseRestartBefore, "db0000000004": databaseRestartWords} {
		h := hires[slices.IndexFunc(hires, func(h Hire) bool { return h.ID == id })]
		_, _, why := restartRefusal(h, nil, nil, false, tags[id])
		if tags[id] != want || known[id] != want || why != "" {
			t.Errorf("%s: Setup's tag %q, Start here's %q, want %q; Restart in the sandbox refused: %q", h.Name, tags[id], known[id], want, why)
		}
	}
	if !strings.Contains(databaseRestartBefore, "before Smolcorp's update") || !strings.HasPrefix(databaseRestartBefore, "Restart to apply: ") {
		t.Errorf("the words for a desk from before the update: %q", databaseRestartBefore)
	}
	for _, c := range r.d.selfTest() {
		if c.ID == "sandbox" && !strings.HasPrefix(c.Detail, "2 desks started before a change") {
			t.Errorf("Start here: %+v", c)
		}
	}
	// The page's row offers each its restart with its tag, and the restart's own refusals pass the tag too: a third
	// such desk on the API key is refused for that alone, never as one in its sandbox already (nothing is started).
	answer := sandboxAnswer(t, r.d)
	for _, id := range []string{"db0000000003", "db0000000004"} {
		desks, _ := answer["desks"].([]any)
		i := slices.IndexFunc(desks, func(d any) bool { return d.(map[string]any)["id"] == id })
		if i < 0 || desks[i].(map[string]any)["apply"] != tags[id] || desks[i].(map[string]any)["restart"] != true {
			t.Errorf("%s on Setup's row: %v", id, answer["desks"])
		}
	}
	// A third such desk on the API key, which Setup can't restart: refused with the databases' reason and what to do,
	// not "to have it in its sandbox", which it is already; Start here counts it apart (RTRMBFINALR2 O3).
	sandboxedDeskRow(t, Hire{ID: "db0000000005", Name: "Cy", Account: apiKeyAccountName})
	cyWhy := "Cy works on the API key, which Smolcorp can't hand it again here. " + taggedFireAndHire
	if status, why := r.d.restartInSandbox("db0000000005"); status != http.StatusConflict || why != cyWhy {
		t.Errorf("Restart in the sandbox for a desk from before the update on the API key: %d %v", status, why)
	}
	if desk := setupDesk(t, r.d, "db0000000005"); desk["apply"] != databaseRestartBefore || desk["restartWhy"] != cyWhy || desk["restart"] != nil {
		t.Errorf("Cy on Setup's row: %v", desk)
	}
	if detail := startHereSandbox(r.d); detail != "3 desks started before a change on this Mac, and keep what their sandbox allowed then. "+
		"Restart them in Hires and roles, under Sandbox. Setup can't restart 1 of them: fire it and hire it again." {
		t.Errorf("Start here, with one desk Setup can't restart: %q", detail)
	}

	// Each started again with the opt-in off: its start says so in its row, with the process it made, which runs.
	for _, h := range []Hire{{ID: "db0000000003", Name: "Ada"}, {ID: "db0000000004", Name: "Bo"}, {ID: "db0000000005", Name: "Cy", Account: apiKeyAccountName}} {
		h.TmuxPane, _ = deskAgent(t)
		h.TmuxPaneStarted, h.StartDatabase = paneStartedAt(h.TmuxPane), startDatabaseShut
		sandboxedDeskRow(t, h)
	}
	hires = readRegistry(registryPath(), false).hires
	if tags := toApply(false, true, hires, nil, offAt); len(tags) != 0 {
		t.Errorf("restarted: still tagged %v", tags)
	}
	r.fresh()
	if in, _, said := r.letIn(nil); !in {
		t.Errorf("restarted: still a click %v", rememberKeysOf(r.shown(said)))
	}
}

// sandboxedDeskRow writes h's registry row as a desk in its sandbox at work, on a tmux of Smolcorp's own, in place of any row
// of its id.
func sandboxedDeskRow(t *testing.T, h Hire) {
	t.Helper()
	h.Role, h.Folder, h.State, h.Sandboxed, h.TmuxSocket = cmp.Or(h.Role, "builder"), keptPath(homeDir), "working", true, ownSocket(h.ID)
	file := readRegistry(registryPath(), true)
	file.hires = append(slices.DeleteFunc(file.hires, func(r Hire) bool { return r.ID == h.ID }), h)
	if err := file.save(registryPath()); err != nil {
		t.Fatal(err)
	}
}

// setupDesk is desk id as Setup's Sandbox row shows it, nil if it isn't there.
func setupDesk(t *testing.T, d *Deck, id string) map[string]any {
	t.Helper()
	desks, _ := sandboxAnswer(t, d)["desks"].([]any)
	if i := slices.IndexFunc(desks, func(d any) bool { return d.(map[string]any)["id"] == id }); i >= 0 {
		return desks[i].(map[string]any)
	}
	return nil
}

// startHereSandbox is Start here's Sandbox line. A row reading it plays a Mac's sandbox (playSandboxedHere), whose
// bubblewrap check passes: on Linux, Start here otherwise says Smolcorp's bubblewrap isn't set up (sandboxLine), which
// is right there, in place of the Mac's words these rows check.
func startHereSandbox(d *Deck) string {
	for _, c := range d.selfTest() {
		if c.ID == "sandbox" {
			return c.Detail
		}
	}
	return ""
}

// RTRMBFINALR2 O2: a row saying its start didn't open the databases is trusted only while it's the running start's.
// A start writes its word after it, with its pane, so a restart with the opt-in on whose row save failed leaves an
// earlier start's "shut" and pane. Once the opt-in is off and the core restarted, that desk gets a click, and Setup
// tags it and offers its restart. The same row is let in while its pane's process runs, and not once that pid runs
// a process started at another time.
func TestOnAMacAStaleShutRowGivesAClickAndATag(t *testing.T) {
	turnOn(t, &rememberMindsTheDatabase)
	playSandboxedHere(t, true) // Start here reads a Mac's sandbox, on Linux too (startHereSandbox)
	saved := rememberDeskStopped
	rememberDeskStopped = func(Hire) bool { return false }
	t.Cleanup(func() { rememberDeskStopped = saved })
	photo := photoOn
	photoOn = false // desks whose profiles are current: no image tag beside
	t.Cleanup(func() { photoOn = photo })
	r := newRememberRig(t)
	r.remember("30")
	const id = "db0000000003"
	// Its earlier start, with the opt-in off: the row says so, with that start's process.
	earlier, end := deskAgent(t)
	sandboxedDeskRow(t, Hire{ID: id, Name: "Ada", TmuxPane: earlier, TmuxPaneStarted: paneStartedAt(earlier), StartDatabase: startDatabaseShut})
	// The opt-in on, and the desk restarted, its checks opening the databases; the row's save failed, so it still says
	// the earlier start's word and process, which is gone. The restart's process is one no row names.
	r.d.mu.Lock()
	r.d.config.LocalDatabaseAsksPassword = true
	r.d.config.save()
	r.d.mu.Unlock()
	end()
	deskAgent(t)
	if status, why := r.d.setDatabaseOptIn("0"); status != http.StatusNoContent {
		t.Fatalf("the opt-in off: %d %s", status, why)
	}
	r.restart()
	r.fresh()
	if in, _, said := r.letIn(nil); in || r.shown(said)["rememberSaid"] != rememberDatabaseRestart {
		t.Errorf("a stale shut row after the restart: let in %v, the window shows %v", in, rememberKeysOf(r.shown(said)))
	}
	r.d.mu.Lock()
	offAt := r.d.config.DatabaseOptInOffAt
	r.d.mu.Unlock()
	hires := readRegistry(registryPath(), false).hires
	if tags := toApply(false, true, hires, nil, offAt); tags[id] != databaseRestartUnsure {
		t.Errorf("Setup's tag for a stale shut row: %q", tags[id])
	}
	if desk := setupDesk(t, r.d, id); desk["apply"] != databaseRestartUnsure || desk["restart"] != true {
		t.Errorf("a stale shut row on Setup's row: %v", desk)
	}
	// One desk: "keeps what its", "Restart it" (RTRMBFINALR3's grammar nit).
	if detail := startHereSandbox(r.d); detail != "1 desk started before a change on this Mac, and keeps what its sandbox "+
		"allowed then. Restart it in Hires and roles, under Sandbox." {
		t.Errorf("Start here, with a stale shut row: %q", detail)
	}

	// The running start's row: let in, and no tag.
	pid, _ := deskAgent(t)
	sandboxedDeskRow(t, Hire{ID: id, Name: "Ada", TmuxPane: pid, TmuxPaneStarted: paneStartedAt(pid), StartDatabase: startDatabaseShut})
	r.fresh()
	if in, _, said := r.letIn(nil); !in {
		t.Errorf("a shut row whose process runs: a click %v", rememberKeysOf(r.shown(said)))
	}
	if tags := toApply(false, true, readRegistry(registryPath(), false).hires, nil, offAt); len(tags) != 0 {
		t.Errorf("a shut row whose process runs: tagged %v", tags)
	}
	// That pid, but its row says another start time (a pid used again): the row isn't the running start's.
	sandboxedDeskRow(t, Hire{ID: id, Name: "Ada", TmuxPane: pid, TmuxPaneStarted: paneStartedAt(pid) - 1, StartDatabase: startDatabaseShut})
	r.fresh()
	if in, _, said := r.letIn(nil); in || r.shown(said)["rememberSaid"] != rememberDatabaseRestart {
		t.Errorf("a shut row whose pid runs a later process: let in %v, the window shows %v", in, rememberKeysOf(r.shown(said)))
	}
}

// RTRMBFINALR2 O3: Setup can't restart the hired GM, a desk on the API key, or one whose account is gone, so for one
// tagged "Restart to apply" it says it keeps what its sandbox allowed until it stops, and to fire it and hire it again,
// whatever the tag: the databases', SSH's, the images' or two of them (RTRMBFINALR3 O3); when every tagged desk is
// such, Start here says Setup can't restart it.
func TestOnAMacTheDatabaseRestartWordsForDesksSetupCantRestart(t *testing.T) {
	turnOn(t, &rememberMindsTheDatabase)
	playSandboxedHere(t, true) // Start here reads a Mac's sandbox, on Linux too (startHereSandbox)
	saved := rememberDeskStopped
	rememberDeskStopped = func(Hire) bool { return false }
	t.Cleanup(func() { rememberDeskStopped = saved })
	photo := photoOn
	photoOn = false
	t.Cleanup(func() { photoOn = photo })
	r := newRememberRig(t)
	r.d.mu.Lock()
	r.d.config.LocalDatabaseAsksPassword = true
	r.d.config.save()
	r.d.mu.Unlock()
	if status, why := r.d.setDatabaseOptIn("0"); status != http.StatusNoContent {
		t.Fatalf("the opt-in off: %d %s", status, why)
	}
	// Desks from before the update, which didn't say when they started: each counts (databaseRestartBefore).
	for _, c := range []struct {
		h    Hire
		want string
	}{
		{Hire{ID: "db0000000003", Name: "Ada", Role: gmRole}, "Your General Manager isn't restarted here, as its token would stop working. " + taggedFireAndHireGM},
		{Hire{ID: "db0000000004", Name: "Bo", Account: apiKeyAccountName}, "Bo works on the API key, which Smolcorp can't hand it again here. " + taggedFireAndHire},
		{Hire{ID: "db0000000005", Name: "Cy", Account: "gone"}, "Cy's Claude account, gone, isn't in Setup's list any more. " + taggedFireAndHire},
	} {
		sandboxedDeskRow(t, c.h)
		h := c.h
		h.Sandboxed, h.TmuxSocket = true, ownSocket(h.ID)
		for _, words := range []string{databaseRestartWords, databaseRestartBefore, databaseRestartUnsure,
			databaseRestartBefore + " " + imageRestartAlso, macSSHTag, imageRestartWords, imageRestartGM,
			databaseTagBeside(macSSHTag, databaseRestartWords)} {
			if _, _, why := restartRefusal(h, nil, nil, false, words); why != c.want {
				t.Errorf("%s, tagged %q: %q, want %q", h.Name, words, why, c.want)
			}
		}
		if desk := setupDesk(t, r.d, h.ID); desk["apply"] != databaseRestartBefore || desk["restartWhy"] != c.want {
			t.Errorf("%s on Setup's row: %v", h.Name, desk)
		}
	}
	// A tagged desk not in its sandbox (one taken into T3 Code, its row saying its start opened them) keeps "to have
	// it in its sandbox": the tags' ending is for a desk in its sandbox alone.
	t3 := Hire{ID: "db0000000006", Name: "Di", Role: "builder", Sandboxed: true, Engine: t3Engine, StartDatabase: startDatabaseOpen}
	if _, _, why := restartRefusal(t3, nil, nil, false, databaseRestartWords); why != "Di runs in T3 Code, which has no sandbox. To have it in its sandbox, fire it and hire it again." {
		t.Errorf("a desk in T3 Code, tagged: %q", why)
	}
	// The ending's own words: why (it doesn't start again by itself) and what to do, with no tag named.
	if taggedFireAndHire != "It keeps what its sandbox allowed when it started until it stops, so fire it and hire it again." ||
		taggedFireAndHireGM != taggedFireAndHire[:len(taggedFireAndHire)-1]+" on Easy setup." {
		t.Errorf("the tags' ending: %q, the GM's %q", taggedFireAndHire, taggedFireAndHireGM)
	}
	if detail := startHereSandbox(r.d); detail != "3 desks started before a change on this Mac, and keep what their sandbox allowed then. "+
		"Setup can't restart them: fire them and hire them again, or let them finish." {
		t.Errorf("Start here, with only desks Setup can't restart: %q", detail)
	}
}

// macSSHTag is Setup's SSH tag on a Mac (restartToApplyKnown).
const macSSHTag = "Restart to apply: Remote Login was turned on after this desk started, so it can still use your SSH keys."

// loginBesideSetup is a rig for putting the login window beside Setup's row, on a Mac with desks in their sandbox: a
// GM remembered, the opt-in turned on and off, and no desk found stopped. optIn turns the opt-in on ("1") or off
// ("0"); said is what the window says (rememberSaid) and what the Allow with Remember's 409 says.
func loginBesideSetup(t *testing.T) (r *rmbRig, optIn func(string), said func() (any, string)) {
	t.Helper()
	turnOn(t, &rememberMindsTheDatabase, &desksSandboxedHere)
	saved := rememberDeskStopped
	rememberDeskStopped = func(Hire) bool { return false }
	t.Cleanup(func() { rememberDeskStopped = saved })
	photo := photoOn
	photoOn = false
	t.Cleanup(func() { photoOn = photo })
	r = newRememberRig(t)
	r.remember("30")
	optIn = func(on string) {
		t.Helper()
		if on == "1" {
			r.d.mu.Lock()
			r.d.config.LocalDatabaseAsksPassword = true
			r.d.config.save()
			r.d.mu.Unlock()
			return
		}
		if status, why := r.d.setDatabaseOptIn(on); status != http.StatusNoContent {
			t.Fatalf("the opt-in %s: %d %s", on, status, why)
		}
	}
	optIn("1")
	optIn("0")
	// What the window says, and the Allow with Remember's 409.
	said = func() (any, string) {
		t.Helper()
		r.fresh()
		in, _, said := r.letIn(nil)
		if in {
			t.Error("a desk can reach the databases: let in without a click")
		}
		words := r.shown(said)["rememberSaid"]
		w := r.answer(said, "allow&remember=30")
		why, _ := words.(string)
		if w.Code != http.StatusConflict || why == "" || !strings.Contains(w.Body.String(), why) {
			why = w.Body.String()
		}
		return words, why
	}
	return r, optIn, said
}

// FXRMBFINALR4, the ruling of 4 Dec: the login window never says otherwise than Setup. For a desk the database rule
// counts that Setup offers its Restart, it says to restart it in Setup; for one Setup can't restart (a desk on the API
// key, the hired GM), to fire it and hire it again. Both read restartRefusal, the function Setup's row reads. With one
// desk of each, or while the opt-in is on (Setup tags none then), it can't tell, and says both. The Allow with
// Remember says the same.
func TestOnAMacTheLoginSaysWhatSetupSaysOfTheDesk(t *testing.T) {
	r, optIn, said := loginBesideSetup(t)
	const id, other = "db0000000003", "db0000000004"
	for _, c := range []struct {
		name string
		h    Hire
	}{
		{"a desk Setup can restart", Hire{ID: id, Name: "Ada"}},
		{"a desk on the API key", Hire{ID: id, Name: "Ada", Account: apiKeyAccountName}},
		{"the hired GM", Hire{ID: id, Name: "Ada", Role: gmRole}},
	} {
		h := c.h
		h.StartDatabase = startDatabaseOpen
		sandboxedDeskRow(t, h)
		desk := setupDesk(t, r.d, id)
		want := map[bool]string{true: rememberDatabaseRestart, false: rememberDatabaseFire}[desk["restart"] == true]
		if desk["apply"] != databaseRestartWords || (desk["restart"] == true) == (desk["restartWhy"] != nil) {
			t.Errorf("%s on Setup's row: %v", c.name, desk)
		}
		if words, allow := said(); words != want || allow != want {
			t.Errorf("%s, Setup offering its Restart %v: the window says %v, the Allow %q", c.name, desk["restart"], words, allow)
		}
	}
	// The cases the brief names come out each way (the loop above reads Setup, so it can't miss one by itself).
	sandboxedDeskRow(t, Hire{ID: id, Name: "Ada", StartDatabase: startDatabaseOpen})
	if words, _ := said(); words != rememberDatabaseRestart {
		t.Errorf("a desk Setup can restart: %v", words)
	}
	// Beside it, a start of this core's that opened them, with no row yet: the window can't tell what Setup offers it.
	checked.Lock()
	checked.desks["db0000000009"] = sandboxChecked{Database: true}
	checked.Unlock()
	if words, _ := said(); words != rememberDatabaseOpen {
		t.Errorf("a desk Setup can restart, and a start under way: %v", words)
	}
	deskChecksForgotten("db0000000009")
	// An ask read with none open, then the desk's row: the Allow with Remember looks again, in the same words.
	file := readRegistry(registryPath(), true)
	file.hires = nil
	if err := file.save(registryPath()); err != nil {
		t.Fatal(err)
	}
	r.fresh()
	r.d.mu.Lock()
	r.d.gmHand = gmByHandState{}
	r.d.mu.Unlock()
	ask, _ := r.d.asks.addRead(askGM, r.facts.folder, askAsker{tried: true, sandbox: sandboxOutside}, r.d.withDatabaseOpen(r.facts),
		claimsOf(claimsQuery(r.facts)))
	if ask == nil || ask.whyNot != "" {
		t.Fatalf("the ask, read with no desk open: %v", ask)
	}
	sandboxedDeskRow(t, Hire{ID: id, Name: "Ada", StartDatabase: startDatabaseOpen})
	if key, status, why := r.d.allowAndRemember(ask, 30); key != "" || status != http.StatusConflict || why != rememberDatabaseRestart {
		t.Errorf("Allow with Remember, a desk Setup can restart opened since the ask: %q %d %q", key, status, why)
	}
	// With it, another desk Setup can't restart: the sentence with both.
	sandboxedDeskRow(t, Hire{ID: other, Name: "Bo", Account: apiKeyAccountName, StartDatabase: startDatabaseOpen})
	if words, allow := said(); words != rememberDatabaseOpen || allow != rememberDatabaseOpen {
		t.Errorf("one desk of each: the window says %v, the Allow %q", words, allow)
	}
	file = readRegistry(registryPath(), true)
	file.hires = slices.DeleteFunc(file.hires, func(h Hire) bool { return h.ID == id })
	if err := file.save(registryPath()); err != nil {
		t.Fatal(err)
	}
	if words, _ := said(); words != rememberDatabaseFire {
		t.Errorf("a desk on the API key alone: %v", words)
	}
	// The opt-in on again: Setup tags no desk and offers no Restart, so the window can't name one.
	optIn("1")
	if desk := setupDesk(t, r.d, other); desk != nil && desk["apply"] != nil {
		t.Errorf("the opt-in on, Setup's row: %v", desk)
	}
	if words, allow := said(); words != rememberDatabaseOpen || allow != rememberDatabaseOpen {
		t.Errorf("the opt-in on: the window says %v, the Allow %q", words, allow)
	}
	// And with no desk counted, the opt-in alone holds it: the window says to turn it off (RTRMBFINALR4 O2).
	file = readRegistry(registryPath(), true)
	file.hires = nil
	if err := file.save(registryPath()); err != nil {
		t.Fatal(err)
	}
	if words, allow := said(); words != rememberDatabaseOptIn || allow != rememberDatabaseOptIn {
		t.Errorf("the opt-in on, no desk: the window says %v, the Allow %q", words, allow)
	}
	// But a start of this core's that opened them would still run once it's off: the window can't name it.
	deskOpenedTheDatabases(t, "db0000000009")
	if words, allow := said(); words != rememberDatabaseOpen || allow != rememberDatabaseOpen {
		t.Errorf("the opt-in on, a start under way: the window says %v, the Allow %q", words, allow)
	}
	deskChecksForgotten("db0000000009")
	// Nor when the opt-in went off and on again since the look: a desk from before the update that started after the
	// off the look knew, and before this one, counts now, and the look didn't see it.
	now := time.Now()
	r.d.mu.Lock()
	r.d.config.DatabaseOptInOffAt = now.Add(-time.Hour).UnixMicro()
	r.d.mu.Unlock()
	sandboxedDeskRow(t, Hire{ID: id, Name: "Ada", TmuxPaneStarted: now.Add(-30 * time.Minute).UnixMicro()})
	look := r.d.databaseLookNow()
	optIn("0")
	optIn("1")
	r.d.mu.Lock()
	words := r.d.databaseOpenSaid(look)
	r.d.mu.Unlock()
	if look.rows || !r.d.databaseLookNow().rows || words != rememberDatabaseOpen {
		t.Errorf("the opt-in off and on since the look: rows then %v, the window says %q", look.rows, words)
	}
}

// RTRMBFINALR4 N1 and O1: the window judges a desk with Setup's roles and saved accounts. A desk on a saved second
// Claude account is one Setup restarts; one whose role's agent is now Codex is one it can't, and the window says to
// fire it. (With Setup's sandbox switch off, see TestOnAMacWithSetupsSandboxSwitchOffTheLoginSaysToTurnItOnFirst.)
func TestOnAMacTheLoginJudgesWithSetupsAccountsAndRoles(t *testing.T) {
	r, _, said := loginBesideSetup(t)
	const id = "db0000000005"
	setConfig := func(f func(c *Config)) {
		r.d.mu.Lock()
		f(r.d.config)
		r.d.mu.Unlock()
	}

	// A desk on a saved second Claude account: Setup offers its Restart, and the window says so.
	work := filepath.Join(homeDir, ".claude-work")
	if err := os.MkdirAll(work, 0o700); err != nil {
		t.Fatal(err)
	}
	setConfig(func(c *Config) { c.ClaudeProfiles = []claudeProfile{{Name: "Work", Dir: work}} })
	sandboxedDeskRow(t, Hire{ID: id, Name: "Ada", Account: "Work", StartDatabase: startDatabaseOpen})
	if desk := setupDesk(t, r.d, id); desk == nil || desk["apply"] != databaseRestartWords || desk["restart"] != true {
		t.Errorf("a desk on a saved second account, Setup's row: %v", desk)
	}
	if words, allow := said(); words != rememberDatabaseRestart || allow != rememberDatabaseRestart {
		t.Errorf("a desk on a saved second account: the window says %v, the Allow %q", words, allow)
	}

	// Its role's agent now Codex: Setup refuses its Restart, and the window says to fire it.
	setConfig(func(c *Config) {
		i := slices.IndexFunc(c.Roles, func(role Role) bool { return role.ID == "builder" })
		if i < 0 {
			c.Roles = append(c.Roles, Role{ID: "builder", Name: "Builder"})
			i = len(c.Roles) - 1
		}
		c.Roles[i].Agent = string(Codex)
	})
	sandboxedDeskRow(t, Hire{ID: id, Name: "Ada", StartDatabase: startDatabaseOpen})
	if desk := setupDesk(t, r.d, id); desk == nil || desk["restart"] == true || desk["restartWhy"] != notOnAMacYet(Codex, true) {
		t.Errorf("a desk whose role is now Codex's, Setup's row: %v", desk)
	}
	if words, allow := said(); words != rememberDatabaseFire || allow != rememberDatabaseFire {
		t.Errorf("a desk whose role is now Codex's: the window says %v, the Allow %q", words, allow)
	}
}

// RTRMBFINALR5 O1, option (b) of the ruling of 4 Dec: with Setup's sandbox switch off, Setup refuses every
// desk's Restart and says to turn the sandbox on first, and a desk fired and hired again then would start with no
// sandbox, so it would no longer count and the next login would be remembered. So for every desk the database rule
// counts, whatever Setup offers it once the switch is on, the window and the Allow's 409 say to turn the switch on
// first, by Setup's own labels: never "fire it and hire it again" alone, nor only "restart it". With the switch on
// again, each gets what Setup offers it then, which shows each case is the one it's named.
func TestOnAMacWithSetupsSandboxSwitchOffTheLoginSaysToTurnItOnFirst(t *testing.T) {
	// The labels the words quote are Setup's: the switch's title in the Sandbox section of Hires and roles (repoText
	// folds the page's whitespace).
	page := repoText(t, "Resources", "web", "setup.html")
	tab := strings.Index(page, `<section class="pane" data-pane="team" data-title="Hires and roles">`)
	tabEnd := len(page)
	if tab >= 0 {
		if i := strings.Index(page[tab+1:], `<section class="pane"`); i >= 0 {
			tabEnd = tab + 1 + i
		}
	}
	section := strings.Index(page, `<div class="group" id="sandbox-section"> <h2>Sandbox</h2>`)
	step, next := strings.Index(page, `<div class="step" id="step-sandbox"`), strings.Index(page, `<div class="step" id="step-remote-login"`)
	if tab < 0 || section < tab || section > tabEnd || step < section || next < step ||
		!strings.Contains(page[step:next], `<div class="title">Start desks in their sandbox</div>`) {
		t.Errorf("Setup's sandbox switch isn't \"Start desks in their sandbox\", under Hires and roles, then Sandbox")
	}
	if !strings.HasSuffix(rememberDatabaseSandboxOff, `still runs: first turn on "Start desks in their sandbox" in Setup, `+
		`under Hires and roles, then Sandbox; after that, restart that desk there, or fire it and hire it again if Setup `+
		`has no Restart for it.`) {
		t.Errorf("the window's words with the switch off: %q", rememberDatabaseSandboxOff)
	}

	r, optIn, said := loginBesideSetup(t)
	const id, other = "db0000000006", "db0000000007"
	switchOff := func(off bool) {
		r.d.mu.Lock()
		r.d.config.SandboxOff = off
		r.d.mu.Unlock()
	}
	for _, c := range []struct {
		name string
		h    Hire
		on   string // what the window says once the switch is on
	}{
		{"a desk Setup restarts once it's on", Hire{ID: id, Name: "Ada"}, rememberDatabaseRestart},
		{"a desk on the API key", Hire{ID: id, Name: "Ada", Account: apiKeyAccountName}, rememberDatabaseFire},
		{"the hired GM", Hire{ID: id, Name: "Ada", Role: gmRole}, rememberDatabaseFire},
		{"a desk whose account is gone from Setup's list", Hire{ID: id, Name: "Ada", Account: "Gone"}, rememberDatabaseFire},
	} {
		h := c.h
		h.StartDatabase = startDatabaseOpen
		sandboxedDeskRow(t, h)
		switchOff(true)
		if desk := setupDesk(t, r.d, id); desk == nil || desk["restart"] == true || desk["restartWhy"] != sandboxOffToRestart {
			t.Errorf("the switch off, %s: Setup's row %v", c.name, desk)
		}
		if words, allow := said(); words != rememberDatabaseSandboxOff || allow != rememberDatabaseSandboxOff {
			t.Errorf("the switch off, %s: the window says %v, the Allow %q", c.name, words, allow)
		}
		switchOff(false)
		if words, allow := said(); words != c.on || allow != c.on {
			t.Errorf("the switch on, %s: the window says %v, the Allow %q", c.name, words, allow)
		}
	}

	// One desk of each, and then a start of this core's beside them that no row names yet: the same words.
	switchOff(true)
	sandboxedDeskRow(t, Hire{ID: id, Name: "Ada", StartDatabase: startDatabaseOpen})
	sandboxedDeskRow(t, Hire{ID: other, Name: "Bo", Account: apiKeyAccountName, StartDatabase: startDatabaseOpen})
	if words, allow := said(); words != rememberDatabaseSandboxOff || allow != rememberDatabaseSandboxOff {
		t.Errorf("the switch off, one desk of each: the window says %v, the Allow %q", words, allow)
	}
	deskOpenedTheDatabases(t, "db0000000009")
	if words, allow := said(); words != rememberDatabaseSandboxOff || allow != rememberDatabaseSandboxOff {
		t.Errorf("the switch off, a start under way: the window says %v, the Allow %q", words, allow)
	}
	deskChecksForgotten("db0000000009")
	// The opt-in on too: still the switch first.
	optIn("1")
	if words, allow := said(); words != rememberDatabaseSandboxOff || allow != rememberDatabaseSandboxOff {
		t.Errorf("the switch off and the opt-in on: the window says %v, the Allow %q", words, allow)
	}
	// But with no desk counted, the opt-in alone holds it, and turning it off ends it, whatever the switch.
	file := readRegistry(registryPath(), true)
	file.hires = nil
	if err := file.save(registryPath()); err != nil {
		t.Fatal(err)
	}
	if words, allow := said(); words != rememberDatabaseOptIn || allow != rememberDatabaseOptIn {
		t.Errorf("the switch off, the opt-in on and no desk: the window says %v, the Allow %q", words, allow)
	}
}

// RTRMBFINALR3 O4: a desk with both SSH's tag and the databases' shows both on Setup's row, whether this core's checks
// found its start opened the databases or its row says so; Start here counts it once, and its refusal, where Setup
// can't restart it, is the tags' one ending.
func TestOnAMacADeskWithTheSSHAndTheDatabaseTagsShowsBoth(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("Setup's SSH words on a Mac")
	}
	turnOn(t, &rememberMindsTheDatabase, &desksSandboxedHere)
	saved := rememberDeskStopped
	rememberDeskStopped = func(Hire) bool { return false }
	t.Cleanup(func() { rememberDeskStopped = saved })
	photo := photoOn
	photoOn = false
	t.Cleanup(func() { photoOn = photo })
	r := newRememberRig(t)
	freshChecks(t)
	if status, why := r.d.setDatabaseOptIn("0"); status != http.StatusNoContent {
		t.Fatalf("the opt-in off: %d %s", status, why)
	}
	// Ada's checks found its start opened the databases, its row not yet written (a start under way); Bo's row says
	// so. Both started before Remote Login answered.
	sandboxedDeskRow(t, Hire{ID: "db0000000003", Name: "Ada"})
	sandboxedDeskRow(t, Hire{ID: "db0000000004", Name: "Bo", Account: apiKeyAccountName, StartDatabase: startDatabaseOpen})
	checked.Lock()
	checked.desks["db0000000003"] = sandboxChecked{Database: true}
	checked.desks["db0000000004"] = sandboxChecked{}
	checked.remoteLogin, checked.remoteLoginAt, checked.remoteLoginNew = true, time.Now(), time.Hour
	checked.Unlock()
	both := macSSHTag + " It also started while your local databases were allowed, so it can still reach them."
	if got := databaseTagBeside(macSSHTag, databaseRestartWords); got != both {
		t.Errorf("both tags: %q", got)
	}
	for _, id := range []string{"db0000000003", "db0000000004"} {
		if desk := setupDesk(t, r.d, id); desk["apply"] != both {
			t.Errorf("%s on Setup's row: %v", id, desk)
		}
	}
	bo := "Bo works on the API key, which Smolcorp can't hand it again here. " + taggedFireAndHire
	if desk := setupDesk(t, r.d, "db0000000004"); desk["restartWhy"] != bo {
		t.Errorf("Bo's refusal: %v", desk["restartWhy"])
	}
	if detail := startHereSandbox(r.d); !strings.HasPrefix(detail, "2 desks started before a change on this Mac") {
		t.Errorf("Start here: %q", detail)
	}
	// The other two database words, beside SSH's.
	for words, also := range map[string]string{
		databaseRestartBefore: "It also started before Smolcorp's update, so it may still reach your local databases.",
		databaseRestartUnsure: "Smolcorp also can't tell whether it started while your local databases were allowed, so it may still reach them.",
	} {
		if got := databaseTagBeside(macSSHTag, words); got != macSSHTag+" "+also {
			t.Errorf("SSH's tag beside %q: %q", words, got)
		}
		if got := databaseTagBeside("", words); got != words {
			t.Errorf("no tag beside %q: %q", words, got)
		}
	}
}
