//go:build windows && (amd64 || arm64)

package userblock

import (
	"errors"
	"fmt"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

type enumAPI struct{ create, next, close *windows.LazyProc }

var (
	filterScan   = enumAPI{fwp.NewProc("FwpmFilterCreateEnumHandle0"), fwp.NewProc("FwpmFilterEnum0"), fwp.NewProc("FwpmFilterDestroyEnumHandle0")}
	sublayerScan = enumAPI{fwp.NewProc("FwpmSubLayerCreateEnumHandle0"), fwp.NewProc("FwpmSubLayerEnum0"), fwp.NewProc("FwpmSubLayerDestroyEnumHandle0")}
	errScan      = errors.New("未能完成 Haven 规则的只读核对。请保留原 SID，请管理员核实。")
	errBudget    = errors.New("只读查询达到上限。结果不完整，未列出候选。请核对原 SID。")
)

// A prefix is only a reason to report a possible conflict. It never
// authorizes a query result, a change or a deletion.
func marked(d displayData) bool {
	return d.Name != nil && strings.HasPrefix(windows.UTF16PtrToString(d.Name), namePrefix) ||
		d.Description != nil && strings.HasPrefix(windows.UTF16PtrToString(d.Description), descriptionPrefix)
}

func undecided(key guid, kind string) error {
	return fmt.Errorf("%w %s · 待查本机键 %s。仅为线索，不能确认归属。请管理员核对原登记和只读清单。", errConflict, kind, key.String())
}

func candidateFilter(f *filter) (string, error) {
	if f == nil {
		return "", errScan
	}
	// A renamed display name must not hide a recovery candidate. The account
	// SID is read from the condition descriptor, then every other field of the
	// object is compared with the exact plan for that SID.
	if f.Count == 1 && f.Conditions != nil {
		c := f.Conditions
		if c.Field == localUser && c.Match == matchEqual && c.Value.Kind == kindSecurityDescriptor && c.Value.SD != nil && c.Value.SD.Data != nil {
			if sid := matchSID(unsafe.Slice(c.Value.SD.Data, c.Value.SD.Size)); sid != "" {
				expected, err := plan(sid)
				if err != nil {
					return "", errScan
				}
				for i := range expected.rules {
					own := &expected.rules[i]
					if f.Key != own.Key {
						continue
					}
					comparable := *f
					comparable.Display = own.Display
					fields := filterDifferences(&comparable, own)
					// A missing display name is not an identity field, but a
					// foreign Haven-marked display is a conflict. An unmarked,
					// otherwise mismatching object cannot be attributed to us.
					if marked(f.Display) {
						if !sameDisplay(f.Display, own.Display) {
							fields = append([]string{"名称或描述"}, fields...)
						}
					} else if len(fields) != 0 {
						return "", nil
					}
					if len(fields) != 0 {
						return "", objectConflict(i+1, own.Key, fields)
					}
					return sid, nil
				}
			}
		}
	}
	if !marked(f.Display) {
		return "", nil
	}
	if f.Count != 1 || f.Conditions == nil {
		return "", undecided(f.Key, "疑似规则的条件数量或内容异常")
	}
	c := f.Conditions
	if c.Field != localUser || c.Match != matchEqual || c.Value.Kind != kindSecurityDescriptor {
		return "", undecided(f.Key, "疑似规则的账户匹配方式异常")
	}
	sd := c.Value.SD
	if sd == nil || sd.Data == nil || sd.Size < 20 || sd.Size > 512 {
		return "", undecided(f.Key, "疑似规则的账户描述符不完整")
	}
	sid := matchSID(unsafe.Slice(sd.Data, sd.Size))
	if sid == "" {
		return "", undecided(f.Key, "疑似规则的账户描述符无法核实")
	}
	expected, e := plan(sid)
	if e != nil {
		return "", errScan
	}
	for i := range expected.rules {
		own := &expected.rules[i]
		if f.Key != own.Key {
			continue
		}
		if fields := filterDifferences(f, own); len(fields) != 0 {
			return "", objectConflict(i+1, own.Key, fields)
		}
		return sid, nil
	}
	return "", undecided(f.Key, "疑似规则的对象键与账户不符")
}

const pageSize = 128

// A page is one allocation. Always release it, including on malformed
// entries and early errors. No native address is retained by visit.
func scanPage[T any](m *engine, api enumAPI, handle uintptr, visit func(*T) error) (bool, error) {
	var rows **T
	var n uint32
	rc, _, _ := api.next.Call(m.h, handle, pageSize, uintptr(unsafe.Pointer(&rows)), uintptr(unsafe.Pointer(&n)))
	if rc != 0 {
		return false, fmt.Errorf("%w %w", errScan, result("读取对象清单", rc))
	}
	if rows != nil {
		defer func() { releaseMemory.Call(uintptr(unsafe.Pointer(&rows))) }()
	}
	if n > pageSize || n > 0 && rows == nil {
		return false, errScan
	}
	for _, row := range unsafe.Slice(rows, n) {
		if row == nil {
			return false, errScan
		}
		if err := visit(row); err != nil {
			return false, err
		}
	}
	return n < pageSize, nil
}

func scanObjects[T any](m *engine, api enumAPI, visit func(*T) error) error {
	if api.create.Find() != nil || api.next.Find() != nil || api.close.Find() != nil {
		return errScan
	}
	var handle uintptr
	rc, _, _ := api.create.Call(m.h, 0, uintptr(unsafe.Pointer(&handle)))
	if rc != 0 {
		return fmt.Errorf("%w %w", errScan, result("创建只读清单", rc))
	}
	if handle == 0 {
		return errScan
	}
	defer api.close.Call(m.h, handle)
	for page := 0; page < 512; page++ {
		done, e := scanPage(m, api, handle, visit)
		if e != nil {
			return e
		}
		if done {
			return nil
		}
	}
	return errBudget
}

func checkOrphan(layer *sublayer, verified map[guid]bool) error {
	if layer == nil {
		return errScan
	}
	if !marked(layer.Display) {
		return nil
	}
	if !verified[layer.Key] {
		return undecided(layer.Key, "疑似仅余子层，未找到对应的可核实规则")
	}
	return nil
}

// RecoverySIDs is an elevated, read-only lookup. All visible candidate
// filters and sublayers must reconcile in the same snapshot. It never
// authorizes removal or selects a target on the operator's behalf.
func RecoverySIDs() ([]string, error) {
	if !windows.GetCurrentProcessToken().IsElevated() {
		return nil, errScan
	}
	m := new(engine)
	if err := m.connect(); err != nil {
		return nil, err
	}
	defer m.close()
	if err := m.begin(true); err != nil {
		return nil, err
	}
	defer m.abort()
	candidates := map[string]bool{}
	err := scanObjects(m, filterScan, func(f *filter) error {
		sid, e := candidateFilter(f)
		if e != nil {
			return e
		}
		if sid != "" {
			candidates[sid] = true
			if len(candidates) > 32 {
				return errBudget
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	verified := map[guid]bool{}
	found, err := verifiedHints(candidates, func(sid string) (uint8, error) {
		expected, e := plan(sid)
		if e != nil {
			return 0, errScan
		}
		expected.h = m.h
		mask, e := expected.inspect()
		if e == nil && mask&1 != 0 && mask&^1 != 0 {
			verified[expected.sub.Key] = true
		}
		return mask, e
	})
	if err != nil {
		return nil, err
	}
	if err := scanObjects(m, sublayerScan, func(layer *sublayer) error { return checkOrphan(layer, verified) }); err != nil {
		return nil, err
	}
	return found, nil
}
