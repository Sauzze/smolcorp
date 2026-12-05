package desktop

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// The release this tree is, and its Mac app's build number. A release's bump changes both, with every string
// TestReleaseVersionStringsNameThisRelease reads, and moves the release before it into releaseBuildsGivenOut.
const (
	thisRelease      = "1.26.6"
	thisReleaseBuild = 53
)

// releaseBuildsGivenOut: Mac builds that went out already, each with the version it says. Smolcorp has no update check
// of its own: updates are by hand, and where two copies share the bundle id, macOS takes the one with the higher build
// number (CFBundleVersion) as the newer. So the build number decides, and each release's must be above every one here.
// 44 went out as a build of 1.26.1, and 47 as a build of 1.26.2, that aren't published here: a private build given out
// is listed once it's out, as the public ones are. 46 was never built or given out, so it isn't listed.
//
// A private build of a release (the signed public tree with a layer of its own laid on again) adds the public build to
// this list and sets thisReleaseBuild to its own number, beside Info.plist's, in its own layer: this row then holds it
// above both. In the public tree, thisReleaseBuild is the public build. 51 and 52 are kept for private builds of 1.26.5
// only, so they fit only over 1.26.5's tree (50); a private build of a later release takes a number above that
// release's.
var releaseBuildsGivenOut = []struct {
	version string
	build   int
}{{"1.26.0", 41}, {"1.26.1", 43}, {"1.26.1", 44}, {"1.26.2", 45}, {"1.26.2", 47}, {"1.26.3", 48}, {"1.26.4", 49},
	{"1.26.5", 50}}

// FXVERSION1262: every string that states the release's version says thisRelease in the tree that gets signed, so what
// is signed is what ships, with nothing changed at publish time: the Mac app's short version and build number
// (Resources/Info.plist, which build-app.sh and release-desktop.sh also read for the command line's and the Windows and
// Linux builds' version), the version publish-release.sh publishes, and the release notes' title, the first line. None
// may still name the previous release, the notes' second title. The release gate runs this with its own tests (gate 5,
// -run '^TestRelease'). A release named in a comment, a doc or earlier notes is history, and isn't read here.
func TestReleaseVersionStringsNameThisRelease(t *testing.T) {
	read := func(parts ...string) string {
		t.Helper()
		data, err := os.ReadFile(filepath.Join(append([]string{".."}, parts...)...))
		if err != nil {
			t.Fatal(err)
		}
		return strings.ReplaceAll(string(data), "\r\n", "\n")
	}
	// one is the single match of re in text, or "" when there are none or more than one.
	one := func(re, text string) string {
		m := regexp.MustCompile(re).FindAllStringSubmatch(text, -1)
		if len(m) != 1 {
			return ""
		}
		return m[0][1]
	}

	notes := read("RELEASE-NOTES.md")
	titles := regexp.MustCompile(`(?m)^# Smolcorp (\S+)`).FindAllStringSubmatch(notes, -1)
	if len(titles) < 2 {
		t.Fatalf("RELEASE-NOTES.md has %d titles (# Smolcorp <version>), want this release's and the one before", len(titles))
	}
	previous := titles[1][1]
	first, _, _ := strings.Cut(notes, "\n")
	plist := read("Resources", "Info.plist")
	plistValue := func(key string) string {
		return one(`<key>`+key+`</key>\s*<string>([^<]*)</string>`, plist)
	}

	for _, place := range []struct{ name, says string }{
		{"RELEASE-NOTES.md's title (its first line)", one(`^# Smolcorp (\S+)(?: \(beta\))?$`, first)},
		{"Resources/Info.plist's CFBundleShortVersionString", plistValue("CFBundleShortVersionString")},
		{"scripts/publish-release.sh's VERSION", one(`(?m)^VERSION="([^"]*)"$`, read("scripts", "publish-release.sh"))},
	} {
		switch place.says {
		case thisRelease:
		case previous:
			t.Errorf("%s still says %s, the previous release (RELEASE-NOTES.md's second title): it must say %s",
				place.name, previous, thisRelease)
		case "":
			t.Errorf("%s isn't there once: it must say %s", place.name, thisRelease)
		default:
			t.Errorf("%s says %s, not this release's %s", place.name, place.says, thisRelease)
		}
	}
	if previous == thisRelease {
		t.Errorf("RELEASE-NOTES.md's second title says %s, this release: the first must be this release's alone", previous)
	}

	if got := plistValue("CFBundleVersion"); got != strconv.Itoa(thisReleaseBuild) {
		t.Errorf("Resources/Info.plist's CFBundleVersion is %q, not %d, this release's build number", got, thisReleaseBuild)
	}
	this, err := versionParts(thisRelease)
	if err != nil {
		t.Fatal(err)
	}
	listed := false
	for _, out := range releaseBuildsGivenOut {
		if thisReleaseBuild <= out.build {
			t.Errorf("this release's build number %d isn't above %d, given out already as a build of %s: a Mac with that "+
				"build wouldn't take this one as newer", thisReleaseBuild, out.build, out.version)
		}
		was, err := versionParts(out.version)
		if err != nil {
			t.Fatal(err)
		}
		if compareVersions(this, was) < 0 {
			t.Errorf("this release, %s, is older than %s, given out already as build %d", thisRelease, out.version, out.build)
		}
		listed = listed || out.version == previous
	}
	if !listed {
		t.Errorf("the previous release, %s, isn't in releaseBuildsGivenOut: add its build there when bumping", previous)
	}
}

// versionParts reads a release's version, such as 1.26.2, as its three numbers.
func versionParts(version string) ([3]int, error) {
	var parts [3]int
	fields := strings.Split(version, ".")
	if len(fields) != 3 {
		return parts, fmt.Errorf("%q isn't a version of three numbers", version)
	}
	for i, field := range fields {
		n, err := strconv.Atoi(field)
		if err != nil || n < 0 || strconv.Itoa(n) != field {
			return parts, fmt.Errorf("%q isn't a version of three numbers", version)
		}
		parts[i] = n
	}
	return parts, nil
}

// compareVersions is below 0 when a is older than b, 0 when they're the same, above 0 when a is newer.
func compareVersions(a, b [3]int) int {
	for i := range a {
		if a[i] != b[i] {
			return a[i] - b[i]
		}
	}
	return 0
}
