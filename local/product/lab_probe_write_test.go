package main

import (
	"net"
	"os"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"
)

// Inject a fault only at the socket boundary. labOnce still builds and writes
// the real request, and must close each new socket without retrying the write.
type labFaultConn struct {
	net.Conn
	deadlineErr, writeErr error
	written               int
	writes, reads, closes int
}

func (c *labFaultConn) SetDeadline(time.Time) error { return c.deadlineErr }
func (c *labFaultConn) Write([]byte) (int, error) {
	c.writes++
	return c.written, c.writeErr
}
func (c *labFaultConn) Read([]byte) (int, error) {
	c.reads++
	return 0, os.ErrPermission
}
func (c *labFaultConn) Close() error {
	c.closes++
	return nil
}

func TestLabWritePermission(t *testing.T) {
	native := syscall.EACCES
	if runtime.GOOS == "windows" {
		native = syscall.Errno(10013) // WSAEACCES
	}
	for _, tc := range []struct {
		name, network string
		stage         byte
		conn          labFaultConn
		want          labResult
		writes, reads int
	}{
		{"udp-repeat", "udp", 'U', labFaultConn{writeErr: &net.OpError{Op: "write", Net: "udp", Err: os.ErrPermission}}, labDenied, 1, 0},
		{"udp-baseline", "udp", 'D', labFaultConn{writeErr: os.ErrPermission}, labDenied, 1, 0},
		{"native", "udp", 'U', labFaultConn{writeErr: &net.OpError{Op: "write", Net: "udp", Err: os.NewSyscallError("sendto", native)}}, labDenied, 1, 0},
		{"deadline", "udp", 'U', labFaultConn{deadlineErr: os.ErrPermission}, labUnknown, 0, 0},
		{"write-timeout", "udp", 'U', labFaultConn{writeErr: os.ErrDeadlineExceeded}, labUnknown, 1, 0},
		{"short-write", "udp", 'U', labFaultConn{written: 1}, labUnknown, 1, 0},
		{"partial", "udp", 'U', labFaultConn{written: 1, writeErr: os.ErrPermission}, labUnknown, 1, 0},
		{"read-denied", "udp", 'U', labFaultConn{written: 49}, labUnknown, 1, 1},
		{"tcp-already-open", "tcp", 'N', labFaultConn{writeErr: os.ErrPermission}, labOpened, 1, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dial := func(string) (net.Conn, error) { return &tc.conn, nil }
			got := labOnce(dial, tc.network, make([]byte, 16), tc.stage)
			if got != tc.want || tc.conn.writes != tc.writes || tc.conn.reads != tc.reads || tc.conn.closes != 1 {
				t.Fatalf("got result=%d writes=%d reads=%d closes=%d, want %d/%d/%d/1", got, tc.conn.writes, tc.conn.reads, tc.conn.closes, tc.want, tc.writes, tc.reads)
			}
		})
	}
}

func TestLabUDPWriteDeniedAfterBaseline(t *testing.T) {
	key := make([]byte, 16)
	dial := labFixture(t, key, []string{"BR", "D", "N"}, 0)
	old := labBaseline(dial, key)
	if old == nil {
		t.Fatal("baseline failed")
	}
	defer old.Close()
	fault := &labFaultConn{writeErr: os.ErrPermission}
	repeat := func(network string) (net.Conn, error) {
		if network == "udp" {
			return fault, nil
		}
		return dial(network)
	}
	got := labRepeat(old, repeat, key)
	if got != [3]labResult{labReply, labReply, labDenied} || fault.writes != 1 || fault.reads != 0 || fault.closes != 1 {
		t.Fatalf("unexpected repeat evidence %v, UDP writes=%d reads=%d closes=%d", got, fault.writes, fault.reads, fault.closes)
	}
	if text := labText(got[2]); !strings.Contains(text, "发送") || !strings.Contains(text, "原因待核实") {
		t.Fatalf("UDP refusal misrepresented: %q", text)
	}
}
