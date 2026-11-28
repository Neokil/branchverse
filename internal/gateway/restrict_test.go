package gateway_test

import (
	"errors"
	"io"
	"log/slog"
	"net"
	"net/netip"
	"slices"
	"testing"

	"github.com/Neokil/branchverse/internal/gateway"
)

// connection pretends to have arrived on a particular local address.
type connection struct {
	net.Conn

	local  net.Addr
	closed *[]string
}

func (c connection) LocalAddr() net.Addr  { return c.local }
func (c connection) RemoteAddr() net.Addr { return c.local }

func (c connection) Close() error {
	*c.closed = append(*c.closed, c.local.String())
	return nil
}

type queue struct {
	net.Listener

	connections []net.Conn
}

func (q *queue) Accept() (net.Conn, error) {
	if len(q.connections) == 0 {
		return nil, errors.New("listener closed")
	}
	next := q.connections[0]
	q.connections = q.connections[1:]
	return next, nil
}

func TestRestrict(t *testing.T) {
	var closed []string
	source := &queue{}
	for _, address := range []string{
		"172.18.0.2",        // the front network
		"172.19.0.2",        // a preview network
		"::ffff:172.18.0.2", // the front network on a dual-stack socket
		"::ffff:172.19.0.2", // a preview network on a dual-stack socket
		"127.0.0.1",         // the host itself
		"::1",               // the host itself
		"fd00::2",           // an allowed IPv6 address
		"fd01::2",           // a preview network with IPv6
	} {
		local := net.TCPAddrFromAddrPort(netip.AddrPortFrom(netip.MustParseAddr(address), 8080))
		source.connections = append(source.connections, connection{local: local, closed: &closed})
	}
	listener := gateway.Restrict(source, []netip.Addr{
		netip.MustParseAddr("172.18.0.2"), netip.MustParseAddr("fd00::2"),
	}, slog.New(slog.NewTextHandler(io.Discard, nil)))

	var accepted []string
	for {
		conn, err := listener.Accept()
		if err != nil {
			break
		}
		accepted = append(accepted, conn.LocalAddr().String())
	}

	// net.TCPAddr prints IPv4-mapped addresses in their short form.
	want := []string{"172.18.0.2:8080", "172.18.0.2:8080", "127.0.0.1:8080", "[::1]:8080", "[fd00::2]:8080"}
	if !slices.Equal(accepted, want) {
		t.Errorf("accepted %v, want %v", accepted, want)
	}
	if want := []string{"172.19.0.2:8080", "172.19.0.2:8080", "[fd01::2]:8080"}; !slices.Equal(closed, want) {
		t.Errorf("closed %v, want %v", closed, want)
	}
}
