# Hiring guide

How a hire works, what keeps it in bounds, and where those limits end.

## A hire's life

**A new project.** On a Mac, the GM's sandbox only reads your projects folder, so it can't make a folder or clone a repository there. It asks Smolcorp instead: `smolcorp gm project new <name>` makes the folder `<name>` in your projects folder, and `--clone <https address>` clones a repository into it. Smolcorp checks the name (letters, digits, `-`, `_` and `.`, no path) and never replaces or follows anything already at that name. A clone runs over https alone and runs no hooks, the repository's included. It's made in a folder of Smolcorp's own that, on a Mac, no hire and not the GM can write, so neither can slip a hook or a setting into it while it runs. Only when the clone is done does Smolcorp move it into your projects folder, in one step; if something appeared at the name meanwhile, it moves nothing and says so. That one step can't cross from one disk to another, so a clone is refused when your projects folder is on another disk than Smolcorp's own folder: clone it there yourself. Smolcorp says so at once, before git runs (on Windows, once the clone is done). A new plain folder isn't a git repository: it's a project of its own, and the office lists it as one. Smolcorp writes a line about it in the office's event log ("The General Manager made the project folder …"). No page shows those lines yet: the GM reads them with `smolcorp gm inbox`, so ask it what it made. It's off while hiring is off.

1. **Hire.** The GM (or you, from the setup page) picks a role and a folder. Smolcorp makes a **git worktree** and a branch for it, so no two hires share a folder, and gives it its own port range. On a Mac, its sandbox lets it commit only to its own branches: that one, and any new one it makes under its own `hire/<id>/`. Other branches, tags and `git stash` aren't open to it. For another branch or a tag it asks the GM, and the GM asks you.
2. **Start.** The hire is Claude Code running in **tmux** on Smolcorp's own tmux server, so it survives the app closing. Smolcorp checks the session really started (an agent in that folder, its prompt on screen) and undoes the hire if not.
3. **Brief.** The hire starts with a `BRIEF.md`: the job, what "done" means, the proof wanted, what is off-limits. Write it in plain words and give it numbers to check (see the [examples](examples/)). Never put a key, token or password in a brief or a message.
4. **Work and report.** The hire keeps a `STATUS.md`: its plan at the top, then one dated line per step with its proof. Lines that start with a marker mean something:
   - `NEEDS-REVIEW:` the work is ready, or only you can decide something. Carry on with the best default meanwhile.
   - `BLOCKED:` it can't go on; it says what would unblock it.
   - `STOP` the work stops; the GM reads why and decides or asks you.
   - `DONE:` as the last line, with a one-line summary.
5. **Review.** A different hire, who gets the code and not the builder's conclusion, reviews it. Nothing merges without its PASS.
6. **Fire and recap.** The GM checks the proof, asks the hire to stop its servers, then fires it. Smolcorp refuses to fire a hire whose worktree has changes nobody committed, who is busy, or whose window shows a question or a menu, and says why. `force` overrides the uncommitted-changes and busy refusals, never a question or a menu. On a Mac, once the hire's session has ended, a fire also ends every program it still runs in its sandbox, a dev server included, before the repository's objects are checked or anything is removed; if one can't be ended, the fire is refused: the objects aren't checked and nothing is removed. A fired hire leaves a recap in `recaps/<id>.md`: who, task, folder, branch, when, cost, and its last status.

## What stops a hire

A managed Claude hire starts with its own settings file, merged on top of your account's. It holds two things. Which hires are managed differs by platform, and hires of Codex, Gemini CLI, OpenCode and Grok never are: see [The fence, and who gets it](../team.md#the-fence-and-who-gets-it). On a Mac with the sandbox on, 1.26.0 doesn't start those four at all: they come back in a later release.

**Deny rules** (Claude Code's own permission rules, which win over any allow):
- push, deploy and publish commands (`git push`, `vercel deploy`, `npm publish` and the like);
- reading or writing `.env*` files anywhere;
- editing any Claude settings file, and the app's own files: the hire guard's rules, the registry and the outbox. Edit and Write are also denied in every hire's folder by file type (`*.json`, `*.sh`, `*.jsonl`, `*.log`, `settings*`), not by name, so this covers hires started later too;
- reading the app's named files, the token files, Claude's session transcripts and `.env*` files (Read is denied only for these).

`STATUS.md` (a `.md` file) stays writable, as the hire must be able to write it.

In setup's **Guard** you can switch a group of commands off (deploy, say). That drops it from the guard **and** from these deny rules: you allowed it, so Smolcorp no longer blocks it for a hire. Off means allowed, for the guard and the deny rules alike: nothing else stands in the way of that group. Setup says so on every group that is off ("Off: hires will be able to deploy…"), and every group is on until you switch it. Switch the group back on and both come back.

**The guard**, a hook that looks at every tool call before it runs (`smolcorp guard`). It reads shell commands, including inside `sh -c`, `env`, `sudo`, `xargs`, brace expansion and `$'…'` quoting, and refuses push, deploy, publish, cloud and remote-login commands (of `gh release`, only what writes: `list`, `view` and `download` run), `tmux send-keys`, `kill-*` and `run-shell`, `osascript`, `security`, stored-credential commands, any command naming `disableAllHooks` or `api-key-helper`, any mention of the GM token, and starting Claude Code again (`claude`, `npx @anthropic-ai/claude-code` and the like), because a second Claude Code wouldn't carry the hire's fence. That last one is always on: the guard editor can't switch it off, and the GM's profile has it too. It also refuses the GM's actions in `smolcorp gm` (hire, fire, brief, tile, watch, unwatch, screen), but not the ones a hire needs, such as send and inbox. The GM itself runs under its own guard profile (`smolcorp guard --profile gm`): the same rules, except that its own `smolcorp gm` actions are allowed. The guard also reads what git would run from the command itself, whichever groups are on: config set in it (`-c`, `--config-env`, `GIT_CONFIG_…`) only for keys that run nothing (`user.*`, `color.*`, `advice.*` and a few more), git's editor, pager and ssh variables (`GIT_EDITOR`, `EDITOR`, `PAGER`, `GIT_SSH_COMMAND` and the like) only as `true`, `:` or `cat`, a `git config` that stores a command, and the options that take one (`grep -O`, `--upload-pack`, `difftool -x`, `bisect run`, `submodule foreach`). Two more groups hold hires and the GM, never your own terminal. **Merge** refuses work landing on a base branch (`main`, `master`, `release/*` and the repository's default, what its remote's `HEAD` names): a `git merge`, `pull`, `rebase` or `subtree merge` while on one, a rebase that moves one (`git rebase origin/x main`), and any command that makes, moves, renames or deletes one or its remote-tracking branch by name (`branch`, `checkout -b`, `switch -c`, `update-ref`, `worktree add -b`, a fetch refspec, `refs/remotes/origin/main`), or that would make a missing one from the remote's (`git switch release/9` with no local `release/9`). It fails closed: on a base branch it lets through only the git commands it knows leave the branch alone (a commit, cherry-pick, revert or reset made there among them), and anywhere it refuses an option it doesn't know, `fast-import`, `git replace`, a mirror remote, a remote's push URL or a new default, a `git config` that writes an alias or a remote's fetch refspec, a fetch in a repository whose config fetches into local branches, and any command but a reader (`cat`, `ls`, `grep`, `diff` and the like) that names a path inside `.git`. It reads the branch from the folder the command runs in, so it refuses one it can't place: after a `cd`, with `-C` or `GIT_DIR`, beside a `git checkout`, inside `sh -c`, on a detached `HEAD` or in a reftable repository. It reads the repository's default branch only for a git command run alone from the repository's own folder, so elsewhere it treats a branch a command makes, moves or deletes by name as the default, and its refusal says to run the command there, without `-C`, `cd`, `GIT_DIR` or a wrapper. **Spend** is a short list of commands that cost money (Stripe in live mode, creating a server at DigitalOcean, Hetzner, Linode, Vultr or Scaleway, `openai api`): the guard refuses them. A guard file from before 1.26 gets both groups; name one with `"on": false` in it to switch it off. If the guard can't read a command, it refuses it. If its rules file is broken, it refuses every shell command. If the guard program is missing from the app, a hire is not started at all.

A hire also can't switch the hook off: the settings that set it are the app's, and editing them is denied.

## What doesn't stop a hire

These are known and **not fixed**. The rules are a fence against mistakes and a clumsy agent, not against one set on getting out.

- A script the hire writes and then runs.
- Commands built from variables, or run through `python -c`, `node -e`, `perl`, `awk` and the like.
- Git aliases, and commands git runs (an editor, a pager, `core.fsmonitor`), already stored in config before the command (the guard refuses them set in the command itself or written with `git config`), and `xargs` when the command arrives on stdin.
- Files written under `.git/` (refs, `packed-refs`, config, hooks) by the Write and Edit tools or by a script the hire writes and runs, on Windows and Linux, and on a Mac with the sandbox off. The guard reads shell commands only: it refuses one that writes there, but not these. On a Mac, a hire's sandbox holds them: the repository's config, hooks and `packed-refs`, and every branch, tag and other ref but the hire's own branches and the remote-tracking ones other than `origin/HEAD`. What it leaves open there, git's objects and git-lfs's files, is in the 1.26.0 release notes' **Known limits**.
- A merge raced against a checkout: two calls at the same moment, one switching to `main` while the other merges. The guard reads the branch just before each call.
- Wrapped `yarn`, `bun` or `pnpm` with some global options, and `yarn workspace`.
- A glob into the app's folder after a `cd`, such as `cd ~/Library/... && cat *`.
- Reading the GM's environment, where its token is on Windows and Linux, by any way other than `ps` (a script, another language; the hire runs as you). The guard refuses `ps` that shows it.
- A program that starts Claude Code itself (a Python `subprocess`, a script, `node -e`), or one named through a variable or `$(which claude)`: the guard refuses a nested `claude` typed as a command, but not one started from inside another program, and that one has no fence.
- The guard only covers Claude. Other agents get no guard.
- A refusal from auto mode only shows up when auto mode makes one (`PermissionDenied`).

Everything runs as **you**. A hire that gets past these has your files, your keys and your accounts. If that is more than you want to risk, build the wall below.

## The optional wall: a separate macOS account

For work you don't fully trust (a client's code, a long unattended run), run the hires as a different user. Then a bypass finds little of yours to read. Smolcorp doesn't do this for you; here are the steps.

Smolcorp's own hires still start as you, in a folder inside your home (the front desk refuses a folder outside it). This wall is for sessions you start yourself in the other account, and the GM can't hire into it.

1. **Make the account.** System Settings → Users & Groups → Add User. A **Standard** account, not Administrator, with a name like `hires`.
2. **Give it only what it needs.** Sign in once and set up Claude Code there with its **own** login, ideally a separate plan or an API key with a spending limit. Don't copy your own `~/.claude` over.
3. **Share the project, not your home.** Put the repositories the hires work on in a folder both accounts can reach, such as `/Users/Shared/hires`, and give `hires` write access to only that. You make the worktrees there by hand. Keep your own keys, `.env` files and SSH keys out of it.
4. **No push rights.** Don't give the `hires` account your Git credentials or SSH keys. Pushing stays yours, from your own account, after you've read the diff.
5. **Start the sessions in that account.** Use fast user switching, or start tmux and Claude Code in `hires` over a local SSH session (System Settings → General → Sharing → Remote Login, limited to that user). Keep the GM and the app in your own account.
6. **Close your home folder.** In your own account, run `chmod 700 /Users/<you>`. A Standard user then can't list or read your home.
7. **Check the wall.** As `hires`, try `ls /Users/<you>` and `cat /Users/<you>/Projects/<any file>`. Both should say "Permission denied".

The cost: setting it up takes time and two Claude logins. The gain: the bypasses above matter much less, because there is little of yours to find. Files you made readable to others, and anything outside your home, are still open.
