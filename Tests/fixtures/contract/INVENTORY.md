# The route contract: inventory

Every route the Mac app's own engine served until 1.25.0 (its Swift engine, deleted in M7), who may call it,
what it takes and answers, which fixture covers it, and whether the Go app (`desktop/`), which every Mac runs
since 1.25.0, serves it: **served**, **404**, or **differs** (served, with a known gap).

- The fixtures beside this file were written from the Swift engine's answers by its `ContractTests.swift`, gone
  with it in M7: they're now the reference the Go app keeps, asked of it by `desktop/contract_test.go`, and
  changed by hand, with that test, when the contract changes. Shapes, not values: status, kind of body (refusals too),
  and for JSON its keys, their types and a closed set's values (a session's state, an agent…). Nothing empty
  stands for anything: a null, `{}` or `[]` where the Mac has something is a difference. `contract.json` holds
  the shapes routes share (the setup state, the snapshot) and what each fixture's `given` sets up.
- **Go** is checked by `desktop/contract_test.go` for every route with a fixture here: it must be what the
  known gaps (the last table) make it. For a route without one it is read from `desktop/server.go`, and
  cross-checked with `docs/GO-PARITY.md`; a "404" there is asked of the Go app in process, and must be 404, and
  names who serves it (`404, owner: <who>`, as the known gaps' Owner). A "served" one is checked too: a file of
  the web folder is asked for; a setup route must have its callers in Go's route table and its case in the router.
- What only macOS does (Accessibility, keys pressed in other apps, In the Dock, dictation, Add smolcorp to
  Terminal, the Grok Bot app, what a desk's terminal lets the office do) the Go app says and serves only as the
  Mac app's engine, asking the app over the host bridge (`desktop/hostbridge.go`, whose actions are in
  `Tests/fixtures/bridge/actions.json`); on Linux and Windows those fields are left out and those routes are 404.
  `desktop/contract_test.go` asks with a stand-in for the Mac app, so the Mac's answers are checked on any computer.
- **Fixture** names the file, or says `none: ` and why: no fixture asks a route that writes the home folder,
  asks the Keychain, opens a window, a picker or a terminal, starts another program, or reaches another
  computer. Those have their refusals in a fixture where one comes first.
- What only the native iPhone app asked (`/glossary`, `/notifications`, `/reviews`, `/setup/notify`) has no rows:
  the app and its Mac side were dropped (M7DROP), and the phone's web page needs none of it.
- Callers: `page` (the setup page's cookie), `tool` (a tool's key: since 1.26 (SK2) no file holds one; a terminal
  asks for it at `/terminal/ask` and gets it on the owner's Allow in Smolcorp's own Settings window, on a Mac or on
  Windows with WebView2 (FXWINTOOLASK); the `selftest-key` file opens `GET /setup/selftest`
  alone), `gm` (the GM's token), `hire` (a
  hire's send key), as `frontdesk/routes.json`; `phone` (a paired phone: its requests signed with its key, or
  the key itself on this computer and over Tailscale only (SECWIFI); or the office's own window),
  `window` (the office's window on this computer only), `hook` (the hook's key, from this computer), `anyone`.
  Each route outside setup is also asked by one who isn't its caller ("not one of its callers").


## The office, the phone and the hook

| Method | Path | Callers | Request | Answer | Statuses | Fixture | Go |
|---|---|---|---|---|---|---|---|
| GET | `/` | anyone | `?t=` a phone's key (this computer and Tailscale only), or signed (SECWIFI); `?deck` the deck alone, its key after `#` | HTML: the pairing page without a key, the deck with one or `?deck` | 200, 403 (not addressed directly) | none: a file of the app's web folder, which the test bundle doesn't have | served |
| GET | `/office` | anyone | `?t=` | as `/` | 200, 403 | none: a file of the app's web folder, which the test bundle doesn't have | served (Go also swaps a tray token `?o=` for the window key, 303) |
| GET | `/icon.png` | anyone | — | PNG: the logo's 180 px icon | 200 | none: a file of the app's web folder, which the test bundle doesn't have | served |
| GET | `/favicon-16.png` | anyone | — | PNG | 200 | none: a file of the app's web folder, which the test bundle doesn't have | served |
| GET | `/favicon-32.png` | anyone | — | PNG | 200 | none: a file of the app's web folder, which the test bundle doesn't have | served |
| GET | `/office.js` | anyone | — | JS | 200 | none: a file of the app's web folder, which the test bundle doesn't have | served |
| GET | `/guide.js` | anyone | — | JS | 200 | none: a file of the app's web folder, which the test bundle doesn't have | served |
| GET | `/sounds/*` | anyone | keys/talk .m4a/.webm | audio | 200 | none: a file of the app's web folder, which the test bundle doesn't have | served |
| POST | `/pair` | anyone | `{code}`, on this computer or over Tailscale only (SECWIFI); or the QR code's claim, signed with its key, `?p=` the phone's own part | `{key}`; the claim: empty | 200, 204, 403 `{error}` (a typed code over the Wi-Fi; a claim also `{why, now}`), 409 `{error}` (Go: a typed code while the records can't take a phone, in Setup's words: 1.26 SK1) | office.json | served |
| POST | `/hook` | hook | hook event; headers `x-agentdeck-agent`, `-tab`, `-tty`, `-project`, `-pid`, `-parent`, `-at`, `-billing` | empty | 204, 400 (a header twice), 401, 403 (another desk's event), 404 (not local, not POST); a 403 is counted for the key's desk, a 401 whose tab names an open desk's recorded tmux socket as a claim on that desk, both shown in `hookDropped` and the self-test only, never acted on (1.26.2, FXHOOKSENDDROP) | office.json, frontdesk/hook-events.json | served |
| GET | `/events` | phone | `?t=` | event stream: `data:` the snapshot at once and at each change, `event: ping` | 200, 401 | state.json | differs |
| POST | `/focus` | phone | `?session=`; a hire in T3 Code's desk opens its own thread in T3 Code (T3D-a) | empty, or text | 204, 404, 409 | office.json | served |
| POST | `/act` | phone | `?action=` accept, send, reject, esc, up, down, clear, button, effort, scroll, mic, swap (`&from=&to=`, and `&floor=` 0 to 5 for the floor shown, 0 when left out), style, music, fire, hire, move, seen, language, cleanup, settings, choose, letgo (a hire in T3 Code's desk, T3D-a; any other action there is 409; on a desk in a terminal Smolcorp can only watch, every control, the effort dial included, is 409 "Smolcorp can't do that in this terminal yet.": FXC2b)…; `&session=` | empty, or text | 204, 400, 403, 404, 409 | office.json | served |
| POST | `/summary` | phone | `?session=` | `{summary}` or `{error}` | 200, 400–503 `{error}` | office.json | served |
| GET | `/approvals` | phone | — | `{approvals, at}` | 200, 403 (not Tailscale) | office.json | served |
| GET | `/conversation` | phone | `?session=&before=&size=` | a page of the conversation | 200, 204, 400, 403, 404 | office.json | served |
| GET | `/session/info` | phone | `?id=` or `?session=` | account, model, time, tokens | 200, 403, 404 | office.json | served |
| POST | `/dictate` | phone | `{text, send}`, over Tailscale, or the Wi-Fi with Typing over Wi-Fi on (I34, SECWIFI); several lines as one paste (tmux by the pane's flag; Terminal.app, iTerm2 and Ghostty through the clipboard and ⌘V, Claude Code only) | empty or text | 204, 400, 403 (the office's window, the phone mic off, Typing over Wi-Fi off, no Accessibility for ⌘V), 404, 409 (a hire in T3 Code's desk: nothing types into it; asking; several lines where its terminal or agent can't take one paste, a tmux pane in copy mode, the Mac locked for ⌘V; through the clipboard: working, not in front of its tab, something else reading the tab's keys (an editor, a pager, a shell, anything else), the tab not known, not brought or kept in front, the Mac in use, the clipboard can't be put back, another paste still on it), 503 (the terminal stopped answering; ⌘V went but the paste wasn't read in time, no Return) | office.json | served |
| POST | `/peek` | phone | `?session=` | the input line | 200, 403 | office.json | served |
| POST | `/choose` | phone | `?option=other&choice=`, `{text}`, over Tailscale, or the Wi-Fi with Typing over Wi-Fi on (I34, SECWIFI), one line | empty | 204, 400 (several lines too), 403 | office.json | served |
| GET | `/choice` | phone | `?session=` | a prompt's command or file | 200, 403 | office.json | served |
| GET | `/t3code` | window | `?session=&fresh=1` | `{installed, …, hire}`, and `lane` for a hire in T3 Code | 200, 403 (a phone), 404 (T3 Code off) | office.json | served |
| POST | `/t3code/open` | window | `?session=` | empty or text | 204, 403, 404 (T3 Code off, not a hire), 409 | office.json | served |
| GET | `/hire/window` | window | — | `{background}`: whether hires run in the background | 200, 403 (a phone) | office.json | served |
| POST | `/hire/window` | window | `?session=` | empty or text: a window attached to the hire's tmux session | 204, 403 (a phone), 404 (not a hire), 409 | office.json | served |
| POST | `/bots/<id>/event` | page, tool | `{type: report or seen or start or stop, text, count, at}` | empty | 204, 400, 401, 404 | office.json | served |

## Setup: the page, the state and its switches

| Method | Path | Callers | Request | Answer | Statuses | Fixture | Go |
|---|---|---|---|---|---|---|---|
| GET | `/setup` | page, tool | — | HTML: setup.html | 200, 404 (not local) | none: a file of the app's web folder, which the test bundle doesn't have | served |
| POST | `/setup/session` | page, tool | the menu link's key in `x-smolcorp-setup-key` | empty, `Set-Cookie`; a link's token used a second time: `{usedFirst, message, changed}` (what it did, in words) and the session it opened ends; every later use of that token, until it is forgotten, gets the same 409 (1.26, SK2). The warning stays in `/setup/state` as `usedFirst` (`at`, `times`, `changed`, `clearIn`, window or tray) and in the menu (`usedFirst` in its state) until the owner clears it. Off the Mac, Smolcorp's own Settings window (Windows with WebView2, 1.26, FXOWNSETTINGS) sends the token it was handed in-process in `X-Smolcorp-Window-Once` instead: once, for a window session, never a link's (a used or unknown one is 401); beside that window a browser's session only looks, as on a Mac | 204, 401, 409 | setup.json | served |
| GET | `/setup/state` | page, tool | — | the setup state (a tool: no code, no webhook secret) | 200, 401 (`X-Smolcorp-App: mac`) | state.json | differs |
| GET | `/setup/preview` | page, tool | — | HTML: deck.html, framed by this deck only | 200 | none: a file of the app's web folder, which the test bundle doesn't have | served |
| GET | `/setup/selftest` | page, tool | — (or the check-only key in `x-smolcorp-selftest-key`, which opens this route alone) | `{checks: […], …}` | 200 | none: runs the self-test, which looks at the hooks, the login item and the agents' own commands | served |
| POST | `/setup/fix` | page, tool | `?fix=&auto=1` | the self-test | 200, 400, 403 (a tool: repair only), 409 | setup.json | served |
| POST | `/setup/scroll` | page, tool | `?enabled=` | the setup state | 200, 409 (Go: while the records' key can't be read, a change that would come back at the restart, as anything but a plain setting switched off, changed or taken off: 1.26 SK1F) | setup.json | differs |
| POST | `/setup/maxconfirm` | gm, page | `?enabled=` | the setup state | 200 | setup.json | differs |
| POST | `/setup/guide` | page, tool | `?done=` | the setup state | 200 | setup.json | differs |
| POST | `/setup/music` | page, tool | `?enabled=` | the setup state | 200 | none: asks the music app what's playing | served |
| POST | `/setup/phonemic` | gm, page | `?enabled=&autosend=` | the setup state | 200, 409 (Go: while the records' key can't be read, a change that would come back at the restart, as anything but a plain setting switched off, changed or taken off: 1.26 SK1F) | setup.json | differs |
| POST | `/setup/dock` | page, tool | `?enabled=` | the setup state | 200 | none: shows or hides the app in the Dock | served (under the Mac app, through the bridge; 404 on Linux and Windows) |
| POST | `/setup/ontop` | page, tool | `?enabled=` | the setup state | 200 | none: puts the office's window on top, on Windows, and under the Mac app its own window (FXC1b) | Windows only (and under the Mac app, through the bridge; 404 on Linux: no window) |
| POST | `/setup/office` | page, tool | — | empty | 204 | none: opens the office's window, or the browser | served (opens the browser; under the Mac app, its office window through the bridge) |
| POST | `/setup/login` | gm, page | `?enabled=` | the setup state | 200 | none: writes the login item in your home folder | served |
| POST | `/setup/accessibility` | page, tool | — | empty | 204 | none: asks macOS for Accessibility, a system prompt | served (under the Mac app, through the bridge; 404 on Linux and Windows) |
| POST | `/setup/hooks` | gm, page | `?remove=1` to disconnect | the setup state (`notice`) | 200, 409 (test copy), 500, 409 (Go: while the records' key can't be read, a change that would come back at the restart, as anything but a plain setting switched off, changed or taken off: 1.26 SK1F) | none: writes the agents' hooks in your home folder | served |
| POST | `/setup/logo` | page, tool | `?logo=smolcorp or keys` | the setup state | 200, 400 | setup.json | differs |
| GET | `/setup/logo/<logo>` | page, tool | — | PNG | 200, 404 | setup.json | served |
| POST | `/setup/theme` | page, tool | colours | empty | 204 | setup.json | served |
| POST | `/setup/layout` | gm, page | a layout | empty | 204, 400 | setup.json | served |
| POST | `/setup/pin` | gm, page | `?key=&folder=&floor=` (floor 0 to 5, 0 when left out) | empty | 204, 400 | setup.json | served |
| POST | `/setup/unpin` | gm, page | `?key=&floor=` (floor 0 to 5, 0 when left out) | empty | 204, 400 | setup.json | served |
| POST | `/setup/floors` | gm, page | `{floors?, rules?}` | the setup state | 200, 400 | setup.json | differs |
| POST | `/setup/profiles` | gm, page | `?action=switch or save or rename or delete or import or check&name=&to=` | the setup state; check: the profile | 200, 400 | setup.json, frontdesk/profiles.json | differs |
| POST | `/setup/webhook` | gm, page | `{enabled, url, secret, outside, events}` | the setup state | 200, 400, 403 (Go: the GM asking for more than `{"enabled": false}`, FXBROWSERSTRICT), 409 (Go: while the records' key can't be read, a change that doesn't leave it as saved, so nothing taken away is saved until the owner unlocks the keychain and restarts: 1.26 SK1) | setup.json | differs |
| POST | `/setup/webhook/test` | gm, page | — | the setup state | 200 | none: sends a webhook to its address | served |
| POST | `/setup/pair` | page | — | the setup state with the code | 200 | setup.json | differs |
| POST | `/setup/unpair` | gm, page | `?phone=` or `?all=1` | the setup state | 200, 400, 409 (Go: while the records' key can't be read, so nothing taken away is saved until the owner unlocks the keychain and restarts: 1.26 SK1) | setup.json | differs |
| GET | `/setup/qr.png` | page | `?via=tailnet` | PNG | 200, 404 (no code) | setup.json | served |
| POST | `/setup/summaries` | page | `?enabled=&confirmed=1&provider=` | the setup state | 200, 400, 409 (Go: off while the records' key can't be read, so nothing taken away is saved until the owner unlocks the keychain and restarts: 1.26 SK1) | setup.json | differs |
| POST | `/setup/summary/provider` | page | `?id=&confirmed=1` | the setup state | 200, 400, 409 (Go: while the records' key can't be read, a change that would come back at the restart, as anything but a plain setting switched off, changed or taken off: 1.26 SK1F) | setup.json | served |
| POST | `/setup/summary/check` | page, tool | — | the setup state | 200 | none: runs each coding agent's own command | served |
| POST | `/setup/summary/key` | page | `{key}` or `?remove=1` | the setup state | 200, 400 | setup.json | served |
| POST | `/setup/dictation` | gm, page | `?enabled=&language=&claude=&cleanup=` | the setup state | 200, 400, 409 (Go: while the records' key can't be read, a change that would come back at the restart, as anything but a plain setting switched off, changed or taken off: 1.26 SK1F) | setup.json | served |
| POST | `/setup/dictation/glossary` | page, tool | `[names]` | the setup state | 200, 400, 409 (Go: while the records' key can't be read, a change that would come back at the restart, as anything but a plain setting switched off, changed or taken off: 1.26 SK1F) | setup.json | served |
| POST | `/setup/keystrokes` | page | `?enabled=` | the setup state | 200, 400, 409 (Go: off while the records' key can't be read, so nothing taken away is saved until the owner unlocks the keychain and restarts: 1.26 SK1; `/setup/keystrokes/apps?remove=` too) | setup.json | served |
| POST | `/setup/keystrokes/apps` | page | `?add=` or `?remove=` | the setup state | 200, 400, 409 | setup.json | served |
| POST | `/setup/officekey` | page | `?keys=` recorded keys (`alt+cmd+O`), `default` or `off` | the setup state | 200, 400 (no ⌘, ⌥ or ⌃; the Mac's own keys, by what they type on the layout in use), 409 (macOS has them switched on, or won't let them be held) | setup.json | differs |
| POST | `/setup/terminal-command` | page | `?remove=1` | the setup state | 200, 409 | none: writes the smolcorp link and your shell's PATH line | served (under the Mac app, through the bridge; 404 on Linux and Windows) |
| GET | `/setup/claude-accounts` | gm, page, tool | — | `{found, most, profiles}` | 200 | setup.json | served |
| POST | `/setup/claude-accounts` | page | `{profiles: [{name, dir}]}` | as GET | 200, 400, 409 (Go: while the records' key can't be read, a change that would come back at the restart, as anything but a plain setting switched off, changed or taken off: 1.26 SK1F) | setup.json | served |
| GET | `/setup/guard` | gm, page, tool | — | `{extra, groups, limits}` | 200 | setup.json | served |
| POST | `/setup/guard` | page | the guard's groups and patterns | as GET | 200, 400, 409 (Go: the records' key can't be read, so nothing is saved until the owner unlocks the keychain and restarts: 1.26 SK1), 500 | setup.json | served |
| GET | `/setup/sandbox` | page | — | `{on, here, gmByHand, desks: [{id, name, sandboxed, tag, apply?, restart?, restartWhy?}], unsandboxed, remoteLogin, databaseOptIn, gitPlants: [{id, file, key?, value?, why, removable}]}`: whether desks start in their sandbox (AQ1; false on a system that starts none there, whatever the switch), whether this system starts any there (a Mac), whether a GM was started by hand (outside any sandbox), and each open desk with its tag ("" in its sandbox, else why not: started before 1.26 or while the sandbox was off, taken over or run in T3 Code, or "No sandbox on this computer yet." on Linux and Windows, which has none in 1.26). Setup's Sandbox row besides (1.26, SA-X14): for a desk without its sandbox, or one to restart so a change applies (`apply`, SA-M12's words), whether "Restart in the sandbox" is offered (`restart`) or why not (`restartWhy`); how many desks run without the sandbox, a GM started by hand among them (§A5.3); Remote Login as the last desk start found it (`on`, `off`, or "" before any); AQ21's opt-in; the old git plants desk starts found in a repository's shared .git, each once, `removable` unless it is a folder Smolcorp couldn't read or look through (SA-X12's, NB2) (1.26, SA-X14) | 200, 403 (a tool, the GM, a hire, an MCP key, a night job) | none: the sandbox's switch (1.26, SA-X13), new in the Go app; desktop/sandboxswitch_test.go asks it | served |
| POST | `/setup/sandbox` | page | `?on=0` (off) or `?on=1` | as GET. Off, the desks started from then on start as before 1.26, outside a sandbox, tagged; a desk keeps its tag, in its sandbox or not, until it starts again; Smolcorp never stops or restarts a desk itself. Sealed in config.json (`sandboxOff`): one written by another program counts for nothing (1.26, SA-X13) | 200, 400, 403 (a tool, the GM, a hire, an MCP key, a night job), 409 (on a system whose desks start in no sandbox, Linux and Windows: nothing to switch; while the records' key can't be read, a change that would come back at the restart, as anything but a plain setting switched off, changed or taken off: 1.26 SK1F) | none: the sandbox's switch (1.26, SA-X13), new in the Go app; desktop/sandboxswitch_test.go asks it | served |
| POST | `/setup/sandbox/database` | page | `?on=0` (off) or `?on=1` | as GET `/setup/sandbox`. On is AQ21's opt-in, "my local database asks for a password": taken only once Smolcorp's own password-less login fails at every local Postgres and MySQL place (SA-M12); a login that gets in, or a place whose answer can't be read, is refused with the place and the login named. Off is always taken. Sealed in config.json (`localDatabaseAsksPassword`) (1.26, SA-X14) | 200, 400, 403 (a tool, the GM, a hire, an MCP key, a night job), 409 (a login got in, or couldn't be told; on Linux and Windows: no sandbox to apply it to; while the records' key can't be read: 1.26 SK1F) | none: Setup's Sandbox row (1.26, SA-X14), new in the Go app; desktop/sandboxrow_test.go asks it | served |
| POST | `/setup/sandbox/restart` | page | `?id=` a desk's registry id | `{ok, name}` once the desk runs in its sandbox again: its Claude Code ended (only while its window is idle with nothing typed) and started fresh in the same worktree and branch, in its sandbox, its conversation not carried over (AQ17). Smolcorp never restarts a desk by itself | 200, 403 (a tool, the GM, a hire, an MCP key, a night job), 404 (no such open desk), 409 (each with what to do instead: the sandbox off; in its sandbox already; the GM; T3 Code; not in a tmux of Smolcorp's own; the API key; not Claude Code; its window busy; a fire, Take over or restart under way; Linux and Windows: no sandbox; while the records' key can't be read, nothing stopped: 1.26 SK1), 500 (stopped and not started again: its place as it left it, Restart again or fire it) | none: Setup's Sandbox row (1.26, SA-X14), new in the Go app; desktop/sandboxrow_test.go asks it | served |
| POST | `/setup/sandbox/gitplant` | page | `?id=` a plant's id from GET `/setup/sandbox` | as GET `/setup/sandbox`, once the hook or remote file is removed (a link, not what it leads to), or the setting's one value taken out of its file, only while it is as it was listed; each .git it was found in is then looked through again. Smolcorp removes nothing by itself (1.26, SA-X14) | 200, 403 (a tool, the GM, a hire, an MCP key, a night job), 404 (not listed), 409 (changed since it was listed: nothing removed; one Smolcorp can't remove, with its file to look at) | none: Setup's Sandbox row (1.26, SA-X14), new in the Go app; desktop/sandboxrow_test.go asks it | served |
| POST | `/setup/choices` | page | `?t3=&background=&asked=1`, each 0 or 1 | the setup state, and `windowsSaid` when it switched hires to the background | 200, 400 (background without tmux), 409 (Go: while the records' key can't be read, a change that would come back at the restart, as anything but a plain setting switched off, changed or taken off: 1.26 SK1F) | setup.json | differs |
| GET | `/setup/t3code` | page | `?fresh=1` | `{installed, …, lane}` | 200, 404 (T3 Code off) | setup.json (T3 Code off; with it on, it looks for the T3 Code app and runs its command: not asked) | served |
| POST | `/setup/t3code/open` | page | `{id}` | empty or text | 204, 404 (T3 Code off, no such hire), 409 | setup.json | served |
| POST | `/setup/t3code/letgo` | page | `{id}` | `{ok, recap, note, worktree, branch}` | 200, 404, 409 | setup.json | served |

## Setup: hiring, roles, briefs and bots

| Method | Path | Callers | Request | Answer | Statuses | Fixture | Go |
|---|---|---|---|---|---|---|---|
| POST | `/setup/hiring` | gm, page | `?enabled=&folder=&agent=&terminal=&tmux=`; `?claudeUnsigned=1` the page alone (1.26, RT126SG2 B2: an unsigned Claude Code refused after a signed one ran is the one to start from now on; `hiring.claudeUnsigned` in `/setup/state` names it) | the setup state | 200, 400, 403 (`claudeUnsigned` from anyone but the page; Go: the GM's `folder=`, or its `enabled=1`, RT126SWEEP3 P4 B1, F2), 409 (Go: off while the records' key can't be read, so nothing taken away is saved until the owner unlocks the keychain and restarts: 1.26 SK1) | setup.json | differs |
| POST | `/setup/hiring/choose` | page | `?pick=1&for=floor` | the setup state; pick: `{picked}` | 200 | none: opens the system's folder picker | served (the system's picker; under the Mac app, its folder panel through the bridge) |
| GET | `/setup/hire-folder` | page, tool | `?check=` | `{exists, fix, folder, home, problem, suggested}` | 200 | setup.json | served |
| POST | `/setup/hire-folder` | page | `?folder=&create=1` | as GET | 200, 400, 403 (the GM, a tool or a hire: every hire's sandbox holds this folder, RT126SWEEP3 P4 B1) | setup.json | served |
| GET | `/setup/hire-account` | page | — | `{account}`: Hire on, the Claude account the office's hires go on with more than one, `""` to ask each time | 200 | none: Hires and roles' Hire on (FXHIREACCOUNT), new in the Go app; desktop/hireaccount_test.go asks it | served |
| POST | `/setup/hire-account` | page | `?account=` one of the accounts `/setup/claude-accounts` lists, or none to ask each time | empty | 204, 403 (the GM, a tool, an MCP key or a hire; a browser's Setup beside Smolcorp's own window), 404 (no account by that name) | none: Hires and roles' Hire on (FXHIREACCOUNT), new in the Go app; desktop/hireaccount_test.go asks it | served |
| GET | `/setup/hire/folders` | page, tool | — | `{default, recent}` | 200 | setup.json | served |
| POST | `/setup/hire` | gm, page | `{role, folder, account, model, floor, worktree, apiKey, task, answers, engine, scope, resume}` (`engine: "t3"`: into T3 Code, experimental (Go: `Deck.hireIntoT3`); `scope`, Go only: the GM's own project, see the General Manager's section; `resume`, Go only, the page's alone: the id of a conversation of yours with Claude Code in that folder, on that account, which the hire carries on, forked, from a copy in its own Claude folder (DSGMRESUME §2); 400 for another spelling of it from the page; 409 for one the records name; one last written before they began is taken only as the page's own pick from its Older group (`older=1`), with every other check, 1.26.2) | empty or `{ok, desk, session}` | 200, 204, 400, 403 (`resume` from the GM), 404, 409 | setup.json, frontdesk/hire-guard.json | served |
| POST | `/setup/hire/gm` | gm, page | `?worktree=1&account=&resume=` (`resume`, a conversation to keep, 1.26.1: the page alone, 403 for the GM; another spelling the core folds to it, `Resume` or `reſume`, 403 for the GM and 400 for the page, 1.26.2; from the page, one from before the records too, its Older group's) | empty | 204, 409, and the hire's | setup.json | served |
| POST | `/setup/hire/window` | page | `{id}` | empty or text: a window attached to the hire's own tmux session | 204, 409 | setup.json | served |
| GET | `/setup/hire/gm/preflight` | page | `?account=` | `{ready, items}` | 200, 400 | setup.json | served |
| POST | `/setup/roles` | gm, page | the roles, whole | the setup state | 200, 400, 409 (Go: while the records' key can't be read, a change that would come back at the restart, as anything but a plain setting switched off, changed or taken off: 1.26 SK1F) | setup.json | differs |
| GET | `/setup/briefs` | page, tool | — | `{briefs}` | 200 | setup.json | served |
| GET | `/setup/briefs/<name>` | page, tool | — | the brief's markdown | 200, 404 | none: reads one of the app's briefs, which the test bundle doesn't have (404 there) | 404, owner: M4a: briefs |
| POST | `/setup/briefs/preview` | page, tool | a role and folder | the brief as a hire would get it | 200, 400 | setup.json | served |
| POST | `/setup/briefs/restore` | page | — | the briefs | 200 | none: puts back the app's own briefs, which the test bundle doesn't have | served |
| GET | `/setup/bots` | page, tool | — | `{bots}` | 200 | setup.json | served |
| POST | `/setup/bots` | gm, page | `{bots: [...]}` | `{bots}` | 200, 400, 409 (Go: while the records' key can't be read, a change that would come back at the restart, as anything but a plain setting switched off, changed or taken off: 1.26 SK1F) | setup.json | served |
| POST | `/setup/bots/override` | gm, page | `{id, pinned, floor, hidden, show, autoDetect, botFloor}` | the setup state | 200, 400, 404, 409 (Go: while the records' key can't be read, a change that would come back at the restart, as anything but a plain setting switched off, changed or taken off: 1.26 SK1F) | setup.json | differs |
| POST | `/setup/bots/mailbox` | page | `{id, folder}` | `{bots}` | 200, 400, 409 (Go: while the records' key can't be read, a change that would come back at the restart, as anything but a plain setting switched off, changed or taken off: 1.26 SK1F) | setup.json | served |
| POST | `/setup/bots/resolve` | gm, page | — | `{bots, filled, unresolved}` | 200 | setup.json | served |

## Setup: the portable office's viewer

| Method | Path | Callers | Request | Answer | Statuses | Fixture | Go |
|---|---|---|---|---|---|---|---|
| GET | `/setup/viewer` | page, tool | — | the viewer's state (the link for the page only) | 200 | none: asks the Keychain for the viewer's link | served (under the Mac app, its Keychain items through the bridge) |
| POST | `/setup/viewer` | page | `{baseURL, hideNames, stopOnReturn, stopAfterHours}` | the viewer's state | 200, 400, 409 (Go: while the records' key can't be read, a change that would come back at the restart, as anything but a plain setting switched off, changed or taken off: 1.26 SK1F) | setup.json | served |
| POST | `/setup/viewer/secret` | page | — | the viewer's state with `secret` | 200, 500 | none: makes a secret and keeps it in the Keychain | served (under the Mac app, its Keychain items through the bridge) |
| POST | `/setup/viewer/check` | page, tool | — | the viewer's state | 200 | none: asks the viewer's server | served |
| POST | `/setup/viewer/switch` | page | `?on=1` | the viewer's state | 200 | none: starts or stops sending the office to the viewer's server | served (under the Mac app, its Keychain items and when you're back, through the bridge) |
| POST | `/setup/viewer/rotate` | page | — | the viewer's state | 200 | none: makes a new link with the viewer's server | served |
| POST | `/setup/viewer/wipe` | page | — | the viewer's state | 200 | none: wipes the office from the viewer's server | served |
| GET | `/setup/viewer/qr.png` | page | — | PNG | 200, 404 | none: draws the viewer's link, from the Keychain | served (under the Mac app, its Keychain items through the bridge) |

## Setup: the General Manager (/setup/gm/, 409 while the manager is off but for version and the switch)

The 409's words name the switch and its place: "The manager is off. Turn on Let a General Manager run your team in
Smolcorp's Settings, under Hires and roles." (`desktop/manager.go`, 1.26.1 FXGMLOGINMGR); `smolcorp gm` prints them as they come.

**A GM's scope (Go only).** The owner's `POST /setup/hire` of the gm role may send `scope`, the folder it hires
the GM into (400 for another role, another folder, or one that isn't there; 409 into T3 Code, or where the hire
wouldn't go through the hire engine in tmux). The Go app keeps it in that GM's registry row (`scope`, written only
when set) and holds every request made with its token to it (`desktop/gmscope.go`): `POST /setup/gm/hire` only
into that folder or the top of one of its worktrees, a folder that is there, never `apiKey` or `engine: "t3"`,
and on the Claude account the GM was hired on (`account` that one or left out, when the app fills it in); `send`, `brief`, `fire`, `contacts`, `nickname`, `/setup/pin`, `/setup/unpin`, `watch` and
`unwatch` only for its own hires, folders and watches; any other route but a GET is refused. Each refusal is
403 with one sentence, before the route. A GM with no scope gets every answer below as before. The Mac's Swift
engine had no scope and ignored the field; since 1.25.0 a Mac runs the Go app, so its GM has it too. `smolcorp demo`
hires its GM so (`desktop/demooffice.go`).

| Method | Path | Callers | Request | Answer | Statuses | Fixture | Go |
|---|---|---|---|---|---|---|---|
| GET | `/setup/gm/version` | gm, page, tool | — | `{features, managerEnabled, version}` | 200 | gm.json, frontdesk/version.json | served |
| POST | `/setup/gm/manager` | gm, page | `?enabled=1 or 0` | `{managerEnabled}` | 200, 400, 409 (Go: off while the records' key can't be read, so nothing taken away is saved until the owner unlocks the keychain and restarts: 1.26 SK1) | gm.json | served |
| GET | `/setup/gm/team` | gm, page, tool | — | `{at, contacts, team}` (a hire in T3 Code's row: `engine`, `t3Thread`, and `t3` for the page; a desk in its sandbox's: `sandboxed: true`, 1.26 SA-X13) | 200, 409 | gm.json, frontdesk/team.json | served |
| GET | `/setup/gm/events` | gm, page, tool | `?since=&wait=&limit=` | `{events, next, oldest}` | 200, 409 | gm.json, frontdesk/events.json | served |
| GET | `/setup/gm/approvals` | gm, page, tool | — | `{approvals, at}` | 200, 409 | gm.json, frontdesk/approvals.json | differs |
| GET | `/setup/gm/outbox` | gm, page, tool | `?limit=` | `{messages}` (a tool: no texts) | 200, 409 | gm.json, frontdesk/outbox.json | served |
| GET | `/setup/gm/watches` | gm, page, tool | — | `{watches}` | 200, 409 | gm.json, frontdesk/watches.json | served |
| POST | `/setup/gm/watch` | gm, page | `{kind, target, pattern, minutes, repeat}` | the watch | 200, 400, 409 | gm.json, frontdesk/watch.json | served |
| POST | `/setup/gm/unwatch` | gm, page | `?id=` or `{id}` | `{id, removed}` | 200, 400, 404, 409 | gm.json | served |
| DELETE | `/setup/gm/unwatch` | gm, page | as POST | as POST | as POST | gm.json | served |
| GET | `/setup/gm/screens` | gm, page, tool | — | `{ask, chosen, screens}` | 200, 409 | gm.json | served (under the Mac app, through the bridge; 404 on Linux and Windows) |
| POST | `/setup/gm/screen` | gm, page | `?id=` | as GET | 200, 400, 409 | gm.json | served (under the Mac app, through the bridge; 404 on Linux and Windows) |
| POST | `/setup/gm/tile` | gm, page | — | the tiling's report | 200, 409 | none: tiles the team's windows on a screen, which moves them; with the manager off, both apps answer 409 first, and a test copy answers 409 too, whatever the screens | served (under the Mac app, through the bridge; 404 on Linux and Windows) |
| POST | `/setup/gm/hire` | gm, page | as `/setup/hire`, folder optional; `resume`: an ended conversation of the owner's had in that folder, by its id or `last` (1.26.1, DSGMRESUME R6a: from the page it is kept at once; from the GM's token the owner is asked first, `403 {error, waitsForOwner: true, ask, brief}`, and the same request goes through once on their yes, for the bytes they were asked about, the role by its id and the GM's token that asked; another spelling of the key is a 400; the GM's reads of a conversation are one per 5 s, else 429; for the GM's token or an MCP key, one from before the records, an id with no conversation, and `last` with none since the records are one 404, "There are older conversations in Setup that only your owner can look at and pick.", before any ask (1.26.2), and from the page one from before the records is a 409; the page's `/setup/state` lists the asks waiting as `gmAsks` (`id`, `since`, `expires`, and `what`, the owner's words, to the owner's own Setup alone: not to a browser's Setup beside Smolcorp's own Settings window), R6b) | `{ok, desk, session}` | 200, 400, 403, 404, 409, 429 | gm.json, frontdesk/hire.json | served |
| POST | `/setup/gm/fire` | gm, page | `{id, force, removeWorktree}` | empty, or `{ok, kept, worktree, branch}` when removal was asked and the worktree stayed, or `{ok, note}` (and `kept`…) when a hire in a window of its own was marked fired with no window closed | 200, 204, 400, 403, 404, 409 (Go also: while the records' key can't be read, the hire's session or window is ended and its key stopped for the run, but the fire isn't saved, and the answer says so; one hired in that run is fired in full, `{ok, note}` saying so: 1.26 SK1, SK1F) | gm.json, frontdesk/fire.json | served |
| POST | `/setup/gm/brief` | gm, page | `{id, text, file}` | `{ok, …}` | 200, 400, 403 (the GM and the hire on either side of the sandbox, or the GM in its sandbox while a GM started by hand is allowed: neither the brief nor its mail, 1.26 SA-X13), 404, 409 | gm.json, frontdesk/brief.json | served |
| POST | `/setup/gm/send` | gm, page, hire | `{to, text, …}` | the message | 200, 400, 403 (also between a desk in its sandbox and one without, either way: only the owner's mail crosses; and between the GM and any desk while the hired GM is in its sandbox and a GM started by hand is allowed, as its token may then be held on either side, 1.26 SA-X13), 404, 409 | gm.json, frontdesk/send.json | served |
| POST | `/setup/gm/contacts` | gm, page | `{pairs, remove}` | `{contacts}` | 200, 400, 409 (Go also: a pair removed while the records' key can't be read, so nothing taken away is saved until the owner unlocks the keychain and restarts: 1.26 SK1) | gm.json, frontdesk/contacts.json | served |
| POST | `/setup/gm/registry` | gm, page | `{id, nickname, state, notes}` | the hire | 200, 400, 404, 409 (Go also: fired or failed while the records' key can't be read, so nothing taken away is saved until the owner unlocks the keychain and restarts: 1.26 SK1) | gm.json, frontdesk/registry-edit.json | served |
| GET | `/setup/gm/registry` | page | — | nothing: listed for the page, not answered | 404 | gm.json | served |
| POST | `/setup/gm/nickname` | gm, page | `{project or folder, nickname}` | `{project, nickname}` | 200, 400, 404, 409 | gm.json | served |
| POST | `/setup/gm/by-hand` | page | `?enabled=1 or 0` | `{gmByHand}` | 200, 400, 409 (off while the records' key can't be read and on in the file, so nothing taken away is saved until the owner unlocks the keychain and restarts: 1.26 SK1) | gm.json | served (under the Mac app, in the core, and on Windows with Smolcorp's own Settings window, FXWINTOOLASK, where a browser's Setup gets 403; 404 on Linux and on Windows without WebView2) |
| POST | `/setup/gm/token/rotate` | page | — | `{rotated, message}`, never the token | 200, 409 (the records' key can't be read, so no new token is kept, and the old one still works: 1.26 SK1), 500 | gm.json, frontdesk/gm-token-rotate-as-page.json | served (under the Mac app, in the core, and on Windows with Smolcorp's own Settings window, FXWINTOOLASK; 404 on Linux and on Windows without WebView2) |
| GET | `/setup/gm/memory` | gm, page | `?name=` | `{header, notes, withheld}`: the core's header first, the kept notes that pass today's checks (1.26 MEM4) | 200, 403 (a tool, a hire, an MCP key, a night job), 404 (no kept note of that name), 409 | none: the GM's memory (1.26 MEM4), new in the Go app; desktop/memoryroutes_test.go asks it | served |
| POST | `/setup/gm/memory/propose` | gm, page | `{name, description, type, body or rule/why/how, quote or seen}` | `{id, name, state, from, said, held}`: waiting for the owner's tap | 200, 400, 403, 409 | none: the GM's memory (1.26 MEM4), new in the Go app; desktop/memoryroutes_test.go asks it | served |
| POST | `/setup/gm/memory/withdraw` | gm, page | `?id=` | `{id, withdrawn}`: a note still waiting, never a kept one | 200, 403, 404, 409 | none: the GM's memory (1.26 MEM4), new in the Go app; desktop/memoryroutes_test.go asks it | served |
| GET | `/setup/gm/memory/notes` | page | — | `{waiting, kept, waitingMost, keptMost}`: every note whole, with `from`, `said`, `at`, and for one waiting its `shown` hash and `held`; `refused` when today's checks refuse it | 200, 403 (the GM, a tool, a hire, an MCP key, a night job), 409 | none: the GM's memory, the owner's side (1.26 FXMEMKEEP), new in the Go app; desktop/memoryowner_test.go asks it | served |
| POST | `/setup/gm/memory/keep` | page | `?id=&shown=` | `{id, kept}`: a waiting note kept as it was shown | 200, 400 (today's checks refuse it), 403 (under the Mac app, a browser's Setup too), 404, 409 (changed since shown, 200 kept, the index past 8 KB, the records' key) | none: the GM's memory, the owner's side (1.26 FXMEMKEEP), new in the Go app; desktop/memoryowner_test.go asks it | served |
| POST | `/setup/gm/memory/edit` | page | `{id, shown, name, description, type, body or rule/why/how}` | `{id, name, kept}`: the owner's own words, checked again, kept under a new id | 200, 400, 403, 404, 409 (as keep's, and a name another note has) | none: the GM's memory, the owner's side (1.26 FXMEMKEEP), new in the Go app; desktop/memoryowner_test.go asks it | served |
| POST | `/setup/gm/memory/drop` | page | `?id=` | `{id, dropped}`: a waiting note, never a kept one | 200, 403, 404, 409 | none: the GM's memory, the owner's side (1.26 FXMEMKEEP), new in the Go app; desktop/memoryowner_test.go asks it | served |
| POST | `/setup/gm/memory/forget` | page | `?id=` | `{id, forgotten}`: a kept note, never a waiting one, under a new record key | 200, 403, 404, 409 | none: the GM's memory, the owner's side (1.26 FXMEMKEEP), new in the Go app; desktop/memoryowner_test.go asks it | served |
| * | `/setup/gm/*` | gm, page | a route not listed above (one under `/setup/gm/memory/` not listed is the page's alone, 403 for the GM: no GM route keeps or deletes a note; one under `/setup/gm/owner/` not listed is the page's alone too, 1.26.4 OB1) | — | 403 for a tool, 404 | gm.json | served |

## Served by the Go app only

| Method | Path | What | Mac |
|---|---|---|---|
| GET | `/launcher` | a launcher's connection (`smolcorp run`), the hook key: the deck's keys as NDJSON | none: the Mac has no launcher |
| GET | `/launcher/start` | an engine hire's start environment, once | none |
| POST | `/launcher/temp` | a `smolcorp run` session's own temp folder (1.26.2, FXRUNTEMP): `?id=` its launcher's id (32 upper-case hex) and nothing else, from this computer, the hook key; the core makes `<support>/run-temp/<id>`, 0700, never through a link and never one already there, and answers `{"folder": path}` (200), 400 (another query or id), 401 (no hook key), 404 (not local, not POST), 409 (that folder is there), 500 (`run-temp` isn't Smolcorp's own folder: a link, a file, another user's, left as it is), 503 (512 folders already); the launcher sets `CLAUDE_CODE_TMPDIR` to it and says `temp=own` at each connect; the folder goes 30 s after its launcher's connection ends for good, or once no launcher has claimed it for 10 minutes, while Smolcorp runs (one it can't remove is tried again at each sweep and logged once) | none: the Mac's launcher is this one |
| POST | `/hook/dropped` | a desk's hook says it dropped an event before sending it, and why (1.26.1, FXHOOK1261): from this computer, a desk's own hook key alone (`deskForKey`, as `/hook`), counted for that desk, never one it names; headers `x-agentdeck-drop` (`no-key`, `no-tab`, `headless-id`, `bad-header`, `bad-request` or, from 1.26.2, `send-failed`: no answer to its send), `x-agentdeck-agent` (an agent's name or `other`), `x-agentdeck-tab-kind` (`none`, `launcher`, `tmux`, `wezterm`, `kitty`, `iterm`, `ghostty`, `tty`, `headless` or `other`), each once, no body; counts in memory, each capped at 9,999, at most 64 desks; shown as `hookDropped` ("hook events dropped: N (reason, agent in tab kind)") on the desk's row of GET `/setup/gm/team` and as the self-test's `hookdrops` line; 204, 400 (a word not on its list, a header twice, a body), 401 (no desk's key), 403 (the owner's sessions' key), 404 (not local, not POST) | the Mac's too, as it runs the Go app (report.sh, the Swift engine's, sends no note) |
| POST | `/launcher/screen` | a launcher's answer to a look at its window | none |
| POST | `/raise` | a second Smolcorp asking this one to show the office; `?show=settings`, `smolcorp setup --open` on Windows (1.26, FXOWNSETTINGS): Smolcorp's own Settings window, or the open one brought forward (204), or with no WebView2 Setup in the browser and a 200 saying so in words (502 when Setup couldn't open) | none |
| POST | `/office/proof` | the office on a port of its own proves it is the office of its folder (1.26.2, FXCLISUPPORTR1): `?challenge=` 64 lower-case hex digits (32 random bytes a command made) and nothing else, from this computer, no key; answers HMAC-SHA256, under the secret it wrote at its start in `<support>/office-proof` (0600, with its port; at quit the secret goes and the port stays, as the office on 7710 writes its port alone: a folder with a record is an office's, never a test copy's), of the port, the connection's two ends and the challenge, as 64 hex digits (200), 400 (any other question, in words that say nothing of the secret), 404 (not local, not POST, or not an office on a port of its own: the office on 7710, a test copy, the Mac app's core). A command aimed at that port with no test copy's folder sends a key, or quits it, only once the answer fits the record, and sends it only over a connection that answered a challenge itself | none: the Mac app is always on 7710 |
| GET | `/office?o=` | the tray's one-time token swapped for the window key (303) | the Mac's window has its key |
| GET | `/sign.js` | what signs a paired phone's requests (SECWIFI), anyone, like `/office.js` | the Mac's too, as it runs the Go app |
| GET | `/paired` | a phone's signed check that it's still paired, and of its clock (SECWIFI): 204, 401 `{error, why, now}` | the Mac's too, as it runs the Go app |
| POST | `/setup/wifityping` | Typing over Wi-Fi (SECWIFI), the page alone: `?on=`, the setup state (409 for off while the records' key can't be read, so nothing taken away is saved until the owner unlocks the keychain and restarts: 1.26 SK1) | the Mac's too, as it runs the Go app |
| POST | `/setup/t3code/takeover` | Take over in T3 Code (EXPERIMENTAL, M5b), the page alone: `{id}`, a hire in a tmux session of its own goes on, the same session, in T3 Code; `{ok, thread, tag, note}` (`note` only when the look at a Linux desk's places no mount holds found something, L1GUARD1FIRE), 200, 404, 409, 500, 502 | the Mac's too since 1.25.0, as it runs the Go app (the Swift engine had no Take over) |
| POST | `/setup/t3code/handback` | Hand back (EXPERIMENTAL, M5b), the page alone: `{id}`, T3 Code lets go, the session is checked free, then resumed in its tmux session; `{ok, note}`, 200, 404, 409, 500, 502 | the Mac's too since 1.25.0 (the Swift engine had no Hand back) |
| GET | `/setup/tailnet/status` | Phone over HTTPS (1.26, FR2), on every system, the page alone: where Tailscale stands, `{status (checking, notInstalled, signedOut, off or on), address, port, command, offCommand, busy, notHere, onAgain}`; `command` and `offCommand` are the lines to run in a terminal, which on Linux start with `sudo` (OLD-SERVE1F: the one line as root, never the operator setting), while the tap runs them without; `notHere` is null on a Mac, Linux and Windows (since OLD-SERVE2), and says HTTPS through tailscale serve isn't on this system only where the hand-on isn't let in; `onAgain` (SN1, a Mac and Linux; OLD-SERVE2, Windows, its own sentence) is null, or the sentence asking to turn it on again once while serve still hands the app's own TCP port on, from `tailscale status --json` and `tailscale serve status --json`, read only; 200 | the Mac's too, as it runs the Go app (the Swift engine had no such status) |
| GET | `/setup/tailnet/serve?action=` | the confirmation before the tap, the page alone: `{action, command, exposes: [...]}`, the exact command and what it exposes (this app, through `serve.sock` on a Mac since SN1 and on Linux since OLD-SERVE1, through the serve port, this app's port + 1 on `127.0.0.1`, on Windows since OLD-SERVE2, on the tailnet only, never Funnel); runs nothing; 200, 400, 403 (`action=on` where the hand-on isn't let in) | the Mac's too |
| POST | `/setup/tailnet/serve` | the tap, the page alone (never the GM, a hire, a tool, MCP or a phone): `{action (on or off), command}`, runs exactly `tailscale serve --bg --https=443 unix:<support folder>/serve.sock` (SN1, a Mac, and OLD-SERVE1, Linux; `http://127.0.0.1:<this app's port + 1>` on Windows, the serve port, OLD-SERVE2) or `tailscale serve --https=443 off`, only if `command` is the line the confirmation showed; never `funnel`, never another port; `{status, ...}` 200, 400, 403 (`on` where the hand-on isn't let in), 409 (not the command, not installed or signed in, already on, or not handed on by this app), 428 (no command sent back), 502 (Tailscale refused) | the Mac's too |
| GET | `/setup/night` | 🌙 the night shift's jobs (1.26, N1), for the page, the GM and a tool: `{jobs, skipped, running, most}`, each job with its `actor` (`night:<id>`) and, approved and on a clock, its `next` time; 200 | the Mac's too, as it runs the Go app |
| POST | `/setup/night/propose` | 🌙 a job proposed (1.26, N1), the GM or the page: `{name, kind, role, brief, folder, when, limits}`, nothing else; kept as `proposed`, never due until the page approves it; a GM held to one project only there; 200, 400, 403, 409 | the Mac's too |
| POST | `/setup/night/save` | 🌙 a job made (no `id`: approved, or `status: paused`) or changed (its status kept), the page alone; 200, 400, 404, 409 | the Mac's too |
| POST | `/setup/night/approve`, `/setup/night/pause`, `/setup/night/delete` | 🌙 `?id=`, the page alone; 200, 404 | the Mac's too |
| GET | `/talk` | 💬 the talk bubble's card of one desk (1.26, P1), the office's own window on this computer only (403 from a phone, 401 without a key): `?session=`, `{state, asking, last, size}`; `asking` is null unless it asks, with `since`, `kind`, `tool`, `label`, `questions`, `pickable`, never a tool's input; 200, 404 | the Mac's too, as it runs the Go app (the Swift engine had no talk bubble) |
| GET | `/talk/asking` | 💬 every desk waiting on you, for the small bubbles (1.26, P1), the window only: `{asking: [{session, …asking}]}`, the longest waiting first; 200 | the Mac's too, as it runs the Go app |
| POST | `/talk/pick` | 💬 a choice picked in the bubble (1.26, P3), the window only: `?session=&n=&since=`, a question's option or a permission's Yes as its digit, No as Escape (a question's No is `n=no`, FXTALKFIX), Claude Code only; pressed once, only while that prompt is asked and its menu is on the desk's screen (RT126P3 B1); 204, 400, 404, 409 (`choiceGone`; not pickable: the four keys; a hire in T3 Code, headless, a test copy's) | the Mac's too, as it runs the Go app |
| POST | `/talk/listen` | 🎙 the mic in a desk's input box (1.26, FD1), the window only: `?session=&phase=start` has the Mac record from its own microphone for that desk's box, `phase=stop` ends it; 204 (a stop with nothing recording is a 204 too), 400 (no phase), 404, 409 (`dictationCouldntStart`; a hire in T3 Code, headless; Linux and Windows: "Dictation isn't available on this computer."). What it hears goes to the window's event stream alone, as `event: dictation` with `{session, phase: listening\|partial\|final, text}`, never in the state; nothing is typed in the tab until Send (`/talk/say`) | the Mac's too, as it runs the Go app (the Swift engine had no input-box dictation) |
| GET | `/grants` | the owner's asks (1.26, FS2): what a GM, an MCP key, a night job or a hire waits to be allowed, `{at, asks: [{id, by, what, amount, kind, since, waitingSeconds, expires}]}` (`kind` "resume" for the GM's ask to carry one of the owner's conversations into a hire, 1.26.1), the longest waiting first, each shown whole (an ask past 2,000 bytes, or with a control, line break, direction mark, invisible or default-ignorable character, a blank that isn't a space or is drawn as nothing, a mark drawn over a letter, more than three marks on one letter, a letter in a styled or wide form, look-alike scripts in one word, or a Cyrillic or Greek word that reads as a Latin one beside Latin text, is a no and never listed); a paired phone over Tailscale or the Mac app's own office window (403 from a phone on the Wi-Fi, the office in a browser, any window off a Mac, the paired device the Windows window holds, this computer's own Tailscale address, and off a Mac the loopback with a proxy's headers; 401 without a key); the same list is `asks` in `GET /approvals` and `GET /setup/gm/approvals` (there a resume ask's `what` is its brief for the GM, a tool and a browser's Setup beside Smolcorp's own Settings window, 1.26.1, RT126GMRES-R6A N2); `resumeAsks: true` while the GM's asks to carry a conversation into a hire are made, so the phone's page and the Mac app's office window keep looking for them (1.26.1, R6b); and `setupAsks: [{id, code, computer, askedAt, expires}]`, the setup pages asking to be opened off a Mac (1.26, OLD-TAP1), here alone, never in a list the GM or a tool reads, never a ticket, and left out under the Mac app, where no setup page asks (FXSETUPTAPR2: the phone then stops asking); while one waits, the 403 says so instead, starting "Your computer ", with this computer's name and why it opens only over Tailscale, never an id or a code (FXSETUPTAP: the phone's sheet shows it); 200 | the Mac's too, as it runs the Go app |
| POST | `/grants/answer` | the owner's yes or no to one ask (1.26, FS2): `?id=&answer=yes\|no`, a paired phone over Tailscale or the Mac app's office window alone, each with its key; a grant is for that one ask, used once, and an ask nobody answers runs out at 12 h as a no; a restart voids every ask and grant (their key is in memory alone); a no stands 10 minutes; 204, 400, 403, 404 (no such ask), 409 (answered already, or run out), 507 (no room) | the Mac's too, as it runs the Go app |
| GET | `/memory/waiting` | how many notes the General Manager proposed wait for the owner (1.26, FXMEMKEEP), for the badge on the office's ⚙︎: `{waiting}`, a number alone, never a note's words, 0 while the manager is off; the office on this computer only, in its own window (Windows' own office window too, its paired device "Smolcorp (window)", since FXTALKFIX) or in a browser with the browser key (403 from a phone; 401 without a key); 200 | the Mac's too, as it runs the Go app |
| POST | `/setup/grants/answer` | the same from the setup page, its cookie alone (403 for a tool's setup key, the GM's token and a hire's key) | the Mac's too, as it runs the Go app |
| POST, GET | `/terminal/ask` | a terminal asks for a key (1.26, SK2), from this computer, no key: POST `?kind=gm\|tool&folder=` with `X-AgentDeck-Setup: 1` answers `{ticket, code, expiresIn, where}` (`gm`: where Smolcorp has its own Settings window, under the Mac app or on Windows with WebView2 (FXWINTOOLASK), with "Allow a General Manager started by hand" on, else 403; `tool`: where Smolcorp has that window, else 403 with why, as `/setup/state`'s `terminalAsksOff` says it: on Linux, on Windows without WebView2 and under `smolcorp serve`, nothing may answer; at most 3 asks wait, then 429); GET `?ticket=` waits up to 20 s and answers `{state: waiting\|allowed\|denied}`, with `key` once when allowed (the GM's new token, or a tool's key until Smolcorp quits); 404 for a ticket run out (3 min) or taken. The page's `/setup/state` lists the asks waiting as `terminalAsks` (`id`, `kind`, `folder`, `code`, `askedAt`, and on Windows `program`, the asking program's full path as Windows' TCP table and process say it, "" when they can't, and `startedFrom`, the programs that started it, by name), never a ticket or a key. "Remember this General Manager" (1.26.6, RMB-CORE): a `gm` ask may also say `argv` (each word, in order, repeated), `resume` and `configDir`, each once, capped (64 words, 4 KiB a word, 16 KiB in all, an id of 64 at most; more counts as none), shown and checked against what the system read of the asker, never trusted; a `gm` ask the remembered General Manager's grant fits (every field of the system's read byte for byte, "by hand" on, the records' key readable, no General Manager hired, before its expiry, none started by hand still running, at most 3 a run) is answered at once through the Allow's own path, with `remembered: true` beside the ticket and code; the page's `gm` asks add `rememberable`, `command`, `claimsDiffer`, `rememberedRunning` and `rememberedBeforeUpdate` (RMB-UI: and, where it can be remembered, `argv`, each word as the system read it, and `conversation`, its `--resume` id, so the window shows whole what Remember keeps, with `programScripts`, each part of the program's path outside ASCII and its scripts ("Рома: Cyrillic"), none for a path in ASCII, on a line of its own (display only: no folder is refused for it); where it can't, `rememberSaid`, the core's words when they say why: claims that differ, a command or folder the window can't show whole (`rememberNotWhole`), or on a Mac the local databases open to a hire, the opt-in on or a desk started with it on still running (`rememberDatabaseOpen`, or the four beside it, which say what Setup offers that desk: its restart, or to fire it and hire it again, with Setup's sandbox switch off, to turn it on first, and with the opt-in on and no such desk, to turn the opt-in off)) (the grant fits but for the smolcorp program's build, changed since it was remembered by an update or by a file put in its place: still a click, and `rememberedChangedSaid` says so, never that it was an update). Windows and the Mac read the asker in 1.26.6 (RMB-WIN: its command line, split as Go splits the smolcorp program's own and parsed by the login's own rule, its program by path and SHA-256, and the programs above it; its folder and Claude folder are its own word. RMB-MAC-ASK: the one process holding the asking connection, by its audit token, its words and CLAUDE_CONFIG_DIR as the kernel started it, its folder, and Smolcorp's own smolcorp program signed by its team with the hardened runtime, in no sandbox: an ad hoc or locally signed Smolcorp is never answered so, and an update the same team signs keeps the grant), and keep the grant in Credential Manager, or in the Mac app's own Keychain item over the bridge (sealed under the records' key, counting only at config.json's sealed generation, which each forget moves on); on a Mac none is answered so while the local database opt-in is on or a desk started with it on still runs (even one left running across a restart: each desk's row says whether its start opened the databases, and for one from before 1.26.6, when the opt-in last went off is in config.json's sealed part; Setup's `/setup/sandbox` tags each such desk `apply` and offers its restart), and on Linux none is | the Mac's too, as it runs the Go app |
| POST | `/setup/terminal/answer` | the owner's answer to a terminal's ask, the page alone, and Smolcorp's own Settings window alone, under the Mac app or on Windows with WebView2 (403 for Setup in a browser and the phone, and for everyone where there's no such window): `?id=&code=&answer=allow\|deny`, the code the page showed; 200, 400, 403, 404 (no such ask waits with that code), 409 (the key couldn't be made, or the records' key can't be read: nothing changes). A `gm` ask's Allow also turns the manager on, saved, if it was off, and leaves hiring as it is (1.26.1 FXGMLOGINMGR). `&remember=7\|30\|90` (or no value, 30 days; 1.26.6, RMB-CORE), with `allow` alone, keeps a grant for that General Manager in the system's own store, never a file, and answers `remembered: true`: 400 for any other value, a doubled one, with `deny` or on a `tool` ask; 409 (nothing changes) for an ask it can't be for (the system couldn't read the asker, its claims differ from the read, a desk among its parents, not exactly one `--resume <id>` and none of `--continue`, `--fork-session`, `--session-id`, a command or folder the window can't show whole (`rememberNotWhole`), or on a Mac the local database opt-in on or a desk started with it on still running (`rememberDatabaseOpen`), checked again as the Allow is kept), with no store here (Linux, a Mac without its app), a store that failed, took more than 3 s or refused the grant (Credential Manager keeps at most 2,560 bytes, so a long command or folder doesn't fit), a store that couldn't be read at the start, or one whose grant this run no longer trusts (`rememberUnreadable`: a span other than 7, 30 or 90 days, a grant a pending forget names, or a clock set back before the grant was made, which counts for nothing until a Forget or a restart), the records' key held, a General Manager hired or being hired at that moment, or the grant forgotten while it was being kept (a Forget, a General Manager hired or fired, or "by hand" switched off: it is taken out of the store again) | the Mac's too, as it runs the Go app |
| POST | `/setup/gm/remembered/forget` | Forget the General Manager Smolcorp remembers (1.26.6, RMB-CORE): the page alone, and only Smolcorp's own Settings window (403 for Setup in a browser, everywhere, and for the GM's token though `/setup/gm/*` lets it in), with the manager off too; `{forgotten, pending, unrecorded, signedOut, said}`: whether there was one, whether the store has yet to take the forget (none counts meanwhile; on a Mac with the keychain locked, the app is asked again at each unlock), whether Smolcorp also couldn't note that forget for its next start (so a restart first would bring the grant back: press Forget again), and whether a General Manager let in through it was signed out (a new token: its old one gets 401; one let in by a click goes on). "By hand" switched off, and any General Manager hired, adopted or fired, forget it too. `/setup/state`'s `manager.remembered` (the page's, where Smolcorp has its own window, when there's something to say; never to Setup in a browser beside it): `{remembered, command, folder, until, lastLetIn, pendingForget, pendingUnrecorded, unreadable}`, with `startedFrom` (the programs that started this run's last login let in without a click, by name, while its grant counts) and `said` (the core's words for a forget the store hasn't taken or a grant it can't read) when there are some. Setup in a browser beside it gets no `manager.remembered`, and none of a gm ask's `command`, `rememberable`, `argv`, `programScripts`, `conversation`, `rememberSaid`, `claimsDiffer`, `rememberedRunning`, `rememberedBeforeUpdate` or `rememberedChangedSaid`; 200, 403 | the Mac's too, as it runs the Go app |
| POST | `/remembered/forget` | the same Forget from the office (1.26.6, RMB-CORE): the office's own window and every paired phone (accessOffice), never the screen saver (403); no body, no query; answers as `/setup/gm/remembered/forget`; 200, 403 | the Mac's too, as it runs the Go app |
| POST, GET | `/setup/tap` | Setup opened by a tap on the phone (1.26, OLD-TAP1; the owner's Q-F14), off a Mac, from this computer's 127.0.0.1, no key, with `X-AgentDeck-Setup: 1` (403 without it, and at `localhost`; 404 from the network): POST answers `{ticket, code, expiresIn, where, phones}` (phones: the paired phones' names, for "open Smolcorp on iPhone"; FXSETUPTAP) once a phone is paired (409 before any is: the menu's link opens Setup until then; 403 under the Mac app, whose Settings window opens it, and on Windows with WebView2, whose own Settings window does (FXOWNSETTINGS); 429 with 3 asks waiting, or within 2 s of the last); GET `?ticket=` waits up to 20 s and answers `{state: waiting\|allowed\|denied}`, with a new session's `Set-Cookie` once when allowed; 404 for a ticket run out (3 min) or taken. Once a phone is paired, `POST /setup/session` with a link's token is 403 off a Mac (a link used before is still 409, used first), and the menu opens `/setup#tap` with no link | none: off a Mac only |
| POST | `/grants/setup` | the owner's tap that opens Setup on this computer (1.26, OLD-TAP1): `?id=&code=&answer=allow\|deny`, the code the phone showed, as `/grants/answer`'s class (accessOwnerTap: a paired phone over Tailscale; 403 from the Wi-Fi, a window or a browser's office here, the Windows window's paired device, this computer's own Tailscale address; 401 without a key); the yes opens that one page's session, once; 200, 400, 404 (no such ask waits with that code: run out, answered, or another's code) | none: off a Mac only |
| POST | `/setup/used-first/seen` | "I've seen it" for a Setup link used first (1.26, SK2): Smolcorp's own Settings window alone, under the Mac app; 403 for a browser's Setup and off a Mac, where the tray's "I've seen it" clears it; 200 with the state | the Mac's too, as it runs the Go app |
| POST | `/setup/records/reset` | Smolcorp's records start over once the key that seals them failed its check (1.26, SK1: overwritten, a second one planted, an update interrupted, or unreadable without a prompt), the setup page's cookie alone: the Mac app makes a new key, every phone, paired Mac, hire's send key and the GM's token start over, and the rest is sealed under the new key as the core holds it (a `registry.json` that couldn't be read set aside as `registry.broken.json` first, never written over): the team, its desks and worktrees (RT126SK1 B5), and, after a check that passed, its contacts, the settings, the guard and the GM's memory (`gm-memory/manifest.json`, MEM1; after a failed check it holds no note). After a failed check that is what the check left (RT126SK1R2 N2): no contacts, the security settings at their safe defaults, the guard as the built-in one plus what its file adds, and the GM and any hire held to a project let go; the page's state; 200, 403 (anyone else), 409 (no Mac app, or the Keychain made no key); `records` in the page's `/setup/state` says why nothing counts, or that a new key couldn't be made after something was taken away, only while that is so, with `recordsReset`, what the Reset's confirm asks; `recordsDropped` names a record that didn't fit at this start though the check passed (rotated away as the start ended), and any file in the GM's memory that counted for nothing (a note's file changed or added: its hash isn't in the sealed manifest) | the Mac's too, as it runs the Go app |
| POST | `/act?action=takeover`, `/act?action=handback` | the same from a desk's card, the office's own window only (403 from a phone, 404 for a desk with no hire); `GET /t3code` and `GET /setup/t3code` say `takeOver` where it's offered, a T3 desk's `t3.handBack` and a team row's `handBack` only for a hire taken over | the Mac's too since 1.25.0 |
| GET, POST | `/setup/peers` | Floors from other Macs (1.26, M1), the page alone: the setting (`?enabled=1 or 0`, off by default), and `{on, code, expiresIn, peers, joined, storeReadable}`, never a key; 200, 400, 409 (off while the records' key can't be read, so nothing taken away is saved until the owner unlocks the keychain and restarts: 1.26 SK1) | the Mac's too, as it runs the Go app |
| POST | `/setup/peers/code`, `/setup/peers/revoke?peer=`, `/setup/peers/join` | the page alone: a 6-digit code for another Mac (409 while off, or while the records' key failed its check: 1.26 SK1); remove a Mac paired here, its next request refused (404 for none; 409 while the records' key can't be read, so nothing taken away is saved until the owner unlocks the keychain and restarts: 1.26 SK1); join another with `{address, code, name}`, a Tailscale address or ts.net name only (400 otherwise), the key kept in the secret store (503 without one, nothing sent) | the Mac's too: the key kept in the Mac app's own Keychain item `peer-keys`, read only as the app added it and never "none" while it's there but can't be read (503, nothing sent: 1.26 FL0) |
| POST | `/peer/pair` | another Mac's code, `{code, name}` → `{key, name}`: with the setting on, over Tailscale only (403 otherwise, the Wi-Fi too), the phone code's limits (403; 429 for a second try within a second) | the Mac's too |
| GET | `/peer/hello` | the `peer` class (`X-Smolcorp-Peer` key, over Tailscale, setting on): `{name}`; a peer key opens no other route (403), and no other key opens this one | the Mac's too |
| GET | `/peer/events` | another Mac's feed of this one's desks (1.26, FL1), the `peer` class as `/peer/hello`: server-sent events, each `{version, now, keys}`, `version` 1 (read-only), each desk `{pin, session}` with of its session only `id, name, project, state, effort, pending, agent, agentName, activity, tool, model, subagents, compacting, turnStartedAt, errorKind, startedAt, role, cloud`, taken from what a phone is told (no buttons, typed text, settings, hiring, music, layout or upper floors); a ping at each check of the key, every 10 s; cut at once when the Mac is removed, floors turned off or the records reset, and at the next check when its key no longer opens it (401 if that happened before it opened) | the Mac's too |
| GET | `/push` | 🔔 a phone's notifications (1.26, PUSH1), a paired phone over Tailscale only, as `/approvals` (403 from the Wi-Fi and the office's window; through `tailscale serve` only with the phone's typing on, as every phone route there): `{key, on}`, the app's public VAPID key to subscribe with (made the first time it's asked, and kept: under the Mac app its own Keychain item `push-key`, through the bridge; elsewhere the secret store, else `push-key-kept`) and whether this phone has a subscription kept; never the private key; 200, 503 (nowhere to read or keep the key: a Mac without the app, or a store that won't answer) | the Mac's too, as it runs the Go app (the Swift engine had no notifications) |
| POST | `/push` | 🔔 this phone's subscription, as the browser's `PushSubscription.toJSON()` gives it (`{endpoint, keys: {p256dh, auth}}`), the same class: kept on the phone that posted it, in place of any it had, in the sealed `phones.json`, the one it replaces under a new record key; an address another paired phone holds is refused (409), that phone's left as it was; an `https` address on Apple's, Google's, Mozilla's or Microsoft's push service only (the owner's yes, F4), a P-256 key on the curve and a 16-byte auth secret; dropped when the phone is unpaired, or when the list's seal doesn't fit; 204, 400, 409 (another phone's address, or the records can't take it now) | the Mac's too |
| POST | `/push/off` | 🔔 this phone's subscription forgotten, the same class, under a new record key (a copy from before doesn't fit); another phone's is never touched; 204 | the Mac's too |
| GET | `/sw.js` | 🔔 the phone page's notifications worker (1.26, PUSH2), anyone, like `/office.js`: served before any key is looked at, the same file for everyone, `text/javascript`; it holds no key (a phone's stays after `#` in its page's address), answers no request and asks nothing, and only shows what a push brings (`pushNote`'s event, desk and floor); the page registers it only where its 🔔 key shows: a secure context, on an iPhone or iPad from the Home Screen | the Mac's too, as it runs the Go app |
| GET | `/manifest.webmanifest` | 🔔 the phone page's manifest (1.26, PUSH2), the same: `application/manifest+json`, its name, look and scope, and no start address, so a Home Screen app opens where it was added, its `#k=` with it (Q-F5 (a)); the page links it on an iPhone or iPad alone | the Mac's too |
| POST | `/setup/gm/project` | a new project folder (1.26, FXMAKEPROJECT), the GM and the page (403 for a hire, a tool, an MCP key, a night job, a GM held to one project, and with hiring off): `{name, clone?}`, made by the core in the GM's projects folder (the folder it was hired into, when that isn't a repository) with no link followed and nothing replaced, `clone` an `https://` address cloned with no hooks or templates; `{ok, folder, cloned}`, 200, 400, 403, 409 (a name already there, or no projects folder), 502 (the clone failed: the folder is taken away) | the Mac's too, as it runs the Go app |
| GET | `/setup/conversations` | the conversations Start here's General Manager may keep (1.26.1, DSGMRESUME R2), the page alone, and where Smolcorp has its own Settings window that window alone (403 for a browser beside it, the GM's token, a hire's key and a tool's key): `?account=&folder=`, on a Mac, the account's conversations had in the folder for your hires, or with `folder` in that folder, checked as setup's hire sheet checks a hire's folder (400 as it refuses one; an agent of its own left out), newest first, at most 10, as Claude Code's /resume shows them: `[{id, title, titleIs (title, prompt or none), modified, size, mark (gm, desk or "")}]`; left out by the core's records (any hire's, any desk's, the GM started by hand's, any still open, and in any folder any last written before the records began: the first start of 1.26.1 that found conversations in the folder for your hires, else the first look's start, the registry's `heardSessionsSince`), dated ahead of now, or refused by the hire's own check; a Smolcorp start message marks one, never hides it; every 200 says in `Smolcorp-Older` how many last written before the records began are in the Older group below or left out of it by its caps or its check (never one the records name, nor one a Smolcorp start message opens), and in `Smolcorp-Records-Since` when the records began (ms, 1 on a Mac that never had a desk; a mark ahead of now is clamped to now, and the one it replaced, `heardSessionsAheadUntil`, stays a bound: anything last written before it is from before the records too, and this header says the later of the two; one there but not a positive number up to the year 9999 is read as the end of the year 9999, so everything is older until it is put right), and, only while that is ahead of now, in `Smolcorp-Records-Ahead` why (`clock`: the old mark is still ahead; `unreadable`), 1.26.2; with `older=1` those follow the list, at most 10, each with `older: true`, `prompt` (its first prompt, when the title is a title) and `folder`, none a Smolcorp start message opens; 200, 400 and 404 (the account), 409 (not a Mac, no folder for your hires, a Claude Code not checked for keeping one, a folder path too long) | the Mac's too, as it runs the Go app |
| GET, POST | `/setup/gm/bring-back` | "Bring back my General Manager" (1.26.1, DSGMRESUME §3.2), the setup page alone (403 for the GM's token, a tool's key, a hire's key, an MCP key and a night job, though `/setup/gm/*` lets the GM in; 409 while the manager is off, as the rest of `/setup/gm/`): GET answers `{offer, refused, running, said}`, `offer` `{id, name}` for the newest open General Manager row whose desk is gone (null otherwise), `refused` why it can't be brought back now, `said` what the last try said; POST `?id=` that row brings it back in its sandbox, held from fires, its desk checked gone, what its last run left ended, its own Claude folder kept with its core parts made again, its last session forked (`--resume <id> --fork-session`), new keys and a new General Manager token; `{ok, name}` once its Claude Code is started, its first SessionStart checked after (a refusal stops it, takes the token away and leaves the row open); 200, 400 (no id), 404 (not the newest open General Manager row), 409 (each with what to do instead: not on a Mac, the sandbox off, the records' key held, a General Manager started by hand running, another one running, still running, T3 Code, the API key, not on a tmux of Smolcorp's own, being fired or brought back, its conversation not found, its Claude folder not made good, its sign-in, the Claude Code version), 500 | the Mac's too, as it runs the Go app |
| GET, POST | `/setup/gm/adopt` | "Make this my hired General Manager, keeping its conversation" (1.26.1, DSGMRESUME §4), the setup page alone (403 for the GM's token, a tool's key, a hire's key, an MCP key and a night job, though `/setup/gm/*` lets the GM in; 409 while the manager is off, as the rest of `/setup/gm/`): GET (under the Mac app its window's alone) answers `{session, account, live, said, before}`, the conversation of the General Manager started by hand the core remembers ("" for none, and none with Allow a General Manager started by hand off), its account's name where the core heard its transcript ("" otherwise), whether it still runs, what the row says once an adopted General Manager's start failed ("" otherwise), and why a conversation from before this update can't be kept ("" otherwise), said in place of the button; POST `?resume=<id>[&account=<name>]` (one `resume`, in that spelling alone) hires the General Manager as Start here does, in the folder for your hires, keeping that conversation with every check of a kept one but that it is the one started by hand's, then switches Allow a General Manager started by hand off (a General Manager's login is refused until then); `{hired, byHandOff, said}` once its Claude Code is started; if its start check then refuses it or it never starts, the setting is switched back on and the conversation offered again where nothing else refuses it; 200, 400 (no or a doubled `resume`, not an id), 409 (each with what to do instead: none started by hand, a General Manager hired or being hired, the records' key held, still running in Terminal, not its conversation, another account, another folder or not found in the folder for your hires, from before this update, and every refusal of Start here's hire keeping a conversation), 404, 500 | the Mac's too, as it runs the Go app |
| GET | `/setup/gm/owner` | the owner's board (1.26.4, OB1), the GM and the page (403 for a hire, a tool, an MCP key and a night job; 409 while the manager is off, as the rest of `/setup/gm/`): `{cards, count, proposals, cardsMost, proposalsMost}`, each card `{id, kind, project, title, detail, page, since, by, source}`, oldest first; the GM's read holds the board's own cards alone, the page's the 50 oldest of these and the list file's together, with `count` the true total (the file's cards `source: "file"`, `by` its keeper, ids `file:<its id>`: 1.26.4 OB3 R1), each proposal `{id, kind, project, title, detail, page, since, by, hire}`; 200 | the Mac's too, as it runs the Go app |
| POST | `/setup/gm/owner/add` | a card put up, the GM alone (403 for the page, a hire, a tool, an MCP key, a night job and a GM held to one project): `{kind, project, title, detail?, page?}`, checked as OB-CONTRACT §1 says (an `https://` host never names this computer or the local network: no loopback, private, link-local or 100.64.0.0/10 address, no single-label name, none under .localhost, .local, .lan, .home.arpa or .internal; a name is looked at as text, never resolved: 1.26.4 OB3), or `{proposal}`, a hire's proposal put up as it is; answers the card, its `id` and `since` the app's; 200, 400, 404 (no such proposal), 409 (50 cards) | the Mac's too |
| POST | `/setup/gm/owner/done` | a card taken down, the GM or the page (403 for a hire, a tool, an MCP key and a night job): `{id}`; from the page, the GM's inbox hears `owner-done` (`owner: {id, title, by: "owner"}`), never of the GM's own; a list file's card (`file:<id>`, 1.26.4 OB3) is the page's alone (403 for the GM): one line `{"id", "done_at", "by": "owner"}` is appended to `<name>.done.jsonl` beside the file for its keeper (0600 if new, never through a link, into a pipe or into a file with a second name), the card is hidden while that file holds a line with its id and a `done_at` at or after its `since` (a restart keeps it hidden, a new `since` shows it again), and the GM's inbox hears nothing; answers the card; 200, 400, 403, 404, 500 (the line couldn't be written: the card stays) | the Mac's too |
| POST | `/setup/gm/owner/decline` | a hire's proposal turned down, the GM alone: `{id, reason?}` (200 characters at most), the reason mailed to the hire as the GM's, the hire found by its id alone; `{id, declined, mail}`, or `note` when the hire couldn't be mailed (gone, or across the sandbox, in AQ10's words); 200, 400, 404 | the Mac's too |
| POST | `/setup/gm/owner/propose` | a hire's proposal, a hire's send key alone (403 for the GM, the page and a tool): `{kind, project, title, detail?, page?}`, the hire's name and id from its key, never its body; the GM's inbox hears `owner-proposal`, the proposal whole in `owner`; `{id, waiting, said}`; 200, 400, 403 across the sandbox (AQ10's own words, as for the hire's mail to the GM: a desk in its sandbox and a GM without one, or the other way round, or a GM started by hand; nothing kept, nothing told; 1.26.4 OB1 R2), 409 (50 waiting, or 10 of its own) | the Mac's too |
| POST | `/setup/gm/owner/open` | a card's page opened, the page alone (under the Mac app its own Settings window alone): `{id}`; an `https://` address checked again as at add, then the browser, on any system; a file with the Mac's default viewer, under the Mac app alone, looked at again (there now, a plain file once its links are resolved, in the home folder, an allowed extension), then opened without waiting on a pipe and held only if it is the very file checked (`os.SameFile`: a link the open follows inside that folder can only lead back to it), and copied read-only (0400, 64 MB at most) to `<support>/owner-board-open/<id><ext>`, which is what opens (1.26.4 OB1 R2; a file card's copy is named `of-` and 16 hex digits of its id's SHA-256, never its id, 1.26.4 OB3); `{opened}`; 200, 400, 404, 409 (no page, an address or file that no longer checks, a file off the Mac app, over 64 MB), 500, 502 | the Mac's too; a file under the Mac app only (409 on Linux and Windows) |
| POST | `/owner/done?id=` | the owner's board's Done from the office (1.26.4, OB1 R1): the office's own window and every paired phone (the devices whose snapshot has `ownerBoard`), never the screen saver (403, by the name it paired under or the program it asks with); the id in the query, no body; as the page's `/setup/gm/owner/done`, the GM's inbox hears `owner-done` and the snapshot is sent again (a list file's card goes to its keeper's `.done.jsonl` instead, with no event: 1.26.4 OB3); answers the card; 200, 403, 404, 500 | the Mac's too, as it runs the Go app |
| POST | `/owner/open?id=` | the owner's board's Open from the office (1.26.4, OB1 R1): the office's own window alone (403 for a phone), every Open of the Mac's window, which has no link opener of its own; as `/setup/gm/owner/open`, every check again (an `https://` address in the browser, a file under the Mac app alone and from its own window alone: 403 for the office in a browser, 1.26.4 OB1 R2); `{opened}`; 200, 403, 404, 409, 500, 502 | the Mac's too; a file under the Mac app only |
| GET, POST | `/setup/owner-list` | Setup › General's "Also show the list in this file" (1.26.4, OB3), the page alone (403 for the GM, a hire, a tool, an MCP key and a night job; a change under the Mac app its own Settings window alone): GET answers `{file, by, cards, problem}`; POST `?file=` keeps an absolute path in the home folder that is a plain `.json` file once its links are resolved (400 for a relative path, one outside the home folder, a link leading out of it, a folder, a pipe, another extension, no file), or `?file=` empty for none (off unless set), 204; 409 while the records' key can't be read (1.26 SK1). The file is looked at every 5 s at most and read again when it or its `.done.jsonl` changes (which file, size or time), 256 KB at most (the done file's last 256 KB), never written: `{by, items: [{id, kind, project, title, detail, page?, since}]}`, other fields ignored; an item that fails OB-CONTRACT §1 (or its id isn't 1 to 64 of `a-z 0-9 - _ .`, or its `since` isn't RFC 3339) is left out with a log line; its cards join the board's (`source: "file"`; the snapshot carries the 50 oldest of both, `count` all of them; never in the GM's read) and the snapshot is sent again when they change; a missing or unreadable file shows none, logged once until it changes | the Mac's too, as it runs the Go app |


## What a desk in its sandbox reaches over TCP

A desk in its sandbox (1.26, design A) can't read Smolcorp's support folder, so it holds none of the setup key, a
tool's key, the window key, a phone's key, an MCP key, `selftest-key`, the owner's hook key (`hook-key`) or a Setup
link's token. It can still connect to this app's port on this computer: its hooks and the GM's tools use it. What it
holds is its own hook key, and a hire's send key or the GM's token, each given through its start ticket. With them, or
with nothing, it reaches the routes below; any other answers it 401, 403 or 404. `desktop/sandboxswitch_test.go`
checks every route the route table gives the GM or a hire is here (1.26, SA-X13). What the GM's routes change, the
core does, outside the desk's sandbox: the GM's powers, as before, behind the gates (`gates.go`).

| With | Method | Path | What it can do there |
|---|---|---|---|
| nothing | POST, GET | `/terminal/ask` | ask for a tool's key or the GM's token, under the Mac app or on Windows with WebView2: given only on the owner's Allow in Smolcorp's own Settings window, after the code is checked (on Windows, where a desk has no sandbox, the window names the asking program as Windows says it, FXWINTOOLASK). Up to 3 asks wait, so while a desk keeps 3 waiting the owner's own ask gets 429 (RT126SK2, not changed by the sandbox) |
| nothing | POST, GET | `/setup/tap` | off a Mac only: ask the paired phone for the tap that opens Setup, given only on the owner's tap; the same 3 asks (429) |
| nothing | POST | `/setup/session` | a Setup link's token, which it never sees: 401 |
| nothing | POST | `/pair` | a pairing code or a QR code's key, shown only in Setup: 403 |
| nothing | GET | `/office` | the pairing page; `?o=` the tray's one-time token, which it never sees |
| nothing | GET | `/` | the pairing page, or with `?deck` the deck's page, which holds nothing of yours |
| nothing | GET | `/icon.png` | a file of the app, with nothing of yours |
| nothing | GET | `/favicon-16.png` | the same |
| nothing | GET | `/favicon-32.png` | the same |
| nothing | GET | `/office.js` | the same |
| nothing | GET | `/sign.js` | the same |
| nothing | GET | `/sw.js` | the same |
| nothing | GET | `/manifest.webmanifest` | the same |
| nothing | GET | `/guide.js` | the same |
| nothing | GET | `/licenses` | the same |
| nothing | GET | `/sounds/*` | the same |
| nothing | GET, POST | `/peer/*` | another Mac's key, over Tailscale only, or its code: 403 or 404 |
| its own hook key | POST | `/hook` | its own desk's events only (403 for another desk's) |
| its own hook key | POST | `/hook/dropped` | a count of its own desk's dropped events, by a reason from a fixed list: no text, nothing for another desk |
| the GM's token | GET | `/setup/gm/team` | as its row above |
| the GM's token | GET | `/setup/gm/events` | as its row above |
| the GM's token | GET | `/setup/gm/version` | as its row above |
| the GM's token | GET | `/setup/gm/outbox` | as its row above |
| the GM's token | GET | `/setup/gm/watches` | as its row above |
| the GM's token | GET | `/setup/gm/approvals` | as its row above |
| the GM's token | GET | `/setup/gm/screens` | as its row above |
| the GM's token | POST | `/setup/gm/hire` | as its row above |
| the GM's token | POST | `/setup/gm/fire` | as its row above |
| the GM's token | POST | `/setup/gm/brief` | a part added to a hire's brief, and a mail saying so; across the sandbox, 403 (SA-X13) |
| the GM's token | POST | `/setup/gm/tile` | as its row above |
| the GM's token | POST | `/setup/gm/screen` | as its row above |
| the GM's token, a hire's send key | POST | `/setup/gm/send` | mail to a desk on its side of the sandbox (or, from a hire, one its contacts allow); across, 403 (SA-X13) |
| the GM's token | POST | `/setup/gm/contacts` | as its row above |
| the GM's token | POST | `/setup/gm/registry` | as its row above |
| the GM's token | POST | `/setup/gm/nickname` | as its row above |
| the GM's token | POST | `/setup/gm/watch` | as its row above |
| the GM's token | POST, DELETE | `/setup/gm/unwatch` | as its row above |
| the GM's token | POST | `/setup/gm/manager` | as its row above |
| the GM's token | GET | `/setup/gm/memory` | as its row above |
| the GM's token | POST | `/setup/gm/memory/propose` | as its row above |
| the GM's token | POST | `/setup/gm/memory/withdraw` | as its row above |
| the GM's token | GET | `/setup/gm/owner` | the owner's board: its cards and the proposals waiting |
| the GM's token | POST | `/setup/gm/owner/add` | a card put up, or a hire's proposal put up as it is |
| the GM's token | POST | `/setup/gm/owner/done` | a card taken down |
| the GM's token | POST | `/setup/gm/owner/decline` | a hire's proposal turned down, its reason mailed to the hire |
| a hire's send key | POST | `/setup/gm/owner/propose` | a card proposed to the GM, under the name its key was made for |
| the GM's token | * | `/setup/gm/*` | the rest of the GM's routes (404, or 409 while the manager is off) |
| the GM's token | POST | `/setup/hire` | as its row above |
| the GM's token | POST | `/setup/hire/gm` | as its row above |
| the GM's token | POST | `/setup/hiring` | how hires start, and hiring turned off; never the folder for hires, and never hiring turned on (403, RT126SWEEP3 P4 B1, F2) |
| the GM's token | POST | `/setup/roles` | as its row above |
| the GM's token | POST | `/setup/hooks` | as its row above |
| the GM's token | POST | `/setup/unpair` | as its row above |
| the GM's token | POST | `/setup/notify` | as its row above |
| the GM's token | POST | `/setup/webhook` | as its row above |
| the GM's token | POST | `/setup/webhook/test` | as its row above |
| the GM's token | POST | `/setup/bots` | as its row above |
| the GM's token | POST | `/setup/bots/override` | as its row above |
| the GM's token | POST | `/setup/bots/resolve` | as its row above |
| the GM's token | POST | `/setup/maxconfirm` | as its row above |
| the GM's token | POST | `/setup/phonemic` | as its row above |
| the GM's token | POST | `/setup/dictation` | as its row above |
| the GM's token | POST | `/setup/login` | as its row above |
| the GM's token | POST | `/setup/layout` | as its row above |
| the GM's token | POST | `/setup/profiles` | as its row above |
| the GM's token | GET | `/setup/claude-accounts` | as its row above |
| the GM's token | GET | `/setup/guard` | as its row above |
| the GM's token | POST | `/setup/pin` | as its row above |
| the GM's token | POST | `/setup/unpin` | as its row above |
| the GM's token | POST | `/setup/floors` | as its row above |
| the GM's token | GET | `/setup/gm/git` | as its row above |
| the GM's token | GET | `/setup/hire/queue` | as its row above |
| the GM's token | POST | `/setup/hire/plan/propose` | as its row above |
| the GM's token | GET | `/setup/night` | as its row above |
| the GM's token | POST | `/setup/night/propose` | as its row above |
| the GM's token | POST | `/setup/gm/project` | a new project folder in the GM's projects folder, made by the core: a name, or a clone of an https address |
| the GM's token, a hire's send key | POST | `/setup/preview` | a desk's preview address: a hire its own desk's, the GM a hire's |

## Fields of `/setup/state` (shape `setup-state`, the page's)

Two levels down; `layout`, `theme` and the roles' lists are compared whole by the shape. "one of …" is a closed set;
"x or null" may be null; "array" and "map" are compared no further (see "Not compared"). Fields only the Go app
has are the known gaps' "extra" rows.

| Field | Type | Go |
|---|---|---|
| `.activeProfile` | string | same |
| `.agents` | array | same |
| `.checklist` | object | same |
| `.checklist.accessibility` | bool | same |
| `.checklist.hooks` | bool | same |
| `.checklist.openAtLogin` | bool | same |
| `.checklist.scroll` | bool | same |
| `.choices` | object | same |
| `.choices.asked` | bool | same |
| `.choices.background` | bool | same |
| `.choices.hasTmux` | bool | same |
| `.choices.t3Code` | bool | same |
| `.choices.t3Installed` | bool | same |
| `.claudeAccounts` | object | same |
| `.claudeAccounts.found` | array | same |
| `.claudeAccounts.most` | number | same |
| `.claudeAccounts.profiles` | array | same |
| `.cloudBots` | object | same |
| `.cloudBots.autoDetect` | bool | same |
| `.cloudBots.botFloor` | number | same |
| `.cloudBots.bots` | array | same |
| `.cloudBots.detects` | bool | same |
| `.cloudBots.hidden` | [] | same |
| `.cloudBots.noRoom` | [] | same |
| `.dictation` | object | same |
| `.dictation.allowed` | bool | same |
| `.dictation.available` | bool | same |
| `.dictation.claude` | bool | same |
| `.dictation.cleanup` | bool | same |
| `.dictation.cleanupProblem` | string or null | same |
| `.dictation.enabled` | bool | same |
| `.dictation.glossary` | array | same |
| `.dictation.language` | string | same |
| `.dictation.problem` | string or null | same |
| `.dock` | object | same |
| `.dock.enabled` | bool | same |
| `.floorPins` | array | same |
| `.floorPins[].desk` | number | same |
| `.floorPins[].floor` | number | same |
| `.floorPins[].folder` | string | same |
| `.floorPins[].name` | string | same |
| `.floorRules` | array | same |
| `.floorRules[].exact` | bool | same |
| `.floorRules[].floor` | number | same |
| `.floorRules[].folder` | string | same |
| `.floors` | array | same |
| `.floors[].name` | string | same |
| `.floors[].preset` | string | same |
| `.gmHired` | bool | same |
| `.guide` | object | same |
| `.guide.done` | bool | same |
| `.hiring` | object | same |
| `.hiring.agent` | one of 'claude', 'codex', 'gemini', 'opencode', 'grok' | same |
| `.hiring.apiKey` | object | same |
| `.hiring.canChoose` | bool | same |
| `.hiring.canHire` | bool | same |
| `.hiring.enabled` | bool | same |
| `.hiring.folder` | string | same |
| `.hiring.hasTmux` | bool | same |
| `.hiring.terminal` | string | same |
| `.hiring.terminals` | array | same |
| `.hiring.tmux` | bool | same |
| `.keystrokes` | object | same |
| `.keystrokes.accessibility` | bool | same |
| `.keystrokes.apps` | [] | same |
| `.keystrokes.enabled` | bool | same |
| `.keystrokes.running` | array | same |
| `.layout` | object | same |
| `.logo` | one of 'smolcorp', 'keys' | same |
| `.manager` | object | same |
| `.manager.enabled` | bool | same |
| `.manager.gmByHand` | bool | same |
| `.manager.gmStartedByHand` | bool | same |
| `.manager.gmTokenFile` | string | same |
| `.manager.gmTokenFileShown` | string | same |
| `.maxConfirm` | object | same |
| `.maxConfirm.enabled` | bool | same |
| `.music` | object | same |
| `.music.enabled` | bool | same |
| `.officeKey` | object | same |
| `.officeKey.default` | string | same |
| `.officeKey.held` | bool | same |
| `.officeKey.keys` | string | same |
| `.officeKey.labels` | map | same |
| `.officeWindow` | object | same |
| `.officeWindow.available` | bool | same |
| `.officeWindow.mac` | bool | same |
| `.officeWindow.onTop` | bool | same |
| `.pairing` | object | same |
| `.pairing.address` | string | same |
| `.pairing.code` | string | same |
| `.pairing.codeExpiresIn` | number | same |
| `.pairing.open` | bool | same |
| `.pairing.tailnet` | string | same |
| `.phoneKeys` | number | same |
| `.phoneMic` | object | same |
| `.phoneMic.autoSend` | bool | same |
| `.phoneMic.enabled` | bool | same |
| `.phoneMic.serving` | bool or null | same |
| `.phoneMic.tailnet` | string or null | same |
| `.phones` | array | same |
| `.phones[].connected` | bool | same |
| `.phones[].id` | string | same |
| `.phones[].lastSeen` | number | same |
| `.phones[].name` | string | same |
| `.phones[].pairedAt` | number | same |
| `.pins` | array | same |
| `.pins[].folder` | string | same |
| `.pins[].name` | string | same |
| `.platform` | one of 'darwin', 'linux', 'windows' | same |
| `.presets` | array | same |
| `.profileEdited` | bool | same |
| `.profiles` | array | same |
| `.profiles[].colours` | map | same |
| `.profiles[].layout` | object | same |
| `.profiles[].name` | string | same |
| `.roles` | object | same |
| `.roles.agents` | array | same |
| `.roles.badges` | array | same |
| `.roles.efforts` | array | same |
| `.roles.limits` | object | same |
| `.roles.roles` | array | same |
| `.roles.shipped` | array | same |
| `.sessions` | array | same |
| `.sessions[].agent` | one of 'claude', 'codex', 'gemini', 'opencode', 'grok' | same |
| `.sessions[].agentName` | string | same |
| `.sessions[].folder` | string | same |
| `.sessions[].id` | string | same |
| `.sessions[].key` | number or null | same |
| `.sessions[].model` | string or null | same |
| `.sessions[].name` | string | same |
| `.sessions[].role` | string or null | same |
| `.sessions[].state` | one of 'idle', 'thinking', 'asking', 'unread', 'error' | same |
| `.summary` | object | same |
| `.summary.checking` | bool | same |
| `.summary.enabled` | bool | same |
| `.summary.fallback` | string or null | same |
| `.summary.key` | object or null | same |
| `.summary.model` | string | same |
| `.summary.provider` | object or null | same |
| `.summary.providers` | array | same |
| `.summary.saved` | string | same |
| `.summary.savedKey` | bool | same |
| `.t3CodeEnabled` | bool | same |
| `.terminalCommand` | object | same |
| `.terminalCommand.available` | bool | same |
| `.terminalCommand.link` | string | same |
| `.terminalCommand.onPath` | bool | same |
| `.terminalCommand.pathFile` | string | same |
| `.terminalCommand.pathLine` | string | same |
| `.terminalCommand.state` | string | same |
| `.terminalCommand.testCopy` | bool | same |
| `.theme` | object | same |
| `.version` | string | same |
| `.webhook` | object | same |
| `.webhook.enabled` | bool | same |
| `.webhook.events` | array | same |
| `.webhook.last` | object or null | same |
| `.webhook.outside` | bool | same |
| `.webhook.secret` | string | same |
| `.webhook.url` | string | same |

## Fields of the office snapshot (shape `snapshot`, `/events`' messages)

Two levels down (a desk's session: three), as above. A list's elements are compared each as it is, so a type
here is all of theirs: `.keys[].session.model` is "string or null" as the free key's desk has none, but the
pinned key's desk is "string" alone in the shape, and a null there is a difference. A hire in T3 Code's desk (T3D-a,
T3D-b on Go; the given's "a T3 hire", from the registry alone) is a key's session of its own shape: its `t3` (tag, branch, its
thread's status, whether it can be opened), every control false, and no turn's start (`turnStartedAt` null), as T3
Code doesn't say one. Its values are checked too, beside the shape (contract.json's `t3Desk`, FXT3Da): every `t3:`
desk an app answers has each control false, `choice` null, its `t3` with its tag, `experimental`, status, branch and `canOpen`, and
a `name` and `project` with no `/`.

Not in the table, as no given has them: `.hiring.unfenced` and `.hiring.roles[].unfenced`, the line saying a hire
won't get Smolcorp's fence. Both apps send them only where a hire can be made here, and the given has no folder
for hires (`.hiring.roles` is `[]`). Nor `.rememberedLetIn` (1.26.6, RMB-UI), `{at, said}`: the line of this run's
last General Manager let in without a click, sent to the office's own window and every paired phone, never the
screen saver, only while the grant that let it in still counts; no given has one.

| Field | Type | Go |
|---|---|---|
| `.dictation` | object | same |
| `.dictation.cleanup` | bool | same |
| `.dictation.language` | string | same |
| `.dictation.on` | bool | same |
| `.floors` | array | same |
| `.floorsOverflow` | number | same |
| `.floors[].asking` | number | same |
| `.floors[].desks` | [] or array | same |
| `.floors[].n` | number | same |
| `.floors[].name` | string | same |
| `.floors[].pins` | array | same |
| `.floors[].preset` | string | same |
| `.hiring` | object | same |
| `.hiring.fire` | bool | same |
| `.hiring.hire` | bool | same |
| `.hiring.roles` | [] | same |
| `.keys` | array | same |
| `.keys[].pin` | string or null | same |
| `.keys[].session` | object | same |
| `.keys[].session.activity` | string | same |
| `.keys[].session.agent` | one of 'claude', 'codex', 'gemini', 'opencode', 'grok' | same |
| `.keys[].session.agentName` | string | same |
| `.keys[].session.choice` | object or null | same |
| `.keys[].session.compacting` | bool | same |
| `.keys[].session.conversation` | bool | same |
| `.keys[].session.dial` | bool | same |
| `.keys[].session.dictates` | bool | same |
| `.keys[].session.effort` | one of 'low', 'medium', 'high', 'xhigh', 'max', '' | same |
| `.keys[].session.errorKind` | string or null | same |
| `.keys[].session.fire` | bool | same |
| `.keys[].session.id` | string | same |
| `.keys[].session.keys` | bool | same |
| `.keys[].session.maxPressedAt` | number or null | same |
| `.keys[].session.messaged` | string or null | same |
| `.keys[].session.messagedAt` | number or null | same |
| `.keys[].session.mic` | bool | same |
| `.keys[].session.model` | string or null | same |
| `.keys[].session.name` | string | same |
| `.keys[].session.pending` | bool | same |
| `.keys[].session.phoneMic` | bool | same |
| `.keys[].session.project` | string | same |
| `.keys[].session.role` | object or null | same |
| `.keys[].session.startedAt` | number | same |
| `.keys[].session.state` | one of 'idle', 'thinking', 'asking', 'unread', 'error' | same |
| `.keys[].session.subagents` | array or [] | same |
| `.keys[].session.summary` | bool | same |
| `.keys[].session.t3` | object | same |
| `.keys[].session.tool` | string or null | same |
| `.keys[].session.turnStartedAt` | number or null | same |
| `.keys[].session.voiceNote` | object or null | same |
| `.layout` | object | same |
| `.maxConfirm` | bool | same |
| `.music` | object or null | same |
| `.now` | number | same |
| `.overflow` | number | same |
| `.phoneMic` | object | same |
| `.phoneMic.autoSend` | bool | same |
| `.phoneMic.on` | bool | same |
| `.scroll` | bool | same |
| `.theme` | object | same |
| `.upstairs` | object | same |
| `.upstairs.desks` | array | same |
| `.upstairs.overflow` | number | same |

## Not compared

Where a shape doesn't compare all the way down: a list this computer fills (its agents, terminals, accounts,
screens), a map whose keys are data, something the given can't set up (`object or null`), or a list empty in
every given (`[]`: the Go app's must be empty too). The Swift engine's ContractTests.swift checked this table was
every such spot, with its why, until M7. **In** is a shape's name or a route; a setup-state row is the tool's too. The nulls allowed are
in the next table.

| In | Where | Shape | Why |
|---|---|---|---|
| `GET /setup/bots` | `.bots[].resolved` | `object or null` | only a bot from the Grok Bot app is resolved: none in the given |
| `GET /setup/claude-accounts` | `.found` | `array` | the Claude accounts found in this Mac's home folder |
| `GET /setup/claude-accounts` | `.profiles` | `array` | the Claude accounts found in this Mac's home folder |
| `GET /setup/gm/screens` | `.screens` | `array` | this Mac's screens |
| `GET /setup/gm/team` | `.contacts` | `[]` | no pair of hires allowed to write to each other in the given |
| `GET /setup/guard` | `.extra` | `[]` | no pattern of your own in the given |
| `GET /setup/hire/folders` | `.recent` | `[]` | no folder hired into in the given |
| `POST /setup/bots/resolve` | `.bots[].resolved` | `object or null` | only a bot from the Grok Bot app is resolved: none in the given |
| `POST /setup/bots/resolve` | `.filled` | `[]` | only a bot from the Grok Bot app is filled in: none in the given |
| `POST /setup/bots/resolve` | `.unresolved` | `[]` | only a bot from the Grok Bot app can be unresolved: none in the given |
| `POST /setup/bots` | `.bots[].resolved` | `object or null` | only a bot from the Grok Bot app is resolved: none in the given |
| `setup-state` | `.agents` | `array` | the coding agents found in this computer's home folder |
| `setup-state` | `.claudeAccounts.found` | `array` | the Claude accounts found in this Mac's home folder |
| `setup-state` | `.claudeAccounts.profiles` | `array` | the Claude accounts found in this Mac's home folder |
| `setup-state` | `.cloudBots.hidden` | `[]` | no bot hidden in the given |
| `setup-state` | `.cloudBots.noRoom` | `[]` | every bot has a desk in the given |
| `setup-state` | `.hiring.terminals` | `array` | the terminals installed on this computer |
| `setup-state` | `.keystrokes.apps` | `[]` | no app allowed keys by default |
| `setup-state` | `.keystrokes.running` | `array` | the apps running on this Mac |
| `setup-state` | `.layout.room.dress.rules` | `[]` | no dress rule in the default layout |
| `setup-state` | `.layout.room.floorPlans` | `map` | a floor's plan by its number: keys are data |
| `setup-state` | `.layout.room.pet` | `[]` | no pet in the default layout |
| `setup-state` | `.layout.room.plan.added.tall` | `[]` | nothing added to the default plan |
| `setup-state` | `.layout.room.plan.added.wide` | `[]` | nothing added to the default plan |
| `setup-state` | `.layout.room.plan.hung` | `map` | what's hung where: keys are data |
| `setup-state` | `.layout.room.plan.tall` | `map` | a tall item's place by its id: keys are data |
| `setup-state` | `.layout.room.plan.wide` | `map` | a wide item's place by its id: keys are data |
| `setup-state` | `.layout.room.team` | `map` | the team's looks by folder name: keys are data |
| `setup-state` | `.officeKey.labels` | `map` | each key's name on the keyboard layout in use, by its US name, where they differ: keys are data |
| `setup-state` | `.profiles[].colours` | `map` | the theme's colours changed in a look, by name: none in the given |
| `setup-state` | `.profiles[].layout.room.dress.rules` | `[]` | no dress rule in the default layout |
| `setup-state` | `.profiles[].layout.room.floorPlans` | `map` | a floor's plan by its number: keys are data |
| `setup-state` | `.profiles[].layout.room.pet` | `[]` | no pet in the default layout |
| `setup-state` | `.profiles[].layout.room.plan.added.tall` | `[]` | nothing added to the default plan |
| `setup-state` | `.profiles[].layout.room.plan.added.wide` | `[]` | nothing added to the default plan |
| `setup-state` | `.profiles[].layout.room.plan.hung` | `map` | what's hung where: keys are data |
| `setup-state` | `.profiles[].layout.room.plan.tall` | `map` | a tall item's place by its id: keys are data |
| `setup-state` | `.profiles[].layout.room.plan.wide` | `map` | a wide item's place by its id: keys are data |
| `setup-state` | `.profiles[].layout.room.team` | `map` | the team's looks by folder name: keys are data |
| `setup-state` | `.summary.key` | `object or null` | where the API key is from: none in the given (no Keychain is asked) |
| `setup-state` | `.summary.provider` | `object or null` | the provider picked: none with summaries off, as in the given |
| `setup-state` | `.webhook.last` | `object or null` | the last webhook sent: none in the given |
| `snapshot` | `.floors[].desks[].choice` | `object or null` | a menu's options, read from the terminal: none in the given |
| `snapshot` | `.floors[].desks[].last` | `object or null` | a cloud bot's last report: none in the given |
| `snapshot` | `.floors[].desks[].subagents` | `[]` | only contract-a, at a key, has a subagent in the given |
| `snapshot` | `.floors[].desks[].voiceNote` | `object or null` | how the last dictation went, for a moment: none in the given |
| `snapshot` | `.hiring.roles` | `[]` | no folder for hires in the given, so no role to hire as |
| `snapshot` | `.keys[].session.choice` | `object or null` | a menu's options, read from the terminal: none in the given |
| `snapshot` | `.keys[].session.voiceNote` | `object or null` | how the last dictation went, for a moment: none in the given |
| `snapshot` | `.layout.room.dress.rules` | `[]` | no dress rule in the default layout |
| `snapshot` | `.layout.room.floorPlans` | `map` | a floor's plan by its number: keys are data |
| `snapshot` | `.layout.room.pet` | `[]` | no pet in the default layout |
| `snapshot` | `.layout.room.plan.added.tall` | `[]` | nothing added to the default plan |
| `snapshot` | `.layout.room.plan.added.wide` | `[]` | nothing added to the default plan |
| `snapshot` | `.layout.room.plan.hung` | `map` | what's hung where: keys are data |
| `snapshot` | `.layout.room.plan.tall` | `map` | a tall item's place by its id: keys are data |
| `snapshot` | `.layout.room.plan.wide` | `map` | a wide item's place by its id: keys are data |
| `snapshot` | `.layout.room.team` | `map` | the team's looks by folder name: keys are data |
| `snapshot` | `.music` | `object or null` | what's playing: null with music off, as in the given |
| `snapshot` | `.upstairs.desks[].choice` | `object or null` | a menu's options, read from the terminal: none in the given |
| `snapshot` | `.upstairs.desks[].last` | `object or null` | a cloud bot's last report: none in the given |
| `snapshot` | `.upstairs.desks[].subagents` | `[]` | only contract-a, at a key, has a subagent in the given |
| `snapshot` | `.upstairs.desks[].voiceNote` | `object or null` | how the last dictation went, for a moment: none in the given |

## Null allowed

Where a shape allows a null although the Mac's value alone can't say so: every element in the given leaves it
empty, so none beside it says its type. A null the given does fill somewhere is typed by that element instead
(a model at the pinned key, none at the free one: `string` there, `string or null` here), and isn't in this table.
The Go app may answer null here, or the type. The Swift engine's ContractTests.swift checked this table was every
such mark, with why, until M7.

| In | Where | Shape | Why |
|---|---|---|---|
| `GET /setup/gm/team` | `.team[].started` | `number or null` | when its hire was started: null for a session no hire matches, as both in the given |
| `setup-state` | `.dictation.cleanupProblem` | `string or null` | what stops Claude cleaning dictation up: null when nothing does, as in the given |
| `setup-state` | `.dictation.problem` | `string or null` | what stops dictation: null when nothing does, as this Mac's speech recognition says |
| `setup-state` | `.phoneMic.serving` | `bool or null` | whether `tailscale serve` hands the deck on: unknown without Tailscale, as Tailscale isn't asked |
| `setup-state` | `.phoneMic.tailnet` | `string or null` | this Mac's Tailscale name: none, as Tailscale isn't asked |
| `setup-state` | `.summary.fallback` | `string or null` | the provider used when the one picked can't answer: none with summaries off, as in the given |
| `snapshot` | `.floors[].desks[].errorKind` | `string or null` | why its last turn failed: no turn fails in the given |
| `snapshot` | `.floors[].desks[].hiredBy.id` | `string or null` | the desk of who started it: a cloud bot's hirer has none |
| `snapshot` | `.floors[].desks[].maxPressedAt` | `number or null` | when max effort was last asked for from the office: never in the given |
| `snapshot` | `.floors[].desks[].messaged` | `string or null` | the last text sent to it from the office: none in the given |
| `snapshot` | `.floors[].desks[].messagedAt` | `number or null` | when text was last sent to it from the office: never in the given |
| `snapshot` | `.floors[].desks[].model` | `string or null` | upstairs, contract-b's agent hasn't said its model and a cloud bot has none |
| `snapshot` | `.floors[].desks[].turnStartedAt` | `number or null` | upstairs, contract-b was asked nothing (it asks you) and a cloud bot has no turns |
| `snapshot` | `.keys[].session.errorKind` | `string or null` | why its last turn failed: no turn fails in the given |
| `snapshot` | `.keys[].session.maxPressedAt` | `number or null` | when max effort was last asked for from the office: never in the given |
| `snapshot` | `.keys[].session.messaged` | `string or null` | the last text sent to it from the office: none in the given |
| `snapshot` | `.keys[].session.messagedAt` | `number or null` | when text was last sent to it from the office: never in the given |
| `snapshot` | `.keys[].session.subagents[].model` | `string or null` | a subagent's model: the given's SubagentStart says none |
| `snapshot` | `.upstairs.desks[].errorKind` | `string or null` | why its last turn failed: no turn fails in the given |
| `snapshot` | `.upstairs.desks[].hiredBy.id` | `string or null` | the desk of who started it: a cloud bot's hirer has none |
| `snapshot` | `.upstairs.desks[].maxPressedAt` | `number or null` | when max effort was last asked for from the office: never in the given |
| `snapshot` | `.upstairs.desks[].messaged` | `string or null` | the last text sent to it from the office: none in the given |
| `snapshot` | `.upstairs.desks[].messagedAt` | `number or null` | when text was last sent to it from the office: never in the given |
| `snapshot` | `.upstairs.desks[].model` | `string or null` | upstairs, contract-b's agent hasn't said its model and a cloud bot has none |
| `snapshot` | `.upstairs.desks[].turnStartedAt` | `number or null` | upstairs, contract-b was asked nothing (it asks you) and a cloud bot has no turns |

## Known gaps

Where the Go app doesn't answer as the Mac does, today: `knownGaps` in `desktop/contract_test.go`, row for row
(the test checks they're the same). **In** is a route or a shape by its name in `contract.json`; **Where** is
`route` (not served: 404), `callers`, a refusal (its status, kind, or a field of its JSON), a field, the
given's sessions in a list (`ids`), or what no fixture can show, asked of the Go app by the test itself as the
Mac's rule says (`mic: …`, office dictation: `macDictationGaps`); **Go** is what the Go app has instead. **Owner** is who closes it: the M
piece (M2 server and setup, M3 office, snapshot and bots, M4 hiring, guard and GM, M4a briefs, M5 T3, M6 the
personal shell), "via the bridge (M1)" for what only macOS can do, served on a Mac through the bridge, or
`stays: <why>` for a Go-only extra that's meant to stay. Each M piece turns rows into passes, and takes them
out of both tables. Since 1.25.0 (M7) every Mac runs the Go app, so a row left is something a Mac no longer
has until the Go app serves it; the Swift engine's twin is in the history before M7 (release/1.25.0 at 1da4e935). `desktop/contract_test.go` checks each row has one.

| In | Where | Go | Why | Owner |
|---|---|---|---|---|
| `setup-state` | `.claudeAccounts.unconfirmedInUse` | extra | one of your own sessions is on a Claude folder that isn't confirmed here, so its conversation isn't shown (PLAINENV1), which the Swift engine never had | stays: Go-only, the page's line in Claude accounts; the Mac runs the Go core |
| `setup-state` | `.gmAsks` | extra | the General Manager's asks to carry one of the owner's conversations into a hire, for Setup's box (DSGMRESUME R6b; the owner's words to the owner's own Setup alone), which the Swift engine never had | stays: Go-only, the page's box above every pane, never the tool's; the Mac runs the Go core |
| `setup-state` | `.hiresSandboxed` | extra | whether a role hired now starts in its sandbox (on a Mac, with the switch on), so the office asks which project first (FXPICKEDPROJECT), which the Swift engine never had | stays: Go-only, the page's roles hints; the Mac runs the Go core |
| `setup-state` | `.hiring.agentsChecked` | extra | whether this computer checks agents' programs (a Mac checks Claude Code's signature, RT126SG2 B2), which the Swift engine never did | stays: Go-only, the page's line under Let the office hire and fire; the Mac runs the Go core |
| `setup-state` | `.hiring.claudeUnsigned` | extra | an unsigned Claude Code refused after a signed one ran, for the owner to confirm (RT126SG2 B2), which the Swift engine never had | stays: Go-only, the page's alone to confirm; the Mac runs the Go core |
| `setup-state` | `.hiring.goneDesks` | extra | desks whose row says gone while their session still ran at the start, a line each for the owner (GMEDIT1, RT126GMEDIT1 C2), then one about the desks the start marked failed (FXDEADHIRES), which the Swift engine never had | stays: Go-only, the page's line; the Mac runs the Go core |
| `setup-state` | `.hiring.managedBeta` | extra | the launcher's hire beta (Windows) | stays: Go-only, the launcher's hire beta; the page doesn't read it |
| `setup-state` | `.hiring.managedWindows` | extra | the launcher's hire beta (Windows) | stays: Go-only, the launcher's hire beta; the page doesn't read it |
| `setup-state` | `.mailBeta` | extra | mail to a hire is beta on Windows | stays: Go-only, the page doesn't read it |
| `setup-state` | `.wifiTyping` | extra | Typing over Wi-Fi (SECWIFI), which the Swift engine never had | stays: Go-only, the page's switch under Paired phones; the Mac runs the Go core |
| `setup-state` | `.phones[].beforeSigning` | extra | a phone paired before 1.25, whose key crossed the Wi-Fi in clear (FXSEC B1), which the Swift engine never had | stays: Go-only, the page's Paired phones; the Mac runs the Go core |
| `setup-state` | `.phones[].pairedAgain` | extra | a phone of its name paired since, so setup offers to remove the old entry (FXSEC B1) | stays: Go-only, the page's Paired phones; the Mac runs the Go core |
| `setup-state` | `.roles.agents[].notOnMac` | extra | why a hire of the agent can't start in this Mac's sandbox yet, "" where it can (FXPLANTSTERMR2/R3: every agent but Claude Code while the sandbox is on), which the Swift engine never had | stays: Go-only, the role editor's and the hire sheet's line; the Mac runs the Go core |
| `setup-state` | `.summary.noStore` | extra | says there's no secret store for the key, which a Mac always has | stays: Go-only; the page hides the key's setup only when it's true, and a Mac's Keychain (M1) makes it false |
| `setup-state-tool` | `.claudeAccounts.unconfirmedInUse` | extra | one of your own sessions is on a Claude folder that isn't confirmed here, so its conversation isn't shown (PLAINENV1), which the Swift engine never had | stays: Go-only, the page's line in Claude accounts; the Mac runs the Go core |
| `setup-state-tool` | `.hiresSandboxed` | extra | whether a role hired now starts in its sandbox (on a Mac, with the switch on), so the office asks which project first (FXPICKEDPROJECT), which the Swift engine never had | stays: Go-only, the page's roles hints; the Mac runs the Go core |
| `setup-state-tool` | `.hiring.agentsChecked` | extra | whether this computer checks agents' programs (a Mac checks Claude Code's signature, RT126SG2 B2), which the Swift engine never did | stays: Go-only, the page's line under Let the office hire and fire; the Mac runs the Go core |
| `setup-state-tool` | `.hiring.claudeUnsigned` | extra | an unsigned Claude Code refused after a signed one ran, for the owner to confirm (RT126SG2 B2), which the Swift engine never had | stays: Go-only, the page's alone to confirm; the Mac runs the Go core |
| `setup-state-tool` | `.hiring.goneDesks` | extra | desks whose row says gone while their session still ran at the start, a line each for the owner (GMEDIT1, RT126GMEDIT1 C2), then one about the desks the start marked failed (FXDEADHIRES), which the Swift engine never had | stays: Go-only, the page's line; the Mac runs the Go core |
| `setup-state-tool` | `.hiring.managedBeta` | extra | the launcher's hire beta (Windows) | stays: Go-only, the launcher's hire beta; the page doesn't read it |
| `setup-state-tool` | `.hiring.managedWindows` | extra | the launcher's hire beta (Windows) | stays: Go-only, the launcher's hire beta; the page doesn't read it |
| `setup-state-tool` | `.mailBeta` | extra | mail to a hire is beta on Windows | stays: Go-only, the page doesn't read it |
| `setup-state-tool` | `.pairing.codeExpiresIn` | extra | a tool is told how long the code lasts; the Mac tells only the page | stays: Go-only, a tool's; the page has it in its own state on both apps |
| `setup-state-tool` | `.wifiTyping` | extra | Typing over Wi-Fi (SECWIFI), which the Swift engine never had | stays: Go-only, the page's switch under Paired phones; the Mac runs the Go core |
| `setup-state-tool` | `.phones[].beforeSigning` | extra | a phone paired before 1.25, whose key crossed the Wi-Fi in clear (FXSEC B1), which the Swift engine never had | stays: Go-only, the page's Paired phones; the Mac runs the Go core |
| `setup-state-tool` | `.phones[].pairedAgain` | extra | a phone of its name paired since, so setup offers to remove the old entry (FXSEC B1) | stays: Go-only, the page's Paired phones; the Mac runs the Go core |
| `setup-state-tool` | `.roles.agents[].notOnMac` | extra | why a hire of the agent can't start in this Mac's sandbox yet, "" where it can (FXPLANTSTERMR2/R3: every agent but Claude Code while the sandbox is on), which the Swift engine never had | stays: Go-only, the role editor's and the hire sheet's line; the Mac runs the Go core |
| `setup-state-tool` | `.summary.noStore` | extra | says there's no secret store for the key, which a Mac always has | stays: Go-only; the page hides the key's setup only when it's true, and a Mac's Keychain (M1) makes it false |
| `GET /setup/gm/approvals` | `.asks` | extra | the asks a GM, an MCP key, a night job or a hire waits on, for the owner to answer (1.26 FS2), beside the sessions asking | stays: Go-only; a reader that doesn't know the key leaves it alone, and the owner's asks are this app's record (grants.go) |
| `snapshot` | `.floors[].desks[].photo` | extra | whether the office's window or a phone can send the desk an image now, its words where it can't and what sending one means by its class (IMG6), which the Swift engine never had | stays: Go-only, the phone's 📷 and its Settings note; the Mac runs the Go core |
| `snapshot` | `.keys[].session.photo` | extra | whether the office's window or a phone can send the desk an image now, its words where it can't and what sending one means by its class (IMG6), which the Swift engine never had | stays: Go-only, the phone's 📷 and its Settings note; the Mac runs the Go core |
| `snapshot` | `.upstairs.desks[].photo` | extra | whether the office's window or a phone can send the desk an image now, its words where it can't and what sending one means by its class (IMG6), which the Swift engine never had | stays: Go-only, the phone's 📷 and its Settings note; the Mac runs the Go core |
| `snapshot` | `.ownerBoard` | extra | the owner's board, its cards oldest first and their count (1.26.4 OB1), in the snapshot of the office's own window and the paired phones alone, never the screen saver's, which the Swift engine never had | stays: Go-only, the office's wall piece (OB2); the Mac runs the Go core |
