//go:build integration

package integration

import (
	"bytes"
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/mormm/boxing/internal/db"
	"github.com/mormm/boxing/internal/platform/config"
	snap "github.com/mormm/boxing/internal/snapshot"
)

// newSnapshotService wires the snapshot package against an isolated test DB
// (this is the ticket's test-fixture helper, used for real). The round-trip
// requires the DOCKER engine — this project's canonical Postgres stack — and
// skips otherwise: when the docker probe is unavailable, the ambient native
// tooling may be a mismatched (older-major) pg_dump that hangs or fails, and
// a test that silently switches engines is environment-flaky. The instance-
// keyed selection must never silently pick a wrong instance.
func newSnapshotService(t *testing.T, testDB *sql.DB) *snap.Service {
	t.Helper()
	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("config: %v", err)
	}
	var dbName string
	if err := testDB.QueryRow("SELECT current_database()").Scan(&dbName); err != nil {
		t.Fatalf("current_database: %v", err)
	}
	sc := snap.ServiceConfig{
		DBName:          dbName,
		Host:            cfg.Database.Host,
		Port:            cfg.Database.Port,
		User:            cfg.Database.User,
		Password:        cfg.Database.Password,
		SnapshotDir:     t.TempDir(),
		DockerContainer: cfg.Snapshot.DockerContainer,
	}
	eng, err := snap.SelectEngine(context.Background(), snap.EngineConfig{
		DBName:          sc.DBName,
		Host:            sc.Host,
		Port:            sc.Port,
		User:            sc.User,
		Password:        sc.Password,
		DockerContainer: sc.DockerContainer,
	})
	if err != nil {
		t.Skipf("no usable snapshot engine (docker probe failed and no native pg_dump): %v", err)
	}
	if eng.Kind() != "docker" {
		t.Skipf("snapshot round-trip needs the docker engine; selected %q — start the dev stack (make docker-up) and re-run instead of trusting ambient native tooling", eng.Kind())
	}
	svc := snap.NewService(sc, eng, snap.NewSQLMetaProvider(testDB))
	svc.In, svc.Out, svc.Interactive = nil, &bytes.Buffer{}, false
	svc.Now = func() time.Time { return time.Now().UTC().Truncate(time.Second) }
	return svc
}

// seedWorld inserts a user, a player boxer + an AI boxer, and one player-vs-AI
// fight — the shared-row reset trap MAT-45 exists for. (Column names verified
// against db/migrations: users.hashed_password; boxers.user_id NOT NULL;
// position_x/y NOT NULL; fights.winner_id; status 'completed' is allowed.)
func seedWorld(t *testing.T, testDB *sql.DB) {
	t.Helper()
	stmts := []string{
		`INSERT INTO users (username, email, hashed_password)
		 VALUES ('snapuser', 'snap@example.com', 'hash123')`,
		`INSERT INTO boxers (user_id, name, position_x, position_y, strength, defense, agility)
		 VALUES (1, 'Snap Player', 10.0, 20.0, 70.0, 60.0, 50.0)`,
		`INSERT INTO boxers (user_id, name, position_x, position_y, strength, defense, agility)
		 VALUES (1, 'Snap AI', 30.0, 40.0, 65.0, 55.0, 45.0)`,
		`INSERT INTO fights (boxer1_id, boxer2_id, status, winner_id)
		 VALUES (1, 2, 'completed', 1)`,
	}
	for i, s := range stmts {
		if _, err := testDB.Exec(s); err != nil {
			t.Fatalf("seed stmt %d: %v", i, err)
		}
	}
}

func count(t *testing.T, testDB *sql.DB, table string) int {
	t.Helper()
	var n int
	if err := testDB.QueryRow("SELECT count(*) FROM " + table).Scan(&n); err != nil {
		t.Fatalf("count %s: %v", table, err)
	}
	return n
}

// TestSnapshotSaveLoadRoundTrip saves a populated isolated DB, mutates it, restores, and asserts
// the exact saved state is back — the MAT-45 round-trip acceptance criterion.
func TestSnapshotSaveLoadRoundTrip(t *testing.T) {
	testDB, _ := db.FreshDatabaseWithMigrations(t, "snapshot_rt", true)
	if testDB == nil {
		t.Skip("PostgreSQL not available at test DATABASE config")
	}
	ctx := context.Background()

	seedWorld(t, testDB)
	boxersBefore, fightsBefore := count(t, testDB, "boxers"), count(t, testDB, "fights")

	// --- Save ---
	svc := newSnapshotService(t, testDB)
	m, err := svc.Save(ctx, "round-trip")
	if err != nil {
		t.Fatalf("Save: %v", err)
	}
	if m.RowCounts["boxers"] != int64(boxersBefore) {
		t.Fatalf("manifest boxers = %d, want %d", m.RowCounts["boxers"], boxersBefore)
	}

	// --- Mutate: flip a value, insert, delete ---
	if _, err := testDB.Exec(`UPDATE boxers SET strength = 1.0 WHERE name = 'Snap Player'`); err != nil {
		t.Fatal(err)
	}
	if _, err := testDB.Exec(`INSERT INTO boxers (user_id, name, position_x, position_y, strength, defense, agility)
		VALUES (1, 'Ephemeral Boxer', 5.0, 5.0, 10.0, 10.0, 10.0)`); err != nil {
		t.Fatal(err)
	}
	if _, err := testDB.Exec(`DELETE FROM fights`); err != nil {
		t.Fatal(err)
	}

	// --- Load (force: tests never prompt) ---
	if _, err := svc.Load(ctx, "round-trip", true); err != nil {
		t.Fatalf("Load: %v", err)
	}

	// --- Assert the exact saved state is back ---
	if boxersAfter := count(t, testDB, "boxers"); boxersAfter != boxersBefore {
		t.Errorf("boxers after load = %d, want %d (ephemeral row must be gone)", boxersAfter, boxersBefore)
	}
	if fightsAfter := count(t, testDB, "fights"); fightsAfter != fightsBefore {
		t.Errorf("fights after load = %d, want %d (shared player/AI row must be restored)", fightsAfter, fightsBefore)
	}
	var strength float64
	if err := testDB.QueryRow(`SELECT strength FROM boxers WHERE name = 'Snap Player'`).Scan(&strength); err != nil {
		t.Fatalf("read strength: %v", err)
	}
	if strength != 70.0 {
		t.Errorf("Snap Player strength = %v, want 70.0 (mutation must be reverted)", strength)
	}
}

// TestSnapshotLoadRefusesCorruptDump verifies the checksum gate rejects a truncated dump
// against a real engine selection (unit tests cover this with fakes; this covers real files).
func TestSnapshotLoadRefusesCorruptDump(t *testing.T) {
	testDB, _ := db.FreshDatabaseWithMigrations(t, "snapshot_corrupt", true)
	if testDB == nil {
		t.Skip("PostgreSQL not available at test DATABASE config")
	}
	ctx := context.Background()

	seedWorld(t, testDB)
	boxersBefore := count(t, testDB, "boxers")

	svc := newSnapshotService(t, testDB)
	if _, err := svc.Save(ctx, "corrupt-test"); err != nil {
		t.Fatalf("Save: %v", err)
	}

	dir, err := svc.Resolver.Resolve("corrupt-test")
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	dump := filepath.Join(dir, "snapshot.dump")
	b, err := os.ReadFile(dump)
	if err != nil {
		t.Fatalf("read dump: %v", err)
	}
	if err := os.WriteFile(dump, b[:10], 0o600); err != nil {
		t.Fatalf("truncate dump: %v", err)
	}

	if _, err := svc.Load(ctx, "corrupt-test", true); err == nil {
		t.Fatal("Load must reject a truncated dump (checksum mismatch)")
	}
	if boxersAfter := count(t, testDB, "boxers"); boxersAfter != boxersBefore {
		t.Error("refused load must leave the target DB untouched")
	}
}
