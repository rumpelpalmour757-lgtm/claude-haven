package workbench

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// Run the embedded relay to EOF. Reading only the first line would hide a
// second error emitted for a request that has already succeeded.
func TestHostToolsRelayMatchesOneReplyPerRequest(t *testing.T) {
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 is unavailable")
	}
	const (
		request        = `{"jsonrpc":"2.0","id":0,"method":"tools/list"}`
		success        = `{"jsonrpc":"2.0","id":0,"result":{"tools":[]}}`
		failure        = `{"jsonrpc":"2.0","id":0,"error":{"code":-1,"message":"test"}}`
		foreign        = `{"jsonrpc":"2.0","id":"0","result":{}}`
		notify         = `{"jsonrpc":"2.0","method":"notifications/initialized"}`
		progress       = `{"jsonrpc":"2.0","method":"notifications/progress","params":{"progress":1,"progressToken":2}}`
		ping           = `{"jsonrpc":"2.0","method":"ping","id":0}`
		jsonType       = "application/json"
		sse            = "text/event-stream"
		transportError = "<relay-error>"
	)
	event := func(body string) string { return "data: " + body + "\r\n\r\n" }
	for _, tc := range []struct {
		name, input, contentType, body string
		want                           []string
	}{
		{"json", request, jsonType, success, []string{success}},
		{"case-insensitive JSON", request, "Application/JSON; charset=utf-8", success, []string{success}},
		{"truncated HTTP", request, jsonType, success, []string{transportError}},
		{"invalid JSON", request, jsonType, "{", []string{transportError}},
		{"unsupported media", request, "text/plain", success, []string{transportError}},
		{"foreign ID", request, jsonType, foreign, []string{transportError}},
		{"boolean ID", request, jsonType, `{"jsonrpc":"2.0","id":false,"result":{}}`, []string{transportError}},
		{"missing result", request, jsonType, `{"jsonrpc":"2.0","id":0}`, []string{transportError}},
		{"ambiguous result", request, jsonType, `{"jsonrpc":"2.0","id":0,"result":{},"error":{}}`, []string{transportError}},
		{"malformed error", request, jsonType, `{"jsonrpc":"2.0","id":0,"error":null}`, []string{transportError}},
		{"missing version", request, jsonType, `{"id":0,"result":{}}`, []string{transportError}},
		{"remote error", request, jsonType, failure, []string{failure}},
		{"empty stream", request, sse, ": keepalive\n\n", []string{transportError}},
		{"progress only", request, sse, event(progress), []string{progress, transportError}},
		{"terminal then damaged tail", request, sse, event(success) + event("{"), []string{success}},
		{"remote error then result", request, sse, event(failure) + event(success), []string{failure}},
		{"mixed stream", request, "Text/Event-Stream; charset=utf-8", event(progress) + event(foreign) + event(ping) + event(success) + event(success) + event(progress), []string{progress, ping, success, progress}},
		{"notification", notify, jsonType, "", nil},
		{"notification with stray reply", notify, jsonType, success, nil},
		{"client response", success, jsonType, foreign, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				payload, err := io.ReadAll(r.Body)
				if err != nil || r.Method != http.MethodPost || !json.Valid(payload) {
					t.Errorf("invalid relay request: %q %s %v", payload, r.Method, err)
				}
				w.Header().Set("Content-Type", tc.contentType)
				if tc.name == "truncated HTTP" {
					w.Header().Set("Content-Length", strconv.Itoa(len(tc.body)+1))
				}
				if tc.input == notify && tc.body == "" {
					w.WriteHeader(http.StatusAccepted)
					return
				}
				_, _ = io.WriteString(w, tc.body)
			}))
			defer server.Close()
			endpoint := filepath.Join(t.TempDir(), "endpoint.json")
			if err := os.WriteFile(endpoint, []byte(`{"url":"`+server.URL+`"}`), 0600); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, python, "-I", "-B", "-c", hostToolsRelayScript, endpoint)
			cmd.Env = append(os.Environ(), "NO_PROXY=*", "no_proxy=*")
			cmd.Stdin = strings.NewReader(tc.input + "\n")
			var stderr bytes.Buffer
			cmd.Stderr = &stderr
			out, err := cmd.Output()
			if err != nil || stderr.Len() != 0 || calls.Load() != 1 {
				t.Fatalf("calls=%d, err=%v, stderr=%s", calls.Load(), err, &stderr)
			}
			lines := bytes.Split(bytes.TrimSpace(out), []byte("\n"))
			if len(out) == 0 {
				lines = nil
			}
			if len(lines) != len(tc.want) {
				t.Fatalf("want %d messages, got %s", len(tc.want), out)
			}
			for i, want := range tc.want {
				var got, expected map[string]any
				if err := json.Unmarshal(lines[i], &got); err != nil {
					t.Fatal(err)
				}
				if want == transportError {
					e, _ := got["error"].(map[string]any)
					message, _ := e["message"].(string)
					_, hasResult := got["result"]
					if got["jsonrpc"] != "2.0" || got["id"] != float64(0) || hasResult || e["code"] != float64(-32000) || message == "" {
						t.Errorf("expected matching relay error, got %s", lines[i])
					}
				} else if json.Unmarshal([]byte(want), &expected) != nil || !reflect.DeepEqual(got, expected) {
					t.Errorf("got %s, want %s", lines[i], want)
				}
			}
		})
	}
}
