package cage

import (
	"path/filepath"
	"testing"
)

func TestWave19RefreshFailureKeepsRouteForRetry(t *testing.T) {
	id := "0123456789abcdef01234567"
	nodes := &nodeListeners{
		dir:        t.TempDir(),
		configPath: filepath.Join(t.TempDir(), "missing.json"),
		routes:     map[string]*nodeListener{id: {revision: "old", stop: func() {}}},
	}
	nodes.refresh()
	if nodes.routes[id] == nil {
		t.Fatal("refresh failure deleted the route; later refresh/ensure can never rebuild it")
	}
	nodes.close() // placeholder routes must not panic close
}
