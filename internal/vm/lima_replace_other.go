//go:build !windows

package vm

import (
	"context"
	"os"
)

func replaceLimaFile(_ context.Context, src, dst string) error {
	return os.Rename(src, dst)
}
