package snapshot

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

func TestManifestRoundTrip(t *testing.T) {
	dir := t.TempDir()
	in := &Manifest{
		SchemaVersion:   1,
		Name:            "pre-reset",
		CreatedAt:       time.Date(2026, 12, 20, 14, 30, 0, 0, time.UTC),
		DBName:          "boxing",
		Engine:          "docker",
		PGServerVersion: "16.3",
		PGDumpVersion:   "16.3",
		GooseVersion:    14,
		RowCounts:       map[string]int64{"users": 3, "boxers": 512},
		DumpSHA256:      "abc123",
		DumpBytes:       482304,
	}
	if err := WriteManifest(dir, in); err != nil {
		t.Fatalf("WriteManifest: %v", err)
	}
	got, err := ReadManifest(dir)
	if err != nil {
		t.Fatalf("ReadManifest: %v", err)
	}
	if !reflect.DeepEqual(in, got) {
		t.Errorf("round-trip mismatch:\n in=%#v\nout=%#v", in, got)
	}
}

func TestReadManifestRejectsUnsupportedSchema(t *testing.T) {
	dir := t.TempDir()
	// Write a manifest with schema_version 999 and expect a hard error.
	raw := `{"schema_version":999,"name":"x"}`
	if err := os.WriteFile(filepath.Join(dir, "manifest.json"), []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadManifest(dir); err == nil {
		t.Fatal("expected error for unsupported schema_version, got nil")
	}
}
