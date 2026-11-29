//go:build !darwin

package desktop

// agentParent is a process's parent and its program's name, as nearestAgent walks up for a headless run's agent:
// from /proc on Linux, from a snapshot of the processes on Windows (processParent).
func agentParent(pid int) (parent int, name string, ok bool) { return processParent(pid) }
