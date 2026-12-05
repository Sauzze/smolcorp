package desktop

import "testing"

// "Remember this General Manager" (FXGMREMEMBER, design §3.6): the owner's own words say plainly what it lets in on
// Windows, where hires have no sandbox, and what Smolcorp's checks there are worth (RTRMBWIN O6, O7), so a later
// edit can't drop it while the feature stays.
func TestTheDocsSayPlainlyWhoARememberedGMLetsInOnWindows(t *testing.T) {
	const plain = "On Windows, hires have no sandbox: a hire, or any program of yours, that runs the same command gets in " +
		"too, and one can write such a record itself."
	for _, doc := range [][]string{{"docs", "keys-and-guard.md"}, {"docs", "manager", "README.md"}} {
		mustSay(t, doc[len(doc)-1], repoText(t, doc...), plain)
	}
	mustSay(t, "docs/keys-and-guard.md", repoText(t, "docs", "keys-and-guard.md"),
		"**On Windows, a remembered General Manager.**", "**On Windows, a planted grant.**",
		`"The same command" means the same words, not the same program`, "PATH, PATHEXT",
		"from the asking program's own memory", "It isn't a wall", "Remember helps you notice a misuse, it doesn't prevent one.")
	mustSay(t, "docs/windows-linux.md", repoText(t, "docs", "windows-linux.md"),
		"a hire, or any program of yours, that runs the same command gets in too")
}

// databaseDocsAdvice is what the docs say to do about a desk the database rule counts: whichever Setup offers it
// (FXRMBFINALR4), "that desk" named so, as the sentence before also says "it" of the opt-in (RTRMBFINALR4's nit 1).
// databaseWindowAdvice is the window's, where it can't tell which case a desk is: the 4 Dec ruling's words as they are.
const (
	databaseDocsAdvice   = "Restart that desk in Setup, or fire it and hire it again if Setup has no Restart for it."
	databaseWindowAdvice = "Restart it in Setup, or fire it and hire it again if Setup has no Restart for it."
)

// The Mac has Remember since the final combine (FXRMBFINAL): the docs say what it keeps there and what it can't stop
// (RTRMBMACASK (a), (b), (c) and O3), the Windows tray's notice, and no longer that a Mac gets it later. The database
// rule names the desk that started with the opt-in on (RTRMBFINAL B1); a held Forget goes once it can (O2), in the
// core's words (rememberForgetHeld), the next `smolcorp gm login` named as such (RTRMBFINALR1 O7); on a Mac a use
// shows, nothing announces it (O5); and a program the database started for a hire may outlive its desk (O4). What to do
// about that desk says what Setup does, in the words of the 4 Dec ruling, the docs naming "that desk"
// (databaseDocsAdvice) and the window keeping the ruling's own (databaseWindowAdvice).
func TestTheDocsSayWhatARememberedGMIsOnAMac(t *testing.T) {
	keys := repoText(t, "docs", "keys-and-guard.md")
	mustSay(t, "docs/keys-and-guard.md", keys,
		"(Windows with WebView2, and a Mac)", "in an item of Smolcorp's own in your Keychain",
		"signed by Smolcorp's team, can be remembered", "a copy of Smolcorp you built yourself always asks",
		"Remember is off on a Mac while **My local database asks for a password** is on",
		"and while a desk that started with it on still runs, even across a restart of Smolcorp",
		databaseDocsAdvice, "which is why Remember is off while **My local database asks for a password** is on, and while a desk that started with it on still runs",
		"started with it on still runs. A program it started for a hire while that hire could reach it may still be running as you.",
		"takes it out once it can: at the next unlock of your Mac, or the next `smolcorp gm login`.",
		"Every use shows in the office and in Setup", "**On a Mac, a remembered General Manager.**",
		"**a desk with no sandbox**", "(`node --inspect`), a notebook server, a dev tool's remote control",
		"a start file the sandbox doesn't keep hires from writing", "not your PATH or the rest of the environment",
		"a notice titled Smolcorp also comes up from its tray icon, with Windows' notification sound")
	readme := repoText(t, "docs", "manager", "README.md")
	mustSay(t, "docs/manager/README.md", readme,
		"On Windows and on a Mac, you can spare yourself that click", "in an item of Smolcorp's own in your Keychain",
		"**On a Mac, not while your hires can reach your local database.**",
		"and while a desk that started with it on still runs (even across a restart of Smolcorp)", databaseDocsAdvice,
		"takes it out once it can: at the next unlock of your Mac, or the next `smolcorp gm login`.", "a desk with no sandbox",
		"(`node --inspect`, a notebook server, a dev tool's remote control)",
		"a file a hire wrote that one of your programs runs later", "not your PATH or the rest of the environment",
		"a notice titled Smolcorp also comes up from its tray icon")
	winlin := repoText(t, "docs", "windows-linux.md")
	mustSay(t, "docs/windows-linux.md", winlin,
		"a notice titled Smolcorp also comes up from its tray icon, with Windows' notification sound",
		"(notifications turned off, or Focus Assist on)", "A Mac has it too, in its Keychain.")
	for name, text := range map[string]string{"docs/keys-and-guard.md": keys, "docs/manager/README.md": readme,
		"docs/windows-linux.md": winlin} {
		mustNotSay(t, name, text, "Smolcorp will keep it in your Keychain in a later release", "A Mac gets it in a later release",
			"until then, every login there asks you", "takes it out at the next unlock", "Every use is announced, in the office and in Setup",
			"at the next unlock of your Mac, or the next login.", "Restart that desk in Setup first.", databaseWindowAdvice)
	}
	// What to do about a desk the database rule counts, the window's own words where it can't tell which desk
	// (FXRMBFINALR4): never only "restart", which Setup doesn't offer every such desk.
	mustSay(t, "rememberDatabaseOpen", rememberDatabaseOpen, " still runs. "+databaseWindowAdvice)
	// The held Forget's words in the core, the docs' own.
	mustSay(t, "rememberForgetHeld", rememberForgetHeld,
		"It will remove it once it can: at the next unlock of your Mac, or the next smolcorp gm login.")
}
