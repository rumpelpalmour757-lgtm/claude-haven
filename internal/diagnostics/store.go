package diagnostics

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Lee-xeo/Claude-Cage/internal/host"
)

const (
	RetentionDays       = 14
	MaxBytes      int64 = 40 << 20
	FileBytes     int64 = 5 << 20
	MaxMessage          = 24 << 10
)

type Store struct {
	dir                 string
	maxBytes, fileBytes int64
	retention           time.Duration
	now                 func() time.Time
}

type Event struct {
	Time    string `json:"time"`
	Level   string `json:"level"`
	Source  string `json:"source"`
	Message string `json:"message"`
	PID     int    `json:"pid"`
}

type Info struct {
	RetentionDays int   `json:"retention_days"`
	MaxBytes      int64 `json:"max_bytes"`
	GuestMaxBytes int64 `json:"guest_max_bytes"`
	Bytes         int64 `json:"bytes"`
	Files         int   `json:"files"`
	// Degraded reports logs that could not be rotated, written to the
	// active log or cleaned up; Problem says why.
	Degraded bool   `json:"log_degraded"`
	Problem  string `json:"log_problem,omitempty"`
}

func New(profile string) *Store {
	return &Store{dir: filepath.Join(profile, "logs"), maxBytes: MaxBytes, fileBytes: FileBytes, retention: RetentionDays * 24 * time.Hour, now: time.Now}
}

// A process mutex also serializes callers on platforms whose file locks are
// process scoped. The OS lock coordinates the controller and native helpers.
var storeMu sync.Mutex

// Tests stand in for another program that holds a log through these.
var (
	renameLog = os.Rename
	removeLog = os.Remove
	openLog   = privateFile
)

func (s *Store) withLock(fn func() error) error {
	storeMu.Lock()
	defer storeMu.Unlock()
	if err := host.EnsurePrivateDir(s.dir); err != nil {
		return err
	}
	path := filepath.Join(s.dir, ".lock")
	f, err := openLogLock(path)
	if err != nil {
		return err
	}
	defer f.Close()
	if err = lock(f); err != nil {
		return err
	}
	defer unlock(f)
	return fn()
}
func privateFile(path string, flags int) (*os.File, error) {
	if st, err := os.Lstat(path); err == nil {
		if !st.Mode().IsRegular() {
			return nil, errors.New("diagnostic file is not regular")
		}
		if err = host.CheckPrivateFile(path); err != nil {
			return nil, err
		}
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	f, err := os.OpenFile(path, flags, 0600)
	if err == nil {
		err = host.ProtectFile(path)
		if err != nil {
			f.Close()
			return nil, err
		}
	}
	return f, err
}
func owned(name string) bool {
	return name == "events.jsonl" || strings.HasPrefix(name, "events-") && strings.HasSuffix(name, ".jsonl")
}
func (s *Store) files() ([]os.FileInfo, error) {
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		return nil, err
	}
	var files []os.FileInfo
	for _, entry := range entries {
		if !owned(entry.Name()) {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return nil, err
		}
		if info.Mode().IsRegular() {
			files = append(files, info)
		}
	}
	sort.Slice(files, func(i, j int) bool { return files[i].ModTime().Before(files[j].ModTime()) })
	return files, nil
}

// ErrNotRemoved marks a cleanup that skipped a log it could not remove, such
// as one another program holds open on Windows. The skipped file still counts
// toward the budget and the next cleanup tries again; the store keeps
// recording while the rest of its logs fit.
var ErrNotRemoved = errors.New("诊断日志无法删除")

// errOverBudget means the logs that could be removed do not make room for
// the next records. Nothing more is written until they do.
var errOverBudget = errors.New("诊断日志超过上限且无法清理")

// recordable reports whether the store may still write after a cleanup: it
// either succeeded or only skipped files while staying within its budget.
func recordable(err error) bool {
	return err == nil || errors.Is(err, ErrNotRemoved) && !errors.Is(err, errOverBudget)
}

// cleanLocked removes expired logs, then the oldest others until reserve more
// bytes fit the budget. It never removes the active log or the newest
// fallback log, the files new records go to: a write may already have one
// of them open. When the logs it could remove do not make room, for example
// because another program holds some, it reports errOverBudget.
func (s *Store) cleanLocked(reserve int64) error {
	_, err := s.cleanFiles(reserve, false)
	return err
}

// activeRemovedProblem tells the summary that maintenance removed the files
// new records go to, because logs another program holds left no other way
// to stay within the budget.
const activeRemovedProblem = "已删除当前诊断日志以保持在上限内（其他日志被占用无法删除）"

// cleanFiles is cleanLocked. With removeCurrent, which only maintenance
// passes while no write has a log open, it may also remove the active and
// newest fallback logs, after every other log and only when that brings the
// store within its budget; removedCurrent reports that it did.
func (s *Store) cleanFiles(reserve int64, removeCurrent bool) (removedCurrent bool, err error) {
	files, err := s.files()
	if err != nil {
		return false, err
	}
	var size int64
	var live []os.FileInfo
	var kept []error
	remove := func(f os.FileInfo) bool {
		err := removeLog(filepath.Join(s.dir, f.Name()))
		if err == nil || os.IsNotExist(err) {
			return true
		}
		kept = append(kept, err)
		return false
	}
	newestFallback := ""
	seen := make(map[string]bool, len(files))
	for _, f := range files {
		path := filepath.Join(s.dir, f.Name())
		seen[path] = true
		if s.expired(path, f) {
			if !remove(f) {
				size += f.Size()
			}
			continue
		}
		size += f.Size()
		live = append(live, f)
		if fallbackLog(f.Name()) {
			newestFallback = f.Name() // files are sorted oldest first
		}
	}
	current := func(f os.FileInfo) bool { return f.Name() == "events.jsonl" || f.Name() == newestFallback }
	// pending counts the bytes removal may still free.
	var pending, currentSize int64
	for _, f := range live {
		if current(f) {
			currentSize += f.Size()
		} else {
			pending += f.Size()
		}
	}
	if !removeCurrent {
		currentSize = 0
	}
	// Remove older logs only while removing the rest can still make room.
	// A log another program holds cannot be removed; once that leaves too
	// little, stop rather than remove logs for nothing.
	for _, f := range live {
		if size+reserve <= s.maxBytes || size-pending-currentSize+reserve > s.maxBytes {
			break
		}
		if current(f) {
			continue
		}
		pending -= f.Size()
		if remove(f) {
			size -= f.Size()
		}
	}
	if removeCurrent && size+reserve > s.maxBytes && size-currentSize+reserve <= s.maxBytes {
		for _, f := range live {
			if size+reserve <= s.maxBytes {
				break
			}
			if !current(f) {
				continue
			}
			if !remove(f) {
				break
			}
			size -= f.Size()
			removedCurrent = true
		}
	}
	for path := range rotatedBirths {
		if filepath.Dir(path) == s.dir && !seen[path] {
			delete(rotatedBirths, path)
		}
	}
	if len(kept) > 0 {
		err = fmt.Errorf("%w: %w", ErrNotRemoved, errors.Join(kept...))
	}
	if size+reserve > s.maxBytes {
		if err == nil {
			return removedCurrent, errOverBudget
		}
		err = fmt.Errorf("%w: %w", errOverBudget, err)
	}
	return removedCurrent, err
}

func (s *Store) expired(path string, f os.FileInfo) bool {
	return s.now().Sub(s.born(path, f)) > s.retention
}

// Rotated files are never written again, so their first record's time stays
// valid while name, size and modification time match. Every append runs a
// cleanup; caching avoids reopening each rotated file (and, on Windows,
// rewriting its ACL) for every monitor record. Guarded by storeMu.
type rotatedBirth struct {
	size      int64
	mod, born time.Time
}

var rotatedBirths = map[string]rotatedBirth{}

func (s *Store) born(path string, f os.FileInfo) time.Time {
	rotated := f.Name() != "events.jsonl"
	if cached, ok := rotatedBirths[path]; rotated && ok && cached.size == f.Size() && cached.mod.Equal(f.ModTime()) {
		return cached.born
	}
	born := f.ModTime()
	first, err := privateFile(path, os.O_RDONLY)
	if err != nil {
		return born
	}
	line, _ := bufio.NewReader(io.LimitReader(first, MaxMessage*8)).ReadBytes('\n')
	first.Close()
	var event Event
	if json.Unmarshal(line, &event) == nil {
		if stamp, err := time.Parse(time.RFC3339Nano, event.Time); err == nil && stamp.Before(born) {
			born = stamp
		}
	}
	if rotated {
		rotatedBirths[path] = rotatedBirth{size: f.Size(), mod: f.ModTime(), born: born}
	}
	return born
}

// activeBirths caches, per active log path, when the file it names was
// born. A rotation that failed, possibly in an earlier process, leaves a
// file born on an earlier day but appended today; its first record decides.
// The cache saves reading it for every record. Guarded by storeMu.
type activeBirth struct {
	file os.FileInfo
	born time.Time
}

var activeBirths = map[string]activeBirth{}

func (s *Store) activeBorn(path string, st os.FileInfo) time.Time {
	if cached, ok := activeBirths[path]; ok && os.SameFile(cached.file, st) && st.Size() >= cached.file.Size() {
		return cached.born
	}
	born := s.born(path, st)
	// On Windows SameFile reads the file's identity on first use; read it
	// now, before a rotation can put another file at this path.
	os.SameFile(st, st)
	activeBirths[path] = activeBirth{file: st, born: born}
	return born
}

// Clean is the periodic maintenance. No write has a log open meanwhile, so
// it may remove the active log as a last resort; see cleanFiles.
func (s *Store) Clean() error {
	return s.withLock(func() error {
		_, err := s.cleanFiles(0, true)
		return err
	})
}
func (s *Store) Info() (info Info, err error) {
	info = Info{RetentionDays: RetentionDays, MaxBytes: s.maxBytes, GuestMaxBytes: 10 << 20}
	err = s.withLock(func() error {
		var problems []string
		if problem := logProblems[s.dir]; problem != "" {
			problems = append(problems, problem)
		}
		removedCurrent, err := s.cleanFiles(0, true)
		if err != nil {
			// Logs that cannot be removed, even past the budget, are a
			// state to report, not a reason to hide the summary.
			if !errors.Is(err, ErrNotRemoved) && !errors.Is(err, errOverBudget) {
				return err
			}
			if problem := s.describe(err); len(problems) == 0 || problems[0] != problem {
				problems = append(problems, problem)
			}
		}
		if removedCurrent {
			problems = append(problems, activeRemovedProblem)
		}
		info.Degraded = len(problems) > 0
		info.Problem = strings.Join(problems, "\n")
		files, err := s.files()
		if err != nil {
			return err
		}
		for _, f := range files {
			info.Bytes += f.Size()
			info.Files++
		}
		return nil
	})
	return
}
func (s *Store) Record(level, source, message string) error {
	return s.appendEvents([]Event{{Level: level, Source: source, Message: message}})
}

// EventsSince returns the stored, already redacted events of one source
// recorded at or after since, oldest file first.
func (s *Store) EventsSince(since time.Time, source string) ([]Event, error) {
	var events []Event
	err := s.withLock(func() error {
		files, err := s.files()
		if err != nil {
			return err
		}
		for _, info := range files {
			// A newly written file's mtime can lag its record timestamps
			// by a kernel clock tick. Only our rotation timestamp provides
			// an upper bound; the active file is filtered record by record.
			name := strings.TrimPrefix(info.Name(), "events-")
			if stamp, _, ok := strings.Cut(name, "-"); ok {
				if rotation, err := strconv.ParseInt(stamp, 10, 64); err == nil && time.Unix(0, rotation).Before(since) {
					continue
				}
			}
			f, err := privateFile(filepath.Join(s.dir, info.Name()), os.O_RDONLY)
			if err != nil {
				return err
			}
			scanner := bufio.NewScanner(f)
			scanner.Buffer(make([]byte, 0, 64<<10), MaxMessage*8)
			for scanner.Scan() {
				var event Event
				if json.Unmarshal(scanner.Bytes(), &event) != nil || event.Source != source {
					continue
				}
				if stamp, err := time.Parse(time.RFC3339Nano, event.Time); err == nil && !stamp.Before(since) {
					events = append(events, event)
				}
			}
			err = scanner.Err()
			f.Close()
			if err != nil {
				return err
			}
		}
		return nil
	})
	// Records written to a fallback log while the active one was held can
	// sit in a file older than the active log.
	sort.SliceStable(events, func(i, j int) bool {
		a, _ := time.Parse(time.RFC3339Nano, events[i].Time)
		b, _ := time.Parse(time.RFC3339Nano, events[j].Time)
		return a.Before(b)
	})
	return events, err
}

// appendEvents amortizes filesystem and permission checks across one bounded
// stream chunk. Rotation still applies between records, under the process lock.
func (s *Store) appendEvents(events []Event) error {
	if len(events) == 0 {
		return nil
	}
	records := make([][]byte, 0, len(events))
	var size int64
	for _, event := range events {
		switch event.Level {
		case "debug", "info", "warn", "error":
		default:
			event.Level = "error"
		}
		// Redact before bounding; partial secrets must not reach disk.
		event.Message = Redact(event.Message)
		if len(event.Message) > MaxMessage {
			event.Message = event.Message[:MaxMessage] + " [truncated]"
		}
		event.Source = Redact(event.Source)
		if len(event.Source) > 64 {
			event.Source = "unknown"
		}
		event.Time = s.now().UTC().Format(time.RFC3339Nano)
		event.PID = os.Getpid()
		b, err := json.Marshal(event)
		if err != nil {
			return err
		}
		b = append(b, '\n')
		records = append(records, b)
		size += int64(len(b))
	}
	return s.withLock(func() error { return s.appendLocked(records, size) })
}

// fallbackLog reports a log that took records while the active log could
// not be rotated or opened, for example because another program held it.
func fallbackLog(name string) bool {
	return strings.HasPrefix(name, "events-held-") && strings.HasSuffix(name, ".jsonl")
}

// logProblems keeps, per log directory, why the latest records could not
// be written to the active log. Info reports it until a later write reaches
// the active log again. Guarded by storeMu.
var logProblems = map[string]string{}

// describe removes the log directory from an error shown to the user.
func (s *Store) describe(err error) string {
	return strings.ReplaceAll(err.Error(), s.dir+string(filepath.Separator), "")
}

type logFile struct {
	path string
	f    *os.File
	size int64
	buf  []byte
}

func (l *logFile) flush() error {
	if len(l.buf) == 0 {
		return nil
	}
	written := l.size - int64(len(l.buf))
	_, err := l.f.Write(l.buf)
	if err != nil {
		// A disk that filled up mid-record would otherwise leave a partial
		// line that also spoils the next record appended to it.
		_ = l.f.Truncate(written)
		l.size = written
	}
	l.buf = l.buf[:0]
	return err
}

// open opens the log for appending. A process that crashed mid-write can
// leave a partial last record; the next one then starts on its own line, so
// it stays readable, and open reports the byte that adds.
func (l *logFile) open() (sep int64, err error) {
	f, err := openLog(l.path, os.O_CREATE|os.O_RDWR|os.O_APPEND)
	if err != nil {
		return 0, err
	}
	l.f = f
	if l.size > 0 {
		var last [1]byte
		if n, _ := f.ReadAt(last[:], l.size-1); n == 1 && last[0] != '\n' {
			l.buf = append(l.buf, '\n')
			l.size++
			sep = 1
		}
	}
	return sep, nil
}

func (l *logFile) close() error {
	if l.f == nil {
		return nil
	}
	err := l.flush()
	err = errors.Join(err, l.f.Close())
	l.f = nil
	return err
}

func (s *Store) appendLocked(records [][]byte, size int64) (returned error) {
	path := filepath.Join(s.dir, "events.jsonl")
	day := s.now().UTC().Format("2006-01-02")
	// problem is why records went to a fallback log instead of the active one.
	var problem error
	active := &logFile{path: path}
	var fallback *logFile
	defer func() {
		returned = errors.Join(returned, active.close())
		if fallback != nil {
			returned = errors.Join(returned, fallback.close())
		}
		switch {
		case returned != nil:
			logProblems[s.dir] = s.describe(returned)
		case problem != nil && fallback != nil:
			logProblems[s.dir] = "诊断日志暂时写入备用文件：" + s.describe(problem)
		case problem != nil:
			// The held file still had room: records stayed in it.
			logProblems[s.dir] = "诊断日志暂时无法轮换，继续写入当前日志：" + s.describe(problem)
		default:
			delete(logProblems, s.dir)
		}
	}()
	usable, stale := true, false
	if st, err := os.Lstat(path); err == nil {
		if !st.Mode().IsRegular() {
			return errors.New("diagnostic file is not regular")
		} else {
			active.size = st.Size()
			// A record of an earlier day starts a new file. After the file
			// could not be rotated it may have been appended today, so its
			// first record decides.
			stale = st.ModTime().UTC().Format("2006-01-02") != day
			if !stale {
				stale = s.activeBorn(path, st).UTC().Format("2006-01-02") != day
			}
		}
	} else if !os.IsNotExist(err) {
		usable, problem = false, err
	}
	// Every file that is about to receive records must leave room for them.
	clean := true
	for _, b := range records {
		n := int64(len(b))
		if usable && active.size > 0 && (stale || active.size+n > s.fileBytes) {
			if err := active.close(); err != nil {
				return err
			}
			next := filepath.Join(s.dir, fmt.Sprintf("events-%d-%d.jsonl", s.now().UnixNano(), os.Getpid()))
			if err := renameLog(path, next); err != nil && !os.IsNotExist(err) {
				// Keep appending while the held file has room, as Windows
				// allows; otherwise use a fallback log until it is released.
				problem, stale = err, false
				usable = active.size+n <= s.fileBytes
			} else {
				active.size, stale, clean = 0, false, true
			}
		}
		// sep is the line break that ends a crash's partial last record.
		var sep int64
		var err error
		if usable && active.f == nil {
			if sep, err = active.open(); err != nil {
				usable, problem, sep = false, err, 0
			}
		}
		target := active
		if !usable {
			if fallback == nil || fallback.size+n > s.fileBytes {
				if fallback != nil {
					if err := fallback.close(); err != nil {
						return err
					}
				}
				var err error
				if fallback, err = s.fallbackFor(n, day); err != nil {
					return err
				}
				clean = true
			}
			target = fallback
		}
		// A fallback log that already exists is opened before the cleanup
		// so a partial last record is counted; a new one only after it.
		if target.f == nil && target.size > 0 {
			if sep, err = target.open(); err != nil {
				return err
			}
		}
		if clean {
			// Oversized batches are split by Stream; cap reserve for small test stores.
			if err := s.cleanLocked(min(size+sep, s.fileBytes, s.maxBytes)); !recordable(err) {
				return err
			}
			clean = false
		}
		if target.f == nil {
			if _, err = target.open(); err != nil {
				return err
			}
		}
		target.buf = append(target.buf, b...)
		target.size += n
		size -= n
	}
	return nil
}

// fallbackFor continues today's newest fallback log while it has room for n
// more bytes, or names a new one.
func (s *Store) fallbackFor(n int64, day string) (*logFile, error) {
	files, err := s.files()
	if err != nil {
		return nil, err
	}
	for i := len(files) - 1; i >= 0; i-- {
		f := files[i]
		if !fallbackLog(f.Name()) {
			continue
		}
		if f.ModTime().UTC().Format("2006-01-02") == day && f.Size()+n <= s.fileBytes {
			return &logFile{path: filepath.Join(s.dir, f.Name()), size: f.Size()}, nil
		}
		break
	}
	return &logFile{path: filepath.Join(s.dir, fmt.Sprintf("events-held-%d-%d.jsonl", s.now().UnixNano(), os.Getpid()))}, nil
}

var defaultMu sync.RWMutex
var defaultStore *Store

func SetDefault(s *Store) { defaultMu.Lock(); defaultStore = s; defaultMu.Unlock() }
func Default() *Store     { defaultMu.RLock(); defer defaultMu.RUnlock(); return defaultStore }
func Log(level, source, message string) {
	if s := Default(); s != nil {
		reportLogFailure(source, message, s.Record(level, source, message))
	}
}

// lastLogFailure is the latest failure Log reported, so a store that keeps
// failing the same way is reported once rather than for every record.
var (
	logFailureMu   sync.Mutex
	lastLogFailure string
)

// reportLogFailure writes a record the logs could not store to standard
// error, so that why diagnostics are missing stays visible.
func reportLogFailure(source, message string, err error) {
	logFailureMu.Lock()
	defer logFailureMu.Unlock()
	if err == nil {
		lastLogFailure = ""
		return
	}
	reason := Redact(err.Error())
	if reason == lastLogFailure {
		return
	}
	lastLogFailure = reason
	message = Redact(message)
	if len(message) > 512 {
		message = message[:512] + " [truncated]"
	}
	fmt.Fprintf(os.Stderr, "diagnostics: could not record %s %q: %s\n", Redact(source), message, reason)
}
