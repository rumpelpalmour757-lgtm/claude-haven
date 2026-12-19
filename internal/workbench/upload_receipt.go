package workbench

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"strings"
	"time"
)

const (
	uploadReceiptHeader = "X-Haven-Upload-Receipt"
	uploadScopeHeader   = "X-Haven-Upload-Scope"
	uploadReceiptLimit  = 512
	uploadReceiptTTL    = 90 * time.Second
)

type uploadReceiptQuery struct {
	Target  string `json:"target"`
	ID      string `json:"id"`
	Desktop string `json:"desktop,omitempty"`
	Name    string `json:"name"`
	Receipt string `json:"receipt"`
}

// Controller-local and guarded by Server.mu. Never store the payload or
// credentials. Reserve before the guest call so cancellation wins late replies.
type uploadReceipt struct {
	uploadReceiptQuery
	scope     [32]byte
	expires   time.Time
	resolved  bool
	confirmed bool
}

// The gateway removes the client connection header before forwarding to the
// controller. Bind just these calls to the authenticated gateway generation.
func (s *Server) bindUploadScope(in, out *http.Request) {
	out.Header.Del(uploadScopeHeader)
	if !strings.HasPrefix(in.URL.Path, "/api/input/files/") ||
		(in.Header.Get(uploadReceiptHeader) == "" && in.URL.Path != "/api/input/files/receipt") {
		return
	}
	value := sha256.Sum256([]byte("upload\x00" + s.currentSession() + "\x00" + requestConnection(in)))
	out.Header.Set(uploadScopeHeader, hex.EncodeToString(value[:]))
}

func (s *Server) uploadScope(r *http.Request) [32]byte {
	s.mu.Lock()
	token := s.credentials.Token
	s.mu.Unlock()
	return sha256.Sum256([]byte(s.currentSession() + "\x00" + token + "\x00" + requestConnection(r) + "\x00" + r.Header.Get(uploadScopeHeader)))
}

func validUploadReceipt(value string) bool {
	return browserFileID.MatchString(value) && value[14] == '4' && strings.ContainsRune("89abAB", rune(value[19]))
}

func (s *Server) beginUploadReceipt(r *http.Request, desktop string) (*uploadReceipt, bool) {
	headers := r.Header.Values(uploadReceiptHeader)
	if len(headers) == 0 {
		return nil, true
	}
	if len(headers) != 1 || !validUploadReceipt(headers[0]) {
		return nil, false
	}
	target := r.PathValue("target")
	if target != "browser" && target != "desktop" {
		return nil, false
	}
	key := uploadReceiptQuery{Target: target, ID: r.PathValue("id"), Desktop: desktop, Name: r.URL.Query().Get("name"), Receipt: headers[0]}
	now := time.Now()
	item := &uploadReceipt{uploadReceiptQuery: key, scope: s.uploadScope(r), expires: now.Add(30 * time.Minute)}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.uploadReceipts == nil {
		s.uploadReceipts = make(map[string]*uploadReceipt)
	}
	for id, old := range s.uploadReceipts {
		if !now.Before(old.expires) {
			delete(s.uploadReceipts, id)
		}
	}
	if s.uploadReceipts[key.Receipt] != nil || len(s.uploadReceipts) >= uploadReceiptLimit {
		return nil, false
	}
	s.uploadReceipts[key.Receipt] = item
	return item, true
}

// A normal response is still forwarded to old clients. Only a full, matching
// guest acknowledgement can later substitute for a lost HTTP response.
func (s *Server) completeUploadReceipt(item *uploadReceipt, reply map[string]any, sent int64) {
	if item == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.uploadReceipts[item.Receipt] != item || item.resolved {
		return
	}
	// Chromium may retry a POST below the JavaScript layer after a dropped
	// connection. Even an unverifiable reply must block that duplicate.
	item.resolved = true
	item.expires = time.Now().Add(uploadReceiptTTL)
	owner, tagged := reply["desktop"]
	item.confirmed = sent >= 0 && sent <= browserFileLimit && reply["name"] == item.Name && reply["size"] == float64(sent) &&
		(!tagged || owner == item.Desktop) && matchesHostUploadReceipt(reply, item.Target, item.ID, item.Name)
}

func (s *Server) clearUploadReceipts(target, id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for key, item := range s.uploadReceipts {
		if item.Target == target && item.ID == id {
			delete(s.uploadReceipts, key)
		}
	}
}

func (s *Server) liveUploadChooser(ctx context.Context, q uploadReceiptQuery) bool {
	var raw map[string]any
	if q.Target == "browser" {
		s.mu.Lock()
		token := s.credentials.Token
		s.mu.Unlock()
		data, err := s.guestAPI(ctx, token, "GET", "/tabs", nil)
		if err != nil || json.Unmarshal(data, &raw) != nil {
			return false
		}
	} else {
		if _, err := s.desktopFileOwner(q.ID, q.Desktop); err != nil {
			return false
		}
		result, err := s.guestFilesForDesktop(ctx, q.Desktop, "desktop", "GET", "/requests", nil, "")
		if err != nil || result["available"] == false || result["sources"] != nil {
			return false
		}
		raw = result
	}
	list, _ := raw["uploads"].([]any)
	found := false
	for _, v := range list {
		entry, _ := v.(map[string]any)
		if entry["id"] != q.ID {
			continue
		}
		if found || entry["directory"] == true || (entry["kind"] != nil && entry["kind"] != "chooser") ||
			(entry["desktop"] != nil && entry["desktop"] != q.Desktop) || (entry["target"] != nil && entry["target"] != q.Target) {
			return false
		}
		found = true
	}
	return found
}

func (s *Server) takeUploadReceipt(q uploadReceiptQuery, scope [32]byte, expected *uploadReceipt) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	item := s.uploadReceipts[q.Receipt]
	if !s.ready || (q.Target == "desktop" && s.desktopFileOwners[q.ID] != q.Desktop) ||
		item == nil || item != expected || !item.confirmed || item.scope != scope || item.uploadReceiptQuery != q || !time.Now().Before(item.expires) {
		return false
	}
	// One read only. Keep the reservation until the batch ends or expires.
	item.confirmed = false
	return true
}

func (s *Server) fileUploadReceipt(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	var q uploadReceiptQuery
	if !readJSON(w, r, &q, 4096) {
		return
	}
	unavailable := func() {
		http.Error(w, "文件接收结果无法确认，请先核对目标是否已收到文件。", http.StatusConflict)
	}
	if !validUploadReceipt(q.Receipt) || !browserFileID.MatchString(q.ID) || !browserFileName(q.Name) ||
		!(q.Target == "browser" && q.Desktop == "" || q.Target == "desktop" && validDesktopInstance(q.Desktop)) ||
		!s.fileTargetReady(q.Target, q.ID) {
		unavailable()
		return
	}
	scope := s.uploadScope(r)
	s.mu.Lock()
	item := s.uploadReceipts[q.Receipt]
	matched := item != nil && item.confirmed && item.scope == scope && item.uploadReceiptQuery == q && time.Now().Before(item.expires)
	s.mu.Unlock()
	if !matched {
		unavailable()
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	if !s.liveUploadChooser(ctx, q) || ctx.Err() != nil || !s.fileTargetReady(q.Target, q.ID) ||
		scope != s.uploadScope(r) || !s.takeUploadReceipt(q, scope, item) {
		unavailable()
		return
	}
	jsonReply(w, struct {
		OK bool `json:"ok"`
		uploadReceiptQuery
	}{true, q})
}
