//go:build darwin && cgo

package desktop

/*
#include <unistd.h>

// libsystem_sandbox's check, as deskreap_darwin.go declares it (no public header has it).
enum sandbox_filter_type { SANDBOX_FILTER_NONE };
int sandbox_check(pid_t, const char *operation, enum sandbox_filter_type, ...);

// Whether this process is in a sandbox: 1 in one, 0 in none, -1 not answered. No operation asks only that.
static int smolcorpSelfSandboxed(void) {
	int r = sandbox_check(getpid(), NULL, SANDBOX_FILTER_NONE);
	return r == 0 || r == 1 ? r : -1;
}
*/
import "C"

// thisProcessSandboxed is macOS's answer to whether this process runs in a sandbox, as a desk's does (`smolcorp tmux`
// refuses there), and whether it answered.
func thisProcessSandboxed() (sandboxed, known bool) {
	switch C.smolcorpSelfSandboxed() {
	case 1:
		return true, true
	case 0:
		return false, true
	}
	return false, false
}
