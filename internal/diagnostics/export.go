package diagnostics

import (
	"archive/zip"
	"bufio"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

const bundleReadme = "Cage diagnostic bundle. Logs are redacted automatically. Review before sharing. No project files, terminal sessions, configuration or browser history are collected. Guest collection is best effort; see manifest.json.\n"

type bundleManifest struct {
	Format           int    `json:"format"`
	CreatedAt        string `json:"created_at"`
	AppVersion       string `json:"app_version"`
	OS               string `json:"os"`
	Arch             string `json:"arch"`
	GoVersion        string `json:"go_version"`
	Retention        int    `json:"retention_days"`
	HostMax          int64  `json:"host_max_bytes"`
	GuestMax         int64  `json:"guest_max_bytes"`
	GuestCollection  string `json:"guest_collection"`
	SafetyCollection string `json:"safety_collection"`
}

// Export accepts only an explicit metadata map and fixed-name supplements. It
// never traverses the profile or includes configuration, projects or credentials.
func (s *Store) Export(w io.Writer, version string, guest []byte, guestState string) error {
	return s.withLock(func() error {
		if err := s.cleanLocked(0); !recordable(err) {
			return err
		}
		archive := zip.NewWriter(w)
		add := func(name string, b []byte) error {
			f, err := archive.Create(name)
			if err != nil {
				return err
			}
			_, err = f.Write(b)
			return err
		}
		safety, safetyState := s.safetySnapshot()
		meta, _ := json.MarshalIndent(bundleManifest{
			Format: 1, CreatedAt: s.now().UTC().Format(time.RFC3339), AppVersion: version, OS: runtime.GOOS, Arch: runtime.GOARCH, GoVersion: runtime.Version(),
			Retention: RetentionDays, HostMax: MaxBytes, GuestMax: 10 << 20, GuestCollection: Redact(guestState), SafetyCollection: safetyState,
		}, "", "  ")
		if err := add("manifest.json", meta); err != nil {
			return err
		}
		if err := add("README.txt", []byte(bundleReadme)); err != nil {
			return err
		}
		if len(safety) > 0 {
			if err := add("safety/latest-report.json", safety); err != nil {
				return err
			}
		}
		files, err := s.files()
		if err != nil {
			return err
		}
		for _, file := range files {
			path := filepath.Join(s.dir, file.Name())
			// A log that cleanup could not remove is past its retention.
			if s.expired(path, file) {
				continue
			}
			f, err := privateFile(path, os.O_RDONLY)
			if err != nil {
				return err
			}
			target, err := archive.Create("logs/" + file.Name())
			if err != nil {
				f.Close()
				return err
			}
			scanErr := writeRedactedEvents(target, io.LimitReader(f, s.fileBytes+MaxMessage*8))
			f.Close()
			if scanErr != nil {
				return scanErr
			}
		}
		if len(guest) > 0 {
			if err := add("guest/services.log", []byte(Redact(string(guest)))); err != nil {
				return err
			}
		}
		return archive.Close()
	})
}

// Decode fields before redaction so escaped JSON strings cannot conceal
// credentials. Never copy malformed records or unknown fields verbatim.
func writeRedactedEvents(w io.Writer, r io.Reader) error {
	scan := bufio.NewScanner(r)
	scan.Buffer(make([]byte, 4096), MaxMessage*8)
	enc := json.NewEncoder(w)
	for scan.Scan() {
		var event Event
		if json.Unmarshal(scan.Bytes(), &event) != nil {
			continue
		}
		event.Message = Redact(event.Message)
		event.Source = Redact(event.Source)
		event.Level = Redact(event.Level)
		event.Time = Redact(event.Time)
		if err := enc.Encode(event); err != nil {
			return err
		}
	}
	return scan.Err()
}

// ReexportWorkloadEntry reapplies local policy when the desktop combines its
// own records with a workload bundle created by a different controller version.
// The caller checks the ZIP path and enforces both input and output budgets.
func ReexportWorkloadEntry(w io.Writer, name string, input io.Reader) error {
	if strings.HasPrefix(name, "logs/") {
		return writeRedactedEvents(w, input)
	}
	// The service snapshot is at most 48 KiB and the original safety report
	// at most 128 KiB. Allow for JSON escaping, but bound all in-memory data.
	const maxSupplement = 1 << 20
	b, err := io.ReadAll(io.LimitReader(input, maxSupplement+1))
	if err != nil {
		return err
	}
	invalid := errors.New("诊断包附加内容无效或过大")
	if len(b) > maxSupplement {
		return invalid
	}
	switch name {
	case "README.txt":
		_, err = io.WriteString(w, bundleReadme)
	case "guest/services.log":
		_, err = io.WriteString(w, Redact(string(b)))
	case "manifest.json":
		var meta bundleManifest
		if json.Unmarshal(b, &meta) != nil {
			return invalid
		}
		for _, field := range []*string{&meta.CreatedAt, &meta.AppVersion, &meta.OS, &meta.Arch, &meta.GoVersion, &meta.GuestCollection, &meta.SafetyCollection} {
			*field = Redact(*field)
		}
		err = json.NewEncoder(w).Encode(meta)
	case "safety/latest-report.json":
		var report safetyEvidence
		if json.Unmarshal(b, &report) != nil {
			return invalid
		}
		report.redact()
		err = json.NewEncoder(w).Encode(report)
	default:
		return invalid
	}
	return err
}
