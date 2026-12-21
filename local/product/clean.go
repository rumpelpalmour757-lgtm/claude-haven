package main

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Only two known regenerable leaves. Never move a directory or enumerate a
// user's arbitrary cache files. Digests detect accidental edits, not a malicious
// process running as this same user. Restores never replace newly created data.
const cacheShelf = "HavenLocal-Quarantine"
const cacheTime = "20060102-150405.000000000"
const cacheLimit = 16 << 20

var cacheBatchPattern = regexp.MustCompile(`^[0-9]{8}-[0-9]{6}\.[0-9]{9}-[a-f0-9]{20}$`)
var cacheHashPattern = regexp.MustCompile(`^[a-f0-9]{64}$`)
var cacheLabels = [...]string{"cache/changelog.md", "stats-cache.json"}
var (
	errCacheUnsafe   = errors.New("缓存目录或文件无法核实。请检查链接、硬链接、访问权限及单文件 16 MiB 限制。")
	errCacheBusy     = errors.New("当前账户的 Claude 或 Node 可能仍在运行，或进程归属未能核实。请先退出本账户相关程序再重试。不会读取命令行或结束进程。")
	errCacheLocked   = errors.New("另一个暂存或还原操作正在进行，请稍后重试。")
	errCacheChanged  = errors.New("缓存内容已变化，已停止本次操作。请刷新后重新核对，原文件均未改动。")
	errCacheEmpty    = errors.New("未发现可处理的两种缓存文件。其他内容保持原样。")
	errCacheNone     = errors.New("没有待还原的缓存批次。")
	errCacheMultiple = errors.New("有多个缓存批次，时间戳不能证明先后。请在菜单 16 明确选择。")
	errCacheConflict = errors.New("原位置已有文件或父目录不可用。为避免覆盖，整批取消还原。")
)

type cacheItem struct {
	label, digest string
	size          int64
}

func (it cacheItem) parked() string   { return filepath.Base(it.label) + "-" + it.digest }
func (it cacheItem) original() string { return filepath.Join(".claude", filepath.FromSlash(it.label)) }

func (it cacheItem) valid() bool {
	for _, label := range cacheLabels {
		if label == it.label && cacheHashPattern.MatchString(it.digest) {
			return true
		}
	}
	return false
}

func cacheLeaf(home, rel string) (cacheItem, error) {
	if !filepath.IsAbs(home) || filepath.Clean(home) != home || plainDir(home) != nil || !filepath.IsLocal(rel) {
		return cacheItem{}, errCacheUnsafe
	}
	dir := home
	for _, p := range strings.Split(filepath.Dir(rel), string(filepath.Separator)) {
		dir = filepath.Join(dir, p)
		if errors.Is(platformPlain(dir), fs.ErrNotExist) {
			return cacheItem{}, fs.ErrNotExist
		}
		if plainDir(dir) != nil {
			return cacheItem{}, errCacheUnsafe
		}
	}
	if e := platformPlain(filepath.Join(home, rel)); errors.Is(e, fs.ErrNotExist) {
		return cacheItem{}, fs.ErrNotExist
	} else if e != nil {
		return cacheItem{}, errCacheUnsafe
	}
	r, e := os.OpenRoot(home)
	if e != nil {
		return cacheItem{}, errCacheUnsafe
	}
	defer r.Close()
	st, e := r.Lstat(rel)
	if e != nil || !st.Mode().IsRegular() || st.Size() > cacheLimit {
		return cacheItem{}, errCacheUnsafe
	}
	f, e := r.Open(rel)
	if e != nil {
		return cacheItem{}, errCacheUnsafe
	}
	defer f.Close()
	after, e := f.Stat()
	if e != nil || !os.SameFile(st, after) {
		return cacheItem{}, errCacheUnsafe
	}
	return cacheFingerprint(f)
}
func cacheFingerprint(f *os.File) (cacheItem, error) {
	st, e := f.Stat()
	if e != nil || !st.Mode().IsRegular() || st.Size() > cacheLimit || !cacheUnique(f) {
		return cacheItem{}, errCacheUnsafe
	}
	h := sha256.New()
	n, e := io.Copy(h, io.LimitReader(f, cacheLimit+1))
	if e != nil || n != st.Size() {
		return cacheItem{}, errCacheUnsafe
	}
	return cacheItem{size: n, digest: hex.EncodeToString(h.Sum(nil))}, nil
}
func cacheInspect(home string) ([]cacheItem, error) {
	var items []cacheItem
	for _, label := range cacheLabels {
		item, e := cacheLeaf(home, cacheItem{label: label}.original())
		if errors.Is(e, fs.ErrNotExist) {
			continue
		}
		if e != nil {
			return nil, e
		}
		item.label = label
		items = append(items, item)
	}
	if len(items) == 0 {
		return nil, errCacheEmpty
	}
	return items, nil
}
func cacheSummary(items []cacheItem) string {
	var b strings.Builder
	for _, it := range items {
		fmt.Fprintf(&b, "  ~/.claude/%s  ·  %d 字节\n", it.label, it.size)
	}
	return b.String()
}
func cachePreview(home string) (string, error) {
	items, e := cacheInspect(home)
	if e != nil {
		return "", e
	}
	return "将移入当前用户的 ~/" + cacheShelf + " 私有目录（未加密，不释放磁盘空间）\n" + cacheSummary(items) + "请先退出所有 Claude 和命令行会话。其他文件保留。", nil
}

type cacheBatch struct {
	id      string
	summary string
}

func cacheCheckShelf(home string) error {
	if !filepath.IsAbs(home) || filepath.Clean(home) != home || plainDir(home) != nil {
		return errCacheUnsafe
	}
	root := filepath.Join(home, cacheShelf)
	if errors.Is(platformPlain(root), fs.ErrNotExist) {
		return errCacheNone
	}
	if privateDir(root, false) != nil {
		return errCacheUnsafe
	}
	return nil
}

// Inspect names and sizes for the chooser. Read and verify contents only for
// the selected batch. Never infer recency from the UTC part of a batch ID.
func cacheBatchEntries(home, id string) ([]cacheItem, error) {
	if !cacheBatchPattern.MatchString(id) {
		return nil, errCacheUnsafe
	}
	if e := cacheCheckShelf(home); e != nil {
		return nil, e
	}
	return cacheBatchEntriesChecked(filepath.Join(home, cacheShelf), id, func(d string) error {
		return privateDir(d, false)
	})
}

func cacheBatchEntriesChecked(shelf, id string, checkDir func(string) error) ([]cacheItem, error) {
	d := filepath.Join(shelf, id)
	if checkDir(d) != nil {
		return nil, errCacheUnsafe
	}
	leaves, e := os.ReadDir(d)
	if e != nil || len(leaves) > len(cacheLabels)+2 {
		return nil, errCacheUnsafe
	}
	var items []cacheItem
	seen := map[string]bool{}
	for _, leaf := range leaves {
		info, e := leaf.Info()
		if e != nil || !info.Mode().IsRegular() || platformPlain(filepath.Join(d, leaf.Name())) != nil {
			return nil, errCacheUnsafe
		}
		if leaf.Name() == ".DS_Store" || leaf.Name() == "desktop.ini" {
			continue
		}
		// Never open unrelated files or user documents dropped in a batch.
		var item cacheItem
		for _, label := range cacheLabels {
			if hash, ok := strings.CutPrefix(leaf.Name(), filepath.Base(label)+"-"); ok {
				item.label = label
				item.digest = hash
				break
			}
		}
		if !item.valid() || seen[item.label] || info.Size() < 0 || info.Size() > cacheLimit {
			return nil, errCacheUnsafe
		}
		seen[item.label] = true
		item.size = info.Size()
		items = append(items, item)
	}
	return items, nil
}

func cacheReadBatch(home, id string) (string, []cacheItem, error) {
	items, e := cacheBatchEntries(home, id)
	if e != nil {
		return "", nil, e
	}
	if len(items) == 0 {
		return "", nil, errCacheNone
	}
	for _, item := range items {
		actual, e := cacheLeaf(home, filepath.Join(cacheShelf, id, item.parked()))
		if e != nil || actual.digest != item.digest || actual.size != item.size {
			return "", nil, errors.New("隔离批次内容不匹配，未还原文件。")
		}
		target := filepath.Join(home, item.original())
		if plainDir(filepath.Join(home, ".claude")) != nil || plainDir(filepath.Dir(target)) != nil || !errors.Is(platformPlain(target), fs.ErrNotExist) {
			return "", nil, errCacheConflict
		}
	}
	return id, items, nil
}

func cacheChoose(home string, ask askUser) (string, error) {
	return cacheChooseTo(home, ask, os.Stdout)
}

func cacheScanBatches(home string, interactive bool) ([]cacheBatch, error) {
	if e := cacheCheckShelf(home); e != nil {
		return nil, e
	}
	// Never enumerate a batch while its permissions or contents are changing.
	unlock, err := cacheLock(home)
	if err != nil {
		return nil, err
	}
	defer unlock()
	if err := cacheCheckShelf(home); err != nil {
		return nil, err
	}
	shelf := filepath.Join(home, cacheShelf)
	entries, e := os.ReadDir(shelf)
	if e != nil {
		return nil, errCacheUnsafe
	}
	checkDir, e := platformBatchDirChecker(len(entries))
	if e != nil {
		return nil, errCacheUnsafe
	}
	batches := make([]cacheBatch, 0, min(len(entries), 64))
	for _, entry := range entries {
		id := entry.Name()
		if !cacheBatchPattern.MatchString(id) {
			continue
		}
		items, e := cacheBatchEntriesChecked(shelf, id, checkDir)
		if e != nil {
			return nil, e
		}
		if len(items) == 0 {
			continue
		}
		// No selection or restore can proceed once ambiguity is established.
		// A caller that can choose still needs every validated batch in order.
		if !interactive && len(batches) != 0 {
			return nil, errCacheMultiple
		}
		batches = append(batches, cacheBatch{id, cacheSummary(items)})
	}
	return batches, nil
}

func cacheChooseTo(home string, ask askUser, out io.Writer) (string, error) {
	// The prompt may remain open indefinitely. Selection and transfer both
	// recheck the chosen batch, so the scan lock need not outlive the scan.
	batches, err := cacheScanBatches(home, ask != nil)
	if err != nil {
		return "", err
	}
	switch len(batches) {
	case 0:
		return "", errCacheNone
	case 1:
		return batches[0].id, nil
	}
	list := bufio.NewWriter(out)
	fmt.Fprintln(list, "存在多个暂存批次。以下按批次名排列，时钟可能回拨，编号不代表操作先后。")
	for i, b := range batches {
		fmt.Fprintf(list, " %d   %s\n%s", i+1, b.id, b.summary)
	}
	if err := list.Flush(); err != nil {
		return "", errors.New("无法完整显示暂存批次，已取消还原。")
	}
	n, e := strconv.Atoi(ask("请输入要还原的批次编号，无法确认请直接回车取消 › "))
	if e != nil || n < 1 || n > len(batches) {
		return "", nil
	}
	return batches[n-1].id, nil
}

// Compatibility for non-interactive callers. Ambiguous restores are refused.
func cacheLatest(home string) (string, []cacheItem, error) {
	id, e := cacheChoose(home, nil)
	if e != nil {
		return "", nil, e
	}
	return cacheReadBatch(home, id)
}
func cacheUndoPreview(home string) (string, error) {
	id, items, e := cacheLatest(home)
	if e != nil {
		return "", e
	}
	return "将从唯一的非空批次还原（UTC） " + id + "\n" + cacheSummary(items) + "只还原至空缺位置。请先退出所有 Claude 和命令行会话。", nil
}
func cachePark(home string) (string, error) {
	items, e := cacheInspect(home)
	if e != nil {
		return "", e
	}
	return parkReviewed(home, items)
}
func parkReviewed(home string, items []cacheItem) (string, error) {
	return parkReviewedIfIdle(home, items, cacheClaudeIdle)
}
func parkReviewedIfIdle(home string, items []cacheItem, idle func() bool) (string, error) {
	if !idle() {
		return "", errCacheBusy
	}
	key, e := randomID()
	if e != nil || privateDir(filepath.Join(home, cacheShelf), true) != nil {
		return "", errCacheUnsafe
	}
	id := time.Now().UTC().Format(cacheTime) + "-" + key
	return cacheMoveReviewed(home, id, items, cacheCreateBatch, idle)
}
func cacheUndo(home string) (string, error) {
	id, items, e := cacheLatest(home)
	if e != nil {
		return "", e
	}
	if !cacheClaudeIdle() {
		return "", errCacheBusy
	}
	return cacheTransfer(home, id, items, true)
}
func sameCacheItems(a, b []cacheItem) bool {
	if len(a) != len(b) {
		return false
	}
	sa := slices.Clone(a)
	sb := slices.Clone(b)
	cmp := func(x, y cacheItem) int {
		if c := strings.Compare(x.label, y.label); c != 0 {
			return c
		}
		if c := strings.Compare(x.digest, y.digest); c != 0 {
			return c
		}
		switch {
		case x.size < y.size:
			return -1
		case x.size > y.size:
			return 1
		default:
			return 0
		}
	}
	slices.SortFunc(sa, cmp)
	slices.SortFunc(sb, cmp)
	return slices.Equal(sa, sb)
}

func cacheTransfer(home, id string, items []cacheItem, undo bool) (string, error) {
	return cacheTransferIfIdle(home, id, items, undo, cacheClaudeIdle)
}

func cacheTransferIfIdle(home, id string, items []cacheItem, undo bool, idle func() bool) (string, error) {
	action := cacheFillBatch
	if undo {
		action = cacheRestoreBatch
	}
	return cacheMoveReviewed(home, id, items, action, idle)
}

type cacheAction uint8

const (
	cacheCreateBatch cacheAction = iota
	cacheFillBatch               // Caller supplied a pre-existing batch. Never clean it up.
	cacheRestoreBatch
)

func cacheMoveReviewed(home, id string, items []cacheItem, action cacheAction, idle func() bool) (message string, resultErr error) {
	undo := action == cacheRestoreBatch
	if !cacheBatchPattern.MatchString(id) || len(items) == 0 || len(items) > len(cacheLabels) {
		return "", errCacheUnsafe
	}
	for _, item := range items {
		if !item.valid() {
			return "", errCacheUnsafe
		}
	}
	unlock, lockErr := cacheLock(home)
	if lockErr != nil {
		return "", lockErr
	}
	defer unlock()
	if undo {
		// Re-read and verify the confirmed batch after acquiring the lock so
		// items added or changed while waiting never result in a partial restore.
		_, current, err := cacheReadBatch(home, id)
		if err != nil {
			return "", err
		}
		if !sameCacheItems(current, items) {
			return "", errCacheChanged
		}
	} else {
		current, err := cacheInspect(home)
		if err != nil {
			return "", err
		}
		if !sameCacheItems(current, items) {
			return "", errCacheChanged
		}
	}
	// A process may have started during the lock wait or the file checks.
	// Check once before the first move, never interrupt a rollback.
	if !idle() {
		return "", errCacheBusy
	}
	if action == cacheCreateBatch {
		dir := filepath.Join(home, cacheShelf, id)
		if cacheCheckShelf(home) != nil || os.Mkdir(dir, 0700) != nil {
			return "", errCacheUnsafe
		}
		created, err := os.Lstat(dir)
		if err != nil || !created.IsDir() {
			return "", errCacheUnsafe
		}
		// A partial rollback can leave the only copy of a cache file here.
		// Remove only this operation's empty directory, before unlocking.
		defer func() {
			if resultErr == nil {
				return
			}
			if current, e := os.Lstat(dir); e == nil && current.IsDir() && os.SameFile(created, current) {
				_ = os.Remove(dir)
			}
		}()
		if platformSecureDir(dir) != nil || privateDir(dir, false) != nil {
			return "", errCacheUnsafe
		}
	}
	move := func(it cacheItem, back bool) bool {
		from, to := it.original(), filepath.Join(cacheShelf, id, it.parked())
		if back {
			from, to = to, from
		}
		if privateDir(filepath.Join(home, cacheShelf), false) != nil || privateDir(filepath.Join(home, cacheShelf, id), false) != nil {
			return false
		}
		return cacheMoveExclusive(home, from, to, it.digest) == nil
	}
	for i, it := range items {
		if !move(it, undo) {
			rolled := true
			for j := i - 1; j >= 0; j-- {
				if !move(items[j], !undo) {
					rolled = false
				}
			}
			if !rolled {
				return "", fmt.Errorf("仅部分完成，回退遇到冲突。请对照 ~/.claude 与 ~/%s/%s 手动核对，勿删除批次。", cacheShelf, id)
			}
			return "", errors.New("文件变化、被占用或无法移动。本批此前的移动均已撤回，没有覆盖文件。")
		}
	}
	if undo {
		// Best-effort removal of now-empty batch directory so historical empty
		// folders do not accumulate and slow down future restore menu scans.
		_ = os.Remove(filepath.Join(home, cacheShelf, id))
		return fmt.Sprintf("已还原 %d 项缓存，未覆盖已有文件。", len(items)), nil
	}
	return fmt.Sprintf("已暂存 %d 项缓存，可在还原菜单撤回。位置 ~/%s/%s", len(items), cacheShelf, id), nil
}
