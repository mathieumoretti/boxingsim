package snapshot

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// fakeEngine implements Engine; records calls; Dump writes a marker byte string.
type fakeEngine struct {
	kind         string
	version      string
	dumpBytes    []byte
	dumpErr      error
	restoreErr   error
	dumpCalls    int
	restoreCalls int
	restoredDB   string
}

func (e *fakeEngine) Kind() string { return e.kind }

func (e *fakeEngine) Version(context.Context) (string, error) { return e.version, nil }

func (e *fakeEngine) Dump(_ context.Context, _ string, out io.Writer) error {
	e.dumpCalls++
	if e.dumpErr != nil {
		return e.dumpErr
	}
	_, err := out.Write(e.dumpBytes)
	return err
}

func (e *fakeEngine) Restore(_ context.Context, dbName string, _ io.Reader) error {
	e.restoreCalls++
	e.restoredDB = dbName
	return e.restoreErr
}

// fakeMeta implements MetaProvider with fixed, test-controlled values.
type fakeMeta struct {
	serverVersion  string
	gooseVersion   int64
	rowCounts      map[string]int64
	activeBackends int
}

func (m *fakeMeta) ServerVersion(context.Context) (string, error) { return m.serverVersion, nil }
func (m *fakeMeta) GooseVersion(context.Context) (int64, error)   { return m.gooseVersion, nil }
func (m *fakeMeta) RowCounts(context.Context) (map[string]int64, error) {
	return m.rowCounts, nil
}
func (m *fakeMeta) ActiveBackends(context.Context) (int, error) { return m.activeBackends, nil }

func newTestService(t *testing.T, eng Engine, meta MetaProvider, in io.Reader, interactive bool) (*Service, *bytes.Buffer) {
	t.Helper()
	out := &bytes.Buffer{}
	s := NewService(ServiceConfig{DBName: "testbox", SnapshotDir: t.TempDir()}, eng, meta)
	s.Now = func() time.Time { return time.Date(2026, 12, 20, 14, 30, 0, 0, time.UTC) }
	s.In, s.Out, s.Interactive = in, out, interactive
	return s, out
}

func TestSaveCreatesSnapshot(t *testing.T) {
	eng := &fakeEngine{kind: "docker", version: "PostgreSQL 16.3", dumpBytes: []byte("DUMPDATA")}
	meta := &fakeMeta{
		serverVersion: "PostgreSQL 16.3", gooseVersion: 14,
		rowCounts: map[string]int64{"users": 2, "boxers": 3}, activeBackends: 0,
	}
	s, out := newTestService(t, eng, meta, nil, false)

	m, err := s.Save(context.Background(), "Pre Reset!")
	if err != nil {
		t.Fatalf("Save: %v", err)
	}
	if m.Name != "pre-reset" {
		t.Errorf("Name = %q, want sanitized %q", m.Name, "pre-reset")
	}
	if m.DBName != "testbox" || m.Engine != "docker" || m.GooseVersion != 14 {
		t.Errorf("manifest fields wrong: %#v", m)
	}
	if m.DumpBytes != int64(len("DUMPDATA")) || m.DumpSHA256 == "" {
		t.Errorf("dump metadata wrong: %#v", m)
	}
	if eng.dumpCalls != 1 {
		t.Errorf("Engine.Dump calls = %d, want 1", eng.dumpCalls)
	}
	dir, err := s.Resolver.Resolve("pre-reset")
	if err != nil {
		t.Fatalf("Resolve after save: %v", err)
	}
	if err := Verify(dir, m); err != nil {
		t.Fatalf("saved snapshot fails Verify: %v", err)
	}
	// Confidentiality: output must be aggregates only — never the dump payload or row content.
	if strings.Contains(out.String(), "DUMPDATA") {
		t.Error("Save output leaked dump content")
	}
}

func TestSaveEngineFailureCleansTempDir(t *testing.T) {
	eng := &fakeEngine{kind: "docker", version: "PostgreSQL 16.3", dumpErr: errors.New("dump exploded")}
	meta := &fakeMeta{gooseVersion: 14, rowCounts: map[string]int64{"users": 1}}
	s, _ := newTestService(t, eng, meta, nil, false)

	if _, err := s.Save(context.Background(), "x"); err == nil {
		t.Fatal("Save must fail when Engine.Dump fails")
	}
	entries, _ := os.ReadDir(s.Cfg.SnapshotDir)
	if len(entries) != 0 {
		t.Errorf("failed save left %d entries behind: %v", len(entries), entries)
	}
}

func TestSaveCollisionFailsLoudly(t *testing.T) {
	eng := &fakeEngine{kind: "docker", version: "PostgreSQL 16.3", dumpBytes: []byte("NEW")}
	meta := &fakeMeta{gooseVersion: 14, rowCounts: map[string]int64{"users": 1}}
	s, _ := newTestService(t, eng, meta, nil, false)

	if _, err := s.Save(context.Background(), "same"); err != nil {
		t.Fatalf("first save: %v", err)
	}
	origDump := filepath.Join(s.Cfg.SnapshotDir, "2026-12-20T14-30-00Z-same", "snapshot.dump")
	orig, _ := os.ReadFile(origDump)

	// Same fixed Now + same name → same target dir → must fail, never overwrite.
	if _, err := s.Save(context.Background(), "same"); err == nil {
		t.Fatal("second save into an existing snapshot dir must fail loudly")
	}
	after, _ := os.ReadFile(origDump)
	if !bytes.Equal(orig, after) {
		t.Error("existing snapshot dump was modified")
	}
	if entries, _ := os.ReadDir(s.Cfg.SnapshotDir); len(entries) != 1 {
		t.Errorf("collision left %d entries, want exactly 1 (no .tmp litter)", len(entries))
	}
}

func TestLoadRoundTripRestores(t *testing.T) {
	eng := &fakeEngine{kind: "docker", version: "PostgreSQL 16.3", dumpBytes: []byte("DUMPDATA")}
	meta := &fakeMeta{gooseVersion: 14, rowCounts: map[string]int64{"users": 2}, activeBackends: 0}
	s, out := newTestService(t, eng, meta, nil, false)

	m, err := s.Save(context.Background(), "base")
	if err != nil {
		t.Fatalf("save: %v", err)
	}
	if _, err := s.Load(context.Background(), "base", true); err != nil { // force: tests never prompt
		t.Fatalf("Load: %v", err)
	}
	if eng.restoreCalls != 1 {
		t.Errorf("Engine.Restore calls = %d, want 1", eng.restoreCalls)
	}
	if eng.restoredDB != "testbox" {
		t.Errorf("Restore target db = %q, want testbox", eng.restoredDB)
	}
	if !strings.Contains(out.String(), m.Name) {
		t.Error("load summary must name the restored snapshot")
	}
	if !strings.Contains(out.String(), "2026-12-20T14:30:00Z") {
		t.Error("load summary must include the snapshot timestamp (spec: name, timestamp, row counts)")
	}
}

func TestLoadRejectsCorruptDumpBeforeRestore(t *testing.T) {
	eng := &fakeEngine{kind: "docker", version: "PostgreSQL 16.3", dumpBytes: []byte("DUMPDATA")}
	meta := &fakeMeta{gooseVersion: 14, rowCounts: map[string]int64{"users": 2}}
	s, _ := newTestService(t, eng, meta, nil, false)
	if _, err := s.Save(context.Background(), "base"); err != nil {
		t.Fatal(err)
	}
	// Corrupt the dump after the fact (truncation or mutation — either breaks checksums).
	dir, _ := s.Resolver.Resolve("base")
	dump := filepath.Join(dir, "snapshot.dump")
	b, _ := os.ReadFile(dump)
	if err := os.WriteFile(dump, b[:len(b)/2], 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Load(context.Background(), "base", true); err == nil {
		t.Fatal("Load must reject a corrupted dump")
	}
	if eng.restoreCalls != 0 {
		t.Error("Engine.Restore must NOT be called when the checksum fails")
	}
}

func TestLoadGooseGate(t *testing.T) {
	eng := &fakeEngine{kind: "docker", version: "PostgreSQL 16.3", dumpBytes: []byte("DUMPDATA")}
	meta := &fakeMeta{gooseVersion: 14, rowCounts: map[string]int64{"users": 2}}
	s, _ := newTestService(t, eng, meta, nil, false)
	if _, err := s.Save(context.Background(), "base"); err != nil {
		t.Fatal(err)
	}
	// Live schema has moved on since the save.
	meta.gooseVersion = 15
	if _, err := s.Load(context.Background(), "base", false); err == nil {
		t.Fatal("Load without --force must refuse on goose-version drift")
	}
	if eng.restoreCalls != 0 {
		t.Error("gate must abort before Engine.Restore")
	}
	if _, err := s.Load(context.Background(), "base", true); err != nil {
		t.Fatalf("--force should allow the drift load: %v", err)
	}
	if eng.restoreCalls != 1 {
		t.Errorf("Restore calls = %d, want 1 after forced load", eng.restoreCalls)
	}
}

func TestLoadForcePrintsGatesAndWarnings(t *testing.T) {
	eng := &fakeEngine{kind: "docker", version: "PostgreSQL 16.3", dumpBytes: []byte("DUMPDATA")}
	meta := &fakeMeta{gooseVersion: 14, rowCounts: map[string]int64{"users": 2}, activeBackends: 1}
	s, out := newTestService(t, eng, meta, nil, false)
	if _, err := s.Save(context.Background(), "base"); err != nil {
		t.Fatal(err)
	}
	// Live schema moved on since the save (gate) and a backend is active (warning).
	meta.gooseVersion = 15
	if _, err := s.Load(context.Background(), "base", true); err != nil {
		t.Fatalf("forced load should proceed: %v", err)
	}
	if !strings.Contains(out.String(), "schema drift") {
		t.Error("forced load must surface the goose-drift gate it overrides")
	}
	if !strings.Contains(out.String(), "active connection") {
		t.Error("forced load must surface the active-connections warning")
	}
	if eng.restoreCalls != 1 {
		t.Errorf("Restore calls = %d, want 1 after forced load", eng.restoreCalls)
	}
}

func TestLoadNonInteractiveRefuses(t *testing.T) {
	eng := &fakeEngine{kind: "docker", version: "PostgreSQL 16.3", dumpBytes: []byte("DUMPDATA")}
	meta := &fakeMeta{gooseVersion: 14, rowCounts: map[string]int64{"users": 2}, activeBackends: 0}
	s, _ := newTestService(t, eng, meta, nil, false) // Interactive = false
	if _, err := s.Save(context.Background(), "base"); err != nil {
		t.Fatal(err)
	}
	_, err := s.Load(context.Background(), "base", false)
	if err == nil {
		t.Fatal("non-interactive load without --force must refuse")
	}
	if !strings.Contains(err.Error(), "--force") {
		t.Errorf("refusal must point at --force, got %q", err.Error())
	}
	if eng.restoreCalls != 0 {
		t.Error("refusal must not restore")
	}
}

func TestLoadInteractiveYesProceeds(t *testing.T) {
	eng := &fakeEngine{kind: "docker", version: "PostgreSQL 16.3", dumpBytes: []byte("DUMPDATA")}
	meta := &fakeMeta{gooseVersion: 14, rowCounts: map[string]int64{"users": 2}, activeBackends: 1}
	s, out := newTestService(t, eng, meta, strings.NewReader("y\n"), true) // active backend → warning shown
	if _, err := s.Save(context.Background(), "base"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Load(context.Background(), "base", false); err != nil {
		t.Fatalf("interactive yes should proceed: %v", err)
	}
	if !strings.Contains(out.String(), "active connection") {
		t.Error("active-connections warning must appear in the confirm block")
	}
}

func TestLoadRefusesNewerPostgresDump(t *testing.T) {
	eng := &fakeEngine{kind: "native", version: "PostgreSQL 11.3"}
	meta := &fakeMeta{gooseVersion: 14, rowCounts: map[string]int64{"users": 2}}
	s, _ := newTestService(t, eng, meta, nil, false)
	dir := filepath.Join(s.Cfg.SnapshotDir, "2026-12-20T14-30-00Z-future")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "snapshot.dump"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	sha, _ := SHA256File(filepath.Join(dir, "snapshot.dump"))
	m := &Manifest{
		SchemaVersion: 1, Name: "future", CreatedAt: time.Now().UTC(),
		DBName: "testbox", Engine: "native", PGDumpVersion: "PostgreSQL 16.13",
		GooseVersion: 14, RowCounts: meta.rowCounts, DumpSHA256: sha, DumpBytes: 1,
	}
	if err := WriteManifest(dir, m); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Load(context.Background(), "future", true); err == nil {
		t.Fatal("must refuse a dump from a newer Postgres major than the available tools")
	}
	if eng.restoreCalls != 0 {
		t.Error("version gate must abort before Engine.Restore")
	}
}
