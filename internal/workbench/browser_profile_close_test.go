package workbench

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestBrowserProfileCloseRequiresMatchingReceipt(t *testing.T) {
	const id = "abababababababababababab"
	for _, tc := range []struct {
		data string
		ok   bool
	}{
		{`{"ok":true,"id":"abababababababababababab","closed":true,"cookie_saved":true}`, true},
		{`{"ok":true}`, false},
		{`{"ok":true,"id":"abababababababababababab","closed":true}`, false},
		{`{"ok":true,"id":"abababababababababababab","closed":false,"cookie_saved":true}`, false},
		{`{"ok":true,"id":"abababababababababababab","closed":true,"cookie_saved":false}`, false},
		{`{"ok":true,"id":"cdcdcdcdcdcdcdcdcdcdcdcd","closed":true,"cookie_saved":true}`, false},
		{`{"ok":false,"id":"abababababababababababab","closed":true,"cookie_saved":true}`, false},
		{`{"ok":true,"id":"abababababababababababab","closed":true,"cookie_saved":true`, false},
	} {
		if got := confirmedBrowserProfileClose([]byte(tc.data), id); got != tc.ok {
			t.Errorf("confirmation = %v for %s", got, tc.data)
		}
	}
}

func TestBrowserProfileCloseWithoutGuest(t *testing.T) {
	for _, ready := range []bool{false, true} {
		s := &Server{ready: ready}
		w := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodPost, "/", nil)
		r.SetPathValue("id", "abababababababababababab")
		s.closeBrowserProfile(w, r)
		if w.Code != http.StatusConflict {
			t.Errorf("ready=%v without a guest token: status %d", ready, w.Code)
		}
		if s.queryGuestProfiles(r.Context()) != nil {
			t.Error("unreachable guest should return unknown inventory")
		}
	}
}
