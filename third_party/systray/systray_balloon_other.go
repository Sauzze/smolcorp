//go:build !windows

// Smolcorp's addition to fyne.io/systray v1.12.2 (SMOLCORP.md): a balloon on the tray's own icon, on Windows only.

package systray

import "errors"

// ShowBalloon shows a balloon on the tray's icon on Windows. Elsewhere there's none: it shows nothing and says so.
func ShowBalloon(title, text string) error {
	return errors.New("systray: no balloon on this system")
}
