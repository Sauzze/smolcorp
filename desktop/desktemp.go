package desktop

import (
	"errors"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"

	"github.com/Sauzze/smolcorp/internal/sandbox"
)

// A temp folder per desk (FXCLAUDETMP, RT126IMGDR1's B1 and O1). Claude Code keeps each session's own files under
// $CLAUDE_CODE_TMPDIR, else /tmp, in claude-<uid>/<its folder as a name>/<session>/: the images pasted into it
// (images/), its background commands' output (tasks/) and its scratchpad. Without the variable every desk, the GM, the
// GM by hand and the owner's own sessions share /tmp/claude-<uid>, and its files' 0600 keeps nothing apart: they all
// run as the owner. So every Claude Code desk the engine starts gets its own, hires/<id>/tmp in the support folder,
// which the core makes before the desk starts and takes away at its fire, as its Claude folder. On a Mac its sandbox
// writes and reads below it, and nowhere in the shared folder (internal/sandbox's "its own temp folder" and "Claude
// Code's shared temp folder, whole"). Off a Mac, where no desk starts in a sandbox yet, the variable alone keeps the
// desks' files apart by their paths: a desk that looks for another's can still read it there.
//
// Claude Code makes claude-<uid> in it itself, 0700, and refuses one that is a link or another user's (its nF): the
// folder the core makes is a folder, never a link, 0700 and the owner's, so both checks pass.

// deskTempEnvironment is the variable Claude Code takes its temp folder from.
const deskTempEnvironment = "CLAUDE_CODE_TMPDIR"

// errDeskTemp is why a desk gets no temp folder of its own: its start is refused.
var errDeskTemp = errors.New("Smolcorp couldn't make the hire's own temp folder")

// deskTempFolder is desk hireID's own temp folder in support.
func deskTempFolder(support, hireID string) string {
	return filepath.Join(hireFolder(support, hireID), sandbox.OwnTempName)
}

// makeDeskTemp makes desk hireID's own temp folder in its own folder, which must be there, and returns its path. One
// left from an earlier start of the desk is kept, its files with it, when it is a folder of the owner's, and made 0700
// again; anything else there (a link, a file, another user's folder) refuses the start and is left as it is. Its own
// folder is opened one name after another from the support folder, never through a link, hires/<id> itself included
// (RT126CLAUDETMP O4: a desk that ran unsandboxed could have made that a link to another desk's folder), and the
// folder is made and looked at from there.
func makeDeskTemp(support, hireID string) (string, error) {
	if !oneName(hireID) {
		return "", errDeskTemp
	}
	root, err := openHireFolder(support, []string{"hires", hireID})
	if err != nil {
		return "", errDeskTemp
	}
	defer root.Close()
	if err := root.Mkdir(sandbox.OwnTempName, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
		return "", errDeskTemp
	}
	info, err := root.Lstat(sandbox.OwnTempName)
	if err != nil || !info.IsDir() || ownedByAnother(info) {
		return "", errDeskTemp
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o700 {
		// Through the root, as the folder it just looked at: Root.Chmod follows no link out of the desk's own folder.
		if root.Chmod(sandbox.OwnTempName, 0o700) != nil {
			return "", errDeskTemp
		}
	}
	return deskTempFolder(support, hireID), nil
}

// removeDeskTemp takes desk hireID's own temp folder away, at its fire, a start that failed, or the core's start for a
// desk that is gone (sweepDeskTemps). It is reached as makeDeskTemp reaches it, never through a link at hires/<id>,
// and links in it are removed as links, never followed. Its own sandbox lets the desk set a file's flags below it
// (chflags uchg, RT126CLAUDETMP O2), which makes the removal fail: they are cleared, never through a link, and the
// removal tried again; one that still fails is logged, and the core's next start tries again. An ID that isn't one
// name removes nothing.
func removeDeskTemp(support, hireID string) {
	if !oneName(hireID) {
		return
	}
	root, err := openHireFolder(support, []string{"hires", hireID})
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			log.Printf("hire: %s's own temp folder wasn't taken away: its own folder couldn't be opened (%v)", hireID, err)
		}
		return
	}
	defer root.Close()
	err = root.RemoveAll(sandbox.OwnTempName)
	if err != nil && clearDeskTempFlags(root) {
		err = root.RemoveAll(sandbox.OwnTempName)
	}
	if err != nil {
		log.Printf("hire: %s's own temp folder wasn't taken away: %v", hireID, err)
	}
}

// deskTempSkipped is whether folder is a desk's own temp folder in a support folder, <support>/hires/<id>/tmp, which
// the start's link check passes over as it passes over a GM's workspace (gmWorkspaceSkipped; RT126CLAUDETMP B1).
// Claude Code keeps every session's scratchpad there, where a desk clones a repo or runs npm install as ordinary work,
// and its background commands' output: walked at each desk's start, all desks' together would pass linkCheckMost and
// refuse every start, naming a file in another desk's scratchpad. What the walk no longer looks at is the folder's own
// files, which only that desk writes:
//   - Other desks can neither read nor write it (the support folder's row), so they can't link into it, nor could a
//     desk started before FXCLAUDETMP (the same row in its older profile).
//   - The desk itself can't put in it a second name of a file it can't read or write: its profile refuses a hard link
//     whenever either name is denied, and its own folder's other files (its brief, fence, Claude settings) are.
//   - So a second name there of the setup key, another desk's file or the desk's own fence is one a process outside
//     any sandbox made (the desk itself run unsandboxed, say), and the walk still meets that file's other name and
//     refuses the start, or counts the name it didn't meet (X12LINK1).
func deskTempSkipped(supports []string, folder string) bool {
	if filepath.Base(folder) != sandbox.OwnTempName {
		return false
	}
	id := filepath.Base(filepath.Dir(folder))
	return oneName(id) && slices.ContainsFunc(supports, func(s string) bool { return s != "" && filepath.Clean(folder) == deskTempFolder(s, id) })
}

// deskTempsSwept is whether a new deck takes away, as it starts, the temp folders of desks that are gone
// (sweepDeskTemps): the app's always does. The tests' decks don't (isolate): a test sweeps itself.
var deskTempsSwept = true

// sweepDeskTemps takes away, once as the core starts, before any desk can start, the own temp folder of every desk in
// support's hires folder that is gone (RT126CLAUDETMP O2): one the registry marks fired, whose fire couldn't take it
// away, and one it doesn't name at all, whose start stopped half way with the core. A desk the registry marks failed
// keeps its own, as it keeps its other files. A plain hire's folder (plain-…) is its launcher's, which takes it away
// whole when it ends, or the next plain hire's start does once its launcher is gone (reapLaunchersGone): a launcher
// may outlive the core. A registry that can't be read names no desk, so nothing is swept then.
func sweepDeskTemps(support string) {
	path := filepath.Join(support, "registry.json")
	file := readRegistry(path, false)
	if brokenRegistry(path) || len(file.hires) == 0 {
		return // a registry lost or set aside: every desk would look gone
	}
	alive := map[string]bool{}
	for _, h := range file.hires {
		if h.State != "fired" {
			alive[h.ID] = true
		}
	}
	hires, err := openHireFolder(support, []string{"hires"})
	if err != nil {
		return
	}
	dir, err := hires.Open(".")
	hires.Close()
	if err != nil {
		return
	}
	entries, _ := dir.ReadDir(-1)
	dir.Close()
	for _, entry := range entries {
		id := entry.Name()
		if !entry.IsDir() || !oneName(id) || alive[id] || strings.HasPrefix(id, "plain-") {
			continue
		}
		if _, err := os.Lstat(deskTempFolder(support, id)); err == nil {
			removeDeskTemp(support, id)
		}
	}
}

// claudeSharedTemps are Claude Code's shared temp folders, as a Mac desk's Places name them (sandbox.Places'
// ClaudeTemps): claude-<uid> in /tmp, and in the folder the core's own CLAUDE_CODE_TMPDIR names, when it names a whole
// path, each with its parent resolved as the kernel finds it (/tmp is /private/tmp). The owner's sessions started
// from Smolcorp's environment keep theirs in the second.
func claudeSharedTemps(getenv func(string) string) []string {
	name := "claude-" + strconv.Itoa(os.Getuid())
	temps := []string{filepath.Join(physical("/tmp"), name)}
	if own := getenv(deskTempEnvironment); filepath.IsAbs(own) {
		if temp := filepath.Join(physical(filepath.Clean(own)), name); !slices.Contains(temps, temp) {
			temps = append(temps, temp)
		}
	}
	return temps
}
