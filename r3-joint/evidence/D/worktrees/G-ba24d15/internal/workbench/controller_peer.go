package workbench

import (
	"context"
	"encoding/binary"
	"errors"
	"net"
)

var errControllerPeer = errors.New("无法确认本机后台连接的进程身份，已拒绝连接")

// The HTTP client must not write the launch token or a cookie until the
// connection itself is checked. A check on a listener before dialing would
// leave a race even if the port and address were both correct.
func controllerDialer(port, pid int) func(context.Context, string, string) (net.Conn, error) {
	address := controllerAddress(port)
	dialer := net.Dialer{Timeout: controllerRequestTimeout}
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		if (network != "tcp" && network != "tcp4") || addr != address ||
			port < 1024 || port > 65535 || pid < 1 || uint64(pid) > 0xffffffff {
			return nil, errControllerPeer
		}
		conn, err := dialer.DialContext(ctx, "tcp4", address)
		if err != nil {
			return nil, err
		}
		return checkedControllerConn(conn, port, uint32(pid), controllerPeerOwner)
	}
}

func checkedControllerConn(conn net.Conn, port int, pid uint32, owns func(uint16, uint16, uint32) bool) (net.Conn, error) {
	client, ok := conn.LocalAddr().(*net.TCPAddr)
	if !ok || !client.IP.Equal(net.IPv4(127, 0, 0, 1)) || client.Port < 1 || client.Port > 65535 ||
		client.Port == port || conn.RemoteAddr().String() != controllerAddress(port) ||
		!owns(uint16(port), uint16(client.Port), pid) {
		conn.Close()
		return nil, errControllerPeer
	}
	return conn, nil
}

// MIB_TCPTABLE_OWNER_PID has a DWORD row count followed by 24-byte IPv4
// rows. State and PID are native little endian. Address bytes and the low
// two bytes of each port field are in network order. Match only the server
// end of this exact connection, never a listener or another client.
func controllerTCPTableMatches(table []byte, server, client uint16, pid uint32) bool {
	const rowSize, established, loopback = 24, 5, 0x7f000001
	if len(table) < 4 || server == 0 || client == 0 || server == client || pid == 0 {
		return false
	}
	n := binary.LittleEndian.Uint32(table)
	table = table[4:]
	if uint64(n) > uint64(len(table)/rowSize) {
		return false
	}
	found := false
	for range n {
		row := table[:rowSize]
		table = table[rowSize:]
		if binary.LittleEndian.Uint32(row) != established ||
			binary.BigEndian.Uint32(row[4:]) != loopback || binary.BigEndian.Uint16(row[8:]) != server ||
			binary.BigEndian.Uint32(row[12:]) != loopback || binary.BigEndian.Uint16(row[16:]) != client {
			continue
		}
		if found || binary.LittleEndian.Uint32(row[20:]) != pid {
			return false
		}
		found = true
	}
	return found
}
