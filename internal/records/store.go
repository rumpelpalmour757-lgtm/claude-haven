// Package records stores small, versioned byte strings in a local directory.
package records

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
)

var (
	ErrFormat   = errors.New("invalid record")
	ErrSize     = errors.New("value exceeds size limit")
	ErrName     = errors.New("invalid name")
	ErrMissing  = errors.New("record does not exist")
	ErrExists   = errors.New("record already exists")
	ErrConflict = errors.New("version conflict")
	ErrEdit     = errors.New("missing edit function")
	// ErrNotDurable reports that the new version replaced the old one and
	// is visible to readers, but syncing the directory failed, so the
	// replacement may not survive a power loss. Read the record again to
	// see its current version.
	ErrNotDurable = errors.New("record replaced but directory sync failed")
)

var nameChars = [256]uint8{
	'-': 1, '_': 1,
	'0': 1, '1': 1, '2': 1, '3': 1, '4': 1, '5': 1, '6': 1, '7': 1, '8': 1, '9': 1,
	'a': 1, 'b': 1, 'c': 1, 'd': 1, 'e': 1, 'f': 1, 'g': 1, 'h': 1, 'i': 1, 'j': 1,
	'k': 1, 'l': 1, 'm': 1, 'n': 1, 'o': 1, 'p': 1, 'q': 1, 'r': 1, 's': 1, 't': 1,
	'u': 1, 'v': 1, 'w': 1, 'x': 1, 'y': 1, 'z': 1,
}

type stageHooks struct {
	wrap    func(file *os.File, tmp string) sink
	replace func(dir *os.Root, tmp, dst string) error
	sync    func(dir *os.Root) error
}

// Store can be shared between goroutines. The directory must be managed
// exclusively by cooperating writers on a local file system.
type Store struct {
	path  string
	dir   fs.FileInfo
	open  *opening // one per Open, shared by copies; see Close
	stage *stageHooks
}

type Record struct {
	Version uint64
	Value   []byte
}

// Open requires an existing directory. No data files are created here.
func Open(path string) (Store, error) {
	if path != filepath.Clean(path) || !filepath.IsAbs(path) {
		return Store{}, ErrPath
	}
	info, err := os.Lstat(path)
	if err != nil || !info.IsDir() || link(info) {
		return Store{}, ErrPath
	}
	real, err := Directory(path)
	if err != nil || filepath.Dir(real) == real {
		return Store{}, ErrPath
	}
	p, err := pinDir(real, info)
	if err != nil {
		return Store{}, ErrPath
	}
	// openDir checks that real is this same directory and not a link.
	db := Store{path: real, dir: info, open: newOpening(p)}
	root, err := db.openDir()
	if err == nil {
		err = root.Close()
	}
	if err != nil {
		db.Close()
		return Store{}, err
	}
	return db, nil
}

func (s Store) openDir() (*os.Root, error) {
	if s.dir == nil {
		return nil, ErrPath
	}
	info, err := os.Lstat(s.path)
	if err != nil || link(info) || !os.SameFile(info, s.dir) {
		return nil, ErrPath
	}
	root, err := os.OpenRoot(s.path)
	if err != nil {
		return nil, err
	}
	check, err := root.Stat(".")
	if err != nil || !os.SameFile(s.dir, check) {
		root.Close()
		return nil, ErrPath
	}
	return root, nil
}

func validName(name string) bool {
	n := len(name)
	if n == 0 || n > maxName {
		return false
	}
	for i := 0; i < n; i++ {
		if nameChars[name[i]] == 0 {
			return false
		}
	}
	return true
}

// checkedOpen opens a regular file that is not a link and returns what the
// open handle reports about it.
func checkedOpen(root *os.Root, path string, mode int) (*os.File, fs.FileInfo, error) {
	before, err := root.Lstat(path)
	if err != nil {
		return nil, nil, err
	}
	if !before.Mode().IsRegular() || link(before) {
		return nil, nil, ErrFormat
	}
	f, err := root.OpenFile(path, mode, 0)
	if err != nil {
		return nil, nil, err
	}
	after, err := f.Stat()
	if err != nil || !after.Mode().IsRegular() || !os.SameFile(before, after) {
		f.Close()
		return nil, nil, ErrFormat
	}
	return f, after, nil
}

func dataName(name string) string { return "row-" + name + ".dat" }
func lockName(name string) string { return "row-" + name + ".lck" }
func gateName(name string) string { return "row-" + name + ".gat" }

// controlFile opens a record's lock or gate file. Create makes it when
// missing. Read and update make it again only while the committed data file
// exists, for example after a backup that skipped empty files, so a lookup
// of a name that was never created reports ErrMissing and leaves no file.
// The returned FileInfo is nil when the file was just made.
func controlFile(root *os.Root, path, name string, op action) (*os.File, fs.FileInfo, error) {
	mode := controlMode(op)
	for i := 0; ; i++ {
		f, info, err := checkedOpen(root, path, mode)
		if !errors.Is(err, fs.ErrNotExist) {
			return f, info, err
		}
		if i > 0 {
			return nil, nil, ErrMissing
		}
		if op != creating {
			if err := committed(root, name); err != nil {
				return nil, nil, err
			}
		}
		f, err = root.OpenFile(path, os.O_CREATE|mode|os.O_EXCL, 0600)
		if err == nil || !errors.Is(err, fs.ErrExist) {
			return f, nil, err
		}
	}
}

// enter takes the record lock through the gate. Every reader and writer
// takes the gate exclusively while it waits for the record lock. A writer
// waiting for readers to finish therefore keeps new readers out, so a
// steady stream of reads cannot delay a change forever. A reader releases
// the gate as soon as it holds the record lock, so readers still share.
//
// An exclusive holder keeps the gate until it closes the returned handle.
// Then a second writer is stopped at the gate even if someone deletes the
// lock file during an edit and the second writer makes a new one. Only
// losing both files during an edit can let two writers in, and the README
// forbids removing another writer's files.
//
// The lock order is always gate, then record, and nobody waits for the gate
// while holding a record lock. A lock file and gate that are one file (for
// example after a backup tool linked identical empty files) would make the
// two locks exclude each other forever, so that is refused.
func enter(dir *os.Root, name string, record *os.File, recordInfo fs.FileInfo, exclusive bool, op action) (*os.File, error) {
	gate, gateInfo, err := controlFile(dir, gateName(name), name, op)
	if err != nil {
		return nil, err
	}
	// A file made just now cannot be the other one, so only two files
	// that were both opened as they were found need comparing.
	if recordInfo != nil && gateInfo != nil && os.SameFile(recordInfo, gateInfo) {
		err = fmt.Errorf("%w: %s and %s are the same file", ErrFormat, lockName(name), gateName(name))
	}
	// Control files are made with one name each. Records whose gates are
	// each other's lock files would wait for each other forever. In any such
	// loop every record has a gate and a lock file with a second name, so
	// that combination is refused. One extra name alone cannot form a loop.
	if err == nil && linked(gateInfo) && linked(recordInfo) {
		err = fmt.Errorf("%w: %s and %s both have other names; remove the gate file", ErrFormat, lockName(name), gateName(name))
	}
	if err == nil {
		err = lock(gate, true)
	}
	if err == nil {
		err = lock(record, exclusive)
		if err == nil && exclusive {
			return gate, nil
		}
		if unlockErr := unlock(gate); err == nil {
			err = unlockErr
		}
	}
	gate.Close()
	return nil, err
}

// committed is nil when the record's data file is a plain file. Only then
// are missing control files made again, for example after a backup that
// skipped empty files. A data path that is a directory or a link is not a
// record, so a lookup reports ErrFormat and leaves the directory as it is.
func committed(root *os.Root, name string) error {
	info, err := root.Lstat(dataName(name))
	if errors.Is(err, fs.ErrNotExist) {
		return ErrMissing
	}
	if err == nil && (!info.Mode().IsRegular() || link(info)) {
		return fmt.Errorf("%w: %s is not a plain file", ErrFormat, dataName(name))
	}
	return err
}

// controlMode opens control files read-only for reads, so a read works even
// when the lock and gate files are read-only. Locks need no write access.
// Changes open them for writing, so read-only control files stop changes
// at once with a permission error, as before.
func controlMode(op action) int {
	if op == reading {
		return os.O_RDONLY
	}
	return os.O_RDWR
}

type action uint8

const (
	reading action = iota
	creating
	updating
)

// Hold the same lock file across validation, the edit and replacement.
// Releases on all normal returns and on a panic in the callback.
func (s Store) access(name string, op action, do func(dir *os.Root, held func() error) (Record, error)) (Record, error) {
	if !validName(name) {
		return Record{}, ErrName
	}
	if err := s.open.enter(); err != nil {
		return Record{}, err
	}
	defer s.open.leave()
	dir, err := s.openDir()
	if err != nil {
		return Record{}, err
	}
	defer dir.Close()
	if op == creating {
		// A staging path taken by a directory or a link refuses the create
		// before any control file is made, so the failed create leaves
		// nothing behind. Control files are never removed afterwards,
		// because another change may already be waiting on them.
		if info, err := dir.Lstat(stageName(name)); err == nil && (!info.Mode().IsRegular() || link(info)) {
			return Record{}, stageError(stageName(name))
		}
	}
	guard, gate, err := acquire(dir, name, op)
	if err != nil {
		return Record{}, err
	}
	defer guard.Close()
	if gate != nil {
		// Deferred last, so it runs first: the gate opens once the change
		// is complete, while the record lock is still held. Readers can
		// then queue for the record lock as they did before this fix.
		defer gate.Close()
		// A read never uses the staging file, so a file that cannot be
		// reclaimed is left in place and the committed version is still
		// returned. Changes stop until someone removes it.
		if err := clearStage(dir, name); err != nil && op != reading {
			// An update of a record that does not exist reports ErrMissing
			// first, whatever else is wrong with the staging path.
			if op == updating && errors.Is(committed(dir, name), ErrMissing) {
				return Record{}, ErrMissing
			}
			return Record{}, err
		}
	}
	return do(dir, func() error { return stillHeld(dir, name, guard, gate) })
}

// stillHeld runs just before a change replaces the data file. Another
// writer must take both the gate and the record lock, so the change is safe
// while either file at its path is still the one this writer locked. If
// someone removed both during the edit, a second writer may already have
// committed, so the change is dropped with ErrConflict. A removal in the
// short time between this check and the rename is not detected.
func stillHeld(dir *os.Root, name string, guard, gate *os.File) error {
	same := func(path string, f *os.File) bool {
		want, err := f.Stat()
		if err != nil {
			return false
		}
		got, err := dir.Lstat(path)
		return err == nil && os.SameFile(want, got)
	}
	if same(gateName(name), gate) || same(lockName(name), guard) {
		return nil
	}
	return ErrConflict
}

// Normal reads share the lock. Recovery mutates the directory and requires
// exclusive access. Never upgrade a shared lock in place. Drop it and open
// a new handle, then recheck the staged file under the exclusive lock.
// An exclusive caller also gets the gate, still locked; it closes the gate
// after the record lock.
func acquire(dir *os.Root, name string, op action) (*os.File, *os.File, error) {
	exclusive := op != reading
	for {
		f, info, err := controlFile(dir, lockName(name), name, op)
		if err != nil {
			return nil, nil, err
		}
		gate, err := enter(dir, name, f, info, exclusive, op)
		if err != nil {
			f.Close()
			return nil, nil, err
		}
		if exclusive {
			return f, gate, nil
		}
		_, err = dir.Lstat(stageName(name))
		if errors.Is(err, fs.ErrNotExist) {
			return f, nil, nil
		}
		closeErr := f.Close()
		if err != nil {
			return nil, nil, err
		}
		if closeErr != nil {
			return nil, nil, closeErr
		}
		exclusive = true
	}
}

// The .part suffix is reserved for this format. Earlier random file names
// have no trustworthy association with a row and must not be swept.
func stageName(name string) string { return "stage-" + name + ".part" }

// Only the holder of the row lock may reclaim its unfinished file. Check
// both the exact path and the available portion of the encoded header.
// An interrupted first write can leave an empty or partial header.
func clearStage(root *os.Root, name string) error {
	path := stageName(name)
	for {
		f, info, err := checkedOpen(root, path, os.O_RDONLY)
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if errors.Is(err, ErrFormat) {
			return stageError(path)
		}
		if err != nil {
			return err
		}
		again, err := reclaim(root, name, path, f, info)
		if closeErr := f.Close(); err == nil {
			err = closeErr
		}
		if !again {
			return err
		}
	}
}

// reclaim removes the staging file open as f. A change that is still
// running holds a lock on its own staging file until it renames or removes
// it (see holdStage). That only matters after someone removed that writer's
// control files, but then this waits for it and looks again, so a failed or
// finished change cannot lose or publish another change's file. The lock is
// kept until the file is removed.
func reclaim(root *os.Root, name, path string, f *os.File, info fs.FileInfo) (again bool, err error) {
	if lockStage {
		// A staging file is made with one name. One with a second name (for
		// example after a restore linked identical empty files) may be a
		// control file this change already holds, so waiting for it could
		// never end. Such a file is taken only if its lock is free now;
		// otherwise changes stop and reads return the committed version.
		if linked(info) {
			if err := tryLock(f); err != nil {
				if errors.Is(err, errBusy) {
					return false, fmt.Errorf("%w: %s has other names and is in use; remove it", ErrFormat, path)
				}
				return false, err
			}
		} else if err := lock(f, true); err != nil {
			return false, err
		}
		now, err := root.Lstat(path)
		if errors.Is(err, fs.ErrNotExist) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		if !os.SameFile(info, now) {
			return true, nil
		}
		if info, err = f.Stat(); err != nil {
			return false, err
		}
	}
	size := info.Size()
	var header [2 + maxName]byte
	n := int(min(size, int64(2+len(name))))
	if size > int64(overhead+len(name)+MaxValue) {
		return false, stageError(path)
	}
	if _, err := io.ReadFull(f, header[:n]); err != nil {
		return false, err
	}
	before, err := f.Stat()
	if err != nil {
		return false, err
	}
	expected := append([]byte{1, byte(len(name))}, name...)
	if !bytes.Equal(header[:n], expected[:n]) {
		return false, stageError(path)
	}
	after, err := root.Lstat(path)
	if err != nil || link(after) || !after.Mode().IsRegular() ||
		!os.SameFile(before, after) || after.Size() != size {
		return false, stageError(path)
	}
	return false, root.Remove(path)
}

// holdStage locks the writer's own staging file through a second handle,
// kept until the file is renamed or removed. It returns nil where staging
// files are not locked.
func holdStage(dir *os.Root, path string, own fs.FileInfo) (*os.File, error) {
	if !lockStage {
		return nil, nil
	}
	f, err := dir.OpenFile(path, os.O_RDONLY, 0)
	if err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err == nil && !os.SameFile(info, own) {
		err = ErrConflict
	}
	if err == nil {
		err = lock(f, true)
	}
	if err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

// removeOwn removes the staging file only while it is still this writer's.
func removeOwn(dir *os.Root, path string, own fs.FileInfo) {
	now, err := dir.Lstat(path)
	if err == nil && (own == nil || os.SameFile(own, now)) {
		_ = dir.Remove(path)
	}
}

// errBusy is what tryLock returns when the lock is held elsewhere.
var errBusy = errors.New("lock is busy")

// stageError wraps ErrFormat and names the file that blocks changes.
func stageError(path string) error {
	return fmt.Errorf("%w: unrecognized file %s blocks changes to this record", ErrFormat, path)
}

func load(dir *os.Root, name string) (Record, error) {
	f, info, err := checkedOpen(dir, dataName(name), os.O_RDONLY)
	if errors.Is(err, fs.ErrNotExist) {
		return Record{}, ErrMissing
	}
	if err != nil {
		return Record{}, err
	}
	defer f.Close()
	size := info.Size()
	minSize := int64(overhead + len(name))
	maxSize := minSize + MaxValue
	if size < minSize || size > maxSize {
		return Record{}, ErrFormat
	}
	// One spare byte shows a file that grew after the size check.
	buf := make([]byte, int(size)+1)
	n, err := io.ReadFull(f, buf)
	if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) && !errors.Is(err, io.EOF) {
		return Record{}, err
	}
	if int64(n) != size {
		return Record{}, ErrFormat
	}
	return decode(name, buf[:n])
}

type sink interface {
	io.WriteCloser
	Sync() error
}

func finish(out sink, data []byte, replace func() error) error {
	closed := false
	defer func() {
		if !closed {
			_ = out.Close()
		}
	}()
	n, err := out.Write(data)
	if err == nil && n != len(data) {
		err = io.ErrShortWrite
	}
	if err == nil {
		err = out.Sync()
	}
	closed = true
	if closeErr := out.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return replace()
}

func put(dir *os.Root, name, dst string, version uint64, value []byte, held func() error, hooks *stageHooks) (Record, error) {
	data, err := encode(name, Record{Version: version, Value: value})
	if err != nil {
		return Record{}, err
	}
	tmp := stageName(name)
	rawFile, err := dir.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return Record{}, err
	}
	own, err := rawFile.Stat()
	var hold *os.File
	if err == nil {
		hold, err = holdStage(dir, tmp, own)
	}
	if err != nil {
		rawFile.Close()
		removeOwn(dir, tmp, own)
		return Record{}, err
	}
	if hold != nil {
		// Deferred first, so it runs last: the lock stays until the
		// staging file is renamed or removed.
		defer hold.Close()
	}
	renamed := false
	defer func() {
		if !renamed {
			removeOwn(dir, tmp, own)
		}
	}()

	var out sink = rawFile
	if hooks != nil && hooks.wrap != nil {
		out = hooks.wrap(rawFile, tmp)
	}
	err = finish(out, data, func() error {
		if err := held(); err != nil {
			return err
		}
		if hooks != nil && hooks.replace != nil {
			return hooks.replace(dir, tmp, dst)
		}
		return dir.Rename(tmp, dst)
	})
	if err != nil {
		return Record{}, err
	}
	renamed = true
	sync := syncDir
	if hooks != nil && hooks.sync != nil {
		sync = hooks.sync
	}
	if err := sync(dir); err != nil {
		return Record{}, fmt.Errorf("%w: %w", ErrNotDurable, err)
	}

	var result []byte
	if value != nil {
		start := 10 + len(name)
		end := len(data) - 4
		result = data[start:end:end]
	}
	return Record{Version: version, Value: result}, nil
}

// editError carries an edit's error that mentions ErrNotDurable. That
// sentinel means a new version is visible, which is untrue after a cancelled
// edit, so errors.Is reports every other error in the chain but not it.
type editError struct{ err error }

func (e editError) Error() string { return e.err.Error() }

func (e editError) Is(target error) bool {
	return target != ErrNotDurable && errors.Is(e.err, target)
}

func (e editError) As(target any) bool { return errors.As(e.err, target) }

// Create starts at version 1 and never overwrites an existing file.
func (s Store) Create(name string, value []byte) (Record, error) {
	if len(value) > MaxValue {
		return Record{}, ErrSize
	}
	return s.access(name, creating, func(dir *os.Root, held func() error) (Record, error) {
		dst := dataName(name)
		_, err := dir.Lstat(dst)
		if err == nil {
			return Record{}, ErrExists
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return Record{}, err
		}
		return put(dir, name, dst, 1, value, held, s.stage)
	})
}

// Read returns independent bytes. Mutating them cannot change the file.
func (s Store) Read(name string) (Record, error) {
	return s.access(name, reading, func(dir *os.Root, _ func() error) (Record, error) {
		return load(dir, name)
	})
}

// Update calls edit only for a matching version. An error from edit cancels
// the write. The callback runs under the lock and must not call this store.
func (s Store) Update(name string, expected uint64, edit func([]byte) ([]byte, error)) (Record, error) {
	if edit == nil {
		return Record{}, ErrEdit
	}
	return s.access(name, updating, func(dir *os.Root, held func() error) (Record, error) {
		dst := dataName(name)
		old, err := load(dir, name)
		if err != nil {
			return Record{}, err
		}
		if old.Version != expected || expected == ^uint64(0) {
			return Record{}, ErrConflict
		}
		next, err := edit(old.Value)
		if errors.Is(err, ErrNotDurable) {
			// Nothing was written, so this must not read as a commit.
			return Record{}, editError{err}
		}
		if err != nil {
			return Record{}, err
		}
		if len(next) > MaxValue {
			return Record{}, ErrSize
		}
		return put(dir, name, dst, expected+1, next, held, s.stage)
	})
}
