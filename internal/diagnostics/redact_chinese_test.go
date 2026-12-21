package diagnostics

import (
	"strings"
	"testing"
)

func TestChineseErrorRedactionPathsAndFakeTokens(t *testing.T) {
	cases := []struct {
		name      string
		input     string
		forbidden []string
		required  []string
	}{
		{
			name:      "chinese_colon_before_tilde_path",
			input:     "打开失败：~/SecretUser/.claude/settings.json 权限不足",
			forbidden: []string{"SecretUser"},
			required:  []string{"打开失败：", "[home path]", "权限不足"},
		},
		{
			name:      "chinese_error_with_extended_unc_path",
			input:     `备份失败：\\?\UNC\MYHOST\Users\张三\Documents\draft.txt 无法访问`,
			forbidden: []string{"MYHOST", "张三", "draft.txt"},
			required:  []string{"备份失败：", "[home path]", "无法访问"},
		},
		{
			name:      "chinese_error_with_drive_root_relative_users_path",
			input:     `配置异常：\Users\张三\AppData\Local\secret.json，请重试`,
			forbidden: []string{"张三", "secret.json"},
			required:  []string{"配置异常：", "[home path]", "，请重试"},
		},
		{
			name:      "chinese_error_preserves_trailing_chinese_message_after_win_path",
			input:     `无法写入 C:\Users\张三\notes.txt，文件已被占用`,
			forbidden: []string{"张三", "notes.txt"},
			required:  []string{"无法写入 ", "[home path]", "，文件已被占用"},
		},
		{
			name:      "chinese_colon_before_token_kv",
			input:     "鉴权失败：token：FakeSecretValue987654，请重新登录",
			forbidden: []string{"FakeSecretValue987654"},
			required:  []string{"鉴权失败：", "[redacted]", "，请重新登录"},
		},
		{
			name:      "chinese_adjacent_sk_and_bearer_tokens",
			input:     "接口拒绝：密钥sk-ant-api03-FakeSynthKey99887766失效，头部Bearer FakeBearerToken554433无效",
			forbidden: []string{"FakeSynthKey99887766", "FakeBearerToken554433"},
			required:  []string{"[redacted token]", "[redacted authorization]"},
		},
		{
			name:      "wireguard_psk_in_chinese_error",
			input:     "节点错误：preshared-key=FakeWireGuardPSK99887766，请检查配置",
			forbidden: []string{"FakeWireGuardPSK99887766"},
			required:  []string{"[redacted]", "，请检查配置"},
		},
		{
			name:      "unc_share_with_spaced_user_name",
			input:     `读取失败：\\host\Users\DemoAccount Family\样例草稿簿，操作取消`,
			forbidden: []string{"host", "DemoAccount", "Family", "样例草稿簿"},
			required:  []string{"读取失败：", "[home path]", "，操作取消"},
		},
		{
			name:      "extended_unc_share_with_spaced_user_name",
			input:     `读取失败：\\?\UNC\host\Users\DemoAccount Family\样例草稿簿，操作取消`,
			forbidden: []string{"host", "DemoAccount", "Family", "样例草稿簿"},
			required:  []string{"读取失败：", "[home path]", "，操作取消"},
		},
		{
			name:      "chinese_quoted_token_after_fullwidth_colon",
			input:     "错误：token：“demo_value_for_test”，操作取消",
			forbidden: []string{"demo_value_for_test"},
			required:  []string{"错误：", "[redacted]", "，操作取消"},
		},
		{
			name:      "chinese_quoted_password_after_equals",
			input:     "错误：password=“demo_value_for_test”，操作取消",
			forbidden: []string{"demo_value_for_test"},
			required:  []string{"错误：", "[redacted]", "，操作取消"},
		},
		{
			name:      "windows_path_with_chinese_parentheses_folder",
			input:     `无法打开 C:\Users\DemoAccount\项目（初稿）\样例草稿簿，操作取消`,
			forbidden: []string{"DemoAccount", "初稿", "样例草稿簿"},
			required:  []string{"无法打开 ", "[home path]", "，操作取消"},
		},
		{
			name:      "windows_path_followed_by_diagnostic_code_preserves_code",
			input:     `无法打开 C:\Users\DemoAccount\报告（最终版）.docx（代码 node.connect.timeout）`,
			forbidden: []string{"DemoAccount", "最终版"},
			required:  []string{"无法打开 ", "[home path]", "（代码 node.connect.timeout）"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := Redact(tc.input)
			for _, bad := range tc.forbidden {
				if strings.Contains(got, bad) {
					t.Errorf("LEAKED %q in redacted output: %q", bad, got)
				}
			}
			for _, req := range tc.required {
				if !strings.Contains(got, req) {
					t.Errorf("MISSING %q in redacted output: %q", req, got)
				}
			}
			if Redact(got) != got {
				t.Errorf("redaction not idempotent: %q -> %q", got, Redact(got))
			}
		})
	}
}
