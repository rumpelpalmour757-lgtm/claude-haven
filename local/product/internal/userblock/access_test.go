package userblock

import (
	"errors"
	"strings"
	"testing"
)

func TestACLSignalsUseObjectSpecificOperations(t *testing.T) {
	// SDK constants are pinned independently of the display table.
	for _, test := range []struct {
		mask  uint32
		index int
		label string
	}{
		{1, 1, "新增对象"}, {1, 2, "新增对象"}, {2, 3, "引用子层"}, {8, 0, "启动写事务"},
		{1024, 0, "修改引擎选项"}, {65536, 4, "删除"}, {262144, 5, "改访问权限"},
		{524288, 6, "接管所有权"}, {0x40000000, 7, "通用写入"}, {0x10000000, 5, "通用完全控制"},
	} {
		g := grants{rights: test.mask}
		if !errors.Is(g.review(), errReviewAccess) || !strings.Contains(g.line(permissionTargets[test.index]), test.label) {
			t.Fatal(test)
		}
	}
	// A write bit on a child isn't a right to set engine options.
	child := grants{rights: 1024 | 1 | 2}
	line := child.line(permissionTargets[4])
	if strings.Contains(line, "修改引擎选项") || strings.Contains(line, "引用子层") || strings.Contains(line, "新增对象") || !strings.Contains(line, "适用性未核实") {
		t.Fatal(line)
	}
	if (grants{rights: 0x80020000 | 4 | 16 | 32 | 64 | 128 | 256 | 512}).review() != nil {
		t.Fatal("read and classify rights are not write grants")
	}
}

func TestACLIncompleteParentNeverHidesChildWarning(t *testing.T) {
	var n int
	lines, e := summarizeAccess(func(index int) grants {
		n++
		switch index {
		case 0:
			return grants{unknown: true}
		case 1:
			return grants{owner: true}
		case 2:
			return grants{unprotected: true}
		case 7:
			return grants{rights: deleteAccess}
		}
		return grants{}
	})
	if n != 8 || !errors.Is(e, errUnknownAccess) || !errors.Is(e, errReviewAccess) {
		t.Fatal(n, e)
	}
	for _, s := range []string{"筛选引擎", "待核实", "所有者需核对", "未见有效访问控制列表", "入站 IPv6 规则  ·  删除", "最终有效权限未核实"} {
		if !strings.Contains(strings.Join(lines, "\n"), s) {
			t.Fatal(s, lines)
		}
	}
	lines, e = summarizeAccess(func(int) grants { return grants{} })
	if e != nil || !strings.Contains(lines[len(lines)-1], "未核实") {
		t.Fatal(e, lines)
	}
}
