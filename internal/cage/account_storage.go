package cage

import (
	"errors"
	"os"
	"path/filepath"

	"github.com/Lee-xeo/Claude-Cage/internal/paths"
	"github.com/lima-vm/lima/v2/pkg/limatype/filenames"
)

var errAccountStorage = errors.New("无法确认独立账号的虚拟机存储归属。已停止打开，请保留数据并检查原目录与迁移记录")

// Dedicated account profiles have fixed local storage. Check the account
// directory and lock before opening a file there. Ordinary profiles retain
// support for relocated storage. A missing path is normal at first launch.
func accountStorageRoot(profile string) error {
	if !IsAccountEnvironment(profile) {
		return nil
	}
	parent := filepath.Dir(profile)
	for _, path := range []string{parent, profile} {
		if !accountPlainDir(path) {
			return errAccountStorage
		}
	}
	if !accountPrivateFile(filepath.Join(profile, "environment-storage.lock")) {
		return errAccountStorage
	}
	return nil
}

func accountPlainDir(path string) bool {
	fi, err := os.Lstat(path)
	return os.IsNotExist(err) || (err == nil && fi.IsDir() && fi.Mode()&(os.ModeSymlink|os.ModeIrregular) == 0)
}

func accountPrivateFile(path string) bool {
	fi, err := os.Lstat(path)
	return os.IsNotExist(err) || (err == nil && fi.Mode().IsRegular() && storageOneLink(path, fi))
}

// ValidateAccountStorage checks for misrouted VM files at open time. It cannot protect
// against concurrent changes by the host user or inspect backing chains.
func ValidateAccountStorage(profile string) error {
	if !IsAccountEnvironment(profile) {
		return nil
	}
	if err := accountStorageRoot(profile); err != nil {
		return err
	}
	for _, name := range []string{locationFile, pendingFile} {
		if _, err := os.Lstat(filepath.Join(profile, name)); !os.IsNotExist(err) {
			return errAccountStorage
		}
	}
	home := filepath.Join(profile, "state", "lima")
	if !accountPlainDir(storageAnchor(profile)) || !accountPlainDir(home) {
		return errAccountStorage
	}
	// Also check Windows junctions by their final path, including existing
	// ancestors of a not-yet-created VM. The user's home may be an alias.
	root, err := StoragePhysicalPath(filepath.Dir(filepath.Dir(profile)))
	if err != nil {
		return errAccountStorage
	}
	actual, err := StoragePhysicalPath(home)
	if err != nil || !paths.Equal(actual, filepath.Join(root, filepath.Base(filepath.Dir(profile)), filepath.Base(profile), "state", "lima")) {
		return errAccountStorage
	}
	entries, err := os.ReadDir(home)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return errAccountStorage
	}
	for _, e := range entries {
		if e.Type()&(os.ModeSymlink|os.ModeIrregular) != 0 {
			return errAccountStorage
		}
		if !e.IsDir() {
			continue
		}
		dir := filepath.Join(home, e.Name())
		resolved, err := paths.Resolve(dir)
		if err != nil || !paths.Equal(resolved, filepath.Join(actual, e.Name())) {
			return errAccountStorage
		}
		for _, file := range []string{filenames.LimaYAML, filenames.Image, filenames.BaseDiskLegacy, filenames.DiffDiskLegacy, filenames.Disk} {
			p := filepath.Join(dir, file)
			if accountPrivateFile(p) {
				continue
			}
			// Lima preserves one local alias when upgrading a legacy disk.
			if file == filenames.Disk {
				target, err := os.Readlink(p)
				if err == nil && (target == filenames.DiffDiskLegacy || paths.Equal(target, filepath.Join(dir, filenames.DiffDiskLegacy))) {
					if st, err := os.Lstat(filepath.Join(dir, filenames.DiffDiskLegacy)); err == nil && st.Mode().IsRegular() {
						continue
					}
				}
			}
			return errAccountStorage
		}
	}
	return nil
}
