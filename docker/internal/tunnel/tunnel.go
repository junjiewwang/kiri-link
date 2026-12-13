// Package tunnel speaks kiri-link's UDP wire protocol: the server on
// the Mac (kiri-link-vm's sibling, kiri-link) and the client in
// the VM exchange datagrams that are either a heartbeat or a raw IP packet.
//
//	heartbeat   one byte, 0x00
//	packet      anything else, starting with the IP header
package tunnel

import (
	"context"
	"net"
	"sync/atomic"
	"time"
)

// MTU is the tunnel's, kiri-link-vm's default.
const MTU = 1400

// Kind classifies a datagram.
type Kind int

const (
	// Heartbeat says the sender is alive; from a client, it makes the server
	// take it as its client.
	Heartbeat Kind = iota + 1
	// Packet is an IP packet, IPv4 or IPv6, as it was sent.
	Packet
)

// Datagram is one datagram from the tunnel. Packet shares the Conn's buffer:
// copy what must outlive the next Recv.
type Datagram struct {
	Kind   Kind
	Packet []byte
}

// datagramConn is what the tunnel needs from its socket: a connected UDP
// socket has it, and so can a test's in-memory one.
type datagramConn interface {
	net.Conn
	SetReadDeadline(t time.Time) error
}

// Conn is the VM end of the tunnel. One goroutine calls Recv; any number may
// send.
type Conn struct {
	pc           datagramConn
	lastActivity atomic.Int64

	buf []byte
}

// Dial connects to the server on the Mac, given as "host:port".
func Dial(address string) (*Conn, error) {
	udpAddr, err := net.ResolveUDPAddr("udp", address)
	if err != nil {
		return nil, err
	}
	c, err := net.DialUDP("udp", nil, udpAddr)
	if err != nil {
		return nil, err
	}
	return NewConn(c), nil
}

// NewConn wraps a connected datagram socket.
func NewConn(c datagramConn) *Conn {
	return &Conn{pc: c, buf: make([]byte, 65535)}
}

// LocalAddr is this end's address, as the server sees it.
func (c *Conn) LocalAddr() net.Addr {
	return c.pc.LocalAddr()
}

// SendHello is the handshake: it makes the server take this end as its client.
func (c *Conn) SendHello() error {
	return c.send([]byte{0})
}

// SendPacket sends an IP packet to the server.
func (c *Conn) SendPacket(ip []byte) error {
	return c.send(ip)
}

func (c *Conn) send(b []byte) error {
	_, err := c.pc.Write(b)
	c.lastActivity.Store(time.Now().UnixNano())
	return err
}

// KeepAlive sends a heartbeat whenever nothing was sent for idle, until ctx
// is done. The server keeps a silent client; the relay in front of it may
// not, so the heartbeat keeps the path open.
func (c *Conn) KeepAlive(ctx context.Context, every, idle time.Duration) {
	ticker := time.NewTicker(every)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if time.Since(time.Unix(0, c.lastActivity.Load())) >= idle {
				_ = c.SendHello()
			}
		}
	}
}

// Close closes the socket.
func (c *Conn) Close() error {
	return c.pc.Close()
}

// Recv reads the next datagram, skipping heartbeats. Packet shares the
// Conn's buffer: copy what must outlive the next Recv.
func (c *Conn) Recv() (Datagram, error) {
	for {
		b, err := c.read()
		if err != nil {
			return Datagram{}, err
		}
		if kindOf(b) == Heartbeat {
			continue
		}
		return Datagram{Kind: Packet, Packet: b}, nil
	}
}

func kindOf(b []byte) Kind {
	if len(b) == 1 && b[0] == 0 {
		return Heartbeat
	}
	return Packet
}

func (c *Conn) read() ([]byte, error) {
	n, err := c.pc.Read(c.buf)
	if err != nil {
		return nil, err
	}
	c.lastActivity.Store(time.Now().UnixNano())
	return c.buf[:n], nil
}
