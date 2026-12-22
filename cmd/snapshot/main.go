// Command snapshot saves and restores the simulation database (MAT-45).
//
// Subcommands:
//
//	save [--name NAME]   dump the database into a new snapshot directory
//	load NAME [--force]  verify and restore a snapshot into the database
//	list                 list saved snapshots (no database connection needed)
//
// The database is only opened for save/load; list works without a database.
// Engine selection (docker container, else native PATH binaries) happens
// before the database connection, matching the package's engine priority.
package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/mormm/boxing/internal/platform/config"
	"github.com/mormm/boxing/internal/platform/database"
	"github.com/mormm/boxing/internal/snapshot"
)

// errUsage marks "print usage and exit" outcomes so main skips a redundant
// error line (the usage text already went to stderr).
var errUsage = errors.New("usage")

func main() {
	if err := run(os.Args[1:]); err != nil {
		if !errors.Is(err, errUsage) {
			fmt.Fprintln(os.Stderr, "error:", err)
		}
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) == 0 {
		return usage()
	}
	cmd, rest := args[0], args[1:]
	switch cmd {
	case "save":
		return cmdSave(rest)
	case "load":
		return cmdLoad(rest)
	case "list":
		return cmdList()
	case "help", "h", "-h", "--help":
		return usage()
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q\n\n", cmd)
		return usage()
	}
}

func usage() error {
	const text = `snapshot - save and restore simulation state (MAT-45)

usage:
  snapshot save [--name NAME]     Save the current database (default name: snapshot)
  snapshot load NAME [--force]    Restore a snapshot (prompts unless --force)
  snapshot list                   List saved snapshots

examples:
  go run cmd/snapshot/main.go save --name pre-reset
  go run cmd/snapshot/main.go load pre-reset --force
  go run cmd/snapshot/main.go list
`
	fmt.Fprint(os.Stderr, text)
	return errUsage
}

// cmdSave saves the database under the given name (default "snapshot").
func cmdSave(args []string) error {
	name, err := parseSaveArgs(args)
	if err != nil {
		fmt.Fprintln(os.Stderr, err.Error())
		return usage()
	}
	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("load configuration: %w", err)
	}
	svc, closeDB, err := newSnapshotService(cfg, context.Background())
	if err != nil {
		return err
	}
	defer closeDB()
	_, err = svc.Save(context.Background(), name)
	return err
}

// cmdLoad restores the named snapshot; --force skips the confirm prompt and
// overrides the goose-version gate.
func cmdLoad(args []string) error {
	name, force, err := parseLoadArgs(args)
	if err != nil {
		fmt.Fprintln(os.Stderr, err.Error())
		return usage()
	}
	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("load configuration: %w", err)
	}
	svc, closeDB, err := newSnapshotService(cfg, context.Background())
	if err != nil {
		return err
	}
	defer closeDB()
	_, err = svc.Load(context.Background(), name, force)
	return err
}

// cmdList prints one line per saved snapshot plus a note per orphan dir. It
// needs no database connection.
func cmdList() error {
	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("load configuration: %w", err)
	}
	ms, orphans, err := snapshot.NewResolver(cfg.Snapshot.Dir).List()
	if err != nil {
		return err
	}
	if len(ms) == 0 && len(orphans) == 0 {
		fmt.Printf("no snapshots found in %s\n", cfg.Snapshot.Dir)
		return nil
	}
	for _, m := range ms {
		// dirName is the on-disk directory name, derived from the manifest
		// (exact unless the directory was renamed by hand).
		fmt.Printf("%s  name=%s  created=%s  db=%s  goose=%d  tables=%d  rows=%d  size=%d\n",
			snapshot.NewDirName(m.Name, m.CreatedAt),
			m.Name,
			m.CreatedAt.UTC().Format(time.RFC3339),
			m.DBName,
			m.GooseVersion,
			len(m.RowCounts),
			sumRows(m.RowCounts),
			m.DumpBytes,
		)
	}
	for _, o := range orphans {
		fmt.Printf("skipped orphan dir (no manifest): %s\n", o)
	}
	return nil
}

func sumRows(counts map[string]int64) int64 {
	var n int64
	for _, c := range counts {
		n += c
	}
	return n
}

// newSnapshotService wires engine + database + service. The database is
// opened after engine selection so a missing container fails before a DB
// connection is attempted. The returned close func releases the DB.
func newSnapshotService(cfg *config.Config, ctx context.Context) (*snapshot.Service, func(), error) {
	eng, err := snapshot.SelectEngine(ctx, snapshot.EngineConfig{
		DBName:          cfg.Database.Name,
		Host:            cfg.Database.Host,
		Port:            cfg.Database.Port,
		User:            cfg.Database.User,
		Password:        cfg.Database.Password,
		DockerContainer: cfg.Snapshot.DockerContainer,
	})
	if err != nil {
		return nil, nil, fmt.Errorf("select snapshot engine: %w", err)
	}
	pgDB, err := database.NewPostgresDB(cfg)
	if err != nil {
		return nil, nil, fmt.Errorf("connect to database: %w", err)
	}
	svc := snapshot.NewService(snapshot.ServiceConfig{
		DBName:          cfg.Database.Name,
		Host:            cfg.Database.Host,
		Port:            cfg.Database.Port,
		User:            cfg.Database.User,
		Password:        cfg.Database.Password,
		SnapshotDir:     cfg.Snapshot.Dir,
		DockerContainer: cfg.Snapshot.DockerContainer,
	}, eng, snapshot.NewSQLMetaProvider(pgDB.DB))
	closeDB := func() {
		if cerr := pgDB.Close(); cerr != nil {
			fmt.Fprintln(os.Stderr, "warning: closing database:", cerr)
		}
	}
	return svc, closeDB, nil
}

// parseSaveArgs extracts --name (default "snapshot"); unknown flags or bare
// arguments are errors.
func parseSaveArgs(args []string) (string, error) {
	name := "snapshot"
	for i := 0; i < len(args); i++ {
		switch {
		case args[i] == "--name" && i+1 < len(args):
			name = args[i+1]
			i++
		case strings.HasPrefix(args[i], "--name="):
			name = strings.TrimPrefix(args[i], "--name=")
		case strings.HasPrefix(args[i], "-"):
			return "", fmt.Errorf("unknown flag %q for save", args[i])
		default:
			return "", fmt.Errorf("unexpected argument %q for save (use --name)", args[i])
		}
	}
	return name, nil
}

// parseLoadArgs extracts the snapshot name (first non-flag arg, required) and
// the --force flag; unknown flags are errors.
func parseLoadArgs(args []string) (string, bool, error) {
	name := ""
	force := false
	for _, a := range args {
		switch {
		case a == "--force":
			force = true
		case a == "help" || a == "-h" || a == "--help":
			return "", false, fmt.Errorf("use 'snapshot load NAME [--force]'")
		case strings.HasPrefix(a, "-"):
			return "", false, fmt.Errorf("unknown flag %q for load", a)
		default:
			if name != "" {
				return "", false, fmt.Errorf("unexpected argument %q for load", a)
			}
			name = a
		}
	}
	if name == "" {
		return "", false, fmt.Errorf("load requires a snapshot name")
	}
	return name, force, nil
}
