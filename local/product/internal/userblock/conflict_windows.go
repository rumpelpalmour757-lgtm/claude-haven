//go:build windows && (amd64 || arm64)

package userblock

import (
	"fmt"
	"strings"
)

// Only local expected GUIDs and fixed field names are rendered. Never copy
// arbitrary strings, ACLs, provider data or condition values from a conflict.
func objectConflict(index int, key guid, fields []string) error {
	return fmt.Errorf("%w %s · 本机键 %s · 不符项 %s。请管理员只读对照原始记录，不要强删。",
		errConflict, objectNames[index], key.String(), strings.Join(fields, "、"))
}

func layerDifferences(a, b *sublayer) []string {
	if a == nil || b == nil {
		return []string{"对象缺失"}
	}
	var out []string
	if a.Key != b.Key {
		out = append(out, "对象键")
	}
	if a.Provider != nil {
		out = append(out, "提供者")
	}
	if a.Flags != persisted {
		out = append(out, "持久化标志")
	}
	if a.Weight != b.Weight {
		out = append(out, "权重")
	}
	if !sameData(a.Data, b.Data) {
		out = append(out, "数据标记")
	}
	if !sameDisplay(a.Display, b.Display) {
		out = append(out, "名称或描述")
	}
	return out
}

func filterDifferences(a, b *filter) []string {
	if a == nil || b == nil {
		return []string{"对象缺失"}
	}
	var out []string
	if a.Key != b.Key {
		out = append(out, "对象键")
	}
	if a.Provider != nil {
		out = append(out, "提供者")
	}
	if a.Flags != persisted {
		out = append(out, "持久化或启用标志")
	}
	if a.Layer != b.Layer {
		out = append(out, "筛选层")
	}
	if a.Sublayer != b.Sublayer {
		out = append(out, "子层键")
	}
	if a.Action != b.Action {
		out = append(out, "动作")
	}
	if a.Context != b.Context {
		out = append(out, "上下文")
	}
	if !sameData(a.Data, b.Data) {
		out = append(out, "数据标记")
	}
	if !sameDisplay(a.Display, b.Display) {
		out = append(out, "名称或描述")
	}
	if a.Weight.Kind != kindUint64 || a.Weight.U64 == nil || b.Weight.U64 == nil || *a.Weight.U64 != *b.Weight.U64 {
		out = append(out, "权重")
	}
	if a.Count != 1 || a.Conditions == nil || b.Conditions == nil {
		return append(out, "条件数量或内容")
	}
	c := a.Conditions
	if c.Field != localUser {
		out = append(out, "账户字段")
	}
	if c.Match != matchEqual {
		out = append(out, "匹配方式")
	}
	if c.Value.Kind != kindSecurityDescriptor || c.Value.SD == nil || b.Conditions.Value.SD == nil ||
		!sameData(*c.Value.SD, *b.Conditions.Value.SD) {
		out = append(out, "目标账户描述符")
	}
	return out
}
