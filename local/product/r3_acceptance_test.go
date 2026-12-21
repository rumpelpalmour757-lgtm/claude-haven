package main

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

// Use ctxHome for test homes: macOS temporary directories may start under
// the /var symlink. The real private-directory check rejects such aliases.
func r3MakeSyntheticBatches(t *testing.T, home string, count int) []string {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(home, ".claude", "cache"), 0700); err != nil {
		t.Fatal(err)
	}
	shelf := filepath.Join(home, cacheShelf)
	if err := privateDir(shelf, true); err != nil {
		t.Fatal(err)
	}
	ids := make([]string, 0, count)
	for i := 0; i < count; i++ {
		id := fmt.Sprintf("20261221-01%04d.%09d-%020x", i/60, i, i+1)
		dir := filepath.Join(shelf, id)
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
		if err := platformSecureDir(dir); err != nil {
			t.Fatal(err)
		}
		body := fmt.Sprintf(`{"synthetic_batch":%d}`, i)
		sum := sha256.Sum256([]byte(body))
		if err := os.WriteFile(filepath.Join(dir, "stats-cache.json-"+hex.EncodeToString(sum[:])), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	return ids
}

type r3FailingWriter struct{}

func (r3FailingWriter) Write([]byte) (int, error) {
	return 0, errors.New("broken terminal output")
}

// Synthetic cache tests must not depend on applications running on the test host.
func r3Idle() bool { return true }

func TestR3RecheckProcessBeforeCacheMove(t *testing.T) {
	for _, undo := range []bool{true, false} {
		t.Run(fmt.Sprintf("restore=%v", undo), func(t *testing.T) {
			home := ctxHome(t)
			id := r3MakeSyntheticBatches(t, home, 1)[0]
			_, items, err := cacheReadBatch(home, id)
			if err != nil {
				t.Fatal(err)
			}
			item := items[0]
			src := filepath.Join(home, cacheShelf, id, item.parked())
			dst := filepath.Join(home, item.original())
			if !undo {
				if err := os.Rename(src, dst); err != nil {
					t.Fatal(err)
				}
				src, dst = dst, src
			}
			// Simulate an app starting after the initial confirmation, while the
			// operation was waiting for the lock or re-reading the batch.
			_, err = cacheTransferIfIdle(home, id, items, undo, func() bool { return false })
			if !errors.Is(err, errCacheBusy) {
				t.Fatalf("busy application did not stop transfer: %v", err)
			}
			if _, err := os.Stat(src); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(dst); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("unexpected destination: %v", err)
			}
			if _, err := cacheTransferIfIdle(home, id, items, undo, r3Idle); err != nil {
				t.Fatalf("fresh attempt after app exit: %v", err)
			}
		})
	}
}

func TestR3HelperChildRestore(t *testing.T) {
	if os.Getenv("HAVEN_R3_HELPER") != "1" {
		return
	}
	home := os.Getenv("HAVEN_R3_HOME")
	id := os.Getenv("HAVEN_R3_BATCH")
	barrier := os.Getenv("HAVEN_R3_BARRIER")
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); {
		if _, err := os.Stat(barrier); err == nil {
			break
		}
		time.Sleep(2 * time.Millisecond)
	}
	_, items, err := cacheReadBatch(home, id)
	if err != nil {
		t.Logf("READ_ERR:%v", err)
		os.Exit(11)
	}
	msg, err := cacheTransferIfIdle(home, id, items, true, r3Idle)
	if err != nil {
		t.Logf("TRANSFER_ERR:%v", err)
		os.Exit(12)
	}
	t.Logf("RESTORED_OK:%s", msg)
	os.Exit(0)
}

func TestR3CacheScaleMultiProcessAndLocks(t *testing.T) {
	t.Run("scale_1_100_1000_batches", func(t *testing.T) {
		for _, n := range []int{1, 100, 1000} {
			home := ctxHome(t)
			ids := r3MakeSyntheticBatches(t, home, n)
			var m0, m1 runtime.MemStats
			runtime.GC()
			runtime.ReadMemStats(&m0)
			t0 := time.Now()
			chosen, err := cacheChooseTo(home, func(string) string { return fmt.Sprintf("%d", n) }, io.Discard)
			elapsed := time.Since(t0)
			runtime.ReadMemStats(&m1)
			if err != nil {
				t.Fatalf("batches=%d cacheChooseTo error: %v", n, err)
			}
			if chosen != ids[n-1] {
				t.Fatalf("batches=%d got %q want %q", n, chosen, ids[n-1])
			}
			t.Logf("R3_CACHE_SCALE batches=%d elapsed=%s alloc_kb=%.1f", n, elapsed, float64(m1.TotalAlloc-m0.TotalAlloc)/1024.0)
		}
	})

	t.Run("incomplete_list_output_and_cancel_keep_originals", func(t *testing.T) {
		home := ctxHome(t)
		r3MakeSyntheticBatches(t, home, 3)
		if sel, err := cacheChooseTo(home, func(string) string {
			t.Fatal("should not prompt after write failure")
			return "1"
		}, r3FailingWriter{}); sel != "" || err == nil {
			t.Fatalf("expected failure on broken output, got sel=%q err=%v", sel, err)
		}
		if sel, err := cacheChooseTo(home, func(string) string { return "" }, io.Discard); sel != "" || err != nil {
			t.Fatalf("expected clean cancel, got sel=%q err=%v", sel, err)
		}
	})

	t.Run("locked_file_rollback_conflict_and_restart", func(t *testing.T) {
		home := ctxHome(t)
		if err := os.MkdirAll(filepath.Join(home, ".claude", "cache"), 0700); err != nil {
			t.Fatal(err)
		}
		shelf := filepath.Join(home, cacheShelf)
		if err := privateDir(shelf, true); err != nil {
			t.Fatal(err)
		}
		id := "20261221-000001.000000000-aaaaaaaaaaaaaaaaaaaa"
		dir := filepath.Join(shelf, id)
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
		if err := platformSecureDir(dir); err != nil {
			t.Fatal(err)
		}
		c1, c2 := "CHANGELOG-V1", `{"stats":"V1"}`
		s1, s2 := sha256.Sum256([]byte(c1)), sha256.Sum256([]byte(c2))
		_ = os.WriteFile(filepath.Join(dir, "changelog.md-"+hex.EncodeToString(s1[:])), []byte(c1), 0600)
		_ = os.WriteFile(filepath.Join(dir, "stats-cache.json-"+hex.EncodeToString(s2[:])), []byte(c2), 0600)

		userFile := filepath.Join(home, ".claude", "stats-cache.json")
		userOriginal := `{"user_owned":true}`
		// Introduce the collision after preflight so the first move must roll back.
		conflict := func() bool {
			if err := os.WriteFile(userFile, []byte(userOriginal), 0600); err != nil {
				t.Fatal(err)
			}
			return true
		}
		items := []cacheItem{
			{label: "cache/changelog.md", digest: hex.EncodeToString(s1[:]), size: int64(len(c1))},
			{label: "stats-cache.json", digest: hex.EncodeToString(s2[:]), size: int64(len(c2))},
		}
		if _, err := cacheTransferIfIdle(home, id, items, true, conflict); err == nil || errors.Is(err, errCacheConflict) {
			t.Fatal("expected rollback error when second file conflicts with user file")
		}
		if got, _ := os.ReadFile(userFile); string(got) != userOriginal {
			t.Fatalf("USER FILE OVERWRITTEN: %q", string(got))
		}
		if _, err := os.Lstat(filepath.Join(home, ".claude", "cache", "changelog.md")); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("first moved file was not rolled back: %v", err)
		}
		_ = os.Remove(userFile)
		if runtime.GOOS == "windows" {
			f, err := os.Open(filepath.Join(dir, "stats-cache.json-"+hex.EncodeToString(s2[:])))
			if err != nil {
				t.Fatal(err)
			}
			if _, err := cacheTransferIfIdle(home, id, items, true, r3Idle); err == nil {
				_ = f.Close()
				t.Fatal("expected restore failure while source file locked on Windows")
			}
			_ = f.Close()
		}
		if _, err := cacheTransferIfIdle(home, id, items, true, r3Idle); err != nil {
			t.Fatalf("restart restore failed: %v", err)
		}
		if b, _ := os.ReadFile(userFile); string(b) != c2 {
			t.Fatalf("restored mismatch: %q", string(b))
		}
	})

	t.Run("multiprocess_two_file_batches_never_mix", func(t *testing.T) {
		home := ctxHome(t)
		if err := os.MkdirAll(filepath.Join(home, ".claude", "cache"), 0700); err != nil {
			t.Fatal(err)
		}
		shelf := filepath.Join(home, cacheShelf)
		if err := privateDir(shelf, true); err != nil {
			t.Fatal(err)
		}
		make2 := func(tag, suffix string) string {
			id := "20261221-000002.000000000-" + suffix
			dir := filepath.Join(shelf, id)
			_ = os.Mkdir(dir, 0700)
			_ = platformSecureDir(dir)
			for _, p := range [][2]string{{"changelog.md", "CL-" + tag}, {"stats-cache.json", "ST-" + tag}} {
				sum := sha256.Sum256([]byte(p[1]))
				_ = os.WriteFile(filepath.Join(dir, p[0]+"-"+hex.EncodeToString(sum[:])), []byte(p[1]), 0600)
			}
			return id
		}
		idA := make2("A", "aaaaaaaaaaaaaaaaaaaa")
		idB := make2("B", "bbbbbbbbbbbbbbbbbbbb")
		exe, err := os.Executable()
		if err != nil {
			t.Fatal(err)
		}
		barrier := filepath.Join(t.TempDir(), "go")
		var wg sync.WaitGroup
		results := make([]int, 2)
		for idx, id := range []string{idA, idB} {
			wg.Add(1)
			go func(i int, batchID string) {
				defer wg.Done()
				cmd := exec.Command(exe, "-test.run=^TestR3HelperChildRestore$")
				cmd.Env = append(os.Environ(), "HAVEN_R3_HELPER=1", "HAVEN_R3_HOME="+home, "HAVEN_R3_BATCH="+batchID, "HAVEN_R3_BARRIER="+barrier)
				err := cmd.Run()
				if err == nil {
					results[i] = 0
				} else if ee, ok := err.(*exec.ExitError); ok {
					results[i] = ee.ExitCode()
				} else {
					results[i] = -1
				}
			}(idx, id)
		}
		time.Sleep(80 * time.Millisecond)
		_ = os.WriteFile(barrier, []byte("go"), 0600)
		wg.Wait()
		wins := 0
		for _, rc := range results {
			if rc == 0 {
				wins++
			}
		}
		if wins != 1 {
			t.Fatalf("expected exactly 1 winning process, got %d (results=%v)", wins, results)
		}
		cl, _ := os.ReadFile(filepath.Join(home, ".claude", "cache", "changelog.md"))
		st, _ := os.ReadFile(filepath.Join(home, ".claude", "stats-cache.json"))
		if !(string(cl) == "CL-A" && string(st) == "ST-A") && !(string(cl) == "CL-B" && string(st) == "ST-B") {
			t.Fatalf("MIXED FILES ACROSS CONCURRENT 2-FILE BATCHES: cl=%q st=%q", string(cl), string(st))
		}
	})
}

func TestR3HelperLockHolder(t *testing.T) {
	home := os.Getenv("HAVEN_R3_LOCK_HOME")
	if home == "" {
		return
	}
	unlock, err := cacheLock(home)
	if err != nil {
		t.Fatal(err)
	}
	fmt.Println("LOCKED")
	_, _ = bufio.NewReader(os.Stdin).ReadString('\n')
	unlock()
}

func TestR3CacheLockContentionAndBatchMutation(t *testing.T) {
	t.Run("contention_and_immediate_retries_after_release", func(t *testing.T) {
		home := ctxHome(t)
		r3MakeSyntheticBatches(t, home, 1)
		exe, err := os.Executable()
		if err != nil {
			t.Fatal(err)
		}
		child := exec.Command(exe, "-test.run=^TestR3HelperLockHolder$")
		child.Env = append(os.Environ(), "HAVEN_R3_LOCK_HOME="+home)
		sin, err := child.StdinPipe()
		if err != nil {
			t.Fatal(err)
		}
		defer sin.Close()
		sout, err := child.StdoutPipe()
		if err != nil {
			t.Fatal(err)
		}
		if err = child.Start(); err != nil {
			t.Fatal(err)
		}
		line, err := bufio.NewReader(sout).ReadString('\n')
		if err != nil || strings.TrimSpace(line) != "LOCKED" {
			t.Fatalf("child failed to lock: %v %q", err, line)
		}
		released := make(chan error, 1)
		go func() {
			time.Sleep(250 * time.Millisecond)
			_ = sin.Close()
			released <- child.Wait()
		}()
		if unlock, e := cacheLock(home); e == nil {
			unlock()
		} else if errors.Is(e, errCacheBusy) {
			t.Fatalf("lock contention misreported Claude/Node busy: %v", e)
		}
		if err = <-released; err != nil {
			t.Fatal(err)
		}
		for i := 1; i <= 3; i++ {
			unlock, err := cacheLock(home)
			if err != nil {
				t.Fatalf("retry %d after release failed: %v", i, err)
			}
			unlock()
		}
	})

	t.Run("batch_changed_during_lock_wait_refuses_intact", func(t *testing.T) {
		home := ctxHome(t)
		batch := r3MakeSyntheticBatches(t, home, 1)[0]
		unlock, err := cacheLock(home)
		if err != nil {
			t.Fatal(err)
		}
		_, items, err := cacheReadBatch(home, batch)
		if err != nil {
			unlock()
			t.Fatal(err)
		}
		ch := make(chan error, 1)
		go func() {
			_, e := cacheTransfer(home, batch, items, true)
			ch <- e
		}()
		select {
		case e := <-ch:
			unlock()
			if e == nil {
				t.Fatal("restored while lock was held")
			}
			return
		case <-time.After(120 * time.Millisecond):
		}
		extraBody := []byte("second synthetic item")
		second := filepath.Join(home, cacheShelf, batch, fmt.Sprintf("changelog.md-%x", sha256.Sum256(extraBody)))
		if err := os.WriteFile(second, extraBody, 0600); err != nil {
			unlock()
			t.Fatal(err)
		}
		unlock()
		if err := <-ch; !errors.Is(err, errCacheChanged) {
			t.Fatalf("expected errCacheChanged when batch mutated while waiting, got %v", err)
		}
		if _, err := os.Stat(filepath.Join(home, ".claude", "stats-cache.json")); !os.IsNotExist(err) {
			t.Fatalf("partial restore occurred after batch changed: %v", err)
		}
		if _, err := os.Stat(second); err != nil {
			t.Fatalf("second parked item missing: %v", err)
		}
	})
}

func TestR3BackupRestoreProtectsOriginals(t *testing.T) {
	home := ctxHome(t)
	claudeDir := filepath.Join(home, ".claude")
	if err := os.MkdirAll(claudeDir, 0700); err != nil {
		t.Fatal(err)
	}
	origCfg := filepath.Join(claudeDir, "CLAUDE.md")
	origBody := `{"synthetic":"v1-original-must-not-change"}`
	if err := os.WriteFile(origCfg, []byte(origBody), 0600); err != nil {
		t.Fatal(err)
	}
	pw := []byte("SyntheticPassphrase-2026!")
	file, err := vaultSave(home, pw)
	if err != nil {
		t.Fatalf("vaultSave failed: %v", err)
	}
	if err := vaultVerify(home, file, pw); err != nil {
		t.Fatalf("vaultVerify failed: %v", err)
	}
	if err := vaultVerify(home, file, []byte("WrongPassphrase-2026!")); err == nil {
		t.Fatal("vaultVerify accepted wrong passphrase")
	}
	// Modify original after backup -> restore must write to a fresh folder and NEVER overwrite original!
	updatedBody := `{"synthetic":"v2-current-user-edit"}`
	if err := os.WriteFile(origCfg, []byte(updatedBody), 0600); err != nil {
		t.Fatal(err)
	}
	restoredDir, err := vaultRestore(home, file, pw)
	if err != nil {
		t.Fatalf("vaultRestore failed: %v", err)
	}
	if got, _ := os.ReadFile(origCfg); string(got) != updatedBody {
		t.Fatalf("vaultRestore overwrote live original file: %q", string(got))
	}
	if got, _ := os.ReadFile(filepath.Join(restoredDir, "CLAUDE.md")); string(got) != origBody {
		t.Fatalf("restored snapshot mismatch: %q", string(got))
	}
	// Corrupt archive -> verify & restore must fail cleanly.
	archivePath := filepath.Join(home, backupFolder, file)
	raw, _ := os.ReadFile(archivePath)
	raw[len(raw)-1] ^= 0xff
	_ = os.WriteFile(archivePath, raw, 0600)
	if err := vaultVerify(home, file, pw); err == nil {
		t.Fatal("vaultVerify accepted corrupted archive")
	}
	if _, err := vaultRestore(home, file, pw); err == nil {
		t.Fatal("vaultRestore accepted corrupted archive")
	}
}

func TestR3AccountDirSwitchAndChineseErrorRedaction(t *testing.T) {
	// 1. Account & directory switch blocks exporting old report and leaks no personal path.
	homeA := `C:\Users\合成用户A`
	homeB := `C:\Users\合成用户B`
	cur := session{home: homeA, id: "S-1-5-21-1001", standard: true}
	var out bytes.Buffer
	now := time.Date(2026, 12, 21, 18, 0, 0, 0, time.UTC)
	exported := 0
	app := newUIApp(strings.NewReader("9\n6\n1\n0\n"), &out, uiHooks{
		goos:   "windows",
		width:  func() int { return 80 },
		now:    func() time.Time { return now },
		getenv: func(string) string { return "" },
		account: func() (string, string, bool, error) {
			return cur.home, cur.id, cur.standard, nil
		},
		roleOf:       func(session) roleStatus { return roleWork },
		validateSess: func(session) error { return nil },
		currentNetwork: func() observedNetwork {
			return observedNetwork{local: HealthResult{Local: "ok", Share: "ok"}, interfaces: [32]byte{1}}
		},
		manualLive: func(q *inspection, _ askUser) {
			q.live = HealthResult{Share: "LIVE_SAMPLE_A"}
			q.liveAt = now
			// Switch account & home directory before menu 6!
			cur = session{home: homeB, id: "S-1-5-21-1002", standard: true}
		},
		exportReport: func(inspection, string, verdict, time.Time, func(string)) error {
			exported++
			return nil
		},
	})
	app.run()
	if exported != 0 {
		t.Fatalf("old report exported after account/dir switch: %d", exported)
	}
	if strings.Contains(out.String(), "合成用户A") || strings.Contains(out.String(), "合成用户B") {
		t.Fatalf("personal path leaked during account switch: %q", out.String())
	}

	// 2. Chinese error redaction across path variants, UNC, file:// URI, macOS case-variant, tokens, and caller-omitted home!
	cases := []struct {
		name      string
		raw       string
		secrets   []string
		forbidden []string
	}{
		{
			name:      "unc_and_extended_unc",
			raw:       `网络路径错误：\\WORKSTATION\Users\测试用户Alice\doc.txt 及 \\?\UNC\WORKSTATION\C$\Users\测试用户Alice\a`,
			secrets:   []string{`C:\Users\测试用户Alice`},
			forbidden: []string{`测试用户Alice`, `WORKSTATION`},
		},
		{
			name:      "percent_encoded_file_uri",
			raw:       `打开 file:///Users/%E6%B5%8B%E8%AF%95%E7%94%A8%E6%88%B7Alice/.claude 失败`,
			secrets:   []string{`/Users/测试用户Alice`},
			forbidden: []string{`%E6%B5%8B%E8%AF%95`, `Alice`},
		},
		{
			name:      "macos_case_variant_path",
			raw:       `读取失败：/users/测试用户alice/HavenWork/report.html 权限不足`,
			secrets:   []string{`/Users/测试用户Alice`},
			forbidden: []string{`测试用户alice`, `/users/`},
		},
		{
			name:      "fake_api_bearer_and_json_tokens",
			raw:       `鉴权失败：sk-ant-api03-FakeSyntheticToken1234567890 与 Bearer eyJhbGciOiJIUzI1NiJ9.FakePayload123.FakeSig456，{"token": "FakeQuotedJsonSecret98765"}`,
			secrets:   []string{`C:\Users\测试用户Alice`},
			forbidden: []string{`FakeSyntheticToken`, `FakePayload123`, `FakeQuotedJsonSecret98765`},
		},
		{
			name:      "os_path_error_without_explicit_home_secret",
			raw:       `open C:\Users\隐秘用户Bob\HavenBackups\snap.enc: Access is denied.`,
			secrets:   nil, // simulates desk.go display("", err) or fallback path errors
			forbidden: []string{`隐秘用户Bob`},
		},
		{
			name:      "unc_and_extended_unc_with_spaces_in_user_and_folder",
			raw:       `读取失败：\\host\Users\DemoAccount Family\样例草稿簿，以及 \\?\UNC\TEST-HOST\C$\Users\First Family\private folder\report.txt，操作取消`,
			secrets:   []string{`C:\Users\First Family`},
			forbidden: []string{`DemoAccount`, `Family`, `样例草稿簿`, `private folder`, `report.txt`},
		},
		{
			name:      "chinese_quoted_secrets_after_colon_and_equals",
			raw:       `错误：token：“demo_value_for_test” 与 password=“demo_value_two”，操作取消`,
			secrets:   nil,
			forbidden: []string{`demo_value_for_test`, `demo_value_two`},
		},
		{
			name:      "windows_path_with_chinese_parentheses_folder",
			raw:       `无法打开 C:\Users\DemoAccount\项目（初稿）\样例草稿簿，操作取消`,
			secrets:   nil,
			forbidden: []string{`DemoAccount`, `初稿`, `样例草稿簿`},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := uiSanitizeError(errors.New(tc.raw), tc.secrets...)
			for _, bad := range tc.forbidden {
				if strings.Contains(strings.ToLower(got), strings.ToLower(bad)) {
					t.Errorf("LEAKED %q in sanitized output: %q", bad, got)
				}
			}
		})
	}
}
