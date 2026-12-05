# Smolcorp on Windows and Linux

Back to the [README](../README.md).

## Windows and Linux

Smolcorp runs on Windows and Linux too, with the same phone deck, the same
pairing, the same agents, roles and hiring. What's different from the Mac:

- **Start agents through Smolcorp**, in any terminal:
  `smolcorp run claude` (on Windows, `smolcorp-cli run claude`), or `codex`,
  `gemini`, `opencode` or `grok`, or `smolcorp run --role tester` for a role.
  The agent runs exactly as usual, and the deck can press its keys, with no
  permission to grant. Windows and Linux have no equivalent of Terminal's
  scripting, so this is how the deck reaches a session. A hire from the office
  opens this way, in Windows Terminal or a terminal the setup page lists.
- **In tmux, WezTerm or kitty**, agents started the usual way work too: the
  deck sends keys through the terminal's own commands. kitty needs its remote
  control turned on (`allow_remote_control yes` and `listen_on` in
  `kitty.conf`).
- **Tapping a desk** brings its pane forward in tmux, WezTerm and kitty. In the
  launcher it only selects the session, because the launcher can't tell which
  window it's in.
- **Two-finger scrolling** works in tmux and kitty.
- **tmux isn't bundled here.** The Mac app carries its own tmux; on Linux,
  install it with your package manager (`sudo apt install tmux`, or your
  distribution's equivalent) if you want hires in tmux, and the setup page
  can show the command to copy. Windows has no tmux hires.
- **Show Office**, in the tray menu: on Windows, the office in a window of its
  own; on Linux, in your browser, where Chrome and Edge can **POP OUT** it on
  top of your other windows.
- **No Accessibility step.** Nothing here needs that permission.
- **Hook commands name the office's port**, so two offices on one computer
  don't mix. Agents set up by an older Smolcorp are moved over the first time
  1.24 starts.
- **The General Manager** hires, briefs and fires its team here too, only
  into hires Smolcorp can fence: in tmux on Linux, and on Windows only with
  managed hires turned on, a beta that's off by default. Tiling the team's
  windows is the Mac's. A General Manager started by hand (`smolcorp gm
  login`) works on Windows with WebView2, not on Linux. See
  [Run a team](team.md#run-a-team).
- **Firing a General Manager or a team hire whose window is gone** (on
  Windows): if Setup's **Fire…** answers that it couldn't reach its window,
  tick force and fire again. It's marked fired and nothing is closed: if its
  window is still open, close it yourself. A General Manager's token stops
  working unless another General Manager is still hired. Only you can do
  this from Setup: the General Manager's own fire of a team hire is refused
  as before, and tells it to ask you. A team hire's worktree stays, even if
  you asked to remove it.
- **Remember this General Manager** (Windows). At the Allow of a General
  Manager started by hand, tick it, and the same command comes back in
  without a click for 7, 30 or 90 days, kept in Windows' Credential Manager.
  The office says so each time, and Setup, the office and your phone can
  forget it. Each time, a notice titled Smolcorp also comes up from its tray
  icon, with Windows' notification sound. If Windows doesn't show it
  (notifications turned off, or Focus Assist on), nothing else changes: the
  line is still in the office and in Setup. Since hires have no sandbox here,
  a hire, or any program of yours, that runs the same command gets in too: see
  [A General Manager you start yourself](manager/README.md#a-general-manager-you-start-yourself)
  and [What this doesn't stop](keys-and-guard.md#what-this-doesnt-stop). A
  Mac has it too, in its Keychain. Linux has no General Manager started by
  hand, so nothing to remember.
- **No sandbox for hires yet.** Hires here run as you, held by the guard
  only, and Setup says so. The Windows and Linux sandboxes come in a
  later release.
- **Typing from the phone** reaches tmux panes and the launcher's windows
  (several lines as one paste where the agent asked for it), and WezTerm and
  kitty one line at a time. The phone's own mic is the Mac's. See
  [Typing from the phone](phone.md#typing-from-the-phone).
- **Grok Bots** sit at their desks too, but their news comes only through
  `POST /bots/<id>/event`: the Grok Bot app that the Mac reads is the Mac's
  only.

### Windows: the office in its own window

**Show Office**, in the tray menu, opens the office in a window titled
Smolcorp, with its icon. It uses WebView2, the Edge engine that comes with
Windows 10 and 11. If it's missing, a message says so and the office opens in
your browser instead.

- A second click on **Show Office** brings the open window to the front, and
  restores it if minimised. There is never a second window.
- **Always on Top** keeps the window above the others.
- Size and position are remembered (`window` in `config.json`); if the screen
  changed and the place is out of reach, it opens centred.
- The window pairs itself, as a device named "Smolcorp (window)", with a new
  key at each start, handed to the window inside Smolcorp and kept in no file,
  nor in the window's address, which WebView2 keeps in its own folder. Phones still pair with the six-digit code,
  and **Unpair All Phones** leaves the window's device alone.
- The 📝 badge counts the notes your General Manager suggested, in this window
  as in the Mac's and in a browser. Here it isn't a button: to review them,
  open Setup from the tray icon (**Open Setup…**), where **What your General
  Manager has learnt** lists what waits for you.

### Windows: Setup in its own window

**Open Setup…** in the tray, the ⚙︎ in the office's corner and
`smolcorp setup --open` open Setup in a window of its own, titled Smolcorp
Settings, as the Mac's Settings window does. A second ask brings the open one to
the front: there is never a second Settings window. The window is let in by
Smolcorp itself, with no link, so it works the same before and after you pair a
phone.

Setup in a browser (a link from before, or one you typed) is then for looking
only: another program on your computer could read that browser's cookie. Every
change, pairing a phone and its code happen in the Settings window, and the
browser says so.

The Settings window is also where you let a command in a terminal into
Smolcorp, as on a Mac: `smolcorp status` and `desks`, a General Manager you
start with `smolcorp gm login` (once **Allow a General Manager started by
hand** is on), and an app of yours ([Getting a tool's
key](manager/API.md#getting-a-tools-key)). The ask shows at the top of the
window with a four-digit code, the folder it says it runs in, and the program
that asked, as Windows names it, with the programs that started it. Nothing on
Windows keeps a hire from asking too, so click **Allow** only for a command you
just ran, once its code matches (a remembered General Manager doesn't ask at
all: see **Remember this General Manager** above). A browser's Setup and your
phone can't answer it. Without WebView2, and under `smolcorp serve`, these
commands stop and say why.

Without WebView2, Setup opens in your browser as before, and changes things
there: with a link that works once until a phone is paired, then with a yes on
your phone, as below. `smolcorp setup --open` says which it did.

### Setup in your browser (Windows and Linux)

Linux has no Settings window of its own yet: Setup opens in your browser, as on
Windows without WebView2. It opens with a link that works once until a phone is
paired, then with a yes on your phone.

Once a phone is paired, that yes works like this: choose **Open Setup…** in the
tray (with no tray, open the link Smolcorp printed as it started, then **Ask my
phone**), and Setup asks your phone, showing a four-digit code. Open Smolcorp on
your phone through Tailscale's HTTPS address: it asks "Open Setup on" your
computer's name, with a code. Tap **Allow** only if both screens show the same
code, and Setup opens in that browser tab. Your phone answers over Tailscale
only, never over the home Wi-Fi. An ask nobody answers runs out after 3 minutes.

The same goes for `smolcorp serve`, which has no tray and no windows: Setup stays
in your browser, even where WebView2 is installed. Until a phone is paired, open
it with the link `smolcorp serve` prints. Once one is, that link no longer opens
Setup: the page offers **Ask my phone** instead, and you tap Allow on your phone
as above.

Phone lost, or it can't reach this computer over Tailscale? Quit Smolcorp from
its tray icon (with no tray, run `smolcorp quit`, or `smolcorp-cli quit` on
Windows), then rename `phones.json` in Smolcorp's folder (on Linux
`~/.config/sauzzedeck-pro`, on Windows `%AppData%\SauzzeDeck Pro`: the name the
app had before), for example to `phones.json.old`. That unpairs every phone.
Start Smolcorp again: **Open Setup…** opens Setup with a link once more, and
you can pair your phone again.

### Who can reach Smolcorp (Windows and Linux)

On Windows and Linux the server listens on this computer (`127.0.0.1` and `::1`: the
setup page, the hooks, the launcher and the office window are all local) **and
on the address Tailscale gave this computer** (`100.64.0.0/10`, on the adapter
named *Tailscale*). The home network, a Wi-Fi hotspot or anything else cannot open
port 7710 at all. If Tailscale starts after Smolcorp, Smolcorp joins its address
within about 15 seconds, with no restart; if it stops, the address is let go.

- The phone's pairing address (the QR code and the address on the setup page) is
  the Tailscale one. With no Tailscale on this computer there's none, and no QR code:
  Start here's button lets in your home Wi-Fi, or you get Tailscale.
- On Linux, which listened on every interface before 1.24.0, an install with a phone
  paired already keeps doing so: its first start of 1.24.0 writes `"listen": "all"`
  in `config.json`, as the phone most likely reaches it on the home Wi-Fi. Otherwise
  it writes `"listen": "tailscale"`, so pairing a phone later changes nothing.
- Every other protection is unchanged: the 6-digit pairing code, the check of the
  host name, the connection limits, and the setup page, hooks and launcher answering
  only to this computer.
- **Windows Firewall** matches it: until setup's **Set the rules** has run,
  with your OK, Smolcorp doesn't open Tailscale's address at all, so Windows
  never asks and never makes rules of its own. The rules let TCP in from
  `100.64.0.0/10` only, and remove any older rule for a copy of Smolcorp, as
  one in `Downloads`, or one Windows made that let anyone in on a public
  network.
- **Also on my home Wi-Fi**, on Start here, lets phones on your home network
  in too: it sets `"listen": "all"` in `config.json`, adds a firewall rule for
  your local network on private networks only, and starts Smolcorp again.
  On Linux there's no firewall rule to add: it sets `"listen": "all"` and starts
  Smolcorp again. Run as `smolcorp serve`, under systemd say, or with no display,
  it starts again in place: the same process, which prints its new setup link
  in its terminal or log, and stops as before. By hand, `"listen": "all"` in `config.json` (in Smolcorp's folder,
  `%APPDATA%\SauzzeDeck Pro`, or `~/.config/sauzzedeck-pro` on Linux) does the
  same once Smolcorp starts again, without the firewall's rule. The Mac listens
  on every interface.
- `SMOLCORP_PORT` (1024-65535) replaces port 7710, to run Smolcorp on another port,
  or to try a build next to the one you use. The hooks and the launcher read it
  too, so set it for everything that should talk to that Smolcorp.
  - **Your office on another port** (`SMOLCORP_PORT` alone, with its own home):
    it keeps everything in the folder that home gives it, as on 7710. As it starts
    it writes a record there, `office-proof`, only yours to read: its port and a
    secret made new at each start. When it quits, the secret goes and the port
    stays. If it can't write that record (a full disk, a folder it can't write
    in), it doesn't start, and says why. A command aimed at that port (the hooks, `smolcorp run`, `setup`,
    `quit` and the rest), with the same home or naming that folder, sends that
    folder's key, or stops it, only once the Smolcorp listening there proves it is
    the office that wrote the record: it answers a challenge the command makes up
    on the spot, which only that secret can answer, and every connection that
    carries a key answers one first. Anything else on that port gets nothing, nor
    does that port once its office quit, and the command says why. Smolcorp on
    7710 writes its record too, its port alone; if it can't write the folder's
    first one, it doesn't start either. A folder whose record names another
    port sends nothing to 7710 either, so two offices side by side, each with its
    own home, never get each other's keys; start Smolcorp on 7710 with that folder
    to make it 7710's again. If Smolcorp says it has no instance lock when it
    starts, that can't happen: remove `office-proof` from that folder by hand,
    with no Smolcorp running in it. The same holds on 7720 and 7730, where other
    Smolcorps may run.
  - **A test copy**: `SMOLCORP_TEST_SUPPORT_DIR` beside the port names the copy's own
    support folder, a whole path, never Smolcorp's own, and one no office ever ran
    in: a folder with an `office-proof` record in it is that office's. The copy keeps everything
    there, and every command aimed at it reads that folder's keys, never yours, so
    set both for everything that should talk to that copy. A copy's folder named
    with port 7710 is refused, in a sentence, before anything is read or sent.

  Smolcorp on another port listens on this computer only (127.0.0.1 and ::1), whatever
  `"listen"` says, so the firewall never asks about it; `SMOLCORP_TEST_LISTEN=lan` lets
  it onto every interface, to try a phone (spaces and capitals don't matter, as on the Mac).
  With `SMOLCORP_TEST_SUPPORT_DIR` it is a test copy as the Mac means it: its setup says
  "this test copy" and ticks the hooks line. With the port alone it never writes your
  agents' settings either, but its setup says "Not connected: Smolcorp is on port N".
  Neither brings another app forward: no terminal window or focus, no Accessibility or
  Settings prompt, no T3 Code, no download page, no firewall change. Neither types into a
  tab that isn't one of its own hires' tmux panes (a launcher's included), plays music,
  changes the volume or opening at login, or installs itself. Each says so in a sentence:
  "This is a test copy…", or with the port alone "Smolcorp on port N never…". On
  Windows, which has no tmux, such a copy can't hire at all.

### One Smolcorp at a time

Starting `Smolcorp.exe` while Smolcorp is already running does not start another
tray icon. The second launch asks the running one to open the office window (or
bring it to the front) and exits at once, with code 0, or code 1 if no browser
could open the office (it then prints the office address to open by hand). If
the running one is an older Smolcorp that cannot be asked, a message says that
Smolcorp is already running. On Windows the lock is a named mutex of the session
(`Local\Smolcorp-single-instance`); on Linux, a lock on `instance.lock` next to
the keys. If the port is taken by something else, Smolcorp says so and exits,
rather than stay in the tray without a server.

### Linux

Download **Smolcorp-Linux-x86_64.tar.gz** (or `-arm64`) from the
[latest release](https://github.com/Sauzze/smolcorp/releases/latest), then:

```bash
tar -xzf Smolcorp-Linux-x86_64.tar.gz
./Smolcorp-Linux-x86_64/install.sh
```

This installs it for you alone, in `~/.local`, with an entry in your app
menu. Open **Smolcorp** from the menu, or run `smolcorp`. The setup
page opens in your browser.

- To update, run the new `install.sh`: from 1.24 on it stops the running
  Smolcorp itself first. `smolcorp quit` stops it by hand. (1.22 can't be
  stopped this way: quit it from its tray, or press Ctrl+C in its terminal,
  before you run the new installer.)
- On GNOME, the tray icon needs the AppIndicator extension, which Ubuntu
  includes. Without it, Smolcorp still runs, and prints a setup link as it
  starts. The link works once, for one minute; for a new one, run
  `smolcorp quit` (or press Ctrl+C in its terminal) and start Smolcorp again.
- On a machine without a desktop, such as one you reach over SSH, run
  `smolcorp serve`. It prints the setup page's link as it starts. Open it
  through a tunnel: `ssh -L 7710:localhost:7710` to the machine, then the
  link in your own browser.

### Windows

Download **Smolcorp-Windows-x86_64.zip** (or `-arm64` for an ARM PC), extract
it and open **Smolcorp.exe** (see [Install](install.md#install)). It installs itself in
`%LOCALAPPDATA%\Smolcorp` and starts from there, so your agents' hooks and the
firewall's rules never name the folder you downloaded to. Opening a newer
download later updates it the same way. From 1.26 on, a Smolcorp that's
running makes way for the new one by itself. A running 1.25 or older can't be
asked to: when you update from one, quit it once from its tray icon, then open
Smolcorp again to start the new version.

### Build it yourself

You need [Go](https://go.dev) 1.26 or later:

```bash
go build ./cmd/smolcorp
```

On Windows, that one program runs everything, in a console window of its
own. To build it as the downloads have it, with no console window, build
both:

```bash
go build -ldflags "-H windowsgui" -o Smolcorp.exe ./cmd/smolcorp
go build -o smolcorp-cli.exe ./cmd/smolcorp
```

`go test ./...` runs the tests, and `scripts/release-desktop.sh` builds the
downloads for both systems.

The version shown by `smolcorp-cli version` is `dev` unless the build sets it:

```bash
go build -ldflags "-X main.version=1.2.3" -o smolcorp-cli ./cmd/smolcorp
```

(on Windows, add `-s -w -H windowsgui` for `Smolcorp.exe`, as above;
`scripts/release-desktop.sh` passes its own version.)
