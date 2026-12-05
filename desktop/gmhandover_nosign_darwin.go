//go:build darwin && !cgo

package desktop

// Without cgo nothing can ask macOS whose program a run is (the app's own build has it: scripts/build-app.sh), so no
// handover gives the GM's token: it fails closed (gmhandover.go).
func gmRunSigned(gmRun, string, string) (bool, uint32) { return false, 0 }

func gmOwnSigning() gmSigning { return gmSigning{} }
