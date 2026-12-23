package main

import (
	"crypto/x509"
	"encoding/base64"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

var errLaunchChanged = errors.New("启动目标或发行者无法确认。本次不启动。")

func sameLaunchFile(a, b os.FileInfo) bool {
	return a != nil && b != nil && a.Mode().IsRegular() && a.Mode() == b.Mode() && a.Size() == b.Size() && a.ModTime().Equal(b.ModTime()) && os.SameFile(a, b)
}

// The path is already checked when offered to the user. Check again after
// the account probes, with an open file retained through process creation.
func runVerifiedCLI(home, path string, c *exec.Cmd) error {
	if c == nil || c.Path != path || !filepath.IsAbs(path) || c.Dir != filepath.Join(home, workspace) || len(c.Args) != 1 || c.Args[0] != path {
		return errLaunchChanged
	}
	return startCheckedCLI(home, path, c)
}

const anthropicPublisher = "Anthropic, PBC"
const pythonPublisher = "Python Software Foundation"

// This is an additional identity check. A certificate alone never authorizes
// launch. The OS must first verify this file and the machine trust chain.
func signerMatches(c *x509.Certificate, publisher string) bool {
	if c == nil || c.IsCA || c.Subject.CommonName != publisher || len(c.Subject.Organization) != 1 || c.Subject.Organization[0] != publisher {
		return false
	}
	if publisher != anthropicPublisher && publisher != pythonPublisher {
		return false
	}
	if c.KeyUsage != 0 && c.KeyUsage&x509.KeyUsageDigitalSignature == 0 {
		return false
	}
	names := 0
	for _, v := range c.Subject.Names {
		if v.Type.String() == "2.5.4.3" {
			names++
		}
	}
	if names != 1 {
		return false
	}
	for _, u := range c.ExtKeyUsage {
		if u == x509.ExtKeyUsageCodeSigning {
			return true
		}
	}
	return false
}

func verifiedCertificate(text, publisher string) bool {
	if text == "" || len(text) > 65536 || strings.ContainsAny(text, "\r\n ") {
		return false
	}
	der, e := base64.StdEncoding.Strict().DecodeString(text)
	if e != nil {
		return false
	}
	c, e := x509.ParseCertificate(der)
	return e == nil && signerMatches(c, publisher)
}

// The verifier deliberately accepts only the fixed Windows directories
// passed by the OS. Never derive any path from the parent environment.
func verifierEnv(root, system, psdir, profile, local, roaming, programs, data, target string) []string {
	return []string{
		"SystemRoot=" + root, "windir=" + root, "PATH=" + system + ";" + psdir,
		"PSModulePath=" + filepath.Join(psdir, "Modules"),
		"USERPROFILE=" + profile, "LOCALAPPDATA=" + local, "APPDATA=" + roaming,
		"ProgramFiles=" + programs, "ProgramData=" + data,
		"TEMP=" + filepath.Join(local, "Temp"), "TMP=" + filepath.Join(local, "Temp"),
		"HAVEN_CHECK_PATH=" + target,
	}
}

const macPublisher = "Q6L2SF6YDW"
const macPSFPublisher = "BMM5U3QVKW"
const macDevID = `anchor apple generic and certificate 1[field.1.2.840.113635.100.6.2.6] exists and certificate leaf[field.1.2.840.113635.100.6.1.13] exists`

var legalSignedIdentifier = regexp.MustCompile(`^[a-zA-Z0-9-]+([.][a-zA-Z0-9-]+)+$`)

func macRequirement(id, team string) string {
	if !legalSignedIdentifier.MatchString(id) || !legalManagerTeam.MatchString(team) {
		return ""
	}
	return `identifier "` + id + `" and ` + macDevID + ` and certificate leaf[subject.OU] = "` + team + `"`
}

var psfBinary = regexp.MustCompile(`^/Library/Frameworks/Python[.]framework/Versions/(3[.]1[0-9])/bin/python(3[.]1[0-9])$`)

func psfFrameworkPath(path string) bool {
	found := psfBinary.FindStringSubmatch(path)
	return len(found) == 3 && found[1] == found[2]
}

// /Applications may include an ACL denying deletion. Such entries add
// no rights. Reject any grant, incomplete listing or unrecognized form.
var macModeLine = regexp.MustCompile(`^[-d][rwxStTs-]{9}([+@]?)[ \t]+`)
var macDenyEntry = regexp.MustCompile(`^[ \t]*([0-9]+):[ \t]+(group|user):[A-Za-z0-9._-]+[ \t]+(inherited[ \t]+)?deny[ \t]+([a-z_,]+)$`)

func macAdditionalACL(st string) bool {
	lines := strings.Split(st, "\n")
	mode := macModeLine.FindStringSubmatch(lines[0])
	if len(mode) != 2 || strings.ContainsAny(st, "\r\x1b") {
		return true
	}
	if len(lines) == 1 {
		return mode[1] == "+"
	}
	if mode[1] == "" {
		return true
	}
	for i, row := range lines[1:] {
		fields := macDenyEntry.FindStringSubmatch(row)
		if len(fields) != 5 || fields[1] != strconv.Itoa(i) {
			return true
		}
		for _, right := range strings.Split(fields[4], ",") {
			switch right {
			case "delete", "delete_child", "read", "write", "append", "execute", "list", "search", "add_file", "add_subdirectory", "readattr", "writeattr", "readextattr", "writeextattr", "readsecurity", "writesecurity", "chown", "synchronize":
			default:
				return true
			}
		}
	}
	return false
}
