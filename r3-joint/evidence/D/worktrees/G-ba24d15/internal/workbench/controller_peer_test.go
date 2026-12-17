package workbench

import (
	"context"
	"encoding/binary"
	"errors"
	"net"
	"testing"
)

func TestControllerPeerTable(t *testing.T) {
	// A literal ESTABLISHED record: 127.0.0.1:0x3456 to 127.0.0.1:0xabcd.
	row := []byte{5, 0, 0, 0, 127, 0, 0, 1, 0x34, 0x56, 0, 0,
		127, 0, 0, 1, 0xab, 0xcd, 0, 0, 0x78, 0x56, 0x34, 0x12}
	table := func(rows ...[]byte) []byte {
		b := binary.LittleEndian.AppendUint32(nil, uint32(len(rows)))
		for _, r := range rows {
			b = append(b, r...)
		}
		return b
	}
	matches := func(b []byte) bool { return controllerTCPTableMatches(b, 0x3456, 0xabcd, 0x12345678) }
	if !matches(table(make([]byte, 24), row)) {
		t.Fatal("valid server endpoint not recognized")
	}
	for _, n := range []int{0, 7, 9, 15, 17, 20} {
		other := append([]byte(nil), row...)
		other[n] ^= 1
		if matches(table(other)) {
			t.Fatalf("accepted wrong state, address, port or owner at offset %d", n)
		}
	}
	for _, bad := range [][]byte{nil, {255, 255, 255, 255}, table(), table(row[:23]), table(row, row)} {
		if matches(bad) {
			t.Fatal("accepted truncated, ambiguous or empty table")
		}
	}
	if controllerTCPTableMatches(table(row), 0xabcd, 0x3456, 0x12345678) {
		t.Fatal("accepted the client endpoint as the server")
	}
}

func TestControllerPeerRejectsAddressChanges(t *testing.T) {
	dial := controllerDialer(17777, 23)
	for _, target := range []string{"localhost:17777", "[::1]:17777", "127.0.0.1:17778", "127.0.0.2:17777"} {
		if conn, err := dial(context.Background(), "tcp", target); conn != nil || !errors.Is(err, errControllerPeer) {
			t.Fatal("unexpected controller destination accepted", target)
		}
	}
}

type controllerTestConn struct {
	net.Conn
	closed bool
}

func (c *controllerTestConn) Close() error { c.closed = true; return nil }
func (*controllerTestConn) LocalAddr() net.Addr {
	return &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 53321}
}
func (*controllerTestConn) RemoteAddr() net.Addr {
	return &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 17777}
}

func TestControllerPeerRejectClosesBeforeUse(t *testing.T) {
	for _, accepted := range []bool{true, false} {
		c := new(controllerTestConn)
		checked := false
		got, err := checkedControllerConn(c, 17777, 5432, func(server, client uint16, pid uint32) bool {
			checked = server == 17777 && client == 53321 && pid == 5432
			return accepted
		})
		if !checked || (accepted && (got != c || err != nil || c.closed)) ||
			(!accepted && (got != nil || !errors.Is(err, errControllerPeer) || !c.closed)) {
			t.Fatalf("incorrect disposition for owner match=%t", accepted)
		}
	}
}
