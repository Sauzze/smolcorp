//go:build !windows

package desktop

// trayIcon: Linux's tray takes a PNG as it is.
func trayIcon(png []byte) []byte { return png }

// trayBalloon: the Mac and Linux show no tray notice of a let-in (gmremember.go's trayNotice).
var trayBalloon func(title, text string) error
