# Your team

Hiring by role, the General Manager, the fence, hires in the background and T3 Code, the agents Smolcorp works with, and the terminals it drives. Back to the [README](../README.md).

## Run a team

It's not only one agent at a time: it's a small company.
Hold an empty desk to hire a Reviewer, a Tester, a Bug hunter or a role of your
own, and put a manager at the middle desk to brief the others and check on
their work, while you watch the whole team from your phone.

The office has nine desks on the ground floor and five floors above it, each
with nine desks and a chill area of its own, so you can run it like a small
company of dozens of agents.

**Hire by role.** Hold any free desk, and pick who to hire:
a **Reviewer**, a **Tester**, a **Bug hunter**, a **Docs writer**, a
**Refactorer**, a **Writer** for your captions, newsletters or a course's
texts, seventeen more from an Art Director to a Mini Manager, twelve from
the brief library (a Fixer, a Test writer, a Planner and the rest), or any role
of your own, as many as you like. Each role has its own instructions, agent, model and
effort, and comes in wearing its badge, like the Reviewer's glasses and red pen,
and many dress for the job. A role never guesses what to work on: its first
reply asks you which project, and its own questions, such as which branch to
review. When the office hires into your projects folder on a Mac with the
sandbox on, it asks you which project first, so the hire is told its project,
and its first reply asks only its own questions. On Windows and Linux, `smolcorp run --role reviewer` also starts one
from any terminal.
[More about roles](office.md#the-office).

**Hire a General Manager.** On the setup page, **Hire your General Manager**
on Start here (or hire the role from a free desk) starts one in its own
terminal. It asks you the goal, what the team may spend and use, and what you
want to approve yourself. Then it:

- **plans** the work as tasks one agent can finish and prove in one sitting,
  and waits for your OK on the plan;
- **hires one agent per task**, each with a brief of its own, in its own folder
  or worktree, branch and port range;
- **checks** that each hire really started, and checks its proof itself;
- has **a second agent review** any change before it's merged;
- makes the team's day-to-day calls itself, and **asks you** before anything is
  pushed, merged to main, published, deployed, released, deleted or paid for,
  or reaches a real person;
- keeps its board of what's done and what's left next to its brief.

Each hire works on a branch of its own, in its own git worktree. On a Mac
with the sandbox on, that goes for every hire, a plain one too (no role, or a
Claude Code role with the manager off), and each works in one project: when
you hire from the office, it first asks you which one in your projects folder.
The General Manager is the exception: it gets a workspace of its own.
A General Manager can change files across your home folder outside a few
protected places, so a folder it prepared on purpose could affect a hire there.
Look over a hire's changes before you merge them. Inside a General Manager's
own folders, Smolcorp doesn't run git, and a hire there can read the files but
not change them. Hires' worktrees are in `~/.smolcorp/worktrees`, which no
General Manager can change. (On a Mac; Smolcorp says so in Setup's answer, on
the hire's card and, for a managed hire from Setup or from the General Manager,
to the hire.) A General Manager hired into your projects folder keeps its plans in
`.smolcorp/plans/<its id>` there. It can't make a git folder in it, but it can
move in a folder that holds one, and Smolcorp doesn't check that at its next
start: don't run git in its plans folder, read or copy the plans instead.

**Where a hire's work is.** On a Mac, each new hire's worktree is in
`~/.smolcorp/worktrees/<repository>-<short id>/<hire>`, a folder Smolcorp
makes for itself, readable by you alone; on Windows and Linux, and for a hire
made before 1.26.0, it's beside the repository, in `<repository>-hires`. So
is the General Manager's own worktree, when you hire it into a repository. A
managed hire from Setup or from the General Manager names the folder and its
branch in its first message; a hire from the office may not. To look at its work, open
that folder, or run `git diff main...<its branch>` in your own checkout (with
your default branch's name in place of `main`, if it has another). A recap marks the worktree **(kept)** when Smolcorp left it, and
says how to remove it yourself. Wherever a hire's worktree or folder no longer
leads where it did at its hire, Smolcorp doesn't run git there, or open a
window or T3 Code there, and the answer says it was moved or replaced. Nothing
there is listed through it or removed: Smolcorp holds the whole place for you
instead, and your own Claude Code doesn't start in or around it until you've
checked it yourself.
A folder you set with `hireWorktrees` in `config.json` is used only if no
General Manager could change it; otherwise the hire is refused and says why.
A hire's sandbox lets it commit only to its own branches: that one, and any new
one it makes under its own `hire/<id>/`. Other branches, tags and
`git stash` aren't open to it. For another branch or a tag it asks the GM
or you, and the GM asks you. The GM can
pin a project to a desk and give a person a nickname: `smolcorp gm pin`,
`smolcorp gm unpin --desk N` and `smolcorp gm nickname <name>`, with desks
counted from 1, as in the office.

**What waits on you.** Each hire started from 1.26.6 on with its own key to
write to the General Manager (one in its own tmux or its launcher's window,
and one started again in its sandbox) is told in its first message: when
something waits on you, a signature, a decision, a page to look at, something
to install, it proposes a card for
[your board](office.md#your-board-waiting-on-you) with
`smolcorp gm owner propose` and tells the General Manager, and never puts one
up itself. The General Manager is told to put a card up for whatever a hire
tells it waits on you, even with no proposal. A hire in T3 Code or in a plain
terminal has no key to propose with, so it isn't told. Nor is a desk already
running when you update, a Grok hire (it gets no first message), or a desk
handed back from T3 Code, unless it was told before.

**A General Manager you start yourself** is recognised too. Turn on **Allow a
General Manager started by hand** in setup's Manager pane and start one with
its token: Settings then says "Your General Manager was started by hand.", and
it isn't counted as an employee. Smolcorp remembers which session it is, the
session id only, so this survives a restart. It's a label: the GM gets no new
power. Its `smolcorp` has to be from 1.24 or later.

Only you answer a permission prompt: neither the GM nor any hire can. The GM
and the Claude Code hires it manages also start inside a fence against
mistakes: see [The fence, and who gets it](#the-fence-and-who-gets-it).

The General Manager runs its team on Windows and Linux too: it hires, briefs
and fires, messages its hires, sets watches, names people and pins desks. It
hires only into a hire Smolcorp can fence: on Linux in tmux, and on Windows
only with managed hires turned on, a beta that's off by default
(`"hireManagedWindows": true` in `config.json`). Otherwise its hire is refused,
saying what to install or turn on. Tiling the team's windows and choosing the
screen that holds them are the Mac's. A General Manager started by hand
(`smolcorp gm login`) works on a Mac and on Windows with the Microsoft Edge
WebView2 Runtime. A General Manager you hired keeps its token across restarts.
For a new token, on Linux and on Windows without WebView2, hire it again from
Setup; elsewhere, use **New GM token** or `smolcorp gm login`.

On a Mac, the General Manager and the hires it manages run in tmux, each in a
session of its own: if tmux isn't installed, hiring them says so
(`brew install tmux`).

Smolcorp puts the whole team in one room, so you see at a glance who's
working, who's waiting for you and who's done, and you answer any of them from
your phone.

**Or a manager of your own:** start any session in your projects folder and
tell it its job, for example: *"You're the manager of this team. For each task
I give you, open a new session in the right folder, brief it, and check on
everyone every ten minutes. Have a second agent review any change before it's
merged. Ask me before anything is pushed, released or deleted."*

**Agents without a terminal work upstairs.** A manager, or a script of your
own, can run Claude Code without a terminal, as `claude -p` does. Started with
`SMOLCORP_HEADLESS=1` in its environment, such a run gets a desk upstairs,
away from your keys. There's nothing to press there, as there's no terminal to
type into. Set
`SMOLCORP_PARENT_FOLDER` to the folder of whoever started it, and holding its
desk says who hired it, what it's doing and for how long; tap the hirer to go
down to their desk. A run that ends, or stops being heard from, leaves.

```sh
SMOLCORP_HEADLESS=1 SMOLCORP_PARENT_FOLDER="$PWD" claude -p "Write the changelog for this release"
```

**Six floors.** Over the ground floor there are five more, each laid out like
it: nine desks in three rows and a chill area with a couch, a plant and a
coffee counter, in the floor's own style. They're filled in order: cloud bots
such as Grok Bots first, each on its floor (see **Bots on any floor**
below), then runs without a terminal, then anyone with no desk free downstairs
(their keys are still on your phone's list). You can put anyone on
any floor: tap the **⇅ floor** key on an agent, or drop them on the elevator.
In setup's Office pane, you can also give a folder a floor, and its agents sit
there from then on, each keeping their desk. Press the call button beside the
elevator, by the entrance, for a list of the floors and how many are on each;
pick one and the elevator takes you there. In setup, under Office → Floors,
give each floor a name and a style: the office's own, the server room, or any
of the styles. Each floor can be arranged its own way, too: see **Arrange the
room** below.

**Bots on any floor.** A cloud bot, such as a Grok Bot, takes a desk like
anyone else, on any floor, the ground floor too. Put it on one, from the office
or from setup's Bots card, and it stays there. Otherwise it sits where a
floor's rule for its folder says (`/cloud/<its name>`, or `/cloud` for every
bot), or on the floor new bots go to, which you choose on the Bots card; until
you do, it's the floor most of your bots are on. When that floor is full, the
bot sits where there's room, and setup names any bot left with no desk on any
floor. There's no set number of bots: the floors' desks are the room.

## The team from a terminal

On the computer Smolcorp runs on, two commands ask the running Smolcorp about
your team, as you:

```
smolcorp status               the team at a glance, and who is waiting on you
smolcorp desks                one line a desk, numbered as the office shows them
```

Add `--json` to get the answers as Smolcorp serves them, and `smolcorp status
--help` for the rest.

- **They only read.** Each run asks Smolcorp for a key: it prints a
  four-digit code, Smolcorp shows the same code in its Settings window, and
  you click **Allow** there once they match. That's on a Mac, and on Windows
  with WebView2 (the tray icon, then **Open Setup…**), where the window also
  names the program that asked. On Linux, and on Windows without WebView2,
  nothing may say yes to a terminal, so these commands say so and stop; Setup
  shows your team instead. The key stays in that
  command's memory and goes with it: no file holds it, and no command prints it.
  They never use the General Manager's token or the office window's key, so a
  terminal of yours can't pass for the General Manager.
- **`say`, `hire` and `open` come later.** Typing into a desk, hiring and
  bringing a terminal forward from a terminal need a key of their own, made in
  Settings and limited to what you tick. Until then they answer in one line and
  do nothing: type to a desk, bring its terminal forward and hire from the
  office, and hire from setup too.
- **A hire can't use them.** A hire can only `smolcorp gm send`, and
  `smolcorp gm owner propose` to ask the General Manager for a card on
  [your board](office.md#your-board-waiting-on-you).

## The fence, and who gets it

The General Manager and the Claude Code hires it manages start with a fence:
Claude Code deny rules and a guard that refuse `git push`, deploy, publish and
cloud commands, merges onto `main`, `master`, `release/*` or the repository's
default branch, and commands that spend money, and keep out of your `.env`
files and keys. That is a fence
against mistakes, not a wall: a script a hire writes and runs can get past it,
and everyone still runs as you. On the Mac, you can see and extend the list in
setup, under Advanced → **Guard**; [docs/manager](manager/README.md) says more.

Who gets the fence:

- **On the Mac:** the General Manager, and a role's Claude Code hire whenever
  tmux is installed, unless it's hired at a pinned project's desk or on a floor
  with a folder of its own. While the manager is on (setup's **Let a General
  Manager run your team**), a Claude Code hire that couldn't be fenced (no
  tmux, a pinned desk, or no role) is refused rather than started without it.
- **On Linux:** a role's Claude Code hire that runs in tmux (setup's **Start
  inside tmux**, hires in the background, no terminal window to open, or a hire
  by the General Manager), the General Manager's included, unless it's hired
  at a pinned project's desk or on a floor with a folder of its own.
- **On Windows:** a role's Claude Code hire, only with managed hires turned
  on: a beta, off by default (`"hireManagedWindows": true` in `config.json`).

**Not fenced:** on the Mac with the manager off, a Claude Code hire with no
role, at a pinned desk, or without tmux; on Linux, a Claude Code hire with no
role, at a pinned desk, or outside tmux; on Windows, a hire with no role, and
every hire while managed hires are off; and everywhere, every hire of Codex,
Gemini CLI, OpenCode and Grok. They run with their own settings, as they would
if you'd started them yourself. The hire sheet in setup and the office say so
when you pick one.

**On a Mac with the sandbox on** (Setup's **Start desks in their sandbox**,
which covers every hire, plain hires included), 1.26.0 hires run Claude Code:
a hire of Codex, Gemini CLI, OpenCode or Grok is refused before anything
opens, and they come back in a later release. With the sandbox off, they start as
before. Started yourself, in your own terminal, they work with the office as
they always have.

## Hires in the background, and T3 Code

Two choices, asked once on Start here and kept in setup under Hires and roles
→ Hiring:

- **Agent windows.** Each hire opens in a window of its own (as Smolcorp
  always has), or runs in the background, in a tmux session of its own with no
  window. Watch one any time with **Open a window** in setup's team list, or
  the **⧉ window** key in the office on this computer. The background needs
  tmux, so it isn't offered on Windows. Switching to it closes only windows
  Smolcorp opened for its hires, and says which it left open. A hire's session
  never depends on its window: closing the window, or detaching it, leaves the
  hire running. But the window shows the hire's own pane, so what you type
  there reaches the agent: quitting it (Ctrl-D at an empty prompt, `/exit`)
  ends that hire. If you type in your hires' windows, choose the background
  and open a window from the team list only to watch.
- **T3 Code** ([t3.codes](https://t3.codes)), off by default. Off, Smolcorp
  never looks for it and shows no T3 Code button. On:
  - **Open in T3 Code**, on a hire's row in setup or the **T3 Code** key in
    the office on this computer (never on a phone), opens the hire's worktree
    in a new T3 Code thread, with T3 Code's own agent, separate from your hire.
  - **Hire into T3 Code** (experimental): setup's hire sheet offers **Where
    its agent runs: In T3 Code**. Only you can: the General Manager's ask
    (`smolcorp gm hire … --t3`) is refused. The hire gets its own worktree and branch, its
    brief as the first message of a T3 Code thread, and the same fence as any
    fenced hire, written into its worktree before T3 Code hears of it. On a
    Mac, it runs in T3 Code, outside Smolcorp's sandbox, and Setup lists it as
    **No sandbox**. It has a
    desk in the office and gets the General Manager's mail. T3 Code has no stop,
    so it isn't fired: **Let go**, in setup's team list or on its desk's card,
    removes its thread in T3 Code and keeps its worktree and branch. It works
    only with T3 Code's `t3` v0.1.8. On Windows and Linux it hasn't been tried
    on a real install yet.
  - **Take over in T3 Code** (experimental, the Mac and Linux): on a hire's
    row in setup, it stops the hire's Claude Code in its own tmux session (only
    while it's idle, with nothing typed) and carries on the same session in T3
    Code, in its worktree, with its fence (on a Mac, outside Smolcorp's
    sandbox). **Hand back** brings it home, on a Mac back in its sandbox. Until
    then nobody can fire it. A hire on the API-key account can't be taken over.

## Supported agents

Each agent tells Smolcorp what it's doing through its own hooks, and the
deck presses that agent's own keys:

| Agent | Interrupt | Fresh conversation | Effort and mic |
|---|---|---|---|
| [Claude Code](https://claude.com/claude-code) | Esc | `/clear` | ✓ |
| [Codex](https://github.com/openai/codex) | Esc | `/new` | – |
| [Gemini CLI](https://github.com/google-gemini/gemini-cli) | Esc | `/clear` | – |
| [OpenCode](https://opencode.ai) | Esc, twice | `/new` | – |
| [Grok](https://github.com/xai-org/grok-build) | Ctrl+C | `/new` | – |

The effort chips, the red button and the mic drive Claude Code's own `/effort`
and `/voice`, so they do nothing when another agent is picked. In Grok, ✕ declines with
Ctrl+C, the key Grok uses to cancel a request.

**Codex** asks you to approve new hooks before it runs them: after connecting,
run `/hooks` in Codex once and trust Smolcorp's. Codex runs its hooks in
a background service rather than in your tab, so the deck finds each Codex
session's tab by its project folder.

**OpenCode** 1 and 2 both work. OpenCode 2 runs its plugins in a background
service of its own, so the deck finds each OpenCode session's tab by its
project folder, as it does for Codex; with `opencode --standalone`, they run
in your tab and it's found at once. Either way, run one OpenCode per project
folder for the deck to tell them apart.

## Terminals

Smolcorp follows sessions in any terminal on your Mac, and drives these:

| Terminal | Keys and mic | Needs |
|---|---|---|
| **Terminal** | ✓, also behind other windows and while the Mac is locked | Accessibility |
| **iTerm2** | ✓ | Allow Smolcorp to control iTerm when macOS asks |
| **Ghostty** 1.4 or later | ✓ | Allow Smolcorp to control Ghostty when macOS asks |
| **tmux**, in any terminal | ✓ | nothing |
| **WezTerm** | ✓ | nothing |
| **kitty** | ✓ | `allow_remote_control socket-only` and `listen_on unix:/tmp/kitty` in kitty.conf |

Keys, the mic and typed commands reach the agent without bringing its window
forward, so the phone works while you're in another app, under the screen
saver and with the Mac locked. In iTerm2, Ghostty, tmux, WezTerm and kitty
that needs no Accessibility at all.

- **Ghostty 1.3** can't tell Smolcorp which window a session is in, so its
  desks show what the agent is doing, without the controls. Update to 1.4, or
  run the agent inside tmux.
- **Other terminals** (VS Code, Cursor, Alacritty, Warp): their sessions get a
  desk that shows what they're doing, with no controls. To control one of
  these agents, run it inside tmux.
- **Hiring** opens new hires in Terminal, iTerm2 or Ghostty, as you choose on
  the setup page, and with **Start inside tmux**, in a tmux session of their own.
- **tmux comes with Smolcorp on the Mac**: there's nothing to install.
  Smolcorp uses its own copy, and uses one you installed yourself only if the
  app's copy is missing or can't be used.
