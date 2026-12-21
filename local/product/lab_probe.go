package main

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"havenlocal/internal/term"
	"io"
	"net"
	"net/netip"
	"os"
	"time"
)

// One fixed peer, no hostname lookup, forwarding or configurable payload.
const (
	labPort    = 47631
	labWindow  = 2 * time.Minute
	labTimeout = 3 * time.Second
)

func labHost(a netip.Addr) bool {
	if !a.IsPrivate() || a.Is4In6() || a.Zone() != "" {
		return false
	}
	if a.Is4() {
		b := a.As4()
		return b[3] != 0 && b[3] != 255
	}
	return true
}

func labPair(local netip.Prefix, peer netip.Addr) bool {
	src := local.Addr()
	if !labHost(src) || !labHost(peer) || !local.Contains(peer) || src == peer {
		return false
	}
	subnet := local.Masked().Addr()
	if !subnet.IsPrivate() || src == subnet || peer == subnet {
		return false
	}
	if src.Is6() {
		return local.Bits() >= 7 && local.Bits() <= 126
	}
	// The whole subnet must be private. Exclude both directed broadcast and network addresses.
	if local.Bits() < 8 || local.Bits() > 30 {
		return false
	}
	top := subnet.As4()
	for bit := local.Bits(); bit < 32; bit++ {
		top[bit/8] |= 1 << uint(7-bit%8)
	}
	end := netip.AddrFrom4(top)
	return end.IsPrivate() && src != end && peer != end
}

// Require one on-link, non-point-to-point source address and never allow a local target.
func labSource(peer netip.Addr) (netip.Prefix, bool) {
	var chosen netip.Prefix
	nics, err := net.Interfaces()
	if err != nil || !labHost(peer) {
		return chosen, false
	}
	for _, nic := range nics {
		if nic.Flags&net.FlagUp == 0 {
			continue
		}
		addrs, e := nic.Addrs()
		if e != nil {
			return chosen, false
		}
		for _, item := range addrs {
			p, e := netip.ParsePrefix(item.String())
			if e != nil {
				continue
			}
			if p.Addr().Unmap() == peer {
				return chosen, false
			}
			if nic.Flags&(net.FlagLoopback|net.FlagPointToPoint) != 0 || !labPair(p, peer) {
				continue
			}
			if chosen.IsValid() {
				return chosen, false
			}
			chosen = p
		}
	}
	return chosen, chosen.IsValid()
}

type labDial func(string) (net.Conn, error)

func labConnect(local netip.Prefix, peer netip.Addr) labDial {
	src := local.Addr()
	return func(network string) (net.Conn, error) {
		if !labPair(local, peer) {
			return nil, errors.New("invalid lab pair")
		}
		d := net.Dialer{Timeout: labTimeout, KeepAlive: -1}
		local := net.IP(src.AsSlice())
		switch network {
		case "tcp":
			d.LocalAddr = &net.TCPAddr{IP: local}
		case "udp":
			d.LocalAddr = &net.UDPAddr{IP: local}
		default:
			return nil, errors.New("unsupported transport")
		}
		if src.Is4() {
			network += "4"
		} else {
			network += "6"
		}
		return d.Dial(network, netip.AddrPortFrom(peer, labPort).String())
	}
}

func labTag(key []byte, role byte, data []byte) []byte {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte{'H', 'L', '1', role})
	mac.Write(data)
	return mac.Sum(nil)
}

type labResult byte

const (
	labUnknown labResult = iota
	labDenied
	labOpened
	labReply
)

func labPermissionDenied(err error) bool {
	return errors.Is(err, os.ErrPermission) || networkPermission(err)
}

func labExchange(c net.Conn, key []byte, stage byte) labResult {
	if c.SetDeadline(time.Now().Add(labTimeout)) != nil {
		return labUnknown
	}
	frame := make([]byte, 17, 49)
	frame[0] = stage
	rand.Read(frame[1:])
	frame = append(frame, labTag(key, 'Q', frame)...)
	datagram := stage == 'D' || stage == 'U'
	if n, e := c.Write(frame); n != len(frame) || e != nil {
		// UDP dial can succeed before the OS decides whether to send.
		// A partial write is inconclusive, even with a permission error.
		if datagram && n == 0 && labPermissionDenied(e) {
			return labDenied
		}
		return labUnknown
	}
	var reply [33]byte
	if datagram {
		// Datagram boundaries matter. Never concatenate truncated datagrams.
		if n, e := c.Read(reply[:]); n != 32 || e != nil {
			return labUnknown
		}
	} else if _, e := io.ReadFull(c, reply[:32]); e != nil {
		return labUnknown
	}
	if !hmac.Equal(reply[:32], labTag(key, 'A', frame)) {
		return labUnknown
	}
	return labReply
}

func labOnce(dial labDial, network string, key []byte, stage byte) labResult {
	conn, err := dial(network)
	if err != nil {
		if labPermissionDenied(err) {
			return labDenied
		}
		return labUnknown
	}
	defer conn.Close()
	result := labExchange(conn, key, stage)
	if network == "tcp" && result != labReply {
		return labOpened
	}
	return result
}

func labBaseline(dial labDial, key []byte) net.Conn {
	conn, err := dial("tcp")
	if err != nil {
		return nil
	}
	if labExchange(conn, key, 'B') != labReply || labOnce(dial, "udp", key, 'D') != labReply {
		conn.Close()
		return nil
	}
	return conn
}

func labRepeat(old net.Conn, dial labDial, key []byte) [3]labResult {
	results := [3]labResult{}
	results[0] = labExchange(old, key, 'R')
	results[1] = labOnce(dial, "tcp", key, 'N')
	results[2] = labOnce(dial, "udp", key, 'U')
	return results
}

func labText(v labResult) string {
	switch v {
	case labDenied:
		return "操作系统明确拒绝本次新建连接或发送数据报。仅代表这次调用，拒绝原因待核实"
	case labReply:
		return "收到配对测试机的有效应答，该项仍能通信"
	case labOpened:
		return "TCP 已连通，未验证对端应答"
	default:
		return "待核实，超时或缺少有效应答不能证明阻断"
	}
}

func labProbe(ask askUser, identity probeIdentity) {
	fmt.Println("仅限自管隔离局域网。请先在第二台测试机上按 LAB.md 启动一次性应答程序。")
	fmt.Println("只对指定的单台机器测试 TCP 和 UDP，测试机能看到来源地址。不改系统设置。")
	if ask("两台设备均获授权？输入 1 继续，其他输入返回 › ") != "1" {
		return
	}
	peer, e := netip.ParseAddr(ask("测试机的私有 IPv4 或 ULA IPv6 单地址 › "))
	if e != nil || !labHost(peer) {
		fmt.Println("地址不符合要求。没有发起连接。")
		return
	}
	src, ok := labSource(peer)
	if !ok {
		fmt.Println("无法确定唯一的同网段本机地址。没有发起连接。")
		return
	}
	role := ask("验收角色 1 主账户 2 工作账户 其他取消 › ")
	if role != "1" && role != "2" {
		return
	}
	who, valid := identity(role)
	if !valid {
		fmt.Println("角色或权限不匹配，已停止。请用 20 核对。")
		return
	}
	fmt.Printf("本机 %s  →  测试机 %s  ·  TCP 和 UDP 端口 %d\n", src.Addr(), peer, labPort)
	fd := int(os.Stdin.Fd())
	if !term.IsTerminal(fd) || !term.IsTerminal(int(os.Stdout.Fd())) {
		fmt.Println("只在本机终端输入配对码。")
		return
	}
	fmt.Print("输入本轮 32 位十六进制配对码（不回显）› ")
	raw, e := term.ReadPassword(fd)
	fmt.Println()
	defer clear(raw)
	var key [16]byte
	defer clear(key[:])
	if e != nil || len(raw) != 32 {
		fmt.Println("配对码未读到或格式错误。")
		return
	}
	_, e = hex.Decode(key[:], raw)
	clear(raw)
	if e != nil {
		fmt.Println("配对码格式错误。")
		return
	}
	if ask("确认当前尚未启用限制，开始本轮局域网基线？输入 1 开始 › ") != "1" {
		return
	}
	verify := func() bool {
		checked, valid := identity(role)
		if !valid || checked != who {
			return false
		}
		cur, ok := labSource(peer)
		return ok && cur == src
	}
	if !verify() {
		fmt.Println("账户或网络环境已变，请重新开始。")
		return
	}
	dial := labConnect(src, peer)
	old := labBaseline(dial, key[:])
	if old == nil {
		fmt.Println("未同时验证 TCP 与 UDP 基线。先核对配对码和测试机，暂不切换限制。")
		return
	}
	defer old.Close()
	if !verify() {
		fmt.Println("账户或网络变化，原始对照无效，暂不启用。")
		return
	}
	fmt.Println("已核实 TCP 和 UDP 基线。保留本窗口，手动切换限制，若主账户异常应优先撤回。")
	fmt.Println("请勿注销、重启或切网。超时将关闭原连接。取消操作或退出不会撤回系统限制。")
	started := time.Now()
	timer := time.AfterFunc(labWindow, func() { old.Close() })
	defer timer.Stop()
	if ask("两分钟内切换完成并允许复测？输入 1，其他输入取消 › ") != "1" {
		return
	}
	if !verify() || !timer.Stop() || !withinWindow(started, time.Now(), labWindow) {
		fmt.Println("超时、账户或本机地址变化。已停止，检查两个账户并按需撤回。")
		return
	}
	res := labRepeat(old, dial, key[:])
	if !verify() || !withinWindow(started, time.Now(), labWindow) {
		fmt.Println("复测过程中超时、账户或本机地址变化。结果无效，请优先核对主账户并撤回。")
		return
	}
	for i, label := range []string{"原 TCP 会话", "新 TCP 连接", "新 UDP 数据报"} {
		fmt.Println(label, "·", labText(res[i]))
	}
	fmt.Println("仅限本进程、本地址族和这台局域网对端。未验证公网、DNS、其他应用或另一账户。")
	fmt.Println("请分别核对两个账户并恢复原有设置。主账户异常或预期离线时仍可通信，请暂停试用。")
}
