package tunnel

import (
	"context"
	"net"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// memConn is an in-memory datagram socket with message boundaries, and a read
// deadline, as a connected UDP socket has.
type memConn struct {
	toClient   chan []byte
	fromClient chan []byte
	deadline   atomic.Value // time.Time
	closed     chan struct{}
	closeOnce  sync.Once
}

func newMemConn() *memConn {
	return &memConn{toClient: make(chan []byte, 16), fromClient: make(chan []byte, 16), closed: make(chan struct{})}
}

func (m *memConn) Read(p []byte) (int, error) {
	var expired <-chan time.Time
	if d, ok := m.deadline.Load().(time.Time); ok && !d.IsZero() {
		timer := time.NewTimer(time.Until(d))
		defer timer.Stop()
		expired = timer.C
	}
	select {
	case b := <-m.toClient:
		return copy(p, b), nil
	case <-expired:
		return 0, os.ErrDeadlineExceeded
	case <-m.closed:
		return 0, net.ErrClosed
	}
}

func (m *memConn) Write(p []byte) (int, error) {
	select {
	case <-m.closed:
		return 0, net.ErrClosed
	default:
	}
	select {
	case m.fromClient <- append([]byte(nil), p...):
		return len(p), nil
	case <-m.closed:
		return 0, net.ErrClosed
	}
}

func (m *memConn) Close() error {
	m.closeOnce.Do(func() { close(m.closed) })
	return nil
}

func (m *memConn) LocalAddr() net.Addr {
	return &net.UDPAddr{IP: net.IPv4(192, 168, 65, 3), Port: 40000}
}
func (m *memConn) RemoteAddr() net.Addr {
	return &net.UDPAddr{IP: net.IPv4(198, 19, 248, 254), Port: 2521}
}
func (m *memConn) SetDeadline(time.Time) error       { return nil }
func (m *memConn) SetWriteDeadline(time.Time) error  { return nil }
func (m *memConn) SetReadDeadline(t time.Time) error { m.deadline.Store(t); return nil }

var ipPacket = append([]byte{0x45, 0, 0, 20, 1, 2, 3, 4, 64, 6, 0, 0}, make([]byte, 8)...)

func TestRecvSkipsHeartbeatsAndReturnsPackets(t *testing.T) {
	m, c := newTunnel(t)
	m.toClient <- []byte{0}
	m.toClient <- ipPacket
	m.toClient <- []byte{0x60}

	for _, want := range [][]byte{ipPacket, {0x60}} {
		d, err := c.Recv()
		if err != nil || d.Kind != Packet {
			t.Fatalf("Recv = %+v, %v; want a packet", d, err)
		}
		if string(d.Packet) != string(want) {
			t.Fatalf("packet = % x, want % x", d.Packet, want)
		}
	}
}

func TestSenderSendsHelloPacketsAndHeartbeatsWhenIdle(t *testing.T) {
	m, c := newTunnel(t)

	if err := c.SendHello(); err != nil {
		t.Fatal(err)
	}
	if err := c.SendPacket(ipPacket); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go c.KeepAlive(ctx, 20*time.Millisecond, 5*time.Millisecond)

	written := <-m.fromClient
	if string(written) != "\x00" {
		t.Fatalf("first write = % x, want the hello", written)
	}
	if written = <-m.fromClient; string(written) != string(ipPacket) {
		t.Fatalf("second write = % x, want the packet", written)
	}
	var hello []byte
	for range 10 {
		if hello = <-m.fromClient; hello[0] == 0 && len(hello) == 1 {
			break
		}
	}
	if len(hello) != 1 || hello[0] != 0 {
		t.Fatalf("idle KeepAlive wrote % x, want a heartbeat", hello)
	}
}

func TestRecvReportsAClosedSocketAndSendFails(t *testing.T) {
	m, c := newTunnel(t)

	m.Close()

	if _, err := c.Recv(); err == nil {
		t.Fatal("Recv on a closed socket = nil error")
	}
	if err := c.SendPacket(ipPacket); err == nil {
		t.Fatal("SendPacket on a closed socket = nil error")
	}
}

// newTunnel is the client end of a tunnel over an in-memory socket, m.
func newTunnel(t *testing.T) (*memConn, *Conn) {
	t.Helper()
	m := newMemConn()
	t.Cleanup(func() { m.Close() })
	return m, NewConn(m)
}
