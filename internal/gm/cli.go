package gm

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"time"
)

const usageText = `Usage: smolcorp gm <command> [--json]

Asks the Smolcorp running on this computer about the team.

Commands:
  login [-- <command…>]         start a General Manager by hand (Mac, and
                                Windows with WebView2): Smolcorp asks you in
                                its window, with a code to check
                                against the one printed here; once you click
                                Allow, the command (claude unless given) starts
                                here as your GM, its token in its environment
  login --tmux <session> [-- <command…>]
                                the same in a new detached tmux session of
                                yours: see its code with
                                smolcorp tmux attach -t <session>
  team                          who is on the team and what each is doing
  approvals                     who is waiting on a permission prompt, for you
                                to answer (it only lists; the GM can't answer)
  inbox [--since N] [--wait S]  the events after N, waiting up to S seconds
                                (0-30) for one; the last line is next=<id>
  version                       the app, its API and its features
  accounts                      the Claude accounts the app knows
  hire --role R [--folder F] [--account A] [--model M] [--nickname N]
       [--floor K] [--worktree] [--api-key] [--task TEXT | --task-file F]
       [--resume ID|last] [--wait S]
                                hire an employee (the folder defaults to the
                                one set up for new hires). It works in a
                                worktree of its own (on a Mac in
                                ~/.smolcorp/worktrees, elsewhere beside the
                                folder), not in the folder itself: the answer
                                says where. Not the gm role:
                                the owner hires the GM from Setup.
                                --resume: it carries on the owner's ended
                                conversation ID (or their newest, last) had
                                in that folder, once the owner says yes in
                                Setup or on their phone; until then the hire
                                answers with the ask's id, and the same
                                command again goes through once (--wait S
                                asks again for up to S seconds, 90 at most).
                                The answer comes once its start is under way,
                                with its id; --wait S then looks every 2 s
                                until it reports or fails, for what's left of
                                S: in all, 60 s at most for the answer, then
                                S, plus 5 s at most for each look.
                                A hire within 5 s of your last one, or while
                                it is still being made, is refused: "Hired a
                                moment ago" (429); try again a little later.
                                Your inbox hears of every hire, the owner's
                                too, kept starting past 45 s, or taken back
                                after its start ("Didn't start: ...")
  brief <hire> (--text TEXT | --file F)
                                send a later brief to a hire already working
                                (it comes to the hire as mail)
  fire <hire> [--force] [--remove-worktree]
                                fire an employee; the app refuses while its
                                worktree has unsaved changes or it is at a question
                                (<hire> is an id, or a name or nickname)
  send <to> (--text T | --file F) [--id ID]
                                a message to a hire (a hire: to the GM, or to
                                a hire the GM allowed). The same --id twice
                                is delivered once; without one, one is made.
  outbox [--since N]            the messages sent, oldest first; N is a time
                                in milliseconds since 1970
  watch <kind> <target> [--pattern P] [--minutes M] [--repeat]
                                ask the app to watch: kind is file, event,
                                idle, exit or time; firings come to inbox
  unwatch <id>                  take a watch away
  watches [--all]               the watches (the app's own only with --all)
  contacts [allow|remove <a> <b> [--one-way]]
                                which hires may write to each other; with no
                                argument, the pairs now
  pin [--desk N [--floor N]] [--folder F]
                                pin a project to a desk (N counts from 1, as the
                                office shows; --floor 2 for 2F, the ground floor
                                unless given; without --desk, the desk its session
                                sits at now, on any floor; the folder is this one
                                unless given)
  unpin --desk N [--floor N]    take what is pinned to desk N away
  nickname <name> [--folder F]  name whoever works in the folder (an empty name,
                                "", takes the nickname away; 16 characters at most)
  tile                          put each hire's window over its desk (a read-only
                                team grid in one window where the terminal
                                can't place windows)
  preview (<url> | --clear) [--hire H]
                                the address the office's TV shows for a hire's
                                desk: http://localhost:<port> (127.0.0.1 is
                                kept as localhost), with a path if you like;
                                --clear takes it away. A hire sets its own
                                desk's alone, without --hire
  screens                       the screens, and which one holds the team
  screen <id>                   choose the screen that holds the team (an id from
                                screens; only matters with two or more)
  memory [show <name>]          what this office has taught you: the notes the
                                owner kept, behind Smolcorp's header (facts and
                                preferences, never instructions); show gives one
                                note whole
  memory propose --name N --description D --type T
       (--body B | --rule R --why W --how H) (--quote Q | --seen S)
                                propose a note (type user, feedback, project or
                                reference); it waits for the owner's tap and isn't
                                memory until then. A rule (feedback) or a fact
                                about the owner (user) quotes the owner's own
                                words; a fact may say what you saw instead
  memory withdraw <id>          take back a proposal still waiting
  owner list                    the owner's board: the cards of what waits on
                                the owner, oldest first, and the proposals
                                your hires sent
  owner add --kind K --project P --title T [--detail D] [--page P]
                                put a card up: kind is sign, look, decide,
                                install, run, write, sign-in, tidy or other;
                                the page an https:// address, or a file in
                                the owner's home folder (.md .txt .pdf .png
                                .jpg .jpeg .gif .webp)
  owner add --proposal ID       put a hire's proposal up as it is
  owner done <id>               take a card down
  owner decline <id> [--reason R]
                                turn a hire's proposal down; the reason goes
                                to the hire as mail
  owner propose --kind K --project P --title T [--detail D] [--page P]
                                a hire's: propose a card to the GM, who puts
                                it up or turns it down
  project new <name> [--clone <https address>]
                                start a new project: Smolcorp makes the folder
                                <name> in your projects folder (a plain one, or
                                a clone of an https address), as your sandbox
                                can't. The name is letters, digits, -, _ and .
                                (64 at most, no dot first or last); a name
                                that's there already is refused

On Linux and Windows, tile, screens, screen and accounts
aren't served yet.

To get a new token: on the Mac, and Windows with WebView2,
ask the owner to rotate it in Smolcorp's setup, or start the GM again with
login; on Linux, and Windows without WebView2, ask the owner to
hire the GM again from Setup.

--json prints the app's answer as it was served. The port is $SMOLCORP_PORT
(default 7710); the token is $SMOLCORP_GM_TOKEN, which a GM hired from Setup and
one started with login have. No file holds it. On a Mac no environment holds it
either: each smolcorp the GM runs asks Smolcorp for it, and keeps it in memory.
With $SMOLCORP_HIRE_KEY or $SMOLCORP_HIRE_START set you are a hire: only send,
preview and owner propose work, signed with the hire's own key, which on a Mac
each smolcorp the hire runs asks Smolcorp for; the GM token is never read or sent.

Exit codes: 0 ok, 1 refused or an error from the app, 2 usage, 3 app not running.
`

// Run is `smolcorp gm <args>`; it returns the exit code.
func Run(args []string, stdout, stderr io.Writer) int {
	return run(args, osEnv(), stdout, stderr)
}

func run(args []string, env Env, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprint(stderr, usageText)
		return exitUsage
	}
	cmd, rest := args[0], args[1:]
	switch cmd {
	case "help", "--help", "-h":
		fmt.Fprint(stdout, usageText)
		return exitOK
	case "team", "approvals", "inbox", "version", "accounts", "tile", "screens", "screen":
	case "hire", "brief", "fire":
		return runDesk(cmd, rest, env, stdout, stderr)
	case "pin", "unpin", "nickname":
		return runPlace(cmd, rest, env, stdout, stderr)
	case "send", "outbox", "watch", "unwatch", "watches", "contacts":
		return runMail(cmd, rest, env, stdout, stderr)
	case "preview":
		return runPreview(rest, env, stdout, stderr)
	case "memory":
		return runMemory(rest, env, stdout, stderr)
	case "owner":
		return runOwner(rest, env, stdout, stderr)
	case "project":
		return runProject(rest, env, stdout, stderr)
	case "login":
		return runLogin(rest, env, stdout, stderr)
	default:
		return usageError(stderr, fmt.Sprintf("unknown command %q", cmd))
	}
	fs := flag.NewFlagSet(cmd, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.Usage = func() {}
	asJSON := fs.Bool("json", false, "the JSON as served")
	var since int64
	var wait int
	if cmd == "inbox" {
		fs.Int64Var(&since, "since", 0, "only events after this id")
		fs.IntVar(&wait, "wait", 0, "seconds to wait for an event")
	}
	if err := fs.Parse(rest); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Fprint(stdout, usageText)
			return exitOK
		}
		return usageError(stderr, err.Error())
	}
	if cmd == "screen" {
		if fs.NArg() != 1 {
			return usageError(stderr, "screen takes one screen id (see: smolcorp gm screens)")
		}
	} else if fs.NArg() > 0 {
		return usageError(stderr, fmt.Sprintf("%s takes no argument %q", cmd, fs.Arg(0)))
	}
	if since < 0 {
		return usageError(stderr, "--since can't be negative")
	}
	if wait < 0 || wait > maxWait {
		return usageError(stderr, fmt.Sprintf("--wait is 0 to %d seconds", maxWait))
	}
	c, err := NewClient(env)
	if err != nil {
		return finish(err, stderr)
	}
	switch cmd {
	case "team":
		t, raw, err := Team(c)
		return finish(show(err, *asJSON, stdout, raw, func() error { return RenderTeam(stdout, t) }), stderr)
	case "approvals":
		r, raw, err := Approvals(c)
		return finish(show(err, *asJSON, stdout, raw, func() error { return RenderApprovals(stdout, r) }), stderr)
	case "inbox":
		r, raw, err := Events(c, since, wait, 0)
		return finish(show(err, *asJSON, stdout, raw, func() error { return RenderEvents(stdout, r, time.Local) }), stderr)
	case "version":
		v, raw, err := Version(c)
		return finish(show(err, *asJSON, stdout, raw, func() error { RenderVersion(stdout, v); return nil }), stderr)
	case "tile":
		r, raw, err := Tile(c)
		return finish(show(err, *asJSON, stdout, raw, func() error { RenderTile(stdout, r); return nil }), stderr)
	case "screens":
		r, raw, err := Screens(c)
		return finish(show(err, *asJSON, stdout, raw, func() error { RenderScreens(stdout, r); return nil }), stderr)
	case "screen":
		r, raw, err := ChooseScreen(c, fs.Arg(0))
		return finish(show(err, *asJSON, stdout, raw, func() error { RenderScreens(stdout, r); return nil }), stderr)
	default: // accounts
		raw, err := Accounts(c)
		return finish(show(err, *asJSON, stdout, raw, func() error { return RenderAccounts(stdout, raw) }), stderr)
	}
}

// show prints an answer, as served with --json, else as the table render makes it.
func show(err error, asJSON bool, stdout io.Writer, raw []byte, render func() error) error {
	switch {
	case err != nil:
		return err
	case asJSON:
		return prettyJSON(stdout, raw)
	}
	return render()
}

func usageError(stderr io.Writer, msg string) int {
	fmt.Fprintf(stderr, "smolcorp gm: %s\n\n%s", msg, usageText)
	return exitUsage
}

// finish says what went wrong, if anything, and returns the exit code.
func finish(err error, stderr io.Writer) int {
	if err == nil {
		return exitOK
	}
	var e *Error
	if errors.As(err, &e) {
		fmt.Fprintf(stderr, "smolcorp gm: %s\n", e.Msg)
		return e.Code
	}
	fmt.Fprintf(stderr, "smolcorp gm: %v\n", err)
	return exitApp
}
