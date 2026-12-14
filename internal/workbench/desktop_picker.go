package workbench

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"

	"github.com/Lee-xeo/Claude-Cage/internal/host"
	"github.com/Lee-xeo/Claude-Cage/internal/records"
	"github.com/Lee-xeo/Claude-Cage/internal/records/bridge"
)

// The registry owns the list. The disposable per-profile mirror contains
// just the last successful selection, never labels, logins, or credentials.
type pickerRow struct {
	ID     string `json:"id"`
	Number uint32 `json:"number"`
	Label  string `json:"label"`
}

type pickerView struct {
	Rows     []pickerRow `json:"rows"`
	Last     string      `json:"last,omitempty"`
	Revision string      `json:"revision"`
	version  uint64
}

var errPickerChanged = errors.New("桌面列表已变化，请刷新后重新选择")
var errPickerStorage = errors.New("无法核对上次打开的桌面，请从原列表打开")

func (s *Server) pickerDir() string { return filepath.Join(s.profile, "desktop-picker") }

func (s *Server) previousDesktop() (string, uint64, error) {
	if _, err := os.Lstat(s.pickerDir()); os.IsNotExist(err) {
		return "", 0, nil
	}
	db, err := records.Open(s.pickerDir())
	if err != nil {
		return "", 0, errPickerStorage
	}
	defer db.Close()
	view, version, err := bridge.Preview(db, s.instanceID)
	if errors.Is(err, records.ErrMissing) {
		return "", 0, nil
	}
	if err != nil || view.Current == nil || len(view.Rows) != 1 || !validDesktopInstance(*view.Current) {
		return "", 0, errPickerStorage
	}
	return *view.Current, version, nil
}

func (s *Server) rememberDesktop(id string, version uint64) error {
	if err := host.EnsurePrivateDir(s.pickerDir()); err != nil {
		return errPickerStorage
	}
	db, err := records.Open(s.pickerDir())
	if err != nil {
		return errPickerStorage
	}
	defer db.Close()
	raw, err := json.Marshal(map[string]any{
		"schema": 1, "space": s.instanceID, "chosen": id,
		"items": []map[string]any{{"key": id, "no": id, "title": "Desktop", "note": "", "inactive": false}},
	})
	if err != nil {
		return errPickerStorage
	}
	if _, err = bridge.Mirror(db, s.instanceID, raw, version); err != nil {
		return errPickerStorage
	}
	return nil
}

// Caller holds claudeAccounts.mu. A modal opened in another controller, or
// before a rename, reassignment, deletion or another selection, is stale.
func (s *Server) pickerSnapshot() (pickerView, claudeAccountList, error) {
	list, err := s.loadClaudeAccounts()
	if err != nil || s.instanceID == "" {
		return pickerView{}, list, errPickerStorage
	}
	last, version, err := s.previousDesktop()
	if err != nil {
		return pickerView{}, list, err
	}
	entries := list.desktopInstances(nil)
	view := pickerView{Rows: make([]pickerRow, 0, len(entries)), version: version}
	mac := hmac.New(sha256.New, []byte(s.token))
	enc := json.NewEncoder(mac)
	_ = enc.Encode(s.instanceID)
	_ = enc.Encode(version)
	_ = enc.Encode(last)
	for _, e := range entries {
		view.Rows = append(view.Rows, pickerRow{ID: e.ID, Label: e.Label, Number: e.Number})
		if last == e.ID {
			view.Last = e.ID
		}
		_ = enc.Encode(e)
		if a := list.desktopOwner(e.ID); a != nil {
			_ = enc.Encode(a.subject())
		}
	}
	view.Revision = hex.EncodeToString(mac.Sum(nil))
	return view, list, nil
}

func (s *Server) readDesktopPicker(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !s.accountDesktopsSupported() {
		http.NotFound(w, r)
		return
	}
	s.claudeAccounts.mu.Lock()
	view, _, err := s.pickerSnapshot()
	s.claudeAccounts.mu.Unlock()
	if err != nil {
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	jsonReply(w, view)
}

func (s *Server) openDesktopPicker(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !s.accountDesktopsSupported() || !validDesktopInstance(id) {
		http.NotFound(w, r)
		return
	}
	var input struct {
		Revision string `json:"revision"`
	}
	if !readJSON(w, r, &input, 512) {
		return
	}
	if !s.vmRunning() {
		http.Error(w, "请先启动环境", http.StatusConflict)
		return
	}
	s.launchRequestWithTarget(w, r, "desktop-instance-start", id, func() error {
		return s.startPickedDesktop(id, input.Revision)
	})
}

// Run under the existing job lock. Never hold the account lock across guest
// work. Verify membership again before saving a successful launch.
func (s *Server) startPickedDesktop(id, revision string) error {
	s.claudeAccounts.mu.Lock()
	view, list, err := s.pickerSnapshot()
	s.claudeAccounts.mu.Unlock()
	if err != nil {
		return err
	}
	if view.Revision != revision || !list.hasDesktop(id) {
		return errPickerChanged
	}
	if id == "default" {
		err = s.startClaudeDesktop()
	} else {
		var owner claudeAccount
		if a := list.desktopOwner(id); a != nil {
			owner = *a
		}
		err = s.changeAccountDesktop(s.operationContext(), id, owner, "start")
	}
	if err != nil {
		return err
	}
	if err := s.operationContext().Err(); err != nil {
		return err
	}
	s.claudeAccounts.mu.Lock()
	defer s.claudeAccounts.mu.Unlock()
	after, _, err := s.pickerSnapshot()
	if err != nil {
		return err
	}
	if after.Revision != revision {
		return errPickerChanged
	}
	return s.rememberDesktop(id, after.version)
}
