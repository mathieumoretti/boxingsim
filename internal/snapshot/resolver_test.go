package snapshot

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// seedSnapshot creates dir base/<dirName> with a manifest (name, createdAt).
func seedSnapshot(t *testing.T, base, dirName, name string, createdAt time.Time) {
	t.Helper()
	dir := filepath.Join(base, dirName)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	m := &Manifest{SchemaVersion: 1, Name: name, CreatedAt: createdAt, DBName: "boxing"}
	if err := WriteManifest(dir, m); err != nil {
		t.Fatal(err)
	}
}

func TestListSkipsOrphanDirs(t *testing.T) {
	base := t.TempDir()
	seedSnapshot(t, base, "2026-12-20T10-00-00Z-a", "a", time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC))
	// Orphan: a dir with no manifest (e.g. an interrupted save left it, or a stray folder).
	if err := os.MkdirAll(filepath.Join(base, "2026-12-20T11-00-00Z-orphan"), 0o700); err != nil {
		t.Fatal(err)
	}
	r := NewResolver(base)
	ms, orphans, err := r.List()
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(ms) != 1 {
		t.Fatalf("List = %d manifests, want 1 (orphan must be skipped)", len(ms))
	}
	if len(orphans) != 1 || orphans[0] != "2026-12-20T11-00-00Z-orphan" {
		t.Errorf("orphans = %v, want the orphan dir noted once", orphans)
	}
}

func TestListMissingBaseDirIsEmpty(t *testing.T) {
	r := NewResolver(filepath.Join(t.TempDir(), "does-not-exist"))
	ms, orphans, err := r.List()
	if err != nil || ms != nil || orphans != nil {
		t.Fatalf("List on missing base dir = (%v, %v, %v), want (nil, nil, nil)", ms, orphans, err)
	}
}

func TestResolveByNameAndPrefix(t *testing.T) {
	base := t.TempDir()
	t1 := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	t2 := time.Date(2026, 12, 20, 11, 0, 0, 0, time.UTC)
	seedSnapshot(t, base, "2026-12-20T10-00-00Z-pre-reset", "pre-reset", t1)
	seedSnapshot(t, base, "2026-12-20T11-00-00Z-post-fight", "post-fight", t2)
	r := NewResolver(base)

	dir, err := r.Resolve("pre-reset")
	if err != nil || filepath.Base(dir) != "2026-12-20T10-00-00Z-pre-reset" {
		t.Fatalf("Resolve(pre-reset) = %q, %v", dir, err)
	}
	dir, err = r.Resolve("post") // unique prefix
	if err != nil || filepath.Base(dir) != "2026-12-20T11-00-00Z-post-fight" {
		t.Fatalf("Resolve(post) = %q, %v", dir, err)
	}
	if _, err = r.Resolve("nope"); err == nil {
		t.Fatal("Resolve(unknown) should error")
	}
}

func TestResolveAmbiguousPrefixErrors(t *testing.T) {
	base := t.TempDir()
	t1 := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	seedSnapshot(t, base, "2026-12-20T10-00-00Z-pre-reset", "one", t1)
	seedSnapshot(t, base, "2026-12-20T10-00-00Z-pre-reset-two", "two", t1)
	r := NewResolver(base)
	if _, err := r.Resolve("pre-reset"); err == nil {
		t.Fatal("Resolve(ambiguous prefix) should error and list candidates")
	}
}

func TestResolveSameNamePrefersNewest(t *testing.T) {
	base := t.TempDir()
	t1 := time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC)
	t2 := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	seedSnapshot(t, base, "2026-12-19T10-00-00Z-branch", "branch", t1)
	seedSnapshot(t, base, "2026-12-20T10-00-00Z-branch", "branch", t2)
	r := NewResolver(base)
	dir, err := r.Resolve("branch")
	if err != nil || !strings.HasSuffix(dir, "2026-12-20T10-00-00Z-branch") {
		t.Fatalf("Resolve(branch) = %q, %v — newest same-name must win", dir, err)
	}
}
