package workbench

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestUploadReceiptResumesWithoutSendingBtwice(t *testing.T) {
	s := testServer(t)
	s.ready = true
	var uploads []string
	live := true
	reply := ""
	s.browserControl = browserClientForTest(t, s, browserTransport(func(r *http.Request) (*http.Response, error) {
		if r.Header.Get(uploadReceiptHeader) != "" || r.Header.Get(uploadScopeHeader) != "" {
			t.Fatal("controller identifiers left host")
		}
		body := `{"ok":true}`
		switch r.URL.Path {
		case "/tabs":
			body = `{"uploads":[]}`
			if live {
				body = `{"uploads":[{"id":"` + testBrowserFileID + `","kind":"chooser"}]}`
			}
		case "/upload-file":
			data, _ := io.ReadAll(r.Body)
			uploads = append(uploads, string(data))
			body = fmt.Sprintf(`{"ok":true,"name":"sample.txt","size":%d}`, len(data))
			if reply != "" {
				body = reply
			}
		}
		return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body))}, nil
	}))
	call := func(path, payload, receipt, connection string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", s.origin+path, strings.NewReader(payload))
		r.Header.Set("Origin", s.origin)
		r.Header.Set("Content-Type", "application/json")
		if receipt != "" {
			r.Header.Set(uploadReceiptHeader, receipt)
		}
		r.Header.Set(connectionHeader, connection)
		r.AddCookie(&http.Cookie{Name: s.cookieName(), Value: s.currentSession()})
		w := httptest.NewRecorder()
		s.handler().ServeHTTP(w, r)
		return w
	}
	upload := func(content, key string) int {
		return call("/api/input/files/browser/"+testBrowserFileID+"?name=sample.txt", content, key, "one").Code
	}
	query := uploadReceiptQuery{Target: "browser", ID: testBrowserFileID, Name: "sample.txt", Receipt: fileRequestB}
	read := func(q uploadReceiptQuery, conn string) *httptest.ResponseRecorder {
		data, _ := json.Marshal(q)
		return call("/api/input/files/receipt", string(data), "", conn)
	}
	if upload("A", fileRequestA) != 200 || upload("B", fileRequestB) != 200 {
		t.Fatal("upload rejected")
	}
	if upload("B", fileRequestB) != 409 {
		t.Fatal("receipt reuse accepted")
	}
	for _, change := range []func(*uploadReceiptQuery){
		func(q *uploadReceiptQuery) { q.Name = "different.txt" },
		func(q *uploadReceiptQuery) { q.ID = fileRequestA },
		func(q *uploadReceiptQuery) { q.Target = "terminal" },
		func(q *uploadReceiptQuery) { q.Desktop = "default" },
		func(q *uploadReceiptQuery) { q.Receipt = "invalid" },
	} {
		q := query
		change(&q)
		if read(q, "one").Code != 409 {
			t.Fatal("foreign receipt accepted")
		}
	}
	if read(query, "two").Code != 409 {
		t.Fatal("connection switch accepted")
	}
	w := read(query, "one")
	var result struct {
		OK bool `json:"ok"`
		uploadReceiptQuery
	}
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &result) != nil || !result.OK || result.uploadReceiptQuery != query ||
		w.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("did not confirm original B", w.Code)
	}
	if read(query, "one").Code != 409 {
		t.Fatal("replayed receipt")
	}
	if upload("B", query.Receipt) != 409 {
		t.Fatal("duplicate after consumption reached guest")
	}
	if upload("C", "33333333-3333-4333-8333-333333333333") != 200 || strings.Join(uploads, "") != "ABC" {
		t.Fatal("files repeated or out of order")
	}
	for _, path := range []string{"/api/browser/upload-finish", "/api/browser/upload-cancel", "/api/input/files/finish", "/api/input/files/cancel"} {
		body := `{"id":"` + query.ID + `","target":"browser"}`
		if strings.HasPrefix(path, "/api/browser/") {
			body = `{"id":"` + query.ID + `"}`
		}
		if call(path, body, "", "one").Code != http.StatusOK {
			t.Fatal("fixture action failed", path)
		}
		if len(s.uploadReceipts) != 0 {
			t.Fatalf("stale receipt after %s", path)
		}
		if upload("B", query.Receipt) != 200 {
			t.Fatal("fixture upload")
		}
	}
	live = false
	if read(query, "one").Code != 409 {
		t.Fatal("closed chooser accepted")
	}
	live = true
	s.rotateSession(nil)
	if read(query, "one").Code != 409 {
		t.Fatal("old session accepted")
	}
	s.clearUploadReceipts("browser", query.ID)
	for _, reply = range []string{`null`, `{"ok":true}`, `{"ok":false,"name":"sample.txt","size":1}`, `{"ok":true,"name":"sample.txt","size":10}`, `{"ok":true,"name":"other.txt","size":1}`, `{"ok":true,"id":"wrong","name":"sample.txt","size":1}`} {
		if upload("X", query.Receipt) != 200 || read(query, "one").Code != 409 {
			t.Fatal("unconfirmed guest response recovered")
		}
		if upload("X", query.Receipt) != 409 {
			t.Fatal("duplicate after uncertain guest response reached guest")
		}
		s.clearUploadReceipts("browser", query.ID)
	}
}

func TestUploadReceiptDesktopOwnershipExpiryAndReplay(t *testing.T) {
	s := standardFileServer(t)
	s.rememberDesktopFileOwner(fileRequestA, fileDesktopA)
	r := httptest.NewRequest("POST", "/api/input/files/desktop/"+fileRequestA+"?name=sample.png", nil)
	r.SetPathValue("target", "desktop")
	r.SetPathValue("id", fileRequestA)
	r.Header.Set(uploadReceiptHeader, fileRequestB)
	r.Header.Set(connectionHeader, "active")
	out := r.Clone(r.Context())
	s.bindUploadScope(r, out)
	r.Header.Set(connectionHeader, "next")
	newer := r.Clone(r.Context())
	s.bindUploadScope(r, newer)
	if out.Header.Get(uploadScopeHeader) == "" || out.Header.Get(uploadScopeHeader) == newer.Header.Get(uploadScopeHeader) {
		t.Fatal("gateway generation not bound")
	}
	entry, ok := s.beginUploadReceipt(out, fileDesktopA)
	if !ok || entry == nil {
		t.Fatal("reservation")
	}
	reply := map[string]any{"ok": true, "name": "sample.png", "size": float64(69)}
	s.clearUploadReceipts("desktop", fileRequestA)
	s.completeUploadReceipt(entry, reply, 69)
	if len(s.uploadReceipts) != 0 {
		t.Fatal("late reply survived cancel")
	}
	entry, _ = s.beginUploadReceipt(out, fileDesktopA)
	s.completeUploadReceipt(entry, reply, 69)
	q := entry.uploadReceiptQuery
	scope := s.uploadScope(out)
	other := q
	other.Desktop = fileDesktopB
	if s.takeUploadReceipt(other, scope, entry) || s.takeUploadReceipt(q, s.uploadScope(newer), entry) {
		t.Fatal("wrong desktop or gateway")
	}
	var accepted atomic.Int32
	done := make(chan struct{})
	for range 8 {
		go func() {
			if s.takeUploadReceipt(q, scope, entry) {
				accepted.Add(1)
			}
			done <- struct{}{}
		}()
	}
	for range 8 {
		<-done
	}
	if accepted.Load() != 1 {
		t.Fatal("receipt was not consumed exactly once")
	}
	if _, ok := s.beginUploadReceipt(out, fileDesktopA); ok {
		t.Fatal("reused consumed receipt")
	}
	entry.expires = time.Now().Add(-time.Second)
	entry, _ = s.beginUploadReceipt(out, fileDesktopA)
	s.completeUploadReceipt(entry, reply, 69)
	entry.expires = time.Now().Add(-time.Second)
	if s.takeUploadReceipt(q, scope, entry) {
		t.Fatal("expired receipt accepted")
	}
	for i := range uploadReceiptLimit {
		s.uploadReceipts[fmt.Sprint(i)] = &uploadReceipt{expires: time.Now().Add(time.Minute)}
	}
	if _, ok := s.beginUploadReceipt(out, fileDesktopA); ok || len(s.uploadReceipts) > uploadReceiptLimit {
		t.Fatal("unbounded cache")
	}
}
