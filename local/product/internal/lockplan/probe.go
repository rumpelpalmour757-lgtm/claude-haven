package lockplan

import (
	"crypto/rand"
	"io"
	"net"
	"time"
)

// Loopback is a local control, NOT proof of off-host traffic or app safety.
// No DNS, external destinations, shell, or shared services are used here.
func Loopback() uint8 {
	var m uint8
	for i, c := range []struct{ family, addr string }{{"tcp4", "127.0.0.1:0"}, {"tcp6", "[::1]:0"}} {
		if tcp(c.family, c.addr) {
			m |= 1 << i
		}
	}
	for i, c := range []struct{ family, addr string }{{"udp4", "127.0.0.1:0"}, {"udp6", "[::1]:0"}} {
		if udp(c.family, c.addr) {
			m |= 1 << (i + 2)
		}
	}
	return m
}
func tcp(network, addr string) bool {
	socket, e := net.Listen(network, addr)
	if e != nil {
		return false
	}
	defer socket.Close()
	deadline := time.Now().Add(1300 * time.Millisecond)
	if socket.(*net.TCPListener).SetDeadline(deadline) != nil {
		return false
	}
	d := net.Dialer{Deadline: deadline}
	out, e := d.Dial(network, socket.Addr().String())
	if e != nil {
		return false
	}
	defer out.Close()
	in, e := socket.Accept()
	if e != nil {
		return false
	}
	defer in.Close()
	if in.RemoteAddr().String() != out.LocalAddr().String() || out.SetDeadline(deadline) != nil || in.SetDeadline(deadline) != nil {
		return false
	}
	var a, b [16]byte
	rand.Read(a[:])
	if _, e = out.Write(a[:]); e != nil {
		return false
	}
	_, e = io.ReadFull(in, b[:])
	return e == nil && a == b
}
func udp(network, addr string) bool {
	local, e := net.ResolveUDPAddr(network, addr)
	if e != nil {
		return false
	}
	in, e := net.ListenUDP(network, local)
	if e != nil {
		return false
	}
	defer in.Close()
	deadline := time.Now().Add(850 * time.Millisecond)
	d := net.Dialer{Deadline: deadline}
	out, e := d.Dial(network, in.LocalAddr().String())
	if e != nil {
		return false
	}
	defer out.Close()
	if out.SetDeadline(deadline) != nil || in.SetDeadline(deadline) != nil {
		return false
	}
	var a, b [16]byte
	rand.Read(a[:])
	if _, e = out.Write(a[:]); e != nil {
		return false
	}
	n, from, e := in.ReadFromUDP(b[:])
	return e == nil && n == len(b) && from.String() == out.LocalAddr().String() && a == b
}
