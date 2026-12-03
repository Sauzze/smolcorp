package desktop

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestKeyCountsInJSON(t *testing.T) {
	for text, want := range map[string]KeyCount{`"auto"`: Auto, `6`: 6, `9`: 9, `7`: Auto, `"nine"`: Auto, `null`: Auto} {
		var got KeyCount
		if err := json.Unmarshal([]byte(text), &got); err != nil || got != want {
			t.Errorf("%s read as %d, want %d", text, got, want)
		}
	}
	if text, _ := json.Marshal(Auto); string(text) != `"auto"` {
		t.Errorf("Auto is written %s, want \"auto\"", text)
	}
}

func TestALayoutIsCheckedBeforeItsKept(t *testing.T) {
	layout, err := parseLayout([]byte(`{"keys": 7, "dial": false, "rows": [
		{"tall": true, "buttons": [
			{"id": "accept", "width": 9},
			{"id": "accept"},
			{"id": "rm-rf"},
			{"id": "custom-a1", "text": "  /compact  ", "label": "a label far longer than sixteen", "agents": ["claude", "skynet"]},
			{"id": "custom-b2", "text": "/compact\nrm -rf ~"},
			{"id": "custom-c3", "key": "f13"},
			{"id": "custom-d4", "key": "shift-tab", "agents": ["claude", "codex", "gemini", "opencode", "grok"]},
			{"id": "custom-e5", "text": "/review"}
		]},
		{"buttons": []}, {"buttons": [{"id": "up"}]}, {"buttons": [{"id": "down"}]}, {"buttons": [{"id": "esc"}]}, {"buttons": [{"id": "send"}]}
	]}`))
	if err != nil {
		t.Fatal(err)
	}
	want := Layout{Keys: Auto, Dial: false, Stick: true, Rows: []ButtonRow{
		{Tall: true, Buttons: []Button{
			{ID: "accept", Width: 1},
			{ID: "custom-a1", Width: 1, Label: "a label far long", Text: "/compact", Agents: []string{"claude"}},
			{ID: "custom-d4", Width: 1, Key: "shift-tab"},
			{ID: "custom-e5", Width: 1, Text: "/review"},
		}},
		// Four rows at most, the empty one among them.
		{Buttons: []Button{{ID: "up", Width: 1}}},
		{Buttons: []Button{{ID: "down", Width: 1}}},
	}}
	if !layout.sameAs(want) {
		got, _ := json.MarshalIndent(layout, "", "  ")
		t.Fatalf("kept\n%s", got)
	}
	if _, err := parseLayout([]byte(`{"rows": "lots"}`)); err == nil {
		t.Fatal("a layout of the wrong shape was kept")
	}
}

// running starts count sessions in their own tmux panes.
func running(d *Deck, count int) {
	for i := range count {
		e := map[string]any{"hook_event_name": "UserPromptSubmit", "session_id": fmt.Sprintf("s%d", i), "cwd": fmt.Sprintf("/work/p%d", i)}
		d.sessions.Apply(e, Claude, fmt.Sprintf("tmux:%%%d@/tmp/tmux", i), "", float64(100+i))
	}
}

func TestAutoShowsAKeyPerSessionUpToNine(t *testing.T) {
	for _, c := range []struct {
		sessions, pinned, want int
	}{
		{0, -1, 1}, {1, -1, 1}, {2, -1, 2}, {4, -1, 4}, {12, -1, 9},
		// A pinned project keeps its key even when it isn't running, and the
		// sessions running still get one each.
		{2, 6, 7}, {2, 0, 3}, {1, 0, 2},
	} {
		stopDecksOf(t)
		d := newTestDeck(t)
		running(d, c.sessions)
		if c.pinned >= 0 {
			d.config.Pin("/work/pinned", c.pinned)
		}
		keys, overflow := d.layout()
		if len(keys) != c.want || len(overflow) != max(0, c.sessions-c.want) {
			t.Errorf("%d sessions, pin at %d: %d keys and %d left over, want %d", c.sessions, c.pinned, len(keys), len(overflow), c.want)
		}
	}
}

func TestAFixedNumberOfKeysStaysPut(t *testing.T) {
	d := newTestDeck(t)
	d.config.Pin("/work/pinned", 7)
	d.config.Layout = Layout{Keys: 3, Dial: true, Stick: true, Rows: []ButtonRow{}}
	running(d, 5)
	keys, overflow := d.layout()
	if len(keys) != 3 || len(overflow) != 2 {
		t.Fatalf("%d keys and %d left over, want 3 and 2", len(keys), len(overflow))
	}
	// A pin beyond the keys waits, and comes back when there's room again.
	d.config.Layout.Keys = Auto
	if keys, _ := d.layout(); len(keys) != 8 || keys[7].pin == nil {
		t.Fatalf("back on Auto, %d keys, want the pin on key 8 back", len(keys))
	}
	d.config.Layout.Keys = 3
	var snapshot struct {
		Keys   []any
		Layout struct{ Keys int }
	}
	if json.Unmarshal(d.snapshot(), &snapshot) != nil || len(snapshot.Keys) != 3 || snapshot.Layout.Keys != 3 {
		t.Fatal("the phone isn't sent three keys and the layout")
	}
}

func TestAutoKeepsTheKeysInOrderWhenOneGoes(t *testing.T) {
	d := newTestDeck(t)
	running(d, 3)
	d.layout()
	d.sessions.Apply(map[string]any{"hook_event_name": "SessionEnd", "session_id": "s0"}, Claude, "tmux:%0@/tmp/tmux", "", 200)
	keys, _ := d.layout()
	if len(keys) != 2 || keys[0].session.ID != "s1" || keys[1].session.ID != "s2" {
		t.Fatalf("after the first session ended, the keys hold %s and %s, want s1 then s2", keys[0].session.ID, keys[1].session.ID)
	}
}

// With nine keys taken, a session left without one doesn't claim its old
// key back from the session given it.
func TestAutoDoesntSwapKeysWhenSessionsOutnumberThem(t *testing.T) {
	d := newTestDeck(t)
	running(d, 9)
	d.config.Pin("/work/p0", 8) // s0 on key 9, the others on keys 1 to 8
	d.layout()
	d.config.Unpin(8)
	d.layout()
	d.config.Pin("/work/elsewhere", 0) // the others move up a key, and s0 has none
	d.layout()
	keys, overflow := d.layout()
	if keys[8].session == nil || keys[8].session.ID != "s8" || len(overflow) != 1 || overflow[0].ID != "s0" {
		t.Fatalf("key 9 went to %v, want s8 to keep it and s0 to wait", keys[8].session)
	}
}

func TestTheSetupPageKnowsWhichKeysAreOnThePhone(t *testing.T) {
	d := newTestDeck(t)
	running(d, 1)
	d.config.Pin("/work/pinned", 7)
	d.config.Layout.Keys = 6
	state := (&router{deck: d}).setupState()
	// Every key, so a pin beyond the six can still be undone.
	if pins := state["pins"].([]any); len(pins) != mostKeys || pins[7] == nil || state["phoneKeys"] != 6 {
		t.Fatalf("with six keys, %d to pin to and %v on the phone, want all %d and 6", len(pins), state["phoneKeys"], mostKeys)
	}
	d.config.Layout.Keys = Auto
	if keys := (&router{deck: d}).setupState()["phoneKeys"]; keys != 8 {
		t.Fatalf("with Auto and a pin on key 8, %v keys on the phone, want 8", keys)
	}
}

func TestTypingNeverTakesTextForAnOption(t *testing.T) {
	for _, c := range []struct {
		kind, text string
		want       []string
	}{
		{"tmux", "--continue", []string{"send-keys", "-t", "%1", "-l", "--", "--continue"}},
		{"tmux", "echo hi;", []string{"send-keys", "-t", "%1", "-l", "--", `echo hi\;`}},
		{"wezterm", "-y", []string{"send-text", "--pane-id", "%1", "--no-paste", "--", "-y"}},
		{"kitty", "-y", []string{"send-text", "--match", "id:%1", "--", "-y"}},
	} {
		if got := (commandTab{kind: c.kind, id: "%1"}).typeArgs(c.text); strings.Join(got, " | ") != strings.Join(c.want, " | ") {
			t.Errorf("%s typing %q: %q, want %q", c.kind, c.text, got, c.want)
		}
	}
}

func TestHugeTextIsCutQuickly(t *testing.T) {
	start := time.Now()
	if got := oneLine(strings.Repeat("é", 1<<20), commandLimit); len([]rune(got)) != commandLimit {
		t.Fatalf("cut to %d characters, want %d", len([]rune(got)), commandLimit)
	}
	if took := time.Since(start); took > time.Second*raceSlowdown {
		t.Fatalf("cutting a megabyte took %v", took)
	}
}

func TestAProfileFileIsShownAsItWouldBeKept(t *testing.T) {
	d := newTestDeck(t)
	// Field names in another case, and a second "text" in another case: Go
	// reads both, so the page must be shown what Go keeps, not the file.
	file := `{"name": "Shared", "layout": {"rows": [{"buttons": [{"id": "accept"}], "Buttons": [{"id": "custom-x", "label": "compact", "text": "/compact", "TEXT": "/status"}]}]}}`
	checked := serve(t, d, call{method: "POST", target: "/setup/profiles?action=check", host: "localhost:7710", from: thisComputer,
		headers: map[string]string{setupHeader: "1"}, body: file})
	var profile Profile
	if err := json.Unmarshal(checked.Body.Bytes(), &profile); err != nil || len(profile.Layout.Rows) != 1 {
		t.Fatalf("checking gave %d %s", checked.Code, checked.Body)
	}
	if b := profile.Layout.Rows[0].Buttons; len(b) != 1 || b[0].ID != "custom-x" || b[0].Text != "/status" {
		t.Fatalf("shown %+v, want the button Go keeps, typing /status", b)
	}
	if len(d.config.Profiles) != 0 {
		t.Fatal("checking a file added it")
	}
}

// A profile file reads as the Mac app reads it: only its layout has to be right.
func TestAProfileFileReadsAsOnTheMac(t *testing.T) {
	profile, err := checkedProfile([]byte(`{"name": 5, "colours": "red", "layout": {"rows": [{"buttons": [{"id": "custom-a", "key": "", "text": "/compact"}]}]}}`))
	if err != nil || profile.Name != "Imported" || len(profile.Colours) != 0 {
		t.Fatalf("a name and colours of the wrong kind gave %+v, %v; want them left out", profile, err)
	}
	if rows := profile.Layout.Rows; len(rows) != 1 || rows[0].Buttons[0].Key != "" || rows[0].Buttons[0].Text != "/compact" {
		t.Fatalf("an empty key gave %+v, want a button typing /compact", rows)
	}
	for _, file := range []string{`{"layout": null}`, `{"layout": []}`, `{"layout": {"rows": 5}}`} {
		if _, err := checkedProfile([]byte(file)); err == nil {
			t.Errorf("%s was taken for a profile", file)
		}
	}
}

func TestAProfileIsntOfferedWithNoRoomForIt(t *testing.T) {
	d := newTestDeck(t)
	d.config.Profiles = make([]Profile, mostProfiles)
	checked := serve(t, d, call{method: "POST", target: "/setup/profiles?action=check", host: "localhost:7710", from: thisComputer,
		headers: map[string]string{setupHeader: "1"}, body: `{"name": "Shared", "layout": {}}`})
	if checked.Code != http.StatusBadRequest || !strings.Contains(checked.Body.String(), "most profiles") {
		t.Fatalf("checking with %d profiles saved gave %d %s, want no room", mostProfiles, checked.Code, checked.Body)
	}
}

// madeButtonDeck has one session, in a launcher whose commands the test reads,
// and a layout with buttons made in setup.
func madeButtonDeck(t *testing.T) (*Deck, *launcherTab) {
	t.Helper()
	d := newTestDeck(t)
	tab := d.launcherConnected("L1", Claude, "/work/api", "", "")
	d.sessions.Apply(map[string]any{"hook_event_name": "SessionStart", "source": "startup", "session_id": "s1", "cwd": "/work/api"},
		Claude, "launcher:L1", "", 100)
	layout, err := parseLayout([]byte(`{"rows": [{"buttons": [
		{"id": "custom-compact", "text": "/compact", "whenFree": true},
		{"id": "custom-mode", "key": "shift-tab"},
		{"id": "custom-codex", "text": "/status", "agents": ["codex"]},
		{"id": "custom-empty", "text": ""},
		{"id": "clear"}
	]}]}`))
	if err != nil {
		t.Fatal(err)
	}
	d.config.Layout = layout
	return d, tab
}

func tapped(d *Deck, button string) (int, string) {
	return d.Perform("button", "s1", url.Values{"button": {button}})
}

func sent(t *testing.T, tab *launcherTab) launcherCommand {
	t.Helper()
	select {
	case command := <-tab.commands:
		return command
	case <-time.After(5 * time.Second):
		t.Fatal("nothing reached the session")
		return launcherCommand{}
	}
}

func TestAMadeButtonTypesItsCommandOrPressesItsKey(t *testing.T) {
	d, tab := madeButtonDeck(t)
	if status, _ := tapped(d, "custom-compact"); status != http.StatusNoContent || sent(t, tab).Type != "/compact" {
		t.Fatal("the button didn't type /compact")
	}
	if status, _ := tapped(d, "custom-mode"); status != http.StatusNoContent || *sent(t, tab).Press != press(ShiftTab) {
		t.Fatal("the button didn't press Shift+Tab")
	}
}

func TestAMadeButtonKeepsToItsRules(t *testing.T) {
	d, tab := madeButtonDeck(t)
	d.sessions.Apply(map[string]any{"hook_event_name": "UserPromptSubmit", "session_id": "s1"}, Claude, "launcher:L1", "", 200)
	for button, want := range map[string]int{
		"custom-codex":   http.StatusBadRequest, // for Codex only, and this is Claude Code
		"custom-empty":   http.StatusBadRequest, // types nothing yet
		"custom-gone":    http.StatusNotFound,   // no longer in the layout
		"clear":          http.StatusNotFound,   // the deck's own buttons have actions of their own
		"custom-compact": http.StatusConflict,   // only when the agent isn't busy, and it is
	} {
		if status, _ := tapped(d, button); status != want {
			t.Errorf("%s: %d, want %d", button, status, want)
		}
	}
	select {
	case command := <-tab.commands:
		t.Fatalf("a refused button still sent %+v", command)
	default:
	}
}

func TestProfilesKeepALookToSwitchBackTo(t *testing.T) {
	isolate(t)
	c := loadConfig()
	if c.ActiveProfile != defaultProfile || c.profileEdited() {
		t.Fatal("a fresh deck isn't the Default profile, unchanged")
	}
	couch := Layout{Keys: Auto, Dial: false, Stick: true, Rows: []ButtonRow{{Tall: true, Buttons: []Button{{ID: "max", Width: 3}}}}}
	c.Layout = couch
	c.Colours = map[string]string{"thinking": "#2f6bff"}
	if !c.profileEdited() {
		t.Fatal("a changed deck doesn't show as edited")
	}
	if err := c.SaveProfile("Couch"); err != nil || c.ActiveProfile != "Couch" || c.profileEdited() {
		t.Fatalf("saving gave %v, active %q", err, c.ActiveProfile)
	}
	if err := c.SwitchProfile(defaultProfile); err != nil || !c.Layout.sameAs(standardLayout()) || len(c.Colours) != 0 {
		t.Fatal("switching to Default didn't bring back the standard deck")
	}
	if err := loadConfig().SwitchProfile("Couch"); err != nil {
		t.Fatal(err)
	}
	if again := loadConfig(); !again.Layout.sameAs(couch) || again.Colours["thinking"] != "#2f6bff" || again.ActiveProfile != "Couch" {
		t.Fatal("switching back, after a restart, didn't bring the saved look")
	}
}

func TestDefaultCantBeTakenOver(t *testing.T) {
	isolate(t)
	c := loadConfig()
	for _, name := range []string{defaultProfile, "default", "  ", ""} {
		if c.SaveProfile(name) == nil {
			t.Errorf("a profile was saved as %q", name)
		}
	}
	// Default's refusal says why and what to do; an empty name is told to give one.
	if err := c.SaveProfile(" DEFAULT "); err == nil || !strings.Contains(err.Error(), "Smolcorp's own profile") || !strings.Contains(err.Error(), "another name") {
		t.Errorf("Default's refusal: %v", err)
	}
	if err := c.SaveProfile(""); err != errProfileName {
		t.Errorf("an empty name: %v", err)
	}
	if c.RenameProfile(defaultProfile, "Mine") == nil {
		t.Error("Default was renamed")
	}
	c.DeleteProfile(defaultProfile)
	if _, ok := c.profile(defaultProfile); !ok {
		t.Error("Default was deleted")
	}
}

func TestRenamingAndDeletingAProfile(t *testing.T) {
	isolate(t)
	c := loadConfig()
	_ = c.SaveProfile("Couch")
	_ = c.SaveProfile("Desk")
	if err := c.RenameProfile("Desk", "Couch"); err == nil {
		t.Fatal("two profiles ended up with one name")
	}
	if err := c.RenameProfile("Desk", "Office"); err != nil || c.ActiveProfile != "Office" {
		t.Fatalf("renaming the active profile gave %v, active %q", err, c.ActiveProfile)
	}
	layout := c.Layout
	c.DeleteProfile("Office")
	if c.profileIndex("Office") >= 0 || c.ActiveProfile != defaultProfile || !c.Layout.sameAs(layout) {
		t.Fatal("deleting the active profile didn't leave the deck as it was")
	}
}

func TestAnImportedProfileIsCheckedAndNamedApart(t *testing.T) {
	isolate(t)
	c := loadConfig()
	_ = c.SaveProfile("Couch")
	file := `{"name": "Couch", "layout": {"keys": 99, "rows": [{"buttons": [{"id": "custom-a1", "text": "/compact\nrm -rf ~"}, {"id": "custom-b2", "text": "/review"}]}]}, "colours": {"body": "red", "ink": "#FFFFFF"}}`
	if err := c.ImportProfile([]byte(file)); err != nil {
		t.Fatal(err)
	}
	imported := c.Profiles[len(c.Profiles)-1]
	if imported.Name != "Couch (2)" {
		t.Errorf("imported as %q, want Couch (2)", imported.Name)
	}
	if buttons := imported.Layout.Rows[0].Buttons; len(buttons) != 1 || buttons[0].Text != "/review" {
		t.Errorf("kept %+v, want only /review", buttons)
	}
	if len(imported.Colours) != 1 || imported.Colours["ink"] != "#ffffff" {
		t.Errorf("kept colours %v, want only the text colour", imported.Colours)
	}
	if c.ImportProfile([]byte(`{"name": "Nothing to lay out"}`)) == nil || c.ImportProfile([]byte(`not json`)) == nil {
		t.Error("a file that isn't a profile was added")
	}
}

func TestThePreviewIsTheOnlyPageAFrameMayShow(t *testing.T) {
	d := newTestDeck(t)
	key := pair(t, d)
	preview := serve(t, d, call{method: "GET", target: "/setup/preview", host: "localhost:7710", from: thisComputer})
	if preview.Header().Get("X-Frame-Options") != "SAMEORIGIN" || !strings.Contains(preview.Header().Get("Content-Security-Policy"), "'self'") {
		t.Errorf("the preview is framed by %q", preview.Header().Get("X-Frame-Options"))
	}
	deck := serve(t, d, call{method: "GET", target: "/?t=" + key, host: deckOnWiFi, from: aPhone})
	if deck.Header().Get("X-Frame-Options") != "DENY" {
		t.Errorf("the phone's deck is framed by %q, want no one", deck.Header().Get("X-Frame-Options"))
	}
	if serve(t, d, call{method: "GET", target: "/setup/preview", host: deckOnWiFi, from: aPhone}).Code != http.StatusNotFound {
		t.Error("the preview opened for another device")
	}
}

func TestTheSetupPageLaysOutTheDeck(t *testing.T) {
	d := newTestDeck(t)
	send := func(body string, headers map[string]string) int {
		return serve(t, d, call{method: "POST", target: "/setup/layout", host: "localhost:7710", from: thisComputer, headers: headers, body: body}).Code
	}
	layout := `{"keys": 6, "dial": false, "stick": true, "rows": [{"tall": true, "buttons": [{"id": "max", "width": 3}]}]}`
	if got := send(layout, nil); got != http.StatusForbidden {
		t.Errorf("a layout sent without the setup page's header: %d, want %d", got, http.StatusForbidden)
	}
	// The fixed count of 6 is read but not kept, as the Mac's (Layout.swift): desks are as many as there are sessions.
	if got := send(layout, map[string]string{setupHeader: "1"}); got != http.StatusNoContent || d.config.Layout.Keys != Auto || d.config.Layout.Dial {
		t.Fatalf("the setup page's layout: %d, and the deck has %+v", got, d.config.Layout)
	}
	if got := send(`[1, 2, 3]`, map[string]string{setupHeader: "1"}); got != http.StatusBadRequest {
		t.Errorf("a layout of the wrong shape: %d, want %d", got, http.StatusBadRequest)
	}
	switched := serve(t, d, call{method: "POST", target: "/setup/profiles?action=switch&name=Default", host: "localhost:7710",
		from: thisComputer, headers: map[string]string{setupHeader: "1"}})
	var state struct{ ActiveProfile string }
	if json.Unmarshal(switched.Body.Bytes(), &state) != nil || state.ActiveProfile != defaultProfile || d.config.Layout.Keys != Auto {
		t.Fatalf("switching to Default gave %d %s", switched.Code, switched.Body)
	}
}

func TestOnlyMaxSaysItWasPressed(t *testing.T) {
	d, _ := madeButtonDeck(t)
	d.Perform("effort", "s1", url.Values{"level": {"max"}})
	if d.sessions.Get("s1").MaxPressedAt != 0 {
		t.Fatal("the dial reaching max counted as a press of ☢ Max")
	}
	d.Perform("effort", "s1", url.Values{"level": {"max"}, "source": {"max"}})
	if d.sessions.Get("s1").MaxPressedAt == 0 {
		t.Fatal("a press of ☢ Max wasn't kept")
	}
}

func TestTheRoomKeepsOnlyChoicesItHas(t *testing.T) {
	var room Room
	if err := json.Unmarshal([]byte(`{"floor": "lava", "pet": "cat", "sky": 5, "team": {
		"api": {"skin": "green", "hair": "blue", "extra": "monocle", "name": "  a nickname far longer than sixteen\n"},
		"web": "a person", "": {"hair": "pink"}}}`), &room); err != nil {
		t.Fatal(err)
	}
	if room.Floor != "wood" || !slices.Equal(room.Pet, []string{"cat"}) || room.Sky != "live" {
		t.Errorf("floor %q, pets %q, sky %q; want wood, [cat] and live", room.Floor, room.Pet, room.Sky)
	}
	want := TeamMember{Skin: "auto", Hair: "blue", Hairstyle: "auto", Extra: "none", Outfit: "auto", Colour: "auto", Desk: "auto",
		Workspace: "auto", Name: "a nickname far l"}
	if got := room.Team["api"]; got != want {
		t.Errorf("api's agent is %+v, want %+v", got, want)
	}
	// A member that isn't an object looks as standard; one with no project is dropped.
	if got := room.Team["web"]; got != (TeamMember{}.checked()) || len(room.Team) != 2 {
		t.Errorf("team %+v, want api, and web as standard", room.Team)
	}
	for _, team := range []string{`"everyone"`, `[{"skin": "fair"}]`, `5`, `null`} {
		var room Room
		if err := json.Unmarshal([]byte(`{"team": `+team+`}`), &room); err != nil || room.Team == nil || len(room.Team) != 0 {
			t.Errorf("a team of %s gave %v, %v; want an empty team", team, room.Team, err)
		}
	}
}

// The calm office is a choice of the room's, so it's kept with the layout, in the config and in its profiles.
func TestACalmOfficeIsOffUntilChosen(t *testing.T) {
	for given, want := range map[string]string{`{"calm": "on"}`: "on", `{"calm": "very"}`: "off", `{"floor": "tiles"}`: "off", `{"calm": 1}`: "off"} {
		var room Room
		if err := json.Unmarshal([]byte(given), &room); err != nil || room.Calm != want {
			t.Errorf("%s gave calm %q, %v; want %q", given, room.Calm, err, want)
		}
	}
	var room Room
	json.Unmarshal([]byte(`{"calm": "on"}`), &room)
	if written, _ := json.Marshal(room); !strings.Contains(string(written), `"calm":"on"`) {
		t.Errorf("a calm room is written as %s", written)
	}
}

// The sound plays on behind other windows unless it's to be heard only in front, a choice kept with the room.
func TestTheSoundPlaysBehindOtherWindowsUntilKeptToTheFront(t *testing.T) {
	for given, want := range map[string]string{`{"soundWhen": "front"}`: "front", `{"soundWhen": "sometimes"}`: "always", `{"sound": "quiet"}`: "always", `{"soundWhen": 1}`: "always"} {
		var room Room
		if err := json.Unmarshal([]byte(given), &room); err != nil || room.SoundWhen != want {
			t.Errorf("%s gave soundWhen %q, %v; want %q", given, room.SoundWhen, err, want)
		}
	}
	var room, again Room
	json.Unmarshal([]byte(`{"soundWhen": "front"}`), &room)
	written, _ := json.Marshal(room)
	if json.Unmarshal(written, &again); !strings.Contains(string(written), `"soundWhen":"front"`) || again.SoundWhen != "front" {
		t.Errorf("a room heard only in front is written as %s and read back as %q", written, again.SoundWhen)
	}
}

func TestAnOfficeHasUpToThreePetsEachOnce(t *testing.T) {
	for _, c := range []struct{ given, want string }{
		{`"dog"`, `["dog"]`}, // one pet, as an office had before it could have more
		{`"none"`, `[]`},     // no pet, as before
		{`"crab"`, `[]`},     // one it doesn't have
		{`5`, `[]`},          // of the wrong kind
		{`null`, `[]`},       // none given
		{`[]`, `[]`},
		{`["llama", "cat", "llama", "crab", 5, "none", "owl", "fox"]`, `["llama","cat","owl"]`},
	} {
		var room Room
		if err := json.Unmarshal([]byte(`{"pet": `+c.given+`}`), &room); err != nil {
			t.Fatal(err)
		}
		written := string(must(json.Marshal(room)))
		if !strings.Contains(written, `"pet":`+c.want+`,`) {
			t.Errorf("pets given as %s are written\n%s\nwant \"pet\":%s", c.given, written, c.want)
		}
		var again Room
		if err := json.Unmarshal([]byte(written), &again); err != nil || !slices.Equal(again.Pet, room.Pet) {
			t.Errorf("pets given as %s read back as %q, want %q", c.given, again.Pet, room.Pet)
		}
	}
	if written := string(must(json.Marshal(Room{}))); !strings.Contains(written, `"pet":[],`) {
		t.Errorf("a room with no pets is written\n%s\nwant \"pet\":[]", written)
	}
}

func TestEveryoneWorksAtTheOfficesChoiceOrTheirOwn(t *testing.T) {
	var room Room
	if err := json.Unmarshal([]byte(`{"workspace": "tent", "corner": "dragon", "team": {
		"api": {"workspace": "igloo"}, "web": {"workspace": "hammock"}, "docs": {"workspace": 5}}}`), &room); err != nil {
		t.Fatal(err)
	}
	if room.Workspace != "tent" || room.Corner != "dragon" {
		t.Errorf("workspace %q, corner %q; want tent and dragon", room.Workspace, room.Corner)
	}
	for project, want := range map[string]string{"api": "igloo", "web": "auto", "docs": "auto"} {
		if got := room.Team[project].Workspace; got != want {
			t.Errorf("%s works at %q, want %q", project, got, want)
		}
	}
	var unknown Room
	if err := json.Unmarshal([]byte(`{"workspace": "auto", "corner": "volcano"}`), &unknown); err != nil {
		t.Fatal(err)
	}
	if unknown.Workspace != "desk" || unknown.Corner != "arcade" {
		t.Errorf("workspace %q, corner %q; want the standard desk and arcade", unknown.Workspace, unknown.Corner)
	}
}

func TestAStyleIsKeptByNameAndAnUnknownOneIsYours(t *testing.T) {
	for given, want := range map[string]string{`"lair"`: "lair", `"disco"`: "yours", `5`: "yours", `null`: "yours"} {
		var room Room
		if err := json.Unmarshal([]byte(`{"preset": `+given+`}`), &room); err != nil || room.Preset != want {
			t.Errorf("a style of %s gave %q, %v; want %q", given, room.Preset, err, want)
		}
	}
	if (Room{}).checked().Preset != "yours" {
		t.Error("a room kept before styles isn't in Yours")
	}
}

func TestATeamRemembersFiftyProjectsAtMost(t *testing.T) {
	team := map[string]TeamMember{}
	for i := range 60 {
		team[fmt.Sprintf("p%02d", i)] = TeamMember{Hair: "blue"}
	}
	checked := Room{Team: team}.checked().Team
	if len(checked) != teamLimit || checked["p00"].Hair != "blue" || checked["p49"].Hair != "blue" {
		t.Fatalf("kept %d projects, want the first %d by name", len(checked), teamLimit)
	}
	if _, kept := checked["p50"]; kept {
		t.Fatal("kept p50, past the first fifty by name")
	}
}

func TestTheDressCodeKeepsOnlyChoicesItHas(t *testing.T) {
	var room Room
	if err := json.Unmarshal([]byte(`{"team": {"api": {"outfit": "waistcoat", "colour": "teal"}}, "dress": {
		"sizes": {"small": {"outfit": "toga", "colour": "chartreuse"}, "large": {"outfit": "hawaiian", "colour": "red"}, "huge": {"outfit": "suit"}},
		"agents": {"codex": {"outfit": "overalls"}, "grok": {"colour": 5}}}}`), &room); err != nil {
		t.Fatal(err)
	}
	if got := room.Team["api"]; got.Outfit != "waistcoat" || got.Colour != "teal" {
		t.Errorf("api's agent wears %q in %q, want a teal waistcoat", got.Outfit, got.Colour)
	}
	auto := Attire{Outfit: "auto", Colour: "auto"}
	want := Dress{
		// An unknown outfit or colour is auto, and a size or agent left out is there, as auto.
		Sizes:  DressSizes{Small: auto, Medium: auto, Large: Attire{Outfit: "hawaiian", Colour: "red"}, Top: auto},
		Agents: DressAgents{Claude: auto, Codex: Attire{Outfit: "overalls", Colour: "auto"}, Gemini: auto, OpenCode: auto, Grok: auto},
		Rules:  []DressRule{},
	}
	if got, _ := json.Marshal(room.Dress); string(got) != string(must(json.Marshal(want))) {
		t.Errorf("dress code kept as\n%s\nwant\n%s", got, must(json.Marshal(want)))
	}
	if got := (TeamMember{Skin: "cream", Hair: "orange"}).checked(); got.Skin != "cream" || got.Hair != "orange" {
		t.Errorf("the hire's cream skin and orange hair became %q and %q", got.Skin, got.Hair)
	}
	for _, outfit := range []string{"polo", "cardigan", "hawaiian", "tracksuit", "overalls", "waistcoat", "astronaut", "flannel", "hire", "claude", "phi"} {
		if got := (Attire{Outfit: outfit}).checked().Outfit; got != outfit {
			t.Errorf("the dress code's %s became %s", outfit, got)
		}
		if got := (TeamMember{Outfit: outfit}).checked().Outfit; got != outfit {
			t.Errorf("a team member's %s became %s", outfit, got)
		}
	}
}

func TestADressCodeOfTheWrongKindIsStandard(t *testing.T) {
	standard := must(json.Marshal(Dress{}.checked()))
	for _, dress := range []string{`"formal"`, `[{"sizes": {}}]`, `5`, `null`, `{"sizes": "all suits", "agents": []}`,
		`{"sizes": {"small": "suit", "top": ["suit", "red"]}, "agents": {"claude": null, "codex": 5}}`} {
		var room Room
		if err := json.Unmarshal([]byte(`{"dress": `+dress+`}`), &room); err != nil {
			t.Fatal(err)
		}
		if got := must(json.Marshal(room.Dress)); string(got) != string(standard) {
			t.Errorf("a dress code of %s gave\n%s\nwant\n%s", dress, got, standard)
		}
	}
	var room Room
	if err := json.Unmarshal([]byte(`{"floor": "tiles"}`), &room); err != nil || string(must(json.Marshal(room.Dress))) != string(standard) {
		t.Errorf("a room without a dress code gave %+v, %v; want it standard", room.Dress, err)
	}
}

func TestDressRulesAreCheckedAndKeptInOrder(t *testing.T) {
	var dress Dress
	if err := json.Unmarshal([]byte(`{"rules": [
		{"contains": "  Qwen-MAX\n", "size": "large"},
		{"contains": "a part of a model's name far longer than thirty-two", "size": "top"},
		{"contains": " \t ", "size": "small"},
		{"contains": "mini", "size": "tiny"},
		{"contains": "mini"},
		{"size": "small"},
		"haiku", 5, null,
		{"contains": "Haiku", "size": "small"}
	]}`), &dress); err != nil {
		t.Fatal(err)
	}
	want := []DressRule{{"qwen-max", "large"}, {"a part of a model's name far lon", "top"}, {"haiku", "small"}}
	if got, _ := json.Marshal(dress.Rules); string(got) != string(must(json.Marshal(want))) {
		t.Errorf("rules kept as %s, want %s", got, must(json.Marshal(want)))
	}
	rules := make([]string, 25)
	for i := range rules {
		rules[i] = fmt.Sprintf(`{"contains": "model-%02d", "size": "medium"}`, i)
	}
	// One to drop first: twenty are kept of those left.
	if err := json.Unmarshal([]byte(`{"rules": [{"contains": "", "size": "top"}, `+strings.Join(rules, ", ")+`]}`), &dress); err != nil {
		t.Fatal(err)
	}
	if len(dress.Rules) != dressRuleLimit || dress.Rules[0].Contains != "model-00" || dress.Rules[19].Contains != "model-19" {
		t.Errorf("of 25 rules, kept %d, from %+v; want the first %d", len(dress.Rules), dress.Rules[0], dressRuleLimit)
	}
	for _, given := range []string{`"qwen: large"`, `{"contains": "qwen", "size": "large"}`, `5`, `null`} {
		var dress Dress
		if err := json.Unmarshal([]byte(`{"rules": `+given+`}`), &dress); err != nil || dress.Rules == nil || len(dress.Rules) != 0 {
			t.Errorf("rules of %s gave %v, %v; want none", given, dress.Rules, err)
		}
	}
}

func TestARoomIsWrittenInTheSameOrderEveryTime(t *testing.T) {
	text := string(must(json.Marshal(Room{}.checked())))
	order := func(keys ...string) bool {
		at := -1
		for _, key := range keys {
			i := strings.Index(text, `"`+key+`":`)
			if i <= at {
				return false
			}
			at = i
		}
		return true
	}
	if !order("staff", "team", "dress") || !order("sizes", "small", "medium", "large", "top", "agents", "rules") ||
		!order("agents", "claude", "codex", "gemini", "opencode", "grok", "rules") {
		t.Fatalf("a standard room is written\n%s\nwant the dress code after the team, sizes small to top, then the agents in order", text)
	}
}

// must is the value, for calls that can't fail here.
func must[T any](value T, err error) T {
	if err != nil {
		panic(err)
	}
	return value
}

func TestAnArrangementKeepsWhatCanBeArrangedAsItCanBe(t *testing.T) {
	var room Room
	if err := json.Unmarshal([]byte(`{"plan": {"wide": {
		"desk1": {"x": 12, "y": -4.6, "size": 2, "off": true, "workspace": "tent", "monitor": "crt", "finish": "walnut",
			"chair": "red", "thing": "duck", "outfit": "pirate", "colour": "teal"},
		"desk2": {"workspace": "hammock", "outfit": "ballgown"},
		"mic": {"x": -3, "y": 0, "size": 1.5, "off": true, "workspace": "tent", "monitor": "crt", "outfit": "pirate"},
		"corner": {"x": 9999, "size": 3, "off": true},
		"sofa": {"x": 1},
		"plant": "here"}, "tall": 5}}`), &room); err != nil {
		t.Fatal(err)
	}
	with := func(p Piece) Piece {
		for _, field := range []*string{&p.Workspace, &p.Monitor, &p.Finish, &p.Chair, &p.Thing, &p.Outfit, &p.Colour} {
			if *field == "" {
				*field = "auto"
			}
		}
		return p
	}
	want := map[string]Piece{
		"desk1":  {X: 12, Y: -5, Size: 1, Off: true, Workspace: "tent", Monitor: "crt", Finish: "walnut", Chair: "red", Thing: "duck", Outfit: "pirate", Colour: "teal"},
		"desk2":  with(Piece{Size: 1}),
		"mic":    with(Piece{X: -3, Size: 1.5}),
		"corner": with(Piece{X: pieceReach, Size: 1, Off: true}),
	}
	if len(room.Plan.Wide) != len(want) {
		t.Fatalf("kept %v, want %v", room.Plan.Wide, want)
	}
	for part, piece := range want {
		if room.Plan.Wide[part] != piece {
			t.Errorf("%s is %+v, want %+v", part, room.Plan.Wide[part], piece)
		}
	}
	if room.Plan.Tall == nil || len(room.Plan.Tall) != 0 {
		t.Errorf("a tall arrangement that isn't one gave %v, want none", room.Plan.Tall)
	}
	written, err := json.Marshal(Room{})
	if err != nil || !strings.Contains(string(written), `"plan":{"wide":{},"tall":{},"added":{"wide":[],"tall":[]},"hung":{}}`) {
		t.Errorf("a room kept before arrangements wrote %s, %v; want an empty plan", written, err)
	}
}

func TestPiecesAddedToTheLoungeAreThoseItsCornerCanHold(t *testing.T) {
	var plan Plan
	given := `{"added": {"wide": [{"kind": "fishtank", "x": 10.4, "y": -20, "size": 1.5}, {"kind": "fishtank", "size": 4},
		{"kind": "none"}, {"kind": "volcano"}, "arcade", {"kind": "arcade", "x": 999}], "tall": {"kind": "dragon"}}}`
	if err := json.Unmarshal([]byte(given), &plan); err != nil {
		t.Fatal(err)
	}
	plan = plan.checked()
	want := []AddedPiece{{Kind: "fishtank", X: 10, Y: -20, Size: 1.5}, {Kind: "fishtank", Size: 1}, {Kind: "arcade", X: pieceReach, Size: 1}}
	if !slices.Equal(plan.Added.Wide, want) {
		t.Errorf("added %+v, want %+v", plan.Added.Wide, want)
	}
	if plan.Added.Tall == nil || len(plan.Added.Tall) != 0 {
		t.Errorf("a list that isn't one gave %+v, want none", plan.Added.Tall)
	}
	many := make([]AddedPiece, 20)
	for i := range many {
		many[i] = AddedPiece{Kind: "arcade", Size: 1}
	}
	if got := (Plan{Added: Added{Wide: many}}).checked().Added.Wide; len(got) != addedMost {
		t.Errorf("kept %d added pieces, want at most %d", len(got), addedMost)
	}
}

func TestADesksOwnLookIsKeptOnlyAsItsChoices(t *testing.T) {
	var plan Plan
	given := `{"wide": {"desk3": {"monitor": "hologram", "finish": "black", "chair": "pink", "thing": "auto"},
		"pong": {"thing": "duck"}}}`
	if err := json.Unmarshal([]byte(given), &plan); err != nil {
		t.Fatal(err)
	}
	plan = plan.checked()
	if got := plan.Wide["desk3"]; got.Monitor != "auto" || got.Finish != "black" || got.Chair != "auto" || got.Thing != "auto" {
		t.Errorf("desk3 is %+v, want only its black finish kept", got)
	}
	if got := plan.Wide["pong"].Thing; got != "auto" {
		t.Errorf("the ping-pong table has a thing of its own: %q", got)
	}
}

func TestTheLoungeTakesAFloorAndAWallOfItsOwn(t *testing.T) {
	var room Room
	if err := json.Unmarshal([]byte(`{"lounge": "marble", "loungePaint": "damask"}`), &room); err != nil {
		t.Fatal(err)
	}
	if room.Lounge != "marble" || room.LoungePaint != "damask" {
		t.Errorf("lounge %q, wall %q; want marble and damask", room.Lounge, room.LoungePaint)
	}
	var unknown Room
	if err := json.Unmarshal([]byte(`{"lounge": "lava", "loungePaint": "navy"}`), &unknown); err != nil {
		t.Fatal(err)
	}
	if unknown.Lounge != "navy" || unknown.LoungePaint != "auto" {
		t.Errorf("lounge %q, wall %q; want the standard navy, and auto", unknown.Lounge, unknown.LoungePaint)
	}
}

func TestADeskCanBePutAway(t *testing.T) {
	var plan Plan
	if err := json.Unmarshal([]byte(`{"wide": {"desk4": {"off": true}, "button": {"off": true}}}`), &plan); err != nil {
		t.Fatal(err)
	}
	plan = plan.checked()
	if !plan.Wide["desk4"].Off {
		t.Error("desk4 wasn't put away")
	}
	if plan.Wide["button"].Off {
		t.Error("the red button was put away, but it's a control")
	}
}

func TestTheBackWallKeepsWhereItsPiecesHang(t *testing.T) {
	var plan Plan
	given := `{"hung": {"wide": [{"kind": "window", "x": 30}, {"kind": "bare", "x": 60}, {"kind": "lava", "x": 90},
		{"kind": "whiteboard", "x": 999}, {"kind": "poster"}], "tall": []}}`
	if err := json.Unmarshal([]byte(given), &plan); err != nil {
		t.Fatal(err)
	}
	plan = plan.checked()
	want := []HungPiece{{"window", 30}, {"whiteboard", wallLength}, {"poster", wallMiddle}}
	if plan.Hung.Wide == nil || !slices.Equal(*plan.Hung.Wide, want) {
		t.Errorf("the wide wall is %v, want %v", plan.Hung.Wide, want)
	}
	if plan.Hung.Tall == nil || len(*plan.Hung.Tall) != 0 {
		t.Errorf("the tall wall is %v, want bare", plan.Hung.Tall)
	}
	// Saved and read again, a wall with nothing said keeps its five places, and a bare one stays bare
	var again Plan
	if err := json.Unmarshal(must(json.Marshal(Plan{Hung: Hung{Tall: &[]HungPiece{}}})), &again); err != nil {
		t.Fatal(err)
	}
	if again.Hung.Wide != nil || again.Hung.Tall == nil {
		t.Errorf("after saving: wide %v, tall %v; want nil and bare", again.Hung.Wide, again.Hung.Tall)
	}
}

func TestTheDoorAndTheElevatorMoveOnlyAlongTheWallAndComeBackAsSaved(t *testing.T) {
	var plan Plan
	given := `{"wide": {"door": {"x": -40, "y": 12, "size": 2, "off": true, "thing": "duck"}, "elevator": {"x": -90.4}},
		"tall": {"door": {"x": -12}}, "hung": {"tall": [{"kind": "poster", "x": 300}, {"kind": "cuckoo", "x": 446}]}}`
	if err := json.Unmarshal([]byte(given), &plan); err != nil {
		t.Fatal(err)
	}
	plan = plan.checked()
	// Moved along the wall, never grown or put away, and nothing of a desk's own
	door, elevator := plan.Wide["door"], plan.Wide["elevator"]
	if door.X != -40 || door.Size != 1 || door.Off || door.Thing != "auto" || elevator.X != -90 || elevator.Off {
		t.Errorf("the door is %+v, the elevator %+v", door, elevator)
	}
	if plan.Tall["door"].X != -12 {
		t.Errorf("the upright door is at %d, want -12", plan.Tall["door"].X)
	}
	// Upright, the lounge's wall carries on past the back wall's end: its pieces are kept there
	want := []HungPiece{{"poster", 300}, {"cuckoo", 446}}
	if plan.Hung.Tall == nil || !slices.Equal(*plan.Hung.Tall, want) {
		t.Errorf("the tall wall is %v, want %v", plan.Hung.Tall, want)
	}
	// Saved and read again, as it was
	var again Plan
	if err := json.Unmarshal(must(json.Marshal(plan)), &again); err != nil {
		t.Fatal(err)
	}
	if again = again.checked(); !reflect.DeepEqual(again, plan) {
		t.Errorf("after saving: %+v, want %+v", again, plan)
	}
}

func TestAPositionFarOutOfRangeStopsAtTheEdge(t *testing.T) {
	var plan Plan
	given := `{"wide": {"couch": {"x": 1e20, "y": -1e300}}, "added": {"wide": [{"kind": "jukebox", "x": -1e20, "y": 1e20}]},
		"hung": {"wide": [{"kind": "window", "x": 1e20}]}}`
	if err := json.Unmarshal([]byte(given), &plan); err != nil {
		t.Fatal(err)
	}
	plan = plan.checked()
	if got := plan.Wide["couch"]; got.X != pieceReach || got.Y != -pieceReach {
		t.Errorf("the couch is at %d, %d, want %d, %d", got.X, got.Y, pieceReach, -pieceReach)
	}
	if got := plan.Added.Wide[0]; got.X != -pieceReach || got.Y != pieceReach {
		t.Errorf("the jukebox is at %d, %d", got.X, got.Y)
	}
	if got := (*plan.Hung.Wide)[0].X; got != wallLength {
		t.Errorf("the window hangs at %d, want %d", got, wallLength)
	}
}

// The owner board's place (1.26.4), as Arrange put it on the ground floor: one `ownerboard` entry in each shape's wall,
// besides the wall's 12 pieces and after them, its x kept on the wall (clamped, as every piece's is), and the first
// given if there are more. A floor upstairs never has one. Saved and read again, it's as it was. An app before 1.26.4
// checks the wall against wallChoices alone, which doesn't have it, and so leaves it out.
func TestTheOwnerBoardsPlaceIsKeptOnTheGroundFloorOnly(t *testing.T) {
	if slices.Contains(wallChoices, ownerBoardKind) {
		t.Fatal("the owner board is one of the wall's choices: a random wall could get it, and older apps would keep it")
	}
	twelve := ""
	for i := range hungMost {
		twelve += fmt.Sprintf(`{"kind": "poster", "x": %d}, `, 30+i)
	}
	given := `{"plan": {"hung": {
		"wide": [{"kind": "window", "x": 42}, {"kind": "ownerboard", "x": 140}, {"kind": "poster", "x": 97}, {"kind": "ownerboard", "x": 60}, {"kind": "pinboard", "x": 124}],
		"tall": [` + twelve + `{"kind": "ownerboard", "x": -5}, {"kind": "poster", "x": 400}]}},
		"floorPlans": {"1": {"hung": {"wide": [{"kind": "ownerboard", "x": 100}, {"kind": "window", "x": 42}], "tall": [{"kind": "ownerboard", "x": 1e9}]}}}}`
	var room Room
	if err := json.Unmarshal([]byte(given), &room); err != nil {
		t.Fatal(err)
	}
	wide := []HungPiece{{"window", 42}, {"poster", 97}, {"pinboard", 124}, {"ownerboard", 140}}
	if room.Plan.Hung.Wide == nil || !slices.Equal(*room.Plan.Hung.Wide, wide) {
		t.Errorf("the ground floor's wide wall is %v, want %v", room.Plan.Hung.Wide, wide)
	}
	tall := *room.Plan.Hung.Tall
	if len(tall) != hungMost+1 || tall[hungMost] != (HungPiece{"ownerboard", 0}) || tall[hungMost-1] != (HungPiece{"poster", 30 + hungMost - 1}) {
		t.Errorf("the ground floor's tall wall is %v: want its 12 pieces, then the board clamped to 0", tall)
	}
	up := room.FloorPlans["1"]
	if up.Hung.Wide == nil || !slices.Equal(*up.Hung.Wide, []HungPiece{{"window", 42}}) || up.Hung.Tall == nil || len(*up.Hung.Tall) != 0 {
		t.Errorf("2F's wall is %v and %v: the board has no place upstairs", up.Hung.Wide, up.Hung.Tall)
	}
	// Saved and read again, as it was
	var again Room
	if err := json.Unmarshal(must(json.Marshal(room)), &again); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(again.Plan, room.Plan) || !reflect.DeepEqual(again.FloorPlans, room.FloorPlans) {
		t.Errorf("after saving: %+v and %+v, want %+v and %+v", again.Plan, again.FloorPlans, room.Plan, room.FloorPlans)
	}
	// The wall as the office writes it after one Arrange move with the board up: every piece at its own x, the poster
	// the board hangs over among them, and the board's own place
	written := `{"plan": {"hung": {"wide": [{"kind": "window", "x": 42}, {"kind": "whiteboard", "x": 69}, {"kind": "poster", "x": 97},
		{"kind": "pinboard", "x": 124}, {"kind": "window", "x": 237}, {"kind": "ownerboard", "x": 97}]}}}`
	var office Room
	if err := json.Unmarshal([]byte(written), &office); err != nil {
		t.Fatal(err)
	}
	var back Room
	if err := json.Unmarshal(must(json.Marshal(office)), &back); err != nil {
		t.Fatal(err)
	}
	kept := []HungPiece{{"window", 42}, {"whiteboard", 69}, {"poster", 97}, {"pinboard", 124}, {"window", 237}, {"ownerboard", 97}}
	if back.Plan.Hung.Wide == nil || !slices.Equal(*back.Plan.Hung.Wide, kept) {
		t.Errorf("the office's wall after saving is %v, want %v", back.Plan.Hung.Wide, kept)
	}
}
