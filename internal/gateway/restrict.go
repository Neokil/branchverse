package gateway

import (
	"log/slog"
	"net"
	"net/netip"
)

type restricted struct {
	net.Listener

	allowed map[netip.Addr]bool
	logger  *slog.Logger
}

// Restrict closes connections that arrived neither on the loopback interface
// nor on one of the allowed addresses. Branchverse joins the networks of its
// previews, whose containers must not be able to call it: that would bypass the
// access control in front of Branchverse. Addresses are refused unless listed,
// so a network that is joined later is closed from the first moment.
func Restrict(listener net.Listener, allowed []netip.Addr, logger *slog.Logger) net.Listener {
	set := make(map[netip.Addr]bool, len(allowed))
	for _, address := range allowed {
		set[address.Unmap()] = true
	}
	return &restricted{Listener: listener, allowed: set, logger: logger}
}

// Accept implements net.Listener.
func (l *restricted) Accept() (net.Conn, error) {
	for {
		conn, err := l.Listener.Accept()
		if err != nil {
			return nil, err
		}
		if l.permits(conn.LocalAddr()) {
			return conn, nil
		}
		l.logger.Debug("connection refused", "local", conn.LocalAddr(), "remote", conn.RemoteAddr())
		if err := conn.Close(); err != nil {
			l.logger.Debug("close refused connection", "error", err)
		}
	}
}

func (l *restricted) permits(local net.Addr) bool {
	tcp, ok := local.(*net.TCPAddr)
	if !ok {
		return false
	}
	address := tcp.AddrPort().Addr().Unmap().WithZone("")
	return address.IsLoopback() || l.allowed[address]
}
