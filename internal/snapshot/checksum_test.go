package snapshot

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestVerifyAcceptsValidDump(t *testing.T) {
	dir := t.TempDir()
	dump := filepath.Join(dir, "snapshot.dump")
	data := []byte("fake-custom-format-bytes")
	if err := os.WriteFile(dump, data, 0o600); err != nil {
		t.Fatal(err)
	}
	sha, err := SHA256File(dump)
	if err != nil {
		t.Fatal(err)
	}
	m := &Manifest{DumpSHA256: sha, DumpBytes: int64(len(data))}
	if err := Verify(dir, m); err != nil {
		t.Fatalf("Verify should accept a matching dump: %v", err)
	}
}

func TestVerifyRejectsTruncatedDump(t *testing.T) {
	dir := t.TempDir()
	// Manifest claims 1000 bytes; file is 10 bytes.
	m := &Manifest{DumpSHA256: strings.Repeat("0", 64), DumpBytes: 1000}
	if err := os.WriteFile(filepath.Join(dir, "snapshot.dump"), []byte("0123456789"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := Verify(dir, m); err == nil {
		t.Fatal("expected Verify to reject truncated dump")
	}
}

func TestVerifyRejectsMutatedDump(t *testing.T) {
	dir := t.TempDir()
	dump := filepath.Join(dir, "snapshot.dump")
	orig := []byte("original-content")
	if err := os.WriteFile(dump, orig, 0o600); err != nil {
		t.Fatal(err)
	}
	sha, _ := SHA256File(dump)
	m := &Manifest{DumpSHA256: sha, DumpBytes: int64(len(orig))}
	// Mutate one byte after computing the manifest.
	if err := os.WriteFile(dump, []byte("ORIGINAL-content"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := Verify(dir, m); err == nil {
		t.Fatal("expected Verify to reject mutated dump")
	}
}

func TestVerifyRejectsZeroByteDump(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "snapshot.dump"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	m := &Manifest{DumpSHA256: "whatever", DumpBytes: 0}
	if err := Verify(dir, m); err == nil {
		t.Fatal("expected Verify to reject zero-byte dump")
	}
}
