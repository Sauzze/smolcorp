//go:build darwin && !cgo

package desktop

import (
	"errors"
	"net"
	"net/http"
)

// askingProgramHere: without cgo nothing can ask macOS which program asked (the app's own build has it:
// scripts/build-app.sh), so every ask is taken as one that may be a hire's, and the window says so (askprogram.go).
func askingProgramHere(*http.Request) askAsker { return askAsker{sandbox: sandboxUnknown} }

// CoreHoldsConn: without cgo nothing can ask macOS who holds a connection, so nothing is sent with the GM's token
// (askprogram_darwin.go's).
func CoreHoldsConn(conn net.Conn, kind string) error { return coreHolds(conn, "", kind) }

func coreHolds(net.Conn, string, string) error {
	return errors.New("this smolcorp can't check that what listens on Smolcorp's port is Smolcorp")
}
