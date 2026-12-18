package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestKitPinnedPayload(t *testing.T) {
	// Git b015f0f035d3a64e5169c0cde93a9a7432b9f32b, LF-normalized.
	// environment_report.py and live_network.py keep Haven's stricter child
	// interpreter flags and respect Windows script execution policy.
	hashes := map[string]string{
		"Collect-WindowsEvidence.ps1": "48f1190d975026f0c92384096b2218c2dadf74e0f241faba4dbdb035da4fd477",
		"LICENSE":                     "b1d2d560961e458f7f76d0ccbaf01697edc989acee02c00f69db0957700714c2",
		"audit_client_boundary.py":    "593a8dd94a04e6b6a2731f676890894634ab83fdef6017c003bdb9a62165950b",
		"claude_local_data.py":        "5a5024b27d2a59a8a13c69652615ae03d291d4e49a8f7ef4c6623ee2a34c7cc5",
		"config_snapshot.py":          "446056353484d1ae0ca2e980f0f983e7b7aa11ff1966324a659e08a7da66379c",
		"environment_report.py":       "3f4200c2d6a9b2bdb73a0068be51fdd67163596404fd4fad106a646203e4ca97",
		"inspect_unix_network.py":     "68b65d2192bbbfaf5804e9b05a8b7970104ef2407784e61bf126d048a57605c0",
		"live_network.py":             "9dfc31aaf61b5ab18f281d4b456e707fdaf17218630525d61b2a1ae85a39a050",
		"network_monitor.py":          "7f88ca0a79fd5e02113794bf5cbf81d379854efd352cf6824c1200208d195d08",
		"share_report.py":             "ea89ca04e058e5ba4236f07eecc17109c98ab217fe1c320bc85ba7e25686591d",
		"wifi_observation.py":         "b266184bf0498315514013a410d032c53af9a1f7c1cf4d835547fb3637682562",
	}
	entries, err := kitFS.ReadDir("kitref")
	if err != nil || len(entries) != len(hashes)+1 {
		t.Fatal("unexpected kit module list", err)
	}
	if _, err := kitFS.ReadFile("kitref/haven.py"); err != nil {
		t.Fatal("missing local adapter")
	}
	for name, want := range hashes {
		data, err := kitFS.ReadFile("kitref/" + name)
		if err != nil {
			t.Fatal(err)
		}
		data = bytes.ReplaceAll(data, []byte("\r\n"), []byte("\n"))
		if fmt.Sprintf("%x", sha256.Sum256(data)) != want {
			t.Errorf("review pinned kit module %s before updating its digest", name)
		}
	}
	if kitVersion() != "0.7.0" || len(kitLabels) != 16 {
		t.Fatal("unexpected kit version or status count")
	}
	for _, online := range []bool{false, true} {
		got, err := kitFormat([]byte(strings.Repeat("0", 16)), online)
		if err != nil || !strings.HasPrefix(got, "环境包 "+kitVersion()+"   ·   ") || strings.Count(got, "  [") != 16 {
			t.Fatal("kit label mismatch")
		}
	}
}

func TestKitVersionStrict(t *testing.T) {
	line := `KIT_VERSION = "9.10.11"`
	if embeddedKitVersion([]byte("import sys\r\n"+line+"\r\n")) != "9.10.11" {
		t.Fatal("version not read from source")
	}
	for _, bad := range []string{
		"", "# " + line, line + "\n" + line, line + "\nKIT_VERSION='other'", line + " + 'suffix'",
		"KIT_VERSION = \"9.10.11\\nX\"", "KIT_VERSION = \"9.10\"", "KIT_VERSION = \"v9.10.11\"",
	} {
		if embeddedKitVersion([]byte(bad)) != kitUnknownVersion {
			t.Fatal("untrusted version label")
		}
	}
}

func TestKitAdapterRejectsDrift(t *testing.T) {
	dir := t.TempDir()
	python := kitPython(dir)
	if python == "" {
		t.Skip("Python 3.10+ needed for adapter tests")
	}
	entries, err := kitFS.ReadDir("kitref")
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range entries {
		data, err := kitFS.ReadFile("kitref/" + file.Name())
		if err != nil || os.WriteFile(filepath.Join(dir, file.Name()), data, 0600) != nil {
			t.Fatal("cannot extract kit fixture")
		}
	}
	// The adapter is exercised only against synthetic observations.
	const test = `
import os, sys
sys.path.insert(0, os.getcwd())
import haven as h
report = {"kitVersion": h.er.KIT_VERSION, "schemaVersion": 2, "private": "never-include"}
status = dict.fromkeys(h.CHECK_IDS, "unknown")
status.update(network_collector="pass", routing_and_ipv6_surface="gap")
h.er.build_report = lambda *a, **kw: dict(report)
h.share_report._conclusions = lambda r: status
sampled = []
h.network_monitor.collect = lambda duration: sampled.append(duration)
h.er.attach_monitor = lambda r, m: None
def reject(mode):
    try:
        h.run(mode)
    except ValueError:
        return
    raise AssertionError("invalid adapter input accepted")
expect = "12" + "0" * 14
assert h.run("offline") == expect and sampled == []
assert h.run("observe") == expect and sampled == [30]
reject("restore")
report["kitVersion"] = "unknown"
reject("observe")
report["kitVersion"] = h.er.KIT_VERSION
report["schemaVersion"] = 3
reject("observe")
report["schemaVersion"] = 2
assert sampled == [30]
status["unexpected"] = status.pop("live_wifi")
reject("offline")
status["live_wifi"] = status.pop("unexpected")
h.share_report.CHECK_LABELS_ZH = dict(reversed(h.share_report.CHECK_LABELS_ZH.items()))
reject("offline")
`
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, python, "-I", "-S", "-B", "-X", "utf8", "-c", test)
	cmd.Dir, cmd.Env = dir, kitOSVars(dir)
	if len(cmd.Env) == 0 {
		t.Fatal("no isolated environment")
	}
	if out, err := cmd.CombinedOutput(); err != nil || len(out) != 0 {
		t.Fatalf("adapter isolation or mapping check failed (%v, %d bytes)", err, len(out))
	}
}
