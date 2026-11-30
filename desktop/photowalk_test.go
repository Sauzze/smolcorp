//go:build !windows

package desktop

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The start's link check and the photos folder the core keeps unlisted (FXPHOTOWALK). Folder modes shut a folder here;
// Windows' access lists are its own (photo_unlisted_windows.go), and the check passes over its photos folder by the
// same path.

// stageAndSend stages an image for desk h1 and sends it, as the office does on a Mac: kept in the photos folder (left
// unlisted, 0300, as the real code leaves it), then copied into the desk's inbox. It gives the photo's folder in the
// photos folder, and the photo's path, and opens the photos folder again when the test ends, for the temp folder to go.
func stageAndSend(t *testing.T, tr linkTree) (string, string) {
	t.Helper()
	photos := filepath.Join(tr.support, photosFolder)
	t.Cleanup(func() { _ = os.Chmod(photos, 0o700) })
	folder := randomHex(16)
	kept, err := keepPhoto(tr.support, folder, ".png", []byte("standin picture"))
	if err != nil {
		t.Fatal(err)
	}
	if info, err := os.Lstat(photos); err != nil || info.Mode().Perm() != 0o300 {
		t.Fatalf("the photos folder after an image was staged: %v %v, want 0300", info.Mode(), err)
	}
	if _, err := copyToInbox(tr.support, "h1", folder, filepath.Base(kept)); err != nil {
		t.Fatal(err)
	}
	return folder, kept
}

// The customer's sequence: an image sent from the office, then a hire. The photos folder is left unlisted, and the
// desk still starts, with the image still staged and after it is gone. Before FXPHOTOWALK every start after the first
// image was refused: "Smolcorp couldn't check …/photos, which it keeps from desks (permission denied), so the desk
// didn't start."
func TestAfterAnImageIsSentADeskStillStarts(t *testing.T) {
	tr := newLinkTree(t)
	pl, pol := tr.places(), tr.policy(t)
	folder, _ := stageAndSend(t, tr)
	if _, err := checkLinks(pol, pl); err != nil {
		t.Fatalf("a hire after an image was sent: %v", err)
	}
	removePhotoFolder(tr.support, folder) // the image's folder goes once it was read; the photos folder stays unlisted
	if info, err := os.Lstat(filepath.Join(tr.support, photosFolder)); err != nil || info.Mode().Perm() != 0o300 {
		t.Fatalf("the photos folder after its image went: %v %v, want 0300", info.Mode(), err)
	}
	if _, err := checkLinks(pol, pl); err != nil {
		t.Fatalf("a hire after the image went: %v", err)
	}
}

// Every other folder the walk can't list still refuses the start in couldntCheck's words, with the photos folder
// unlisted beside it: one named like it, one named photos elsewhere in the support folder, another desk's folder, and
// one of the owner's.
func TestAnotherFolderTheLinkCheckCantListStillRefusesTheStart(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root lists every folder")
	}
	tr := newLinkTree(t)
	pl, pol := tr.places(), tr.policy(t)
	stageAndSend(t, tr)
	for _, shut := range []string{
		filepath.Join(tr.support, photosFolder+"x"), filepath.Join(tr.support, "hires", photosFolder),
		filepath.Join(tr.support, "hires", "h2"), filepath.Join(tr.home, ".config", "git"),
	} {
		if err := os.MkdirAll(shut, 0o700); err != nil {
			t.Fatal(err)
		}
		writeFile(t, filepath.Join(shut, "inside"), "standin")
		if err := os.Chmod(shut, 0o300); err != nil {
			t.Fatal(err)
		}
		_, err := checkLinks(pol, pl)
		if err := os.Chmod(shut, 0o700); err != nil {
			t.Fatal(err)
		}
		want := "Smolcorp couldn't check " + shut + ", which it keeps from desks (permission denied), so the desk didn't start."
		if err == nil || err.Error() != want {
			t.Errorf("%s unlisted: %v, want %q", shut, err, want)
		}
	}
}

// The pass-over is the photos folder at the top of a support folder, the core's or another's, by its whole path, and
// nothing else.
func TestTheLinkCheckPassesOverThePhotosFolderAlone(t *testing.T) {
	base := t.TempDir()
	support, other := filepath.Join(base, "support"), filepath.Join(base, "test-copy")
	for _, c := range []struct {
		folder string
		want   bool
	}{
		{filepath.Join(support, photosFolder), true}, {filepath.Join(other, photosFolder), true},
		{filepath.Join(support, photosFolder) + string(filepath.Separator), true},
		{filepath.Join(support, photosFolder, "abc"), false}, {filepath.Join(support, "hires", photosFolder), false},
		{filepath.Join(support, photosFolder+"x"), false}, {filepath.Join(support, "x"+photosFolder), false},
		{filepath.Join(base, photosFolder), false}, {support, false}, {filepath.Join(base, "elsewhere", photosFolder), false},
		{filepath.Join(support, "Photos"), false},
	} {
		if got := photosSkipped([]string{support, other, ""}, c.folder); got != c.want {
			t.Errorf("%s: %v, want %v", c.folder, got, c.want)
		}
	}
}

// A second name of a key planted while the photos folder is unlisted is still caught: in a kept folder the walk
// lists, and in the photos folder itself, where the walk meets the key at its own name. A second name there of a file
// the check would replace is a name it didn't meet (X12LINK1). Nothing is replaced.
func TestASecondNamePlantedBesideThePhotosIsStillCaught(t *testing.T) {
	tr := newLinkTree(t)
	pl, pol := tr.places(), tr.policy(t)
	folder, _ := stageAndSend(t, tr)
	key, guard := filepath.Join(tr.support, "setup-key"), filepath.Join(tr.support, "hire-guard.json")
	for _, c := range []struct{ target, at, want string }{
		{key, filepath.Join(tr.support, "hires", "h2", "other-name"), "has a second name on this"},
		{key, filepath.Join(tr.support, "recaps", "other-name"), "has a second name on this"},
		{key, filepath.Join(tr.support, photosFolder, folder, "other-name"), "has a second name on this"},
		{key, filepath.Join(tr.support, photosFolder, "other-name"), "has a second name on this"},
		{guard, filepath.Join(tr.support, photosFolder, folder, "other-name"), "has a second name in a place Smolcorp doesn't look in at a start (2 names, 1 of them where it looks)"},
	} {
		if err := os.MkdirAll(filepath.Dir(c.at), 0o700); err != nil && !os.IsExist(err) {
			t.Fatal(err)
		}
		if err := os.Link(c.target, c.at); err != nil {
			t.Fatal(err)
		}
		replaced, err := checkLinks(pol, pl)
		if err := os.Remove(c.at); err != nil {
			t.Fatal(err)
		}
		if err == nil || !strings.Contains(err.Error(), c.want) || len(replaced) > 0 {
			t.Errorf("%s as a second name of %s: %v (replaced %v), want %q", c.at, c.target, err, replaced, c.want)
		}
	}
	if _, err := checkLinks(pol, pl); err != nil {
		t.Fatalf("with every second name gone: %v", err)
	}
}
