package cage

import (
	"os/exec"
	"strings"
	"testing"
)

func TestSingleBrowserDesktopOpener(t *testing.T) {
	skipGuestScriptOnWindows(t)
	py, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 unavailable")
	}
	// Exercise the actual helper with redirects, Chromium and system paths
	// replaced by local test doubles. An older opt-out may still be present.
	source, _, ok := strings.Cut(desktopAuthBrowser, `if __name__ == "__main__":`)
	if !ok {
		t.Fatal("missing Desktop opener")
	}
	cmd := exec.Command(py, "-I", "-")
	cmd.Stdin = strings.NewReader(source + `
from unittest.mock import patch
with tempfile.TemporaryDirectory() as directory:
    os.environ["XDG_RUNTIME_DIR"] = directory
    os.environ["HOME"] = directory
    os.environ["BROWSER_LANG"] = "en-US"
    with patch.object(Path, "exists", return_value=True), \
         patch.object(shutil, "which", return_value="/test/chromium"), \
         patch.object(os, "execve", side_effect=AssertionError("persistent profile")), \
         patch.object(subprocess, "call", return_value=0) as launch, \
         patch.object(socket, "socket") as transport, \
         patch.object(http.client.HTTPConnection, "getresponse") as response:
        response.return_value.status = 200
        assert main("https://docs.example.org/") == 0
        transport.return_value.connect.assert_called_once_with("/run/workbench-browser/open.sock")
        payload = b"".join(call.args[0] for call in transport.return_value.sendall.call_args_list)
        assert b"POST /browser-link " in payload and b"https://docs.example.org/" in payload
        launch.assert_not_called()
        response.return_value.status = 400
        assert main("https://docs.example.org/") != 0
        launch.assert_not_called()
        link = "https://claude.ai/oauth/authorize?state=fixture"
        assert main(link) == 0
        launch.assert_called_once()
        args = launch.call_args.args[0]
        profile = next(arg.split("=", 1)[1] for arg in args if arg.startswith("--user-data-dir="))
        assert profile.startswith(directory + "/login-") and args[-1] == link
        assert not os.path.exists(profile)
`)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("Desktop opener: %v\n%s", err, out)
	}
}
