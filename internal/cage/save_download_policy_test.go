package cage

import (
	"strings"
	"testing"

	"github.com/Lee-xeo/Claude-Cage/internal/guestprofile"
)

func TestDownloadPublisherLeastPrivilege(t *testing.T) {
	for scenario, script := range map[string]string{
		"setup":           GuestSetup,
		"upgrade":         componentStartScript(),
		"desktop refresh": DesktopFileSupportScript(),
	} {
		t.Run(scenario, func(t *testing.T) {
			const remove = "sudo rm -f /etc/sudoers.d/cage-download /etc/sudoers.d/save-download"
			const rule = "cage-browser ALL=(cage) NOPASSWD: /usr/local/libexec/save-download --publish"
			before, _, exists := strings.Cut(script, rule)
			if !exists || !strings.Contains(before, remove) ||
				strings.Count(script, "NOPASSWD: /usr/local/libexec/save-download") != 1 ||
				strings.Contains(script, "save-download *") {
				t.Fatal("browser download grant must be replaced with one fixed, non-root command")
			}
			if !strings.Contains(script, "#!/usr/bin/python3 -I\n"+`"""Publish one completed browser download`) {
				t.Fatal("download publisher must use an isolated interpreter")
			}
		})
	}
	p, err := guestprofile.New(guestprofile.Options{Username: "worker", BrowserUsername: "reader"})
	if err != nil {
		t.Fatal(err)
	}
	script := p.Linux(fileInputScript())
	for _, want := range []string{"reader ALL=(worker) NOPASSWD: /usr/local/libexec/save-download --publish",
		"pwd.getpwnam('worker')", "pwd.getpwnam('reader')", "/home/reader/Downloads"} {
		if !strings.Contains(script, want) {
			t.Errorf("missing customized download role %s", want)
		}
	}
	if !strings.Contains(browserAgent, `runFile("/usr/local/libexec/save-download", [id, name]`) {
		t.Fatal("browser must open staged downloads without sudo")
	}
}
