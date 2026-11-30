package desktop

import (
	"errors"
	"io"
	"io/fs"
	"path/filepath"
	"slices"

	"github.com/Sauzze/smolcorp/internal/sandbox"
)

// A desk's profile generation (IMG1, the image drop's design §3.4): the first line of its own hires/<id>/sandbox.sb,
// which only the core writes (the desk's profile denies it writing there), says what its sandbox holds. A desk takes
// what the owner sends it only from a profile at sandbox.ProfileGenStartBelow or later; one started before, on a profile
// with no line (generation 0), is restarted first. Only the desk's own profile is read: no other desk's counts.

// profileHeadMost is how much of a profile is read for its first line, which is far shorter.
const profileHeadMost = 256

// deskProfileGeneration is the generation desk id's own profile in support says, and whether it says one: 0 for a
// profile from before the line, or no profile at all; false for a first line the core didn't write as it is, or a
// profile it won't read (a link anywhere on its way, a hard link, not a plain file: openHireFile's rules).
func deskProfileGeneration(support, id string) (int, bool) {
	if !oneName(id) {
		return 0, false
	}
	file, _, err := openHireFile(support, filepath.Join(hireFolder(support, id), "sandbox.sb"))
	if errors.Is(err, fs.ErrNotExist) {
		return 0, true
	}
	if err != nil {
		return 0, false
	}
	defer file.Close()
	head := make([]byte, profileHeadMost)
	n, err := io.ReadFull(file, head)
	if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) {
		return 0, false
	}
	return sandbox.ProfileGeneration(head[:n])
}

// Setup's "Restart to apply" for a desk whose own profile is from before the images (RT126IMGDR4's N1). The hired
// General Manager isn't restarted there, so its row says when it started, with no "Restart" (RT126IMG1 O1): the
// row's hint says to fire it and hire it again (restartRefusal).
const (
	imageRestartWords = "Restart to apply: it started before the update that lets it take images."
	imageRestartGM    = "It started before the update that lets it take images."
	imageRestartAlso  = "It also started before the update that lets it take images."
)

// imageRestartTags are the running Claude Code desks in their sandbox whose own profile is below
// sandbox.ProfileGenStartBelow (or says no generation), by id, each with imageRestartWords (the GM: imageRestartGM): from
// the hires' records and their own profiles alone, so a desk started before the core's own start (the update's) is
// tagged as one started since. A restart writes its profile again, and the tag goes. None while images are off (photoOn): Setup names no
// feature this version leaves off.
func imageRestartTags(hires []Hire, roles []Role) map[string]string {
	tags := map[string]string{}
	if !photoOn || !desksSandboxedHere {
		return tags
	}
	for _, h := range hires {
		if !isOpen(h) || !inSandbox(h) {
			continue
		}
		agent := Claude
		if i := slices.IndexFunc(roles, func(r Role) bool { return r.ID == h.Role }); i >= 0 {
			agent = agentOrClaude(roles[i].Agent)
		}
		if agent != Claude {
			continue // only Claude Code desks take images: a restart wouldn't change that
		}
		gen, ok := deskProfileGeneration(supportDir, h.ID)
		switch {
		case ok && gen >= sandbox.ProfileGenStartBelow:
		case h.Role == gmRole:
			tags[h.ID] = imageRestartGM
		default:
			tags[h.ID] = imageRestartWords
		}
	}
	return tags
}
