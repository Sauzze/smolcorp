//go:build darwin

package desktop

import (
	"net"

	"golang.org/x/sys/unix"
)

// gmHandOverHere: on a Mac the GM's token is handed over, never put in an environment (gmhandover.go).
const gmHandOverHere = true

// gmProcHere is what the kernel says of process pid (kinfo_proc): its parent and its start time. False for a pid no
// process has, and for one that has ended (waiting for its parent to read its end).
func gmProcHere(pid int) (gmProc, bool) {
	k, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	if err != nil || int(k.Proc.P_pid) != pid || k.Proc.P_stat == 5 { // SZOMB, <sys/proc.h>
		return gmProc{}, false
	}
	return gmProc{parent: int(k.Eproc.Ppid), started: k.Proc.P_starttime.Sec*1_000_000 + int64(k.Proc.P_starttime.Usec)}, true
}

// gmPeerRunHere is the audit token of conn's other end as the kernel has it now (LOCAL_PEERTOKEN).
func gmPeerRunHere(conn net.Conn) (gmRun, bool) {
	unixConn, ok := conn.(*net.UnixConn)
	if !ok {
		return gmRun{}, false
	}
	raw, err := unixConn.SyscallConn()
	if err != nil {
		return gmRun{}, false
	}
	var token auditToken
	read := false
	if raw.Control(func(fd uintptr) { token, read = peerTokenHere(int(fd)) }) != nil || !read {
		return gmRun{}, false
	}
	return gmRun(token), true
}

// gmLookOf is how a handover on conn reads the system: a variable, for the rows' stand-ins.
var gmLookOf = func(conn net.Conn) gmHandOverLook {
	return gmHandOverLook{
		run:  func() (gmRun, bool) { return gmPeerRunHere(conn) },
		proc: gmProcHere,
		ours: func(run gmRun) bool {
			return gmProgramOurs(gmOwnSigning(), func(r, t string) (bool, uint32) { return gmRunSigned(run, r, t) })
		},
	}
}

// gmPaneNow is the hired GM's pane process, while its desk's pane still runs the process its start recorded: its
// pid and start time, read from its own tmux. A variable, for the rows.
var gmPaneNow = func() (int, int64, bool) {
	for _, h := range readRegistry(registryPath(), false).hires {
		if h.Role != gmRole || !isOpen(h) || h.TmuxPane <= 1 {
			continue
		}
		return paneNowOf(h)
	}
	return 0, 0, false
}

// deskPanesNow are the open desks' pane processes now, each while its pane still runs the process its start recorded
// (paneNowOf), for this version's first start (deskCutOver). A variable, for the rows.
var deskPanesNow = func() []deskPane {
	var panes []deskPane
	for _, h := range readRegistry(registryPath(), false).hires {
		if !isOpen(h) || h.TmuxPane <= 1 {
			continue
		}
		if pid, started, ok := paneNowOf(h); ok {
			panes = append(panes, deskPane{hireID: h.ID, pid: pid, started: started})
		}
	}
	return panes
}

// paneNowOf is desk h's pane process, while its pane still runs the process its start recorded: its pid and start
// time, read from its own tmux.
func paneNowOf(h Hire) (int, int64, bool) {
	tmux := hireOwnTmux(h, testCopyPort(), nil)
	if tmux == nil {
		return 0, 0, false
	}
	tmux.run = oneShotTmuxWithin(respawnCheckWait, tmux.program, tmux.guard)
	pid, ok := tmux.panePID()
	proc, read := gmProcHere(pid)
	if !ok || !read || pid != h.TmuxPane || h.TmuxPaneStarted != 0 && proc.started != h.TmuxPaneStarted {
		return 0, 0, false
	}
	return pid, proc.started, true
}

// deskProcStarted is when process pid started (gmProcHere), for a desk's root as it takes its ticket. A variable, for
// the rows.
var deskProcStarted = func(pid int) (int64, bool) {
	proc, ok := gmProcHere(pid)
	return proc.started, ok
}

// wireGMHandOver has the desk-start socket answer this deck's GM and its desks (deskstart.go), and listen at once when
// a root was kept from the last run. This version's first start makes every running desk's keys new and registers its
// root first (deskCutOver). Nothing is served yet.
func (d *Deck) wireGMHandOver() {
	deskCutOver(deskPanesNow)
	deskStarts.handOverTo(d.answerGM, d.rootHired)
	deskStarts.handKeysTo(d.answerDeskKey)
	if d.gmRoot.pid > 1 || len(readRegistry(registryPath(), false).roots) > 0 {
		deskStarts.listenForGM()
	}
}

// answerDeskKey is the answer to a desk's "hire", "hook" or "api" line on conn, its port checked already
// (deskstart.go's handOver): the key, or why not.
func (d *Deck) answerDeskKey(conn net.Conn, kind, startID string) string {
	if startID != "" && !gmStartIDShaped(startID) {
		deskHandOverRefused(kind, deskHandOther)
		return deskHandOther
	}
	key, why := d.handOverDeskKey(gmLookOf(conn), kind, startID)
	if key == "" {
		deskHandOverRefused(kind, why)
		return why
	}
	return key
}

// answerGM is the answer to a "gm" line on conn, its port checked already (deskstart.go's handOver): the token, or
// why not. A start id that isn't one's shape is none this core made (an environment someone changed): refused, as a
// desk's is (answerDeskKey, RTDESKKEYS O5). Smolcorp only ever sets shaped ones (32 hex, newGMStartID), though its
// CLI passes on any printable id a marker holds (internal/gm's validMarker).
func (d *Deck) answerGM(conn net.Conn, startID string) string {
	if startID != "" && !gmStartIDShaped(startID) {
		gmHandOverRefused(gmHandOther)
		return gmHandOther
	}
	token, why := d.handOverGM(gmLookOf(conn), startID)
	if token == "" {
		gmHandOverRefused(why)
		return why
	}
	return token
}

// rootHired makes the hired GM's pane process the root, as it takes its start ticket: the process that started at
// started (deskProcStarted), plan's start id, while the token is still the one made for that start (check).
func (d *Deck) rootHired(pid int, started int64, startID, check string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.rootGM(pid, started, gmRootHired, startID, check)
}

// rootByHand makes the login the owner allowed the root, while token, made for it, is still the GM's and "Allow a
// General Manager started by hand" is still on, and says its start id, or, when it can't, why its GM gets no token (no
// handover then). Switching it off takes a by-hand root away and also ends the token a login was given, but makes no
// new one, so a login allowed just before must not become the root after it (RT1266COMB O2). Switched off, the login is
// told so, and where to turn it on again (gmLoginOff), as its next `smolcorp gm login` would be: not that the GM
// changed, which isn't so (RT1266R1 O-A).
// Never with d.mu held.
func (d *Deck) rootByHand(login gmRoot, token string) (startID, why string) {
	if login.pid <= 1 {
		return "", gmLoginUntold
	}
	id := newGMStartID()
	d.mu.Lock()
	allowed := d.byHandAllowed()
	rooted := allowed && token != "" && d.gmToken == token &&
		d.rootGM(login.pid, login.started, gmRootByHand, id, d.gmCheck())
	d.mu.Unlock()
	switch {
	case !allowed:
		return "", gmLoginOff(d.macHost() != nil, d.ownSettingsWindow())
	case !rooted:
		return "", gmLoginReplaced
	}
	deskStarts.listenForGM()
	return id, ""
}
