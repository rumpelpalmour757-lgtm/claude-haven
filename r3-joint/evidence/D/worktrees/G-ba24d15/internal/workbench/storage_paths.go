package workbench

import (
	"errors"
	"os"
	"path/filepath"

	"github.com/Lee-xeo/Claude-Cage/internal/cage"
	"github.com/Lee-xeo/Claude-Cage/internal/mounts"
	"github.com/Lee-xeo/Claude-Cage/internal/paths"
)

func (s *Server) validateStoragePlacement(directory string) error {
	if cage.IsAccountEnvironment(s.profile) {
		return errors.New("独立账号环境使用各自的默认数据盘，暂不支持迁移到其他目录")
	}
	target, err := cage.StoragePhysicalPath(directory)
	if err != nil {
		return err
	}
	projects, err := s.projectPaths()
	if err != nil {
		return err
	}
	for _, project := range projects {
		physical, err := cage.StoragePhysicalPath(project)
		if err != nil {
			return err
		}
		if cage.StoragePathsOverlap(physical, target) {
			return errors.New("环境存储目录与已共享的项目重叠，请选择项目以外的专用文件夹")
		}
	}
	return nil
}

// Resolve both sides of the sharing boundary. A profile or retained backup
// can be reached through a Windows junction even if its saved path looks
// unrelated to the requested project.
func privateProjectDirectories(profile string) ([]string, error) {
	directories, err := cage.StoragePrivatePaths(profile)
	if err != nil {
		return nil, err
	}
	directories = append(directories, profile)
	for _, directory := range directories {
		physical, err := cage.StoragePhysicalPath(directory)
		if os.IsNotExist(err) {
			// A detached backup drive still reserves its recorded location.
			continue
		}
		if err != nil {
			return nil, err
		}
		if !paths.Equal(physical, directory) {
			directories = append(directories, physical)
		}
	}
	return directories, nil
}

func validateHostProjectData(root, profile string) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	defaultProfile := filepath.Join(home, ".nativecage")
	transfers, err := cage.StoragePhysicalPath(cage.AccountTransferRoot(defaultProfile))
	if err != nil {
		return err
	}
	if cage.StoragePathsOverlap(root, transfers) {
		own := filepath.Join(transfers, filepath.Base(profile))
		if !cage.IsAccountEnvironment(profile) || !paths.Equal(root, own) {
			return errors.New("独立账号的传输目录不能作为共享项目")
		}
	}
	// Also protect any co-installed ~/.<wsl-user>-cage profile from being shared into guests.
	legacyProfile := filepath.Join(home, ".<wsl-user>-cage")
	// Independent profiles also protect disks and backups of the default workload
	// and any co-installed upstream Cage profile (resolving symlinks such as /var -> /private/var).
	for _, protected := range []string{defaultProfile, legacyProfile} {
		if paths.Equal(profile, protected) {
			continue
		}
		if cage.IsAccountEnvironment(profile) {
			// The regular VM mounts all of its downloads. A nested project or
			// an alias there would expose independent transfers to the regular VM.
			downloads, err := cage.StoragePhysicalPath(cage.DefaultEnvironmentDir(protected))
			if err != nil {
				return err
			}
			if cage.StoragePathsOverlap(root, downloads) {
				return errors.New("独立账号不能共享普通环境的下载目录")
			}
		}
		private, err := privateProjectDirectories(protected)
		if err != nil {
			return err
		}
		for _, dir := range private {
			if cage.StoragePathsOverlap(root, dir) {
				return errors.New("Cage 配置、环境存储及备份不能共享")
			}
		}
	}
	refs := mounts.Refs(paths.Host(home), "", paths.Host(defaultProfile))
	if _, unsafe := mounts.UnsafeLocation(paths.Host(root), refs); unsafe {
		return errors.New("请选择具体项目，不要共享主目录、Cage 配置或包含配置的上级目录")
	}
	if _, unsafe := mounts.GitDirShare(paths.Host(root)); unsafe {
		return errors.New("请选择项目根目录，不要共享 Git 等版本控制元数据目录")
	}
	return nil
}
