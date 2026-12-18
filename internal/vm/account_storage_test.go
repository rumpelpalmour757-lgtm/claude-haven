package vm

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/Lee-xeo/Claude-Cage/internal/cage"
	"github.com/Lee-xeo/Claude-Cage/internal/host"
	"github.com/Lee-xeo/Claude-Cage/internal/limaembed"
)

// Exercise two dedicated homes with an identical local instance name. No
// network, guest boot or real login is involved. Never log guest identifiers.
func TestLimaAccountStorageABA(t *testing.T) {
	root, err := os.MkdirTemp("", "ha")
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := host.RemoveAllWritable(root); err != nil {
			t.Error(err)
		}
	}()
	t.Setenv("LIMA_HOME", "")
	t.Setenv("CAGE_LOGICAL_LIMA_HOME", "")
	t.Setenv("LIMA_TEMPLATES_PATH", "")
	t.Setenv(cage.ConfigEnv, "")
	const name = "demo"
	var history []IdentityInfo
	for step, id := range []string{"aaaaaaaaaaaa", "bbbbbbbbbbbb", "aaaaaaaaaaaa"} {
		profile := filepath.Join(root, ".nativecage", "a", id)
		if err := os.MkdirAll(profile, 0700); err != nil {
			t.Fatal(err)
		}
		lease, loc, err := cage.AcquireStorageUse(profile)
		if err != nil {
			t.Fatal(err)
		}
		home, err := cage.ProfileLimaHome(profile, loc.Custom)
		if err != nil {
			lease.Close()
			t.Fatal(err)
		}
		if err = cage.ValidateLimaSocketPath(filepath.Join(home, name)); err != nil {
			lease.Close()
			t.Skip("host temporary path too long for Lima")
		}
		err = WithLimaAt(home, loc.Directory, loc.Custom, func(l *Lima) error {
			if step < 2 {
				none := []Mount{}
				if err := l.Create(t.Context(), name, "template:debian-13", Settings{Mounts: &none}, io.Discard); err != nil {
					return err
				}
			}
			info, err := l.CurrentIdentity(t.Context(), name)
			if err != nil {
				return err
			}
			if info.Identity == nil {
				return errors.New("missing persisted instance metadata")
			}
			history = append(history, info)
			return nil
		})
		lease.Close()
		if errors.Is(err, limaembed.ErrNoAssets) {
			t.Skip("run make assets before testing Lima")
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	if history[0].Identity.UUID == history[1].Identity.UUID {
		t.Fatal("two environments reused the same instance")
	}
	if !reflect.DeepEqual(history[0].Identity, history[2].Identity) {
		t.Fatal("wrong or changed instance after reopening A")
	}
}
