package desktop

import (
	"path/filepath"
	"strings"
)

// Where a desk starts below its worktree (FXSTARTBELOW, RT126IMG2CR1 N1): a hire into <repo>/sub with a worktree
// starts in <tree>/sub, and its Claude Code applies the project settings there and in each folder above at its start.
// Its profile holds that folder and each up to the tree (sandbox.Places.Starts), so the desk can't put it aside; and
// each start keeps the folder's identity in the desk's own folder, which only the core writes, so the image scan reads
// the settings of the very folder the desk started in, or none: a folder moved, or another (or a link) in its place
// since, refuses (fail closed).

// startIDName is the file in a desk's own folder that keeps its start folder's identity (folderIdentity), on a Mac
// (keepStartID).
const startIDName = "start-folder"

// startFolderHeld is whether folder, where hire h starts as checkedStart gives it, is the one its last start kept: always
// for a hire that starts at its tree or has none; else only while it resolves to itself (no link at it or on its way
// from the tree) and is still the folder whose identity its start kept.
func startFolderHeld(h Hire, folder string) bool {
	if h.Worktree.none() || h.Repo == "" || folder == filepath.Clean(h.Worktree.stored) {
		return true
	}
	kept, err := readHireFile(supportDir, filepath.Join(hireFolder(supportDir, h.ID), startIDName), 256)
	identity := strings.TrimSuffix(string(kept), "\n")
	return err == nil && identity != "" && resolvesToItself(folder) && folderIdentity(folder) == identity
}
