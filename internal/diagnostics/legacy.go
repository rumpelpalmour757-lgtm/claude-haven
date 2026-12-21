package diagnostics

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/Lee-xeo/Claude-Cage/internal/durable"
	"github.com/Lee-xeo/Claude-Cage/internal/host"
)

// ImportLegacy consumes only the old Cage-owned logs. Keep slot numbers stable:
// retries identify previously published segments by source, mtime and part.
func (s *Store) ImportLegacy(profile string) error {
	paths := []string{"control.log", filepath.Join("proxy", "runtime.log"), filepath.Join("proxy", "validation.log"), filepath.Join("state", "setup.log")}
	for slot, relative := range paths {
		path := filepath.Join(profile, relative)
		st, err := os.Lstat(path)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return err
		}
		if !st.Mode().IsRegular() {
			continue
		}
		var parts [][]byte
		if s.now().Sub(st.ModTime()) <= s.retention {
			parts, err = s.legacyParts(path, st)
			if err != nil {
				return err
			}
		}
		err = s.withLock(func() error {
			// Another controller or offline export may have finished this file.
			if err := checkLegacySource(path, st); err != nil {
				if os.IsNotExist(err) {
					return nil
				}
				return err
			}
			if len(parts) != 0 {
				if err := s.publishLegacy(slot, st, parts); err != nil {
					return err
				}
			}
			if err := checkLegacySource(path, st); err != nil {
				return err
			}
			return os.Remove(path)
		})
		if err != nil {
			return err
		}
	}
	return nil
}

func checkLegacySource(path string, st os.FileInfo) error {
	current, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !os.SameFile(st, current) || current.Size() != st.Size() || !current.ModTime().Equal(st.ModTime()) {
		return errors.New("legacy log changed during import")
	}
	return nil
}

// Frame the bounded tail before publishing. Preserve the source timestamp and
// leave the unknown legacy PID at zero so replays produce identical records.
func (s *Store) legacyParts(path string, st os.FileInfo) ([][]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	const limit = 256 << 10
	n := min(st.Size(), int64(limit))
	tail := make([]byte, n)
	_, err = f.ReadAt(tail, st.Size()-n)
	if err = errors.Join(err, f.Close()); err != nil {
		return nil, err
	}
	if st.Size() > n { // Discard the cut line before framing secret values.
		_, tail, _ = bytes.Cut(tail, []byte{'\n'})
	}
	var parts [][]byte
	stamp := st.ModTime().UTC().Format(time.RFC3339Nano)
	stream := s.Stream("legacy", "warn")
	stream.archive = func(events []Event) error {
		for _, event := range events {
			event.Time = stamp
			b, err := marshalEvent(event)
			if err != nil {
				return err
			}
			if len(parts) == 0 || int64(len(parts[len(parts)-1])+len(b)+1) > s.fileBytes {
				parts = append(parts, nil)
			}
			i := len(parts) - 1
			parts[i] = append(append(parts[i], b...), '\n')
		}
		return nil
	}
	_, err = stream.Write(tail)
	err = errors.Join(err, stream.Close())
	return parts, err
}

// Publish immutable log segments under the normal log lock. A leading zero
// in the numeric PID slot distinguishes imports from live rotations without
// changing the bundle filename contract. Never trust an existing name alone.
func (s *Store) publishLegacy(slot int, st os.FileInfo, parts [][]byte) error {
	if err := host.CheckPrivateFile(filepath.Join(s.dir, "events.jsonl")); err != nil && !os.IsNotExist(err) {
		return err
	}
	var size int64
	paths := make([]string, len(parts))
	existing := make(map[string]bool)
	for i, part := range parts {
		size += int64(len(part))
		if size > s.maxBytes {
			return errors.New("legacy log exceeds diagnostic storage limit")
		}
		path := filepath.Join(s.dir, fmt.Sprintf("events-%d-0%d%08d.jsonl", st.ModTime().UnixNano(), slot, i))
		paths[i] = path
		f, err := privateFile(path, os.O_RDONLY)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return err
		}
		got, err := io.ReadAll(io.LimitReader(f, int64(len(part))+1))
		if err = errors.Join(err, f.Close()); err != nil {
			return err
		}
		if !bytes.Equal(got, part) {
			return errors.New("legacy diagnostic segment already exists with different content")
		}
		existing[path] = true
	}
	if err := s.cleanLockedExcept(size, existing); err != nil {
		return err
	}
	for i, path := range paths {
		if !existing[path] {
			if err := host.CreatePrivateFile(path, parts[i]); err != nil {
				return err
			}
		}
	}
	// Also retry a failed directory sync after an earlier successful rename.
	return durable.SyncDir(s.dir)
}
