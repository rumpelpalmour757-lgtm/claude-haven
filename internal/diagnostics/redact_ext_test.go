package diagnostics

import (
	"strings"
	"testing"
)

func TestRedactCoversUNCPathsTildePathsQuerySecretsRecoveryKeysAndCloudTokens(t *testing.T) {
	samples := []struct {
		name      string
		input     string
		forbidden []string
	}{
		{
			name:      "windows_unc_path",
			input:     `failed to open \\fileserver.corp\finance\q4-payroll.xlsx`,
			forbidden: []string{"fileserver.corp", "finance", "q4-payroll"},
		},
		{
			name:      "tilde_home_path",
			input:     `cannot read ~/secret-project/credentials.json`,
			forbidden: []string{"secret-project", "credentials.json"},
		},
		{
			name:      "relative_oauth_callback_query",
			input:     `callback /oauth/finish?code=authCodeSecret99&state=csrfState88&access_token=tok77`,
			forbidden: []string{"authCodeSecret99", "csrfState88", "tok77"},
		},
		{
			name:      "recovery_key_8x8",
			input:     `recovery=01234567-89ABCDEF-01234567-89ABCDEF-FEDCBA98-76543210-FEDCBA98-76543210`,
			forbidden: []string{"01234567-89ABCDEF", "76543210"},
		},
		{
			name:      "cloud_api_tokens",
			input:     `aws=AKIAIOSFODNN7EXAMPLE slack=xoxb-123456-abcdef google=AIzaSyA1234567890abcdefGHIJKLMNO`,
			forbidden: []string{"AKIAIOSFODNN7EXAMPLE", "xoxb-123456-abcdef", "AIzaSyA1234567890abcdefGHIJKLMNO"},
		},
	}
	for _, tc := range samples {
		t.Run(tc.name, func(t *testing.T) {
			out := Redact(tc.input)
			for _, secret := range tc.forbidden {
				if strings.Contains(out, secret) {
					t.Errorf("Redact(%q) = %q still contains %q", tc.input, out, secret)
				}
			}
		})
	}
}
