package main

import (
	"crypto/x509"
	"crypto/x509/pkix"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestVerifierEnvironmentIsConstructed(t *testing.T) {
	fields := []string{"COR_PROFILER_PATH_32", "COR_PROFILER_PATH_64", "COMPLUS_InstallRoot", "COMPLUS_Version", "COMPLUS_ApplicationMigrationRuntimeActivationConfigPath", "DEVPATH", "PATHEXT", "SystemRoot", "WINDIR", "TEMP", "TMP", "PSModulePath", "Path", "HAVEN_CHECK_PATH", "CUSTOM_SECRET"}
	for _, s := range fields {
		t.Setenv(s, "SENTINEL")
	}
	env := verifierEnv("root", "sys", "ps", "profile", "local", "roam", "pf", "data", "target")
	want := map[string]string{"SystemRoot": "root", "windir": "root", "PATH": "sys;ps", "PSModulePath": filepath.Join("ps", "Modules"), "USERPROFILE": "profile", "LOCALAPPDATA": "local", "APPDATA": "roam", "ProgramFiles": "pf", "ProgramData": "data", "TEMP": filepath.Join("local", "Temp"), "TMP": filepath.Join("local", "Temp"), "HAVEN_CHECK_PATH": "target"}
	for _, pair := range env {
		k, v, ok := strings.Cut(pair, "=")
		if !ok || v == "" || v != want[k] || strings.Contains(v, "SENTINEL") {
			t.Fatal("unexpected verifier environment", k)
		}
		delete(want, k)
	}
	if len(want) > 0 {
		t.Fatal("missing verifier environment entries")
	}
}

func TestSignerChecksMoreThanSimpleName(t *testing.T) {
	for _, org := range []string{anthropicPublisher, pythonPublisher} {
		candidate := func() *x509.Certificate {
			return &x509.Certificate{Subject: pkix.Name{CommonName: org, Organization: []string{org}, Names: []pkix.AttributeTypeAndValue{{Type: []int{2, 5, 4, 3}, Value: org}}},
				KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageCodeSigning}}
		}
		if !signerMatches(candidate(), org) || signerMatches(candidate(), "other") {
			t.Fatal("invalid publisher match")
		}
		for _, change := range []func(*x509.Certificate){
			func(c *x509.Certificate) { c.Subject.Organization = nil },
			func(c *x509.Certificate) { c.Subject.Organization = []string{"unrelated"} },
			func(c *x509.Certificate) { c.Subject.Organization = append(c.Subject.Organization, "unrelated") },
			func(c *x509.Certificate) { c.Subject.CommonName += " extra" },
			func(c *x509.Certificate) { c.Subject.Names = append(c.Subject.Names, c.Subject.Names[0]) },
			func(c *x509.Certificate) { c.KeyUsage = x509.KeyUsageCertSign },
			func(c *x509.Certificate) { c.ExtKeyUsage = []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth} },
			func(c *x509.Certificate) { c.ExtKeyUsage = nil },
			func(c *x509.Certificate) { c.IsCA = true },
		} {
			cert := candidate()
			change(cert)
			if signerMatches(cert, org) {
				t.Fatal("accepted unexpected code signer")
			}
		}
	}
	for _, s := range []string{"", "VERIFIED", "AA==", "AA==\r\n", strings.Repeat("A", 65537)} {
		if verifiedCertificate(s, anthropicPublisher) {
			t.Fatal("malformed certificate accepted")
		}
	}
}

func TestMacTrustRequirements(t *testing.T) {
	req := macRequirement("com.anthropic.claudefordesktop", macPublisher)
	for _, v := range []string{"anchor apple generic", "field.1.2.840.113635.100.6.2.6", "field.1.2.840.113635.100.6.1.13", "Q6L2SF6YDW", "com.anthropic.claudefordesktop"} {
		if !strings.Contains(req, v) {
			t.Fatal("requirement missing", v)
		}
	}
	for _, bad := range []string{"", "a", "com..domain", "app.test\n", "app.\"", "org.example[abc]"} {
		if macRequirement(bad, macPublisher) != "" || macRequirement("org.example", bad) != "" {
			t.Fatal("unsafe requirement")
		}
	}
}

func TestMacManagerMetadataAndPinning(t *testing.T) {
	oldTeam, oldID := pinnedManagerTeam, pinnedManagerID
	defer func() { pinnedManagerTeam, pinnedManagerID = oldTeam, oldID }()
	const team = "12345678AB"
	const id = "org.example.havenlocal.filter"
	const output = "Executable=/Applications/HavenFilter.app\nIdentifier=" + id + "\nTeamIdentifier=" + team + "\n"
	pinnedManagerTeam, pinnedManagerID = "", ""
	if name, issuer, ok := managerIdentity(output); !ok || name != id || issuer != team {
		t.Fatal("metadata rejected")
	}
	for _, s := range []string{"", output + "Identifier=" + id, output + "TeamIdentifier=" + team, strings.Replace(output, ".filter", ".other", 1), strings.Replace(output, team, "", 1)} {
		if _, _, ok := managerIdentity(s); ok {
			t.Fatal("invalid metadata accepted")
		}
	}
	for _, p := range [][2]string{{team, ""}, {"", id}, {"BROKEN", id}, {"12345678AZ", id}, {team, "eu.example.havenlocal.filter"}} {
		pinnedManagerTeam, pinnedManagerID = p[0], p[1]
		if _, _, ok := managerIdentity(output); ok {
			t.Fatal("partial or mismatched issuer accepted")
		}
	}
	pinnedManagerTeam, pinnedManagerID = team, id
	if _, _, ok := managerIdentity(output); !ok {
		t.Fatal("valid pinned manager rejected")
	}
}

func TestInterpreterFrameworkPath(t *testing.T) {
	const base = "/Library/Frameworks/Python.framework/Versions/"
	if !psfFrameworkPath(base + "3.13/bin/python3.13") {
		t.Fatal("supported framework path rejected")
	}
	for _, s := range []string{"/opt/homebrew/bin/python3", "/usr/bin/python3", "/usr/local/bin/python3", base + "3.9/bin/python3.9", base + "3.12/bin/python3.13", base + "3.12/bin/../python3.12", base + "3.12/bin/python3.12\n"} {
		if psfFrameworkPath(s) {
			t.Fatal("unexpected interpreter path")
		}
	}
}

func TestLaunchChecksFileIdentityAndCommand(t *testing.T) {
	home := t.TempDir()
	name := filepath.Join(home, "checked")
	alt := filepath.Join(home, "different")
	for _, p := range []string{name, alt} {
		if e := os.WriteFile(p, []byte("fixture"), 0600); e != nil {
			t.Fatal(e)
		}
	}
	before, _ := os.Lstat(name)
	same, _ := os.Lstat(name)
	other, _ := os.Lstat(alt)
	if !sameLaunchFile(before, same) || sameLaunchFile(before, other) || sameLaunchFile(before, nil) {
		t.Fatal("file identity mismatch")
	}
	if e := os.WriteFile(name, []byte("changed-file"), 0600); e != nil {
		t.Fatal(e)
	}
	changed, _ := os.Lstat(name)
	if sameLaunchFile(before, changed) {
		t.Fatal("change ignored")
	}
	cmd := exec.Command(name, "unapproved")
	cmd.Dir = filepath.Join(home, workspace)
	if runVerifiedCLI(home, name, cmd) != errLaunchChanged || runVerifiedCLI(home, alt, cmd) != errLaunchChanged || runVerifiedCLI(home, name, nil) != errLaunchChanged {
		t.Fatal("unexpected command allowed")
	}
}

func TestMacInstallACL(t *testing.T) {
	const line = "drwxrwxr-x+ 23 0 80 736 Dec 15 08:01 /Applications"
	const deny = "\n 0: group:everyone deny delete"
	for _, valid := range []string{strings.Replace(line, "+", "", 1), line + deny, line + deny + "\n 1: user:staff inherited deny delete,delete_child", strings.Replace(line, "+", "@", 1) + deny} {
		if macAdditionalACL(valid) {
			t.Fatal("denial-only ACL rejected")
		}
	}
	for _, ambiguous := range []string{"", line, line + "\n 0: group:everyone allow write", line + deny + "\n 1: user:501 allow write", line + deny + "\n 1: group:everyone deny unknown", line + "\n 1: group:everyone deny delete", line + "\n ACL unreadable", line + deny + "\r"} {
		if !macAdditionalACL(ambiguous) {
			t.Fatal("unsafe or incomplete ACL accepted")
		}
	}
}
