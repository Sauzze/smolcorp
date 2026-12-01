package desktop

import (
	"errors"
	"io/fs"
	"log"
	"os"
	"path/filepath"
)

// keepStartID keeps, in desk id's own folder, the identity of starts' first, the folder below its tree it starts in
// as its start spells it, before its profile is written; with none, the file goes. It never refuses a start
// (FXSTARTBELOWR1, RT126STARTBELOW O1, O2): an identity it can't write is taken away, unless that fails too (logged),
// and with none kept the image scan refuses images for that desk in its own words (startFolderHeld). A temp file left
// by a crash goes first.
func keepStartID(id string, starts []string) {
	path := filepath.Join(physical(hireFolder(supportDir, id)), startIDName)
	gone := func(name string) error {
		if err := os.Remove(name); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		return nil
	}
	_ = gone(path + ".new") // a crash's leftover; a write that still fails is said below
	if len(starts) == 0 {
		if err := gone(path); err != nil {
			log.Printf("sandbox: desk %s: its old start folder stays: %v", id, err)
		}
		return
	}
	if err := writeHireFile(path, path+".new", []byte(folderIdentity(starts[0])+"\n")); err != nil {
		log.Printf("sandbox: desk %s: where it starts isn't kept, so it takes no images: %v", id, err)
		if err := errors.Join(gone(path), gone(path+".new")); err != nil {
			log.Printf("sandbox: desk %s: its old start folder stays: %v", id, err)
		}
	}
}
