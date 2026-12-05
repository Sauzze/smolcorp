//go:build darwin && !cgo

package desktop

import "net/http"

// askerMacLookHere: without cgo nothing can ask macOS about the asker (the app's own build has it:
// scripts/build-app.sh), so nothing is read and every login is a click.
func askerMacLookHere(*http.Request) (askerMacLook, bool) { return askerMacLook{}, false }
