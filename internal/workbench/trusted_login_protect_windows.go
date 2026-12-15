//go:build windows

package workbench

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"unsafe"

	"golang.org/x/sys/windows"
)

type protectedTrustedSecretEnvelope struct {
	V     int    `json:"v"`
	DPAPI string `json:"dpapi"`
}

func makeDataBlob(data []byte) windows.DataBlob {
	if len(data) == 0 {
		return windows.DataBlob{}
	}
	return windows.DataBlob{
		Size: uint32(len(data)),
		Data: &data[0],
	}
}

func trustedSecretEntropy(id string) []byte {
	return []byte("Claude Haven trusted local v1\x00" + id)
}

func writeProtectedTrustedSecret(path, id, secret string) error {
	plain := []byte(secret)
	defer clear(plain)
	inBlob := makeDataBlob(plain)
	entropy := trustedSecretEntropy(id)
	entropyBlob := makeDataBlob(entropy)
	var outBlob windows.DataBlob
	if err := windows.CryptProtectData(&inBlob, nil, &entropyBlob, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &outBlob); err != nil {
		return err
	}
	defer windows.LocalFree(windows.Handle(unsafe.Pointer(outBlob.Data)))
	cipherBytes := unsafe.Slice(outBlob.Data, outBlob.Size)
	env := protectedTrustedSecretEnvelope{
		V:     2,
		DPAPI: base64.StdEncoding.EncodeToString(cipherBytes),
	}
	return writePrivate(path, env)
}

func unprotectTrustedSecret(id string, data []byte) (secret string, wasLegacy bool, err error) {
	if len(data) == 0 || len(data) > 64<<10 {
		return "", false, errors.New("invalid trusted secret payload")
	}
	var env protectedTrustedSecretEnvelope
	if json.Unmarshal(data, &env) == nil && env.V == 2 && env.DPAPI != "" {
		raw, decErr := base64.StdEncoding.DecodeString(env.DPAPI)
		if decErr != nil || len(raw) == 0 {
			return "", false, errors.New("invalid DPAPI blob")
		}
		inBlob := makeDataBlob(raw)
		entropy := trustedSecretEntropy(id)
		entropyBlob := makeDataBlob(entropy)
		var outBlob windows.DataBlob
		if err := windows.CryptUnprotectData(&inBlob, nil, &entropyBlob, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &outBlob); err != nil {
			return "", false, err
		}
		defer windows.LocalFree(windows.Handle(unsafe.Pointer(outBlob.Data)))
		plain := unsafe.Slice(outBlob.Data, outBlob.Size)
		result := string(plain)
		clear(plain)
		if len(result) != 64 {
			return "", false, errors.New("unexpected trusted secret length")
		}
		return result, false, nil
	}
	var legacy string
	if len(data) <= 128 && json.Unmarshal(data, &legacy) == nil && len(legacy) == 64 {
		return legacy, true, nil
	}
	return "", false, errors.New("unrecognized trusted secret format")
}
