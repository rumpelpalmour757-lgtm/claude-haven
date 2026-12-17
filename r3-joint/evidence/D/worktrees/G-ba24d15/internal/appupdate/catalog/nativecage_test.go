package catalog

import (
	"fmt"
	"strings"
	"testing"
)

// Exercise real selection, including the URL check, across the supported builds.
func TestPrivateUpdateNamesAndOrigins(t *testing.T) {
	const repo = "rumpelpalmour757-lgtm/<wsl-user>-haven"
	if ReleasesURL != "https://api.github.com/repos/"+repo+"/releases?per_page=100" {
		t.Fatal(ReleasesURL)
	}
	for _, p := range []struct{ os, arch, suffix string }{
		{"windows", "amd64", "windows-amd64-setup.exe"}, {"linux", "amd64", "linux-amd64.deb"},
		{"darwin", "amd64", "macos-amd64.dmg"}, {"darwin", "arm64", "macos-arm64.dmg"}, {"android", "arm64", "android-arm64.apk"},
	} {
		for i := 1; i <= 16; i++ {
			v := fmt.Sprintf("1.%d.%d", i, i*i)
			name := "NativeCage-" + v + "-" + p.suffix
			url := "https://github.com/" + repo + "/releases/download/v" + v + "/" + name
			for _, link := range []string{url, strings.Replace(url, repo, "Lee-xeo/Claude-Cage", 1), strings.Replace(url, "NativeCage-", "Cage-", 1)} {
				r := Release{Tag: "v" + v, Assets: []Asset{{Name: name, URL: link, State: "uploaded", Size: 42, Digest: "sha256:" + strings.Repeat("a", 64)}}}
				c, err := Select([]Release{r}, "1.0.0", p.os, p.arch)
				if err != nil || (c != nil) != (url == link) || c != nil && c.Version != v {
					t.Fatalf("%s: %v %v", link, c, err)
				}
			}
		}
	}
}
