package snapshot

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// ServiceConfig carries everything the Save/Load service needs.
type ServiceConfig struct {
	DBName          string
	Host            string
	User            string
	Password        string
	Port            int
	SnapshotDir     string
	DockerContainer string
}

// MetaProvider reports live database facts needed for the save manifest and
// the load gates. It is an interface so tests can substitute fakes; the real
// implementation is NewSQLMetaProvider (sql_meta.go).
type MetaProvider interface {
	ServerVersion(ctx context.Context) (string, error)
	GooseVersion(ctx context.Context) (int64, error)
	RowCounts(ctx context.Context) (map[string]int64, error)
	ActiveBackends(ctx context.Context) (int, error)
}

// Service orchestrates snapshot Save and Load. All decision logic lives in
// the pure Task-4 functions (DecideConfirm, BuildGateErrors, BuildWarnings);
// Save and Load are sequencing only.
type Service struct {
	Cfg         ServiceConfig
	Engine      Engine
	Resolver    *Resolver
	Meta        MetaProvider
	Now         func() time.Time
	In          io.Reader
	Out         io.Writer
	Interactive bool
}

// NewService wires a Service over cfg. Resolver comes from cfg.SnapshotDir;
// In/Out default to stdin/stdout; Interactive reflects whether stdin is a
// terminal (tests override all three).
func NewService(cfg ServiceConfig, eng Engine, meta MetaProvider) *Service {
	interactive := false
	if st, err := os.Stdin.Stat(); err == nil {
		interactive = st.Mode()&os.ModeCharDevice != 0
	}
	return &Service{
		Cfg:         cfg,
		Engine:      eng,
		Resolver:    NewResolver(cfg.SnapshotDir),
		Meta:        meta,
		Now:         time.Now,
		In:          os.Stdin,
		Out:         os.Stdout,
		Interactive: interactive,
	}
}

// Save dumps the database into a new snapshot directory under
// Cfg.SnapshotDir, verifies the dump, and writes a manifest. It never
// overwrites an existing snapshot (hard error) and leaves no temporary
// directory behind on failure. Output is aggregates only — never the dump
// payload or any row content.
func (s *Service) Save(ctx context.Context, name string) (*Manifest, error) {
	sanitized := SanitizeName(name)
	now := s.Now()
	dirName := NewDirName(sanitized, now)
	finalDir := filepath.Join(s.Cfg.SnapshotDir, dirName)

	if _, err := os.Stat(finalDir); err == nil {
		return nil, fmt.Errorf("snapshot %q already exists at %s — refusing to overwrite", sanitized, finalDir)
	}

	tmpDir := finalDir + ".tmp"
	if err := os.MkdirAll(tmpDir, 0o700); err != nil {
		return nil, fmt.Errorf("create temporary snapshot dir: %w", err)
	}
	fail := func(err error) error {
		if rmErr := os.RemoveAll(tmpDir); rmErr != nil {
			err = fmt.Errorf("%v (and cleanup failed: %w)", err, rmErr)
		}
		return err
	}

	gooseVersion, err := s.Meta.GooseVersion(ctx)
	if err != nil {
		return nil, fail(fmt.Errorf("read goose version: %w", err))
	}
	rowCounts, err := s.Meta.RowCounts(ctx)
	if err != nil {
		return nil, fail(fmt.Errorf("read row counts: %w", err))
	}
	serverVersion, err := s.Meta.ServerVersion(ctx)
	if err != nil {
		return nil, fail(fmt.Errorf("read server version: %w", err))
	}
	engineVersion, err := s.Engine.Version(ctx)
	if err != nil {
		return nil, fail(fmt.Errorf("read engine version: %w", err))
	}

	dumpPath := filepath.Join(tmpDir, dumpFileName)
	dumpFile, err := os.Create(dumpPath)
	if err != nil {
		return nil, fail(fmt.Errorf("create dump file: %w", err))
	}
	dumpErr := s.Engine.Dump(ctx, s.Cfg.DBName, dumpFile)
	closeErr := dumpFile.Close()
	if dumpErr != nil {
		return nil, fail(fmt.Errorf("dump failed: %w", dumpErr))
	}
	if closeErr != nil {
		return nil, fail(fmt.Errorf("close dump file: %w", closeErr))
	}

	sha, err := SHA256File(dumpPath)
	if err != nil {
		return nil, fail(err)
	}
	info, err := os.Stat(dumpPath)
	if err != nil {
		return nil, fail(fmt.Errorf("stat dump file: %w", err))
	}

	m := &Manifest{
		SchemaVersion:   SchemaVersion,
		Name:            sanitized,
		CreatedAt:       now.UTC(),
		DBName:          s.Cfg.DBName,
		Engine:          s.Engine.Kind(),
		PGServerVersion: serverVersion,
		PGDumpVersion:   engineVersion,
		GooseVersion:    gooseVersion,
		RowCounts:       rowCounts,
		DumpSHA256:      sha,
		DumpBytes:       info.Size(),
	}
	if err := WriteManifest(tmpDir, m); err != nil {
		return nil, fail(err)
	}

	if err := os.Rename(tmpDir, finalDir); err != nil {
		return nil, fail(fmt.Errorf("finalize snapshot: %w", err))
	}

	s.printSaveSummary(m, finalDir)
	return m, nil
}

// Load restores snapshot name into Cfg.DBName, in this order: resolve,
// read manifest, verify checksum/size, refuse a dump from a newer Postgres
// major than the tools, refuse goose-version drift unless forced, then
// require confirmation (skipped only when forced) before restoring.
func (s *Service) Load(ctx context.Context, name string, force bool) (*Manifest, error) {
	dir, err := s.Resolver.Resolve(name)
	if err != nil {
		return nil, err
	}
	m, err := ReadManifest(dir)
	if err != nil {
		return nil, err
	}
	if err := Verify(dir, m); err != nil {
		return nil, err
	}

	engineVersion, err := s.Engine.Version(ctx)
	if err != nil {
		return nil, fmt.Errorf("read engine version: %w", err)
	}
	dumpMajor := ParseMajor(m.PGDumpVersion)
	toolMajor := ParseMajor(engineVersion)
	if dumpMajor > toolMajor {
		return nil, fmt.Errorf(
			"refusing load: snapshot was dumped by Postgres major %d but the available tools support major %d — a newer server is required to read this dump",
			dumpMajor, toolMajor)
	}

	gooseVersion, err := s.Meta.GooseVersion(ctx)
	if err != nil {
		return nil, fmt.Errorf("read goose version: %w", err)
	}
	activeBackends, err := s.Meta.ActiveBackends(ctx)
	if err != nil {
		return nil, fmt.Errorf("read active backends: %w", err)
	}
	live := LiveState{DBName: s.Cfg.DBName, GooseVersion: gooseVersion, ActiveBackends: activeBackends}
	gates := BuildGateErrors(m, live)

	if force {
		// --force skips the confirmation prompt, not the disclosure: the
		// operator still sees the warnings and the gate being overridden
		// (spec: warn before confirm).
		for _, w := range BuildWarnings(m, live) {
			fmt.Fprintln(s.Out, w)
		}
		for _, g := range gates {
			fmt.Fprintln(s.Out, g)
		}
	}

	if len(gates) > 0 && !force {
		return nil, errors.New(strings.Join(gates, "; "))
	}

	ok, err := DecideConfirm(ConfirmInput{
		Force:       force,
		Interactive: s.Interactive,
		In:          s.In,
		Out:         s.Out,
		Warnings:    BuildWarnings(m, live),
	})
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, fmt.Errorf("load of %q refused", m.Name)
	}

	dumpPath := filepath.Join(dir, dumpFileName)
	dumpFile, err := os.Open(dumpPath)
	if err != nil {
		return nil, fmt.Errorf("open snapshot dump: %w", err)
	}
	defer dumpFile.Close()

	if err := s.Engine.Restore(ctx, s.Cfg.DBName, dumpFile); err != nil {
		return nil, fmt.Errorf("restore failed: %w", err)
	}

	s.printLoadSummary(m)
	return m, nil
}

// totalRows sums a manifest's per-table row counts.
func totalRows(m *Manifest) int64 {
	var n int64
	for _, c := range m.RowCounts {
		n += c
	}
	return n
}

// printSaveSummary reports the saved snapshot — aggregates only, never the
// dump payload or row content.
func (s *Service) printSaveSummary(m *Manifest, dir string) {
	fmt.Fprintf(s.Out, "snapshot saved: %s\n", m.Name)
	fmt.Fprintf(s.Out, "  dir:      %s\n", dir)
	fmt.Fprintf(s.Out, "  engine:   %s\n", m.Engine)
	fmt.Fprintf(s.Out, "  goose:    %d\n", m.GooseVersion)
	fmt.Fprintf(s.Out, "  tables:   %d\n", len(m.RowCounts))
	fmt.Fprintf(s.Out, "  rows:     %d\n", totalRows(m))
	fmt.Fprintf(s.Out, "  size:     %d bytes\n", m.DumpBytes)
	fmt.Fprintf(s.Out, "  sha256:   %s\n", m.DumpSHA256)
}

// printLoadSummary reports the restored snapshot — aggregates only.
func (s *Service) printLoadSummary(m *Manifest) {
	fmt.Fprintf(s.Out, "restored snapshot: %s\n", m.Name)
	fmt.Fprintf(s.Out, "  created:  %s\n", m.CreatedAt.UTC().Format(time.RFC3339))
	fmt.Fprintf(s.Out, "  engine:   %s\n", m.Engine)
	fmt.Fprintf(s.Out, "  goose:    %d\n", m.GooseVersion)
	fmt.Fprintf(s.Out, "  tables:   %d\n", len(m.RowCounts))
	fmt.Fprintf(s.Out, "  rows:     %d\n", totalRows(m))
}
