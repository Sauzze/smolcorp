//go:build !windows && !(darwin && cgo)

package desktop

// thisProcessSandboxed: no desk runs in a sandbox here (off a Mac not yet, and a Mac build without cgo starts none:
// internal/sandbox's run_nocheck_darwin.go), so `smolcorp tmux` goes by a desk's keys alone.
func thisProcessSandboxed() (sandboxed, known bool) { return false, true }
