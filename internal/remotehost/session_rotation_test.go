package remotehost

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestSessionRotationRejectsStaleWritesWithoutClosingView(t *testing.T) {
	for _, tc := range []struct {
		action string
		late   bool
	}{{"password", false}, {"recovery-reset", true}, {"device-revoke", true}, {"logout", false}, {"logout", true}} {
		t.Run(tc.action, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			oldArrived, releaseOld := make(chan struct{}), make(chan struct{})
			rotationArrived, releaseRotation := make(chan struct{}), make(chan struct{})
			var writes atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				cookie, err := r.Cookie("session")
				if err != nil {
					http.Error(w, "missing session", 401)
					return
				}
				switch r.URL.Path {
				case "/api/write":
					if writes.Add(1) != 1 {
						http.Error(w, "replay", 409)
						return
					}
					close(oldArrived)
					select {
					case <-releaseOld:
					case <-ctx.Done():
						return
					case <-r.Context().Done():
						return
					}
					http.Error(w, "prior session expired", 401)
				case "/api/account/" + tc.action:
					close(rotationArrived)
					select {
					case <-releaseRotation:
					case <-ctx.Done():
						return
					case <-r.Context().Done():
						return
					}
					http.SetCookie(w, &http.Cookie{Name: "session", Value: "new", Path: "/"})
					w.WriteHeader(http.StatusOK)
				case "/api/account":
					if cookie.Value != "new" {
						http.Error(w, "old cookie reused", 401)
						return
					}
					w.WriteHeader(http.StatusOK)
				default:
					http.Error(w, "expired", 401)
				}
			}))
			defer server.Close()
			origin, _ := url.Parse(server.URL)
			jar, _ := cookiejar.New(nil)
			jar.SetCookies(origin, []*http.Cookie{{Name: "session", Value: "old", Path: "/"}})
			s, err := LocalSession(ctx, server.URL, PublicManifest{}, jar, (&net.Dialer{}).DialContext)
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			post := func(path string) <-chan error {
				result := make(chan error, 1)
				go func() {
					response, err := s.Client.Post(server.URL+path, "application/json", strings.NewReader("{}"))
					if err == nil {
						response.Body.Close()
						if response.StatusCode != http.StatusOK {
							err = errors.New("unexpected HTTP status")
						}
					}
					result <- err
				}()
				return result
			}
			wait := func(done <-chan struct{}) {
				t.Helper()
				select {
				case <-done:
				case <-ctx.Done():
					t.Fatal("request blocked during rotation")
				}
			}
			old := post("/api/write")
			wait(oldArrived)
			rotate := post("/api/account/" + tc.action)
			wait(rotationArrived)
			completeRotation := func() {
				t.Helper()
				close(releaseRotation)
				if err := <-rotate; err != nil {
					t.Fatal(err)
				}
			}
			if tc.late {
				completeRotation()
			}
			close(releaseOld)
			var failure *Error
			if err := <-old; !errors.As(err, &failure) || failure.Code != "connection_changed" {
				t.Fatalf("stale write was not rejected safely: %v", err)
			}
			if !tc.late {
				completeRotation()
			}
			if writes.Load() != 1 || s.Context.Err() != nil {
				t.Fatalf("stale request was retried or disconnected the current view: writes=%d err=%v", writes.Load(), s.Context.Err())
			}
			fresh, err := s.Client.Get(server.URL + "/api/account")
			if err != nil {
				t.Fatal(err)
			}
			fresh.Body.Close()
			if fresh.StatusCode != http.StatusOK {
				t.Fatalf("fresh cookie status %d", fresh.StatusCode)
			}
			if _, err := s.Client.Get(server.URL + "/expired"); !errors.As(err, &failure) || failure.Code != "remote_session_expired" || s.Context.Err() == nil {
				t.Fatalf("current session expiry was ignored: %v", err)
			}
		})
	}
}
