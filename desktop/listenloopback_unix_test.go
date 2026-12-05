//go:build !windows

package desktop

import (
	"context"
	"net"
	"syscall"
)

// reuseListen listens on address with SO_REUSEADDR set: the taker of listenloopback_test.go, as a program that means to
// share the port would.
func reuseListen(address string) (net.Listener, error) {
	config := net.ListenConfig{Control: func(_, _ string, raw syscall.RawConn) error {
		var err error
		if controlErr := raw.Control(func(fd uintptr) {
			err = syscall.SetsockoptInt(int(fd), syscall.SOL_SOCKET, syscall.SO_REUSEADDR, 1)
		}); controlErr != nil {
			return controlErr
		}
		return err
	}}
	return config.Listen(context.Background(), "tcp", address)
}
