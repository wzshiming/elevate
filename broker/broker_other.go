//go:build !darwin && !freebsd && !linux && !windows

package broker

import (
	"errors"
	"fmt"
	"net"
	"runtime"
)

// Listen reports errors.ErrUnsupported: the Server cannot tell who connects on this system.
func (s *Server) Listen(path string) (net.Listener, error) {
	return nil, fmt.Errorf("broker: listen on %s: %w", runtime.GOOS, errors.ErrUnsupported)
}

// peerUser reports errors.ErrUnsupported.
func peerUser(net.Conn) (string, error) {
	return "", fmt.Errorf("broker: peer credentials on %s: %w", runtime.GOOS, errors.ErrUnsupported)
}
