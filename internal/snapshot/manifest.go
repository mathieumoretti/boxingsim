package snapshot

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// SchemaVersion is the current manifest schema version (MAT-45).
const SchemaVersion = 1

// Manifest describes a saved snapshot. It holds aggregates only —
// never row data (confidentiality requirement, MAT-45).
type Manifest struct {
	SchemaVersion   int              `json:"schema_version"`
	Name            string           `json:"name"`
	CreatedAt       time.Time        `json:"created_at"`
	DBName          string           `json:"db_name"`
	Engine          string           `json:"engine"`
	PGServerVersion string           `json:"pg_server_version"`
	PGDumpVersion   string           `json:"pg_dump_version"`
	GooseVersion    int64            `json:"goose_version"`
	RowCounts       map[string]int64 `json:"row_counts"`
	DumpSHA256      string           `json:"dump_sha256"`
	DumpBytes       int64            `json:"dump_bytes"`
}

// manifestFileName is the fixed manifest file name inside a snapshot directory.
const manifestFileName = "manifest.json"

// WriteManifest writes m as manifest.json in dir (mode 0600).
func WriteManifest(dir string, m *Manifest) error {
	data, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal manifest: %w", err)
	}
	if err := os.WriteFile(filepath.Join(dir, manifestFileName), append(data, '\n'), 0o600); err != nil {
		return fmt.Errorf("write manifest: %w", err)
	}
	return nil
}

// ReadManifest reads and validates the manifest in dir.
// It returns an error if the file is missing, invalid, or uses an
// unsupported schema version.
func ReadManifest(dir string) (*Manifest, error) {
	path := filepath.Join(dir, manifestFileName)
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read manifest: %w", err)
	}
	var m Manifest
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, fmt.Errorf("parse manifest %s: %w", path, err)
	}
	if m.SchemaVersion != SchemaVersion {
		return nil, fmt.Errorf("unsupported manifest schema_version %d (want %d)", m.SchemaVersion, SchemaVersion)
	}
	return &m, nil
}
