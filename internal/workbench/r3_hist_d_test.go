//go:build linux

package workbench

// Independent R3 checks (group D) of historical review items: 0.2.5 audit
// issues 1, 2, 6, 7, 8 and low-risk L5, L6, L7, L11, and the 92f9589 review
// item M5 (the parts that run off Windows). Test branch only; no product code
// is changed. Each test asserts the behaviour the review asked for, so a
// failing test means the item still reproduces. Every account and file lives
// in t.TempDir(); HOME and XDG_CONFIG_HOME point into a temp dir. All names,
// passwords and hosts are fictitious.

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/Lee-xeo/Claude-Cage/internal/diagnostics"
	"github.com/Lee-xeo/Claude-Cage/internal/durable"
	"github.com/google/uuid"
	"golang.org/x/sys/unix"
)

const (
	r3hdPassword  = "r3-hist-d-password-甲"
	r3hdPassword2 = "r3-hist-d-password-乙"
)

// r3hdIsolateHome points the OS user config dir (trusted-local) into a temp
// dir and returns the trusted devices directory the product will use.
func r3hdIsolateHome(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(root, "config-home"))
	t.Setenv("HOME", filepath.Join(root, "home"))
	devices, err := trustedDevicesDir()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(devices, root) {
		t.Fatal("trusted devices dir escaped the test profile")
	}
	return devices
}

// r3hdPasswordAccount creates a persisted, unlocked v2 password account.
func r3hdPasswordAccount(t *testing.T) (*localAccount, string) {
	t.Helper()
	a, err := loadLocalAccount(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	recovery, err := a.createAccount("虚构测试账户丁", r3hdPassword, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(a.lock)
	return a, recovery
}

func r3hdKey(a *localAccount) []byte {
	a.mu.Lock()
	defer a.mu.Unlock()
	return bytes.Clone(a.key)
}

func r3hdRecord(a *localAccount) accountRecord {
	a.mu.Lock()
	defer a.mu.Unlock()
	return *a.record
}

func r3hdReadRecord(t *testing.T, path string) accountRecord {
	t.Helper()
	var rec accountRecord
	b, err := os.ReadFile(path)
	if err != nil || json.Unmarshal(b, &rec) != nil {
		t.Fatalf("account record unreadable: %v", err)
	}
	return rec
}

// r3hdDesktopRequest is a request from the local desktop window: session
// cookie plus the launcher-only trusted view proof.
func r3hdDesktopRequest(s *Server, method, path, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, s.origin+path, strings.NewReader(body))
	r.Header.Set("Origin", s.origin)
	r.Header.Set("Content-Type", "application/json")
	r.AddCookie(&http.Cookie{Name: s.cookieName(), Value: s.currentSession()})
	r.AddCookie(&http.Cookie{Name: s.cookieName() + "-desktop", Value: trustedViewProof(s.token)})
	w := httptest.NewRecorder()
	s.handler().ServeHTTP(w, r)
	return w
}

func r3hdStaleCookieStatus(s *Server, session string) int {
	r := httptest.NewRequest("GET", s.origin+"/api/settings", nil)
	r.AddCookie(&http.Cookie{Name: s.cookieName(), Value: session})
	w := httptest.NewRecorder()
	s.handler().ServeHTTP(w, r)
	return w.Code
}

// r3hdBlockingStop starts a stop job that fails once released, so a logout
// joins a stop that is still running and later fails (0.2.5 issue 1).
func r3hdBlockingStop(t *testing.T, s *Server) (release func()) {
	t.Helper()
	started, gate := make(chan struct{}), make(chan struct{})
	s.launch(httptest.NewRecorder(), "stop", func() error {
		close(started)
		<-gate
		return errors.New("synthetic stop failure (r3-hist-d)")
	})
	awaitJobSignal(t, started)
	var once sync.Once
	release = func() { once.Do(func() { close(gate) }) }
	t.Cleanup(func() { release(); awaitJobIdle(t, &s.jobs) })
	return release
}

// ---------------------------------------------------------------------------
// 0.2.5 issue 1: logout must seal the account at once, before (and whatever
// the outcome of) stopping the VM, including revoking Remember me.

func TestR3HistD_P1_LogoutSealsAccountBeforeAFailingStop(t *testing.T) {
	devices := r3hdIsolateHome(t)
	s := testServer(t)
	a, _ := r3hdPasswordAccount(t)
	s.account = a
	if err := a.trustedLogin("enable", r3hdPassword, devices); err != nil {
		t.Fatal(err)
	}
	rec := r3hdRecord(a)
	if rec.TrustedUnlock == nil {
		t.Fatal("remember me was not enabled")
	}
	grant := filepath.Join(devices, rec.TrustedUnlock.ID+".json")
	if _, err := os.Stat(grant); err != nil {
		t.Fatal("trusted grant file missing before logout", err)
	}
	release := r3hdBlockingStop(t, s)
	oldSession := s.currentSession()
	epoch, _ := a.access()

	w := request(s, "POST", "/api/account/logout", s.origin, "{}", true)
	if w.Code != http.StatusOK {
		t.Fatalf("logout status %d: %s", w.Code, strings.TrimSpace(w.Body.String()))
	}
	// The stop is still running here: the reply came back first.
	if !s.jobs.snapshot().Running {
		t.Fatal("harness: stop job is not running at logout reply")
	}
	if s.account.view().Unlocked {
		t.Error("account still unlocked while the stop is running")
	}
	if epoch.Err() == nil {
		t.Error("access epoch not cancelled by logout")
	}
	if r3hdRecord(a).TrustedUnlock != nil {
		t.Error("remember-me grant kept in memory after logout")
	}
	if _, err := os.Stat(grant); !os.IsNotExist(err) {
		t.Errorf("remember-me secret file still present after logout: %v", err)
	}
	if code := r3hdStaleCookieStatus(s, oldSession); code != http.StatusUnauthorized {
		t.Errorf("old session cookie after logout: %d, want 401", code)
	}
	if got := request(s, "GET", "/api/settings", "", "", true); got.Code != http.StatusLocked {
		t.Errorf("current cookie after logout: %d, want 423", got.Code)
	}
	persisted := r3hdReadRecord(t, a.path)
	if !persisted.RequireAuthentication || persisted.TrustedUnlock != nil || len(persisted.Devices) != 0 {
		t.Errorf("persisted record after logout: require_auth=%t trusted_unlock=%t devices=%d",
			persisted.RequireAuthentication, persisted.TrustedUnlock != nil, len(persisted.Devices))
	}

	// The stop then fails. Nothing may unlock again.
	release()
	job := awaitJobIdle(t, &s.jobs)
	t.Logf("stop job after release: error=%q", job.Error)
	if job.Error == "" {
		t.Error("failed stop is not reported in the job state")
	}
	if s.account.view().Unlocked {
		t.Error("account unlocked again after the stop failed")
	}
	if err := a.trustedLogin("resume", "", devices); err == nil {
		t.Error("remember me still opens the account after logout")
	}
}

// Storage awaiting recovery: the audit's third point. Logout must still lock.
func TestR3HistD_P1_LogoutLocksWhileStorageAwaitsRecovery(t *testing.T) {
	devices := r3hdIsolateHome(t)
	s := testServer(t)
	a, _ := r3hdPasswordAccount(t)
	s.account = a
	if err := a.trustedLogin("enable", r3hdPassword, devices); err != nil {
		t.Fatal(err)
	}
	grant := filepath.Join(devices, r3hdRecord(a).TrustedUnlock.ID+".json")
	s.mu.Lock()
	s.storageRecoveryError = "synthetic storage recovery (r3-hist-d)"
	s.mu.Unlock()
	w := request(s, "POST", "/api/account/logout", s.origin, "{}", true)
	t.Logf("logout with storage recovery: %d %s", w.Code, strings.TrimSpace(w.Body.String()))
	if w.Code != http.StatusOK {
		t.Errorf("logout refused while storage awaits recovery: %d", w.Code)
	}
	var job Job
	_ = json.Unmarshal(w.Body.Bytes(), &job)
	if job.Error == "" {
		t.Error("reply does not tell the UI that the environment was not stopped")
	}
	if s.account.view().Unlocked {
		t.Error("account unlocked after logout during storage recovery")
	}
	if _, err := os.Stat(grant); !os.IsNotExist(err) {
		t.Error("remember-me secret file kept after logout during storage recovery")
	}
}

// ---------------------------------------------------------------------------
// 0.2.5 issue 2 (Linux part): the Remember me secret must not sit in the
// user config dir in a form that, together with account.json, unwraps the
// root key offline. The macOS keychain part needs a real Mac.

func TestR3HistD_P2_RememberMeSecretIsNotUsablePlaintextOnLinux(t *testing.T) {
	devices := r3hdIsolateHome(t)
	a, _ := r3hdPasswordAccount(t)
	original := r3hdKey(a)
	defer clear(original)
	if err := a.trustedLogin("enable", r3hdPassword, devices); err != nil {
		t.Fatal(err)
	}
	// Offline attacker: only the two files, no password, no Cage process.
	rec := r3hdReadRecord(t, a.path)
	if rec.TrustedUnlock == nil {
		t.Fatal("remember me not persisted")
	}
	entries, err := os.ReadDir(devices)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("trusted-local entries: %d", len(entries))
	for _, entry := range entries {
		data, err := os.ReadFile(filepath.Join(devices, entry.Name()))
		if err != nil {
			t.Fatal(err)
		}
		var secret string
		if json.Unmarshal(data, &secret) != nil {
			t.Logf("%s: not a plain JSON string (%d bytes)", entry.Name(), len(data))
			continue
		}
		raw, err := hex.DecodeString(secret)
		if err != nil {
			continue
		}
		aead, err := deviceAEAD(raw)
		if err != nil {
			continue
		}
		key, err := aead.Open(nil, rec.TrustedUnlock.Nonce, rec.TrustedUnlock.SealedKey, rec.wrapDomain("trusted:"+rec.TrustedUnlock.ID))
		if err == nil && bytes.Equal(key, original) {
			t.Errorf("%s holds the Remember me secret as plaintext hex: with account.json it unwraps the workspace root key offline (GOOS=linux)", entry.Name())
		}
		clear(key)
	}
	// Remember me itself must keep working.
	a.lock()
	if err := a.trustedLogin("resume", "", devices); err != nil || !bytes.Equal(r3hdKey(a), original) {
		t.Errorf("remember-me resume failed: %v", err)
	}
}

// ---------------------------------------------------------------------------
// 0.2.5 issue 6: setting a password on a passwordless local workspace must
// issue a recovery key that works, and rotate the access epoch.

func TestR3HistD_P6_ProtectingPasswordlessWorkspaceIssuesWorkingRecoveryKey(t *testing.T) {
	devices := r3hdIsolateHome(t)
	s := testServer(t)
	a, err := loadLocalAccount(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(a.lock)
	if err = a.trustedLogin("create", "", devices); err != nil {
		t.Fatal(err)
	}
	s.account = a
	original := r3hdKey(a)
	defer clear(original)
	epoch, _ := a.access()
	session := s.currentSession()

	body := fmt.Sprintf(`{"protect_local":true,"password":%q,"confirm_password":%q}`, r3hdPassword, r3hdPassword)
	w := r3hdDesktopRequest(s, "POST", "/api/account/password", body)
	if w.Code != http.StatusOK {
		t.Fatalf("protect status %d: %s", w.Code, strings.TrimSpace(w.Body.String()))
	}
	var reply struct {
		RecoveryKey   string `json:"recovery_key"`
		RecoveryReady bool   `json:"recovery_ready"`
		TrustedLocal  bool   `json:"trusted_local"`
	}
	if err = json.Unmarshal(w.Body.Bytes(), &reply); err != nil {
		t.Fatal(err)
	}
	t.Logf("protect reply: recovery_key_len=%d recovery_ready=%t trusted_local=%t", len(reply.RecoveryKey), reply.RecoveryReady, reply.TrustedLocal)
	if reply.RecoveryKey == "" || !reply.RecoveryReady {
		t.Fatal("setting a password did not return a recovery key")
	}
	if reply.TrustedLocal {
		t.Error("workspace still passwordless after protect")
	}
	if epoch.Err() == nil {
		t.Error("access epoch not rotated by protect")
	}
	if session == s.currentSession() {
		t.Error("session cookie not rotated by protect")
	}
	if data, _ := os.ReadFile(a.path); bytes.Contains(data, []byte(reply.RecoveryKey)) {
		t.Error("recovery key stored in account.json")
	}

	// The password is "forgotten": the returned key must reset it.
	a.lock()
	resetBody := fmt.Sprintf(`{"recovery_key":%q,"password":%q,"confirm_password":%q}`, reply.RecoveryKey, r3hdPassword2, r3hdPassword2)
	w = request(s, "POST", "/api/account/recovery-reset", s.origin, resetBody, true)
	if w.Code != http.StatusOK {
		t.Fatalf("recovery-reset with the issued key: %d %s", w.Code, strings.TrimSpace(w.Body.String()))
	}
	// A reset leaves the account locked (require_authentication); the new
	// password must then open the original data.
	a.lock()
	a.nextAttempt = time.Time{}
	if err = a.unlock(r3hdPassword2); err != nil || !bytes.Equal(r3hdKey(a), original) {
		t.Errorf("new password after recovery does not open the original data: %v", err)
	}
}

// ---------------------------------------------------------------------------
// 0.2.5 issue 7: a V1 workspace must be warned about before unlock and be
// migrated: v2 record, desktop keyrings usable again, a root key different
// from the one V1 already handed to the guest, vault entries intact.

func TestR3HistD_P7_LegacyV1WorkspaceMigratesAndRotatesExposedRootKey(t *testing.T) {
	profile := t.TempDir()
	exposed := bytes.Repeat([]byte{0x5a}, 32) // what a V1 build gave the guest keyring
	defer clear(exposed)
	record := accountRecord{Version: 1, Username: "r3-legacy-v1"}
	if err := sealAccountKey(&record, r3hdPassword, exposed); err != nil {
		t.Fatal(err)
	}
	if err := writePrivate(filepath.Join(profile, "account.json"), &record); err != nil {
		t.Fatal(err)
	}
	entry := vaultEntry{ID: "r3hd-entry", Origin: "https://login.example.invalid", Username: "r3-user@example.invalid", Password: "r3-fake-vault-password", Updated: "2026-12-16T00:00:00Z"}
	sealed, err := sealVaultBytes(exposed, nil, 1, vaultData{Entries: []vaultEntry{entry}, Blocked: []string{}})
	if err != nil {
		t.Fatal(err)
	}
	vaultPath := filepath.Join(profile, "password-vault.json")
	if err = writePrivate(vaultPath, json.RawMessage(sealed)); err != nil {
		t.Fatal(err)
	}

	a, err := loadLocalAccount(profile)
	if err != nil {
		t.Fatal(err)
	}
	defer a.lock()
	locked := a.view()
	t.Logf("locked view: exists=%t legacy_required=%t warning=%q", locked.Exists, locked.LegacyKeyMigrationRequired, locked.LegacyKeyWarning)
	if !locked.LegacyKeyMigrationRequired {
		t.Error("no legacy-migration notice before unlock (audit asks for one on the unlock page)")
	}
	if err = a.unlock(r3hdPassword); err != nil {
		t.Fatal(err)
	}
	unlocked := a.view()
	t.Logf("unlocked view: legacy_required=%t", unlocked.LegacyKeyMigrationRequired)

	after := r3hdReadRecord(t, a.path)
	t.Logf("record after unlock: version=%d key_salt=%d", after.Version, len(after.KeySalt))
	if after.Version != scopedAccountVersion || len(after.KeySalt) != 32 {
		t.Errorf("V1 record not migrated: version=%d key_salt_len=%d", after.Version, len(after.KeySalt))
	}
	if k, kerr := a.keyringKey("default"); kerr != nil || len(k) == 0 {
		t.Errorf("desktop keyring still unavailable for the V1 workspace: %v", kerr)
	}
	if bytes.Equal(r3hdKey(a), exposed) {
		t.Error("root key exposed to the guest by V1 is still the workspace key (not rotated)")
	}
	raw, err := os.ReadFile(vaultPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, oerr := openVaultBytes(exposed, nil, 1, raw); oerr == nil {
		t.Error("vault still opens with the exposed V1 root key")
	}
	var got []vaultEntry
	verr := a.withVault(context.Background(), false, func(db *vaultData) error { got = db.Entries; return nil })
	if verr != nil || len(got) != 1 || got[0].Password != entry.Password {
		t.Errorf("vault entries after unlock/migration: err=%v entries=%d", verr, len(got))
	}
}

// ---------------------------------------------------------------------------
// 0.2.5 issue 8: desktop image paste and phone image upload must send a file
// name that the real guest broker (desktop-files.py) accepts.

func r3hdPNG(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 3, 2))
	img.Set(1, 1, color.RGBA{R: 200, A: 255})
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

const r3hdGuestUploadCheck = `import importlib.util, json, sys, tempfile
from urllib.parse import urlsplit, parse_qs
spec = importlib.util.spec_from_file_location('r3hd_desktop_files', sys.argv[1])
module = importlib.util.module_from_spec(spec)
spec.loader.exec_module(module)
query = parse_qs(urlsplit(sys.argv[2]).query)
with tempfile.TemporaryDirectory() as directory:
    broker = module.Broker(directory)
    key = broker.start('paste', multiple=False)['id']
    try:
        result = broker.receive(key, query.get('name', [''])[0], [b'r3-hist-d-png'])
        print(json.dumps({'ok': True, 'name': result['name']}))
    except ValueError as error:
        print(json.dumps({'ok': False, 'error': str(error)}, ensure_ascii=False))
`

// r3hdGuestAccepts feeds an upload path, exactly as route() parses it, to the
// real Broker.receive of internal/cage/desktop-files.py.
func r3hdGuestAccepts(t *testing.T, uploadPath string) (bool, string) {
	t.Helper()
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 is unavailable")
	}
	broker, err := filepath.Abs(filepath.Join("..", "cage", "desktop-files.py"))
	if err != nil {
		t.Fatal(err)
	}
	script := filepath.Join(t.TempDir(), "r3hd_upload_check.py")
	if err = os.WriteFile(script, []byte(r3hdGuestUploadCheck), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(python, "-I", script, broker, uploadPath).CombinedOutput()
	if err != nil {
		t.Fatalf("guest broker check failed: %v %s", err, out)
	}
	var result struct {
		OK    bool   `json:"ok"`
		Name  string `json:"name"`
		Error string `json:"error"`
	}
	if err = json.Unmarshal(bytes.TrimSpace(out), &result); err != nil {
		t.Fatalf("guest broker output: %q", out)
	}
	return result.OK, result.Error
}

func TestR3HistD_P8_ImageUploadsCarryANameTheGuestAccepts(t *testing.T) {
	// Harness control: the old request form must be refused by the guest.
	if ok, msg := r3hdGuestAccepts(t, "/upload?id="+uuid.NewString()); ok {
		t.Fatal("harness: guest broker accepted an upload without a name")
	} else {
		t.Logf("control (no name): guest says %q", msg)
	}

	s := testServer(t)
	s.mu.Lock()
	s.ready = true
	s.mu.Unlock()
	transfer := uuid.NewString()
	var mu sync.Mutex
	var uploads []string
	var ops []string
	s.mobileDesktopGuestFiles = func(_ context.Context, method, path string, body io.Reader, name string) (map[string]any, error) {
		mu.Lock()
		defer mu.Unlock()
		ops = append(ops, method+" "+strings.SplitN(path, "?", 2)[0])
		if strings.HasPrefix(path, "/upload") {
			if _, err := io.ReadAll(body); err != nil {
				return nil, err
			}
			uploads = append(uploads, path)
		}
		return map[string]any{"ok": true}, nil
	}

	t.Run("desktop-paste-http", func(t *testing.T) {
		mu.Lock()
		uploads, ops = nil, nil
		mu.Unlock()
		body := fmt.Sprintf(`{"target":"desktop","transfer":%q,"png":%q}`, transfer, base64.StdEncoding.EncodeToString(r3hdPNG(t)))
		w := request(s, "POST", "/api/input/image", s.origin, body, true)
		t.Logf("POST /api/input/image -> %d; guest ops %v", w.Code, ops)
		if w.Code != http.StatusOK {
			t.Fatalf("image paste failed: %d %s", w.Code, strings.TrimSpace(w.Body.String()))
		}
		if len(uploads) != 1 {
			t.Fatalf("uploads sent: %d", len(uploads))
		}
		u, _ := url.Parse(uploads[0])
		t.Logf("upload query: id_matches=%t name=%q", u.Query().Get("id") == transfer, u.Query().Get("name"))
		if ok, msg := r3hdGuestAccepts(t, uploads[0]); !ok {
			t.Errorf("guest broker refuses the desktop paste upload: %s", msg)
		}
	})
	// mobile_desktop_upload.go delivers through the same uploadDesktopPNG.
	t.Run("phone-upload-delivery", func(t *testing.T) {
		mu.Lock()
		uploads = nil
		mu.Unlock()
		if err := s.uploadDesktopPNG(context.Background(), transfer, r3hdPNG(t)); err != nil {
			t.Fatal(err)
		}
		if len(uploads) != 1 {
			t.Fatalf("uploads sent: %d", len(uploads))
		}
		if ok, msg := r3hdGuestAccepts(t, uploads[0]); !ok {
			t.Errorf("guest broker refuses the phone upload delivery: %s", msg)
		}
	})
}

// ---------------------------------------------------------------------------
// L5: a rename is durable only after its directory is flushed. writePrivate
// must flush the directory after renaming, and protect must not delete the
// only passwordless secret before the password record is durable.

func r3hdHookSyncDir(t *testing.T, hook func(dir string) error) {
	t.Helper()
	previous := durable.SyncDir
	durable.SyncDir = hook
	t.Cleanup(func() { durable.SyncDir = previous })
}

func TestR3HistD_L5_WritePrivateFlushesDirectoryAfterRename(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "account.json")
	flushedAfterRename := false
	var calls []string
	r3hdHookSyncDir(t, func(d string) error {
		data, err := os.ReadFile(path)
		published := err == nil && bytes.Contains(data, []byte("r3-hist-d-l5"))
		calls = append(calls, fmt.Sprintf("%s published=%t", filepath.Base(d), published))
		if filepath.Clean(d) == filepath.Clean(dir) && published {
			flushedAfterRename = true
		}
		return nil
	})
	if err := writePrivate(path, map[string]string{"marker": "r3-hist-d-l5"}); err != nil {
		t.Fatal(err)
	}
	t.Logf("SyncDir calls during writePrivate: %v", calls)
	if !flushedAfterRename {
		t.Error("writePrivate renamed the file without flushing its directory afterwards")
	}
}

func TestR3HistD_L5_ProtectKeepsLocalSecretUntilPasswordRecordIsDurable(t *testing.T) {
	t.Run("flush-fails", func(t *testing.T) {
		profile, devices := t.TempDir(), t.TempDir()
		a, err := loadLocalAccount(profile)
		if err != nil {
			t.Fatal(err)
		}
		defer a.lock()
		if err = a.trustedLogin("create", "", devices); err != nil {
			t.Fatal(err)
		}
		grant := filepath.Join(devices, r3hdRecord(a).TrustedDevice+".json")
		r3hdHookSyncDir(t, func(d string) error {
			if filepath.Clean(d) == filepath.Clean(profile) {
				return syscall.EIO
			}
			return nil
		})
		key, err := a.protectTrustedLocal(r3hdPassword, devices)
		if err != nil || key == "" {
			t.Fatalf("protect: %v", err)
		}
		if _, err := os.Stat(grant); err != nil {
			t.Errorf("passwordless secret deleted although the password record was not flushed: %v", err)
		}
	})
	t.Run("order", func(t *testing.T) {
		profile, devices := t.TempDir(), t.TempDir()
		a, err := loadLocalAccount(profile)
		if err != nil {
			t.Fatal(err)
		}
		defer a.lock()
		if err = a.trustedLogin("create", "", devices); err != nil {
			t.Fatal(err)
		}
		grant := filepath.Join(devices, r3hdRecord(a).TrustedDevice+".json")
		accountPath := a.path
		var sawFlush, grantPresentAtFlush, passwordRecordAtFlush bool
		r3hdHookSyncDir(t, func(d string) error {
			if filepath.Clean(d) == filepath.Clean(profile) && !sawFlush {
				sawFlush = true
				_, err := os.Stat(grant)
				grantPresentAtFlush = err == nil
				var rec accountRecord
				data, _ := os.ReadFile(accountPath)
				passwordRecordAtFlush = json.Unmarshal(data, &rec) == nil && rec.TrustedDevice == "" && rec.Recovery != nil
			}
			return nil
		})
		if _, err = a.protectTrustedLocal(r3hdPassword, devices); err != nil {
			t.Fatal(err)
		}
		t.Logf("flush seen=%t grant_present_at_flush=%t password_record_at_flush=%t", sawFlush, grantPresentAtFlush, passwordRecordAtFlush)
		if !sawFlush || !grantPresentAtFlush || !passwordRecordAtFlush {
			t.Error("protect did not flush the new password record before removing the local secret")
		}
		if _, err := os.Stat(grant); !os.IsNotExist(err) {
			t.Error("retired local secret not removed after a successful flush")
		}
	})
}

// ---------------------------------------------------------------------------
// L6: saving a download must never copy a host file reached through a
// symlink the guest planted, including during a swap race. The audit asked
// for openat/OpenRoot; 92f9589 called the same-file check a mitigation.

const r3hdHostSecret = "R3-HIST-D-FICTITIOUS-HOST-SECRET"

type r3hdDownloadFixture struct {
	env, downloads, path, secretDir string
}

func r3hdNewDownloadFixture(t *testing.T) r3hdDownloadFixture {
	t.Helper()
	root := t.TempDir()
	f := r3hdDownloadFixture{env: filepath.Join(root, "environment"), secretDir: filepath.Join(root, "host-private")}
	f.downloads = filepath.Join(f.env, "Downloads")
	f.path = filepath.Join(f.downloads, "report.txt")
	for _, dir := range []string{f.downloads, f.secretDir} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(f.path, []byte("legit guest download"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(f.secretDir, "report.txt"), []byte(r3hdHostSecret), 0o600); err != nil {
		t.Fatal(err)
	}
	return f
}

func r3hdTryOpen(path string) (opened, leaked bool) {
	file, err := openDownloadedFile(path)
	if err != nil {
		return false, false
	}
	defer file.Close()
	data, _ := io.ReadAll(io.LimitReader(file, 1<<10))
	return true, bytes.Contains(data, []byte(r3hdHostSecret))
}

// r3hdSwapRace exchanges a and b atomically and repeatedly while the save
// path is opened; it reports attempts, successful opens and leaks.
func r3hdSwapRace(t *testing.T, a, b, path string, budget time.Duration) (attempts, opens, leaks int) {
	t.Helper()
	if err := unix.Renameat2(unix.AT_FDCWD, a, unix.AT_FDCWD, b, unix.RENAME_EXCHANGE); err != nil {
		t.Skipf("RENAME_EXCHANGE unavailable here: %v", err)
	}
	_ = unix.Renameat2(unix.AT_FDCWD, a, unix.AT_FDCWD, b, unix.RENAME_EXCHANGE)
	var stop atomic.Bool
	done := make(chan struct{})
	go func() {
		defer close(done)
		for !stop.Load() {
			_ = unix.Renameat2(unix.AT_FDCWD, a, unix.AT_FDCWD, b, unix.RENAME_EXCHANGE)
		}
	}()
	deadline := time.Now().Add(budget)
	for time.Now().Before(deadline) {
		attempts++
		opened, leaked := r3hdTryOpen(path)
		if opened {
			opens++
		}
		if leaked {
			leaks++
		}
	}
	stop.Store(true)
	<-done
	return attempts, opens, leaks
}

func TestR3HistD_L6_SavedDownloadNeverReadsHostFileThroughSymlinks(t *testing.T) {
	t.Run("static-file-symlink", func(t *testing.T) {
		f := r3hdNewDownloadFixture(t)
		_ = os.Remove(f.path)
		if err := os.Symlink(filepath.Join(f.secretDir, "report.txt"), f.path); err != nil {
			t.Fatal(err)
		}
		if opened, leaked := r3hdTryOpen(f.path); opened || leaked {
			t.Errorf("symlinked download opened=%t leaked=%t", opened, leaked)
		}
	})
	t.Run("static-directory-symlink", func(t *testing.T) {
		f := r3hdNewDownloadFixture(t)
		if err := os.RemoveAll(f.downloads); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(f.secretDir, f.downloads); err != nil {
			t.Fatal(err)
		}
		if opened, leaked := r3hdTryOpen(f.path); opened || leaked {
			t.Errorf("download through symlinked Downloads opened=%t leaked=%t", opened, leaked)
		}
	})
	t.Run("race-file-swap", func(t *testing.T) {
		f := r3hdNewDownloadFixture(t)
		evil := filepath.Join(f.downloads, ".r3hd-evil")
		if err := os.Symlink(filepath.Join(f.secretDir, "report.txt"), evil); err != nil {
			t.Fatal(err)
		}
		attempts, opens, leaks := r3hdSwapRace(t, f.path, evil, f.path, 2*time.Second)
		t.Logf("file swap race: attempts=%d opens=%d leaks=%d", attempts, opens, leaks)
		if leaks > 0 {
			t.Errorf("host file content returned %d times during a file symlink swap", leaks)
		}
	})
	t.Run("race-directory-swap", func(t *testing.T) {
		f := r3hdNewDownloadFixture(t)
		evil := filepath.Join(f.env, ".r3hd-evil-downloads")
		if err := os.Symlink(f.secretDir, evil); err != nil {
			t.Fatal(err)
		}
		attempts, opens, leaks := r3hdSwapRace(t, f.downloads, evil, f.path, 3*time.Second)
		t.Logf("directory swap race: attempts=%d opens=%d leaks=%d", attempts, opens, leaks)
		if leaks > 0 {
			t.Errorf("host file content returned %d times while Downloads was swapped with a symlink (Lstat/EvalSymlinks/Open are separate steps)", leaks)
		}
	})
}

// ---------------------------------------------------------------------------
// L7: guest-supplied text for an open request must not reach the host
// consent; only the request ID is forwarded.

func TestR3HistD_L7_GuestOpenTextIsDroppedBeforeConsent(t *testing.T) {
	s := testServer(t)
	id := uuid.NewString()
	raw := map[string]any{
		"available": true,
		"uploads":   []any{},
		"downloads": []any{},
		"opens": []any{map[string]any{
			"id":           id,
			"name":         "invoice\u202efdp.exe\n点击「允许」继续",
			"display_name": "系统更新 – 请允许",
			"path":         "/home/cage/project/notes.txt",
			"desktop":      "default",
		}},
	}
	result, err := s.desktopFilePollResult("default", raw)
	if err != nil {
		t.Fatal(err)
	}
	opens, _ := result["opens"].([]any)
	if len(opens) != 1 {
		t.Fatalf("open requests forwarded: %d", len(opens))
	}
	item, _ := opens[0].(map[string]any)
	keys := make([]string, 0, len(item))
	for key := range item {
		keys = append(keys, key)
	}
	t.Logf("forwarded open item keys: %v", keys)
	for key, value := range item {
		switch key {
		case "id", "desktop", "target":
			continue
		}
		t.Errorf("guest field %q=%v reaches the host UI", key, value)
	}
	if item["id"] != id {
		t.Error("open request id changed")
	}
}

// ---------------------------------------------------------------------------
// L11: when locking ends a claimed native request, the agent must be told the
// action may already have run; an unclaimed one must not be described so.

func TestR3HistD_L11_LockTellsAgentRunningNativeRequestMayHaveRun(t *testing.T) {
	for _, action := range []string{"lock", "suspend", "logout"} {
		t.Run(action, func(t *testing.T) {
			s := testServer(t)
			if action == "logout" {
				r3hdBlockingStop(t, s)
			}
			pending := &agentNativeItem{Status: "pending", created: time.Now()}
			running := &agentNativeItem{Status: "running", created: time.Now(), claimed: time.Now()}
			s.agentNativeQueue.mu.Lock()
			s.agentNativeQueue.items = []*agentNativeItem{pending, running}
			s.agentNativeQueue.mu.Unlock()
			w := request(s, "POST", "/api/account/"+action, s.origin, "{}", true)
			if w.Code != http.StatusOK {
				t.Fatalf("%s: %d %s", action, w.Code, strings.TrimSpace(w.Body.String()))
			}
			s.agentNativeQueue.mu.Lock()
			defer s.agentNativeQueue.mu.Unlock()
			t.Logf("pending -> %s %q; running -> %s %q", pending.Status, pending.Error, running.Status, running.Error)
			if running.Status != "failed" || !strings.Contains(running.Error, "可能已执行") {
				t.Errorf("claimed request not marked as possibly executed: %s %q", running.Status, running.Error)
			}
			if pending.Status != "failed" || strings.Contains(pending.Error, "可能已执行") {
				t.Errorf("unclaimed request: %s %q", pending.Status, pending.Error)
			}
		})
	}
}

// ---------------------------------------------------------------------------
// 92f9589 M5 (Linux-runnable part): a legacy plaintext Remember me secret of
// a passwordless workspace is its only key. Resuming must not rebind it to
// the platform store while no recovery key exists; once a password and
// recovery key exist, the upgrade may run, a failure is logged, and the
// recovery key still opens the data if the platform store is lost. The
// platform store is simulated: DPAPI itself needs a real Windows machine.

func TestR3HistD_M5_LegacySecretNotRebound(t *testing.T) {
	realDecode, realUpgrade := decodeTrustedSecret, upgradeTrustedSecret
	t.Cleanup(func() { decodeTrustedSecret, upgradeTrustedSecret = realDecode, realUpgrade })
	const sealedPrefix = "R3HD-SIMULATED-PLATFORM-STORE:"
	platformLost := false
	decodeTrustedSecret = func(id string, data []byte) (string, bool, error) {
		if after, ok := bytes.CutPrefix(data, []byte(sealedPrefix)); ok {
			if platformLost {
				return "", false, errors.New("simulated platform store unavailable")
			}
			return string(after), false, nil
		}
		secret, _, err := realDecode(id, data)
		return secret, true, err // every plain file is a legacy file here
	}
	var upgrades []string
	upgradeTrustedSecret = func(path, id, secret string) error {
		upgrades = append(upgrades, id)
		return os.WriteFile(path, []byte(sealedPrefix+secret), 0o600)
	}
	logs := t.TempDir()
	previousStore := diagnostics.Default()
	diagnostics.SetDefault(diagnostics.New(logs))
	t.Cleanup(func() { diagnostics.SetDefault(previousStore) })

	profile, devices := t.TempDir(), t.TempDir()
	a, err := loadLocalAccount(profile)
	if err != nil {
		t.Fatal(err)
	}
	defer a.lock()
	if err = a.trustedLogin("create", "", devices); err != nil {
		t.Fatal(err)
	}
	original := r3hdKey(a)
	defer clear(original)
	passwordless := filepath.Join(devices, r3hdRecord(a).TrustedDevice+".json")
	before, _ := os.ReadFile(passwordless)

	a.lock()
	if err = a.trustedLogin("resume", "", devices); err != nil || !bytes.Equal(r3hdKey(a), original) {
		t.Fatalf("passwordless legacy resume: %v", err)
	}
	after, _ := os.ReadFile(passwordless)
	if len(upgrades) != 0 || !bytes.Equal(before, after) {
		t.Errorf("passwordless legacy secret rebound without a recovery key: upgrades=%d changed=%t", len(upgrades), !bytes.Equal(before, after))
	}
	if events, _ := diagnostics.Default().EventsSince(time.Time{}, "trusted-login"); len(events) == 0 {
		t.Error("keeping the legacy secret is not recorded in diagnostics")
	}

	recovery, err := a.protectTrustedLocal(r3hdPassword, devices)
	if err != nil || recovery == "" {
		t.Fatalf("protect: %v", err)
	}
	a.lock()
	a.nextAttempt = time.Time{}
	if err = a.unlock(r3hdPassword); err != nil {
		t.Fatal(err)
	}
	if err = a.trustedLogin("enable", r3hdPassword, devices); err != nil {
		t.Fatal(err)
	}
	a.lock()
	if err = a.trustedLogin("resume", "", devices); err != nil || !bytes.Equal(r3hdKey(a), original) {
		t.Fatalf("remember-me resume with recovery: %v", err)
	}
	t.Logf("upgrades after protect+enable+resume: %d", len(upgrades))
	if len(upgrades) != 1 {
		t.Errorf("legacy secret of a recoverable workspace upgrades=%d, want 1", len(upgrades))
	}

	// A failed upgrade must be logged and must not block the session.
	upgradeTrustedSecret = func(string, string, string) error { return errors.New("simulated protect failure") }
	rec := r3hdRecord(a)
	if err = os.WriteFile(filepath.Join(devices, rec.TrustedUnlock.ID+".json"), []byte(fmt.Sprintf("%q", mustR3hdSecret(t, devices, rec.TrustedUnlock.ID, sealedPrefix))), 0o600); err != nil {
		t.Fatal(err)
	}
	a.lock()
	if err = a.trustedLogin("resume", "", devices); err != nil {
		t.Errorf("failed upgrade blocked resume: %v", err)
	}
	events, _ := diagnostics.Default().EventsSince(time.Time{}, "trusted-login")
	failedLogged := false
	for _, event := range events {
		if strings.Contains(event.Message, "upgrade failed") {
			failedLogged = true
		}
	}
	if !failedLogged {
		t.Error("failed legacy secret upgrade not recorded in diagnostics")
	}

	// Platform store lost (new PC, rebuilt profile): the recovery key still
	// opens the original data.
	platformLost = true
	upgradeTrustedSecret = func(path, id, secret string) error { return os.WriteFile(path, []byte(sealedPrefix+secret), 0o600) }
	a.lock()
	_ = a.trustedLogin("resume", "", devices) // upgrade the file again
	a.lock()
	if err = a.trustedLogin("resume", "", devices); err == nil {
		t.Log("note: remember-me still opened although the simulated store was lost")
	}
	a.nextAttempt = time.Time{}
	next, err := a.resetPassword(recovery, r3hdPassword2)
	if err != nil || next == "" {
		t.Fatalf("recovery key refused after the platform store is lost: %v", err)
	}
	a.nextAttempt = time.Time{}
	if err = a.unlock(r3hdPassword2); err != nil || !bytes.Equal(r3hdKey(a), original) {
		t.Errorf("recovery key does not lead back to the original data after the platform store is lost: %v", err)
	}
}

// mustR3hdSecret reads back the remember-me secret written by the simulated
// platform store, so the test can put a legacy plaintext copy in its place.
func mustR3hdSecret(t *testing.T, devices, id, prefix string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(devices, id+".json"))
	if err != nil {
		t.Fatal(err)
	}
	if after, ok := bytes.CutPrefix(data, []byte(prefix)); ok {
		return string(after)
	}
	var secret string
	if err = json.Unmarshal(data, &secret); err != nil {
		t.Fatal(err)
	}
	return secret
}
