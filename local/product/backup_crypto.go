package main

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

// Haven snapshot v1. Cleartext magic and a fresh 32-byte salt precede a
// sequence of AEAD records. Each includes a uint32 length, random nonce,
// ciphertext and authentication tag. The AAD binds version and record
// number. One archive is much smaller than GCM's 2^32 random nonce limit.
// An authenticated empty final record prevents accepting truncated prefixes.
// File names, sizes and SHA-256 digests are inside the encrypted stream.
const (
	backupMagic         = "HVEN-SNAPSHOT-01"
	backupBlock         = 256 << 10
	backupOverheadLimit = 200 << 20
)

type backupStream struct {
	f    *os.File
	aead cipher.AEAD
	seq  uint64
}

var backupPattern = regexp.MustCompile(`^Haven-[0-9]{8}-[0-9]{6}Z-[a-f0-9]{20}\.haven$`)

func backupStreamNew(f *os.File, pass []byte, save bool) (*backupStream, error) {
	if len(pass) > 1024 || !utf8.Valid(pass) || utf8.RuneCountInString(strings.TrimSpace(string(pass))) < 12 {
		return nil, errors.New("口令至少 12 个字符，首尾空格不计入长度，最多 1024 字节。")
	}
	var header [len(backupMagic) + 32]byte
	salt := header[len(backupMagic):]
	if save {
		copy(header[:], backupMagic)
		rand.Read(salt)
		if _, e := f.Write(header[:]); e != nil {
			return nil, backupOutputErr
		}
	} else {
		if _, e := io.ReadFull(f, header[:]); e != nil || string(header[:len(backupMagic)]) != backupMagic {
			return nil, backupAuth
		}
	}
	key, e := pbkdf2.Key(sha256.New, string(pass), salt, 600000, 32)
	if e != nil {
		return nil, backupAuth
	}
	defer clear(key)
	block, e := aes.NewCipher(key)
	if e != nil {
		return nil, backupAuth
	}
	gcm, e := cipher.NewGCMWithRandomNonce(block)
	if e != nil {
		return nil, backupAuth
	}
	return &backupStream{f, gcm, 0}, nil
}

func (s *backupStream) aad() []byte {
	s.seq++
	return binary.BigEndian.AppendUint64([]byte(backupMagic), s.seq)
}

func (s *backupStream) put(p []byte) error {
	b := s.aead.Seal(nil, nil, p, s.aad())
	prefix := binary.BigEndian.AppendUint32(nil, uint32(len(b)))
	if _, e := s.f.Write(prefix); e != nil {
		return backupOutputErr
	}
	if _, e := s.f.Write(b); e != nil {
		return backupOutputErr
	}
	return nil
}

func (s *backupStream) get(max int) ([]byte, error) {
	var prefix [4]byte
	if _, e := io.ReadFull(s.f, prefix[:]); e != nil {
		return nil, backupAuth
	}
	size := binary.BigEndian.Uint32(prefix[:])
	if size < uint32(s.aead.Overhead()) || size > uint32(max+s.aead.Overhead()) {
		return nil, backupAuth
	}
	b := make([]byte, size)
	if _, e := io.ReadFull(s.f, b); e != nil {
		return nil, backupAuth
	}
	plain, e := s.aead.Open(b[:0], nil, b, s.aad())
	if e != nil {
		return nil, backupAuth
	}
	return plain, nil
}

func backupEOF(f *os.File) bool {
	var one [1]byte
	n, e := f.Read(one[:])
	return n == 0 && e == io.EOF
}

func (s *backupStream) store(r *os.Root, item backupEntry, buf []byte) error {
	f, st, e := backupOpen(r, item.name)
	if e != nil {
		return e
	}
	defer f.Close()
	unchanged := func(info fs.FileInfo) bool {
		return os.SameFile(item.info, info) && info.Size() == item.size && item.info.ModTime().Equal(info.ModTime())
	}
	if !unchanged(st) {
		return backupInputErr
	}
	if backupCheckSettings(item.name) {
		if !backupConfigOK(f, item.size) {
			return backupInputErr
		}
		if _, e = f.Seek(0, io.SeekStart); e != nil {
			return backupInputErr
		}
	}
	meta := binary.BigEndian.AppendUint64(nil, uint64(item.size))
	if e = s.put(append(meta, item.name...)); e != nil {
		return e
	}
	hash := sha256.New()
	for left := item.size; left > 0; {
		block := buf[:min(left, backupBlock)]
		if _, e = io.ReadFull(f, block); e != nil {
			return backupInputErr
		}
		hash.Write(block)
		if e = s.put(block); e != nil {
			return e
		}
		left -= int64(len(block))
	}
	after, e := f.Stat()
	if e != nil || !unchanged(after) || !backupEOF(f) || !backupSingle(f) {
		return backupInputErr
	}
	return s.put(hash.Sum(nil))
}

func backupCompare(r *os.Root, name string, size int64, want [sha256.Size]byte, errResult error) error {
	f, st, e := backupOpen(r, name)
	if e != nil {
		return errResult
	}
	defer f.Close()
	hash := sha256.New()
	n, e := io.Copy(hash, io.LimitReader(f, size+1))
	if e != nil || st.Size() != size || n != size || [sha256.Size]byte(hash.Sum(nil)) != want {
		return errResult
	}
	return nil
}

// Re-read the complete encrypted archive. During publication compare every
// restored digest to a second read of the original. During extraction compare
// against the newly written files. A nil target is a verify-only pass.
func (s *backupStream) check(src *os.Root, idx *backupIndex, dst *os.Root) error {
	var total int64
	var prev string
	for i := 0; ; i++ {
		meta, e := s.get(8 + backupMaxPath)
		if e != nil {
			return e
		}
		if len(meta) == 0 {
			if i == 0 || !backupEOF(s.f) {
				return backupAuth
			}
			if idx != nil && i != len(idx.entries) {
				return backupInputErr
			}
			return nil
		}
		if i >= backupMaxCount || len(meta) < 9 {
			return backupAuth
		}
		n := binary.BigEndian.Uint64(meta)
		if n > uint64(backupMaxBytes-total) {
			return backupLimit
		}
		total += int64(n)
		name := string(meta[8:])
		if name <= prev || !backupAllowed(name) {
			return backupAuth
		}
		prev = name
		if idx != nil && (i >= len(idx.entries) || idx.entries[i].name != name || idx.entries[i].size != int64(n)) {
			return backupInputErr
		}
		if e = s.checkFile(src, dst, name, int64(n)); e != nil {
			return e
		}
	}
}

func (s *backupStream) checkFile(src, dst *os.Root, name string, size int64) error {
	var out *os.File
	if dst != nil {
		local := filepath.FromSlash(name)
		dir := filepath.Dir(local)
		if dir != "." {
			if e := dst.MkdirAll(dir, 0700); e != nil {
				return backupOutputErr
			}
			p := dst.Name()
			for _, n := range strings.Split(dir, string(os.PathSeparator)) {
				p = filepath.Join(p, n)
				if plainDir(p) != nil {
					return backupOutputErr
				}
			}
		}
		f, e := dst.OpenFile(local, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if e != nil {
			return backupOutputErr
		}
		out = f
		defer func() {
			if out != nil {
				out.Close()
			}
		}()
	}
	hash := sha256.New()
	for left := size; left > 0; {
		expected := min(left, backupBlock)
		b, e := s.get(int(expected))
		if e != nil || len(b) != int(expected) {
			return backupAuth
		}
		hash.Write(b)
		if out != nil {
			if _, e = out.Write(b); e != nil {
				return backupOutputErr
			}
		}
		clear(b)
		left -= expected
	}
	record, e := s.get(sha256.Size)
	sum := [sha256.Size]byte(hash.Sum(nil))
	if e != nil || len(record) != sha256.Size || [sha256.Size]byte(record) != sum {
		return backupAuth
	}
	if out != nil {
		if out.Sync() != nil || out.Close() != nil {
			return backupOutputErr
		}
		out = nil
		return backupCompare(dst, name, size, sum, backupOutputErr)
	}
	if src != nil {
		return backupCompare(src, name, size, sum, backupInputErr)
	}
	return nil
}

func vaultSave(home string, password []byte) (string, error) {
	src, idx, e := backupScan(home)
	if e != nil {
		return "", e
	}
	defer src.Close()
	root, e := backupRoot(home, true)
	if e != nil {
		return "", e
	}
	defer root.Close()
	id, e := randomID()
	if e != nil {
		return "", backupOutputErr
	}
	dest := "Haven-" + time.Now().UTC().Format("20060102-150405Z") + "-" + id + ".haven"
	tmp := dest + ".partial"
	f, e := root.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	if e != nil {
		return "", backupOutputErr
	}
	defer func() { f.Close(); root.Remove(tmp) }()
	stream, e := backupStreamNew(f, password, true)
	if e != nil {
		return "", e
	}
	buf := make([]byte, backupBlock)
	defer clear(buf)
	for _, item := range idx.entries {
		if e = stream.store(src, item, buf); e != nil {
			return "", e
		}
	}
	if e = stream.put(nil); e != nil {
		return "", e
	}
	if f.Sync() != nil {
		return "", backupOutputErr
	}
	if _, e = f.Seek(0, io.SeekStart); e != nil {
		return "", backupOutputErr
	}
	verify, e := backupStreamNew(f, password, false)
	if e != nil {
		return "", e
	}
	latest, expected, e := backupScan(home)
	if e != nil {
		return "", e
	}
	defer latest.Close()
	if e = verify.check(latest, expected, nil); e != nil {
		return "", e
	}
	st, e := f.Stat()
	if e != nil || !backupSingle(f) || f.Close() != nil {
		return "", backupOutputErr
	}
	fresh, e := root.Lstat(tmp)
	if e != nil || !os.SameFile(st, fresh) {
		return "", backupOutputErr
	}
	// Publish without replacing an existing name. NTFS and APFS support hard links.
	if root.Link(tmp, dest) != nil || root.Remove(tmp) != nil {
		return "", backupOutputErr
	}
	return dest, nil
}

func vaultList(home string) ([]string, error) {
	if errors.Is(platformPlain(filepath.Join(home, backupFolder)), fs.ErrNotExist) {
		return nil, nil
	}
	root, e := backupRoot(home, false)
	if e != nil {
		return nil, e
	}
	defer root.Close()
	d, e := root.Open(".")
	if e != nil {
		return nil, backupOutputErr
	}
	defer d.Close()
	items, e := d.ReadDir(backupMaxCount + 1)
	if e != nil && e != io.EOF {
		return nil, backupOutputErr
	}
	if len(items) > backupMaxCount {
		return nil, backupLimit
	}
	var out []string
	for _, entry := range items {
		if backupPattern.MatchString(entry.Name()) && entry.Type().IsRegular() {
			out = append(out, entry.Name())
		}
	}
	sort.Sort(sort.Reverse(sort.StringSlice(out)))
	return out, nil
}

func vaultVerify(home, baseName string, password []byte) error {
	_, err := backupRead(home, baseName, password, false)
	return err
}

func vaultRestore(home, baseName string, password []byte) (string, error) {
	return backupRead(home, baseName, password, true)
}

func backupRead(home, name string, password []byte, restore bool) (string, error) {
	if !backupPattern.MatchString(name) {
		return "", backupAuth
	}
	r, e := backupRoot(home, false)
	if e != nil {
		return "", e
	}
	defer r.Close()
	f, st, e := backupOpen(r, name)
	if e != nil || st.Size() > backupMaxBytes+backupOverheadLimit {
		if f != nil {
			f.Close()
		}
		return "", backupAuth
	}
	defer f.Close()
	verify, e := backupStreamNew(f, password, false)
	if e != nil {
		return "", e
	}
	if e = verify.check(nil, nil, nil); e != nil {
		return "", e
	}
	if !restore {
		return "", nil
	}
	if _, e = f.Seek(0, io.SeekStart); e != nil {
		return "", backupAuth
	}
	stream, e := backupStreamNew(f, password, false)
	if e != nil {
		return "", e
	}
	id, e := randomID()
	if e != nil {
		return "", backupOutputErr
	}
	dst := "Restored-" + time.Now().UTC().Format("20060102-150405Z") + "-" + id
	if r.Mkdir(dst, 0700) != nil {
		return "", backupOutputErr
	}
	full := filepath.Join(r.Name(), dst)
	if platformSecureDir(full) != nil {
		return "", backupOutputErr
	}
	dir, e := r.OpenRoot(dst)
	if e != nil {
		return "", backupOutputErr
	}
	defer dir.Close()
	if e = stream.check(nil, nil, dir); e != nil {
		return "", fmt.Errorf("恢复中断。请勿使用未完成目录 %s。%w", dst, e)
	}
	return full, nil
}
