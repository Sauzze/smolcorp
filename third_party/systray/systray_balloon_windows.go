// Smolcorp's addition to fyne.io/systray v1.12.2 (SMOLCORP.md): a balloon on the tray's own icon.

package systray

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

// ShowBalloon shows a balloon with title and text on the tray's icon: Shell_NotifyIcon(NIM_MODIFY) with NIF_INFO.
// It sends a notifyIconData of its own that names the icon by its window and ID, so the tray's own one (its icon,
// tooltip and flags) is left as it was, and a later SetIcon, SetTooltip or Explorer restart doesn't show it again.
// What doesn't fit (63 UTF-16 units of title, 255 of text) is cut.
func ShowBalloon(title, text string) error {
	if !wt.isReady() {
		return ErrTrayNotReadyYet
	}
	const NIF_INFO = 0x00000010
	const NIIF_INFO = 0x00000001
	t, err := windows.UTF16FromString(title)
	if err != nil {
		return err
	}
	b, err := windows.UTF16FromString(text)
	if err != nil {
		return err
	}
	wt.muNID.RLock()
	nid := notifyIconData{Wnd: wt.nid.Wnd, ID: wt.nid.ID, Flags: NIF_INFO, InfoFlags: NIIF_INFO}
	wt.muNID.RUnlock()
	nid.Size = uint32(unsafe.Sizeof(nid))
	copyCut(nid.InfoTitle[:], t)
	copyCut(nid.Info[:], b)
	return nid.modify()
}

// copyCut copies the NUL-ended s into the zeroed dst, cut to leave dst's last unit a NUL, and never between the two
// halves of a surrogate pair.
func copyCut(dst, s []uint16) {
	n := len(s) - 1
	if n > len(dst)-1 {
		n = len(dst) - 1
		if s[n-1] >= 0xd800 && s[n-1] < 0xdc00 {
			n--
		}
	}
	copy(dst, s[:n])
}
