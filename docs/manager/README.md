# The manager

The manager lets a **General Manager** (the GM) run a small team for you. The GM is a Claude Code session that Smolcorp starts. It plans the work, hires one employee per task, checks their proof, and tells you what needs you. You stay the owner: the GM can't push, publish, deploy or use cloud tools, and it never answers a permission prompt.

## Turning it on

It is off until you hire a General Manager, or let one you started yourself in (below). Its switch is **Let a General Manager run your team**, in Settings, under **Hires and roles**, then **General Manager**. While it is off Smolcorp works as it did in 1.23, and every call a General Manager makes is answered "The manager is off. Turn on Let a General Manager run your team in Smolcorp's Settings, under Hires and roles." Your team's events are still noted, so switching it on shows what happened lately.

1. Open Smolcorp's setup page from the menu bar.
2. Press **Hire your General Manager** in Start here. Hiring the GM turns the manager on, and **Hire and fire from the office** too, so you don't need to switch anything on first. (If the hire fails, both go back to how they were.)
3. Switching it off later fires no one.

### A General Manager you start yourself

On a Mac (and on Windows with Smolcorp's own Settings window), you can start a General Manager in Terminal instead of hiring one:

1. In Settings, under **Hires and roles**, then **General Manager**, turn on **Allow a General Manager started by hand**.
2. Run `smolcorp gm login`. It prints a code, and Smolcorp's Settings window shows the same one. Check they match, tick the box, and click **Allow**.
3. If the manager was off, that Allow turns it on too, and the window says so before you click: "This also turns on Let a General Manager run your team." While the records' key can't be read (Smolcorp says so in Settings), the Allow is refused and nothing changes.

On a Mac, start it through Smolcorp's launcher to give its Claude Code a temporary folder of its own: `smolcorp gm login -- smolcorp run claude` (with `--tmux gm` too, if you like). Claude Code then keeps most of its scratch files, background commands' output and pasted images in Smolcorp's support folder, where hires in their sandbox can't look, rather than in the folder every Claude Code session on your Mac shares (unless your Claude Code settings set `CLAUDE_CODE_TMPDIR` themselves); the folder is removed when the session ends, or once Smolcorp is running again. The same goes for any Claude Code session you start with `smolcorp run claude`. Started this way, it also takes images from the office and your phone; started with plain `smolcorp gm login`, it takes words only. A hired General Manager takes them too (see [Images](../office.md#images-mac)).

The Allow leaves **Hire and fire from the office** as it is. With it off, your General Manager can see and brief the team, but `gm hire`, `gm fire` and `gm project` are refused: turn it on in Easy setup, or as **Let the office hire and fire** under **Hires and roles**. Settings says so in the General Manager's box while it's off. If you turn the manager off later, the box with **Allow a General Manager started by hand** says so too, with a button that turns it back on.

## Hiring your GM

On the setup page, under **Start here**, press **Hire your General Manager**. Smolcorp starts a Claude Code session with the GM's rules and tools already loaded (a bundled plugin). The GM never asks you for a token or a key, and you never paste one.

Tell it the goal. It answers with a plan and waits for your OK. After that it chooses who to hire, which role and in what order, and asks you only about what is yours. See the [hiring guide](HIRING-GUIDE.md) for how a hire works.

On a Mac with the sandbox on, the GM keeps its plans in a folder of its own inside your projects folder, `.smolcorp/plans/<its id>`. It can't make a git folder there, but it can move in a folder that holds one, and Smolcorp doesn't check that folder at the GM's next start the way it checks a hire's. So don't run git inside it: read or copy the plans instead.

## What the GM can do

- See the team: who is working, where, and what each one last reported.
- Hire an employee (its own worktree and branch), send it a brief, fire it.
- Send a message to a hire, and read the replies in its inbox.
- Ask Smolcorp to watch a file, a time, or a hire going idle, and be told when it happens.
- Tile the team's windows on a screen (on the Mac).
- Keep notes on each employee.

## What the GM can't do

The GM can't push, publish, deploy, use cloud tools, merge onto a base branch or spend money: the same guard as hires (with its own `smolcorp gm` actions allowed). It never answers a permission prompt (no route does).

**Never, by the app:**
- **Answer a permission prompt.** No tool, command or route does this, for the GM or for anyone it hires. Only you, in the window that asks. If a hire is stuck on a prompt, the GM tells you.
- Turn on spending, pair or unpair a phone, change which hooks are connected, or edit the summaries' key. These are only the setup page's, and a caller with just the setup-key file is refused.

**Also by its instructions:**
- Merge to your main branch, release, spend or delete. The GM is told not to and asks you.
- Type keystrokes into another window. It talks with messages and the status files.
- Pass your approval to a hire as if it were the hire's own.

There is one GM per office, and only you hire or replace it, from Setup: the GM can't hire another GM, and a hire is never the GM. It has its own key, which lets it write to the GM and to the hires you have allowed it to write to, and nothing else.

## Keep a General Manager started by hand running in tmux

A GM you start with `smolcorp gm login` lives as long as its terminal window. To keep it running after you close the window, start it in a tmux session of your own:

```
smolcorp gm login --tmux gm
```

This starts the login in a new detached tmux session called `gm`, in the current folder, on your default tmux server. Nothing is allowed for you: attach to the session to see the code, check it against the one in Smolcorp's window, and click Allow there. If tmux can't read a line in your start file (`~/.tmux.conf`), it says so, and the session is started all the same.

```
smolcorp tmux attach -t gm
```

Detach with your tmux prefix, then `d` (Ctrl-b d unless you changed it): the GM keeps running, and you attach again the same way. To give Claude Code options, put them after `--`: `smolcorp gm login --tmux gm -- claude --model opus`.

`smolcorp tmux` is Smolcorp's own tmux, for your own sessions, and takes tmux's usual words: `smolcorp tmux -L work new-session -A -s gm`, `smolcorp tmux ls`. It only uses tmux's own folder, where Smolcorp keeps the desks out: name a server with `-L`, not with a `-S` path elsewhere. Don't run the tmux inside Smolcorp.app yourself: it's guarded, and stops with "smolcorp guard: no server pid given". See [Smolcorp's own tmux](../keys-and-guard.md#smolcorps-own-tmux). Your own tmux, Homebrew's for example, works too.

## The phone's waiting list

Everything that waits for your answer shows on your phone: a hire's question or permission prompt. The list is read-only: you answer in the hire's own window, never through the GM. When a hire writes `NEEDS-REVIEW:`, your phone gets a "Ready for review" card and a notice. Messages sent to a hire that is at a question, a menu, a half-typed draft or at work are not typed in; they wait, and the GM sees in its outbox any that were given up on.

## More

- [Hiring guide](HIRING-GUIDE.md): a hire's life, what the guard stops and what it doesn't, the optional separate macOS account.
- [Example briefs](examples/): a fix, a review, a docs task.
- [Front desk API](API.md): the routes tools and the GM use.
