//go:build !windows

package desktop

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// DSGMRESUME R3a: the keep-folder refill. A desk's own Claude folder kept from its last run gets the core's parts made
// again in place, whatever the desk put at their names, and keeps the desk's own. Stand-in accounts in the test's own
// home; the keys there are fake.

// refillTranscript is a desk's own conversation, shaped as Claude Code 2.1.332 writes one: what a refill must leave
// byte for byte.
const refillTranscript = `{"type":"permission-mode","permissionMode":"auto","sessionId":"5f0c2b1e-7a43-4d0e-9b51-2c8e6a1d0f93"}
{"parentUuid":null,"isSidechain":false,"type":"user","message":{"role":"user","content":"Smolcorp started you as General Manager."},"uuid":"a1","timestamp":"2026-11-26T09:00:00.000Z","cwd":"/w","sessionId":"5f0c2b1e-7a43-4d0e-9b51-2c8e6a1d0f93","version":"2.1.332","gitBranch":"","userType":"external","entrypoint":"cli"}
{"parentUuid":"a1","isSidechain":false,"type":"assistant","message":{"role":"assistant","content":[{"type":"text","text":"Ready."}]},"uuid":"a2","timestamp":"2026-11-26T09:00:02.000Z","cwd":"/w","sessionId":"5f0c2b1e-7a43-4d0e-9b51-2c8e6a1d0f93","version":"2.1.332"}
`

// refillDesk makes desk id's Claude folder as its start does, with what its run wrote: its conversation and a todo.
func refillDesk(t *testing.T, id string, c deskClaude) (folder, transcript string) {
	t.Helper()
	folder = deskClaudeFolder(supportDir, id)
	if err := makeDeskClaude(folder, c); err != nil {
		t.Fatal(err)
	}
	transcript = filepath.Join(folder, "projects", "-w", "5f0c2b1e-7a43-4d0e-9b51-2c8e6a1d0f93.jsonl")
	writeFile(t, transcript, refillTranscript)
	writeFile(t, filepath.Join(folder, "todos", "t.json"), "[]")
	return folder, transcript
}

// topNames is what folder holds at its top, in order.
func topNames(t *testing.T, folder string) []string {
	t.Helper()
	entries, err := os.ReadDir(folder)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, entry := range entries {
		got = append(got, entry.Name())
	}
	return got
}

// The core's names are made again as a new folder's fill makes them, whatever the desk put there: a link to
// elsewhere, its own folder or file, a second name of a file elsewhere. Each is removed as itself, never followed, so
// nothing elsewhere changes; the desk's conversation and its other files stay byte for byte.
func TestARefillMakesTheCoresPartsAgainAndKeepsTheDesksOwn(t *testing.T) {
	isolate(t)
	macDeskLinks(t)
	account, settings := deskAccount(t, filepath.Join(homeDir, "accounts", "work"))
	accountJSON := readFile(t, filepath.Join(account, ".claude.json"))
	c := deskClaude{Account: account, Trusted: "/w", MCP: []string{"ticked"}}
	folder, transcript := refillDesk(t, "eeee00000001", c)
	fresh := readFile(t, filepath.Join(folder, ".claude.json"))

	elsewhere := t.TempDir()
	for name, text := range map[string]string{"notes.md": "elsewhere's notes", "plugins/keep.txt": "kept",
		"styles/s.md": "a style", "settings.json": "elsewhere's settings", "claude.json": `{"elsewhere":true}`} {
		writeFile(t, filepath.Join(elsewhere, filepath.FromSlash(name)), text)
	}
	plant := func(name string) string { return filepath.Join(folder, name) }
	for _, name := range deskClaudeMade {
		if err := os.RemoveAll(plant(name)); err != nil {
			t.Fatal(err)
		}
	}
	// What the desk put at each name: a link to a file elsewhere (CLAUDE.md), its own folder where a link was (skills),
	// a link to a folder elsewhere (plugins), a folder, a file and a link the account hasn't (commands, agents,
	// output-styles), the settings a link, and its .claude.json a second name of a file elsewhere.
	linkOrSkip(t, filepath.Join(elsewhere, "notes.md"), plant("CLAUDE.md"))
	writeFile(t, plant("skills/own/SKILL.md"), "the desk's own skill")
	linkOrSkip(t, filepath.Join(elsewhere, "plugins"), plant("plugins"))
	writeFile(t, plant("commands/c.md"), "the desk's own command")
	writeFile(t, plant("agents"), "a file the account hasn't")
	linkOrSkip(t, filepath.Join(elsewhere, "styles"), plant("output-styles"))
	linkOrSkip(t, filepath.Join(elsewhere, "settings.json"), plant("settings.json"))
	if err := os.Link(filepath.Join(elsewhere, "claude.json"), plant(".claude.json")); err != nil { // a second name
		t.Fatal(err)
	}

	for round := 1; round <= 2; round++ { // and again: a refill of a refilled folder is the same
		if err := refillDeskClaude(folder, c); err != nil {
			t.Fatalf("round %d: %v", round, err)
		}
		if got, want := topNames(t, folder), []string{".claude.json", "CLAUDE.md", "plugins", "projects", "settings.json", "skills", "todos"}; !slices.Equal(got, want) {
			t.Errorf("round %d: the folder holds %q, want %q", round, got, want)
		}
		for _, name := range []string{"CLAUDE.md", "plugins", "skills"} {
			if to, err := os.Readlink(plant(name)); err != nil || to != filepath.Join(account, name) {
				t.Errorf("round %d: %s links to %q (%v), want the account's", round, name, to, err)
			}
		}
		info, err := os.Lstat(plant("settings.json"))
		if err != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0o400 || readFile(t, plant("settings.json")) != settings {
			t.Errorf("round %d: settings.json %v %v, %q", round, info, err, readFile(t, plant("settings.json")))
		}
		info, err = os.Lstat(plant(".claude.json"))
		if err != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0o600 || readFile(t, plant(".claude.json")) != fresh {
			t.Errorf("round %d: .claude.json %v %v:\n%s\nwant the fresh seed:\n%s", round, info, err, readFile(t, plant(".claude.json")), fresh)
		}
		if readFile(t, transcript) != refillTranscript || readFile(t, filepath.Join(folder, "todos", "t.json")) != "[]" {
			t.Errorf("round %d: the desk's own files changed", round)
		}
	}
	// Nothing elsewhere changed, nor the account's own files.
	for name, text := range map[string]string{"notes.md": "elsewhere's notes", "plugins/keep.txt": "kept",
		"styles/s.md": "a style", "settings.json": "elsewhere's settings", "claude.json": `{"elsewhere":true}`} {
		if got := readFile(t, filepath.Join(elsewhere, filepath.FromSlash(name))); got != text {
			t.Errorf("%s elsewhere is %q, want %q", name, got, text)
		}
	}
	if readFile(t, filepath.Join(account, ".claude.json")) != accountJSON || readFile(t, filepath.Join(account, "settings.json")) != settings ||
		readFile(t, filepath.Join(account, "skills", "s", "SKILL.md")) != "a skill" {
		t.Error("the account's own files changed")
	}

	// An account with no settings now: the desk's copy goes, and none is made.
	if err := os.Remove(filepath.Join(account, "settings.json")); err != nil {
		t.Fatal(err)
	}
	if err := refillDeskClaude(folder, c); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(plant("settings.json")); err == nil {
		t.Error("a settings.json was left for an account that has none")
	}
}

// A refill is refused, with nothing changed, when the folder isn't the desk's own folder (missing, a file, a link to
// elsewhere) or the account's files can't be read: the desk's plants stay as they were, for the next try to remove.
func TestARefillIsRefusedBeforeItChangesAnything(t *testing.T) {
	isolate(t)
	macDeskLinks(t)
	account, _ := deskAccount(t, "")
	c := deskClaude{Trusted: "/w"}
	folder, transcript := refillDesk(t, "eeee00000002", c)

	// The folder: missing, a file, or a link to elsewhere (the folder elsewhere stays as it is).
	elsewhere := t.TempDir()
	writeFile(t, filepath.Join(elsewhere, "settings.json"), "elsewhere's")
	missing := deskClaudeFolder(supportDir, "eeee00000003")
	file := deskClaudeFolder(supportDir, "eeee00000004")
	writeFile(t, file, "a file")
	linked := deskClaudeFolder(supportDir, "eeee00000005")
	if err := os.MkdirAll(filepath.Dir(linked), 0o700); err != nil {
		t.Fatal(err)
	}
	linkOrSkip(t, elsewhere, linked)
	for name, at := range map[string]string{"missing": missing, "a file": file, "a link": linked} {
		if err := refillDeskClaude(at, c); !errors.Is(err, errDeskClaude) {
			t.Errorf("%s: %v, want errDeskClaude", name, err)
		}
	}
	if _, err := os.Lstat(missing); err == nil {
		t.Error("a missing folder was made")
	}
	if got := topNames(t, elsewhere); !slices.Equal(got, []string{"settings.json"}) || readFile(t, filepath.Join(elsewhere, "settings.json")) != "elsewhere's" {
		t.Errorf("refilled through a link: elsewhere holds %q", got)
	}

	// The account's files unreadable: the desk's plant and its conversation stay as they were.
	if err := os.Remove(filepath.Join(folder, "settings.json")); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(folder, "settings.json"), "the desk's plant")
	accountJSON := filepath.Join(homeDir, ".claude.json")
	saved := readFile(t, accountJSON)
	settings := filepath.Join(account, "settings.json")
	for name, refusal := range map[string]error{"no .claude.json": errHireNoConfig, "not Claude Code's shape": errHireTrust,
		"settings a folder": errDeskClaude} {
		writeFile(t, accountJSON, saved)
		if err := os.RemoveAll(settings); err != nil {
			t.Fatal(err)
		}
		writeFile(t, settings, "{}")
		switch name {
		case "no .claude.json":
			if err := os.Remove(accountJSON); err != nil {
				t.Fatal(err)
			}
		case "not Claude Code's shape":
			writeFile(t, accountJSON, "[]")
		case "settings a folder":
			if err := os.Remove(settings); err != nil {
				t.Fatal(err)
			}
			if err := os.Mkdir(settings, 0o700); err != nil {
				t.Fatal(err)
			}
		}
		if err := refillDeskClaude(folder, c); err != refusal {
			t.Errorf("%s: %v, want %v", name, err, refusal)
		}
		if readFile(t, filepath.Join(folder, "settings.json")) != "the desk's plant" || readFile(t, transcript) != refillTranscript {
			t.Errorf("%s: the folder changed before the refusal", name)
		}
		if got := topNames(t, folder); !slices.Equal(got, []string{".claude.json", "CLAUDE.md", "plugins", "projects", "settings.json", "skills", "todos"}) {
			t.Errorf("%s: the folder holds %q", name, got)
		}
	}
}

// On Linux, where the links are copies, a refill copies again, into a real folder where the desk put a link: never
// through it, and nothing elsewhere changes.
func TestOnLinuxARefillCopiesAgainNeverThroughAPlant(t *testing.T) {
	isolate(t)
	saved := deskClaudeCopies
	deskClaudeCopies = true
	t.Cleanup(func() { deskClaudeCopies = saved })
	account, _ := deskAccount(t, filepath.Join(homeDir, "accounts", "work"))
	c := deskClaude{Account: account, Trusted: "/w"}
	folder, transcript := refillDesk(t, "eeee00000006", c)

	elsewhere := t.TempDir()
	writeFile(t, filepath.Join(elsewhere, "s", "SKILL.md"), "elsewhere's skill")
	if err := os.RemoveAll(filepath.Join(folder, "skills")); err != nil {
		t.Fatal(err)
	}
	linkOrSkip(t, elsewhere, filepath.Join(folder, "skills"))
	if err := os.Remove(filepath.Join(folder, "CLAUDE.md")); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(folder, "CLAUDE.md", "x.md"), "the desk's folder where the notes' copy was")
	writeFile(t, filepath.Join(account, "skills", "s", "SKILL.md"), "a skill, changed")

	if err := refillDeskClaude(folder, c); err != nil {
		t.Fatal(err)
	}
	info, err := os.Lstat(filepath.Join(folder, "skills"))
	if err != nil || !info.IsDir() {
		t.Fatalf("skills is %v (%v), want a folder of copies", info, err)
	}
	if got := readFile(t, filepath.Join(folder, "skills", "s", "SKILL.md")); got != "a skill, changed" {
		t.Errorf("the skill's copy is %q", got)
	}
	if info, err := os.Lstat(filepath.Join(folder, "CLAUDE.md")); err != nil || !info.Mode().IsRegular() ||
		readFile(t, filepath.Join(folder, "CLAUDE.md")) != "the owner's notes" {
		t.Errorf("CLAUDE.md is %v (%v), want the notes' copy", info, err)
	}
	if got := readFile(t, filepath.Join(elsewhere, "s", "SKILL.md")); got != "elsewhere's skill" || len(topNames(t, elsewhere)) != 1 {
		t.Errorf("copied through a link: elsewhere's skill is %q, it holds %q", got, topNames(t, elsewhere))
	}
	if readFile(t, transcript) != refillTranscript {
		t.Error("the desk's conversation changed")
	}
}
