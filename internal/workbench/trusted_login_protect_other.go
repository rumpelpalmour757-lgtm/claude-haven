//go:build !windows

package workbench

import (
	"encoding/json"
	"errors"
)

func writeProtectedTrustedSecret(path, _ string, secret string) error {
	return writePrivate(path, secret)
}

func unprotectTrustedSecret(_ string, data []byte) (secret string, wasLegacy bool, err error) {
	if len(data) == 0 || len(data) > 128 {
		return "", false, errors.New("invalid trusted secret payload")
	}
	var raw string
	if err := json.Unmarshal(data, &raw); err != nil || len(raw) != 64 {
		return "", false, errors.New("unrecognized trusted secret format")
	}
	return raw, false, nil
}
