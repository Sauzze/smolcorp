//go:build darwin

package desktop

import (
	"bytes"
	"encoding/binary"
	"path/filepath"

	"golang.org/x/sys/unix"
)

// agentParent is a process's parent and its program's name, as nearestAgent walks up for a headless run's agent:
// read from the kernel (sysctl), in the hook's own process, with no ps. A desk's sandbox may not let /bin/ps run
// (macOS 27), and the hook then fell back to its own parent; this needs no program started.
//
// The name is the file name of the process's argv[0] (kern.procargs2), as ps's comm gave it. Not the kernel's short
// name (p_comm), which is the file it ran after any link: a native Claude Code install runs ~/.local/bin/claude, a
// link to a file named for its version, so p_comm reads "2.1.332" where argv[0] reads "claude" (RT126HOOK1261 N1).
// p_comm is only the fallback, for a process whose arguments can't be read (another user's, for one).
func agentParent(pid int) (parent int, name string, ok bool) {
	k, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	if err != nil || int(k.Proc.P_pid) != pid {
		return 0, "", false
	}
	if args, err := unix.SysctlRaw("kern.procargs2", pid); err == nil {
		name = argv0Name(args)
	}
	if name == "" {
		comm := k.Proc.P_comm[:]
		if end := bytes.IndexByte(comm, 0); end >= 0 {
			comm = comm[:end]
		}
		name = string(comm)
	}
	return int(k.Eproc.Ppid), name, true
}

// argv0Name is the file name of argv[0] in a kern.procargs2 answer, or "": the answer is argc (an int32 in the Mac's
// own byte order), the path the program was run from, NULs up to the next word, then argv[0], ending in a NUL.
func argv0Name(args []byte) string {
	if len(args) < 4 || int32(binary.NativeEndian.Uint32(args)) < 1 {
		return ""
	}
	rest := args[4:]
	end := bytes.IndexByte(rest, 0)
	if end < 0 {
		return ""
	}
	rest = bytes.TrimLeft(rest[end:], "\x00")
	end = bytes.IndexByte(rest, 0)
	if end <= 0 {
		return ""
	}
	return filepath.Base(string(rest[:end]))
}
