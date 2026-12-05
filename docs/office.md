# The office, your way

Desks, profiles, buttons, and everything about the office: its floors, styles, outfits and how to arrange the room. Back to the [README](../README.md).

## Make it yours

The setup page also has:

- **Pinned desks.** There is one desk for each running session. In the
  office, drag a running session onto a desk to keep that project there;
  desks you don't pin go to the next session that starts. Pins work on every
  floor: drag someone to another desk upstairs and their project keeps that
  desk on that floor, and its sessions go up there unless you've put them
  on another floor or a rule for their folder says otherwise. A pinned desk
  nobody of its project is at stays empty, with the project's name on it.
  Under *Your team*, the setup page lists every pinned desk, on every floor,
  each with **Unpin** to give it back. The General Manager can unpin too.
- **Profiles.** Save your office and your buttons under a name, and switch
  between them in a click: one for the couch, one for the desk. Default is
  always the standard office. Export a profile to back it up or share it.
  Before an imported profile is added, the setup page lists everything its
  buttons would type or press.
- **Office.** Its style, [arranging the room](#the-office), its look and its
  life, your team, the dress code, and **Your buttons**: each types a command,
  such as `/compact`, or presses a key, such as Shift+Tab to switch Claude
  Code's mode, from the keys a held desk brings out. A button can wait until
  the agent isn't busy, ask for a second tap, or be for some agents only. A
  live preview of your phone sits beside it.
- **Logo.** The Smolcorp hire or the original six keys, in the menu bar, on the
  setup page and on your phone's Home Screen. A phone picks up a new logo the
  next time you add the deck to its Home Screen.
- **More:** [Tell other tools](extras.md#tell-other-tools), for sending what your agents
  do to Home Assistant or another tool of yours.

<p align="center">
  <img src="layout.png" alt="Profiles and the Office on the setup page: its styles, Arrange the room, and its look, beside a live preview of the phone" width="720">
</p>

Open the setup page any time from the menu bar (**Settings…** on a Mac, **Open
Setup…** in the tray on Windows and Linux), or by opening Smolcorp again from
Applications. A bookmark of the page won't open it: the menu opens it with a
link that works once: for five minutes on a Mac, one minute on Windows and
Linux.

On a Mac, the office's corner key is **⚙︎ Settings**, and setup's General →
Window has **Keep the office on top of other windows** and, below it,
**Shortcut to show and hide the office**, ⌥⌘O until you change it: click it and press the
keys you want, with ⌘, ⌥ or ⌃. It works at once, from any app, and needs no
permission. **Reset to default** brings back ⌥⌘O and **Off** turns it off.
The keys are shown as your keyboard prints them: on a French AZERTY Mac, ⌥⌘A
is ⌥⌘A. Smolcorp won't take the Mac's own keys, by what they type on your
keyboard: ⌘Tab, ⌘Space, ⌘Q, ⇧⌘Q, ⌃⌘Q, ⌘W, ⌘H, ⌘M, ⌘, and the editing and file
keys every app has (⌘C, ⌘V, ⌘X, ⌘Z, ⇧⌘Z, ⌘A, ⌘S, ⌘F, ⌘T, ⌘N, ⌘P, ⌘O). It also
won't take keys macOS has switched on in Keyboard Shortcuts, or keys macOS
won't let it hold. It can't see other apps' own shortcuts, so keys with ⌘ and
neither ⌥ nor ⌃ get a warning: an app of yours may use them, and it won't get
them while Smolcorp holds them. If the keys you chose can't be held any more,
the setting says so. A test copy holds no shortcut at all, and says so; it
never brings its office forward. On Windows and Linux the setting is kept but does
nothing: use **Show Office** in the tray. **Let features press
keys in other apps** (Mac) is off until you turn it on and name the apps it may
use.

## The office

<p align="center">
  <img src="office.png" alt="The office: nine agents at their desks, dressed for their models from a T-shirt to a suit, one waving for attention as the room's edge glows, interns round a desk, a dog lying by the web-app desk, an arcade machine in the lounge, and the big red button in the corridor" width="800">
</p>

Your sessions are people in a little pixel-art office. Each session is a
desk, numbered as on the setup page, and the person at it acts out what their
session is doing:

| Session | In the office |
|---|---|
| Working | Typing, the screen lit, dots rising from it |
| Waiting on you | Standing up and waving, with a blinking **!**. Kept waiting more than five minutes, they get agitated: hopping, a red **!**, steam from the ears |
| Done, unread | Leaning back with a coffee and a ✓ |
| Idle | Off to the coffee machine, the window, the water cooler, the couch or a game of ping-pong |
| Error | Head in hands, smoke from the screen. A rate limit has them waiting under the clock instead. |
| A new session, an ended one | Someone walks in through the door, or out of it |

There's more to see while they work:

- **Under each desk**, the project's name and what its agent is doing, such as
  *Editing Settings.swift* or *Waiting for you: Bash*.
- **On the monitor**, how long the turn has run. After ten minutes, the agent
  starts to sweat.
- **What they're working with.** Reading files, they leaf through papers; a
  command turns the screen terminal-green; the web spins a globe on the desk;
  a to-do list sends them to the whiteboard. Compacting the conversation, they
  feed it into a shredder.
- **Interns**, one for each of Claude Code's subagents, gather round the desk
  while they work: up to four, then a "+n".
- **What they wear** is the size of their model, the bigger the smarter: small
  models such as Haiku, GPT mini or Gemini Flash-Lite dress casual, in a
  T-shirt and jeans; medium ones such as Sonnet wear a shirt; large ones such
  as Opus or Gemini Pro a jacket; and the top ones, such as Fable, a suit and
  tie. Interns dress for their own model. While an agent's model isn't known,
  as for most agents but Claude Code, it wears its agent's colour.
- **Coffee at the desk** is Claude Code's effort: a stack of mugs by the
  monitor, one for low up to four, swaying, for extra high, and at max a
  steaming moka pot, with steam coming off the agent. Press ☢ Max, and the
  agent runs to the big red button in the corridor and slams it.
- **The mic** works for a desk in tmux with no window open, too. On a Mac with
  dictation on in setup, hold it, speak and let go: what you said is pasted
  into that desk's prompt, without Return, and never while the desk is asking
  you something. Claude Code keeps its own voice key unless setup says Claude
  Code too, or its clean-up is on.
- When few sessions are running, the office's own staff hang around the lounge.

**Furnish it your way** under *Office* on the setup page:

- **A style** furnishes the whole office in one go: Classic, Campsite, Royal
  court, Space station, Pirate cove, Arctic base, Dragon's lair, Gamer den,
  Startup garage, Fitness floor, Jungle, Neon city, Submarine, Lo-fi café, Wild
  West saloon, Zen garden or Treehouse. Most bring a pet of their own: a
  fox at the Campsite, a corgi at the Royal court, a robot dog on the Space
  station, a parrot in the Pirate cove, a penguin at the Arctic base, an owl in
  the Dragon's lair, a hamster in a ball in the Gamer den, a monkey in the
  Jungle, a hover drone in Neon city, a cat in the Submarine and the Lo-fi café,
  a tumbleweed in the saloon, a snail in the Zen garden and a red panda in the
  Treehouse. Switch it from your phone too: tap the key in the room's top-left
  corner and pick one. **Yours** is the office as you furnish it below, and
  changing anything there but the pets takes you back to it. Your team, the
  daylight, the seasons and the sound stay as you set them, and so do the pets
  you pick, in place of the style's own. Four styles also put the whole office
  in costume, with nine outfits each: the Castle great hall (a royal court),
  Mount Olympus (the Greek gods), the Zoo (animal onesies) and the Ant colony.
  You can pick any of those outfits for someone on your team, too.
- **The floor** in wood, tiles, concrete or carpet, and more, and **the walls**
  in slate, sage, clay or cream, and more.
- **In the room editor** (below): the mic you talk into, from a microphone to a
  megaphone, what hangs on the back wall, a window, a whiteboard, a pinboard,
  a poster and dozens more, with the to-do lists going up on the first
  whiteboard, the lounge's own floor and wall, and its corner piece, one of
  the lounge's pieces, each picked from its picture: an arcade
  machine, a vending machine, a foosball table, a fish tank, a bookcase and a
  beanbag, a dragon asleep on its gold, pinball, a jukebox, a pool table, a
  piano, a drum kit, a telescope, jellyfish, a bonsai, a jungle, a coffee bar,
  servers, a 3D printer, a punching bag, a treadmill, a hot tub, a ball pit or a
  campfire. Idle agents and staff go and play, grab a snack, or sit by the fire,
  and the pets join in.
- **Where everyone works:** at a desk, or a standing desk, a gaming desk, a
  tent, a cardboard box, a beanbag, an igloo, a camper van, a spaceship, a
  pirate ship, a throne or a greenhouse. Each project can have its own on its
  team card, and it goes with them when they swap desks.
- **Daylight** that follows the clock, with night falling at 8 pm, or always day.
- **Seasons in the windows:** snow in winter, with lights strung along the wall
  through December, falling leaves in autumn, blossom in spring, birds in summer.
- **Up to three pets:** a cat that naps on the couch, a dog that follows
  people about, a lizard that basks on the wall, a monkey that climbs on things
  and steals cups, or a llama, a penguin, a parrot, an owl, a capybara, a red
  panda, a corgi, a hamster in a ball, a robot dog, a bat, a snail, a fox, an
  axolotl, a black cat, a goat, a raven, a little ghost, a spider on a thread, a
  reindeer, a little snowman, a snow hare, a little cupid, lovebirds, a hover
  drone or a tumbleweed. Pick them in any style, and they take the place of its
  own.
- **In the air:** nothing, snow, floating hearts, a dragon dance or confetti,
  and **in the windows**, fireworks at night.
- **The seasons' pieces**, each its own choice in the room editor: Halloween,
  Christmas, winter, Saint Valentine, Lunar New Year, New Year's Eve and a
  sport season, a basketball court and a broadcast set, with outfits to match.
- **Sound:** off, quiet or normal, in the style of an old games console, and
  mostly silence: a burst of typing as an agent gets to work, the door, the
  coffee machine, a ping-pong rally, the red button's siren, a hire, a firing,
  the pets, the wind in winter, and now and then the lounge's piece while
  someone's at it. The one sound that asks for you is the reminder after five
  minutes of waiting. It starts with your first tap, as browsers require.
  Under it, softly, real keyboards while agents work, each at its own pace, and
  a muffled chat at a desk while a message is taken there; turn that off under
  *Typing and chatter*. The recordings are public domain (CC0), from Freesound.
- **The desks** in wood, walnut, white or black, and **the chairs** in teal,
  black, red, grey or green.
- **Office staff:** a few, none, or lots of them in the lounge.
- **A calm office**, under *Life*: nobody wanders off, the staff and pets stay
  put and nothing drifts by the windows, so the office moves only for the work,
  and draws less often, for less power. Agents still work, type, come and go.
- **A lite office on your phone**, on by default: it goes as a calm office
  does, at 30 frames a second, so the phone stays cool. It's that phone's own
  choice, and changes nothing on your other screens. To turn it off, tap the
  paint roller in the room's corner, then the switch at the foot of *Office
  style*.
- **A jukebox that plays your music**, once you turn it on under *Getting
  started*: tap any jukebox in the office to play or pause whatever this
  computer is playing, Spotify, Apple Music or a video in your browser. It
  lights up while Spotify or Apple Music plays; macOS asks once whether
  Smolcorp may ask them. Hold a jukebox for its controls: back, play or
  pause, next, and a bar for this computer's volume.

**Arrange the room** puts everything where you want it. Click **Arrange the
room…** under *Office*, and the office fills the window: click a piece to pick
it and drag it anywhere, or nudge it with the arrow keys. The lounge's pieces,
the couch, the ping-pong table, the plant, the coffee counter, the red button
and the mic grow by the handle on their corner: small, medium or large. Pick a
desk to make it what you like, a tent, a beanbag or a cardboard box, whoever
sits at it; a project's own choice on its team card still comes first.

**The drawer** beside the room holds whatever isn't in it: desks and furniture
put away, any piece the lounge can hold, up to twelve and the same one more
than once, and everything the back wall can hang, up to twelve, wherever you
slide them along it. Drag a piece into the room, or click it to put it where
it fits. To put one away, drag it onto the trash that shows below the room
while you carry it, or back to the drawer. A session whose
desk is put away waits in line along the back wall. **Start empty** leaves the
floor, the walls, the door, the mic and the red button; **Back to standard**
puts everything back; **Undo** and **Redo** (⌘Z, ⇧⌘Z) step through your
changes. The room on its side and upright are arranged on their own, and
**Copy from upright** or **Copy from sideways** starts one from the other.
Pick a floor at the top to arrange it instead: each floor upstairs keeps its
own arrangement, its desks, its furniture and its chill area, in the style
the floor has. The red button and the mic stay on the ground floor, and the
door and the elevator are where they are downstairs.
People walk round whatever is in their way, and a desk nobody can get to from
the door is outlined in red. Your phone follows as you go.

**Your team**, under the furnishing, has a card for each of your projects:
choose its agent's skin, hair and hairstyle, something extra (glasses,
sunglasses, headphones, a cap, a beanie, a beard, a moustache or a bow), an
outfit and its colour, what's on their desk, where they work, and a nickname
for their desk's label. Anything left on Auto stays as the office picks it, and clothes on Auto
follow the model.

**The dress code**, under the team, chooses the outfit and colour for each size
of model, and for each agent while its model isn't known. Add your own rules
for models the office doesn't know, such as "a model whose name contains
`qwen-max` is large". Thirteen outfits to choose from, there and on the team
cards, from a T-shirt to a lab coat, overalls or a Hawaiian shirt.

It's all kept with the layout, so each profile can have an office of its own.

**On your phone**, the office is the deck: see [On your phone](phone.md#on-your-phone).
Two more things work there:

| In the office | What it does |
|---|---|
| An agent's desk, held, then dragged | Picks the agent up, chair and all. Let go over another desk on the same floor and the two swap. They stay that way: each project is pinned to its new desk, on that floor; the setup page's *Pinned desks* undoes it. Works on every floor. |
| A desk, held | With hiring and firing on, also **YOU'RE FIRED**, or the roles to hire on any free desk (see below). |

**Hire and fire**, once you turn on **Let the office hire and fire** on the
setup page (it's off until you do):

- **Hold an agent's desk**, and a red **YOU'RE FIRED** comes out above its
  chips. Tap it, confirm, and its work stops and its Terminal tab closes. The
  agent packs a box and walks out. Claude Code keeps the conversation, so
  `claude --resume` can bring it back.
- **Hold any free desk**, and the roles come out along the foot of the room:
  **Anyone**, then each role with its badge. Tap one, and a new Terminal
  window opens in the folder you chose on the setup page. Anyone is a regular hire, with the agent you chose; a role
  starts its own agent, at its model and effort, on its instructions. The new
  hire walks in through the door with a coffee or a box, and sits at the desk
  you held. It stays there after a refresh, `/clear` and a restart; a desk
  that's taken can't be hired onto. On a pinned project's empty desk, the hire
  starts in that project instead. On a Mac with the sandbox on, the office
  first asks which project in that folder the hire is for, and the hire works
  in a worktree of its own of that project, on a branch of its own (in a
  folder that holds no repository, it works in the folder itself).
- **Comings and goings**, on the setup page: as above, with the coffee, the box
  and the packing up, or **Plain**, where people just walk in and out.

**Hire by role.** A role is a name, an agent, a model, an effort, a badge and
instructions, set under *Roles* on the setup page. Thirty-five come with
Smolcorp, each reporting what it finds, and none pushing, publishing or sending
anything unless you tell it to:

- **Reviewer** (glasses and a red pen): reviews the changes you point it to,
  most serious problems first.
- **Tester** (a clipboard): runs the tests you pick and explains each failure.
- **Bug hunter** (a magnifying glass, dressed as a detective): looks for bugs
  where you point it, with how to reproduce each one.
- **Docs writer** (a quill and notebook, dressed as a librarian): checks the
  docs you pick against the code.
- **Refactorer** (a wrench, in a hard hat): proposes one refactor at a time,
  within the limits you give.
- **Writer** (a speech bubble, in a waistcoat): writes captions, newsletters,
  a course's texts and the like in your language and your tone, keeps notes on
  your style, asks before changing a published text, and never publishes or
  sends anything itself.
- And seventeen more, each dressed for the job: an **Art Director**, a
  **Lawyer** (who says it isn't legal advice), a **Therapist** for when you're
  stuck, a **Plumber** for pipelines, a **General Manager** to run a team of
  agents (see [Run a team](team.md#run-a-team)), a **Janitor** for clean-ups, a
  **Firefighter** for outages, a **Pilot** for releases, a **Postman** for
  notifications and webhooks, an **Accountant**, a **Marketer**, a **Security
  guard**, who checks the changes you point it to before they merge, a
  **Chef** for scaffolds and prototypes, a **Thinker**, who thinks a
  question through and writes it up, a **Builder**, who builds what you
  describe on a branch of its own, a **Designer**, who proves one direction
  with real mockups, and a **Mini Manager**, who plans and runs one project
  and asks for the hires it needs.
- And twelve from setup's brief library, after the rest and by kind. To make
  things: a **Fixer**, who fixes what a review or an audit found, a **Test
  writer**, a **Dependency updater**, a **Translator** and a **Pixel artist**.
  To check: a **Security auditor**, who audits a whole project, read-only, on
  a copy, a **Performance auditor** and an **API checker**, also read-only.
  To write: a **Support writer**, who drafts a
  reply for you to send. To plan: a **Planner**, a **Study**, which collects
  everything about a site or a topic, and an **Issue sorter**.

Each of them starts from its own brief in setup's brief library, which you can
also start a role of your own from. Each role starts from its brief, written
into its folder; one you set to its own instructions starts from those.

New roles that come with an update are added once, at the end of yours; one
you've deleted isn't brought back. Change any of them, put them in your order,
or add as many of your own as you like.
A role never assumes what to work on. Its first reply only asks you, all
together, which project to work on (at a pinned project's desk, whether it's
that one) and its own questions, such as the Reviewer's branch, base and what
matters most. When the office hires into your projects folder on a Mac with
the sandbox on, it has already asked which project the hire is for: the hire is told that project, and its own
worktree and branch when the project is a repository, and its first reply
asks only its own questions. It's told to read nothing and run nothing until you've
answered, then it gets to work. Each role's questions are yours to change, one per line. Its desk shows the role,
as in *Reviewer · api-server*, and its badge, and it keeps the role after
`/clear`. Roles stay on your computer, out of profiles: the phone only knows
their names and badges.

On Windows and Linux, firing closes the agent's pane in tmux, kitty and
WezTerm, and stops an agent started with `smolcorp run`. A hire opens a window
of the terminal you choose on the setup page (GNOME Terminal, Konsole, kitty,
WezTerm and others on Linux; Windows Terminal or a console window on Windows),
running the agent through `smolcorp run`, so its keys work from the phone. On
Linux it can run in a tmux session of its own instead; on a computer with no
desktop, as over SSH, it always does, for `tmux attach` to show it.
`smolcorp run --role tester`, in the folder to work in, also starts a role from
any terminal, and its desk shows the role.

**Held upright,** the room stands upright too: the lounge moves below the
desks, through a doorway at the end of the corridor.

**On a spare screen**, such as an old tablet, a TV or a second monitor, open the
address your phone uses with `/office` at the end. It pairs like a phone, then
shows the office alone, full screen, and can be tapped too.

**On top of your other windows:** on the computer running Smolcorp, open
`http://localhost:7710/office` in Chrome or Edge and click **POP OUT** in its
corner. The office moves into a small window that stays above everything else,
and can still be clicked. Other browsers, and the address your phone uses,
don't offer it.

**As your Mac's screen saver:** click the Smolcorp icon in the menu bar
and choose **Install Screen Saver…**. System Settings opens at Screen Saver:
choose **Smolcorp Office**, click **Options…**, and enter a code from
**Pair a Phone…**. It's listed under Paired phones as **Screen saver**. While
your Mac is idle, each display shows the office, just to watch: a key or a click
ends the screen saver as usual. When Smolcorp isn't running, or the screen
saver was unpaired, it says what to do instead. After updating Smolcorp,
choose **Install Screen Saver…** again.

On your phone, on a spare screen and in the pop-out window, the office fills a
rounded window; the screen saver fills each display edge to edge. Either way,
its edge glows while an agent is waiting on you.

### Your board: Waiting on you

On the ground floor's back wall hangs a pinboard of what waits on you: a
signature, a page to look at, a decision, something to install, run, write,
sign in to or tidy. Your General Manager keeps it. It pins a card when
something waits on you, and takes it down once it's done. Employees can't pin
one: they ask the GM, who puts their card up or turns it down.

- **The notes.** Up to ten, in two rows of five, oldest first, each with a pin
  and its kind's icon. A note grows warmer as it waits: pale yellow at first,
  yellow from 1 hour, orange from 6 hours and red from 12 hours.
- **The badge** on the board's top right corner counts every card: 1 to 9,
  then 9+. With nothing waiting, there's no badge.
- **Tap a note** to open the list at that card, or tap the board or its badge
  to open the list. The room dims and the board stays lit. Tap outside the
  list or ×, or press Esc, to close it.
- **The list** has how long each card has waited (*32 min*, *13 h*, *3 d* from
  three days), its icon, its title, and its project and kind. Past 50 cards,
  the 50 oldest are listed and the list says so.
- **An open card** shows its detail and two buttons:
  - **Open the page**, when the card has one. A web page opens in your
    browser. A file in your home folder opens on the Mac with its usual app,
    from the office's own window: Smolcorp checks the file again and opens a
    read-only copy, so nothing done there changes your file.
  - **Done** takes the card down at once and tells your GM.
- **Moving it.** Until you move it, it hangs by the elevator in the room as it
  comes; on a wall with room, it hangs in the middle of its widest free
  stretch. In **Arrange the room…** it's *Your board*: drag it along the wall
  like any piece hung there. The pieces it covers go away for now and come
  back when it moves. It stays on the ground floor: it can't be put away or
  hung upstairs.
- **On your phone** it hangs on the same wall, and the list fills the screen.
  The room on its side and upright each keep their own place for the board,
  so held upright, it hangs where you put it in the upright room. Done works
  there too, and a web page opens in a new tab. A file opens only from the
  Mac's own window, so its button doesn't show on a phone.

Only the office on this computer and your paired phones get the cards: the
screen saver, the demo office and Setup's pictures show no board. The board isn't
your GM's memory, either. A card never becomes memory and never goes into a
hire's brief.

**Another list beside the GM's.** A list someone else keeps, a script of yours
or another app, can join the board: put its file in Setup › General, under
**Owner's board: also show a list from a file**, in **Also show the list in
this file**. It's off until you set it; leave it empty for none. The file must
be a plain `.json` file in your home folder, and Setup says how many cards it
holds, or why it can't be read. Its cards show beside the GM's, oldest first,
with their keeper's name under their title: *from ada's list* for the file
below. Smolcorp looks at the file every 5 seconds and reads it again when it has
changed, but never writes to it. Your GM can't mark its cards done, and isn't
told of them.

For whoever keeps the list, the file looks like this:

```json
{"by": "ada",
 "items": [{"id": "notes-draft", "kind": "look", "project": "Website",
            "title": "Read the new home page", "detail": "Ten minutes.",
            "page": "https://example.com/draft", "since": "2026-11-30T15:58:00Z"}]}
```

- `by` names the keeper, 1 to 40 characters. Each item's `id` is 1 to 64
  lowercase letters, digits, `-`, `_` and `.`, used once. `since` is when it
  started waiting, as an RFC 3339 time. The other fields follow the GM's own
  card rules, in [the manager's guide](manager/README.md#the-owners-board).
  An item that breaks one is left out, and Smolcorp's log says which and why.
  The file is 256 KB at most.
- **Done** on one of its cards adds one line to a `.done.jsonl` file beside it
  (`list.done.jsonl` for `list.json`), made if it isn't there:
  `{"id":"notes-draft","done_at":"2026-12-01T09:12:00Z","by":"owner"}`. The
  card stays down, after a restart too, while that file has a line with its
  id and a `done_at` at or after its `since`. **To ask again, write a `since`
  after the done line's `done_at`.**
- Smolcorp reads the last 256 KB of the done file: a line further back no
  longer hides its card. Take a done item off the list.

## The Pixel Terminal

Talk to your agents from the office itself: read what they say, answer their
questions and tell them what to do, without going to their terminals. It's in
the office's own window on your computer, the one **Show Office** opens (on
Linux, in your browser). A phone, a spare screen, the screen saver and Setup's
preview keep the ✓ ✕ keys, as before.

**Click the bubble over an agent's head.** It opens into a small
conversation: the desk's status in a word, its last few messages, a run of
tools folded into one dim line ("Changed cart.ts, ran npm test"), and a line
to type on, *Tell … what to do*. Type, then press Enter or **Send**: your
words go into that agent, with Return. **Esc**, a click on the floor or a
second click on the bubble closes it. Rest the mouse on a bubble for a moment
and its last line shows above it, or its question while it asks.

**When a desk asks you something,** a small bubble over its head shows the
question, and its buttons where they fit. Click it to open the bubble, which
has a button per choice: a question's options, numbered, then **No**; or
**Yes** and **No** for a permission. The line to type on stays greyed
(*Answer above first*) until the desk stops asking: nothing is ever typed into
a question. To tell it to do something else, tap **No**, then type. Where the
choices can't be offered by name, the bubble has the four keys instead: ▲ ▼
move in its menu, ✓ picks, ✕ says No.

**Needs you.** Where small bubbles would cover each other, the desk that has
waited longest keeps its own, and the others show the plain "?". The **Needs
you** key, beside the settings key in the room's corner, counts the desks
waiting on you: each click opens the next one's bubble, the longest waiting
first.

**Expand** opens the Pixel Terminal: the desk's whole conversation on a large
chalkboard screen, the office zooming in and dimming behind it. New lines
scroll in only while you're at the bottom. In the Mac app, the ▤ conversation
key opens it too.

| In the Pixel Terminal | What it does |
|---|---|
| **Older messages** | Shows the conversation further back. |
| The question | Its choices, as in the bubble, and the four keys ▲ ▼ ✓ ✕ under them. |
| The box | Enter sends, Shift+Enter starts a new line. Several lines go as one paste. What you typed for a desk stays there when you switch to another. |
| The desks beside it | Your other desks, the ones waiting first, each with its status. Click one to switch to it. |
| **Next question** | The next desk waiting on you, with how many others are. Greyed when no other desk is waiting. |
| **Shrink to bubble** | Back to the office, with this desk's bubble open. |
| **Back to office**, Esc, or the office's picture | Back to the office. |
| **Menu** → **Open in Terminal** (Mac) | With hires running in the background, a window on that hire's own tmux session, as the ⧉ window key opens. |

**With the keyboard:**

| Key | What it does |
|---|---|
| Enter, in the office | Opens the picked desk's bubble, an idle one's too |
| Tab, in the office | Goes through the small question bubbles, the longest waiting first |
| ↑ ↓ ← → | Move between the buttons under a question |
| 1 to 9 | Pick that choice, from the bubble or the Pixel Terminal, never while you're typing in the box |
| N | **Next question**, in the Pixel Terminal, outside the box |
| Esc | Closes the bubble, or takes the Pixel Terminal back to the office |

In a bubble, the focus starts on the first choice while the desk asks, and on
the line to type on otherwise. In the Pixel Terminal, Tab stays inside it.

**With a screen reader:** the bubble and the Pixel Terminal are dialogs named
after their desk, the choices are buttons, and a status is always a word,
never a colour alone. In the office, you hear when a desk starts asking. In
the bubble and the Pixel Terminal, you hear the open desk's new lines. A list
of the desks, waiting ones first, is shown when it has the focus, and opens
each desk's bubble without the room.

What it does, and doesn't:

- **The conversation is Claude Code's.** Other agents' bubbles say *No
  conversation for this agent*, and otherwise work as Claude Code's do, but
  for the buttons.
- **The buttons are for Claude Code's menus, where Smolcorp can read its
  screen:** in tmux, WezTerm or kitty, and on a Mac in Terminal or iTerm2. A
  question gets its options if it's a single question with one answer and nine
  options at most; a permission gets Yes and No if it's to run a command or to
  write or edit a file. Everything else gets the four keys: several questions
  at once, a question with several answers, any other permission, leaving plan
  mode, a desk in Ghostty or in a `smolcorp run` window, and other agents.
- **Yes is the menu's first choice.** For its other choices, use ▲ ▼ ✓ in the
  Pixel Terminal.
- **A button presses nothing that isn't on screen,** a question's **No**
  included. Right before the key, Smolcorp reads the desk's screen, and
  presses only while that question's menu is still there. If it isn't (you
  answered it or put it away in its own terminal), nothing is pressed, and
  you're told why. The ▲ ▼ ✓ ✕ keys press as they are.
- **Typing follows the phone's rules,** without needing the phone's switch:
  2,000 characters at most, no "!" first, and never into a desk that's asking.
  WezTerm and kitty take one line at a time, and the box says so before you
  type.
- **Not into a Terminal, iTerm2 or Ghostty tab (Mac).** Typing into one would
  bring its window forward, so the bubble never types into a desk there: it
  says so in one line, and you type in that tab yourself. It does type into
  desks in tmux, WezTerm and kitty, and in a `smolcorp run` window.
- **No bubble** over the office staff, a hire in T3 Code or an idle agent:
  open an idle desk's bubble with Enter on its desk, or from the desk list. A
  headless run shows its conversation and its question, with no keys and
  nothing to type into.
- **One at a time:** one bubble open, one desk in the Pixel Terminal.

## Images (Mac)

Drop an image on a desk's open bubble or on the Pixel Terminal, or paste one
into its line to type on, and it goes with your words when you press Enter, or on
its own. Each image shows as a small chip with ✕ to take it out, up to 4 for
one message. Before it's sent, each is drawn again in the office's window:
the right way up, at most 2,000 pixels a side and 8 MB. A GIF goes as its
first frame, and an SVG drawing is refused. It's in the office's own window on
your Mac, the one **Show Office** opens, and from a paired phone over
Tailscale (see [Photos from the phone](phone.md#photos-from-the-phone-mac-over-tailscale)).

**Which desks take images.** Claude Code desks that Smolcorp starts in their
sandbox, and Claude Code sessions you start with `smolcorp run claude` while
Smolcorp is running. For a General Manager you start yourself, that's
`smolcorp gm login -- smolcorp run claude`. A desk that can't take them says
why as soon as you drop one, in one sentence, and the phone's 📷 is greyed
with the same words. Not yet:

- Codex, Gemini CLI, OpenCode and other agents;
- desks with the sandbox off;
- sessions you start without `smolcorp run`: in your own tmux, or in
  Terminal, iTerm2 or Ghostty;
- a plain hire or a `smolcorp run` session on a Claude account other than
  your main one (`~/.claude`), or on a Claude Code older than 2.1.332;
- a session started with `--settings`, and any desk whose Claude Code settings
  set `CLAUDE_CODE_TMPDIR`, as Smolcorp then can't tell where its copy goes;
- Smolcorp on Linux and Windows.

**A desk started before this update** takes images once it starts again, and
its card says how: a hire, with **Restart** in Setup's Sandbox section (a
restart ends its conversation); a hired General Manager, by firing it and
hiring it again; a plain hire, by closing its window and hiring it again; a
`smolcorp run` session, by starting it again.

**How it's sent.** Smolcorp pastes the images into the desk's input box
first, waits until Claude Code shows each one there, and only then types your
words and presses Return. If the box already holds something, nothing is sent
and you're told. Press **esc** while the images are opening to stop it:
nothing is sent. Once Return has gone, esc waits a moment while Smolcorp checks that the
message left the box.

**When it doesn't go.** If Claude Code takes too long to open an image, or
doesn't take it, nothing is sent, and you're told what's left in its input
box and how to clear it. Until that box is cleared, the desk takes no other
words from Smolcorp, and its mail waits. After you clear it in its terminal,
your next message goes once Smolcorp has read the box empty twice, a second
apart. Images that were pasted in are used up, even when the message didn't
go: take their chips out and drop the images in again.

**Where an image is kept.** Smolcorp deletes its own copy once the desk has
the image. The desk keeps it in its conversation, as it does everything you
send it:

- **A hire Smolcorp manages,** and a hired General Manager, in its own Claude
  folder, until you fire or restart it.
- **A plain hire and a `smolcorp run` session,** in your Claude folder, with
  your own conversations, and a copy in a folder of Smolcorp's that goes when
  the session ends. Desks in their sandbox can't open either. Desks with the
  sandbox off can, as they can read your conversations.
