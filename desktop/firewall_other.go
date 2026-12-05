//go:build !windows

package desktop

import (
	"errors"
	"fmt"
	"net"
	"syscall"
	"time"
)

// listenEveryHere opens port on every interface, as a plain socket: off Windows the system itself, or the exact
// sockets beside it on a Mac, keep other programs from the port (listen.go's loopbackBesideEverywhere).
func listenEveryHere(port int) (net.Listener, error) {
	return net.Listen("tcp", fmt.Sprintf(":%d", port))
}

// listenAddressHere opens one address of a scope that names its addresses, as a plain socket: off Windows another
// program can't bind it again beside Smolcorp's.
func listenAddressHere(address string) (net.Listener, error) { return net.Listen("tcp", address) }

// portInUseHere is whether err says another socket holds the address already.
func portInUseHere(err error) bool { return errors.Is(err, syscall.EADDRINUSE) }

// listenInUseWaitHere: off Windows a port in use is said at once. Nothing here holds a port exclusively, so a port
// whose last connections are still closing can be listened on again.
const listenInUseWaitHere = time.Duration(0)

// firewallCheck: only Windows has a firewall Smolcorp sets up.
func firewallCheck(string) *check { return nil }

// fixFirewallFor: nothing to set here.
func fixFirewallFor(string) error { return nil }

// lookAtFirewall: nothing to look at here.
func lookAtFirewall(string) {}
