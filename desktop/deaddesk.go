//go:build !windows

package desktop

import (
	"errors"
	"io/fs"
	"log"
	"math"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// A desk whose session ended while Smolcorp was stopped (FXDEADHIRES): its row still said working, Setup's team list
// showed it so, and the office had no one at its desk. Nothing marked it gone: sweepGoneDesks lists the opposite case,
// a row that says gone while its session still runs. So once as the core starts, right after that sweep, each open
// desk on a tmux server of its own whose session is provably gone is marked failed, with a note:
//   - failed, not fired: the owner didn't fire it, and its session ended by itself, as a start whose script was never
//     run is marked (removeLeftStartScripts). A fired desk's own temp folder is also taken away at the next start
//     (sweepDeskTemps), and a failed one's is kept.
//   - only its row changes, through the registry's own writer (updateRegistry): its seal, its record key and its
//     listing of what the desk left (saveAsking) as for every row made gone. Nothing is ended, since nothing runs, and
//     no fire, reap or cleanup runs: its folder, worktree, branch, files and socket file stay as they are.
//   - provably gone: its socket file isn't there, or it's a socket no server is bound to (its connect refused over
//     about a second, and a datagram's too), and no process its row records (its pane's, its sandboxed server's) still
//     runs. Anything else keeps it: a server that answers or is bound there, a file that isn't a socket, one that can't
//     be reached (no permission, any other error), a start under way or still watched, a Take over, a fire, a Restart
//     in its sandbox or a bring back under way, a T3 Code desk, a launcher's window (Windows: it connects again without
//     its id, so a launcher's row is never looked at), a desk in a window of its own (no socket: never told from the
//     owner's own session there, C1), and where Bring back is, a hired General Manager's row: Setup offers to start it
//     again (gmbringback.go). Elsewhere a dead GM's row is marked as any desk's, and a new GM's hire isn't refused for
//     it (gmWorkingRefusal asks only for a live one).
//   - a hire from before the update to 1.26, still to be hired again (hireFromBefore), is never looked at: Setup names
//     it to fire and hire again (upgrade.go), and the update kept its row as it was (FXDEADHIRESUPG). Its socket is
//     often gone, a 1.24 desk's server ended with the update, and marked failed it would drop out of that line.

// deadDesksSwept is whether a new deck marks such desks as it starts: the app's always does. The tests' decks don't
// (isolate), so the sweep never looks at a test's socket; a test sweeps itself.
var deadDesksSwept = true

// eventKindDeadDesk is a start's line about a desk it marked failed because its session had ended.
const eventKindDeadDesk = "deaddesk"

// deadDeskNote is what a desk's notes start with once the start marked it failed.
const deadDeskNote = "Its session had ended when Smolcorp started, so it was marked failed. Nothing of it was removed."

// deadDeskSocketWait is the longest a connect to a desk's socket waits: a server there accepts at once.
const deadDeskSocketWait = time.Second

// deadDeskTries is how many times a socket's connect must be refused, deadDeskTryGap apart, before no server is taken
// to be behind it. On a Mac, a live server whose queue is full refuses a connect too: a busy one drains its queue
// within the second, and a dead one never answers (RTDEADHIRES N1).
const deadDeskTries = 3

// deadDeskTryGap is the wait between two tries.
const deadDeskTryGap = 400 * time.Millisecond

// deadDeskTryWait waits between two tries: the tests' seam.
var deadDeskTryWait = func() { time.Sleep(deadDeskTryGap) }

// deadDeskLine is the start's event-log line about h, marked failed.
func deadDeskLine(h Hire) string {
	return calledHire(h) + "'s session had ended when Smolcorp started, so it's marked failed now. Nothing of it was removed."
}

// socketSaid is what one look at a desk's socket found.
type socketSaid int

const (
	socketKept    socketSaid = iota // a server answered, or anything in doubt
	socketMissing                   // no file there
	socketRefused                   // a socket whose connect was refused
)

// socketLook looks at socket once: an Lstat, then a connect, nothing sent, closed at once if accepted. A path that
// isn't whole, a folder on the way that can't be read, a file that isn't a socket, a server that answers or any other
// error are kept.
func socketLook(socket string) socketSaid {
	if !filepath.IsAbs(socket) || strings.Contains(socket, "..") {
		return socketKept
	}
	info, err := os.Lstat(socket)
	if errors.Is(err, fs.ErrNotExist) {
		return socketMissing
	}
	if err != nil || info.Mode().Type() != fs.ModeSocket {
		return socketKept
	}
	conn, err := net.DialTimeout("unix", socket, deadDeskSocketWait)
	if err == nil {
		_ = conn.Close()
		return socketKept
	}
	if errors.Is(err, syscall.ECONNREFUSED) {
		return socketRefused
	}
	return socketKept
}

// socketUnbound is whether no socket at all is bound to socket's file: a datagram's connect is refused there. A stream
// server bound to it, even one that hangs or whose queue is full, answers EPROTOTYPE instead (a datagram can't reach
// it), on a Mac as on Linux. Nothing is sent.
func socketUnbound(socket string) bool {
	conn, err := net.DialTimeout("unixgram", socket, deadDeskSocketWait)
	if err == nil {
		_ = conn.Close()
		return false
	}
	return errors.Is(err, syscall.ECONNREFUSED)
}

// socketsGone is which of sockets no tmux server can be behind: no file there, or a socket refused tries times in a
// row with nothing accepted between, then refused to a datagram too. All are tried in one round, in turn, sharing each
// wait, so many desks take about as long as one: about a second in all. Only connects are made, nothing is sent, and
// nothing is removed.
func socketsGone(sockets []string, tries int) map[string]bool {
	gone := map[string]bool{}
	var refused []string
	for _, socket := range sockets {
		switch socketLook(socket) {
		case socketMissing:
			gone[socket] = true
		case socketRefused:
			refused = append(refused, socket)
		}
	}
	for try := 1; try < tries && len(refused) > 0; try++ {
		deadDeskTryWait()
		refused = slices.DeleteFunc(refused, func(socket string) bool { return socketLook(socket) != socketRefused })
	}
	for _, socket := range refused {
		if socketUnbound(socket) {
			gone[socket] = true
		}
	}
	return gone
}

// deskSocketGone is whether no tmux server can be behind socket, by socketsGone's whole look.
func deskSocketGone(socket string) bool {
	return socketsGone([]string{socket}, deadDeskTries)[socket]
}

// deskProcessLeft is whether a process h's row records may still run: its pane's (the pid its start made, unless
// that pid started at another time since), or its sandboxed server's. Either keeps the desk, whatever its socket says.
func deskProcessLeft(h Hire) bool {
	if h.TmuxPane > 1 && !processGone(h.TmuxPane) {
		started := paneStartedAt(h.TmuxPane)
		if h.TmuxPaneStarted == 0 || started == 0 || started == h.TmuxPaneStarted {
			return true
		}
	}
	return h.TmuxServer > 1 && !processGone(h.TmuxServer)
}

// deskHeldNow is whether an owner's action holds desk id now (firing.ids): a fire, a Restart in its sandbox or a
// bring back. Each holds it from before it ends the desk's session until its row is written, so its socket may be
// refused meanwhile (RTDEADHIRES B1).
func deskHeldNow(id string) bool {
	firing.Lock()
	defer firing.Unlock()
	return firing.ids[id]
}

// sweepUpdateAt is when the update to 1.26 ran, as hireFromBefore takes it, read once for a sweep: the update's note
// (readUpdateNote). With no note, every open desk with no hook key of its own is taken to be from before: each desk
// 1.26 starts is given one, and a note can be gone while a 1.24 hire is still open (its marker deleted to change every
// key again, which writes no note over 1.26's config.json, or a registry copied in by hand). Such a row is kept as it
// was, as before the sweep, rather than marked.
func sweepUpdateAt() int64 {
	if note := readUpdateNote(); note != nil {
		return note.At
	}
	return math.MaxInt64
}

// deskMayHaveEnded is whether open desk h may be marked once its socket says gone, by a look that takes no deck lock:
// the registry's lock is held while it's asked again (sweepDeadDesks). A start this core still watches is its watch's
// to end: marked failed under it, the watch would clean it up as an edit's mark (watchManagedHire), its worktree with
// it. While the records' key can't be read, no desk is (records.go's refusedWhileHeld): the mark would be lost at the
// restart, as the edit's would (editHire). A hired GM's row, where Bring back is (bringBackHere), is Bring back's to
// start again, with its conversation: marked failed, it would no longer be offered (RT1266R5 B1). A hire from before
// the update (hireFromBefore, by hookKeys and updateAt: sweepUpdateAt) is Setup's to name for hiring again.
func deskMayHaveEnded(h Hire, hookKeys map[string]string, updateAt int64) bool {
	if hireFromBefore(h, hookKeys, updateAt) {
		return false
	}
	if h.Role == gmRole && bringBackHere() {
		return false
	}
	if !isOpen(h) || h.TmuxSocket == "" || h.ViaLauncher || h.Engine != "" || h.T3Session != "" {
		return false
	}
	if startUnderWay(h.ID) || hireWatched(h.ID) || t3TakingOver(h.ID) || deskHeldNow(h.ID) || recordsHeldOnly() {
		return false
	}
	return !deskProcessLeft(h)
}

// hireSockets are hires' sockets.
func hireSockets(hires []Hire) []string {
	sockets := make([]string, 0, len(hires))
	for _, h := range hires {
		sockets = append(sockets, h.TmuxSocket)
	}
	return sockets
}

// sweepDeadDesks marks failed, once as the core starts, every open desk whose session is provably gone (above): one
// registry write for all of them, a line each in the event log, and one on Setup. Each is looked at first without a
// lock, its socket tried over about a second, then again under the registry's, its socket tried once more with no
// wait: only the row as it was looked at, its session still gone and nothing holding it, is marked. A launcher's row
// is never looked at, so no launcher's window is asked about.
func (d *Deck) sweepDeadDesks() {
	updateAt := sweepUpdateAt()
	file := readRegistry(registryPath(), false)
	var looked []Hire
	for _, h := range file.hires {
		if deskMayHaveEnded(h, file.hookKeys, updateAt) {
			looked = append(looked, h)
		}
	}
	gone := socketsGone(hireSockets(looked), deadDeskTries)
	ended := slices.DeleteFunc(looked, func(h Hire) bool { return !gone[h.TmuxSocket] })
	if len(ended) == 0 {
		return
	}
	var marked []Hire
	err := updateRegistry(func(f *registryFile) {
		marked = nil
		var again []int
		var sockets []string
		for _, h := range ended {
			i := slices.IndexFunc(f.hires, func(r Hire) bool { return r.ID == h.ID })
			if i >= 0 && sameDeskRow(f.hires[i], h) && deskMayHaveEnded(f.hires[i], f.hookKeys, updateAt) {
				again, sockets = append(again, i), append(sockets, f.hires[i].TmuxSocket)
			}
		}
		still := socketsGone(sockets, 1)
		for _, i := range again {
			if !still[f.hires[i].TmuxSocket] {
				continue
			}
			f.hires[i].State = "failed"
			f.hires[i].Notes = firstRunes(strings.Join(slices.DeleteFunc([]string{deadDeskNote, f.hires[i].Notes}, func(s string) bool { return s == "" }), "\n"), longestNotes)
			marked = append(marked, f.hires[i])
		}
	})
	if err != nil {
		log.Printf("hires: %d desks' sessions had ended, but the registry couldn't be written to mark them: %v", len(ended), err)
		return
	}
	for _, h := range marked {
		d.events.append(eventEntry{At: time.Now().UnixMilli(), Kind: eventKindDeadDesk, Folder: projectFolder(h), Detail: deadDeskLine(h)})
	}
	line := ""
	switch {
	case len(marked) == 1:
		line = deadDeskLine(marked[0])
	case len(marked) > 1:
		line = strconv.Itoa(len(marked)) + " desks' sessions had ended when Smolcorp started, so they're marked failed now. Nothing of them was removed."
	}
	if line != "" {
		deadDesksLine.Lock()
		deadDesksLine.line = line
		deadDesksLine.Unlock()
	}
}

// sameDeskRow is whether now is still the row looked at: the same state, socket and recorded processes.
func sameDeskRow(now, was Hire) bool {
	return now.State == was.State && now.TmuxSocket == was.TmuxSocket && now.TmuxServer == was.TmuxServer &&
		now.TmuxPane == was.TmuxPane && now.TmuxPaneStarted == was.TmuxPaneStarted && now.Started == was.Started
}
