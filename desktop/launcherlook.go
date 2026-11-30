package desktop

import (
	"bytes"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"time"
)

// A launcher's screen, and the way back to the app. The launcher tees its
// agent's output into a text screen (launcherscreen.go); when the app sends
// {"look":"<n>"} down the command stream, the launcher reads the screen's
// state and POSTs it to /launcher/screen. The app asks "is this window an idle,
// empty box, right now?" with Deck.lookAtLauncher, as mail on Linux asks tmux.
// Only the state goes back, never the screen's text: the box too is one word
// (boxWord), and a send with images pastes and waits on this screen, answering
// one word (pasteImages, IMG3c).

// launcherScreen is a textScreen with a lock: the copy goroutine writes the
// agent's output into it, the size follower resizes it, and the reporter reads.
type launcherScreen struct {
	mu     sync.Mutex
	screen *textScreen
}

// newLauncherScreen starts a screen the size of the console, on its code page.
// A size nobody could read is not a size to trust, so that screen reads
// unknown for good.
func newLauncherScreen(rows, cols int, known bool, page screenCodePage) *launcherScreen {
	l := &launcherScreen{screen: newTextScreen(rows, cols, page)}
	if !known {
		l.screen.lost = "a console whose size couldn't be read"
	}
	return l
}

func (l *launcherScreen) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.screen.Write(p)
}

func (l *launcherScreen) Resize(rows, cols int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.screen.Resize(rows, cols)
}

// SetCodePage gives the screen the console's code page, as read now.
func (l *launcherScreen) SetCodePage(page screenCodePage) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.screen.SetCodePage(page)
}

// Look is the screen's state, and whether the screen is unknown. An unknown
// screen always reads PaneUnknown.
func (l *launcherScreen) Look() (PaneState, bool) {
	state, unknown, _ := l.lookPaste()
	return state, unknown
}

// lookPaste is Look and whether the agent turned bracketed paste on, read together.
// An unknown screen never says bracketed.
func (l *launcherScreen) lookPaste() (PaneState, bool, bool) {
	state, unknown, bracketed, _ := l.lookWhy()
	return state, unknown, bracketed
}

// lookWhy is lookPaste and, for an unknown screen, what made it so (by name, never the screen's text).
func (l *launcherScreen) lookWhy() (PaneState, bool, bool, string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	unknown := l.screen.Unknown()
	return l.screen.PaneState(), unknown, !unknown && l.screen.Bracketed(), l.screen.Why()
}

// Bracketed is whether the agent has bracketed paste on, now.
func (l *launcherScreen) Bracketed() bool {
	_, _, bracketed := l.lookPaste()
	return bracketed
}

// box is the agent's input box as a send with images reads it, the screen's state, and whether the screen is unknown,
// read together.
func (l *launcherScreen) box() (boxRead, PaneState, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.screen.box()
}

// answer is the screen's answer to the look numbered look, pasted saying what came of a paste: all of it read at once.
func (l *launcherScreen) answer(look, pasted string) screenAnswer {
	l.mu.Lock()
	defer l.mu.Unlock()
	unknown := l.screen.Unknown()
	read, _, _ := l.screen.box()
	box, images := boxWord(read)
	return screenAnswer{Look: look, State: l.screen.PaneState().String(), Unknown: unknown, Bracketed: !unknown && l.screen.Bracketed(),
		Pasted: pasted, Broke: l.screen.Why(), Box: box, Images: images}
}

// boxWord is a box's one word for the app, never its text, and how many placeholders it holds when that's all it
// holds with nothing opening: none (no box, or a menu, which the state says), pasting (« Pasting… » under it), held
// (anything in it), footer (empty under a footer that can hide « Pasting… ») or empty.
func boxWord(read boxRead) (string, int) {
	switch {
	case read.kind == boxGone, read.kind == boxMenu:
		return "none", 0
	case read.pasting:
		return "pasting", 0
	case read.kind == boxHolds && !read.hides:
		return "held", read.images
	case read.kind == boxHolds:
		return "held", 0
	case read.hides:
		return "footer", 0
	}
	return "empty", 0
}

// launcherBox is the box a launcher's answer says, by its state and word: a menu, or one of boxWord's; an unknown
// screen, or a word it doesn't know (an older launcher's none), is no box.
func launcherBox(state PaneState, answer screenAnswer) boxRead {
	switch {
	case state == PaneMenu:
		return boxRead{kind: boxMenu}
	case state == PaneUnknown:
		return boxRead{kind: boxGone}
	}
	switch answer.Box {
	case "empty":
		return boxRead{kind: boxEmpty}
	case "pasting":
		return boxRead{kind: boxEmpty, pasting: true}
	case "footer":
		return boxRead{kind: boxEmpty, hides: true}
	case "held":
		return boxRead{kind: boxHolds, images: max(answer.Images, 0)}
	}
	return boxRead{kind: boxGone}
}

// What a launcher says came of a send with images (§5.4 step 6). Nothing was pasted on the first five: its box was
// held, an image was opening, it had no box (or its screen couldn't be read), it wasn't taking a bracketed paste, or it
// was asking. Once pasted: attached (exactly their placeholders, twice, nothing opening), not attached (anything else,
// twice), asked meanwhile, stopped (your stop, or the app's for the hook's asking), or late.
const (
	imagesBoxBusy     = "box-busy"
	imagesPasting     = "pasting"
	imagesNoBox       = "no-box"
	imagesNotTaken    = "not-taken"
	imagesAsking      = "asking"
	imagesAttached    = "attached"
	imagesNotAttached = "not-attached"
	imagesAsked       = "asked"
	imagesStopped     = "stopped"
	imagesLate        = "late"
)

// pasteImages is §5.4 steps 2 and 3 on the launcher's own screen, by attachImages' rules: the box read, and when it is
// empty, not asking and nothing is opening, paths as one bracketed paste into input, even for one image. "" once
// pasted, or the word that says why not, nothing written.
func (c *cursorMode) pasteImages(input io.Writer, paths string) string {
	if c.screen == nil {
		return imagesNoBox
	}
	read, state, unknown := c.screen.box()
	switch {
	case unknown:
		return imagesNoBox
	case state == PaneMenu || read.kind == boxMenu:
		return imagesAsking
	case read.pasting || read.hides && read.kind == boxEmpty:
		return imagesPasting
	case read.kind == boxGone:
		return imagesNoBox
	case read.kind == boxHolds:
		return imagesBoxBusy
	case paths == "" || !mailPastable(paths) || c.bracketed == nil || !c.bracketed():
		return imagesNotTaken
	}
	_, _ = io.WriteString(input, pasteStart+paths+pasteEnd)
	return ""
}

// waitForImages is §5.4 step 4 on the launcher's own screen, waitForAttach's rules: its box read every imageLookEvery
// for imageAttachWait, until it shows exactly images placeholders on two reads in a row with nothing opening and no
// footer that can hide it (attached); anything else so (not attached); a menu (asked); stop (stopped). An empty box,
// one with no footer, or a screen that can't be read is waited for: at the end, late, never not attached.
func (c *cursorMode) waitForImages(images int, stop <-chan struct{}) string {
	var last *boxRead
	for deadline := time.Now().Add(imageAttachWait); time.Now().Before(deadline); {
		select {
		case <-stop:
			return imagesStopped
		case <-time.After(imageLookEvery):
		}
		read, state, unknown := c.screen.box()
		switch {
		case unknown, read.kind == boxEmpty, read.bare:
			last = nil
			continue
		case state == PaneMenu || read.kind == boxMenu:
			return imagesAsked
		}
		if settled, attached := read.settles(last, images); attached {
			return imagesAttached
		} else if settled {
			return imagesNotAttached
		}
		last = &read
	}
	return imagesLate
}

// imageWaits are a launcher's sends with images waiting on its screen, by their look's number, each with its stop. The
// commands' goroutine starts and stops them; each wait ends its own.
type imageWaits struct {
	mu    sync.Mutex
	stops map[string]chan struct{}
}

func (w *imageWaits) start(look string) <-chan struct{} {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.stops == nil {
		w.stops = map[string]chan struct{}{}
	}
	stop := make(chan struct{})
	w.stops[look] = stop
	return stop
}

func (w *imageWaits) stop(look string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if stop, ok := w.stops[look]; ok {
		close(stop)
		delete(w.stops, look)
	}
}

func (w *imageWaits) end(look string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	delete(w.stops, look)
}

// screenAnswer is what the launcher posts back to a look.
type screenAnswer struct {
	Look    string `json:"look"`
	State   string `json:"state"`
	Unknown bool   `json:"unknown"`
	// Bracketed: the agent turned bracketed paste on. Mail pastes multi-line text only then.
	Bracketed bool `json:"bracketed"`
	// Pasted: for the phone's text, "pasted" or "not-taken" (see launcherCommand.PhoneText); for a send with images,
	// what came of it, one of imageWords; "" for a look.
	Pasted string `json:"pasted,omitempty"`
	// Box is the agent's input box, one word (boxWord), never its text: empty, pasting, held, footer or none; Images,
	// for a box held by placeholders alone, how many (IMG3c, §5.4 step 6).
	Box    string `json:"box,omitempty"`
	Images int    `json:"images,omitempty"`
	// Broke: for an unknown screen, what made it so, as a sequence's own bytes or a kind of character
	// ("CSI ?7l", "bad UTF-8"), never the screen's text; the app logs it once (launcherScreenAnswered).
	Broke string `json:"broke,omitempty"`
}

// lookSecretHeader carries the launcher's secret back with an answer. The
// secret is made when the launcher connects and goes down its own stream
// only: never into its environment, a log, an event, /state or an answer.
const lookSecretHeader = "X-Smolcorp-Look"

// randomHex is n random bytes as hex.
func randomHex(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err) // no randomness, no safe secret
	}
	return hex.EncodeToString(b)
}

// isLauncherSecret says whether proof is the secret of the launcher with
// that id, compared in constant time. Nothing connected, or nothing sent, is no.
func (d *Deck) isLauncherSecret(id, proof string) bool {
	d.mu.Lock()
	tab, ok := d.launchers[id]
	d.mu.Unlock()
	if !ok || proof == "" || tab.screenSecret == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(proof), []byte(tab.screenSecret)) == 1
}

// screenAnswerPath is where a launcher posts the answer to a look.
const screenAnswerPath = "/launcher/screen"

// screenBrokeMax: the most reasons a launcher's screen logs; past them, no more lines.
const screenBrokeMax = 32

// The file in the support folder that each reason logged also goes to, on Windows, where the app has no log file
// and runs without a console, so its log lines go nowhere. One that would pass screenLogMax is moved to
// screenLogOld first (the one there before is dropped), so the two hold at most twice that. Both are *.log
// names, kept from hires as every log in the support folder is (hireDenyRules).
const (
	screenLogName = "launcher-screen.log"
	screenLogOld  = "launcher-screen.old.log"
	screenLogMax  = 64 << 10
)

// screenLogOn: the reasons reach screenLogName on Windows only; a row turns it on elsewhere.
var screenLogOn = runtime.GOOS == "windows"

// screenLogMu keeps two lines, and a move aside, from interleaving.
var screenLogMu sync.Mutex

// appendScreenLog adds line to the screen log in the support folder: the one appdirs.Resolve finds (supportDir;
// a test binary's own). Only a plain file is written or moved: a link or a folder at either name is left alone,
// and the line dropped. A failure drops the line; the log line was said anyway.
func appendScreenLog(line string) {
	if !screenLogOn {
		return
	}
	screenLogMu.Lock()
	defer screenLogMu.Unlock()
	path := filepath.Join(supportDir, screenLogName)
	if st, err := os.Lstat(path); err == nil {
		if !st.Mode().IsRegular() {
			return
		}
		if st.Size()+int64(len(line)) > screenLogMax {
			old := filepath.Join(supportDir, screenLogOld)
			if st, err := os.Lstat(old); err == nil && !st.Mode().IsRegular() {
				return
			}
			if os.Rename(path, old) != nil {
				return
			}
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return
	}
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o600)
	if err != nil {
		return
	}
	_, _ = file.WriteString(line)
	_ = file.Close()
}

// postScreenAnswer reads the screen and tells the app. base is the app's
// address without a path. A failure is dropped: the app's wait times out,
// which it reads as unknown.
func postScreenAnswer(client *http.Client, base, key, proof, id, look string, screen *launcherScreen) {
	postPasteAnswer(client, base, key, proof, id, look, "", screen)
}

// postPasteAnswer is postScreenAnswer, saying too what came of the phone's text: pasted, or not-taken.
func postPasteAnswer(client *http.Client, base, key, proof, id, look, pasted string, screen *launcherScreen) {
	body, _ := json.Marshal(screen.answer(look, pasted))
	request, err := http.NewRequest(http.MethodPost, base+screenAnswerPath+"?"+url.Values{"id": {id}}.Encode(), bytes.NewReader(body))
	if err != nil {
		return
	}
	request.Header.Set(hookKeyHeader, key)
	request.Header.Set(lookSecretHeader, proof)
	request.Header.Set("Content-Type", "application/json")
	if response, err := client.Do(request); err == nil {
		response.Body.Close()
	}
}

var (
	errLauncherGone = errors.New("that launcher isn't connected")
	errLookTimedOut = errors.New("the launcher didn't answer in time")
)

// lookAtLauncher asks the launcher with the id given for its window's state
// and waits for the answer. A launcher that's gone, doesn't answer (an old
// one ignores look) or can't read its screen gives PaneUnknown, never idle.
func (d *Deck) lookAtLauncher(id string, wait time.Duration) (PaneState, error) {
	state, _, err := d.lookAtLauncherPaste(id, wait)
	return state, err
}

// lookAtLauncherPaste is lookAtLauncher and whether the agent has bracketed
// paste on. It says false on any doubt.
func (d *Deck) lookAtLauncherPaste(id string, wait time.Duration) (PaneState, bool, error) {
	d.mu.Lock()
	tab, ok := d.launchers[id]
	if !ok {
		d.mu.Unlock()
		return PaneUnknown, false, errLauncherGone
	}
	if d.looks == nil {
		d.looks = map[string]chan PaneState{}
	}
	if d.lookBracketed == nil {
		d.lookBracketed = map[string]bool{}
	}
	number := randomHex(8) // not a count anyone could guess
	key := id + "/" + number
	answer := make(chan PaneState, 1)
	d.looks[key] = answer
	d.mu.Unlock()
	defer func() {
		d.mu.Lock()
		delete(d.looks, key)
		delete(d.lookBracketed, key)
		d.mu.Unlock()
	}()

	if err := tab.send(launcherCommand{Look: number}); err != nil {
		return PaneUnknown, false, err
	}
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case state := <-answer:
		d.mu.Lock()
		bracketed := d.lookBracketed[key]
		d.mu.Unlock()
		return state, bracketed, nil
	case <-tab.gone:
		return PaneUnknown, false, errLauncherGone
	case <-timer.C:
		return PaneUnknown, false, errLookTimedOut
	}
}

// launcherScreenAnswered hands a launcher's answer to the look waiting for it,
// and says whether one was waiting. A wrong secret for that id is nobody's. Only a state the launcher was sure of
// counts: an unknown screen, or a name that isn't a state, is PaneUnknown.
func (d *Deck) launcherScreenAnswered(id, proof string, answer screenAnswer) bool {
	if !d.isLauncherSecret(id, proof) {
		return false
	}
	state := PaneUnknown
	if !answer.Unknown {
		for _, s := range []PaneState{PaneIdle, PaneDraft, PaneBusy, PaneMenu} {
			if s.String() == answer.State {
				state = s
			}
		}
	}
	said := ""
	d.mu.Lock()
	if tab := d.launchers[id]; tab != nil && answer.Unknown && answer.Broke != "" {
		// Said once per launcher and reason (up to 32 reasons), so a Windows run shows what its screen couldn't
		// follow, in the support folder's screen log too (appendScreenLog). Nothing is typed into it meanwhile.
		why := answer.Broke[:min(len(answer.Broke), 80)]
		if tab.screenBroke == nil {
			tab.screenBroke = map[string]bool{}
		}
		if !tab.screenBroke[why] && len(tab.screenBroke) < screenBrokeMax {
			tab.screenBroke[why] = true
			said = fmt.Sprintf("launcher %s's screen can't be read since %q", id, why)
			log.Print("smolcorp: " + said)
		}
	}
	key := id + "/" + answer.Look
	waiting, ok := d.looks[key]
	if ok && d.lookBracketed != nil {
		// Only a screen that was known can say bracketed paste is on.
		d.lookBracketed[key] = answer.Bracketed && state != PaneUnknown
	}
	// Kept only for an ask waiting for it (askLauncher made its entries): an ordinary look leaves nothing behind.
	if _, paste := d.lookPasted[key]; ok && paste {
		d.lookPasted[key] = answer.Pasted
		d.lookBoxes[key] = launcherBox(state, answer)
	}
	d.mu.Unlock()
	if said != "" {
		appendScreenLog(time.Now().Format(time.RFC3339) + " " + said + "\n")
	}
	if !ok {
		return false
	}
	select {
	case waiting <- state:
	default: // answered already
	}
	return true
}

// launcherPasteWait is how long the phone's text waits for a launcher to say it pasted it.
var launcherPasteWait = 2 * time.Second

// pasteIntoLauncher has the launcher with the id given paste the phone's words into its agent, and waits
// for it to say whether it did. The launcher pastes as for mail (cursorMode.pasteBytes): several lines only
// inside a bracketed paste, which it sees the agent turn on in what it draws, and checks right as it writes;
// otherwise nothing. On Windows that is the agent's console input (ConPTY), which carries the paste's
// markers to an agent that asked for them. A launcher that's gone, doesn't answer, or only looked (an older
// one) is a failure: nothing more goes, not even Return.
func (d *Deck) pasteIntoLauncher(id, words string) (pasteResult, error) {
	ask, err := d.askLauncher(id)
	if err != nil {
		return pasteFailed, err
	}
	defer ask.done()
	if err := ask.send(launcherCommand{PhoneText: words}); err != nil {
		return pasteFailed, err
	}
	timer := time.NewTimer(launcherPasteWait)
	defer timer.Stop()
	select {
	case <-ask.answered:
	case <-ask.tab.gone:
		// Gone after the words were sent: they may have landed.
		return pasteFailed, fmt.Errorf("%w (%w)", errPasteFailed, errLauncherGone)
	case <-timer.C:
		return pasteFailed, errLookTimedOut
	}
	outcome, _ := ask.said()
	switch outcome {
	case "pasted":
		return pasteDone, nil
	case "not-taken":
		return pasteNotTaken, nil
	}
	return pasteFailed, errPasteFailed
}

// launcherAsk is a command sent down a launcher's stream under a look number of its own, and the wait for its answer:
// what the answer said came of it, and its box, are kept for it alone until done, which every ask calls.
type launcherAsk struct {
	d           *Deck
	tab         *launcherTab
	number, key string
	answered    chan PaneState
}

// askLauncher starts an ask of launcher id.
func (d *Deck) askLauncher(id string) (*launcherAsk, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	tab, ok := d.launchers[id]
	if !ok {
		return nil, errLauncherGone
	}
	if d.looks == nil {
		d.looks = map[string]chan PaneState{}
	}
	if d.lookPasted == nil {
		d.lookPasted = map[string]string{}
	}
	if d.lookBoxes == nil {
		d.lookBoxes = map[string]boxRead{}
	}
	number := randomHex(8) // not a count anyone could guess
	ask := &launcherAsk{d: d, tab: tab, number: number, key: id + "/" + number, answered: make(chan PaneState, 1)}
	d.looks[ask.key], d.lookPasted[ask.key], d.lookBoxes[ask.key] = ask.answered, "", boxRead{kind: boxGone}
	return ask, nil
}

// send sends command down the launcher's stream, its answer to be this ask's.
func (a *launcherAsk) send(command launcherCommand) error {
	command.Look = a.number
	return a.tab.send(command)
}

// said is what the answer said came of the command, and the box it said; "" and no box before it came.
func (a *launcherAsk) said() (string, boxRead) {
	a.d.mu.Lock()
	defer a.d.mu.Unlock()
	return a.d.lookPasted[a.key], a.d.lookBoxes[a.key]
}

func (a *launcherAsk) done() {
	a.d.mu.Lock()
	defer a.d.mu.Unlock()
	delete(a.d.looks, a.key)
	delete(a.d.lookBracketed, a.key)
	delete(a.d.lookPasted, a.key)
	delete(a.d.lookBoxes, a.key)
}

// launcherBoxWait is how long a read of a launcher's box waits for its answer.
var launcherBoxWait = time.Second

// lookAtLauncherBox is one read of launcher id's box, by its look's one word (§5.4 step 6): a launcher that doesn't
// answer in wait, or can't keep up, reads as no box; one that went is errLauncherGone.
func (d *Deck) lookAtLauncherBox(id string, wait time.Duration) (boxRead, error) {
	ask, err := d.askLauncher(id)
	if err != nil {
		return boxRead{}, err
	}
	defer ask.done()
	if ask.send(launcherCommand{}) != nil {
		return boxRead{kind: boxGone}, nil
	}
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case <-ask.answered:
		_, read := ask.said()
		return read, nil
	case <-ask.tab.gone:
		return boxRead{}, errLauncherGone
	case <-timer.C:
		return boxRead{kind: boxGone}, nil
	}
}

// pasteImagesIntoLauncher has launcher id paste paths, images images' quoted paths, on its own screen once its box is
// ready, and wait there for their placeholders (§5.4 step 6). Its one word answers the ask, which the caller waits for,
// and ends.
func (d *Deck) pasteImagesIntoLauncher(id string, images int, paths string) (*launcherAsk, error) {
	ask, err := d.askLauncher(id)
	if err != nil {
		return nil, err
	}
	if err := ask.send(launcherCommand{Images: images, ImagePaths: paths}); err != nil {
		ask.done()
		return nil, err
	}
	return ask, nil
}
