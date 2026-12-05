//go:build windows

package desktop

import (
	"errors"
	"os"
	"runtime"
	"strings"
	"testing"
	"time"

	"fyne.io/systray"
)

// Windows' balloon, for real: systray's ShowBalloon (our addition, third_party/systray) on a tray icon of the test's
// own, with no picture. Before the tray is up it says so; once it's up, Shell_NotifyIcon takes the balloon, a title
// and a text too long for it among them (cut to fit, never inside a surrogate pair). A balloon shows on the screen, so
// this runs only on GitHub's Windows runner (GITHUB_ACTIONS=true), never on a person's computer. If the runner's
// session has no taskbar to put an icon on, the tray never comes up: the row skips and says so.
func TestOnWindowsShowBalloonShowsOnTheTraysOwnIcon(t *testing.T) {
	if os.Getenv("GITHUB_ACTIONS") != "true" {
		t.Skip("a real balloon shows on the screen: this row runs only on GitHub's Windows runner")
	}
	if err := systray.ShowBalloon("Smolcorp", "Too early."); !errors.Is(err, systray.ErrTrayNotReadyYet) {
		t.Fatalf("before the tray is up: %v, want systray.ErrTrayNotReadyYet", err)
	}
	ready, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		// The tray's window gets its messages on the thread that made it.
		runtime.LockOSThread()
		systray.Run(func() { close(ready) }, nil)
	}()
	select {
	case <-ready:
	case <-time.After(30 * time.Second):
		t.Skip("the tray didn't come up in 30 s: this session has no taskbar to put an icon on (systray logged why)")
	}
	t.Cleanup(func() {
		systray.Quit()
		select {
		case <-done:
		case <-time.After(30 * time.Second):
			t.Error("the tray didn't stop 30 s after Quit")
		}
	})
	// 254 units, then an emoji's two: the text's room ends between them, so the cut goes before the emoji.
	long := strings.Repeat("a", 254) + "\U0001F600"
	for _, b := range [][2]string{{"Smolcorp", "Your General Manager came back in without a click."}, {strings.Repeat("t", 70), long}} {
		if err := systray.ShowBalloon(b[0], b[1]); err != nil {
			t.Errorf("ShowBalloon(%q, %d bytes): %v", b[0], len(b[1]), err)
		}
	}
}
