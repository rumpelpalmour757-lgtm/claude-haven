//go:build !windows

package workbench

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// 仅用于测试工具诊断：打印 fake SSH 记录的中继命令行，核对节点路径格式。
func TestR3RelayArgsProbe(t *testing.T) {
	h := newFakeSSHHost(t)
	s := testServer(t)
	g := newR3RelayGuest(t, h, s)
	nodes := r3Nodes(t, s, g)
	id := strings.Repeat("a", 24)
	g.ids[id] = "A"
	g.inUse(t, id)
	r3SaveOwners(t, s, r3Owners{accounts: map[string]string{id: nodes[0]}})
	readyForAccountRelays(t, s)
	if err := s.ensureAccountNetwork(t.Context(), id, nodes[0]); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(g.state, "args-1"))
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("R3ARGS node=%s args=%s", nodes[0], string(data))
}
