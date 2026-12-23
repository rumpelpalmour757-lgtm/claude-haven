package main

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"fmt"
	"io"
	"net"
	"testing"
	"time"
)

// Exercise actual TCP streams and UDP datagrams without changing the production
// peer allowlist. These tests never dial a configured address or a fixed port.
func TestLabLoopbackSockets(t *testing.T) {
	for _, family := range []string{"4", "6"} {
		t.Run("IPv"+family, func(t *testing.T) {
			ip := net.IPv4(127, 0, 0, 1)
			if family == "6" {
				ip = net.IPv6loopback
			}
			bindFailed := func(proto string, err error) {
				t.Helper()
				if family == "6" {
					t.Skipf("IPv6 %s loopback unavailable; no IPv6 result: %v", proto, err)
				}
				t.Fatal(err)
			}
			tcp, err := net.ListenTCP("tcp"+family, &net.TCPAddr{IP: ip})
			if err != nil {
				bindFailed("TCP", err)
			}
			defer tcp.Close()
			udp, err := net.ListenUDP("udp"+family, &net.UDPAddr{IP: ip})
			if err != nil {
				bindFailed("UDP", err)
			}
			defer udp.Close()

			dial := func(proto string) (net.Conn, error) {
				d := net.Dialer{Timeout: labTimeout, KeepAlive: -1}
				switch proto {
				case "tcp":
					d.LocalAddr = &net.TCPAddr{IP: ip}
					return d.Dial("tcp"+family, tcp.Addr().String())
				case "udp":
					d.LocalAddr = &net.UDPAddr{IP: ip}
					return d.Dial("udp"+family, udp.LocalAddr().String())
				}
				return nil, fmt.Errorf("unexpected test protocol")
			}
			for _, tc := range []struct {
				name  string
				fault byte
				want  [3]labResult
			}{
				{"paired", 0, [3]labResult{labReply, labReply, labReply}},
				{"bad-baseline-tcp", 'B', [3]labResult{}},
				{"bad-baseline-udp", 'D', [3]labResult{}},
				{"bad-old-tcp", 'R', [3]labResult{labUnknown, labReply, labReply}},
				{"bad-new-tcp", 'N', [3]labResult{labReply, labOpened, labReply}},
				{"bad-udp", 'U', [3]labResult{labReply, labReply, labUnknown}},
				{"oversized-udp", '+', [3]labResult{labReply, labReply, labUnknown}},
			} {
				if !t.Run(tc.name, func(t *testing.T) {
					var key [16]byte
					rand.Read(key[:])
					done := make(chan error, 1)
					go func() { done <- serveLabLoopback(tcp, udp, key[:], tc.fault) }()
					old := labBaseline(dial, key[:])
					var got [3]labResult
					if old != nil {
						got = labRepeat(old, dial, key[:])
						old.Close()
					}
					if err := <-done; err != nil {
						t.Fatal(err)
					}
					if (old == nil) != (tc.fault == 'B' || tc.fault == 'D') || got != tc.want {
						t.Fatalf("baseline=%t repeat=%v, expected repeat=%v", old != nil, got, tc.want)
					}
				}) {
					return
				}
			}
		})
	}
}

// Five ordered messages. B and R must be on the same connection; N requires
// a second accept. An error in the responder must never pass a negative case.
func serveLabLoopback(tcp *net.TCPListener, udp *net.UDPConn, key []byte, fault byte) error {
	tag := func(role byte, data []byte) []byte {
		m := hmac.New(sha256.New, key)
		m.Write([]byte("HL1"))
		m.Write([]byte{role})
		m.Write(data)
		return m.Sum(nil)
	}
	until := time.Now().Add(2 * labTimeout)
	if err := tcp.SetDeadline(until); err != nil {
		return err
	}
	if err := udp.SetDeadline(until); err != nil {
		return err
	}
	var stream *net.TCPConn
	for _, stage := range []byte("BDRNU") {
		var buf [50]byte
		var sender *net.UDPAddr
		var n int
		var err error
		if stage == 'B' || stage == 'N' {
			stream, err = tcp.AcceptTCP()
			if err != nil {
				return err
			}
			defer stream.Close()
			if !stream.RemoteAddr().(*net.TCPAddr).IP.IsLoopback() {
				return fmt.Errorf("nonlocal TCP peer")
			}
			if err = stream.SetDeadline(until); err != nil {
				return err
			}
		}
		if stage == 'D' || stage == 'U' {
			n, sender, err = udp.ReadFromUDP(buf[:])
			if err == nil && !sender.IP.IsLoopback() {
				return fmt.Errorf("nonlocal UDP peer")
			}
		} else {
			n, err = io.ReadFull(stream, buf[:49])
		}
		if err != nil {
			return err
		}
		if n != 49 || buf[0] != stage || !hmac.Equal(buf[17:49], tag('Q', buf[:17])) {
			return fmt.Errorf("unexpected request at stage %c", stage)
		}
		reply := tag('A', buf[:49])
		if stage == fault {
			reply[0] ^= 1
		}
		if stage == 'U' && fault == '+' {
			reply = append(reply, 0)
		}
		if sender != nil {
			n, err = udp.WriteToUDP(reply, sender)
		} else {
			n, err = stream.Write(reply)
		}
		if err != nil {
			return err
		}
		if n != len(reply) {
			return io.ErrShortWrite
		}
		if stage == fault && (stage == 'B' || stage == 'D') {
			return nil
		}
	}
	return nil
}
