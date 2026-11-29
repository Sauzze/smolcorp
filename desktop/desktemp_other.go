//go:build !darwin

package desktop

import "os"

// clearDeskTempFlags clears nothing off a Mac: no desk there runs in a sandbox yet, and Linux's immutable flag needs
// root.
func clearDeskTempFlags(*os.Root) bool { return false }
