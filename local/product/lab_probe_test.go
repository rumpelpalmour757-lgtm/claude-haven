package main

import (
	"bytes"
	"crypto/hmac"
	"encoding/hex"
	"errors"
	"io"
	"net"
	"net/netip"
	"os"
	"strings"
	"testing"
	"time"
)

func TestLabRejectsUnsafePeerAndSubnet(t *testing.T) {
	for _, pair := range []struct {
		src, peer string
		valid     bool
	}{
		{"192.168.7.2/24", "192.168.7.3", true},
		{"172.16.2.2/12", "172.30.2.3", true},
		{"10.1.1.2/8", "10.1.1.3", true},
		{"fd19::2/64", "fd19::3", true},
		{"10.1.1.2/8", "10.1.1.2", false},
		{"10.1.1.2/8", "127.0.0.1", false},
		{"0.0.0.0/0", "10.1.1.2", false},
		{"192.168.1.1/24", "192.168.1.255", false},
		{"192.168.1.1/25", "192.168.1.127", false},
		{"192.168.1.141/25", "192.168.1.128", false},
		{"192.168.1.1/24", "192.168.2.2", false},
		{"fd19::2/64", "fd19::", false},
		{"fd19::2/64", "fd19::3%eth0", false},
		{"fd19::2/64", "::ffff:192.168.1.2", false},
		{"fd19::2/64", "2001:db8::1", false},
		{"172.16.1.2/11", "172.17.1.2", false},
	} {
		if labPair(netip.MustParsePrefix(pair.src), netip.MustParseAddr(pair.peer)) != pair.valid {
			t.Fatalf("unexpected pair %v", pair)
		}
	}
}

func TestLabCancellationAndInvalidHosts(t *testing.T) {
	for _, host := range []string{"", "0.0.0.0", "::", "224.0.0.1", "example.com", "2001:db8::1", "1.1.1.1", "192.168.2.10/24", "10.0.0.255", "127.0.0.1"} {
		count := 0
		labProbe(func(prompt string) string {
			count++
			if count == 1 {
				if host == "" {
					return "0"
				}
				return "1"
			}
			if count > 2 {
				t.Fatal("asked for additional data")
			}
			return host
		}, func(string) (session, bool) { t.Fatal("no role check before valid selection"); return session{}, false })
		if host == "" && count != 1 {
			t.Fatal("consent skipped")
		}
	}
}

func TestLabPythonVectors(t *testing.T) {
	// Fixed offline vector from lab_echo.tag with a test key equal to the nonce.
	key := make([]byte, 16)
	for i := range key {
		key[i] = byte(i)
	}
	p := append([]byte{'B'}, key...)
	p = append(p, labTag(key, 'Q', p)...)
	if hex.EncodeToString(labTag(key, 'A', p)) != "c2daf8cb566cc57a9ff3831fc3dbcb5e9229bd038045f9b84019de9dc40a0efc" {
		t.Fatal("wire format mismatch")
	}
}

// In-memory channels only. A reconnect during the old-flow check breaks the sequence.
func labFixture(t *testing.T, key []byte, script []string, broken byte) labDial {
	t.Helper()
	step := 0
	t.Cleanup(func() {
		if step != len(script) {
			t.Errorf("dial count %d", step)
		}
	})
	return func(network string) (net.Conn, error) {
		if step >= len(script) {
			t.Fatal("unexpected dial")
		}
		stages := script[step]
		step++
		if (network == "udp") != (stages == "D" || stages == "U") {
			t.Fatal("wrong transport")
		}
		a, b := net.Pipe()
		go func() {
			defer b.Close()
			b.SetDeadline(time.Now().Add(time.Second))
			for i := range stages {
				buf := make([]byte, 49)
				if _, err := io.ReadFull(b, buf); err != nil {
					return
				}
				if !hmac.Equal(buf[17:], labTag(key, 'Q', buf[:17])) || buf[0] != stages[i] {
					return
				}
				ans := labTag(key, 'A', buf)
				if buf[0] == broken {
					ans[0] ^= 0xff
				}
				if _, err := b.Write(ans); err != nil {
					return
				}
			}
		}()
		return a, nil
	}
}

func TestLabKeepsSameConnectionAndChecksProof(t *testing.T) {
	key := bytes.Repeat([]byte{1}, 16)
	for _, broken := range []byte{0, 'R', 'N', 'U'} {
		dial := labFixture(t, key, []string{"BR", "D", "N", "U"}, broken)
		old := labBaseline(dial, key)
		if old == nil {
			t.Fatal("baseline failed")
		}
		result := labRepeat(old, dial, key)
		old.Close()
		for i, stage := range []byte("RNU") {
			expected := labReply
			if stage == broken {
				expected = labUnknown
				if stage == 'N' {
					expected = labOpened
				}
			}
			if result[i] != expected {
				t.Fatalf("unexpected evidence for %c", stage)
			}
		}
	}
	if !strings.Contains(labText(labUnknown), "不能证明阻断") || !strings.Contains(labText(labOpened), "TCP 已连通") {
		t.Fatal("inconclusive result misrepresented")
	}
}

func TestLabNoRepeatWithoutAuthenticatedBaseline(t *testing.T) {
	key := bytes.Repeat([]byte{1}, 16)
	for _, bad := range []byte{'B', 'D'} {
		script := []string{"B"}
		if bad == 'D' {
			script = append(script, "D")
		}
		if c := labBaseline(labFixture(t, key, script, bad), key); c != nil {
			c.Close()
			t.Fatal("bad baseline accepted")
		}
	}
	fail := func(string) (net.Conn, error) { return nil, errors.New("timeout") }
	if labBaseline(fail, key) != nil || labOnce(fail, "tcp", key, 'N') != labUnknown || labOnce(fail, "udp", key, 'U') != labUnknown {
		t.Fatal("failure counted as evidence")
	}
}

func TestLabRefusalNotTimeoutOrProof(t *testing.T) {
	for _, network := range []string{"tcp", "udp"} {
		dial := func(string) (net.Conn, error) {
			return nil, &net.OpError{Op: "dial", Net: network, Err: os.ErrPermission}
		}
		v := labOnce(dial, network, make([]byte, 16), 'U')
		if v != labDenied || !strings.Contains(labText(v), "原因待核实") {
			t.Fatal("explicit refusal lost")
		}
		dial = func(string) (net.Conn, error) { return nil, os.ErrDeadlineExceeded }
		if labOnce(dial, network, make([]byte, 16), 'U') != labUnknown {
			t.Fatal("timeout classified as denial")
		}
	}
}
